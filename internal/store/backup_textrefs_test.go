package store

import (
	"context"
	"strconv"
	"testing"

	"github.com/ODDsama/oddinvest/internal/domain"
)

// Посилання-ТЕКСТ перечіплюються так само, як зовнішні ключі.
//
// Відновлення в портфель, де id із бекапу вже зайняті сусідом, дає рядкам
// нові id (idMaps). Числові FK за ними йшли, а текстові — ні: призначення
// потоку «npf:<id>», ref планової купівлі НПФ і приховані рядки
// «goal:<id>»/«deposit:<id>» показували на чужий рахунок або в нікуди.
func TestRestoreRemapsTextRefs(t *testing.T) {
	st := openTest(t)
	ctx := context.Background()
	npf, err := st.AddNPFAccount(ctx, domain.NPFAccount{Name: "Дивокрай", Currency: "UAH"})
	if err != nil {
		t.Fatal(err)
	}
	goal, err := st.AddGoal(ctx, Goal{Name: "Авто", TargetAmount: 1, Currency: "UAH"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.AddPlanFlow(ctx, PlanFlow{Name: "Внесок", Kind: "expense", Amount: 100000,
		Currency: "UAH", Cadence: "month", FromDate: "2026-01-01", InvestBP: 10000,
		Dest: domain.NPFPlanDest(npf)}); err != nil {
		t.Fatal(err)
	}
	if err := st.SetHiddenRows(ctx, []string{"goal:" + strconv.FormatInt(goal, 10), "fund:Inzhur Ocean"}); err != nil {
		t.Fatal(err)
	}
	dump, err := st.ExportAll(ctx)
	if err != nil {
		t.Fatal(err)
	}

	// Той самий дамп — у ДРУГИЙ портфель, поки перший тримає свої id.
	pid, err := st.AddPortfolio(ctx, "peer", "Колега")
	if err != nil {
		t.Fatal(err)
	}
	b := st.For(pid)
	if err := b.ImportAll(ctx, dump); err != nil {
		t.Fatal(err)
	}
	accs, _ := b.ListNPFAccounts(ctx)
	goals, _ := b.ListGoals(ctx)
	if len(accs) != 1 || len(goals) != 1 || accs[0].ID == npf || goals[0].ID == goal {
		t.Fatalf("очікували нові id у другому портфелі: npf %+v, цілі %+v", accs, goals)
	}
	flows, _ := b.ListPlanFlows(ctx)
	if len(flows) != 1 || flows[0].Dest != domain.NPFPlanDest(accs[0].ID) {
		t.Errorf("призначення потоку %+v, чекали %s", flows, domain.NPFPlanDest(accs[0].ID))
	}
	hidden, _ := b.HiddenRows(ctx)
	want := map[string]bool{"goal:" + strconv.FormatInt(goals[0].ID, 10): true, "fund:Inzhur Ocean": true}
	for _, h := range hidden {
		if !want[h] {
			t.Errorf("прихований рядок %q не перечеплено (чекали %v)", h, want)
		}
	}
}

// Позначка «Отримано» йде за своїм вкладом: у другому портфелі в нього інший id, і
// без цього гроші, які банк уже повернув, знову ставали б вкладом, а позначка
// чіплялась би до сусіднього. Позначка видаленого вкладу не дістається нікому, хоч
// би чий новий id вона називала. Приховані рядки — так само, і в цілей теж.
func TestRestorePaymentMarkFollowsDeposit(t *testing.T) {
	st, ctx := openTest(t), t.Context()
	const due = "2026-09-01"
	add := func(bank string) int64 {
		t.Helper()
		id, err := st.AddTermDeposit(ctx, domain.Deposit{Bank: bank, Currency: "UAH", Principal: 10_000_00,
			OpenDate: "2026-06-01", MaturityDate: due, Payout: domain.PayoutEnd})
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	add("nord")
	marked := domain.Deposit{ID: add("ПРУТ")}
	for _, isin := range []string{marked.SyntheticISIN(), "UA4000227748"} {
		if err := st.SetPaymentStatus(ctx, isin, due, domain.StatusReceived); err != nil {
			t.Fatal(err)
		}
	}
	goal, err := st.AddGoal(ctx, Goal{Name: "Авто", TargetAmount: 1, Currency: "UAH"})
	if err != nil {
		t.Fatal(err)
	}
	if err := st.SetHiddenRows(ctx, []string{marked.SyntheticISIN()}); err != nil {
		t.Fatal(err)
	}
	dump, err := st.ExportAll(ctx)
	if err != nil {
		t.Fatal(err)
	}
	last := marked.ID // найбільший зайнятий номер
	for _, code := range []string{"two", "three"} {
		pid, err := st.AddPortfolio(ctx, code, code)
		if err != nil {
			t.Fatal(err)
		}
		other := st.For(pid)
		if err := other.ImportAll(ctx, dump); err != nil {
			t.Fatalf("%s: %v", code, err)
		}
		deps, err := other.ListTermDeposits(ctx)
		if err != nil || len(deps) != 2 || deps[0].ID <= last {
			t.Fatalf("%s: чекали два вклади з новими id: %+v, %v", code, deps, err)
		}
		marks, err := other.PaymentStatuses(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if deps[1].Bank != "ПРУТ" || len(marks) != 2 || marks[deps[1].SyntheticISIN()+"|"+due] == "" || marks["UA4000227748|"+due] == "" {
			t.Errorf("%s: позначки %v, вклади %+v", code, marks, deps)
		}
		hidden, err := other.HiddenRows(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if len(hidden) != 1 || hidden[0] != deps[1].SyntheticISIN() {
			t.Errorf("%s: приховане %v, чекали лише ПРУТ із вкладів %+v", code, hidden, deps)
		}
		// Наступне відновлення дасть ці номери nord й ПРУТ.
		last = deps[1].ID
		for _, id := range []int64{last + 1, last + 2} {
			dump.PaymentStatus = append(dump.PaymentStatus,
				BackupPayStatus{ISIN: domain.Deposit{ID: id}.SyntheticISIN(), PayDate: due, Status: domain.StatusReceived})
			dump.HiddenRows = append(dump.HiddenRows, domain.Deposit{ID: id}.SyntheticISIN())
		}
		goal++ // номер, який дістане ціль
		dump.HiddenRows = append(dump.HiddenRows, "goal:"+strconv.FormatInt(goal+1, 10))
	}
}
