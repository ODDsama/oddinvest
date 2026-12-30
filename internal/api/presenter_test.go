package api

import (
	"context"
	"encoding/json"
	"math"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/ODDsama/oddinvest/internal/domain"
	"github.com/ODDsama/oddinvest/internal/engine"
	"github.com/ODDsama/oddinvest/internal/state"
	"github.com/ODDsama/oddinvest/internal/store"
)

type summaryView struct {
	Currency            string             `json:"currency"`
	CurrencyNote        string             `json:"currency_note"`
	InvestedUAH         state.Money        `json:"invested_uah"`
	NominalUAHEq        state.Money        `json:"nominal_uah_eq"`
	Rates               map[string]float64 `json:"rates"`
	BlendedYieldPct     float64            `json:"blended_yield_pct"`
	BlendedYieldRealPct float64            `json:"blended_yield_real_pct"`
	PortfolioYieldPct   float64            `json:"portfolio_yield_pct"`
	ProjectionRatePct   float64            `json:"projection_rate_pct"`
	ProjectionRateReal  float64            `json:"projection_rate_real_pct"`
	TotalReturn         *struct {
		GainUAH state.Money `json:"gain_uah"`
		XIRRPct *float64    `json:"xirr_pct"`
	} `json:"total_return"`
	Settings struct {
		ReportCurrency string `json:"report_currency"`
	} `json:"settings"`
	Tasks []struct {
		ID    string `json:"id"`
		Title string `json:"title"`
	} `json:"tasks"`
	Calendar []state.PaymentRow `json:"calendar"`
}

// taskTitle — заголовок задачі за id; порожньо, коли її немає.
func (v summaryView) taskTitle(id string) string {
	for _, t := range v.Tasks {
		if t.ID == id {
			return t.Title
		}
	}
	return ""
}

func summaryOf(t *testing.T, url string) summaryView {
	t.Helper()
	resp, body := do(t, "GET", url+"/api/summary", "")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("summary: %d %s", resp.StatusCode, body)
	}
	var v summaryView
	if err := json.Unmarshal([]byte(body), &v); err != nil {
		t.Fatal(err)
	}
	return v
}

