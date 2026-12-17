package api

import (
	"context"
	"encoding/json"
	"math"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/ODDsama/oddinvest/internal/domain"
)

type goalSummary struct {
	Settings struct {
		Amount   *float64 `json:"goal_amount"`
		Currency string   `json:"goal_currency"`
		UAH      *float64 `json:"goal_amount_uah"`
	} `json:"settings"`
	Forecast struct {
		GoalAmount float64 `json:"goal_amount"`
	} `json:"forecast"`
}

// Мета в доларах їде за курсом сама; спадковий гривневий ключ (його пише
// Home Assistant) і далі приймається — і робить мету гривневою, а не
// лишає його гривні під знаком долара.
func TestCapitalGoalCurrency(t *testing.T) {
	srv, st := testServer(t)
	ctx := context.Background()
	today := domain.NewDate(time.Now())
	put := func(body string, want int) {
		t.Helper()
		if resp, b := do(t, "PUT", srv.URL+"/api/settings", body); resp.StatusCode != want {
			t.Fatalf("%s: %d %s", body, resp.StatusCode, b)
		}
	}
	read := func() goalSummary {
		t.Helper()
		var got goalSummary
		_, body := do(t, "GET", srv.URL+"/api/summary", "")
		if err := json.Unmarshal([]byte(body), &got); err != nil {
			t.Fatal(err)
		}
		if got.Settings.UAH == nil || got.Settings.Amount == nil {
			t.Fatalf("мета не дійшла до документа: %s", body)
		}
		return got
	}
	rate := func(r int64) {
		t.Helper()
		if err := st.SaveRate(ctx, "USD", r, today); err != nil {
			t.Fatal(err)
		}
	}

	rate(40_0000)
	put(`{"goal_amount":"100000","goal_currency":"USD","goal_date":"`+
		time.Now().AddDate(5, 0, 0).Format("2006-01-02")+`"}`, http.StatusNoContent)
	if got := read(); *got.Settings.Amount != 100_000 || got.Settings.Currency != "USD" ||
		math.Abs(*got.Settings.UAH-4_000_000) > 0.01 || math.Abs(got.Forecast.GoalAmount-4_000_000) > 0.01 {
		t.Errorf("$100 000 × 40: %+v", got)
	}
	rate(50_0000)
	if got := read(); math.Abs(got.Forecast.GoalAmount-5_000_000) > 0.01 {
		t.Errorf("курс зрушив, а мета в прогнозі %v", got.Forecast.GoalAmount)
	}
	put(`{"goal_currency":"usd"}`, http.StatusBadRequest)

	put(`{"goal_amount_uah":"750000"}`, http.StatusNoContent)
	if got := read(); *got.Settings.Amount != 750_000 || got.Settings.Currency != "UAH" ||
		*got.Settings.UAH != 750_000 {
		t.Errorf("запис із Home Assistant: %+v", got.Settings)
	}
}

func TestCapitalMilestonesCRUD(t *testing.T) {
	srv, _ := testServer(t)
	url := srv.URL + "/api/capital-milestones"
	for _, bad := range []string{
		`{"amount":"0"}`, `{"amount":"-5"}`, `{"amount":"10","currency":"GBP"}`,
		`{"amount":"10","due_date":"завтра"}`,
	} {
		if resp, _ := do(t, "POST", url, bad); resp.StatusCode != http.StatusBadRequest {
			t.Errorf("%s: %d, а мало бути 400", bad, resp.StatusCode)
		}
	}
	resp, b := do(t, "POST", url, `{"amount":"50000","currency":"USD","due_date":"2028-01-01"}`)
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("створення: %d %s", resp.StatusCode, b)
	}
	var created struct {
		ID int64 `json:"id"`
	}
	if err := json.Unmarshal([]byte(b), &created); err != nil {
		t.Fatal(err)
	}
	one := url + "/" + strconv.FormatInt(created.ID, 10)
	if resp, b := do(t, "PUT", one, `{"name":"Половина","amount":"60000","currency":"EUR"}`); resp.StatusCode != http.StatusNoContent {
		t.Fatalf("правка: %d %s", resp.StatusCode, b)
	}
	if _, b := do(t, "GET", url, ""); !strings.Contains(b, "Половина") ||
		!strings.Contains(b, "EUR") || strings.Contains(b, "2028") {
		t.Errorf("правка — повна заміна рядка, дата мала зникнути: %s", b)
	}
	if resp, _ := do(t, "DELETE", one, ""); resp.StatusCode != http.StatusNoContent {
		t.Errorf("видалення: %d", resp.StatusCode)
	}
	if resp, _ := do(t, "DELETE", one, ""); resp.StatusCode != http.StatusNotFound {
		t.Errorf("повторне видалення: %d", resp.StatusCode)
	}
}
