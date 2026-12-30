package engine

import (
	"context"
	"maps"
	"math"
	"slices"
	"testing"
	"time"

	"github.com/ODDsama/oddinvest/internal/domain"
	"github.com/ODDsama/oddinvest/internal/nbu"
	"github.com/ODDsama/oddinvest/internal/state"
	"github.com/ODDsama/oddinvest/internal/store"
	money "github.com/Rhymond/go-money"
)

const reserveISIN = "UA4000999999"

// reserveBondStore — папір із купоном 80 ₴, що вже надійшов, і погашенням
// через місяць: саме в найближчі 30 днів, щоб подвійний рахунок у
// ліквідності мав де проявитись.
func reserveBondStore(t *testing.T) (*store.Store, *Engine, domain.Date) {
	t.Helper()
	st := testStore(t)
	today := domain.NewDate(time.Now())
	pay := func(days int, typ domain.PayType, v int64) domain.Payment {
		return domain.Payment{ISIN: reserveISIN, PayDate: today.AddDays(days), Type: typ, PerBond: money.New(v, money.UAH)}
	}
	if err := st.ReplaceDirectory(context.Background(), []nbu.Security{{
		Bond: domain.Bond{ISIN: reserveISIN, Nominal: money.New(1000_00, money.UAH), RateBP: 1600, Maturity: today.AddDays(20)},
		Payments: []domain.Payment{pay(-160, domain.PayCoupon, 80_00), pay(-10, domain.PayCoupon, 80_00),
			pay(20, domain.PayCoupon, 80_00), pay(20, domain.PayRedemption, 1000_00)},
	}}, time.Now()); err != nil {
		t.Fatal(err)
	}
	return st, New(st, testLogger()), today
}

func reserveLot(on domain.Date) domain.Lot {
	return domain.Lot{ISIN: reserveISIN, Qty: 10, PricePerBond: money.New(1010_00, money.UAH),
		Fee: money.New(5_00, money.UAH), BuyDate: on, Channel: "nord", IsReserve: true}
}

func mustState(t *testing.T, e *Engine) *state.Doc {
	t.Helper()
	doc, err := e.BuildState(context.Background(), time.Now())
	if err != nil {
		t.Fatal(err)
	}
	return doc
}

// buyback — ціна викупу 10 паперів сьогодні.
func buyback(t *testing.T, e *Engine, lot domain.Lot, today domain.Date) int64 {
	t.Helper()
	pays, err := e.st.PaymentsFor(context.Background(), []string{lot.ISIN})
	if err != nil {
		t.Fatal(err)
	}
	return 10 * domain.BuybackPrice(lot, pays, domain.Arrived(nil, today), today)(today)
}

