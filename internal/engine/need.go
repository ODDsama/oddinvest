// «Потрібні гроші»: звідки найдешевше дістати конкретну суму зараз або до дати.
//
// ЧИМ ЦЕ НЕ Є «Якщо зникне дохід» (runway.go). Там питання про строк, і черга
// йде місяць за місяцем. Тут — про ОДНУ суму, тож кожне місце має ціну, і
// портфель упорядкований за нею.
//
// ПОРЯДОК — рішення власника (2026-12-26): спершу те, що до дати прийде само,
// далі резерв і цілі, і лише потім портфель. Готівка резерву й папери без
// спреду нічого не коштують: повернути їх можна за ті самі гроші.
//
// ЦІНА = втрачене зараз + дохід за рік (рішення власника, 2026-12-29).
//
//	зараз  — спред ОВДП, податок виходу з фонду, згорілі відсотки вкладу;
//	за рік — скільки ці гроші принесли б, лишившись де лежать: їхня власна
//	         дохідність після податку й мінус знецінення гривні.
//
// Доти майбутнє міряли проти найкращого, що можна купити сьогодні, і ціна
// бувала відʼємною: «продати вигідніше, ніж тримати». Але тут гроші
// витрачають, а не перекладають, і таке порівняння відповідало на чуже
// питання — на нього є domain/switch.go. Тепер жодна половина не менша за
// нуль: знецінення, що зʼїло весь дохід, робить місце безплатним, а не
// вигідним для продажу.
//
// Рік — спільна мірка, а не строк: папір, що погаситься за два місяці, і
// вклад на три роки мусять стояти на одній шкалі.
//
// ПРИПУЩЕННЯ:
//
//  1. Ціна викупу ОВДП невідома: брокери публікують, за скільки продають.
//     Тому це їхня ціна мінус спред — виміряний на власних продажах у того
//     самого брокера, а без них needSpreadPct. Введена людиною ціна сильніша
//     за оцінку; вона ніде не зберігається, бо живе годину.
//
//  2. Відкличний вклад розривають цілком, і нараховане з останньої виплати
//     згорає все. Штрафної ставки застосунок не знає (domain.Deposit).
//
//  3. Валюта — за курсом НБУ, без спреду обмінника.
//
//  4. До майбутньої дати все лишається як є: ціни рухаються за своєю
//     дохідністю, курс стоїть. Фонд, що платить, у ціні не росте: його дохід
//     приходить виплатами й уже стоїть серед надходжень. А той, що сам
//     докуповує сертифікати, приносить на рахунок лише решту, зате на дату
//     сертифікатів у нього більше.
//
// Готівки в брокерів тут немає: рахунків застосунок не веде.
//
// НІЧОГО НЕ ЗАПИСУЄТЬСЯ: це порада, а не продаж.
package engine

import (
	"cmp"
	"context"
	"math"
	"slices"
	"strings"
	"time"

	money "github.com/Rhymond/go-money"

	"github.com/ODDsama/oddinvest/internal/domain"
	"github.com/ODDsama/oddinvest/internal/fx"
	"github.com/ODDsama/oddinvest/internal/state"
	"github.com/ODDsama/oddinvest/internal/store"
)

const (
	// needSpreadPct — спред брокера, у якого власних продажів ще не було.
	// Припущення, і на екрані воно так і назване.
	needSpreadPct = 1.0
	// needSpreadMaxPct — більший «спред» означає не брокера, а продаж за
	// старою ціною чи помилку в записі.
	needSpreadMaxPct = 10.0
	// needWaitMonths — з чим порівнюється обрана дата.
	needWaitMonths = 3
	needMaxMonths  = 36
	// needShortDays — ближче до погашення дохідність із ціни вже не міряється:
	// за два дні різниця в кілька гривень дає сотні відсотків річних.
	needShortDays = 30
	// needWholeMax — скільки вкладів перебирається всіма поєднаннями.
	needWholeMax = 12
)

