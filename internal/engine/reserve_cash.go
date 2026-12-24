package engine

import (
	"cmp"
	"slices"

	"github.com/ODDsama/oddinvest/internal/domain"
	"github.com/ODDsama/oddinvest/internal/fx"
	"github.com/ODDsama/oddinvest/internal/state"
	money "github.com/Rhymond/go-money"
)

// reserveCash — готівка резерву за місцем і валютою (state.ReserveHolding).
type reserveCash map[reserveSpot]reserveSum

type reserveSpot struct{ bank, place, cur string }

type reserveSum struct{ native, uah int64 }

func (c reserveCash) add(bank, place string, native int64, cur string, uah int64) {
	k := reserveSpot{bank, place, cur}
	c[k] = reserveSum{c[k].native + native, c[k].uah + uah}
}

// rows — від найбільшого. Спорожніле місце не показується: воно описує
// історію, а не стан.
func (c reserveCash) rows() []state.ReserveHolding {
	out := make([]state.ReserveHolding, 0, len(c))
	for k, v := range c {
		if v.native != 0 {
			out = append(out, state.ReserveHolding{Bank: k.bank, Place: k.place, Currency: k.cur,
				Amount: state.Minor(v.native, k.cur), UAH: state.Minor(v.uah, money.UAH)})
		}
	}
	slices.SortFunc(out, func(a, b state.ReserveHolding) int {
		return cmp.Or(cmp.Compare(b.UAH.Minor(), a.UAH.Minor()), cmp.Compare(a.Bank, b.Bank),
			cmp.Compare(a.Place, b.Place), cmp.Compare(a.Currency, b.Currency))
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
