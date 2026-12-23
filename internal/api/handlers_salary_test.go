package api

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"
)

// Маршрут відповідає й перекладає суми у валюту звітності.
func TestSalaryRoute(t *testing.T) {
	ctx := context.Background()
	_, st, srv := fxShockServer(t)
	expenses := func() float64 {
		t.Helper()
		resp, err := http.Get(srv.URL + "/api/salary")
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		var d struct {
			Months   []json.RawMessage `json:"months"`
			Expenses float64           `json:"expenses_uah"`
		}
		if err := json.NewDecoder(resp.Body).Decode(&d); err != nil {
			t.Fatal(err)
		}
		if resp.StatusCode != http.StatusOK || len(d.Months) != 12 {
			t.Fatalf("%d, місяців %d", resp.StatusCode, len(d.Months))
		}
		return d.Expenses
	}
	for _, c := range []struct {
		key, value string
		want       float64
	}{
		{"monthly_expenses", "60000", 60_000},
		{"report_currency", "USD", 1_000}, // курс у fxShockServer — 60 ₴
	} {
		if err := st.SetSetting(ctx, c.key, c.value); err != nil {
			t.Fatal(err)
		}
		if got := expenses(); got != c.want {
			t.Errorf("%s=%s: витрати %v, чекали %v", c.key, c.value, got, c.want)
		}
	}
}
