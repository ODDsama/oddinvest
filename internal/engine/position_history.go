// Історія ОДНІЄЇ позиції: день за днем — скільки в неї внесено, скільки
// забрано, скільки вона виплатила й скільки наросло само.
//
// ЧОМУ НЕ ЗІ ЗНІМКІВ. Добовий знімок несе суми по ВИДАХ, а не по позиціях,
// тож крива паперу чи фонду з нього не виходить; завести посутнісні знімки
// означало б чекати рік, доки крива стане довгою. Усе потрібне вже лежить у
// журналах: рухи з датами, ціни сертифікатів, ЧВОПА, графік купонів, курси
// НБУ. Тому крива відновлюється від першого ж руху, а виправлена операція
// виправляє й минуле.
//
// ОДНЕ РІВНЯННЯ НА ВСІ ВИДИ:
//
//	наросло = вартість + виплачене + забране − внесене
//
// Вартість — ТА САМА, що в капіталі (ОВДП — номінал із накопиченим
// купоном, фонд — остання відома ціна, вклад — тіло з нарахованим,
// резерв — гроші), тож остання точка збігається з рядком позиції; це
// тримає TestPositionHistoryEndsAtState.
//
// ВАЛЮТА — одразу валюта звітності, кожен рух курсом СВОГО дня, вартість —
// курсом дня точки. Презентер сюди не годиться: він переклав би накопичене
// «внесено» курсом дня ТОЧКИ, тобто внесок річної давнини переоцінювався б
// щодня. Різниця курсів від цього не зникає — вона окремим числом (FX): у
// доларовому резерві «наросло» в гривні — це курс, а не дохід.
package engine

import (
	"cmp"
	"context"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/ODDsama/oddinvest/internal/domain"
	"github.com/ODDsama/oddinvest/internal/state"
	"github.com/ODDsama/oddinvest/internal/store"
)

// Види руху в історії позиції.
const (
	moveAdded   = "added"   // внесено
	moveRemoved = "removed" // забрано: продаж, погашення тіла, розірвання
	movePayout  = "payout"  // виплачено назовні: купон, дивіденд, відсотки
	// moveEarned — відсотки резервного чи цільового вкладу: вони лишаються
	// всередині (earmark_pool.go), тож вартість росте, а назовні не вийшло
	// нічого.
	moveEarned = "earned"
)

// HistoryMove — один рух позиції. Amount — у валюті руху, Value — у валюті
// звітності курсом дня. Напрямок каже Kind, а суми додатні; виняток один —
// moveEarned, де мінус означає штраф за розірвання.
type HistoryMove struct {
	Date     string      `json:"date"`
	Kind     string      `json:"kind"`
	Label    string      `json:"label"`
	Amount   state.Money `json:"amount"`
	Currency string      `json:"currency"`
	Value    state.Money `json:"value"`

	day   domain.Date
	minor int64
	value int64
	// moved — нога переведення лота в резерв (instrFlow.Moved): для самої
	// позиції це внесок чи вихід, а для портфеля цілком — ні те, ні інше.
	moved bool
	// fromReserve — нога купівлі за готівку резерву (reserve_spend.go): сама
	// купівля або зняття на неї.
	fromReserve bool
}

// HistoryPoint — стан на кінець дня.
type HistoryPoint struct {
	Date  string      `json:"date"`
	Value state.Money `json:"value"`
	// Invested — внесене мінус забране. Total — вартість разом з усім, що
	// позиція вже виплатила. Відстань між ними — «наросло».
	Invested state.Money `json:"invested"`
	Total    state.Money `json:"total"`
}

// HistorySum — підсумок відрізка: місяця або всієї історії.
type HistorySum struct {
	Month   string      `json:"month,omitempty"`
	Added   state.Money `json:"added"`
	Removed state.Money `json:"removed"`
	Payouts state.Money `json:"payouts"`
	Grown   state.Money `json:"grown"`
	Value   state.Money `json:"value"` // на кінець відрізка
}

// PositionHistory — відповідь /api/position-history.
type PositionHistory struct {
	Item   string         `json:"item"`
	Points []HistoryPoint `json:"points"`
	Moves  []HistoryMove  `json:"moves"`
	Months []HistorySum   `json:"months"` // новіші першими
	Totals HistorySum     `json:"totals"`
	// FX — яка частина «наросло» є зміною курсу, а не заробітком.
	FX state.Money `json:"fx"`
	// Note — чому кривої немає, коли її немає не через брак рухів.
	Note string `json:"note,omitempty"`
}

