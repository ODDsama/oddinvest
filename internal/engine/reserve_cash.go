package engine

import (
	"cmp"
	"context"
	"slices"
	"time"

	"github.com/ODDsama/oddinvest/internal/domain"
	"github.com/ODDsama/oddinvest/internal/fx"
	"github.com/ODDsama/oddinvest/internal/state"
	"github.com/ODDsama/oddinvest/internal/store"
	money "github.com/Rhymond/go-money"
)

// reserveCash — готівка резерву за місцем і валютою (state.ReserveHolding).
type reserveCash map[ReserveSpot]reserveSum

// ReserveSpot — місце готівки резерву в одній валюті.
type ReserveSpot struct{ Bank, Place, Currency string }

type reserveSum struct{ native, uah int64 }

func (c reserveCash) add(bank, place string, native int64, cur string, uah int64) {
	k := ReserveSpot{bank, place, cur}
	c[k] = reserveSum{c[k].native + native, c[k].uah + uah}
}

// rows — від найбільшого. Спорожніле місце не показується: воно описує
// історію, а не стан.
func (c reserveCash) rows() []state.ReserveHolding {
	out := make([]state.ReserveHolding, 0, len(c))
	for k, v := range c {
		if v.native != 0 {
			out = append(out, state.ReserveHolding{Bank: k.Bank, Place: k.Place, Currency: k.Currency,
				Amount: state.Minor(v.native, k.Currency), UAH: state.Minor(v.uah, money.UAH)})
		}
	}
	slices.SortFunc(out, func(a, b state.ReserveHolding) int {
		return cmp.Or(cmp.Compare(b.UAH.Minor(), a.UAH.Minor()), cmp.Compare(a.Bank, b.Bank),
			cmp.Compare(a.Place, b.Place), cmp.Compare(a.Currency, b.Currency))
	})
	return out
}

// SpotCash — готівка місця: за журналом і від погашених вкладів та паперів
// (earmark_pool.go). Rolled — яку частину Pool лишили там самі зміни журналу: ці
// гроші вже забирала пізніша пролонгація, а тепер вона куплена за нові.
type SpotCash struct {
	Journal, Pool, Rolled int64
	given                 int64 // скільки Pool віддав купівлям (earmarkPools)
}

func (c SpotCash) Total() int64 { return c.Journal + c.Pool }

// spotCash — готівка призначення (0 — резерв, інакше ціль) за місцями: журнал і
// пул. Одне правило на обидва питання «а чи є там ці гроші».
func (src *sources) spotCash(pools earmarkPools, goal int64) map[ReserveSpot]SpotCash {
	out := map[ReserveSpot]SpotCash{}
	add := func(bank, place, cur string, amount int64) {
		k := ReserveSpot{bank, place, cur}
		c := out[k]
		c.Journal += amount
		out[k] = c
	}
	for _, op := range src.goalOps {
		if op.GoalID == goal {
			add(op.Bank, op.Place, op.Currency, op.Amount)
		}
	}
	if goal == 0 {
		for _, op := range src.reserveOps {
			add(op.Bank, op.Place, op.Currency, op.Amount)
		}
	}
	for p, v := range pools.left {
		if p.goal == goal {
			k := ReserveSpot{Bank: p.bank, Currency: p.cur}
			out[k] = SpotCash{Journal: out[k].Journal, Pool: v, given: pools.given[p]}
		}
	}
	return out
}

// ReserveCash — готівка резерву зараз і така, якою стане, коли рухами будуть ops,
// вкладами deps (nil — ті, що є), а лот lot додасться чи зміниться (nil — жоден;
// без штук — його видалять разом із продажами). sales — усі продажі (nil — ті, що є).
//
// Перераховується цілком, а не додаванням суми: рух заднім числом міняє й те,
// що згодом узяла з пулу пролонгація, а забутий вклад, уже погашений, повертає
// взяте.
func (e *Engine) ReserveCash(ctx context.Context, ops []store.ReserveOp, deps []domain.Deposit, lot *domain.Lot, sales []domain.Sale) (was, will map[ReserveSpot]SpotCash, err error) {
	today := domain.NewDate(time.Now())
	src, err := e.loadSources(ctx, today)
	if err != nil {
		return nil, nil, err
	}
	count := func() (map[ReserveSpot]SpotCash, error) {
		pools, err := buildEarmarkPools(src, domain.Arrived(src.statuses, today), today)
		return src.spotCash(pools, 0), err
	}
	if was, err = count(); err != nil {
		return nil, nil, err
	}
	if deps != nil {
		src.termDeposits = deps
	}
	if sales != nil {
		src.lots, src.sales = src.lotRecords, sales
		src.takeReserveLots(today)
	}
	if lot != nil {
		if !slices.ContainsFunc(src.lotRecords, func(l domain.Lot) bool { return l.ISIN == lot.ISIN }) {
			pays, err := e.st.PaymentsFor(ctx, []string{lot.ISIN})
			if err != nil {
				return nil, nil, err
			}
			src.pays = append(src.pays, pays...)
		}
		src.lots = slices.DeleteFunc(src.lotRecords, func(l domain.Lot) bool { return l.ID == lot.ID })
		src.sales = src.saleRecords
		if lot.Qty > 0 {
			src.lots = append(src.lots, *lot)
		} else {
			src.sales = slices.DeleteFunc(src.sales, func(s domain.Sale) bool { return s.LotID == lot.ID })
		}
		src.takeReserveLots(today)
	}
	journal := src.reserveOps
	src.reserveOps = ops
	if will, err = count(); err != nil {
		return nil, nil, err
	}
	// Скільки лишили самі рухи — проти тих самих нових записів зі старим
	// журналом. Нове зняття стоїть у ньому нулем: купівля все одно оплачена не
	// з пулу. Але не більше, ніж пролонгації беруть зараз: решта їхньої суми й
	// без того була новими грошима.
	for _, op := range ops {
		if op.ID == 0 {
			op.Amount = 0
			journal = append(journal, op)
		}
	}
	src.reserveOps = journal
	before, err := count()
	for at, c := range will {
		c.Rolled = max(0, min(was[at].given, before[at].given)-c.given)
		will[at] = c
	}
	return was, will, err
}

