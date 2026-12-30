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
		_, why := log.DigestFX(Stand{On: "2026-08-15", Reserve: 100_000_00, USD: 40_000_00, EUR: 10_000_00})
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
		usd, eur int64 // тисяч гривень зі ста
		from     domain.Date
		want     string
	}{
		{40, 10, "2026-08-15", "долар подорожчав: 40,00 → 44,00 ₴ за $. Пораховано на тому, що лежало в цій валюті"},
		{40, 10, "2026-09-02", "курс на початку проміжку й зараз той самий"},
		{40, 10, "2026-07-01", "курсу на початок проміжку в базі немає"},
		{0, 0, "2026-08-15", "усе лежить у валюті звітності"},
	} {
		v, why := log.DigestFX(Stand{On: c.from, Reserve: 100_000_00, USD: c.usd * 1_000_00, EUR: c.eur * 1_000_00})
		if !strings.HasPrefix(why, c.want) {
			t.Errorf("частки %v/%v від %s: %q, хочемо %q", c.usd, c.eur, c.from, why, c.want)
		}
		if moved := strings.Contains(c.want, "→"); moved == v.IsZero() {
			t.Errorf("частки %v/%v від %s: сума %v не в парі з поясненням %q", c.usd, c.eur, c.from, v, why)
		}
	}
}

// Гривню з резерву зняли раніше, ніж записали, що вона туди прийшла. Частка долара й на
// початку проміжку рахується, як у зведенні: від того, що справді лежить, а не «400 %».
// А курс переоцінює самі гроші, і тих 2 000 $ не менше від того, що гривня в мінусі.
func TestPeriodShareWithNegativeCash(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	now := time.Now()
	today := domain.NewDate(now)
	for on, e4 := range map[domain.Date]int64{today.AddDays(-100): 400_000, today.AddDays(-3): 440_000} {
		if err := st.SaveRate(t.Context(), money.USD, e4, on); err != nil {
			t.Fatal(err)
		}
	}
	for _, op := range []store.ReserveOp{
		{Date: today.AddDays(-80), Amount: 2_000_00, Currency: money.USD, Bank: "nord"},
		{Date: today.AddDays(-70), Amount: -60_000_00, Currency: money.UAH, Bank: "nord"},
	} {
		if _, err := st.AddReserveOp(t.Context(), op); err != nil {
			t.Fatal(err)
		}
	}
	eng := New(st, testLogger())
	doc, err := eng.BuildState(t.Context(), now)
	if err != nil {
		t.Fatal(err)
	}
	log, err := eng.CashEvents(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	was, is, ok := log.Ends(today.AddDays(-7), today, doc)
	if !ok || was.USDPct != 100 || is.USDPct != 100 || was.EURPct != 0 {
		t.Errorf("частка долара %v → %v, євро %v; чекали 100 → 100 і нуль", was.USDPct, is.USDPct, was.EURPct)
	}
	if fx, why := log.DigestFX(was); fx.Major() != 8_000 || is.Capital()-was.Capital() != 8_000_00 {
		t.Errorf("курс зробив %v (%s), капітал змінився на %d", fx, why, is.Capital()-was.Capital())
	}

	// У доларовій звітності курс переоцінює саму гривню, і в мінусі теж: 500 $ стали 636,36 $.
	if err := st.SetSetting(t.Context(), ReportCurrencyKey, money.USD); err != nil {
		t.Fatal(err)
	}
	if log, err = eng.CashEvents(t.Context()); err != nil {
		t.Fatal(err)
	}
	if fx, why := log.DigestFX(was); fx.Major() != 136.36 || !strings.HasPrefix(why, "гривня подешевшала: 40,00 → 44,00 ₴ за $") {
		t.Errorf("у доларах курс зробив %v (%s), чекали 136,36", fx, why)
	}
}
