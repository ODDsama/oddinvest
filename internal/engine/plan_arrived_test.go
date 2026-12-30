package engine

import (
	"context"
	"database/sql"
	"fmt"
	"log/slog"
	"path/filepath"
	"testing"
	"time"

	"github.com/ODDsama/oddinvest/internal/domain"
	"github.com/ODDsama/oddinvest/internal/fx"
	"github.com/ODDsama/oddinvest/internal/store"
)

// Правка розподілу — правило для МАЙБУТНІХ надходжень.
//
// Сценарій власника, один на всі тести нижче: 25 листопада він змінює в
// потоці частку в портфель (або дозволені кошики). Питання щоразу те саме —
// чи рухається від цього місяць, у якому надходження вже прийшло.
//
// Миті ревізій стоять опівдні й за добу від платіжних днів: кінець
// платіжного дня рахується в зоні процесу, і тест не має залежати від того,
// у якій зоні його запустили.

var (
	arrivedToday = domain.Date("2026-11-25")
	arrivedSeed  = time.Date(2026, 1, 10, 12, 0, 0, 0, time.UTC)
	arrivedEdit  = time.Date(2026, 11, 25, 12, 0, 0, 0, time.UTC)
)

// arrivedFlow — місячний дохід 40 000 ₴ із платіжним днем day.
func arrivedFlow(id int64, day string, investBP int64, uses string) store.PlanFlow {
	return store.PlanFlow{
		ID: id, Name: "Зарплата", Kind: "income", Amount: 4_000_000, Currency: "UAH",
		Cadence: "month", FromDate: domain.Date("2026-01-" + day), InvestBP: investBP, Uses: uses,
	}
}

// arrivedJournal — «було was, 25 листопада стало now».
func arrivedJournal(was, now store.PlanFlow) []store.PlanFlowRevision {
	return []store.PlanFlowRevision{
		{FlowID: was.ID, ChangedAt: arrivedSeed, Op: "seed", Flow: was},
		{FlowID: now.ID, ChangedAt: arrivedEdit, Op: "update", Flow: now},
	}
}

func arrivedPlan(t *testing.T, src *sources, m int) float64 {
	t.Helper()
	p := buildMonthPlan(src, fx.Rates{}, arrivedToday, m, 0, "")
	if p == nil {
		t.Fatal("план місяця не порахувався")
	}
	return p.IncomeUAH.Major()
}

// Той самий баг, яким його спіймав власник: зарплата прийшла 5-го, частку
// змінено 25-го — ціль листопада мусить лишитись на старій частці.
func TestMonthPlanKeepsShareOfArrivedIncome(t *testing.T) {
	was := arrivedFlow(1, "05", 5000, "")
	now := arrivedFlow(1, "05", 2500, "")
	src := &sources{planFlows: []store.PlanFlow{now}, planRevs: arrivedJournal(was, now)}

	if got := arrivedPlan(t, src, 0); got != 20000 {
		t.Errorf("листопад %v, чекали 20000: зарплата вже прийшла за часткою 50%%", got)
	}
	// Грудень — уже за новим правилом: саме заради нього частку й міняли.
	if got := arrivedPlan(t, src, 1); got != 10000 {
		t.Errorf("грудень %v, чекали 10000: нова частка діє на майбутні надходження", got)
	}
}

// Надходження, яке ще попереду, бере нову частку одразу — інакше правка
// «з наступної зарплати» не діяла б до кінця місяця.
func TestMonthPlanAppliesNewShareToIncomeAhead(t *testing.T) {
	was := arrivedFlow(1, "28", 5000, "")
	now := arrivedFlow(1, "28", 2500, "")
	src := &sources{planFlows: []store.PlanFlow{now}, planRevs: arrivedJournal(was, now)}

	if got := arrivedPlan(t, src, 0); got != 10000 {
		t.Errorf("листопад %v, чекали 10000: зарплата 28-го ще не прийшла", got)
	}
}

// Половина місяця прийшла, половина ні: правка змінює рівно ту половину,
// що попереду. Це й є «по кожному надходженню», а не «місяць цілком».
func TestMonthPlanSplitsArrivedAndAhead(t *testing.T) {
	wasA, nowA := arrivedFlow(1, "05", 5000, ""), arrivedFlow(1, "05", 2500, "")
	wasB, nowB := arrivedFlow(2, "28", 5000, ""), arrivedFlow(2, "28", 2500, "")
	src := &sources{
		planFlows: []store.PlanFlow{nowA, nowB},
		planRevs: []store.PlanFlowRevision{
			{FlowID: 1, ChangedAt: arrivedSeed, Op: "seed", Flow: wasA},
			{FlowID: 2, ChangedAt: arrivedSeed, Op: "seed", Flow: wasB},
			{FlowID: 1, ChangedAt: arrivedEdit, Op: "update", Flow: nowA},
			{FlowID: 2, ChangedAt: arrivedEdit, Op: "update", Flow: nowB},
		},
	}
	if got := arrivedPlan(t, src, 0); got != 30000 {
		t.Errorf("листопад %v, чекали 30000 = 20000 отриманих за старою + 10000 за новою", got)
	}
}

