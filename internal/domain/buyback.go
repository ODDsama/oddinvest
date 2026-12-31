// Ціна викупу паперу резерву (0078).
//
// Брокер викуповує такий папір БЕЗ СПРЕДУ: за скільки сьогодні продає, за
// стільки й бере назад. Це не «за скільки купив»: ціна щодня росте на
// накопичений купон і падає в день його виплати. Застигла ціна купівлі
// після першого ж купона завищувала б резерв рівно на нього — гроші вже
// прийшли, а папір «коштував» би, ніби ще ні.
package domain

import (
	"math"
	"slices"
	"sort"

	money "github.com/Rhymond/go-money"
)

// BuybackPrice — функція «скільки брокер дасть на дату» за BondUnit паперів.
//
// Остання відома ціна — своєї купівлі або вітрини того самого брокера
// (Lot.Quotes) — тримається на дохідності, яку вона означала. Тому в день
// купівлі це рівно сплачене, між оновленнями цін вартість не стоїть, а з
// купоном падає сама.
//
// arrived — та сама умова «надійшло», що й у гаманці: виплата, якої ще
// немає в грошах, лишається в ціні, інакше в день купона вона не стояла б
// ніде. Відмічена раніше за графік виходить із ціни днем позначки (Payment.Came),
// а куплений після того папір її вже не приносить.
//
// Функцією, а не числом: історія питає ціну на кожен день, а дохідність
// шукається перебором і потрібна раз на ціну.
//
// Графік без погашення — те саме, що без графіка: довідник інколи знає лише
// купони, і ціна з них самих сходила б до нуля разом із папером.
func BuybackPrice(l Lot, pays []Payment, arrived func(string, Date) bool) func(on Date) int64 {
	cur := l.PricePerBond.Currency().Code
	var own []Payment
	for _, p := range pays {
		if p.ISIN == l.ISIN && p.PerBond != nil && p.PerBond.Currency().Code == cur && p.PayDate.After(l.BuyDate) {
			own = append(own, p)
		}
	}
	if !slices.ContainsFunc(own, func(p Payment) bool { return p.Type == PayRedemption }) {
		own = nil
	}
	marks := append([]PriceMark{{Date: l.BuyDate, Minor: l.PricePerBond.Amount()}}, l.Quotes...)
	quoted := AsScheduled(own)
	rates := map[int]float64{}
	rate := func(i int) float64 {
		r, ok := rates[i]
		if !ok {
			with := quoted
			if i == 0 {
				with = own // куплене після приходу купона його вже не принесе
			}
			var err error
			if r, err = YTM(money.New(marks[i].Minor, cur), marks[i].Date, with, l.ISIN); err != nil {
				r = math.NaN()
			}
			rates[i] = r
		}
		return r
	}
	return func(on Date) int64 {
		if on.Before(l.BuyDate) {
			on = l.BuyDate
		}
		i := sort.Search(len(marks), func(i int) bool { return marks[i].Date.After(on) }) - 1
		r := rate(i)
		if math.IsNaN(r) {
			// Без графіка виплат дохідності немає — лишається сама ціна.
			return marks[i].Minor
		}
		var sum float64
		for _, p := range own {
			if (p.Early != "" || arrived(p.ISIN, p.PayDate)) && !p.Came().After(on) {
				continue
			}
			years := float64(max(DaysBetween(on, p.PayDate), 0)) / 365
			sum += float64(p.PerBond.Amount()) / math.Pow(1+r, years)
		}
		return int64(math.Round(sum))
	}
}
