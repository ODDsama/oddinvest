package api

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"
	"time"

	money "github.com/Rhymond/go-money"

	"github.com/ODDsama/oddinvest/internal/domain"
	"github.com/ODDsama/oddinvest/internal/engine"
	"github.com/ODDsama/oddinvest/internal/nbu"
	"github.com/ODDsama/oddinvest/internal/store"
)

// periodOf — GET /api/period і розбір відповіді.
func periodOf(t *testing.T, srv, month string) periodResp {
	t.Helper()
	url := srv + "/api/period"
	if month != "" {
		url += "?month=" + month
	}
	resp, body := do(t, "GET", url, "")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("%s: %d %s", url, resp.StatusCode, body)
	}
	var got periodResp
	if err := json.Unmarshal([]byte(body), &got); err != nil {
		t.Fatalf("%v: %s", err, body)
	}
	return got
}

// ГОЛОВНИЙ ТЕСТ ОЗНАЧЕННЯ: «внесено» за місяць — нетто на межі
// інструмента: покупки мінус виплати й виходи.
//
// Доти внеском були поповнення рахунку, і цей тест звіряв підсумок місяця
// зі звітом про рух рахунку (/api/cashflow). Рахунків застосунок більше не
// веде (ревізія 2026-10-03), звіту про рух теж немає — і стерегти лишилось
// саме означення: липень із двома покупками несе їх повністю, а вересень,
// у якому прийшов купон і нічого не куплено, від'ємний. Це розщадження, а
// не похибка: гроші вийшли з портфеля й назад не зайшли.
func TestPeriodMoneyIsNetAtInstrumentBoundary(t *testing.T) {
	srv, st := testServer(t)
	seedPeriodMonth(t, st)

	m := periodOf(t, srv.URL, "2026-07").Money
	if m.PurchaseUAH.Major() != 10_000 || m.IncomeUAH.Major() != 0 || m.ContribUAH.Major() != 10_000 {
		t.Errorf("липень: покупки %v, дохід %v, внесено %v; чекали 10 000 / 0 / 10 000",
			m.PurchaseUAH.Major(), m.IncomeUAH.Major(), m.ContribUAH.Major())
	}
	if m.OwnUAH != m.ContribUAH {
		t.Errorf("без подушки й цілей «своїх» %v мусить дорівнювати внесеному %v",
			m.OwnUAH.Major(), m.ContribUAH.Major())
	}

	// 16 вересня — купон на 10 паперів по 82.75: 827.50 вийшло, нічого не
	// зайшло.
	sep := periodOf(t, srv.URL, "2026-09").Money
	if sep.IncomeUAH.Major() != 827.5 || sep.ContribUAH.Major() != -827.5 {
		t.Errorf("вересень: дохід %v, внесено %v; чекали 827.50 і −827.50",
			sep.IncomeUAH.Major(), sep.ContribUAH.Major())
	}
}

// Погашення — не дохід: купон іде в дохід місяця, а тіло стоїть поруч.
//
// Доти березень із купоном на 827,50 і погашенням на 10 000 показував
// 10 827,50 доходу — і в «Місяці», і рядком року, — хоч зароблено лише
// купон. Внесене від поділу не рухається: обидві частини вийшли з
// портфеля, і рядки виписки мусять у нього скластись.
func TestRedemptionIsNotIncome(t *testing.T) {
	srv, st := testServer(t)
	seedRedemptionMonth(t, st)

	m := periodOf(t, srv.URL, "2026-03").Money
	if m.IncomeUAH.Major() != 827.5 || m.PrincipalUAH.Major() != 10_000 {
		t.Errorf("березень: дохід %v, тіло %v; чекали 827.50 і 10 000",
			m.IncomeUAH.Major(), m.PrincipalUAH.Major())
	}
	if want := 3_000 - 827.5 - 10_000; m.ContribUAH.Major() != want ||
		m.PurchaseUAH.Major()-m.IncomeUAH.Major()-m.PrincipalUAH.Major() != want {
		t.Errorf("рядки %v − %v − %v не сходяться у внесене %v (чекали %v)", m.PurchaseUAH.Major(),
			m.IncomeUAH.Major(), m.PrincipalUAH.Major(), m.ContribUAH.Major(), want)
	}

	var row *yearMonth
	months := yearOf(t, srv.URL, "2026").Months
	for i := range months {
		if months[i].Month == "2026-03" {
			row = &months[i]
		}
	}
	if row == nil {
		t.Fatalf("березня серед місяців року немає: %+v", months)
	}
	if row.IncomeUAH != m.IncomeUAH {
		t.Errorf("дохід березня: у році %v, у підсумку місяця %v", row.IncomeUAH.Major(), m.IncomeUAH.Major())
	}
}

