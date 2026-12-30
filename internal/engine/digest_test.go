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
		_, why, err := e.DigestFX(t.Context(), doc, "2026-08-15")
		if err != nil {
			t.Fatal(err)
		}
		if !strings.HasPrefix(why, "долар подорожчав: 40,00 → 44,00 ₴ за $; євро подорожчало: 45,00 → 50,00 ₴ за €. ") {
			t.Fatalf("порядок валют поплив: %s", why)
		}
	}
}

// Пояснення називає лише те, що вплинуло: валюта, чий курс стояв, — не
// причина, а коли стояли всі або рухатись нема чому, про це й сказано.
func TestDigestFXNamesOnlyWhatMoved(t *testing.T) {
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
		{money.EUR, 450000, "2026-08-01"},
	} {
		if err := st.SaveRate(t.Context(), r.cur, r.e4, r.on); err != nil {
			t.Fatal(err)
		}
	}
	e := &Engine{st: st}
	for _, c := range []struct {
		usd, eur float64
		from     domain.Date
		want     string
	}{
		{40, 10, "2026-08-15", "долар подорожчав: 40,00 → 44,00 ₴ за $. Пораховано на тому, що лежить у цій валюті"},
		{40, 10, "2026-09-02", "курс за ці дні не змінився"},
		{40, 10, "2026-07-01", "курсу на початок проміжку в базі немає"},
		{0, 0, "2026-08-15", "усе лежить у валюті звітності"},
	} {
		doc := &state.Doc{CapitalUAH: state.Major(100_000, money.UAH), USDSharePct: c.usd, EURSharePct: c.eur}
		v, why, err := e.DigestFX(t.Context(), doc, c.from)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.HasPrefix(why, c.want) {
			t.Errorf("частки %v/%v від %s: %q, хочемо %q", c.usd, c.eur, c.from, why, c.want)
		}
		if moved := strings.Contains(c.want, "→"); moved != (v != 0) {
			t.Errorf("частки %v/%v від %s: сума %.2f не в парі з поясненням %q", c.usd, c.eur, c.from, v, why)
		}
	}
}
