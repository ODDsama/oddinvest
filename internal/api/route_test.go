package api

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/ODDsama/oddinvest/internal/domain"
	"github.com/ODDsama/oddinvest/internal/engine"
	"github.com/ODDsama/oddinvest/internal/nbu"
	"github.com/ODDsama/oddinvest/internal/state"
	"github.com/ODDsama/oddinvest/internal/store"
	money "github.com/Rhymond/go-money"
)

// --- каркас ---

// --- головний інваріант ---

// --- стеля подушки ---

// --- накопичення ---

// --- перенос стану ---

// --- межі ---

// --- крізь HTTP ---

// Порожня база віддає 200 і порожній СПИСОК, а не null і не 500.
//
// null тут дорожчий за здається: у браузері він падає на legs.length
// усередині рендера, тобто сторінка гасне цілком, і причина в консолі
// виглядає як помилка розмітки, а не як порожній портфель.
func TestRouteEndpointEmptyDB(t *testing.T) {
	srv, _ := testServer(t)
	resp, body := do(t, "GET", srv.URL+"/api/route", "")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("маршрут: %d %s", resp.StatusCode, body)
	}
	if !strings.Contains(body, `"legs":[]`) {
		t.Errorf("порожній маршрут мусить нести legs:[], а несе: %s", body)
	}
	if !strings.Contains(body, `"note":`) {
		t.Errorf("порожня відповідь без причини читається як поломка: %s", body)
	}
}

// Живий портфель: купон із довідника НБУ доходить до маршруту й веде туди,
// куди веде політика.
//
// Тест наскрізний навмисно — між buildRoute і людиною стоять ще чотири
// кроки (BuildState, рейтинг, джерела, futureIncome), і кожен із них уміє
// віддати порожнечу, яку модульний тест не побачить.
func TestRouteEndpointSeesScheduledCoupon(t *testing.T) {
	srv, st := testServer(t)
	seed(t, st)
	if resp, body := do(t, "POST", srv.URL+"/api/lots",
		`{"isin":"UA4000227748","qty":50,"price_per_bond":"995.00",`+
			`"buy_date":"2026-07-01","channel":"nord"}`); resp.StatusCode != http.StatusCreated {
		t.Fatalf("лот: %d %s", resp.StatusCode, body)
	}

	_, body := do(t, "GET", srv.URL+"/api/route", "")
	var got engine.RouteDoc
	if err := json.Unmarshal([]byte(body), &got); err != nil {
		t.Fatalf("маршрут не розбирається: %v — %s", err, body)
	}
	if len(got.Legs) == 0 {
		t.Fatalf("купон не дійшов до маршруту: %s", body)
	}
	prev := ""
	for i, leg := range got.Legs {
		if leg.Date < prev {
			t.Errorf("нога %d датована %s після %s — маршрут іде не в часі", i, leg.Date, prev)
		}
		prev = leg.Date
		if leg.Broker != "nord" {
			t.Errorf("нога %d у брокера %q, чекали nord — купон кредитує рахунок покупки",
				i, leg.Broker)
		}
		if leg.AmountUAH.Major() <= 0 {
			t.Errorf("нога %d на %.2f ₴ — надходження без грошей не буває", i, leg.AmountUAH.Major())
		}
	}
	if got.From == "" || got.To == "" {
		t.Errorf("маршрут без названих меж горизонту: %s", body)
	}
}

