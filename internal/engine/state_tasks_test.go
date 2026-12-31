package engine

import (
	"context"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"slices"
	"strings"
	"testing"
	"time"

	money "github.com/Rhymond/go-money"

	"github.com/ODDsama/oddinvest/internal/domain"
	"github.com/ODDsama/oddinvest/internal/state"
	"github.com/ODDsama/oddinvest/internal/store"
)

// Порядок черги — за ЧАСОМ, далі за типом задачі. Найважливіше, що тут
// перевіряється: sev упорядковується ЗМІСТОМ (now → soon → watch), а не
// алфавітом, за яким вийшло б now → soon → watch тільки випадково, і
// перший же перейменований ступінь усе б перевернув.
func TestSortTasksByTimeThenRank(t *testing.T) {
	in := []state.Task{
		{ID: "c", Sev: sevWatch, Rank: 10},
		{ID: "b", Sev: sevSoon, Rank: 20},
		{ID: "a2", Sev: sevNow, Rank: 20},
		{ID: "a1", Sev: sevNow, Rank: 10},
	}
	sortTasks(in)
	got := ""
	for _, t := range in {
		got += t.ID + " "
	}
	if got != "a1 a2 b c " {
		t.Errorf("порядок = %q, треба \"a1 a2 b c \"", got)
	}
}

// Порожній портфель витісняє все інше: доки нічого не куплено, решта черги
// або порожня за побудовою, або радить те, чого ще не існує.
func TestBuildTasksEmptyPortfolio(t *testing.T) {
	got := buildTasks(&state.Doc{}, nil, &sources{}, "2026-08-19")
	if len(got) != 1 || got[0].ID != "start" {
		t.Fatalf("порожній портфель дав %d задач: %+v", len(got), got)
	}
	if got[0].Action == "" {
		t.Error("першій задачі потрібна дія — інакше почати нема з чого")
	}
	// Записано лише внесок у пенсійний фонд, або єдиний вклад погасився, а гроші з
	// нього ще чекають: людина вже почала, і решта задач мусить бути видна.
	src := &sources{planExpenses: []domain.PlanExpense{{ID: 1, Name: "Котел", Amount: 5_000_00, Currency: money.UAH, DueDate: "2026-08-13"}}}
	for name, doc := range map[string]*state.Doc{
		"лише НПФ":       {NPFUAH: state.Major(15_000, money.UAH)},
		"вклад погашено": {UninvestedUAH: state.Major(10_000, money.UAH)},
	} {
		if got := buildTasks(doc, nil, src, "2026-08-19"); len(got) != 1 || !strings.Contains(got[0].Title, "Котел") {
			t.Errorf("%s: чекали задачу про «Котел», маємо %+v", name, got)
		}
	}
}

// Єдина позиція перевищує і свій ліміт, і ліміт установи, хоч би що людина
// робила. Щойно позицій дві, це вже спостереження.
func TestSinglePositionIsNotOverLimit(t *testing.T) {
	row := func(dim, key string, share float64) state.ConcentrationRow {
		return state.ConcentrationRow{Dimension: dim, Key: key, SharePct: share, LimitPct: 30, OverUAH: state.Major(1_000, money.UAH)}
	}
	for _, c := range []struct {
		share float64
		want  int
	}{{100, 0}, {60, 1}} {
		got := buildTasks(&state.Doc{NPFUAH: state.Major(15_000, money.UAH), Concentration: []state.ConcentrationRow{
			row("broker", "Банк А", 100), row("isin", "npf:НПФ А", c.share),
		}}, nil, &sources{}, "2026-08-19")
		if len(got) != c.want {
			t.Errorf("найбільша позиція %v %%: чекали задач %d, маємо %+v", c.share, c.want, got)
		}
	}
}

// Резерв стоїть ПЕРЕД покупкою, і це не смак: гроші, які підуть у резерв,
// не мають брати участі в покупці — на це вже спирається сам помічник.
func TestBuildTasksReserveBeforeBuy(t *testing.T) {
	doc := &state.Doc{
		NominalUAHEq:  state.Major(50_000, money.UAH),
		UninvestedUAH: state.Major(5_000, money.UAH),
		Reserve:       &state.Reserve{FillNowUAH: state.Major(3_000, money.UAH), GapUAH: state.Major(20_000, money.UAH), TargetUAH: state.Major(60_000, money.UAH), TargetMonths: 6},
	}
	sug := []suggestion{{
		Kind: "bond", ISIN: "UA4000228811", Label: "UA4000228811", Currency: "UAH",
		RealPct: 12.5, CostPerBond: MoneyJSON{Amount: "1000.00", Currency: "UAH"},
	}}
	got := buildTasks(doc, sug, &sources{}, "2026-08-19")
	if len(got) < 2 {
		t.Fatalf("очікували щонайменше дві задачі, отримали %d", len(got))
	}
	if got[0].ID != "reserve-fill" || got[1].ID != "buy-best" {
		t.Errorf("порядок = %s, %s; треба reserve-fill, buy-best", got[0].ID, got[1].ID)
	}
	if got[1].Kind != "bond" {
		t.Errorf("задача покупки мусить нести вид — сторінка інструмента фільтрує саме по ньому")
	}
}

// Кнопка — під ту саму форму грошей, яку радить текст. «Клади готівкою» — рух
// резерву; «це вже сходинка драбини» — вклад резерву. Доти обидві вели до руху, і
// хто слухався кнопки, клав сходинку готівкою.
func TestReserveFillActionFollowsAdvice(t *testing.T) {
	for _, c := range []struct {
		name, action, ref, says string
		reserve                 state.Reserve
	}{
		{"голова не добрана", actFillReserve, "", "Клади ГОТІВКОЮ",
			state.Reserve{LiquidUAH: state.Major(1_000, money.UAH), LiquidTargetUAH: state.Major(5_000, money.UAH)}},
		{"голова добрана", actOpenDeposit, "reserve", "сходинка драбини",
			state.Reserve{LiquidUAH: state.Major(5_000, money.UAH), LiquidTargetUAH: state.Major(5_000, money.UAH), NextRungMonths: 5}},
		{"драбину не задано", actFillReserve, "", "Стеля", state.Reserve{}},
	} {
		r := c.reserve
		r.FillNowUAH, r.GapUAH = state.Major(3_000, money.UAH), state.Major(20_000, money.UAH)
		got := buildTasks(&state.Doc{NominalUAHEq: state.Major(50_000, money.UAH), Reserve: &r}, nil, &sources{}, "2026-08-19")
		if len(got) != 1 || got[0].Action != c.action || got[0].Ref != c.ref || !strings.Contains(got[0].Why, c.says) {
			t.Errorf("%s: чекали %q із ref %q і «%s», маємо %+v", c.name, c.action, c.ref, c.says, got)
		}
	}
}

