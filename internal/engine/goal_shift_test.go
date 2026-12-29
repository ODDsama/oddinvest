package engine

import (
	"testing"

	money "github.com/Rhymond/go-money"

	"github.com/ODDsama/oddinvest/internal/domain"
	"github.com/ODDsama/oddinvest/internal/fx"
	"github.com/ODDsama/oddinvest/internal/state"
	"github.com/ODDsama/oddinvest/internal/store"
)

func shiftInput(t *testing.T) projectionInput {
	t.Helper()
	in := forecastInput(t, goalSettings("", "2036-07-15"))
	*in.Settings.GoalAmountUAH = 2_000_000
	in.Settings.GoalCurrency = money.USD
	in.Rates = fx.Rates{money.USD: 40_0000}
	in.ActualMonthly = 8_000
	in.MarketRateByCur = map[string]marketRate{money.UAH: {Pct: 16}}
	return in
}

// snapOf — запис, який добова джоба зробила б на цьому вході: через
// справжні проєкцію й SnapshotOf, а не складений руками.
func snapOf(t *testing.T, in projectionInput) store.Snapshot {
	t.Helper()
	sn := store.SnapshotOf(in.Today, &state.Doc{Forecast: buildProjection(in).Forecast})
	if sn.FCGoalYM <= store.GoalReached {
		t.Fatalf("на цьому вході мала бути дата, а не %d", sn.FCGoalYM)
	}
	return sn
}

// Дата в записі й дата, яку рахує порівняння, — одне число. Розійшлись би —
// кожен зсув ніс би сталу похибку, і виглядала б вона як «капітал».
func TestGoalShiftSameDayIsZero(t *testing.T) {
	in := shiftInput(t)
	sn := snapOf(t, in)
	now := goalYM(in)
	if now != sn.FCGoalYM {
		t.Fatalf("порівняння каже %d, а запис %d", now, sn.FCGoalYM)
	}
	if st := goalShiftSteps(in, now, sn, in.Rates); st == nil || *st != (GoalShiftSteps{}) {
		t.Errorf("нічого не змінилось, а кроки %+v", st)
	}
}

// Змінено один вхід — говорить лише його причина, і вона дорівнює зсуву.
func TestGoalShiftNamesTheCause(t *testing.T) {
	old := shiftInput(t)
	sn := snapOf(t, old)
	sum := func(s GoalShiftSteps) int { return s.Pace + s.Rate + s.Deval + s.FX + s.Goal + s.Capital }

	for _, c := range []struct {
		name   string
		change func(*projectionInput)
		pick   func(GoalShiftSteps) int
		sooner bool
	}{
		{"темп", func(in *projectionInput) { in.ActualMonthly = 14_000 },
			func(s GoalShiftSteps) int { return s.Pace }, true},
		{"ставка", func(in *projectionInput) { in.MarketRateByCur = map[string]marketRate{money.UAH: {Pct: 25}} },
			func(s GoalShiftSteps) int { return s.Rate }, true},
		{"припущення про ставку", func(in *projectionInput) { v := 14.0; in.Settings.TerminalRatePct = &v },
			func(s GoalShiftSteps) int { return s.Rate }, true},
		{"знецінення", func(in *projectionInput) { in.Deval = 10 },
			func(s GoalShiftSteps) int { return s.Deval }, false},
		// Мета доларова: курс виріс — гривневе число мети виросло з ним.
		{"курс", func(in *projectionInput) {
			in.Rates = fx.Rates{money.USD: 50_0000}
			v := 2_500_000.0
			in.Settings.GoalAmountUAH = &v
		}, func(s GoalShiftSteps) int { return s.FX }, false},
		{"мета", func(in *projectionInput) { v := 3_000_000.0; in.Settings.GoalAmountUAH = &v },
			func(s GoalShiftSteps) int { return s.Goal }, false},
		{"капітал", func(in *projectionInput) {
			in.AccumByCur = map[string][]domain.Accum{money.UAH: {{Value0: 400_000, Cost0: 400_000, RatePct: 16}}}
		}, func(s GoalShiftSteps) int { return s.Capital }, true},
	} {
		in := shiftInput(t)
		c.change(&in)
		goalBefore := *in.Settings.GoalAmountUAH
		now := goalYM(in)
		total, ok := ymDiff(now, sn.FCGoalYM)
		if !ok || total == 0 {
			t.Fatalf("%s: зсуву немає (%d проти %d) — нема чого пояснювати", c.name, now, sn.FCGoalYM)
		}
		st := goalShiftSteps(in, now, sn, old.Rates)
		if st == nil {
			t.Fatalf("%s: кроків немає", c.name)
		}
		if sum(*st) != total || c.pick(*st) != total {
			t.Errorf("%s: зсув %d, а кроки %+v", c.name, total, *st)
		}
		if (total < 0) != c.sooner {
			t.Errorf("%s: зсув %d не в той бік", c.name, total)
		}
		if *in.Settings.GoalAmountUAH != goalBefore {
			t.Errorf("%s: розклад переписав налаштування документа", c.name)
		}
	}
}

