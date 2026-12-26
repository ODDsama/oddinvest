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

// Відʼємна ціна не привід рвати вклад, якого сума не потребує.
func TestTakeCheapestNoSpareDeposit(t *testing.T) {
	a := &NeedRow{Kind: "deposit", net: 20_000, whole: true, later: -500}
	b := &NeedRow{Kind: "deposit", net: 30_000, whole: true, later: -900}
	if short := takeCheapest(15_000, []*NeedRow{a, b}); short != 0 || a.take != 0 || b.take != 30_000 {
		t.Errorf("узято %.0f і %.0f, бракує %.0f", a.take, b.take, short)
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
	needWeak       = "UA4000000001" // купон 10%
	needStrong     = "UA4000000002" // купон 20%
	needMarketBond = "UA4000000003" // 15% — найкраще, що можна купити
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
	if err := st.ReplaceDirectory(ctx, []nbu.Security{bond(needWeak, 5_000), bond(needStrong, 10_000),
		bond(needMarketBond, 7_500)}, now); err != nil {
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
		{ISIN: needMarketBond, Source: "Inzhur", Date: "2026-12-16", PriceMinor: 100_000, Currency: money.UAH},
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
	if d.AltLabel == "" || weak.CostUAH.Minor() != weak.LossUAH.Add(weak.LaterUAH).Minor() {
		t.Errorf("ціна мусить бути сумою двох втрат: %+v (%s)", weak, d.AltLabel)
	}
	near(t, "зайве", d.OverUAH.Major(), 15_000+weak.TakeUAH.Major()-20_000)

	// Майбутнє: за сильний папір дають менше, ніж він вартий за ринковою
	// ставкою, і це більше за втрату слабкого.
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
