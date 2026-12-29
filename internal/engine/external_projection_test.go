package engine

import (
	"context"
	"math"
	"testing"
	"time"

	money "github.com/Rhymond/go-money"

	"github.com/ODDsama/oddinvest/internal/domain"
	"github.com/ODDsama/oddinvest/internal/nbu"
	"github.com/ODDsama/oddinvest/internal/state"
)

// ОЗДП стоїть у рукаві за ціною, а гаситься за номіналом: із замкненого
// виходить лише ціна, решта — дохід. Інакше погашення зʼїдало б тіло
// сусіднього доларового паперу. Сам ОВДП виходить цілком.
func TestProjectionSplitsExternalRedemption(t *testing.T) {
	const xs, ua = "XS2895055981", "UA4000237432"
	body := func(isin string) domain.CashflowItem {
		return domain.CashflowItem{Date: "2027-03-01", ISIN: isin, Type: domain.PayRedemption,
			Amount: money.New(100000, money.USD)}
	}
	f := newSleeveFactory(projectionInput{
		Today: "2027-01-10", Settings: &state.SettingsDoc{},
		Cashflow:  []domain.CashflowItem{body(xs), body(ua)},
		ParByISIN: map[string]float64{xs: 0.7},
	})
	if got := f.redeem[money.USD][2]; math.Abs(got-1700) > 0.01 {
		t.Errorf("із замкненого вийшло %.2f, чекали 700 + 1000", got)
	}
	if got := f.coupon[money.USD][2]; math.Abs(got-300) > 0.01 {
		t.Errorf("знижка доходом: %.2f, чекали 300", got)
	}
}

// ОЗДП, куплена зі знижкою, не задає ставки новим доларам — ні в рядку «якщо
// дохідність збережеться», ні в звичайному прогнозі, коли свіжого аукціону
// немає. Показана дохідність портфеля при цьому лишається з нею.
func TestExternalBondDoesNotSetReinvestRate(t *testing.T) {
	ctx := context.Background()
	st := testStore(t)
	e := New(st, testLogger())
	today := domain.NewDate(time.Now())
	mat := today.AddMonths(24)
	bond := func(isin, cur string, rateBP int64) nbu.Security {
		pay := func(m int, typ domain.PayType, v int64) domain.Payment {
			return domain.Payment{ISIN: isin, PayDate: today.AddMonths(m), Type: typ, PerBond: money.New(v, cur)}
		}
		return nbu.Security{Bond: domain.Bond{ISIN: isin, Nominal: money.New(1000_00, cur), RateBP: rateBP, Maturity: mat},
			Payments: []domain.Payment{pay(12, domain.PayCoupon, rateBP*10), pay(24, domain.PayCoupon, rateBP*10),
				pay(24, domain.PayRedemption, 1000_00)}}
	}
	const xs, usd, uah = "XS2895055981", "UA4000000002", "UA4000000001"
	if err := st.ReplaceDirectory(ctx, []nbu.Security{bond(xs, money.USD, 450), bond(usd, money.USD, 400),
		bond(uah, money.UAH, 1600)}, time.Now()); err != nil {
		t.Fatal(err)
	}
	if err := st.SaveRate(ctx, money.USD, 40_0000, today); err != nil {
		t.Fatal(err)
	}
	for k, v := range map[string]string{"goal_amount": "2000000", "goal_currency": "UAH", "goal_date": string(today.AddMonths(60))} {
		if err := st.SetSetting(ctx, k, v); err != nil {
			t.Fatal(err)
		}
	}
	buy := func(isin, cur string, qty, price int64) {
		t.Helper()
		if _, err := st.AddLot(ctx, domain.Lot{ISIN: isin, Qty: qty, PricePerBond: money.New(price, cur),
			Fee: money.New(0, cur), BuyDate: today, Channel: "nord"}); err != nil {
			t.Fatal(err)
		}
	}
	check := func(when, source string) {
		t.Helper()
		doc := mustState(t, e)
		if y := doc.PortfolioYield[money.USD]; y < 10 {
			t.Fatalf("%s: дохідність доларових паперів %.2f %% — знижки ОЗДП у ній немає", when, y)
		}
		if doc.Forecast.Hold == nil {
			t.Fatalf("%s: рядка «якщо збережеться» немає", when)
		}
		for key, row := range map[string]state.ForecastRow{"збережеться": *doc.Forecast.Hold, "прогноз": doc.Forecast.Rows[1]} {
			for _, c := range row.ByCurrency {
				if c.Currency == money.USD && (c.RateSource != source || math.Abs(c.RatePct-4) > 0.05) {
					t.Errorf("%s, %s: долар під %.2f %% (%s), чекали 4 %% (%s)", when, key, c.RatePct, c.RateSource, source)
				}
			}
		}
	}
	buy(uah, money.UAH, 10, 1000_00)
	buy(xs, money.USD, 5_000, 780_00)
	check("сама ОЗДП", rateFromDirectory)
	buy(usd, money.USD, 1, 1000_00)
	check("поруч доларова ОВДП", rateFromPortfolio)
}