// /api/summary у валюті звітності: суми поділені на курс, курс сам не
// чіпається, лінійка дохідності — реальна, гривневий номінал не
// публікується.
func TestSummaryInReportCurrency(t *testing.T) {
	srv, st := testServer(t)
	seed(t, st) // курс USD 44.1234 на 2026-07-15
	// І той самий курс на день купівлі: зведений результат у доларах
	// перекладає кожен потік курсом ЙОГО дати й мовчить, коли курсу
	// бракує хоч на один (усе або нічого, engine/state_xirr.go).
	//
	// День купівлі — від сьогодні: за фіксованого дохідність лота з роками
	// падає, і того дня, коли вона рівна знеціненню, реальна ставка — нуль.
	bought := domain.NewDate(time.Now()).AddDays(-182)
	if err := st.SaveRate(context.Background(), "USD", 441234, bought); err != nil {
		t.Fatal(err)
	}
	resp, body := do(t, "POST", srv.URL+"/api/lots",
		`{"isin":"UA4000227748","qty":5,"price_per_bond":"995.00","buy_date":"`+string(bought)+`","channel":"Дія"}`)
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("лот: %d %s", resp.StatusCode, body)
	}
	// Виплата після покупки — щоб задача «Дохід чекає» мала гроші в прозі:
	// задачі «Купувати ще рано — бракує N» на залишку рахунку більше немає
	// (рахунки прибрано ревізією 2026-10-03). Фонд великий навмисно: сам
	// дивіденд на п'ять паперів дав би XIRR понад правдоподібну смугу
	// (domain.XIRRMax), і зведене число зникло б.
	// Сертифікат по 10 ₴: найкраща порада мусить бути по кишені виплаті,
	// інакше задача мовчить.
	for _, op := range []domain.FundOp{
		{Date: bought, Fund: "Тест", Kind: domain.FundBuy, Qty: 10_000, Amount: 100_000_00, Currency: "UAH"},
		{Date: bought.AddDays(9), Fund: "Тест", Kind: domain.FundDividend, Amount: 2_000_00, Currency: "UAH"},
	} {
		if _, err := st.AddFundOp(context.Background(), op); err != nil {
			t.Fatal(err)
		}
	}
	uah := summaryOf(t, srv.URL)
	if uah.Currency != "UAH" || uah.CurrencyNote != "" {
		t.Fatalf("за замовчуванням гривня без примітки: %+v", uah)
	}

	resp, body = do(t, "PUT", srv.URL+"/api/settings", `{"report_currency":"USD"}`)
	if resp.StatusCode != http.StatusNoContent && resp.StatusCode != http.StatusOK {
		t.Fatalf("settings: %d %s", resp.StatusCode, body)
	}
	usd := summaryOf(t, srv.URL)
	if usd.Currency != "USD" || usd.CurrencyNote != "" {
		t.Fatalf("валюта звітності: %+v", usd)
	}
	// 4 975 ₴ / 44.1234 = 112.75 $ — ділення до копійки, не «приблизно».
	// Порівнюємо копійки: число з дроту валюти не несе, її каже currency.
	if got := usd.InvestedUAH.Minor(); got != 11275 {
		t.Errorf("invested у доларах: %v", usd.InvestedUAH)
	}
	if usd.NominalUAHEq.Minor() != 11332 {
		t.Errorf("nominal у доларах: %v", usd.NominalUAHEq)
	}
	if usd.Rates["USD"] != uah.Rates["USD"] {
		t.Errorf("курс — не сума, він не перекладається: %v → %v", uah.Rates, usd.Rates)
	}
	// Лінійка одна: номінал бере реальну, реальна лишається рівною йому.
	if usd.BlendedYieldPct != uah.BlendedYieldRealPct || usd.BlendedYieldRealPct != uah.BlendedYieldRealPct {
		t.Errorf("лінійка: у доларі головною стає реальна (%v), а не номінал (%v); дістали %v / %v",
			uah.BlendedYieldRealPct, uah.BlendedYieldPct, usd.BlendedYieldPct, usd.BlendedYieldRealPct)
	}
	if usd.Settings.ReportCurrency != "USD" {
		t.Errorf("налаштування в документі: %+v", usd.Settings)
	}
	// Виплата несе обидві суми: у валюті звітності й ту, що прийде в банк
	// (5 × 82,75 ₴), — саме її людина звіряє з випискою.
	if p := usd.Calendar[0]; p.Amount.Minor() != 938 || p.Currency != "USD" ||
		p.NativeAmount.Minor() != 41375 || p.NativeCurrency != "UAH" {
		t.Errorf("купон 413,75 ₴ у доларовому документі: %+v", p)
	}
	// Проза задач — теж у валюті звітності: рядок презентер не бачить, тож
	// текст пишеться одразу тим самим курсом (moneyText). «Дохід чекає:
	// N ₴ — …» стає «Дохід чекає: N/44.1234 $ — …».
	if got := usd.taskTitle("buy-best"); !strings.Contains(got, "$") || strings.Contains(got, "₴") {
		t.Errorf("проза задачі не в доларах: %q (у гривні було %q)", got, uah.taskTitle("buy-best"))
	}
	if got := uah.taskTitle("buy-best"); !strings.Contains(got, "₴") {
		t.Errorf("у гривні проза мусить лишитись гривневою: %q", got)
	}
	// Ставка проєкції — теж лінійка: у доларі стоїть реальна.
	if usd.ProjectionRatePct != uah.ProjectionRateReal || usd.ProjectionRateReal != uah.ProjectionRateReal || uah.ProjectionRateReal == 0 {
		t.Errorf("ставка проєкції: гривня %v/%v, долар %v/%v",
			uah.ProjectionRatePct, uah.ProjectionRateReal, usd.ProjectionRatePct, usd.ProjectionRateReal)
	}
	// Зведений результат рахується в доларах на дату кожного потоку, а не
	// ділиться на сьогоднішній курс. Тут курс один на всі дати, тож числа
	// сходяться з поділеним — з точністю до цента: кожен потік округлюється
	// окремо, і сума округлених не дорівнює округленій сумі. Річна ставка
	// та сама лише тому, що курс сталий.
	if uah.TotalReturn == nil || usd.TotalReturn == nil {
		t.Fatalf("total_return: %v / %v", uah.TotalReturn, usd.TotalReturn)
	}
	got, want := usd.TotalReturn.GainUAH.Minor(), uah.TotalReturn.GainUAH.In("USD", uah.Rates["USD"]).Minor()
	if got < want-1 || got > want+1 {
		t.Errorf("gain у доларах: %d, чекали %d ±1", got, want)
	}
	if d := *usd.TotalReturn.XIRRPct - *uah.TotalReturn.XIRRPct; d > 0.1 || d < -0.1 {
		t.Errorf("XIRR при сталому курсі мусить сходитись: %v / %v", *usd.TotalReturn.XIRRPct, *uah.TotalReturn.XIRRPct)
	}
}

