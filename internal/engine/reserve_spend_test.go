package engine

import (
	"context"
	"errors"
	"math"
	"slices"
	"testing"
	"time"

	money "github.com/Rhymond/go-money"

	"github.com/ODDsama/oddinvest/internal/domain"
	"github.com/ODDsama/oddinvest/internal/fx"
	"github.com/ODDsama/oddinvest/internal/nbu"
	"github.com/ODDsama/oddinvest/internal/state"
	"github.com/ODDsama/oddinvest/internal/store"
)

// fromSpot — зняття готівки на запис вартістю minor.
func fromSpot(on domain.Date, minor int64, bank, place string) *store.ReserveOp {
	return &store.ReserveOp{Date: on, Amount: -minor, Currency: money.UAH, Bank: bank, Place: place}
}

// Резерв від перекладання не міняється, хоч би звідки взялась готівка: із
// журналу, з пулу погашеного вкладу чи з обох в одному місці, — і хоч би що далі
// зробили із записом. Жодна гривня не рахується двічі й жодна не зникає.
//
// Перевіряється послідовністю, бо поодинці сходилось і хибне: зняття з nord
// лишало пул nord «повним», і наступний вклад брав із нього те, чого вже немає.
func TestReserveSwapKeepsReserve(t *testing.T) {
	ctx := context.Background()
	st, e, today := reserveBondStore(t)
	must := func(id int64, err error) int64 {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	later := today.AddDays(200)
	// Готівка: 20 000 журналом у nord, 10 000 у пулі nord, 100 000 у пулі ПРУТ.
	must(st.AddReserveOp(ctx, store.ReserveOp{Date: today.AddDays(-90), Amount: 20_000_00, Currency: money.UAH, Bank: "nord"}))
	must(st.AddTermDeposit(ctx, reserveDeposit("nord", 10_000_00, today.AddDays(-100), today.AddDays(-20))))
	must(st.AddTermDeposit(ctx, reserveDeposit("ПРУТ", 100_000_00, today.AddDays(-100), today.AddDays(-20))))

	check := func(when string, reserve, own int64, spots map[string]int64) {
		t.Helper()
		doc := mustState(t, e)
		if got := doc.ReserveUAH.Minor(); got != reserve || doc.CapitalUAH.Minor() != reserve {
			t.Errorf("%s: резерв %d, капітал %d, чекали %d", when, got, doc.CapitalUAH.Minor(), reserve)
		}
		got := map[string]int64{}
		for _, h := range doc.Reserve.Holdings {
			got[h.Bank] += h.Amount.Minor()
		}
		if len(got) != len(spots) {
			t.Errorf("%s: місця %v, чекали %v", when, got, spots)
		}
		for bank, want := range spots {
			if got[bank] != want {
				t.Errorf("%s: у %s %d, чекали %d", when, bank, got[bank], want)
			}
		}
		log, err := e.CashEvents(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if sum := SummarizeCash(log, "1970-01-01", today); sum.Own() != own || sum.Outside != own {
			t.Errorf("%s: внесено %d, з них у резерв %d, чекали %d", when, sum.Own(), sum.Outside, own)
		}
		src, err := e.loadSources(ctx, today)
		if err != nil {
			t.Fatal(err)
		}
		h, err := historyOf(src, "reserve", today)
		if err != nil {
			t.Fatal(err)
		}
		if v := h.value(today)[money.UAH]; v != reserve {
			t.Errorf("%s: історія резерву закінчується на %d, чекали %d", when, v, reserve)
		}
		var put int64
		for _, mv := range h.moves {
			switch mv.Kind {
			case moveAdded:
				put += mv.minor
			case moveRemoved:
				t.Errorf("%s: з резерву ніби забрали %d (%s)", when, mv.minor, mv.Label)
			}
		}
		if put != own {
			t.Errorf("%s: в історії внесено %d, чекали %d", when, put, own)
		}
	}
	const start = 130_000_00
	check("на початку", start, start, map[string]int64{"nord": 30_000_00, "ПРУТ": 100_000_00})

	// 25 000 з nord в іншу установу: журналу не вистачає, решта — з пулу. Повний
	// пул самої ПРУТ не береться — людина сказала, звідки гроші.
	big := reserveDeposit("ПРУТ", 25_000_00, today.AddDays(-10), later)
	big.ID = must(st.AddTermDepositFrom(ctx, big, fromSpot(big.OpenDate, big.Principal, "nord", "")))
	check("вклад в іншій установі", start, start, map[string]int64{"nord": 5_000_00, "ПРУТ": 100_000_00})

	// «Нові» гроші в nord спершу беруть те, що від погашеного там лишилось, —
	// і не більше.
	second := reserveDeposit("nord", 4_000_00, today.AddDays(-9), later)
	must(st.AddTermDeposit(ctx, second))
	check("наступний вклад у nord", start, start, map[string]int64{"nord": 1_000_00, "ПРУТ": 100_000_00})
	third := reserveDeposit("nord", 3_000_00, today.AddDays(-8), later)
	must(st.AddTermDeposit(ctx, third))
	check("і ще один", start+2_000_00, start+2_000_00, map[string]int64{"ПРУТ": 100_000_00})

	// Папір за гроші іншої установи пул свого брокера не чіпає.
	lot := reserveLot(today.AddDays(-5))
	lot.ID = must(st.AddLotFrom(ctx, lot, fromSpot(lot.BuyDate, 10_105_00, "ПРУТ", "")))
	drift := buyback(t, e, lot, today) - 10_105_00 // комісія й різниця ціни викупу
	check("папір", start+2_000_00+drift, start+2_000_00, map[string]int64{"ПРУТ": 89_895_00})

	// Поповнення й правки: зняття йде за записом.
	top := domain.DepositTopup{DepositID: big.ID, Date: today.AddDays(-4), Amount: 5_000_00}
	top.ID = must(st.AddDepositTopupFrom(ctx, top, fromSpot(top.Date, top.Amount, "ПРУТ", "")))
	check("поповнення", start+2_000_00+drift, start+2_000_00, map[string]int64{"ПРУТ": 84_895_00})
	if top.Amount = 9_895_00; st.UpdateDepositTopup(ctx, top) != nil {
		t.Fatal("правка поповнення")
	}
	check("більше поповнення", start+2_000_00+drift, start+2_000_00, map[string]int64{"ПРУТ": 80_000_00})
	if big.Principal = 15_000_00; st.UpdateTermDeposit(ctx, big) != nil {
		t.Fatal("правка вкладу")
	}
	// На nord повернулось 10 000, і третій вклад уже не потребував нових.
	check("менший вклад", start+drift, start, map[string]int64{"nord": 8_000_00, "ПРУТ": 80_000_00})

	// Видалене повертає гроші туди, звідки їх узято.
	if err := st.DeleteTermDeposit(ctx, big.ID); err != nil {
		t.Fatal(err)
	}
	check("вклад видалено", start+drift, start, map[string]int64{"nord": 23_000_00, "ПРУТ": 89_895_00})
	if err := st.DeleteLot(ctx, lot.ID); err != nil {
		t.Fatal(err)
	}
	check("папір видалено", start, start, map[string]int64{"nord": 23_000_00, "ПРУТ": 100_000_00})
}

// Папір, вклад і поповнення портфеля за готівку резерву — разовий перехід:
// місяць показує, скільки зайшло в інструменти й вийшло з резерву, а темп, від
// якого рахується дата мети, не зрушується зовсім — ні сумою, ні знаменником.
// Так само й потім: гроші вийшли з інструмента й лягли назад у резерв, хоч би
// що купували між цими днями, — або ще не лягли ніде, бо куди, не записано.
func TestReserveSwapIsNotPace(t *testing.T) {
	ctx := context.Background()
	const isin, matured = "UA4000777777", "UA4000666666"
	type fact struct {
		total, invest, goal state.Money
		months              int
	}
	// Внесків лише два, і обидва свіжі: перехід, давніший за них, розтягнув би
	// вікно й темп упав би втричі, хоч його власна сума — нуль. Другий — того ж
	// дня, що й повернення в резерв (раз — і раніше за нього): своя купівля цих
	// грошей не забирає.
	build := func(t *testing.T) (*store.Store, *Engine, domain.Date, int64) {
		st, today := testStore(t), domain.NewDate(time.Now())
		bond := func(isin string, days int) nbu.Security {
			return nbu.Security{
				Bond:     domain.Bond{ISIN: isin, Nominal: money.New(1000_00, money.UAH), RateBP: 1600, Maturity: today.AddDays(days)},
				Payments: []domain.Payment{{ISIN: isin, PayDate: today.AddDays(days), Type: domain.PayRedemption, PerBond: money.New(1000_00, money.UAH)}},
			}
		}
		if err := st.ReplaceDirectory(ctx, []nbu.Security{bond(isin, 360), bond(matured, -20)}, time.Now()); err != nil {
			t.Fatal(err)
		}
		for _, days := range []int{-30, -20} {
			if _, err := st.AddFundOp(ctx, domain.FundOp{Date: today.AddDays(days), Fund: "Тест",
				Kind: domain.FundBuy, Qty: 10, Amount: 10_000_00, Currency: money.UAH}); err != nil {
				t.Fatal(err)
			}
		}
		if _, err := st.AddReserveOp(ctx, store.ReserveOp{Date: today.AddDays(-300), Amount: 90_000_00, Currency: money.UAH, Place: "сейф"}); err != nil {
			t.Fatal(err)
		}
		goal, err := st.AddGoal(ctx, store.Goal{Name: "Авто", TargetAmount: 900_000_00, Currency: money.UAH})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := st.AddGoalOp(ctx, store.GoalOp{GoalID: goal, Date: today.AddDays(-2), Amount: 3_000_00, Currency: money.UAH}); err != nil {
			t.Fatal(err)
		}
		return st, New(st, testLogger()), today, goal
	}
	read := func(t *testing.T, e *Engine) fact {
		t.Helper()
		doc := mustState(t, e)
		return fact{doc.ActualMonthlyUAH, doc.ActualInvestMonthlyUAH, doc.Goals[0].ActualUAH, doc.ActualMonths}
	}
	// deposit — вклад портфеля без відсотків на 40 000 за готівку сейфа; back —
	// ті самі гроші, покладені туди назад.
	deposit := func(st *store.Store, today domain.Date, on, until int) (domain.Deposit, error) {
		dep := reserveDeposit("nord", 40_000_00, today.AddDays(on), today.AddDays(until))
		dep.IsReserve = false
		id, err := st.AddTermDepositFrom(ctx, dep, fromSpot(dep.OpenDate, dep.Principal, "", "сейф"))
		dep.ID = id
		return dep, err
	}
	back := func(st *store.Store, today domain.Date, on int) error {
		_, err := st.AddReserveOp(ctx, store.ReserveOp{Date: today.AddDays(on), Amount: 40_000_00, Currency: money.UAH, Place: "сейф"})
		return err
	}
	const reinvested = "вклад погашено, гроші в новому вкладі"
	for _, c := range []struct {
		name string
		buy  func(st *store.Store, today domain.Date, goal int64) error
	}{
		{"вклад погашено, гроші знов у резерві", func(st *store.Store, today domain.Date, _ int64) error {
			_, err := deposit(st, today, -150, -20)
			return errors.Join(err, back(st, today, -20))
		}},
		{"вклад погашено, далі звичайна купівля, гроші знов у резерві", func(st *store.Store, today domain.Date, _ int64) error {
			_, err := deposit(st, today, -150, -25)
			return errors.Join(err, back(st, today, -10))
		}},
		{"вклад погашено ще до першої своєї купівлі, гроші знов у резерві", func(st *store.Store, today domain.Date, _ int64) error {
			_, err := deposit(st, today, -150, -100)
			return errors.Join(err, back(st, today, -95))
		}},
		{"вклад, давніший за вікно, погашено, гроші знов у резерві", func(st *store.Store, today domain.Date, _ int64) error {
			_, err := deposit(st, today, -250, -20)
			return errors.Join(err, back(st, today, -20))
		}},
		{"вклад розірвано, гроші знов у резерві", func(st *store.Store, today domain.Date, _ int64) error {
			dep, err := deposit(st, today, -150, 200)
			dep.ClosedDate, dep.ClosedAmount = today.AddDays(-20), dep.Principal
			return errors.Join(err, st.UpdateTermDeposit(ctx, dep), back(st, today, -20))
		}},
		{"вклад погашено, куди гроші — ще не записано", func(st *store.Store, today domain.Date, _ int64) error {
			_, err := deposit(st, today, -150, -1)
			return err
		}},
		{"лот продано, куди гроші — ще не записано", func(st *store.Store, today domain.Date, _ int64) error {
			lot := domain.Lot{ISIN: isin, Qty: 40, PricePerBond: money.New(1000_00, money.UAH), BuyDate: today.AddDays(-150), Channel: "nord"}
			id, err := st.AddLotFrom(ctx, lot, fromSpot(lot.BuyDate, 40_000_00, "", "сейф"))
			_, serr := st.AddSale(ctx, domain.Sale{LotID: id, SaleDate: today.AddDays(-1), Qty: 40, CleanPerBond: money.New(1000_00, money.UAH)})
			return errors.Join(err, serr)
		}},
		{reinvested, func(st *store.Store, today domain.Date, _ int64) error {
			next, err := deposit(st, today, -150, -20)
			next.OpenDate, next.MaturityDate = today.AddDays(-20), today.AddDays(200)
			_, nerr := st.AddTermDeposit(ctx, next)
			return errors.Join(err, nerr)
		}},
		{"лот погашено, гроші знов у резерві", func(st *store.Store, today domain.Date, _ int64) error {
			lot := domain.Lot{ISIN: matured, Qty: 40, PricePerBond: money.New(1000_00, money.UAH), BuyDate: today.AddDays(-150), Channel: "nord"}
			_, err := st.AddLotFrom(ctx, lot, fromSpot(lot.BuyDate, 40_000_00, "", "сейф"))
			return errors.Join(err, back(st, today, -20))
		}},
		{"лот продано, гроші знов у резерві", func(st *store.Store, today domain.Date, _ int64) error {
			lot := domain.Lot{ISIN: isin, Qty: 40, PricePerBond: money.New(1000_00, money.UAH), BuyDate: today.AddDays(-150), Channel: "nord"}
			id, err := st.AddLotFrom(ctx, lot, fromSpot(lot.BuyDate, 40_000_00, "", "сейф"))
			_, serr := st.AddSale(ctx, domain.Sale{LotID: id, SaleDate: today.AddDays(-20), Qty: 40, CleanPerBond: money.New(1000_00, money.UAH)})
			return errors.Join(err, serr, back(st, today, -20))
		}},
		{"лот", func(st *store.Store, today domain.Date, _ int64) error {
			lot := domain.Lot{ISIN: isin, Qty: 40, PricePerBond: money.New(1000_00, money.UAH), Fee: money.New(50_00, money.UAH), BuyDate: today.AddDays(-150), Channel: "nord"}
			_, err := st.AddLotFrom(ctx, lot, fromSpot(lot.BuyDate, 40_050_00, "", "сейф"))
			return err
		}},
		{"лот, пізніше переведений у резерв", func(st *store.Store, today domain.Date, _ int64) error {
			lot := domain.Lot{ISIN: isin, Qty: 40, PricePerBond: money.New(1000_00, money.UAH), BuyDate: today.AddDays(-150),
				Channel: "nord", IsReserve: true, ReserveSince: today.AddDays(-10)}
			_, err := st.AddLotFrom(ctx, lot, fromSpot(lot.BuyDate, 40_000_00, "", "сейф"))
			return err
		}},
		{"вклад і поповнення", func(st *store.Store, today domain.Date, _ int64) error {
			dep := reserveDeposit("nord", 40_000_00, today.AddDays(-150), today.AddDays(200))
			dep.IsReserve = false
			id, err := st.AddTermDepositFrom(ctx, dep, fromSpot(dep.OpenDate, dep.Principal, "", "сейф"))
			if err != nil {
				return err
			}
			top := domain.DepositTopup{DepositID: id, Date: today.AddDays(-100), Amount: 10_000_00}
			_, err = st.AddDepositTopupFrom(ctx, top, fromSpot(top.Date, top.Amount, "", "сейф"))
			return err
		}},
		{"вклад під ціль", func(st *store.Store, today domain.Date, goal int64) error {
			dep := reserveDeposit("nord", 40_000_00, today.AddDays(-150), today.AddDays(200))
			dep.IsReserve, dep.GoalID = false, goal
			_, err := st.AddTermDepositFrom(ctx, dep, fromSpot(dep.OpenDate, dep.Principal, "", "сейф"))
			return err
		}},
		{"вклад резерву", func(st *store.Store, today domain.Date, _ int64) error {
			dep := reserveDeposit("nord", 40_000_00, today.AddDays(-150), today.AddDays(200))
			_, err := st.AddTermDepositFrom(ctx, dep, fromSpot(dep.OpenDate, dep.Principal, "", "сейф"))
			return err
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			st, e, today, goal := build(t)
			was := read(t, e)
			if was.invest.IsZero() || was.goal.IsZero() || was.months != 2 {
				t.Fatalf("темпу немає — тест нічого не перевіряє: %+v", was)
			}
			if err := c.buy(st, today, goal); err != nil {
				t.Fatal(err)
			}
			want := was
			if c.name == reinvested {
				// Плата за рішення withReturned: свої 3 000 у ціль, покладені після
				// погашення, читаються повернутими з вкладу, тобто вкладеними.
				want.invest = state.Major(domain.Round2((20_000+3_000)/paceMonths(today.AddDays(-30), today)), money.UAH)
			}
			if got := read(t, e); got != want {
				t.Errorf("темп %+v, чекали %+v", got, want)
			}
		})
	}
}

// Назад у резерв вертається лише те, що з нього взяли: своє поповнення вкладу й
// свій лот того самого паперу лишаються звичайним виходом. Інакше наступний
// внесок у резерв читався б грошима, вкладеними в папери.
func TestReserveSwapBackIsOnlyItsShare(t *testing.T) {
	const isin, today = "UA4000777777", domain.Date("2026-07-15")
	lot := func(id, qty int64) domain.Lot {
		return domain.Lot{ID: id, ISIN: isin, Qty: qty, PricePerBond: money.New(1000_00, money.UAH), BuyDate: "2026-02-01"}
	}
	deposit := func(id int64) domain.Deposit {
		return domain.Deposit{ID: id, Bank: "nord", Currency: money.UAH, Principal: 40_000_00, Payout: domain.PayoutEnd,
			OpenDate: "2026-02-01", MaturityDate: "2026-07-01",
			Topups: []domain.DepositTopup{{ID: 5, Date: "2026-03-01", Amount: 10_000_00}}}
	}
	closed := deposit(4) // розірвано за менше, ніж узято з резерву
	closed.Bank, closed.ClosedDate, closed.ClosedAmount = "ПРУТ", "2026-06-01", 39_000_00
	flows, err := instrumentFlows(flowInputs{
		lots:     []domain.Lot{lot(1, 30), lot(2, 10)},
		sales:    []domain.Sale{{ID: 1, LotID: 1, SaleDate: "2026-05-01", Qty: 5, CleanPerBond: money.New(990_00, money.UAH)}},
		pays:     []domain.Payment{{ISIN: isin, PayDate: "2026-07-01", Type: domain.PayRedemption, PerBond: money.New(1000_00, money.UAH)}},
		arrived:  domain.Arrived(nil, today),
		deposits: []domain.Deposit{deposit(3), closed},
		spent:    map[earmarkDraw]bool{{lot: 1}: true, {dep: 3}: true, {dep: 4}: true},
		today:    today,
	})
	if err != nil {
		t.Fatal(err)
	}
	got := map[string][2]int64{}
	for _, f := range flows {
		if f.Amount > 0 {
			got[f.Label] = [2]int64{f.Amount, f.Back}
		}
	}
	for label, want := range map[string][2]int64{
		"продаж " + isin:   {4_950_00, 4_950_00},   // 5 × 990
		isin:               {35_000_00, 25_000_00}, // 25 з резерву й 10 своїх
		"тіло вкладу nord": {50_000_00, 40_000_00},
		"розірвано ПРУТ":   {39_000_00, 39_000_00},
	} {
		if got[label] != want {
			t.Errorf("%s: вийшло й повернулось %v, чекали %v", label, got[label], want)
		}
	}
}

// Купівля портфеля за готівку резерву сьогодні: «Цей місяць», «Рух грошей»,
// журнал і стрічка кажуть одне — в інструменти зайшло, з резерву вийшло,
// нових грошей нуль, а дохід, що чекає, чекає й далі.
func TestReserveSwapOnScreens(t *testing.T) {
	ctx := context.Background()
	st, e, today := reserveBondStore(t)
	if _, err := st.AddReserveOp(ctx, store.ReserveOp{Date: today.AddDays(-200), Amount: 90_000_00, Currency: money.UAH, Bank: "nord"}); err != nil {
		t.Fatal(err)
	}
	own := reserveLot(today.AddDays(-30)) // купон уже прийшов і чекає
	own.IsReserve = false
	if _, err := st.AddLot(ctx, own); err != nil {
		t.Fatal(err)
	}
	was := mustState(t, e)
	if was.UninvestedUAH.Minor() != 800_00 {
		t.Fatalf("дохід чекає %d — купона немає, тест нічого не перевіряє", was.UninvestedUAH.Minor())
	}
	lot := reserveLot(today)
	lot.IsReserve = false
	if _, err := st.AddLotFrom(ctx, lot, fromSpot(today, 10_105_00, "nord", "")); err != nil {
		t.Fatal(err)
	}
	doc := mustState(t, e)
	for what, d := range map[string][2]int64{
		"внесено за місяць": {doc.MonthDepositedUAH.Minor() - was.MonthDepositedUAH.Minor(), 0},
		"в інструменти":     {doc.MonthContributedUAH.Minor() - was.MonthContributedUAH.Minor(), 10_105_00},
		"у резерв і цілі":   {doc.MonthOutsideUAH.Minor() - was.MonthOutsideUAH.Minor(), -10_105_00},
		"куплено":           {doc.MonthInvestedUAH.Minor() - was.MonthInvestedUAH.Minor(), 10_105_00},
		"резерв":            {doc.ReserveUAH.Minor() - was.ReserveUAH.Minor(), -10_105_00},
		"дохід чекає":       {doc.UninvestedUAH.Minor() - was.UninvestedUAH.Minor(), 0},
	} {
		if d[0] != d[1] {
			t.Errorf("%s: %+d, чекали %+d", what, d[0], d[1])
		}
	}
	log, err := e.CashEvents(ctx)
	if err != nil {
		t.Fatal(err)
	}
	day := SummarizeCash(log, today, today)
	if day.Own() != 0 || day.Contrib() != 10_105_00 || len(day.Rows) != 2 {
		t.Errorf("рух грошей за день: своїх %d, в інструменти %d, %+v", day.Own(), day.Contrib(), day.Rows)
	}
	const label = "з резерву на " + reserveISIN
	if day.Rows[0].Label != label && day.Rows[1].Label != label {
		t.Errorf("зняття не каже, на що пішло: %+v", day.Rows)
	}
	jr, err := e.Journal(ctx, time.Now(), JournalQuery{Kind: "reserve", Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	if len(jr.Rows) != 2 || jr.Rows[0].Name != "на "+reserveISIN {
		t.Errorf("журнал: %+v", jr.Rows)
	}
	tl, err := e.Timeline(ctx, time.Now(), false)
	if err != nil {
		t.Fatal(err)
	}
	p := tl.Points[tl.Today]
	events := map[string]int64{}
	for _, ev := range p.Events {
		events[ev.Kind+" "+ev.Label] = ev.Amount.Minor()
	}
	if events["drawn "+reserveISIN] != 10_105_00 || events["removed резерв"] != 0 {
		t.Errorf("події місяця: %v", events)
	}
	// Внесене на стрічці — те саме, що без переходу: 90 000 і перша купівля
	// мінус купон.
	if want := int64(90_000_00 + 10_105_00 - 800_00); p.Put.Minor() != want {
		t.Errorf("внесено на стрічці %d, чекали %d", p.Put.Minor(), want)
	}
}

// Те саме для кожного виду покупки: плитка місяця, «Рух грошей», стрічка й
// суперники бачать одну пару — скільки вийшло з резерву, стільки ж зайшло туди,
// куди куплено. Другою ногою, загубленою чи порахованою двічі, стали б нові гроші.
func TestReserveSwapOfEveryKindOnScreens(t *testing.T) {
	ctx := context.Background()
	screens := func(t *testing.T, e *Engine, today domain.Date) map[string]int64 {
		t.Helper()
		doc := mustState(t, e)
		log, err := e.CashEvents(ctx)
		if err != nil {
			t.Fatal(err)
		}
		tl, err := e.Timeline(ctx, time.Now(), false)
		if err != nil {
			t.Fatal(err)
		}
		rv, err := e.Rivals(ctx, doc, LevelAll)
		if err != nil || rv.Why != "" {
			t.Fatalf("суперники: %v %s", err, rv.Why)
		}
		sum := SummarizeCash(log, today, today)
		var drawn int64
		for _, ev := range tl.Points[tl.Today].Events {
			if ev.Kind == eventDrawn {
				drawn += ev.Amount.Minor()
			}
		}
		return map[string]int64{
			"місяць: внесено":         doc.MonthDepositedUAH.Minor(),
			"місяць: в інструменти":   doc.MonthContributedUAH.Minor(),
			"місяць: у резерв":        doc.Reserve.MovedMonthUAH.Minor(),
			"резерв":                  doc.ReserveUAH.Minor(),
			"цілі":                    doc.GoalsUAH.Minor(),
			"дохід чекає":             doc.UninvestedUAH.Minor(),
			"рух грошей: своїх":       sum.Own(),
			"рух грошей: інструменти": sum.Contrib(),
			"стрічка: внесено":        tl.Points[tl.Today].Put.Minor(),
			"стрічка: за резерв":      drawn,
			"суперники: внесено":      rv.InUAH.Minor(),
		}
	}
	deposit := func(st *store.Store, today domain.Date, set func(*domain.Deposit)) error {
		dep := reserveDeposit("ПРУТ", 10_000_00, today, today.AddDays(200))
		set(&dep)
		_, err := st.AddTermDepositFrom(ctx, dep, fromSpot(today, dep.Principal, "nord", ""))
		return err
	}
	for _, c := range []struct {
		name string
		buy  func(st *store.Store, today domain.Date, goal int64) error
		want func(worth int64) map[string]int64 // решта чисел не рушиться
	}{
		{"вклад портфеля", func(st *store.Store, today domain.Date, _ int64) error {
			return deposit(st, today, func(d *domain.Deposit) { d.IsReserve = false })
		}, func(int64) map[string]int64 {
			return map[string]int64{"місяць: в інструменти": 10_000_00, "рух грошей: інструменти": 10_000_00,
				"місяць: у резерв": -10_000_00, "резерв": -10_000_00, "стрічка: за резерв": 10_000_00}
		}},
		{"вклад під ціль", func(st *store.Store, today domain.Date, goal int64) error {
			return deposit(st, today, func(d *domain.Deposit) { d.IsReserve, d.GoalID = false, goal })
		}, func(int64) map[string]int64 {
			return map[string]int64{"місяць: у резерв": -10_000_00, "резерв": -10_000_00, "цілі": 10_000_00,
				"стрічка: за резерв": 10_000_00}
		}},
		{"вклад резерву", func(st *store.Store, today domain.Date, _ int64) error {
			return deposit(st, today, func(*domain.Deposit) {})
		}, func(int64) map[string]int64 { return nil }},
		// Папір куплено портфелю й того ж дня переведено: у резерв вернулась його
		// ціна викупу, а різниця з ціною купівлі лишилась в інструментах.
		{"лот, переведений у резерв", func(st *store.Store, today domain.Date, _ int64) error {
			lot := reserveLot(today)
			lot.ReserveSince = today
			_, err := st.AddLotFrom(ctx, lot, fromSpot(today, 10_105_00, "nord", ""))
			return err
		}, func(worth int64) map[string]int64 {
			lost := 10_105_00 - worth
			return map[string]int64{"місяць: в інструменти": lost, "рух грошей: інструменти": lost,
				"місяць: у резерв": -lost, "резерв": -lost, "стрічка: за резерв": 10_105_00}
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			st, e, today := reserveBondStore(t)
			if _, err := st.AddReserveOp(ctx, store.ReserveOp{Date: today.AddDays(-200), Amount: 90_000_00, Currency: money.UAH, Bank: "nord"}); err != nil {
				t.Fatal(err)
			}
			own := reserveLot(today.AddDays(-30)) // купон уже прийшов і чекає
			own.IsReserve = false
			if _, err := st.AddLot(ctx, own); err != nil {
				t.Fatal(err)
			}
			goal, err := st.AddGoal(ctx, store.Goal{Name: "Авто", TargetAmount: 900_000_00, Currency: money.UAH})
			if err != nil {
				t.Fatal(err)
			}
			if err := st.SaveSnapshot(ctx, store.Snapshot{Date: today.AddDays(-1), ReserveUAH: 90_000_00}); err != nil {
				t.Fatal(err)
			}
			was := screens(t, e, today)
			if was["дохід чекає"] != 800_00 {
				t.Fatalf("дохід чекає %d — купона немає, тест нічого не перевіряє", was["дохід чекає"])
			}
			if err := c.buy(st, today, goal); err != nil {
				t.Fatal(err)
			}
			want := c.want(buyback(t, e, reserveLot(today), today))
			for what, v := range screens(t, e, today) {
				if d := v - was[what]; d != want[what] {
					t.Errorf("%s: %+d, чекали %+d", what, d, want[what])
				}
			}
			// «Не пішло в діло» місяця й року читає кожну покупку окремо.
			log, err := e.CashEvents(ctx)
			if err != nil {
				t.Fatal(err)
			}
			for _, ev := range SummarizeCash(log, today, today).Rows {
				if (ev.Bought || ev.Kind == FlowPurchase) && !ev.FromReserve {
					t.Errorf("покупка за резерв читається зробленою за дохід: %+v", ev)
				}
			}
		})
	}
}

// Куплене за готівку резерву погашено, і гроші звичайним рухом лягли назад:
// вільними вони вже не є. Чекає лише те, що справді чекає, — купон і відсотки, — і
// однаково в документі й у «Місяці» з «Роком». А доки повернення не записано, гроші
// чекають: куди вони підуть, ще не вирішено.
func TestReturnedToReserveDoesNotWait(t *testing.T) {
	ctx := context.Background()
	st, e, today := reserveBondStore(t)
	add := func(on, minor int64) {
		t.Helper()
		if _, err := st.AddReserveOp(ctx, store.ReserveOp{Date: today.AddDays(int(on)), Amount: minor, Currency: money.UAH, Bank: "nord"}); err != nil {
			t.Fatal(err)
		}
	}
	add(-200, 30_000_00)
	own := reserveLot(today.AddDays(-30)) // купон 800 уже прийшов і чекає
	own.IsReserve = false
	if _, err := st.AddLot(ctx, own); err != nil {
		t.Fatal(err)
	}
	dep := reserveDeposit("ПРУТ", 10_000_00, today.AddDays(-150), today.AddDays(-15))
	dep.IsReserve = false
	if _, err := st.AddTermDepositFrom(ctx, dep, fromSpot(dep.OpenDate, dep.Principal, "nord", "")); err != nil {
		t.Fatal(err)
	}
	check := func(when string, want int64) {
		t.Helper()
		if got := mustState(t, e).UninvestedUAH.Minor(); got != want {
			t.Errorf("%s: дохід чекає %d, чекали %d", when, got, want)
		}
		log, err := e.CashEvents(ctx)
		if err != nil {
			t.Fatal(err)
		}
		var back, body int64
		for _, r := range SummarizeCash(log, today.AddDays(-20), today).Rows {
			if r.Principal {
				back, body = r.Returned, r.Amount
			}
		}
		if body != 10_000_00 || body-back != want-800_00 {
			t.Errorf("%s: у русі грошей тіло %d, з нього повернуто %d", when, body, back)
		}
	}
	check("вклад погашено", 10_800_00)
	add(-14, 4_000_00)
	check("частину повернуто", 6_800_00)
	add(-10, 9_000_00)
	check("повернуто все й докладено свого", 800_00)

	// Проміжок, що скінчився до повернення, про нього не знає: на кінець того
	// місяця гроші ще чекали.
	log, err := e.CashEvents(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range SummarizeCash(log, today.AddDays(-20), today.AddDays(-15)).Rows {
		if r.Returned != 0 {
			t.Errorf("повернення ще не було, а рядок %q каже %d", r.Label, r.Returned)
		}
	}
}

// Погашене вернулось у резерв ПАПЕРОМ: купівля в резерв забирає саме ці гроші, а
// купона, який чекає, не з'їдає. А папір портфеля, переведений у резерв, грошей туди
// не приніс: погашене далі чекає.
func TestReservePaperAfterRedemption(t *testing.T) {
	ctx := context.Background()
	for name, moved := range map[string]bool{"куплено в резерв": false, "переведено наявний": true} {
		t.Run(name, func(t *testing.T) {
			st, e, today := reserveBondStore(t)
			if _, err := st.AddReserveOp(ctx, store.ReserveOp{Date: today.AddDays(-200), Amount: 30_000_00, Currency: money.UAH, Bank: "nord"}); err != nil {
				t.Fatal(err)
			}
			dep := reserveDeposit("ПРУТ", 10_000_00, today.AddDays(-150), today.AddDays(-15))
			dep.IsReserve = false
			if _, err := st.AddTermDepositFrom(ctx, dep, fromSpot(dep.OpenDate, dep.Principal, "nord", "")); err != nil {
				t.Fatal(err)
			}
			own, bought := reserveLot(today.AddDays(-30)), reserveLot(today.AddDays(-5))
			own.IsReserve = false // його купон 800 прийшов десять днів тому
			cost, err := domain.LotCost(bought)
			if err != nil {
				t.Fatal(err)
			}
			lots, want := []domain.Lot{own, bought}, 10_800_00-cost.Amount()
			if moved {
				own.IsReserve, own.ReserveSince = true, bought.BuyDate
				lots, want = []domain.Lot{own}, 10_800_00
			}
			for _, l := range lots {
				if _, err := st.AddLot(ctx, l); err != nil {
					t.Fatal(err)
				}
			}
			if got := mustState(t, e).UninvestedUAH.Minor(); got != want {
				t.Errorf("дохід чекає %d, чекали %d", got, want)
			}
			log, err := e.CashEvents(ctx)
			if err != nil {
				t.Fatal(err)
			}
			for _, r := range SummarizeCash(log, today.AddDays(-20), today).Rows {
				if r.Principal && (r.Returned == 0) != moved {
					t.Errorf("у русі грошей із погашеного вернулось %d", r.Returned)
				}
			}
		})
	}
}

// Доки гроші погашеного ніде не записано, виходом вони не є; перша ж покупка після
// погашення, хоч би в якій валюті, каже, що вони пішли в діло, — на свою суму.
func TestUnplacedWaitsForThePurchase(t *testing.T) {
	rates := fx.Rates{money.USD: 40_0000}
	exit := moneyMove{Date: "2026-05-10", Amount: -50_000_00, Currency: money.UAH, Back: 40_000_00}
	buy := func(on domain.Date, minor int64, cur string) moneyMove {
		return moneyMove{Date: on, Amount: minor, Currency: cur, New: minor}
	}
	for name, c := range map[string]struct {
		more []moneyMove
		want int64
	}{
		"нічого не записано":   {nil, 40_000_00},
		"купівля до погашення": {[]moneyMove{buy("2026-05-09", 40_000_00, money.UAH)}, 40_000_00},
		"частину перевклали":   {[]moneyMove{buy("2026-05-12", 15_000_00, money.UAH)}, 25_000_00},
		"перевклали в долари":  {[]moneyMove{buy("2026-05-12", 1_000_00, money.USD)}, 0},
		"частину повернули":    {[]moneyMove{{Date: "2026-05-12", Amount: 30_000_00, Currency: money.UAH, Aside: true}}, 10_000_00},
		"повернули вкладом":    {[]moneyMove{{Date: "2026-05-12", Amount: 60_000_00, New: 60_000_00, Currency: money.UAH, Aside: true}}, 0},
	} {
		var got int64
		for _, m := range unplaced(append(c.more, exit), rates) {
			got += m.Amount
		}
		if got != c.want {
			t.Errorf("%s: ще не записано %d, чекали %d", name, got, c.want)
		}
	}
}

// Що з чим зводиться: першим вертається найдавніший вихід, відкладене раніше за
// вихід, нога купівлі за резерв і гроші іншої валюти — ні.
func TestBackToReserveMatches(t *testing.T) {
	uah, usd := money.UAH, money.USD
	for name, c := range map[string]struct {
		in   []moneyMove
		want []int64
	}{
		"двоє виходів, найдавніший перший": {[]moneyMove{
			{Date: "2026-02-01", Amount: 70, Currency: uah, Aside: true},
			{Date: "2026-01-20", Amount: -50, Currency: uah, Back: 50},
			{Date: "2026-01-10", Amount: -60, Currency: uah, Back: 40},
		}, []int64{70, 30, 40}},
		"того ж дня вихід раніше": {[]moneyMove{
			{Date: "2026-01-10", Amount: 25, Currency: uah, Aside: true},
			{Date: "2026-01-10", Amount: -40, Currency: uah, Back: 40},
		}, []int64{25, 25}},
		"не повернення": {[]moneyMove{
			{Date: "2026-01-05", Amount: 40, Currency: uah, Aside: true},
			{Date: "2026-01-10", Amount: -40, Currency: uah, Back: 40},
			{Date: "2026-01-12", Amount: 40, Currency: uah, Aside: true, Swap: true},
			{Date: "2026-01-12", Amount: 40, Currency: usd, Aside: true},
			{Date: "2026-01-12", Amount: -40, Currency: uah, Aside: true},
			{Date: "2026-01-12", Amount: 40, Currency: uah},
		}, []int64{0, 0, 0, 0, 0, 0}},
	} {
		if got := backToReserve(c.in); !slices.Equal(got, c.want) {
			t.Errorf("%s: %v, чекали %v", name, got, c.want)
		}
	}
}

// Куплене за готівку резерву ще й заробляє, і цей заробіток буває раніше за
// власні купівлі. Відліку темпу він не починає — ні сам, ні відкладений назад разом
// із тілом: нових грошей від нього не більшає.
func TestReserveBoughtYieldStartsNoPace(t *testing.T) {
	ctx := context.Background()
	const isin = "UA4000777777"
	type yields struct {
		payout domain.DepositPayout
		close  int64 // сума розірвання; 0 — погашено
		coupon bool
		sold   bool    // той самий папір продано, а не дочекався купона
		back   []int64 // відкладено назад, одним чи кількома рухами
		own    bool    // у вкладі чи папері є й свої гроші
	}
	read := func(c *yields) (months int, invest float64) {
		t.Helper()
		st, today := testStore(t), domain.NewDate(time.Now())
		must := func(_ int64, err error) {
			t.Helper()
			if err != nil {
				t.Fatal(err)
			}
		}
		for _, days := range []int{-30, -20} {
			must(st.AddFundOp(ctx, domain.FundOp{Date: today.AddDays(days), Fund: "Тест",
				Kind: domain.FundBuy, Qty: 10, Amount: 10_000_00, Currency: money.UAH}))
		}
		must(st.AddReserveOp(ctx, store.ReserveOp{Date: today.AddDays(-300), Amount: 90_000_00, Currency: money.UAH, Bank: "nord"}))
		switch {
		case c == nil:
		case c.coupon:
			pay := func(days int, typ domain.PayType, v int64) domain.Payment {
				return domain.Payment{ISIN: isin, PayDate: today.AddDays(days), Type: typ, PerBond: money.New(v, money.UAH)}
			}
			if err := st.ReplaceDirectory(ctx, []nbu.Security{{
				Bond:     domain.Bond{ISIN: isin, Nominal: money.New(1000_00, money.UAH), RateBP: 1600, Maturity: today.AddDays(360)},
				Payments: []domain.Payment{pay(-100, domain.PayCoupon, 80_00), pay(360, domain.PayRedemption, 1000_00)},
			}}, time.Now()); err != nil {
				t.Fatal(err)
			}
			lot := domain.Lot{ISIN: isin, Qty: 10, PricePerBond: money.New(1000_00, money.UAH), BuyDate: today.AddDays(-150), Channel: "nord"}
			id, err := st.AddLotFrom(ctx, lot, fromSpot(lot.BuyDate, 10_000_00, "nord", ""))
			must(id, err)
			if c.own {
				lot.BuyDate = today.AddDays(-250)
				must(st.AddLot(ctx, lot))
			}
			if c.sold {
				must(0, sellLot(st, id, 10, today.AddDays(-110)))
			}
		default:
			dep := reserveDeposit("nord", 10_000_00, today.AddDays(-150), today.AddDays(-100))
			dep.IsReserve, dep.RateBP, dep.Payout = false, 1500, c.payout
			if c.own {
				dep.OpenDate = today.AddDays(-250) // своє поповнення теж за вікном темпу
			}
			if c.close != 0 {
				dep.MaturityDate = today.AddDays(200)
			}
			id, err := st.AddTermDepositFrom(ctx, dep, fromSpot(dep.OpenDate, dep.Principal, "nord", ""))
			must(id, err)
			if dep.ID = id; c.close != 0 {
				dep.ClosedDate, dep.ClosedAmount = today.AddDays(-100), c.close
				must(0, st.UpdateTermDeposit(ctx, dep))
			}
			if c.own {
				must(st.AddDepositTopup(ctx, domain.DepositTopup{DepositID: id, Date: today.AddDays(-240), Amount: 5_000_00}))
			}
		}
		if c != nil {
			for i, v := range c.back {
				must(st.AddReserveOp(ctx, store.ReserveOp{Date: today.AddDays(-95 + i), Amount: v, Currency: money.UAH, Bank: "nord"}))
			}
		}
		doc := mustState(t, New(st, testLogger()))
		return doc.ActualMonths, doc.ActualInvestMonthlyUAH.Major()
	}
	months, invest := read(nil)
	if months != 2 {
		t.Fatalf("без купленого за резерв %d міс — тест нічого не перевіряє", months)
	}
	// 10 000 під 15 % за 50 днів — 158,22 ₴ після податку.
	for name, c := range map[string]yields{
		"усе одним рухом":         {payout: domain.PayoutEnd, back: []int64{10_158_22}},
		"тіло й відсотки окремо":  {payout: domain.PayoutEnd, back: []int64{10_000_00, 158_22}},
		"відсотки лишились собі":  {payout: domain.PayoutEnd, back: []int64{10_000_00}},
		"нічого ще не відкладено": {payout: domain.PayoutEnd},
		"відсотки щомісяця":       {payout: domain.PayoutMonthly, back: []int64{10_158_00}},
		"розірвано з відсотками":  {payout: domain.PayoutEnd, close: 10_050_00, back: []int64{10_050_00}},
		"папір продано":           {coupon: true, sold: true, back: []int64{10_000_00}},
		"купон паперу":            {coupon: true, back: []int64{800_00}},
	} {
		m, v := read(&c)
		// Не відкладене назад забрала собі перша ж купівля (unplaced), тож там
		// звіряється лише відлік.
		if m != months || c.back != nil && math.Abs(v-invest) > invest*0.05 {
			t.Errorf("%s: темп %.2f за %d міс, а без цього %.2f за %d", name, v, m, invest, months)
		}
	}
	// Своє відлік починає: і гроші, додані до повернутих, і поповнення такого вкладу.
	for name, c := range map[string]yields{
		"додано своїх до повернутих": {payout: domain.PayoutEnd, back: []int64{12_000_00}},
		"вклад поповнено своїми":     {payout: domain.PayoutEnd, own: true},
		"купон і своїх паперів":      {coupon: true, own: true},
	} {
		if m, _ := read(&c); m <= months {
			t.Errorf("%s: %d міс, а відлік мав початись раніше", name, m)
		}
	}
}
