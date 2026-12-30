// Стаття «Курс» дайджесту «що змінилось».

package engine

import (
	"context"
	"fmt"
	"strings"

	"github.com/ODDsama/oddinvest/internal/domain"
	"github.com/ODDsama/oddinvest/internal/fx"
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
// Гривня — решта капіталу після долара й євро, разом із сертифікатами
// фондів: те саме означення, що в пораді «Що купити» й на карті грошей.
//
// Обсяг береться НИНІШНІЙ, а не той, що був на початку проміжку. Похибка в
// один бік і названа в поясненні: гроші, що зайшли всередині, порахуються
// повним рухом курсу.
//
// Сума — у гривні: у валюту звітності її, як і решту причин, переводить
// презентер сьогоднішнім курсом.
func (e *Engine) DigestFX(ctx context.Context, doc *state.Doc, from domain.Date) (float64, string, error) {
	report, err := e.ReportCurrency(ctx)
	if err != nil {
		return 0, "", err
	}
	// Гривень за одиницю валюти: на початку проміжку й тепер.
	then, now := map[string]float64{money.UAH: 1}, map[string]float64{money.UAH: 1}
	for _, cur := range fxHistoryCurrencies {
		p, err := e.st.RatePointOnOrBefore(ctx, cur, from)
		if err != nil {
			return 0, "", err
		}
		latest, err := e.st.LatestRate(ctx, cur)
		if err != nil {
			return 0, "", err
		}
		then[cur], now[cur] = fx.Major(p.RateE4), fx.Major(latest)
	}
	capital := doc.CapitalUAH.Major()
	usd, eur := capital*doc.USDSharePct/100, capital*doc.EURSharePct/100
	total, moves := 0.0, []string{}
	why := "усе лежить у валюті звітності — рухати нічого"
	for _, part := range []struct {
		cur string
		uah float64
	}{{money.UAH, capital - usd - eur}, {money.USD, usd}, {money.EUR, eur}} {
		if part.cur == report || part.uah < 0.01 {
			continue
		}
		if then[part.cur] <= 0 || then[report] <= 0 {
			why = "курсу на початок проміжку в базі немає"
			continue
		}
		was, is := then[part.cur]/then[report], now[part.cur]/now[report]
		if was == is {
			why = "курс за ці дні не змінився"
			continue
		}
		total += part.uah * (1 - was/is)
		moves = append(moves, fxMoveText(part.cur, report, was, is))
	}
	if len(moves) > 0 {
		why = strings.Join(moves, "; ") + ". Пораховано на тому, що лежить у " +
			Plural(len(moves), "цій валюті", "цих валютах", "цих валютах") +
			" зараз: гроші, які зайшли всередині проміжку, теж узято повним рухом курсу"
	}
	return domain.Round2(total), why, nil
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
