package engine

import (
	"testing"

	money "github.com/Rhymond/go-money"

	"github.com/ODDsama/oddinvest/internal/state"
)

// Приріст складається лише з вікон однакової довжини.
func TestHouseholdDelta(t *testing.T) {
	uah := func(v int64) state.Money { return state.Minor(v*100, money.UAH) }
	row := func(capital int64, since string, from int64) HouseholdRow {
		r := HouseholdRow{CapitalUAH: uah(capital)}
		if since != "" {
			r.Delta = &state.CapitalDelta{FromDate: since, FromUAH: uah(from),
				DeltaUAH: uah(capital - from), ContribUAH: uah(10)}
		}
		return r
	}
	for _, c := range []struct {
		name string
		rows []HouseholdRow
		want int64 // 0 — приросту немає
	}{
		{"одна дата", []HouseholdRow{row(300, "2026-11-17", 200), row(100, "2026-11-17", 60)}, 140},
		{"різні дати", []HouseholdRow{row(300, "2026-11-17", 200), row(100, "2026-11-10", 60)}, 0},
		{"другий молодший за місяць", []HouseholdRow{row(300, "2026-11-17", 200), row(100, "", 0)}, 0},
		{"другий порожній", []HouseholdRow{row(300, "2026-11-17", 200), row(0, "", 0)}, 100},
	} {
		total := int64(0)
		for _, r := range c.rows {
			total += r.CapitalUAH.Minor()
		}
		d := householdTotal(c.rows, total).Delta
		if (d != nil) != (c.want != 0) || d != nil && d.DeltaUAH.Minor() != c.want*100 {
			t.Errorf("%s: %+v, чекали %d", c.name, d, c.want)
		}
	}
}

// Готівка стоїть останньою й ліміту не має, хоч би якою великою була.
func TestHouseholdCashHasNoLimit(t *testing.T) {
	s := newSpreads(2)
	s.add(0, "", "", 900)
	s.add(1, "", "mono", 100)
	rows := s.rows(1000, 5)
	if rows[0].Name != "mono" || rows[0].OverUAH.Minor() != 50 || !rows[1].OverUAH.IsZero() {
		t.Errorf("рядки: %+v", rows)
	}
}
