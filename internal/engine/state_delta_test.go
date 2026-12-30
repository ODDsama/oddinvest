package engine

import (
	"math"
	"testing"
	"time"

	money "github.com/Rhymond/go-money"

	"github.com/ODDsama/oddinvest/internal/domain"
	"github.com/ODDsama/oddinvest/internal/state"
	"github.com/ODDsama/oddinvest/internal/store"
)

// deltaDoc — документ на now, перекладений у валюту звітності.
func deltaDoc(t *testing.T, st *store.Store, now time.Time) *state.Doc {
	t.Helper()
	e := New(st, testLogger())
	doc, err := e.BuildState(t.Context(), now)
	if err != nil {
		t.Fatal(err)
	}
	p, err := e.Presenter(t.Context(), domain.NewDate(now))
	if err != nil {
		t.Fatal(err)
	}
	if err := p.Doc(doc); err != nil {
		t.Fatal(err)
	}
	return doc
}

// Зовнішні гроші вікна — усі журнали, кожен рівно раз, а переказ між кошиками дає нуль
// сам.
//
// Доти внесок у пенсійний жив двома рядками: самим npf_ops і парним «автопоповненням»
// рахунку, — і дельта, що ходила по обох журналах, рахувала ті самі гроші двічі.
// Рахунків тепер немає; сторож тримає, щоб другий шлях до тих самих грошей не
// повернувся.
func TestCapitalDeltaCountsEachJournalOnce(t *testing.T) {
	st, ctx := testStore(t), t.Context()
	now := time.Date(2026, 9, 9, 10, 0, 0, 0, time.UTC)
	on := domain.NewDate(now).AddDays(-5)
	if d := deltaDoc(t, st, now).CapitalDelta30; d != nil {
		t.Errorf("порожній портфель: %+v, а порівнювати нема чого", d)
	}
	must := func(_ int64, err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	npf, err := st.AddNPFAccount(ctx, domain.NPFAccount{Name: "Дивокрай", Currency: money.UAH, Nav: 2_000_000, NavDate: on})
	must(npf, err)
	must(st.AddNPFOp(ctx, domain.NPFOp{NPFID: npf, Date: on, Units: 250_000_000, Amount: 500_00}))
	must(st.AddFundOp(ctx, domain.FundOp{Date: on, Fund: "REIT", Kind: domain.FundBuy, Qty: 70, Amount: 700_00, Currency: money.UAH}))
	// Перша нога переказу з інструмента в ціль: дивіденд вийшов до власника.
	must(st.AddFundOp(ctx, domain.FundOp{Date: on, Fund: "REIT", Kind: domain.FundDividend, Amount: 200_00, Currency: money.UAH}))
	must(st.AddReserveOp(ctx, store.ReserveOp{Date: on, Amount: 300_00, Currency: money.UAH, Place: "сейф"}))
	goal, err := st.AddGoal(ctx, store.Goal{Name: "Авто", TargetAmount: 10_000_00, Currency: money.UAH})
	must(goal, err)
	must(st.AddGoalOp(ctx, store.GoalOp{GoalID: goal, Date: on, Amount: 200_00, Currency: money.UAH, Place: "готівка"}))

	// 30 днів тому не було нічого, і це справжній нуль, а не «невідомо».
	d := deltaDoc(t, st, now).CapitalDelta30
	if d == nil || !d.FromUAH.IsZero() || d.DeltaUAH.Major() != 1_700 || d.ContribUAH.Major() != 1_500 {
		t.Errorf("%+v, чекали від нуля +1 700, з них внесено 1 500 (500 + 700 + 300; дивіденд пішов у ціль)", d)
	}
}

// «За 30 днів» — та сама різниця, що між двома точками «Машини часу», у кожній валюті
// звітності, і відсоток від неї ж. Тридцять днів до 30 грудня — це рівно кінець
// листопада, тож точка на стрічці є.
func TestCapitalDeltaIsTimelineDifference(t *testing.T) {
	st, ctx := testStore(t), t.Context()
	seed(t, st)
	now := time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC)
	must := func(_ any, err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	for on, e4 := range map[domain.Date]int64{"2026-01-01": 400_000, "2026-11-20": 420_000, "2026-12-15": 450_000} {
		must(nil, st.SaveRate(ctx, money.USD, e4, on))
	}
	must(st.AddLot(ctx, domain.Lot{ISIN: "UA4000227748", Qty: 10, PricePerBond: money.New(990_00, money.UAH), BuyDate: "2026-08-03", Channel: "nord"}))
	must(st.AddFundOp(ctx, domain.FundOp{Date: "2026-10-05", Fund: "REIT", Kind: domain.FundBuy, Qty: 100, Amount: 5_000_00, Currency: money.UAH}))
	must(st.AddFundOp(ctx, domain.FundOp{Date: "2026-12-10", Fund: "REIT", Kind: domain.FundBuy, Qty: 10, Amount: 520_00, Currency: money.UAH}))
	must(st.AddTermDeposit(ctx, domain.Deposit{Bank: "ПРУТ", Currency: money.UAH, Principal: 20_000_00, RateBP: 1400,
		OpenDate: "2026-09-10", MaturityDate: "2027-09-10", Payout: domain.PayoutEnd}))
	must(st.AddReserveOp(ctx, store.ReserveOp{Date: "2026-09-01", Amount: 500_00, Currency: money.USD, Place: "сейф"}))
	must(st.AddReserveOp(ctx, store.ReserveOp{Date: "2026-12-20", Amount: 100_00, Currency: money.USD, Place: "сейф"}))

	for _, cur := range []string{money.UAH, money.USD} {
		must(nil, st.SetSetting(ctx, ReportCurrencyKey, cur))
		line, err := New(st, testLogger()).Timeline(ctx, now, false)
		must(line, err)
		was, is := line.Points[line.Today-1], line.Points[line.Today]
		doc := deltaDoc(t, st, now)
		d := doc.CapitalDelta30
		if d == nil || d.FromDate != string(was.Date) || was.Date != "2026-11-30" {
			t.Fatalf("%s: %+v, а точка на стрічці — %s", cur, d, was.Date)
		}
		for _, c := range []struct {
			what      string
			got, want state.Money
		}{
			{"було", d.FromUAH, was.Value}, {"зміна", d.DeltaUAH, is.Value.Sub(was.Value)},
			{"внесено", d.ContribUAH, is.Put.Sub(was.Put)}, {"стало", doc.CapitalUAH, is.Value},
		} {
			if math.Abs(float64(c.got.Minor()-c.want.Minor())) > 2 || c.want.IsZero() {
				t.Errorf("%s, %s: %v, а на «Машині часу» %v", cur, c.what, c.got, c.want)
			}
		}
		if want := d.DeltaUAH.Major() / d.FromUAH.Major() * 100; math.Abs(d.DeltaPct-want) > 0.006 {
			t.Errorf("%s: %.2f%%, а суми дають %.2f%%", cur, d.DeltaPct, want)
		}
	}
}
