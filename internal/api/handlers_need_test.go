package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"testing"

	money "github.com/Rhymond/go-money"

	"github.com/ODDsama/oddinvest/internal/store"
)

func TestNeedRoute(t *testing.T) {
	ctx := context.Background()
	_, st, srv := fxShockServer(t)
	get := func(q url.Values, want int) map[string]any {
		t.Helper()
		resp, err := http.Get(srv.URL + "/api/need?" + q.Encode())
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		var m map[string]any
		if err := json.NewDecoder(resp.Body).Decode(&m); err != nil {
			t.Fatal(err)
		}
		if resp.StatusCode != want {
			t.Fatalf("%v: %d %v, чекали %d", q, resp.StatusCode, m["error"], want)
		}
		return m
	}
	if _, err := st.AddReserveOp(ctx, store.ReserveOp{Date: "2026-01-01", Amount: 60_000_000, Currency: money.UAH}); err != nil {
		t.Fatal(err)
	}
	if d := get(url.Values{"amount": {"6000"}}, 200); d["amount_uah"] != 6000.0 || d["short_uah"] != nil {
		t.Errorf("гривнями: %v", d)
	}
	if err := st.SetSetting(ctx, "report_currency", "USD"); err != nil {
		t.Fatal(err)
	}
	// Курс у fxShockServer — 60 ₴ за долар: сума їде й повертається доларами.
	if d := get(url.Values{"amount": {"100"}, "currency": {"USD"}}, 200); d["amount_uah"] != 100.0 {
		t.Errorf("доларами: %v", d["amount_uah"])
	}
	for _, q := range []url.Values{{"amount": {"-5"}}, {"amount": {"abc"}}, {"by": {"скоро"}},
		{"by": {"2020-01-01"}}, {"bid": {"UA1"}}} {
		get(q, 400)
	}
}
