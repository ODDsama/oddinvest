package engine

import (
	"cmp"
	"slices"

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
