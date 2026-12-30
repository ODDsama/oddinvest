package store

import (
	"context"
	"encoding/json"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	money "github.com/Rhymond/go-money"

	"github.com/ODDsama/oddinvest/internal/domain"
	"github.com/ODDsama/oddinvest/internal/nbu"
)

func TestBackupRoundTrip(t *testing.T) {
	ctx := context.Background()
	st, err := Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	lotID, err := st.AddLot(ctx, domain.Lot{
		ISIN: "UA4000239016", Qty: 3, PricePerBond: money.New(107705, money.UAH),
		Fee: money.New(0, money.UAH), BuyDate: "2026-07-16", Channel: "nord", Note: "перший", IsReserve: true, ReserveSince: "2026-08-01",
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.AddSale(ctx, domain.Sale{
		LotID: lotID, SaleDate: "2026-08-01", Qty: 1,
		CleanPerBond: money.New(101000, money.UAH), Accrued: money.New(500, money.UAH), Note: "частину продав",
	}); err != nil {
		t.Fatal(err)
	}
	if err := st.SetSetting(ctx, "monthly_target_uah", "5000"); err != nil {
		t.Fatal(err)
	}
	if err := st.SetPaymentStatus(ctx, "UA4000239016", "2026-07-22", "received"); err != nil {
		t.Fatal(err)
	}

	dump, err := st.ExportAll(ctx)
	if err != nil {
		t.Fatal(err)
	}

	// катастрофа: чиста база
	st2, err := Open(filepath.Join(t.TempDir(), "t2.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st2.Close()
	if err := st2.ImportAll(ctx, dump); err != nil {
		t.Fatalf("імпорт: %v", err)
	}

	// перевіряємо, що все на місці й звʼязок лот↔продаж уцілів
	lots, _ := st2.ListLots(ctx)
	if len(lots) != 1 || lots[0].ID != lotID || lots[0].Channel != "nord" || !lots[0].IsReserve || lots[0].ReserveSince != "2026-08-01" {
		t.Fatalf("лоти не відновились: %+v", lots)
	}
	sales, _ := st2.ListSales(ctx)
	if len(sales) != 1 || sales[0].LotID != lotID {
		t.Fatalf("продаж або звʼязок з лотом втрачено: %+v", sales)
	}
	if v, _ := st2.GetSetting(ctx, "monthly_target_uah"); v != "5000" {
		t.Fatalf("налаштування не відновились: %q", v)
	}
	ps, _ := st2.PaymentStatuses(ctx)
	if ps["UA4000239016|2026-07-22"] != "received" {
		t.Fatalf("статуси виплат не відновились: %+v", ps)
	}
}

func TestImportWrongSchema(t *testing.T) {
	st, _ := Open(filepath.Join(t.TempDir(), "t.db"))
	defer st.Close()
	if err := st.ImportAll(context.Background(), &Backup{Schema: 999}); err == nil {
		t.Fatal("несумісний бекап мав відхилитись")
	}
}

// Операції фондів мають переживати експорт-імпорт. Без цього бекап був
// неповним, і виявилось би це рівно тоді, коли відновлюватись уже нема з
// чого — тож перевіряємо саме круговий обіг, а не наявність поля.
func TestBackupRoundTripKeepsFundOps(t *testing.T) {
	ctx := context.Background()
	src, err := Open(filepath.Join(t.TempDir(), "src.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer src.Close()
	ops := []domain.FundOp{
		{Date: "2025-09-04", Fund: "Inzhur REIT", Kind: domain.FundBuy, Qty: 1943,
			Amount: 1943000, Currency: "UAH", Broker: "inzhur", Note: "виписка"},
		{Date: "2026-07-10", Fund: "Inzhur REIT", Kind: domain.FundDividend,
			Amount: 1662, Tax: 233, Currency: "UAH", Broker: "inzhur"},
		{Date: "2026-07-20", Fund: "Inzhur REIT", Kind: domain.FundSell, Qty: 64,
			Amount: 70960, Tax: 158, Currency: "UAH", Broker: "inzhur"},
	}
	for _, op := range ops {
		if _, err := src.AddFundOp(ctx, op); err != nil {
			t.Fatal(err)
		}
	}
	b, err := src.ExportAll(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(b.FundOps) != len(ops) {
		t.Fatalf("експорт мав узяти %d операцій, маємо %d", len(ops), len(b.FundOps))
	}

	dst, err := Open(filepath.Join(t.TempDir(), "dst.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer dst.Close()
	if err := dst.ImportAll(ctx, b); err != nil {
		t.Fatal(err)
	}
	got, err := dst.ListFundOps(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != len(ops) {
		t.Fatalf("після відновлення %d операцій замість %d", len(got), len(ops))
	}
	// Податок і кількість — найлегше загубити при переносі, тож звіряємо їх.
	for i, op := range ops {
		if got[i].Fund != op.Fund || got[i].Kind != op.Kind || got[i].Qty != op.Qty ||
			got[i].Amount != op.Amount || got[i].Tax != op.Tax || got[i].Broker != op.Broker {
			t.Errorf("операція %d поїхала: %+v vs %+v", i, got[i], op)
		}
	}
}

func TestBackupRoundTripKeepsTermDeposits(t *testing.T) {
	ctx := context.Background()
	src, err := Open(filepath.Join(t.TempDir(), "src.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer src.Close()
	want := domain.Deposit{
		Bank: "ПРУТ", Currency: "UAH", Principal: 10000000, RateBP: 1650,
		OpenDate: "2026-01-15", MaturityDate: "2027-01-15",
		Payout: domain.PayoutMonthly, Capitalized: false, TaxBP: 1950, Note: "піврічний",
	}
	if _, err := src.AddTermDeposit(ctx, want); err != nil {
		t.Fatal(err)
	}
	b, err := src.ExportAll(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(b.TermDeposits) != 1 {
		t.Fatalf("експорт мав узяти 1 вклад, маємо %d", len(b.TermDeposits))
	}

	dst, err := Open(filepath.Join(t.TempDir(), "dst.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer dst.Close()
	if err := dst.ImportAll(ctx, b); err != nil {
		t.Fatal(err)
	}
	got, err := dst.ListTermDeposits(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 {
		t.Fatalf("після відновлення %d вкладів замість 1", len(got))
	}
	g := got[0]
	// Ставка, податок, строк, режим виплат — усе, що визначає гроші.
	if g.Bank != want.Bank || g.Principal != want.Principal || g.RateBP != want.RateBP ||
		g.TaxBP != want.TaxBP || g.Payout != want.Payout ||
		g.OpenDate != want.OpenDate || g.MaturityDate != want.MaturityDate {
		t.Errorf("вклад поїхав: %+v vs %+v", g, want)
	}
}

func TestBackupRoundTripKeepsPlanFlows(t *testing.T) {
	ctx := context.Background()
	src, err := Open(filepath.Join(t.TempDir(), "src.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer src.Close()
	// Валюта, індексація, обмежене вікно й частка в портфель — усе, чого не
	// вивести нізвідки, якщо бекап потоку не забрав.
	want := PlanFlow{
		Name: "Зарплата", Kind: "income", Amount: 50000, Currency: "USD",
		Cadence: "month", FromDate: "2026-09-01", UntilDate: "2028-09-01",
		GrowthBP: 1000, InvestBP: 4000, Note: "нетто",
	}
	if _, err := src.AddPlanFlow(ctx, want); err != nil {
		t.Fatal(err)
	}
	b, err := src.ExportAll(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(b.PlanFlows) != 1 {
		t.Fatalf("експорт мав узяти 1 потік, маємо %d", len(b.PlanFlows))
	}

	dst, err := Open(filepath.Join(t.TempDir(), "dst.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer dst.Close()
	if err := dst.ImportAll(ctx, b); err != nil {
		t.Fatal(err)
	}
	got, err := dst.ListPlanFlows(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 {
		t.Fatalf("після відновлення %d потоків замість 1", len(got))
	}
	g := got[0]
	if g.Name != want.Name || g.Kind != want.Kind || g.Amount != want.Amount ||
		g.Currency != want.Currency || g.Cadence != want.Cadence ||
		g.FromDate != want.FromDate || g.UntilDate != want.UntilDate ||
		g.GrowthBP != want.GrowthBP || g.InvestBP != want.InvestBP || g.Note != want.Note {
		t.Errorf("потік поїхав: %+v vs %+v", g, want)
	}
}

// Бекап дій стереже сентинел -1. Нуль тут ЛЕГАЛЬНА задана частка («долара
// не лишається зовсім»), і сплутати його з «не задано» означає мовчки
// змінити сенс дії — єдине поле плану, яке можна зіпсувати непомітно.
func TestBackupRoundTripKeepsPlanActions(t *testing.T) {
	ctx := context.Background()
	src, err := Open(filepath.Join(t.TempDir(), "src.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer src.Close()
	shares := PlanAction{
		Date: "2027-01-01", Type: "set_shares", USDBP: 0, EURBP: -1, Note: "виходимо з долара",
	}
	lock := PlanAction{
		Date: "2026-12-01", Type: "lock", USDBP: -1, EURBP: -1,
		Amount: 5000000, Currency: "UAH", RateBP: 2500, Months: 0, Name: "MilTech",
	}
	for _, a := range []PlanAction{shares, lock} {
		if _, err := src.AddPlanAction(ctx, a); err != nil {
			t.Fatal(err)
		}
	}
	b, err := src.ExportAll(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(b.PlanActions) != 2 {
		t.Fatalf("експорт мав узяти 2 дії, маємо %d", len(b.PlanActions))
	}
	// Сентинел мусить пережити ще й JSON: omitempty на int64 з'їв би нуль
	// саме тут, а не в SQL.
	raw, err := json.Marshal(b)
	if err != nil {
		t.Fatal(err)
	}
	var back Backup
	if err := json.Unmarshal(raw, &back); err != nil {
		t.Fatal(err)
	}

	dst, err := Open(filepath.Join(t.TempDir(), "dst.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer dst.Close()
	if err := dst.ImportAll(ctx, &back); err != nil {
		t.Fatal(err)
	}
	got, err := dst.ListPlanActions(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 {
		t.Fatalf("після відновлення %d дій замість 2", len(got))
	}
	byType := map[string]PlanAction{}
	for _, a := range got {
		byType[a.Type] = a
	}
	if s := byType["set_shares"]; s.USDBP != 0 || s.EURBP != -1 {
		t.Errorf("частки поїхали: USDBP=%d (хотіли 0), EURBP=%d (хотіли -1)", s.USDBP, s.EURBP)
	}
	l := byType["lock"]
	if l.Amount != lock.Amount || l.RateBP != lock.RateBP || l.Months != 0 || l.Name != lock.Name {
		t.Errorf("замок поїхав: %+v vs %+v", l, lock)
	}
}

func TestBackupRoundTripKeepsDepositTopups(t *testing.T) {
	ctx := context.Background()
	src, err := Open(filepath.Join(t.TempDir(), "src.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer src.Close()
	depID, err := src.AddTermDeposit(ctx, domain.Deposit{
		Bank: "ПРУТ", Currency: "UAH", Principal: 10000000, RateBP: 1600,
		OpenDate: "2026-01-15", MaturityDate: "2027-01-15", Payout: domain.PayoutEnd, TaxBP: 1950,
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range []string{"2026-02-15", "2026-03-15"} {
		if _, err := src.AddDepositTopup(ctx, domain.DepositTopup{
			DepositID: depID, Date: domain.Date(d), Amount: 10000000,
		}); err != nil {
			t.Fatal(err)
		}
	}
	b, err := src.ExportAll(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(b.DepositTopups) != 2 {
		t.Fatalf("експорт мав узяти 2 поповнення, маємо %d", len(b.DepositTopups))
	}

	dst, err := Open(filepath.Join(t.TempDir(), "dst.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer dst.Close()
	if err := dst.ImportAll(ctx, b); err != nil {
		t.Fatal(err)
	}
	deps, err := dst.ListTermDeposits(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(deps) != 1 || len(deps[0].Topups) != 2 {
		t.Fatalf("після відновлення очікували вклад із 2 поповненнями, маємо %+v", deps)
	}
	// Накопичене тіло = 100к + 100к + 100к = 300к.
	if bal := deps[0].BalanceAt("2026-12-01"); bal != 30000000 {
		t.Errorf("накопичене тіло після відновлення: маємо %d, хочемо 30000000", bal)
	}
}

// Довідник фондів мусить пережити круговий обіг у КОЖНОМУ полі.
//
// Це не гіпотетика. Доти бекап довідника не ніс зовсім, і фонд
// відновлювався побічним ефектом — заводився з назви й валюти першої-ліпшої
// операції. Усе, чого з операцій не вивести, мовчки ставало нулем, і на
// копії бойових даних це виглядало так: у фонду з обіцянкою 9.5% USD
// yield_basis падав з «обіцяно фондом» на «дивіденди після податку», з
// календаря зникали всі 12 оцінених виплат разом із next_payout, а
// income_monthly_now просідав зі 128.40 до 94.00 ₴/міс. Числа лишались
// правдоподібними — тому відновлення й мовчало.
//
// Обіг іде ЧЕРЕЗ JSON навмисно: у пам'яті поле без json-тегу переживе
// ExportAll→ImportAll і загубиться рівно там, де бекап і живе, — у файлі.
func TestBackupRoundTripKeepsFundCatalog(t *testing.T) {
	ctx := context.Background()
	src := openTest(t)

	// Окремого «створити фонд» немає: фонд заводить перша операція, а
	// довідник дописує те, чого з неї не вивести.
	if _, err := src.AddFundOp(ctx, domain.FundOp{
		Date: "2025-09-04", Fund: "Inzhur REIT", Kind: domain.FundBuy,
		Qty: 1943, Amount: 1943000, Currency: money.UAH, Broker: "inzhur",
	}); err != nil {
		t.Fatal(err)
	}
	funds, err := src.ListFunds(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(funds) != 1 {
		t.Fatalf("операція мала завести один фонд, маємо %d", len(funds))
	}
	// Обіцянка в ЧУЖІЙ валюті: сертифікат гривневий, обіцянка доларова —
	// саме та пара, через яку валюту обіцянки й винесли в окреме поле.
	want := funds[0]
	want.Name = "REIT" // назву з виписки лишає саме перейменування
	want.Currency = money.UAH
	want.ExpectedYieldBP = 950
	want.ExpectedYieldCur = money.USD
	want.PayoutDay = 10
	// Рядок навмисно НЕМОЖЛИВИЙ: накопичувальний фонд із днем виплати не
	// буває. Тест питає не «чи має сенс такий фонд», а «чи донесе бекап
	// кожне поле», і одна позиція з усіма заповненими одразу перевіряє це
	// коротше, ніж три правдоподібні.
	want.Kind = FundAccumulating
	want.CloseDate = "2029-07-26"
	want.BuyUntil = "2026-12-31"
	want.IncomeTaxBP = 1400
	want.ExitTaxBP = 2300
	want.YieldSimpleYears = 3
	if err := src.MarkStatementBroker(ctx, "inzhur"); err != nil {
		t.Fatal(err)
	}
	if err := src.RenameFund(ctx, want.ID, want); err != nil {
		t.Fatal(err)
	}
	want.ImportName = "Inzhur REIT"
	// Нульове поле тест «зберегти» не може: нуль після відновлення і є те,
	// що ми ловимо. Тож нова колонка довідника валить перевірку доти, доки
	// їй не припишуть тут помітного значення.
	wv := reflect.ValueOf(want)
	for i := 0; i < wv.NumField(); i++ {
		if wv.Field(i).IsZero() {
			t.Fatalf("поле %s лишилось нульовим — дай йому помітне значення, "+
				"інакше тест не побачить, що бекап його губить", wv.Type().Field(i).Name)
		}
	}

	dump, err := src.ExportAll(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(dump.Funds) != 1 {
		t.Fatalf("експорт мав узяти довідник з одного фонду, маємо %d", len(dump.Funds))
	}
	raw, err := json.Marshal(dump)
	if err != nil {
		t.Fatal(err)
	}
	var onDisk Backup
	if err := json.Unmarshal(raw, &onDisk); err != nil {
		t.Fatal(err)
	}

	// катастрофа: чиста база
	dst := openTest(t)
	if err := dst.ImportAll(ctx, &onDisk); err != nil {
		t.Fatalf("імпорт: %v", err)
	}
	got, err := dst.ListFunds(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 {
		t.Fatalf("після відновлення %d фондів замість 1", len(got))
	}
	gv := reflect.ValueOf(got[0])
	for i := 0; i < wv.NumField(); i++ {
		// id не переносимо навмисно: бекап тримається НАЗВ, і саме тому
		// формат пережив нормалізацію (див. ExportAll).
		if name := wv.Type().Field(i).Name; name == "ID" {
			continue
		}
		if !reflect.DeepEqual(gv.Field(i).Interface(), wv.Field(i).Interface()) {
			t.Errorf("бекап загубив поле %s: %v замість %v",
				wv.Type().Field(i).Name, gv.Field(i).Interface(), wv.Field(i).Interface())
		}
	}
	// І операція мусить лишитись причепленою до того самого фонду, а не до
	// другого з тією ж назвою: заселення довідника наперед не має плодити дублів.
	ops, err := dst.ListFundOps(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(ops) != 1 || ops[0].Fund != want.Name {
		t.Fatalf("операція відчепилась від фонду: %+v", ops)
	}
}

// Брокер, заведений наперед і ще не вжитий у жодному записі, не згадується
// в операціях — з самих назв в операціях його не відновити, і відновлення
// губило його разом із випадайкою, до якої людина звикла.
func TestBackupRoundTripKeepsUnusedBroker(t *testing.T) {
	ctx := context.Background()
	src := openTest(t)
	if _, err := src.AddBroker(ctx, "ПРУТ"); err != nil {
		t.Fatal(err)
	}
	dump, err := src.ExportAll(ctx)
	if err != nil {
		t.Fatal(err)
	}

	dst := openTest(t)
	if err := dst.ImportAll(ctx, dump); err != nil {
		t.Fatal(err)
	}
	got, err := dst.ListBrokers(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].Name != "ПРУТ" {
		t.Fatalf("невживаний брокер не пережив відновлення: %+v", got)
	}
}

// Схема бекапу росте АДИТИВНО: дамп, зроблений до появи поля, мусить
// читатись без помилки й відновлюватись рівно тим шляхом, що й доти.
//
// Тут це важить окремо: довідники — не просто нові поля, вони змінюють
// ПОРЯДОК заселення при імпорті. Старий дамп їх не має, обидва цикли не
// виконуються, і фонд із брокером, як і раніше, заводяться з назв в
// операціях.
func TestImportBackupWithoutDirectories(t *testing.T) {
	const old = `{
	  "schema": 1,
	  "app": "oddinvest",
	  "exported_at": "2026-07-01T00:00:00Z",
	  "lots": [],
	  "sales": [],
	  "deposits": [],
	  "conversions": [],
	  "fund_ops": [
	    {"id": 1, "date": "2025-09-04", "fund": "Inzhur REIT", "kind": "buy",
	     "qty": 1943, "amount": 1943000, "tax": 0, "currency": "UAH",
	     "broker": "inzhur", "note": ""}
	  ],
	  "settings": {"monthly_target_uah": "5000"},
	  "payment_status": [],
	  "snapshots": []
	}`
	var b Backup
	if err := json.Unmarshal([]byte(old), &b); err != nil {
		t.Fatalf("старий дамп мусить читатись: %v", err)
	}
	if b.Funds != nil || b.Brokers != nil {
		t.Fatalf("довідники мали лишитись порожніми: %+v / %+v", b.Funds, b.Brokers)
	}

	ctx := context.Background()
	st := openTest(t)
	if err := st.ImportAll(ctx, &b); err != nil {
		t.Fatalf("відновлення старого дампу: %v", err)
	}
	funds, err := st.ListFunds(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(funds) != 1 || funds[0].Name != "Inzhur REIT" || funds[0].Currency != money.UAH {
		t.Fatalf("фонд мав завестись з операції: %+v", funds)
	}
	brokers, err := st.ListBrokers(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(brokers) != 1 || brokers[0].Name != "inzhur" {
		t.Fatalf("брокер мав завестись з операції: %+v", brokers)
	}
}

// Журнал ревізій переживає бекап.
//
// Без нього відновлення тихо стирало б історію правок — і план за минулий
// місяць знову почав би виводитись із теперішньої таблиці, тобто минуле
// знову стало б переписуваним. Тест перевіряє й те, що ревізії ВИДАЛЕНОГО
// потоку не зникають: саме вони відрізняють «видалили» від «не було».
func TestBackupRoundTripKeepsPlanFlowRevisions(t *testing.T) {
	ctx := context.Background()
	src, err := Open(filepath.Join(t.TempDir(), "src.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer src.Close()

	id, err := src.AddPlanFlow(ctx, PlanFlow{
		Name: "Зарплата", Kind: "income", Amount: 4_000_000, Currency: "UAH",
		Cadence: "month", FromDate: "2026-01-17", InvestBP: 10000,
	})
	if err != nil {
		t.Fatal(err)
	}
	flows, _ := src.ListPlanFlows(ctx)
	flows[0].Amount = 4_500_000
	if err := src.UpdatePlanFlow(ctx, flows[0]); err != nil {
		t.Fatal(err)
	}
	// Другий потік — заведений і видалений: його ревізії теж мусять доїхати.
	gone, err := src.AddPlanFlow(ctx, PlanFlow{
		Name: "Підробіток", Kind: "income", Amount: 1_000_000, Currency: "UAH",
		Cadence: "month", FromDate: "2026-02-01", InvestBP: 10000,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := src.DeletePlanFlow(ctx, gone); err != nil {
		t.Fatal(err)
	}

	b, err := src.ExportAll(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(b.PlanFlowRevisions) != 4 {
		t.Fatalf("експорт мав узяти 4 ревізії, маємо %d", len(b.PlanFlowRevisions))
	}

	dst, err := Open(filepath.Join(t.TempDir(), "dst.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer dst.Close()
	if err := dst.ImportAll(ctx, b); err != nil {
		t.Fatal(err)
	}
	got, err := dst.ListPlanFlowRevisions(ctx, time.Time{})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 4 {
		t.Fatalf("після відновлення %d ревізій замість 4: %+v", len(got), got)
	}
	// Сума ДО правки мусить лишитись читаною — це і є та історія, яку
	// журнал зберігає.
	if got[0].Op != "create" || got[0].Flow.Amount != 4_000_000 || got[0].FlowID != id {
		t.Errorf("перша ревізія поїхала: %+v", got[0])
	}
	if got[3].Op != "delete" || got[3].Flow.Name != "Підробіток" {
		t.Errorf("ревізія видалення поїхала: %+v", got[3])
	}
	if got[0].ChangedAt.IsZero() {
		t.Error("час ревізії не пережив бекап")
	}
}

// Відмітки надходжень мусять пережити відновлення, і НУЛЬ серед них —
// найважливіший рядок: він означає «зарплати не було». Загубивши його,
// restore перетворив би записаний факт на невідмічений місяць, а прогноз
// тихо повернувся б до рівного плану — числа лишились би правдоподібними
// й неправильними.
func TestBackupRoundTripKeepsPlanReceipts(t *testing.T) {
	ctx := context.Background()
	src, err := Open(filepath.Join(t.TempDir(), "src.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer src.Close()

	flow, err := src.AddPlanFlow(ctx, PlanFlow{
		Name: "Зарплата", Kind: "income", Amount: 3_200_000, Currency: "UAH",
		Cadence: "month", FromDate: "2026-01-17", InvestBP: 4000,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := src.AddPlanReceipt(ctx, PlanReceipt{
		FlowID: flow, Month: "2026-05", Name: "Зарплата", Amount: 0,
		Currency: "UAH", InvestBP: 10000, Note: "відпускні прийшли наперед",
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := src.AddPlanReceipt(ctx, PlanReceipt{
		FlowID: 0, Month: "2026-04", Name: "Премія", Amount: 1_500_000,
		Currency: "UAH", InvestBP: 5000,
	}); err != nil {
		t.Fatal(err)
	}

	b, err := src.ExportAll(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(b.PlanReceipts) != 2 {
		t.Fatalf("експорт мав узяти 2 відмітки, маємо %d", len(b.PlanReceipts))
	}

	dst, err := Open(filepath.Join(t.TempDir(), "dst.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer dst.Close()
	if err := dst.ImportAll(ctx, b); err != nil {
		t.Fatal(err)
	}
	got, err := dst.ListPlanReceipts(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 {
		t.Fatalf("після відновлення %d відміток замість 2: %+v", len(got), got)
	}
	// Порядок — за місяцем: квітнева премія попереду травневого нуля.
	if got[0].Name != "Премія" || got[0].Amount != 1_500_000 || got[0].InvestBP != 5000 {
		t.Errorf("позапланова відмітка поїхала: %+v", got[0])
	}
	if got[1].FlowID != flow || got[1].Amount != 0 ||
		got[1].Note != "відпускні прийшли наперед" {
		t.Errorf("нульова відмітка поїхала: %+v", got[1])
	}
}

// НПФ: рахунок, внески й вклеєна руками історія ЧВОПА мусять переїхати
// цілими.
//
// Найдорожча втрата з усіх, які тут можливі. Рахунок не відновлюється з
// журналу навіть частково: у npf_ops немає ні назви фонду, ні ЧВОПА, ні
// дати доступу — лише id, сума й одиниці. А npf_nav не відновлюється
// нізвідки взагалі: це опублікована фондом історія за багато років,
// вклеєна руками, і другого її джерела в застосунку немає.
func TestBackupRoundTripKeepsNPF(t *testing.T) {
	ctx := context.Background()
	src := openTest(t)

	// Усі поля заповнені навмисно, зокрема й ті, що разом не конче
	// осмислені: тест питає не «чи буває такий фонд», а «чи донесе бекап
	// кожне поле».
	want := domain.NPFAccount{
		Name: "Дивокрай", Administrator: "ЦПО", Currency: money.UAH,
		Nav: 3_472_156, NavDate: "2026-06-30",
		ExpectedYieldBP: 1500, YieldSimpleYears: 3,
		AccessDate: "2051-04-01", IncomeTaxBP: 1380,
		ContribDay: 5,
		// Строк і періодичність НЕтипові навмисно: 10 років і «month» — це
		// значення за замовчуванням, і на них тест не побачив би, що поле
		// губиться, бо сховище підставило б їх заново.
		PayoutYears: 15, PayoutFreq: "quarter",
		Note: "ICU",
	}
	id, err := src.AddNPFAccount(ctx, want)
	if err != nil {
		t.Fatal(err)
	}
	want.ID = id

	// Нульове поле тест «зберегти» не може: нуль після відновлення і є те,
	// що ми ловимо. Нова колонка рахунку валить перевірку доти, доки їй не
	// припишуть помітного значення.
	wv := reflect.ValueOf(want)
	for i := 0; i < wv.NumField(); i++ {
		if wv.Field(i).IsZero() {
			t.Fatalf("поле %s лишилось нульовим — дай йому помітне значення, "+
				"інакше тест не побачить, що бекап його губить", wv.Type().Field(i).Name)
		}
	}

	if _, err := src.AddNPFOp(ctx, domain.NPFOp{
		NPFID: id, Date: "2026-07-05", Units: 288_005_492, Amount: 100_000,
		Broker: "ПРУТ", Note: "перший внесок",
	}); err != nil {
		t.Fatal(err)
	}
	// Історія до першого внеску — саме те, чого не відновити нізвідки.
	if _, err := src.AddNPFNavPoints(ctx, id, []domain.NPFNav{
		{Date: "2020-01-01", Nav: 1_500_000},
		{Date: "2023-01-01", Nav: 2_400_000},
	}); err != nil {
		t.Fatal(err)
	}

	dump, err := src.ExportAll(ctx)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(dump)
	if err != nil {
		t.Fatal(err)
	}
	var onDisk Backup
	if err := json.Unmarshal(raw, &onDisk); err != nil {
		t.Fatal(err)
	}

	// катастрофа: чиста база
	dst := openTest(t)
	if err := dst.ImportAll(ctx, &onDisk); err != nil {
		t.Fatalf("імпорт: %v", err)
	}
	got, err := dst.ListNPFAccounts(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 {
		t.Fatalf("після відновлення %d рахунків замість 1", len(got))
	}
	gv := reflect.ValueOf(got[0])
	for i := 0; i < wv.NumField(); i++ {
		if !reflect.DeepEqual(gv.Field(i).Interface(), wv.Field(i).Interface()) {
			t.Errorf("бекап загубив поле %s: %v замість %v",
				wv.Type().Field(i).Name, gv.Field(i).Interface(), wv.Field(i).Interface())
		}
	}

	ops, err := dst.ListNPFOps(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(ops) != 1 {
		t.Fatalf("після відновлення %d внесків замість 1", len(ops))
	}
	// Одиниці — окремо й прицільно: без них позиція перетворюється на суму
	// без вартості, а ЧВОПА на дату внеску не вивести.
	if ops[0].Units != 288_005_492 || ops[0].Amount != 100_000 {
		t.Errorf("внесок поїхав: %+v", ops[0])
	}
	if ops[0].NPFID != got[0].ID {
		t.Errorf("внесок відчепився від рахунку: npf_id=%d, рахунок %d",
			ops[0].NPFID, got[0].ID)
	}
	if ops[0].Broker != "ПРУТ" {
		t.Errorf("рахунок списання загубився: %q", ops[0].Broker)
	}

	navs, err := dst.ListNPFNav(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(navs) != 2 {
		t.Fatalf("після відновлення %d точок ЧВОПА замість 2: %+v", len(navs), navs)
	}
	if navs[0].Date != "2020-01-01" || navs[0].Nav != 1_500_000 {
		t.Errorf("найраніша точка ЧВОПА поїхала: %+v", navs[0])
	}
	if navs[0].NPFID != got[0].ID {
		t.Errorf("точка ЧВОПА відчепилась від рахунку: %+v", navs[0])
	}
}

// Внесок робить npf_ops.broker_id посиланням на brokers, і саме через це
// npf_ops мусить стояти в переліку очищення ImportAll. Забути його там —
// це не «дублікати після відновлення», а повна відмова на FK.
//
// Рівно те, що вже сталося з вкладами; тест стоїть, щоб не сталося втретє.
func TestImportSurvivesNPFReferencingBroker(t *testing.T) {
	ctx := context.Background()
	src := openTest(t)
	id, err := src.AddNPFAccount(ctx, domain.NPFAccount{
		Name: "Дивокрай", Currency: money.UAH, Nav: 3_000_000, NavDate: "2026-01-01",
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := src.AddNPFOp(ctx, domain.NPFOp{
		NPFID: id, Date: "2026-07-05", Units: 1_000_000, Amount: 100_000, Broker: "ПРУТ",
	}); err != nil {
		t.Fatal(err)
	}
	dump, err := src.ExportAll(ctx)
	if err != nil {
		t.Fatal(err)
	}
	// Відновлення В ТУ САМУ базу: тут і спрацював би FK, бо brokers уже
	// заселені й на них уже посилається внесок.
	if err := src.ImportAll(ctx, dump); err != nil {
		t.Fatalf("повторний імпорт у ту саму базу впав: %v", err)
	}
	ops, err := src.ListNPFOps(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(ops) != 1 {
		t.Errorf("після повторного імпорту %d внесків замість 1", len(ops))
	}
}

// Борги: картка, привʼязана до неї розстрочка, рухи та звірки мусять
// переїхати цілими — і пережити ПОВТОРНЕ відновлення.
//
// Повторне тут не зайва обережність, а перевірка єдиного місця, де в базі
// зʼявився FK таблиці на саму себе. DELETE FROM debts видаляє рядки в
// порядку rowid, тобто картку раніше за її розстрочку, і без окремого
// UPDATE card_id=NULL перед очищенням відновлення падало б у будь-кого,
// хто має бодай одну карткову розстрочку. Рівно те, що вже сталося з
// вкладами й НПФ, коли їх забули в переліку.
func TestBackupRoundTripKeepsDebts(t *testing.T) {
	ctx := context.Background()
	src, err := Open(filepath.Join(t.TempDir(), "src.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer src.Close()

	card, err := src.AddDebt(ctx, domain.Debt{
		Name: "Моя кредитка", Kind: domain.DebtCard, Currency: "UAH",
		LimitAmount: 200_000_00, StatementDay: 30, APRBp: 4788,
		APROverdueBp: 6200, MinPaymentBp: 300, LateFee: 100_00,
		OpenedDate: "2024-05-01", ExitBy: "2026-11-30",
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := src.AddDebt(ctx, domain.Debt{
		Name: "Холодильник", Kind: domain.DebtInstallment, Currency: "UAH",
		CardID: card, Principal: 30_000_00, PaymentsTotal: 9,
		FirstPaymentDate: "2026-09-30", FeeMonthBp: 199,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := src.AddDebtOp(ctx, domain.DebtOp{
		DebtID: card, Date: "2026-08-05", Kind: domain.DebtOpPayment, Amount: 40_000_00,
		Note: "зарплата",
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := src.AddDebtMark(ctx, domain.DebtMark{
		DebtID: card, Date: "2026-08-30", Balance: -3_000_00,
		StatementDue: 18_400_00, NonGrace: 5_000_00,
	}); err != nil {
		t.Fatal(err)
	}

	b, err := src.ExportAll(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(b.Debts) != 2 || len(b.DebtOps) != 1 || len(b.DebtMarks) != 1 {
		t.Fatalf("експорт узяв %d боргів, %d рухів, %d звірок",
			len(b.Debts), len(b.DebtOps), len(b.DebtMarks))
	}

	dst, err := Open(filepath.Join(t.TempDir(), "dst.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer dst.Close()
	if err := dst.ImportAll(ctx, b); err != nil {
		t.Fatal(err)
	}
	// І ВДРУГЕ — саме тут ловиться FK на саму себе.
	if err := dst.ImportAll(ctx, b); err != nil {
		t.Fatalf("повторне відновлення боргів: %v", err)
	}

	got, err := dst.ListDebts(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 {
		t.Fatalf("після відновлення %d боргів замість 2: %+v", len(got), got)
	}
	if got[0].APROverdueBp != 6200 || got[0].StatementDay != 30 ||
		got[0].LateFee != 100_00 {
		t.Errorf("умови картки поїхали: %+v", got[0])
	}
	// Ціль виходу — теж умова, і теж невідновна: дату, до якої людина
	// вирішила вийти з ліміту, не вивести ні з чого.
	if got[0].ExitBy != "2026-11-30" {
		t.Errorf("ціль виходу не пережила відновлення: %q", got[0].ExitBy)
	}
	if got[1].CardID != got[0].ID || got[1].FeeMonthBp != 199 {
		t.Errorf("привʼязка розстрочки до картки не пережила відновлення: %+v", got[1])
	}
	marks, err := dst.ListDebtMarks(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(marks) != 1 || marks[0].Balance != -3_000_00 ||
		marks[0].StatementDue != 18_400_00 || marks[0].NonGrace != 5_000_00 {
		t.Errorf("звірка поїхала: %+v", marks)
	}
	ops, err := dst.ListDebtOps(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(ops) != 1 || ops[0].Kind != domain.DebtOpPayment || ops[0].Amount != 40_000_00 {
		t.Errorf("рух боргу поїхав: %+v", ops)
	}
}

// Планова витрата невідновна нізвідки, тож бекап мусить нести її повністю
// — разом із контуром і відміткою «сплачено». Втратити тут легко саме їх:
// вставка перелічує колонки руками, і зайва кома розсунула б значення на
// одну позицію мовчки.
//
// ПОРОЖНЯ paid_date перевіряється нарівні з непорожньою: вона означає «ще
// винна», і якби відновлення підставило на її місце сьогоднішню дату,
// витрата тихо зникла б з усіх розрахунків.
func TestBackupRoundTripPlanExpenses(t *testing.T) {
	ctx := context.Background()
	src, err := Open(filepath.Join(t.TempDir(), "src.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer src.Close()
	want := []domain.PlanExpense{
		{Name: "Страховка", Amount: 12_000_00, Currency: "UAH", DueDate: "2026-10-14",
			PaidFrom: domain.PaidFromPlan, Place: "ПРУТ", Note: "щорічна"},
		{Name: "Котел", Amount: 30_000_00, Currency: "UAH", DueDate: "2026-11-15",
			PaidFrom: domain.PaidFromCard, PaidDate: "2026-11-14"},
	}
	for _, e := range want {
		if _, err := src.AddPlanExpense(ctx, e); err != nil {
			t.Fatal(err)
		}
	}
	b, err := src.ExportAll(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(b.PlanExpenses) != len(want) {
		t.Fatalf("експорт узяв %d витрат замість %d", len(b.PlanExpenses), len(want))
	}

	dst, err := Open(filepath.Join(t.TempDir(), "dst.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer dst.Close()
	if err := dst.ImportAll(ctx, b); err != nil {
		t.Fatal(err)
	}
	got, err := dst.ListPlanExpenses(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != len(want) {
		t.Fatalf("після відновлення %d витрат замість %d", len(got), len(want))
	}
	for i, e := range want {
		if got[i].Name != e.Name || got[i].Amount != e.Amount ||
			got[i].Currency != e.Currency || got[i].DueDate != e.DueDate ||
			got[i].PaidFrom != e.PaidFrom || got[i].PaidDate != e.PaidDate ||
			got[i].Place != e.Place || got[i].Note != e.Note {
			t.Errorf("витрата %d поїхала: %+v vs %+v", i, got[i], e)
		}
	}
}

// Приховані рядки переживають відновлення, і це рішення, а не побічний
// ефект: сусідній nav_order із бекапу свідомо виключений як «вподобання
// цієї машини». Різниця в тому, про що вподобання — довід повністю в шапці
// поля Backup.HiddenRows.
//
// Друга половина тесту — про те, що позначка НЕ додається до наявної, а
// заміняє її разом із рештою даних: ImportAll заявлений як «ЗАМІНЮЄ всі
// користувацькі дані», і рядок, прихований у приймачі до відновлення, не
// має пережити чужий дамп.
func TestBackupRoundTripKeepsHiddenRows(t *testing.T) {
	ctx := context.Background()
	src := openTest(t)
	if err := src.SetHiddenRows(ctx, []string{"fund:Inzhur Ocean", "npf:ВПФ Дивокрай"}); err != nil {
		t.Fatal(err)
	}
	dump, err := src.ExportAll(ctx)
	if err != nil {
		t.Fatal(err)
	}

	dst := openTest(t)
	if err := dst.SetHiddenRows(ctx, []string{"goal:7"}); err != nil {
		t.Fatal(err)
	}
	if err := dst.ImportAll(ctx, dump); err != nil {
		t.Fatal(err)
	}
	got, err := dst.HiddenRows(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(got, ",") != "fund:Inzhur Ocean,npf:ВПФ Дивокрай" {
		t.Fatalf("приховані рядки після відновлення: %v", got)
	}
}

// Папір без спреду відмічає людина — відновлення поверне його з бекапу або
// не поверне ніхто. Чужа відмітка в цілі при цьому витирається.
func TestBackupRoundTripKeepsBuybackOffers(t *testing.T) {
	ctx := context.Background()
	src, dst := openTest(t), openTest(t)
	if _, err := src.AddBuybackOffer(ctx, BuybackOffer{Broker: "inzhur", ISIN: "ua4000238976"}); err != nil {
		t.Fatal(err)
	}
	if _, err := dst.AddBuybackOffer(ctx, BuybackOffer{Broker: "nord", ISIN: "UA4000239081"}); err != nil {
		t.Fatal(err)
	}
	dump, err := src.ExportAll(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err := dst.ImportAll(ctx, dump); err != nil {
		t.Fatal(err)
	}
	got, err := dst.ListBuybackOffers(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].Broker != "inzhur" || got[0].ISIN != "UA4000238976" {
		t.Fatalf("папери без спреду після відновлення: %+v", got)
	}
}

// Мить відмітки мусить пережити бекап: без неї відновлена база читала б
// надходження, відмічене раніше свого дня, уже за пізнішою ревізією потоку.
func TestBackupRoundTripKeepsReceiptMarkedAt(t *testing.T) {
	ctx := context.Background()
	src, err := Open(filepath.Join(t.TempDir(), "src.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer src.Close()
	at := time.Date(2026, 11, 24, 12, 0, 0, 0, time.UTC)
	if _, err := src.AddPlanReceipt(ctx, PlanReceipt{
		Month: "2026-11", Name: "Премія", Amount: 600_000, Currency: "UAH",
		InvestBP: 10000, MarkedAt: at,
	}); err != nil {
		t.Fatal(err)
	}
	b, err := src.ExportAll(ctx)
	if err != nil {
		t.Fatal(err)
	}

	dst, err := Open(filepath.Join(t.TempDir(), "dst.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer dst.Close()
	if err := dst.ImportAll(ctx, b); err != nil {
		t.Fatal(err)
	}
	got, err := dst.ListPlanReceipts(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || !got[0].MarkedAt.Equal(at) {
		t.Fatalf("після відновлення мить відмітки загубилась: %+v", got)
	}
}

// Погашений папір НБУ зі свого довідника прибирає, тож на новій машині його
// лот лишався без номіналу й графіка: рік, податки й темп рахувались без уже
// отриманих виплат. Бекап везе папери з лотів із собою, а відновлення лише
// доповнює ними довідник — те, що НБУ ще віддає, за НБУ й лишається.
func TestBackupCarriesBondsOfLots(t *testing.T) {
	ctx := context.Background()
	at := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	const matured, live, bare, foreign = "UA4000000001", "UA4000000002", "UA4000000003", "UA4000000004"
	sec := func(isin string, maturity domain.Date, coupon int64) nbu.Security {
		return nbu.Security{
			Bond: domain.Bond{ISIN: isin, Nominal: money.New(100_000, money.UAH),
				RateBP: 1600, Maturity: maturity, Descr: "ОВДП"},
			Payments: []domain.Payment{
				{ISIN: isin, PayDate: maturity.AddDays(-182), Type: domain.PayCoupon, PerBond: money.New(coupon, money.UAH)},
				{ISIN: isin, PayDate: maturity, Type: domain.PayRedemption, PerBond: money.New(100_000, money.UAH)},
			},
		}
	}
	src, dst := openTest(t), openTest(t)
	if err := src.ReplaceDirectory(ctx, []nbu.Security{
		sec(matured, "2026-11-18", 8000), sec(live, "2028-11-15", 8000),
		sec(bare, "2029-04-25", 8000), sec(foreign, "2030-02-20", 8000),
	}, at); err != nil {
		t.Fatal(err)
	}
	for _, isin := range []string{matured, live, bare} {
		if _, err := src.AddLot(ctx, domain.Lot{ISIN: isin, Qty: 1,
			PricePerBond: money.New(100_000, money.UAH), BuyDate: "2026-01-12"}); err != nil {
			t.Fatal(err)
		}
	}
	// Довідник нової машини: погашеного немає, у живого виправлено купон, а
	// один папір прийшов без графіка.
	noSchedule := sec(bare, "2029-04-25", 8000)
	noSchedule.Payments = nil
	if err := dst.ReplaceDirectory(ctx, []nbu.Security{sec(live, "2028-11-15", 8100), noSchedule}, at); err != nil {
		t.Fatal(err)
	}
	pays := func(s *Store, isin string) []domain.Payment {
		t.Helper()
		out, err := s.PaymentsFor(ctx, []string{isin})
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	fresh := pays(dst, live)

	dump, err := src.ExportAll(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(dump.Bonds) != 3 {
		t.Errorf("паперів у файлі %d, чекали 3 — лише ті, що в лотах", len(dump.Bonds))
	}
	raw, err := json.Marshal(dump)
	if err != nil {
		t.Fatal(err)
	}
	var file Backup
	if err := json.Unmarshal(raw, &file); err != nil {
		t.Fatal(err)
	}
	// Двічі: друге відновлення приходить у базу, де папери з файла вже є.
	for range 2 {
		if err := dst.ImportAll(ctx, &file); err != nil {
			t.Fatal(err)
		}
	}

	want, err := src.GetBond(ctx, matured)
	if err != nil {
		t.Fatal(err)
	}
	got, err := dst.GetBond(ctx, matured)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("погашений папір після відновлення: %+v, чекали %+v", got, want)
	}
	for _, isin := range []string{matured, bare} {
		if got, want := pays(dst, isin), pays(src, isin); !reflect.DeepEqual(got, want) {
			t.Errorf("%s: графік після відновлення %+v, чекали %+v", isin, got, want)
		}
	}
	if got := pays(dst, live); !reflect.DeepEqual(got, fresh) {
		t.Errorf("файл переписав свіжий графік НБУ: %+v, було %+v", got, fresh)
	}
}
