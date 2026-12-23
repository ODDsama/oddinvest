package engine

import (
	"context"
	"log/slog"
	"testing"
	"time"

	money "github.com/Rhymond/go-money"

	"github.com/ODDsama/oddinvest/internal/domain"
	"github.com/ODDsama/oddinvest/internal/nbu"
	"github.com/ODDsama/oddinvest/internal/store"
)

// Місяці, пораховані руками: тіло не є доходом, вклад подушки не є
// зарплатою, поточний місяць не входить, а папір платить лише у свої місяці.
func TestSalary(t *testing.T) {
	ctx := context.Background()
	st := testStore(t)
	now := time.Date(2026, 12, 17, 12, 0, 0, 0, time.UTC)
	pay := func(isin, date string, typ domain.PayType, minor int64) domain.Payment {
		return domain.Payment{ISIN: isin, PayDate: domain.Date(date), Type: typ, PerBond: money.New(minor, money.UAH)}
	}
	const own, free, zero = "UA4000000001", "UA4000000002", "UA4000000003"
	bond := func(isin, maturity string) domain.Bond {
		return domain.Bond{ISIN: isin, Nominal: money.New(100_000, money.UAH), RateBP: 1600,
			Maturity: domain.Date(maturity)}
	}
	if err := st.ReplaceDirectory(ctx, []nbu.Security{
		{Bond: bond(own, "2027-09-15"), Payments: []domain.Payment{
			pay(own, "2026-12-20", domain.PayCoupon, 8_000), // ще цього місяця
			pay(own, "2027-03-17", domain.PayCoupon, 8_000),
			pay(own, "2027-09-15", domain.PayCoupon, 8_000),
			pay(own, "2027-09-15", domain.PayRedemption, 100_000)}},
		{Bond: bond(free, "2028-12-06"), Payments: []domain.Payment{
			pay(free, "2027-06-09", domain.PayCoupon, 7_500),
			pay(free, "2027-12-08", domain.PayCoupon, 7_500),
			pay(free, "2028-06-07", domain.PayCoupon, 7_500), // за межею року
			pay(free, "2028-12-06", domain.PayRedemption, 100_000)}},
		{Bond: bond(zero, "2028-12-06"), Payments: []domain.Payment{
			pay(zero, "2028-12-06", domain.PayRedemption, 100_000)}},
	}, now); err != nil {
		t.Fatal(err)
	}
	must := func(_ int64, err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(st.AddLot(ctx, domain.Lot{ISIN: own, Qty: 10, PricePerBond: money.New(99_500, money.UAH),
		BuyDate: "2026-11-01", Channel: "mono"}))
	// Відсотки вкладу подушки повертаються в подушку.
	must(st.AddTermDeposit(ctx, domain.Deposit{Bank: "ПУМБ", Currency: money.UAH, Principal: 5_000_000,
		RateBP: 1500, OpenDate: "2026-11-01", MaturityDate: "2027-05-01", Payout: domain.PayoutEnd, IsReserve: true}))
	if err := st.SetSetting(ctx, "monthly_expenses", "20000"); err != nil {
		t.Fatal(err)
	}

	doc, err := New(st, slog.New(slog.DiscardHandler)).Salary(ctx, now)
	if err != nil {
		t.Fatal(err)
	}
	if len(doc.Months) != 12 || doc.Months[0].Month != "2027-01" || doc.Months[11].Month != "2027-12" {
		t.Fatalf("рік мав початись із січня: %+v", doc.Months)
	}
	near(t, "витрати", doc.ExpensesUAH.Major(), 20_000)
	for i, m := range doc.Months {
		income, principal := 0.0, 0.0
		switch m.Month {
		case "2027-03":
			income = 800
		case "2027-09":
			income, principal = 800, 10_000
		}
		near(t, m.Month+" дохід", doc.Months[i].IncomeUAH.Major(), income)
		near(t, m.Month+" тіло", m.PrincipalUAH.Major(), principal)
	}
	if it := doc.Months[2].Items; len(it) != 1 || it[0].Label != own || it[0].Estimate {
		t.Errorf("березень: %+v", it)
	}

	papers := map[string]SalaryPaper{}
	for _, p := range doc.Papers {
		papers[p.Label] = p
	}
	if _, ok := papers[zero]; ok {
		t.Error("безкупонний папір жодного місяця не закриває")
	}
	p, ok := papers[free]
	if !ok || doc.Batch != 100 {
		t.Fatalf("папір, якого немає в портфелі, мав бути в переліку: %+v", doc.Papers)
	}
	for i, v := range p.PaysUAH {
		want := 0.0
		if i == 5 || i == 11 {
			want = 7_500
		}
		near(t, doc.Months[i].Month+" купон партії", v.Major(), want)
	}
	if c := p.CostUAH.Major(); c < 100_000 || c > 108_000 {
		t.Errorf("партія коштує %.2f, чекали номінал із НКД", c)
	}
}

// Фонд платить щомісяця рівно частку ставки після податку; той, що докуповує
// сам, у переліку не стоїть.
func TestSalaryFunds(t *testing.T) {
	src := &sources{
		fundOps: []domain.FundOp{
			{ID: 1, Fund: "REIT", Kind: domain.FundBuy, Qty: 50, Amount: 50_000, Date: "2026-11-01", Currency: money.UAH},
			{ID: 2, Fund: "DRIP", Kind: domain.FundBuy, Qty: 50, Amount: 50_000, Date: "2026-11-01", Currency: money.UAH},
		},
	}
	src.fundRefs = map[string]store.Fund{}
	for name, kind := range map[string]string{"REIT": store.FundDistributing, "DRIP": store.FundReinvesting} {
		src.fundRefs[name] = store.Fund{Name: name, Currency: money.UAH, Kind: kind,
			ExpectedYieldBP: 1200, IncomeTaxBP: 2000, PayoutDay: 10}
	}
	got := salaryFundPays(src, "2026-12-17")
	if len(got) != 1 {
		t.Fatalf("чекали лише REIT: %v", got)
	}
	// 100 × 10 ₴ = 1000 ₴; 12% − 20% податку = 9,6% → 8 ₴ на місяць.
	for m, v := range got["REIT"] {
		if v != 800 {
			t.Errorf("місяць %d: %d коп., чекали 800", m, v)
		}
	}
}
