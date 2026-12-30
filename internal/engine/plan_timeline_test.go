package engine

import (
	"slices"
	"testing"
	"time"

	"github.com/ODDsama/oddinvest/internal/domain"
	"github.com/ODDsama/oddinvest/internal/fx"
	"github.com/ODDsama/oddinvest/internal/state"
	"github.com/ODDsama/oddinvest/internal/store"
	money "github.com/Rhymond/go-money"
)

// Минулий рік помісячно: план розгортається з таблиці потоків назад, факт
// береться з руху зовнішніх грошей (state_money.go), нестача — зі знімка
// того місяця.
//
// Набір навмисно відтворює сценарій кнопки «⇗»: стара зарплата закрита
// датою в травні, нова заведена з червня. Саме на ньому й видно, чи не
// переписує застосунок минуле — доти дата «до» стирала потік із минулого
// цілком, і квітень показав би нуль там, де зарплата справді була.
func TestBuildPlanHistory(t *testing.T) {
	today := domain.Date("2026-08-15")

	flows := []store.PlanFlow{
		{Name: "стара зарплата", Kind: "income", Amount: 3_000_000, Currency: "UAH",
			Cadence: "month", FromDate: "2025-03-10", UntilDate: "2026-05-20", InvestBP: 10000},
		{Name: "нова зарплата", Kind: "income", Amount: 4_000_000, Currency: "UAH",
			Cadence: "month", FromDate: "2026-06-01", InvestBP: 10000},
	}
	// Рух на межі інструментів: + покупка, − виплата чи вихід.
	moves := []moneyMove{
		{Date: "2026-04-10", Amount: 2_000_000, Currency: "UAH"},
		{Date: "2026-07-05", Amount: 5_000_000, Currency: "UAH"},
		// Виплата того ж місяця: факт міряється НЕТТО, інакше купон, одразу
		// перекладений у новий папір, роздував би його на свою суму.
		{Date: "2026-07-20", Amount: -1_000_000, Currency: "UAH"},
		// Поза вікном — не мусить потрапити нікуди.
		{Date: "2024-01-10", Amount: 9_900_000, Currency: "UAH"},
	}
	// Резерв — через той самий збирач, що й у документі: так тест сторожить і
	// склад зовнішніх грошей, а не лише підсумок місяця.
	moves = append(moves, externalMovesFrom(nil, &sources{reserveOps: []store.ReserveOp{
		{Date: "2026-07-25", Amount: 500_000, Currency: "UAH"},
	}})...)
	snaps := []store.Snapshot{
		{Date: "2026-07-10", MonthTargetUAH: 700_000},
		// Останній знімок місяця виграє: це цифра, найближча до підсумку.
		{Date: "2026-07-31", MonthTargetUAH: 900_000},
	}

	got := buildPlanHistory(flows, moves, snaps, nil, nil, nil, today, dayRates{})
	if len(got) != planHistoryMonths {
		t.Fatalf("мало бути %d місяців, маємо %d", planHistoryMonths, len(got))
	}
	if got[0].Month != "2025-08" || got[len(got)-1].Month != "2026-07" {
		t.Fatalf("вікно не те: %s … %s", got[0].Month, got[len(got)-1].Month)
	}

	byMonth := map[string]PlanHistoryPoint{}
	for _, p := range got {
		byMonth[p.Month] = p
	}
	for _, c := range []struct {
		month             string
		plan, actual, gap float64
		why               string
	}{
		{"2026-04", 30000, 20000, 0, "стара зарплата ще діяла, була одна покупка"},
		{"2026-05", 30000, 0, 0, "місяць закриття: закрита датою зарплата за нього ще платить"},
		{"2026-06", 40000, 0, 0, "перший місяць нової зарплати, старої вже немає"},
		{"2026-07", 40000, 45000, 9000, "нетто на межі інструментів плюс резерв; нестача з останнього знімка"},
	} {
		p := byMonth[c.month]
		if p.PlanUAH.Major() != c.plan || p.ActualUAH.Major() != c.actual || p.GapUAH.Major() != c.gap {
			t.Errorf("%s (%s): маємо план=%v факт=%v бракує=%v, чекали %v/%v/%v",
				c.month, c.why, p.PlanUAH.Major(), p.ActualUAH.Major(), p.GapUAH.Major(), c.plan, c.actual, c.gap)
		}
	}
}