// «Дохід чекає» лише тоді, коли невкладених виплат досить на ЦІЛИЙ квиток
// найкращої поради. Менше — задачі немає взагалі: без рахунку застосунок
// не знає, скільки в людини лежить, і «бракує N» було б вигадкою.
func TestBuildTasksWaitingNeedsWholeTicket(t *testing.T) {
	sug := []suggestion{{
		Kind: "bond", ISIN: "UA4000228811", Label: "UA4000228811", Currency: "UAH", RealPct: 12.5,
		CostPerBond: MoneyJSON{Amount: "1000.00", Currency: "UAH"},
	}}
	waiting := func(uninvested float64) *state.Task {
		doc := &state.Doc{
			NominalUAHEq:  state.Major(50_000, money.UAH),
			UninvestedUAH: state.Major(uninvested, money.UAH),
		}
		got := buildTasks(doc, sug, &sources{}, "2026-08-19")
		for i := range got {
			if got[i].ID == "buy-best" {
				return &got[i]
			}
		}
		return nil
	}
	if w := waiting(400); w != nil {
		t.Fatalf("400 ₴ доходу на квиток за 1000 ₴ дали задачу «купи»: %+v", w)
	}
	w := waiting(1500)
	if w == nil {
		t.Fatal("1500 ₴ доходу покривають квиток за 1000 ₴ — задачі «Дохід чекає» немає")
	}
	if w.AmountUAH.Major() != 1500 {
		t.Errorf("сума задачі %v, треба 1500 — увесь дохід, що чекає", w.AmountUAH.Major())
	}
	if w.Ref != "bond:UA4000228811" {
		t.Errorf("ref = %q, треба bond:UA4000228811 — кнопка «Купив» відкриває форму саме цього паперу", w.Ref)
	}
}

// Гроші у прозі — українською: нерозривні групи по три й кома в копійках.
// Тест саме на це, бо рядок їде і в браузер, і в Home Assistant, і
// розійтися вони не мають.
func TestUAHFormat(t *testing.T) {
	// Escape-послідовністю, а не самим символом: нерозривний пробіл від
	// звичайного в редакторі не відрізнити, і тест, який «просто виглядає
	// правильно», перестав би ловити саме те, заради чого існує — щоб число
	// не рвалось на межі рядка ні у вебі, ні в Home Assistant.
	const nb = "\u00a0"
	cases := map[float64]string{
		0:          "0,00" + nb + "₴",
		1234.5:     "1" + nb + "234,50" + nb + "₴",
		1000000:    "1" + nb + "000" + nb + "000,00" + nb + "₴",
		-42.75:     "−42,75" + nb + "₴",
		999.999:    "1" + nb + "000,00" + nb + "₴", // округлення копійок не має давати «999,100»
		100528.094: "100" + nb + "528,09" + nb + "₴",
	}
	for in, want := range cases {
		if got := uahText(in); got != want {
			t.Errorf("uahText(%v) = %q, треба %q", in, got, want)
		}
	}
	if got, want := curText(1234.5, "USD"), "1"+nb+"234,50"+nb+"$"; got != want {
		t.Errorf("curText(USD) = %q, треба %q", got, want)
	}
}

// Задача про гроші, що надходять СЬОГОДНІ, — і межа між нею та боргом
// відміток.
//
// unconfirmedTask свідомо пропускає сьогоднішній день, тож без цієї задачі
// день самої виплати лишався б єдиним, про який черга мовчить. Дзеркальна
// половина тесту не менш важлива: позначена виплата задачі не дає, бо гроші
// вже на рахунку й помічник їх бачить.
func TestArrivedTodayTask(t *testing.T) {
	today := domain.Date("2026-08-28")
	src := &sources{
		lots: []domain.Lot{{ISIN: "UA0001", Qty: 10,
			PricePerBond: money.New(995_00, money.UAH),
			BuyDate:      domain.Date("2026-01-01"), Channel: "nord"}},
		pays: []domain.Payment{
			{ISIN: "UA0001", PayDate: today, Type: domain.PayCoupon,
				PerBond: money.New(82_75, money.UAH)},
			// Завтрашня в задачу не входить: грошей ще немає.
			{ISIN: "UA0001", PayDate: domain.Date("2026-08-29"), Type: domain.PayCoupon,
				PerBond: money.New(82_75, money.UAH)},
		},
	}

	got, ok := arrivedTodayTask(src, today)
	if !ok {
		t.Fatal("виплата, датована сьогодні, мала дати задачу")
	}
	if got.Action != actConfirmRoute {
		t.Errorf("дія %q, чекали %q", got.Action, actConfirmRoute)
	}
	if got.Rank != 45 || got.Sev != sevNow {
		t.Errorf("ранг %d / %q — чекали 45 / %q: після боргу відміток, але сьогодні",
			got.Rank, got.Sev, sevNow)
	}
	// 10 × 82,75 = 827,50 ₴ — і рівно ця сума, без завтрашньої.
	if !strings.Contains(got.Title, "827") {
		t.Errorf("заголовок %q не називає сьогоднішньої суми", got.Title)
	}

	// Позначена — задачі немає.
	src.statuses = map[string]string{"UA0001|" + string(today): domain.StatusReceived}
	if _, ok := arrivedTodayTask(src, today); ok {
		t.Error("позначена виплата не мала лишати задачі — гроші вже на рахунку")
	}
}

// Гроші паперу резерву й вкладу цілі розкладати не можна: маршрут обіцяний лише
// портфельній частині, а без неї задача веде туди, де є сама відмітка.
func TestArrivedTodayTaskSplitsKeptMoney(t *testing.T) {
	today := domain.Date("2026-08-28")
	lot := func(qty int64) []domain.Lot {
		return []domain.Lot{{ISIN: "UA0001", Qty: qty, PricePerBond: money.New(1000_00, money.UAH),
			BuyDate: "2026-01-01", Channel: "nord"}}
	}
	pays := []domain.Payment{{ISIN: "UA0001", PayDate: today, Type: domain.PayCoupon,
		PerBond: money.New(111_00, money.UAH)}}
	goalDeposit := []domain.Deposit{{ID: 1, GoalID: 7, Bank: "ПРУТ", Currency: money.UAH, Principal: 9_000_00,
		OpenDate: "2026-01-01", MaturityDate: today, Payout: domain.PayoutEnd}}

	for _, c := range []struct {
		name          string
		src           sources
		title, why, a string
	}{
		// 5 паперів по 111, портфельних два.
		{"змішаний папір", sources{lots: lot(2), reserveLots: lot(3), pays: pays}, "555", "222", actConfirmRoute},
		{"лише резерв", sources{reserveLots: lot(3), pays: pays}, "333", "резерву чи цілі", actConfirmPay},
		{"вклад цілі", sources{termDeposits: goalDeposit}, "9\u00a0000", "резерву чи цілі", actConfirmPay},
	} {
		got, ok := arrivedTodayTask(&c.src, today)
		if !ok || !strings.Contains(got.Title, c.title) || !strings.Contains(got.Why, c.why) || got.Action != c.a {
			t.Errorf("%s: %q / %q / %s, чекали %s, %s, %s", c.name, got.Title, got.Why, got.Action, c.title, c.why, c.a)
		}
	}
}

// Погашення приходить разом з останнім купоном, і відмітка в них одна: у
// календарі, куди веде задача, це один рядок.
func TestUnconfirmedCountsRedemptionWithCouponOnce(t *testing.T) {
	due := domain.Date("2026-08-20")
	src := &sources{
		lots: []domain.Lot{{ISIN: "UA0001", Qty: 10, PricePerBond: money.New(1000_00, money.UAH),
			BuyDate: "2026-01-01", Channel: "nord"}},
		pays: []domain.Payment{
			{ISIN: "UA0001", PayDate: due, Type: domain.PayCoupon, PerBond: money.New(80_00, money.UAH)},
			{ISIN: "UA0001", PayDate: due, Type: domain.PayRedemption, PerBond: money.New(1000_00, money.UAH)},
		},
	}
	got, ok := unconfirmedTask(src, "2026-08-28")
	if !ok || got.Title != "1 виплата без відмітки" {
		t.Errorf("задача %q, чекали «1 виплата без відмітки»", got.Title)
	}
	// Задача не лякає: числа ці гроші вже мають, відмітка — лише звірка.
	if !strings.Contains(got.Why, "На числа відмітка не впливає") {
		t.Errorf("задача не каже, що відмітка — лише звірка: %q", got.Why)
	}
}

