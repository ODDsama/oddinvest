package api

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/ODDsama/oddinvest/internal/domain"
	"github.com/ODDsama/oddinvest/internal/engine"
)

// Виручка продажу — не «дохід без діла».
//
// Продаж паперу на 50 000 без нових покупок того місяця доти давав у
// «Підсумку місяця» 50 000 доходу без діла: плюсовий рядок кошика покупок
// перевертався в покупку з мінусом, а IdleIncome читав її як надходження.
func TestPeriodIdleIgnoresSaleProceeds(t *testing.T) {
	rows := []engine.FlowEvent{
		{Date: "2026-08-05", Kind: engine.FlowIncome, Amount: 1_000_00},    // купон
		{Date: "2026-08-20", Kind: engine.FlowPurchase, Amount: 50_000_00}, // продаж
		{Date: "2026-08-25", Kind: engine.FlowPurchase, Amount: -400_00},   // покупка
	}
	income, buys := idleInputs(rows)
	if got := domain.IdleIncome(income, buys); got != 600_00 {
		t.Errorf("дохід без діла %d, чекали 600,00 (купон 1 000 − покупка 400)", got)
	}
}

// Конвертація фонду — продаж і купівля одного дня — не з'їдає доходу без
// діла: переставлені між фондами гроші вже були вкладені.
func TestPeriodIdleNetsFundConversion(t *testing.T) {
	rows := []engine.FlowEvent{
		{Date: "2026-08-05", Kind: engine.FlowIncome, Amount: 1_000_00},
		{Date: "2026-08-20", Kind: engine.FlowPurchase, Amount: 7_152_00},  // продаж-нога
		{Date: "2026-08-20", Kind: engine.FlowPurchase, Amount: -7_152_00}, // купівля-нога
	}
	income, buys := idleInputs(rows)
	if got := domain.IdleIncome(income, buys); got != 1_000_00 {
		t.Errorf("дохід без діла %d, чекали 1 000,00 — конвертація грошей не витрачає", got)
	}
}

// Купон, на який відкрито вклад резерву, у діло пішов; готівка, покладена під
// матрац, — ні. Лот, переведений у резерв того ж дня, що й покупка, її не гасить.
// Тіло купленого за резерв, що вернулось у резерв, не чекає — і купона, який чекає
// далі, не з'їдає, хоч би як вернулось: готівкою чи новим вкладом резерву.
func TestPeriodIdleCountsReservePurchases(t *testing.T) {
	coupon := engine.FlowEvent{Date: "2026-08-05", Kind: engine.FlowIncome, Amount: 1_000_00}
	for name, c := range map[string]struct {
		rows []engine.FlowEvent
		want int64
	}{
		"вклад":   {[]engine.FlowEvent{{Kind: engine.FlowOutside, Amount: 700_00, Bought: true}}, 300_00},
		"готівка": {[]engine.FlowEvent{{Kind: engine.FlowOutside, Amount: 700_00}}, 1_000_00},
		"переведення й покупка": {[]engine.FlowEvent{{Kind: engine.FlowMoved, Amount: 5_000_00},
			{Kind: engine.FlowOutside, Amount: 5_000_00}, {Kind: engine.FlowPurchase, Amount: -400_00}}, 600_00},
		"тіло вернулось": {[]engine.FlowEvent{{Kind: engine.FlowIncome, Amount: 5_000_00, Returned: 5_000_00},
			{Kind: engine.FlowOutside, Amount: 5_000_00, Returned: 5_000_00}}, 1_000_00},
		"тіло вернулось вкладом": {[]engine.FlowEvent{{Kind: engine.FlowIncome, Amount: 5_000_00, Returned: 5_000_00},
			{Kind: engine.FlowOutside, Amount: 5_700_00, Returned: 5_000_00, Bought: true}}, 300_00},
		"продане вернулось, а куплено за купон": {[]engine.FlowEvent{{Kind: engine.FlowPurchase, Amount: 5_000_00, Returned: 5_000_00},
			{Kind: engine.FlowOutside, Amount: 5_000_00, Returned: 5_000_00}, {Kind: engine.FlowPurchase, Amount: -400_00}}, 600_00},
	} {
		rows := []engine.FlowEvent{coupon}
		for _, r := range c.rows {
			r.Date = "2026-08-20"
			rows = append(rows, r)
		}
		income, buys := idleInputs(rows)
		if got := domain.IdleIncome(income, buys); got != c.want {
			t.Errorf("%s: дохід без діла %d, чекали %d", name, got, c.want)
		}
	}
}

// «Місяць» і «Рік» називають те саме число: купон 1 000, вклад резерву на 700.
// Проданий того ж місяця сертифікат числа не змінює: це вихід, а не дохід.
func TestIdleSameInPeriodAndYear(t *testing.T) {
	srv, st := testServer(t)
	ctx := context.Background()
	month := string(lastClosedMonth(domain.NewDate(time.Now())))[:7]
	on := func(day string) domain.Date { return domain.Date(month + "-" + day) }
	if _, err := st.AddFundOp(ctx, domain.FundOp{Date: on("05"), Fund: "Тест",
		Kind: domain.FundDividend, Amount: 1_000_00, Currency: "UAH"}); err != nil {
		t.Fatal(err)
	}
	// Куплений торік, щоб у цей рік потрапив лише продаж.
	fundOp(t, st, on("01").AddMonths(-13), domain.FundBuy, 5_000_00)
	fundOp(t, st, on("20"), domain.FundSell, 2_000_00)
	if _, err := st.AddTermDeposit(ctx, domain.Deposit{Bank: "ПРУТ", Currency: "UAH", Principal: 700_00,
		RateBP: 1200, OpenDate: on("10"), MaturityDate: on("10").AddMonths(12), Payout: domain.PayoutEnd, IsReserve: true}); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"/api/period?month=" + month, "/api/year?year=" + month[:4]} {
		var got struct {
			Idle float64 `json:"idle_uah"`
		}
		_, body := do(t, "GET", srv.URL+path, "")
		if err := json.Unmarshal([]byte(body), &got); err != nil {
			t.Fatalf("%s: %v: %s", path, err, body)
		}
		if got.Idle != 300 {
			t.Errorf("%s: без діла %v, чекали 300", path, got.Idle)
		}
	}
}