// GoalHeld — готівка цілі за місцями; без номера й назви — резерву.
type GoalHeld struct {
	ID   int64
	Name string
	Cash map[ReserveSpot]SpotCash
	// Repaid — погашене, що ще лежить в установах (earmarkPools.repaid).
	Repaid []state.RepaidCash
}

// held — готівка резерву (перша) й кожної цілі.
func (src *sources) held(today domain.Date) ([]GoalHeld, error) {
	pools, err := buildEarmarkPools(src, domain.Arrived(src.statuses, today), today)
	out := []GoalHeld{{Cash: src.spotCash(pools, 0)}}
	for _, g := range src.goals {
		out = append(out, GoalHeld{ID: g.ID, Name: g.Name, Cash: src.spotCash(pools, g.ID), Repaid: pools.repaid(g.ID)})
	}
	return out, err
}

// GoalCash — готівка цілей зараз і така, якою стане, коли рухами будуть ops, а
// вкладами deps (nil — ті, що є). Те, що лежить у діючих вкладах, сюди не входить:
// рухом його не зняти.
//
// Перераховується цілком, як ReserveCash: гроші погашеного вкладу могла вже взяти
// пролонгація, і відняти його суму було б неправдою.
func (e *Engine) GoalCash(ctx context.Context, ops []store.GoalOp, deps []domain.Deposit) (was, will []GoalHeld, err error) {
	today := domain.NewDate(time.Now())
	src, err := e.loadSources(ctx, today)
	if err != nil {
		return nil, nil, err
	}
	if was, err = src.held(today); err != nil {
		return nil, nil, err
	}
	if ops != nil {
		src.goalOps = ops
	}
	if deps != nil {
		src.termDeposits = deps
	}
	if will, err = src.held(today); err != nil || deps != nil {
		return was[1:], will[1:], err
	}
	// Вклади ті самі, тож пролонгаціям менше віддає сам журнал. Знятого на купівлю, як
	// у резерву, в цілі немає, і другого перерахунку не треба.
	for i, g := range will {
		for at, c := range g.Cash {
			c.Rolled = max(0, was[i].Cash[at].given-c.given)
			g.Cash[at] = c
		}
	}
	return was[1:], will[1:], nil
}

// CashUnmarked — готівка резерву (перша) й кожної цілі зараз і така, якою стане, коли з
// виплати знімуть позначку «Отримано»: погашене, відмічене раніше за графік, знов
// піде у вклад чи папір, а зняти його могли вже давно.
func (e *Engine) CashUnmarked(ctx context.Context, isin string, on domain.Date) (was, will []GoalHeld, err error) {
	today := domain.NewDate(time.Now())
	src, err := e.loadSources(ctx, today)
	if err != nil {
		return nil, nil, err
	}
	if was, err = src.held(today); err != nil {
		return nil, nil, err
	}
	key := isin + "|" + string(on)
	delete(src.statuses, key)
	delete(src.markDays, key)
	for i := range src.pays {
		if p := &src.pays[i]; p.ISIN == isin && p.PayDate == on {
			p.Early = ""
		}
	}
	for _, d := range src.termDeposits {
		delete(d.Marks, key)
	}
	will, err = src.held(today)
	return was, will, err
}

// repaid — скільки з пулу призначення (0 — резерв, інакше ціль) ще лежить у кожній
// установі: стільки новий вклад чи папір резерву там візьме раніше за нові гроші.
func (p earmarkPools) repaid(goal int64) []state.RepaidCash {
	var out []state.RepaidCash
	for k, v := range p.free {
		if k.goal == goal && v > 0 {
			out = append(out, state.RepaidCash{Bank: k.bank, Currency: k.cur, Amount: state.Minor(v, k.cur), Since: string(p.since[k])})
		}
	}
	slices.SortFunc(out, func(a, b state.RepaidCash) int {
		return cmp.Or(cmp.Compare(a.Bank, b.Bank), cmp.Compare(a.Currency, b.Currency))
	})
	return out
}

// reserveYield — річна наперед по всьому резерву, зважена сумами. m — папери,
// вже зважені (reserveBondsYield). Вклад без ставки не входить: невідома — не
// нульова (те саме правило, що у вкладів портфеля). nil — резерву немає.
func reserveYield(m yieldMix, cash []state.ReserveHolding, deps []domain.Deposit, rates fx.Rates,
	deval float64, today domain.Date) (nominal, real *float64) {
	for _, h := range cash {
		m.add(0, RealYield(0, h.Currency, deval)*100, h.UAH.Major(), false, "")
	}
	for _, d := range deps {
		if u, err := fx.ToUAH(money.New(d.BalanceAt(today), d.Currency), rates); err == nil && d.RateBP > 0 {
			y := d.EffectiveNetRate()
			m.add(y*100, RealYield(y, d.Currency, deval)*100, float64(u.Amount())/100, false, "")
		}
	}
	n, r, base, _ := m.result()
	if base == 0 {
		return nil, nil
	}
	return &n, &r
}