// Розірвання вкладу не ховає виплат, яких іще не звірено: календар показує їх без
// відмітки, і задача мусить назвати стільки ж. Старші за вікно календаря — ні.
func TestUnconfirmedCountsInterestPaidBeforeClose(t *testing.T) {
	src := &sources{termDeposits: []domain.Deposit{{ID: 7, Bank: "nord", Currency: money.UAH, Principal: 100_000_00, RateBP: 1200,
		OpenDate: "2026-02-10", MaturityDate: "2027-02-10", Payout: domain.PayoutMonthly}}}
	before, _ := unconfirmedTask(src, "2026-08-28")
	src.termDeposits[0].ClosedDate, src.termDeposits[0].ClosedAmount = "2026-08-20", 100_000_00
	if got, ok := unconfirmedTask(src, "2026-08-28"); !ok || got.Title != "3 виплати без відмітки" || got.Title != before.Title {
		t.Errorf("після розірвання %q, до нього %q — чекали «3 виплати без відмітки»", got.Title, before.Title)
	}
	src.statuses = map[string]string{"deposit:7|2026-08-10": domain.StatusReceived}
	if got, _ := unconfirmedTask(src, "2026-08-28"); got.Title != "2 виплати без відмітки" {
		t.Errorf("з відміткою %q, чекали «2 виплати без відмітки»", got.Title)
	}
}

// Прострочена планова витрата — це ДІЯ, і місце їй у черзі рішень. Окремим
// числом на екрані місяця вона не кричить навмисно: план і так просів.
func TestOverduePlannedExpenseRaisesTask(t *testing.T) {
	today := domain.Date("2026-09-06")
	src := &sources{planExpenses: []domain.PlanExpense{
		{Name: "Страховка", Amount: 12_000_00, Currency: money.UAH,
			DueDate: "2026-08-14", PaidFrom: domain.PaidFromPlan},
		{Name: "Гуми", Amount: 8_000_00, Currency: money.UAH,
			DueDate: "2026-09-01", PaidFrom: domain.PaidFromCard},
		// Сплачена не кричить, хай яка стара.
		{Name: "Котел", Amount: 30_000_00, Currency: money.UAH,
			DueDate: "2026-05-01", PaidDate: "2026-05-02", PaidFrom: domain.PaidFromCard},
		// Майбутня теж: її час іще не настав.
		{Name: "ТО", Amount: 5_000_00, Currency: money.UAH,
			DueDate: "2026-12-01", PaidFrom: domain.PaidFromCard},
	}}

	got, ok := overduePlannedTask(moneyTextOf(nil), src, today)
	if !ok {
		t.Fatal("двох прострочених витрат мало вистачити на задачу")
	}
	// ОДНА задача на всі: три рядки — це один похід у список, а не три
	// різні рішення.
	for _, want := range []string{"Страховка", "Гуми"} {
		if !strings.Contains(got.Title, want) {
			t.Errorf("у заголовку немає «%s»: %q", want, got.Title)
		}
	}
	for _, no := range []string{"Котел", "ТО"} {
		if strings.Contains(got.Title, no) {
			t.Errorf("у заголовку є «%s», хоч вона не прострочена: %q", no, got.Title)
		}
	}
	if got.AmountUAH.Major() != 20000 {
		t.Errorf("сума %v, чекали 20000 — обидва контури разом: це похід у список, "+
			"а не арифметика кошиків", got.AmountUAH.Major())
	}
	// Дата — НАЙРАННІША з прострочених: саме вона каже, наскільки відстав.
	if got.When != dayMonth("2026-08-14") {
		t.Errorf("дата %q, чекали найранішу з прострочених", got.When)
	}
	if got.Sev != sevNow {
		t.Errorf("терміновість %q, чекали now — гроші мали піти вже", got.Sev)
	}

	// САМОГАСНА: позначка «сплачено» прибирає задачу без жодного іншого
	// стану.
	for i := range src.planExpenses {
		src.planExpenses[i].PaidDate = "2026-09-05"
	}
	if _, ok := overduePlannedTask(moneyTextOf(nil), src, today); ok {
		t.Error("після позначок «сплачено» задача лишилась")
	}
}

// Задача про картку каже лише те, що справді станеться: прострочення не
// переїжджає на новий строк, а «відсотків не буде» не обіцяють сумі, на яку
// вони вже йдуть.
func TestCardDueTaskTellsTheTruth(t *testing.T) {
	mark := func(balance, due, nonGrace int64) domain.DebtMark {
		return domain.DebtMark{DebtID: 1, Date: "2026-12-10",
			Balance: balance, StatementDue: due, NonGrace: nonGrace}
	}
	for _, c := range []struct {
		name  string
		mark  domain.DebtMark
		ops   []domain.DebtOp
		today domain.Date
		sev   string // порожньо — задачі «внести» не має бути
		want  []string
		no    []string
	}{
		{"у день дати", mark(-18_400_00, 18_400_00, 0), nil, "2026-12-30", sevNow,
			[]string{"Внести на «ПРУТ»", "до 30 грудня", "відсотків не буде взагалі"},
			[]string{"минуло", "2026-12-30", "Мінімум"}},
		{"наступного дня", mark(-18_400_00, 18_400_00, 0), nil, "2026-12-31", sevNow,
			[]string{"30 грудня минуло, а платежу на 18 400,00 ₴ не записано",
				"запиши платіж", "внеси сьогодні"},
			[]string{"відсотків не буде", "2027-01-30", "наступна розрахункова дата"}},
		{"через кілька місяців", mark(-18_400_00, 18_400_00, 0), nil, "2027-03-15", sevNow,
			[]string{"30 грудня минуло", "наступна розрахункова дата", "Звір картку"},
			[]string{"відсоток іде щодня"}},
		{"платіж записано", mark(-18_400_00, 18_400_00, 0),
			[]domain.DebtOp{{DebtID: 1, Date: "2026-12-30", Kind: domain.DebtOpPayment, Amount: 18_400_00}},
			"2026-12-31", "", nil, nil},
		{"своїх грошей на картці досить", mark(6_000_00, 4_873_00, 0), nil, "2026-12-29", "", nil, nil},
		{"частина — готівка", mark(-18_400_00, 18_400_00, 5_000_00), nil, "2026-12-29", sevNow,
			[]string{"нових відсотків за випискою не буде", "5 000,00 ₴ — готівка", "банк візьме"},
			[]string{"відсотків не буде взагалі"}},
		{"уся сума — готівка", mark(-18_400_00, 18_400_00, 18_400_00), nil, "2026-12-29", sevNow,
			[]string{"Пільговий тут не діє", "відсоток іде щодня"},
			[]string{"не буде"}},
		// Готівка після звірки — вже наступна виписка: ця складається з
		// покупок, і строк на ній рятує.
		{"готівка після звірки", mark(-8_000_00, 3_000_00, 0),
			[]domain.DebtOp{{DebtID: 1, Date: "2026-12-28", Kind: domain.DebtOpCash, Amount: 4_000_00}},
			"2026-12-29", sevNow,
			[]string{"нових відсотків за випискою не буде", "4 000,00 ₴ — готівка"},
			[]string{"Пільговий тут не діє"}},
	} {
		src := &sources{
			debts:     []domain.Debt{{ID: 1, Name: "ПРУТ", Kind: domain.DebtCard, Currency: money.UAH, StatementDay: 30}},
			debtMarks: []domain.DebtMark{c.mark}, debtOps: c.ops,
		}
		var got *state.Task
		for _, task := range cardTasks(src, &state.Doc{}, c.today) {
			if task.ID == "card-due-ПРУТ" {
				got = &task
			}
		}
		if got == nil {
			if c.sev != "" {
				t.Errorf("%s: задачі немає", c.name)
			}
			continue
		}
		if got.Sev != c.sev {
			t.Errorf("%s: терміновість %q, чекали %q", c.name, got.Sev, c.sev)
		}
		text := strings.ReplaceAll(got.Title+" "+got.Why, "\u00a0", " ")
		for _, s := range c.want {
			if !strings.Contains(text, s) {
				t.Errorf("%s: немає %q у %q", c.name, s, text)
			}
		}
		for _, s := range c.no {
			if strings.Contains(text, s) {
				t.Errorf("%s: зайве %q у %q", c.name, s, text)
			}
		}
	}
}