// Дозвіл тримається того самого правила, що й частка: гроші, які прийшли,
// коли подушці було можна, лишаються дозволеними подушці.
func TestMonthPlanKeepsUsesOfArrivedIncome(t *testing.T) {
	was := arrivedFlow(1, "05", 10000, "")
	now := arrivedFlow(1, "05", 10000, domain.UsePlanInvest)
	src := &sources{planFlows: []store.PlanFlow{now}, planRevs: arrivedJournal(was, now)}

	p := buildMonthPlan(src, fx.Rates{}, arrivedToday, 0, 0, "")
	if p.PlanReserveUAH.Major() != 40000 || p.PlanGoalsUAH.Major() != 40000 {
		t.Errorf("дозвіл подушці %v і цілям %v, чекали 40000 і 40000: заборону поставили ПІСЛЯ приходу",
			p.PlanReserveUAH.Major(), p.PlanGoalsUAH.Major())
	}
	if next := buildMonthPlan(src, fx.Rates{}, arrivedToday, 1, 0, ""); next.PlanReserveUAH.Major() != 0 {
		t.Errorf("грудень дозволяє подушці %v, чекали 0: заборона діє на майбутнє", next.PlanReserveUAH.Major())
	}
}

// Зарплата прийшла раніше свого дня й одразу відмічена: отримана вона
// тоді, коли її відмітили, і правка наступного дня її не чіпає. Заради
// цього випадку й існує plan_receipts.marked_at (0071).
func TestMonthPlanKeepsShareOfIncomeMarkedEarly(t *testing.T) {
	was := arrivedFlow(1, "28", 5000, "")
	now := arrivedFlow(1, "28", 2500, "")
	mark := store.PlanReceipt{FlowID: 1, Month: "2026-11", Amount: 4_000_000, Currency: "UAH",
		MarkedAt: time.Date(2026, 11, 24, 12, 0, 0, 0, time.UTC)}
	src := &sources{planFlows: []store.PlanFlow{now}, planRevs: arrivedJournal(was, now),
		planReceipts: []store.PlanReceipt{mark}}

	if got := arrivedPlan(t, src, 0); got != 20000 {
		t.Errorf("листопад %v, чекали 20000: відмічено 24-го, частку змінено 25-го", got)
	}

	// Відмітка, старша за колонку, миті не має — і падає на кінець
	// платіжного дня, який ще попереду. Тобто поводиться як до 0071.
	mark.MarkedAt = time.Time{}
	src.planReceipts = []store.PlanReceipt{mark}
	if got := arrivedPlan(t, src, 0); got != 10000 {
		t.Errorf("листопад %v, чекали 10000: мить відмітки невідома, платіжний день попереду", got)
	}
}

// Без журналу не міняється нічого — на цьому стоять усі тести плану
// місяця, що збирають джерела без ревізій.
func TestMonthPlanWithoutJournalReadsTable(t *testing.T) {
	src := &sources{planFlows: []store.PlanFlow{arrivedFlow(1, "05", 2500, "")}}
	if got := arrivedPlan(t, src, 0); got != 10000 {
		t.Errorf("листопад %v, чекали 10000 з теперішньої таблиці", got)
	}
}

// Маршрут ділить нетто місяця вагами потоків, і вага ноги, яку він уже не
// веде, мусить бути тим самим доданком, із якого складено план. Нова
// частка тут дала б поділ, що не сходиться з власним підсумком.
func TestPlanPartsWeighArrivedIncomeByOldShare(t *testing.T) {
	was := arrivedFlow(1, "05", 5000, "")
	now := arrivedFlow(1, "05", 2500, domain.UsePlanInvest)
	src := &sources{planFlows: []store.PlanFlow{now}, planRevs: arrivedJournal(was, now)}

	parts := planParts(src, nil, arrivedToday, 0, "2026-11")
	if len(parts) != 1 {
		t.Fatalf("ніг %d, чекали одну: %+v", len(parts), parts)
	}
	if p := parts[0]; !p.skip || p.weight != 20000 || p.uses != "" {
		t.Errorf("нога %+v, чекали пропущену з вагою 20000 і старим дозволом", p)
	}
}

