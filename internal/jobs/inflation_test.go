package jobs

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/ODDsama/oddinvest/internal/nbu"
	"github.com/ODDsama/oddinvest/internal/store"
)

// cpiNBU — НБУ, що віддає ІСЦ лише за місяці зі списку published.
//
// Ключ у списку — параметр date= (тобто МІСЯЦЬ ПІСЛЯ звітного), бо саме
// його бачить сервер; так тест заразом стереже й сам зсув. Решта місяців
// — порожній масив, тобто «ще не опубліковано».
func cpiNBU(t *testing.T, published map[string]float64, asked *[]string) string {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		d := r.URL.Query().Get("date")
		if asked != nil {
			*asked = append(*asked, d)
		}
		mom, ok := published[d]
		if !ok {
			w.Write([]byte(`[]`))
			return
		}
		fmt.Fprintf(w, `[
		  {"id_api":"prices_price_cpi_","mcrd081":"Total","ku":null,"tzep":"PCPM_","value":%v},
		  {"id_api":"prices_price_cpi_","mcrd081":"Total","ku":null,"tzep":"PCCM_","value":9.9}
		]`, mom)
	}))
	t.Cleanup(srv.Close)
	return srv.URL
}

func monthsAgo(loc *time.Location, n int) string {
	// Від першого числа: 31-го «мінус місяць» перескочив би короткий.
	now := time.Now().In(loc)
	return monthOf(time.Date(now.Year(), now.Month()-time.Month(n), 1, 0, 0, 0, 0, loc))
}