// historySource — те, чим види відрізняються: рухи й вартість на кінець дня
// (мінорні, за валютою).
type historySource struct {
	moves []HistoryMove
	value func(on domain.Date) map[string]int64
	// accrued — яка частина value ще не виплачена: купон паперу, відсотки вкладу.
	// nil — такої немає.
	accrued func(on domain.Date) map[string]int64
	note    string
}

// PositionHistory — історія рядка майстер-списку: bond:ISIN, fund:назва,
// npf:назва, deposit:id, goal:id, reserve. Невідомий рядок —
// store.ErrNotFound.
func (e *Engine) PositionHistory(ctx context.Context, item string, now time.Time) (*PositionHistory, error) {
	today := domain.NewDate(now)
	src, err := e.loadSources(ctx, today)
	if err != nil {
		return nil, err
	}
	hs, err := historyOf(src, item, today)
	if err != nil {
		return nil, err
	}
	out := &PositionHistory{Item: item, Note: hs.note,
		Points: []HistoryPoint{}, Moves: []HistoryMove{}, Months: []HistorySum{}}
	if len(hs.moves) == 0 || hs.note != "" {
		return out, nil
	}
	out.build(hs, src.day.conv, src.report, today)
	return out, nil
}

// build — прохід по днях від першого руху до сьогодні.
func (h *PositionHistory) build(hs historySource, conv historyConv, report string, today domain.Date) {
	m := func(v int64) state.Money { return state.Minor(v, report) }
	moves := hs.moves
	sort.SliceStable(moves, func(i, j int) bool { return moves[i].day < moves[j].day })

	var added, removed, payouts int64    // валюта звітності, курсом дня руху
	outflow := map[string]int64{}        // нативно: забране + виплачене − внесене
	var month HistorySum                 // поточний місяць
	var mAdded, mRemoved, mPayouts int64 // його суми
	var value, grown, grownAtStart int64 // стан на кінець дня
	closeMonth := func() {
		month.Added, month.Removed, month.Payouts = m(mAdded), m(mRemoved), m(mPayouts)
		month.Grown, month.Value = m(grown-grownAtStart), m(value)
		h.Months = append(h.Months, month)
		grownAtStart, mAdded, mRemoved, mPayouts = grown, 0, 0, 0
	}

	mi := 0
	for day := moves[0].day; !day.After(today); day = day.AddDays(1) {
		if key := string(day)[:7]; key != month.Month {
			if month.Month != "" {
				closeMonth()
			}
			month = HistorySum{Month: key}
		}
		for ; mi < len(moves) && !moves[mi].day.After(day); mi++ {
			mv := &moves[mi]
			mv.value = conv(mv.minor, mv.Currency, day)
			mv.Date, mv.Amount, mv.Value = string(day), state.Minor(mv.minor, mv.Currency), m(mv.value)
			switch mv.Kind {
			case moveAdded:
				added, mAdded = added+mv.value, mAdded+mv.value
				outflow[mv.Currency] -= mv.minor
			case moveRemoved:
				removed, mRemoved = removed+mv.value, mRemoved+mv.value
				outflow[mv.Currency] += mv.minor
			case movePayout:
				payouts, mPayouts = payouts+mv.value, mPayouts+mv.value
				outflow[mv.Currency] += mv.minor
			}
		}
		value = 0
		for cur, v := range hs.value(day) {
			value += conv(v, cur, day)
		}
		grown = value + payouts + removed - added
		h.Points = append(h.Points, HistoryPoint{Date: string(day), Value: m(value),
			Invested: m(added - removed), Total: m(value + payouts)})
	}
	closeMonth()
	for i, j := 0, len(h.Months)-1; i < j; i, j = i+1, j-1 {
		h.Months[i], h.Months[j] = h.Months[j], h.Months[i]
	}
	h.Moves = moves
	h.Totals = HistorySum{Added: m(added), Removed: m(removed), Payouts: m(payouts),
		Grown: m(grown), Value: m(value)}

	// Заробіток у СВОЇЙ валюті сьогоднішнім курсом; решта — курс.
	own := int64(0)
	for cur, v := range hs.value(today) {
		outflow[cur] += v
	}
	for cur, v := range outflow {
		own += conv(v, cur, today)
	}
	h.FX = m(grown - own)
}

// historyConv — мінорні одиниці валюти cur у валюту звітності на день.
type historyConv func(minor int64, cur string, on domain.Date) int64

