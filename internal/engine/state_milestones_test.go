package engine

import (
	"testing"

	money "github.com/Rhymond/go-money"

	"github.com/ODDsama/oddinvest/internal/fx"
	"github.com/ODDsama/oddinvest/internal/state"
	"github.com/ODDsama/oddinvest/internal/store"
)

// Рубіж — точка на кривій мети: названий її сумою й датою, він мусить
// дати ТІ САМІ числа. Друга модель дала б рубіж, досягнутий пізніше за
// мету, яка за ним стоїть.
func TestMilestoneMatchesGoalModel(t *testing.T) {
	in := forecastInput(t, goalSettings("", "2030-07-15"))
	in.ActualMonthly = 5_000
	in.Milestones = []store.CapitalMilestone{
		{ID: 1, Amount: 500_000_00, Currency: money.UAH, DueDate: "2030-07-15"},
	}
	out := buildProjection(in)
	m := out.Milestones[0]
	for _, r := range out.Forecast.Rows {
		switch r.Key {
		case "realistic":
			if m.RequiredMonthly != r.RequiredTotalMonthly {
				t.Errorf("треба %v, а в мети %v", m.RequiredMonthly, r.RequiredTotalMonthly)
			}
		case "actual":
			if m.ActualMonths != r.GoalMonths || m.ActualDate != r.GoalDate {
				t.Errorf("за фактом %d (%s), а в мети %d (%s)",
					m.ActualMonths, m.ActualDate, r.GoalMonths, r.GoalDate)
			}
			if m.Behind != (r.GoalMonths == 0 || r.GoalMonths > 48) {
				t.Errorf("behind=%v при %d міс. із 48", m.Behind, r.GoalMonths)
			}
		}
	}
}

func TestMilestoneStates(t *testing.T) {
	in := forecastInput(t, &state.SettingsDoc{}) // мети немає — рубежі рахуються однак
	in.Rates = fx.Rates{money.USD: 40_0000}
	in.Milestones = []store.CapitalMilestone{
		{ID: 1, Amount: 50_000_00, Currency: money.UAH, DueDate: "2026-12-31"},
		{ID: 2, Amount: 5_000_00, Currency: money.USD},
		{ID: 3, Amount: 900_000_00, Currency: money.UAH, DueDate: "2026-01-01"},
		{ID: 4, Amount: 5_000_00, Currency: money.EUR},
	}
	got := buildProjection(in).Milestones
	if len(got) != 4 {
		t.Fatalf("рядків %d", len(got))
	}
	if m := got[0]; !m.Reached || m.DonePct != 100 || m.Behind {
		t.Errorf("100 тис. портфеля вже за рубежем у 50: %+v", m)
	}
	// $5 000 × 40 = 200 000 ₴, маємо 100 000 — рівно половина.
	if m := got[1]; m.AmountUAH.Major() != 200_000 || m.DonePct != 50 || m.PlanMonths <= 0 ||
		m.Behind || !m.RequiredMonthly.IsZero() {
		t.Errorf("доларовий без дати: %+v", m)
	}
	if m := got[2]; !m.Behind || m.MonthsLeft != 0 || !m.RequiredMonthly.IsZero() {
		t.Errorf("дата минула, а капіталу немає — прострочено: %+v", m)
	}
	if m := got[3]; !m.AmountUAH.IsZero() || m.Reached || m.Behind {
		t.Errorf("без курсу нема з чим порівнювати: %+v", m)
	}
}
