package store

import "testing"

// 0081: історія дати мети починається спочатку, решта знімка — недоторкана, а
// «Треба» в давніх рядках — «тоді не рахували», а не виміряний нуль.
func TestMonthNeedMigration(t *testing.T) {
	db := openRaw(t)
	applyUpTo(t, db, "0081_month_need.sql")
	for _, q := range []string{
		`INSERT INTO snapshots(portfolio_id, date, invested_uah, nominal_uah_eq, usd_share_bp, uninvested_uah,
			month_target_uah, fc_goal_ym, fc_goal_uah) VALUES(1, '2026-12-20', 11, 22, 33, 44, 55, 203502, 400000000)`,
		`INSERT INTO capital_milestones(id, portfolio_id, name, amount, currency, due_date)
			VALUES(1, 1, 'мільйон', 100000000, 'UAH', '')`,
		`INSERT INTO milestone_etas(portfolio_id, milestone_id, date, amount, currency, eta_ym)
			VALUES(1, 1, '2026-12-20', 100000000, 'UAH', 202811)`,
	} {
		if _, err := db.Exec(q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	body, err := migrationsFS.ReadFile("migrations/0081_month_need.sql")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(string(body)); err != nil {
		t.Fatalf("0081: %v", err)
	}
	var invested, target, ym, goal, need, etas, milestones int64
	if err := db.QueryRow(`SELECT invested_uah, month_target_uah, fc_goal_ym, fc_goal_uah, month_need_uah,
		(SELECT COUNT(*) FROM milestone_etas), (SELECT COUNT(*) FROM capital_milestones) FROM snapshots`).
		Scan(&invested, &target, &ym, &goal, &need, &etas, &milestones); err != nil {
		t.Fatal(err)
	}
	if ym != GoalNotCounted || etas != 0 {
		t.Errorf("дата мети %d, дат рубежів %d — історія мала початись спочатку", ym, etas)
	}
	if need != -1 {
		t.Errorf("«Треба» давнього рядка %d, чекали −1", need)
	}
	if invested != 11 || target != 55 || goal != 400000000 || milestones != 1 {
		t.Errorf("зачепило зайве: вкладено %d, бракувало %d, мета %d, рубежів %d", invested, target, goal, milestones)
	}
}
