package engine

import (
	"math"
	"testing"

	money "github.com/Rhymond/go-money"

	"github.com/ODDsama/oddinvest/internal/domain"
	"github.com/ODDsama/oddinvest/internal/fx"
	"github.com/ODDsama/oddinvest/internal/state"
)

func uahOf(v float64) state.Money { return state.Major(v, money.UAH) }

// balancerDoc — 100 000 ₴ у видах (ОВДП 40, фонди 60) з ціллю 60/40, план
// місяця 30 000 ₴, з яких 3 000 — витрати, 5 000 — резерв, 2 000 — ціль.
func balancerDoc(level *float64) *state.Doc {
	d := &state.Doc{
		CapitalUAH: uahOf(100_000),
		Settings:   &state.SettingsDoc{SplitLevelPct: level},
		MonthPlan: &state.MonthPlan{Month: "2026-12", IncomeUAH: uahOf(25_000), ExtraUAH: uahOf(5_000),
			ExpenseUAH: uahOf(3_000), PlanUAH: uahOf(27_000)},
		Reserve: &state.Reserve{FillMonthUAH: uahOf(5_000)},
		Goals: []state.Goal{
			{Name: "Авто", FillMonthUAH: uahOf(2_000), ShortMonthUAH: uahOf(700)},
			{Name: "Закрита", DoneDate: "2026-01-01", FillMonthUAH: uahOf(9_000)},
		},
		Rebalance: []state.RebalanceRow{
			{Dimension: "kind", Key: "bonds", TargetPct: 60, CurrentPct: 40, CurrentUAH: uahOf(40_000), Feasible: true},
			{Dimension: "kind", Key: "funds", TargetPct: 40, CurrentPct: 60, CurrentUAH: uahOf(60_000), Feasible: true},
		},
	}
	return d
}

func splitItems() []monthItem {
	return []monthItem{
		{Ref: "flow:1", Name: "Зарплата", UAH: 25_000, GrossUAH: 50_000},
		{Ref: "receipt:2", Name: "Премія", UAH: 5_000, GrossUAH: 5_000, Extra: true},
		{Ref: "flow:3", Name: "Оренда", UAH: -3_000, Expense: true},
	}
}

// Повзунок: на краях — рівно одна з двох колонок, посередині — рівно
// стільки грошей, скільки було.
func TestSplitLevel(t *testing.T) {
	doc := balancerDoc(nil)
	for _, c := range []struct{ level, bonds float64 }{{0, 12_000}, {0.5, 16_000}, {1, 20_000}} {
		got := splitKinds(doc, 20_000, c.level, "")
		if got[0] != int64(c.bonds*100) || got[0]+got[1] != 2_000_000 {
			t.Errorf("рівень %v: %v, чекали в ОВДП %.0f із 20 000", c.level, got, c.bonds)
		}
	}
	if doc.Rebalance[0].MonthBalanceUAH.Minor() != 0 {
		t.Error("запитання «а якщо» змінило сам документ")
	}
}

