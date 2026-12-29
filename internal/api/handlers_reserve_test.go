package api

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/ODDsama/oddinvest/internal/engine"
)

// Чи зняття це, вирішує СЕРВЕР, і сума з комою — теж сума.
//
// Форма типово шле loan:true з будь-яким рухом. Доти знак дивилась вона сама
// через Number(), для якого «-500,50» — не число: зняття записувалось без
// позики, і повертати її не нагадував ніхто.
func TestReserveLoanFollowsSignOfAmount(t *testing.T) {
	srv, _ := testServer(t)
	loans := func() (out []struct {
		Taken engine.MoneyJSON `json:"taken"`
	}) {
		t.Helper()
		_, b := do(t, "GET", srv.URL+"/api/reserve/loans", "")
		if err := json.Unmarshal([]byte(b), &out); err != nil {
			t.Fatalf("%v: %s", err, b)
		}
		return out
	}
	add := func(amount string) {
		t.Helper()
		if resp, b := do(t, "POST", srv.URL+"/api/reserve",
			`{"amount":"`+amount+`","currency":"UAH","loan":true}`); resp.StatusCode != http.StatusCreated {
			t.Fatalf("%s: %d %s", amount, resp.StatusCode, b)
		}
	}
	add("1000,50")
	if got := loans(); len(got) != 0 {
		t.Fatalf("поповнення стало позикою: %+v", got)
	}
	add("-500,50")
	if got := loans(); len(got) != 1 || got[0].Taken.Amount != "500.50" {
		t.Errorf("зняття 500,50 мало стати позикою: %+v", got)
	}
}
