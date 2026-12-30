// Конвертація за курсом НА ДАТУ ПОДІЇ.
//
// Чому не в internal/fx. Той пакет — чиста арифметика: приймає курси,
// віддає суми, у базу не ходить. Читання сховища зламало б саме ту межу,
// яку стереже гейт fx-boundary у Makefile, і наступний запит до бази
// поруч виглядав би вже нормально. Тому шар «звідки взялись курси» живе
// тут, у api, а сама конвертація й далі йде через fx.ToUAH.
//
// Навіщо взагалі. /api/tax переводив УСІ події одним сьогоднішнім курсом.
// На портфелі, де долар купували по 27, а дивись на нього по 44, це не
// похибка округлення: податок за 2022 рік виходив у півтора раза більшим,
// ніж його реально сплатили. Історія курсів у базі була весь цей час.

package engine

import (
	"cmp"
	"context"
	"fmt"
	"math"
	"sort"

	money "github.com/Rhymond/go-money"

	"github.com/ODDsama/oddinvest/internal/domain"
	"github.com/ODDsama/oddinvest/internal/fx"
	"github.com/ODDsama/oddinvest/internal/store"
)

// asOfRates — курси на потрібні дати, з памʼяттю про те, наскільки вони
// відстали від самої події.
//
// Вартість запитів: один на кожну ПАРУ (валюта, унікальна дата), а не на
// подію. Річний звіт із двох сотень купонів по кількох датах виплат
// робить одиниці запитів, а не двісті. Сказано вголос, бо наступний
// читач інакше замінить це на повне вичитування fx_rates «щоб швидше».
type asOfRates struct {
	st    *store.Store
	cache map[string]int64 // "USD|2026-07-15" → курс ×10⁴

	// latestOn — день, чий курс — найновіший відомий, а не офіційний: те
	// саме «сьогодні», що в документі (quotesSince). Ставлять його ті, хто
	// порівнює себе з капіталом документа, — зведений результат і суперники.
	// Порожньо у податку й CSV: декларація хоче курс НБУ на дату події.
	latestOn domain.Date

	// maxLag — найбільше відставання курсу від дати події, у днях.
	// missing — скільки подій лишились без курсу взагалі.
	//
	// Обидва накопичуються, а не ховаються: помісячний бекфіл означає, що
	// подія 2019 року може відставати днів на тридцять, і чесна відповідь
	// — назвати це число, а не робити вигляд, що конвертація точна.
	maxLag  int
	missing int
}

func NewAsOfRates(st *store.Store) *asOfRates {
	return &asOfRates{st: st, cache: map[string]int64{}}
}

// rate — курс валюти до гривні на вказану дату (×10⁴). Нуль означає, що
// точки на цю дату чи раніше немає взагалі.
//
// Гривню сюди не подають: uah() відсікає її раніше. Так і задумано —
// масштаб курсу (×10⁴) не має витікати за межі internal/fx, і саме це
// стереже гейт fx-boundary.
func (a *asOfRates) Rate(ctx context.Context, code string, on domain.Date) (int64, error) {
	key := code + "|" + string(on)
	if r, ok := a.cache[key]; ok {
		return r, nil
	}
	var p store.RatePoint
	var err error
	if on == a.latestOn {
		p, err = a.st.NewestRate(ctx, code)
	} else {
		p, err = a.st.RatePointOnOrBefore(ctx, code, on)
	}
	if err != nil {
		return 0, err
	}
	if p.RateE4 > 0 && p.Date != "" {
		if lag := domain.DaysBetween(p.Date, on); lag > a.maxLag {
			a.maxLag = lag
		}
	}
	a.cache[key] = p.RateE4
	return p.RateE4, nil
}

// uah — сума в гривнях за курсом НА ДАТУ ПОДІЇ.
//
// Нуль і лічильник missing замість помилки: одна подія без курсу не
// привід не показати звіт цілком. Скільки їх було — видно в note.
func (a *asOfRates) UAH(ctx context.Context, m *money.Money, on domain.Date) (int64, error) {
	if m == nil {
		return 0, nil
	}
	code := m.Currency().Code
	if code == money.UAH {
		return m.Amount(), nil
	}
	r, err := a.Rate(ctx, code, on)
	if err != nil {
		return 0, err
	}
	if r <= 0 {
		a.missing++
		return 0, nil
	}
	u, cerr := fx.ToUAH(m, fx.Rates{code: r})
	if cerr != nil {
		a.missing++
		return 0, nil
	}
	return u.Amount(), nil
}

