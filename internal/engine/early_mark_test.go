package engine

import (
	"context"
	"slices"
	"strconv"
	"testing"
	"time"

	money "github.com/Rhymond/go-money"

	"github.com/ODDsama/oddinvest/internal/domain"
	"github.com/ODDsama/oddinvest/internal/state"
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