// Про одну картку — стільки задач, скільки різних дій. Платіж і перевитрата
// кажуть про ті самі гроші, тож окремою перевитрата стоїть, доки до дати далеко:
// витрачати не можна вже сьогодні, а вносити ще ні. Своїх грошей на картці
// немає — берегти нема чого. Стара звірка — та сама кнопка, тож поруч з іншою
// задачею картки вона речення в поясненні, а поруч із простроченням мовчить: воно й
// так кличе звірити.
func TestCardTasksCallToDifferentActions(t *testing.T) {
	vacuum := domain.Debt{ID: 2, Name: "Пилосос", Kind: domain.DebtInstallment, Currency: money.UAH, CardID: 1,
		Principal: 9_000_00, PaymentsTotal: 9, FirstPaymentDate: "2026-09-28"}
	for _, c := range []struct {
		name         string
		balance, due int64
		parts        bool // є розстрочка з картки, 1 000 на місяць
		mark, today  domain.Date
		want         []string // ID без назви картки
		text, no     []string
	}{
		{"мінус, до дати далеко", -5_400_00, 5_400_00, false, "2026-12-10", "2026-12-12",
			[]string{"card-due"}, []string{"5 400,00 ₴ до 30 грудня"}, []string{"вже є"}},
		{"мінус із частинами", -5_400_00, 5_400_00, true, "2026-12-20", "2026-12-27",
			[]string{"card-due"}, []string{"1 000,00 ₴ спишеться частинами", "вносити не треба"}, nil},
		{"мінус, прострочено, звірка стара", -5_400_00, 5_400_00, true, "2026-12-10", "2026-12-31",
			[]string{"card-due"}, []string{"30 грудня минуло", "До 30 січня ще 1 000,00 ₴ спишеться"},
			[]string{"вчасно", "Звірці вже"}},
		{"плюс, менший за виписку, до дати далеко", 2_000_00, 4_873_00, false, "2026-12-10", "2026-12-12",
			[]string{"card-due", "card-overspend"}, []string{"Внести на «nord» — 2 873,00 ₴", "Витратиш ці гроші"},
			[]string{"не витрачай їх"}},
		{"плюс, менший за виписку, платити завтра", 2_000_00, 4_873_00, false, "2026-12-20", "2026-12-29",
			[]string{"card-due"}, []string{"2 873,00 ₴ до 30 грудня", "вже є 2 000,00 ₴", "не витрачай їх"}, nil},
		// Своїх досить на всю виписку: вносити нічого, але частинам бракує.
		{"плюс, більший за виписку", 5_500_00, 4_873_00, true, "2026-12-20", "2026-12-27",
			[]string{"card-overspend"}, []string{"бракує 373,00 ₴", "частинами розстрочок до 30 грудня", "Витратиш ці гроші"},
			[]string{"0,00 ₴ до"}},
		{"плюса досить на все", 9_000_00, 4_873_00, true, "2026-12-20", "2026-12-27", nil, nil, nil},
		{"мінус без виписки", -5_400_00, 0, true, "2026-12-20", "2026-12-31",
			[]string{"card-overspend"}, []string{"Своїх грошей на картці немає", "1 000,00 ₴ частинами розстрочок", "наступну виписку"},
			[]string{"Витратиш", "за випискою"}},
		{"стара звірка без прострочення", -5_400_00, 5_400_00, false, "2026-12-01", "2026-12-29",
			[]string{"card-due"}, []string{"Звірці вже 28 днів — спершу онови її"}, nil},
		{"стара звірка й перевитрата", -5_400_00, 0, true, "2026-12-01", "2026-12-31",
			[]string{"card-overspend"}, []string{"Своїх грошей на картці немає", "Звірці вже 30 днів"}, nil},
		{"стара звірка і платіж, і перевитрата", 2_000_00, 4_873_00, false, "2026-12-01", "2026-12-20",
			[]string{"card-due", "card-overspend"}, []string{"під ставку. Звірці вже 19 днів"}, nil},
		{"сама стара звірка", 9_000_00, 0, false, "2026-12-01", "2026-12-20",
			[]string{"card-mark-stale"}, []string{"Звірити «nord»: числам 19 днів"}, nil},
	} {
		src := &sources{
			debts:     []domain.Debt{{ID: 1, Name: "nord", Kind: domain.DebtCard, Currency: money.UAH, StatementDay: 30}},
			debtMarks: []domain.DebtMark{{DebtID: 1, Date: c.mark, Balance: c.balance, StatementDue: c.due}},
		}
		if c.parts {
			src.debts = append(src.debts, vacuum)
		}
		var ids []string
		text := ""
		for _, task := range cardTasks(src, &state.Doc{}, c.today) {
			ids = append(ids, strings.TrimSuffix(task.ID, "-nord"))
			text += task.Title + " " + task.Why + "\n"
		}
		if !slices.Equal(ids, c.want) {
			t.Errorf("%s: задачі %v, чекали %v\n%s", c.name, ids, c.want, text)
		}
		text = strings.ReplaceAll(text, "\u00a0", " ")
		for _, want := range c.text {
			if !strings.Contains(text, want) {
				t.Errorf("%s: немає %q у %q", c.name, want, text)
			}
		}
		for _, no := range c.no {
			if strings.Contains(text, no) {
				t.Errorf("%s: зайве %q у %q", c.name, no, text)
			}
		}
	}
}

// Вік звірки дописують до задачі тієї самої картки, а не попередньої.
func TestStaleMarkStaysWithItsCard(t *testing.T) {
	src := &sources{
		debts: []domain.Debt{{ID: 1, Name: "nord", Kind: domain.DebtCard, Currency: money.UAH, StatementDay: 30},
			{ID: 2, Name: "Синя", Kind: domain.DebtCard, Currency: money.UAH, StatementDay: 30}},
		debtMarks: []domain.DebtMark{{DebtID: 1, Date: "2026-12-28", Balance: -5_400_00, StatementDue: 5_400_00},
			{DebtID: 2, Date: "2026-12-01", Balance: 9_000_00}},
	}
	got := cardTasks(src, &state.Doc{}, "2026-12-29")
	if len(got) != 2 || strings.Contains(got[0].Why, "Звірці") || got[1].ID != "card-mark-stale-Синя" {
		t.Errorf("чекали платіж по nord і звірку Синьої, маємо %+v", got)
	}
}