// Фонд, у який через півтора місяця вже не зайти, маршрут купує лише доти: поради
// він бере сьогоднішні, а ноги розписує на рік.
func TestRouteStopsBuyingClosedFund(t *testing.T) {
	ctx := context.Background()
	today := domain.NewDate(time.Now())
	edge := string(today.AddDays(45))
	for name, set := range map[string]func(*store.Fund){
		"вікно купівлі": func(f *store.Fund) { f.BuyUntil = edge },
		"закриття":      func(f *store.Fund) { f.CloseDate = edge },
	} {
		t.Run(name, func(t *testing.T) {
			srv, st := testServer(t)
			seed(t, st)
			if _, err := st.AddFundOp(ctx, domain.FundOp{Date: today.AddDays(-30), Fund: "MilTech",
				Kind: domain.FundBuy, Qty: 5, Amount: 500_000, Currency: money.UAH, Broker: "inzhur"}); err != nil {
				t.Fatal(err)
			}
			funds, err := st.ListFunds(ctx)
			if err != nil || len(funds) != 1 {
				t.Fatalf("довідник фондів: %v %+v", err, funds)
			}
			f := funds[0]
			f.Kind, f.ExpectedYieldBP, f.ExpectedYieldCur = store.FundAccumulating, 2500, money.UAH
			set(&f)
			if err := st.RenameFund(ctx, f.ID, f); err != nil {
				t.Fatal(err)
			}
			for path, body := range map[string]string{
				"PUT /api/settings":    `{"target_funds_pct":"100"}`,
				"POST /api/plan/flows": `{"name":"Зарплата","kind":"income","amount":"5000","currency":"UAH","cadence":"month","from_date":"` + string(today) + `","invest_pct":"100"}`,
			} {
				method, url, _ := strings.Cut(path, " ")
				if resp, out := do(t, method, srv.URL+url, body); resp.StatusCode >= 300 {
					t.Fatalf("%s: %d %s", path, resp.StatusCode, out)
				}
			}
			_, body := do(t, "GET", srv.URL+"/api/route", "")
			var got engine.RouteDoc
			if err := json.Unmarshal([]byte(body), &got); err != nil {
				t.Fatalf("маршрут не розбирається: %v — %s", err, body)
			}
			before, after := 0, 0
			for _, leg := range got.Legs {
				for _, l := range leg.Lines {
					switch {
					case l.Kind != "fund":
					case leg.Date <= edge:
						before++
					default:
						after++
					}
				}
			}
			if before == 0 || after != 0 {
				t.Errorf("купівель до %s — %d, після — %d; чекали хоч одну й жодної: %s", edge, before, after, body)
			}
		})
	}
}

// Папір у двох брокерів — дві ноги, але відмітка «Отримано» в них одна, тож
// кожна несе всю виплату: ту саму портфельну суму, що й рядок календаря. Папір
// резерву в неї не входить, а самотня нога без перенесеного поля не має.
func TestRouteLegsOfOnePayoutShareItsSum(t *testing.T) {
	srv, st := testServer(t)
	today := domain.NewDate(time.Now())
	const shared, single = "UA4000999991", "UA4000999992"
	dir := make([]nbu.Security, 0, 2)
	for _, isin := range []string{shared, single} {
		dir = append(dir, nbu.Security{
			Bond: domain.Bond{ISIN: isin, Nominal: money.New(1000_00, money.UAH), RateBP: 1600, Maturity: today},
			Payments: []domain.Payment{
				{ISIN: isin, PayDate: today, Type: domain.PayCoupon, PerBond: money.New(80_00, money.UAH)},
				{ISIN: isin, PayDate: today, Type: domain.PayRedemption, PerBond: money.New(1000_00, money.UAH)},
			}})
	}
	if err := st.ReplaceDirectory(context.Background(), dir, time.Now()); err != nil {
		t.Fatal(err)
	}
	for _, l := range []domain.Lot{
		{ISIN: shared, Qty: 1, Channel: "inzhur"}, {ISIN: shared, Qty: 2, Channel: "nord"},
		{ISIN: shared, Qty: 4, Channel: "nord", IsReserve: true}, {ISIN: single, Qty: 1, Channel: "privat24"},
	} {
		l.PricePerBond, l.BuyDate = money.New(1000_00, money.UAH), today.AddDays(-60)
		if _, err := st.AddLot(context.Background(), l); err != nil {
			t.Fatal(err)
		}
	}

	part := func(p *engine.PayoutPart) string {
		if p == nil || p.Principal == nil {
			return fmt.Sprint(p)
		}
		return p.Amount.Amount + " з тілом " + p.Principal.Amount
	}
	_, body := do(t, "GET", srv.URL+"/api/route", "")
	var doc engine.RouteDoc
	if err := json.Unmarshal([]byte(body), &doc); err != nil {
		t.Fatalf("маршрут не розбирається: %v — %s", err, body)
	}
	got := map[string]string{}
	for _, leg := range doc.Legs {
		got[leg.Ref+" "+leg.Broker] = part(leg.Payout)
	}
	// Портфельних три папери: 3 × 1 080, з них тіло 3 000.
	const whole = "3240.00 з тілом 3000.00"
	want := map[string]string{shared + " inzhur": whole, shared + " nord": whole, single + " privat24": "<nil>"}
	if !maps.Equal(got, want) {
		t.Errorf("виплати ніг %v, чекали %v", got, want)
	}

	_, body = do(t, "GET", srv.URL+"/api/calendar", "")
	var rows []struct {
		ISIN string             `json:"isin"`
		Own  *engine.PayoutPart `json:"own"`
	}
	if err := json.Unmarshal([]byte(body), &rows); err != nil {
		t.Fatal(err)
	}
	for _, r := range rows {
		if r.ISIN == shared && part(r.Own) != whole {
			t.Errorf("календар розкладає %s, маршрут — %s", part(r.Own), whole)
		}
	}
}

