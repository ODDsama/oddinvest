package store

import (
	"context"
	"encoding/json"
	"testing"

	money "github.com/Rhymond/go-money"

	"github.com/ODDsama/oddinvest/internal/domain"
)

// spendFixture — лот, вклад і поповнення, оплачені готівкою резерву, і один
// звичайний рух.
func spendFixture(t *testing.T, s *Store) (lot domain.Lot, dep domain.Deposit, top domain.DepositTopup) {
	t.Helper()
	ctx := context.Background()
	from := func(on domain.Date, minor int64) *ReserveOp {
		return &ReserveOp{Date: on, Amount: -minor, Currency: money.UAH, Bank: "nord", Place: "скриня"}
	}
	var err error
	if _, err = s.AddReserveOp(ctx, ReserveOp{Date: "2026-01-01", Amount: 100_000_00, Currency: money.UAH, Bank: "nord", Place: "скриня"}); err != nil {
		t.Fatal(err)
	}
	lot = domain.Lot{ISIN: "UA4000000001", Qty: 5, PricePerBond: money.New(1_000_00, money.UAH), Fee: money.New(10_00, money.UAH), BuyDate: "2026-02-01"}
	if lot.ID, err = s.AddLotFrom(ctx, lot, from("2026-02-01", 5_010_00)); err != nil {
		t.Fatal(err)
	}
	dep = domain.Deposit{Bank: "ПРУТ", Currency: money.UAH, Principal: 20_000_00, OpenDate: "2026-03-01",
		MaturityDate: "2027-03-01", Payout: domain.PayoutEnd, IsReserve: true}
	if dep.ID, err = s.AddTermDepositFrom(ctx, dep, from("2026-03-01", 20_000_00)); err != nil {
		t.Fatal(err)
	}
	top = domain.DepositTopup{DepositID: dep.ID, Date: "2026-04-01", Amount: 3_000_00}
	if top.ID, err = s.AddDepositTopupFrom(ctx, top, from("2026-04-01", 3_000_00)); err != nil {
		t.Fatal(err)
	}
	return lot, dep, top
}