// ГОЛОВНЕ: смуги під надходженнями в сумі дають рівно «Балансир» — і
// кожна смуга рівно своє надходження.
func TestMonthSplitSumsToBalancer(t *testing.T) {
	half := 50.0
	for _, level := range []*float64{nil, &half} {
		doc := balancerDoc(level)
		m := balancerMonth(doc)
		if m.AvailUAH.Major() != 20_000 || len(m.Goals) != 1 {
			t.Fatalf("водоспад: лишається %v, цілей %d", m.AvailUAH.Major(), len(m.Goals))
		}
		want := splitKinds(doc, m.AvailUAH.Major(), splitLevel(doc.Settings), "")
		sp := monthSplit(doc, splitItems())
		if len(sp.Sources) != 2 || sp.Differs {
			t.Fatalf("джерел %d, розбіжність %v", len(sp.Sources), sp.Differs)
		}
		got, spent, reserve, goals := map[string]int64{}, int64(0), int64(0), int64(0)
		for _, s := range sp.Sources {
			sum := s.SpentUAH.Minor() + s.ReserveUAH.Minor() + s.GoalsUAH.Minor() + s.FreeUAH.Minor()
			for _, k := range s.Kinds {
				got[k.Key] += k.UAH.Minor()
				sum += k.UAH.Minor()
			}
			if sum != s.UAH.Minor() {
				t.Errorf("%s: смуга %d, а надходження %d", s.Name, sum, s.UAH.Minor())
			}
			spent += s.SpentUAH.Minor()
			reserve += s.ReserveUAH.Minor()
			goals += s.GoalsUAH.Minor()
		}
		if spent != 300_000 || reserve != 500_000 || goals != 200_000 {
			t.Errorf("витрати %d, резерв %d, цілі %d", spent, reserve, goals)
		}
		for i, key := range []string{"bonds", "funds"} {
			if d := got[key] - want[i]; d < -2 || d > 2 {
				t.Errorf("%s: у смугах %d, у «Балансирі» %d", key, got[key], want[i])
			}
		}
	}
}

// Заборона надходження: гроші лише на інвестиції резерву не дають, а
// заборона виду чесно позначає розбіжність.
func TestMonthSplitRespectsUses(t *testing.T) {
	doc := balancerDoc(nil)
	items := splitItems()
	items[1].Uses = "invest"
	sp := monthSplit(doc, items)
	if s := sp.Sources[1]; s.ReserveUAH.Minor() != 0 || s.GoalsUAH.Minor() != 0 {
		t.Errorf("премія лише на інвестиції, а дала резерву %v і цілям %v", s.ReserveUAH, s.GoalsUAH)
	}
	if sp.Sources[0].ReserveUAH.Minor() != 500_000 {
		t.Errorf("увесь резерв мала дати зарплата: %v", sp.Sources[0].ReserveUAH)
	}

	doc.Rebalance[1].Key = "npf"
	sp = monthSplit(doc, []monthItem{
		{Ref: "flow:1", UAH: 1_000, Uses: "invest"}, {Ref: "flow:2", UAH: 29_000, Uses: "npf"}})
	for _, k := range sp.Sources[0].Kinds {
		if k.Key == "npf" {
			t.Error("гроші лише на інвестиції пішли в НПФ")
		}
	}
	if !sp.Differs {
		t.Error("заборони змінили поділ, а позначки немає")
	}
}

// Шлях: нульова точка — справжні частки, вирівнювання швидше за
// пропорцію, а «вирівнялось» означає менше ніж п.п. до цілі.
func TestBalancerPath(t *testing.T) {
	in := mixedInput(t)
	bonds, funds, deps := 60.0, 20.0, 20.0
	in.Settings.TargetBondsPct, in.Settings.TargetFundsPct = &bonds, &funds
	in.Settings.TargetDepositsPct = &deps
	strategy := kindShares(in.Settings)
	kinds := []BalancerRow{{Key: kindBonds, NowPct: 10}, {Key: kindFunds, NowPct: 60}, {Key: kindDeposits, NowPct: 30}}
	path, hit := balancerPath(in, kinds, strategy, 20_000, 1)
	if path[0].Values[0] != 10-strategy[0].Pct {
		t.Errorf("старт %v — не з документа", path[0].Values[0])
	}
	if hit == nil {
		t.Fatal("вирівнювання за 20 років не настало")
	}
	for _, p := range path {
		if math.Abs(p.Values[hit.Months]) > balancerNearPP {
			t.Errorf("%s: «вирівнялось» на %.2f п.п. від цілі", p.Key, p.Values[hit.Months])
		}
	}
	if _, slow := balancerPath(in, kinds, strategy, 20_000, 0); slow != nil && slow.Months < hit.Months {
		t.Errorf("пропорція швидша (%d) за вирівнювання (%d)", slow.Months, hit.Months)
	}
	if p, h := balancerPath(in, kinds, nil, 20_000, 1); len(p) != 0 || h != nil {
		t.Error("без цілей шляху бути не може")
	}
}