// «Отримано» розкладає рівно те, що прийшло. Залишок у горщику — з надходжень, які
// ще не відмічені: вони відкриють свою розкладку самі, і сума цього вікна з
// перенесеним радила б ті самі гроші двічі. Дві виплати одного брокера того
// самого дня — саме той випадок: перенесене друга нога має завжди.
func TestRouteReceivedMoneyIsSpentOnce(t *testing.T) {
	srv, st := testServer(t)
	today := domain.NewDate(time.Now())
	dir := make([]nbu.Security, 0, 2)
	for _, isin := range []string{"UA4000999991", "UA4000999992"} {
		dir = append(dir, nbu.Security{
			Bond: domain.Bond{ISIN: isin, Nominal: money.New(1000_00, money.UAH), RateBP: 1600, Maturity: today.AddDays(700)},
			Payments: []domain.Payment{
				{ISIN: isin, PayDate: today, Type: domain.PayCoupon, PerBond: money.New(80_00, money.UAH)},
				{ISIN: isin, PayDate: today.AddDays(700), Type: domain.PayRedemption, PerBond: money.New(1000_00, money.UAH)},
			}})
	}
	if err := st.ReplaceDirectory(context.Background(), dir, time.Now()); err != nil {
		t.Fatal(err)
	}
	for _, s := range dir {
		if _, err := st.AddLot(context.Background(), domain.Lot{ISIN: s.Bond.ISIN, Qty: 5, Channel: "nord",
			PricePerBond: money.New(1000_00, money.UAH), BuyDate: today.AddDays(-60)}); err != nil {
			t.Fatal(err)
		}
	}
	_, body := do(t, "GET", srv.URL+"/api/route", "")
	var doc engine.RouteDoc
	if err := json.Unmarshal([]byte(body), &doc); err != nil {
		t.Fatalf("маршрут не розбирається: %v — %s", err, body)
	}
	if len(doc.Legs) != 2 || doc.Legs[1].CarryInUAH.Major() != 400 {
		t.Fatalf("чекали дві ноги, у другій 400 ₴ з попередньої: %s", body)
	}
	for _, leg := range doc.Legs {
		// Те саме правило, що в кнопки (route.js): уся виплата, коли вона є, інакше нога.
		sum := leg.Amount.Amount
		if leg.Payout != nil {
			sum = leg.Payout.Amount.Amount
		}
		if sum != "400.00" {
			t.Errorf("%s: вікно розкладає %s, а прийшло 400.00", leg.Ref, sum)
		}
	}
}

