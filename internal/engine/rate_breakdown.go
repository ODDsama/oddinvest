package engine

import (
	"context"

	money "github.com/Rhymond/go-money"

	"github.com/ODDsama/oddinvest/internal/domain"
	"github.com/ODDsama/oddinvest/internal/state"
)

// Розклад ставки — ОДНЕ місце, де реальна дохідність виводиться з
// номінальної.
//
// Доти цей ланцюжок був розписаний по дванадцятьох місцях: у кожному
// виробнику стояла пара рядків «NominalPct: x, RealPct: RealYield(...)»,
// і кожен знав свій шматок правди про те, що вже відняте, а що ні. Тепер
// виробник каже, ЩО в нього за ставка (валова, чиста, у якій валюті, з
// якої основи), а як із неї виходить реальна — вирішує ця функція.
//
// Податок тут НЕ РАХУЄТЬСЯ, а лише називається. Він уже врахований до
// виклику: вклад приходить через domain.NetRate, фонд — через
// domain.NetOfTax, ОВДП звільнені від ПДФО й військового збору взагалі.
// Рахувати його вдруге означало б завести друге означення податку — те
// саме, від чого застерігає розбір у state/capital.go.
type rateContext struct {
	deval float64
	cpi   float64
	cpiOK bool
}

// NewRateContext збирає обидві лінійки один раз на запит. Знецінення
// приходить готовим (у BuildState воно вже лежить у src.deval — одна
// точка входу, яку стереже make sources-boundary), інфляція читається
// тут, бо ряд цін ніхто інший не питає.
//
// При валюті звітності ≠ гривні другої лінійки немає: ІСЦ — про гривневі
// ціни (довід при sources.cpi). Гривневий номінал у розкладі лишається —
// він пояснює, звідки взялась реальна ставка.
func (e *Engine) NewRateContext(ctx context.Context, deval float64) rateContext {
	cpi, ok := e.inflation(ctx)
	if report, err := e.ReportCurrency(ctx); err != nil || report != money.UAH {
		ok = false
	}
	return rateContext{deval: deval, cpi: cpi, cpiOK: ok}
}

// Breakdown — gross і net у ЧАСТКАХ (0.1655), як їх рахують виробники;
// назовні йдуть відсотки, як їх показує UI.
//
// КОЖЕН КРОК — ЛИШЕ ТОЙ, ЩО СПРАВДІ БУВ, і в пунктах, які він справді зняв:
// рядки розкладу складаються від першого числа до останнього. Доти поле
// знецінення стояло завжди, самим річним темпом: під папером у доларах був
// рядок «−5,19 п.п.», хоча з його ставки не віднято нічого, а під гривневим
// 16,79 − 5,19 не давало показаних 11,03 — бо знецінення ділить, а не
// віднімає. Кроки рахуються між уже ОКРУГЛЕНИМИ сусідами, інакше сума
// рядків гуляла б на соту.
func (rc rateContext) Breakdown(gross, net float64, cur, basis string) *state.RateBreakdown {
	b := &state.RateBreakdown{
		Currency:  cur,
		GrossPct:  domain.Round2(gross * 100),
		NetPct:    domain.Round2(net * 100),
		RealFXPct: domain.Round2(RealYield(net, cur, rc.deval) * 100),
		Basis:     basis,
	}
	b.TaxPct = domain.Round2(b.GrossPct - b.NetPct)
	if cur == money.UAH {
		b.DevaluationPct, b.DevaluationPP = rc.deval, domain.Round2(b.RealFXPct-b.NetPct)
	}
	if rc.cpiOK {
		// Дохідність проти ЦІН. Для гривні це та сама дія, що RealYield, лише з
		// іншим дефлятором. Для валюти — ДВА кроки, і другий не є другим
		// відрахуванням: ставка спершу переводиться в гривневі терміни
		// знеціненням (гроші прийдуть у долар, а витрачати їх тут), і вже
		// гривневе число дефлюється цінами.
		//
		// Саме тут ІСЦ і робить те, заради чого заводився: RealYield для
		// валюти повертає ставку НЕТОРКАНОЮ, тобто вважає, що долар купівельну
		// спроможність тримає. Це припущення, і воно єдине в моделі, якого не
		// було чим перевірити. Тепер поруч стоїть вимір.
		inUAH := net
		if cur != money.UAH {
			inUAH = (1+net)*(1+rc.deval/100) - 1
			b.DevaluationPct, b.DevaluationPP = rc.deval, domain.Round2(domain.Round2(inUAH*100)-b.NetPct)
		}
		infl := rc.cpi
		real := domain.Round2(((1+inUAH)/(1+rc.cpi/100) - 1) * 100)
		b.InflationPct, b.RealCPIPct = &infl, &real
		b.InflationPP = domain.Round2(real - domain.Round2(inUAH*100))
	}
	return b
}

// DepositBreakdown — розклад ставки вкладу. Його номінальна — ефективна
// (domain.Deposit.EffectiveNetRate), тож між ставкою з договору й нею, крім
// податку, стоїть ще один крок: коли саме банк платить. Без нього весь
// залишок звався податком, і з 15,5 % під 23 % «податок» забирав 2,89 п.п.
// замість 3,56.
func (rc rateContext) DepositBreakdown(d domain.Deposit, basis string) *state.RateBreakdown {
	b := rc.Breakdown(float64(d.RateBP)/10000, d.EffectiveNetRate(), d.Currency, basis)
	b.TaxPct = domain.Round2(b.GrossPct - domain.NetRate(d.RateBP, d.CurrentTaxBP())*100)
	b.CompoundPP = domain.Round2(b.NetPct - b.GrossPct + b.TaxPct)
	return b
}
