package api

import (
	"context"
	"strconv"
	"strings"
	"testing"
	"time"

	money "github.com/Rhymond/go-money"

	"github.com/ODDsama/oddinvest/internal/domain"
	"github.com/ODDsama/oddinvest/internal/nbu"
)

// excelSerial — дата як серійний номер Excel (полудень), так її пише
// виписка. Тесту купона потрібна САМЕ сьогоднішня дата: виплату з
// минулою датою Arrived і так вважає прийшлою, і позначка там нічого б
// не перевірила.
func excelSerial(d domain.Date) string {
	t, _ := time.Parse("2006-01-02", string(d)) //nolint:errcheck // дата з domain.NewDate завжди валідна
	days := t.Sub(time.Date(1899, 12, 30, 0, 0, 0, 0, time.UTC)).Hours() / 24
	return strconv.FormatFloat(days+0.5, 'f', -1, 64)
}

// Купон у виписці — позначка «Отримано» на виплаті графіка, а не новий
// грошовий запис: суму й так рахує графік на лоти.
func TestImportCouponMarksPaymentReceived(t *testing.T) {
	srv, st := testServer(t)
	importSince(t, st, "2020-01-01")
	ctx := context.Background()

	const isin = "UA4000238976"
	today := domain.NewDate(time.Now())
	past := today.AddDays(-182)
	if err := st.ReplaceDirectory(ctx, []nbu.Security{{
		Bond: domain.Bond{ISIN: isin, Nominal: money.New(100000, money.UAH),
			RateBP: 1568, Maturity: today.AddDays(365), Descr: "тест"},
		Payments: []domain.Payment{
			{ISIN: isin, PayDate: past, Type: domain.PayCoupon, PerBond: money.New(7840, money.UAH)},
			{ISIN: isin, PayDate: today, Type: domain.PayCoupon, PerBond: money.New(7840, money.UAH)},
		},
	}}, time.Now()); err != nil {
		t.Fatal(err)
	}
	// Два папери в nord тут навмисно: за них платить інша виписка, і в звірку
	// купона з Inzhur вони не йдуть.
	for _, l := range []domain.Lot{{Qty: 1, Channel: "inzhur"}, {Qty: 2, Channel: "nord"}} {
		l.ISIN, l.PricePerBond, l.BuyDate = isin, money.New(105480, money.UAH), today.AddDays(-200)
		if _, err := st.AddLot(ctx, l); err != nil {
			t.Fatal(err)
		}
	}

	type result struct {
		New      int `json:"new"`
		Imported int `json:"imported"`
		Rows     []struct {
			Kind     string `json:"kind"`
			Fund     string `json:"fund"`
			Date     string `json:"date"`
			Exists   bool   `json:"exists"`
			Conflict string `json:"conflict"`
		} `json:"rows"`
		Skipped []struct {
			Reason string `json:"reason"`
		} `json:"skipped"`
	}
	post := func(dry bool, rows ...[]string) result {
		t.Helper()
		url := srv.URL + "/api/import"
		if dry {
			url += "?dry=1"
		}
		sheet := append([][]string{{"Дата", "Тип операції", "Вид цінного паперу", "Дебет", "Кредит"}}, rows...)
		resp, body := postXLSX(t, url, sheet)
		if resp.StatusCode != 200 {
			t.Fatalf("імпорт: %d %s", resp.StatusCode, body)
		}
		var out result
		mustJSON(t, body, &out)
		return out
	}
	received := func() bool {
		t.Helper()
		m, err := st.PaymentStatuses(ctx)
		if err != nil {
			t.Fatal(err)
		}
		return m[isin+"|"+string(today)] == domain.StatusReceived
	}
	coupon := func(d domain.Date, amount string) []string {
		return []string{excelSerial(d), "Нарахування купону", "ОВДП " + isin, amount, ""}
	}

	// Перегляд: сьогоднішній купон новий, минулий уже зарахований графіком.
	pre := post(true, coupon(today, "78.4"), coupon(past, "78.4"))
	if pre.New != 1 || len(pre.Rows) != 2 {
		t.Fatalf("перегляд: %+v", pre)
	}
	for _, r := range pre.Rows {
		if r.Kind != "coupon" || r.Fund != isin || r.Conflict != "" {
			t.Errorf("рядок купона: %+v", r)
		}
		if r.Exists != (r.Date != string(today)) {
			t.Errorf("«вже є» лише для минулого купона: %+v", r)
		}
	}
	if received() {
		t.Fatal("перегляд не мав ставити позначку")
	}

	if got := post(false, coupon(today, "78.4")); got.Imported != 1 || !received() {
		t.Fatalf("імпорт мав позначити виплату отриманою: %+v", got)
	}
	// Справжній імпорт пересунув водяний знак на сьогодні; повертаємо, щоб
	// рядки з минулими датами нижче взагалі розглядались.
	importSince(t, st, "2020-01-01")
	if again := post(true, coupon(today, "78.4")); again.New != 0 || !again.Rows[0].Exists {
		t.Errorf("повтор мав бути «вже є»: %+v", again)
	}

	// Сума не та, що графік дає на лоти брокера, — рядок лишається, але з
	// приміткою, і «вже є» з нього не зникає.
	if bad := post(true, coupon(today, "156.8")); len(bad.Rows) != 1 || !bad.Rows[0].Exists ||
		!strings.Contains(bad.Rows[0].Conflict, "на лоти в «inzhur» дає 78,40") {
		t.Errorf("розбіжність із графіком мала бути названа: %+v", bad)
	}
	// Другий папір приносить цей самий файл — тепер та сама сума правильна.
	buy := []string{excelSerial(today.AddDays(-100)), "Купівля 1 облігацій", "ОВДП " + isin, "", "1050"}
	if both := post(true, buy, coupon(today, "156.8")); len(both.Rows) != 2 || both.Rows[1].Conflict != "" {
		t.Errorf("лот із цього ж файлу мав рахуватись: %+v", both)
	}
	// Дата, біля якої в графіку купона немає, — пропуск із причиною.
	if lost := post(true, coupon(today.AddDays(-60), "78.4")); len(lost.Rows) != 0 ||
		len(lost.Skipped) != 1 || !strings.Contains(lost.Skipped[0].Reason, "графіку") {
		t.Errorf("купон без виплати в графіку мав піти в пропуски: %+v", lost)
	}
}

