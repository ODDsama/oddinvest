package api

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	money "github.com/Rhymond/go-money"

	"github.com/ODDsama/oddinvest/internal/domain"
	"github.com/ODDsama/oddinvest/internal/nbu"
)

// Імпорт тримає ті самі межі лота, що й форма, лише не питає, а пояснює.
//
// Чого форма не взяла б (папір поза довідником, гривнева сума за доларовий
// папір, зайвий нуль, завтрашня дата) — пропуск із причиною, і водяний знак
// чекає на нього. Про що форма перепитала б — записується, але з приміткою:
// згода тут — кнопка під переглядом.
func TestImportChecksLotsLikeForm(t *testing.T) {
	srv, st := testServer(t)
	ctx := context.Background()
	today := domain.NewDate(time.Now())
	const uah, usd, fresh = "UA4000100001", "UA4000100002", "UA4000100003"
	directory := func(isins ...string) {
		t.Helper()
		var secs []nbu.Security
		for _, isin := range isins {
			cur := money.UAH
			if isin == usd {
				cur = money.USD
			}
			secs = append(secs, nbu.Security{Bond: domain.Bond{ISIN: isin, Nominal: money.New(100000, cur),
				RateBP: 1600, Maturity: today.AddDays(400), Descr: "тест"}})
		}
		if err := st.ReplaceDirectory(ctx, secs, time.Now()); err != nil {
			t.Fatal(err)
		}
	}
	directory(uah, usd)
	importSince(t, st, "2020-01-01")

	day := func(n int) string { return excelSerial(today.AddDays(n)) }
	sheet := [][]string{
		{"Дата", "Тип операції", "Вид цінного паперу", "Дебет", "Кредит"},
		{day(-9), "Купівля 1 облігацій", "ОВДП " + uah, "", "1000"},
		{day(-8), "Купівля 2 облігацій", "ОВДП " + fresh, "", "2000"},
		{day(-7), "Купівля 1 облігацій", "ОВДП " + usd, "", "44000"},
		{day(-6), "Купівля 1 облігацій", "ОВДП " + uah, "", "1700"},
		{day(-5), "Купівля 1 облігацій", "ОВДП " + uah, "", "10000"},
		{day(1), "Купівля 1 сертифікату", "Фонд", "", "10"},
	}
	type result struct {
		Imported int    `json:"imported"`
		Since    string `json:"since"`
		Rows     []struct {
			Date     string `json:"date"`
			Conflict string `json:"conflict"`
		} `json:"rows"`
		Skipped []struct{ Date, Op, Reason string } `json:"skipped"`
	}
	post := func(query string) result {
		t.Helper()
		resp, body := postXLSX(t, srv.URL+"/api/import"+query, sheet)
		if resp.StatusCode != 200 {
			t.Fatalf("імпорт: %d %s", resp.StatusCode, body)
		}
		var out result
		mustJSON(t, body, &out)
		return out
	}

	for _, query := range []string{"?dry=1", ""} {
		got := post(query)
		if len(got.Rows) != 2 || got.Rows[0].Conflict != "" || !strings.Contains(got.Rows[1].Conflict, "номіналу") {
			t.Fatalf("%q: мали лишитись два лоти, другий із приміткою про ціну: %+v", query, got.Rows)
		}
		want := []struct{ op, reason string }{
			{fresh + ", 2 шт. за 2", "довіднику НБУ"},
			{usd, "курсом брокера"},
			{uah, "номіналом"},
			{"Фонд", "ще не настала"},
		}
		if len(got.Skipped) != len(want) {
			t.Fatalf("%q: пропусків %d, чекали %d: %+v", query, len(got.Skipped), len(want), got.Skipped)
		}
		for i, w := range want {
			if sk := got.Skipped[i]; !strings.HasPrefix(sk.Op, w.op) || !strings.Contains(sk.Reason, w.reason) {
				t.Errorf("%q: пропуск %d: %+v, чекали «%s… — …%s…»", query, i, sk, w.op, w.reason)
			}
		}
		if query == "" && (got.Imported != 2 || got.Since != string(today.AddDays(-8))) {
			t.Errorf("записано %d, знак %s — мало бути 2, а знак на найранішому пропуску", got.Imported, got.Since)
		}
	}

	// Довідник оновили — і той самий файл дописує пропущене.
	directory(uah, usd, fresh)
	if got := post(""); got.Imported != 1 {
		t.Errorf("після оновлення довідника мав зайти рівно один лот: %+v", got)
	}
	lots, err := st.ListLots(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, l := range lots {
		if l.PricePerBond.Currency().Code != money.UAH {
			t.Errorf("гривнева сума лягла як %s: %+v", l.PricePerBond.Currency().Code, l)
		}
	}
	if len(lots) != 3 {
		t.Errorf("лотів %d, чекали 3", len(lots))
	}
}

// Стільки ж паперів того самого дня в іншого брокера — інша купівля: рядок
// заходить, а примітка питає про випадок, коли її записали не на того. Лот без
// брокера міг бути й цим, тож його виписка не повторює.
func TestImportLotKnowsItsBroker(t *testing.T) {
	srv, st := testServer(t)
	ctx := context.Background()
	guardDirectory(t, st)
	importSince(t, st, "2020-01-01")
	today := domain.NewDate(time.Now())
	for _, l := range []domain.Lot{
		{Qty: 1, BuyDate: today.AddDays(-9), Channel: "nord"},
		{Qty: 2, BuyDate: today.AddDays(-8)},
	} {
		l.ISIN, l.PricePerBond = gUAH, money.New(100_000, money.UAH)
		if _, err := st.AddLot(ctx, l); err != nil {
			t.Fatal(err)
		}
	}
	sheet := [][]string{
		{"Дата", "Тип операції", "Вид цінного паперу", "Дебет", "Кредит"},
		{excelSerial(today.AddDays(-9)), "Купівля 1 облігації", "ОВДП " + gUAH, "", "1000"},
		{excelSerial(today.AddDays(-8)), "Купівля 2 облігацій", "ОВДП " + gUAH, "", "2000"},
	}
	for _, c := range []struct {
		query string
		fresh int
	}{{"?dry=1", 1}, {"", 1}, {"", 0}} {
		resp, body := postXLSX(t, srv.URL+"/api/import"+c.query, sheet)
		if resp.StatusCode != 200 {
			t.Fatalf("імпорт: %d %s", resp.StatusCode, body)
		}
		var out struct {
			New  int `json:"new"`
			Rows []struct {
				Exists   bool   `json:"exists"`
				Conflict string `json:"conflict"`
			} `json:"rows"`
		}
		mustJSON(t, body, &out)
		if out.New != c.fresh || len(out.Rows) == 0 || out.Rows[0].Exists != (c.fresh == 0) ||
			strings.Contains(out.Rows[0].Conflict, "є в «nord»") != (c.fresh == 1) {
			t.Errorf("%q: чекали нових %d і примітку про nord на новому: %s", c.query, c.fresh, body)
		}
	}
	lots, err := st.ListLots(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var brokers []string
	for _, l := range lots {
		brokers = append(brokers, l.Channel)
	}
	if len(lots) != 3 || !slices.Contains(brokers, inzhurProfile) || !slices.Contains(brokers, "nord") {
		t.Errorf("мало бути три лоти, один із них у виписки: %v", brokers)
	}
}
