package engine

import (
	"testing"
)

// Порядок порад у кожному режимі — прибитий тестом.
//
// Доти тестами був закріплений лише режим «за дохідністю»; «короткі»,
// «драбина» й «під план» жили на чесному слові, і три з восьми готових
// наборів ставлять саме їх.

// labels — назви рядків у порядку, який дає futureOrder.
func orderLabels(sug []suggestion, rank string) []string {
	out := []string{}
	for _, s := range futureOrder(sug, rank) {
		out = append(out, s.Label)
	}
	return out
}

func wantOrder(t *testing.T, got []string, want ...string) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("порядок %v, очікували %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("порядок %v, очікували %v", got, want)
		}
	}
}

// «Короткі»: найближче погашення першим, дохідність не важить; рядок без
// дати (фонд, новий вклад) — останній, а не перший.
func TestRankShortOrdersByMaturity(t *testing.T) {
	sug := []suggestion{
		{Kind: "fund", Label: "фонд", RealPct: 30},
		{Kind: "bond", Label: "довгий", Maturity: "2030-01-01", RealPct: 20},
		{Kind: "bond", Label: "короткий", Maturity: "2027-01-01", RealPct: 5},
	}
	wantOrder(t, orderLabels(sug, "short"), "короткий", "довгий", "фонд")
}

// «Драбина»: рік, у якому повертається найменше, — першим; за рівної
// драбини вирішує дохідність.
func TestRankLadderOrdersByEmptiestYear(t *testing.T) {
	sug := []suggestion{
		{Kind: "bond", Label: "повний рік", Maturity: "2027-01-01", RealPct: 20, ladderNom: 50000},
		{Kind: "bond", Label: "порожній, нижча", Maturity: "2028-01-01", RealPct: 8},
		{Kind: "bond", Label: "порожній, вища", Maturity: "2029-01-01", RealPct: 9},
	}
	wantOrder(t, orderLabels(sug, "ladder"), "порожній, вища", "порожній, нижча", "повний рік")
}

// «Під план»: спершу сума дефіцитів (валюта + вид), потім дохідність, і
// лише потім драбина. Від'ємний дефіцит (перебір) не віднімається.
func TestRankPlanOrdersByDeficitThenYield(t *testing.T) {
	sug := []suggestion{
		{Kind: "bond", Label: "без дефіциту, висока", RealPct: 20, def: -5},
		{Kind: "bond", Label: "дефіцит 10, нижча", RealPct: 8, def: 4, kindDef: 6},
		{Kind: "bond", Label: "дефіцит 10, вища, повний рік", RealPct: 9, def: 10, ladderNom: 1000},
		{Kind: "bond", Label: "дефіцит 10, вища, порожній рік", RealPct: 9, kindDef: 10},
	}
	wantOrder(t, orderLabels(sug, "plan"),
		"дефіцит 10, вища, порожній рік", "дефіцит 10, вища, повний рік",
		"дефіцит 10, нижча", "без дефіциту, висока")
	// Невідомий режим — той самий «під план», а не «жодна гілка».
	wantOrder(t, orderLabels(sug, "щось інше"),
		"дефіцит 10, вища, порожній рік", "дефіцит 10, вища, повний рік",
		"дефіцит 10, нижча", "без дефіциту, висока")
}

// Чотири пониження сильніші за будь-який режим і стоять у своєму порядку:
// замкнене — найнижче, далі понад ліміт, відстояний транзит, ціна навмання.
func TestRankDemotionsBeatEveryMode(t *testing.T) {
	for _, rank := range []string{"plan", "rate", "short", "ladder"} {
		sug := []suggestion{
			{Kind: "npf", Label: "замкнене", RealPct: 90, Locked: true, def: 50},
			{Kind: "bond", Label: "понад ліміт", RealPct: 80, overLimit: true, def: 50, Maturity: "2026-12-31"},
			{Kind: "deposit", Label: "транзит", RealPct: 70, overTransit: true, def: 50},
			{Kind: "bond", Label: "навмання", RealPct: 60, stale: true, CostBasis: CostBasisNominal, def: 50, Maturity: "2026-12-31"},
			{Kind: "bond", Label: "звичайний", RealPct: 1, Maturity: "2035-01-01", ladderNom: 99999},
		}
		wantOrder(t, orderLabels(sug, rank),
			"звичайний", "навмання", "транзит", "понад ліміт", "замкнене")
	}
}

// Порядок не залежить від того, в якій послідовності рядки зайшли.
//
// На «різниця більша за 0,01» це не трималось: 10,00 і 10,01 вважались
// рівними, 10,01 і 10,02 — теж, а 10,00 і 10,02 — ні, і підсумок залежав
// від перестановки на вході.
func TestRankOrderIsTheSameForAnyPermutation(t *testing.T) {
	rows := []suggestion{
		{Kind: "bond", Label: "a", RealPct: 10.00, Maturity: "2027-01-01"},
		{Kind: "bond", Label: "b", RealPct: 10.01, Maturity: "2029-01-01"},
		{Kind: "bond", Label: "c", RealPct: 10.02, Maturity: "2028-01-01"},
		{Kind: "deposit", Label: "d", RealPct: 10.01},
		{Kind: "deposit", Label: "e", RealPct: 10.01},
	}
	perms := [][]int{{0, 1, 2, 3, 4}, {4, 3, 2, 1, 0}, {2, 0, 4, 1, 3}, {1, 4, 0, 3, 2}, {3, 2, 1, 4, 0}}
	for _, rank := range []string{"plan", "rate", "short", "ladder"} {
		var first []string
		for _, p := range perms {
			in := make([]suggestion, len(p))
			for i, k := range p {
				in[i] = rows[k]
			}
			got := orderLabels(in, rank)
			if first == nil {
				first = got
				continue
			}
			wantOrder(t, got, first...)
		}
	}
	// І сам порядок «за дохідністю» — за числом, яке на екрані.
	wantOrder(t, orderLabels(rows, "rate"), "c", "b", "d", "e", "a")
}
