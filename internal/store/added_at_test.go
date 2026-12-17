package store

import (
	"context"
	"testing"

	money "github.com/Rhymond/go-money"

	"github.com/ODDsama/oddinvest/internal/domain"
)

// Тригер гине разом із таблицею, коли її перебудовує пізніша міграція, і
// помітити це інакше нічим: запис просто лишився б без дня.
func TestAddedAtStampsEveryTable(t *testing.T) {
	s := openTest(t)
	for _, tbl := range addedAtTables {
		var n int
		if err := s.db.QueryRow(`SELECT COUNT(*) FROM sqlite_master
			WHERE type='trigger' AND tbl_name=? AND sql LIKE '%added_at%'`, tbl).Scan(&n); err != nil {
			t.Fatal(err)
		}
		if n != 1 {
			t.Errorf("%s: тригерів added_at %d, чекали 1", tbl, n)
		}
	}
}

// Новий запис дістає день; копія його переносить, а копія, зроблена до 0076,
// лишає день невідомим — а не сьогоднішнім на всій історії.
func TestAddedAtSurvivesRestore(t *testing.T) {
	ctx := context.Background()
	s := openTest(t)
	lot := domain.Lot{ISIN: "UA4000239016", Qty: 3, PricePerBond: money.New(107715, money.UAH),
		Fee: money.New(0, money.UAH), BuyDate: "2026-07-16", Channel: "mono"}
	id, err := s.AddLot(ctx, lot)
	if err != nil {
		t.Fatal(err)
	}
	at := func(s *Store, id int64) string {
		t.Helper()
		m, err := s.AddedAt(ctx)
		if err != nil {
			t.Fatal(err)
		}
		return m["lots"][id]
	}
	if at(s, id) == "" {
		t.Fatal("новий лот без дня внесення")
	}
	const then = "2026-07-20T09:00:00Z"
	if _, err := s.db.Exec(`UPDATE lots SET added_at=?`, then); err != nil {
		t.Fatal(err)
	}
	dump, err := s.ExportAll(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.ImportAll(ctx, dump); err != nil {
		t.Fatal(err)
	}
	if got := at(s, id); got != then {
		t.Errorf("після відновлення %q, чекали %q", got, then)
	}
	// Id зайнятий іншим портфелем: день їде за новим id.
	pid, err := s.AddPortfolio(ctx, "two", "Другий")
	if err != nil {
		t.Fatal(err)
	}
	two := s.For(pid)
	if err := two.ImportAll(ctx, dump); err != nil {
		t.Fatal(err)
	}
	lots, err := two.ListLots(ctx)
	if err != nil || len(lots) != 1 || lots[0].ID == id {
		t.Fatalf("лоти другого портфеля: %+v %v", lots, err)
	}
	if got := at(two, lots[0].ID); got != then {
		t.Errorf("у другому портфелі %q, чекали %q", got, then)
	}
	dump.AddedAt = nil
	if err := s.ImportAll(ctx, dump); err != nil {
		t.Fatal(err)
	}
	if got := at(s, id); got != "" {
		t.Errorf("стара копія: день %q, чекали невідомий", got)
	}
}
