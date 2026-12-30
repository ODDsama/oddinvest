package engine

import (
	"context"
	"log/slog"
	"math"
	"testing"
	"time"

	money "github.com/Rhymond/go-money"

	"github.com/ODDsama/oddinvest/internal/domain"
	"github.com/ODDsama/oddinvest/internal/nbu"
	"github.com/ODDsama/oddinvest/internal/store"
)

// Вклад дешевший у відсотках, але рветься цілком: заради дрібниці дешевше
// продати кілька паперів, а на більшу суму — навпаки.
func TestTakeCheapestWhole(t *testing.T) {
	rows := func() []*NeedRow {
		return []*NeedRow{
			{Kind: "bond", net: 50_000, unit: 1_000, loss: 1_000},          // 2%
			{Kind: "deposit", net: 40_000, whole: true, loss: 400},         // 1%
			{Kind: "fund", net: 10_000, unit: 10, loss: 100, later: 1_000}, // 11%
		}
	}
	for _, c := range []struct {
		need, bond, deposit, fund, short float64
	}{
		{0, 0, 0, 0, 0},
		{5_300, 6_000, 0, 0, 0}, // 6 паперів за 120 проти вкладу за 400
		{30_000, 0, 40_000, 0, 0},
		{45_000, 5_000, 40_000, 0, 0},
		{99_995, 50_000, 40_000, 10_000, 0},
		{120_000, 50_000, 40_000, 10_000, 20_000},
	} {
		r := rows()
		short := takeCheapest(c.need, r)
		got := map[string]float64{}
		for _, x := range r {
			got[x.Kind] = x.take
		}
		if math.Abs(short-c.short) > 0.01 || math.Abs(got["bond"]-c.bond) > 0.01 ||
			math.Abs(got["deposit"]-c.deposit) > 0.01 || math.Abs(got["fund"]-c.fund) > 0.01 {
			t.Errorf("%.0f: узято %v, бракує %.2f; чекали %+v", c.need, got, short, c)
		}
	}
}

// Безплатний вклад не привід рвати ще один, якого сума не потребує, а з двох
// безплатних іде менший, хоч би в якому порядку вони стояли.
func TestTakeCheapestNoSpareDeposit(t *testing.T) {
	small := &NeedRow{Kind: "deposit", net: 20_000, whole: true}
	big := &NeedRow{Kind: "deposit", net: 90_000, whole: true}
	for _, rows := range [][]*NeedRow{{small, big}, {big, small}} {
		small.take, big.take = 0, 0
		if short := takeCheapest(15_000, rows); short != 0 || small.take != 20_000 || big.take != 0 {
			t.Errorf("узято %.0f і %.0f, бракує %.0f", small.take, big.take, short)
		}
	}
}

// Вкладів більше, ніж перебирається: зайві теж у черзі, а не губляться.
func TestTakeCheapestManyDeposits(t *testing.T) {
	rows := make([]*NeedRow, needWholeMax+2)
	for i := range rows {
		rows[i] = &NeedRow{Kind: "deposit", net: 1_000, whole: true, loss: float64(i)}
	}
	if short := takeCheapest(needWholeMax*1_000+500, rows); short != 0 ||
		rows[needWholeMax].take != 1_000 || rows[needWholeMax+1].take != 0 {
		t.Errorf("бракує %.0f, узято %.0f і %.0f", short, rows[needWholeMax].take, rows[needWholeMax+1].take)
	}
}

const (
	needWeak   = "UA4000000001" // купон 10%
	needStrong = "UA4000000002" // купон 20%
)

