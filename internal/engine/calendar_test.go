package engine

import (
	"cmp"
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/ODDsama/oddinvest/internal/domain"
	"github.com/ODDsama/oddinvest/internal/store"
	money "github.com/Rhymond/go-money"
)

// Календар показує ВСЮ нараховану ренту, а маршрут — саму лише решту.
//
// Це не дві відповіді на одне питання, а одна відповідь на два різні:
// тут «скільки портфель ЗАРОБЛЯЄ», там «що впаде на рахунок і що з цим
// робити». Арифметика спільна — SplitFundDividend, — і розходяться лише
// два поля одного розколу.
//
// Ціна помилки саме тут: із календаря живиться IncomeMonthlyNow, а з нього
// віха «Дохід покриває чверть життя», яка міряє заробіток проти витрат.
// Якби реінвестована рента з неї випадала, прогрес просідав би від самого
// перемикача в довіднику — хоча фонд заробляє те саме.
func TestCalendarKeepsGrossWhileRouteTakesLeftover(t *testing.T) {
	ctx := context.Background()
	st := testStore(t)
	today := domain.NewDate(time.Now())

	if _, err := st.AddFundOp(ctx, domain.FundOp{
		Date: today.AddDays(-60), Fund: "Inzhur REIT", Kind: domain.FundBuy,
		Qty: 648, Amount: 720_848, Currency: money.UAH, Broker: "inzhur",
	}); err != nil {
		t.Fatal(err)
	}
	funds, err := st.ListFunds(ctx)
	if err != nil || len(funds) != 1 {
		t.Fatalf("довідник фондів: %v %+v", err, funds)
	}
	f := funds[0]
	f.ExpectedYieldBP, f.ExpectedYieldCur, f.PayoutDay = 950, money.UAH, 10
	f.Kind = store.FundReinvesting
	if err := st.RenameFund(ctx, f.ID, f); err != nil {
		t.Fatal(err)
	}

	srv := New(st, testLogger())
	src, err := srv.loadSources(ctx, today)
	if err != nil {
		t.Fatal(err)
	}
	hold := domain.NewHoldings(src.lots, src.sales, src.bonds,
		src.fundOps, src.fundPrices, src.payoutDays(), today, nil)
	sch, err := buildSchedule(src, hold, today, today, 12)
	if err != nil {
		t.Fatal(err)
	}
	var calendar, account, month int64
	for _, cf := range sch.Cashflow { // лише фонд: іншого в портфелі немає
		if calendar == 0 {
			calendar, account = cf.Amount.Amount(), cf.OnAccount().Amount()
		}
		if !cf.Date.After(today.AddDays(30)) {
			month += cf.OnAccount().Amount()
		}
	}
	if calendar == 0 {
		t.Fatal("фонд мав лишитись у календарі: дохід нікуди не дівається")
	}

	inc, err := routeIncome(src, today, 12)
	if err != nil {
		t.Fatal(err)
	}
	route := inc[brokerCur{Broker: "inzhur", Currency: money.UAH}]
	if len(route) == 0 {
		t.Fatal("решта мала дійти до маршруту")
	}
	if route[0].Amount >= calendar {
		t.Fatalf("маршрут мав узяти лише решту: календар %d, маршрут %d",
			calendar, route[0].Amount)
	}
	if account != route[0].Amount {
		t.Errorf("на рахунок за календарем %d, за маршрутом %d — це та сама решта", account, route[0].Amount)
	}
	// «Отримано» в календарі відкриває розкладку на решту, а не на всю ренту.
	items, err := srv.Calendar(ctx, today, today)
	if err != nil {
		t.Fatal(err)
	}
	if it := items[0]; it.Amount.Amount() != calendar || it.Amount.Amount()-it.Kept != account || it.KeptIn != keptFund {
		t.Errorf("рядок календаря: уся сума %d, з неї в сертифікати %d (%s), чекали %d і на рахунок %d",
			it.Amount.Amount(), it.Kept, it.KeptIn, calendar, account)
	}
	// «Під рукою за 30 днів» — теж про рахунок.
	if l := mustState(t, srv).Liquidity; l.In30UAH.Minor()-l.AvailableNowUAH.Minor() != month {
		t.Errorf("за 30 днів під рукою стане %d, чекали %d", l.In30UAH.Minor()-l.AvailableNowUAH.Minor(), month)
	}
}

