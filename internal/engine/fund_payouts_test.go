package engine

import (
	"context"
	"log/slog"
	"math"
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

// Після закриття фонду прогноз поводиться, як решта сторінок: гроші повернулись — з
// податком на дохід, якщо він є, — і працюють під ставку прогнозу. Доти фонд, що
// платить, платив у прогнозі вічно, хоч «Виплати» спинялись на даті закриття.
func TestClosedFundReturnsMoneyInForecast(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 12, 17, 12, 0, 0, 0, time.UTC)
	today := domain.NewDate(now)
	run := func(kind, closes string) (*OutlookDoc, *Engine) {
		t.Helper()
		st := testStore(t)
		// 100 000 ₴ вкладено, сертифікати подорожчали до 120 000.
		if _, err := st.AddFundOp(ctx, domain.FundOp{Date: "2026-11-01", Fund: "Дуб", Kind: domain.FundBuy,
			Qty: 1000, Amount: 10_000_000, Currency: money.UAH, Broker: "Мій"}); err != nil {
			t.Fatal(err)
		}
		funds, err := st.ListFunds(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if err := st.RenameFund(ctx, funds[0].ID, store.Fund{Name: "Дуб", Currency: money.UAH, Kind: kind, PayoutDay: 14,
			ExpectedYieldBP: 1800, IncomeTaxBP: 1400, ExitTaxBP: 2300, CloseDate: closes}); err != nil {
			t.Fatal(err)
		}
		if _, err := st.AddFundPricePoints(ctx, funds[0].ID, []domain.FundPrice{{Date: "2026-12-10", Price: 1_200_000}}); err != nil {
			t.Fatal(err)
		}
		if _, err := st.AddPlanFlow(ctx, planFlow(0, "зарплата", "2026-01-10", 5_000)); err != nil {
			t.Fatal(err)
		}
		for k, v := range map[string]string{"goal_amount": "2000000", "goal_currency": "UAH", "goal_date": "2032-01-01",
			"uah_devaluation_pct": "2"} {
			if err := st.SetSetting(ctx, k, v); err != nil {
				t.Fatal(err)
			}
		}
		e := New(st, testLogger())
		out, err := e.BuildOutlook(ctx, now, OutlookPortfolio)
		if err != nil {
			t.Fatal(err)
		}
		return out, e
	}
	income := func(o *OutlookDoc, m int) float64 { return o.Points[m].Income.Major() }
	for _, kind := range []string{"", store.FundReinvesting} {
		open, _ := run(kind, "")
		half, e := run(kind, "2027-07-05")
		for m := range 7 {
			if a, b := half.Points[m].Amount.Major(), open.Points[m].Amount.Major(); a != b {
				t.Errorf("%q, місяць %d: до закриття капітал %.2f, без дати %.2f", kind, m, a, b)
			}
		}
		if kind == "" && !(income(open, 6) == income(half, 6) && income(half, 24) != income(open, 24)) {
			t.Errorf("дохід за два роки %.2f, хоч фонд закрився; без дати %.2f", income(half, 24), income(open, 24))
		}
		// Подія на осі — та сама сума, що в «Потрібних грошах» на день закриття. А
		// податок у ній — лише з подорожчання на 20 000 ₴: докуплене самим фондом за сім
		// місяців уже після податку.
		plan, _, err := e.PlanTimeline(ctx, now)
		if err != nil {
			t.Fatal(err)
		}
		src, err := e.loadSources(ctx, today)
		if err != nil {
			t.Fatal(err)
		}
		stages, err := needStages(src, needMarket{}, today, "2027-07-05")
		if err != nil {
			t.Fatal(err)
		}
		want := 0.0
		for _, r := range stages[0] {
			if r.Kind == "fund" {
				want = r.net
			}
		}
		if ev := plan.Profile.Events; len(ev) != 1 || ev[0].Kind != "fund" || ev[0].Date != "2027-07-05" ||
			want < 100_000 || math.Abs(ev[0].AmountUAH.Major()-want) > want/50 {
			t.Errorf("%q: у профілі %+v, а «Потрібні гроші» кажуть %.2f", kind, plan.Profile.Events, want)
		} else {
			net := 120_000 - 20_000*0.14
			if kind == store.FundReinvesting {
				net += 120_000 * (math.Pow(1+0.18*0.86, 7.0/12) - 1)
			}
			if math.Abs(ev[0].AmountUAH.Major()-net) > 0.01 {
				t.Errorf("%q: на закритті %.2f, чекали %.2f", kind, ev[0].AmountUAH.Major(), net)
			}
		}
		// Закритий торік, а досі в позиціях, — віддає одразу; цього місяця — теж.
		for _, closes := range []string{"2025-12-01", "2026-12-28"} {
			gone, e := run(kind, closes)
			if plan, _, err := e.PlanTimeline(ctx, now); err != nil || (len(plan.Profile.Events) == 1) != (closes > string(today)) {
				t.Errorf("%q, закриття %s: у профілі %+v (%v)", kind, closes, plan.Profile.Events, err)
			}
			if a, b := income(gone, 24), income(open, 24); kind == "" && a == b {
				t.Errorf("закриття %s: фонд і далі платить %.2f", closes, a)
			}
			if a, b := gone.Points[24].Amount.Major(), half.Points[24].Amount.Major(); a == open.Points[24].Amount.Major() || a <= 0 || b <= 0 {
				t.Errorf("%q, закриття %s: капітал за два роки %.2f, ніби дати немає", kind, closes, a)
			}
		}
	}
}
