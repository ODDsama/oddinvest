package store

import (
	"context"
	"encoding/json"
	"testing"
)

// Дамп, старший за пізні колонки, відновлюється з чесними «не знаю».
//
// Знімок: eur_share_bp (0061), accrued_uah (0063), month_need_uah (0081) —
// «тоді не рахували» це −1, а відсутнє поле читалось нулем, тобто виміряним
// нулем: дельти періоду порівнювали «з купоном» проти «без».
// Вклад: ставку 19,5/23 %, заведену за замовчуванням, міграція 0064
// переписала на −1 «за законом»; старий дамп повертав її назад, і вклад
// після грудня 2024 знову рахувався за 19,5 %.
func TestRestoreOldDumpDefaults(t *testing.T) {
	var snap Snapshot
	if err := json.Unmarshal([]byte(`{"date":"2025-01-01","invested_uah":100}`), &snap); err != nil {
		t.Fatal(err)
	}
	if snap.EURShareBP != -1 || snap.AccruedUAH != -1 || snap.MonthNeedUAH != -1 {
		t.Errorf("пізні колонки старого знімка мали стати −1: %+v", snap)
	}
	// idle_uah і account_uah зі старого дампу — колонок немає з 0068,
	// поля просто пропускаються.
	if err := json.Unmarshal([]byte(`{"date":"2026-01-01","eur_share_bp":0,"idle_uah":0,"account_uah":5,"accrued_uah":0,"month_need_uah":0}`), &snap); err != nil {
		t.Fatal(err)
	}
	if snap.EURShareBP != 0 || snap.AccruedUAH != 0 || snap.MonthNeedUAH != 0 {
		t.Errorf("явний нуль мусить лишитись нулем: %+v", snap)
	}

	st := openTest(t)
	ctx := context.Background()
	old := &Backup{Schema: BackupSchema, App: "oddinvest", TermDeposits: []BackupTermDeposit{
		{ID: 1, Bank: "Приват", Currency: "UAH", Principal: 10_000_00, RateBP: 1500,
			OpenDate: "2024-01-10", MaturityDate: "2025-01-10", Payout: "end", TaxBP: 1950},
	}}
	if err := st.ImportAll(ctx, old); err != nil {
		t.Fatal(err)
	}
	deps, err := st.ListTermDeposits(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(deps) != 1 || deps[0].TaxBP != -1 {
		t.Errorf("ставка старого дампу мала стати «за законом» (−1): %+v", deps)
	}
}

// Дати мети й рубежів, пораховані до 0081 іншою формулою, з файла не
// повертаються; свіжий дамп несе їх як є.
func TestRestoreDropsOldGoalDates(t *testing.T) {
	ctx := context.Background()
	for migration, kept := range map[string]bool{"0080_lot_reserve_since.sql": false, "0081_month_need.sql": true} {
		st := openTest(t)
		b := &Backup{Schema: BackupSchema, App: "oddinvest", Migration: migration,
			Snapshots:         []Snapshot{{Date: "2026-12-20", InvestedUAH: 5, FCGoalYM: 203502}},
			CapitalMilestones: []BackupCapitalMilestone{{ID: 1, Amount: 100, Currency: "UAH"}},
			MilestoneETAs:     []MilestoneETA{{MilestoneID: 1, Date: "2026-12-20", Amount: 100, Currency: "UAH", YM: 202811}}}
		if err := st.ImportAll(ctx, b); err != nil {
			t.Fatal(err)
		}
		snaps, err := st.ListSnapshots(ctx, "", "")
		if err != nil {
			t.Fatal(err)
		}
		etas, err := st.ListMilestoneETAs(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if len(snaps) != 1 || snaps[0].InvestedUAH != 5 {
			t.Fatalf("%s: знімки %+v", migration, snaps)
		}
		if got := snaps[0].FCGoalYM == 203502 && len(etas) == 1; got != kept || (!kept && (snaps[0].FCGoalYM != GoalNotCounted || len(etas) != 0)) {
			t.Errorf("%s: дата мети %d, дат рубежів %d", migration, snaps[0].FCGoalYM, len(etas))
		}
	}
}
