package api

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"strconv"
	"testing"
	"time"

	money "github.com/Rhymond/go-money"

	"github.com/ODDsama/oddinvest/internal/domain"
	"github.com/ODDsama/oddinvest/internal/engine"
	"github.com/ODDsama/oddinvest/internal/store"
)

// Аркуш і картка концентрації відповідають на одне питання — «скільки лежить
// у цій установі» — двома різними проходами. Розійтись їм не можна: людина з
// роздруківкою прийде в банк по суму, якої застосунок сам не визнає.
func TestFamilySheetMatchesConcentration(t *testing.T) {
	s, st, srv := fxShockServer(t)
	ctx := context.Background()
	now := time.Now()
	day := func(n int) domain.Date { return domain.NewDate(now.AddDate(0, 0, n)) }
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	goal, err := st.AddGoal(ctx, store.Goal{Name: "Авто", TargetAmount: 10_000_000, Currency: money.UAH})
	must(err)
	for _, d := range []domain.Deposit{
		{Bank: "nord", Currency: money.USD, Principal: 100_000, RateBP: 300, IsReserve: true, Revocable: true},
		{Bank: "ПРУТ", Currency: money.UAH, Principal: 5_000_000, RateBP: 1500, GoalID: goal},
		{Currency: money.UAH, Principal: 1_000_000, RateBP: 1500},
	} {
		d.OpenDate, d.MaturityDate, d.Payout, d.TaxBP = day(-30), day(200), domain.PayoutEnd, domain.TaxBPByLaw
		_, err := st.AddTermDeposit(ctx, d)
		must(err)
	}
	// Погашений вклад подушки: його гроші в пулі, у тому ж банку.
	_, err = st.AddTermDeposit(ctx, domain.Deposit{Bank: "ПРУТ", Currency: money.UAH, Principal: 700_000,
		OpenDate: day(-200), MaturityDate: day(-20), Payout: domain.PayoutEnd, IsReserve: true})
	must(err)
	// Папір резерву — за ціною викупу, там і там однаково.
	_, err = st.AddLot(ctx, domain.Lot{ISIN: "UA4000227748", Qty: 7, PricePerBond: money.New(101_500, money.UAH),
		Fee: money.New(0, money.UAH), BuyDate: day(-20), Channel: "nord", IsReserve: true})
	must(err)
	for _, op := range []domain.FundOp{
		{Date: day(-60), Fund: "REIT", Broker: "inzhur", Kind: domain.FundBuy, Qty: 100, Amount: 100_000, Currency: money.UAH},
		{Date: day(-50), Fund: "REIT", Broker: "nord", Kind: domain.FundBuy, Qty: 50, Amount: 50_000, Currency: money.UAH},
	} {
		_, err := st.AddFundOp(ctx, op)
		must(err)
	}
	closes := string(day(900))
	funds, err := st.ListFunds(ctx)
	must(err)
	funds[0].CloseDate = closes
	must(st.RenameFund(ctx, funds[0].ID, funds[0]))
	for _, op := range []store.ReserveOp{
		{Date: day(-9), Amount: 50_000, Currency: money.EUR, Bank: "nord"},
		{Date: day(-9), Amount: 300_000, Currency: money.UAH, Place: "сейф"},
		{Date: day(-8), Amount: -100_000, Currency: money.UAH, Place: "сейф"},
	} {
		_, err := st.AddReserveOp(ctx, op)
		must(err)
	}
	must(st.SetSetting(ctx, "limit_broker_pct", "30"))
	// Валюта звітності аркуша не чіпає: підсумок лишається в гривні.
	must(st.SetSetting(ctx, "report_currency", "USD"))

	doc, err := s.BuildState(ctx, now)
	must(err)
	want := map[string]float64{}
	for _, c := range doc.Concentration {
		if c.Dimension == "broker" {
			want[c.Key] = c.AmountUAH.Major()
		}
	}

	resp, body := do(t, "GET", srv.URL+"/api/family-sheet", "")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /api/family-sheet: %d %s", resp.StatusCode, body)
	}
	var got engine.FamilySheet
	must(json.Unmarshal([]byte(body), &got))
	num := func(m engine.MoneyJSON) float64 {
		t.Helper()
		v, err := strconv.ParseFloat(m.Amount, 64)
		must(err)
		return v
	}
	if len(got.Places) != len(want) || len(want) != 5 {
		t.Fatalf("установ %d, у концентрації %d, чекали 5: %s", len(got.Places), len(want), body)
	}
	sum, closing := 0.0, 0
	for _, p := range got.Places {
		for _, it := range p.Items {
			if it.Kind == "fund" && string(it.Until) == closes {
				closing++
			}
		}
		v := num(p.TotalUAH)
		sum += v
		if math.Abs(v-want[p.Name]) > 0.02 {
			t.Errorf("%q: в аркуші %v, у концентрації %v", p.Name, v, want[p.Name])
		}
	}
	// Коли фонд поверне гроші, видно в обох установах, де лежать сертифікати.
	if closing != 2 {
		t.Errorf("дата закриття фонду стоїть у %d рядках із 2: %s", closing, body)
	}
	if got.TotalUAH.Currency != money.UAH || math.Abs(sum-num(got.TotalUAH)) > 0.02 {
		t.Errorf("підсумок %+v, а установи дають %v", got.TotalUAH, sum)
	}
	// Безіменні — в кінці: готівка, тоді записи без установи.
	if n := len(got.Places); got.Places[n-2].Name != "" || got.Places[n-1].Name != "—" {
		t.Errorf("порядок установ: %s", body)
	}
}

