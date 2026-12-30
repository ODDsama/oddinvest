package engine

import (
	"context"
	"testing"
	"time"

	money "github.com/Rhymond/go-money"

	"github.com/ODDsama/oddinvest/internal/domain"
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
