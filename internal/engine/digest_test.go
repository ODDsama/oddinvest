package engine

import (
	"path/filepath"
	"strings"
	"testing"
	"time"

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
	log, err := New(st, testLogger()).CashEvents(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	for range 20 {
		_, why := log.DigestFX("2026-08-15", domain.NewDate(time.Now()), state.Major(100_000, money.UAH), 40, 10, 10)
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
	log, err := New(st, testLogger()).CashEvents(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		usd, eur float64
		from     domain.Date
		want     string
	}{
		{40, 10, "2026-08-15", "долар подорожчав: 40,00 → 44,00 ₴ за $. Пораховано на тому, що лежало в цій валюті"},
		{40, 10, "2026-09-02", "курс на початку проміжку й зараз той самий"},
		{40, 10, "2026-07-01", "курсу на початок проміжку в базі немає"},
		{0, 0, "2026-08-15", "усе лежить у валюті звітності"},
	} {
		v, why := log.DigestFX(c.from, domain.NewDate(time.Now()), state.Major(100_000, money.UAH), c.usd, c.eur, c.eur)
		if !strings.HasPrefix(why, c.want) {
			t.Errorf("частки %v/%v від %s: %q, хочемо %q", c.usd, c.eur, c.from, why, c.want)
		}
		if moved := strings.Contains(c.want, "→"); moved == v.IsZero() {
			t.Errorf("частки %v/%v від %s: сума %v не в парі з поясненням %q", c.usd, c.eur, c.from, v, why)
		}
	}
}

// Знімок, старший за частку євро, її не знає: береться нинішня, і пояснення
// каже про це. Знімок, що знає нуль, — знає.
func TestDigestFXBorrowsUnknownEURShare(t *testing.T) {
	st := testStore(t)
	for on, e4 := range map[domain.Date]int64{"2026-08-01": 450000, "2026-09-01": 500000} {
		if err := st.SaveRate(t.Context(), money.EUR, e4, on); err != nil {
			t.Fatal(err)
		}
	}
	log, err := New(st, testLogger()).CashEvents(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	const note = "Частки євро тоді ще не записували"
	for _, c := range []struct {
		then, now, want float64
		noted           bool
	}{
		{-0.01, 9, 1_000, true}, // 9 000 ₴ у євро: 45 → 50
		{0, 9, 0, false},
		{-0.01, 0, 0, false},
	} {
		v, why := log.DigestFX("2026-08-15", domain.NewDate(time.Now()), state.Major(100_000, money.UAH), 0, c.then, c.now)
		if v.Major() != c.want || strings.Contains(why, note) != c.noted {
			t.Errorf("частка %v, нині %v: %v, %q", c.then, c.now, v, why)
		}
	}
}
