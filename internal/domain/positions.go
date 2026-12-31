package domain

import (
	"cmp"
	"slices"

	money "github.com/Rhymond/go-money"
)

// Positions — агрегація лотів у позиції по ISIN станом на дату asOf.
//
// arrived — той самий предикат, що й у NewHoldings (Arrived): погашення,
// позначене «Отримано» в сам день погашення, уже на рахунку, тож позицією
// папір бути перестає. nil — лише за датою.
func Positions(bonds map[string]Bond, payments []Payment, lots []Lot, sales []Sale, asOf Date,
	arrived func(isin string, d Date) bool) ([]Position, error) {
	type acc struct {
		qty      int64
		invested *money.Money
	}
	byISIN := map[string]*acc{}
	for _, l := range lots {
		rem := RemainingQtyNow(l, sales)
		if rem == 0 {
			continue
		}
		a, ok := byISIN[l.ISIN]
		if !ok {
			a = &acc{invested: money.New(0, l.PricePerBond.Currency().Code)}
			byISIN[l.ISIN] = a
		}
		a.qty += rem
		cost := MoneyForQty(l.PricePerBond, rem, l.ISIN)
		fee, err := Apportion(l.Fee, rem, l.Qty)
		if err != nil {
			return nil, err
		}
		if !fee.IsZero() {
			if cost, err = cost.Add(fee); err != nil {
				return nil, err
			}
		}
		sum, err := a.invested.Add(cost)
		if err != nil {
			return nil, err
		}
		a.invested = sum
	}

	out := make([]Position, 0, len(byISIN))
	for isin, a := range byISIN {
		b, ok := bonds[isin]
		if !ok {
			// Папера немає в кеші довідника — але це не привід валити
			// весь портфель. Так буває, коли папір щойно розміщений і
			// довідник ще не оновлено, або коли лот прийшов з виписки
			// раніше за оновлення НБУ. Позицію показуємо з тим, що
			// знаємо напевно: кількість і вкладені гроші. Номінал,
			// погашення й виплати лишаються порожні — саме їх ми й не
			// знаємо, і вигадувати їх було б гірше за прогалину.
			cur := a.invested.Currency().Code
			out = append(out, Position{
				ISIN:     isin,
				Currency: cur,
				Qty:      a.qty,
				Invested: a.invested,
				// Нулі, а не nil: далі ці суми складаються й конвертуються,
				// і nil там перетворився б на паніку. Нуль тут чесний —
				// номіналу ми не знаємо, тож і в підсумки він не додає.
				Nominal:    money.New(0, cur),
				NextPayAmt: money.New(0, cur),
				Unknown:    true,
			})
			continue
		}
		// Погашений папір — уже не позиція. Номінал повернувся на рахунок
		// (погашення проходить звичайною виплатою), а сам лот нікуди не
		// дівається: продажу не було, тож RemainingQtyNow і далі дає повну
		// кількість. Доки цього фільтра не було, ті самі гроші стояли і в
		// nominal_uah_eq, і в account_uah — тобто в капіталі ДВІЧІ.
		//
		// Драбина (Ladder) і YTM-мапа таких паперів не бачать уже давно;
		// тут та сама умова, і тепер вона одна на всіх.
		//
		// Порожню дату перевіряємо ОКРЕМО й навмисно: Date.Before — це
		// порівняння рядків, тож "" «раніше» за будь-яку дату. Папери, яких
		// немає в довіднику, сюди не доходять (їх забирає гілка вище), але
		// довідник може віддати запис і без дати погашення — і тоді умова
		// без цієї перевірки тихо викинула б живу позицію.
		if b.Maturity != "" && (b.Maturity.Before(asOf) ||
			(arrived != nil && arrived(isin, b.Maturity))) {
			continue
		}
		pos := Position{
			ISIN:      isin,
			Currency:  b.Nominal.Currency().Code,
			Qty:       a.qty,
			Invested:  a.invested,
			Nominal:   money.New(MinorForQty(b.Worth(asOf), a.qty, isin), b.Nominal.Currency().Code),
			Maturity:  b.Maturity,
			DaysToMat: DaysBetween(asOf, b.Maturity),
		}
		for _, p := range payments {
			// Відмічена наперед виплата вже прийшла, тож наступна — та, що за
			// нею: інакше сторінка паперу обіцяла б її ще раз, поруч із
			// «Сьогодні», де її вже немає.
			if p.ISIN != isin || p.PayDate.Before(asOf) || (arrived != nil && arrived(isin, p.PayDate)) {
				continue
			}
			if pos.NextPayDate == "" || p.PayDate.Before(pos.NextPayDate) {
				pos.NextPayDate = p.PayDate
				pos.NextPayAmt = MoneyForQty(p.PerBond, a.qty, isin)
			}
		}
		out = append(out, pos)
	}
	// ISIN — другим: з однаковим строком порядок ішов би з мапи, і рядки
	// мінялися б місцями від запиту до запиту.
	slices.SortFunc(out, func(a, b Position) int {
		return cmp.Or(cmp.Compare(a.Maturity, b.Maturity), cmp.Compare(a.ISIN, b.ISIN))
	})
	return out, nil
}
