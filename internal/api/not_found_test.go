package api

import (
	"net/http"
	"strings"
	"testing"
)

// Валюта без курсу — помилка запиту, а не «зламався сервер».
func TestBalancerNamesUnknownCurrency(t *testing.T) {
	srv, _ := testServer(t)
	resp, b := do(t, "GET", srv.URL+"/api/balancer?amount=100&currency=GBP", "")
	if resp.StatusCode != http.StatusBadRequest || !strings.Contains(b, "сума: немає курсу для GBP") {
		t.Errorf("%d %s", resp.StatusCode, b)
	}
}

// Поповнення живе за адресою свого вкладу. Правка через чужий розбирала суму в
// його валюті й звіряла дату з його строком, а записувалась сюди.
func TestTopupAnswersOnlyUnderItsDeposit(t *testing.T) {
	srv, _ := guardServer(t)
	if resp, b := do(t, "POST", srv.URL+"/api/term-deposits", guardBody(
		`{"currency":"USD","principal":"100","rate_pct":"2","open_date":"@-60","maturity_date":"@300"}`)); resp.StatusCode != http.StatusCreated {
		t.Fatalf("вклад: %d %s", resp.StatusCode, b)
	}
	for _, c := range []struct{ method, body string }{
		{"PUT", `{"date":"@-10","amount":"7"}`}, {"DELETE", ""},
	} {
		resp, b := do(t, c.method, srv.URL+"/api/term-deposits/2/topups/1", guardBody(c.body))
		if resp.StatusCode != http.StatusNotFound || !strings.Contains(b, "поповнення вкладу: не знайдено") {
			t.Errorf("%s: %d %s", c.method, resp.StatusCode, b)
		}
	}
	if _, b := do(t, "GET", srv.URL+"/api/term-deposits", ""); !strings.Contains(b, `"100.00","currency":"UAH"`) {
		t.Errorf("поповнення першого вкладу змінилось: %s", b)
	}
}