// historyOf — рухи й вартість рядка за його видом.
func historyOf(src *sources, item string, today domain.Date) (historySource, error) {
	kind, key, _ := strings.Cut(item, ":")
	switch kind {
	case "bond":
		return bondHistory(src, key, today)
	case "fund":
		return fundHistory(src, key, today)
	case "npf":
		return npfHistory(src, key, today)
	case "deposit":
		for _, d := range src.termDeposits {
			if strconv.FormatInt(d.ID, 10) == key {
				return depositHistory(src, d, today)
			}
		}
	case "reserve":
		var moves []HistoryMove
		for _, op := range src.reserveMoves() {
			mv := cashMove(op.Date, op.Amount, op.Currency,
				cmp.Or(src.reserveSpentOn(op), op.Note, op.Bank, op.Place))
			mv.fromReserve = op.Spends()
			moves = append(moves, mv)
		}
		earned, err := reserveBondEarned(src, domain.Arrived(src.statuses, today), today)
		if err != nil {
			return historySource{}, err
		}
		hs, err := savingsHistory(src, append(moves, earned...), src.reserveLots,
			func(d domain.Deposit) bool { return d.IsReserve }, today)
		if err != nil {
			return hs, err
		}
		paid, drift := hs.value, reserveBondDrift(src, domain.Arrived(src.statuses, today), today)
		hs.value = func(on domain.Date) map[string]int64 {
			sum := paid(on)
			for cur, v := range drift(on) {
				sum[cur] += v
			}
			return sum
		}
		return hs, nil
	case "goal":
		for _, g := range src.goals {
			if strconv.FormatInt(g.ID, 10) != key {
				continue
			}
			var moves []HistoryMove
			for _, op := range src.goalOps {
				if op.GoalID == g.ID {
					moves = append(moves, cashMove(op.Date, op.Amount, op.Currency,
						cmp.Or(op.Note, op.Bank, op.Place)))
				}
			}
			return savingsHistory(src, moves, nil, func(d domain.Deposit) bool { return d.GoalID == g.ID }, today)
		}
	}
	return historySource{}, fmt.Errorf("позиція %q: %w", item, store.ErrNotFound)
}

// cashMove — рух журналу резерву чи цілі: плюс — внесено, мінус — забрано.
func cashMove(on domain.Date, amount int64, cur, label string) HistoryMove {
	kind := moveAdded
	if amount < 0 {
		kind, amount = moveRemoved, -amount
	}
	return HistoryMove{day: on, Kind: kind, Label: label, minor: amount, Currency: cur}
}

// historyMoves — рухи з журналу на межі інструмента (state_flows.go): та
// сама покупка, виплата й вихід, з яких рахуються «внесено» й XIRR.
// Другого означення внеску тут немає.
func historyMoves(in flowInputs) ([]HistoryMove, error) {
	flows, err := instrumentFlows(in)
	if err != nil {
		return nil, err
	}
	out := make([]HistoryMove, 0, len(flows))
	for _, f := range flows {
		kind, amount := movePayout, f.Amount
		switch {
		case f.Kind == flowPurchase:
			kind, amount = moveAdded, -f.Amount
		case f.Kind == flowExit || f.Principal:
			kind = moveRemoved
		}
		out = append(out, HistoryMove{day: f.Date, Kind: kind, Label: f.Label,
			minor: amount, Currency: f.Currency, moved: f.Moved, fromReserve: f.FromReserve})
	}
	return out, nil
}

// goneBy — чи повернулось тіло зі строком maturity до кінця дня on: те саме
// правило «надійшло», що в рухів, інакше в день погашення ті самі гроші
// стояли б і у вартості, і в забраному.
func goneBy(src *sources, isin string, maturity, today domain.Date) func(on domain.Date) bool {
	if !domain.Arrived(src.statuses, today)(isin, maturity) {
		return func(domain.Date) bool { return false }
	}
	at := src.markDays.Arrival(isin, maturity, today)
	return func(on domain.Date) bool { return !on.Before(at) }
}

