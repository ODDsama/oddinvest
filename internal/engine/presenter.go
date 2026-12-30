// Презентер — валюта звітності на виході.
//
// Документ і відповіді обробників будуються в гривні (у ній облік), а
// показуються у валюті з settings.report_currency. Сам переклад робить
// internal/present за типом state.Money; тут — те, чого той пакет не знає:
// звідки валюта, звідки курси й що казати, коли курсу немає.
//
// ТРИ МІСЦЯ ЗАСТОСУВАННЯ, І САМЕ ТРИ: /api/summary, публікація в MQTT
// (jobs.Runner.PublishState через PresentDoc) і обробники з власними
// відповідями. Добовий знімок презентера не бачить — він читає сирий
// документ, і саме так гривня в базі лишається гривнею (довід у шапці
// internal/present).
//
// КУРСИ — ОДНИМ ЧИТАННЯМ на запит: уся історія валюти звітності
// (помісячно 10 років бекфілу плюс щодня відколи працює демон — сотні
// точок), відсортована раз, далі бінарний пошук на кожну дату. Не
// asOfRates: той робить запит на кожну унікальну дату, а тут дат стільки,
// скільки рядків у знімках.
package engine

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/ODDsama/oddinvest/internal/domain"
	"github.com/ODDsama/oddinvest/internal/fx"
	"github.com/ODDsama/oddinvest/internal/present"
	"github.com/ODDsama/oddinvest/internal/state"
	money "github.com/Rhymond/go-money"
)

const ReportCurrencyKey = "report_currency"

// ReportCurrency — ЕФЕКТИВНА валюта звітності: та, що в налаштуваннях, або
// гривня, коли курсу для неї ще немає. Одне означення на всіх: презентер
// перекладає числа, будівник за тим самим кодом вибирає лінійку
// (state_sources.go) — і розійтись їм нема де.
func (e *Engine) ReportCurrency(ctx context.Context) (string, error) {
	raw, err := e.st.GetSetting(ctx, ReportCurrencyKey)
	if err != nil {
		return "", err
	}
	report := strings.TrimSpace(raw)
	if report == "" || report == money.UAH {
		return money.UAH, nil
	}
	e4, err := e.st.LatestRate(ctx, report)
	if err != nil {
		return "", err
	}
	if e4 <= 0 {
		return money.UAH, nil
	}
	return report, nil
}

type presenter struct {
	// report — ЕФЕКТИВНА валюта: та, що просили, або гривня, коли курсу на
	// сьогодні ще немає; note тоді каже чому.
	report string
	note   string
	quotes domain.Quotes // за датою, зростає
	today  domain.Date
}

// presenter — валюта з налаштувань і курси з бази, один раз на запит.
func (e *Engine) Presenter(ctx context.Context, today domain.Date) (*presenter, error) {
	raw, err := e.st.GetSetting(ctx, ReportCurrencyKey)
	if err != nil {
		return nil, err
	}
	return e.presenterIn(ctx, strings.TrimSpace(raw), today)
}

// presenterIn — те саме, коли валюту вже прочитано.
func (e *Engine) presenterIn(ctx context.Context, report string, today domain.Date) (*presenter, error) {
	p := &presenter{report: money.UAH, today: today}
	if report == "" || report == money.UAH {
		return p, nil
	}
	q, err := e.quotesSince(ctx, report, "", today)
	if err != nil {
		return nil, err
	}
	sort.SliceStable(q, func(i, j int) bool { return q[i].On < q[j].On })
	p.quotes = q
	if _, ok := p.At(p.today); !ok {
		// Свіжа база до першого оновлення НБУ. Не помилка й не нулі: людина
		// попросила долар, а показати його нема чим — сказати це прямо й
		// лишитись у гривні, поки курс не приїде.
		p.note = fmt.Sprintf("курсу НБУ для %s ще немає — показано в гривні", report)
		return p, nil
	}
	p.report = report
	return p, nil
}

// At — курс на дату: остання точка НЕ ПІЗНІША за неї (та сама умова, що в
// domain.Quotes.AsOf, лише без сортування на кожен виклик).
func (p *presenter) At(on domain.Date) (float64, bool) {
	i := sort.Search(len(p.quotes), func(i int) bool { return p.quotes[i].On > on })
	if i == 0 {
		return 0, false
	}
	return p.quotes[i-1].V, true
}