func TestRefreshCPIAdvancesWatermark(t *testing.T) {
	r, st := dailyRunner(t, "", "")
	ctx := context.Background()

	// Опубліковано два останні завершені місяці.
	one, two := monthsAgo(r.loc, 1), monthsAgo(r.loc, 2)
	published := map[string]float64{
		strings.ReplaceAll(nextMonth(one), "-", ""): 1.4,
		strings.ReplaceAll(nextMonth(two), "-", ""): 0.6,
	}
	r.nbu = nbu.New(cpiNBU(t, published, nil))

	// Знак стоїть на три місяці назад — джоба мусить дійти до останнього.
	if err := st.SetAppState(ctx, cpiWatermark, monthsAgo(r.loc, 3)); err != nil {
		t.Fatal(err)
	}
	if err := r.RefreshCPI(ctx); err != nil {
		t.Fatal(err)
	}

	mark, err := st.GetAppState(ctx, cpiWatermark)
	if err != nil {
		t.Fatal(err)
	}
	if mark != one {
		t.Fatalf("знак = %q, хочемо %q", mark, one)
	}
	n, err := st.CPIMonthCount(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if n != 2 {
		t.Fatalf("збережено місяців %d, хочемо 2", n)
	}
}

// TestRefreshCPIStopsAtUnpublishedMonth — перший тиждень кожного місяця
// ІСЦ за попередній ще не вийшов. Це не помилка, знак не рухається, і
// завтра джоба спробує той самий місяць знову.
func TestRefreshCPIStopsAtUnpublishedMonth(t *testing.T) {
	r, st := dailyRunner(t, "", "")
	ctx := context.Background()

	two := monthsAgo(r.loc, 2)
	published := map[string]float64{strings.ReplaceAll(nextMonth(two), "-", ""): 0.6}
	r.nbu = nbu.New(cpiNBU(t, published, nil))

	if err := st.SetAppState(ctx, cpiWatermark, monthsAgo(r.loc, 3)); err != nil {
		t.Fatal(err)
	}
	if err := r.RefreshCPI(ctx); err != nil {
		t.Fatalf("неопублікований місяць не мусить бути помилкою: %v", err)
	}

	mark, err := st.GetAppState(ctx, cpiWatermark)
	if err != nil {
		t.Fatal(err)
	}
	if mark != two {
		t.Fatalf("знак = %q, хочемо %q — він мусить стояти на останньому ОПУБЛІКОВАНОМУ", mark, two)
	}
}

// TestRefreshCPIWithoutWatermarkTakesLastMonthOnly — на свіжій базі
// добова джоба не перебирає роки: історію добирає бекфіл.
func TestRefreshCPIWithoutWatermarkTakesLastMonthOnly(t *testing.T) {
	r, st := dailyRunner(t, "", "")
	ctx := context.Background()

	var asked []string
	one := monthsAgo(r.loc, 1)
	published := map[string]float64{strings.ReplaceAll(nextMonth(one), "-", ""): 1.4}
	r.nbu = nbu.New(cpiNBU(t, published, &asked))

	if err := r.RefreshCPI(ctx); err != nil {
		t.Fatal(err)
	}
	if len(asked) != 1 {
		t.Fatalf("запитів %d, хочемо 1: %v", len(asked), asked)
	}
	n, _ := st.CPIMonthCount(ctx)
	if n != 1 {
		t.Fatalf("збережено місяців %d", n)
	}
}

// TestBackfillCPISkipsMissingMonths — ряд НБУ починається близько 2008
// року, тож давні місяці законно порожні. Бекфіл їх РАХУЄ й іде далі —
// протилежно до RefreshCPI, і протилежність навмисна.
func TestBackfillCPISkipsMissingMonths(t *testing.T) {
	r, st := dailyRunner(t, "", "")
	ctx := context.Background()

	one := monthsAgo(r.loc, 1)
	published := map[string]float64{strings.ReplaceAll(nextMonth(one), "-", ""): 1.4}
	r.nbu = nbu.New(cpiNBU(t, published, nil))

	if err := r.BackfillCPI(ctx, 1); err != nil {
		t.Fatalf("порожні місяці не мусять валити бекфіл: %v", err)
	}
	n, err := st.CPIMonthCount(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if n != 1 {
		t.Fatalf("збережено місяців %d, хочемо 1", n)
	}
}

func TestBackfillCPISkipsWhenThick(t *testing.T) {
	r, st := dailyRunner(t, "", "")
	ctx := context.Background()

	var asked []string
	r.nbu = nbu.New(cpiNBU(t, nil, &asked))
	if err := st.SaveCPI(ctx, store.CPIPoint{Period: "2024-12", MoMBP: 140, YoYBP: 1200}); err != nil {
		t.Fatal(err)
	}

	r.BackfillCPIIfThin(ctx, 10, 1) // маємо 1, треба 1 — тягнути нема чого
	if len(asked) != 0 {
		t.Fatalf("бекфіл побіг при достатній історії: %v", asked)
	}
}

// TestRefreshCPIFillsGaps — ряд із діркою латається добовим прогоном.
//
// Без цього ряд із провалами лишався б таким назавжди: водяний знак
// стоїть на останньому місяці, і до старих ніхто не повертається. Ціна не
// абстрактна — на бойовому 32 пропущені місяці занизили інфляцію на
// 2.8 в.п., і мовчки.
func TestRefreshCPIFillsGaps(t *testing.T) {
	r, st := dailyRunner(t, "", "")
	ctx := context.Background()

	// Ряд із діркою посередині: три місяці є, одного бракує.
	months := []string{monthsAgo(r.loc, 4), monthsAgo(r.loc, 3), monthsAgo(r.loc, 2), monthsAgo(r.loc, 1)}
	published := map[string]float64{}
	for i, m := range months {
		published[strings.ReplaceAll(nextMonth(m), "-", "")] = float64(i) + 1
		if i == 1 {
			continue // цей місяць у базу не кладемо — це й буде дірка
		}
		if err := st.SaveCPI(ctx, store.CPIPoint{Period: m, MoMBP: 100, YoYBP: 900}); err != nil {
			t.Fatal(err)
		}
	}
	r.nbu = nbu.New(cpiNBU(t, published, nil))
	if err := st.SetAppState(ctx, cpiWatermark, months[len(months)-1]); err != nil {
		t.Fatal(err)
	}

	if err := r.RefreshCPI(ctx); err != nil {
		t.Fatal(err)
	}
	n, err := st.CPIMonthCount(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if n != len(months) {
		t.Fatalf("після латання місяців %d, хочемо %d", n, len(months))
	}
}

// TestFetchCPIRetriesOnce — НБУ тротлить цей ендпойнт (перевірено на
// бойовому: 88 запитів зі 133 пройшли, решта дістала 503 суцільними
// блоками). Одна повторна спроба перетворює це з дірки в ряду на затримку.
func TestFetchCPIRetriesOnce(t *testing.T) {
	r, _ := dailyRunner(t, "", "")
	var hits int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		hits++
		if hits == 1 {
			http.Error(w, "throttled", http.StatusServiceUnavailable)
			return
		}
		w.Write([]byte(`[
		  {"id_api":"prices_price_cpi_","mcrd081":"Total","ku":null,"tzep":"PCPM_","value":1.4},
		  {"id_api":"prices_price_cpi_","mcrd081":"Total","ku":null,"tzep":"PCCM_","value":12.0}
		]`))
	}))
	defer srv.Close()
	r.nbu = nbu.New(srv.URL)

	p, err := r.fetchCPI(context.Background(), "2024-12")
	if err != nil {
		t.Fatalf("повторна спроба не врятувала: %v", err)
	}
	if p.MoMBP != 140 || hits != 2 {
		t.Fatalf("м/м=%d, запитів %d", p.MoMBP, hits)
	}
}

