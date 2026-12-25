package engine

import (
	"context"
	"log/slog"
	"testing"
	"time"

	money "github.com/Rhymond/go-money"

	"github.com/ODDsama/oddinvest/internal/domain"
	"github.com/ODDsama/oddinvest/internal/nbu"
	"github.com/ODDsama/oddinvest/internal/state"
	"github.com/ODDsama/oddinvest/internal/store"
)

// Минуле, пораховане руками: купон — це гроші, що вийшли з портфеля, тож
// внесене він зменшує, а наросле — ні; погашення стоїть у своєму місяці.
func TestTimelinePast(t *testing.T) {
	ctx := context.Background()
	st := testStore(t)
	now := time.Date(2026, 12, 31, 12, 0, 0, 0, time.UTC)
	const isin = "UA4000000001"
	pay := func(date string, typ domain.PayType, minor int64) domain.Payment {
		return domain.Payment{ISIN: isin, PayDate: domain.Date(date), Type: typ, PerBond: money.New(minor, money.UAH)}
	}
	if err := st.ReplaceDirectory(ctx, []nbu.Security{{
		Bond: domain.Bond{ISIN: isin, Nominal: money.New(100_000, money.UAH), RateBP: 1600, Maturity: "2027-11-10"},
		Payments: []domain.Payment{pay("2026-11-11", domain.PayCoupon, 8_000),
			pay("2027-11-10", domain.PayCoupon, 8_000), pay("2027-11-10", domain.PayRedemption, 100_000)},
	}}, now); err != nil {
		t.Fatal(err)
	}
	if _, err := st.AddLot(ctx, domain.Lot{ISIN: isin, Qty: 10, PricePerBond: money.New(99_000, money.UAH),
		BuyDate: "2026-10-05", Channel: "mono"}); err != nil {
		t.Fatal(err)
	}
	doc, err := New(st, slog.New(slog.DiscardHandler)).Timeline(ctx, now, false)
	if err != nil {
		t.Fatal(err)
	}
	// 31-го: місяць назад — це 30 листопада, а не 1 грудня.
	for i, date := range []domain.Date{"2026-10-31", "2026-11-30", "2026-12-31"} {
		if doc.Points[i].Date != date {
			t.Fatalf("точка %d датована %s, чекали %s", i, doc.Points[i].Date, date)
		}
	}
	if doc.Today != 2 {
		t.Fatalf("сьогодні — точка %d", doc.Today)
	}
	near(t, "внесено в жовтні", doc.Points[0].Put.Major(), 9_900)
	near(t, "внесено після купона", doc.Points[1].Put.Major(), 9_100)
	near(t, "виплачено в листопаді", doc.Points[1].Income.Major(), 800)
	near(t, "виплачено в грудні", doc.Points[2].Income.Major(), 0)
	if g := doc.Points[1].Grown.Major(); g < 900 {
		t.Errorf("наросло %.2f: купон мав лишитись заробленим", g)
	}
	due := doc.Points[doc.Today+11]
	if len(due.Events) != 1 || due.Events[0].Kind != eventMatures || due.Events[0].Label != isin {
		t.Fatalf("листопад 2027 (%s): %+v", due.Date, due.Events)
	}
	near(t, "погашення без купона", due.Events[0].Amount.Major(), 10_000)
}

// Внесок, що росте з курсом, не втрачає ваги: внесене — рівно темп × місяці,
// лінія вища, а мета ближча.
func TestTimelineIndexedContrib(t *testing.T) {
	in := mixedInput(t)
	flat := buildOutlook(projectionTap{in: in}, 120, OutlookPortfolio)
	flatGoal := goalYM(in)
	in.ContribIndexed = true
	grow := buildOutlook(projectionTap{in: in}, 120, OutlookPortfolio)
	near(t, "внесено за десять років",
		grow.Points[120].Contributed.Major()-projectionStart(in.Capital), in.ActualMonthly*120)
	if a, b := flat.Points[120].Amount.Major(), grow.Points[120].Amount.Major(); b <= a {
		t.Errorf("капітал %.2f, а за сталого внеску %.2f", b, a)
	}
	if g := goalYM(in); g == 0 || g > flatGoal {
		t.Errorf("мета в %d, а за сталого внеску в %d", g, flatGoal)
	}
}

// Рубежі стоять у тих самих місяцях, що їх називає прогноз.
func TestTimelineLandmarks(t *testing.T) {
	in := mixedInput(t)
	in.Milestones = []store.CapitalMilestone{{ID: 1, Name: "рубіж", Amount: 40_000_000, Currency: money.UAH}}
	prj := buildProjection(in)
	marks := timelineLandmarks(projectionTap{in: in, contribM: prj.ContribM})
	at := map[string]int{}
	for m, events := range marks {
		for _, e := range events {
			at[e.Kind] = m
			if e.Amount.IsZero() || e.Amount.Currency() != state.Major(1, money.UAH).Currency() {
				t.Errorf("%s: сума %v", e.Kind, e.Amount)
			}
		}
	}
	if want := prj.Milestones[0].ActualMonths; want <= 0 || at[eventMilestone] != want {
		t.Errorf("рубіж на місяці %d, прогноз каже %d", at[eventMilestone], want)
	}
	if m := at[eventGoal]; m == 0 || store.GoalYM(in.Today, m) != goalYM(in) {
		t.Errorf("мета на місяці %d, прогноз каже %d", m, goalYM(in))
	}
}
