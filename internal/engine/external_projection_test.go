package engine

import (
	"math"
	"testing"

	money "github.com/Rhymond/go-money"

	"github.com/ODDsama/oddinvest/internal/domain"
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
