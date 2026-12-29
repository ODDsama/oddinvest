package api

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	money "github.com/Rhymond/go-money"

	"github.com/ODDsama/oddinvest/internal/domain"
	"github.com/ODDsama/oddinvest/internal/store"
)

type mapGroup struct {
	Key    string
	Amount float64
	Share  float64 `json:"share_pct"`
	Over   float64
	Items  []struct {
		Item, Kind, Name, Place, Spot string
		Amount, Over                  float64
	}
}

type mapDoc struct {
	Total                 float64
	Kind, Currency, Place []mapGroup
}

// Кожен поділ складається в капітал, частини — у свої речі, валютна частка
// та сама, що в документі, а перевищення — ті самі, що в концентрації.
func TestMoneyMapAddsUpToCapital(t *testing.T) {
	for _, report := range []string{"UAH", "USD"} {
		t.Run(report, func(t *testing.T) {
			ctx := context.Background()
			srv, st := testServer(t)
			richPortfolio(t, srv.URL, st, halfYearAgo())
			must := func(err error) {
				t.Helper()
				if err != nil {
					t.Fatal(err)
				}
			}
			day := func(n int) domain.Date { return domain.NewDate(time.Now().AddDate(0, 0, n)) }
			goal, err := st.AddGoal(ctx, store.Goal{Name: "Авто", TargetAmount: 10_000_000, Currency: money.UAH})
			must(err)
			// Звичайний вклад із накопиченим відсотком і вклади з призначенням.
			for _, d := range []domain.Deposit{
				{Bank: "ПРУТ", Currency: money.UAH, Principal: 5_000_000, RateBP: 1500},
				{Bank: "nord", Currency: money.USD, Principal: 100_000, RateBP: 300, IsReserve: true},
				{Bank: "ПРУТ", Currency: money.UAH, Principal: 700_000, RateBP: 1500, GoalID: goal},
			} {
				d.OpenDate, d.MaturityDate, d.Payout, d.TaxBP = day(-90), day(200), domain.PayoutEnd, domain.TaxBPByLaw
				_, err := st.AddTermDeposit(ctx, d)
				must(err)
			}
			_, err = st.AddLot(ctx, domain.Lot{ISIN: "UA4000227748", Qty: 7, PricePerBond: money.New(101_500, money.UAH),
				Fee: money.New(0, money.UAH), BuyDate: day(-20), Channel: "nord", IsReserve: true})
			must(err)
			_, err = st.AddReserveOp(ctx, store.ReserveOp{Date: day(-9), Amount: 300_000, Currency: money.UAH, Place: "сейф"})
			must(err)
			if resp, b := do(t, "PUT", srv.URL+"/api/settings", `{"report_currency":"`+report+
				`","limit_broker_pct":"10","limit_isin_pct":"5"}`); resp.StatusCode >= 300 {
				t.Fatalf("налаштування: %d %s", resp.StatusCode, b)
			}
			get := func(path string, into any) {
				t.Helper()
				resp, body := do(t, "GET", srv.URL+path, "")
				if resp.StatusCode != 200 {
					t.Fatalf("%s: %d %s", path, resp.StatusCode, body)
				}
				must(json.Unmarshal([]byte(body), into))
			}
			var d mapDoc
			get("/api/money-map", &d)
			var sum struct {
				Capital       float64 `json:"capital_uah"`
				USD           float64 `json:"usd_share_pct"`
				Concentration []struct {
					Dimension, Key string
					Over           float64 `json:"over_uah"`
				}
			}
			get("/api/summary", &sum)

			if sum.Capital == 0 || !near(d.Total, sum.Capital, 0.01) {
				t.Fatalf("разом %.2f, капітал %.2f", d.Total, sum.Capital)
			}
			for name, groups := range map[string][]mapGroup{"вид": d.Kind, "валюта": d.Currency, "установа": d.Place} {
				all := 0.0
				for _, g := range groups {
					all += g.Amount
					in := 0.0
					for _, it := range g.Items {
						in += it.Amount
						if it.Item == "" {
							t.Errorf("%s: %s/%s без рядка списку", name, g.Key, it.Name)
						}
					}
					if !near(in, g.Amount, 0.1) {
						t.Errorf("%s %q: %.2f, а речі в ній %.2f", name, g.Key, g.Amount, in)
					}
				}
				if !near(all, sum.Capital, 0.1) {
					t.Errorf("%s: частини дають %.2f, капітал %.2f", name, all, sum.Capital)
				}
			}
			usd := 0.0
			for _, g := range d.Currency {
				if g.Key == money.USD {
					usd = g.Share
				}
			}
			if usd == 0 || !near(usd, sum.USD, 0.02) {
				t.Errorf("частка USD %.2f, у документі %.2f", usd, sum.USD)
			}
			over := map[string]float64{}
			for _, g := range d.Place {
				if g.Over > 0 {
					over["broker/"+g.Key] = g.Over
				}
				for _, it := range g.Items {
					if it.Over > 0 && it.Kind == "bond" {
						over["isin/"+it.Name] = it.Over
					}
				}
			}
			seen := 0
			for _, c := range sum.Concentration {
				if c.Over > 0 && (c.Dimension == "broker" || (c.Dimension == "isin" && over["isin/"+c.Key] > 0)) {
					seen++
					if !near(over[c.Dimension+"/"+c.Key], c.Over, 0.01) {
						t.Errorf("%s %s: понад ліміт %.2f, у концентрації %.2f", c.Dimension, c.Key,
							over[c.Dimension+"/"+c.Key], c.Over)
					}
				}
			}
			if seen < 2 || seen != len(over) {
				t.Errorf("перевищень звірено %d із %d", seen, len(over))
			}
		})
	}
}
