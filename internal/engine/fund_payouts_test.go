package engine

import (
	"context"
	"log/slog"
	"slices"
	"testing"
	"time"

	money "github.com/Rhymond/go-money"

	"github.com/ODDsama/oddinvest/internal/domain"
	"github.com/ODDsama/oddinvest/internal/store"
)

// Фонд платить, доки не закрився, — однаково в «Виплатах», маршруті й позиції. У сам
// день закриття він віддає все разом, і окремого дивіденду того дня немає.
func TestFundPaysUntilItCloses(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 12, 17, 12, 0, 0, 0, time.UTC)
	for _, c := range []struct {
		closes string
		want   []string
	}{
		{"2027-02-15", []string{"2027-01-11", "2027-02-10"}},
		{"2027-02-10", []string{"2027-01-11"}},
		{"2027-01-05", nil},
	} {
		st := testStore(t)
		if _, err := st.AddFundOp(ctx, domain.FundOp{Date: "2026-11-01", Fund: "Фонд", Kind: domain.FundBuy,
			Qty: 100, Amount: 120_000, Currency: money.UAH, Broker: "Мій"}); err != nil {
			t.Fatal(err)
		}
		funds, err := st.ListFunds(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if err := st.RenameFund(ctx, funds[0].ID, store.Fund{Name: "Фонд", Currency: money.UAH, PayoutDay: 10,
			ExpectedYieldBP: 2400, CloseDate: c.closes}); err != nil {
			t.Fatal(err)
		}
		e := New(st, slog.New(slog.DiscardHandler))
		cal, err := e.Calendar(ctx, "2026-12-17", "2026-12-17")
		if err != nil {
			t.Fatal(err)
		}
		route, err := e.Route(ctx, now, nil)
		if err != nil {
			t.Fatal(err)
		}
		doc, err := e.BuildState(ctx, now)
		if err != nil {
			t.Fatal(err)
		}
		if next := doc.Funds[0].NextPayout; next != "" && !slices.Contains(c.want, next) {
			t.Errorf("закриття %s: у позиції наступна виплата %s", c.closes, next)
		}
		var got, legs []string
		for _, p := range cal {
			got = append(got, string(p.Date))
		}
		for _, l := range route.Legs {
			legs = append(legs, l.Date)
		}
		if !slices.Equal(got, c.want) || !slices.Equal(legs, c.want) {
			t.Errorf("закриття %s: у «Виплатах» %v, у маршруті %v — чекали %v", c.closes, got, legs, c.want)
		}
	}
}
