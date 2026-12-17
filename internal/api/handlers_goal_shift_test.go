package api

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"github.com/ODDsama/oddinvest/internal/domain"
	"github.com/ODDsama/oddinvest/internal/engine"
	"github.com/ODDsama/oddinvest/internal/store"
)

// Наскрізь: документ → добовий запис → порівняння. Запис робиться тими
// самими SnapshotOf і SaveMilestoneETAs, що в джобі, лише датою місяць тому
// й з удвічі меншим темпом — зсув мусить бути, і темп мусить його назвати.
func TestGoalShiftEndpoint(t *testing.T) {
	s, st, srv := fxShockServer(t)
	ctx := context.Background()
	get := func() engine.GoalShiftDoc {
		t.Helper()
		resp, body := do(t, "GET", srv.URL+"/api/goal-shift", "")
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("GET /api/goal-shift: %d %s", resp.StatusCode, body)
		}
		var out engine.GoalShiftDoc
		if err := json.Unmarshal([]byte(body), &out); err != nil {
			t.Fatal(err)
		}
		return out
	}
	if d := get(); d.Now != nil || len(d.Rows) != 0 {
		t.Fatalf("мети немає, а відповідь є: %+v", d)
	}

	deadline := time.Now().AddDate(10, 0, 0).Format("2006-01-02")
	if resp, body := do(t, "PUT", srv.URL+"/api/settings",
		`{"goal_amount":"300000","goal_currency":"UAH","goal_date":"`+deadline+`"}`); resp.StatusCode >= 300 {
		t.Fatalf("PUT settings: %d %s", resp.StatusCode, body)
	}
	id, err := st.AddCapitalMilestone(ctx, store.CapitalMilestone{Amount: 150_000_00, Currency: "UAH"})
	if err != nil {
		t.Fatal(err)
	}
	d := get()
	if d.Now == nil || d.Now.State != "date" || d.Since != "" || len(d.Rows) != 0 {
		t.Fatalf("дата є, записів ще немає: %+v", d)
	}

	doc, err := s.BuildState(ctx, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	past := domain.NewDate(time.Now()).AddMonthsClamp(-1)
	sn := store.SnapshotOf(past, doc)
	sn.FCPaceUAH /= 2
	if err := st.SaveSnapshot(ctx, sn); err != nil {
		t.Fatal(err)
	}
	if err := st.SaveMilestoneETAs(ctx, past, doc); err != nil {
		t.Fatal(err)
	}

	d = get()
	if len(d.Rows) != 1 || d.Rows[0].Key != "month" || d.Rows[0].From != past {
		t.Fatalf("чекали одне вікно «місяць тому»: %+v", d.Rows)
	}
	r := d.Rows[0]
	if r.Months == nil || r.Steps == nil {
		t.Fatalf("зсуву або причин немає: %+v", r)
	}
	if r.Steps.Pace >= 0 {
		t.Errorf("темп подвоївся, а дату ближче не зсунув: %+v", *r.Steps)
	}
	if x := r.Steps; x.Pace+x.Rate+x.Deval+x.FX+x.Goal+x.Capital != *r.Months {
		t.Errorf("кроки %+v не сходяться зі зсувом %d", *x, *r.Months)
	}
	if len(d.Milestones) != 1 || d.Milestones[0].ID != id || d.Milestones[0].Months == nil {
		t.Fatalf("рубіж: %+v", d.Milestones)
	}

	// Сума рубежу змінилась — стара дата відповідає на інше питання.
	if err := st.UpdateCapitalMilestone(ctx, store.CapitalMilestone{ID: id, Amount: 200_000_00, Currency: "UAH"}); err != nil {
		t.Fatal(err)
	}
	if d = get(); len(d.Milestones) != 0 {
		t.Errorf("зсув проти іншої суми: %+v", d.Milestones)
	}

	// Прогноз — не стан портфеля: у кривій «Як росте» йому не місце.
	if _, body := do(t, "GET", srv.URL+"/api/snapshots", ""); len(body) == 0 || containsFC(t, body) {
		t.Errorf("/api/snapshots віддає колонки прогнозу: %s", body)
	}
}

func containsFC(t *testing.T, body string) bool {
	t.Helper()
	var rows []map[string]any
	if err := json.Unmarshal([]byte(body), &rows); err != nil {
		t.Fatal(err)
	}
	for _, r := range rows {
		if _, ok := r[store.ForecastColPrefix+"goal_ym"]; ok {
			return true
		}
	}
	return false
}
