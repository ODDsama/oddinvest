package store

import (
	"context"
	"strings"
	"testing"

	"github.com/ODDsama/oddinvest/internal/domain"
)

// TestBrokerNameIgnoresCase — «NORD» й «каштанбанк» ведуть до вже
// заведених брокерів, а не заводять других.
//
// Кирилиця тут не для краси: NOCASE і LOWER у SQLite її не чіпають, і
// пошук, перенесений у SQL, пройшов би на «NORD» й мовчки не спрацював би
// на «каштанбанк».
func TestBrokerNameIgnoresCase(t *testing.T) {
	s := openTest(t)
	ctx := context.Background()
	for _, c := range []struct{ have, typed string }{
		{"nord", "NORD"},
		{"КаштанБанк", " каштанбанк "},
	} {
		want, err := s.AddBroker(ctx, c.have)
		if err != nil {
			t.Fatal(err)
		}
		got, err := s.AddBroker(ctx, c.typed)
		if err != nil {
			t.Fatal(err)
		}
		if got != want {
			t.Errorf("%q завів нового брокера замість %q", c.typed, c.have)
		}
	}
	if list, _ := s.ListBrokers(ctx); len(list) != 2 {
		t.Errorf("брокерів %d, а мало бути два: %+v", len(list), list)
	}
}

// TestBrokerExactNameWins — коли в довіднику вже лежать обидва написання,
// кожне веде до свого: інакше правка внеску на «прут» мовчки перевела б
// його на «ПРУТ».
func TestBrokerExactNameWins(t *testing.T) {
	s := openTest(t)
	ctx := context.Background()
	upper := seedBroker(t, s.db, "ПРУТ")
	lower := seedBroker(t, s.db, "прут")
	for name, want := range map[string]int64{"ПРУТ": upper, "прут": lower, "Прут": upper} {
		got, err := s.AddBroker(ctx, name)
		if err != nil {
			t.Fatal(err)
		}
		if got != want {
			t.Errorf("%q веде до %d, а не до %d", name, got, want)
		}
	}
}

// TestFundNameIgnoresCase — те саме для фонду: друге написання назви
// розщеплювало позицію надвоє.
func TestFundNameIgnoresCase(t *testing.T) {
	s := openTest(t)
	ctx := context.Background()
	for _, name := range []string{"Фонд Нерухомості", "фонд нерухомості"} {
		if _, err := s.AddFundOp(ctx, domain.FundOp{
			Date: "2026-01-10", Fund: name, Kind: domain.FundBuy,
			Qty: 10, Amount: 100000, Currency: "UAH", Broker: "nord",
		}); err != nil {
			t.Fatal(err)
		}
	}
	funds, err := s.ListFunds(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(funds) != 1 || funds[0].Name != "Фонд Нерухомості" {
		t.Errorf("мав лишитись один фонд під першою назвою, маємо %+v", funds)
	}
}

// TestStatementMarksBrokerInAnyCase — виписка пише операції на брокера,
// знайденого без регістру, тож і позначку «виписка» мусить дістати він
// самий. Інакше ручний вхід лишався б відкритим і наступний файл приносив
// би той самий рядок дублем.
func TestStatementMarksBrokerInAnyCase(t *testing.T) {
	s := openTest(t)
	ctx := context.Background()
	if _, err := s.AddBroker(ctx, "Inzhur"); err != nil {
		t.Fatal(err)
	}
	if err := s.MarkStatementBroker(ctx, "inzhur"); err != nil {
		t.Fatal(err)
	}
	list, err := s.ListBrokers(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 1 || list[0].Entry != BrokerEntryStatement {
		t.Errorf("брокер мав стати «випискою»: %+v", list)
	}
}

// TestRenameToTakenName — перейменувати на зайняту назву не можна, у якому
// б регістрі її не набрали, і відмова каже, що робити далі. А от зберегти
// рядок із ТІЄЮ САМОЮ назвою можна завжди, навіть коли поруч лежить її
// близнюк: довідник надсилає назву разом із кожним сусіднім полем.
func TestRenameToTakenName(t *testing.T) {
	s := openTest(t)
	ctx := context.Background()
	seedBroker(t, s.db, "ПРУТ")
	twin := seedBroker(t, s.db, "прут")
	other := seedBroker(t, s.db, "nord")

	for _, name := range []string{"ПРУТ", "Прут"} {
		err := s.RenameBroker(ctx, other, name)
		if err == nil || !strings.Contains(err.Error(), "уже є: перенеси записи на нього") {
			t.Errorf("перейменування на %q: %v", name, err)
		}
	}
	if err := s.RenameBroker(ctx, twin, "прут"); err != nil {
		t.Errorf("незмінена назва поруч із близнюком не збереглась: %v", err)
	}
	if err := s.RenameBroker(ctx, other, "Nord"); err != nil {
		t.Errorf("змінити регістр власної назви не вийшло: %v", err)
	}

	if _, err := s.db.Exec(`INSERT INTO funds(name) VALUES('Фонд А'),('Фонд Б')`); err != nil {
		t.Fatal(err)
	}
	funds, err := s.ListFunds(ctx)
	if err != nil {
		t.Fatal(err)
	}
	err = s.RenameFund(ctx, funds[1].ID, Fund{Name: "фонд а"})
	if err == nil || !strings.Contains(err.Error(), "«Фонд А» уже є") {
		t.Errorf("фонд перейменовано на зайняту назву: %v", err)
	}
	if err := s.RenameFund(ctx, funds[1].ID, Fund{Name: "Фонд Б", Currency: "USD"}); err != nil {
		t.Errorf("правка валюти зі старою назвою не пройшла: %v", err)
	}
}
