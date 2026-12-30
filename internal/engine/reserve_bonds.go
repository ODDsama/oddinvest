// Папери резерву — ОВДП, які брокер викуповує без спреду (0078).
//
// ВАРТІСТЬ — ЦІНА ВИКУПУ СЬОГОДНІ (domain.BuybackPrice), а не номінал: це
// гроші, які можна забрати сьогодні. Комісія купівлі в неї не входить: її
// брокер не повертає.
//
// РОЗДІЛЕНІ ВЖЕ НА ЧИТАННІ (loadSources), а не прапорцем у кожному циклі.
// Лоти портфеля читають два десятки місць — частки, дохідність, прогноз,
// маршрут, зарплата, поріг обміну, — і всім резерв протипоказаний: забута
// перевірка порадила б продати чи перекласти аварійні гроші. Тож src.lots —
// портфель, а хто питає про ВСІ папери (календар, журнал, XIRR), каже це
// вголос через allLots. Ліміт «в одному папері» додає їх окремо
// (state_builder.go): він міряє залежність від емітента, а не радить продати.
//
// Купони, погашення й продаж таких паперів лишаються в резерві — тим самим
// пулом, що й гроші погашеного вкладу (earmark_pool.go).
package engine

import (
	"context"
	"slices"
	"time"

	"github.com/ODDsama/oddinvest/internal/domain"
	"github.com/ODDsama/oddinvest/internal/fx"
	"github.com/ODDsama/oddinvest/internal/store"
	money "github.com/Rhymond/go-money"
)

// splitReserveLots — лоти портфеля й лоти резерву.
func splitReserveLots(lots []domain.Lot) (own, reserve []domain.Lot) {
	for _, l := range lots {
		if l.IsReserve {
			reserve = append(reserve, l)
		} else {
			own = append(own, l)
		}
	}
	return own, reserve
}

// takeReserveLots відділяє резерв від портфеля.
//
// ЛОТ, ПЕРЕВЕДЕНИЙ ПІЗНІШЕ КУПІВЛІ (0080), СТАЄ ДВОМА: портфельний «продано»
// в день переведення за ціною викупу, резервний тоді ж за неї «куплено». Далі
// обидва живуть за звичайними правилами — старі купони й продажі лишаються в
// портфелі, нові йдуть у резерв, а на межі гроші дають нуль, тож ні
// «внесено», ні XIRR від переведення не ворушаться.
//
// Портфельна половина має відʼємний id: справжній лишається в резервної, бо
// він веде до лота, який ще на руках.
func (src *sources) takeReserveLots(today domain.Date) {
	src.lotRecords, src.saleRecords = src.lots, src.sales
	src.lots, src.reserveLots = splitReserveLots(src.lots)
	if !slices.ContainsFunc(src.reserveLots, func(l domain.Lot) bool { return l.ReserveSince != "" }) {
		return
	}
	src.sales = slices.Clone(src.sales)
	arrived := domain.Arrived(src.statuses, today)
	reserve := src.reserveLots[:0]
	for _, l := range src.reserveLots {
		since := l.ReserveSince
		if since == "" {
			reserve = append(reserve, l)
			continue
		}
		past := l
		past.ID, past.IsReserve, past.ReserveSince, past.Quotes = -l.ID, false, "", nil
		src.lots = append(src.lots, past)
		qty := l.Qty
		for i := range src.sales {
			if s := &src.sales[i]; s.LotID == l.ID && !s.SaleDate.After(since) {
				s.LotID, qty = past.ID, qty-s.Qty
			}
		}
		// Виплата в день переведення належить портфелю, прийшла вона вже чи
		// ні: ціна з нею поклала б ті самі гроші ще й у резерв.
		price := domain.BuybackPrice(l, src.pays, func(isin string, d domain.Date) bool {
			return !d.After(since) || arrived(isin, d)
		}, today)(since)
		if qty <= 0 || price <= 0 {
			// На день переведення від лота нічого не лишилось: продано чи
			// погашено раніше.
			for i := range src.sales {
				if src.sales[i].LotID == l.ID {
					src.sales[i].LotID = past.ID
				}
			}
			continue
		}
		cur := l.PricePerBond.Currency().Code
		src.sales = append(src.sales, domain.Sale{LotID: past.ID, SaleDate: since, Qty: qty,
			CleanPerBond: money.New(price, cur), Accrued: money.New(0, cur)})
		l.BuyDate, l.Qty, l.PricePerBond, l.Fee = since, qty, money.New(price, cur), nil
		l.Quotes = slices.DeleteFunc(slices.Clone(l.Quotes), func(q domain.PriceMark) bool { return !q.Date.After(since) })
		reserve = append(reserve, l)
	}
	src.reserveLots = reserve
}

// allLots — і портфель, і резерв.
func (src *sources) allLots() []domain.Lot {
	return slices.Concat(src.lots, src.reserveLots)
}

// withoutReserveBonds — ті самі джерела без паперів резерву: для розрахунків,
// у яких резерв уже стоїть грошима й виплати його паперів були б другим разом.
func (src *sources) withoutReserveBonds() *sources {
	c := *src
	c.reserveLots = nil
	return &c
}

