// «Дохід чекає» — скільки з виплат, що вже прийшли, ще не пішло в діло.
//
// Питання здається простим, доки не спробуєш відповісти на нього по одній
// виплаті. Купон на 80 ₴ не купує нічого: найдешевший папір коштує тисячу.
// Тож у покупку купон потрапляє змішаним із власними внесками, і питати «який
// саме купон оплатив цей папір» — те саме, що питати, яка саме крапля води в
// склянці з крана. Гроші незлічувані.
//
// Раніше на це питання відповідала людина: клікала «перевкладено» на кожній
// виплаті, вгадуючи заднім числом. Вгадування не буває систематичним, тож
// число було рівно настільки правдиве, наскільки сумлінним був клік.
//
// Тому домовляємось про правило: гроші, що пішли в діло, з'їдають НАЙСТАРІШИЙ
// дохід, що надійшов до них. Це домовленість, а не факт про конкретні гривні, —
// але вона однакова щодня й не потребує кліків. Купівля, більша за наявний дохід,
// просто вичерпує його: решту оплатили твої гроші, і це нормальний випадок, а не
// помилка. Дохід, що надійшов ПІСЛЯ, вона не з'їдає: платити наперед грошима, яких
// ще немає, не можна.
//
// ДІЛО — ЦЕ Й РЕЗЕРВ ІЗ ЦІЛЯМИ (рішення власника, 2026-12-31). Доти готівка,
// відкладена туди, доходу не закривала: вклад погасився, гроші розклали в резерв і
// ціль, а «Сьогодні» далі радило купити на них папір — тобто витратити їх удруге.
// Звідки взялось відкладене, застосунок не знає, тож дохід з'їдає БУДЬ-ЯКЕ
// поповнення, і зарплатне теж. Власник обрав це свідомо: недорахувати дохід, що
// чекає, дешевше, ніж порадити витратити вже відкладене.
//
// Стелі «скільки лежить на рахунках» немає — рахунків застосунок не веде (ревізія
// 2026-10-03).
package engine

import (
	"cmp"
	"math"
	"slices"

	"github.com/ODDsama/oddinvest/internal/domain"
)

// Що за гроші лежать у черзі.
const (
	inflowWaits = iota // виплата, про яку й питають
	inflowOlder        // виплата, що прийшла до початку проміжку
	inflowBack         // вийшло з купленого за готівку резерву, і доходом проміжку не є
	inflowTaken        // того дня забрано з резерву чи цілі
)

// idleIncome — виплати, що прийшли від дня from, і скільки з кожної ще чекає (Amount,
// у її валюті). Одна на зведення (from порожній), «Місяць» і «Рік»: доки сторінки мали
// свою, продаж і покупка одного дня гасили там одне одного, а в зведенні — ні.
//
// ПОПОВНЕННЯ — НЕТТО ЗА ДЕНЬ по резерву й цілях разом. Переклали з місця на місце, з
// резерву в ціль чи гривню на долари — назовні нічого не додалось, і дохід чекає
// далі. Різні валюти зводяться курсом того дня: за сьогоднішнім давній обмін гривні
// на долари виглядав би поповненням на всю різницю курсів. Зняття ж доходом не є.
//
// НЕ ПОПОВНЕННЯ: куплене за готівку резерву (Swap — гроші були в резерві) і
// переведений лот (Origin — виплату з'їла його власна покупка).
//
// ПОВЕРНУТЕ в резерв після ПРОДАЖУ купленого за його готівку доходу не з'їдає: своїм
// доходом та виручка й не була. Погашення такого паперу — звичайна виплата, і
// повернення з'їдає її на загальних підставах. У «Місяці» як продане — і погашене
// минулого місяця: повернене першого числа купона цього місяця не з'їдає. А що тим
// часом перевклали, те вже не повернеться, і поповнення — знову звичайне.
//
// Кожна виплата лежить у СВОЇЙ валюті: доларовий купон, покладений через тиждень у
// доларовий резерв, не чекає зовсім, хоч курс за тиждень і зрушив.
func idleIncome(moves []moneyMove, from domain.Date, day dayRates) []moneyMove {
	type inflow struct {
		moneyMove // Amount — скільки ще лежить
		kind      int
	}
	var queue []inflow
	push := func(m moneyMove, left int64, kind int) {
		m.Amount = left
		queue = append(queue, inflow{m, kind})
	}
	// eat — з'їсти найстаріше з дозволеного на v у валюті руху m; повертає, на скільки
	// не вистачило.
	eat := func(v int64, m moneyMove, of func(inflow) bool) int64 {
		for i := range queue {
			q := &queue[i]
			if v <= 0 {
				break
			}
			if q.Amount <= 0 || !of(*q) {
				continue
			}
			its, ours := day.rate(q.Currency, m.Date), day.rate(m.Currency, m.Date)
			if its <= 0 || ours <= 0 {
				continue
			}
			if have := int64(math.Round(float64(q.Amount) * its / ours)); have <= v { // у валюті m
				q.Amount, v = 0, v-have
			} else {
				q.Amount -= int64(math.Round(float64(v) * ours / its))
				v = 0
			}
		}
		return v
	}
	waits := func(q inflow) bool { return q.kind == inflowWaits }
	rest := func(q inflow) bool { return q.kind == inflowOlder || q.kind == inflowBack }

	for _, m := range idleSteps(moves) {
		switch {
		case m.Aside && m.Amount < 0:
			push(m, -m.Amount, inflowTaken)
		case m.Aside:
			v := eat(m.Amount, m, func(q inflow) bool { return q.kind == inflowTaken && q.Date == m.Date })
			v = eat(v, m, func(q inflow) bool { return q.kind == inflowBack && q.Currency == m.Currency })
			eat(eat(v, m, waits), m, rest)
		case m.Income && !m.Date.Before(from):
			push(m, -m.Amount, inflowWaits)
		case m.Amount < 0:
			if m.Income {
				push(m, -m.Amount-m.Back, inflowOlder)
			}
			push(m, m.Back, inflowBack)
		default:
			eat(eat(m.New, m, waits), m, rest)
		}
	}
	var out []moneyMove
	for _, q := range queue {
		if waits(q) && q.Amount > 0 {
			out = append(out, moneyMove{Date: q.Date, Amount: q.Amount, Currency: q.Currency})
		}
	}
	return out
}

// idleSteps — рухи для idleIncome за датою, а в межах дня спершу те, що прийшло:
// виплата того самого дня покупці вже доступна. Резерв і цілі — одним рухом на день і
// валюту.
func idleSteps(moves []moneyMove) []moneyMove {
	type pot struct {
		on  domain.Date
		cur string
	}
	aside := map[pot]int64{}
	var out []moneyMove
	for _, m := range moves {
		switch {
		case m.Swap || m.Origin != (lotOrigin{}):
		case m.Aside:
			aside[pot{m.Date, m.Currency}] += m.Amount
		default:
			out = append(out, m)
		}
	}
	for p, v := range aside {
		out = append(out, moneyMove{Date: p.on, Currency: p.cur, Amount: v, Aside: true})
	}
	slices.SortStableFunc(out, func(a, b moneyMove) int {
		return cmp.Or(cmp.Compare(a.Date, b.Date), cmp.Compare(a.Amount, b.Amount), cmp.Compare(a.Currency, b.Currency))
	})
	return out
}
