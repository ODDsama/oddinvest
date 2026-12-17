package api

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"
)

// Маршрут віддає запас, відхиляє чуже джерело доходу й перекладає суми у
// валюту звітності — останнє забути найлегше.
func TestRunwayRoute(t *testing.T) {
	ctx := context.Background()
	_, st, srv := fxShockServer(t)
	get := func(path string, want int) map[string]any {
		t.Helper()
		resp, err := http.Get(srv.URL + path)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		if resp.StatusCode != want {
			t.Fatalf("%s: %d, чекали %d", path, resp.StatusCode, want)
		}
		var m map[string]any
		if err := json.NewDecoder(resp.Body).Decode(&m); err != nil {
			t.Fatal(err)
		}
		return m
	}
	if err := st.SetSetting(ctx, "monthly_expenses", "60000"); err != nil {
		t.Fatal(err)
	}
	if v := get("/api/runway", 200)["spend_uah"]; v != 60000.0 {
		t.Errorf("витрати %v", v)
	}
	if err := st.SetSetting(ctx, "report_currency", "USD"); err != nil {
		t.Fatal(err)
	}
	// Курс у fxShockServer — 60 ₴ за долар.
	if v := get("/api/runway", 200)["spend_uah"]; v != 1000.0 {
		t.Errorf("витрати в доларах %v", v)
	}
	get("/api/runway?lost=77", 400)
	get("/api/runway?lost=abc", 400)
}