// in — сума у ВАЛЮТІ ЗВІТНОСТІ за курсом НА ДАТУ ПОДІЇ: гривня — через uah,
// далі з гривні у code за курсом того самого дня. Для code == UAH це рівно
// uah; для потоку вже в code — сама сума. Пропущений курс рахується так
// само, як в uah: нуль і missing, а не помилка.
func (a *asOfRates) in(ctx context.Context, m *money.Money, code string, on domain.Date) (int64, error) {
	if m == nil {
		return 0, nil
	}
	if m.Currency().Code == code {
		return m.Amount(), nil
	}
	u, err := a.UAH(ctx, m, on)
	if err != nil || code == money.UAH {
		return u, err
	}
	r, err := a.Rate(ctx, code, on)
	if err != nil {
		return 0, err
	}
	if r <= 0 {
		a.missing++
		return 0, nil
	}
	out, cerr := fx.FromUAH(money.New(u, money.UAH), code, fx.Rates{code: r})
	if cerr != nil {
		a.missing++
		return 0, nil
	}
	return out.Amount(), nil
}

// dayRates — курси всіх валют по днях і валюта, у якій їх читає людина.
//
// ОДНЕ ПРАВИЛО НА ВСІ РУХИ: рух — курсом НБУ СВОГО дня, рух у валюті
// звітності — як є, не ганяючи через гривню. Ним живуть «Рух грошей»,
// «Місяць», «Рік», плитка «Цей місяць», «Що змінилось», «Як росте», «Машина
// часу» та історія позицій. Доти перші пʼять брали сьогоднішній курс, а
// показували ще й через курс кінця місяця: папір, куплений рівно за
// 780,00 $, стояв у «Місяці» як 789,67 $, і «внесено» розходилось із
// «Машиною часу».
//
// Читається одним запитом на валюту: днів в історії сотні, і запит на день
// був би сотнями запитів (той самий довід, що в презентера). asOfRates вище
// лишається податку й XIRR: там пропущений курс — привід попередити чи
// промовчати, а тут день до першої відомої точки бере найдавнішу відому.
// Випавши, внесок лишив би по собі вартість без внеску, тобто вигаданий
// заробіток. Валюта без жодного курсу випадає цілком — і рухи, і вартість.
//
// Нульове значення знає лише гривню.
type dayRates struct {
	report string
	books  map[string]*presenter
}

func (e *Engine) loadDayRates(ctx context.Context, report string, today domain.Date) (dayRates, error) {
	d := dayRates{report: report, books: map[string]*presenter{}}
	for _, cur := range fxHistoryCurrencies {
		q, err := e.quotesSince(ctx, cur, "", today)
		if err != nil {
			return d, err
		}
		sort.SliceStable(q, func(i, j int) bool { return q[i].On < q[j].On })
		d.books[cur] = &presenter{quotes: q}
	}
	return d, nil
}

// currency — валюта, у яку переводить conv.
func (d dayRates) currency() string { return cmp.Or(d.report, money.UAH) }

// rate — гривень за одиницю валюти того дня.
func (d dayRates) rate(cur string, on domain.Date) float64 {
	if cur == money.UAH {
		return 1
	}
	b := d.books[cur]
	if b == nil || len(b.quotes) == 0 {
		return 0
	}
	if v, ok := b.At(on); ok {
		return v
	}
	return b.quotes[0].V
}

// knows — чи є курс на цей день справді, а не лише пізніший (див. rate).
func (d dayRates) knows(cur string, on domain.Date) bool {
	if cur == money.UAH {
		return true
	}
	b := d.books[cur]
	if b == nil {
		return false
	}
	_, ok := b.At(on)
	return ok
}

// conv — мінорні одиниці валюти cur у валюту звітності курсом дня.
func (d dayRates) conv(minor int64, cur string, on domain.Date) int64 {
	report := d.currency()
	if cur == report {
		return minor
	}
	to := d.rate(report, on)
	if to <= 0 {
		return 0
	}
	return int64(math.Round(float64(minor) * d.rate(cur, on) / to))
}

// booked — складене в conv гривнею документа, СЬОГОДНІШНІМ курсом. Ним же
// презентер переведе суму назад, тож у валюті звітності вона лишиться такою,
// якою склалась. У гривневій звітності переводити нічого.
func (d dayRates) booked(minor int64, rates fx.Rates) *money.Money {
	u, err := fx.ToUAH(money.New(minor, d.currency()), rates)
	if err != nil {
		return money.New(0, money.UAH)
	}
	return u
}

// note — те, що треба сказати читачеві про якість конвертації.
//
// Форма навмисно та сама, що й у handleBenchmark: там уже вирішено, як
// цей застосунок говорить про пропущені курси, і другий спосіб сказати
// те саме читався б як інша за природою проблема.
func (a *asOfRates) Note() string {
	if a.missing == 0 {
		return ""
	}
	return fmt.Sprintf("%d %s без курсу на свою дату — не враховано",
		a.missing, domain.Plural(a.missing, "рух", "рухи", "рухів"))
}
