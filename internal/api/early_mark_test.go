package api

import (
	"fmt"
	"math"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/ODDsama/oddinvest/internal/domain"
)

func markPayment(t *testing.T, url, isin string, due domain.Date) (int, string) {
	t.Helper()
	resp, b := do(t, "POST", url+"/api/payments/status", fmt.Sprintf(`{"isin":%q,"pay_date":%q,"status":"received"}`, isin, due))
	return resp.StatusCode, b
}

// Купон, що вже прийшов, належить тому, хто мав папір до сьогодні. Відмічений на
// паперах, куплених сьогодні, він не дав би нічого, а рядок зник би мовчки.
func TestMarkOfPaperBoughtTodayIsRefused(t *testing.T) {
	srv, st := testServer(t)
	seed(t, st)
	today := domain.NewDate(time.Now())
	lot := func(on domain.Date) {
		t.Helper()
		if resp, b := do(t, "POST", srv.URL+"/api/lots", fmt.Sprintf(
			`{"isin":"UA4000227748","qty":10,"price_per_bond":"1000","buy_date":%q,"channel":"nord"}`, on)); resp.StatusCode != http.StatusCreated {
			t.Fatalf("лот: %d %s", resp.StatusCode, b)
		}
	}
	lot(today)
	if code, b := markPayment(t, srv.URL, "UA4000227748", seedCoupon()); code != http.StatusBadRequest || !strings.Contains(b, "куплено сьогодні") {
		t.Errorf("купон на щойно куплені папери: %d %s", code, b)
	}
	lot(today.AddDays(-30))
	if code, b := markPayment(t, srv.URL, "UA4000227748", seedCoupon()); code != http.StatusNoContent {
		t.Errorf("купон на куплені раніше: %d %s", code, b)
	}
	if _, b := do(t, "GET", srv.URL+"/api/calendar?from="+string(seedCoupon()), ""); !strings.Contains(b, `"amount":"827.50"`) {
		t.Errorf("прийшло на десять паперів із двадцяти, а календар каже %s", b)
	}
	// Не папір — не питання: пенсійна виплата відмічається, як і доти.
	if resp, b := do(t, "POST", srv.URL+"/api/npf-accounts", fmt.Sprintf(
		`{"name":"НПФ","nav":"10","nav_date":%q,"access_date":%q}`, today.AddDays(-5), today.AddDays(40))); resp.StatusCode != http.StatusCreated {
		t.Fatalf("рахунок НПФ: %d %s", resp.StatusCode, b)
	}
	if resp, b := do(t, "POST", srv.URL+"/api/npf", fmt.Sprintf(`{"npf_id":1,"date":%q,"units":"100","amount":"1000"}`, today)); resp.StatusCode != http.StatusCreated {
		t.Fatalf("внесок НПФ: %d %s", resp.StatusCode, b)
	}
	if code, b := markPayment(t, srv.URL, "npf:1", today.AddDays(40)); code != http.StatusNoContent {
		t.Errorf("пенсійна виплата: %d %s", code, b)
	}
	// Погашення забирає папір зовсім, тож куплене сьогодні лишилось би ні з чим.
	redeem := func(want int, why string) {
		t.Helper()
		if code, b := markPayment(t, srv.URL, "UA4000227748", seedMaturity()); code != want || want != http.StatusNoContent && !strings.Contains(b, "забирає папір цілком") {
			t.Errorf("погашення, %s: %d %s", why, code, b)
		}
	}
	redeem(http.StatusBadRequest, "поки є куплене сьогодні")
	do(t, "DELETE", srv.URL+"/api/lots/1", "")
	if resp, b := do(t, "POST", srv.URL+"/api/sales", fmt.Sprintf(
		`{"lot_id":2,"qty":4,"clean_per_bond":"1000","sale_date":%q}`, today)); resp.StatusCode != http.StatusCreated {
		t.Fatalf("продаж: %d %s", resp.StatusCode, b)
	}
	redeem(http.StatusBadRequest, "поки є продане сьогодні")
	do(t, "DELETE", srv.URL+"/api/sales/1", "")
	redeem(http.StatusNoContent, "коли сьогодні нічого не було")
}

