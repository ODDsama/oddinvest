package api

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"testing"
	"time"

	money "github.com/Rhymond/go-money"

	"github.com/ODDsama/oddinvest/internal/domain"
	"github.com/ODDsama/oddinvest/internal/engine"
	"github.com/ODDsama/oddinvest/internal/nbu"
	"github.com/ODDsama/oddinvest/internal/state"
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

// Позначити старий лот резервом — не продаж: «куплено» місяця від цього не
// меншає, переведене стоїть своїм рядком, а своїх грошей разом не більшає й не
// меншає.
//
// Доти вихід лота з портфеля йшов у «куплено» мінусом: у грудні, коли куплено
// на 30 000 ₴ і переведено на 7 000 ₴, «Місяць» показував 23 000 ₴.
func TestTransferToReserveIsNotASale(t *testing.T) {
	srv, st := testServer(t)
	ctx := t.Context()
	seed(t, st)
	today := domain.NewDate(time.Now())
	first := domain.Date(string(today)[:8] + "01")
	lot := domain.Lot{ISIN: "UA4000227748", Qty: 10, PricePerBond: money.New(1000_00, money.UAH),
		BuyDate: first.AddDays(-20), Channel: "nord"}
	id, err := st.AddLot(ctx, lot)
	if err != nil {
		t.Fatal(err)
	}
	// Менше, ніж буде переведено: інакше «куплено» лишилось би додатним і без
	// власного рядка. І менше, ніж надійшло: решта чекає діла, і переведений
	// лот її не забирає.
	if _, err := st.AddFundOp(ctx, domain.FundOp{Date: first, Fund: "Тест",
		Kind: domain.FundDividend, Amount: 6_000_00, Currency: "UAH"}); err != nil {
		t.Fatal(err)
	}
	fundOp(t, st, first, domain.FundBuy, 4_000_00)
	before := periodOf(t, srv.URL, string(today)[:7])

	lot.ID, lot.IsReserve, lot.ReserveSince = id, true, first
	if err := st.UpdateLot(ctx, lot); err != nil {
		t.Fatal(err)
	}
	after := periodOf(t, srv.URL, string(today)[:7])
	m, was := after.Money, before.Money
	moved := m.MovedUAH
	if moved.Major() < 9_000 {
		t.Fatalf("переведено %v, а лот коштував 10 000", moved)
	}
	if m.PurchaseUAH != was.PurchaseUAH || m.PurchaseUAH.Major() != 4_000 || m.OwnUAH != was.OwnUAH {
		t.Errorf("куплено %v → %v, своїх %v → %v — від переведення не мало змінитись нічого",
			was.PurchaseUAH, m.PurchaseUAH, was.OwnUAH, m.OwnUAH)
	}
	if m.ContribUAH != was.ContribUAH.Sub(moved) || m.OutsideUAH != was.OutsideUAH.Add(moved) {
		t.Errorf("в інструменти %v → %v, у резерв %v → %v, а переведено %v",
			was.ContribUAH, m.ContribUAH, was.OutsideUAH, m.OutsideUAH, moved)
	}
	if got := m.PurchaseUAH.Sub(m.IncomeUAH).Sub(m.PrincipalUAH).Sub(moved); got != m.ContribUAH {
		t.Errorf("виписка дає %v, а внесено в інструменти %v", got, m.ContribUAH)
	}
	if after.IdleUAH != before.IdleUAH || after.IdleUAH.Major() != 2_000 {
		t.Errorf("дохід без діла %v → %v від переведення", before.IdleUAH, after.IdleUAH)
	}

	_, body := do(t, "GET", srv.URL+"/api/summary", "")
	var doc state.Doc
	if err := json.Unmarshal([]byte(body), &doc); err != nil {
		t.Fatal(err)
	}
	if doc.MonthMovedUAH != moved || doc.MonthContributedUAH != m.ContribUAH || doc.MonthInvestedUAH.Major() != 4_000 {
		t.Errorf("плитка: куплено %v, переведено %v, в інструменти %v — у «Місяці» 4000, %v, %v",
			doc.MonthInvestedUAH, doc.MonthMovedUAH, doc.MonthContributedUAH, moved, m.ContribUAH)
	}
	y := yearOf(t, srv.URL, string(today)[:4])
	if y.Money.MovedUAH != moved {
		t.Errorf("«Рік»: переведено %v, а в місяці %v", y.Money.MovedUAH, moved)
	}
	for _, d := range y.Days {
		if d.Date == string(first) && (d.PurchaseUAH.Major() != 4_000 || d.MovedUAH != moved || d.OutsideUAH != moved) {
			t.Errorf("день переведення: %+v — куплено 4000, а переведено %v", d, moved)
		}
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

// «Треба» береться зі знімка ТОГО місяця, а не з нинішніх налаштувань: мету
// міняють, і міряти липень серпневою означало б переписувати минуле.
//
// І це саме «Треба», а не нестача понад план: 10 000 внеску перекривають нестачу
// в 8 000, а на мету потрібно вдвічі більше, ніж внесено.
func TestPeriodNeedIsOfThatMonth(t *testing.T) {
	srv, st := testServer(t)
	ctx := context.Background()
	seedPeriodMonth(t, st)
	// Відкладене в резерв чисельника не піднімає.
	if _, err := st.AddReserveOp(ctx, store.ReserveOp{Date: "2026-07-10", Amount: 7_000_00,
		Currency: money.UAH, Place: "готівка"}); err != nil {
		t.Fatal(err)
	}
	for _, sn := range []store.Snapshot{
		{Date: "2026-07-20", MonthNeedUAH: 20_000_00, MonthTargetUAH: 8_000_00},
		{Date: "2026-08-20", MonthNeedUAH: 99_000_00, MonthTargetUAH: 99_000_00},
	} {
		if err := st.SaveSnapshot(ctx, sn); err != nil {
			t.Fatal(err)
		}
	}

	got := periodOf(t, srv.URL, "2026-07")
	n := got.Need
	if n == nil {
		t.Fatalf("«Треба» мало бути: %s", got.NeedNote)
	}
	if n.NeedUAH.Major() != 20000 || n.NeedOn != "2026-07-20" || n.GapOnly {
		t.Errorf("треба %+v, чекали 20 000 ₴ зі знімка 2026-07-20", n)
	}
	if n.ContribUAH != got.Money.ContribUAH || n.ContribUAH.Major() != 10_000 {
		t.Errorf("проти «Треба» %v, у грошах %v — мусить бути 10 000 в інструменти",
			n.ContribUAH.Major(), got.Money.ContribUAH.Major())
	}
	if n.DonePct == nil || *n.DonePct != 50 {
		t.Errorf("частка %v, чекали 50 (10 000 з 20 000)", n.DonePct)
	}
}

// Знімок, старший за «Треба», не падає й не вдає вимір: число тодішнє, з ознакою
// і без відсотка. Місяць, про який не записано нічого, каже це словами.
func TestPeriodNeedOfOldSnapshot(t *testing.T) {
	srv, st := testServer(t)
	seedPeriodMonth(t, st)
	if err := st.SaveSnapshot(context.Background(),
		store.Snapshot{Date: "2026-07-20", MonthNeedUAH: -1, MonthTargetUAH: 8_000_00}); err != nil {
		t.Fatal(err)
	}
	n := periodOf(t, srv.URL, "2026-07").Need
	if n == nil || !n.GapOnly || n.NeedUAH.Major() != 8_000 || n.DonePct != nil {
		t.Errorf("старий знімок: %+v, чекали 8 000 з gap_only і без відсотка", n)
	}
	if got := periodOf(t, srv.URL, "2026-06"); got.Need != nil || got.NeedNote == "" {
		t.Errorf("місяць без знімків: %+v, %q — чекали причину", got.Need, got.NeedNote)
	}
}

// Один місяць — одне число скрізь: документ (плитка «Цей місяць» і датчик Home
// Assistant), «Місяць» і «Рік».
func TestMonthNeedSameEverywhere(t *testing.T) {
	srv, st := testServer(t)
	ctx := context.Background()
	seed(t, st)
	today := domain.NewDate(time.Now())
	if resp, body := do(t, "PUT", srv.URL+"/api/settings", `{"goal_amount_uah":"1000000","goal_date":"`+
		string(today.AddMonths(36))+`"}`); resp.StatusCode != http.StatusNoContent {
		t.Fatalf("мета: %d %s", resp.StatusCode, body)
	}
	first := domain.Date(string(today)[:8] + "01")
	prev := first.AddDays(-1)
	for _, on := range []domain.Date{first, prev} {
		fundOp(t, st, on, domain.FundBuy, 10_000_00)
		if _, err := st.AddReserveOp(ctx, store.ReserveOp{Date: on, Amount: 5_000_00,
			Currency: money.UAH, Place: "готівка"}); err != nil {
			t.Fatal(err)
		}
	}

	_, body := do(t, "GET", srv.URL+"/api/summary", "")
	var doc state.Doc
	if err := json.Unmarshal([]byte(body), &doc); err != nil {
		t.Fatal(err)
	}
	need, ok := doc.MonthNeed()
	if !ok || doc.MonthProgressPct <= 0 || doc.MonthProgressPct >= 100 {
		t.Fatalf("треба %v, прогрес %d%% — тест нічого не перевіряє", need, doc.MonthProgressPct)
	}
	// Минулий місяць дістає ту саму мірку, що й цей.
	sn := store.SnapshotOf(today, &doc)
	for _, on := range []domain.Date{today, prev} {
		sn.Date = on
		if err := st.SaveSnapshot(ctx, sn); err != nil {
			t.Fatal(err)
		}
	}

	for _, on := range []domain.Date{today, prev} {
		n := periodOf(t, srv.URL, string(on)[:7]).Need
		if n == nil || n.NeedUAH != need || n.ContribUAH != doc.MonthContributedUAH || *n.DonePct != doc.MonthProgressPct {
			t.Errorf("«Місяць» %s: %+v, а в документі треба %v, внесено %v, %d%%",
				on, n, need, doc.MonthContributedUAH, doc.MonthProgressPct)
		}
	}
	months := yearOf(t, srv.URL, string(prev)[:4]).Months
	if len(months) == 0 {
		t.Fatal("закритого місяця в році немає")
	}
	m := months[len(months)-1]
	if m.Month != string(prev)[:7] || m.NeedUAH != need || m.ContribUAH != doc.MonthContributedUAH || !m.Known || m.Hit {
		t.Errorf("«Рік»: %+v, а в документі треба %v, внесено %v", m, need, doc.MonthContributedUAH)
	}
	if m.OwnUAH != doc.MonthDepositedUAH {
		t.Errorf("«Рік»: усього внесено %v, а в документі %v", m.OwnUAH, doc.MonthDepositedUAH)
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
// і нова покупка на 3 000. Знімок із «Треба» потрібен смужці місяців року.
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
	if err := st.SaveSnapshot(ctx, store.Snapshot{Date: "2026-03-31", MonthNeedUAH: 5_000_00, MonthTargetUAH: 5_000_00}); err != nil {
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

// Рух — курсом СВОГО дня, рух у валюті звітності — як є. Одне правило на
// «Місяць», «Рік», плитку «Цей місяць» і «Машину часу», у якій валюті не дивись.
//
// Доти «Місяць» брав сьогоднішній курс, а показував через курс кінця місяця:
// куплене рівно за 780,00 $ стояло там як 789,67 $, а «внесено» розходилось із
// приростом «Внесено» на «Машині часу».
func TestMoveGoesByItsDayRate(t *testing.T) {
	srv, st := testServer(t)
	ctx := t.Context()
	today := domain.NewDate(time.Now())
	first := domain.Date(string(today)[:8] + "01")
	prev := first.AddDays(-1)
	bought, paid := prev.AddDays(-10), prev.AddDays(-5)
	for _, r := range []struct {
		on       domain.Date
		usd, eur int64
	}{{bought.AddDays(-2), 420000, 480000}, {paid, 431234, 470000}, {prev, 440000, 460000}, {today, 451048, 520000}} {
		if err := st.SaveRate(ctx, "USD", r.usd, r.on); err != nil {
			t.Fatal(err)
		}
		if err := st.SaveRate(ctx, "EUR", r.eur, r.on); err != nil {
			t.Fatal(err)
		}
	}
	for _, op := range []domain.FundOp{
		{Date: bought, Kind: domain.FundBuy, Qty: 10, Amount: 780_00, Currency: "USD"},
		{Date: paid, Kind: domain.FundDividend, Amount: 15_37, Currency: "USD"},
		{Date: first, Kind: domain.FundBuy, Qty: 1, Amount: 91_00, Currency: "USD"},
	} {
		op.Fund = "Долар"
		if _, err := st.AddFundOp(ctx, op); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := st.AddTermDeposit(ctx, domain.Deposit{Bank: "ПРУТ", Currency: "UAH", Principal: 5_000_00,
		RateBP: 1200, OpenDate: paid, MaturityDate: paid.AddMonths(12), Payout: domain.PayoutEnd}); err != nil {
		t.Fatal(err)
	}
	for _, op := range []store.ReserveOp{
		{Date: paid, Amount: 333_00, Currency: "EUR"},
		{Date: first, Amount: 250_00, Currency: "EUR"},
		{Date: first, Amount: -1_234_56, Currency: "UAH"},
	} {
		op.Place = "готівка"
		if _, err := st.AddReserveOp(ctx, op); err != nil {
			t.Fatal(err)
		}
	}
	// План: 200 $ щомісяця вже давно, тож «План проти факту» знає й минулий.
	if _, err := st.AddPlanFlow(ctx, store.PlanFlow{Name: "Зарплата", Kind: "income", Amount: 200_00, Currency: "USD",
		Cadence: "month", FromDate: today.AddMonths(-5), InvestBP: 10_000}); err != nil {
		t.Fatal(err)
	}
	// «Треба» стає проти внесеного курсом свого знімка.
	if err := st.SaveSnapshot(ctx, store.Snapshot{Date: prev, MonthNeedUAH: 44_000_00, MonthTargetUAH: 44_000_00}); err != nil {
		t.Fatal(err)
	}
	for report, c := range map[string]struct{ paid, need, plan float64 }{
		"USD": {780, 1_000, 200},
		"UAH": {780 * 42, 44_000, 200 * 44},
		"EUR": {domain.Round2(780 * 42 / 48.), domain.Round2(44_000 / 46.), domain.Round2(200 * 44 / 46.)},
	} {
		want := c.paid
		if err := st.SetSetting(ctx, engine.ReportCurrencyKey, report); err != nil {
			t.Fatal(err)
		}
		n := periodOf(t, srv.URL, string(prev)[:7]).Need
		if n == nil || n.NeedUAH.Major() != c.need || *n.DonePct != int(n.ContribUAH.Major()/c.need*100) {
			t.Errorf("%s: %+v, а треба було %v", report, n, c.need)
		}
		y := yearOf(t, srv.URL, string(bought)[:4])
		if d := y.Days[slices.IndexFunc(y.Days, func(d yearDay) bool { return d.Date == string(bought) })]; d.PurchaseUAH.Major() != want {
			t.Errorf("%s: у «Році» того дня куплено на %v, а заплачено %v", report, d.PurchaseUAH, want)
		}
		_, body := do(t, "GET", srv.URL+"/api/timeline", "")
		var line engine.TimelineDoc
		if err := json.Unmarshal([]byte(body), &line); err != nil {
			t.Fatal(err)
		}
		before := state.Money{}
		for i, on := range []domain.Date{prev, today} {
			p := periodOf(t, srv.URL, string(on)[:7])
			m := p.Money
			if got := m.PurchaseUAH.Sub(m.IncomeUAH).Sub(m.PrincipalUAH).Sub(m.MovedUAH); got != m.ContribUAH {
				t.Errorf("%s %s: виписка дає %v, а внесено в інструменти %v", report, p.From, got, m.ContribUAH)
			}
			if m.ContribUAH.Add(m.OutsideUAH) != m.OwnUAH {
				t.Errorf("%s %s: %v + %v ≠ своїх %v", report, p.From, m.ContribUAH, m.OutsideUAH, m.OwnUAH)
			}
			put := line.Points[line.Today-1+i].Put
			if grew := put.Sub(before); grew != m.OwnUAH {
				t.Errorf("%s %s: внесено %v, а на «Машині часу» %v", report, p.From, m.OwnUAH, grew)
			}
			before = put
		}
		// «План проти факту» за закритий місяць: внесене — те саме, а план —
		// курсом того ж місяця.
		_, body = do(t, "GET", srv.URL+"/api/plan", "")
		var plan struct{ History []engine.PlanHistoryPoint }
		if err := json.Unmarshal([]byte(body), &plan); err != nil {
			t.Fatal(err)
		}
		h := plan.History[len(plan.History)-1]
		if own := periodOf(t, srv.URL, string(prev)[:7]).Money.OwnUAH; h.ActualUAH != own || h.PlanUAH.Major() != c.plan {
			t.Errorf("%s: у «Плані проти факту» внесено %v і план %v, а мало бути %v і %v", report, h.ActualUAH, h.PlanUAH, own, c.plan)
		}

		p := periodOf(t, srv.URL, string(today)[:7]).Money
		_, body = do(t, "GET", srv.URL+"/api/summary", "")
		var doc state.Doc
		if err := json.Unmarshal([]byte(body), &doc); err != nil {
			t.Fatal(err)
		}
		if doc.MonthDepositedUAH != p.OwnUAH || doc.MonthOutsideUAH != p.OutsideUAH ||
			doc.MonthContributedUAH != p.ContribUAH || doc.MonthInvestedUAH != p.PurchaseUAH {
			t.Errorf("%s: плитка %v = %v + %v, куплено %v; «Місяць» %v = %v + %v, куплено %v", report,
				doc.MonthDepositedUAH, doc.MonthContributedUAH, doc.MonthOutsideUAH, doc.MonthInvestedUAH,
				p.OwnUAH, p.ContribUAH, p.OutsideUAH, p.PurchaseUAH)
		}
	}
}

// Місяць і рік, що ще тривають, закінчуються ЗАРАЗ: «стало» — капітал із
// шапки, а не ранковий знімок. Доти ранкова гривня ділилась на курс, який НБУ
// вдень дав на завтра, і «стало» не дорівнювало ні ранковому числу, ні
// капіталу; а записане вдень у «стало» не потрапляло зовсім.
func TestOpenPeriodEndsNow(t *testing.T) {
	srv, st := testServer(t)
	ctx := t.Context()
	today := domain.NewDate(time.Now())
	first := domain.Date(string(today)[:8] + "01")
	newYear := domain.Date(string(today)[:4] + "-01-01")
	for on, e4 := range map[domain.Date]int64{newYear.AddDays(-9): 400000, today: 420000, today.AddDays(1): 450000} {
		if err := st.SaveRate(ctx, "USD", e4, on); err != nil {
			t.Fatal(err)
		}
	}
	if err := st.SetSetting(ctx, engine.ReportCurrencyKey, "USD"); err != nil {
		t.Fatal(err)
	}
	for _, on := range []domain.Date{newYear.AddDays(-1), first.AddDays(-1), today} {
		if err := st.SaveSnapshot(ctx, store.Snapshot{Date: on, ReserveUAH: 90_000_00}); err != nil {
			t.Fatal(err)
		}
	}
	for cur, amount := range map[string]int64{"UAH": 100_000_00, "USD": 500_00} {
		if _, err := st.AddReserveOp(ctx, store.ReserveOp{Date: today, Amount: amount, Currency: cur, Place: "готівка"}); err != nil {
			t.Fatal(err)
		}
	}
	_, body := do(t, "GET", srv.URL+"/api/summary", "")
	var doc state.Doc
	if err := json.Unmarshal([]byte(body), &doc); err != nil {
		t.Fatal(err)
	}
	if want := domain.Round2(100_000/45. + 500); doc.CapitalUAH.Major() != want {
		t.Fatalf("капітал %v, чекали %.2f", doc.CapitalUAH, want)
	}
	for name, st := range map[string]*periodStructure{
		"місяць": periodOf(t, srv.URL, string(today)[:7]).Structure,
		"рік":    yearOf(t, srv.URL, string(today)[:4]).Structure,
	} {
		if st == nil {
			t.Fatalf("%s: «було → стало» немає", name)
		}
		if got := st.Rows[0].After; got != doc.CapitalUAH || st.ToDate != string(today) {
			t.Errorf("%s: стало %v на %s, а капітал зараз %v", name, got, st.ToDate, doc.CapitalUAH)
		}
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