// Місяць без жодної події не падає й не вигадує чисел.
func TestPeriodEmptyMonthIsAllZeros(t *testing.T) {
	srv, st := testServer(t)
	seedPeriodMonth(t, st)

	got := periodOf(t, srv.URL, "2026-05")
	if got.Money.IncomeUAH.Major() != 0 || got.Money.ContribUAH.Major() != 0 || got.Money.PurchaseUAH.Major() != 0 {
		t.Errorf("порожній місяць не мав нести грошей: %+v", got.Money)
	}
	if got.Decisions.Count != 0 || got.Decisions.Note == "" {
		t.Errorf("порожній місяць мав сказати, що рішень не записано: %+v", got.Decisions)
	}
}

// Знімка рівно на межу немає — беремо найближчий раніший і НАЗИВАЄМО його
// справжню дату. Мовчазна підстановка сусіднього дня зробила б із дірки в
// даних результат місяця.
func TestPeriodStructureNamesTheRealSnapshotDates(t *testing.T) {
	srv, st := testServer(t)
	seedPeriodMonth(t, st)
	// 28 червня замість 30-го (демон лежав) і 29 липня замість 31-го.
	saveSnap(t, st, "2026-06-28", 100_000_00, 1000)
	saveSnap(t, st, "2026-07-29", 130_000_00, 1500)

	got := periodOf(t, srv.URL, "2026-07")
	if got.Structure == nil {
		t.Fatalf("розділ структури мав бути: %s", got.StructureNote)
	}
	if got.Structure.FromDate != "2026-06-28" || got.Structure.ToDate != "2026-07-29" {
		t.Errorf("дати знімків %s → %s, чекали 2026-06-28 → 2026-07-29",
			got.Structure.FromDate, got.Structure.ToDate)
	}
	var capital *periodRow
	for i := range got.Structure.Rows {
		if got.Structure.Rows[i].Key == "capital" {
			capital = &got.Structure.Rows[i]
		}
	}
	if capital == nil {
		t.Fatalf("рядка капіталу немає: %+v", got.Structure.Rows)
	}
	if capital.Before.Major() != 100000 || capital.After.Major() != 130000 || capital.Delta.Major() != 30000 {
		t.Errorf("капітал %+v, чекали 100 000 → 130 000 (+30 000)", capital)
	}
	if got.Structure.USDShareFrom != 10 || got.Structure.USDShareTo != 15 {
		t.Errorf("частка USD %.1f → %.1f, чекали 10 → 15",
			got.Structure.USDShareFrom, got.Structure.USDShareTo)
	}
}

// Знімків немає зовсім — розділ мовчить із названою причиною, а решта
// підсумку рахується.
func TestPeriodWithoutSnapshotsStillCountsMoney(t *testing.T) {
	srv, st := testServer(t)
	seedPeriodMonth(t, st)

	got := periodOf(t, srv.URL, "2026-07")
	if got.Structure != nil {
		t.Errorf("без знімків структури бути не мало: %+v", got.Structure)
	}
	if got.StructureNote == "" {
		t.Error("причина мовчання не названа")
	}
	if got.Money.ContribUAH.Major() <= 0 {
		t.Errorf("гроші мали порахуватись і без знімків: %+v", got.Money)
	}
}