// Два вклади в одному банку з виплатою того самого дня звуться однаково, але
// відмічають їх окремо. Кожна нога несе рівно свій рядок календаря: зведена в одну
// розкладала б гроші обох, а отриманим позначала один.
func TestRouteKeepsDepositsOfOneBankApart(t *testing.T) {
	srv, _ := testServer(t)
	today := domain.NewDate(time.Now())
	for _, principal := range []string{"30000", "50000"} {
		if resp, body := do(t, "POST", srv.URL+"/api/term-deposits", fmt.Sprintf(
			`{"bank":"ПРУТ","currency":"UAH","principal":%q,"rate_pct":"12","open_date":%q,"maturity_date":%q,"payout":"end"}`,
			principal, today.AddDays(-90), today.AddDays(3))); resp.StatusCode != http.StatusCreated {
			t.Fatalf("вклад на %s: %d %s", principal, resp.StatusCode, body)
		}
	}
	want, got := map[string]string{}, map[string]string{}
	var cal []struct {
		ISIN string
		engine.PayoutPart
	}
	_, body := do(t, "GET", srv.URL+"/api/calendar", "")
	if err := json.Unmarshal([]byte(body), &cal); err != nil {
		t.Fatalf("календар: %v — %s", err, body)
	}
	for _, c := range cal {
		want[c.ISIN] = c.Amount.Amount + " з тілом " + c.Principal.Amount
	}
	if len(want) != 2 {
		t.Fatalf("чекали дві виплати, у календарі %v", want)
	}
	_, body = do(t, "GET", srv.URL+"/api/route", "")
	var doc engine.RouteDoc
	if err := json.Unmarshal([]byte(body), &doc); err != nil {
		t.Fatalf("маршрут не розбирається: %v — %s", err, body)
	}
	for _, leg := range doc.Legs {
		// Те саме правило, що в кнопки (route.js).
		paid := engine.PayoutPart{Amount: leg.Amount, Principal: leg.Principal}
		if leg.Payout != nil {
			paid = *leg.Payout
		}
		got[leg.Ref] += paid.Amount.Amount + " з тілом " + paid.Principal.Amount
	}
	if !maps.Equal(got, want) {
		t.Errorf("«Отримано» розкладає %v, а в календарі %v", got, want)
	}
}