func TestFamilySheetDebts(t *testing.T) {
	_, st, srv := fxShockServer(t)
	ctx := context.Background()
	day := func(n int) domain.Date { return domain.NewDate(time.Now().AddDate(0, 0, n)) }
	for _, d := range []domain.Debt{
		{Name: "Картка", Kind: domain.DebtCard, Currency: money.UAH, LimitAmount: 5_000_000, StatementDay: 15, Place: "ПРУТ"},
		{Name: "Телефон", Kind: domain.DebtInstallment, Currency: money.UAH, Principal: 1_200_000,
			PaymentsTotal: 12, FirstPaymentDate: day(5), FeeMonthBp: 100},
		{Name: "Старий", Kind: domain.DebtInstallment, Currency: money.UAH, Principal: 100_000,
			PaymentsTotal: 2, FirstPaymentDate: day(5), ClosedDate: day(-1)},
		// Графік скінчився, а «Погашено» не проставлено.
		{Name: "Виплачений", Kind: domain.DebtInstallment, Currency: money.UAH, Principal: 100_000,
			PaymentsTotal: 2, FirstPaymentDate: day(-90)},
	} {
		if _, err := st.AddDebt(ctx, d); err != nil {
			t.Fatal(err)
		}
	}
	_, body := do(t, "GET", srv.URL+"/api/family-sheet", "")
	var got engine.FamilySheet
	if err := json.Unmarshal([]byte(body), &got); err != nil {
		t.Fatal(err)
	}
	if len(got.Debts) != 2 {
		t.Fatalf("закритому й виплаченому боргу тут не місце: %s", body)
	}
	by := map[string]engine.FamilyDebt{}
	for _, d := range got.Debts {
		by[d.Name] = d
	}
	// Картку не звіряли — сума невідома, а не нуль.
	if by["Картка"].Owed != nil {
		t.Errorf("картка без звірки назвала суму: %+v", by["Картка"])
	}
	p := by["Телефон"]
	if p.Owed == nil || p.Owed.Amount != "12000.00" || p.NextAmount == nil ||
		p.NextAmount.Amount != "1120.00" || p.NextDate != day(5) || p.LastDate <= p.NextDate {
		t.Errorf("розстрочка: %s", fmt.Sprintf("%+v", p))
	}
	if got.DebtUAH.Amount != "12000.00" {
		t.Errorf("борг разом %+v", got.DebtUAH)
	}
}