// Звідки взято спред рядка.
const (
	needSpreadOwn     = "sales"
	needSpreadDefault = "default"
	needSpreadNone    = "none"
	needSpreadBid     = "bid"
)

// NeedRow — одне місце, звідки можна взяти гроші, у порядку черги.
type NeedRow struct {
	// Kind — inflow / reserve / reserve_bond / goal / deposit / bond / fund.
	Kind string `json:"kind"`
	// Name — ISIN, банк, фонд чи ціль; у надходження — coupon, redemption,
	// deposit, dividend.
	Name   string      `json:"name,omitempty"`
	Broker string      `json:"broker,omitempty"`
	Until  domain.Date `json:"until,omitempty"`
	// Reserve / Goal — призначення вкладу.
	Reserve bool   `json:"reserve,omitempty"`
	Goal    string `json:"goal,omitempty"`

	HaveUAH state.Money `json:"have_uah"`
	TakeUAH state.Money `json:"take_uah"`
	HaveQty int64       `json:"have_qty,omitempty"`
	TakeQty int64       `json:"take_qty,omitempty"`
	// LossUAH — втрачене зараз, LaterUAH — дохід, який узяте принесло б за рік,
	// CostUAH — разом.
	LossUAH  state.Money `json:"loss_uah,omitzero"`
	LaterUAH state.Money `json:"later_uah,omitzero"`
	CostUAH  state.Money `json:"cost_uah,omitzero"`

	// Лише ОВДП портфеля. Bid — скільки дадуть за один папір; Quoted — від
	// якої дати ціна брокера, з якої це пораховано, порожньо — від власної
	// купівлі; QuotedBy — чия вона, коли не мого брокера.
	Bid        *MoneyJSON  `json:"bid,omitempty"`
	Quoted     domain.Date `json:"quoted,omitempty"`
	QuotedBy   string      `json:"quoted_by,omitempty"`
	SpreadPct  float64     `json:"spread_pct,omitempty"`
	SpreadFrom string      `json:"spread_from,omitempty"`

	// На все місце, грн.
	net, loss, later float64
	unit             float64 // найменша порція; 0 — будь-яка сума
	whole            bool    // лише цілком
	take             float64
}

func (r *NeedRow) ratio() float64 { return (r.loss + r.later) / r.net }

// NeedDoc — відповідь GET /api/need.
type NeedDoc struct {
	AmountUAH state.Money `json:"amount_uah"`
	Today     domain.Date `json:"today"`
	By        domain.Date `json:"by"`
	// MaxUAH — усе, що можна дістати до дати.
	MaxUAH state.Money `json:"max_uah"`

	CostUAH  state.Money `json:"cost_uah"`
	LossUAH  state.Money `json:"loss_uah"`
	LaterUAH state.Money `json:"later_uah"`
	ShortUAH state.Money `json:"short_uah,omitzero"`
	// OverUAH — на скільки взято більше: папір неподільний, вклад рветься
	// цілком.
	OverUAH state.Money `json:"over_uah,omitzero"`

	ReserveWasUAH  state.Money `json:"reserve_was_uah"`
	ReserveLeftUAH state.Money `json:"reserve_left_uah"`
	// ReserveWasMonths / ReserveLeftMonths — те саме місяцями витрат; немає —
	// витрати не задані.
	ReserveWasMonths  *float64 `json:"reserve_was_months,omitempty"`
	ReserveLeftMonths *float64 `json:"reserve_left_months,omitempty"`

	// WaitBy / WaitCostUAH — та сама сума, якщо почекати до цієї дати. Немає —
	// обрана дата не раніша.
	WaitBy       domain.Date `json:"wait_by,omitempty"`
	WaitCostUAH  state.Money `json:"wait_cost_uah,omitzero"`
	WaitShortUAH state.Money `json:"wait_short_uah,omitzero"`

	Rows []NeedRow `json:"rows"`

	// Чого в черзі немає.
	LockedUAH state.Money `json:"locked_uah,omitzero"`
	NPFUAH    state.Money `json:"npf_uah,omitzero"`
}