// У валюті звітності нога перекладається ЦІЛКОМ — разом із розкладкою,
// вкладеною в неї без імені (allocPlan).
//
// Живий випадок: «Надійде 70 $», а поруч «Разом 3 200 $» і «Куди піде
// 2 870 $ + 330 $» — гривні під знаком долара. Презентер пропускав
// неекспортовані поля, а вкладення приватного типу — саме таке поле, хоч
// json і піднімає його вміст до ноги. Кожна сума ноги звіряється з
// гривневою відповіддю через курс до цента; підпис фонду — проза, і вона
// теж має бути доларовою.
func TestRouteEndpointInReportCurrency(t *testing.T) {
	srv, st := testServer(t)
	seed(t, st) // курс USD 44.1234
	ctx := context.Background()
	today := domain.NewDate(time.Now())
	if resp, body := do(t, "POST", srv.URL+"/api/lots",
		`{"isin":"UA4000227748","qty":50,"price_per_bond":"995.00",`+
			`"buy_date":"2026-07-01","channel":"nord"}`); resp.StatusCode != http.StatusCreated {
		t.Fatalf("лот: %d %s", resp.StatusCode, body)
	}
	// Фонд, що докуповує сертифікати сам: його нога несе підпис із сумами.
	if _, err := st.AddFundOp(ctx, domain.FundOp{
		Date: today.AddDays(-140), Fund: "Inzhur REIT", Kind: domain.FundBuy,
		Qty: 648, Amount: 720_848, Currency: money.UAH, Broker: "inzhur",
	}); err != nil {
		t.Fatal(err)
	}
	funds, err := st.ListFunds(ctx)
	if err != nil || len(funds) != 1 {
		t.Fatalf("довідник фондів: %v %+v", err, funds)
	}
	f := funds[0]
	f.ExpectedYieldBP, f.PayoutDay, f.Kind = 950, 10, store.FundReinvesting
	if err := st.RenameFund(ctx, f.ID, f); err != nil {
		t.Fatal(err)
	}

	route := func() engine.RouteDoc {
		resp, body := do(t, "GET", srv.URL+"/api/route", "")
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("маршрут: %d %s", resp.StatusCode, body)
		}
		var got engine.RouteDoc
		if err := json.Unmarshal([]byte(body), &got); err != nil {
			t.Fatalf("маршрут не розбирається: %v — %s", err, body)
		}
		return got
	}
	uah := route()
	if resp, body := do(t, "PUT", srv.URL+"/api/settings", `{"report_currency":"USD"}`); resp.StatusCode != http.StatusNoContent && resp.StatusCode != http.StatusOK {
		t.Fatalf("settings: %d %s", resp.StatusCode, body)
	}
	usd := route()
	if len(usd.Legs) == 0 || len(usd.Legs) != len(uah.Legs) {
		t.Fatalf("ніг у доларах %d, у гривні %d", len(usd.Legs), len(uah.Legs))
	}

	const rate = 44.1234
	same := func(what string, got, want state.Money) {
		t.Helper()
		w := want.In("USD", rate).Minor()
		if g := got.Minor(); g < w-1 || g > w+1 {
			t.Errorf("%s: %d центів, чекали %d ±1 (з %v)", what, g, w, want)
		}
	}
	whyFund := ""
	for i := range usd.Legs {
		u, h := usd.Legs[i], uah.Legs[i]
		tag := "нога " + u.Date + " " + u.Label
		same(tag+" inflow_uah", u.InflowUAH, h.InflowUAH)
		same(tag+" amount_uah (вкладена розкладка)", u.AmountUAH, h.AmountUAH)
		same(tag+" rest_uah", u.RestUAH, h.RestUAH)
		same(tag+" avail_uah", u.AvailUAH, h.AvailUAH)
		if len(u.Lines) != len(h.Lines) {
			t.Fatalf("%s: рядків %d проти %d", tag, len(u.Lines), len(h.Lines))
		}
		for j := range u.Lines {
			same(tag+" lines[].total_uah", u.Lines[j].TotalUAH, h.Lines[j].TotalUAH)
		}
		if u.Reserve != nil && h.Reserve != nil {
			same(tag+" reserve.amount_uah", u.Reserve.AmountUAH, h.Reserve.AmountUAH)
		}
		if u.InflowWhy != "" {
			whyFund = u.InflowWhy
		}
	}
	if whyFund == "" {
		t.Fatal("нога фонду з докупівлею мала нести підпис")
	}
	if !strings.Contains(whyFund, "$") || strings.Contains(whyFund, "₴") {
		t.Errorf("підпис фонду не в доларах: %q", whyFund)
	}
	if len(usd.Totals) == 0 || len(usd.Totals) != len(uah.Totals) {
		t.Fatalf("рядків місяця в доларах %d, у гривні %d", len(usd.Totals), len(uah.Totals))
	}
	for i, m := range usd.Totals {
		same("totals[].inflow_uah "+m.Month, m.InflowUAH, uah.Totals[i].InflowUAH)
		same("totals[].rest_uah "+m.Month, m.RestUAH, uah.Totals[i].RestUAH)
		for j, p := range m.Parts {
			same("totals[].parts "+m.Month+" "+p.Key, p.UAH, uah.Totals[i].Parts[j].UAH)
		}
	}
	for i := range usd.Months {
		if i < len(uah.Months) {
			same("months[].plan_uah", usd.Months[i].PlanUAH, uah.Months[i].PlanUAH)
		}
	}
}

// --- основа надходження ---

// --- закріплення ---

// --- обраний папір ---

// Невідомий папір у ?pick= — 400 із причиною, а не тихий маршрут без ОВДП.
// Порожня база не має жодної поради, тож будь-який ISIN тут невідомий.
func TestRouteEndpointRejectsUnknownPick(t *testing.T) {
	srv, _ := testServer(t)
	resp, body := do(t, "GET",
		srv.URL+"/api/route?pick=UA0000000000%7C2026-09-10%7Cmono%7CUAH%7CUA0000000001", "")
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("невідомий папір у виборі: %d %s — чекали 400", resp.StatusCode, body)
	}
	if !strings.Contains(body, "UA0000000000") {
		t.Errorf("відмова мусить називати папір: %s", body)
	}
	resp, body = do(t, "GET", srv.URL+"/api/route?pick=abc", "")
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("крива форма pick: %d %s — чекали 400", resp.StatusCode, body)
	}
}