func bondHistory(src *sources, isin string, today domain.Date) (historySource, error) {
	in := flowInputs{arrived: domain.Arrived(src.statuses, today), markDays: src.markDays, spent: reserveSpent(src.reserveOps), today: today}
	mine := map[int64]bool{}
	// Папір, що є лише в резерві, показує свою історію сам по собі, як і
	// вклад резерву (depositHistory). Є і там, і там — питання про портфель:
	// частка резерву вже в історії резерву.
	for _, lots := range [][]domain.Lot{src.lots, src.reserveLots} {
		for _, l := range lots {
			if l.ISIN == isin {
				in.lots = append(in.lots, l)
				mine[l.ID] = true
			}
		}
		if len(in.lots) > 0 {
			break
		}
	}
	if len(in.lots) == 0 {
		return historySource{}, fmt.Errorf("папір %s: %w", isin, store.ErrNotFound)
	}
	for _, s := range src.sales {
		if mine[s.LotID] {
			in.sales = append(in.sales, s)
		}
	}
	for _, p := range src.pays {
		if p.ISIN == isin {
			in.pays = append(in.pays, p)
		}
	}
	b, ok := src.bonds[isin]
	if !ok {
		return historySource{note: "Паперу немає в довіднику НБУ: номінал невідомий, тож і вартість по днях порахувати нема з чого."}, nil
	}
	moves, err := historyMoves(in)
	if err != nil {
		return historySource{}, err
	}
	cur := b.Nominal.Currency().Code
	gone := goneBy(src, isin, b.Maturity, today)
	held := func(on domain.Date) (qty int64) {
		if gone(on) {
			return 0
		}
		for _, l := range in.lots {
			// HolderQty питає «хто власник НА ПОЧАТОК дня»; кінець дня on —
			// це початок наступного.
			qty += domain.HolderQty(l, in.sales, on.AddDays(1))
		}
		return qty
	}
	coupon := func(on domain.Date) int64 {
		if held(on) == 0 {
			return 0 // у щоденному ряді таких днів більшість, а графік читати дорого
		}
		if acc, aerr := domain.EstimateAccrued(in.pays, isin, on); aerr == nil && acc != nil {
			return acc.Amount()
		}
		return 0
	}
	return historySource{moves: moves, value: func(on domain.Date) map[string]int64 {
		return map[string]int64{cur: domain.MinorForQty(b.NominalOn(in.pays, on)+coupon(on), held(on), isin)}
	}, accrued: func(on domain.Date) map[string]int64 {
		return map[string]int64{cur: domain.MinorForQty(coupon(on), held(on), isin)}
	}}, nil
}

func fundHistory(src *sources, fund string, today domain.Date) (historySource, error) {
	in := flowInputs{arrived: domain.Arrived(src.statuses, today), today: today}
	for _, op := range src.fundOps {
		if op.Fund == fund {
			in.fundOps = append(in.fundOps, op)
		}
	}
	if len(in.fundOps) == 0 {
		return historySource{}, fmt.Errorf("фонд %q: %w", fund, store.ErrNotFound)
	}
	var marks []domain.FundPrice
	for _, p := range src.fundPrices {
		if p.Fund == fund {
			marks = append(marks, p)
		}
	}
	moves, err := historyMoves(in)
	if err != nil {
		return historySource{}, err
	}
	return historySource{moves: moves, value: func(on domain.Date) map[string]int64 {
		var ops []domain.FundOp
		for _, op := range in.fundOps {
			if !op.Date.After(on) {
				ops = append(ops, op)
			}
		}
		var known []domain.FundPrice
		for _, p := range marks {
			if !p.Date.After(on) {
				known = append(known, p)
			}
		}
		p := domain.FundPositions(ops, known)[fund]
		if p == nil {
			return nil
		}
		return map[string]int64{p.Currency: p.MarketValue()}
	}}, nil
}

func npfHistory(src *sources, name string, today domain.Date) (historySource, error) {
	var acc *domain.NPFAccount
	for i := range src.npfAccounts {
		if src.npfAccounts[i].Name == name {
			acc = &src.npfAccounts[i]
		}
	}
	if acc == nil {
		return historySource{}, fmt.Errorf("рахунок НПФ %q: %w", name, store.ErrNotFound)
	}
	in := flowInputs{arrived: domain.Arrived(src.statuses, today), today: today,
		npfAccounts: []domain.NPFAccount{*acc}}
	for _, op := range src.npfOps {
		if op.NPFID == acc.ID {
			in.npfOps = append(in.npfOps, op)
		}
	}
	moves, err := historyMoves(in)
	if err != nil {
		return historySource{}, err
	}
	return historySource{moves: moves, value: func(on domain.Date) map[string]int64 {
		then := withNavOn(*acc, src.npfNav, on)
		var ops []domain.NPFOp
		for _, op := range in.npfOps {
			if !op.Date.After(on) {
				ops = append(ops, op)
			}
		}
		p := domain.NPFPositions([]domain.NPFAccount{then}, ops)[acc.ID]
		return map[string]int64{p.Currency: p.Value()}
	}}, nil
}