// Папір резерву — резерв за ціною викупу, доступний сьогодні, і ніде більше:
// ні в частці ОВДП, ні вдруге в «доступно за 30 днів» своїм погашенням.
func TestReserveBondIsReserveAtBuybackPrice(t *testing.T) {
	ctx := context.Background()
	st, e, today := reserveBondStore(t)
	if err := st.SetSetting(ctx, "monthly_expenses", "1000"); err != nil {
		t.Fatal(err)
	}
	if _, err := st.AddLot(ctx, reserveLot(today.AddDays(-5))); err != nil {
		t.Fatal(err)
	}
	doc := mustState(t, e)
	worth := buyback(t, e, reserveLot(today.AddDays(-5)), today)
	if worth <= 10_100_00 {
		t.Fatalf("викуп %d не виріс за пʼять днів від сплачених 1010000", worth)
	}
	if got := doc.ReserveUAH.Minor(); got != worth {
		t.Errorf("резерв %d, чекали %d", got, worth)
	}
	if got := doc.CapitalUAH.Minor(); got != worth {
		t.Errorf("капітал %d, чекали %d: папір порахований ще десь", got, worth)
	}
	if doc.Reserve == nil || doc.Reserve.LiquidUAH.Minor() != worth {
		t.Errorf("доступно сьогодні: %+v", doc.Reserve)
	}
	// Заробіток — те, на скільки викуп вищий за сплачене, мінус комісія.
	if want := worth - 10_105_00; doc.TotalReturn == nil || doc.TotalReturn.GainUAH.Minor() != want {
		t.Errorf("зароблено %+v, чекали %d", doc.TotalReturn, want)
	}
	if doc.NominalUAHEq.Minor() != 0 {
		t.Errorf("номінал портфеля %d — папір резерву в частці ОВДП", doc.NominalUAHEq.Minor())
	}
	if got := doc.Liquidity.In30UAH.Minor(); got != worth {
		t.Errorf("за 30 днів %d, чекали %d: погашення пораховане поверх викупу", got, worth)
	}
	if doc.Reserve.MovedMonthUAH.Minor() == 0 && today.AddDays(-5).Month() == today.Month() {
		t.Error("купівля в резерв не порахована відкладеним цього місяця")
	}
	if len(doc.Calendar) == 0 {
		t.Error("виплати паперу резерву зникли з календаря")
	}
	rows, err := e.SwitchRows(ctx, time.Now(), nil)
	if err != nil || len(rows) != 0 {
		t.Errorf("папір резерву радять обміняти: %+v, %v", rows, err)
	}
	src, err := e.loadSources(ctx, today)
	if err != nil {
		t.Fatal(err)
	}
	if ahead, err := futureIncome(src, today); err != nil || len(ahead) != 0 {
		t.Errorf("маршрут планує купівлі за гроші резерву: %+v, %v", ahead, err)
	}
}

// Ліміт «в одному папері» рахує обидві половини: свої штуки й куплені в
// резерв. Частка ОВДП і номінал портфеля від резерву при цьому не рухаються.
func TestPaperLimitCountsReserveBonds(t *testing.T) {
	ctx := context.Background()
	st, e, today := reserveBondStore(t)
	for k, v := range map[string]string{"limit_isin_pct": "25", "target_bonds_pct": "100"} {
		if err := st.SetSetting(ctx, k, v); err != nil {
			t.Fatal(err)
		}
	}
	own := reserveLot(today.AddDays(-5))
	own.Qty, own.IsReserve = 21, false
	if _, err := st.AddLot(ctx, own); err != nil {
		t.Fatal(err)
	}
	read := func() (paper, nominal, bondsPct float64) {
		doc := mustState(t, e)
		for _, c := range doc.Concentration {
			if c.Dimension == "isin" && c.Key == reserveISIN {
				paper = c.AmountUAH.Major()
			}
		}
		for _, r := range doc.Rebalance {
			if r.Dimension == "kind" && r.Key == "bonds" {
				bondsPct = r.CurrentPct
			}
		}
		return paper, doc.NominalUAHEq.Major(), bondsPct
	}
	paper, nominal, pct := read()
	if paper != 21_000 || pct == 0 {
		t.Fatalf("без резерву: у ліміті %.2f, частка ОВДП %.2f%% — чекали 21 000 і не нуль", paper, pct)
	}
	if _, err := st.AddLot(ctx, reserveLot(today.AddDays(-5))); err != nil {
		t.Fatal(err)
	}
	paper2, nominal2, pct2 := read()
	if want := 21_000 + float64(buyback(t, e, reserveLot(today.AddDays(-5)), today))/100; math.Abs(paper2-want) > 0.005 {
		t.Errorf("у ліміті %.2f, чекали %.2f: 21 папір портфеля й 10 резерву", paper2, want)
	}
	if nominal2 != nominal || pct2 != pct {
		t.Errorf("резерв зрушив портфель: номінал %.2f → %.2f, частка ОВДП %.2f%% → %.2f%%", nominal, nominal2, pct, pct2)
	}
}