// reserveBond — папір резерву, який ще на руках.
type reserveBond struct {
	domain.LotHolding
	price, worth *money.Money
}

// reserveBonds — папери резерву на сьогодні за ціною викупу.
//
// Папір, якого немає в довіднику, теж тут: без графіка виплат діє остання
// відома ціна.
func reserveBonds(src *sources, arrived func(string, domain.Date) bool, today domain.Date) []reserveBond {
	if len(src.reserveLots) == 0 {
		return nil
	}
	hold := domain.NewHoldings(src.reserveLots, src.sales, src.bonds, nil, nil, nil, today, arrived)
	var out []reserveBond
	for _, l := range hold.Lots {
		if l.Remaining > 0 && !l.Matured {
			price := money.New(domain.BuybackPrice(l.Lot, src.pays, arrived, today)(today), l.PricePerBond.Currency().Code)
			out = append(out, reserveBond{l, price, domain.MoneyForQty(price, l.Remaining, l.ISIN)})
		}
	}
	return out
}

// reserveBondsYield — дохідність до погашення паперів резерву для зведеної.
// Вага — ціна викупу: нею вони стоять у капіталі, і база зведеної мусить із
// ним сходитись (довід при bondsPhase.YieldWeightUAH).
func reserveBondsYield(held []reserveBond, pays []domain.Payment, rates fx.Rates, deval float64) yieldMix {
	var m yieldMix
	for _, b := range held {
		y, ok := domain.WeightedYTM([]domain.YTMLot{YTMLot(b.Lot, b.Remaining)}, pays)
		u, err := fx.ToUAH(b.worth, rates)
		if ok && err == nil {
			m.add(y, RealYield(y/100, b.worth.Currency().Code, deval)*100, float64(u.Amount())/100, false, "до погашення")
		}
	}
	return m
}

// ReserveBondRow — рядок GET /api/reserve/bonds.
type ReserveBondRow struct {
	LotID  int64     `json:"lot_id"`
	ISIN   string    `json:"isin"`
	Qty    int64     `json:"qty"`
	Bought MoneyJSON `json:"bought_per_bond"`
	// Price — ціна викупу сьогодні; QuotedOn — від якої дати ціна брокера, з
	// якої вона порахована. Порожньо — від власної купівлі.
	Price    MoneyJSON `json:"price_per_bond"`
	QuotedOn string    `json:"quoted_on,omitempty"`
	Since    string    `json:"since,omitempty"` // переведено з портфеля; порожньо — куплено в резерв
	Worth    MoneyJSON `json:"worth"`
	Channel  string    `json:"channel,omitempty"`
	Maturity string    `json:"maturity,omitempty"`
	// Minor — та сама Worth мінорними: рядок позиції складає лоти паперу.
	Minor int64 `json:"-"`
}

// ReserveBonds — папери резерву для його сторінки.
func (e *Engine) ReserveBonds(ctx context.Context, now time.Time) ([]ReserveBondRow, error) {
	today := domain.NewDate(now)
	src, err := e.loadSources(ctx, today)
	if err != nil {
		return nil, err
	}
	out := []ReserveBondRow{}
	for _, b := range reserveBonds(src, domain.Arrived(src.statuses, today), today) {
		// Ціна купівлі — із запису: у переведеного лота тут стоїть ціна викупу
		// на день переведення.
		rec := src.lotRecords[slices.IndexFunc(src.lotRecords, func(l domain.Lot) bool { return l.ID == b.ID })]
		row := ReserveBondRow{LotID: b.ID, ISIN: b.ISIN, Qty: b.Remaining, Since: string(b.ReserveSince),
			Bought: UnitMoneyJSON(rec.PricePerBond, b.ISIN),
			Price:  UnitMoneyJSON(b.price, b.ISIN), Worth: ToMoneyJSON(b.worth),
			Channel: b.Channel, Maturity: string(b.Bond.Maturity), Minor: b.worth.Amount()}
		if n := len(rec.Quotes); n > 0 {
			row.QuotedOn = string(rec.Quotes[n-1].Date)
		}
		out = append(out, row)
	}
	return out, nil
}

// ReserveOfferRow — рядок GET /api/reserve/offers: папір без спреду й почім
// він сьогодні в цього брокера.
type ReserveOfferRow struct {
	ID       int64      `json:"id"`
	Broker   string     `json:"broker"`
	ISIN     string     `json:"isin"`
	Maturity string     `json:"maturity,omitempty"`
	Price    *MoneyJSON `json:"price,omitempty"` // нема — ціни цього брокера не знаємо
	PriceOn  string     `json:"price_on,omitempty"`
	YTMPct   float64    `json:"ytm_pct,omitempty"`
}