// NeedQuery — запит: сума у валюті Currency (відʼємна — чверть досяжного),
// дата (порожня — сьогодні) і ціни викупу, введені людиною.
type NeedQuery struct {
	Amount   int64
	Currency string
	By       domain.Date
	Bids     map[string]string // NeedBidKey → ціна одного паперу
}

// NeedBidKey — ключ введеної ціни: у двох брокерів той самий папір коштує
// по-різному.
func NeedBidKey(isin, broker string) string { return isin + "|" + broker }

// Need рахує, звідки дістати суму.
func (e *Engine) Need(ctx context.Context, now time.Time, q NeedQuery) (*NeedDoc, error) {
	today := domain.NewDate(now)
	by := cmp.Or(q.By, today)
	if by.Before(today) || by.After(today.AddMonths(needMaxMonths)) {
		return nil, BadRequestf("дата: %s — потрібна від сьогодні й не далі трьох років", by)
	}
	src, err := e.loadSources(ctx, today)
	if err != nil {
		return nil, err
	}
	market, err := e.needMarket(ctx, src, today, q.Bids)
	if err != nil {
		return nil, err
	}
	stages, err := needStages(src, market, today, by)
	if err != nil {
		return nil, err
	}

	reach := 0.0
	for _, st := range stages {
		for _, r := range st {
			reach += r.net
		}
	}
	amount := math.Round(reach / 4)
	if q.Amount >= 0 {
		u, err := fx.ToUAH(money.New(q.Amount, q.Currency), src.rates)
		if err != nil {
			return nil, BadRequestf("сума: немає курсу %s", q.Currency)
		}
		amount = float64(u.Amount()) / 100
	}
	short := takeStages(amount, stages)

	uah := func(v float64) state.Money { return state.Major(v, money.UAH) }
	out := &NeedDoc{AmountUAH: uah(amount), Today: today, By: by, MaxUAH: uah(reach),
		ShortUAH: uah(short), Rows: []NeedRow{}}
	taken, loss, later, reserve, reserveTaken := 0.0, 0.0, 0.0, 0.0, 0.0
	for _, st := range stages {
		for _, r := range st {
			k := r.take / r.net
			taken, loss, later = taken+r.take, loss+r.loss*k, later+r.later*k
			if r.Kind == "reserve" || r.Kind == "reserve_bond" || r.Reserve {
				reserve, reserveTaken = reserve+r.net, reserveTaken+r.take
			}
			r.HaveUAH, r.TakeUAH = uah(r.net), uah(r.take)
			r.LossUAH, r.LaterUAH, r.CostUAH = uah(r.loss*k), uah(r.later*k), uah((r.loss+r.later)*k)
			if r.unit > 0 {
				r.TakeQty = int64(math.Round(r.take / r.unit))
			}
			out.Rows = append(out.Rows, *r)
		}
	}
	out.LossUAH, out.LaterUAH, out.CostUAH = uah(loss), uah(later), uah(loss+later)
	out.OverUAH = uah(math.Max(0, taken-amount))
	// Безвідкличний вклад резерву взяти не можна, але запасом він є.
	arrived := domain.Arrived(src.statuses, today)
	for _, d := range src.termDeposits {
		if d.IsReserve && !d.Revocable && d.MaturityDate.After(by) && depositHeld(d, arrived, by) {
			reserve += runwayUAH(src.rates, d.BalanceAt(by), d.Currency)
		}
	}
	out.ReserveWasUAH, out.ReserveLeftUAH = uah(reserve), uah(reserve-reserveTaken)
	if v := src.settings.MonthlyExpensesUAH; v != nil && *v > 0 {
		was, left := domain.Round2(reserve / *v), domain.Round2((reserve-reserveTaken) / *v)
		out.ReserveWasMonths, out.ReserveLeftMonths = &was, &left
	}
	locked, npf := lockedMoney(src, arrived, by, by.AddDays(1))
	out.LockedUAH, out.NPFUAH = uah(locked), uah(npf)

	if wait := today.AddMonths(needWaitMonths); by.Before(wait) {
		ws, err := needStages(src, market, today, wait)
		if err != nil {
			return nil, err
		}
		waitShort, waitCost := takeStages(amount, ws), 0.0
		for _, st := range ws {
			for _, r := range st {
				waitCost += (r.loss + r.later) * r.take / r.net
			}
		}
		out.WaitBy, out.WaitCostUAH, out.WaitShortUAH = wait, uah(waitCost), uah(waitShort)
	}
	return out, nil
}