// Прогноз папір резерву не бачить: ні тіла, ні його виплат.
func TestReserveBondDoesNotMoveProjection(t *testing.T) {
	ctx := context.Background()
	st, e, today := reserveBondStore(t)
	own := reserveLot(today.AddDays(-5))
	own.IsReserve = false
	if _, err := st.AddLot(ctx, own); err != nil {
		t.Fatal(err)
	}
	before := mustState(t, e)
	if len(before.Projection) == 0 {
		t.Fatal("прогнозу немає — тест нічого не перевіряє")
	}
	if _, err := st.AddLot(ctx, reserveLot(today.AddDays(-5))); err != nil {
		t.Fatal(err)
	}
	after := mustState(t, e)
	for i := range before.Projection {
		b, a := before.Projection[i], after.Projection[i]
		if b.WithReinvest.Minor() != a.WithReinvest.Minor() {
			t.Errorf("горизонт %d р.: %.2f → %.2f", b.Years, b.WithReinvest.Major(), a.WithReinvest.Major())
		}
	}
	if b, a := before.NominalUAHEq.Minor(), after.NominalUAHEq.Minor(); a != b {
		t.Errorf("номінал портфеля %d → %d від лота резерву того самого ISIN", b, a)
	}
}

// Купон і виручка лишаються в резерві, а наступна купівля в того самого
// брокера бере їх звідти — нових грошей зайшло рівно стільки, скільки
// коштувала перша. Історія резерву сходиться з його сумою.
func TestReserveBondMoneyStaysInReserve(t *testing.T) {
	ctx := context.Background()
	st, e, today := reserveBondStore(t)
	id, err := st.AddLot(ctx, reserveLot(today.AddDays(-30)))
	if err != nil {
		t.Fatal(err)
	}
	check := func(when string, want int64) {
		t.Helper()
		if got := mustState(t, e).ReserveUAH.Minor(); got != want {
			t.Errorf("%s: резерв %d, чекали %d", when, got, want)
		}
		src, err := e.loadSources(ctx, today)
		if err != nil {
			t.Fatal(err)
		}
		h, err := historyOf(src, "reserve", today)
		if err != nil {
			t.Fatal(err)
		}
		if got := h.value(today)[money.UAH]; got != want {
			t.Errorf("%s: історія резерву закінчується на %d, чекали %d", when, got, want)
		}
	}
	check("після купона", buyback(t, e, reserveLot(today.AddDays(-30)), today)+800_00)

	if _, err := st.AddSale(ctx, domain.Sale{LotID: id, SaleDate: today.AddDays(-3), Qty: 10,
		CleanPerBond: money.New(1010_00, money.UAH), Accrued: money.New(0, money.UAH)}); err != nil {
		t.Fatal(err)
	}
	check("після викупу", 10_100_00+800_00)

	if _, err := st.AddLot(ctx, reserveLot(today.AddDays(-2))); err != nil {
		t.Fatal(err)
	}
	check("після нової купівлі", 800_00-5_00+buyback(t, e, reserveLot(today.AddDays(-2)), today))

	ev, err := e.CashEvents(ctx)
	if err != nil {
		t.Fatal(err)
	}
	sum := SummarizeCash(ev, "1970-01-01", today)
	if sum.Income != 0 || sum.Purchase != 0 || sum.Outside != 10_105_00 {
		t.Errorf("рух грошей: дохід %d, покупки %d, у резерв %d — чекали одну першу купівлю",
			sum.Income, sum.Purchase, sum.Outside)
	}
}