func (p *presenter) apply(v any) error {
	return present.Apply(v, present.Opts{Book: money.UAH, Report: p.report, Rates: p, Today: p.today})
}

// doc — документ стану: переклад плюс примітка, чому валюта не та.
func (p *presenter) Doc(d *state.Doc) error {
	if err := p.apply(d); err != nil {
		return err
	}
	d.CurrencyNote = p.note
	return nil
}

// Present — обробникам: перекласти відповідь перед writeJSON.
func (e *Engine) Present(ctx context.Context, v any) error {
	return e.PresentAtRates(ctx, v, nil)
}

// PresentLog — те саме для відповіді, у якій стоять суми журналу грошей: вони
// вже у валюті звітності (CashLog), тож решту перекладають у НЕЇ, а не в ту, що
// в налаштуваннях зараз. Перемкни валюту між двома читаннями — і в одній
// відповіді лежали б гривні поруч із доларами.
func (e *Engine) PresentLog(ctx context.Context, v any, log CashLog) error {
	return e.PresentIn(ctx, v, log.day.currency())
}

// PresentIn — те саме, коли відомо лише код валюти, у якій уже стоїть частина
// сум: «План проти факту» в GET /api/plan, «внесено» в GET /api/snapshots.
func (e *Engine) PresentIn(ctx context.Context, v any, report string) error {
	p, err := e.presenterIn(ctx, report, domain.NewDate(time.Now()))
	if err != nil {
		return err
	}
	return p.apply(v)
}

// PresentAtRates — те саме для документа, зібраного за ІНШИМИ курсами
// (HypoRates, валютний шок): «сьогодні» в ньому перекладається курсом
// гіпотези, а минулі дати — своїми, бо вони вже сталися.
//
// Без цього знак відповіді перевертався. Гривень у такому документі вже
// більше — валютна частина подорожчала разом із курсом, — а ділились вони
// на сьогоднішній дешевий долар, і падіння гривні показувалось приростом
// капіталу.
func (e *Engine) PresentAtRates(ctx context.Context, v any, rates fx.Rates) error {
	p, err := e.Presenter(ctx, domain.NewDate(time.Now()))
	if err != nil {
		return err
	}
	// Дописана в кінець: пізніших за сьогодні точок у ряді немає
	// (quotesSince), а з двох рівних дат At бере останню.
	if e4 := rates[p.report]; e4 > 0 {
		p.quotes = append(p.quotes, domain.Quote{On: p.today, V: fx.Major(e4)})
	}
	if d, ok := v.(*state.Doc); ok {
		return p.Doc(d)
	}
	return p.apply(v)
}

// quotesSince — історія курсу валюти одним читанням, у мажорних одиницях.
//
// Точка ПЕРЕД початком потрібна окремо: історія курсів помісячна, і без
// неї ряд мовчав би на всіх днях до першого числа наступного місяця.
// Порожній from — уся історія.
//
// КУРС «СЬОГОДНІ» — НАЙНОВІША ВІДОМА ТОЧКА, і правило стоїть тут, бо звідси
// ряд беруть усі: презентер, криві й суперники. НБУ вдень публікує курс на
// наступний день, і саме його документ віддає в rates (LatestRate) та рахує
// ним капітал. Тож точка, датована пізніше за сьогодні, стає сьогоднішньою.
// Доти це правило діяло лише для сум без власної дати: рядок, датований
// сьогодні, брав офіційний курс дня, і той самий капітал стояв у шапці
// одним числом, а в кінці «Як росте» — іншим.
func (e *Engine) quotesSince(ctx context.Context, code string, from, today domain.Date) (domain.Quotes, error) {
	pts, err := e.st.RatesSince(ctx, code, from)
	if err != nil {
		return nil, err
	}
	if from != "" {
		if p, err := e.st.RatePointOnOrBefore(ctx, code, from); err == nil && p.RateE4 > 0 {
			pts = append(pts, p)
		}
	}
	q := make(domain.Quotes, 0, len(pts))
	for _, p := range pts {
		q = append(q, domain.Quote{On: min(p.Date, today), V: fx.Major(p.RateE4)})
	}
	return q, nil
}
