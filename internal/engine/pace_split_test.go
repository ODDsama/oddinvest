package engine

import (
	"context"
	"math"
	"testing"
	"time"

	money "github.com/Rhymond/go-money"

	"github.com/ODDsama/oddinvest/internal/domain"
	"github.com/ODDsama/oddinvest/internal/state"
	"github.com/ODDsama/oddinvest/internal/store"
)

// paceSplitStore — портфель, у який щомісяця купують сертифікатів на 10 000,
// мета, рубіж і достатній дохід: усе, що рахується «за фактом».
func paceSplitStore(t *testing.T) (*store.Store, *Engine, domain.Date) {
	t.Helper()
	ctx := context.Background()
	st := testStore(t)
	seed(t, st)
	today := domain.NewDate(time.Now())
	for m := 0; m < 8; m++ {
		if _, err := st.AddFundOp(ctx, domain.FundOp{Date: today.AddDays(-30 * m), Fund: "Тест",
			Kind: domain.FundBuy, Qty: 10, Amount: 10_000_00, Currency: money.UAH}); err != nil {
			t.Fatal(err)
		}
	}
	for k, v := range map[string]string{"goal_amount": "2000000", "goal_currency": "UAH",
		"goal_date": string(today.AddMonths(60)), "monthly_expenses": "5000"} {
		if err := st.SetSetting(ctx, k, v); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := st.AddCapitalMilestone(ctx, store.CapitalMilestone{Name: "рубіж",
		Amount: 1_000_000_00, Currency: money.UAH}); err != nil {
		t.Fatal(err)
	}
	return st, New(st, testLogger()), today
}

// Рухи резерву й цілей не міняють нічого з того, що сказано про портфель «за
// фактом»: дати мети, рубежу, незалежності, суми на кожен рік, важелів.
//
// Доти модель вкладала в папери весь темп, і 200 000 ₴, покладені в резерв,
// наближали мету на роки. А витрачені з нього 300 000 гасили б прогноз зовсім.
func TestReserveMovesDoNotMoveForecast(t *testing.T) {
	ctx := context.Background()
	st, e, today := paceSplitStore(t)
	goal, err := st.AddGoal(ctx, store.Goal{Name: "Авто", TargetAmount: 900_000_00, Currency: money.UAH})
	if err != nil {
		t.Fatal(err)
	}
	type fact struct {
		goal, milestone, free string
		amount, ten, income   state.Money
		base, invest          state.Money
	}
	read := func() (fact, *state.Doc) {
		t.Helper()
		doc := mustState(t, e)
		f := fact{milestone: doc.CapitalMilestones[0].ActualDate, free: doc.Independence.ActualDate,
			base: doc.Sensitivity.BaseContribUAH, invest: doc.ActualInvestMonthlyUAH,
			ten: doc.Projection[3].WithReinvestActual, income: doc.Projection[3].IncomeMonthlyActual}
		for _, r := range doc.Forecast.Rows {
			if r.Key == "actual" {
				f.goal, f.amount = r.GoalDate, r.Amount
			}
		}
		return f, doc
	}
	was, doc := read()
	if was.goal == "" || was.milestone == "" || was.free == "" {
		t.Fatalf("прогнозу за фактом немає — тест нічого не перевіряє: %+v", was)
	}
	if doc.ActualMonthlyUAH != was.invest {
		t.Fatalf("резерву немає, а темп %v ділиться: у папери %v", doc.ActualMonthlyUAH, was.invest)
	}
	pace := doc.ActualMonthlyUAH.Major()
	for _, step := range []struct {
		what string
		do   func() error
		pace float64 // на скільки зсувається весь темп
	}{
		{"200 000 у резерв", func() error {
			_, err := st.AddReserveOp(ctx, store.ReserveOp{Date: today, Amount: 200_000_00, Currency: money.UAH, Place: "сейф"})
			return err
		}, 200_000},
		{"100 000 на авто вкладом", func() error {
			_, err := st.AddTermDeposit(ctx, domain.Deposit{Bank: "ПРУТ", Currency: money.UAH, Principal: 100_000_00,
				RateBP: 1200, OpenDate: today, MaturityDate: today.AddMonths(12), Payout: domain.PayoutEnd,
				TaxBP: domain.TaxBPByLaw, GoalID: goal})
			return err
		}, 100_000},
		{"500 000 із резерву на ремонт", func() error {
			_, err := st.AddReserveOp(ctx, store.ReserveOp{Date: today, Amount: -500_000_00, Currency: money.UAH, Place: "сейф"})
			return err
		}, -500_000},
	} {
		if err := step.do(); err != nil {
			t.Fatal(err)
		}
		got, doc := read()
		if got != was {
			t.Errorf("%s: %+v, а було %+v", step.what, got, was)
		}
		pace += step.pace / (actualWindowDays / 30.44)
		if want := max(0, pace); math.Abs(doc.ActualMonthlyUAH.Major()-want) > 0.05 {
			t.Errorf("%s: весь темп %.2f, чекали %.2f", step.what, doc.ActualMonthlyUAH.Major(), want)
		}
		// «Балансир» без плану доходу питає, куди дівати ВЕСЬ темп.
		if b, err := e.Balancer(ctx, time.Now(), -1, money.UAH, -1); err != nil || b.AmountUAH != doc.ActualMonthlyUAH {
			t.Errorf("%s: балансир ділить %+v (%v), а темп %v", step.what, b, err, doc.ActualMonthlyUAH)
		}
	}
}

// «Машина часу» показує всі гроші, а мету й рубежі ставить на лінію без
// резерву й цілей: саме там сума вперше стає не меншою за названу. Внесене
// росте всім темпом, а не лише тим, що йде в папери.
func TestTimelineMarksSitOnPortfolioLine(t *testing.T) {
	ctx := context.Background()
	st, e, today := paceSplitStore(t)
	if _, err := st.AddReserveOp(ctx, store.ReserveOp{Date: today, Amount: 300_000_00, Currency: money.UAH, Place: "сейф"}); err != nil {
		t.Fatal(err)
	}
	doc := mustState(t, e)
	for _, indexed := range []bool{false, true} {
		line, err := e.Timeline(ctx, time.Now(), indexed)
		if err != nil {
			t.Fatal(err)
		}
		now := line.Points[line.Today]
		near(t, "сьогодні без резерву", now.Portfolio.Major(), doc.CapitalUAH.Major()-300_000)
		seen := 0
		for i, p := range line.Points {
			for _, ev := range p.Events {
				if ev.Kind != eventGoal && ev.Kind != eventMilestone {
					continue
				}
				seen++
				if p.Portfolio.Cmp(ev.Amount) < 0 || line.Points[i-1].Portfolio.Cmp(ev.Amount) >= 0 {
					t.Errorf("indexed=%v: %s %v стоїть там, де портфель %v після %v",
						indexed, ev.Kind, ev.Amount, p.Portfolio, line.Points[i-1].Portfolio)
				}
				if p.Value.Cmp(p.Portfolio) <= 0 {
					t.Errorf("всіх грошей %v, а без резерву %v", p.Value, p.Portfolio)
				}
			}
		}
		if seen != 2 {
			t.Errorf("indexed=%v: позначок %d, чекали мету й рубіж", indexed, seen)
		}
		const m = 24
		deval := doc.Forecast.Rows[1].DevaluationPct
		if indexed {
			deval = 0
		}
		got := line.Points[line.Today+m].Put.Major() - now.Put.Major()
		if want := domain.RealContributed(0, doc.ActualMonthlyUAH.Major(), deval, m); math.Abs(got-want) > 1 {
			t.Errorf("indexed=%v: за два роки внесено %.2f, а весь темп дає %.2f", indexed, got, want)
		}
	}
}