// takeStages бере суму з черги місць і повертає, скільки не вистачило.
func takeStages(need float64, stages [][]*NeedRow) float64 {
	for _, st := range stages {
		need = takeCheapest(need, st)
	}
	if need < 0.005 {
		return 0
	}
	return need
}

// takeCheapest бере need найдешевше й повертає, скільки не вистачило. Рядки
// лишає впорядкованими за ціною.
//
// ЧОМУ НЕ ПРОСТО «ЗА ЦІНОЮ». Вклад рветься цілком: дешевий у відсотках, він
// може коштувати більше за десяток дорожчих паперів, коли бракує дрібниці.
// Тож вклади перебираються всіма поєднаннями, а решту кожне добирає
// подільними місцями за ціною. Зайвого вкладу поєднання не нахапає: ціна
// відʼємною не буває, а за рівної виграє перше. Менші вклади стоять попереду,
// тож із двох безплатних рветься той, якого досить, а не вдесятеро більший.
func takeCheapest(need float64, rows []*NeedRow) float64 {
	slices.SortStableFunc(rows, func(a, b *NeedRow) int { return cmp.Compare(a.ratio(), b.ratio()) })
	if need < 0.005 {
		return 0
	}
	var whole, parts, extra []*NeedRow
	for _, r := range rows {
		switch {
		case !r.whole:
			parts = append(parts, r)
		case len(whole) < needWholeMax:
			whole = append(whole, r)
		default:
			extra = append(extra, r)
		}
	}
	slices.SortStableFunc(whole, func(a, b *NeedRow) int { return cmp.Compare(a.net, b.net) })
	fill := func(left float64, set bool) (cost, short float64) {
		for _, r := range parts {
			t := math.Max(0, math.Min(left, r.net))
			if r.unit > 0 && t > 0 {
				t = math.Min(r.net, math.Ceil(t/r.unit-1e-9)*r.unit)
			}
			if set {
				r.take = t
			}
			left -= t
			cost += t * r.ratio()
		}
		return cost, math.Max(0, left)
	}
	best, bestCost, bestShort := 0, math.Inf(1), math.Inf(1)
	for mask := range 1 << len(whole) {
		sum, cost := 0.0, 0.0
		for i, r := range whole {
			if mask>>i&1 == 1 {
				sum, cost = sum+r.net, cost+r.loss+r.later
			}
		}
		c, short := fill(need-sum, false)
		cost += c
		if short < bestShort-0.005 || (short < bestShort+0.005 && cost < bestCost-0.005) {
			best, bestCost, bestShort = mask, cost, short
		}
	}
	for i, r := range whole {
		if best>>i&1 == 1 {
			r.take = r.net
			need -= r.net
		}
	}
	_, short := fill(need, true)
	// Вклади понад межу перебору — найдорожчі: черга до них доходить, лише
	// коли всього іншого не вистачило.
	for _, r := range extra {
		if short > 0.005 {
			r.take = r.net
			short = math.Max(0, short-r.net)
		}
	}
	return short
}

// needMarket — що відомо про ціни викупу ОВДП.
type needMarket struct {
	quotes  []store.Quote // за датою
	brokers []store.Broker
	noGap   map[string]bool    // NeedBidKey паперів без спреду (0079)
	spreads map[string]float64 // брокер → виміряний спред, %
	bids    map[string]string
}