// TestFetchCPIDoesNotRetryUnpublished — порожній місяць це ВІДПОВІДЬ, а
// не збій: повторювати його означало б подвоїти запити щоразу, коли
// новий місяць іще не вийшов.
func TestFetchCPIDoesNotRetryUnpublished(t *testing.T) {
	r, _ := dailyRunner(t, "", "")
	var hits int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		hits++
		w.Write([]byte(`[]`))
	}))
	defer srv.Close()
	r.nbu = nbu.New(srv.URL)

	if _, err := r.fetchCPI(context.Background(), "2026-08"); !errors.Is(err, nbu.ErrCPINotPublished) {
		t.Fatalf("хотіли ErrCPINotPublished, маємо %v", err)
	}
	if hits != 1 {
		t.Fatalf("неопублікований місяць запитано %d разів", hits)
	}
}

// Ведучі місяці — теж дірка. Бекфіл, якому НБУ не віддав перших років,
// лишав ряд, що починається пізніше за горизонт; CPIGaps бачить лише
// дірки МІЖ крайніми точками, а BackfillCPIIfThin на 100+ місяцях більше
// не запускається — тож початок ряду не добирався ніколи.
func TestRefreshCPIFillsLeadingMonths(t *testing.T) {
	r, st := dailyRunner(t, "", "")
	ctx := context.Background()
	// Горизонт — CPIHistoryYears від останнього завершеного місяця; ряд
	// починається на два місяці пізніше.
	first := prevMonth(monthOf(time.Now().In(r.loc)))
	for i := 0; i < CPIHistoryYears*12; i++ {
		first = prevMonth(first)
	}
	missing := []string{first, nextMonth(first)}
	start := nextMonth(missing[1])
	published := map[string]float64{}
	for _, m := range missing {
		published[strings.ReplaceAll(nextMonth(m), "-", "")] = 1
	}
	// Суцільний ряд від start до останнього місяця — наповнений (понад
	// CPIBackfillMinMonths), дірок посередині немає.
	for m := start; m <= monthsAgo(r.loc, 1); m = nextMonth(m) {
		if err := st.SaveCPI(ctx, store.CPIPoint{Period: m, MoMBP: 100, YoYBP: 900}); err != nil {
			t.Fatal(err)
		}
	}
	if err := st.SetAppState(ctx, cpiWatermark, monthsAgo(r.loc, 1)); err != nil {
		t.Fatal(err)
	}
	r.nbu = nbu.New(cpiNBU(t, published, nil))
	if err := r.fillCPIGaps(ctx); err != nil {
		t.Fatal(err)
	}
	pts, err := st.CPISince(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	if len(pts) == 0 || pts[0].Period != first {
		t.Errorf("ряд мав почитатись із %s, починається з %+v", first, pts[0])
	}
}
