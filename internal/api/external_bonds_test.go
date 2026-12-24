package api

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"testing"
	"time"

	money "github.com/Rhymond/go-money"

	"github.com/ODDsama/oddinvest/internal/domain"
	"github.com/ODDsama/oddinvest/internal/engine"
	"github.com/ODDsama/oddinvest/internal/nbu"
)

// ОЗДП від купівлі до продажу: штуки по 1 $, ціна з пʼятьма знаками,
// капітал за ціною, а не за номіналом.
func TestExternalBondLifecycle(t *testing.T) {
	srv, st := testServer(t)
	ctx := context.Background()
	const isin = "XS2895055981"
	today := domain.NewDate(time.Now())
	mat := today.AddDays(730)
	usd := func(v int64) *money.Money { return money.New(v, money.USD) }
	if err := st.ReplaceDirectory(ctx, []nbu.Security{{
		Bond: domain.Bond{ISIN: isin, Nominal: usd(100000), RateBP: 450, Maturity: mat},
		// Купон рівно сьогодні: накопиченого немає, і чиста ціна = брудна.
		Payments: []domain.Payment{
			{ISIN: isin, PayDate: today, Type: domain.PayCoupon, PerBond: usd(2250)},
			{ISIN: isin, PayDate: today.AddDays(182), Type: domain.PayCoupon, PerBond: usd(2250)},
			{ISIN: isin, PayDate: mat, Type: domain.PayCoupon, PerBond: usd(3000)},
			{ISIN: isin, PayDate: mat, Type: domain.PayRedemption, PerBond: usd(100000)},
		},
	}}, time.Now()); err != nil {
		t.Fatal(err)
	}
	if err := st.SaveRate(ctx, money.USD, 400000, today); err != nil {
		t.Fatal(err)
	}
	call := func(method, path string, body, out any) {
		t.Helper()
		b, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		req, err := http.NewRequestWithContext(ctx, method, srv.URL+"/api/"+path, bytes.NewReader(b))
		if err != nil {
			t.Fatal(err)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		if resp.StatusCode >= 300 {
			t.Fatalf("%s %s: HTTP %d", method, path, resp.StatusCode)
		}
		if out != nil {
			if err := json.NewDecoder(resp.Body).Decode(out); err != nil {
				t.Fatal(err)
			}
		}
	}
	// Гривневий екран брокера: 25,74 ₴ за курсом 44,99 — це 0,57213 $.
	for _, c := range []struct {
		price, extra, cur, rate, want, wantExtra string
	}{
		{"25,74", "449,90", "USD", "44,99", "0.57213", "10.00"},
		{"25,74", "", "", "44,99", "0.57213", ""},
		{"0,57213", "", "USD", "", "0.57213", ""},
		{"25,74", "", "USD", "", "", ""},        // гривня без курсу
		{"25,74", "", "UAH", "", "", ""},        // не та валюта
		{"0,57213", "", "USD", "44,99", "", ""}, // курс до доларової ціни
		{"25,74", "", "USD", "0", "", ""},
	} {
		unit, sum, err := New(st, testLogger()).bondPrice(ctx, isin, c.cur, c.rate, c.price, c.extra)
		if (err != nil) != (c.want == "") {
			t.Errorf("%+v: %v", c, err)
			continue
		}
		if err == nil && (engine.UnitMoneyJSON(unit, isin) != engine.MoneyJSON{Amount: c.want, Currency: "USD"} ||
			(c.wantExtra != "" && engine.ToMoneyJSON(sum).Amount != c.wantExtra)) {
			t.Errorf("%+v: вийшло %v, %v", c, unit.Amount(), sum)
		}
	}
	type amt struct {
		Amount string `json:"amount"`
	}
	type position struct {
		Qty      int64   `json:"qty"`
		Invested amt     `json:"invested"`
		Nominal  amt     `json:"nominal"`
		Next     amt     `json:"next_pay_amount"`
		YTM      float64 `json:"ytm_pct"`
		ByLot    bool    `json:"valued_by_lot"`
	}
	check := func(value string, capital float64, byLot bool) {
		t.Helper()
		var pos []position
		call("GET", "positions", nil, &pos)
		if len(pos) != 1 || pos[0].Qty != 5000 || pos[0].Invested.Amount != "3517.25" ||
			pos[0].Nominal.Amount != value || pos[0].ByLot != byLot {
			t.Fatalf("позиція: %+v", pos)
		}
		if pos[0].YTM < 20 || pos[0].YTM > 30 {
			t.Errorf("дохідність паперу за 70 %% номіналу: %v", pos[0].YTM)
		}
		var doc struct {
			Capital float64 `json:"capital_uah"`
		}
		call("GET", "summary", nil, &doc)
		if d := doc.Capital - capital; d > 1 || d < -1 {
			t.Errorf("капітал %v, чекали %v", doc.Capital, capital)
		}
	}

	call("POST", "lots", map[string]any{"isin": isin, "qty": 5000, "price_per_bond": "0,70345",
		"buy_date": string(today)}, nil)
	var lots []struct {
		ID    int64 `json:"id"`
		Price amt   `json:"price_per_bond"`
	}
	call("GET", "lots", nil, &lots)
	if len(lots) != 1 || lots[0].Price.Amount != "0.70345" {
		t.Fatalf("ціна лота: %+v", lots)
	}
	check("3517.25", 3517.25*40, true)

	call("POST", "quotes/manual", map[string]any{"isin": isin, "source": "mono", "price": "36", "rate": "45"}, nil)
	check("4000.00", 4000*40, false)

	// Порад на ОЗДП немає: ціни для них джерело не знає.
	all, err := st.AllBondsFrom(ctx, today)
	if err != nil || len(all) != 0 {
		t.Errorf("у ранжування потрапили ОЗДП: %+v, %v", all, err)
	}

	call("POST", "sales", map[string]any{"lot_id": lots[0].ID, "sale_date": string(today), "qty": 1000,
		"clean_per_bond": "32,138", "rate": "40", "currency": "USD"}, nil)
	var sales []struct {
		Clean  amt `json:"clean_per_bond"`
		Result amt `json:"realized_result"`
	}
	call("GET", "sales", nil, &sales)
	if len(sales) != 1 || sales[0].Clean.Amount != "0.80345" || sales[0].Result.Amount != "100.00" {
		t.Errorf("продаж: %+v", sales)
	}
}