func (e *Engine) needMarket(ctx context.Context, src *sources, today domain.Date, bids map[string]string) (needMarket, error) {
	m := needMarket{noGap: map[string]bool{}, bids: bids}
	var isins []string
	for _, l := range src.lotRecords {
		isins = append(isins, l.ISIN)
	}
	if len(isins) == 0 {
		return m, nil
	}
	slices.Sort(isins)
	var err error
	if m.quotes, err = e.st.QuoteHistory(ctx, slices.Compact(isins)); err != nil {
		return m, err
	}
	if m.brokers, err = e.st.ListBrokers(ctx); err != nil {
		return m, err
	}
	offers, err := e.st.ListBuybackOffers(ctx)
	if err != nil {
		return m, err
	}
	for _, o := range offers {
		m.noGap[NeedBidKey(o.ISIN, o.Broker)] = true
	}
	m.quotes = slices.DeleteFunc(m.quotes, func(q store.Quote) bool { return q.Date.After(today) })
	m.spreads, err = ownSpreads(src, m)
	return m, err
}

// marks — ціни паперу після купівлі лота: свого брокера, а як він цін не
// публікує — будь-чиї, і тоді by каже, чия остання.
//
// Папір «без спреду» чужих цін не бере: без спреду викуповує лише той, хто
// продав (markReserve). Без власних він рахується від купівлі, як у резерві.
func (m needMarket) marks(l domain.Lot, nominal int64) (marks []domain.PriceMark, by string) {
	cur := l.PricePerBond.Currency().Code
	b := slices.IndexFunc(m.brokers, func(b store.Broker) bool { return strings.EqualFold(b.Name, l.Channel) })
	var own, other []domain.PriceMark
	for i := range m.quotes {
		q := &m.quotes[i]
		if q.ISIN != l.ISIN || q.Currency != cur || !q.Date.After(l.BuyDate) || !QuoteSane(q.PriceMinor, nominal) {
			continue
		}
		mark := domain.PriceMark{Date: q.Date, Minor: q.PriceMinor}
		if b >= 0 && quotesBroker(q, m.brokers[b]) {
			own = append(own, mark)
		} else {
			other, by = append(other, mark), q.Source
		}
	}
	if len(own) > 0 || m.noGap[NeedBidKey(l.ISIN, l.Channel)] {
		return own, ""
	}
	return other, by
}

// ownSpreads — спред кожного брокера з власних продажів: на скільки виручка
// менша за його ж ціну продажу тих днів. Медіана, бо один невдалий запис не
// має міняти оцінку всіх паперів.
func ownSpreads(src *sources, m needMarket) (map[string]float64, error) {
	lots := map[int64]domain.Lot{}
	for _, l := range src.lotRecords {
		lots[l.ID] = l
	}
	seen := map[string][]float64{}
	for _, s := range src.saleRecords {
		l, ok := lots[s.LotID]
		b := slices.IndexFunc(m.brokers, func(b store.Broker) bool { return strings.EqualFold(b.Name, l.Channel) })
		if !ok || l.IsReserve || b < 0 || m.noGap[NeedBidKey(l.ISIN, l.Channel)] {
			continue
		}
		var ask *store.Quote
		for i := range m.quotes {
			q := &m.quotes[i]
			if q.ISIN == l.ISIN && quotesBroker(q, m.brokers[b]) && quoteFresh(q, s.SaleDate) {
				ask = q
			}
		}
		if ask == nil {
			continue
		}
		got, err := domain.SaleProceeds(s, l.ISIN)
		if err != nil {
			return nil, err
		}
		full := domain.MinorForQty(ask.PriceMinor, s.Qty, l.ISIN)
		if got.Currency().Code != ask.Currency || full <= 0 {
			continue
		}
		if gap := (1 - float64(got.Amount())/float64(full)) * 100; math.Abs(gap) <= needSpreadMaxPct {
			seen[l.Channel] = append(seen[l.Channel], math.Max(0, gap))
		}
	}
	out := map[string]float64{}
	for broker, v := range seen {
		slices.Sort(v)
		out[broker] = domain.Round2((v[(len(v)-1)/2] + v[len(v)/2]) / 2)
	}
	return out, nil
}

