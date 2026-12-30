package engine

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/ODDsama/oddinvest/internal/domain"
	"github.com/ODDsama/oddinvest/internal/state"
	"github.com/ODDsama/oddinvest/internal/store"
	money "github.com/Rhymond/go-money"
)

// Закритий вклад не стирає відсотків, які вже надійшли до закриття.
//
// Вклад із помісячною виплатою жив пів року, щомісяця виплачуючи відсотки,
// — і щойно людина записувала дострокове розірвання, рух грошей і XIRR
// пропускали ВЕСЬ графік заднім числом: дохід падав на суму всіх виплат, а
// XIRR показував збиток. Тепер розірвання — окремий вихід на суму тіла, а
// виплати до нього лишаються виплатами.
func TestClosedDepositKeepsInterestPaidBeforeClosing(t *testing.T) {
	ctx := context.Background()
	st := testStore(t)
	today := domain.NewDate(time.Now())
	open := today.AddMonths(-7)
	dep := domain.Deposit{
		Bank: "ПРУТ", Currency: money.UAH, Principal: 120_000_00,
		RateBP: 1500, OpenDate: open, MaturityDate: open.AddMonths(12),
		Payout: domain.PayoutMonthly, TaxBP: 2300,
	}
	id, err := st.AddTermDeposit(ctx, dep)
	if err != nil {
		t.Fatal(err)
	}
	e := New(st, testLogger())
	summary := func() CashSummary {
		t.Helper()
		ev, err := e.CashEvents(ctx)
		if err != nil {
			t.Fatal(err)
		}
		return SummarizeCash(ev, "1970-01-01", today)
	}
	before := summary()
	if before.Income <= 0 {
		t.Fatalf("до закриття дохід %d — виплат відсотків не видно взагалі", before.Income)
	}

	// Закриття сьогодні: тіло повернулось, відсотки до того вже надійшли.
	dep.ID, dep.ClosedDate, dep.ClosedAmount = id, today, 120_000_00
	if err := st.UpdateTermDeposit(ctx, dep); err != nil {
		t.Fatal(err)
	}
	after := summary()
	// Виплати до закриття нікуди не зникли, а розірвання — рівно повернене
	// тіло, і стоїть воно виходом (покупкою з плюсом), а не доходом.
	if after.Income != before.Income {
		t.Errorf("дохід %d → %d — виплачені раніше відсотки зникли заднім числом",
			before.Income, after.Income)
	}
	if got := after.Purchase - before.Purchase; got != 120_000_00 {
		t.Errorf("розірвання дало вихід %d коп., чекали рівно тіло 12000000", got)
	}
	var interest int
	for _, ev := range after.Rows {
		if ev.Kind == FlowIncome {
			interest++
		}
	}
	if interest < 6 {
		t.Errorf("у русі грошей %d виплат відсотків, чекали щонайменше 6 до закриття", interest)
	}
}

// Те саме в домені: XIRR бачить виплати до закриття.
func TestClosedDepositFlowsKeepPaidInterest(t *testing.T) {
	open := domain.Date("2026-01-15")
	d := domain.Deposit{
		Bank: "ПРУТ", Currency: money.UAH, Principal: 120_000_00,
		RateBP: 1500, OpenDate: open, MaturityDate: open.AddMonths(12),
		Payout: domain.PayoutMonthly, TaxBP: 2300,
		ClosedDate: "2026-07-20", ClosedAmount: 120_000_00,
	}
	paid := d.PaidBeforeClose()
	if len(paid) != 6 {
		t.Fatalf("до 20 липня мало надійти 6 виплат, маємо %d", len(paid))
	}
	for _, cf := range paid {
		if !cf.Date.Before(d.ClosedDate) || cf.Type != domain.PayCoupon {
			t.Errorf("зайвий рядок %+v", cf)
		}
	}
}

