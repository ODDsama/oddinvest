// Зовнішні державні облігації (ОЗДП): папір номіналом 1 $.
//
// ЧОМУ ЦІНА Й КУПОН ЗБЕРІГАЮТЬСЯ НА ТИСЯЧУ ПАПЕРІВ. Купон такого паперу —
// 0,00875 $, ціна — 0,70345 $, а гроші в застосунку цілі в центах: на один
// папір 0,0225 $ стало б 0,02 $, тобто виплата занизилась би на 11 %. На
// тисячу всі ці числа — рівні центи. Кількість лишається штуками, як її
// показує брокер, а переводить одне в друге лише MoneyForQty нижче.
//
// Ознака — сам ISIN, а не колонка в базі: він приходить із кожним лотом,
// виплатою й котировкою, і розійтись із масштабом паперу не може.
package domain

import (
	"math/big"
	"sort"
	"strings"

	money "github.com/Rhymond/go-money"
)

// ExternalUnit — на скільки паперів ОЗДП зберігаються ціна, номінал і
// виплата.
const ExternalUnit = 1000

// IsExternal — чи це ОЗДП.
func IsExternal(isin string) bool {
	return strings.HasPrefix(strings.ToUpper(strings.TrimSpace(isin)), "XS")
}

// BondUnit — на скільки паперів дано ціну, номінал і виплату.
func BondUnit(isin string) int64 {
	if IsExternal(isin) {
		return ExternalUnit
	}
	return 1
}

// MinorForQty — сума на qty паперів із суми на BondUnit паперів.
func MinorForQty(per, qty int64, isin string) int64 {
	u := BondUnit(isin)
	if u == 1 {
		return per * qty
	}
	v, _ := RatToInt64HalfEven(big.NewRat(per*qty, u)) //nolint:errcheck // частка від int64 у int64 вміщається завжди
	return v
}

// MoneyForQty — те саме грошима.
func MoneyForQty(per *money.Money, qty int64, isin string) *money.Money {
	return money.New(MinorForQty(per.Amount(), qty, isin), per.Currency().Code)
}

// PriceMark — відома ціна паперу на дату, за BondUnit паперів: ОЗДП або
// паперу резерву.
type PriceMark struct {
	Date  Date
	Minor int64
	// Bought — ціна з власної купівлі, а не вписана котировка.
	Bought bool
}

// CleanMarks — брудні ціни, зведені до чистих і впорядковані за датою.
//
// Чистих, бо всі, хто питає вартість паперу, додають накопичений купон
// самі (accruedOf, PortfolioFlows, bondHistory): брудна порахувала б його
// двічі. На одну дату виграє пізніша в переліку.
func CleanMarks(isin string, dirty []PriceMark, pays []Payment) []PriceMark {
	pays = AsScheduled(pays)
	out := make([]PriceMark, 0, len(dirty))
	for _, m := range dirty {
		if acc, err := EstimateAccrued(pays, isin, m.Date); err == nil && acc != nil {
			m.Minor -= acc.Amount()
		}
		if m.Minor > 0 {
			out = append(out, m)
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Date < out[j].Date })
	return out
}

// MarkOn — остання відома ціна на дату; раніше за першу — перша. nil —
// цін немає, і папір коштує номінал (так живуть усі ОВДП).
func (b Bond) MarkOn(asOf Date) *PriceMark {
	if len(b.Marks) == 0 {
		return nil
	}
	i := sort.Search(len(b.Marks), func(i int) bool { return b.Marks[i].Date.After(asOf) })
	return &b.Marks[max(i-1, 0)]
}

// Worth — скільки коштує BondUnit паперів без накопиченого купона.
//
// ОВДП — номінал: вони торгуються біля нього. ОЗДП торгуються далеко від
// нього, і за номіналом капітал «виростав» би на знижку в день купівлі.
func (b Bond) Worth(asOf Date) int64 {
	if m := b.MarkOn(asOf); m != nil {
		return m.Minor
	}
	return b.Nominal.Amount()
}