// Дата виходу з лімітів — словами й лише в заголовку: Home Assistant показує його
// сам, а рік потрібен, бо до неї буває не один.
func TestCardExitTaskSpeaksTheDate(t *testing.T) {
	src := &sources{
		debts:     []domain.Debt{{ID: 1, Name: "nord", Kind: domain.DebtCard, Currency: money.UAH, StatementDay: 30}},
		debtMarks: []domain.DebtMark{{DebtID: 1, Date: "2026-12-28"}},
	}
	doc := &state.Doc{Debt: &state.DebtPlan{Exit: &state.DebtExit{Cards: []string{"nord"}, ExitBy: "2027-04-04",
		ETADate: "2028-05-01", ShortPerMonthUAH: state.Major(1_000, money.UAH)}}}
	tasks := cardTasks(src, doc, "2026-12-29")
	if len(tasks) != 1 {
		t.Fatalf("чекали одну задачу, про вихід: %+v", tasks)
	}
	got := tasks[0]
	if got.Title != "Не встигаєш вийти з лімітів до 4 квітня 2027" || got.When != "" ||
		!strings.Contains(got.Why, "вихід буде 1 травня 2028") || strings.Contains(got.Why, "2027-04-04") {
		t.Errorf("дата виходу: %q (%q), %q", got.Title, got.When, got.Why)
	}
	// Стара звірка — та сама кнопка, тож і тут вона речення, а не друга задача.
	if tasks = cardTasks(src, doc, "2027-01-20"); len(tasks) != 1 || !strings.Contains(tasks[0].Why, "Звірці вже 23 дні") {
		t.Errorf("вихід і стара звірка: чекали одну задачу, маємо %+v", tasks)
	}
	doc.Debt.Exit.Cards = append(doc.Debt.Exit.Cards, "Синя")
	if tasks = cardTasks(src, doc, "2027-01-20"); !strings.Contains(tasks[0].Why, "Звірці «nord» вже 23 дні") {
		t.Errorf("вихід із двох карток: не видно, чия звірка стара: %q", tasks[0].Why)
	}
}

// Те, що треба сплатити, — у валюті боргу, а в дужках — у валюті звітності:
// переказ роблять у гривні. Заголовок такий самий: його читає Home Assistant.
func TestDebtTasksNameTheCurrencyOfTheDebt(t *testing.T) {
	today := domain.Date("2026-12-29")
	src := &sources{
		debts: []domain.Debt{
			{ID: 1, Name: "ПРУТ", Kind: domain.DebtCard, Currency: money.UAH, StatementDay: 30, MinPaymentBp: 300},
			{ID: 2, Name: "Мандри", Kind: domain.DebtCard, Currency: money.USD, StatementDay: 30},
		},
		debtMarks: []domain.DebtMark{
			{DebtID: 1, Date: "2026-12-20", Balance: -80_000_00, StatementDue: 80_000_00},
			{DebtID: 2, Date: "2026-12-20", Balance: -200_00, StatementDue: 200_00},
		},
		planExpenses: []domain.PlanExpense{{Name: "Шини", Amount: 9_000_00, Currency: money.UAH,
			DueDate: "2026-12-05", PaidFrom: domain.PaidFromPlan}},
	}
	rates := map[string]float64{money.USD: 45, money.EUR: 50}
	for _, c := range []struct {
		report string
		want   []string
	}{
		{money.USD, []string{
			"Внести на «ПРУТ» — 80 000,00 ₴ (1 777,78 $) до 30 грудня",
			"Мінімум 2 400,00 ₴ (53,33 $)",
			"Внести на «Мандри» — 200,00 $ до 30 грудня",
			"Сплати або перенеси: Шини — 9 000,00 ₴ (200,00 $)",
		}},
		{money.UAH, []string{
			"Внести на «ПРУТ» — 80 000,00 ₴ до 30 грудня",
			"Внести на «Мандри» — 200,00 $ (9 000,00 ₴) до 30 грудня",
			"Сплати або перенеси: Шини — 9 000,00 ₴\n",
		}},
	} {
		doc := &state.Doc{Rates: rates, Settings: &state.SettingsDoc{ReportCurrency: c.report}}
		tasks := cardTasks(src, doc, today)
		planned, ok := overduePlannedTask(moneyTextOf(doc), src, today)
		if !ok {
			t.Fatal("простроченої витрати немає")
		}
		text := ""
		for _, task := range append(tasks, planned) {
			text += task.Title + "\n" + task.Why + "\n"
		}
		text = strings.ReplaceAll(text, "\u00a0", " ")
		for _, want := range c.want {
			if !strings.Contains(text, want) {
				t.Errorf("звітність %s: немає %q у\n%s", c.report, want, text)
			}
		}
	}
}

// Валютна витрата дає рядок БЕЗ суми: складати долари з гривнями тут нема
// чим — курсів у черзі немає.
func TestOverduePlannedTaskSkipsSumOnMixedCurrency(t *testing.T) {
	today := domain.Date("2026-09-06")
	src := &sources{planExpenses: []domain.PlanExpense{
		{Name: "Страховка", Amount: 12_000_00, Currency: money.UAH,
			DueDate: "2026-08-14", PaidFrom: domain.PaidFromPlan},
		{Name: "Хостинг", Amount: 120_00, Currency: money.USD,
			DueDate: "2026-08-20", PaidFrom: domain.PaidFromCard},
	}}
	got, ok := overduePlannedTask(moneyTextOf(nil), src, today)
	if !ok {
		t.Fatal("задачі немає")
	}
	if got.AmountUAH.Major() != 0 || strings.Contains(got.Title, "₴") {
		t.Errorf("задача назвала гривневу суму на змішаних валютах: %q / %v",
			got.Title, got.AmountUAH.Major())
	}
	if !strings.Contains(got.Title, "Хостинг") {
		t.Errorf("валютна витрата випала із заголовка: %q", got.Title)
	}
}

// Задача ребалансу — лише коли бракує бодай одного квитка: менше
// відхилення виправити нічим, і задача про нього була б шумом.
func TestRebalanceTaskNeedsWholeTicket(t *testing.T) {
	row := func(cur string, deficit, ticket float64) state.RebalanceRow {
		return state.RebalanceRow{Dimension: "currency", Currency: cur,
			TargetPct: 20, CurrentPct: 12.5,
			DeficitUAH: state.Major(deficit, money.UAH), BondCostUAH: state.Major(ticket, money.UAH)}
	}
	if _, ok := rebalanceTask(&state.Doc{Rebalance: []state.RebalanceRow{row("USD", 3000, 4400)}}); ok {
		t.Error("дефіцит менший за квиток дав задачу")
	}
	doc := &state.Doc{Rebalance: []state.RebalanceRow{
		row("USD", 9000, 4400), row("EUR", 12000, 4800),
		{Dimension: "kind", Key: "bonds", DeficitUAH: state.Major(90000, money.UAH), BondCostUAH: state.Major(1000, money.UAH)},
	}}
	got, ok := rebalanceTask(doc)
	if !ok {
		t.Fatal("дефіцит у два квитки не дав задачі")
	}
	if got.ID != "rebalance-EUR" || got.Action != actReviewRebalance || got.Sev != sevWatch {
		t.Errorf("чекали найбільший валютний дефіцит (EUR) як спостереження: %+v", got)
	}
	if got.Title != "EUR нижче цілі: 12,5% проти 20,0%" {
		t.Errorf("заголовок: %q", got.Title)
	}
}

