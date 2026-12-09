package engine

import (
	"strings"
	"testing"

	money "github.com/Rhymond/go-money"

	"github.com/ODDsama/oddinvest/internal/state"
)

// Розкладка сама не переносить папір через ліміт «в одному папері».
//
// Доти бюджет виду діставався першому паперу рейтингу цілком, а ліміт лише
// опускав папір, який уже над ним: одна розкладка могла сама створити
// перевищення, про яке застосунок сказав би наступного разу.

// limitDoc — капітал 100 000 ₴, ціль 100 % в ОВДП, ліміт на папір pct %,
// і вже утримане за ISIN.
func limitDoc(pct float64, held map[string]float64) *state.Doc {
	doc := allocDoc([]state.RebalanceRow{kindRow("bonds", 100, 0)}, nil)
	doc.Settings = &state.SettingsDoc{}
	if pct > 0 {
		doc.Settings.LimitISINPct = &pct
	}
	for isin, uah := range held {
		doc.Concentration = append(doc.Concentration, state.ConcentrationRow{
			Dimension: "isin", Key: isin, AmountUAH: state.Major(uah, money.UAH), LimitPct: pct,
		})
	}
	return doc
}

func limitPlan(doc *state.Doc, allow AllocAllow, sug ...suggestion) map[string]allocLine {
	got := AllocatePlan(doc, sug, allocRates, ToMoneyJSON(money.New(1000000, money.UAH)),
		10000, allow, money.UAH, nil)
	out := map[string]allocLine{}
	for _, l := range got.Lines {
		out[l.Ref] = l
	}
	return out
}

// Перший у рейтингу бере до ліміту, решта бюджету йде наступному.
func TestAllocateStopsAtISINLimit(t *testing.T) {
	a, b := bondSug("UA000A", 1000, money.UAH), bondSug("UA000B", 1000, money.UAH)
	a.RealPct, b.RealPct = 12, 9
	// Ліміт 10 % від 100 000 = 10 000 ₴; паперу A вже 7 000 — місця на три.
	lines := limitPlan(limitDoc(10, map[string]float64{"UA000A": 7000}), AllocAllow{}, a, b)
	if lines["UA000A"].Qty != 3 || lines["UA000B"].Qty != 7 {
		t.Fatalf("A=%d, B=%d; чекали 3 і 7", lines["UA000A"].Qty, lines["UA000B"].Qty)
	}
	for ref, l := range lines {
		if strings.Contains(l.Why, "понад ліміт") {
			t.Errorf("%s у межах ліміту, а рядок каже про перевищення: %q", ref, l.Why)
		}
	}
}

// Місця під лімітом немає ні в кого — гроші все одно кладуться за
// рейтингом, і рядок каже про це вголос. Ліміт понижує, а не забороняє.
func TestAllocateOverLimitWhenNoRoomLeft(t *testing.T) {
	a := bondSug("UA000A", 1000, money.UAH)
	lines := limitPlan(limitDoc(10, map[string]float64{"UA000A": 7000}), AllocAllow{}, a)
	l := lines["UA000A"]
	if l.Qty != 10 {
		t.Fatalf("A=%d, чекали всі 10: інших паперів немає", l.Qty)
	}
	if !strings.Contains(l.Why, "понад ліміт 10%") {
		t.Errorf("рядок пішов понад ліміт мовчки: %q", l.Why)
	}
}

// Без ліміту розкладка та сама, що й була: увесь бюджет першому.
func TestAllocateWithoutISINLimitIsUnchanged(t *testing.T) {
	a, b := bondSug("UA000A", 1000, money.UAH), bondSug("UA000B", 1000, money.UAH)
	a.RealPct, b.RealPct = 12, 9
	lines := limitPlan(limitDoc(0, map[string]float64{"UA000A": 7000}), AllocAllow{}, a, b)
	if lines["UA000A"].Qty != 10 || len(lines) != 1 {
		t.Fatalf("без ліміту чекали 10×A одним рядком, маємо %+v", lines)
	}
}

// Обраний папір лишається обраним: до ліміту мовчки, понад — із
// застереженням, але сусідньому паперу гроші не йдуть.
func TestAllocatePickedPaperIgnoresLimitLoudly(t *testing.T) {
	a, b := bondSug("UA000A", 1000, money.UAH), bondSug("UA000B", 1000, money.UAH)
	lines := limitPlan(limitDoc(10, map[string]float64{"UA000A": 7000}),
		AllocAllow{PickISIN: "UA000A"}, a, b)
	l := lines["UA000A"]
	if l.Qty != 10 || len(lines) != 1 {
		t.Fatalf("обрано A — чекали 10×A одним рядком, маємо %+v", lines)
	}
	if !l.Picked || !strings.Contains(l.Why, "твій вибір") || !strings.Contains(l.Why, "понад ліміт") {
		t.Errorf("рядок вибору мусить нести і вибір, і застереження: %+v", l)
	}
}