// Податок із відсотків вкладу у звіті — подіями: кожна виплата за курсом
// свого дня й лише та, що вже надійшла.
//
// Доти відсотки вікна зводились одним числом за курсом кінця вікна (для
// поточного року — навіть майбутнього дня), і вже у вересні звіт за рік
// показував відсотки жовтня–грудня. Доларовий вклад при курсі, що ріс із
// 41 до 44, давав кілька відсотків вигаданого гривневого доходу.
func TestTaxReportDepositEventsAtTheirDates(t *testing.T) {
	ctx := context.Background()
	st := testStore(t)
	open := domain.Date("2026-01-10")
	dep := domain.Deposit{
		Bank: "ПРУТ", Currency: money.USD, Principal: 10_000_00,
		RateBP: 600, OpenDate: open, MaturityDate: open.AddMonths(12),
		Payout: domain.PayoutMonthly, TaxBP: domain.TaxBPByLaw,
	}
	if _, err := st.AddTermDeposit(ctx, dep); err != nil {
		t.Fatal(err)
	}
	// Курс росте щомісяця: 41.00, 41.50, … — кожна виплата має свій.
	rateOn := map[domain.Date]int64{}
	for m := 0; m < 12; m++ {
		d := open.AddMonths(m)
		r := int64(410000 + m*5000)
		rateOn[d] = r
		if err := st.SaveRate(ctx, money.USD, r, d); err != nil {
			t.Fatal(err)
		}
	}
	now := time.Date(2026, 6, 20, 12, 0, 0, 0, time.UTC)
	e := New(st, testLogger())
	rep, err := e.TaxReport(ctx, 2026, "2026-01-01", "2026-12-31", now)
	if err != nil {
		t.Fatal(err)
	}
	var want, wantTax int64
	for _, ev := range domain.DepositInterestEvents(dep, "2026-01-01", "2026-12-31") {
		if ev.Date.After(domain.NewDate(now)) {
			continue // ще не надійшло
		}
		r := rateOn[domain.Date(string(ev.Date)[:8]+"10")]
		want += (ev.Gross*r + 5000) / 10000
		wantTax += (ev.Tax*r + 5000) / 10000
	}
	var got, gotTax int64
	for _, l := range rep.ByKind {
		if l.Kind == "deposit" {
			got, gotTax = l.GrossUAH.Minor(), l.TaxUAH.Minor()
		}
	}
	if diff := got - want; diff < -5 || diff > 5 {
		t.Errorf("брутто відсотків %d коп., чекали %d (курс кожного дня, лише до 20 червня)", got, want)
	}
	if diff := gotTax - wantTax; diff < -5 || diff > 5 {
		t.Errorf("податок %d коп., чекали %d", gotTax, wantTax)
	}
}

