// Стаття «Курс» дайджесту «що змінилось».

package engine

import (
	"fmt"
	"math"
	"strings"

	"github.com/ODDsama/oddinvest/internal/domain"
	"github.com/ODDsama/oddinvest/internal/state"
	money "github.com/Rhymond/go-money"
)

// DigestFX — скільки зміни капіталу зробив сам курс, і пояснення словами.
//
// Дивиться з ВАЛЮТИ ЗВІТНОСТІ: переоцінюється все, що лежить не в ній. У
// гривневій звітності це долар і євро, у доларовій — гривня, чужа там
// нарівні з рештою, і євро через свій крос. Доти рахувалось завжди від
// гривні, і коли вона падала, доларова сторінка показувала «Курс» плюсом:
// доларова частина в доларах не заробила нічого, гривнева втратила, а
// розбіжність мовчки йшла в «Решту».
//
// ОБСЯГ — ТОЙ, ЩО БУВ НА ПОЧАТКУ: капітал was і частки валют зі знімка, яким
// проміжок відкривається. Внесене всередині рухає курс лише від СВОГО дня: у
// «Своїх грошах» воно вже стоїть тодішнім курсом (CashLog). Тоді місяць, у
// якому рухався лише курс, має «Решту» нуль, скільки б грошей у ньому не
// зайшло. Доти множився нинішній обсяг, і внесене вчора проходило рух курсу за
// весь проміжок.
//
// Гривня — решта капіталу після долара й євро, разом із сертифікатами
// фондів: те саме означення, що в пораді «Що купити» й на карті грошей.
//
// Частку євро знімки пишуть лише з 0061; відʼємна eurThen означає «тоді не
// рахували», і замість неї береться нинішня — із застереженням у поясненні.
func (l CashLog) DigestFX(from, today domain.Date, was state.Money, usdThen, eurThen, eurNow float64) (state.Money, string) {
	report, note := l.day.currency(), ""
	if eurThen < 0 {
		if eurThen = eurNow; eurNow > 0 {
			note = ". Частки євро тоді ще не записували, тож узято нинішню"
		}
	}
	total, inside := 0.0, map[string]bool{}
	for _, e := range l.Events {
		if e.Date.Before(from) || e.Date.After(today) {
			continue
		}
		since := l.day.conv(e.Native, e.Currency, today) - e.Amount
		if e.Kind != FlowOutside {
			since = -since // знак події — з боку власника
		}
		total += float64(since)
		inside[e.Currency] = true
	}
	capital := float64(was.Minor())
	usd, eur := capital*usdThen/100, capital*eurThen/100
	moves := []string{}
	why := "усе лежить у валюті звітності — рухати нічого"
	for _, part := range []struct {
		cur string
		uah float64
	}{{money.UAH, capital - usd - eur}, {money.USD, usd}, {money.EUR, eur}} {
		if part.cur == report || part.uah < 1 && !inside[part.cur] {
			continue
		}
		if !l.day.knows(part.cur, from) || !l.day.knows(report, from) {
			why = "курсу на початок проміжку в базі немає"
			continue
		}
		then := l.day.rate(part.cur, from) / l.day.rate(report, from)
		now := l.day.rate(part.cur, today) / l.day.rate(report, today)
		if then == now {
			why = "курс на початку проміжку й зараз той самий"
			continue
		}
		total += part.uah / l.day.rate(report, from) * (now/then - 1)
		moves = append(moves, fxMoveText(part.cur, report, then, now))
	}
	if len(moves) > 0 {
		why = strings.Join(moves, "; ") + ". Пораховано на тому, що лежало " +
			domain.Plural(len(moves), "в цій валюті", "в цих валютах", "в цих валютах") +
			" на початку проміжку; внесене всередині — від дня внеску" + note
	}
	return state.Minor(int64(math.Round(total)), report), why
}

// fxMoveText — рух курсу словами, з боку валюти, яка рухалась: «гривня
// подешевшала: 43,00 → 45,50 ₴ за $».
//
// Гривня котирується навиворіт, бо так її й називають: гривень за долар, а
// не 0,0233 долара за гривню. Крос двох валют — із чотирма знаками, як у
// НБУ: за день він рухається в третьому, і з двома читалось би «1,09 → 1,09».
func fxMoveText(cur, report string, was, is float64) string {
	words := map[string][3]string{
		money.UAH: {"гривня", "подорожчала", "подешевшала"},
		money.USD: {"долар", "подорожчав", "подешевшав"},
		money.EUR: {"євро", "подорожчало", "подешевшало"},
	}[cur]
	verb := words[1]
	if is < was {
		verb = words[2]
	}
	unit, per, digits := report, cur, 4
	if cur == money.UAH {
		unit, per, was, is = cur, report, 1/was, 1/is
	}
	if unit == money.UAH {
		digits = 2
	}
	return strings.ReplaceAll(fmt.Sprintf("%s %s: %.*f → %.*f %s за %s",
		words[0], verb, digits, was, digits, is, curSign(unit), curSign(per)), ".", ",")
}