// Курс, що відстав на тиждень, мусить стати задачею: гривневі еквіваленти
// рахуються за ним мовчки. Курс пʼятниці в понеділок — ні.
func TestFXStaleTask(t *testing.T) {
	has := func(tasks []state.Task) bool {
		for _, x := range tasks {
			if x.ID == "fx-stale" {
				return true
			}
		}
		return false
	}
	// Порожній портфель відповідає лише «почни»; задачі про дані — тим, хто
	// вже щось тримає.
	doc := func() *state.Doc { return &state.Doc{NominalUAHEq: state.Major(10_000, money.UAH)} }
	if has(buildTasks(doc(), nil, &sources{ratesAsOf: "2026-09-18"}, "2026-09-21")) {
		t.Error("курс пʼятниці в понеділок — не задача")
	}
	got := buildTasks(doc(), nil, &sources{ratesAsOf: "2026-09-14"}, "2026-09-21")
	if !has(got) {
		t.Errorf("тижневий курс мав дати задачу: %+v", got)
	}
	// Застарілий довідник — та сама кнопка, тож обидві задачі ведуть до неї.
	old := doc()
	old.NBURefreshedAt = "2026-09-14T06:10:00Z"
	got = buildTasks(old, nil, &sources{ratesAsOf: "2026-09-14"}, "2026-09-21")
	if len(got) != 2 {
		t.Fatalf("чекали дві задачі, про довідник і про курс: %+v", got)
	}
	for _, x := range got {
		if x.Action != actRefreshNBU {
			t.Errorf("задача %q нікуди не веде: %q", x.ID, x.Action)
		}
	}
}

// Збої добового прогону видно в застосунку, а не лише в journald.
//
// Бекап, що не пишеться щодня, міг тихо прокрутити всі тридцять поколінь,
// а пошкоджена база — чекати першого запиту, який об неї спіткнеться.
// Мітки ставить сам прогін (jobs), задачі читають їх із джерел.
func TestJobHealthTasks(t *testing.T) {
	has := func(tasks []state.Task, id string) bool {
		for _, x := range tasks {
			if x.ID == id {
				return true
			}
		}
		return false
	}
	doc := func() *state.Doc { return &state.Doc{NominalUAHEq: state.Major(10_000, money.UAH)} }
	today := domain.Date("2026-09-21")

	if has(buildTasks(doc(), nil, &sources{backupAt: "2026-09-20"}, today), "backup-stale") {
		t.Error("учорашній бекап — не задача")
	}
	if has(buildTasks(doc(), nil, &sources{}, today), "backup-stale") {
		t.Error("мітки ще немає (перший прогін попереду) — не задача")
	}
	if !has(buildTasks(doc(), nil, &sources{backupAt: "2026-09-17"}, today), "backup-stale") {
		t.Error("бекап чотири дні тому мав дати задачу")
	}
	if has(buildTasks(doc(), nil, &sources{integrity: "ok"}, today), "db-integrity") {
		t.Error("ціла база — не задача")
	}
	if !has(buildTasks(doc(), nil, &sources{integrity: "*** in database main ***\nPage 7 is never used"}, today), "db-integrity") {
		t.Error("порушена цілісність мала дати задачу")
	}
}

// Задача веде в СВІЙ запис, а не в перший-ліпший.
//
// Внесок НПФ: у кого два рахунки, той доти потрапляв у форму першого — і
// міг записати внесок не туди. Вклад, що гаситься: подушка й ціль мають
// власні задачі («перевкласти сходинку»), а рядка «вклад» для резервного
// вкладу в «Портфелі» немає зовсім — загальна задача вела в нікуди й
// дублювала ту, що вела правильно.
func TestTasksCarryTheirRecord(t *testing.T) {
	today := domain.Date("2026-09-21")
	find := func(tasks []state.Task, prefix string) []state.Task {
		var out []state.Task
		for _, x := range tasks {
			if strings.HasPrefix(x.ID, prefix) {
				out = append(out, x)
			}
		}
		return out
	}

	doc := &state.Doc{
		NominalUAHEq: state.Major(10_000, money.UAH),
		NPF:          []state.NPFPositionRow{{Name: "КІНТО"}, {Name: "Ю.Ес.Ей.", ContribDue: true}},
	}
	npf := find(buildTasks(doc, nil, &sources{}, today), "npf-due:")
	if len(npf) != 1 || npf[0].Ref != "npf:Ю.Ес.Ей." {
		t.Errorf("задача внеску мала нести свій рахунок: %+v", npf)
	}

	src := &sources{termDeposits: []domain.Deposit{
		{ID: 1, Bank: "Приват", Currency: "UAH", Principal: 100_000_00, RateBP: 1500,
			OpenDate: "2025-09-30", MaturityDate: "2026-09-30", IsReserve: true},
	}}
	if got := find(buildTasks(&state.Doc{NominalUAHEq: state.Major(10_000, money.UAH)}, nil, src, today), "dep-maturing"); len(got) != 0 {
		t.Errorf("вклад подушки має свою задачу, загальна зайва: %+v", got)
	}
	src.termDeposits[0].IsReserve = false
	got := find(buildTasks(&state.Doc{NominalUAHEq: state.Major(10_000, money.UAH)}, nil, src, today), "dep-maturing")
	if len(got) != 1 || got[0].Ref != "deposit:1" {
		t.Errorf("звичайний вклад, що гаситься, — задача зі своїм ref: %+v", got)
	}

	// Без ref вікно купівлі одного фонду стояло на сторінках усіх фондів.
	src = &sources{fundRefs: map[string]store.Fund{"Фонд А": {Name: "Фонд А", BuyUntil: "2026-10-01"}}}
	got = find(buildTasks(&state.Doc{NominalUAHEq: state.Major(10_000, money.UAH)}, nil, src, today), "fund-window")
	if len(got) != 1 || got[0].Ref != "fund:Фонд А" {
		t.Errorf("вікно купівлі мало нести свій фонд: %+v", got)
	}
}

