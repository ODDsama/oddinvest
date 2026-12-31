package api

import (
	"context"
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/ODDsama/oddinvest/internal/domain"
	"github.com/ODDsama/oddinvest/internal/state"
	"github.com/ODDsama/oddinvest/internal/store"
)

// Зведення, «Місяць» і «Рік» називають те саме число: купон 1 000, вклад резерву на
// 700, готівкою в ціль 100, а 50 із резерву перекладено в ціль. Проданий того ж
// місяця сертифікат числа не змінює: це вихід, а не дохід.
func TestIdleSameInSummaryPeriodAndYear(t *testing.T) {
	srv, st := testServer(t)
	ctx := context.Background()
	month := string(lastClosedMonth(domain.NewDate(time.Now())))[:7]
	on := func(day string) domain.Date { return domain.Date(month + "-" + day) }
	if _, err := st.AddFundOp(ctx, domain.FundOp{Date: on("05"), Fund: "Тест",
		Kind: domain.FundDividend, Amount: 1_000_00, Currency: "UAH"}); err != nil {
		t.Fatal(err)
	}
	// Куплений торік, щоб у цей рік потрапив лише продаж.
	fundOp(t, st, on("01").AddMonths(-13), domain.FundBuy, 5_000_00)
	fundOp(t, st, on("20"), domain.FundSell, 2_000_00)
	if _, err := st.AddTermDeposit(ctx, domain.Deposit{Bank: "ПРУТ", Currency: "UAH", Principal: 700_00,
		RateBP: 1200, OpenDate: on("10"), MaturityDate: on("10").AddMonths(12), Payout: domain.PayoutEnd, IsReserve: true}); err != nil {
		t.Fatal(err)
	}
	for _, c := range [][2]string{
		{"reserve", `{"date":"` + string(on("01")) + `","amount":"5000","bank":"nord"}`},
		{"goals", `{"name":"Авто","amount":"20000"}`},
		{"goal-ops", `{"goal_id":"1","date":"` + string(on("12")) + `","amount":"100"}`},
		{"reserve", `{"date":"` + string(on("14")) + `","amount":"-50","bank":"nord"}`},
		{"goal-ops", `{"goal_id":"1","date":"` + string(on("14")) + `","amount":"50"}`},
	} {
		if resp, body := do(t, "POST", srv.URL+"/api/"+c[0], c[1]); resp.StatusCode != http.StatusCreated {
			t.Fatalf("%s: %d %s", c[0], resp.StatusCode, body)
		}
	}
	for path, key := range map[string]string{"summary": "uninvested_uah",
		"period?month=" + month: "idle_uah", "year?year=" + month[:4]: "idle_uah"} {
		var got map[string]any
		_, body := do(t, "GET", srv.URL+"/api/"+path, "")
		if err := json.Unmarshal([]byte(body), &got); err != nil {
			t.Fatalf("%s: %v: %s", path, err, body)
		}
		if got[key] != 200.0 {
			t.Errorf("%s: чекає %v, чекали 200", path, got[key])
		}
	}
}

// «Місяць» і «Рік» — про свої виплати до свого кінця: що чекало від давнішого, те не
// їхнє, а що відклали потім, того на їхній кінець ще не було.
func TestIdleOfPeriodEndsWithIt(t *testing.T) {
	srv, st := testServer(t)
	year := domain.NewDate(time.Now()).AddMonths(-12).Year()
	on := func(y int, day string) domain.Date { return domain.Date(strconv.Itoa(y) + "-" + day) }
	fundOp(t, st, on(year-1, "12-15"), domain.FundDividend, 500_00)
	fundOp(t, st, on(year, "03-10"), domain.FundDividend, 1_000_00)
	for _, op := range []store.ReserveOp{{Date: on(year, "04-05"), Amount: 300_00}, {Date: on(year+1, "01-01"), Amount: 200_00}} {
		op.Currency, op.Place = "UAH", "сейф"
		if _, err := st.AddReserveOp(context.Background(), op); err != nil {
			t.Fatal(err)
		}
	}
	for path, want := range map[string]float64{
		"period?month=" + string(on(year, "03")): 1_000,
		"period?month=" + string(on(year, "04")): 0,
		"year?year=" + strconv.Itoa(year):        700,
	} {
		var got struct {
			Idle float64 `json:"idle_uah"`
		}
		_, body := do(t, "GET", srv.URL+"/api/"+path, "")
		if err := json.Unmarshal([]byte(body), &got); err != nil {
			t.Fatalf("%s: %v: %s", path, err, body)
		}
		if got.Idle != want {
			t.Errorf("%s: чекає %v, чекали %v", path, got.Idle, want)
		}
	}
}

// Погашене, яке розклали в резерв і ціль, задача «Дохід чекає» вдруге витратити не
// радить: кличе купити лише за решту, а коли решти немає — мовчить.
func TestWaitingTaskSparesWhatWasPutAside(t *testing.T) {
	srv, st := testServer(t)
	today := domain.NewDate(time.Now())
	// Сертифікат по 10 ₴ — порада, яка виплаті по кишені; його дивіденд давно в діло пішов.
	for _, op := range []domain.FundOp{
		{Date: today.AddDays(-182), Kind: domain.FundBuy, Qty: 10_000, Amount: 100_000_00},
		{Date: today.AddDays(-173), Kind: domain.FundDividend, Amount: 2_000_00},
		{Date: today.AddDays(-172), Kind: domain.FundBuy, Qty: 200, Amount: 2_000_00},
	} {
		op.Fund, op.Currency = "Тест", "UAH"
		if _, err := st.AddFundOp(context.Background(), op); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := st.AddTermDeposit(context.Background(), domain.Deposit{Bank: "ПРУТ", Currency: "UAH", Principal: 10_000_00,
		OpenDate: today.AddDays(-100), MaturityDate: today.AddDays(-1), Payout: domain.PayoutEnd}); err != nil {
		t.Fatal(err)
	}
	check := func(when string, want float64) {
		t.Helper()
		var doc state.Doc
		_, body := do(t, "GET", srv.URL+"/api/summary", "")
		if err := json.Unmarshal([]byte(body), &doc); err != nil {
			t.Fatal(err)
		}
		var asked float64
		for _, task := range doc.Tasks {
			if task.ID == "buy-best" {
				asked = task.AmountUAH.Major()
				if !strings.Contains(task.Why, "ні в резерв чи цілі") {
					t.Errorf("%s: задача пояснює «%s»", when, task.Why)
				}
			}
		}
		if doc.UninvestedUAH.Major() != want || asked != want {
			t.Errorf("%s: чекає %v, задача радить %v, чекали %v", when, doc.UninvestedUAH.Major(), asked, want)
		}
	}
	post := func(path, body string) {
		t.Helper()
		if resp, b := do(t, "POST", srv.URL+"/api/"+path, guardBody(body)); resp.StatusCode != http.StatusCreated {
			t.Fatalf("%s: %d %s", path, resp.StatusCode, b)
		}
	}
	post("goals", `{"name":"Авто","amount":"20000"}`)
	check("вклад погасився", 10_000)
	post("reserve", `{"date":"@0","amount":"2000"}`)
	post("goal-ops", `{"goal_id":"1","date":"@0","amount":"6000"}`)
	check("розклали 8 000", 2_000)
	post("reserve", `{"date":"@0","amount":"2000"}`)
	check("розклали все", 0)
}