// Місячна ціль береться зі знімка ТОГО місяця, а не з нинішніх
// налаштувань: ціль міняють, і міряти липень серпневою ціллю означало б
// переписувати минуле.
func TestPeriodPlanUsesTheTargetOfThatMonth(t *testing.T) {
	srv, st := testServer(t)
	seedPeriodMonth(t, st)
	sn := store.Snapshot{Date: "2026-07-20", MonthTargetUAH: 20_000_00}
	if err := st.SaveSnapshot(context.Background(), sn); err != nil {
		t.Fatal(err)
	}
	// Пізніша ціль — уже серпнева, і в липневий підсумок потрапити не має.
	sn = store.Snapshot{Date: "2026-08-20", MonthTargetUAH: 99_000_00}
	if err := st.SaveSnapshot(context.Background(), sn); err != nil {
		t.Fatal(err)
	}

	got := periodOf(t, srv.URL, "2026-07")
	if got.Plan == nil {
		t.Fatalf("розділ плану мав бути: %s", got.PlanNote)
	}
	if got.Plan.TargetUAH.Major() != 20000 || got.Plan.TargetOn != "2026-07-20" {
		t.Errorf("ціль %+v, чекали 20 000 ₴ зі знімка 2026-07-20", got.Plan)
	}
	if got.Plan.ContribUAH != got.Money.ContribUAH {
		t.Errorf("внесене в плані %.2f, у грошах %.2f — мусить бути те саме",
			got.Plan.ContribUAH.Major(), got.Money.ContribUAH.Major())
	}
	if got.Plan.DonePct != 50 {
		t.Errorf("виконано %.1f%%, чекали 50 (10 000 з 20 000)", got.Plan.DonePct)
	}
}

// Рішення місяця: скільки їх і скільки з них були верхнім рядком.
func TestPeriodCountsThisMonthsDecisions(t *testing.T) {
	srv, st := testServer(t)
	ctx := context.Background()
	seedPeriodMonth(t, st)
	for _, d := range []store.Decision{
		{MadeOn: "2026-07-05", Kind: store.BuyBond, Ref: "UA4000227748",
			Currency: money.UAH, Amount: 5000_00, RealPct: 9.4, RankPos: 1, RankMode: "plan"},
		{MadeOn: "2026-07-20", Kind: store.BuyBond, Ref: "UA4000227748",
			Currency: money.UAH, Amount: 5000_00, RealPct: 8.0, RankPos: 3,
			TopLabel: "UA4000999999", TopRealPct: 9.0, RankMode: "plan"},
		// Червневе рішення в липневий підсумок не входить.
		{MadeOn: "2026-06-30", Kind: store.BuyBond, Ref: "UA4000227748",
			Currency: money.UAH, Amount: 1000_00, RealPct: 7.0, RankPos: 1, RankMode: "plan"},
	} {
		if _, err := st.AddDecision(ctx, d); err != nil {
			t.Fatal(err)
		}
	}

	got := periodOf(t, srv.URL, "2026-07")
	if got.Decisions.Count != 2 || got.Decisions.Followed != 1 {
		t.Errorf("рішень %d, за рейтингом %d; чекали 2 і 1",
			got.Decisions.Count, got.Decisions.Followed)
	}
	// −1.0 п.п.: обране 8.0 проти верхнього 9.0, і знак значущий.
	if got.Decisions.VsTopPPAvg != -1 {
		t.Errorf("середнє розходження %.2f, чекали −1.00", got.Decisions.VsTopPPAvg)
	}
}