func needFixture(t *testing.T) (*store.Store, *Engine, time.Time, int64) {
	t.Helper()
	ctx := context.Background()
	st := testStore(t)
	now := time.Date(2026, 12, 17, 12, 0, 0, 0, time.UTC)
	bond := func(isin string, coupon int64) nbu.Security {
		s := nbu.Security{Bond: domain.Bond{ISIN: isin, Nominal: money.New(100_000, money.UAH),
			RateBP: coupon / 5, Maturity: "2028-12-17"}}
		for _, d := range []domain.Date{"2026-06-17", "2027-06-17", "2027-12-17", "2028-06-17", "2028-12-17"} {
			s.Payments = append(s.Payments, domain.Payment{ISIN: isin, PayDate: d, Type: domain.PayCoupon,
				PerBond: money.New(coupon, money.UAH)})
		}
		s.Payments = append(s.Payments, domain.Payment{ISIN: isin, PayDate: "2028-12-17",
			Type: domain.PayRedemption, PerBond: money.New(100_000, money.UAH)})
		return s
	}
	if err := st.ReplaceDirectory(ctx, []nbu.Security{bond(needWeak, 5_000), bond(needStrong, 10_000)}, now); err != nil {
		t.Fatal(err)
	}
	must := func(id int64, err error) int64 {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	must(0, st.SaveRate(ctx, "USD", 441234, "2026-07-15"))
	must(0, st.SetSetting(ctx, "monthly_expenses", "20000"))
	broker := must(st.AddBroker(ctx, "Мій"))
	must(0, st.SetBrokerQuoteSource(ctx, broker, "Inzhur"))
	lot := func(isin string) int64 {
		return must(st.AddLot(ctx, domain.Lot{ISIN: isin, Qty: 20, PricePerBond: money.New(100_000, money.UAH),
			BuyDate: "2026-11-01", Channel: "Мій"}))
	}
	weak := lot(needWeak)
	lot(needStrong)
	must(0, st.SaveQuotes(ctx, []store.Quote{
		{ISIN: needWeak, Source: "Inzhur", Date: "2026-12-16", PriceMinor: 97_000, Currency: money.UAH},
		{ISIN: needStrong, Source: "Inzhur", Date: "2026-12-16", PriceMinor: 107_000, Currency: money.UAH},
	}))
	must(st.AddReserveOp(ctx, store.ReserveOp{Date: "2026-11-01", Amount: 1_000_000, Currency: money.UAH}))
	goal := must(st.AddGoal(ctx, store.Goal{Name: "Авто", TargetAmount: 50_000_000, Currency: money.UAH}))
	must(st.AddGoalOp(ctx, store.GoalOp{GoalID: goal, Date: "2026-11-01", Amount: 500_000, Currency: money.UAH}))
	return st, New(st, slog.New(slog.DiscardHandler)), now, weak
}

func needRow(t *testing.T, d *NeedDoc, kind, name string) NeedRow {
	t.Helper()
	for _, r := range d.Rows {
		if r.Kind == kind && r.Name == name {
			return r
		}
	}
	t.Fatalf("немає рядка %s/%s: %+v", kind, name, d.Rows)
	return NeedRow{}
}

func TestNeed(t *testing.T) {
	ctx := context.Background()
	_, e, now, _ := needFixture(t)
	ask := func(amount int64, by domain.Date, bids map[string]string) *NeedDoc {
		t.Helper()
		d, err := e.Need(ctx, now, NeedQuery{Amount: amount, Currency: money.UAH, By: by, Bids: bids})
		if err != nil {
			t.Fatal(err)
		}
		return d
	}

	// Вміщається в резерв — нічого не коштує й портфеля не чіпає.
	d := ask(800_000, "", nil)
	near(t, "ціна з резерву", d.CostUAH.Major(), 0)
	near(t, "лишок резерву", d.ReserveLeftUAH.Major(), 2_000)
	if d.ReserveWasMonths == nil || *d.ReserveWasMonths != 0.5 || *d.ReserveLeftMonths != 0.1 {
		t.Errorf("місяці запасу: %v → %v", d.ReserveWasMonths, d.ReserveLeftMonths)
	}

	// Резерв, ціль, а далі слабший папір — хоч спред у них однаковий.
	d = ask(2_000_000, "", nil)
	weak, strong := needRow(t, d, "bond", needWeak), needRow(t, d, "bond", needStrong)
	near(t, "резерв", needRow(t, d, "reserve", "").TakeUAH.Major(), 10_000)
	near(t, "ціль", needRow(t, d, "goal", "Авто").TakeUAH.Major(), 5_000)
	if weak.TakeQty != 6 || strong.TakeQty != 0 {
		t.Errorf("паперів узято %d слабких і %d сильних, чекали 6 і 0", weak.TakeQty, strong.TakeQty)
	}
	if weak.SpreadFrom != needSpreadDefault || weak.SpreadPct != needSpreadPct || weak.Quoted != "2026-12-16" {
		t.Errorf("підстава ціни: %+v", weak)
	}
	// Спред 1% від приблизно 970 ₴ на шести паперах.
	if l := weak.LossUAH.Major(); l < 57 || l > 60 {
		t.Errorf("втрачено зараз %.2f, чекали близько 58", l)
	}
	// А за рік шість паперів, що дають під 12 % річних, принесли б 5820 × 11,9 %
	// мінус знецінення: близько 300 ₴.
	if l := weak.LaterUAH.Major(); l < 200 || l > 400 || weak.CostUAH.Minor() != weak.LossUAH.Add(weak.LaterUAH).Minor() {
		t.Errorf("ціна мусить бути втратою й доходом за рік: %+v", weak)
	}
	near(t, "зайве", d.OverUAH.Major(), 15_000+weak.TakeUAH.Major()-20_000)

	// Дохідніший папір коштує дорожче, тож до нього черга доходить пізніше.
	d = ask(5_500_000, "", nil)
	weak, strong = needRow(t, d, "bond", needWeak), needRow(t, d, "bond", needStrong)
	if weak.TakeQty != 20 || strong.TakeQty == 0 || strong.LaterUAH.Major()/float64(strong.TakeQty) <=
		weak.LaterUAH.Major()/float64(weak.TakeQty) {
		t.Errorf("сильний мав коштувати дорожче: %+v / %+v", weak, strong)
	}

	// Власна ціна сильніша за оцінку й міняє порядок.
	d = ask(2_000_000, "", map[string]string{NeedBidKey(needWeak, "Мій"): "800.00"})
	weak = needRow(t, d, "bond", needWeak)
	if weak.SpreadFrom != needSpreadBid || weak.Bid.Amount != "800.00" || weak.TakeQty != 0 ||
		needRow(t, d, "bond", needStrong).TakeQty == 0 {
		t.Errorf("за 800 ₴ слабкий папір продавати не варто: %+v", weak)
	}

	// Без суми — чверть досяжного; понад усе — чесна нестача.
	d = ask(-1, "", nil)
	near(t, "типова сума", d.AmountUAH.Major(), math.Round(d.MaxUAH.Major()/4))
	d = ask(100_000_000, "", nil)
	near(t, "нестача", d.ShortUAH.Major(), 1_000_000-d.MaxUAH.Major())
}

// Ціна не буває відʼємною й не спадає, хоч скільки попроси; разом це завжди
// втрата й дохід за рік. Доти сума, що чіпала портфель, могла «коштувати» мінус:
// місця слабші за найкращу покупку вважались вигідними для продажу.
func TestNeedCostNeverNegative(t *testing.T) {
	ctx := context.Background()
	st, e, now, _ := needFixture(t)
	dep := func(cur string, principal, rate int64) {
		t.Helper()
		if _, err := st.AddTermDeposit(ctx, domain.Deposit{Bank: "Банк " + cur, Currency: cur, Principal: principal,
			RateBP: rate, TaxBP: 2300, OpenDate: "2026-12-17", MaturityDate: "2027-12-17",
			Payout: domain.PayoutEnd, Revocable: true}); err != nil {
			t.Fatal(err)
		}
	}
	dep(money.USD, 50_000, 200)
	dep(money.UAH, 700_000, 500) // 5 % до податку: знецінення зʼїдає все
	ask := func(amount int64, by domain.Date, bids map[string]string) *NeedDoc {
		t.Helper()
		d, err := e.Need(ctx, now, NeedQuery{Amount: amount, Currency: money.UAH, By: by, Bids: bids})
		if err != nil {
			t.Fatal(err)
		}
		return d
	}

	// 500 $ під 2 % мінус податок 23 % — 7,70 $ за рік.
	d := ask(0, "", nil)
	all := ask(d.MaxUAH.Minor(), "", nil)
	near(t, "вклад у доларах за рік", needRow(t, all, "deposit", "Банк USD").LaterUAH.Major(), 7.70*44.1234)
	near(t, "вклад, слабший за знецінення", needRow(t, all, "deposit", "Банк UAH").CostUAH.Major(), 0)
	near(t, "разом", all.CostUAH.Major(), all.LossUAH.Major()+all.LaterUAH.Major())

	for _, by := range []domain.Date{"", "2027-07-01"} {
		// Друга ціна вища за оцінку: брокер дає більше, але втрата не стає
		// виграшем.
		for _, bids := range []map[string]string{nil, {NeedBidKey(needWeak, "Мій"): "1200.00"}} {
			prev := 0.0
			for amount := int64(0); amount <= d.MaxUAH.Minor()+500_000; amount += 100_000 {
				got := ask(amount, by, bids)
				cost := got.CostUAH.Major()
				if cost < prev-0.01 || got.LossUAH.Minor() < 0 || got.LaterUAH.Minor() < 0 {
					t.Fatalf("%s, %d: ціна %.2f (зараз %v, за рік %v) після %.2f", by, amount/100, cost,
						got.LossUAH, got.LaterUAH, prev)
				}
				prev = cost
			}
			if prev == 0 {
				t.Errorf("%s: усе забране, а ціна нуль", by)
			}
		}
	}
}

// За кілька днів до погашення ціна брокера вже не каже про дохідність: 1 040 ₴
// за папір, що за два дні віддасть 1 050, — це не 460 % річних.
func TestNeedBondAboutToMature(t *testing.T) {
	ctx := context.Background()
	st, e, _, _ := needFixture(t)
	if err := st.SaveQuotes(ctx, []store.Quote{{ISIN: needWeak, Source: "Inzhur", Date: "2028-12-15",
		PriceMinor: 104_000, Currency: money.UAH}}); err != nil {
		t.Fatal(err)
	}
	d, err := e.Need(ctx, time.Date(2028, 12, 15, 12, 0, 0, 0, time.UTC), NeedQuery{Amount: 10_000_000, Currency: money.UAH})
	if err != nil {
		t.Fatal(err)
	}
	r := needRow(t, d, "bond", needWeak)
	if income := 20 * 10.0; r.LaterUAH.Major() > income*12 {
		t.Errorf("за рік %v ₴, а папери віддадуть усього на %.0f більше за ціну", r.LaterUAH, income)
	}
}

// До дати купони приходять самі, і другий раз у ціні паперу їх немає.
func TestNeedByDate(t *testing.T) {
	ctx := context.Background()
	_, e, now, _ := needFixture(t)
	d, err := e.Need(ctx, now, NeedQuery{Amount: 1_200_000, Currency: money.UAH, By: "2027-06-17"})
	if err != nil {
		t.Fatal(err)
	}
	// Купони 17.06: 20 × (50 + 100).
	in := needRow(t, d, "inflow", "coupon")
	near(t, "купони", in.TakeUAH.Major(), 3_000)
	near(t, "решта з резерву", needRow(t, d, "reserve", "").TakeUAH.Major(), 9_000)
	// У день купона ціна вже без нього, тобто нижча за номінал.
	if b := needRow(t, d, "bond", needWeak); b.HaveUAH.Major()/20 > 1_000 {
		t.Errorf("купон лишився в ціні: %.2f за папір", b.HaveUAH.Major()/20)
	}
	if d.WaitBy != "" {
		t.Errorf("далі за три місяці порівнювати нема з чим: %s", d.WaitBy)
	}

	// Папір, що погаситься до дати, продавати нема чого.
	d, err = e.Need(ctx, now, NeedQuery{Amount: 0, Currency: money.UAH, By: "2028-12-18"})
	if err != nil {
		t.Fatal(err)
	}
	near(t, "погашення", needRow(t, d, "inflow", "redemption").HaveUAH.Major(), 40_000)
	for _, r := range d.Rows {
		if r.Kind == "bond" {
			t.Errorf("погашений папір у черзі: %+v", r)
		}
	}
	for _, by := range []domain.Date{"2026-12-16", "2030-01-01"} {
		if _, err := e.Need(ctx, now, NeedQuery{Currency: money.UAH, By: by}); err == nil {
			t.Errorf("дата %s мала бути відхилена", by)
		}
	}
}

// Спред береться з власних продажів: виручка проти ціни брокера того дня.
func TestNeedOwnSpread(t *testing.T) {
	ctx := context.Background()
	st, e, now, weak := needFixture(t)
	if _, err := st.AddSale(ctx, domain.Sale{LotID: weak, SaleDate: "2026-12-16", Qty: 2,
		CleanPerBond: money.New(94_090, money.UAH), Accrued: money.New(0, money.UAH)}); err != nil {
		t.Fatal(err)
	}
	d, err := e.Need(ctx, now, NeedQuery{Amount: 100_000, Currency: money.UAH})
	if err != nil {
		t.Fatal(err)
	}
	// 940,90 проти 970,00 — рівно 3%, і діє на всі папери цього брокера.
	for _, isin := range []string{needWeak, needStrong} {
		if r := needRow(t, d, "bond", isin); r.SpreadPct != 3 || r.SpreadFrom != needSpreadOwn {
			t.Errorf("%s: спред %.2f (%s), чекали 3 з продажів", isin, r.SpreadPct, r.SpreadFrom)
		}
	}
	if _, err := st.AddBuybackOffer(ctx, store.BuybackOffer{Broker: "Мій", ISIN: needStrong}); err != nil {
		t.Fatal(err)
	}
	if d, err = e.Need(ctx, now, NeedQuery{Amount: 100_000, Currency: money.UAH}); err != nil {
		t.Fatal(err)
	}
	if r := needRow(t, d, "bond", needStrong); r.SpreadPct != 0 || r.SpreadFrom != needSpreadNone {
		t.Errorf("папір без спреду: %+v", r)
	}
}

// Чужа ціна годиться лише для паперу зі спредом, і рядок каже, чия вона. Папір
// «без спреду» викуповує тільки той, хто продав: без його ціни — від купівлі.
func TestNeedForeignQuote(t *testing.T) {
	ctx := context.Background()
	st, e, now, _ := needFixture(t)
	if _, err := st.AddBroker(ctx, "Мовчазний"); err != nil {
		t.Fatal(err)
	}
	if _, err := st.AddLot(ctx, domain.Lot{ISIN: needWeak, Qty: 5, PricePerBond: money.New(100_000, money.UAH),
		BuyDate: "2026-12-10", Channel: "Мовчазний"}); err != nil {
		t.Fatal(err)
	}
	read := func() (mine, silent NeedRow) {
		t.Helper()
		d, err := e.Need(ctx, now, NeedQuery{Amount: 0, Currency: money.UAH})
		if err != nil {
			t.Fatal(err)
		}
		for _, r := range d.Rows {
			if r.Name == needWeak && r.Broker == "Мовчазний" {
				silent = r
			} else if r.Name == needWeak {
				mine = r
			}
		}
		return mine, silent
	}
	mine, silent := read()
	if mine.QuotedBy != "" || mine.Quoted == "" {
		t.Errorf("своя ціна підписана чужою: %+v", mine)
	}
	if silent.QuotedBy != "Inzhur" || silent.Quoted != mine.Quoted || *silent.Bid != *mine.Bid {
		t.Errorf("за чужою ціною: %+v, а та сама в %+v", silent, mine)
	}
	if _, err := st.AddBuybackOffer(ctx, store.BuybackOffer{Broker: "Мовчазний", ISIN: needWeak}); err != nil {
		t.Fatal(err)
	}
	// Куплено за 1 000 тиждень тому — і чужі 970 цього не міняють.
	if _, silent = read(); silent.QuotedBy != "" || silent.Quoted != "" || silent.HaveUAH.Major() < 5_000 ||
		silent.HaveUAH.Major() > 5_020 {
		t.Errorf("без спреду: %+v, чекали трохи більше за сплачені 5 000", silent)
	}
}

// Продаж сертифікатів, порахований руками.
//
// Куплено 100 шт. за 1 010 ₴ разом із комісією брокера, ціна тепер 12 ₴:
//
//	вартість      100 × 12,00            = 1 200,00
//	дохід         1 200 − 1 010          =   190,00 (комісія дохід зменшує)
//	податок 23 %  190 × 0,23             =    43,70
//	на руки       1 200 − 43,70          = 1 156,30, за один — 11,563
//
// Доларовий фонд — те саме за курсом 40: 10 шт. за 105 $, ціна 12 $. Дохід 15 $,
// податок 3,45 $, на руки 116,55 $ = 4 662,00 ₴, за один — 466,20 ₴.
//
// Збитковий: 100 шт. за 1 010 ₴, ціна 9 ₴ — податку немає, на руки 900 ₴.
func TestNeedFundByHand(t *testing.T) {
	now := time.Date(2026, 12, 17, 12, 0, 0, 0, time.UTC)
	for _, f := range []struct {
		name, cur        string
		qty, paid, price int64 // заплачено — копійки, ціна — 1/10000
		asks             []needFundAsk
	}{
		{"прибутковий", money.UAH, 100, 101_000, 120_000, []needFundAsk{
			// 300 / 11,563 = 25,9 → 26 цілих: 300,64, зайвих 0,64; податку 43,70 × 26/100.
			{need: 300, qty: 26, take: 300.64, over: 0.64, loss: 11.36},
			{need: 11.57, qty: 2, take: 23.13, over: 11.56, loss: 0.87},
			// Рівно все — без зайвого й без нестачі.
			{need: 1_156.30, qty: 100, take: 1_156.30, loss: 43.70},
			// Понад усе: більше за сто не продати, решти бракує.
			{need: 2_000, qty: 100, take: 1_156.30, short: 843.70, loss: 43.70},
		}},
		{"доларовий", money.USD, 10, 10_500, 120_000, []needFundAsk{
			// Два по 466,20; податку 3,45 $ × 40 × 2/10.
			{need: 500, qty: 2, take: 932.40, over: 432.40, loss: 27.60},
		}},
		{"збитковий", money.UAH, 100, 101_000, 90_000, []needFundAsk{
			{need: 10, qty: 2, take: 18, over: 8},
			{need: 1_000, qty: 100, take: 900, short: 100},
		}},
	} {
		t.Run(f.name, func(t *testing.T) {
			ctx := context.Background()
			st := testStore(t)
			if err := st.SaveRate(ctx, money.USD, 400_000, "2026-12-17"); err != nil {
				t.Fatal(err)
			}
			if _, err := st.AddFundOp(ctx, domain.FundOp{Date: "2026-11-01", Fund: "Фонд", Kind: domain.FundBuy,
				Qty: f.qty, Amount: f.paid, Currency: f.cur}); err != nil {
				t.Fatal(err)
			}
			funds, err := st.ListFunds(ctx)
			if err != nil {
				t.Fatal(err)
			}
			if err := st.RenameFund(ctx, funds[0].ID, store.Fund{Name: "Фонд", Currency: f.cur, ExitTaxBP: 2300}); err != nil {
				t.Fatal(err)
			}
			if _, err := st.AddFundPricePoints(ctx, funds[0].ID,
				[]domain.FundPrice{{Date: "2026-12-16", Price: f.price}}); err != nil {
				t.Fatal(err)
			}
			e := New(st, slog.New(slog.DiscardHandler))
			for _, a := range f.asks {
				d, err := e.Need(ctx, now, NeedQuery{Amount: int64(math.Round(a.need * 100)), Currency: money.UAH})
				if err != nil {
					t.Fatal(err)
				}
				r := needRow(t, d, "fund", "Фонд")
				got := needFundAsk{need: a.need, qty: r.TakeQty, take: r.TakeUAH.Major(), over: d.OverUAH.Major(),
					short: d.ShortUAH.Major(), loss: d.LossUAH.Major()}
				// Ставки фонду не знаємо, тож ціна — самий податок.
				if got != a || d.CostUAH != d.LossUAH || r.HaveQty != f.qty {
					t.Errorf("узято %+v (ціна %.2f, є %d),\nчекали %+v", got, d.CostUAH.Major(), r.HaveQty, a)
				}
			}
		})
	}
}

type needFundAsk struct {
	need                    float64
	qty                     int64
	take, over, short, loss float64
}

// Дохід фонду за рік понад 5 % знецінення, порахований руками. Позиція та сама:
// 1 200 ₴ проти заплачених 1 010.
func TestNeedFundLaterByHand(t *testing.T) {
	pos := &domain.FundPosition{Fund: "Ф", Currency: money.UAH, Qty: 100, CostBasis: 101_000, LastPrice: 120_000}
	for _, c := range []struct {
		name  string
		ref   store.Fund
		later float64
	}{
		// Обіцяє 8 %, податок із виплат 25 % — на руки 6 %: 1 200 × (1,06/1,05 − 1).
		{"розподільний", store.Fund{ExpectedYieldBP: 800, IncomeTaxBP: 2500}, 11.43},
		// Ті самі 6 %, обіцяні в доларах, знецінення не зʼїдає: 1 200 × 6 %.
		{"доларова обіцянка", store.Fund{ExpectedYieldBP: 800, IncomeTaxBP: 2500, ExpectedYieldCur: money.USD}, 72},
		// 3 % — менше за знецінення. Дохід нуль, а не виграш від продажу.
		{"слабший за знецінення", store.Fund{ExpectedYieldBP: 300}, 0},
		// Рік росту 10 %, із нього 10 % податку — 9 %: 1 200 × (1,09/1,05 − 1).
		{"накопичувальний", store.Fund{Kind: store.FundAccumulating, CloseDate: "2028-12-17",
			ExpectedYieldBP: 1000, IncomeTaxBP: 1000}, 45.71},
		{"ставки не знаємо", store.Fund{}, 0},
	} {
		c.ref.ExitTaxBP = 2300
		r := needFund(&sources{deval: 5, fundRefs: map[string]store.Fund{"Ф": c.ref}}, pos, 0, "2026-12-17", "2026-12-17")
		near(t, c.name+": на руки", r.net, 1_156.30)
		near(t, c.name+": втрачено зараз", r.loss, 43.70)
		near(t, c.name+": втрачено далі", r.later, c.later)
	}
}

// Фонд на дату через рік, порахований руками; 1 200 ₴ проти заплачених 1 010.
// Накопичувальний до неї росте в ціні, а той, що платить, — ні: його дохід уже
// серед надходжень.
func TestNeedFundOnDate(t *testing.T) {
	pos := &domain.FundPosition{Fund: "Ф", Currency: money.UAH, Qty: 100, CostBasis: 101_000, LastPrice: 120_000}
	for _, c := range []struct {
		name      string
		ref       store.Fund
		by        domain.Date
		net, loss float64
	}{
		// 1 200 × 1,10 = 1 320, дохід 310, податок виходу 23 % — 71,30.
		{"росте в ціні", store.Fund{Kind: store.FundAccumulating, CloseDate: "2029-12-17"}, "2027-12-17", 1_248.70, 71.30},
		{"платить дивіденди", store.Fund{}, "2027-12-17", 1_156.30, 43.70},
		// Закрився рік тому: виріс лише до закриття, а податок там 10 % — 31,00.
		// Платити його довелось би й так, тож це не ціна.
		{"закрився раніше", store.Fund{Kind: store.FundAccumulating, CloseDate: "2027-12-17"}, "2028-12-17", 1_289, 0},
	} {
		c.ref.ExpectedYieldBP, c.ref.ExitTaxBP, c.ref.IncomeTaxBP = 1000, 2300, 1000
		r := needFund(&sources{deval: 5, fundRefs: map[string]store.Fund{"Ф": c.ref}}, pos, 0, "2026-12-17", c.by)
		near(t, c.name+": на руки", r.net, c.net)
		near(t, c.name+": втрачено зараз", r.loss, c.loss)
	}

	// Виміряна дохідність — із виплат до сьогодні: на далеку дату вона та сама, а
	// не нуль, ніби фонд платити перестав.
	paid := &sources{deval: 5, fundOps: []domain.FundOp{{Date: "2026-12-10", Fund: "Ф",
		Kind: domain.FundDividend, Amount: 1_200, Currency: money.UAH}}}
	soon, far := needFund(paid, pos, 0, "2026-12-17", "2026-12-17"), needFund(paid, pos, 0, "2026-12-17", "2028-12-17")
	if soon.later <= 0 || far.later != soon.later {
		t.Errorf("дохід за рік: сьогодні %.2f, на дату через два роки %.2f", soon.later, far.later)
	}
}

// Фонд, що закриється до дати, віддає гроші сам: стоїть перед резервом, штуками не
// ділиться й після закриття дивідендів не платить. 100 шт. по 12 ₴ під 24 % — це
// 24 ₴ у січні й лютому, а 15 лютого — усі 1 200.
func TestNeedFundClosesBeforeDate(t *testing.T) {
	ctx := context.Background()
	st := testStore(t)
	if err := st.SaveRate(ctx, money.USD, 400_000, "2026-12-17"); err != nil {
		t.Fatal(err)
	}
	if _, err := st.AddFundOp(ctx, domain.FundOp{Date: "2026-11-01", Fund: "Фонд", Kind: domain.FundBuy,
		Qty: 100, Amount: 120_000, Currency: money.UAH}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.AddReserveOp(ctx, store.ReserveOp{Date: "2026-11-01", Amount: 50_000, Currency: money.UAH}); err != nil {
		t.Fatal(err)
	}
	funds, err := st.ListFunds(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err := st.RenameFund(ctx, funds[0].ID, store.Fund{Name: "Фонд", Currency: money.UAH, PayoutDay: 10,
		ExpectedYieldBP: 2400, ExitTaxBP: 2300, CloseDate: "2027-02-15"}); err != nil {
		t.Fatal(err)
	}
	d, err := New(st, slog.New(slog.DiscardHandler)).Need(ctx, time.Date(2026, 12, 17, 12, 0, 0, 0, time.UTC),
		NeedQuery{Amount: 100_550, Currency: money.UAH, By: "2027-06-17"})
	if err != nil {
		t.Fatal(err)
	}
	near(t, "усього до червня", d.MaxUAH.Major(), 48+1_200+500)
	near(t, "дивіденди", needRow(t, d, "inflow", "dividend").TakeUAH.Major(), 48)
	near(t, "із закриття", needRow(t, d, "fund", "Фонд").TakeUAH.Major(), 1_005.50-48)
	near(t, "з резерву", needRow(t, d, "reserve", "").TakeUAH.Major(), 0)
	near(t, "зайве", d.OverUAH.Major(), 0)
}

// Фонд, що сам докуповує сертифікати, порахований руками: 100 шт. по 12 ₴,
// обіцяє 24 % — рента за три місяці 24,00, 24,48 і 24,96 ₴ (сертифікатів щоразу
// більше). Це щомісяця два сертифікати, а на рахунок — 0,00, 0,48 і 0,96. За 15 %
// рента менша: один сертифікат і 3,00, 3,15, 3,30 решти. Без докупівлі на
// рахунок іде все.
func TestNeedReinvestingFund(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 12, 17, 12, 0, 0, 0, time.UTC)
	for _, c := range []struct {
		name     string
		kind     string
		yieldBP  int64
		qty      int64
		dividend float64
	}{
		{"рента на два сертифікати", store.FundReinvesting, 2400, 106, 0.48 + 0.96},
		{"з рештою на рахунок", store.FundReinvesting, 1500, 103, 3 + 3.15 + 3.30},
		{"без докупівлі", store.FundDistributing, 2400, 100, 72},
	} {
		st := testStore(t)
		if err := st.SaveRate(ctx, money.USD, 400_000, "2026-12-17"); err != nil {
			t.Fatal(err)
		}
		if _, err := st.AddFundOp(ctx, domain.FundOp{Date: "2026-11-01", Fund: "Фонд", Kind: domain.FundBuy,
			Qty: 100, Amount: 120_000, Currency: money.UAH}); err != nil {
			t.Fatal(err)
		}
		funds, err := st.ListFunds(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if err := st.RenameFund(ctx, funds[0].ID, store.Fund{Name: "Фонд", Currency: money.UAH, Kind: c.kind,
			PayoutDay: 10, ExpectedYieldBP: c.yieldBP, ExitTaxBP: 2300}); err != nil {
			t.Fatal(err)
		}
		d, err := New(st, slog.New(slog.DiscardHandler)).Need(ctx, now, NeedQuery{Amount: 0, Currency: money.UAH, By: "2027-03-17"})
		if err != nil {
			t.Fatal(err)
		}
		dividend := 0.0
		for _, r := range d.Rows {
			if r.Name == "dividend" {
				dividend = r.HaveUAH.Major()
			}
		}
		r := needRow(t, d, "fund", "Фонд")
		near(t, c.name+": на рахунок", dividend, c.dividend)
		near(t, c.name+": за сертифікати", r.HaveUAH.Major(), float64(c.qty)*12)
		if r.HaveQty != c.qty {
			t.Errorf("%s: %d шт., чекали %d", c.name, r.HaveQty, c.qty)
		}
	}
}

// Погашення, відмічене раніше за графік, — ті самі гроші, що й розірваний того дня
// вклад: вони вже в руках, і вдруге в резерві, «під рукою за 30 днів», у
// замкненому чи в прогнозі їх бути не може.
func TestDepositPaidEarlyCountsOnce(t *testing.T) {
	ctx := context.Background()
	type numbers struct{ need, needLocked, cash, locked, in30, in90, held, year float64 }
	measure := func(reserve bool, due domain.Date, early bool) numbers {
		t.Helper()
		st, e, now, _ := needFixture(t)
		dep := domain.Deposit{Bank: "ПРУТ", Currency: money.UAH, Principal: 4_000_000, IsReserve: reserve,
			OpenDate: "2026-11-01", MaturityDate: due, Payout: domain.PayoutEnd}
		id, err := st.AddTermDeposit(ctx, dep)
		if err != nil {
			t.Fatal(err)
		}
		if early {
			dep.ID = id
			err = st.MarkReceived(ctx, dep.SyntheticISIN(), dep.MaturityDate, now)
		} else {
			dep.ID, dep.ClosedDate, dep.ClosedAmount = id, domain.NewDate(now), dep.Principal
			err = st.UpdateTermDeposit(ctx, dep)
		}
		if err != nil {
			t.Fatal(err)
		}
		need, err := e.Need(ctx, now, NeedQuery{Amount: 0, Currency: money.UAH})
		if err != nil {
			t.Fatal(err)
		}
		run, err := e.Runway(ctx, now, 0)
		if err != nil {
			t.Fatal(err)
		}
		doc, err := e.BuildState(ctx, now)
		if err != nil {
			t.Fatal(err)
		}
		l := doc.Liquidity
		return numbers{need.ReserveWasUAH.Major(), need.LockedUAH.Major(), run.CashUAH.Major(), run.LockedUAH.Major(),
			l.In30UAH.Major(), l.In90UAH.Major(), l.LockedUAH.Major(), doc.Projection[0].WithReinvest.Major()}
	}
	// Другий строк — далі за всі вікна: там вклад рахувався ще й замкненим.
	for _, due := range []domain.Date{"2027-01-06", "2027-04-06"} {
		for _, reserve := range []bool{true, false} {
			if got, want := measure(reserve, due, true), measure(reserve, due, false); got != want {
				t.Errorf("вклад до %s (резерв: %v), відмічений раніше: %+v\nрозірваний того ж дня: %+v", due, reserve, got, want)
			}
		}
	}
	// 10 000 з фікстури й 40 000 вкладу.
	if got := measure(true, "2027-01-06", true).need; got != 50_000 {
		t.Errorf("резерв %.2f, чекали 50 000", got)
	}
}
