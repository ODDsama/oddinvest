package engine

import (
	"testing"

	money "github.com/Rhymond/go-money"

	"github.com/ODDsama/oddinvest/internal/state"
)

// Приріст разом — сума приростів, а порожній портфель йому не заважає.
func TestHouseholdDelta(t *testing.T) {
	uah := func(v int64) state.Money { return state.Minor(v*100, money.UAH) }
	row := func(capital, from int64) HouseholdRow {
		return HouseholdRow{CapitalUAH: uah(capital), Delta: &state.CapitalDelta{FromDate: "2026-11-17",
			FromUAH: uah(from), DeltaUAH: uah(capital - from), ContribUAH: uah(10)}}
	}
	for _, c := range []struct {
		name string
		rows []HouseholdRow
		want int64 // 0 — приросту немає
	}{
		{"обидва з грошима", []HouseholdRow{row(300, 200), row(100, 60)}, 140},
		{"другий порожній", []HouseholdRow{row(300, 200), {}}, 100},
		{"обидва порожні", []HouseholdRow{{}, {}}, 0},
	} {
		total := int64(0)
		for _, r := range c.rows {
			total += r.CapitalUAH.Minor()
		}
		d := householdTotal(c.rows, total).Delta
		if (d != nil) != (c.want != 0) || d != nil && d.DeltaUAH.Minor() != c.want*100 {
			t.Errorf("%s: %+v, чекали %d", c.name, d, c.want)
		}
		// Внесено — теж сума: по десять із кожного, де приріст є.
		put := int64(0)
		for _, r := range c.rows {
			if r.Delta != nil {
				put += r.Delta.ContribUAH.Minor()
			}
		}
		if d != nil && d.ContribUAH.Minor() != put {
			t.Errorf("%s: внесено %v, а разом %d", c.name, d.ContribUAH, put)
		}
	}
}

// Готівка стоїть останньою й ліміту не має, хоч би якою великою була.
func TestHouseholdCashHasNoLimit(t *testing.T) {
	s := newSpreads(2)
	s.add(0, "", "", 900)
	s.add(1, "", "nord", 100)
	rows := s.rows(1000, 5)
	if rows[0].Name != "nord" || rows[0].OverUAH.Minor() != 50 || !rows[1].OverUAH.IsZero() {
		t.Errorf("рядки: %+v", rows)
	}
}