// Порожній журнал рішень — не «нічого не куплено»: рішення стоять за днем
// запису, а покупки за своїм, і в липні куплено на 10 000 без жодного
// записаного рішення. А місяць із самими рухами в резерв не порожній зовсім:
// його рядок мусить доїхати, і примітки поруч бути не може.
func TestPeriodDecisionsNoteIsAboutTheJournal(t *testing.T) {
	srv, st := testServer(t)
	seedPeriodMonth(t, st)
	if _, err := st.AddDecision(context.Background(), store.Decision{MadeOn: "2026-08-28",
		Kind: engine.DecisionKindReserve, Ref: "готівка", Currency: money.UAH, Amount: 5000_00}); err != nil {
		t.Fatal(err)
	}

	july := periodOf(t, srv.URL, "2026-07")
	if july.Money.PurchaseUAH.IsZero() {
		t.Fatal("у липні мали бути покупки — без них тест нічого не перевіряє")
	}
	if want := "рішень за цей місяць не записано"; july.Decisions.Note != want {
		t.Errorf("липень: %q, чекали %q", july.Decisions.Note, want)
	}
	august := periodOf(t, srv.URL, "2026-08").Decisions
	if len(august.Rows) != 1 || august.ReserveCount != 1 || august.Note != "" {
		t.Errorf("серпень із рухом у резерв: %+v, чекали один рядок без примітки", august)
	}
	if want, got := "рішень за цей рік не записано", yearOf(t, srv.URL, "2019").Decisions.Note; got != want {
		t.Errorf("рік без рішень: %q, чекали %q", got, want)
	}
}

// Місяць у неправильному вигляді — 400, а не мовчазний підсумок за
// вигаданий проміжок.
func TestPeriodRejectsBadMonth(t *testing.T) {
	srv, st := testServer(t)
	seedPeriodMonth(t, st)
	for _, bad := range []string{"2026-13", "липень", "2026-07-01"} {
		resp, _ := do(t, "GET", srv.URL+"/api/period?month="+bad, "")
		if resp.StatusCode != http.StatusBadRequest {
			t.Errorf("month=%q дав %d, чекали 400", bad, resp.StatusCode)
		}
	}
}

// seedPeriodMonth — липень 2026: дві покупки на 10 000 ₴ разом. Внесок
// місяця — це вони самі (межа інструмента), а не поповнення рахунку.
func seedPeriodMonth(t *testing.T, st *store.Store) {
	t.Helper()
	ctx := context.Background()
	// Не seed: купон мусить упасти на вересень 2026-го, а не через стільки-то
	// днів від сьогодні.
	seedPastBond(t, st, "UA4000227748", "2026-09-16", "2027-03-17")
	for _, l := range []domain.Lot{
		{ISIN: "UA4000227748", Qty: 6, PricePerBond: money.New(1000_00, money.UAH),
			BuyDate: "2026-07-02", Channel: "inzhur"},
		{ISIN: "UA4000227748", Qty: 4, PricePerBond: money.New(1000_00, money.UAH),
			BuyDate: "2026-07-18", Channel: "inzhur"},
	} {
		if _, err := st.AddLot(ctx, l); err != nil {
			t.Fatal(err)
		}
	}
}

// seedRedemptionMonth — березень 2026: купон на 827,50, погашення на 10 000
// і нова покупка на 3 000. Знімок із ціллю потрібен смужці місяців року.
func seedRedemptionMonth(t *testing.T, st *store.Store) {
	t.Helper()
	ctx := context.Background()
	const isin = "UA4000111111"
	secs := []nbu.Security{{
		Bond: domain.Bond{ISIN: isin, Nominal: money.New(1000_00, money.UAH), RateBP: 1655, Maturity: "2026-03-18"},
		Payments: []domain.Payment{
			{ISIN: isin, PayDate: "2026-03-18", Type: domain.PayCoupon, PerBond: money.New(82_75, money.UAH)},
			{ISIN: isin, PayDate: "2026-03-18", Type: domain.PayRedemption, PerBond: money.New(1000_00, money.UAH)},
		},
	}}
	if err := st.ReplaceDirectory(ctx, secs, time.Now()); err != nil {
		t.Fatal(err)
	}
	if _, err := st.AddLot(ctx, domain.Lot{ISIN: isin, Qty: 10, PricePerBond: money.New(1000_00, money.UAH),
		BuyDate: "2026-01-20", Channel: "inzhur"}); err != nil {
		t.Fatal(err)
	}
	fundOp(t, st, "2026-03-20", domain.FundBuy, 3_000_00)
	if err := st.SaveSnapshot(ctx, store.Snapshot{Date: "2026-03-31", MonthTargetUAH: 5_000_00}); err != nil {
		t.Fatal(err)
	}
}