// Курс НБУ, датований ЗАВТРА, — і є сьогоднішній: rates у документі беруть
// найновішу точку, і презентер мусить ділити на неї ж, а не на вчорашню.
func TestPresenterUsesTomorrowsRateLikeRates(t *testing.T) {
	srv, st := testServer(t)
	seed(t, st) // 44.1234 на 2026-07-15
	ctx := context.Background()
	tomorrow := domain.NewDate(time.Now()).AddDays(1)
	if err := st.SaveRate(ctx, "USD", 450000, tomorrow); err != nil {
		t.Fatal(err)
	}
	if err := st.SetSetting(ctx, engine.ReportCurrencyKey, "USD"); err != nil {
		t.Fatal(err)
	}
	do(t, "POST", srv.URL+"/api/lots",
		`{"isin":"UA4000227748","qty":5,"price_per_bond":"995.00","buy_date":"2026-07-01","channel":"Дія"}`)
	v := summaryOf(t, srv.URL)
	if v.Rates["USD"] != 45 {
		t.Fatalf("rates у документі — найновіша точка: %v", v.Rates)
	}
	// 4 975 ₴ / 45 = 110,56 $ — за завтрашнім, не за 44.1234 (112,75).
	if got := v.InvestedUAH.Minor(); got != 11056 {
		t.Errorf("invested перекладено не тим курсом, що в rates: %v", v.InvestedUAH)
	}
}

