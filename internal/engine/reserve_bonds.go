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
// вголос через allLots.
//
// Купони, погашення й продаж таких паперів лишаються в резерві — тим самим
// пулом, що й гроші погашеного вкладу (earmark_pool.go).
package engine

import (
	"context"
	"slices"
	"time"

	"github.com/ODDsama/oddinvest/internal/domain"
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
	Worth    MoneyJSON `json:"worth"`
	Channel  string    `json:"channel,omitempty"`
	Maturity string    `json:"maturity,omitempty"`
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
		row := ReserveBondRow{LotID: b.ID, ISIN: b.ISIN, Qty: b.Remaining, Bought: UnitMoneyJSON(b.PricePerBond, b.ISIN),
			Price: UnitMoneyJSON(b.price, b.ISIN), Worth: ToMoneyJSON(b.worth),
			Channel: b.Channel, Maturity: string(b.Bond.Maturity)}
		if n := len(b.Quotes); n > 0 {
			row.QuotedOn = string(b.Quotes[n-1].Date)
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
