package store

import (
	"context"
	"encoding/json"
	"reflect"
	"testing"

	"github.com/ODDsama/oddinvest/internal/state"
)

// 0074 на старих даних: гривнева мета стає парою у СВОЄМУ портфелі,
// порожня — не вигадує валюти, старого рядка не лишається.
func TestCapitalGoalCurrencyMigration(t *testing.T) {
	db := openRaw(t)
	applyUpTo(t, db, "0074_capital_goal_currency.sql")
	for _, q := range []string{
		`INSERT INTO portfolios(id,slug,name) VALUES (2,'peer','Колега'),(3,'x','Порожній')`,
		`INSERT INTO settings(portfolio_id,key,value) VALUES
			(1,'goal_amount_uah','4000000'),(2,'goal_amount_uah','700000'),(3,'goal_amount_uah','')`,
	} {
		if _, err := db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	if err := applyMigration(db, "0074_capital_goal_currency.sql"); err != nil {
		t.Fatal(err)
	}
	rows, err := db.Query(`SELECT portfolio_id||':'||key||'='||value FROM settings
		WHERE key LIKE 'goal_%' ORDER BY 1`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var got []string
	for rows.Next() {
		var s string
		if err := rows.Scan(&s); err != nil {
			t.Fatal(err)
		}
		got = append(got, s)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	want := []string{"1:goal_amount=4000000", "1:goal_currency=UAH",
		"2:goal_amount=700000", "2:goal_currency=UAH"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("після міграції %v, а мало бути %v", got, want)
	}
}

// Бекап туди й назад, і бекап до 0074: мета в ньому лежить під старим
// ключем, і без перекладу відновилась би порожньою — мовчки.
func TestBackupCapitalMilestonesAndOldGoal(t *testing.T) {
	ctx := context.Background()
	src, dst := openTest(t), openTest(t)
	want := []CapitalMilestone{
		{Name: "Мільйон", Amount: 1_000_000_00, Currency: "UAH", DueDate: "2027-12-31"},
		{Amount: 50_000_00, Currency: "USD"},
	}
	for i, m := range want {
		id, err := src.AddCapitalMilestone(ctx, m)
		if err != nil {
			t.Fatal(err)
		}
		want[i].ID = id
	}
	b, err := src.ExportAll(ctx)
	if err != nil {
		t.Fatal(err)
	}
	b.Settings = map[string]string{"goal_amount_uah": "4000000"}
	if err := dst.ImportAll(ctx, b); err != nil {
		t.Fatal(err)
	}
	got, err := dst.ListCapitalMilestones(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("відновлено %+v, а було %+v", got, want)
	}
	set, err := dst.AllSettings(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if set["goal_amount"] != "4000000" || set["goal_currency"] != "UAH" {
		t.Errorf("мета зі старого бекапу: %v", set)
	}
}

// Історія дат рубежу переживає відновлення й лишається при СВОЄМУ рубежі;
// бекап, старший за 0075, читається як «тоді не рахували», а не «ніколи».
func TestForecastHistorySurvivesBackup(t *testing.T) {
	s := openTest(t)
	ctx := context.Background()
	id, err := s.AddCapitalMilestone(ctx, CapitalMilestone{Amount: 100, Currency: "UAH"})
	if err != nil {
		t.Fatal(err)
	}
	doc := &state.Doc{ActualInvestMonthlyUAH: state.Major(5_000, "UAH"),
		CapitalMilestones: []state.CapitalMilestone{{ID: id, Currency: "UAH",
			AmountNative: state.Minor(100, "UAH"), AmountUAH: state.Minor(100, "UAH"), ActualMonths: 3}}}
	if err := s.SaveMilestoneETAs(ctx, "2026-11-15", doc); err != nil {
		t.Fatal(err)
	}
	want := []MilestoneETA{{MilestoneID: id, Date: "2026-11-15", Amount: 100, Currency: "UAH", YM: 202702}}

	dump, err := s.ExportAll(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.ImportAll(ctx, dump); err != nil {
		t.Fatal(err)
	}
	got, err := s.ListMilestoneETAs(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("після відновлення %+v, чекали %+v", got, want)
	}

	// Без темпу дати рубежу немає, і не пишеться нічого. Усе відкладене в
	// резерв — теж темп: дата тоді стоїть на внеску нуль.
	doc.ActualInvestMonthlyUAH = state.Money{}
	for i, monthly := range []float64{0, 5_000} {
		doc.ActualMonthlyUAH = state.Major(monthly, "UAH")
		if err := s.SaveMilestoneETAs(ctx, "2026-11-16", doc); err != nil {
			t.Fatal(err)
		}
		if got, err = s.ListMilestoneETAs(ctx); err != nil || len(got) != 1+i {
			t.Errorf("темп %.0f: записано %+v (%v)", monthly, got, err)
		}
	}

	var sn Snapshot
	if err := json.Unmarshal([]byte(`{"date":"2026-10-01","invested_uah":5}`), &sn); err != nil {
		t.Fatal(err)
	}
	if sn.FCGoalYM != GoalNotCounted || sn.FCRateEURBP != -1 || sn.InvestedUAH != 5 {
		t.Errorf("старий дамп: %+v", sn)
	}
}