func reserveOps(t *testing.T, s *Store) []ReserveOp {
	t.Helper()
	ops, err := s.ListReserveOps(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return ops
}

// Зняття йде за купівлею: правиться разом із нею, зникає разом із нею, а
// видалене окремо лишає її за нові гроші.
func TestReserveSpendFollowsPurchase(t *testing.T) {
	ctx := context.Background()
	s := openTest(t)
	lot, dep, top := spendFixture(t, s)
	spent := func() map[[3]int64]ReserveOp {
		out := map[[3]int64]ReserveOp{}
		for _, op := range reserveOps(t, s) {
			if op.Bank != "nord" || op.Place != "скриня" || op.Spends() != (op.Amount < 0) {
				t.Errorf("рух не там або без посилання: %+v", op)
			}
			out[[3]int64{op.LotID, op.DepositID, op.TopupID}] = op
		}
		return out
	}
	want := func(when string, key [3]int64, on domain.Date, minor int64) {
		t.Helper()
		if op := spent()[key]; op.Date != on || op.Amount != -minor {
			t.Errorf("%s: зняття %s на %d, чекали %s на %d", when, op.Date, op.Amount, on, -minor)
		}
	}
	lotKey, depKey, topKey := [3]int64{lot.ID, 0, 0}, [3]int64{0, dep.ID, 0}, [3]int64{0, dep.ID, top.ID}
	want("лот", lotKey, "2026-02-01", 5_010_00)
	want("вклад", depKey, "2026-03-01", 20_000_00)
	want("поповнення", topKey, "2026-04-01", 3_000_00)

	lot.Qty, lot.Fee, lot.BuyDate = 7, money.New(20_00, money.UAH), "2026-02-05"
	dep.Principal, dep.OpenDate = 15_000_00, "2026-03-05"
	top.Amount, top.Date = 4_000_00, "2026-04-05"
	for _, err := range []error{s.UpdateLot(ctx, lot), s.UpdateTermDeposit(ctx, dep), s.UpdateDepositTopup(ctx, top)} {
		if err != nil {
			t.Fatal(err)
		}
	}
	want("лот після правки", lotKey, "2026-02-05", 7_020_00)
	want("вклад після правки", depKey, "2026-03-05", 15_000_00)
	want("поповнення після правки", topKey, "2026-04-05", 4_000_00)

	// Зняття лота видалено окремо — лот лишився, і його правка нового не заводить.
	if err := s.DeleteReserveOp(ctx, spent()[lotKey].ID); err != nil {
		t.Fatal(err)
	}
	if err := s.UpdateLot(ctx, lot); err != nil {
		t.Fatalf("лот зник разом зі зняттям: %v", err)
	}
	if got := len(spent()); got != 3 {
		t.Errorf("рухів %d, чекали три: поповнення резерву, вклад і його поповнення", got)
	}
	// Вклад забирає обидва свої зняття, а чужі рухи не чіпає.
	if err := s.DeleteTermDeposit(ctx, dep.ID); err != nil {
		t.Fatal(err)
	}
	if ops := reserveOps(t, s); len(ops) != 1 || ops[0].Amount != 100_000_00 {
		t.Errorf("після видалення вкладу: %+v", ops)
	}
}

// Купівля без зняття не записується: половина пари — це гроші, пораховані двічі.
func TestReserveSpendIsOneTransaction(t *testing.T) {
	ctx := context.Background()
	s := openTest(t)
	if _, err := s.db.Exec(`CREATE TRIGGER broken BEFORE INSERT ON reserve_ops BEGIN SELECT RAISE(ABORT, 'ні'); END`); err != nil {
		t.Fatal(err)
	}
	from := &ReserveOp{Date: "2026-02-01", Amount: -1_000_00, Currency: money.UAH}
	if _, err := s.AddLotFrom(ctx, domain.Lot{ISIN: "UA4000000001", Qty: 1, PricePerBond: money.New(1_000_00, money.UAH), BuyDate: "2026-02-01"}, from); err == nil {
		t.Error("помилка зняття загубилась")
	}
	if lots, err := s.ListLots(ctx); err != nil || len(lots) != 0 {
		t.Errorf("лот записано без зняття: %+v (%v)", lots, err)
	}
}

// Посилання переживає копію — і в портфелі, де старі id уже зайняті; копія без
// нього, зроблена раніше, відновлює ті самі рухи звичайними.
func TestBackupKeepsReserveSpend(t *testing.T) {
	ctx := context.Background()
	s := openTest(t)
	spendFixture(t, s)
	b, err := s.ExportAll(ctx)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(b)
	if err != nil {
		t.Fatal(err)
	}
	var file Backup
	if err := json.Unmarshal(raw, &file); err != nil {
		t.Fatal(err)
	}
	pid, err := s.AddPortfolio(ctx, "other", "Другий")
	if err != nil {
		t.Fatal(err)
	}
	other := s.For(pid)
	if err := other.ImportAll(ctx, &file); err != nil {
		t.Fatal(err)
	}
	lots, err := other.ListLots(ctx)
	if err != nil {
		t.Fatal(err)
	}
	deps, err := other.ListTermDeposits(ctx)
	if err != nil {
		t.Fatal(err)
	}
	got := map[[3]int64]int64{}
	for _, op := range reserveOps(t, other) {
		got[[3]int64{op.LotID, op.DepositID, op.TopupID}] = op.Amount
	}
	for key, want := range map[[3]int64]int64{{0, 0, 0}: 100_000_00, {lots[0].ID, 0, 0}: -5_010_00,
		{0, deps[0].ID, 0}: -20_000_00, {0, deps[0].ID, deps[0].Topups[0].ID}: -3_000_00} {
		if got[key] != want {
			t.Errorf("%v: %d, чекали %d (усе: %v)", key, got[key], want, got)
		}
	}
	// Той самий портфель поверх себе: очищення не спотикається об посилання.
	if err := s.ImportAll(ctx, &file); err != nil {
		t.Fatal(err)
	}

	for i := range file.ReserveOps {
		file.ReserveOps[i].LotID, file.ReserveOps[i].DepositID, file.ReserveOps[i].TopupID = 0, 0, 0
	}
	if err := s.ImportAll(ctx, &file); err != nil {
		t.Fatal(err)
	}
	ops := reserveOps(t, s)
	for _, op := range ops {
		if op.Spends() {
			t.Errorf("посилання взялось нізвідки: %+v", op)
		}
	}
	if len(ops) != 4 {
		t.Errorf("рухів %d, чекали чотири", len(ops))
	}
}
