package engine

import (
	"maps"
	"slices"
	"testing"

	"github.com/ODDsama/oddinvest/internal/domain"
	"github.com/ODDsama/oddinvest/internal/store"
)

// Ряд місяців суцільний, і місяць без знімка в ньому — «невідомо», а не «ні»: це
// головна різниця між «ти не вніс» і «застосунок тоді не дивився». Внесок такого
// місяця відомий і без знімка. Поточного місяця немає: він ще триває.
func TestStreakKeepsUnknownMonths(t *testing.T) {
	need := func(on domain.Date) store.Snapshot {
		return store.Snapshot{Date: on, MonthNeedUAH: 1_000_000, MonthTargetUAH: 1_000_000}
	}
	buy := func(on domain.Date) FlowEvent {
		return FlowEvent{Date: on, Kind: FlowPurchase, Amount: -1_200_000}
	}
	got := BuildStreak([]store.Snapshot{need("2026-01-31"), need("2026-03-31"), need("2026-04-30"), need("2026-06-05")},
		CashLog{Events: []FlowEvent{buy("2026-01-15"), buy("2026-02-15"), buy("2026-04-15"), buy("2026-06-02")}}, "2026-06-10")
	want := []struct {
		month      string
		known, hit bool
		put        int64
	}{
		{"2026-01", true, true, 1_200_000},
		{"2026-02", false, false, 1_200_000},
		{"2026-03", true, false, 0},
		{"2026-04", true, true, 1_200_000},
		{"2026-05", false, false, 0},
	}
	if len(got) != len(want) {
		t.Fatalf("місяців %d, чекали %d: %+v", len(got), len(want), got)
	}
	for i, w := range want {
		if m := got[i]; m.Month != w.month || m.Known != w.known || m.Hit != w.hit || m.ContribUAH.Minor() != w.put {
			t.Errorf("%s: %+v, чекали %+v", w.month, m, w)
		}
	}
}

// «Треба» минулого місяця береться зі знімка ТОГО місяця, а не з сьогоднішніх
// налаштувань. Без цього зміна мети переписувала б минуле: підняв її удвічі — і
// заднім числом «зривався» пів року, хоч тоді всього вистачало.
//
// А внесок — лише те, що понад виплату: покупка, оплачена купоном, теж велика, і
// зарахувати її означало б святкувати те, що сталося саме собою.
func TestStreakUsesNeedOfItsMonth(t *testing.T) {
	got := BuildStreak([]store.Snapshot{
		{Date: "2026-01-31", MonthNeedUAH: 1_000_000, MonthTargetUAH: 1_000_000},
		{Date: "2026-02-28", MonthNeedUAH: 5_000_000, MonthTargetUAH: 5_000_000},
		{Date: "2026-03-31", MonthNeedUAH: 1_000_000, MonthTargetUAH: 1_000_000},
	}, CashLog{Events: []FlowEvent{
		{Date: "2026-01-15", Kind: FlowPurchase, Amount: -1_200_000},
		{Date: "2026-02-15", Kind: FlowPurchase, Amount: -1_200_000},
		{Date: "2026-03-10", Kind: FlowIncome, Amount: 5_000_000},
		{Date: "2026-03-15", Kind: FlowPurchase, Amount: -5_100_000},
	}}, "2026-04-10")
	var hits []bool
	for _, m := range got {
		hits = append(hits, m.Known && m.Hit)
	}
	if !slices.Equal(hits, []bool{true, false, false}) {
		t.Errorf("вистачило: %v, чекали лише в січні: %+v", hits, got)
	}
}

// Мірка — «Треба» зі знімка, а не нестача понад план, і чисельник — лише
// інструменти. Де знімок «Треба» не знає або план сам виводив на мету,
// непевного «ні» немає.
func TestStreakMeasuresFromNeed(t *testing.T) {
	const need, gap = 1_000_000, 600_000
	for name, c := range map[string]struct {
		snap          store.Snapshot
		got, aside    int64
		known, hit    bool
		gapOnly, plan bool
	}{
		"вистачило": {snap: store.Snapshot{MonthNeedUAH: need, MonthTargetUAH: gap}, got: need, known: true, hit: true},
		"більше за нестачу, але не досить": {snap: store.Snapshot{MonthNeedUAH: need, MonthTargetUAH: gap}, got: 800_000, known: true},
		"решта — у резерві":                {snap: store.Snapshot{MonthNeedUAH: need, MonthTargetUAH: gap}, got: 800_000, aside: 500_000, known: true},
		"мета збереться й так":             {snap: store.Snapshot{}, got: -300_000, known: true, hit: true, plan: true},
		"план виводив":                     {snap: store.Snapshot{MonthNeedUAH: need}, got: 800_000, plan: true},
		"план виводив, і вистачило":        {snap: store.Snapshot{MonthNeedUAH: need}, got: need, known: true, hit: true, plan: true},
		"старий: менше за нестачу":         {snap: store.Snapshot{MonthNeedUAH: -1, MonthTargetUAH: gap}, got: 500_000, known: true, gapOnly: true},
		"старий: більше за нестачу":        {snap: store.Snapshot{MonthNeedUAH: -1, MonthTargetUAH: gap}, got: 800_000, gapOnly: true},
	} {
		c.snap.Date = "2026-01-31"
		ev := []FlowEvent{{Date: "2026-01-10", Kind: FlowPurchase, Amount: -c.got}, {Date: "2026-01-12", Kind: FlowOutside, Amount: c.aside}}
		s := BuildStreak([]store.Snapshot{c.snap}, CashLog{Events: ev}, "2026-02-10")
		if len(s) != 1 {
			t.Fatalf("%s: місяців %d, чекали 1", name, len(s))
		}
		m := s[0]
		if m.Known != c.known || m.Hit != c.hit || m.GapOnly != c.gapOnly || m.PlanEnough != c.plan {
			t.Errorf("%s: %+v, чекали known=%v hit=%v gap_only=%v plan_enough=%v", name, m, c.known, c.hit, c.gapOnly, c.plan)
		}
		if m.ContribUAH.Minor() != c.got {
			t.Errorf("%s: внесено %v, чекали %d без резерву", name, m.ContribUAH, c.got)
		}
	}
}

// Місяць, у якому сервіс оновили: частина знімків «Треба» ще не знає. Береться
// останній, що знає, хоч би після нього й лежали старі; а без мети й без старої
// нестачі місяця немає зовсім.
func TestMeasureByMonthPrefersNeed(t *testing.T) {
	got := CashLog{}.MeasureByMonth([]store.Snapshot{
		{Date: "2026-01-10", MonthNeedUAH: -1, MonthTargetUAH: 600},
		{Date: "2026-01-11", MonthNeedUAH: 1000, MonthTargetUAH: 700},
		{Date: "2026-01-12", MonthNeedUAH: 1100, MonthTargetUAH: 800},
		{Date: "2026-01-13", MonthNeedUAH: -1, MonthTargetUAH: 900},
		{Date: "2026-02-10", MonthNeedUAH: -1, MonthTargetUAH: 600},
		{Date: "2026-02-11", MonthNeedUAH: -1, MonthTargetUAH: 650},
		{Date: "2026-03-10", MonthNeedUAH: -1},
	})
	want := map[string]MonthMeasure{
		"2026-01": {Amount: 1100, On: "2026-01-12"},
		"2026-02": {Amount: 650, On: "2026-02-11", GapOnly: true},
	}
	if !maps.Equal(got, want) {
		t.Errorf("маємо %+v, чекали %+v", got, want)
	}
}
