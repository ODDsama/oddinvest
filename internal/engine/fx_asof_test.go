package engine

import (
	"testing"

	money "github.com/Rhymond/go-money"

	"github.com/ODDsama/oddinvest/internal/domain"
	"github.com/ODDsama/oddinvest/internal/fx"
)

// Курс дня — остання точка не пізніша за нього; до першої точки береться вона
// сама, бо рух, що випав, лишив би вартість без внеску. Рух у валюті звітності
// курсу не бачить зовсім.
func TestDayRatesPickTheKnownRate(t *testing.T) {
	st := testStore(t)
	for _, r := range []struct {
		cur string
		e4  int64
		on  domain.Date
	}{
		{money.USD, 400000, "2026-03-10"}, {money.USD, 440000, "2026-05-10"},
		{money.EUR, 500000, "2026-03-10"},
	} {
		if err := st.SaveRate(t.Context(), r.cur, r.e4, r.on); err != nil {
			t.Fatal(err)
		}
	}
	e := New(st, testLogger())
	for _, c := range []struct {
		report, cur string
		on          domain.Date
		want        int64
	}{
		{money.UAH, money.USD, "2026-01-05", 4_000_00}, // до першої точки
		{money.UAH, money.USD, "2026-05-09", 4_000_00}, // найближча попередня
		{money.UAH, money.USD, "2026-05-10", 4_400_00},
		{money.USD, money.EUR, "2026-04-01", 125_00}, // крос
		{money.USD, money.USD, "2026-05-10", 100_00},
		{money.USD, "GBP", "2026-05-10", 0}, // курсу немає жодного
	} {
		day, err := e.loadDayRates(t.Context(), c.report, "2026-12-30")
		if err != nil {
			t.Fatal(err)
		}
		if got := day.conv(100_00, c.cur, c.on); got != c.want {
			t.Errorf("100 %s на %s у %s: %d, чекали %d", c.cur, c.on, c.report, got, c.want)
		}
	}
}

// Сума місяця складається у валюті звітності, а документ веде гривню: туди й
// назад вона мусить пройти одним курсом і лишитись собою до цента.
func TestBookedSumSurvivesTheRoundTrip(t *testing.T) {
	day := dayRates{report: money.USD}
	rates := fx.Rates{money.USD: 451048}
	for _, cents := range []int64{780_00, 1, 143_534, -72_617} {
		back, err := fx.FromUAH(day.booked(cents, rates), money.USD, rates)
		if err != nil {
			t.Fatal(err)
		}
		if back.Amount() != cents {
			t.Errorf("%d ц. повернулись як %d", cents, back.Amount())
		}
	}
}
