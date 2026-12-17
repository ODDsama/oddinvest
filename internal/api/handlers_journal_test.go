package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"testing"
	"time"

	money "github.com/Rhymond/go-money"

	"github.com/ODDsama/oddinvest/internal/domain"
	"github.com/ODDsama/oddinvest/internal/engine"
	"github.com/ODDsama/oddinvest/internal/store"
)

func TestJournal(t *testing.T) {
	ctx := context.Background()
	_, st, srv := fxShockServer(t)
	get := func(want int, kv ...string) engine.JournalDoc {
		t.Helper()
		v := url.Values{}
		for i := 0; i < len(kv); i += 2 {
			v.Set(kv[i], kv[i+1])
		}
		resp, err := http.Get(srv.URL + "/api/journal?" + v.Encode())
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		if resp.StatusCode != want {
			t.Fatalf("%v: %d, чекали %d", kv, resp.StatusCode, want)
		}
		var d engine.JournalDoc
		if want == http.StatusOK {
			if err := json.NewDecoder(resp.Body).Decode(&d); err != nil {
				t.Fatal(err)
			}
		}
		return d
	}
	ok := func(_ int64, err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	base := get(200).Recorded

	for range 2 { // внесено двічі
		ok(st.AddReserveOp(ctx, store.ReserveOp{Date: "2024-03-05", Amount: 1200050, Currency: money.UAH, Bank: "ПУМБ", Note: "Премія"}))
	}
	ok(st.AddReserveOp(ctx, store.ReserveOp{Date: "2024-03-09", Amount: -50000, Currency: money.USD, Place: "сейф"}))
	ok(st.AddFundOp(ctx, domain.FundOp{Date: "2024-04-01", Fund: "REIT", Kind: domain.FundBuy, Qty: 10, Amount: 100000, Currency: money.UAH, Broker: "inzhur"}))
	ok(st.AddFundOp(ctx, domain.FundOp{Date: "2024-04-15", Fund: "REIT", Kind: domain.FundDividend, Amount: 10000, Tax: 1400, Currency: money.UAH, Broker: "inzhur"}))
	dep := domain.Deposit{Bank: "ПУМБ", Currency: money.UAH, Principal: 1000000, RateBP: 1500, OpenDate: "2024-01-10",
		MaturityDate: "2024-07-10", Payout: domain.PayoutMonthly, ClosedDate: "2024-03-20", ClosedAmount: 1005000}
	ok(st.AddTermDeposit(ctx, dep))

	all := get(200)
	if all.Recorded != base+7 || all.Count != base+7 || all.Repeats != 2 {
		t.Errorf("усього %d, знайдено %d, повторів %d; чекали %d, %d і 2", all.Recorded, all.Count, all.Repeats, base+7, base+7)
	}
	for i := 1; i < len(all.Rows); i++ {
		if all.Rows[i].Date.After(all.Rows[i-1].Date) {
			t.Errorf("порядок: %s після %s", all.Rows[i].Date, all.Rows[i-1].Date)
		}
	}
	today := string(domain.NewDate(time.Now()))
	for _, r := range all.Rows {
		if closed := r.What == "розірвання вкладу"; closed != (r.Added == "") || !closed && r.Added != today {
			t.Errorf("%s %s: день внесення %q", r.ID, r.What, r.Added)
		}
	}

	for _, c := range []struct {
		name  string
		q     []string
		count int
	}{
		{"сума з пробілом", []string{"q", "12 000"}, 2},
		{"сума з комою", []string{"q", "12000,50"}, 2},
		{"не середина суми", []string{"q", "2000"}, 0},
		{"нотатка без регістру", []string{"q", "премія"}, 2},
		{"вид словом", []string{"q", "вклад пумб"}, 2},
		{"установа", []string{"place", "ПУМБ"}, 4},
		{"місце замість банку", []string{"place", "сейф"}, 1},
		{"вид", []string{"kind", "fund"}, 2},
		{"період включно", []string{"from", "2024-03-05", "to", "2024-03-09"}, 3},
		{"повтори", []string{"repeats", "1"}, 2},
		// Відсотки за 10.02 і 10.03 — до розірвання; після нього графіка немає.
		{"пораховані", []string{"kind", "deposit", "schedule", "1"}, 4},
	} {
		if d := get(200, c.q...); d.Count != c.count || len(d.Rows) != c.count {
			t.Errorf("%s: %d, чекали %d", c.name, d.Count, c.count)
		}
	}

	// Підсумок — про все знайдене, хоч показано один рядок; валюти окремо.
	d := get(200, "from", "2024-03-01", "to", "2024-04-30", "limit", "1")
	if len(d.Rows) != 1 || d.Count != 6 || len(d.Totals) != 2 {
		t.Fatalf("рядків %d, знайдено %d, валют %d", len(d.Rows), d.Count, len(d.Totals))
	}
	// 2 × 12 000,50 + 1 000; назад 10 050 за вклад і 86 дивіденду без податку.
	if u := d.Totals[0]; u.Out.Amount != "25001.00" || u.In.Amount != "10136.00" || u.Out.Currency != money.UAH {
		t.Errorf("гривня: %+v", u)
	}
	if u := d.Totals[1]; u.Out.Amount != "0.00" || u.In.Amount != "500.00" {
		t.Errorf("долар: %+v", u)
	}

	// Щойно внесене — вгорі, хоч операція давня. Розірвання дня не має.
	added := get(200, "sort", "added")
	if last := added.Rows[len(added.Rows)-1]; last.What != "розірвання вкладу" {
		t.Errorf("останнім %s, чекали запис без дня внесення", last.What)
	}
	get(400, "from", "березень")
	get(400, "limit", "0")
}
