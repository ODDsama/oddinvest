package store

import "testing"

// 0085: позначки давно видаленого вкладу не дістаються новому з тим самим номером,
// а позначки живих, паперів і фондів лишаються — кожна у своєму портфелі.
func TestOrphanDepositMarksMigration(t *testing.T) {
	db := openRaw(t)
	applyUpTo(t, db, "0085_orphan_deposit_marks.sql")
	for _, q := range []string{
		`INSERT INTO portfolios(id, slug, name) VALUES(2, 'two', 'Другий')`,
		`INSERT INTO term_deposits(id, portfolio_id, currency, principal, rate_bp, open_date, maturity_date)
			VALUES(3, 1, 'UAH', 1000000, 1200, '2026-06-01', '2026-09-01')`,
		// Сьомий видалено; третій живий у першому портфелі, а не в другому.
		`INSERT INTO payment_status(portfolio_id, isin, pay_date, status, marked_at) VALUES
			(1, 'deposit:3', '2026-09-01', 'received', ''), (1, 'deposit:7', '2026-09-01', 'received', ''),
			(2, 'deposit:3', '2026-09-01', 'received', ''), (1, 'UA4000227748', '2026-09-01', 'received', '')`,
		`INSERT INTO hidden_rows(portfolio_id, row_id) VALUES
			(1, 'deposit:3'), (1, 'deposit:7'), (2, 'deposit:3'), (1, 'fund:Вигаданий')`,
	} {
		if _, err := db.Exec(q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	if err := applyMigration(db, "0085_orphan_deposit_marks.sql"); err != nil {
		t.Fatal(err)
	}
	for q, want := range map[string]string{
		`SELECT group_concat(portfolio_id || ' ' || isin, ', ') FROM (SELECT * FROM payment_status ORDER BY isin)`:  "1 UA4000227748, 1 deposit:3",
		`SELECT group_concat(portfolio_id || ' ' || row_id, ', ') FROM (SELECT * FROM hidden_rows ORDER BY row_id)`: "1 deposit:3, 1 fund:Вигаданий",
	} {
		var got string
		if err := db.QueryRow(q).Scan(&got); err != nil || got != want {
			t.Errorf("лишилось %q (%v), чекали %q", got, err, want)
		}
	}
}