// Рух у ціль накопичення — це ФАКТ місяця, а не провалений план.
//
// Довід дослівно той самий, що в «внесено нетто» (state_month.go): гроші,
// відкладені в ціль, — свої гроші, які людина зберегла. Без цього
// місяць, у якому гроші пішли на авто, читався б як недовиконаний план —
// тобто застосунок лаяв би за дисципліну рівно там, де вона була.
func TestBuildPlanHistoryCountsGoalOps(t *testing.T) {
	today := domain.Date("2026-08-15")
	flows := []store.PlanFlow{{
		Name: "зарплата", Kind: "income", Amount: 4_000_000, Currency: "UAH",
		Cadence: "month", FromDate: "2025-01-17", InvestBP: 10000,
	}}
	goalOps := []store.GoalOp{
		{Date: "2026-07-05", Amount: 2_000_000, Currency: "UAH"},
		// Зняття — теж рух, і зі своїм знаком: річ куплено, гроші пішли з
		// цілі назад у життя, і факт місяця на цю суму меншає.
		{Date: "2026-07-20", Amount: -500_000, Currency: "UAH"},
		// Поза вікном — нікуди не потрапляє.
		{Date: "2024-01-10", Amount: 9_900_000, Currency: "UAH"},
	}

	got := buildPlanHistory(flows, externalMovesFrom(nil, &sources{goalOps: goalOps}),
		nil, nil, nil, nil, today, dayRates{})
	byMonth := map[string]PlanHistoryPoint{}
	for _, p := range got {
		byMonth[p.Month] = p
	}
	if p := byMonth["2026-07"]; p.ActualUAH.Major() != 15000 {
		t.Errorf("липень: факт %v, а це 20 000 − 5 000 = 15 000", p.ActualUAH.Major())
	}
	if p := byMonth["2026-06"]; p.ActualUAH.Major() != 0 {
		t.Errorf("червень рухів не мав: %v", p.ActualUAH.Major())
	}
}

// Ряд «надійшло» — четверте число історії, і воно НЕ заміщає план.
//
// Це головна асиметрія фази: у майбутньому відмітка стає планом (там вона
// найкраще відоме про місяць), а в минулому — стоїть поруч із ним. Злити
// їх означало б зробити обидва ряди рівними за побудовою, тобто прибрати
// саме те порівняння, заради якого картка існує.
func TestBuildPlanHistoryReceived(t *testing.T) {
	today := domain.Date("2026-08-15")
	flows := []store.PlanFlow{{
		ID: 1, Name: "зарплата", Kind: "income", Amount: 4_000_000, Currency: "UAH",
		Cadence: "month", FromDate: "2025-01-17", InvestBP: 5000,
	}}
	receipts := []store.PlanReceipt{
		// Прийшла третина: вийшов з відпустки, відпрацював кілька днів.
		{FlowID: 1, Month: "2026-06", Amount: 1_200_000, Currency: "UAH", InvestBP: 10000},
		// Не прийшло нічого — записаний нуль.
		{FlowID: 1, Month: "2026-07", Amount: 0, Currency: "UAH", InvestBP: 10000},
		// Позапланова премія, зі своєю часткою в портфель.
		{FlowID: 0, Month: "2026-07", Name: "Премія", Amount: 1_000_000,
			Currency: "UAH", InvestBP: 2000},
	}

	got := buildPlanHistory(flows, nil, nil, nil, receipts, nil, today, dayRates{})
	byMonth := map[string]PlanHistoryPoint{}
	for _, p := range got {
		byMonth[p.Month] = p
	}

	// План скрізь той самий: 40 000 × 50% = 20 000. Відмітка його не чіпає.
	for _, m := range []string{"2026-05", "2026-06", "2026-07"} {
		if p := byMonth[m]; p.PlanUAH.Major() != 20000 {
			t.Errorf("%s: план мав лишитись 20000, маємо %v", m, p.PlanUAH.Major())
		}
	}
	// Червень: 12 000 × 50% (частка ПОТОКУ) = 6 000.
	if p := byMonth["2026-06"]; !p.Marked || p.ReceivedUAH.Major() != 6000 {
		t.Errorf("червень: чекали відмічені 6000, маємо marked=%v %v", p.Marked, p.ReceivedUAH.Major())
	}
	// Липень: зарплата 0 плюс премія 10 000 × 20% (частка ВІДМІТКИ) = 2 000.
	if p := byMonth["2026-07"]; !p.Marked || p.ReceivedUAH.Major() != 2000 {
		t.Errorf("липень: чекали відмічені 2000, маємо marked=%v %v", p.Marked, p.ReceivedUAH.Major())
	}
	// Травень не відмічали: нуль тут означає «не відмічено», і прапорець
	// мусить це сказати — інакше графік намалював би провалений місяць.
	if p := byMonth["2026-05"]; p.Marked || p.ReceivedUAH.Major() != 0 {
		t.Errorf("травень мав лишитись невідміченим, маємо marked=%v %v", p.Marked, p.ReceivedUAH.Major())
	}
}

