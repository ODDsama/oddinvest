package store

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	money "github.com/Rhymond/go-money"

	"github.com/ODDsama/oddinvest/internal/domain"
	"github.com/ODDsama/oddinvest/internal/nbu"
)

func openTest(t *testing.T) *Store {
	t.Helper()
	s, err := Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

func TestLotsRoundTrip(t *testing.T) {
	s := openTest(t)
	ctx := context.Background()
	id, err := s.AddLot(ctx, domain.Lot{
		ISIN: "UA4000227748", Qty: 5,
		PricePerBond: money.New(99500, money.UAH),
		BuyDate:      "2026-07-01", Channel: "Дія",
	})
	if err != nil {
		t.Fatal(err)
	}
	lots, err := s.ListLots(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(lots) != 1 || lots[0].ID != id || lots[0].PricePerBond.Amount() != 99500 ||
		lots[0].PricePerBond.Currency().Code != "UAH" || lots[0].BuyDate != "2026-07-01" {
		t.Fatalf("round-trip: %+v", lots)
	}
}

func TestSaleValidation(t *testing.T) {
	s := openTest(t)
	ctx := context.Background()
	id, _ := s.AddLot(ctx, domain.Lot{ISIN: "UA1", Qty: 5,
		PricePerBond: money.New(99500, money.UAH), BuyDate: "2026-07-01"})

	// продаж більше залишку
	_, err := s.AddSale(ctx, domain.Sale{LotID: id, SaleDate: "2026-08-01", Qty: 6,
		CleanPerBond: money.New(100000, money.UAH)})
	if err == nil {
		t.Fatal("очікували помилку oversell")
	}
	// валютна невідповідність
	_, err = s.AddSale(ctx, domain.Sale{LotID: id, SaleDate: "2026-08-01", Qty: 1,
		CleanPerBond: money.New(100000, money.USD)})
	if err == nil {
		t.Fatal("очікували помилку валют")
	}
	// нормальний продаж, двічі по 3 — друга має впасти
	if _, err = s.AddSale(ctx, domain.Sale{LotID: id, SaleDate: "2026-08-01", Qty: 3,
		CleanPerBond: money.New(100000, money.UAH), Accrued: money.New(500, money.UAH)}); err != nil {
		t.Fatal(err)
	}
	if _, err = s.AddSale(ctx, domain.Sale{LotID: id, SaleDate: "2026-09-01", Qty: 3,
		CleanPerBond: money.New(100000, money.UAH)}); err == nil {
		t.Fatal("сумарний oversell має падати")
	}
}

func TestDirectoryReplaceAndSearch(t *testing.T) {
	s := openTest(t)
	ctx := context.Background()
	secs := []nbu.Security{
		{Bond: domain.Bond{ISIN: "UA1", Nominal: money.New(100000, money.UAH),
			RateBP: 1655, Maturity: "2027-03-17", Descr: "гривневі"},
			Payments: []domain.Payment{{ISIN: "UA1", PayDate: "2026-09-16",
				Type: domain.PayCoupon, PerBond: money.New(8275, money.UAH)}}},
		{Bond: domain.Bond{ISIN: "US1", Nominal: money.New(100000, money.USD),
			RateBP: 324, Maturity: "2027-09-17", Descr: "доларові"}},
	}
	if err := s.ReplaceDirectory(ctx, secs, time.Now()); err != nil {
		t.Fatal(err)
	}
	found, err := s.SearchBonds(ctx, "", "USD", "", "", 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(found) != 1 || found[0].ISIN != "US1" {
		t.Fatalf("пошук по валюті: %+v", found)
	}
	pays, err := s.PaymentsFor(ctx, []string{"UA1"})
	if err != nil {
		t.Fatal(err)
	}
	if len(pays) != 1 || pays[0].PerBond.Amount() != 8275 {
		t.Fatalf("payments: %+v", pays)
	}
	// повторний replace не дублює
	if err := s.ReplaceDirectory(ctx, secs, time.Now()); err != nil {
		t.Fatal(err)
	}
	all, _ := s.SearchBonds(ctx, "", "", "", "", 10)
	if len(all) != 2 {
		t.Fatalf("після повторного replace: %d паперів", len(all))
	}
}

// Підказка ISIN: погашене — після живого, хоч дата в нього й раніша.
func TestSearchPutsMaturedLast(t *testing.T) {
	s := openTest(t)
	ctx := context.Background()
	today := domain.NewDate(time.Now())
	var secs []nbu.Security
	for isin, mat := range map[string]domain.Date{
		"UAPAST": today.AddDays(-1), "UATODAY": today, "UAFAR": today.AddDays(400),
	} {
		secs = append(secs, nbu.Security{Bond: domain.Bond{ISIN: isin,
			Nominal: money.New(100000, money.UAH), RateBP: 1500, Maturity: mat}})
	}
	if err := s.ReplaceDirectory(ctx, secs, time.Now()); err != nil {
		t.Fatal(err)
	}
	found, err := s.SearchBonds(ctx, "UA", "", "", "", 2)
	if err != nil {
		t.Fatal(err)
	}
	if len(found) != 2 || found[0].ISIN != "UATODAY" || found[1].ISIN != "UAFAR" {
		t.Fatalf("перші рядки підказки: %+v", found)
	}
}

// Папір, що зник із вибірки НБУ, але лежить у лотах, мусить лишитись у
// довіднику разом із МИНУЛИМИ виплатами: без нього лот стає невідомим, і
// з гаманця, XIRR та податкового звіту зникають уже отримані купони й
// погашення — а списання за купівлю лишається. НБУ не зобовʼязаний
// тримати погашені папери вічно.
//
// І навпаки: майбутній графік тримаємо за НБУ (виправлення графіка мусить
// доходити), а папір, якого ніхто не тримає, прибираємо, як і раніше.
func TestReplaceDirectoryKeepsHeldHistory(t *testing.T) {
	s := openTest(t)
	ctx := context.Background()
	past := domain.NewDate(time.Now()).AddDays(-30)
	future := domain.NewDate(time.Now()).AddDays(60)
	held := nbu.Security{
		Bond: domain.Bond{ISIN: "UAHELD", Nominal: money.New(100000, money.UAH),
			RateBP: 1600, Maturity: future, Descr: "у лотах"},
		Payments: []domain.Payment{
			{ISIN: "UAHELD", PayDate: past, Type: domain.PayCoupon, PerBond: money.New(8000, money.UAH)},
			{ISIN: "UAHELD", PayDate: future, Type: domain.PayCoupon, PerBond: money.New(8000, money.UAH)},
		},
	}
	other := nbu.Security{Bond: domain.Bond{ISIN: "UAOTHER", Nominal: money.New(100000, money.UAH),
		RateBP: 1500, Maturity: future, Descr: "нічий"}}
	if err := s.ReplaceDirectory(ctx, []nbu.Security{held, other}, time.Now()); err != nil {
		t.Fatal(err)
	}
	if _, err := s.AddLot(ctx, domain.Lot{ISIN: "UAHELD", Qty: 2,
		PricePerBond: money.New(100000, money.UAH), BuyDate: past.AddDays(-10), Channel: "nord"}); err != nil {
		t.Fatal(err)
	}

	// 1. НБУ віддав графік без минулого купона і з виправленим майбутнім.
	trimmed := held
	trimmed.Payments = []domain.Payment{
		{ISIN: "UAHELD", PayDate: future, Type: domain.PayCoupon, PerBond: money.New(8100, money.UAH)},
	}
	if err := s.ReplaceDirectory(ctx, []nbu.Security{trimmed, other}, time.Now()); err != nil {
		t.Fatal(err)
	}
	pays, err := s.PaymentsFor(ctx, []string{"UAHELD"})
	if err != nil {
		t.Fatal(err)
	}
	got := map[domain.Date]int64{}
	for _, p := range pays {
		got[p.PayDate] = p.PerBond.Amount()
	}
	if got[past] != 8000 {
		t.Errorf("минулий купон тримача зник або змінився: %+v", got)
	}
	if got[future] != 8100 {
		t.Errorf("виправлення майбутнього купона не дійшло: %+v", got)
	}

	// 2. НБУ більше не віддає папір узагалі — тримач лишає його собі,
	// нічий прибирається.
	fresh := nbu.Security{Bond: domain.Bond{ISIN: "UANEW", Nominal: money.New(100000, money.UAH),
		RateBP: 1700, Maturity: future, Descr: "новий"}}
	if err := s.ReplaceDirectory(ctx, []nbu.Security{fresh}, time.Now()); err != nil {
		t.Fatal(err)
	}
	all, err := s.SearchBonds(ctx, "", "", "", "", 10)
	if err != nil {
		t.Fatal(err)
	}
	isins := map[string]bool{}
	for _, b := range all {
		isins[b.ISIN] = true
	}
	if !isins["UAHELD"] || isins["UAOTHER"] || !isins["UANEW"] {
		t.Errorf("після зникнення з вибірки: %v — чекали UAHELD і UANEW без UAOTHER", isins)
	}
	if pays, _ := s.PaymentsFor(ctx, []string{"UAHELD"}); len(pays) != 2 {
		t.Errorf("графік тримача мав лишитись цілим (2 виплати), маємо %d", len(pays))
	}

	// 3. Порожня вибірка — збій джерела, а не порожній ринок: довідник
	// лишається як був.
	if err := s.ReplaceDirectory(ctx, nil, time.Now()); err == nil {
		t.Error("порожня вибірка мала повернути помилку")
	}
	if all, _ := s.SearchBonds(ctx, "", "", "", "", 10); len(all) != 2 {
		t.Errorf("порожня вибірка зачепила довідник: %d паперів", len(all))
	}
}

func TestSettingsRatesSnapshotsStatuses(t *testing.T) {
	s := openTest(t)
	ctx := context.Background()
	if err := s.SetSetting(ctx, "monthly_target_uah", "500000"); err != nil {
		t.Fatal(err)
	}
	v, _ := s.GetSetting(ctx, "monthly_target_uah")
	if v != "500000" {
		t.Fatalf("setting: %s", v)
	}
	if err := s.SaveRate(ctx, "USD", 441234, "2026-07-15"); err != nil {
		t.Fatal(err)
	}
	r, _ := s.LatestRate(ctx, "USD")
	if r != 441234 {
		t.Fatalf("rate: %d", r)
	}
	if err := s.SaveSnapshot(ctx, Snapshot{Date: "2026-07-15", InvestedUAH: 100,
		NominalUAHEq: 200, USDShareBP: 5000, MonthTargetUAH: 500000,
		FundsUAH: 900}); err != nil {
		t.Fatal(err)
	}
	if err := s.SaveSnapshot(ctx, Snapshot{Date: "2026-07-15", InvestedUAH: 150,
		NominalUAHEq: 250, USDShareBP: 5100, UninvestedUAH: 10, MonthTargetUAH: 600000,
		FundsUAH: 950}); err != nil {
		t.Fatal(err) // upsert того ж дня
	}
	if snaps, serr := s.ListSnapshots(ctx, "", ""); serr != nil || len(snaps) != 1 ||
		snaps[0].FundsUAH != 950 {
		t.Fatalf("знімок після upsert: %+v (%v)", snaps, serr)
	}
	if err := s.SetPaymentStatus(ctx, "UA1", "2026-09-16", "received"); err != nil {
		t.Fatal(err)
	}
	st, _ := s.PaymentStatuses(ctx)
	if st["UA1|2026-09-16"] != "received" {
		t.Fatalf("status: %+v", st)
	}
	if err := s.SetPaymentStatus(ctx, "UA1", "2026-09-16", "spent"); err == nil {
		t.Fatal("невалідний статус має падати")
	}
	// Скасування прибирає рядок; повторне — не помилка (нічого знімати).
	if err := s.ClearPaymentStatus(ctx, "UA1", "2026-09-16"); err != nil {
		t.Fatal(err)
	}
	st, _ = s.PaymentStatuses(ctx)
	if _, ok := st["UA1|2026-09-16"]; ok {
		t.Fatalf("після скасування статусу не має бути: %+v", st)
	}
	if err := s.ClearPaymentStatus(ctx, "UA1", "2026-09-16"); err != nil {
		t.Fatal("повторне скасування має бути безшумним")
	}
}

// Міграція 0015 виводить прапорець із ДОКАЗУ: вклад, який уже
// поповнювали, поповнюваний за визначенням — інакше після оновлення
// користувач мусив би вручну відновлювати те, що видно з даних.
// Міграція 0017 звела «перевкладено» до «отримано», а 0044 закрила
// значення й у самій схемі. Обидва однаково означали «гроші надійшли» —
// різниця була лише в дисциплінарній позначці, яку прибрано. Виплата не
// має ані зникнути, ані втратити позначку: інакше після оновлення вона
// перестала б бути зарахованою на рахунок, і баланс просів би рівно на неї.
//
// ТЕСТ ЗМІНИВСЯ РАЗОМ ІЗ 0044, і це варто сказати. Доти він відтворював
// стан «до 0017», вписуючи 'reinvested' повз SetPaymentStatus прямо в
// таблицю. Тепер так не можна — і саме це й перевіряємо: CHECK більше не
// пускає старе значення взагалі, тож єдиний шлях, яким воно могло
// повернутись (відновлення старого дампа), закриває ImportAll.
func TestReinvestedStatusRejectedBySchema(t *testing.T) {
	ctx := context.Background()
	s, err := Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	// Схема більше не приймає старий статус НАВІТЬ повз домен.
	if _, err := s.db.ExecContext(ctx, `INSERT INTO payment_status(isin, pay_date, status, marked_at)
		VALUES('UA4000227748','2026-07-20','reinvested','2026-07-20T10:00:00Z')`); err == nil {
		t.Error("схема пустила 'reinvested' — CHECK з 0044 не діє")
	}

	if err := s.SetPaymentStatus(ctx, "UA4000227748", "2026-07-20", "reinvested"); err == nil {
		t.Error("«перевкладено» мало бути відхилено")
	}
	if err := s.SetPaymentStatus(ctx, "UA4000227748", "2026-09-16", "received"); err != nil {
		t.Errorf("«отримано» мало пройти: %v", err)
	}
}

// TestOldBackupWithReinvestedRestores — дамп, зроблений ДО 0017,
// відновлюється, а не падає на CHECK.
//
// Ціна помилки тут максимальна з можливих: ImportAll — одна транзакція, і
// один старий рядок статусу відкотив би ВСЕ відновлення, тобто людина з
// дампом дворічної давнини не змогла б повернути нічого взагалі.
func TestOldBackupWithReinvestedRestores(t *testing.T) {
	ctx := context.Background()
	s, err := Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	b := &Backup{
		Schema: BackupSchema,
		PaymentStatus: []BackupPayStatus{
			{ISIN: "UA4000227748", PayDate: "2026-07-20", Status: "reinvested", MarkedAt: "2026-07-20T10:00:00Z"},
			{ISIN: "UA4000227748", PayDate: "2026-09-16", Status: "received", MarkedAt: "2026-09-16T10:00:00Z"},
		},
	}
	if err := s.ImportAll(ctx, b); err != nil {
		t.Fatalf("старий дамп не відновився: %v", err)
	}
	got, err := s.PaymentStatuses(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 {
		t.Fatalf("жодна виплата не мала зникнути, маємо %d: %v", len(got), got)
	}
	for key, st := range got {
		if st != "received" {
			t.Errorf("%s: статус %q, очікували received", key, st)
		}
	}
}

func TestReplenishableBackfilledFromExistingTopups(t *testing.T) {
	ctx := context.Background()
	s, err := Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	mk := func(bank string) int64 {
		id, err := s.AddTermDeposit(ctx, domain.Deposit{
			Bank: bank, Currency: "UAH", Principal: 10000000, RateBP: 1600,
			OpenDate: "2026-01-15", MaturityDate: "2027-01-15",
			Payout: domain.PayoutEnd, TaxBP: 1950,
		})
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	withTopup := mk("ПРУТ")
	plain := mk("Приват")
	if _, err := s.AddDepositTopup(ctx, domain.DepositTopup{
		DepositID: withTopup, Date: "2026-02-15", Amount: 10000000,
	}); err != nil {
		t.Fatal(err)
	}

	// Проганяємо backfill так, як це зробила б міграція на живій БД:
	// колонка вже є (0015 застосувалась при Open), тож імітуємо стан
	// «до неї» — скидаємо прапорець і повторюємо UPDATE з міграції.
	if _, err := s.db.ExecContext(ctx, `UPDATE term_deposits SET replenishable=0`); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.ExecContext(ctx, `UPDATE term_deposits SET replenishable = 1
		WHERE id IN (SELECT DISTINCT deposit_id FROM deposit_topups)`); err != nil {
		t.Fatal(err)
	}

	deps, err := s.ListTermDeposits(ctx)
	if err != nil {
		t.Fatal(err)
	}
	got := map[int64]bool{}
	for _, d := range deps {
		got[d.ID] = d.Replenishable
	}
	if !got[withTopup] {
		t.Error("вклад із поповненням мав стати поповнюваним")
	}
	if got[plain] {
		t.Error("вклад без поповнень мав лишитись непоповнюваним")
	}
}

// Статус виплати лишається рівно один.
//
// На цьому тримається domain.Arrived: доти три копії предиката
// перевіряли різне («received»/«reinvested» проти будь-якого непорожнього),
// і розійтись вони не могли саме тому, що інших значень у базі не буває —
// CHECK у міграції 0001, UPDATE у 0017 і ця перевірка. Щойно з'явиться
// третій статус, злиття доведеться переглянути свідомо, а не виявити
// потім за розбіжністю звітів.
func TestPaymentStatusAcceptsOnlyReceived(t *testing.T) {
	s := openTest(t)
	ctx := context.Background()
	if err := s.SetPaymentStatus(ctx, "UA1", "2026-07-15", "received"); err != nil {
		t.Fatalf("«received» мав прийнятись: %v", err)
	}
	for _, bad := range []string{"reinvested", "pending", "", "RECEIVED"} {
		if err := s.SetPaymentStatus(ctx, "UA1", "2026-07-15", bad); err == nil {
			t.Errorf("статус %q мав бути відхилений", bad)
		}
	}
}

// Знімок мусить пережити повний цикл БЕЗ втрат у жодній колонці.
//
// Колонку доводилось вписувати у вісім місць, і десять із них ламались
// тихо. Найтихіше — перелік ON CONFLICT: пропущена там колонка
// вставляється, але при повторному записі того самого дня не оновлюється
// НІКОЛИ. Далі позиційні Scan і VALUES(?,…), де сусідні int64 можна
// поміняти місцями без наслідків для компілятора.
//
// Тому кожна колонка отримує СВОЄ, помітно різне значення: збіг двох
// сусідніх приховав би саме ту помилку, заради якої тест і написаний.
func TestSnapshotSurvivesEveryColumn(t *testing.T) {
	s := openTest(t)
	ctx := context.Background()

	cols := SnapshotColumns()
	var sn Snapshot
	sn.Date = "2026-07-15"
	for i, c := range cols {
		// 1001, 2002, 3003… — і різні, і не схожі на індекс.
		setSnapshotValue(t, &sn, c, int64((i+1)*1001))
	}

	if err := s.SaveSnapshot(ctx, sn); err != nil {
		t.Fatal(err)
	}
	check := func(stage string, got []Snapshot) {
		t.Helper()
		if len(got) != 1 {
			t.Fatalf("%s: очікували один знімок, маємо %d", stage, len(got))
		}
		for i, c := range cols {
			want := int64((i + 1) * 1001)
			if v := SnapshotValue(&got[0], c); v != want {
				t.Errorf("%s: колонка %s = %d, чекали %d", stage, c, v, want)
			}
		}
	}
	got, err := s.ListSnapshots(ctx, "", "")
	if err != nil {
		t.Fatal(err)
	}
	check("після запису", got)

	// Повторний запис того самого дня — саме тут мовчить забутий
	// ON CONFLICT. Значення зсуваємо, щоб «не оновилось» було видно.
	for i, c := range cols {
		setSnapshotValue(t, &sn, c, int64((i+1)*1001)+7)
	}
	if err := s.SaveSnapshot(ctx, sn); err != nil {
		t.Fatal(err)
	}
	got, err = s.ListSnapshots(ctx, "", "")
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 {
		t.Fatalf("upsert мав лишити один рядок, маємо %d", len(got))
	}
	for i, c := range cols {
		want := int64((i+1)*1001) + 7
		if v := SnapshotValue(&got[0], c); v != want {
			t.Errorf("повторний запис: колонка %s лишилась %d замість %d — "+
				"її немає в ON CONFLICT DO UPDATE SET", c, v, want)
		}
	}

	// І бекап: забута там колонка означає, що відновлення її мовчки
	// обнуляє — це вже двічі ставалось.
	dump, err := s.ExportAll(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.ImportAll(ctx, dump); err != nil {
		t.Fatal(err)
	}
	got, err = s.ListSnapshots(ctx, "", "")
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 {
		t.Fatalf("після відновлення мав лишитись один знімок, маємо %d", len(got))
	}
	for i, c := range cols {
		want := int64((i+1)*1001) + 7
		if v := SnapshotValue(&got[0], c); v != want {
			t.Errorf("бекап загубив колонку %s: %d замість %d", c, v, want)
		}
	}
}

// setSnapshotValue — запис у поле за іменем колонки. Тестовий двійник
// SnapshotValue; окремо, бо в проді писати знімок по імені нікому не треба.
func setSnapshotValue(t *testing.T, sn *Snapshot, col string, v int64) {
	t.Helper()
	for _, c := range snapshotCols {
		if c.Name == col {
			*c.Ptr(sn) = v
			return
		}
	}
	t.Fatalf("невідома колонка %q", col)
}

// Реєстр колонок мусить показувати на поле з тим самим іменем.
//
// Круговий тест вище цього не побачить: якщо переставити два вказівники
// місцями, запис і читання підуть тим самим переплутаним шляхом і
// зійдуться. А в БАЗІ при цьому лежатиме колонка funds_uah зі значенням
// вкладів — і саме так воно й поїде в /api/snapshots під чужим ключем.
//
// Тому звіряємо реєстр зі структурою напряму: json-тег поля мусить
// збігатися з іменем колонки, на яке вказує акцесор.
func TestSnapshotRegistryPointsAtMatchingField(t *testing.T) {
	typ := reflect.TypeOf(Snapshot{})
	byTag := map[string]int{}
	for i := 0; i < typ.NumField(); i++ {
		tag := strings.Split(typ.Field(i).Tag.Get("json"), ",")[0]
		if tag != "" && tag != "-" {
			byTag[tag] = i
		}
	}
	for _, c := range snapshotCols {
		idx, ok := byTag[c.Name]
		if !ok {
			t.Errorf("колонка %q не має поля з таким json-тегом", c.Name)
			continue
		}
		var sn Snapshot
		const sentinel = 987654
		*c.Ptr(&sn) = sentinel
		got := reflect.ValueOf(sn).Field(idx).Int()
		if got != sentinel {
			t.Errorf("колонка %q пише не у своє поле: %s лишилось %d",
				c.Name, typ.Field(idx).Name, got)
		}
	}
	if len(snapshotCols)+1 != len(byTag) {
		t.Errorf("колонок %d + date, а полів зі json-тегом %d — щось описане лише з одного боку",
			len(snapshotCols), len(byTag))
	}
}

// TestRatePointOnOrBeforeCarriesItsDate — курс приходить разом із датою,
// з якої його взято.
//
// Сама дата важить не менше за число. Історія накопичена ПОМІСЯЧНО за
// десять років назад і поденно лише вперед, тож для події 2019 року
// найближча попередня точка може відставати на тижні. Без дати це
// відставання невидиме, і оцінка виглядає як факт; із датою викликач
// може його виміряти й сказати вголос (див. asOfRates у internal/api).
func TestRatePointOnOrBeforeCarriesItsDate(t *testing.T) {
	s := openTest(t)
	ctx := context.Background()
	if err := s.SaveRate(ctx, money.USD, 27_0000, "2022-02-01"); err != nil {
		t.Fatal(err)
	}
	if err := s.SaveRate(ctx, money.USD, 44_0000, "2026-07-15"); err != nil {
		t.Fatal(err)
	}

	// Подія між точками бере ПОПЕРЕДНЮ: наступна оцінювала б минуле
	// курсом, якого тоді ще не існувало.
	p, err := s.RatePointOnOrBefore(ctx, money.USD, "2022-03-20")
	if err != nil {
		t.Fatal(err)
	}
	if p.RateE4 != 27_0000 || p.Date != domain.Date("2022-02-01") {
		t.Errorf("між точками: %+v", p)
	}

	// Точний збіг — сам себе.
	if p, _ := s.RatePointOnOrBefore(ctx, money.USD, "2026-07-15"); p.RateE4 != 44_0000 {
		t.Errorf("точний збіг: %+v", p)
	}

	// До початку історії — порожньо, а не мовчазна підміна найближчим
	// НАСТУПНИМ курсом.
	if p, _ := s.RatePointOnOrBefore(ctx, money.USD, "2019-01-01"); p.RateE4 != 0 || p.Date != "" {
		t.Errorf("до початку історії: %+v", p)
	}
}

// Рядок, старший за колонку 0061, мусить читатись як −1, а не як 0.
//
// Це ЄДИНА властивість, заради якої в eur_share_bp узагалі заведено
// сентинел, і вона не покривається сусіднім TestSnapshotSurvivesEveryColumn:
// той пише всі колонки й перевіряє, що жодна не загубилась, тобто ніколи
// не бачить рядка, у якому колонки не було.
//
// Ціна помилки тут не арифметична, а смислова: 0 % — законна частка
// («євро немає»), тож DEFAULT 0 звів би докупи «тоді не рахували» і «тоді
// не було», і обидва екрани намалювали б рівну лінію нуля за всю історію
// як вимір. Тест імітує саме той рядок — вставка повз реєстр, без згадки
// про колонку, — бо саме так виглядають знімки, записані до міграції.
func TestSnapshotEURShareIsUnknownBeforeItsColumn(t *testing.T) {
	s := openTest(t)
	ctx := context.Background()

	if _, err := s.db.ExecContext(ctx,
		`INSERT INTO snapshots (portfolio_id, date, invested_uah, nominal_uah_eq,
		                        usd_share_bp, uninvested_uah)
		 VALUES (?,?,?,?,?,?)`,
		s.pid, "2026-07-15", 100, 200, 4200, 0); err != nil {
		t.Fatal(err)
	}

	got, err := s.ListSnapshots(ctx, "", "")
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 {
		t.Fatalf("очікували один знімок, маємо %d", len(got))
	}
	if got[0].EURShareBP != -1 {
		t.Errorf("eur_share_bp = %d, чекали −1: DEFAULT 0 зробив би «не "+
			"рахували» нерозрізнимим від виміряного нуля («євро немає»), "+
			"і історія показала б рівну лінію нуля як вимір",
			got[0].EURShareBP)
	}
	// А долар у тому самому рядку виміряний — на ньому колонка є з 0001,
	// і сентинела в нього немає й бути не повинно.
	if got[0].USDShareBP != 4200 {
		t.Errorf("usd_share_bp = %d, чекали 4200", got[0].USDShareBP)
	}
}

// База й копії перед міграціями — 0600: у таблиці secrets відкритим
// текстом лежать токени Cloudflare і ключ сертифіката.
func TestOpenTightensFileModes(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "t.db")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	s.Close()
	old := path + ".pre-0001_init"
	if err := os.WriteFile(old, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, 0o644); err != nil {
		t.Fatal(err)
	}
	s, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	for _, p := range []string{path, old} {
		fi, err := os.Stat(p)
		if err != nil {
			t.Fatal(err)
		}
		if m := fi.Mode().Perm(); m != 0o600 {
			t.Errorf("%s: права %o, чекали 600", filepath.Base(p), m)
		}
	}
}

// Неповна вибірка (обірвана відповідь, урізаний ендпойнт) — збій джерела,
// як і порожня: довідник лишається як був. Порожній графік паперу —
// відповідь без графіка, а не «виплат не буде»: майбутні купони тримача
// лишаються.
func TestReplaceDirectoryRefusesPartialAndKeepsScheduleOnEmpty(t *testing.T) {
	s := openTest(t)
	ctx := context.Background()
	future := domain.NewDate(time.Now()).AddDays(90)
	mk := func(i int) nbu.Security {
		isin := fmt.Sprintf("UA%010d", i)
		return nbu.Security{Bond: domain.Bond{ISIN: isin, Nominal: money.New(100000, money.UAH),
			RateBP: 1600, Maturity: future},
			Payments: []domain.Payment{{ISIN: isin, PayDate: future, Type: domain.PayCoupon,
				PerBond: money.New(8000, money.UAH)}}}
	}
	var full []nbu.Security
	for i := 0; i < 25; i++ {
		full = append(full, mk(i))
	}
	if err := s.ReplaceDirectory(ctx, full, time.Now()); err != nil {
		t.Fatal(err)
	}
	if err := s.ReplaceDirectory(ctx, full[:10], time.Now()); err == nil {
		t.Error("10 паперів замість 25 мали бути відмовою")
	}
	if all, _ := s.SearchBonds(ctx, "", "", "", "", 100); len(all) != 25 {
		t.Errorf("неповна вибірка зачепила довідник: %d паперів", len(all))
	}
	// Звичайне звуження (один папір погасили) — проходить.
	if err := s.ReplaceDirectory(ctx, full[:24], time.Now()); err != nil {
		t.Errorf("звуження на один папір — не збій: %v", err)
	}

	isin := full[0].Bond.ISIN
	if _, err := s.AddLot(ctx, domain.Lot{ISIN: isin, Qty: 1,
		PricePerBond: money.New(100000, money.UAH), BuyDate: domain.NewDate(time.Now()), Channel: "nord"}); err != nil {
		t.Fatal(err)
	}
	noSchedule := append([]nbu.Security(nil), full[:24]...)
	noSchedule[0].Payments = nil
	if err := s.ReplaceDirectory(ctx, noSchedule, time.Now()); err != nil {
		t.Fatal(err)
	}
	if pays, _ := s.PaymentsFor(ctx, []string{isin}); len(pays) != 1 {
		t.Errorf("порожній графік стер майбутній купон тримача: %+v", pays)
	}
}

// День позначки — перший: повторна (кнопка сповіщення після кнопки в застосунку)
// його не зсуває, бо ним датовано самі гроші. Знята й поставлена наново — вже інша.
func TestPaymentMarkKeepsFirstDay(t *testing.T) {
	s := openTest(t)
	ctx := context.Background()
	today := domain.NewDate(time.Now())
	const isin, due = "UA4000239016", domain.Date("2031-01-20")
	mark := func() {
		t.Helper()
		if err := s.SetPaymentStatus(ctx, isin, due, domain.StatusReceived); err != nil {
			t.Fatal(err)
		}
	}
	want := func(when string, day domain.Date) {
		t.Helper()
		days, err := s.PaymentMarkDays(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if got := days[isin+"|"+string(due)]; got != day {
			t.Errorf("%s: день позначки %s, чекали %s", when, got, day)
		}
	}
	mark()
	want("одразу", today)
	if _, err := s.db.ExecContext(ctx, `UPDATE payment_status SET marked_at='2030-12-24T12:00:00Z'`); err != nil {
		t.Fatal(err)
	}
	mark()
	want("повторно", "2030-12-24")
	if err := s.ClearPaymentStatus(ctx, isin, due); err != nil {
		t.Fatal(err)
	}
	mark()
	want("після скасування", today)

	// День — за годинником сервера, хоч мить у базі й в UTC: пів на першу ночі
	// належить уже новому дню.
	local := time.Local
	t.Cleanup(func() { time.Local = local })
	time.Local = time.FixedZone("", 2*3600)
	if err := s.ClearPaymentStatus(ctx, isin, due); err != nil {
		t.Fatal(err)
	}
	if err := s.MarkReceived(ctx, isin, due, time.Date(2030, 12, 24, 0, 30, 0, 0, time.Local)); err != nil {
		t.Fatal(err)
	}
	want("одразу після півночі", "2030-12-24")
}
