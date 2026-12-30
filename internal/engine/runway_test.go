package engine

import (
	"context"
	"errors"
	"log/slog"
	"math"
	"testing"
	"time"

	money "github.com/Rhymond/go-money"

	"github.com/ODDsama/oddinvest/internal/domain"
	"github.com/ODDsama/oddinvest/internal/nbu"
	"github.com/ODDsama/oddinvest/internal/store"
)

func near(t *testing.T, what string, got, want float64) {
	t.Helper()
	if math.Abs(got-want) > 0.01 {
		t.Errorf("%s = %.2f, чекали %.2f", what, got, want)
	}
}

// Прохід, порахований руками: подушка, потім вклад ЦІЛКОМ, потім частина
// фонду — і продане більше не платить.
func TestRunwayWalk(t *testing.T) {
	in := runwayInput{matures: map[string]int{"deposit:1": 4}, steps: []RunwayStep{
		{Kind: "reserve", net: 15_000},
		{Kind: "deposit", key: "deposit:1", net: 20_000},
		{Kind: "fund", key: "fund:A", net: 9_000},
	}}
	for m := range runwayMonths {
		in.flows[m] = []runwayFlow{{key: "fund:A", uah: 100}, {key: "deposit:1", uah: 200}}
	}
	in.flows[1] = append(in.flows[1], runwayFlow{key: "UA1", uah: 1_000})
	in.flows[4] = append(in.flows[4], runwayFlow{key: "deposit:1", uah: 20_000})

	steps, rows, n := in.walk("2026-12-17", 10_000)
	if n != 4 || len(rows) != 5 {
		t.Fatalf("покрито %d місяців, рядків %d; чекали 4 і 5", n, len(rows))
	}
	for i, w := range []struct{ payouts, taken, left float64 }{
		{300, 9_700, 34_300}, {1_300, 25_300, 25_600}, {100, 0, 15_700},
		{100, 3_200, 5_800}, {64.44, 5_800, 0},
	} {
		near(t, rows[i].Month+" виплати", rows[i].PayoutsUAH.Major(), w.payouts)
		near(t, rows[i].Month+" узято", rows[i].TakenUAH.Major(), w.taken)
		near(t, rows[i].Month+" лишилось", rows[i].LeftUAH.Major(), w.left)
	}
	near(t, "не вистачило", rows[4].ShortUAH.Major(), 4_135.56)
	if steps[1].From != "2027-02" || steps[1].To != "2027-02" || steps[1].Matured {
		t.Errorf("вклад мав розірватись у лютому: %+v", steps[1])
	}
	if steps[2].From != "2027-04" || steps[2].To != "2027-05" {
		t.Errorf("фонд мав продаватись у квітні — травні: %+v", steps[2])
	}
}

// Вклад, до якого черга не дійшла, гаситься сам і повертає тіло потоком —
// рівно один раз.
func TestRunwayWalkMatured(t *testing.T) {
	in := runwayInput{matures: map[string]int{"deposit:1": 1}, steps: []RunwayStep{
		{Kind: "reserve", net: 25_000}, {Kind: "deposit", key: "deposit:1", net: 20_000},
	}}
	in.flows[1] = []runwayFlow{{key: "deposit:1", uah: 20_000}}
	steps, rows, n := in.walk("2026-12-17", 10_000)
	if n != 4 || !steps[1].Matured || steps[1].From != "" {
		t.Fatalf("покрито %d, вклад %+v", n, steps[1])
	}
	near(t, "лишилось по погашенні", rows[1].LeftUAH.Major(), 25_000)
}