// Місяць у мінусі (витрати більші за дохід) не губить грошей: види в сумі
// — завжди вся лінія. Спіймала це «Машина часу».
func TestKindPathKeepsNegativeMonth(t *testing.T) {
	in := mixedInput(t)
	lead := []domain.SeriesPoint{}
	for i, fresh := range []float64{0, -500, -200, 300, 100} {
		lead = append(lead, domain.SeriesPoint{Month: i,
			BySleeve: []domain.SleeveSlice{{Currency: money.UAH, LockedUAH: 1_000, NewUAH: fresh}}})
	}
	strategy := []OutlookShare{{Key: kindBonds, Pct: 60}, {Key: kindFunds, Pct: 40}}
	for i, m := range kindPath(lead, in, strategy, 1) {
		sum := 0.0
		for _, v := range m {
			sum += v
		}
		if want := 1_000 + lead[i].BySleeve[0].NewUAH; math.Abs(sum-want) > 0.001 {
			t.Errorf("міс %d: види %.2f, лінія %.2f", i, sum, want)
		}
	}
}

// Гроші «лише в резерв» ідуть туди цілком і першими: хвоста в них немає, а
// зарплата докладає лише те, чого до місячної частки бракує.
func TestMonthSplitReserveOnlyFirst(t *testing.T) {
	doc := balancerDoc(nil)
	doc.MonthPlan.ExpenseUAH, doc.MonthPlan.PlanUAH = uahOf(0), uahOf(30_000)
	items := splitItems()[:2]
	items[1].Uses = domain.UsePlanReserve
	for _, c := range []struct{ reserve, salary float64 }{{5_000, 0}, {8_000, 3_000}} {
		doc.Reserve.FillMonthUAH = uahOf(c.reserve)
		sp := monthSplit(doc, items)
		if g := sp.Sources[1]; g.ReserveUAH.Major() != 5_000 || g.FreeUAH.Minor() != 0 {
			t.Errorf("резерв %v: подарунок дав %v, хвіст %v", c.reserve, g.ReserveUAH, g.FreeUAH)
		}
		if s := sp.Sources[0]; s.ReserveUAH.Major() != c.salary {
			t.Errorf("резерв %v: зарплата дала %v, чекали %v", c.reserve, s.ReserveUAH, c.salary)
		}
	}
}

// Стеля місяця: частка або гроші «лише в резерв», що більше, — і ніколи
// понад розрив.
func TestReserveMonthShareReserveOnly(t *testing.T) {
	exp, months, share := 10_000.0, 6.0, 40.0
	set := &state.SettingsDoc{MonthlyExpensesUAH: &exp, ReserveTargetMonths: &months, ReserveFillSharePct: &share}
	for _, c := range []struct{ only, have, want float64 }{
		{0, 0, 12_000}, {5_000, 0, 12_000}, {20_000, 0, 20_000}, {20_000, 45_000, 15_000}, {20_000, 60_000, 0},
	} {
		mp := &state.MonthPlan{PlanUAH: uahOf(30_000), PlanReserveUAH: uahOf(30_000), ReserveOnlyUAH: uahOf(c.only)}
		if got, _, _ := reserveMonthShare(set, c.have, mp, 0, false, 0, 0); got != c.want {
			t.Errorf("лише в резерв %v, зібрано %v: стеля %v, чекали %v", c.only, c.have, got, c.want)
		}
	}
	if got := reserveOnlyNet(10_000, 40_000, 8_000); got != 8_000 {
		t.Errorf("після витрат лишилось %v, чекали 8000", got)
	}
}