// Вклад подушки чи цілі не живить прогноз портфеля.
//
// Його тіло збирач уже виводить зі старту проєкції (гроші подушки — не
// купівельна спроможність), а відсотки й повернення тіла доливались у
// рукави як звичайний дохід: 200 тис. подушки під 15% додавали до прогнозу
// двісті тисяч і відсотки, що самі реінвестувались, — гроші нізвідки.
// Тож вклад подушки мусить не зрушити прогноз ні на копійку.
func TestEarmarkedDepositStaysOutOfProjection(t *testing.T) {
	ctx := context.Background()
	st := testStore(t)
	seed(t, st)
	today := domain.NewDate(time.Now())
	if err := st.SetSetting(ctx, "goal_amount", "2000000"); err != nil {
		t.Fatal(err)
	}
	// Звичайний вклад, щоб прогноз мав що показувати: на порожньому
	// портфелі він нульовий за будь-яких потоків, і тест не перевіряв би
	// нічого.
	if _, err := st.AddTermDeposit(ctx, domain.Deposit{
		Bank: "Приват", Currency: money.UAH, Principal: 100_000_00, RateBP: 1400,
		OpenDate: today, MaturityDate: today.AddMonths(12),
		Payout: domain.PayoutEnd, TaxBP: domain.TaxBPByLaw,
	}); err != nil {
		t.Fatal(err)
	}
	e := New(st, testLogger())
	before, err := e.BuildState(ctx, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if len(before.Projection) == 0 || before.Projection[0].WithReinvest.Minor() == 0 {
		t.Fatal("прогнозу немає — тест нічого не перевіряє")
	}
	if _, err := st.AddTermDeposit(ctx, domain.Deposit{
		Bank: "ПРУТ", Currency: money.UAH, Principal: 200_000_00, RateBP: 1500,
		OpenDate: today, MaturityDate: today.AddMonths(8),
		Payout: domain.PayoutEnd, TaxBP: domain.TaxBPByLaw, IsReserve: true,
	}); err != nil {
		t.Fatal(err)
	}
	after, err := e.BuildState(ctx, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	for i := range before.Projection {
		b, a := before.Projection[i], after.Projection[i]
		if b.WithReinvest.Minor() != a.WithReinvest.Minor() {
			t.Errorf("горизонт %d р.: прогноз %.2f → %.2f від вкладу подушки",
				b.Years, b.WithReinvest.Major(), a.WithReinvest.Major())
		}
	}
}

// Погашений вклад подушки лишається подушкою, а пролонгація бере гроші з
// неї, а не як нові гроші.
//
// Доти тіло й відсотки такого вкладу, щойно надійшли, ставали вільними
// грошима: подушка меншала на розмір вкладу, а розкладка пропонувала
// вкласти ці гроші в папери.
func TestMaturedReserveDepositStaysInReserve(t *testing.T) {
	ctx := context.Background()
	st := testStore(t)
	today := domain.NewDate(time.Now())
	open := today.AddMonths(-12).AddDays(-10) // погашено 10 днів тому
	dep := domain.Deposit{
		Bank: "ПРУТ", Currency: money.UAH, Principal: 100_000_00, RateBP: 1200,
		OpenDate: open, MaturityDate: open.AddMonths(12),
		Payout: domain.PayoutEnd, TaxBP: domain.TaxBPByLaw, IsReserve: true,
	}
	if _, err := st.AddTermDeposit(ctx, dep); err != nil {
		t.Fatal(err)
	}
	e := New(st, testLogger())
	doc, err := e.BuildState(ctx, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	var maturity int64
	for _, cf := range domain.DepositSchedule(dep, "1970-01-01") {
		maturity += cf.Amount.Amount()
	}
	if got := doc.ReserveUAH.Minor(); got != maturity {
		t.Errorf("подушка %d, чекали %d (тіло + відсотки погашеного вкладу)", got, maturity)
	}
	onlyOpening(t, e, doc)
	src, err := e.loadSources(ctx, today)
	if err != nil {
		t.Fatal(err)
	}
	var task bool
	for _, x := range buildTasks(doc, nil, src, today) {
		if strings.HasPrefix(x.ID, "earmark-matured:reserve:ПРУТ") {
			task = true
		}
	}
	if !task {
		t.Error("погашений вклад подушки мав дати задачу «перевклади або лиши»")
	}

	// Пролонгація: новий вклад подушки в тому самому банку в день погашення
	// бере гроші з пулу — нових грошей не заходить нічого.
	if _, err := st.AddTermDeposit(ctx, domain.Deposit{
		Bank: "ПРУТ", Currency: money.UAH, Principal: maturity, RateBP: 1300,
		OpenDate: dep.MaturityDate, MaturityDate: dep.MaturityDate.AddMonths(12),
		Payout: domain.PayoutEnd, TaxBP: domain.TaxBPByLaw, IsReserve: true,
	}); err != nil {
		t.Fatal(err)
	}
	doc, err = e.BuildState(ctx, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if got := doc.ReserveUAH.Minor(); got != maturity {
		t.Errorf("подушка після пролонгації %d, чекали %d", got, maturity)
	}
	onlyOpening(t, e, doc)
}

// onlyOpening — гроші вкладу подушки відкладено рівно раз, відкриттям першого
// вкладу (100 000 ₴). Погашення лишається в пулі подушки (ні доходу, ні
// виходу), пролонгація береться з того самого пулу (нового руху немає), а
// «дохід чекає» нуль: розкладці нема чого пропонувати.
func onlyOpening(t *testing.T, e *Engine, doc *state.Doc) {
	t.Helper()
	ev, err := e.CashEvents(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	sum := SummarizeCash(ev, "1970-01-01", domain.NewDate(time.Now()))
	if sum.Income != 0 || sum.Principal != 0 || sum.Purchase != 0 || sum.Outside != 100_000_00 {
		t.Errorf("рух грошей: дохід %d, тіло %d, покупки %d, у резерв %d — чекали лише відкриття 10000000 (%+v)",
			sum.Income, sum.Principal, sum.Purchase, sum.Outside, sum.Rows)
	}
	if got := doc.UninvestedUAH.Minor(); got != 0 {
		t.Errorf("дохід чекає %d — гроші погашеного вкладу подушки стали вільними", got)
	}
}

// reserveDeposit — вклад без ставки: гроші в ньому рівно ті, що поклали.
func reserveDeposit(bank string, minor int64, on, until domain.Date) domain.Deposit {
	return domain.Deposit{Bank: bank, Currency: money.UAH, Principal: minor, OpenDate: on, MaturityDate: until,
		Payout: domain.PayoutEnd, TaxBP: domain.TaxBPByLaw, IsReserve: true}
}

// Гроші погашеного вкладу, забрані звичайним зняттям, — забрані: наступний вклад
// у тій самій установі робиться вже за нові, а задача «лежать готівкою» мовчить.
func TestWithdrawnPoolIsGone(t *testing.T) {
	ctx := context.Background()
	st, e, today := reserveBondStore(t)
	goal, err := st.AddGoal(ctx, store.Goal{Name: "Авто", TargetAmount: 900_000_00, Currency: money.UAH})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.AddReserveOp(ctx, store.ReserveOp{Date: today.AddDays(-90), Amount: 1_000_00, Currency: money.UAH, Place: "сейф"}); err != nil {
		t.Fatal(err)
	}
	for _, g := range []int64{0, goal} {
		dep := reserveDeposit("nord", 10_000_00, today.AddDays(-100), today.AddDays(-20))
		dep.IsReserve, dep.GoalID = g == 0, g
		if _, err := st.AddTermDeposit(ctx, dep); err != nil {
			t.Fatal(err)
		}
	}
	matured := func() int {
		src, err := e.loadSources(ctx, today)
		if err != nil {
			t.Fatal(err)
		}
		n := 0
		for _, x := range buildTasks(mustState(t, e), nil, src, today) {
			if strings.HasPrefix(x.ID, "earmark-matured") {
				n++
			}
		}
		return n
	}
	if n := matured(); n != 2 {
		t.Fatalf("задач про погашене %d, чекали дві", n)
	}
	if _, err := st.AddReserveOp(ctx, store.ReserveOp{Date: today.AddDays(-10), Amount: -10_000_00, Currency: money.UAH, Bank: "nord"}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.AddGoalOp(ctx, store.GoalOp{GoalID: goal, Date: today.AddDays(-10), Amount: -10_000_00, Currency: money.UAH, Bank: "nord"}); err != nil {
		t.Fatal(err)
	}
	if n := matured(); n != 0 {
		t.Errorf("гроші забрано, а задач про них %d", n)
	}
	for _, g := range []int64{0, goal} {
		dep := reserveDeposit("nord", 7_000_00, today.AddDays(-5), today.AddDays(200))
		dep.IsReserve, dep.GoalID = g == 0, g
		if _, err := st.AddTermDeposit(ctx, dep); err != nil {
			t.Fatal(err)
		}
	}
	doc := mustState(t, e)
	if doc.ReserveUAH.Minor() != 8_000_00 || doc.GoalsUAH.Minor() != 7_000_00 {
		t.Errorf("резерв %d, у цілі %d, чекали 800000 і 700000: новий вклад оплачено грошима, яких уже немає",
			doc.ReserveUAH.Minor(), doc.GoalsUAH.Minor())
	}
}

// Пул дає новому вкладові рівно те, що від погашеного лишилось у цьому місці, у цій
// валюті й у цього призначення на день нового вкладу. Рухи поруч його не чіпають, а
// забраного вони не повертають: інакше свої ж гроші ставали б новими чи зникали.
func TestPoolIgnoresNeighbours(t *testing.T) {
	ctx := context.Background()
	type move struct {
		days   int
		goal   int // 0 — резерв, 1 — «Авто», 2 — «Ремонт»
		amount int64
		cur    string
		place  string
	}
	const uah, usd = money.UAH, money.USD
	// Скрізь nord, і в кожного призначення: 20 днів тому надійшли 10 000 ₴ і 100 $
	// (4 000 ₴), 3 дні тому — ще 5 000 ₴. Новий вклад на 10 000 ₴ — 5 днів тому, тож
	// разом 19 000 ₴, коли він увесь із пулу.
	for _, c := range []struct {
		name  string
		goal  int // призначення нового вкладу
		moves []move
		want  int64 // разом у призначенні
	}{
		{"зняте вже після вкладу", 0, []move{{-2, 0, -3_000_00, uah, ""}}, 16_000_00},
		{"долари резерву", 0, []move{{-10, 0, -100_00, usd, ""}}, 15_000_00},
		{"долари цілі", 1, []move{{-10, 1, -100_00, usd, ""}}, 15_000_00},
		// Забрано весь пул, і новий вклад — за нові: 1 000 у скрині пулу не повертає.
		{"скриня того самого банку", 0, []move{{-90, 0, 1_000_00, uah, "скриня"}, {-10, 0, -10_000_00, uah, ""}}, 20_000_00},
		// «Авто» забрало своє, а поклав туди ж «Ремонт».
		{"інша ціль", 1, []move{{-90, 2, 10_000_00, uah, ""}, {-10, 1, -10_000_00, uah, ""}}, 19_000_00},
		{"зняття з резерву, а вклад — цілі", 1, []move{{-10, 0, -10_000_00, uah, ""}}, 19_000_00},
	} {
		t.Run(c.name, func(t *testing.T) {
			st, e, today := reserveBondStore(t)
			if err := st.SaveRate(ctx, usd, 400000, today); err != nil {
				t.Fatal(err)
			}
			goals := []int64{0}
			for _, name := range []string{"Авто", "Ремонт"} {
				id, err := st.AddGoal(ctx, store.Goal{Name: name, TargetAmount: 900_000_00, Currency: uah})
				if err != nil {
					t.Fatal(err)
				}
				goals = append(goals, id)
			}
			add := func(goal int, cur string, minor int64, on, until int) {
				t.Helper()
				dep := reserveDeposit("nord", minor, today.AddDays(on), today.AddDays(until))
				dep.Currency, dep.IsReserve, dep.GoalID = cur, goal == 0, goals[goal]
				if _, err := st.AddTermDeposit(ctx, dep); err != nil {
					t.Fatal(err)
				}
			}
			for _, goal := range []int{0, 1} {
				add(goal, uah, 10_000_00, -100, -20)
				add(goal, usd, 100_00, -100, -20) // є що знімати доларами
				add(goal, uah, 5_000_00, -100, -3)
			}
			for _, m := range c.moves {
				on, err := today.AddDays(m.days), error(nil)
				if m.goal == 0 {
					_, err = st.AddReserveOp(ctx, store.ReserveOp{Date: on, Amount: m.amount, Currency: m.cur, Bank: "nord", Place: m.place})
				} else {
					_, err = st.AddGoalOp(ctx, store.GoalOp{GoalID: goals[m.goal], Date: on, Amount: m.amount, Currency: m.cur, Bank: "nord", Place: m.place})
				}
				if err != nil {
					t.Fatal(err)
				}
			}
			add(c.goal, uah, 10_000_00, -5, 200)
			doc := mustState(t, e)
			got := doc.ReserveUAH.Minor()
			if c.goal != 0 {
				got = doc.Goals[0].CollectedUAH.Minor()
			}
			if got != c.want {
				t.Errorf("разом %d, чекали %d", got, c.want)
			}
		})
	}
}

// Скільки погашеного лежить в установі, каже документ — і рівно стільки новий
// вклад бере раніше за нові гроші. Звичайна готівка журналу сюди не входить: її
// запис сам не бере. Поруч — день останнього надходження: датований раніше запис
// усієї суми не візьме.
func TestRepaidIsWhatTheNextDepositTakes(t *testing.T) {
	ctx := context.Background()
	st, e, today := reserveBondStore(t)
	goal, err := st.AddGoal(ctx, store.Goal{Name: "Авто", TargetAmount: 900_000_00, Currency: money.UAH})
	if err != nil {
		t.Fatal(err)
	}
	deposit := func(g, minor int64, on, until domain.Date) {
		t.Helper()
		dep := reserveDeposit("nord", minor, on, until)
		dep.IsReserve, dep.GoalID = g == 0, g
		if _, err := st.AddTermDeposit(ctx, dep); err != nil {
			t.Fatal(err)
		}
	}
	cash := func(minor int64) {
		t.Helper()
		if _, err := st.AddReserveOp(ctx, store.ReserveOp{Date: today.AddDays(-10), Amount: minor, Currency: money.UAH, Bank: "nord"}); err != nil {
			t.Fatal(err)
		}
	}
	check := func(when string, reserve, goals, total int64) {
		t.Helper()
		doc := mustState(t, e)
		at := func(minor int64, since domain.Date) []state.RepaidCash {
			if minor == 0 {
				return nil
			}
			return []state.RepaidCash{{Bank: "nord", Currency: money.UAH, Amount: state.Minor(minor, money.UAH), Since: string(since)}}
		}
		if !slices.Equal(doc.Reserve.Repaid, at(reserve, today.AddDays(-20))) || !slices.Equal(doc.Goals[0].Repaid, at(goals, today.AddDays(-15))) {
			t.Errorf("%s: погашене резерву %+v, цілі %+v — чекали %d і %d", when, doc.Reserve.Repaid, doc.Goals[0].Repaid, reserve, goals)
		}
		if got := doc.ReserveUAH.Minor(); got != total {
			t.Errorf("%s: резерв %d, чекали %d", when, got, total)
		}
	}
	cash(1_000_00)
	check("самий журнал", 0, 0, 1_000_00)
	deposit(0, 6_000_00, today.AddDays(-100), today.AddDays(-20))
	deposit(0, 4_000_00, today.AddDays(-100), today.AddDays(-30))
	deposit(goal, 6_000_00, today.AddDays(-100), today.AddDays(-15))
	check("погашені", 10_000_00, 6_000_00, 11_000_00)
	cash(-4_000_00) // з журналу 1 000, решта 3 000 — з погашеного
	check("частину забрано", 7_000_00, 6_000_00, 7_000_00)
	deposit(0, 5_000_00, today, today.AddDays(200))
	check("перевкладено", 2_000_00, 6_000_00, 7_000_00)
	deposit(0, 3_000_00, today, today.AddDays(200)) // 2 000 погашених і 1 000 нових
	check("решта нові", 0, 6_000_00, 8_000_00)
	deposit(goal, 6_000_00, today, today.AddDays(200))
	check("ціль теж", 0, 0, 8_000_00)
}

// Погашене забрали й згодом повернули: між цими днями його в установі не було, і
// датований тоді запис рахується новими грошима. Тож і лежить воно тут від дня
// повернення, а задача про погашене й далі рахує від погашення.
func TestRepaidSinceTheDayItCameBack(t *testing.T) {
	ctx := context.Background()
	st, e, today := reserveBondStore(t)
	if _, err := st.AddTermDeposit(ctx, reserveDeposit("nord", 10_000_00, today.AddDays(-100), today.AddDays(-60))); err != nil {
		t.Fatal(err)
	}
	cash := func(ago int, minor int64) {
		t.Helper()
		if _, err := st.AddReserveOp(ctx, store.ReserveOp{Date: today.AddDays(-ago), Amount: minor, Currency: money.UAH, Bank: "nord"}); err != nil {
			t.Fatal(err)
		}
	}
	check := func(when string, minor int64, since int) {
		t.Helper()
		want := []state.RepaidCash{{Bank: "nord", Currency: money.UAH, Amount: state.Minor(minor, money.UAH), Since: string(today.AddDays(-since))}}
		if got := mustState(t, e).Reserve.Repaid; !slices.Equal(got, want) {
			t.Errorf("%s: %+v, чекали %+v", when, got, want)
		}
	}
	check("погашено", 10_000_00, 60)
	cash(50, -8_000_00)
	check("забрано 8 000", 2_000_00, 60)
	cash(20, 5_000_00)
	check("5 000 повернуто", 7_000_00, 20)
	cash(15, 9_000_00) // 3 000 повернули решту погашеного, 6 000 — своя готівка
	check("повернуто все", 10_000_00, 15)
	cash(5, 1_000_00)
	check("докладено своє", 10_000_00, 15)

	before := mustState(t, e).ReserveUAH.Minor()
	if _, err := st.AddTermDeposit(ctx, reserveDeposit("nord", 10_000_00, today.AddDays(-15), today.AddDays(200))); err != nil {
		t.Fatal(err)
	}
	if got := mustState(t, e).ReserveUAH.Minor(); got != before {
		t.Errorf("вклад того самого дня мав узяти погашене: резерв %d, був %d", got, before)
	}
}

// Вклад резерву чи цілі — відкладені гроші, а не куплений папір, і плитка
// «Цей місяць» каже про це те саме, що «Рух грошей».
//
// Доти такий вклад ішов «в інструменти», і перекласти 20 000 готівки резерву
// у вклад резерву означало зняти їх із відкладеного: місяць показував
// мінус у резерві, якого не було.
func TestEarmarkedDepositCountsAsSetAside(t *testing.T) {
	ctx := context.Background()
	st := testStore(t)
	e := New(st, testLogger())
	today := domain.NewDate(time.Now())
	op := func(on domain.Date, v int64) {
		t.Helper()
		if _, err := st.AddReserveOp(ctx, store.ReserveOp{Date: on, Amount: v, Currency: money.UAH, Place: "сейф"}); err != nil {
			t.Fatal(err)
		}
	}
	deposit := func(bank string, reserve bool, goal int64) {
		t.Helper()
		if _, err := st.AddTermDeposit(ctx, domain.Deposit{Bank: bank, Currency: money.UAH, Principal: 20_000_00,
			RateBP: 1200, OpenDate: today, MaturityDate: today.AddMonths(12), Payout: domain.PayoutEnd,
			TaxBP: domain.TaxBPByLaw, IsReserve: reserve, GoalID: goal}); err != nil {
			t.Fatal(err)
		}
	}
	check := func(when string, outside, reserve, goals int64) *state.Doc {
		t.Helper()
		doc := mustState(t, e)
		ev, err := e.CashEvents(ctx)
		if err != nil {
			t.Fatal(err)
		}
		month := today.AddDays(1 - today.Day())
		got := [4]int64{doc.MonthOutsideUAH.Minor(), SummarizeCash(ev, month, today).Outside,
			doc.Reserve.MovedMonthUAH.Minor(), doc.MonthContributedUAH.Minor()}
		if want := [4]int64{outside, outside, reserve, 0}; got != want {
			t.Errorf("%s: відкладено %d, у русі грошей %d, з них у резерв %d, в інструменти %d — чекали %v",
				when, got[0], got[1], got[2], got[3], want)
		}
		var moved int64
		for _, g := range doc.Goals {
			moved += g.MovedUAH.Minor()
		}
		if moved != goals {
			t.Errorf("%s: у цілі %d, чекали %d", when, moved, goals)
		}
		return doc
	}

	op(today.AddDays(-40), 50_000_00) // резерв, зібраний минулого місяця
	op(today, -20_000_00)
	deposit("Перекладений", true, 0)
	check("готівка резерву у вклад резерву", 0, 0, 0)

	deposit("Новий", true, 0)
	check("нові гроші у вклад резерву", 20_000_00, 20_000_00, 0)

	goal, err := st.AddGoal(ctx, store.Goal{Name: "Авто", TargetAmount: 1_000_000_00, Currency: money.UAH})
	if err != nil {
		t.Fatal(err)
	}
	deposit("Авто", false, goal)
	doc := check("нові гроші у вклад цілі", 40_000_00, 20_000_00, 20_000_00)
	// Один рух сьогодні покриває один місяць — темп цілі рівно його сума.
	if g := doc.Goals[0]; g.ActualUAH.Minor() != 20_000_00 || g.ETADate == "" {
		t.Errorf("темп цілі %v, дата %q — вкладу на неї не видно", g.ActualUAH, g.ETADate)
	}
}

// Обіцяні дивіденди фонду в календарі й маршруті — після податку, який
// фонд утримує з кожної виплати.
//
// Виміряна дохідність (DividendYieldNet) і так нетто, а обіцяна бралась
// брутто: REIT на 100 тис. з обіцянкою 10% показував у календарі близько
// 833 ₴ на місяць там, де при 14% податку приходить близько 717. «Що
// купити» податок віднімав — і сусідні екрани розходились.
func TestPromisedFundDividendsAreNetOfTax(t *testing.T) {
	ctx := context.Background()
	st := testStore(t)
	today := domain.NewDate(time.Now())
	if _, err := st.AddFundOp(ctx, domain.FundOp{
		Date: today.AddDays(-40), Fund: "Inzhur REIT", Kind: domain.FundBuy,
		Qty: 100, Amount: 100_000_00, Currency: money.UAH, Broker: "inzhur",
	}); err != nil {
		t.Fatal(err)
	}
	calendarFund := func(taxBP int64) int64 {
		t.Helper()
		funds, err := st.ListFunds(ctx)
		if err != nil || len(funds) != 1 {
			t.Fatalf("довідник фондів: %v %+v", err, funds)
		}
		f := funds[0]
		f.ExpectedYieldBP, f.ExpectedYieldCur, f.PayoutDay, f.IncomeTaxBP = 1000, money.UAH, 10, taxBP
		if err := st.RenameFund(ctx, f.ID, f); err != nil {
			t.Fatal(err)
		}
		doc, err := New(st, testLogger()).BuildState(ctx, time.Now())
		if err != nil {
			t.Fatal(err)
		}
		for _, p := range doc.Calendar {
			if domain.IsFundISIN(p.ISIN) {
				return p.Amount.Minor()
			}
		}
		t.Fatal("фонду немає в календарі")
		return 0
	}
	gross, net := calendarFund(0), calendarFund(1400)
	if ratio := float64(net) / float64(gross); ratio < 0.855 || ratio > 0.865 {
		t.Errorf("виплата з податком 14%% — %d, без податку — %d: частка %.3f, чекали 0.86", net, gross, ratio)
	}
}