// yearIncome — дохід за рік із value під ставку rate (частка, після податку)
// понад знецінення гривні; довід у шапці файла.
func yearIncome(value, rate float64, cur string, deval float64) float64 {
	return value * math.Max(0, RealYield(rate, cur, deval))
}

// needStages складає чергу на дату by: місця однієї сходинки змагаються
// ціною, наступна починається, коли попередня вичерпана.
func needStages(src *sources, m needMarket, today, by domain.Date) ([][]*NeedRow, error) {
	arrivedNow := domain.Arrived(src.statuses, today)
	// На дату by усе, що мало прийти до неї, вже прийшло.
	arrived := func(isin string, d domain.Date) bool { return !d.After(by) || arrivedNow(isin, d) }

	inflows, rebought, err := needInflows(src, arrivedNow, today, by)
	if err != nil {
		return nil, err
	}

	cash, goalCash, err := earmarkedCash(src, arrived, by)
	if err != nil {
		return nil, err
	}
	var reserve, bonds, reserveDeps, goalDeps, own []*NeedRow
	add := func(to *[]*NeedRow, r NeedRow) {
		if r.net >= 0.005 {
			*to = append(*to, &r)
		}
	}
	add(&reserve, NeedRow{Kind: "reserve", net: cash})
	for _, b := range reserveBonds(src, arrived, by) {
		v := runwayUAH(src.rates, b.worth.Amount(), b.worth.Currency().Code)
		add(&bonds, NeedRow{Kind: "reserve_bond", Name: b.ISIN, Broker: b.Channel, Until: b.Bond.Maturity,
			HaveQty: b.Remaining, net: v, unit: v / float64(b.Remaining)})
	}

	// Цілі без дати й далекі — першими: їм є коли назбирати знову.
	goals := slices.Clone(src.goals)
	slices.SortStableFunc(goals, func(a, b store.Goal) int {
		return cmp.Or(cmp.Compare(cmp.Or(b.DueDate, "9999"), cmp.Or(a.DueDate, "9999")),
			cmp.Compare(b.Priority, a.Priority))
	})
	stages := [][]*NeedRow{inflows, reserve, bonds}
	goalName := map[int64]string{}
	for _, g := range goals {
		goalName[g.ID] = g.Name
		var one []*NeedRow
		add(&one, NeedRow{Kind: "goal", Name: g.Name, Until: g.DueDate, net: goalCash[g.ID]})
		stages = append(stages, one)
	}

	for _, d := range src.termDeposits {
		if !d.Revocable || !depositHeld(d, arrived, by) {
			continue
		}
		r := NeedRow{Kind: "deposit", Name: d.Bank, Until: d.MaturityDate, Reserve: d.IsReserve,
			Goal: goalName[d.GoalID], whole: true,
			net:  runwayUAH(src.rates, d.BalanceAt(by), d.Currency),
			loss: runwayUAH(src.rates, d.AccruedNet(by), d.Currency)}
		r.later = yearIncome(r.net, d.EffectiveNetRate(), d.Currency, src.deval)
		switch {
		case d.IsReserve:
			add(&reserveDeps, r)
		case d.GoalID != 0:
			add(&goalDeps, r)
		default:
			add(&own, r)
		}
	}

	hold := domain.NewHoldings(src.lots, src.sales, src.bonds, src.fundOps, src.fundPrices,
		src.payoutDays(), by, arrived)
	bondRows, err := needBonds(src, m, hold, arrived, by)
	if err != nil {
		return nil, err
	}
	for _, r := range bondRows {
		add(&own, r)
	}
	for i := range hold.Funds {
		f := &hold.Funds[i].FundPosition
		r := needFund(src, f, rebought[domain.FundISINPrefix+f.Fund], today, by)
		// Закритий до дати фонд віддасть гроші сам, продавати нічого.
		if fundClosed("", string(r.Until), by) {
			add(&stages[0], r)
		} else {
			add(&own, r)
		}
	}
	return append(stages, reserveDeps, goalDeps, own), nil
}

