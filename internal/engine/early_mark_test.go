package engine

import (
	"context"
	"math"
	"slices"
	"strconv"
	"testing"
	"time"

	money "github.com/Rhymond/go-money"

	"github.com/ODDsama/oddinvest/internal/domain"
	"github.com/ODDsama/oddinvest/internal/nbu"
	"github.com/ODDsama/oddinvest/internal/state"
	"github.com/ODDsama/oddinvest/internal/store"
)

// Виплату відмітили раніше за графік і перевклали того ж дня. Гроші лягли в день
// позначки, і лишаються на ньому й назавтра, і після дати графіка: інакше купівля
// щоразу опинялась би раніше за виплату, дохід чекав би знову, а погашений вклад
// резерву стояв би поруч із новим, відкритим на ті самі гроші.
func TestEarlyMarkKeepsItsDay(t *testing.T) {
	ctx := context.Background()
	st, e, today := reserveBondStore(t)
	due := today.AddDays(3)
	must := func(id int64, err error) int64 {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	own := reserveDeposit("ПРУТ", 5_000_00, today.AddDays(-100), due)
	own.IsReserve = false
	ownKey := domain.Deposit{ID: must(st.AddTermDeposit(ctx, own))}.SyntheticISIN()
	reserveKey := domain.Deposit{ID: must(st.AddTermDeposit(ctx, reserveDeposit("nord", 10_000_00, today.AddDays(-100), due)))}.SyntheticISIN()
	for _, key := range []string{ownKey, reserveKey} {
		if err := st.SetPaymentStatus(ctx, key, due, domain.StatusReceived); err != nil {
			t.Fatal(err)
		}
	}
	must(st.AddFundOp(ctx, domain.FundOp{Date: today, Fund: "Тест", Kind: domain.FundBuy, Qty: 5, Amount: 5_000_00, Currency: money.UAH}))
	must(st.AddTermDeposit(ctx, reserveDeposit("nord", 10_000_00, today, today.AddDays(200))))

	for _, days := range []int{0, 1, 3, 4, 30} {
		now := time.Now().AddDate(0, 0, days)
		doc, err := e.BuildState(ctx, now)
		if err != nil {
			t.Fatal(err)
		}
		if got := doc.UninvestedUAH.Minor(); got != 0 {
			t.Errorf("через %d дн.: дохід чекає %d, а його перевклали в день позначки", days, got)
		}
		if got := doc.ReserveUAH.Minor(); got != 10_000_00 {
			t.Errorf("через %d дн.: резерв %d, чекали 10 000,00", days, got)
		}
		jr, err := e.Journal(ctx, now, JournalQuery{Kind: "deposit", Schedule: true, Limit: 20})
		if err != nil {
			t.Fatal(err)
		}
		paid := 0
		for _, r := range jr.Rows {
			if r.Scheduled {
				if paid++; r.Date != today {
					t.Errorf("через %d дн.: журнал датує виплату %s, а прийшла вона %s", days, r.Date, today)
				}
			}
		}
		if paid != 2 {
			t.Errorf("через %d дн.: виплат у журналі %d, чекали 2", days, paid)
		}
		src, err := e.loadSources(ctx, domain.NewDate(now))
		if err != nil {
			t.Fatal(err)
		}
		h, err := historyOf(src, ownKey, domain.NewDate(now))
		if err != nil {
			t.Fatal(err)
		}
		if v := h.value(today)[money.UAH]; v != 0 || h.moves[len(h.moves)-1].day != today {
			t.Errorf("через %d дн.: в історії вкладу на день позначки ще %d, рухи %+v", days, v, h.moves)
		}
	}
}

// Те саме для паперу, що є і в портфелі, і в резерві: погашення з останнім купоном
// відмічено чотири дні тому, задовго до графіка, і того ж дня перевкладено.
func TestEarlyMarkOfPaperKeepsItsDay(t *testing.T) {
	ctx := context.Background()
	st, e, today := reserveBondStore(t)
	paid, due := today.AddDays(-4), today.AddDays(20)
	reserve := reserveLot(today.AddDays(-5))
	own := reserve
	own.IsReserve = false
	for _, l := range []domain.Lot{own, reserve} {
		if _, err := st.AddLot(ctx, l); err != nil {
			t.Fatal(err)
		}
	}
	if err := st.MarkReceived(ctx, reserveISIN, due, time.Now().AddDate(0, 0, -4)); err != nil {
		t.Fatal(err)
	}
	if _, err := st.AddFundOp(ctx, domain.FundOp{Date: paid, Fund: "Тест", Kind: domain.FundBuy, Qty: 5, Amount: 10_800_00, Currency: money.UAH}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.AddTermDeposit(ctx, reserveDeposit("nord", 10_800_00, paid, today.AddDays(200))); err != nil {
		t.Fatal(err)
	}
	log, err := e.CashEvents(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if sum := SummarizeCash(log, paid, paid); sum.Principal != 10_000_00 || sum.Income != 800_00 {
		t.Errorf("рух грошей за день позначки: тіло %d, купон %d; чекали 10 000,00 і 800,00", sum.Principal, sum.Income)
	}
	for _, days := range []int{0, 1, 20, 21} {
		now := time.Now().AddDate(0, 0, days)
		doc, err := e.BuildState(ctx, now)
		if err != nil {
			t.Fatal(err)
		}
		if idle, kept := doc.UninvestedUAH.Minor(), doc.ReserveUAH.Minor(); idle != 0 || kept != 10_800_00 {
			t.Errorf("через %d дн.: чекає %d, у резерві %d; чекали 0 і 10 800,00", days, idle, kept)
		}
		src, err := e.loadSources(ctx, domain.NewDate(now))
		if err != nil {
			t.Fatal(err)
		}
		h, err := historyOf(src, "bond:"+reserveISIN, domain.NewDate(now))
		if err != nil {
			t.Fatal(err)
		}
		if v := h.value(paid)[money.UAH]; v != 0 || h.moves[0].day != paid {
			t.Errorf("через %d дн.: в історії паперу на день позначки ще %d, рухи %+v", days, v, h.moves)
		}
		// Історія резерву бачить погашення тим самим днем, а не сьогоднішнім.
		if h, err = historyOf(src, "reserve", domain.NewDate(now)); err != nil {
			t.Fatal(err)
		}
		if v := h.value(paid)[money.UAH]; v != 10_800_00 {
			t.Errorf("через %d дн.: в історії резерву на день позначки %d, чекали 10 800,00", days, v)
		}
	}
}

// Відмічена наперед виплата вже прийшла: попереду її немає ніде. «Наступна» —
// та, що справді попереду, календар документа (за ним Home Assistant нагадує про
// день виплати) її не обіцяє, а «за 30 днів» і прогноз не рахують тих самих
// грошей удруге — поруч із резервом, куди вони повернулись.
func TestEarlyMarkIsNotAheadAnymore(t *testing.T) {
	ctx := context.Background()
	docOf := func(marked bool) (*state.Doc, domain.Date) {
		st, e, today := reserveBondStore(t)
		due, later := today.AddDays(3), today.AddDays(20)
		for k, v := range map[string]string{"goal_amount": "2000000", "goal_currency": "UAH", "goal_date": string(today.AddMonths(60))} {
			if err := st.SetSetting(ctx, k, v); err != nil {
				t.Fatal(err)
			}
		}
		own := reserveDeposit("ПРУТ", 5_000_00, today.AddDays(-100), due)
		own.IsReserve = false
		next := reserveDeposit("ПРУТ", 2_000_00, today.AddDays(-100), later)
		next.IsReserve = false
		if _, err := st.AddTermDeposit(ctx, next); err != nil {
			t.Fatal(err)
		}
		if marked {
			for _, d := range []domain.Deposit{own, reserveDeposit("nord", 10_000_00, today.AddDays(-100), due)} {
				id, err := st.AddTermDeposit(ctx, d)
				if err != nil {
					t.Fatal(err)
				}
				if err := st.SetPaymentStatus(ctx, domain.Deposit{ID: id}.SyntheticISIN(), due, domain.StatusReceived); err != nil {
					t.Fatal(err)
				}
			}
		}
		return mustState(t, e), later
	}
	doc, later := docOf(true)
	without, _ := docOf(false)
	if doc.NextPayment == nil || doc.NextPayment.Date != string(later) {
		t.Errorf("наступна виплата %+v, чекали %s", doc.NextPayment, later)
	}
	if len(doc.Calendar) != 1 || len(doc.TopPayments) != 1 {
		t.Errorf("попереду %d виплат і %d найближчих, чекали по одній", len(doc.Calendar), len(doc.TopPayments))
	}
	// 10 000 резерву, що вже повернулись, і 2 000 вкладу, що ще попереду.
	if got := doc.Liquidity.In30UAH.Minor(); got != 12_000_00 {
		t.Errorf("за 30 днів %d, чекали 12 000,00", got)
	}
	need := func(d *state.Doc) []string {
		var out []string
		for _, r := range d.Forecast.Rows {
			out = append(out, r.Key+" "+strconv.FormatFloat(r.RequiredMonthly.Major(), 'f', 2, 64))
		}
		return out
	}
	if got, want := need(doc), need(without); len(want) == 0 || !slices.Equal(got, want) {
		t.Errorf("прогноз спирається на гроші, що вже прийшли: вносити %v, чекали %v", got, want)
	}
	// Дохід місяця їх памʼятає: вони в ньому є.
	if got := doc.MonthIncomingUAH.Minor(); later.Month() == domain.NewDate(time.Now()).Month() && got < 7_000_00 {
		t.Errorf("дохід місяця %d забув відмічене", got)
	}
}

// Гроші, що вже прийшли, не міняються від того, що записали після них: ні докупівлею
// на той самий купон, ні продажем, ні викупом паперу резерву, ні розірванням вкладу
// чи поповненням. Ні того дня, ні після дати графіка, коли кількість паперів уже інша.
func TestEarlyMoneyIgnoresLaterRecords(t *testing.T) {
	ctx := context.Background()
	type numbers struct{ month, tax, journal, idle, reserve int64 }
	for _, c := range []struct {
		name    string
		deposit bool
		reserve bool
		later   func(st *store.Store, id int64, today domain.Date) error
	}{
		{name: "докуплено", later: func(st *store.Store, _ int64, today domain.Date) error {
			l := reserveLot(today)
			l.IsReserve, l.Qty = false, 2
			_, err := st.AddLot(ctx, l)
			return err
		}},
		{name: "продано", later: func(st *store.Store, id int64, today domain.Date) error {
			return sellLot(st, id, 4, today)
		}},
		{name: "резерв викуплено", reserve: true, later: func(st *store.Store, id int64, today domain.Date) error {
			return sellLot(st, id, 10, today)
		}},
		{name: "вклад розірвано", deposit: true, later: closeDeposit},
		{name: "вклад резерву розірвано", deposit: true, reserve: true, later: closeDeposit},
		{name: "вклад поповнено", deposit: true, later: func(st *store.Store, id int64, today domain.Date) error {
			_, err := st.AddDepositTopup(ctx, domain.DepositTopup{DepositID: id, Date: today, Amount: 50_000_00})
			return err
		}},
	} {
		st, e, today := reserveBondStore(t)
		var id int64
		var key string
		due := today.AddDays(5)
		if c.deposit {
			open := due.AddMonthsClamp(-3)
			due = open.AddMonthsClamp(3) // з 31 числа виходить на день-три раніше
			dep := reserveDeposit("nord", 60_000_00, open, open.AddMonthsClamp(12))
			dep.RateBP, dep.Payout, dep.IsReserve = 1500, domain.PayoutMonthly, c.reserve
			var err error
			if id, err = st.AddTermDeposit(ctx, dep); err != nil {
				t.Fatal(err)
			}
			key = domain.Deposit{ID: id}.SyntheticISIN()
		} else {
			// Купон через пʼять днів, погашення далеко.
			pay := func(days int, typ domain.PayType, v int64) domain.Payment {
				return domain.Payment{ISIN: reserveISIN, PayDate: today.AddDays(days), Type: typ, PerBond: money.New(v, money.UAH)}
			}
			if err := st.ReplaceDirectory(ctx, []nbu.Security{{
				Bond: domain.Bond{ISIN: reserveISIN, Nominal: money.New(1000_00, money.UAH), RateBP: 1600, Maturity: today.AddDays(369)},
				Payments: []domain.Payment{pay(5, domain.PayCoupon, 80_00), pay(187, domain.PayCoupon, 80_00),
					pay(369, domain.PayCoupon, 80_00), pay(369, domain.PayRedemption, 1000_00)},
			}}, time.Now()); err != nil {
				t.Fatal(err)
			}
			l := reserveLot(today.AddDays(-40))
			l.IsReserve, l.Fee = c.reserve, money.New(0, money.UAH)
			var err error
			if id, err = st.AddLot(ctx, l); err != nil {
				t.Fatal(err)
			}
			key = reserveISIN
		}
		if err := st.SetPaymentStatus(ctx, key, due, domain.StatusReceived); err != nil {
			t.Fatal(err)
		}
		measure := func(days int) numbers {
			t.Helper()
			now := time.Now().AddDate(0, 0, days)
			log, err := e.CashEvents(ctx)
			if err != nil {
				t.Fatal(err)
			}
			tax, err := e.TaxReport(ctx, 0, today, today, now)
			if err != nil {
				t.Fatal(err)
			}
			jr, err := e.Journal(ctx, now, JournalQuery{Schedule: true, Limit: 50})
			if err != nil {
				t.Fatal(err)
			}
			out := numbers{month: SummarizeCash(log, today, today).Income, tax: int64(math.Round(tax.GrossUAH * 100))}
			for _, r := range jr.Rows {
				if r.Scheduled && r.Date == today {
					out.journal += r.minor
				}
			}
			doc, err := e.BuildState(ctx, now)
			if err != nil {
				t.Fatal(err)
			}
			out.idle, out.reserve = doc.UninvestedUAH.Minor(), doc.ReserveUAH.Minor()
			return out
		}
		was, wasLater := measure(0), measure(30)
		if was.journal == 0 || was.tax == 0 || was.month == 0 != c.reserve {
			t.Fatalf("%s: виплата не стала грошима: %+v", c.name, was)
		}
		if err := c.later(st, id, today); err != nil {
			t.Fatal(err)
		}
		for days, want := range map[int]numbers{0: was, 30: wasLater} {
			got := measure(days)
			if got.month != want.month || got.tax != want.tax || got.journal != want.journal {
				t.Errorf("%s, через %d дн.: виплата тепер %+v, а була %+v", c.name, days, got, want)
			}
		}
		// Усе викуплене чи розірване — у резерві, разом із тим, що прийшло раніше.
		if c.reserve {
			want := int64(10_800_00)
			if c.deposit {
				want = was.reserve // банк віддав рівно тіло
			}
			if got := measure(0).reserve; got != want {
				t.Errorf("%s: резерв %d, чекали %d", c.name, got, want)
			}
		}
	}
}

func sellLot(st *store.Store, id, qty int64, on domain.Date) error {
	_, err := st.AddSale(context.Background(), domain.Sale{LotID: id, SaleDate: on, Qty: qty,
		CleanPerBond: money.New(1000_00, money.UAH), Accrued: money.New(0, money.UAH)})
	return err
}

func closeDeposit(st *store.Store, id int64, on domain.Date) error {
	deps, err := st.ListTermDeposits(context.Background())
	if err != nil {
		return err
	}
	d := deps[slices.IndexFunc(deps, func(d domain.Deposit) bool { return d.ID == id })]
	d.ClosedDate, d.ClosedAmount = on, d.Principal
	return st.UpdateTermDeposit(context.Background(), d)
}

// Позначку зняли вже після дати графіка: виплата знов рахується на ту дату, а папір
// до неї продали. Скільки готівки резерву після цього лишиться, питання мусить
// знати: купон прийшов позначкою, а не графіком.
func TestUnmarkAfterSaleTakesTheMoneyBack(t *testing.T) {
	ctx := context.Background()
	st, e, today := reserveBondStore(t)
	due := today.AddDays(-10)
	id, err := st.AddLot(ctx, reserveLot(today.AddDays(-40)))
	if err != nil {
		t.Fatal(err)
	}
	if err := st.MarkReceived(ctx, reserveISIN, due, time.Now().AddDate(0, 0, -14)); err != nil {
		t.Fatal(err)
	}
	if err := sellLot(st, id, 10, today.AddDays(-12)); err != nil {
		t.Fatal(err)
	}
	was, will, err := e.CashUnmarked(ctx, reserveISIN, due)
	if err != nil {
		t.Fatal(err)
	}
	spot := ReserveSpot{Bank: "nord", Currency: money.UAH}
	if a, b := was[0].Cash[spot].Total(), will[0].Cash[spot].Total(); a != 10_800_00 || b != 10_000_00 {
		t.Errorf("готівка %d, а без позначки %d; чекали 10 800,00 і 10 000,00", a, b)
	}

	// Відсотки вкладу, розірваного між позначкою й графіком, — так само: без неї їх
	// не було.
	dep := reserveDeposit("ПРУТ", 60_000_00, today.AddDays(-2).AddMonthsClamp(-1), today.AddDays(-2).AddMonthsClamp(11))
	dep.RateBP, dep.Payout = 1500, domain.PayoutMonthly
	if id, err = st.AddTermDeposit(ctx, dep); err != nil {
		t.Fatal(err)
	}
	key := domain.Deposit{ID: id}.SyntheticISIN()
	due = dep.OpenDate.AddMonthsClamp(1)
	if err := st.MarkReceived(ctx, key, due, time.Now().AddDate(0, 0, -8)); err != nil {
		t.Fatal(err)
	}
	if err := closeDeposit(st, id, today.AddDays(-7)); err != nil {
		t.Fatal(err)
	}
	if was, will, err = e.CashUnmarked(ctx, key, due); err != nil {
		t.Fatal(err)
	}
	spot.Bank = "ПРУТ"
	if a, b := was[0].Cash[spot].Total(), will[0].Cash[spot].Total(); a <= 60_000_00 || b != 60_000_00 {
		t.Errorf("готівка %d, а без позначки %d; чекали відсотки й 60 000,00", a, b)
	}
}

// Записи, що сперечаються: погашення прийшло, а продаж записано пізнішим днем. Так
// буває, коли день погашення називає виписка. Прийшло воно за цілий лот, і документ
// будується, а не падає на лоті, від якого до дати графіка нічого не лишилось.
func TestEarlyRedemptionThenLaterSale(t *testing.T) {
	ctx := context.Background()
	st, e, today := reserveBondStore(t)
	lot := reserveLot(today.AddDays(-40))
	lot.IsReserve = false
	id, err := st.AddLot(ctx, lot)
	if err != nil {
		t.Fatal(err)
	}
	if err := sellLot(st, id, 10, today.AddDays(-1)); err != nil {
		t.Fatal(err)
	}
	if err := st.MarkReceived(ctx, reserveISIN, today.AddDays(20), time.Now().AddDate(0, 0, -4)); err != nil {
		t.Fatal(err)
	}
	mustState(t, e)
	log, err := e.CashEvents(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if sum := SummarizeCash(log, today.AddDays(-4), today.AddDays(-4)); sum.Principal != 10_000_00 || sum.Income != 800_00 {
		t.Errorf("того дня прийшло тіла %d і купона %d, чекали 10 000,00 і 800,00", sum.Principal, sum.Income)
	}
}

// Папір і вклад погашено, і це відмічено раніше за графік: їхніх грошей попереду
// вже немає ні в драбині погашень, ні в ліміті «в одному році», ні в «Профілі
// надходжень». Лишається одне повернення — далекого паперу.
func TestEarlyRedemptionIsNotAhead(t *testing.T) {
	ctx := context.Background()
	st, e, today := reserveBondStore(t)
	due, far := today.AddDays(20), today.AddDays(900)
	const other = "UA4000888888"
	soon := reserveLot(today.AddDays(-40))
	soon.IsReserve, soon.Qty = false, 30
	// Перший лот — до оновлення довідника: воно лишає графік лише своїх паперів.
	if _, err := st.AddLot(ctx, soon); err != nil {
		t.Fatal(err)
	}
	if err := st.ReplaceDirectory(ctx, []nbu.Security{{
		Bond: domain.Bond{ISIN: other, Nominal: money.New(1000_00, money.UAH), RateBP: 1600, Maturity: far},
		Payments: []domain.Payment{{ISIN: other, PayDate: far, Type: domain.PayCoupon, PerBond: money.New(80_00, money.UAH)},
			{ISIN: other, PayDate: far, Type: domain.PayRedemption, PerBond: money.New(1000_00, money.UAH)}},
	}}, time.Now()); err != nil {
		t.Fatal(err)
	}
	late := soon
	late.ISIN, late.Qty = other, 10
	if _, err := st.AddLot(ctx, late); err != nil {
		t.Fatal(err)
	}
	dep := reserveDeposit("ПРУТ", 5_000_00, today.AddDays(-100), due)
	dep.IsReserve = false
	id, err := st.AddTermDeposit(ctx, dep)
	if err != nil {
		t.Fatal(err)
	}
	if err := st.SetSetting(ctx, "limit_year_pct", "50"); err != nil {
		t.Fatal(err)
	}
	if _, err := st.AddPlanFlow(ctx, planFlow(0, "зарплата", "2026-01-10", 5_000)); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{reserveISIN, domain.Deposit{ID: id}.SyntheticISIN()} {
		if err := st.SetPaymentStatus(ctx, key, due, domain.StatusReceived); err != nil {
			t.Fatal(err)
		}
	}
	doc := mustState(t, e)
	if len(doc.Ladder) != 1 || doc.Ladder[0].Year != far.Year() || doc.Ladder[0].UAH.Minor() != 10_000_00 {
		t.Errorf("драбина %+v, чекали лише %d на 10 000", doc.Ladder, far.Year())
	}
	for _, c := range doc.Concentration {
		if c.Dimension == "year" && c.Key != strconv.Itoa(far.Year()) {
			t.Errorf("ліміт року рахує погашене: %+v", c)
		}
	}
	plan, _, err := e.PlanTimeline(ctx, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if plan.Profile == nil || len(plan.Profile.Events) > 0 {
		t.Fatalf("у профілі надходжень %+v, а повернення цього року вже в руках", plan.Profile)
	}
	for _, p := range plan.Profile.Points {
		if !p.Income.IsZero() {
			t.Errorf("%s профіль обіцяє дохід %v, а він уже прийшов", p.Date, p.Income)
		}
	}
	for _, in := range plan.Instruments {
		if in.To != string(far) {
			t.Errorf("на стрічці строк, якого вже немає: %+v", in)
		}
	}
}