// Сплачена з плану витрата меншає план того місяця, у якому її сплачено, — як і
// в плані поточного (TestMonthPlanPaidPlannedStays). Доти місяць, закритий
// плиткою на 100 %, першого числа ставав тут недовиконаним рівно на неї.
func TestBuildPlanHistoryTakesPaidPlanned(t *testing.T) {
	today := domain.Date("2026-08-15")
	flows := []store.PlanFlow{{Name: "зарплата", Kind: "income", Amount: 4_000_000, Currency: "UAH",
		Cadence: "month", FromDate: "2025-01-17", InvestBP: 10000}}
	expenses := []domain.PlanExpense{
		planExp("Котел", "2026-05-20", "2026-07-02", domain.PaidFromPlan, 1_000_000),
		planExp("Гуми", "2026-07-20", "2026-07-20", domain.PaidFromCard, 800_000),
		planExp("Страховка", "2026-06-20", "", domain.PaidFromPlan, 500_000),
	}
	plan := map[string]float64{}
	for _, p := range buildPlanHistory(flows, nil, nil, nil, nil, expenses, today, dayRates{}) {
		plan[p.Month] = p.PlanUAH.Major()
	}
	// Місяць — сплати, а не строку; картка й несплачене плану не чіпають.
	for month, want := range map[string]float64{"2026-05": 40000, "2026-06": 40000, "2026-07": 30000} {
		if plan[month] != want {
			t.Errorf("%s: план %v, чекали %v", month, plan[month], want)
		}
	}
}

// Порожній початок відрізається: місяці до появи і плану, і руху грошей — це
// «застосунком тоді ще не користувались», а не провалений план. Менше двох
// таких місяців — картки немає взагалі.
func TestBuildPlanHistoryTrimsEmptyHead(t *testing.T) {
	today := domain.Date("2026-08-15")
	flows := []store.PlanFlow{{
		Name: "зарплата", Kind: "income", Amount: 1_000_000, Currency: "UAH",
		Cadence: "month", FromDate: "2026-05-01", InvestBP: 10000,
	}}

	got := buildPlanHistory(flows, nil, nil, nil, nil, nil, today, dayRates{})
	if len(got) != 3 {
		t.Fatalf("мали лишитись травень-липень, маємо %d місяців: %+v", len(got), got)
	}
	if got[0].Month != "2026-05" {
		t.Errorf("перший місяць мав бути 2026-05, маємо %s", got[0].Month)
	}

	// Один місяць історії порівнювати нема з чим.
	short := []store.PlanFlow{{
		Name: "зарплата", Kind: "income", Amount: 1_000_000, Currency: "UAH",
		Cadence: "month", FromDate: "2026-07-01", InvestBP: 10000,
	}}
	if got := buildPlanHistory(short, nil, nil, nil, nil, nil, today, dayRates{}); got != nil {
		t.Errorf("на одному місяці історії картки не мало бути, маємо %+v", got)
	}
	if got := buildPlanHistory(nil, nil, nil, nil, nil, nil, today, dayRates{}); got != nil {
		t.Errorf("без плану й руху грошей мав бути nil, маємо %+v", got)
	}
}

// Ключ місяця не має права з'їхати на переповненні дат: Date.AddMonths дає
// 31 березня − 1 міс = 3 березня, і побудований на ньому ключ показав би
// березень двічі, а лютий не показав би взагалі.
func TestMonthKeyAtSurvivesMonthEnds(t *testing.T) {
	for _, c := range []struct {
		today string
		m     int
		want  string
	}{
		{"2026-03-31", -1, "2026-02"},
		{"2026-03-31", -2, "2026-01"},
		{"2026-01-15", -1, "2025-12"},
		{"2026-01-15", -13, "2024-12"},
		{"2026-12-31", -12, "2025-12"},
	} {
		if got := MonthKeyAt(domain.Date(c.today), c.m); got != c.want {
			t.Errorf("monthKeyAt(%s, %d) = %s, чекали %s", c.today, c.m, got, c.want)
		}
	}
}