// needInflows — що до дати прийде само: купони, погашення, вклади, дивіденди.
// Виплати вкладів і паперів резерву тут не стоять: вони лягають у резерв і
// цілі, і earmarkedCash їх уже порахував.
//
// rebought — на скільки фонд до дати докупить власних сертифікатів (мінорні,
// за ключем календаря): на рахунок ці гроші не прийдуть, але дістати їх можна
// продажем, разом із рештою фонду.
func needInflows(src *sources, arrived func(string, domain.Date) bool, today, by domain.Date) (rows []*NeedRow, rebought map[string]int64, err error) {
	hold := domain.NewHoldings(src.lots, src.sales, src.bonds, src.fundOps, src.fundPrices,
		src.payoutDays(), today, arrived)
	sch, err := buildSchedule(src.withoutReserveBonds(), hold, today, today, MonthOffsetRaw(today, by)+1)
	if err != nil {
		return nil, nil, err
	}
	skip := map[string]bool{}
	for _, d := range src.termDeposits {
		skip[d.SyntheticISIN()] = d.Earmarked()
	}
	sums := map[string]float64{}
	rebought = map[string]int64{}
	for _, cf := range upcoming(sch.Cashflow, arrived) {
		if cf.Date.After(by) || skip[cf.ISIN] || domain.IsNPFISIN(cf.ISIN) {
			continue
		}
		// Календар веде дивіденди й після закриття, а needFund уже віддав усі гроші.
		if fund := src.fundRefs[strings.TrimPrefix(cf.ISIN, domain.FundISINPrefix)]; fundClosed("", fund.CloseDate, cf.Date) {
			continue
		}
		name := "coupon"
		switch {
		case domain.IsDepositISIN(cf.ISIN):
			name = "deposit"
		case strings.HasPrefix(cf.ISIN, domain.FundISINPrefix):
			name = "dividend"
		case cf.Type == domain.PayRedemption:
			name = "redemption"
		}
		got := cf.OnAccount()
		sums[name] += runwayUAH(src.rates, got.Amount(), got.Currency().Code)
		rebought[cf.ISIN] += cf.Amount.Amount() - got.Amount()
	}
	for _, name := range []string{"coupon", "redemption", "deposit", "dividend"} {
		if sums[name] >= 0.005 {
			rows = append(rows, &NeedRow{Kind: "inflow", Name: name, net: sums[name]})
		}
	}
	return rows, rebought, nil
}