// Купон зараховано раніше за графік і того ж дня перевкладено, а виписку внесли
// згодом: гроші лягають днем із виписки. Днем імпорту вони стояли б пізніше за
// покупку, і «Дохід чекає» показував би їх завжди.
func TestImportEarlyCouponKeepsStatementDay(t *testing.T) {
	srv, st := testServer(t)
	importSince(t, st, "2020-01-01")
	ctx := context.Background()
	const isin = "UA4000238976"
	today := domain.NewDate(time.Now())
	paid, due := today.AddDays(-2), today.AddDays(3)
	if err := st.ReplaceDirectory(ctx, []nbu.Security{{
		Bond:     domain.Bond{ISIN: isin, Nominal: money.New(100000, money.UAH), RateBP: 1568, Maturity: today.AddDays(365), Descr: "тест"},
		Payments: []domain.Payment{{ISIN: isin, PayDate: due, Type: domain.PayCoupon, PerBond: money.New(7840, money.UAH)}},
	}}, time.Now()); err != nil {
		t.Fatal(err)
	}
	if _, err := st.AddLot(ctx, domain.Lot{ISIN: isin, Qty: 20, Channel: "inzhur", PricePerBond: money.New(100000, money.UAH), BuyDate: today.AddDays(-100)}); err != nil {
		t.Fatal(err)
	}
	resp, body := postXLSX(t, srv.URL+"/api/import", [][]string{
		{"Дата", "Тип операції", "Вид цінного паперу", "Дебет", "Кредит"},
		{excelSerial(paid), "Нарахування купону", "ОВДП " + isin, "1568", ""},
		{excelSerial(paid), "Купівля 1 облігацій", "ОВДП " + isin, "", "1010"},
	})
	if resp.StatusCode != 200 {
		t.Fatalf("імпорт: %d %s", resp.StatusCode, body)
	}
	days, err := st.PaymentMarkDays(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if got := days[isin+"|"+string(due)]; got != paid {
		t.Errorf("гроші датовано %s, а у виписці %s", got, paid)
	}
	// Докуплений того ж дня папір цього купона не отримав: двадцять паперів, а не
	// двадцять один, — і звірка з випискою сходиться.
	importSince(t, st, "2020-01-01")
	if resp, body = postXLSX(t, srv.URL+"/api/import?dry=1", [][]string{
		{"Дата", "Тип операції", "Вид цінного паперу", "Дебет", "Кредит"},
		{excelSerial(paid), "Нарахування купону", "ОВДП " + isin, "1568", ""},
	}); resp.StatusCode != 200 || strings.Contains(body, "перевір лоти") {
		t.Errorf("повтор: %d %s", resp.StatusCode, body)
	}
	if err := st.ClearPaymentStatus(ctx, isin, due); err != nil {
		t.Fatal(err)
	}
	if resp, body = postXLSX(t, srv.URL+"/api/import?dry=1", [][]string{
		{"Дата", "Тип операції", "Вид цінного паперу", "Дебет", "Кредит"},
		{excelSerial(paid), "Нарахування купону", "ОВДП " + isin, "1568", ""},
	}); resp.StatusCode != 200 || strings.Contains(body, "перевір лоти") {
		t.Errorf("ще не відмічений: %d %s", resp.StatusCode, body)
	}
}
