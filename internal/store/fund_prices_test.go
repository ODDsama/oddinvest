package store

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/ODDsama/oddinvest/internal/domain"

	money "github.com/Rhymond/go-money"
)

// seedFund заводить фонд першою операцією — рівно так, як він і зʼявляється
// в житті: окремого POST у довідника немає.
func seedFund(t *testing.T, s *Store, name string) int64 {
	t.Helper()
	ctx := context.Background()
	if _, err := s.AddFundOp(ctx, domain.FundOp{
		Date: "2026-01-10", Fund: name, Kind: domain.FundBuy,
		Qty: 5, Amount: 500000, Currency: money.UAH,
	}); err != nil {
		t.Fatal(err)
	}
	funds, err := s.ListFunds(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range funds {
		if f.Name == name {
			return f.ID
		}
	}
	t.Fatalf("фонд %q не завівся", name)
	return 0
}

// Дві позначки на один день — не історія, а суперечність: лишається одна, і
// виграє остання.
func TestFundPricesUniquePerDayOverwrites(t *testing.T) {
	ctx := context.Background()
	s := openTest(t)
	id := seedFund(t, s, "МілТех")

	for _, price := range []int64{1_000_000, 1_060_000} {
		if _, err := s.AddFundPricePoints(ctx, id, []domain.FundPrice{
			{Date: "2026-07-10", Price: price},
		}); err != nil {
			t.Fatal(err)
		}
	}
	got, err := s.ListFundPrices(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 {
		t.Fatalf("на один день мала лишитись одна точка, маємо %d", len(got))
	}
	if got[0].Price != 1_060_000 {
		t.Errorf("виграти мала остання ціна, маємо %d", got[0].Price)
	}
	if got[0].FundID != id || got[0].Fund != "МілТех" {
		t.Errorf("точка мала знати свій фонд і за id, і за назвою: %+v", got[0])
	}
}

// Пачка або заходить уся, або не заходить зовсім: половина вклеєної історії
// гірша за жодну, бо на ній порахувалась би дохідність за відрізок, якого
// ніхто не вибирав.
func TestFundPricesBadRowRejectsWholeBatch(t *testing.T) {
	ctx := context.Background()
	s := openTest(t)
	id := seedFund(t, s, "МілТех")

	_, err := s.AddFundPricePoints(ctx, id, []domain.FundPrice{
		{Date: "2026-07-10", Price: 1_000_000},
		{Date: "10.07.2026", Price: 1_060_000},
	})
	if err == nil {
		t.Fatal("зіпсована дата мала завалити пачку")
	}
	if !strings.Contains(err.Error(), "рядок 2") {
		t.Errorf("помилка мала назвати номер рядка, маємо %q", err)
	}
	got, _ := s.ListFundPrices(ctx) //nolint:errcheck // помилку читання перевіряє сусідній тест
	if len(got) != 0 {
		t.Errorf("не мало залишитись жодної точки, маємо %d", len(got))
	}
}

// Перенесення точки на зайняту дату — зіткнення з наявним записом, а не
// помилка вводу: 409, а не 400.
func TestFundPriceUpdateToBusyDateConflicts(t *testing.T) {
	ctx := context.Background()
	s := openTest(t)
	id := seedFund(t, s, "МілТех")
	if _, err := s.AddFundPricePoints(ctx, id, []domain.FundPrice{
		{Date: "2026-07-10", Price: 1_000_000},
		{Date: "2026-08-10", Price: 1_060_000},
	}); err != nil {
		t.Fatal(err)
	}
	pts, err := s.ListFundPrices(ctx)
	if err != nil {
		t.Fatal(err)
	}
	err = s.UpdateFundPricePoint(ctx, domain.FundPrice{
		ID: pts[1].ID, Date: pts[0].Date, Price: 999_000,
	})
	if !errors.Is(err, ErrConflict) {
		t.Fatalf("очікували ErrConflict, маємо %v", err)
	}
}

// Позначки тримаються за fund_id, тож виправлення описки в назві їх не
// відчіпляє — саме заради цього 0010 і перебудувала fund_ops.
func TestRenameFundKeepsPrices(t *testing.T) {
	ctx := context.Background()
	s := openTest(t)
	id := seedFund(t, s, "МілТэх")
	if _, err := s.AddFundPricePoints(ctx, id, []domain.FundPrice{
		{Date: "2026-07-10", Price: 1_060_000},
	}); err != nil {
		t.Fatal(err)
	}
	if err := s.RenameFund(ctx, id, Fund{Name: "Inzhur MilTech", Currency: money.UAH}); err != nil {
		t.Fatal(err)
	}
	got, err := s.ListFundPrices(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].Fund != "Inzhur MilTech" || got[0].Price != 1_060_000 {
		t.Fatalf("позначка мала пережити перейменування: %+v", got)
	}
}

// Назву з виписки перейменування лишає лише фондові, який виписка вела, і лише
// першу: далі назви вже свої. Копія, знята до цієї колонки, її не стирає.
func TestRenameFundKeepsStatementName(t *testing.T) {
	ctx := context.Background()
	s := openTest(t)
	statementName := func(id int64) string {
		t.Helper()
		funds, err := s.ListFunds(ctx)
		if err != nil {
			t.Fatal(err)
		}
		for _, f := range funds {
			if f.ID == id {
				return f.ImportName
			}
		}
		t.Fatalf("фонду %d немає", id)
		return ""
	}
	id := seedFund(t, s, "Фонд Альфа")
	rename := func(name string) {
		t.Helper()
		if err := s.RenameFund(ctx, id, Fund{Name: name, Currency: money.UAH}); err != nil {
			t.Fatal(err)
		}
	}
	buyAt := func(broker, fund string) {
		t.Helper()
		if _, err := s.AddFundOp(ctx, domain.FundOp{Date: "2026-07-01", Fund: fund, Kind: domain.FundBuy,
			Qty: 1, Amount: 1000, Currency: money.UAH, Broker: broker}); err != nil {
			t.Fatal(err)
		}
	}
	buyAt("ICU", "Фонд Альфа")
	rename("Альфа")
	if got := statementName(id); got != "" {
		t.Errorf("виписка цього фонду не вела, а назву записано: %q", got)
	}
	buyAt("inzhur", "Альфа")
	if err := s.MarkStatementBroker(ctx, "inzhur"); err != nil {
		t.Fatal(err)
	}
	rename("Альфа") // правка сусіднього поля назви не міняє
	if got := statementName(id); got != "" {
		t.Errorf("назва та сама, а записано %q", got)
	}
	rename("А")
	rename("А2")
	if got := statementName(id); got != "Альфа" {
		t.Errorf("назва з виписки %q, чекали «Альфа»", got)
	}

	// Позначка ціни лишає фонд у каталозі й під час відновлення.
	if _, err := s.AddFundPricePoints(ctx, id, []domain.FundPrice{{Date: "2026-07-10", Price: 100_000}}); err != nil {
		t.Fatal(err)
	}
	dump, err := s.ExportAll(ctx)
	if err != nil {
		t.Fatal(err)
	}
	dump.Funds[0].ImportName = ""
	if err := s.ImportAll(ctx, dump); err != nil {
		t.Fatal(err)
	}
	if got := statementName(id); got != "Альфа" {
		t.Errorf("давня копія стерла назву з виписки: %q", got)
	}
}

// Копія повертає той самий фонд, хоч би між нею й відновленням його
// перейменували: рядок у каталозі один, з назвою з копії, і виписка знає його
// далі. Другий рядок ділив би позицію, а наступна виписка записала б те, що вже
// є, ще раз. Фонд тримає в каталозі позначка ціни.
func TestRestoreFindsRenamedFund(t *testing.T) {
	ctx := context.Background()
	const was, now = "Фонд Альфа", "Альфа"
	var s *Store
	var id int64
	base := func(t *testing.T) {
		s = openTest(t)
		id = seedFund(t, s, was)
		if _, err := s.AddFundOp(ctx, domain.FundOp{Date: "2026-07-01", Fund: was, Kind: domain.FundBuy,
			Qty: 1, Amount: 1000, Currency: money.UAH, Broker: "inzhur"}); err != nil {
			t.Fatal(err)
		}
		if err := s.MarkStatementBroker(ctx, "inzhur"); err != nil {
			t.Fatal(err)
		}
		if _, err := s.AddFundPricePoints(ctx, id, []domain.FundPrice{{Date: "2026-07-10", Price: 100_000}}); err != nil {
			t.Fatal(err)
		}
	}
	rename := func(t *testing.T, name string) {
		t.Helper()
		if err := s.RenameFund(ctx, id, Fund{Name: name, Currency: money.UAH}); err != nil {
			t.Fatal(err)
		}
	}
	dump := func(t *testing.T) *Backup {
		t.Helper()
		b, err := s.ExportAll(ctx)
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	restore := func(t *testing.T, b *Backup) {
		t.Helper()
		if err := s.ImportAll(ctx, b); err != nil {
			t.Fatal(err)
		}
	}
	for _, c := range []struct {
		name, want string
		run        func(t *testing.T)
	}{
		{"копія, старша за перейменування", was, func(t *testing.T) {
			old := dump(t)
			rename(t, now)
			restore(t, old)
		}},
		{"а потім новіша", now, func(t *testing.T) {
			old := dump(t)
			rename(t, now)
			fresh := dump(t)
			restore(t, old)
			restore(t, fresh)
		}},
		{"назву після копії повернули", now, func(t *testing.T) {
			rename(t, now)
			fresh := dump(t)
			rename(t, was)
			restore(t, fresh)
		}},
		{"база перейменування не знала", now, func(t *testing.T) {
			rename(t, now)
			fresh := dump(t)
			base(t)
			restore(t, fresh)
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			base(t)
			c.run(t)
			funds, err := s.ListFunds(ctx)
			if err != nil {
				t.Fatal(err)
			}
			if len(funds) != 1 || funds[0].Name != c.want || cmp.Or(funds[0].ImportName, funds[0].Name) != was {
				t.Fatalf("чекали один фонд «%s», у виписці «%s»: %+v", c.want, was, funds)
			}
			ops, err := s.ListFundOps(ctx)
			if err != nil {
				t.Fatal(err)
			}
			if len(ops) != 2 || ops[0].Fund != c.want || ops[1].Fund != c.want {
				t.Errorf("операції: %+v", ops)
			}
		})
	}

	// Два фонди копії не зливаються, хоч у базі виписка вела той самий під
	// назвою одного з них.
	t.Run("два різні фонди", func(t *testing.T) {
		base(t)
		seedFund(t, s, now)
		both := dump(t)
		base(t)
		rename(t, now)
		restore(t, both)
		ops, err := s.ListFundOps(ctx)
		if err != nil {
			t.Fatal(err)
		}
		count := map[string]int{}
		for _, op := range ops {
			count[op.Fund]++
		}
		if len(count) != 2 || count[was] != 2 || count[now] != 1 {
			t.Errorf("операцій у «%s» мало бути 2, у «%s» — 1: %v", was, now, count)
		}
	})
}

// Видалення фонду з позначками відмовляє СВОЇМИ словами. Без цієї
// перевірки воно падало б сирою помилкою FK — тобто казало б те саме,
// тільки незрозуміло. Каскаду тут немає навмисно: фонд можна прибрати з
// довідника й помилково, а разом із ним пішла б історія, якої немає більше
// ніде.
func TestDeleteFundRefusesWithPrices(t *testing.T) {
	ctx := context.Background()
	s := openTest(t)
	id := seedFund(t, s, "МілТех")
	// Операції прибираємо — щоб спрацювала саме перевірка позначок.
	ops, err := s.ListFundOps(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, o := range ops {
		if err := s.DeleteFundOp(ctx, o.ID); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.AddFundPricePoints(ctx, id, []domain.FundPrice{
		{Date: "2026-07-10", Price: 1_060_000},
	}); err != nil {
		t.Fatal(err)
	}
	err = s.DeleteFund(ctx, id)
	if err == nil || !strings.Contains(err.Error(), "1 позначка ціни") {
		t.Fatalf("очікували відмову з поясненням, маємо %v", err)
	}
}

// Бекап возить позначки цілими. Без цього поля відновлення тихо повертало б
// ринкову вартість до собівартості, а дохідність — до нуля.
func TestBackupRoundTripKeepsFundPrices(t *testing.T) {
	ctx := context.Background()
	src := openTest(t)
	id := seedFund(t, src, "Inzhur MilTech")
	if _, err := src.AddFundPricePoints(ctx, id, []domain.FundPrice{
		{Date: "2025-07-01", Price: 850_000},
		{Date: "2026-07-01", Price: 1_060_000},
	}); err != nil {
		t.Fatal(err)
	}

	dump, err := src.ExportAll(ctx)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(dump)
	if err != nil {
		t.Fatal(err)
	}
	var onDisk Backup
	if err := json.Unmarshal(raw, &onDisk); err != nil {
		t.Fatal(err)
	}

	dst := openTest(t)
	if err := dst.ImportAll(ctx, &onDisk); err != nil {
		t.Fatalf("імпорт: %v", err)
	}
	got, err := dst.ListFundPrices(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 {
		t.Fatalf("після відновлення %d позначок замість 2", len(got))
	}
	if got[0].Date != "2025-07-01" || got[0].Price != 850_000 ||
		got[1].Date != "2026-07-01" || got[1].Price != 1_060_000 {
		t.Errorf("позначки приїхали не ті: %+v", got)
	}
	if got[0].Fund != "Inzhur MilTech" {
		t.Errorf("позначка мала привʼязатись до свого фонду, маємо %q", got[0].Fund)
	}
}

// Відновлення бази, що вже має позначки, НЕ падає на FK. Ловить забуту
// fund_prices у переліку DELETE FROM: без неї DELETE FROM funds упирається
// у зовнішній ключ, і відновлення відмовляє цілком.
func TestImportOverExistingFundPrices(t *testing.T) {
	ctx := context.Background()
	src := openTest(t)
	seedFund(t, src, "Inzhur REIT")
	dump, err := src.ExportAll(ctx)
	if err != nil {
		t.Fatal(err)
	}

	dst := openTest(t)
	id := seedFund(t, dst, "МілТех")
	if _, err := dst.AddFundPricePoints(ctx, id, []domain.FundPrice{
		{Date: "2026-07-10", Price: 1_060_000},
	}); err != nil {
		t.Fatal(err)
	}
	if err := dst.ImportAll(ctx, dump); err != nil {
		t.Fatalf("відновлення поверх наявних позначок мало пройти: %v", err)
	}
	got, err := dst.ListFundPrices(ctx)
	if err != nil {
		t.Fatal(err)
	}
	// Позначки ціни — спільні факти про фонд (0034), а не дані портфеля:
	// відновлення одного портфеля їх не стирає (pruneOrphanFundsIn лишає
	// фонд, у якого є позначки). Доти воно їх стирало — і з ними ціни,
	// вписані руками для сусіднього портфеля.
	if len(got) != 1 || got[0].Fund != "МілТех" {
		t.Errorf("позначка МілТех мала пережити відновлення чужого дампу: %+v", got)
	}
}

// Вид фонду перевіряється в СХОВИЩІ, а не лише в обробнику, бо писати в
// довідник уміє ще й відновлення бекапу.
func TestFundKindValidated(t *testing.T) {
	ctx := context.Background()
	s := openTest(t)
	id := seedFund(t, s, "Inzhur REIT")
	base := Fund{Name: "Inzhur REIT", Currency: money.UAH, PayoutDay: 10}

	ok := base
	ok.Kind = FundReinvesting
	if err := s.RenameFund(ctx, id, ok); err != nil {
		t.Fatalf("фонд, що докуповує сертифікати, мав прийнятись: %v", err)
	}

	// Без дня виплати такий фонд мовчки не породив би жодного потоку —
	// налаштування виглядало б увімкненим, не роблячи нічого.
	noDay := base
	noDay.Kind, noDay.PayoutDay = FundReinvesting, 0
	if err := s.RenameFund(ctx, id, noDay); err == nil {
		t.Error("реінвест без дня виплати мав бути відхилений")
	}

	junk := base
	junk.Kind = "щось"
	if err := s.RenameFund(ctx, id, junk); err == nil {
		t.Error("сміттєвий вид мав бути відхилений")
	}
}
