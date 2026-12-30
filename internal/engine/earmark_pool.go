// Гроші погашених вкладів подушки й цілей — лишаються подушці й цілі.
//
// Рішення власника (2026-09-23). Доти тіло й відсотки такого вкладу, щойно
// надійшли, лягали на рахунок банку звичайною готівкою: подушка мовчки
// меншала на розмір вкладу, а розкладка пропонувала вкласти ці гроші в
// папери. Тобто гроші, які людина свідомо відклала на аварію чи на авто,
// самі перетікали в портфель у день погашення.
//
// ЧОМУ НЕ СИНТЕТИЧНИЙ РУХ У ЖУРНАЛІ ПОДУШКИ. reserve_ops і goal_ops — це
// «зовнішні гроші» (внесено своїх, XIRR, суперники, прогрес). Погашення
// вкладу — не новий внесок: гроші вже внесені, коли людина поповнила
// рахунок банку. Покласти їх у журнал означало б порахувати той самий
// внесок удруге.
//
// ТОМУ ПУЛ. Для кожної пари «призначення × банк × валюта» — окремий
// лічильник. Виплати (відсотки й тіло) earmarked-вкладів, що надійшли, йдуть
// у пул, а не на рахунок банку. Новий вклад того самого призначення в тому
// самому банку й валюті спершу бере гроші з пулу — так пролонгація подушки
// не вимагає жодного запису, крім самого нового вкладу, — і лише решту
// списує з рахунку. Залишок пулу на сьогодні — готівка подушки чи цілі
// «у банку»: доступна, як гроші з журналу, але не купівельна спроможність.
//
// ПУЛ І ЖУРНАЛ — ОДНА КУПА ГРОШЕЙ. Гроші погашеного вкладу забирають звичайним
// зняттям «з nord», і пул про нього мусить знати: інакше наступний вклад у
// nord «брав» би те, чого там уже немає, і нові гроші зникали б із резерву на
// ту саму суму. Тому дає він не більше, ніж справді лишилось у цьому місці, а
// записові, оплаченому готівкою резерву, — нічого: його зняття вже повне
// (reserve_spend.go).
//
// Гаманець (state_builder.go) і рух грошей (CashEvents) беруть пул з однієї
// функції — інакше звірка гаманців розійшлася б рівно на пул.
package engine

import (
	"sort"

	"github.com/ODDsama/oddinvest/internal/domain"
)

// earmarkKey — призначення (0 — подушка, інакше id цілі), банк і валюта.
type earmarkKey struct {
	goal int64
	bank string
	cur  string
}

func earmarkKeyOf(d domain.Deposit) earmarkKey {
	return earmarkKey{goal: d.GoalID, bank: d.Bank, cur: d.Currency}
}

// earmarkDraw — яке списання з рахунку: розміщення вкладу (topup 0), його
// поповнення (id поповнення) чи купівля паперу резерву (lot).
type earmarkDraw struct {
	dep, topup, lot int64
}

type earmarkPools struct {
	// left — гроші пулу на сьогодні, мінорні одиниці валюти ключа. free — з
	// них ще не забрані зняттям: left додають до журналу, free показують саме.
	left, free map[earmarkKey]int64
	// drawn — скільки з розміщення чи поповнення взято з пулу, а не з
	// рахунку банку.
	drawn map[earmarkDraw]int64
	// given — те саме за місцем: скільки воно віддало всім купівлям разом.
	given map[earmarkKey]int64
	// lastIn — коли в пул востаннє надійшли гроші: від цієї дати задача
	// «перевклади або лиши» живе обмежений час (state_tasks.go). since — відколи
	// тут лежить увесь free: погашене могли забрати й згодом повернути, і записові
	// між цими днями брати було нічого.
	lastIn, since map[earmarkKey]domain.Date
}