func TestRunway(t *testing.T) {
	ctx := context.Background()
	st := testStore(t)
	seed(t, st)
	must := func(_ int64, err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	now := time.Date(2026, 12, 17, 12, 0, 0, 0, time.UTC)
	e := New(st, slog.New(slog.DiscardHandler))

	doc, err := e.Runway(ctx, now, 0)
	if err != nil || doc.Known {
		t.Fatalf("без місячних витрат рахувати нема від чого: %+v, %v", doc, err)
	}

	if err := st.SetSetting(ctx, "monthly_expenses", "20000"); err != nil {
		t.Fatal(err)
	}
	must(st.AddReserveOp(ctx, store.ReserveOp{Date: "2026-11-01", Amount: 3_000_000, Currency: money.UAH}))
	goal, err := st.AddGoal(ctx, store.Goal{Name: "Авто", TargetAmount: 50_000_000, Currency: money.UAH})
	must(goal, err)
	must(st.AddGoalOp(ctx, store.GoalOp{GoalID: goal, Date: "2026-11-01", Amount: 100_000, Currency: money.USD}))
	dep := domain.Deposit{Bank: "ПРУТ", Currency: money.UAH, Principal: 5_000_000, RateBP: 1500,
		OpenDate: "2026-11-01", MaturityDate: "2029-11-01", Payout: domain.PayoutEnd}
	must(st.AddTermDeposit(ctx, dep))
	dep.Revocable, dep.GoalID = true, goal
	must(st.AddTermDeposit(ctx, dep))
	dep.IsReserve, dep.GoalID = true, 0
	must(st.AddTermDeposit(ctx, dep))
	must(st.AddLot(ctx, domain.Lot{ISIN: "UA4000227748", Qty: 10,
		PricePerBond: money.New(99_500, money.UAH), BuyDate: "2026-11-01", Channel: "nord"}))
	card, err := st.AddDebt(ctx, domain.Debt{Name: "Картка", Kind: domain.DebtCard, Currency: money.UAH,
		StatementDay: 1, APRBp: 4800, LimitAmount: 10_000_000})
	must(card, err)
	must(st.AddDebtMark(ctx, domain.DebtMark{DebtID: card, Date: "2026-12-10", Balance: -700_000}))
	must(st.AddPlanExpense(ctx, domain.PlanExpense{Name: "Котел", Amount: 400_000, Currency: money.UAH,
		DueDate: "2026-12-01", PaidFrom: domain.PaidFromCard}))
	// Сплачена вже нічого не вимагає: запас міряє гроші, які лишились.
	must(st.AddPlanExpense(ctx, domain.PlanExpense{Name: "Гуми", Amount: 900_000, Currency: money.UAH,
		DueDate: "2026-12-10", PaidDate: "2026-12-10", PaidFrom: domain.PaidFromPlan}))
	a, err := st.AddPlanFlow(ctx, store.PlanFlow{Name: "Зарплата", Kind: "income", Amount: 5_000_000,
		Currency: money.UAH, Cadence: "month", FromDate: "2026-01-01", InvestBP: 3000})
	must(a, err)
	b, err := st.AddPlanFlow(ctx, store.PlanFlow{Name: "Підробіток", Kind: "income", Amount: 1_500_000,
		Currency: money.UAH, Cadence: "month", FromDate: "2026-01-01", InvestBP: 3000})
	must(b, err)

	doc, err = e.Runway(ctx, now, 0)
	if err != nil {
		t.Fatal(err)
	}
	near(t, "готівка", doc.CashUAH.Major(), 30_000+44_123.4)
	// «Під рукою» в ліквідності — те саме число: вклад цілі готівкою не є.
	sum, err := e.BuildState(ctx, now)
	if err != nil {
		t.Fatal(err)
	}
	near(t, "під рукою", sum.Liquidity.AvailableNowUAH.Major(), doc.CashUAH.Major())
	near(t, "під цілі", sum.Liquidity.GoalsUAH.Major(), 44_123.4)
	near(t, "цілі в капіталі — разом із вкладом", sum.GoalsUAH.Major(), 94_123.4)

	// Перший місяць: витрати, вся заборгованість картки й прострочений котел.
	near(t, "борг січня", doc.Rows[0].DebtUAH.Major(), 7_000)
	near(t, "котел", doc.Rows[0].PlannedUAH.Major(), 4_000)
	near(t, "треба в січні", doc.Rows[0].NeedUAH.Major(), 31_000)
	near(t, "треба в лютому", doc.Rows[1].NeedUAH.Major(), 20_000)
	near(t, "лютий без боргу", doc.Rows[1].DebtUAH.Major()+doc.Rows[1].PlannedUAH.Major(), 0)
	near(t, "погашення березня", doc.Rows[2].PayoutsUAH.Major(), 10_827.5)

	kinds := ""
	for _, s := range doc.Steps {
		kinds += s.Kind + "/" + s.Goal + " "
	}
	if kinds != "reserve/ goals/ deposit/ deposit/Авто " || !doc.Steps[2].Reserve {
		t.Errorf("черга: %s", kinds)
	}
	near(t, "безвідкличний", doc.LockedUAH.Major(), 50_000)
	// 74 123,40 готівки + 100 000 вкладів + 10 827,50 погашення проти
	// 31 000 першого місяця й 20 000 кожного наступного.
	if doc.Months != 8 || doc.Capped || doc.ShortMonth != "2027-09" {
		t.Errorf("вистачить на %d до %s", doc.Months, doc.ShortMonth)
	}
	if doc.BondsUAH.Major() != 0 || doc.BondsMonths != doc.Months {
		t.Errorf("папір погасився в березні, а продавати ще є що: %v, вистачить на %d", doc.BondsUAH, doc.BondsMonths)
	}
	if doc.Tighter[1].Months <= doc.Tighter[0].Months || doc.Tighter[0].Months <= doc.Months {
		t.Errorf("менші витрати мусять тягнутись довше: %+v", doc.Tighter)
	}

	// Зник лише підробіток: валова зарплата лишається й покриває все.
	doc, err = e.Runway(ctx, now, b)
	if err != nil {
		t.Fatal(err)
	}
	near(t, "зарплата лишилась", doc.Rows[0].IncomeUAH.Major(), 50_000)
	if !doc.Capped || len(doc.Incomes) != 2 {
		t.Errorf("із зарплатою мало вистачати: %d, %+v", doc.Months, doc.Incomes)
	}
	if _, err = e.Runway(ctx, now, a+b+100); !errors.Is(err, ErrRunwayIncome) {
		t.Errorf("невідоме джерело: %v", err)
	}
}

// Папір у черзі, порахований руками: ціна щомісяця інша, купон із неї вийшов,
// продана частка більше не платить, а погашений не вартий нічого.
func TestRunwayWalkBonds(t *testing.T) {
	worth := make([]float64, runwayMonths)
	copy(worth, []float64{20_000, 19_000, 19_200})
	in := runwayInput{steps: []RunwayStep{{Kind: "reserve", net: 15_000}, {key: "UA1", worth: worth}}}
	in.flows[1] = []runwayFlow{{key: "UA1", uah: 1_000}}
	in.flows[3] = []runwayFlow{{key: "UA1", uah: 20_000}}
	_, rows, n := in.walk("2026-12-17", 10_000)
	if n != 3 || len(rows) != 4 {
		t.Fatalf("покрито %d, рядків %d; чекали 3 і 4", n, len(rows))
	}
	for i, w := range []struct{ payouts, taken, left float64 }{
		{0, 10_000, 25_000},
		{1_000, 9_000, 15_000}, // 5 000 резерву й 4 000 із 19 000 паперу
		{0, 10_000, 5_157.89},  // 15/19 паперу за новою ціною — 15 157,89
		{5_372.81, 0, 0},       // решта частки гаситься: 5 157,89/19 200 від 20 000
	} {
		near(t, rows[i].Month+" виплати", rows[i].PayoutsUAH.Major(), w.payouts)
		near(t, rows[i].Month+" узято", rows[i].TakenUAH.Major(), w.taken)
		near(t, rows[i].Month+" лишилось", rows[i].LeftUAH.Major(), w.left)
	}
}

// Облігації «якщо продати» — та сама оцінка, що в «Потрібних грошах» на той
// самий день, і папір двох брокерів не губиться й не двоїться. Головний строк
// від них не міняється.
func TestRunwayWithBondsSold(t *testing.T) {
	ctx := context.Background()
	st, e, now, _ := needFixture(t)
	if _, err := st.AddLot(ctx, domain.Lot{ISIN: needWeak, Qty: 5, PricePerBond: money.New(100_000, money.UAH),
		BuyDate: "2026-12-10", Channel: "Інший"}); err != nil {
		t.Fatal(err)
	}
	if err := st.SetSetting(ctx, "monthly_expenses", "25000"); err != nil {
		t.Fatal(err)
	}
	doc, err := e.Runway(ctx, now, 0)
	if err != nil {
		t.Fatal(err)
	}
	// 15 000 готівки проти 25 000 на місяць; з 45 паперами по тисячі разом
	// близько 60 000 — це два місяці.
	if doc.Months != 0 || doc.BondsMonths != 2 || doc.BondsCapped {
		t.Errorf("вистачить на %d, з облігаціями на %d — чекали 0 і 2", doc.Months, doc.BondsMonths)
	}
	need, err := e.Need(ctx, now, NeedQuery{Amount: 0, Currency: money.UAH, By: "2027-01-31"})
	if err != nil {
		t.Fatal(err)
	}
	sum := 0.0
	for _, r := range need.Rows {
		if r.Kind == "bond" {
			sum += r.HaveUAH.Major()
		}
	}
	if sum < 44_000 {
		t.Fatalf("папери коштують %.2f — тест нічого не перевіряє", sum)
	}
	near(t, "якщо продати", doc.BondsUAH.Major(), sum)
}

// Папери продають останніми, після всієї черги. 30 шт. погасяться в березні й дадуть
// 31 500 ₴ разом із купоном, а продані в січні — близько 30 000. Резерву на січень і
// лютий вистачає, тож 50 000 + 31 500 — це чотири місяці по 20 300; якби спершу
// продавали папери, четвертому забракло б.
func TestRunwaySellsBondsLast(t *testing.T) {
	ctx := context.Background()
	st := testStore(t)
	now := time.Date(2026, 12, 17, 12, 0, 0, 0, time.UTC)
	const isin = "UA4000000003"
	if err := st.ReplaceDirectory(ctx, []nbu.Security{{
		Bond: domain.Bond{ISIN: isin, Nominal: money.New(100_000, money.UAH), RateBP: 1000, Maturity: "2027-03-17"},
		Payments: []domain.Payment{
			{ISIN: isin, PayDate: "2026-09-17", Type: domain.PayCoupon, PerBond: money.New(5_000, money.UAH)},
			{ISIN: isin, PayDate: "2027-03-17", Type: domain.PayCoupon, PerBond: money.New(5_000, money.UAH)},
			{ISIN: isin, PayDate: "2027-03-17", Type: domain.PayRedemption, PerBond: money.New(100_000, money.UAH)},
		}}}, now); err != nil {
		t.Fatal(err)
	}
	if err := errors.Join(st.SaveRate(ctx, money.USD, 400_000, "2026-12-17"), st.SetSetting(ctx, "monthly_expenses", "20300")); err != nil {
		t.Fatal(err)
	}
	if _, err := st.AddReserveOp(ctx, store.ReserveOp{Date: "2026-11-01", Amount: 5_000_000, Currency: money.UAH}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.AddLot(ctx, domain.Lot{ISIN: isin, Qty: 30, PricePerBond: money.New(100_000, money.UAH), BuyDate: "2026-11-01"}); err != nil {
		t.Fatal(err)
	}
	doc, err := New(st, slog.New(slog.DiscardHandler)).Runway(ctx, now, 0)
	if err != nil {
		t.Fatal(err)
	}
	if doc.Months != 4 || doc.BondsMonths != 4 {
		t.Errorf("вистачить на %d, з продажем облігацій на %d — чекали 4 і 4", doc.Months, doc.BondsMonths)
	}
}

// Фонд, що сам докуповує сертифікати, порахований руками: 100 шт. по 12 ₴,
// обіцяє 24 %, витрати 400 ₴. Рента 24,00, 24,48 і 24,96 ₴ — щоразу це два
// сертифікати, тож на рахунок лягає 0,00, 0,48 і 0,96, а 24 ₴ додаються до самого
// фонду. Продана частка більше не платить і не докуповує.
func TestRunwayReinvestingFund(t *testing.T) {
	ctx := context.Background()
	st := testStore(t)
	if err := st.SaveRate(ctx, money.USD, 400_000, "2026-12-17"); err != nil {
		t.Fatal(err)
	}
	if err := st.SetSetting(ctx, "monthly_expenses", "400"); err != nil {
		t.Fatal(err)
	}
	if _, err := st.AddFundOp(ctx, domain.FundOp{Date: "2026-11-01", Fund: "Фонд", Kind: domain.FundBuy,
		Qty: 100, Amount: 120_000, Currency: money.UAH}); err != nil {
		t.Fatal(err)
	}
	funds, err := st.ListFunds(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err := st.RenameFund(ctx, funds[0].ID, store.Fund{Name: "Фонд", Currency: money.UAH,
		Kind: store.FundReinvesting, PayoutDay: 10, ExpectedYieldBP: 2400}); err != nil {
		t.Fatal(err)
	}
	doc, err := New(st, slog.New(slog.DiscardHandler)).Runway(ctx, time.Date(2026, 12, 17, 12, 0, 0, 0, time.UTC), 0)
	if err != nil {
		t.Fatal(err)
	}
	if doc.Months != 3 || len(doc.Rows) != 4 {
		t.Fatalf("вистачить на %d, рядків %d — чекали 3 і 4", doc.Months, len(doc.Rows))
	}
	for i, w := range []struct{ payouts, left float64 }{
		{0, 824},       // 1 200 + 24 − 400
		{0.32, 440.48}, // лишилось 824 із 1 224: 0,48 і 24 ₴ на цю частку
		{0.34, 49.29},
	} {
		near(t, doc.Rows[i].Month+" виплати", doc.Rows[i].PayoutsUAH.Major(), w.payouts)
		near(t, doc.Rows[i].Month+" лишилось", doc.Rows[i].LeftUAH.Major(), w.left)
	}
}

// Фонд, що закриється в межах розрахунку, віддає гроші сам, і рівно стільки, скільки
// називають «Потрібні гроші» на той день: накопичувальний — із ростом до закриття й
// податком закриття, а не дочасного виходу. Доки не закрився, він у черзі, як і був.
func TestRunwayFundCloses(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 12, 17, 12, 0, 0, 0, time.UTC)
	for _, c := range []struct {
		name, kind string
		spend      string  // місячні витрати: резерву 60 000
		from       string  // коли черга дійшла до фонду
		left       float64 // яка частка лишилась до закриття
	}{
		{"накопичувальний закриється сам", store.FundAccumulating, "20000", "", 1},
		{"той, що платить, — теж", store.FundDistributing, "20000", "", 1},
		{"докуплене до закриття прийде з рештою", store.FundReinvesting, "20000", "", 1},
		// Січень просить 70 000: ще 10 000 дає фонд, десяту частину себе.
		{"частину встигли продати", store.FundAccumulating, "70000", "2027-01", 0.9},
	} {
		st := testStore(t)
		if err := st.SaveRate(ctx, money.USD, 400_000, "2026-12-17"); err != nil {
			t.Fatal(err)
		}
		if err := st.SetSetting(ctx, "monthly_expenses", c.spend); err != nil {
			t.Fatal(err)
		}
		if _, err := st.AddReserveOp(ctx, store.ReserveOp{Date: "2026-11-01", Amount: 6_000_000, Currency: money.UAH}); err != nil {
			t.Fatal(err)
		}
		if _, err := st.AddFundOp(ctx, domain.FundOp{Date: "2026-11-01", Fund: "Фонд", Kind: domain.FundBuy,
			Qty: 1000, Amount: 10_000_000, Currency: money.UAH}); err != nil {
			t.Fatal(err)
		}
		funds, err := st.ListFunds(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if err := st.RenameFund(ctx, funds[0].ID, store.Fund{Name: "Фонд", Currency: money.UAH, Kind: c.kind, PayoutDay: 10,
			ExpectedYieldBP: 2400, IncomeTaxBP: 1400, ExitTaxBP: 2300, CloseDate: "2027-02-15"}); err != nil {
			t.Fatal(err)
		}
		e := New(st, slog.New(slog.DiscardHandler))
		run, err := e.Runway(ctx, now, 0)
		if err != nil {
			t.Fatal(err)
		}
		need, err := e.Need(ctx, now, NeedQuery{Amount: 0, Currency: money.UAH, By: "2027-02-15"})
		if err != nil {
			t.Fatal(err)
		}
		atClose := needRow(t, need, "fund", "Фонд").HaveUAH.Major()
		if c.kind == store.FundAccumulating && atClose < 102_000 {
			t.Fatalf("%s: на закритті %.2f — фонд не ріс, тест нічого не перевіряє", c.name, atClose)
		}
		s, feb := run.Steps[1], run.Rows[1]
		if s.Kind != "fund" || !s.Matured || s.To != "2027-02" || s.Until != "2027-02-15" || s.From != c.from {
			t.Fatalf("%s: крок фонду %+v", c.name, s)
		}
		hands := atClose
		if c.from != "" {
			hands = 100_000 // продавали за сьогоднішньою ціною
		}
		near(t, c.name+": на руки", s.AmountUAH.Major(), hands)
		dividends := 0.0
		for _, r := range need.Rows {
			if r.Name == "dividend" {
				dividends = r.HaveUAH.Major()
			}
		}
		came := run.Rows[0].PayoutsUAH.Major() + feb.PayoutsUAH.Major()
		near(t, c.name+": усе, що прийшло", came, atClose*c.left+dividends)
		near(t, c.name+": лишилось у лютому", feb.LeftUAH.Major(),
			60_000+100_000*(1-c.left)-2*feb.SpendUAH.Major()+came)
	}
}
