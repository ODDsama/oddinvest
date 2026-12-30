package store

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	money "github.com/Rhymond/go-money"

	"github.com/ODDsama/oddinvest/internal/domain"
)

// Відновлення в ДРУГИЙ портфель, коли перший уже тримає рядки з тими
// самими id (0054).
//
// Усі таблиці ділять одну послідовність AUTOINCREMENT, а бекап тримає id —
// тож дамп головного, відновлений у портфель колеги, упирався б у
// UNIQUE(id) на першому ж рядку. Тут перевіряється рівно та ситуація: id
// зайняті УСІ, кожен рядок дістає новий, діти знаходять батьків за мапою, а
// головний портфель не змінюється байт у байт. Спільний довідник фондів при
// цьому зводиться за назвою, а не дублюється.
func TestImportIntoSecondPortfolioRemapsIDs(t *testing.T) {
	ctx := context.Background()
	st := openTest(t)

	lot, err := st.AddLot(ctx, domain.Lot{ISIN: "UA4000239016", Qty: 3,
		PricePerBond: money.New(107705, money.UAH), BuyDate: "2026-07-16", Channel: "nord"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.AddSale(ctx, domain.Sale{LotID: lot, SaleDate: "2026-08-01", Qty: 1,
		CleanPerBond: money.New(101000, money.UAH), Accrued: money.New(500, money.UAH)}); err != nil {
		t.Fatal(err)
	}
	dep, err := st.AddTermDeposit(ctx, domain.Deposit{Bank: "ПРУТ", Currency: "UAH",
		Principal: 10000000, RateBP: 1600, OpenDate: "2026-01-15", MaturityDate: "2027-01-15",
		Payout: domain.PayoutEnd, TaxBP: 2300})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.AddDepositTopup(ctx, domain.DepositTopup{DepositID: dep, Date: "2026-02-15", Amount: 5000000}); err != nil {
		t.Fatal(err)
	}
	goal, err := st.AddGoal(ctx, Goal{Name: "авто", TargetAmount: 100000000, Currency: "UAH"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.AddGoalOp(ctx, GoalOp{GoalID: goal, Date: "2026-08-01", Amount: 1000000, Currency: "UAH"}); err != nil {
		t.Fatal(err)
	}
	card, err := st.AddDebt(ctx, domain.Debt{Name: "ПРУТ", Kind: domain.DebtCard, Currency: "UAH",
		LimitAmount: 20000000, StatementDay: 30, APRBp: 4788, MinPaymentBp: 300, OpenedDate: "2024-05-01"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.AddDebt(ctx, domain.Debt{Name: "Холодильник", Kind: domain.DebtInstallment,
		Currency: "UAH", CardID: card, Principal: 3000000, PaymentsTotal: 9,
		FirstPaymentDate: "2026-09-30", FeeMonthBp: 199}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.AddDebtOp(ctx, domain.DebtOp{DebtID: card, Date: "2026-08-05",
		Kind: domain.DebtOpPayment, Amount: 4000000}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.AddDebtMark(ctx, domain.DebtMark{DebtID: card, Date: "2026-08-30", Balance: -300000}); err != nil {
		t.Fatal(err)
	}
	npf, err := st.AddNPFAccount(ctx, domain.NPFAccount{Name: "Дивокрай", Currency: money.UAH})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.AddNPFOp(ctx, domain.NPFOp{NPFID: npf, Date: "2026-07-05", Units: 288005492, Amount: 100000, Broker: "ПРУТ"}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.AddNPFNavPoints(ctx, npf, []domain.NPFNav{{Date: "2026-06-30", Nav: 3472156}}); err != nil {
		t.Fatal(err)
	}
	flow, err := st.AddPlanFlow(ctx, PlanFlow{Name: "Зарплата", Kind: "income", Amount: 3200000,
		Currency: "UAH", Cadence: "month", FromDate: "2026-01-17", InvestBP: 4000})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.AddPlanReceipt(ctx, PlanReceipt{FlowID: flow, Month: "2026-05", Name: "Зарплата",
		Currency: "UAH", InvestBP: 10000}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.AddFundOp(ctx, domain.FundOp{Date: "2026-04-02", Fund: "Inzhur Ocean",
		Kind: domain.FundBuy, Qty: 3, Amount: 1207650, Currency: "UAH", Broker: "inzhur"}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.AddDecision(ctx, Decision{MadeOn: "2026-07-16", Kind: BuyBond, Ref: "UA4000239016",
		Currency: "UAH", Amount: 323145, RealPct: 8.1, RankPos: 1, RankMode: "plan", OpID: lot}); err != nil {
		t.Fatal(err)
	}

	dump, err := st.ExportAll(ctx)
	if err != nil {
		t.Fatal(err)
	}
	before, _ := json.Marshal(dump)

	wid, err := st.AddPortfolio(ctx, "peer", "Колега")
	if err != nil {
		t.Fatal(err)
	}
	w := st.For(wid)
	if err := w.ImportAll(ctx, dump); err != nil {
		t.Fatalf("відновлення в другий портфель: %v", err)
	}

	// --- головний не змінився ---
	again, err := st.ExportAll(ctx)
	if err != nil {
		t.Fatal(err)
	}
	after, _ := json.Marshal(again)
	if string(before) != string(after) {
		t.Errorf("дамп головного змінився після відновлення в сусідній портфель")
	}

	// --- у другого все є, і діти знайшли своїх батьків за НОВИМИ id ---
	lots, _ := w.ListLots(ctx)
	sales, _ := w.ListSales(ctx)
	if len(lots) != 1 || len(sales) != 1 || sales[0].LotID != lots[0].ID {
		t.Fatalf("лот/продаж: %+v / %+v", lots, sales)
	}
	if lots[0].ID == lot {
		t.Errorf("лот дістав той самий id %d, що й у головного — колізія мала змусити перемапу", lot)
	}
	deps, _ := w.ListTermDeposits(ctx)
	if len(deps) != 1 || len(deps[0].Topups) != 1 {
		t.Errorf("вклад із поповненням: %+v", deps)
	}
	goals, _ := w.ListGoals(ctx)
	gops, _ := w.ListGoalOps(ctx)
	if len(goals) != 1 || len(gops) != 1 || gops[0].GoalID != goals[0].ID {
		t.Errorf("ціль/рух: %+v / %+v", goals, gops)
	}
	debts, _ := w.ListDebts(ctx)
	var wCard, wInst *domain.Debt
	for i := range debts {
		if debts[i].Kind == domain.DebtCard {
			wCard = &debts[i]
		} else {
			wInst = &debts[i]
		}
	}
	if wCard == nil || wInst == nil || wInst.CardID != wCard.ID {
		t.Errorf("картка/розстрочка: %+v", debts)
	}
	dops, _ := w.ListDebtOps(ctx)
	marks, _ := w.ListDebtMarks(ctx)
	if wCard != nil && (len(dops) != 1 || dops[0].DebtID != wCard.ID || len(marks) != 1 || marks[0].DebtID != wCard.ID) {
		t.Errorf("рух/звірка боргу: %+v / %+v", dops, marks)
	}
	accs, _ := w.ListNPFAccounts(ctx)
	nops, _ := w.ListNPFOps(ctx)
	navs, _ := w.ListNPFNav(ctx)
	if len(accs) != 1 || len(nops) != 1 || nops[0].NPFID != accs[0].ID || len(navs) != 1 || navs[0].NPFID != accs[0].ID {
		t.Errorf("НПФ: %+v / %+v / %+v", accs, nops, navs)
	}
	// Довідник НПФ спільний (0070): фонд та історія ЧВОПА — по одному рядку
	// на обидва портфелі, а не по копії на кожен.
	for _, q := range []string{`SELECT COUNT(*) FROM npf_funds`, `SELECT COUNT(*) FROM npf_fund_nav`} {
		var n int
		if err := st.db.QueryRow(q).Scan(&n); err != nil {
			t.Fatal(err)
		}
		if n != 1 {
			t.Errorf("%s = %d, хочемо 1: спільний довідник НПФ подвоївся", q, n)
		}
	}
	flows, _ := w.ListPlanFlows(ctx)
	rcpts, _ := w.ListPlanReceipts(ctx)
	if len(flows) != 1 || len(rcpts) != 1 || rcpts[0].FlowID != flows[0].ID {
		t.Errorf("потік/відмітка: %+v / %+v", flows, rcpts)
	}
	decs, _ := w.ListDecisions(ctx)
	if len(decs) != 1 || decs[0].OpID != lots[0].ID {
		t.Errorf("рішення вказує не на свій лот: %+v (лот %d)", decs, lots[0].ID)
	}

	// --- фонд спільний: один рядок каталогу на обидва портфелі ---
	funds, _ := st.ListFunds(ctx)
	if len(funds) != 1 {
		t.Errorf("каталог фондів подвоївся: %+v", funds)
	}
	wops, _ := w.ListFundOps(ctx)
	if len(wops) != 1 || wops[0].Fund != "Inzhur Ocean" {
		t.Errorf("операція фонду в другого: %+v", wops)
	}

	// --- повторне відновлення в той самий портфель — без колізій ---
	if err := w.ImportAll(ctx, dump); err != nil {
		t.Fatalf("повторне відновлення: %v", err)
	}
	if l, _ := w.ListLots(ctx); len(l) != 1 {
		t.Errorf("після повтору лотів %d", len(l))
	}
	// --- і в головний після всього — теж ---
	if err := st.ImportAll(ctx, dump); err != nil {
		t.Fatalf("відновлення в головний: %v", err)
	}
	final, _ := st.ExportAll(ctx)
	fb, _ := json.Marshal(final)
	if string(fb) != string(before) {
		t.Errorf("головний після власного restore відрізняється від дампа")
	}
}

// Відмітка й ревізії видаленого джерела їдуть у копії без нього самого.
// Відновлені деінде, вони лишаються відміткою того самого зниклого джерела: ні
// до чужого живого не чіпляються, ні відновлення не валять. І номер їхній не
// дістається джерелу, яке заведуть потім.
func TestRestoreKeepsReceiptOfDeletedFlow(t *testing.T) {
	ctx := context.Background()
	flow := func(t *testing.T, st *Store, name string) int64 {
		t.Helper()
		id, err := st.AddPlanFlow(ctx, PlanFlow{Name: name, Kind: "income", Amount: 100000,
			Currency: "UAH", Cadence: "month", FromDate: "2026-01-05", InvestBP: 10000})
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	flows := func(t *testing.T, st *Store, names ...string) (ids []int64) {
		t.Helper()
		for _, n := range names {
			ids = append(ids, flow(t, st, n))
		}
		return ids
	}
	portfolio := func(t *testing.T, st *Store) *Store {
		t.Helper()
		pid, err := st.AddPortfolio(ctx, "peer", "Колега")
		if err != nil {
			t.Fatal(err)
		}
		return st.For(pid)
	}
	// Копія: живе A3 і серпень видаленого A5.
	source := func(t *testing.T) (*Store, *Backup) {
		t.Helper()
		st := openTest(t)
		ids := flows(t, st, "A1", "A2", "A3", "A4", "A5")
		if _, err := st.AddPlanReceipt(ctx, PlanReceipt{FlowID: ids[4], Month: "2026-08", Name: "A5",
			Amount: 77700, Currency: "UAH"}); err != nil {
			t.Fatal(err)
		}
		for _, i := range []int{0, 1, 3, 4} {
			if err := st.DeletePlanFlow(ctx, ids[i]); err != nil {
				t.Fatal(err)
			}
		}
		dump, err := st.ExportAll(ctx)
		if err != nil {
			t.Fatal(err)
		}
		return st, dump
	}
	for _, c := range []struct {
		name string
		into func(t *testing.T) (*Store, *Backup)
	}{
		{"в інший портфель тієї самої бази", func(t *testing.T) (*Store, *Backup) {
			st, dump := source(t)
			return portfolio(t, st), dump
		}},
		// Джерела B тримають номери 1–4, тож A3 дістає 5 — номер видаленого A5.
		{"в іншу установку", func(t *testing.T) (*Store, *Backup) {
			_, dump := source(t)
			st := openTest(t)
			flows(t, st, "B1", "B2", "B3", "B4")
			return portfolio(t, st), dump
		}},
		{"у порожню базу", func(t *testing.T) (*Store, *Backup) {
			_, dump := source(t)
			return openTest(t), dump
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			st, dump := c.into(t)
			if err := st.ImportAll(ctx, dump); err != nil {
				t.Fatal(err)
			}
			live, err := st.ListPlanFlows(ctx)
			if err != nil {
				t.Fatal(err)
			}
			rcpts, err := st.ListPlanReceipts(ctx)
			if err != nil {
				t.Fatal(err)
			}
			if len(live) != 1 || live[0].Name != "A3" || len(rcpts) != 1 || rcpts[0].Name != "A5" {
				t.Fatalf("чекали живе A3 і відмітку A5: %+v / %+v", live, rcpts)
			}
			owner := rcpts[0].FlowID
			if owner == live[0].ID {
				t.Errorf("відмітка видаленого A5 дісталась живому A3 (номер %d)", owner)
			}
			revs, err := st.ListPlanFlowRevisions(ctx, time.Time{})
			if err != nil {
				t.Fatal(err)
			}
			seen := false
			for _, r := range revs {
				if (r.Flow.Name == "A5") != (r.FlowID == owner) {
					t.Errorf("ревізія «%s» під номером %d, а відмітка A5 — під %d", r.Flow.Name, r.FlowID, owner)
				}
				seen = seen || r.FlowID == owner
			}
			if !seen {
				t.Errorf("ревізій A5 немає: %+v", revs)
			}
			for next := int64(0); next < owner; {
				if next = flow(t, st, "нове"); next == owner {
					t.Errorf("нове джерело дістало номер видаленого A5: %d", next)
				}
			}
		})
	}
}

// Рішення про лот, якого вже немає, після відновлення не дістає чужого: у новій
// установці старий номер видаленого лота займає інший.
func TestRestoreForgetsDeletedDecisionLot(t *testing.T) {
	ctx := context.Background()
	src := openTest(t)
	lot := domain.Lot{ISIN: "UA4000239016", Qty: 3, PricePerBond: money.New(100000, money.UAH), BuyDate: "2026-07-16"}
	var ids []int64
	for range 2 {
		id, err := src.AddLot(ctx, lot)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := src.AddDecision(ctx, Decision{MadeOn: "2026-07-16", Kind: BuyBond, Ref: lot.ISIN, Currency: "UAH", OpID: id}); err != nil {
			t.Fatal(err)
		}
		ids = append(ids, id)
	}
	if err := src.DeleteLot(ctx, ids[1]); err != nil {
		t.Fatal(err)
	}
	dump, err := src.ExportAll(ctx)
	if err != nil {
		t.Fatal(err)
	}

	// Перший номер зайнятий, тож відновлений лот дістає другий — той, що був у
	// видаленого.
	dst := openTest(t)
	if _, err := dst.AddLot(ctx, lot); err != nil {
		t.Fatal(err)
	}
	pid, err := dst.AddPortfolio(ctx, "second", "Другий")
	if err != nil {
		t.Fatal(err)
	}
	second := dst.For(pid)
	if err := second.ImportAll(ctx, dump); err != nil {
		t.Fatal(err)
	}
	lots, err := second.ListLots(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(lots) != 1 || lots[0].ID != ids[1] {
		t.Fatalf("лоти %+v — чекали один із номером %d, інакше тест нічого не перевіряє", lots, ids[1])
	}
	decs, err := second.ListDecisions(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(decs) != 2 || decs[0].OpID != lots[0].ID || decs[1].OpID != 0 {
		t.Errorf("рішення вказують на лоти %d і %d — чекали %d і жоден", decs[0].OpID, decs[1].OpID, lots[0].ID)
	}
}
