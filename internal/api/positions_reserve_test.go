package api

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/ODDsama/oddinvest/internal/domain"
	"github.com/ODDsama/oddinvest/internal/engine"
	money "github.com/Rhymond/go-money"
)

// Папір, що лежить і в портфелі, і в резерві, приходить двома частинами:
// портфельна без резерву й резервна за ціною викупу. Лише в резерві —
// портфельної немає зовсім.
func TestPositionsSplitReservePart(t *testing.T) {
	srv, st := testServer(t)
	richPortfolio(t, srv.URL, st, halfYearAgo())
	type part struct {
		ISIN         string
		Qty          int64
		Nominal      engine.MoneyJSON
		ReserveQty   int64             `json:"reserve_qty"`
		ReserveWorth *engine.MoneyJSON `json:"reserve_worth"`
		RealPct      float64           `json:"real_pct"`
		Own          *struct {
			Qty     int64
			Nominal engine.MoneyJSON
			RealPct float64 `json:"real_pct"`
		}
	}
	get := func() map[string]part {
		t.Helper()
		_, body := do(t, "GET", srv.URL+"/api/positions", "")
		var rows []part
		if err := json.Unmarshal([]byte(body), &rows); err != nil {
			t.Fatalf("%v: %s", err, body)
		}
		out := map[string]part{}
		for _, r := range rows {
			out[r.ISIN] = r
		}
		return out
	}
	const isin = "UA4000227748"
	before := get()[isin]
	if before.Qty == 0 || before.Own != nil || before.ReserveWorth != nil {
		t.Fatalf("без резерву: %+v", before)
	}
	if _, err := st.AddLot(context.Background(), domain.Lot{ISIN: isin, Qty: 7, PricePerBond: money.New(1_015_00, money.UAH),
		Fee: money.New(0, money.UAH), BuyDate: domain.NewDate(time.Now()), Channel: "nord", IsReserve: true}); err != nil {
		t.Fatal(err)
	}
	mixed := get()[isin]
	if mixed.Qty != before.Qty+7 || mixed.ReserveQty != 7 || mixed.ReserveWorth == nil || mixed.ReserveWorth.Amount != "7105.00" {
		t.Errorf("разом: %+v", mixed)
	}
	if mixed.Own == nil || mixed.Own.Qty != before.Qty || mixed.Own.Nominal != before.Nominal || mixed.Own.RealPct != before.RealPct {
		t.Errorf("портфельна частина %+v, а до резерву була %+v", mixed.Own, before)
	}

	lots, err := st.ListLots(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	for _, l := range lots {
		if l.ISIN == isin {
			l.IsReserve = true
			if err := st.UpdateLot(context.Background(), l); err != nil {
				t.Fatal(err)
			}
		}
	}
	if all := get()[isin]; all.Own != nil || all.ReserveQty != all.Qty {
		t.Errorf("увесь у резерві: %+v", all)
	}
}