// Історія читає потік на мить ЙОГО надходження, а не на кінець місяця.
//
// Доти правка 25-го переписувала в «Плані проти факту» зарплату, що
// прийшла 5-го: листопадовий стовпчик у грудні показував би нову частку й
// розходився б із плиткою, яку показував сам листопад.
func TestBuildPlanHistoryReadsFlowAsItArrived(t *testing.T) {
	today := domain.Date("2026-12-15")
	was := arrivedFlow(1, "05", 5000, "")
	now := arrivedFlow(1, "05", 2500, "")
	// Жовтень відмічено заднім числом, уже ПІСЛЯ правки: отриманий він
	// однаково в жовтні, і листопадова ревізія йому не указ.
	receipts := []store.PlanReceipt{{FlowID: 1, Month: "2026-10", Amount: 4_000_000,
		Currency: "UAH", MarkedAt: time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)}}

	got := buildPlanHistory([]store.PlanFlow{now}, nil, nil, arrivedJournal(was, now),
		receipts, nil, today, dayRates{})
	byMonth := map[string]PlanHistoryPoint{}
	for _, p := range got {
		byMonth[p.Month] = p
	}
	if p := byMonth["2026-11"]; p.PlanUAH.Major() != 20000 {
		t.Errorf("листопад %v, чекали 20000: зарплата прийшла 5-го, до правки 25-го", p.PlanUAH.Major())
	}
	if p := byMonth["2026-10"]; p.PlanUAH.Major() != 20000 || p.ReceivedUAH.Major() != 20000 {
		t.Errorf("жовтень план=%v отримано=%v, чекали 20000 і 20000: відмітка заднім числом не тягне пізнішу ревізію",
			p.PlanUAH.Major(), p.ReceivedUAH.Major())
	}
}

// Розкладають відмітку за умовами ТОГО місяця, за який вона: чеклист
// гортається назад, і жовтневу зарплату, відмічену в грудні, розкладає
// жовтнева частка, а не змінена в листопаді.
func TestReceiptTermsAreOfItsMonth(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "t.db")
	st, err := store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	was, now := arrivedFlow(1, "05", 5000, domain.UsePlanReserve), arrivedFlow(1, "05", 2500, domain.UsePlanInvest)
	if _, err := st.AddPlanFlow(ctx, was); err != nil {
		t.Fatal(err)
	}
	rent := arrivedFlow(2, "01", 10000, "")
	rent.Kind, rent.Amount = "expense", 500_000
	if _, err := st.AddPlanFlow(ctx, rent); err != nil {
		t.Fatal(err)
	}
	if err := st.UpdatePlanFlow(ctx, now); err != nil {
		t.Fatal(err)
	}
	marked := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	ids := map[string]int64{}
	// Січень відмічено НАПЕРЕД, ще до листопадової правки: частка в нього
	// стара, хоч сам місяць і пізніший за неї.
	for month, at := range map[string]time.Time{"2026-10": marked, "2026-12": marked,
		"2027-01": arrivedEdit.AddDate(0, 0, -3)} {
		if ids[month], err = st.AddPlanReceipt(ctx, store.PlanReceipt{FlowID: 1, Month: month,
			Amount: 4_000_000, Currency: "UAH", MarkedAt: at}); err != nil {
			t.Fatal(err)
		}
	}
	// Журнал пише мить сам, тож дати правок — окремим зʼєднанням.
	db, err := sql.Open("sqlite3", "file:"+path+"?_busy_timeout=5000")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	for op, at := range map[string]time.Time{"create": arrivedSeed, "update": arrivedEdit} {
		if _, err := db.Exec(`UPDATE plan_flow_revisions SET changed_at=? WHERE op=?`, at.Format(time.RFC3339), op); err != nil {
			t.Fatal(err)
		}
	}

	e := New(st, testLogger())
	for _, c := range []struct {
		month string
		uses  string
		bp    int64
		keep  float64 // 5 000 витрат із 20 000 або 10 000, що йдуть у портфель
	}{{"2026-10", domain.UsePlanReserve, 5000, 0.75}, {"2026-12", domain.UsePlanInvest, 2500, 0.5},
		{"2027-01", domain.UsePlanReserve, 5000, 0.75}} {
		got, err := e.ReceiptTerms(ctx, fmt.Sprintf("receipt:%d", ids[c.month]),
			time.Date(2027, 1, 10, 12, 0, 0, 0, time.UTC))
		if want := (ReceiptTerms{c.uses, c.bp, c.keep}); err != nil || got != want {
			t.Errorf("%s: умови %+v (%v), чекали %+v", c.month, got, err, want)
		}
	}
}