// saveSnap — знімок із заданим капіталом (усе в ОВДП) і часткою USD у
// базисних пунктах.
func saveSnap(t *testing.T, st *store.Store, date string, nominalMinor, usdBP int64) {
	t.Helper()
	if err := st.SaveSnapshot(context.Background(), store.Snapshot{
		Date: domain.Date(date), NominalUAHEq: nominalMinor, USDShareBP: usdBP,
	}); err != nil {
		t.Fatal(err)
	}
}

// ГОЛОВНИЙ ТЕСТ ВИПРАВЛЕННЯ: «внесено своїх» у підсумку місяця дорівнює
// плитці «Цей місяць» на «Огляді» (month_deposited_uah) — інструменти
// разом із подушкою. Доти підсумок брав лише гаманець, і місяць, у якому
// гроші пішли в матрац повз брокера, стояв «повз» у серії.
func TestPeriodOwnMatchesMonthTile(t *testing.T) {
	srv, st := testServer(t)
	ctx := context.Background()
	seed(t, st)
	today := domain.NewDate(time.Now())
	first := domain.Date(string(today)[:8] + "01")
	// Покупка на 10 000 — внесок в інструменти.
	fundOp(t, st, first, domain.FundBuy, 10_000_00)
	// У подушку повз інструменти — і назад частину.
	for _, a := range []int64{5_000_00, -1_500_00} {
		if _, err := st.AddReserveOp(ctx, store.ReserveOp{Date: first, Amount: a,
			Currency: money.UAH, Place: "готівка"}); err != nil {
			t.Fatal(err)
		}
	}
	got := periodOf(t, srv.URL, string(today)[:7])
	if got.Money.ContribUAH.Major() != 10_000 || got.Money.OutsideUAH.Major() != 3_500 || got.Money.OwnUAH.Major() != 13_500 {
		t.Errorf("інструменти %v / подушка %v / разом %v, чекали 10 000 / 3 500 / 13 500",
			got.Money.ContribUAH.Major(), got.Money.OutsideUAH.Major(), got.Money.OwnUAH.Major())
	}
	resp, body := do(t, "GET", srv.URL+"/api/summary", "")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("/api/summary: %d %s", resp.StatusCode, body)
	}
	var sum struct {
		Deposited   float64 `json:"month_deposited_uah"`
		Outside     float64 `json:"month_outside_uah"`
		Contributed float64 `json:"month_contributed_uah"`
	}
	if err := json.Unmarshal([]byte(body), &sum); err != nil {
		t.Fatal(err)
	}
	if sum.Deposited != got.Money.OwnUAH.Major() {
		t.Errorf("плитка «Цей місяць» %v ≠ підсумок %v", sum.Deposited, got.Money.OwnUAH.Major())
	}
	// І РОЗКЛАД теж мусить збігтись, доданок у доданок. Це вже не одне
	// число, а два незалежні обчислення того самого: buildMonth ходить
	// журналами місяця, SummarizeCash — рухами періоду. Плитка тепер малює
	// перший розклад, «Період» — другий, і розійтись їм нема на чому лише
	// доти, доки цей тест стоїть.
	if sum.Outside != got.Money.OutsideUAH.Major() {
		t.Errorf("повз інструменти: плитка %v ≠ підсумок %v", sum.Outside, got.Money.OutsideUAH.Major())
	}
	if sum.Contributed != got.Money.ContribUAH.Major() {
		t.Errorf("в інструменти: плитка %v ≠ підсумок %v", sum.Contributed, got.Money.ContribUAH.Major())
	}
}