// Вклад розірвали достроково — відсотки, що прийшли до того, лишаються в архіві
// календаря на своїх місцях, а дальших немає. Так само під фільтром дат.
func TestCalendarKeepsInterestPaidBeforeClose(t *testing.T) {
	ctx, st, today := t.Context(), testStore(t), domain.NewDate(time.Now())
	calendar := func(from domain.Date) (rows []string) {
		t.Helper()
		items, err := New(st, testLogger()).Calendar(ctx, from, today)
		if err != nil {
			t.Fatal(err)
		}
		for _, it := range items {
			rows = append(rows, string(it.Date)+" "+it.Label+" "+it.Amount.Display())
		}
		return rows
	}
	// Другий вклад живий: розірваний мусить стати між його виплатами, а не в кінець.
	for _, bank := range []string{"nord", "ПРУТ"} {
		if _, err := st.AddTermDeposit(ctx, domain.Deposit{Bank: bank, Currency: money.UAH, Principal: 100_000_00, RateBP: 1200,
			OpenDate: today.AddDays(-150), MaturityDate: today.AddDays(200), Payout: domain.PayoutMonthly}); err != nil {
			t.Fatal(err)
		}
	}
	closed := today.AddDays(-10)
	expect := func(rows []string) (out []string) {
		for _, r := range rows {
			if !strings.Contains(r, "nord") || r < string(closed) {
				out = append(out, r)
			}
		}
		return out
	}
	all, late := expect(calendar(today.AddDays(-200))), expect(calendar(today.AddDays(-60)))
	deps, err := st.ListTermDeposits(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range deps {
		if d.Bank == "nord" {
			d.ClosedDate, d.ClosedAmount = closed, 100_200_00
			if err := st.UpdateTermDeposit(ctx, d); err != nil {
				t.Fatal(err)
			}
		}
	}
	if got := calendar(today.AddDays(-200)); !slices.Equal(slices.Sorted(slices.Values(got)), slices.Sorted(slices.Values(all))) ||
		!slices.IsSortedFunc(got, func(a, b string) int { return cmp.Compare(a[:10], b[:10]) }) {
		t.Errorf("увесь архів:\n%s\nчекали\n%s", strings.Join(got, "\n"), strings.Join(all, "\n"))
	}
	if got := calendar(today.AddDays(-60)); len(got) != len(late) {
		t.Errorf("за 60 днів %d рядків, чекали %d", len(got), len(late))
	}
}

// Пенсійна виплата стоїть у календарі до свого дня включно, а щомісячні йдуть
// далі. Різницею місяців вона зникала б першого числа місяця, у якому має прийти,
// — разом з усім графіком і назавжди.
func TestCalendarKeepsPensionUntilItsDay(t *testing.T) {
	ctx, st := t.Context(), testStore(t)
	for _, a := range []struct {
		acc   domain.NPFAccount
		value int64
	}{
		{domain.NPFAccount{Name: "Рік", AccessDate: "2027-03-31", PayoutYears: 1}, 120_000_00},
		{domain.NPFAccount{Name: "Разом", AccessDate: "2027-05-20", ExpectedYieldBP: 1200}, 50_000_00},
	} {
		a.acc.Currency, a.acc.IncomeTaxBP = money.UAH, 1000
		id, err := st.AddNPFAccount(ctx, a.acc)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := st.AddNPFOp(ctx, domain.NPFOp{NPFID: id, Date: "2026-07-01", Units: a.value * 10_000, Amount: a.value}); err != nil {
			t.Fatal(err)
		}
	}
	for _, c := range []struct {
		today, monthly domain.Date
		left           int
		lump           bool
	}{
		{"2027-02-26", "2027-03-31", 11, true}, // обрій — рік, дванадцята ще за ним
		{"2027-03-01", "2027-03-31", 12, true},
		{"2027-03-31", "2027-03-31", 12, true},
		{"2027-04-01", "2027-04-30", 11, true},
		{"2027-05-20", "2027-05-31", 10, true},
		{"2027-05-21", "2027-05-31", 10, false},
		{"2028-02-29", "2028-02-29", 1, false},
		{"2028-03-01", "", 0, false},
	} {
		items, err := New(st, testLogger()).Calendar(ctx, "2026-01-01", c.today)
		if err != nil {
			t.Fatal(err)
		}
		var monthly []domain.Date
		lump := false
		for _, it := range items {
			want := int64(9_000_00) // (120 000 − 10 %) / 12
			if it.Type == domain.PayRedemption {
				lump, want = it.Date == "2027-05-20", 45_000_00
				if c.today < "2027-05-01" { // до місяця доступу рахунок іще росте
					want = max(want+1, it.Amount.Amount())
				}
			} else {
				monthly = append(monthly, it.Date)
			}
			if it.Amount.Amount() != want {
				t.Errorf("%s: %s %s — %d, чекали %d", c.today, it.Date, it.ISIN, it.Amount.Amount(), want)
			}
		}
		if len(monthly) != c.left || c.left > 0 && monthly[0] != c.monthly || lump != c.lump {
			t.Errorf("%s: щомісячні %v, разова %v", c.today, monthly, lump)
		}
	}
}