// Відсотки вкладу резерву прийшли раніше за графік, і їх уже забрали. Розірвання
// того ж дня їх не скасовує, тож і питати про мінус готівки нема чого.
func TestCloseAfterEarlyInterestAsksNothing(t *testing.T) {
	srv, _ := testServer(t)
	today := domain.NewDate(time.Now())
	open := today.AddDays(6).AddMonthsClamp(-1)
	body := func(rest string) string {
		return fmt.Sprintf(`{"bank":"nord","principal":"60000","rate_pct":"15","open_date":%q,"maturity_date":%q,"payout":"monthly","is_reserve":true,"revocable":true%s}`,
			open, open.AddMonthsClamp(12), rest)
	}
	if resp, b := do(t, "POST", srv.URL+"/api/term-deposits", body("")); resp.StatusCode != http.StatusCreated {
		t.Fatalf("вклад: %d %s", resp.StatusCode, b)
	}
	if code, b := markPayment(t, srv.URL, "deposit:1", open.AddMonthsClamp(1)); code != http.StatusNoContent {
		t.Fatalf("позначка: %d %s", code, b)
	}
	if resp, b := do(t, "POST", srv.URL+"/api/reserve", fmt.Sprintf(`{"date":%q,"amount":"-500","bank":"nord"}`, today)); resp.StatusCode != http.StatusCreated {
		t.Fatalf("зняття відсотків: %d %s", resp.StatusCode, b)
	}
	if resp, b := do(t, "PUT", srv.URL+"/api/term-deposits/1", body(fmt.Sprintf(`,"closed_date":%q,"closed_amount":"100"`, today))); resp.StatusCode != http.StatusNoContent {
		t.Errorf("розірвання: %d %s", resp.StatusCode, b)
	}
}

// Вклад повернувся, і це відмічено — у день строку чи раніше. Класти в нього більше
// нема куди: порад його поповнити немає, і поповнення тим днем не записується. А
// забуте, датоване до повернення, — можна.
func TestReturnedDepositTakesNoMoney(t *testing.T) {
	today := domain.NewDate(time.Now())
	for name, due := range map[string]domain.Date{"у день строку": today, "раніше за строк": today.AddDays(3)} {
		srv, _ := testServer(t)
		if resp, b := do(t, "POST", srv.URL+"/api/term-deposits", fmt.Sprintf(
			`{"bank":"ПРУТ","principal":"50000","rate_pct":"30","open_date":%q,"maturity_date":%q,"replenishable":true}`,
			today.AddDays(-90), due)); resp.StatusCode != http.StatusCreated {
			t.Fatalf("вклад: %d %s", resp.StatusCode, b)
		}
		advised := func() bool {
			t.Helper()
			_, b := do(t, "GET", srv.URL+"/api/reinvest", "")
			return strings.Contains(b, `"kind":"deposit"`)
		}
		topup := func(on domain.Date) (int, string) {
			t.Helper()
			resp, b := do(t, "POST", srv.URL+"/api/term-deposits/1/topups", fmt.Sprintf(`{"date":%q,"amount":"1000"}`, on))
			return resp.StatusCode, b
		}
		if !advised() {
			t.Fatalf("%s: діючий вклад мав бути в порадах", name)
		}
		if code, b := topup(today); code != http.StatusCreated {
			t.Errorf("%s: діючий вклад поповнення не прийняв: %d %s", name, code, b)
		}
		if code, b := markPayment(t, srv.URL, "deposit:1", due); code != http.StatusNoContent {
			t.Fatalf("%s: позначка: %d %s", name, code, b)
		}
		if advised() {
			t.Errorf("%s: помічник радить поповнити вклад, який щойно повернувся", name)
		}
		if code, b := topup(today); code != http.StatusBadRequest || !strings.Contains(b, "вклад уже повернувся") {
			t.Errorf("%s: поповнення вкладу, якого вже немає: %d %s", name, code, b)
		}
		if code, b := topup(today.AddDays(-1)); code != http.StatusCreated {
			t.Errorf("%s: забуте поповнення до повернення: %d %s", name, code, b)
		}
	}
}