// needBonds — папери портфеля: рядок на пару «папір × брокер».
func needBonds(src *sources, m needMarket, hold domain.Holdings,
	arrived func(string, domain.Date) bool, by domain.Date) ([]NeedRow, error) {
	type held struct {
		lot domain.LotHolding // найновіший: його ціна ближча до сьогоднішньої
		qty int64
	}
	groups := map[string]*held{}
	var keys []string
	for _, l := range hold.Lots {
		if !l.Held() {
			continue
		}
		k := NeedBidKey(l.ISIN, l.Channel)
		g := groups[k]
		if g == nil {
			g = &held{lot: l}
			groups[k], keys = g, append(keys, k)
		}
		if l.BuyDate.After(g.lot.BuyDate) {
			g.lot = l
		}
		g.qty += l.Remaining
	}
	slices.Sort(keys)

	var out []NeedRow
	for _, k := range keys {
		g := groups[k]
		l := g.lot.Lot
		cur := l.PricePerBond.Currency().Code
		r := NeedRow{Kind: "bond", Name: l.ISIN, Broker: l.Channel, Until: g.lot.Bond.Maturity, HaveQty: g.qty}
		l.Quotes, r.QuotedBy = m.marks(l, g.lot.Bond.Nominal.Amount())
		ask := domain.BuybackPrice(l, src.pays, arrived, by)(by)
		if n := len(l.Quotes); n > 0 {
			r.Quoted = l.Quotes[n-1].Date
		}
		spread, known := m.spreads[l.Channel]
		switch {
		case m.noGap[k]:
			r.SpreadFrom = needSpreadNone
		case known:
			r.SpreadPct, r.SpreadFrom = spread, needSpreadOwn
		default:
			r.SpreadPct, r.SpreadFrom = needSpreadPct, needSpreadDefault
		}
		bid := int64(math.Round(float64(ask) * (1 - r.SpreadPct/100)))
		if v := m.bids[k]; v != "" {
			p, err := ParseUnitPrice(v, cur, l.ISIN)
			if err != nil || p.Amount() <= 0 {
				return nil, BadRequestf("ціна %s: %q — потрібне додатне число", l.ISIN, v)
			}
			bid, r.SpreadPct, r.SpreadFrom = p.Amount(), 0, needSpreadBid
		}
		price := UnitMoneyJSON(money.New(bid, cur), l.ISIN)
		r.Bid = &price

		uah := func(per int64) float64 {
			return runwayUAH(src.rates, domain.MinorForQty(per, g.qty, l.ISIN), cur)
		}
		r.net = uah(bid)
		r.unit = r.net / float64(g.qty)
		// Брокер дає більше за оцінку — утрати немає, а виграшем її не кличемо.
		r.loss = math.Max(0, uah(ask)-r.net)
		// Без графіка виплат дохідності не порахувати; решта ціни лишається
		// правдивою.
		y, err := domain.YTM(money.New(ask, cur), by, src.pays, l.ISIN)
		if err == nil && g.lot.Bond.Nominal.Currency().Code == cur {
			if d := domain.DaysBetween(by, g.lot.Bond.Maturity); d < needShortDays {
				y = math.Pow(1+y, float64(d)/needShortDays) - 1
			}
			r.later = yearIncome(uah(ask), y, cur, src.deval)
		}
		out = append(out, r)
	}
	return out, nil
}

// needFund — сертифікати фонду за останньою відомою ціною мінус податок.
//
// Дохід за рік — та сама ставка, що в календарі виплат (fundPayoutRatePct), і
// для накопичувального теж: рік його росту мінус податок із цього року.
func needFund(src *sources, f *domain.FundPosition, rebought int64, today, by domain.Date) NeedRow {
	ref := src.fundRefs[f.Fund]
	cur := cmp.Or(f.Currency, money.UAH)
	// Виміряна — за рік до СЬОГОДНІ: до далекої дати нових виплат у журналі ще
	// немає, і фонд здавався б таким, що не платить.
	measured, _ := domain.DividendYieldNet(src.fundOps, f, today)
	if rebought > 0 {
		// Докуплене коштує рівно свою ціну, тож податку не додає.
		grown := *f
		grown.Qty += int64(math.Round(float64(rebought) * 100 / float64(f.LastPrice)))
		grown.CostBasis += rebought
		f = &grown
	}
	value := runwayUAH(src.rates, f.MarketValue(), cur)
	cost := runwayUAH(src.rates, f.CostBasis, cur)
	exitTax, closed := ref.ExitTaxBP, fundClosed("", ref.CloseDate, by)
	if closed {
		by, exitTax = domain.Date(ref.CloseDate), ref.IncomeTaxBP
	}
	if ref.Kind == store.FundAccumulating {
		years := math.Max(0, float64(domain.DaysBetween(today, by))/365)
		value *= math.Pow(1+fundOwnRatePct(ref, measured)/100, years)
	}
	r := NeedRow{Kind: "fund", Name: f.Fund, Until: domain.Date(ref.CloseDate), HaveQty: f.Qty,
		net: domain.NetAfterExitTax(value, cost, float64(exitTax)/100)}
	if closed {
		return r // продавати нічого, а податку на закритті не уникнути: він не ціна
	}
	if f.Qty > 0 {
		r.unit = r.net / float64(f.Qty)
	}
	r.loss = value - r.net
	rateCur := cur
	if ref.ExpectedYieldBP > 0 {
		rateCur = cmp.Or(ref.ExpectedYieldCur, cur)
	}
	r.later = yearIncome(value, fundPayoutRatePct(ref, measured)/100, rateCur, src.deval)
	return r
}
