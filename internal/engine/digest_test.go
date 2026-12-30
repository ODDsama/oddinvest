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

// Валюту звітності перемкнули, поки відповідь рахувалась: суми журналу вже в
// одній валюті, тож і решта йде в неї. Доти «Що змінилось» віднімало долари від
// гривень і обривало відповідь панікою.
func TestPresentLogKeepsCurrencyOfTheLog(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	today := domain.NewDate(time.Now())
	if err := st.SaveRate(t.Context(), money.USD, 400000, today); err != nil {
		t.Fatal(err)
	}
	if _, err := st.AddReserveOp(t.Context(), store.ReserveOp{Date: today, Amount: 400_00, Currency: money.UAH}); err != nil {
		t.Fatal(err)
	}
	e := New(st, testLogger())
	for _, c := range []struct {
		was, now string
		want     float64
	}{{money.UAH, money.USD, 400}, {money.USD, money.UAH, 10}} {
		if err := st.SetSetting(t.Context(), ReportCurrencyKey, c.was); err != nil {
			t.Fatal(err)
		}
		log, err := e.CashEvents(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		if err := st.SetSetting(t.Context(), ReportCurrencyKey, c.now); err != nil {
			t.Fatal(err)
		}
		sum := SummarizeCash(log, today, today)
		out := struct{ Delta, Own state.Money }{state.Major(400, money.UAH), sum.Money(sum.Own())}
		if err := e.PresentLog(t.Context(), &out, log); err != nil {
			t.Fatal(err)
		}
		if out.Delta.Major() != c.want || out.Delta != out.Own {
			t.Errorf("%s → %s: зміна %v, свої гроші %v", c.was, c.now, out.Delta, out.Own)
		}
	}
}

// Те саме в GET /api/plan: «План проти факту» вже перекладено, решту — ні.
func TestPresentInKeepsOneCurrency(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	now := time.Now()
	today := domain.NewDate(now)
	if err := st.SaveRate(t.Context(), money.USD, 400000, today.AddMonths(-6)); err != nil {
		t.Fatal(err)
	}
	for _, m := range []int{-3, -1} {
		d := domain.Date(MonthKeyAt(today, m) + "-10")
		if _, err := st.AddReserveOp(t.Context(), store.ReserveOp{Date: d, Amount: 400_00, Currency: money.UAH}); err != nil {
			t.Fatal(err)
		}
		if err := st.SaveSnapshot(t.Context(), store.Snapshot{Date: d, ReserveUAH: 400_00, MonthTargetUAH: 400_00}); err != nil {
			t.Fatal(err)
		}
	}
	e := New(st, testLogger())
	set := func(cur string) {
		t.Helper()
		if err := st.SetSetting(t.Context(), ReportCurrencyKey, cur); err != nil {
			t.Fatal(err)
		}
	}
	for _, c := range []struct {
		was, now string
		want     float64
	}{{money.UAH, money.USD, 400}, {money.USD, money.UAH, 10}} {
		set(c.was)
		plan, report, err := e.PlanTimeline(t.Context(), now)
		if err != nil {
			t.Fatal(err)
		}
		set(c.now)
		if err := e.PresentIn(t.Context(), &plan, report); err != nil {
			t.Fatal(err)
		}
		last := plan.History[len(plan.History)-1]
		if last.ActualUAH.Major() != c.want || last.GapUAH != last.ActualUAH {
			t.Errorf("%s → %s: внесено %v, бракувало %v", c.was, c.now, last.ActualUAH, last.GapUAH)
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