// Розкладка каже те саме, що смуга: аванс не віддає резерву того, що
// принесе подарунок, а сам подарунок іде туди весь.
func TestAllocateLeavesReserveToReserveOnly(t *testing.T) {
	doc := balancerDoc(nil)
	doc.Goals = nil
	doc.Reserve = &state.Reserve{GapUAH: uahOf(50_000), FillFromUAH: uahOf(30_000),
		FillMonthUAH: uahOf(20_000), FillNowUAH: uahOf(20_000), FillOnlyUAH: uahOf(18_000)}
	cut := func(uses string) float64 {
		p := AllocatePlan(doc, nil, fx.Rates{}, ToMoneyJSON(money.New(1_800_000, money.UAH)), 18_000,
			AllocAllow{ReserveUAH: 18_000, Uses: uses}, money.UAH, nil)
		if p.Reserve == nil {
			return 0
		}
		return p.Reserve.AmountUAH.Major()
	}
	if got := cut(domain.UsePlanReserve); got != 18_000 {
		t.Errorf("подарунок дав резерву %v із 18 000", got)
	}
	// Без паперів у пораді залишок зарплати теж дійшов би до резерву другим
	// проходом, тож вид, якому можна, їй лишаємо через ціль.
	doc.Goals = []state.Goal{{ID: 1, Name: "Авто", GapUAH: uahOf(90_000), FillFromUAH: uahOf(30_000),
		FillMonthUAH: uahOf(16_000), FillNowUAH: uahOf(16_000)}}
	p := AllocatePlan(doc, nil, fx.Rates{}, ToMoneyJSON(money.New(1_800_000, money.UAH)), 18_000,
		AllocAllow{ReserveUAH: 18_000, GoalsUAH: 18_000}, money.UAH, nil)
	if p.Reserve == nil || p.Reserve.AmountUAH.Major() != 2_000 || p.GoalsUAH.Major() != 16_000 {
		t.Errorf("зарплата: резерв %v, цілі %v — чекали 2 000 і 16 000", p.Reserve, p.GoalsUAH)
	}
	// «Балансир» ділить уже те, що лишилось після місячної частки резерву:
	// подарунок, який у неї вліз, місця більше не потребує, а решта — так.
	for fill, want := range map[float64]float64{20_000: 0, 5_000: 13_000} {
		trial := *doc
		r := *doc.Reserve
		r.FillNowUAH, trial.Reserve = uahOf(fill), &r
		if settleMonthCuts(&trial); trial.Reserve.FillOnlyUAH.Major() != want {
			t.Errorf("частка %v розкладена, місця за подарунком %v, чекали %v", fill, trial.Reserve.FillOnlyUAH, want)
		}
	}
}

// Свою місячну частку резерв у «Балансирі» вже взяв, тож від решти паперів йому
// лишається тільки недобране: і до розриву, і до дозволу місяця. Інакше «Що
// купити» клало б у резерв більше, ніж йому бракує.
func TestBalancerReserveTakesOnlyWhatIsLeft(t *testing.T) {
	for name, r := range map[string]state.Reserve{
		"розрив": {GapUAH: uahOf(2_000), FillFromUAH: uahOf(30_000), FillNowUAH: uahOf(1_500)},
		"дозвіл": {GapUAH: uahOf(50_000), FillFromUAH: uahOf(2_000), FillNowUAH: uahOf(1_500)},
	} {
		doc := balancerDoc(nil)
		doc.Goals, doc.Reserve = nil, &r
		settleMonthCuts(doc)
		p := AllocatePlan(doc, nil, fx.Rates{}, ToMoneyJSON(money.New(1_000_000, money.UAH)), 10_000,
			AllocAllow{ReserveUAH: 10_000, GoalsUAH: 10_000}, money.UAH, nil)
		if p.Reserve == nil || p.Reserve.AmountUAH.Major() != 500 {
			t.Errorf("%s: резерв узяв %+v, а лишалось йому 500", name, p.Reserve)
		}
	}
}