// Задача без кнопки — це «здогадайся сам, де це робиться». Так стояла «ціну не
// позначали»: форма є, а дороги до неї немає. Без дії лишаються тільки названі
// тут: їх лагодить не людина на сторінці, а розклад чи сервер.
func TestEveryTaskHasAction(t *testing.T) {
	silent := map[string]bool{"nbu-skip": true, "backup-stale": true, "db-integrity": true}
	files := token.NewFileSet()
	file, err := parser.ParseFile(files, "state_tasks.go", nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	seen := 0
	ast.Inspect(file, func(n ast.Node) bool {
		lit, ok := n.(*ast.CompositeLit)
		if !ok {
			return true
		}
		if typ, ok := lit.Type.(*ast.SelectorExpr); ok && typ.Sel.Name != "Task" {
			return true
		}
		fields := map[string]string{}
		for _, e := range lit.Elts {
			if kv, ok := e.(*ast.KeyValueExpr); ok {
				if k, ok := kv.Key.(*ast.Ident); ok {
					fields[k.Name] = ""
					if v, ok := kv.Value.(*ast.BasicLit); ok {
						fields[k.Name] = strings.Trim(v.Value, `"`)
					}
				}
			}
		}
		if _, task := fields["Why"]; !task {
			return true
		}
		seen++
		if _, has := fields["Action"]; has == silent[fields["ID"]] {
			t.Errorf("%s: задача %q, дія є — %v", files.Position(lit.Pos()), fields["ID"], has)
		}
		return true
	})
	if seen < 20 {
		t.Errorf("знайшли лише %d задач — перевірка дивиться не туди", seen)
	}
}

// Ціну сертифіката вписують на сторінці САМЕ того фонду: застарівають вони нарізно.
func TestFundPriceTaskOpensItsFund(t *testing.T) {
	doc := &state.Doc{FundsUAH: state.Major(10_000, money.UAH), Funds: []state.FundPositionRow{
		{Fund: "Фонд А", LastPriceDate: "2026-08-10"},
		{Fund: "Фонд Б", LastPriceDate: "2026-05-01", PriceStale: true},
	}}
	got := buildTasks(doc, nil, &sources{}, "2026-08-19")
	if len(got) != 1 || got[0].Action != actMarkFundPrice || got[0].Ref != "fund:Фонд Б" {
		t.Errorf("чекали одну задачу %q про «Фонд Б», маємо %+v", actMarkFundPrice, got)
	}
}

// Борг першим рядком порад не гасить задачу «Дохід чекає».
//
// У рядка боргу квитка немає, і доти задача бралась із sug[0] як є: щойно
// розстрочка під 50 % ставала першою (режим «за дохідністю»), задача
// зникала, хоч купон лежав, а папір, на який його досить, стояв другим.
func TestBuildTasksWaitingSkipsRowsWithoutTicket(t *testing.T) {
	doc := &state.Doc{
		NominalUAHEq:  state.Major(50_000, money.UAH),
		UninvestedUAH: state.Major(1_500, money.UAH),
	}
	sug := []suggestion{
		{Kind: "debt", Label: "Розстрочка", Currency: "UAH", RealPct: 40,
			CostPerBond: MoneyJSON{Amount: "0.00", Currency: "UAH"}},
		{Kind: "bond", ISIN: "UA4000228811", Label: "UA4000228811", Currency: "UAH", RealPct: 12.5,
			CostPerBond: MoneyJSON{Amount: "1000.00", Currency: "UAH"}},
	}
	for _, task := range buildTasks(doc, sug, &sources{}, "2026-08-19") {
		if task.ID == "buy-best" {
			if task.Kind != "bond" || task.Ref != "bond:UA4000228811" {
				t.Errorf("задача мусить вести до паперу, а не до боргу: %+v", task)
			}
			return
		}
	}
	t.Error("борг першим рядком порад прибрав задачу «Дохід чекає»")
}

// Перекласти вклад резерву чи цілі — це НОВИЙ ВКЛАД, а не рух.
//
// Гроші погашеного вкладу лишаються своєму призначенню самі (earmark_pool.go).
// Доти задачі кликали «Записати рух», і той, хто слухався й записував суму
// вкладу, подвоював резерв разом із капіталом.
func TestRolloverTasksOpenNewDeposit(t *testing.T) {
	today := domain.Date("2026-09-21")
	dep := func(id int64, bank string, matures domain.Date) domain.Deposit {
		return domain.Deposit{ID: id, Bank: bank, Currency: money.UAH, Principal: 100_000_00, RateBP: 1500,
			OpenDate: matures.AddMonths(-12), MaturityDate: matures, Payout: domain.PayoutEnd, TaxBP: domain.TaxBPByLaw}
	}
	reserveSoon, reserveDone := dep(1, "Приват", "2026-09-30"), dep(2, "ПРУТ", "2026-09-15")
	reserveSoon.IsReserve, reserveDone.IsReserve = true, true
	goalSoon, goalDone := dep(3, "Приват", "2026-09-30"), dep(4, "ПРУТ", "2026-09-15")
	goalSoon.GoalID, goalDone.GoalID = 7, 7
	doc := &state.Doc{
		NominalUAHEq: state.Major(10_000, money.UAH),
		Reserve:      &state.Reserve{},
		Goals:        []state.Goal{{ID: 7, Name: "Авто"}},
	}
	src := &sources{termDeposits: []domain.Deposit{reserveSoon, reserveDone, goalSoon, goalDone}}
	got := map[string]state.Task{}
	for _, x := range buildTasks(doc, nil, src, today) {
		got[x.ID] = x
	}
	// Форма відкривається заповненою з того, що назвала задача: вклад, який
	// гаситься, а коли вже погашено — де й чиї гроші лежать.
	for id, ref := range map[string]string{
		"reserve-rung-deposit:1":           "deposit:1",
		"goal-rung-deposit:3":              "deposit:3",
		"earmark-matured:reserve:ПРУТ:UAH": "reserve:UAH:ПРУТ",
		"earmark-matured:goal-7:ПРУТ:UAH":  "goal:7:UAH:ПРУТ",
	} {
		x, ok := got[id]
		if !ok {
			t.Errorf("задачі %s немає", id)
			continue
		}
		if x.Action != actOpenDeposit {
			t.Errorf("%s кличе %q, а перекласти вклад — це %q", id, x.Action, actOpenDeposit)
		}
		if x.Ref != ref {
			t.Errorf("%s несе ref %q, чекали %q", id, x.Ref, ref)
		}
		if !strings.Contains(x.Why, "новий вклад") {
			t.Errorf("%s не каже, що відкрити новий вклад: %q", id, x.Why)
		}
	}
	// Інша установа: у резерву там вибирають гроші, а в цілі їх знімають рухом.
	for id, say := range map[string]string{
		"earmark-matured:reserve:ПРУТ:UAH": "вибери їх у полі «Гроші»",
		"earmark-matured:goal-7:ПРУТ:UAH":  "після запису зніми ці гроші з цілі тут",
	} {
		if !strings.Contains(got[id].Why, say) {
			t.Errorf("%s не каже, що робити в іншій установі: %q", id, got[id].Why)
		}
	}
}

// Вклад відмітили «Отримано» раніше за строк: гроші вже лежать готівкою, і
// кличе до них одна задача. «Перевклади, коли погаситься» поруч із «погашено,
// лежить» казала б про ті самі гроші протилежне.
func TestEarlyMaturedDepositHasOneTask(t *testing.T) {
	today := domain.Date("2026-09-21")
	dep := func(id int64) domain.Deposit {
		return domain.Deposit{ID: id, Bank: "ПРУТ", Currency: money.UAH, Principal: 100_000_00, RateBP: 1500,
			OpenDate: "2025-09-30", MaturityDate: "2026-09-30", Payout: domain.PayoutEnd, TaxBP: domain.TaxBPByLaw}
	}
	own, reserve, goal := dep(1), dep(2), dep(3)
	reserve.IsReserve, goal.GoalID = true, 7
	doc := &state.Doc{
		NominalUAHEq: state.Major(10_000, money.UAH),
		Reserve:      &state.Reserve{},
		Goals:        []state.Goal{{ID: 7, Name: "Авто"}},
	}
	src := &sources{termDeposits: []domain.Deposit{own, reserve, goal}}
	ids := func() []string {
		var out []string
		for _, x := range buildTasks(doc, nil, src, today) {
			if x.ID == "dep-maturing" || strings.Contains(x.ID, "-rung-") || strings.HasPrefix(x.ID, "earmark-matured") {
				out = append(out, x.ID)
			}
		}
		slices.Sort(out)
		return out
	}
	if got, want := ids(), []string{"dep-maturing", "goal-rung-deposit:3", "reserve-rung-deposit:2"}; !slices.Equal(got, want) {
		t.Errorf("до позначки %v, чекали %v", got, want)
	}
	src.statuses = map[string]string{}
	for _, d := range src.termDeposits {
		src.statuses[d.SyntheticISIN()+"|"+string(d.MaturityDate)] = domain.StatusReceived
	}
	if got, want := ids(), []string{"earmark-matured:goal-7:ПРУТ:UAH", "earmark-matured:reserve:ПРУТ:UAH"}; !slices.Equal(got, want) {
		t.Errorf("після позначки %v, чекали %v", got, want)
	}
}

// Порада відкрити НОВИЙ вклад і порада поповнити наявний — один вид, але
// різні дії. Доти обидві казали «поповнити» й вели в перший-ліпший вклад:
// новому поповнювати нічого, а наявний міг бути зовсім не той.
func TestWaitingTaskTellsNewDepositFromExisting(t *testing.T) {
	ctx := context.Background()
	st := testStore(t)
	now := time.Date(2026, 9, 21, 12, 0, 0, 0, time.UTC)
	var id int64
	for _, bank := range []string{"Приват", "ПРУТ"} {
		var err error
		if id, err = st.AddTermDeposit(ctx, domain.Deposit{Bank: bank, Currency: money.UAH, Principal: 1_000_00,
			RateBP: 1500, OpenDate: "2026-03-01", MaturityDate: "2027-03-01", Payout: domain.PayoutEnd,
			TaxBP: domain.TaxBPByLaw, Replenishable: bank == "ПРУТ"}); err != nil {
			t.Fatal(err)
		}
	}
	for k, v := range map[string]string{"deposit_rate_uah_pct": "16", "deposit_min_uah": "1000"} {
		if err := st.SetSetting(ctx, k, v); err != nil {
			t.Fatal(err)
		}
	}
	e := New(st, testLogger())
	doc, err := e.BuildState(ctx, now)
	if err != nil {
		t.Fatal(err)
	}
	sug, err := e.ReinvestSuggestions(ctx, now, doc)
	if err != nil {
		t.Fatal(err)
	}
	doc.UninvestedUAH = state.Major(5_000, money.UAH)
	seen := map[string]bool{}
	for i := range sug {
		if sug[i].Kind != "deposit" {
			continue
		}
		task, ok := waitingTask(moneyTextOf(doc), doc, &sug[i], nil)
		if !ok {
			t.Fatalf("дохід покриває крок, а задачі немає: %+v", sug[i])
		}
		seen[task.Action] = true
		switch task.Action {
		case actOpenDeposit:
			if task.Ref != "" || !strings.Contains(task.Title, "можна відкрити новий вклад") {
				t.Errorf("новий вклад: ref %q, %q", task.Ref, task.Title)
			}
		case actTopUpDeposit:
			if want := fmt.Sprintf("deposit:%d", id); task.Ref != want || !strings.Contains(task.Title, "можна поповнити ПРУТ") {
				t.Errorf("наявний вклад: ref %q (чекали %q), %q", task.Ref, want, task.Title)
			}
		default:
			t.Errorf("порада вкладу кличе %q", task.Action)
		}
	}
	if !seen[actOpenDeposit] || !seen[actTopUpDeposit] {
		t.Errorf("порад про вклад дві — новий і наявний, а дії в задачах: %v", seen)
	}
}

// Невідмічене надходження не гасне опівночі першого числа: перші десять
// днів черга питає ще й про місяць, який щойно скінчився, окремою задачею,
// що веде саме в нього.
func TestReceiptTasksKeepPreviousMonth(t *testing.T) {
	flow := func(id int64, name string, from domain.Date) store.PlanFlow {
		return store.PlanFlow{ID: id, Name: name, Kind: "income", Amount: 2_000_000,
			Currency: "UAH", Cadence: "month", FromDate: from, InvestBP: 5000}
	}
	src := &sources{planFlows: []store.PlanFlow{
		flow(1, "Аванс", "2026-01-01"), flow(2, "Зарплата", "2026-01-29"),
	}}
	run := func(today domain.Date) []string {
		var out []string
		for _, task := range receiptTasks(src, today) {
			out = append(out, task.Title+" → "+task.Ref)
		}
		return out
	}
	december := "Запиши надходження грудня: Аванс, Зарплата → month:2026-12"
	january := "Запиши, скільки зайшло: Аванс → month:2027-01"
	for _, c := range []struct {
		today domain.Date
		want  []string
	}{
		{"2026-12-31", []string{"Запиши, скільки зайшло: Аванс, Зарплата → month:2026-12"}},
		{"2027-01-01", []string{december, january}},
		{"2027-01-05", []string{december, january}},
		{"2027-01-10", []string{december, january}},
		{"2027-01-11", []string{january}},
		{"2027-01-15", []string{january}},
		// Лютий коротший за платіжний день — зарплата в ньому однаково є.
		{"2027-03-01", []string{"Запиши надходження лютого: Аванс, Зарплата → month:2027-02",
			"Запиши, скільки зайшло: Аванс → month:2027-03"}},
	} {
		if got := run(c.today); !slices.Equal(got, c.want) {
			t.Errorf("%s:\n є  %q\n чекали %q", c.today, got, c.want)
		}
	}

	// Відмічене — і «не прийшло» теж — із задачі зникає.
	src.planReceipts = []store.PlanReceipt{
		{FlowID: 1, Month: "2026-12", Amount: 0, Currency: "UAH"},
		{FlowID: 2, Month: "2026-12", Amount: 2_000_000, Currency: "UAH"},
	}
	if got := run("2027-01-05"); !slices.Equal(got, []string{january}) {
		t.Errorf("грудень відмічено весь, а черга каже %q", got)
	}

	// Джерело видалено в січні. Журнал грудня його памʼятає, але відмітити вже
	// нема чого — і задача про нього не питає.
	src.planReceipts = nil
	src.planRevs = []store.PlanFlowRevision{
		{FlowID: 1, Op: "create", Flow: src.planFlows[0], ChangedAt: time.Date(2026, 1, 1, 9, 0, 0, 0, time.UTC)},
		{FlowID: 2, Op: "create", Flow: src.planFlows[1], ChangedAt: time.Date(2026, 1, 1, 9, 0, 0, 0, time.UTC)},
		{FlowID: 2, Op: "delete", Flow: src.planFlows[1], ChangedAt: time.Date(2027, 1, 3, 9, 0, 0, 0, time.UTC)},
	}
	src.planFlows = src.planFlows[:1]
	if got := run("2027-01-05"); !slices.Equal(got, []string{
		"Запиши надходження грудня: Аванс → month:2026-12", january}) {
		t.Errorf("джерело видалено, а черга каже %q", got)
	}
}

// Рядки минулого місяця задача називає так, як чеклист, на який вона веде:
// ревізією, що діяла на мить приходу. Журнал від початку поточного місяця
// її не бачив би.
func TestReceiptTasksReadPreviousMonthFromJournal(t *testing.T) {
	ctx := context.Background()
	st := testStore(t)
	f := store.PlanFlow{Name: "Аванс", Kind: "income", Amount: 2_000_000,
		Currency: "UAH", Cadence: "month", FromDate: "2026-01-05", InvestBP: 5000}
	id, err := st.AddPlanFlow(ctx, f)
	if err != nil {
		t.Fatal(err)
	}
	f.ID, f.Name = id, "Премія"
	if err := st.UpdatePlanFlow(ctx, f); err != nil {
		t.Fatal(err)
	}
	// Миті правок журнал ставить сам, тож дати їм дає копія: заведено в
	// січні, перейменовано 20 грудня — коли грудневий аванс уже прийшов.
	b, err := st.ExportAll(ctx)
	if err != nil {
		t.Fatal(err)
	}
	b.PlanFlowRevisions[0].ChangedAt = "2026-01-02T12:00:00Z"
	b.PlanFlowRevisions[1].ChangedAt = "2026-12-20T12:00:00Z"
	if err := st.ImportAll(ctx, b); err != nil {
		t.Fatal(err)
	}

	src, err := New(st, testLogger()).loadSources(ctx, "2027-01-05")
	if err != nil {
		t.Fatal(err)
	}
	got := receiptTasks(src, "2027-01-05")
	if len(got) != 2 || got[0].Title != "Запиши надходження грудня: Аванс" ||
		got[1].Title != "Запиши, скільки зайшло: Премія" {
		t.Errorf("грудень мав лишитись авансом, а січень — премією: %+v", got)
	}
}