// «Сьогодні» — той самий найновіший курс скрізь, де число стоїть поруч із
// капіталом: у кінці «Як росте», у «Машині часу», в резерві. Доти рядок із
// сьогоднішньою датою брав офіційний курс дня, і капітал, внесене й наросле
// не сходились між сторінками рівно на добову зміну курсу.
//
// Податок — навпаки: декларація хоче курс НБУ на дату події, і завтрашній
// туди потрапити не має.
func TestTodayUsesNewestRateEverywhere(t *testing.T) {
	srv, st := testServer(t)
	ctx := context.Background()
	today := domain.NewDate(time.Now())
	ago := today.AddDays(-60)
	for on, e4 := range map[domain.Date]int64{ago: 400000, today: 420000, today.AddDays(1): 450000} {
		if err := st.SaveRate(ctx, "USD", e4, on); err != nil {
			t.Fatal(err)
		}
	}
	if err := st.SetSetting(ctx, engine.ReportCurrencyKey, "USD"); err != nil {
		t.Fatal(err)
	}
	fundOp(t, st, ago, domain.FundBuy, 10_000_00)
	for on, amount := range map[domain.Date]int64{ago: 4_500_00, today: 900_00} {
		if _, err := st.AddReserveOp(ctx, store.ReserveOp{
			Date: on, Amount: amount, Currency: "UAH", Place: "готівка"}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := st.AddFundOp(ctx, domain.FundOp{Date: today, Fund: "Долар",
		Kind: domain.FundDividend, Amount: 100_00, Currency: "USD"}); err != nil {
		t.Fatal(err)
	}
	get := func(path string, v any) {
		t.Helper()
		_, body := do(t, "GET", srv.URL+path, "")
		if err := json.Unmarshal([]byte(body), v); err != nil {
			t.Fatalf("%s: %v: %s", path, err, body)
		}
	}
	same := func(what string, got, want float64) {
		t.Helper()
		if math.Abs(got-want) > 0.02 {
			t.Errorf("%s: %.2f проти %.2f", what, got, want)
		}
	}

	var doc struct {
		Capital float64 `json:"capital_uah"`
		Reserve struct {
			Return struct {
				Gain float64 `json:"gain_uah"`
			} `json:"return"`
		} `json:"reserve"`
	}
	get("/api/summary", &doc)
	// (10 000 + 5 400) ₴ за 45, а не за 42.
	same("капітал", doc.Capital, 15_400.0/45)

	var snaps []struct {
		Funds   float64 `json:"funds_uah"`
		Reserve float64 `json:"reserve_uah"`
		Put     float64 `json:"put"`
	}
	get("/api/snapshots?live=1", &snaps)
	live := snaps[len(snaps)-1]
	same("жива точка «Як росте» проти капіталу", live.Funds+live.Reserve, doc.Capital)

	var line struct {
		Today  int `json:"today"`
		Points []struct {
			Grown float64 `json:"grown"`
		} `json:"points"`
	}
	get("/api/timeline", &line)
	same("«Наросло» на «Як росте» й на «Машині часу»",
		live.Funds+live.Reserve-live.Put, line.Points[line.Today].Grown)

	var hist struct {
		Totals struct {
			Grown float64 `json:"grown"`
		} `json:"totals"`
	}
	get("/api/position-history?item=reserve", &hist)
	same("наросло в резерві на картці й на «Як росло»", doc.Reserve.Return.Gain, hist.Totals.Grown)
	if hist.Totals.Grown >= 0 {
		t.Errorf("гривневий резерв у доларах мав втратити на курсі, а не дати %.2f", hist.Totals.Grown)
	}

	tax := getTax(t, srv.URL, "year="+string(today)[:4])
	same("податкова база — курс дня події", tax.GrossUAH, 4_200)
}

// Гривневий і доларовий фонди поруч. Суми рядків фонду — завжди грн-екв., але
// позначені були валютою сертифіката: спільна собівартість складала «гривню з
// доларом» і валила документ, а в доларовій звітності гривнева сума доларового
// фонду показувалась доларами без перерахунку.
func TestFundsInTwoCurrencies(t *testing.T) {
	srv, st := testServer(t)
	ctx := context.Background()
	today := domain.NewDate(time.Now())
	ago := today.AddDays(-60)
	for _, on := range []domain.Date{ago, today} {
		if err := st.SaveRate(ctx, "USD", 400000, on); err != nil {
			t.Fatal(err)
		}
	}
	fundOp(t, st, ago, domain.FundBuy, 10_000_00)
	if _, err := st.AddFundOp(ctx, domain.FundOp{Date: ago, Fund: "Долар",
		Kind: domain.FundBuy, Qty: 100, Amount: 500_00, Currency: "USD"}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.AddFundOp(ctx, domain.FundOp{Date: today, Fund: "Долар",
		Kind: domain.FundDividend, Amount: 20_00, Tax: 2_00, Currency: "USD"}); err != nil {
		t.Fatal(err)
	}
	for report, rate := range map[string]float64{"UAH": 1, "USD": 40} {
		if err := st.SetSetting(ctx, engine.ReportCurrencyKey, report); err != nil {
			t.Fatal(err)
		}
		_, body := do(t, "GET", srv.URL+"/api/summary", "")
		var doc struct {
			Funds     float64 `json:"funds_uah"`
			FundsCost float64 `json:"funds_cost_uah"`
			Rows      []struct {
				Fund        string  `json:"fund"`
				CostBasis   float64 `json:"cost_basis"`
				MarketValue float64 `json:"market_value"`
				Dividends   float64 `json:"dividends_net"`
				Tax         float64 `json:"dividends_tax"`
			} `json:"funds"`
		}
		if err := json.Unmarshal([]byte(body), &doc); err != nil {
			t.Fatalf("%s: %v: %s", report, err, body)
		}
		if want := 30_000 / rate; math.Abs(doc.FundsCost-want) > 0.01 || math.Abs(doc.Funds-want) > 0.01 {
			t.Errorf("%s: фонди %.2f, собівартість %.2f, а не %.2f", report, doc.Funds, doc.FundsCost, want)
		}
		for _, r := range doc.Rows {
			want, paid, tax := 10_000/rate, 0.0, 0.0
			if r.Fund == "Долар" {
				want, paid, tax = 20_000/rate, 720/rate, 80/rate
			}
			if math.Abs(r.Dividends-paid) > 0.01 || math.Abs(r.Tax-tax) > 0.01 {
				t.Errorf("%s, %s: дивідендів %.2f, податку %.2f, а не %.2f і %.2f", report, r.Fund, r.Dividends, r.Tax, paid, tax)
			}
			if math.Abs(r.CostBasis-want) > 0.01 || math.Abs(r.MarketValue-want) > 0.01 {
				t.Errorf("%s, %s: %.2f / %.2f, а не %.2f", report, r.Fund, r.CostBasis, r.MarketValue, want)
			}
		}
		if len(doc.Rows) != 2 {
			t.Errorf("%s: рядків фондів %d, а не 2", report, len(doc.Rows))
		}
	}
}

// Попросили долар, а курсу ще немає: гривня і примітка, а не 500 і не нулі.
func TestSummaryFallsBackWithoutRate(t *testing.T) {
	srv, st := testServer(t)
	if err := st.SetSetting(context.Background(), engine.ReportCurrencyKey, "USD"); err != nil {
		t.Fatal(err)
	}
	v := summaryOf(t, srv.URL)
	if v.Currency != "UAH" {
		t.Errorf("без курсу мусить лишитись гривня, дістали %q", v.Currency)
	}
	if v.CurrencyNote == "" {
		t.Error("примітка про відсутній курс порожня")
	}
}

// Документ, який іде в добовий знімок, презентер не бачить: BuildStateTasked
// віддає сиру гривню незалежно від валюти звітності.
func TestBuildStateDocStaysInBookCurrency(t *testing.T) {
	srv, st := testServer(t)
	seed(t, st)
	if err := st.SetSetting(context.Background(), engine.ReportCurrencyKey, "USD"); err != nil {
		t.Fatal(err)
	}
	do(t, "POST", srv.URL+"/api/lots",
		`{"isin":"UA4000227748","qty":5,"price_per_bond":"995.00","buy_date":"2026-07-01","channel":"Дія"}`)
	s := New(st, testLogger())
	doc, err := s.BuildStateTasked(context.Background(), goldenNow)
	if err != nil {
		t.Fatal(err)
	}
	if doc.Currency != "UAH" || doc.InvestedUAH != state.UAH(497_500) {
		t.Errorf("сирий документ: %s %v", doc.Currency, doc.InvestedUAH)
	}
}