// buildEarmarkPools — пул за хронологією подій earmarked-вкладів і паперів
// резерву (reserve_bonds.go): їхні купони, погашення й виручка лишаються
// резервом, а нова купівля в того самого брокера спершу бере з пулу.
//
// arrived — та сама умова «надійшло», що й у гаманці (дата минула чи
// позначка «Отримано»); дата надходження — MarkDays.Arrival, як у гаманці.
// У один день спершу надходження, потім списання: вклад, погашений і
// перевкладений того самого дня, — це пролонгація, а не нова готівка.
func buildEarmarkPools(src *sources, arrived func(string, domain.Date) bool,
	today domain.Date) (earmarkPools, error) {
	type event struct {
		on     domain.Date
		key    earmarkKey
		amount int64 // + у пул, − списання
		draw   earmarkDraw
	}
	var events []event
	spent := reserveSpent(src.reserveOps)
	type move struct {
		on     domain.Date
		amount int64
	}
	journal := map[earmarkKey][]move{}
	for _, op := range src.reserveOps {
		if k := (earmarkKey{bank: op.Bank, cur: op.Currency}); op.Place == "" {
			journal[k] = append(journal[k], move{op.Date, op.Amount})
		}
	}
	for _, op := range src.goalOps {
		if k := (earmarkKey{goal: op.GoalID, bank: op.Bank, cur: op.Currency}); op.Place == "" {
			journal[k] = append(journal[k], move{op.Date, op.Amount})
		}
	}
	// taken — на скільки журнал цього місця пішов у мінус до кінця дня on:
	// стільки з пулу вже забрано.
	taken := func(k earmarkKey, on domain.Date) int64 {
		var sum int64
		for _, m := range journal[k] {
			if !m.on.After(on) {
				sum += m.amount
			}
		}
		return max(0, -sum)
	}
	for _, l := range src.reserveLots {
		k := earmarkKey{bank: l.Channel, cur: l.PricePerBond.Currency().Code}
		cost, err := domain.LotCost(l)
		if err != nil {
			return earmarkPools{}, err
		}
		// Переведений лот грошей резерву не бере: він приніс у резерв себе.
		if draw := (earmarkDraw{lot: l.ID}); l.ReserveSince == "" && !l.BuyDate.After(today) && !spent[draw] {
			events = append(events, event{on: l.BuyDate, key: k, amount: -cost.Amount(), draw: draw})
		}
		cfs, err := domain.FuturePayments(src.pays, []domain.Lot{l}, src.sales, "1970-01-01")
		if err != nil {
			return earmarkPools{}, err
		}
		for _, cf := range cfs {
			if arrived(cf.ISIN, cf.Date) {
				events = append(events, event{on: src.markDays.Arrival(cf.ISIN, cf.Date, today), key: k, amount: cf.Amount.Amount()})
			}
		}
		for _, s := range src.sales {
			if s.LotID != l.ID {
				continue
			}
			got, err := domain.SaleProceeds(s, l.ISIN)
			if err != nil {
				return earmarkPools{}, err
			}
			events = append(events, event{on: s.SaleDate, key: k, amount: got.Amount()})
		}
	}
	for _, d := range src.termDeposits {
		if !d.Earmarked() {
			continue
		}
		k := earmarkKeyOf(d)
		if draw := (earmarkDraw{dep: d.ID}); !d.OpenDate.After(today) && !spent[draw] {
			events = append(events, event{on: d.OpenDate, key: k, amount: -d.Principal, draw: draw})
		}
		for _, t := range d.Topups {
			if draw := (earmarkDraw{dep: d.ID, topup: t.ID}); !t.Date.After(today) && !spent[draw] {
				events = append(events, event{on: t.Date, key: k, amount: -t.Amount, draw: draw})
			}
		}
		payout := func(cf domain.CashflowItem) {
			if arrived(cf.ISIN, cf.Date) {
				events = append(events, event{on: src.markDays.Arrival(cf.ISIN, cf.Date, today), key: k,
					amount: cf.Amount.Amount()})
			}
		}
		if d.ClosedDate != "" {
			for _, cf := range d.PaidBeforeClose() {
				payout(cf)
			}
			if !d.ClosedDate.After(today) {
				events = append(events, event{on: d.ClosedDate, key: k, amount: d.ClosedAmount})
			}
			continue
		}
		for _, cf := range domain.DepositSchedule(d, "1970-01-01") {
			payout(cf)
		}
	}
	sort.SliceStable(events, func(i, j int) bool {
		if events[i].on != events[j].on {
			return events[i].on < events[j].on
		}
		return events[i].amount > events[j].amount // надходження раніше за списання
	})
	out := earmarkPools{left: map[earmarkKey]int64{}, free: map[earmarkKey]int64{},
		drawn: map[earmarkDraw]int64{}, given: map[earmarkKey]int64{}, lastIn: map[earmarkKey]domain.Date{}, since: map[earmarkKey]domain.Date{}}
	for _, ev := range events {
		if ev.amount > 0 {
			out.left[ev.key] += ev.amount
			out.lastIn[ev.key] = ev.on
			continue
		}
		take := min(out.left[ev.key]-taken(ev.key, ev.on), -ev.amount)
		if take > 0 {
			out.left[ev.key] -= take
			out.drawn[ev.draw] += take
			out.given[ev.key] += take
		}
	}
	for k, v := range out.left {
		out.free[k] = max(0, v-taken(k, today))
		out.since[k] = out.lastIn[k]
		for _, m := range journal[k] {
			if m.on.After(out.since[k]) && !m.on.After(today) && taken(k, m.on) < taken(k, m.on.AddDays(-1)) {
				out.since[k] = m.on
			}
		}
	}
	return out, nil
}
