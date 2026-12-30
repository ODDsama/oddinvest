package jobs

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ODDsama/oddinvest/internal/domain"
	"github.com/ODDsama/oddinvest/internal/nbu"
	"github.com/ODDsama/oddinvest/internal/state"
	"github.com/ODDsama/oddinvest/internal/store"
)

// TestFleetRefreshesOnceAndPersistsEach — межа флоту: довідник НБУ
// тягнеться ОДИН раз на прогін, а знімок і дамп дістає КОЖЕН портфель у
// своє місце.
func TestFleetRefreshesOnceAndPersistsEach(t *testing.T) {
	// Лічимо саме запити ДОВІДНИКА: відколи його збій не обриває курсів,
	// аукціонів і ІСЦ (RefreshAll), прогін робить і їх — але кожен теж
	// рівно раз на флот, і межу стереже саме довідник.
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.URL.Path, "depo_securities") {
			calls.Add(1)
		}
		http.Error(w, "лежить", http.StatusInternalServerError)
	}))
	t.Cleanup(srv.Close)

	dir := t.TempDir()
	st, err := store.Open(filepath.Join(dir, "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	wid, err := st.AddPortfolio(context.Background(), "peer", "Колега")
	if err != nil {
		t.Fatal(err)
	}
	build := func(context.Context, time.Time) (*state.Doc, error) { return &state.Doc{}, nil }
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	nc := nbu.New(srv.URL)
	mainBackup := filepath.Join(dir, "oddinvest-backup.json")
	peerBackup := filepath.Join(dir, "portfolios", "peer", "oddinvest-backup.json")
	main := New(st, nc, nil, nil, build, log, mainBackup)
	peer := New(st.For(wid), nc, nil, nil, build, log, peerBackup)
	main.pause, peer.pause = 0, 0

	f := NewFleet(main)
	f.Add("peer", peer)
	ctx := context.Background()
	f.dailyRun(ctx)

	// Один прогін — один запит довідника. Два означали б, що сателіт тягне
	// довідник сам.
	if n := calls.Load(); n != 1 {
		t.Errorf("запитів довідника НБУ %d, хочемо 1", n)
	}
	today := domain.NewDate(time.Now().In(main.loc))
	for _, s := range []*store.Store{st, st.For(wid)} {
		snaps, err := s.ListSnapshots(ctx, today, today)
		if err != nil {
			t.Fatal(err)
		}
		if len(snaps) != 1 {
			t.Errorf("портфель %d: знімків %d, хочемо 1", s.Portfolio(), len(snaps))
		}
	}
	for _, p := range []string{mainBackup, peerBackup} {
		if _, err := os.Stat(p); err != nil {
			t.Errorf("дампа немає: %v", err)
		}
	}

	// Після Remove сателіт у прогоні не бере участі: його знімок за
	// «завтра» не зʼявиться. Перевіряємо простіше — через довідник:
	// прогін лишається одним походом до НБУ, а руйнувати годинник тут нема
	// чим.
	f.Remove("peer")
	if got := len(f.runners()); got != 1 {
		t.Errorf("після Remove у флоті %d, хочемо 1", got)
	}
}

// Наздоганяти треба, коли знімка за сьогодні бракує ХОЧ ОДНОМУ портфелю.
// Доти перевірявся лише головний: сателіт, чий знімок не записався,
// лишався без точки на кривій до наступної доби.
func TestNeedsCatchUpLooksAtEveryPortfolio(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	ctx := context.Background()
	wid, err := st.AddPortfolio(ctx, "peer", "Колега")
	if err != nil {
		t.Fatal(err)
	}
	build := func(context.Context, time.Time) (*state.Doc, error) { return &state.Doc{}, nil }
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	main := New(st, nil, nil, nil, build, log, "")
	peer := New(st.For(wid), nil, nil, nil, build, log, "")
	f := NewFleet(main)
	f.Add("peer", peer)
	if err := main.Snapshot(ctx); err != nil {
		t.Fatal(err)
	}
	if !f.needsCatchUp(ctx) {
		t.Error("у сателіта знімка за сьогодні немає — наздоганяти треба")
	}
	if err := peer.Snapshot(ctx); err != nil {
		t.Fatal(err)
	}
	if f.needsCatchUp(ctx) {
		t.Error("знімки є в усіх — наздоганяти нема чого")
	}
}

// Знімок за сьогодні вже є, але записала його попередня версія — при старті
// кожному портфелю дописується «Треба» й дата мети, і НБУ задля цього не
// турбують. Гроші дня лишаються ранковими — і після перезапуску, і після
// повтору прогону: рухи того дня «за 30 днів» і «Що змінилось» додають до них
// самі, і в переписаному рядку ті самі гроші рахувались би двічі.
func TestStartCompletesTodaySnapshot(t *testing.T) {
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls.Add(1)
		http.Error(w, "лежить", http.StatusInternalServerError)
	}))
	t.Cleanup(srv.Close)
	main, st := dailyRunner(t, srv.URL, "")
	ctx := context.Background()
	wid, err := st.AddPortfolio(ctx, "peer", "Колега")
	if err != nil {
		t.Fatal(err)
	}
	mid, err := st.AddCapitalMilestone(ctx, store.CapitalMilestone{Name: "Пів шляху", Amount: 100_00, Currency: "UAH"})
	if err != nil {
		t.Fatal(err)
	}
	uah := func(v float64) state.Money { return state.Major(v, "UAH") }
	need := 500.0
	build := func(context.Context, time.Time) (*state.Doc, error) {
		return &state.Doc{FundsUAH: uah(2), MonthTargetUAH: uah(400), ActualMonthlyUAH: uah(300),
			Forecast: &state.Forecast{GoalAmount: uah(1000), Rows: []state.ForecastRow{
				{Key: "realistic", RequiredTotalMonthly: uah(need)},
				{Key: "actual", GoalMonths: 5, ContribMonthly: uah(300)}}},
		}, nil
	}
	main.build = func(ctx context.Context, now time.Time) (*state.Doc, error) {
		doc, err := build(ctx, now)
		doc.CapitalMilestones = []state.CapitalMilestone{{ID: mid, AmountUAH: uah(100), AmountNative: uah(100),
			Currency: "UAH", ActualMonths: 3}}
		return doc, err
	}
	peer := New(st.For(wid), main.nbu, nil, nil, build, main.log, "")
	f := NewFleet(main)
	f.Add("peer", peer)
	today := domain.NewDate(time.Now().In(main.loc))
	stores := []*store.Store{st, st.For(wid)}
	for _, s := range stores {
		// Темп — старою формулою: дата мети з ним уже не пояснювалась би.
		if err := s.SaveSnapshot(ctx, store.Snapshot{Date: today, FundsUAH: 1_00,
			MonthNeedUAH: -1, MonthTargetUAH: 7_00, FCGoalYM: -1, FCPaceUAH: 7_00}); err != nil {
			t.Fatal(err)
		}
	}
	check := func(when string) {
		t.Helper()
		for _, s := range stores {
			snaps, err := s.ListSnapshots(ctx, today, today)
			if err != nil || len(snaps) != 1 {
				t.Fatalf("%s, портфель %d: %+v (%v)", when, s.Portfolio(), snaps, err)
			}
			sn := snaps[0]
			if sn.FundsUAH != 1_00 {
				t.Errorf("%s, портфель %d: ранкові гроші переписано: %d", when, s.Portfolio(), sn.FundsUAH)
			}
			if sn.MonthNeedUAH != int64(need*100) || sn.MonthTargetUAH != 400_00 || sn.FCPaceUAH != 300_00 ||
				sn.FCGoalYM != store.GoalYM(today, 5) {
				t.Errorf("%s, портфель %d: про мету не дописано: %+v", when, s.Portfolio(), sn)
			}
		}
	}
	if f.catchUp(ctx) {
		t.Error("оновлення НБУ не було, а воно «впало»")
	}
	if n := calls.Load(); n != 0 {
		t.Errorf("запитів до НБУ %d, а знімок дописується з бази", n)
	}
	check("старт")
	if etas, err := st.ListMilestoneETAs(ctx); err != nil || len(etas) != 1 {
		t.Errorf("дати рубежів: %+v (%v)", etas, err)
	}
	need = 900
	f.dailyRun(ctx)
	check("повтор прогону")
}
