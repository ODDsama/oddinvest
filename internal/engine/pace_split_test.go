package engine

import (
	"context"
	"math"
	"testing"
	"time"

	money "github.com/Rhymond/go-money"

	"github.com/ODDsama/oddinvest/internal/domain"
	"github.com/ODDsama/oddinvest/internal/nbu"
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

// Лот, переведений у резерв, для темпу — куплений одразу в резерв: у папери він
// не додає нічого, доки його купівля у вікні, і не забирає нічого, коли вона з
// вікна вийшла. Доти переведення лишалось у вікні саме: 183-го дня пара
// гасилась, а 184-го, без жодного запису, темп у папери падав, і мета
// від'їжджала на роки.
//
// Поруч — той самий портфель, у якому є лише штуки, продані до переведення: це
// звичайний вихід. Продаж уже з резерву портфеля не стосується.
func TestReserveTransferIsNotInvestPace(t *testing.T) {
	ctx := context.Background()
	const isin = "UA4000777777"
	type fact struct {
		invest, total state.Money
		months, goal  int
	}
	build := func(qty, sold int64, moved bool) func(day int) fact {
		st, e, today := paceSplitStore(t)
		pay := func(days int, typ domain.PayType, v int64) domain.Payment {
			return domain.Payment{ISIN: isin, PayDate: today.AddDays(days), Type: typ, PerBond: money.New(v, money.UAH)}
		}
		if err := st.ReplaceDirectory(ctx, []nbu.Security{{
			Bond: domain.Bond{ISIN: isin, Nominal: money.New(1000_00, money.UAH), RateBP: 1600, Maturity: today.AddDays(360)},
			Payments: []domain.Payment{pay(-185, domain.PayCoupon, 80_00), pay(-3, domain.PayCoupon, 80_00),
				pay(180, domain.PayCoupon, 80_00), pay(360, domain.PayCoupon, 80_00), pay(360, domain.PayRedemption, 1000_00)},
		}}, time.Now()); err != nil {
			t.Fatal(err)
		}
		if qty > 0 {
			lot := domain.Lot{ISIN: isin, Qty: qty, PricePerBond: money.New(1000_00, money.UAH),
				BuyDate: today.AddDays(-actualWindowDays), Channel: "nord"}
			if moved {
				lot.IsReserve, lot.ReserveSince = true, today.AddDays(-10)
			}
			id, err := st.AddLot(ctx, lot)
			if err != nil {
				t.Fatal(err)
			}
			for days, n := range map[int]int64{-50: sold, -5: 5} {
				if n == 0 || (days == -5 && !moved) {
					continue
				}
				if _, err := st.AddSale(ctx, domain.Sale{LotID: id, SaleDate: today.AddDays(days), Qty: n,
					CleanPerBond: money.New(1010_00, money.UAH), Accrued: money.New(0, money.UAH)}); err != nil {
					t.Fatal(err)
				}
			}
		}
		return func(day int) fact {
			t.Helper()
			doc, err := e.BuildState(ctx, time.Now().AddDate(0, 0, day))
			if err != nil {
				t.Fatal(err)
			}
			f := fact{invest: doc.ActualInvestMonthlyUAH, total: doc.ActualMonthlyUAH, months: doc.ActualMonths}
			for _, r := range doc.Forecast.Rows {
				if r.Key == "actual" {
					f.goal = r.GoalMonths
				}
			}
			if f.goal <= 0 {
				t.Fatalf("мети за фактом немає — тест нічого не перевіряє: %+v", f)
			}
			return f
		}
	}
	for _, sold := range []int64{0, 10} {
		with, without := build(40+sold, sold, true), build(sold, sold, false)
		// Купівля ще у вікні: 40 000 прийшли ззовні й лежать у резерві.
		got, want := with(0), without(0)
		if d := got.total.Major() - want.total.Major(); math.Abs(d-40_000/(actualWindowDays/30.44)) > 0.02 {
			t.Errorf("продано %d: весь темп більший на %.2f", sold, d)
		}
		if want.total = got.total; got != want {
			t.Errorf("продано %d, купівля у вікні: %+v, а без переведеного лота %+v", sold, got, want)
		}
		if got, want := with(1), without(1); got != want {
			t.Errorf("продано %d, купівля вийшла з вікна: %+v, а без переведеного лота %+v", sold, got, want)
		}
	}
}

// idleInput — портфель, у папери якого нічого не додається: мета, рубіж і
// достатній дохід є, а росте він самим погашенням, що йде в нові папери. Ставка
// не сповзає: інакше дохід лише меншав би, і відповідь «ніколи» не відрізнити
// від «не рахували».
func idleInput(t *testing.T) projectionInput {
	in := mixedInput(t)
	in.ActualMonthly, in.AsideMonthly = 0, 0
	income, rate := 900.0, 16.0
	in.Settings.MonthlyExpensesUAH, in.Settings.TerminalRatePct = &income, &rate
	in.Milestones = []store.CapitalMilestone{{ID: 1, Name: "рубіж", Amount: 300_000_00, Currency: money.UAH}}
	in.Cashflow = []domain.CashflowItem{{ISIN: "UA4000777777", Date: "2026-10-15", Type: domain.PayRedemption,
		Amount: money.New(50_000_00, money.UAH)}}
	return in
}

// Пів року все нове йде лише в резерв: прогноз «за фактом» стоїть на внеску
// нуль — куплене росте своїми виплатами, відкладене додається поруч. Доти лінія
// переходила на план, а його внесок підібрано під саму мету, тож «Машина часу»
// малювала її зібраною рівно до дедлайну.
func TestForecastStandsOnZeroWhenAllGoesAside(t *testing.T) {
	in := idleInput(t)
	in.AsideMonthly = 2_000
	prj := buildProjection(in)
	deadline, goal := prj.Forecast.Months, *in.Settings.GoalAmountUAH

	row := prj.Forecast.Rows[len(prj.Forecast.Rows)-1]
	if row.Key != "actual" || !row.ContribMonthly.IsZero() || row.GoalMonths <= deadline ||
		row.Amount.Major() >= goal || prj.Forecast.Hold.ContribMonthly != row.ContribMonthly {
		t.Errorf("рядок «за фактом» %+v, а дедлайн за %d міс", row, deadline)
	}
	m, ind := prj.Milestones[0], prj.Independence
	if m.ActualMonths <= 0 || m.ActualMonths >= row.GoalMonths {
		t.Errorf("рубіж у 300 тис. за %d міс, а мета в 500 за %d", m.ActualMonths, row.GoalMonths)
	}
	if ind.ActualMonths <= ind.PlanMonths {
		t.Errorf("дохід покриє життя за фактом за %d міс, за планом за %d", ind.ActualMonths, ind.PlanMonths)
	}
	if s := prj.Sensitivity; s == nil || s.BaseFrom != "actual" || s.BaseGoalMonths != row.GoalMonths ||
		s.BaseAmountUAH != row.Amount || len(s.Rows) == 0 || s.Rows[0].Lever != "contrib" {
		t.Errorf("важелі від нульового темпу: %+v", s)
	}

	look := buildOutlook(projectionTap{in: in, contribM: prj.ContribM}, OutlookMonths, OutlookAll)
	if look.Why != "" {
		t.Errorf("темп у резерв є, а прогноз відмовився: %q", look.Why)
	}
	for _, r := range prj.Rows {
		extra, _ := outsideMoney{uah: 40_000, monthly: in.AsideMonthly}.at(in.Deval, r.Years*12)
		near(t, "усі гроші за темпом", look.Points[r.Years*12].Amount.Major(), r.WithReinvestActual.Major()+extra)
	}
	at := map[string]int{}
	for month, events := range timelineLandmarks(in) {
		for _, e := range events {
			at[e.Kind] = month
		}
	}
	if at[eventGoal] != row.GoalMonths || at[eventMilestone] != m.ActualMonths || at[eventFreedom] != ind.ActualMonths {
		t.Errorf("на стрічці %v, а прогноз каже %d, %d і %d", at, row.GoalMonths, m.ActualMonths, ind.ActualMonths)
	}

	// Мету вже зібрано — рядок лишається й каже «вже».
	small := 50_000.0
	in.Settings.GoalAmountUAH = &small
	rows := buildProjection(in).Forecast.Rows
	if last := rows[len(rows)-1]; last.Key != "actual" || last.GoalMonths != -1 {
		t.Errorf("мету зібрано, а рядок %+v", last)
	}
}

// Темпу немає зовсім — майбутнє стоїть на самому плані доходу, без внеску,
// підібраного під мету. Рубежі й доти рахувались так, а мета й незалежність
// поруч із ними стояли на підібраному внеску — раніше за рубіж, менший за них.
func TestNoPaceStandsOnIncomePlan(t *testing.T) {
	in := idleInput(t)
	prj := buildProjection(in)
	goal, income := *in.Settings.GoalAmountUAH, *in.Settings.MonthlyExpensesUAH
	look := buildOutlook(projectionTap{in: in, contribM: prj.ContribM}, OutlookMonths, OutlookPortfolio)
	if look.Why == "" {
		t.Fatal("темпу немає, а причини не названо")
	}
	first := func(ok func(OutlookPoint) bool) int {
		for _, p := range look.Points {
			if ok(p) {
				return p.Month
			}
		}
		return 0
	}
	want := map[string]int{
		eventGoal:      first(func(p OutlookPoint) bool { return p.Plan.Major() >= goal }),
		eventMilestone: first(func(p OutlookPoint) bool { return p.Plan.Major() >= 300_000 }),
		eventFreedom:   first(func(p OutlookPoint) bool { return p.IncomePlan.Major() >= income }),
	}
	if got := prj.Independence.PlanMonths; got != want[eventFreedom] {
		t.Errorf("дохід покриє життя через %d міс, а лінія доходу сягає його через %d", got, want[eventFreedom])
	}
	if want[eventGoal] <= prj.Forecast.Months {
		t.Errorf("мета на лінії через %d міс, а дедлайн за %d", want[eventGoal], prj.Forecast.Months)
	}
	seen := 0
	for month, events := range timelineLandmarks(in) {
		for _, e := range events {
			seen++
			if want[e.Kind] != month {
				t.Errorf("%s на стрічці через %d міс, а лінія сягає його через %d", e.Kind, month, want[e.Kind])
			}
		}
	}
	if seen != 3 {
		t.Errorf("рубежів на стрічці %d, чекали три", seen)
	}
}