// withNavOn — рахунок із ЧВОПА, яка була відома дня on: сьогоднішня в минулому
// намалювала б зростання, якого тоді ще не було.
//
// Сьогоднішній капітал бере її звідси ж (loadSources): точка, вклеєна в історію й
// новіша за число з кабінету, доти рахувалась лише в минулому, і різниця між двома
// ЧВОПА читалась заробітком поточного місяця.
func withNavOn(a domain.NPFAccount, history []domain.NPFNav, on domain.Date) domain.NPFAccount {
	if a.NavDate.After(on) {
		a.Nav, a.NavDate = 0, ""
	}
	for _, n := range history {
		if n.NPFID == a.ID && n.Nav > 0 && !n.Date.After(on) && n.Date.After(a.NavDate) {
			a.Nav, a.NavDate = n.Nav, n.Date
		}
	}
	return a
}

// depositHistory — вклад сам по собі. Призначення (резерв, ціль) тут
// знімається: питання про вклад, а не про те, чиї це гроші, тож тіло
// рахується внесеним цілком, а виплати — виплатами.
func depositHistory(src *sources, d domain.Deposit, today domain.Date) (historySource, error) {
	d.IsReserve, d.GoalID = false, 0
	moves, err := historyMoves(flowInputs{arrived: domain.Arrived(src.statuses, today), markDays: src.markDays, today: today,
		spent: reserveSpent(src.reserveOps), deposits: []domain.Deposit{d}})
	if err != nil {
		return historySource{}, err
	}
	gone := goneBy(src, d.SyntheticISIN(), d.MaturityDate, today)
	open := d
	open.ClosedDate = "" // до дня розірвання вклад був звичайним діючим
	live := func(on domain.Date) bool {
		return !on.Before(d.OpenDate) && !gone(on) && (d.ClosedDate == "" || on.Before(d.ClosedDate))
	}
	return historySource{moves: moves, value: func(on domain.Date) map[string]int64 {
		if !live(on) {
			return nil
		}
		return map[string]int64{d.Currency: open.BalanceAt(on) + open.AccruedNet(on)}
	}, accrued: func(on domain.Date) map[string]int64 {
		if !live(on) {
			return nil
		}
		return map[string]int64{d.Currency: open.AccruedNet(on)}
	}}, nil
}

// savingsHistory — резерв або ціль: журнал рухів і вклади цього призначення.
//
// Вартість — просто сума всього, що зайшло, вийшло й наросло: готівка й
// тіло вкладів лежать в одному місці, і переклад між ними (відкрити вклад із
// пулу, повернути тіло) її не змінює. Тому пул по днях відтворювати не
// треба. Нараховані, але ще не виплачені відсотки сюди не входять — так само
// рахує їх і документ стану.
func savingsHistory(src *sources, moves []HistoryMove, bonds []domain.Lot, owns func(domain.Deposit) bool,
	today domain.Date) (historySource, error) {
	arrived := domain.Arrived(src.statuses, today)
	var deps []domain.Deposit
	for _, d := range src.termDeposits {
		if !owns(d) {
			continue
		}
		deps = append(deps, d)
		// Виплати вкладу видно лише без призначення: з ним журнал на межі
		// інструмента їх навмисно не показує (вони лишаються всередині).
		plain, err := depositHistory(src, d, today)
		if err != nil {
			return historySource{}, err
		}
		for _, mv := range plain.moves {
			switch {
			case mv.Kind == movePayout:
				mv.Kind = moveEarned
				moves = append(moves, mv)
			case mv.Kind == moveRemoved && d.ClosedDate != "":
				// Розірвання: банк віддав не рівно тіло. Різниця — заробіток
				// або штраф.
				mv.Kind, mv.minor = moveEarned, mv.minor-d.BalanceAt(d.ClosedDate)
				if mv.minor != 0 {
					moves = append(moves, mv)
				}
			}
		}
	}
	pools, err := buildEarmarkPools(src, arrived, today)
	if err != nil {
		return historySource{}, err
	}
	external, err := historyMoves(flowInputs{arrived: arrived, today: today, deposits: deps,
		reserveLots: bonds, pools: pools, spent: reserveSpent(src.reserveOps)})
	if err != nil {
		return historySource{}, err
	}
	moves = append(moves, external...)
	// Рух, датований наперед, документ стану вже рахує — тож і тут він
	// сьогоднішній, а не зниклий.
	for i := range moves {
		moves[i].day = domain.ArrivalDate(moves[i].day, today)
	}
	return historySource{moves: moves, value: func(on domain.Date) map[string]int64 {
		sum := map[string]int64{}
		for _, mv := range moves {
			switch {
			case mv.day.After(on):
			case mv.Kind == moveRemoved:
				sum[mv.Currency] -= mv.minor
			default:
				sum[mv.Currency] += mv.minor
			}
		}
		return sum
	}}, nil
}
