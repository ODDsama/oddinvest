package engine

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/ODDsama/oddinvest/internal/domain"
	"github.com/ODDsama/oddinvest/internal/state"
	"github.com/ODDsama/oddinvest/internal/store"
	money "github.com/Rhymond/go-money"
)

// Пояснення курсу — той самий текст на той самий стан: порядок валют не
// має залежати від обходу мапи. Двадцять разів, бо раз на два він збігався
// й так.
func TestDigestFXNamesCurrenciesInOneOrder(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	for _, r := range []struct {
		cur string
		e4  int64
		on  domain.Date
	}{
		{money.USD, 400000, "2026-08-01"}, {money.USD, 440000, "2026-09-01"},
		{money.EUR, 450000, "2026-08-01"}, {money.EUR, 500000, "2026-09-01"},
	} {
		if err := st.SaveRate(t.Context(), r.cur, r.e4, r.on); err != nil {
			t.Fatal(err)
		}
	}
	doc := &state.Doc{CapitalUAH: state.Major(100_000, money.UAH), USDSharePct: 40, EURSharePct: 10}
	e := &Engine{st: st}
	for range 20 {
		if _, why := e.DigestFX(t.Context(), doc, "2026-08-15"); !strings.Contains(why, "USD 40.00→44.00; EUR 45.00→50.00") {
			t.Fatalf("порядок валют поплив: %s", why)
		}
	}
}
