package api

import (
	"net/http"
	"strings"
	"testing"

	"github.com/ODDsama/oddinvest/internal/store"
)

// «Такий уже є» — 409 одним реченням, без тексту SQLite і без питання: згода тут
// нічого не змінить.
func TestTakenIsSaidOnce(t *testing.T) {
	h := newWritesHub(t)
	send := func(method, path, body string) (int, string) {
		t.Helper()
		return h.do(t, store.MainSlug, method, h.fill(store.MainSlug, path), h.fill(store.MainSlug, body))
	}
	for _, r := range [][2]string{
		{"npf-accounts", `{"name":"Другий"}`},
		{"npf-nav", `{"npf_id":$npf,"points":[{"date":"@-9","nav":"2.5"},{"date":"@-8","nav":"2.5"}]}`},
		{"fund-prices", `{"fund_id":$fund,"points":[{"date":"@-9","price":"10"},{"date":"@-8","price":"10"}]}`},
		{"debt-marks", `{"debt_id":"$card","date":"@-9","balance":"-40"}`},
		{"debt-marks", `{"debt_id":"$card","date":"@-8","balance":"-40"}`},
		{"plan/receipts", `{"flow_id":$flow,"month":"$month","amount":"900"}`},
		{"reserve/offers", `{"broker":"nord","isin":"UA4000227748"}`},
	} {
		if code, b := send("POST", r[0], r[1]); code != http.StatusCreated {
			t.Fatalf("%s: %d %s", r[0], code, b)
		}
	}
	for _, c := range []struct{ method, path, body, want string }{
		{"POST", "npf-accounts", `{"name":"Другий"}`, "рахунок у фонді «Другий» уже є"},
		{"PUT", "npf-accounts/$npf", `{"name":"Другий"}`, "фонд із назвою «Другий» уже є, а обʼєднати два фонди не можна"},
		{"PUT", "npf-nav/1", `{"date":"@-8","nav":"2.5"}`, "точка на @-8 уже є"},
		{"PUT", "fund-prices/1", `{"date":"@-8","price":"10"}`, "позначка на @-8 уже є"},
		{"PUT", "debt-marks/1", `{"date":"@-8","debt_id":"$card","balance":"-40"}`, "звірка на @-8 уже є"},
		{"POST", "plan/receipts", `{"flow_id":$flow,"month":"$month","amount":"900"}`, "надходження за цей місяць уже відмічено"},
		{"POST", "reserve/offers", `{"broker":"nord","isin":"UA4000227748"}`, "цей папір у цього брокера вже відмічено"},
		{"POST", "reserve/loans", `{"op_id":$lent}`, "це зняття вже позика"},
		{"POST", "portfolios", `{"slug":"other","name":"Ще"}`, "портфель «other» уже є"},
	} {
		code, b := send(c.method, c.path, c.body)
		if want := `{"error":"` + guardBody(c.want) + `"}`; code != http.StatusConflict || strings.TrimSpace(b) != want {
			t.Errorf("%s %s: %d %s, чекали 409 %s", c.method, c.path, code, b, want)
		}
	}
}