// saveSnapFX — знімок із обома валютними частками. Окремо від saveSnap,
// бо той лишає EURShareBP нулем, а нуль тут ЗНАЧУЩИЙ: він означає
// «євро немає», і сплутати його з «не рахували» (−1) — рівно та помилка,
// проти якої заведено сентинел у міграції 0061.
func saveSnapFX(t *testing.T, st *store.Store, date string, nominalMinor, usdBP, eurBP int64) {
	t.Helper()
	if err := st.SaveSnapshot(context.Background(), store.Snapshot{
		Date: domain.Date(date), NominalUAHEq: nominalMinor,
		USDShareBP: usdBP, EURShareBP: eurBP,
	}); err != nil {
		t.Fatal(err)
	}
}

// Частка EUR їде поруч із доларовою й обома кінцями.
//
// Довго її не було ніде в історії: колонка знімка з'явилась лише 0061,
// хоч ціль по євро задається з дев'ятого питання конфігуратора. Тобто
// половина валютної політики жила без руху факту саме тоді, коли її
// почали задавати.
func TestPeriodCarriesEURShare(t *testing.T) {
	srv, st := testServer(t)
	seedPeriodMonth(t, st)
	saveSnapFX(t, st, "2026-06-30", 100_000_00, 1000, 500)
	saveSnapFX(t, st, "2026-07-31", 130_000_00, 1500, 800)

	got := periodOf(t, srv.URL, "2026-07")
	if got.Structure == nil {
		t.Fatalf("розділ структури мав бути: %s", got.StructureNote)
	}
	if got.Structure.EURShareFrom != 5 || got.Structure.EURShareTo != 8 {
		t.Errorf("частка EUR %.1f → %.1f, чекали 5 → 8",
			got.Structure.EURShareFrom, got.Structure.EURShareTo)
	}
	if got.Structure.USDShareFrom != 10 || got.Structure.USDShareTo != 15 {
		t.Errorf("частка USD %.1f → %.1f, чекали 10 → 15 — євро не мало "+
			"зачепити доларову пару",
			got.Structure.USDShareFrom, got.Structure.USDShareTo)
	}
}

// Невиміряна частка EUR доїжджає ВІД'ЄМНОЮ, а не нулем.
//
// Знімок, старший за колонку 0061, несе −1 бп, тобто −0.01 після ділення.
// Відповідь мусить довезти знак як є: рішення «малювати чи мовчати»
// ухвалює екран, і ухвалити його він може лише за знаком. Затерти
// сентинел нулем тут означало б сказати «євро не було» про день, про
// який ми нічого не знаємо.
func TestPeriodKeepsEURShareUnknownNegative(t *testing.T) {
	srv, st := testServer(t)
	seedPeriodMonth(t, st)
	saveSnapFX(t, st, "2026-06-30", 100_000_00, 1000, -1)
	saveSnapFX(t, st, "2026-07-31", 130_000_00, 1500, -1)

	got := periodOf(t, srv.URL, "2026-07")
	if got.Structure == nil {
		t.Fatalf("розділ структури мав бути: %s", got.StructureNote)
	}
	if got.Structure.EURShareFrom >= 0 || got.Structure.EURShareTo >= 0 {
		t.Errorf("частка EUR %.2f → %.2f, чекали від'ємні: сентинел "+
			"«не рахували» не має перетворюватись на виміряний нуль",
			got.Structure.EURShareFrom, got.Structure.EURShareTo)
	}
}