// planAsOf — план таким, яким він БУВ, а не яким став.
func TestPlanAsOf(t *testing.T) {
	at := func(s string) time.Time {
		v, err := time.Parse(time.RFC3339, s)
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	rev := func(ts string, id int64, op string, amount int64) store.PlanFlowRevision {
		return store.PlanFlowRevision{
			FlowID: id, ChangedAt: at(ts), Op: op,
			Flow: store.PlanFlow{ID: id, Name: "потік", Kind: "income", Amount: amount,
				Currency: "UAH", Cadence: "month", FromDate: "2026-01-10", InvestBP: 10000},
		}
	}
	revs := []store.PlanFlowRevision{
		rev("2026-01-10T09:00:00Z", 1, "create", 3_000_000),
		rev("2026-02-05T09:00:00Z", 2, "create", 1_000_000),
		rev("2026-04-20T09:00:00Z", 1, "update", 4_500_000),
		rev("2026-06-01T09:00:00Z", 2, "delete", 1_000_000),
	}

	sum := func(t time.Time) int64 {
		var s int64
		for _, f := range planAsOf(revs, t) {
			s += f.Amount
		}
		return s
	}
	for _, c := range []struct {
		when string
		want int64
		why  string
	}{
		{"2026-01-01T00:00:00Z", 0, "до першої ревізії плану ще немає"},
		{"2026-01-31T23:59:59Z", 3_000_000, "лише перший потік"},
		{"2026-03-31T23:59:59Z", 4_000_000, "обидва потоки, стара сума"},
		{"2026-04-30T23:59:59Z", 5_500_000, "після правки — нова сума"},
		{"2026-06-30T23:59:59Z", 4_500_000, "видалений потік не воскресає"},
	} {
		if got := sum(at(c.when)); got != c.want {
			t.Errorf("%s (%s): маємо %d, чекали %d", c.when, c.why, got, c.want)
		}
	}
}

// Головна властивість журналу: правка суми НЕ переписує минуле.
//
// Доти той самий набір дав би 4 800 ₴ у кожному місяці — і березень
// виглядав би так, ніби зарплата завжди була такою.
func TestBuildPlanHistoryReadsJournalNotTodaysTable(t *testing.T) {
	today := domain.Date("2026-08-15")
	// Теперішній стан таблиці: 4 800 ₴. Так її бачить UI сьогодні.
	flows := []store.PlanFlow{{
		ID: 1, Name: "Зарплата", Kind: "income", Amount: 480_000, Currency: "UAH",
		Cadence: "month", FromDate: "2025-10-05", InvestBP: 10000,
	}}
	old := flows[0]
	old.Amount = 320_000 // а до 20 червня було 3 200 ₴
	// Журнал з'явився пізніше за сам потік — як воно й буде після міграції.
	revs := []store.PlanFlowRevision{
		{FlowID: 1, ChangedAt: time.Date(2026, 1, 10, 9, 0, 0, 0, time.UTC),
			Op: "seed", Flow: old},
		{FlowID: 1, ChangedAt: time.Date(2026, 6, 20, 9, 0, 0, 0, time.UTC),
			Op: "update", Flow: flows[0]},
	}

	got := buildPlanHistory(flows, nil, nil, revs, nil, nil, today, dayRates{})
	byMonth := map[string]PlanHistoryPoint{}
	for _, p := range got {
		byMonth[p.Month] = p
	}
	for _, c := range []struct {
		month   string
		plan    float64
		derived bool
		why     string
	}{
		{"2025-12", 4800, true, "до журналу — виводиться з теперішньої таблиці, і позначено"},
		{"2026-01", 3200, false, "перший місяць журналу — уже тодішня сума"},
		{"2026-03", 3200, false, "читається з журналу: тодішня сума"},
		{"2026-05", 3200, false, "останній місяць старої суми"},
		// Правка 20-го, а зарплата прийшла 5-го: червень отримав СТАРУ суму.
		// Доти тут стояло 4800 — стан на кінець місяця, тобто правка заднім
		// числом у межах місяця таки переписувала вже отримане.
		{"2026-06", 3200, false, "місяць правки — зарплата прийшла до неї"},
		{"2026-07", 4800, false, "після правки"},
	} {
		p := byMonth[c.month]
		if p.PlanUAH.Major() != c.plan || p.PlanDerived != c.derived {
			t.Errorf("%s (%s): маємо план=%v derived=%v, чекали %v/%v",
				c.month, c.why, p.PlanUAH.Major(), p.PlanDerived, c.plan, c.derived)
		}
	}
}

// Профіль надходжень кінчається там, де й мета: 30 грудня до дедлайну 1 січня
// 2030 лишилось 36 повних місяців, і 37-ї точки, вже після нього, немає. І в
// лютому точка стоїть у лютому, хоч тридцятого там і не буває.
func TestPlanProfileEndsAtDeadline(t *testing.T) {
	flow := store.PlanFlow{ID: 1, Name: "Зарплата", Kind: "income", Amount: 10_000_00, Currency: "UAH",
		Cadence: "month", FromDate: "2026-01-05", InvestBP: 10_000}
	p := buildPlanProfile([]store.PlanFlow{flow}, PlanMarks{}, "2026-12-30", "2030-01-01", fx.Rates{}, nil)
	if n := len(p.Points); n != 36 || p.Points[n-1].Date != "2029-12-30" {
		t.Errorf("точок %d, остання %s", n, p.Points[n-1].Date)
	}
	if got := p.Points[1].Date; got != "2027-02-28" {
		t.Errorf("друга точка %s, чекали лютий", got)
	}
}

// Точка кривої мети стоїть у своєму місяці й тоді, коли сьогодні 31-ше: доти
// лютнева лягала на 3 березня, поруч із березневою, а лютого не було зовсім.
func TestPlanCurveKeepsEveryMonth(t *testing.T) {
	st, ctx := testStore(t), t.Context()
	seed(t, st)
	for k, v := range map[string]string{"goal_amount": "500000", "goal_date": "2028-02-15"} {
		if err := st.SetSetting(ctx, k, v); err != nil {
			t.Fatal(err)
		}
	}
	doc, _, err := New(st, testLogger()).PlanTimeline(ctx, time.Date(2027, 1, 31, 12, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatal(err)
	}
	if len(doc.Curve) != 13 {
		t.Fatalf("точок %d, чекали 13", len(doc.Curve))
	}
	for i, p := range doc.Curve {
		if want := MonthKeyAt("2027-01-31", i); p.Date[:7] != want {
			t.Errorf("точка %d — %s, а її місяць %s", i, p.Date, want)
		}
	}
}

// «Точка незалежності» на профілі — за темпом, щойно він є. Друга дата, на
// внеску під мету, раніша в рази, і стояла тут без жодного слова про це.
func TestPlanMilestoneFollowsPace(t *testing.T) {
	st, ctx := testStore(t), t.Context()
	seed(t, st)
	now := time.Date(2026, 8, 10, 12, 0, 0, 0, time.UTC)
	for k, v := range map[string]string{"goal_amount": "2000000", "goal_date": "2029-08-01", "monthly_expenses": "300"} {
		if err := st.SetSetting(ctx, k, v); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := st.AddLot(ctx, domain.Lot{ISIN: "UA4000227748", Qty: 3, PricePerBond: money.New(100_000, money.UAH),
		Fee: money.New(0, money.UAH), BuyDate: "2026-07-20"}); err != nil {
		t.Fatal(err)
	}
	e := New(st, testLogger())
	doc, err := e.BuildState(ctx, now)
	if err != nil {
		t.Fatal(err)
	}
	ind := doc.Independence
	if ind == nil || ind.ActualDate == "" || ind.ActualDate == ind.PlanDate {
		t.Fatalf("дати не різняться, тест нічого не перевіряє: %+v", ind)
	}
	plan, _, err := e.PlanTimeline(ctx, now)
	if err != nil {
		t.Fatal(err)
	}
	if want := (timelineMilestone{Date: ind.ActualDate, Label: "точка незалежності"}); !slices.Contains(plan.Milestones, want) {
		t.Errorf("віхи %+v, а за темпом %s", plan.Milestones, ind.ActualDate)
	}
}

// Разова пенсійна виплата — одна подія під назвою рахунку: з розкладу вона
// прийшла б удруге й під ключем «npf:1». У місяці доступу вона теж є: гроші ще
// попереду, і календар їх показує.
func TestProfileShowsPensionOnce(t *testing.T) {
	const access = domain.Date("2027-05-20")
	for today, want := range map[domain.Date]int{"2027-04-10": 1, "2027-05-10": 1, "2027-05-21": 0} {
		events := profileEvents(
			[]domain.CashflowItem{{Date: access, ISIN: "npf:1", Type: domain.PayRedemption, Amount: money.New(45_000_00, money.UAH)}},
			nil, nil, []state.NPFPositionRow{{Name: "Дивокрай", AccessDate: string(access), ValueUAH: uahOf(50_000)}},
			[]domain.NPFAccount{{ID: 1, Name: "Дивокрай", AccessDate: access, IncomeTaxBP: 1000}},
			nil, NewPlanMarks(nil), today, "2028-01-01", nil)
		if len(events) != want || want == 1 && (events[0].Label != "Дивокрай" || events[0].AmountUAH.Major() != 45_000) {
			t.Errorf("%s: %+v", today, events)
		}
	}
}