// Витрати знімаються за місяцем ВІДМІТКИ, і минулий рахується так само, як
// поточний: інакше зарплата, відмічена 31-го, і та сама, відмічена 1-го, дали
// б дві різні суми. Разова витрата, сплачена з плану, лишається в місяці, коли
// її сплатили, і минулому теж.
func TestReceiptKeepTakesSpendingOfItsMonth(t *testing.T) {
	salary, rent := planFlow(1, "зарплата", "2026-01-10", 60000), planFlow(2, "оренда", "2026-01-05", 18000)
	salary.InvestBP, rent.Kind = 5000, "expense"
	src := &sources{
		planFlows: []store.PlanFlow{salary, rent},
		planExpenses: []domain.PlanExpense{
			{Amount: 450_000, Currency: "UAH", PaidFrom: domain.PaidFromPlan, DueDate: "2026-11-20", PaidDate: "2026-11-20"},
			{Amount: 225_000, Currency: "UAH", PaidFrom: domain.PaidFromPlan, DueDate: "2027-01-20"},
		},
	}
	for id, month := range []string{"2026-11", "2026-12", "2027-01"} {
		src.planReceipts = append(src.planReceipts,
			store.PlanReceipt{ID: int64(id + 1), FlowID: 1, Month: month, Amount: 6_000_000, Currency: "UAH"})
	}
	// Премія ділить витрати із зарплатою, хоч потоку за нею й немає.
	src.planReceipts = append(src.planReceipts,
		store.PlanReceipt{ID: 9, Name: "премія", Month: "2027-01", Amount: 1_500_000, Currency: "UAH", InvestBP: 10000})
	for i, want := range []float64{0.25, 0.4, 0.55, 0.55} {
		m := []int{-1, 0, 1, 1}[i]
		if got := receiptKeep(src, "2026-12-30", m, src.planReceipts[i]); got != want {
			t.Errorf("відмітка %d (місяць %+d): лишається %v, чекали %v", i, m, got, want)
		}
	}
}

// Поповнення резерву з іншої зарплати не забирає місця в подарунка «лише в
// резерв», який ще не прийшов. Доки відкладене зараховувалось йому наперед,
// друга зарплата закривала решту розриву, а подарунок лежав.
func TestRouteKeepsRoomForGiftStillAhead(t *testing.T) {
	ctx := context.Background()
	st := testStore(t)
	must := func(_ int64, err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	// Ціль 60 000, до місяця зібрано 50 000. Перша зарплата дала резерву 6 000.
	for k, v := range map[string]string{"monthly_expenses": "10000", "reserve_target_months": "6", "reserve_fill_share_pct": "40"} {
		if err := st.SetSetting(ctx, k, v); err != nil {
			t.Fatal(err)
		}
	}
	must(st.AddReserveOp(ctx, store.ReserveOp{Date: "2026-11-01", Amount: 5_000_000, Currency: "UAH"}))
	must(st.AddReserveOp(ctx, store.ReserveOp{Date: "2026-12-10", Amount: 600_000, Currency: "UAH"}))
	gift := planFlow(0, "подарунок", "2026-12-28", 4_000)
	gift.Uses = domain.UsePlanReserve
	for _, f := range []store.PlanFlow{planFlow(0, "аванс", "2026-01-10", 30_000), planFlow(0, "зарплата", "2026-01-20", 30_000), gift} {
		must(st.AddPlanFlow(ctx, f))
	}
	doc, err := New(st, slog.New(slog.DiscardHandler)).Route(ctx, time.Date(2026, 12, 17, 12, 0, 0, 0, time.UTC), nil)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]float64{}
	for _, l := range doc.Legs {
		if l.Date < "2027" && l.Reserve != nil {
			got[l.Label] = l.Reserve.AmountUAH.Major()
		}
	}
	if len(got) != 1 || got["подарунок"] != 4_000 {
		t.Errorf("до резерву в грудні %v, чекали лише 4 000 подарунка", got)
	}
}

// Прийшло — це день минув, стоїть відмітка або гроші записано позаплановими.
func TestMonthPlanReserveOnlyCame(t *testing.T) {
	past, ahead, marked := planFlow(1, "минув", "2026-01-10", 1_000), planFlow(2, "попереду", "2026-01-28", 2_000), planFlow(3, "відмічений", "2026-01-29", 4_000)
	past.Uses, ahead.Uses, marked.Uses = domain.UsePlanReserve, domain.UsePlanReserve, domain.UsePlanReserve
	src := &sources{planFlows: []store.PlanFlow{past, ahead, marked}, planReceipts: []store.PlanReceipt{
		{ID: 1, FlowID: 3, Month: "2026-12", Amount: 400_000, Currency: "UAH"},
		{ID: 2, Month: "2026-12", Amount: 800_000, Currency: "UAH", InvestBP: 10000, Uses: domain.UsePlanReserve},
	}}
	p := buildMonthPlan(src, fx.Rates{}, "2026-12-17", 0, 0, "")
	if p.ReserveOnlyUAH.Major() != 15_000 || p.ReserveOnlyCameUAH.Major() != 13_000 {
		t.Errorf("лише в резерв %v, з них прийшло %v; чекали 15 000 і 13 000", p.ReserveOnlyUAH, p.ReserveOnlyCameUAH)
	}
}