// ReserveOffers — папери, відмічені «без спреду» (0079).
func (e *Engine) ReserveOffers(ctx context.Context) ([]ReserveOfferRow, error) {
	offers, err := e.st.ListBuybackOffers(ctx)
	if err != nil || len(offers) == 0 {
		return []ReserveOfferRow{}, err
	}
	isins := make([]string, 0, len(offers))
	for _, o := range offers {
		isins = append(isins, o.ISIN)
	}
	bonds, err := e.st.BondsFor(ctx, isins)
	if err != nil {
		return nil, err
	}
	pays, err := e.st.PaymentsFor(ctx, isins)
	if err != nil {
		return nil, err
	}
	quotes, err := e.st.LatestQuotes(ctx, isins)
	if err != nil {
		return nil, err
	}
	brokers, err := e.st.ListBrokers(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]ReserveOfferRow, 0, len(offers))
	for _, o := range offers {
		row := ReserveOfferRow{ID: o.ID, Broker: o.Broker, ISIN: o.ISIN, Maturity: string(bonds[o.ISIN].Maturity)}
		b := brokers[slices.IndexFunc(brokers, func(b store.Broker) bool { return b.Name == o.Broker })]
		var best *store.Quote
		for i := range quotes {
			q := &quotes[i]
			if q.ISIN == o.ISIN && quotesBroker(q, b) && (best == nil || q.Date.After(best.Date)) {
				best = q
			}
		}
		if best != nil {
			price := UnitMoneyJSON(best.Money(), o.ISIN)
			row.Price, row.PriceOn = &price, string(best.Date)
			if y, yerr := domain.YTM(best.Money(), best.Date, pays, o.ISIN); yerr == nil {
				row.YTMPct = domain.Round2(y * 100)
			}
		}
		out = append(out, row)
	}
	return out, nil
}

// reserveBondEarned — що папери резерву заробили ГРОШИМА понад ціну
// купівлі, для історії резерву: купон, різниця продажу чи погашення з нею, а
// комісія — з мінусом. Разом із внесеним і переоцінкою (reserveBondDrift) це
// рівно вартість паперів і пулу.
//
// Відмічене наперед стоїть тут СЬОГОДНІ, а не днем позначки: так само рахує ціну
// минулих днів BuybackPrice, і купон не стоїть ні двічі, ні ніде.
func reserveBondEarned(src *sources, arrived func(string, domain.Date) bool, today domain.Date) ([]HistoryMove, error) {
	var out []HistoryMove
	add := func(on domain.Date, minor int64, cur, label string) {
		if minor != 0 {
			out = append(out, HistoryMove{day: on, Kind: moveEarned, Label: label, minor: minor, Currency: cur})
		}
	}
	for _, l := range src.reserveLots {
		cur := l.PricePerBond.Currency().Code
		if l.Fee != nil {
			add(l.BuyDate, -l.Fee.Amount(), cur, "комісія "+l.ISIN)
		}
		cfs, err := domain.FuturePayments(src.pays, []domain.Lot{l}, src.sales, "1970-01-01")
		if err != nil {
			return nil, err
		}
		for _, cf := range cfs {
			if !arrived(cf.ISIN, cf.Date) {
				continue
			}
			got := cf.Amount.Amount()
			// Лише остаточне погашення: після часткового папір ще на руках.
			if cf.Type == domain.PayRedemption && cf.Date == src.bonds[l.ISIN].Maturity {
				got -= domain.MinorForQty(l.PricePerBond.Amount(), domain.HolderQty(l, src.sales, cf.Date), l.ISIN)
			}
			add(domain.ArrivalDate(cf.Date, today), got, cf.Amount.Currency().Code, l.ISIN)
		}
		for _, s := range src.sales {
			if s.LotID != l.ID {
				continue
			}
			got, err := domain.SaleProceeds(s, l.ISIN)
			if err != nil {
				return nil, err
			}
			add(s.SaleDate, got.Amount()-domain.MinorForQty(l.PricePerBond.Amount(), s.Qty, l.ISIN), cur, "продаж "+l.ISIN)
		}
	}
	return out, nil
}

// reserveBondDrift — на скільки ціна викупу паперів, що були на руках на
// дату, відійшла від ціни їх купівлі (мінорні, за валютою).
func reserveBondDrift(src *sources, arrived func(string, domain.Date) bool, today domain.Date) func(on domain.Date) map[string]int64 {
	prices := make([]func(domain.Date) int64, len(src.reserveLots))
	for i, l := range src.reserveLots {
		prices[i] = domain.BuybackPrice(l, src.pays, arrived, today)
	}
	return func(on domain.Date) map[string]int64 {
		out := map[string]int64{}
		for i, l := range src.reserveLots {
			mat := src.bonds[l.ISIN].Maturity
			if domain.ArrivalDate(l.BuyDate, today).After(on) ||
				(mat != "" && arrived(l.ISIN, mat) && !domain.ArrivalDate(mat, today).After(on)) {
				continue
			}
			qty := l.Qty
			for _, s := range src.sales {
				if s.LotID == l.ID && !domain.ArrivalDate(s.SaleDate, today).After(on) {
					qty -= s.Qty
				}
			}
			out[l.PricePerBond.Currency().Code] += domain.MinorForQty(prices[i](on), qty, l.ISIN) -
				domain.MinorForQty(l.PricePerBond.Amount(), qty, l.ISIN)
		}
		return out
	}
}