func TestGoalShiftWindows(t *testing.T) {
	today := domain.Date("2026-12-17")
	keys := func(dates ...domain.Date) map[string]domain.Date {
		out := map[string]domain.Date{}
		for _, w := range shiftWindows(dates, today) {
			out[w.key] = dates[w.i]
		}
		return out
	}
	for _, c := range []struct {
		name  string
		dates []domain.Date
		want  map[string]domain.Date
	}{
		{"порожньо", nil, map[string]domain.Date{}},
		{"учора почали", []domain.Date{"2026-12-16"}, map[string]domain.Date{}},
		{"два тижні", []domain.Date{"2026-12-03", "2026-12-16"}, map[string]domain.Date{"start": "2026-12-03"}},
		{"сервіс лежав", []domain.Date{"2026-11-10", "2026-11-18"}, map[string]domain.Date{"month": "2026-11-10"}},
		{"квартал, року ще немає", []domain.Date{"2026-08-01", "2026-09-17", "2026-11-17"},
			map[string]domain.Date{"month": "2026-11-17", "quarter": "2026-09-17", "start": "2026-08-01"}},
	} {
		got := keys(c.dates...)
		if len(got) != len(c.want) {
			t.Errorf("%s: %v, чекали %v", c.name, got, c.want)
			continue
		}
		for k, v := range c.want {
			if got[k] != v {
				t.Errorf("%s: %s = %s, чекали %s", c.name, k, got[k], v)
			}
		}
	}
}

// «Ніколи» й «вже» — не дати: віднімати їх від місяця не можна.
func TestGoalShiftWithoutDates(t *testing.T) {
	for _, p := range [][2]int64{{store.GoalNever, 203401}, {203401, store.GoalNever}, {store.GoalReached, 203401}} {
		if shiftOf(p[0], p[1]) != nil {
			t.Errorf("зсув %d проти %d мав бути порожній", p[0], p[1])
		}
	}
	if d := shiftOf(203402, 203311); d == nil || *d != 3 {
		t.Errorf("листопад → лютий: %v, а має бути 3", d)
	}
}

// У добовий знімок лягає «Треба» — уся сума з нуля, та сама, що на екрані, а
// не нестача понад план. Без мети питання немає, і нулем воно не стає.
func TestSnapshotRecordsMonthNeed(t *testing.T) {
	in := mixedInput(t)
	in.PlanFlows = []store.PlanFlow{{ID: 1, Name: "Зарплата", Kind: "income", Cadence: "month",
		Amount: 2_000_00, Currency: money.UAH, FromDate: "2026-07-01", InvestBP: 10000}}
	doc := &state.Doc{Forecast: buildProjection(in).Forecast}
	need := doc.Forecast.Rows[1].RequiredTotalMonthly
	if need.Minor() <= doc.Forecast.ContribPlan.Minor() {
		t.Fatalf("треба %v, а бракує %v — план нічого не дав, тест нічого не перевіряє", need, doc.Forecast.ContribPlan)
	}
	if got := store.SnapshotOf(in.Today, doc).MonthNeedUAH; got != need.Minor() {
		t.Errorf("записано %d, а треба %d", got, need.Minor())
	}
	if got := store.SnapshotOf(in.Today, &state.Doc{}).MonthNeedUAH; got != -1 {
		t.Errorf("без мети записано %d", got)
	}
}