// Папір погасився раніше за строк, і це відмічено: купити його того дня вже ні в
// кого, а продати — нема чого. Гроші за весь лот прийшли, і продаж порахував би їх
// удруге. До того дня і те, й інше записується, як завжди.
func TestRedeemedEarlyPaperIsNotTraded(t *testing.T) {
	srv, st := testServer(t)
	seed(t, st)
	today := domain.NewDate(time.Now())
	post := func(path, body string) (int, string) {
		t.Helper()
		resp, b := do(t, "POST", srv.URL+"/api/"+path, body)
		return resp.StatusCode, b
	}
	lot := func(on domain.Date, rest string) (int, string) {
		t.Helper()
		return post("lots", fmt.Sprintf(`{"isin":"UA4000227748","qty":10,"price_per_bond":"1000","buy_date":%q,"channel":"nord"%s}`, on, rest))
	}
	sale := func(on domain.Date) (int, string) {
		t.Helper()
		return post("sales", fmt.Sprintf(`{"lot_id":1,"qty":1,"clean_per_bond":"1000","sale_date":%q}`, on))
	}
	if code, b := lot(today.AddDays(-30), ""); code != http.StatusCreated {
		t.Fatalf("лот: %d %s", code, b)
	}
	if code, b := markPayment(t, srv.URL, "UA4000227748", seedMaturity()); code != http.StatusNoContent {
		t.Fatalf("погашення: %d %s", code, b)
	}
	if rows := switchList(t, srv.URL).Rows; len(rows) != 0 {
		t.Errorf("погашений папір стоїть серед тих, що варто міняти: %+v", rows)
	}
	gone := "погашено " + string(today)
	if code, b := lot(today, ""); code != http.StatusBadRequest || !strings.Contains(b, gone) {
		t.Errorf("купівля погашеного: %d %s", code, b)
	}
	if code, b := lot(today.AddDays(-20), fmt.Sprintf(`,"is_reserve":true,"reserve_since":%q`, today)); code != http.StatusBadRequest || !strings.Contains(b, gone) {
		t.Errorf("переведення погашеного в резерв: %d %s", code, b)
	}
	if code, b := sale(today); code != http.StatusBadRequest || !strings.Contains(b, gone) {
		t.Errorf("продаж погашеного: %d %s", code, b)
	}
	if code, b := lot(today.AddDays(-1), ""); code != http.StatusCreated {
		t.Errorf("забута купівля до погашення: %d %s", code, b)
	}
	if code, b := sale(today.AddDays(-1)); code != http.StatusCreated {
		t.Errorf("забутий продаж до погашення: %d %s", code, b)
	}
}

// Брокер продає папір разом із купоном до самої дати виплати, хоч мені той купон уже
// прийшов. Тож порада купити й дохідність «без спреду» від позначки не міняються, а
// резерв не рахує купон двічі — готівкою і в сьогоднішній ціні.
func TestBrokerPriceAfterEarlyCoupon(t *testing.T) {
	srv, st := testServer(t)
	seed(t, st)
	today := domain.NewDate(time.Now())
	post := func(path, body string) {
		t.Helper()
		if resp, b := do(t, "POST", srv.URL+"/api/"+path, body); resp.StatusCode >= 300 {
			t.Fatalf("%s: %d %s", path, resp.StatusCode, b)
		}
	}
	post("lots", fmt.Sprintf(`{"isin":"UA4000227748","qty":10,"price_per_bond":"1000","buy_date":%q,"channel":"nord","is_reserve":true}`, today.AddDays(-30)))
	post("reserve/offers", `{"broker":"nord","isin":"UA4000227748"}`)
	post("quotes/manual", `{"isin":"UA4000227748","source":"nord","price":"1080"}`)
	type row struct {
		ISIN string  `json:"isin"`
		YTM  float64 `json:"ytm_pct"`
	}
	view := func() (yields [2]float64, reserve float64) {
		t.Helper()
		for i, path := range []string{"reinvest", "reserve/offers"} {
			var rows []row
			_, b := do(t, "GET", srv.URL+"/api/"+path, "")
			mustJSON(t, b, &rows)
			for _, r := range rows {
				if r.ISIN == "UA4000227748" {
					yields[i] = r.YTM
				}
			}
		}
		var doc struct {
			Reserve float64 `json:"reserve_uah"`
		}
		_, b := do(t, "GET", srv.URL+"/api/summary", "")
		mustJSON(t, b, &doc)
		return yields, doc.Reserve
	}
	was, before := view()
	if was[0] == 0 || was[1] == 0 || before != 10_800 {
		t.Fatalf("до купона: дохідності %v, резерв %.2f", was, before)
	}
	if code, b := markPayment(t, srv.URL, "UA4000227748", seedCoupon()); code != http.StatusNoContent {
		t.Fatalf("купон: %d %s", code, b)
	}
	now, after := view()
	if now != was {
		t.Errorf("дохідність за ціною брокера після позначки %v, була %v", now, was)
	}
	if math.Abs(after-before) > 100 {
		t.Errorf("резерв після купона %.2f, був %.2f: купон на 827,50 або двічі, або ніде", after, before)
	}
}