// Ціна свого брокера веде вартість паперу резерву, чужа — ні; і той самий
// зріз дає ціну відмітці «без спреду».
func TestReserveBondFollowsItsBrokerQuote(t *testing.T) {
	ctx := context.Background()
	st, e, today := reserveBondStore(t)
	if _, err := st.AddLot(ctx, reserveLot(today.AddDays(-5))); err != nil {
		t.Fatal(err)
	}
	if err := st.SaveQuotes(ctx, []store.Quote{
		{ISIN: reserveISIN, Source: "nord", Date: today, PriceMinor: 1015_00, Currency: money.UAH, Origin: store.QuoteOriginManual},
		{ISIN: reserveISIN, Source: "ICU", Date: today, PriceMinor: 990_00, Currency: money.UAH},
	}); err != nil {
		t.Fatal(err)
	}
	if got := mustState(t, e).ReserveUAH.Minor(); got != 10_150_00 {
		t.Errorf("резерв %d, чекали 1015000 за ціною nord", got)
	}
	if _, err := st.AddBuybackOffer(ctx, store.BuybackOffer{Broker: "nord", ISIN: reserveISIN}); err != nil {
		t.Fatal(err)
	}
	rows, err := e.ReserveOffers(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 1 || rows[0].Price == nil || rows[0].Price.Amount != "1015.00" || rows[0].YTMPct <= 0 {
		t.Errorf("папір без спреду: %+v", rows)
	}
}

// Лот, переведений у резерв пізніше купівлі: старий купон лишається в
// портфелі, у резерв заходить лише ціна викупу того дня, а загальний
// результат від переведення не змінюється.
func TestReserveBondMovedLater(t *testing.T) {
	ctx := context.Background()
	st, e, today := reserveBondStore(t)
	lot := reserveLot(today.AddDays(-30))
	lot.IsReserve = false
	id, err := st.AddLot(ctx, lot)
	if err != nil {
		t.Fatal(err)
	}
	// Три папери продано ще з портфеля — резерву вони не стосуються.
	if _, err := st.AddSale(ctx, domain.Sale{LotID: id, SaleDate: today.AddDays(-8), Qty: 3,
		CleanPerBond: money.New(1000_00, money.UAH), Accrued: money.New(0, money.UAH)}); err != nil {
		t.Fatal(err)
	}
	lot.ID, lot.IsReserve, lot.ReserveSince = id, true, today.AddDays(-4)
	if err := st.UpdateLot(ctx, lot); err != nil {
		t.Fatal(err)
	}
	src, err := e.loadSources(ctx, today)
	if err != nil {
		t.Fatal(err)
	}
	price := domain.BuybackPrice(lot, src.pays, domain.Arrived(nil, today), today)
	doc := mustState(t, e)
	if got, want := doc.ReserveUAH.Minor(), 7*price(today); got < want-7 || got > want+7 {
		t.Errorf("резерв %d, чекали %d: без купона 80000 і без проданих трьох", got, want)
	}
	if doc.NominalUAHEq.Minor() != 0 {
		t.Errorf("номінал портфеля %d — переведений лот лишився в ньому", doc.NominalUAHEq.Minor())
	}
	// Заробіток — по всьому лоту: купон, продаж і викуп проти сплаченого.
	want := doc.ReserveUAH.Minor() + 800_00 + 3_000_00 - 10_105_00
	if doc.TotalReturn == nil || doc.TotalReturn.GainUAH.Minor() != want {
		t.Errorf("зароблено %+v, чекали %d", doc.TotalReturn, want)
	}
	h, err := historyOf(src, "reserve", today)
	if err != nil {
		t.Fatal(err)
	}
	if got := h.value(today)[money.UAH]; got != doc.ReserveUAH.Minor() {
		t.Errorf("історія резерву закінчується на %d, а він %d", got, doc.ReserveUAH.Minor())
	}
	if got := h.value(today.AddDays(-5))[money.UAH]; got != 0 {
		t.Errorf("до переведення в резерві вже %d", got)
	}
	ev, err := e.CashEvents(ctx)
	if err != nil {
		t.Fatal(err)
	}
	sum := SummarizeCash(ev, "1970-01-01", today)
	// З портфеля вийшло рівно те, що зайшло в резерв, а своїх грошей разом
	// від цього не побільшало. І це не продаж: куплено стільки ж, скільки й було.
	if moved := 7 * price(today.AddDays(-4)); sum.Outside != moved || sum.Moved != moved ||
		sum.Purchase != 3_000_00-10_105_00 {
		t.Errorf("переведено %d: у резерв %d, з портфеля %d, покупки %d", moved, sum.Outside, sum.Moved, sum.Purchase)
	}
	if sum.Income != 800_00 || sum.Own() != 10_105_00-3_000_00-800_00 {
		t.Errorf("рух грошей: дохід %d, своїх %d — переведення порахувалось грошима", sum.Income, sum.Own())
	}
	// «Машина часу» каже те саме: повернулось лише продане, а переведення —
	// одна подія, а не вихід із паперу поруч із внеском у резерв.
	line, err := e.Timeline(ctx, time.Now(), false)
	if err != nil {
		t.Fatal(err)
	}
	events := map[string]int64{}
	for _, p := range line.Points[:line.Today+1] {
		for _, ev := range p.Events {
			events[ev.Kind+" "+ev.Label] += ev.Amount.Minor()
		}
	}
	if want := map[string]int64{"added " + lot.ISIN: 10_105_00, "payout " + lot.ISIN: 800_00,
		"removed " + lot.ISIN: 3_000_00, "moved " + lot.ISIN: sum.Moved}; !maps.Equal(events, want) {
		t.Errorf("події стрічки %v, чекали %v", events, want)
	}
	rows, err := journalRecords(src, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 2 {
		t.Errorf("у журналі %d записів, а записано купівлю й продаж: %+v", len(rows), rows)
	}
	bonds, err := e.ReserveBonds(ctx, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if len(bonds) != 1 || bonds[0].LotID != id || bonds[0].Qty != 7 || bonds[0].Bought.Amount != "1010.00" {
		t.Errorf("папери резерву: %+v", bonds)
	}
}

// Переведення в день купона, який ще не прийшов: купон лишається портфелю, тож
// у резерв папір заходить за ціною вже без нього. Наступного дня — та сама ціна.
func TestReserveBondMovedOnCouponDay(t *testing.T) {
	const since = domain.Date("2026-09-23")
	pay := func(d domain.Date, typ domain.PayType, v int64) domain.Payment {
		return domain.Payment{ISIN: reserveISIN, PayDate: d, Type: typ, PerBond: money.New(v, money.UAH)}
	}
	moved := func(today domain.Date) int64 {
		lot := reserveLot("2026-08-24")
		lot.ID, lot.ReserveSince = 1, since
		src := &sources{lots: []domain.Lot{lot}, pays: []domain.Payment{pay(since, domain.PayCoupon, 80_00),
			pay("2027-03-24", domain.PayCoupon, 80_00), pay("2027-03-24", domain.PayRedemption, 1000_00)}}
		src.takeReserveLots(today)
		if len(src.reserveLots) != 1 {
			t.Fatalf("лотів резерву %d", len(src.reserveLots))
		}
		return src.reserveLots[0].PricePerBond.Amount()
	}
	// 1 010 ₴ за місяць до купона 80 ₴: після нього папір вартий близько 960.
	if got, next := moved(since), moved(since.AddDays(1)); got != next || got > 970_00 {
		t.Errorf("у день купона %d, назавтра %d — чекали однакові, без купона 8000", got, next)
	}
}

// Переведення паперу в резерв не виймає його зі зведеної дохідності, а
// готівка резерву в неї не входить.
func TestReserveBondStaysInBlendedYield(t *testing.T) {
	ctx := context.Background()
	st, e, today := reserveBondStore(t)
	lot := reserveLot(today.AddDays(-5))
	lot.IsReserve = false
	id, err := st.AddLot(ctx, lot)
	if err != nil {
		t.Fatal(err)
	}
	before := mustState(t, e)
	if before.BlendedYieldPct == 0 {
		t.Fatal("без резерву дохідності немає — тест нічого не перевіряє")
	}
	lot.ID, lot.IsReserve = id, true
	if err := st.UpdateLot(ctx, lot); err != nil {
		t.Fatal(err)
	}
	if _, err := st.AddReserveOp(ctx, store.ReserveOp{Date: today, Amount: 5000_00, Currency: money.UAH, Place: "сейф"}); err != nil {
		t.Fatal(err)
	}
	after := mustState(t, e)
	if after.BlendedYieldPct != before.BlendedYieldPct || after.BlendedYieldRealPct != before.BlendedYieldRealPct {
		t.Errorf("зведена %v/%v, а до переведення %v/%v", after.BlendedYieldPct, after.BlendedYieldRealPct,
			before.BlendedYieldPct, before.BlendedYieldRealPct)
	}
	if worth := buyback(t, e, lot, today); after.BlendedYieldBaseUAH.Minor() != worth || after.Reserve.BondsUAH.Minor() != worth {
		t.Errorf("база %v, папери резерву %v, викуп %d", after.BlendedYieldBaseUAH, after.Reserve.BondsUAH, worth)
	}
	// Дохідність резерву — по всій сумі: папери, гривня (мінус знецінення) і
	// долар (нуль).
	if err := st.SaveRate(ctx, money.USD, 40_0000, today); err != nil {
		t.Fatal(err)
	}
	if _, err := st.AddReserveOp(ctx, store.ReserveOp{Date: today, Amount: 125_00, Currency: money.USD, Place: "сейф"}); err != nil {
		t.Fatal(err)
	}
	r := mustState(t, e).Reserve
	paper, idle := r.BondsUAH.Major(), (1/(1+defaultDevaluationPct/100)-1)*100
	want := (paper*r.BondsYieldRealPct + 5000*idle) / (paper + 5000 + 5000)
	if r.YieldRealPct == nil || math.Abs(*r.YieldRealPct-want) > 0.01 {
		t.Errorf("дохідність резерву %v, чекали %.2f", r.YieldRealPct, want)
	}
}

// Дохідність резерву — за курсом дня кожного поповнення: гривня, що рік
// лежала під 10 % знецінення, втратила в доларах, а доларова нога — ні.
func TestReserveReturnUsesRateOfEachMove(t *testing.T) {
	ctx := context.Background()
	st := testStore(t)
	e := New(st, testLogger())
	today := domain.NewDate(time.Now())
	start := today.AddDays(-365)
	for d, r := range map[domain.Date]int64{start: 40_0000, today: 44_0000} {
		if err := st.SaveRate(ctx, money.USD, r, d); err != nil {
			t.Fatal(err)
		}
	}
	add := func(amount int64, cur, bank, place string, on domain.Date) {
		t.Helper()
		if _, err := st.AddReserveOp(ctx, store.ReserveOp{Date: on, Amount: amount, Currency: cur, Bank: bank, Place: place}); err != nil {
			t.Fatal(err)
		}
	}
	add(100_00, money.USD, "", "готівка", start)
	r := mustState(t, e).Reserve
	if r.ReturnRealPct == nil || *r.ReturnRealPct != 0 || r.Return == nil || *r.Return.XIRRPct != 10 || r.Return.GainUAH.Minor() != 400_00 {
		t.Fatalf("долари: реальна %v, у гривні %+v — чекали 0 %% і 10 %%", r.ReturnRealPct, r.Return)
	}

	add(4000_00, money.UAH, "nord", "", start)
	add(300_00, money.UAH, "nord", "банка", start)
	add(-300_00, money.UAH, "nord", "банка", today)
	r = mustState(t, e).Reserve
	// Вкладено $207,5 (100 + 100 + 7,5), назад 100 + 90,91 + 6,82 = 197,73.
	if r.ReturnRealPct == nil || *r.ReturnRealPct > -4.6 || *r.ReturnRealPct < -4.8 {
		t.Errorf("половина в гривні: реальна %v, чекали близько −4,7 %%", r.ReturnRealPct)
	}
	want := []state.ReserveHolding{
		{Place: "готівка", Currency: money.USD, Amount: state.Minor(100_00, money.USD), UAH: state.Minor(4400_00, money.UAH)},
		{Bank: "nord", Currency: money.UAH, Amount: state.Minor(4000_00, money.UAH), UAH: state.Minor(4000_00, money.UAH)},
	}
	if !slices.Equal(r.Holdings, want) {
		t.Errorf("місця %+v, чекали %+v", r.Holdings, want)
	}
}
