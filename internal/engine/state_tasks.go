// Черга «що робити»: усе, що чекає рішення, одним впорядкованим списком.
//
// ЧОМУ ЦЕ ОКРЕМА ФАЗА, А НЕ ЧАСТИНА BuildState
//
// Задачі потребують ПОРАД реінвесту, а поради рахуються за готовим
// документом (ReinvestSuggestions приймає *state.Doc). Покласти їх усередину
// BuildStateWith означало б замкнути це в кільце — і, що дорожче, ганяти
// SearchBonds на п'ять тисяч паперів на КОЖНОМУ POST /api/whatif, де черга
// не потрібна взагалі.
//
// Тому черга — обгортка над готовим документом, і кличуть її рівно два
// шляхи: GET /api/summary і публікація в MQTT. Решта (whatif, план,
// cashflow, xirr) лишається на голому BuildState.
//
// ЧОМУ ПРОЗА ТУТ, А НЕ В UI
//
// Споживачів двоє — веб і Home Assistant, — і формулювання мусить бути
// одне. Прецедент поруч: suggestion.Reason теж складається тут, українською
// й з числами всередині.
//
// Адрес тут немає: Action — семантичне дієслово, а куди воно веде, вирішує
// той, хто показує. Див. коментар до state.Task.

package engine

import (
	"cmp"
	"context"
	"fmt"
	"maps"
	"math"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/ODDsama/oddinvest/internal/domain"
	"github.com/ODDsama/oddinvest/internal/fx"
	"github.com/ODDsama/oddinvest/internal/state"
	"github.com/ODDsama/oddinvest/internal/store"

	money "github.com/Rhymond/go-money"
)

// Ступені терміновості. Це ЧАС, а не важливість — див. state.Task.Sev.
const (
	sevNow   = "now"
	sevSoon  = "soon"
	sevWatch = "watch"
)

// Семантичні дії — СТАЛІ ТОКЕНИ, а не підписи кнопок.
//
// Спокуса покласти сюди готове «Записати покупку» велика: рядок одразу
// показуваний, і перекладати нічого не треба. Але тоді веб маршрутизував
// би ПО ПРОЗІ — і перше ж переформулювання підпису тихо ламало б
// посилання, не зачепивши жодного тесту. Токен переживає редактуру.
//
// Підпис кнопки лишається за тим, хто показує: у вебі він поруч із
// маршрутом (одна мапа замість двох), у Home Assistant кнопки немає
// взагалі — там задачу читають, а не натискають.
const (
	actRecordBuy    = "record-buy"
	actTopUpDeposit = "top-up-deposit"
	// actOpenDeposit веде до форми НОВОГО вкладу. Перевкласти вклад резерву
	// чи цілі — саме це, а не рух резерву: гроші погашеного вкладу
	// застосунок уже рахує (earmark_pool.go), новий вклад бере їх сам, а рух
	// на ту саму суму порахував би їх удруге.
	actOpenDeposit   = "open-deposit"
	actFillReserve   = "fill-reserve"
	actRecordNPF     = "record-npf"
	actConfirmPay    = "confirm-payment"
	actRecordReceipt = "record-receipt"
	actReviewLimits  = "review-limits"
	// actReviewRebalance веде в «Портфель → Структура»: картка валютного
	// ребалансування живе лише там (з головної її прибрано), а черга
	// кличе туди, коли відхилення можна виправити бодай одним квитком.
	actReviewRebalance = "review-rebalance"
	actSeeSuggest      = "see-suggestions"
	actReviewDeposit   = "review-deposit"
	actHowToFund       = "how-to-fund"
	// actMarkFundPrice веде до форми ціни сертифіката на сторінці фонду. Доти
	// задача «ціну не позначали» кнопки не мала, а форма лежала згорнутою в
	// довідниках, де її не шукають.
	actMarkFundPrice = "mark-fund-price"
	actConfirmRoute  = "confirm-route"
	actFillGoal      = "fill-goal"
	// actPayPlanned веде до списку планових витрат: рішення там подвійне —
	// «сплатив» або «переніс», — і кнопка, що робить лише перше, змусила б
	// брехати того, хто вибрав друге.
	actPayPlanned = "pay-planned"
	// actPayCard веде до форми звірки картки: у неї два числа з додатка
	// банку, і саме вони роблять пороги правдою. Окремої дії «сплати борг»
	// немає: жодна задача її не ставила, і токен жив лише в схемі.
	actPayCard = "pay-card"
	// actRefreshNBU веде туди, де довідник і курс оновлюють руками. У Home
	// Assistant на це є власна кнопка, а в черзі задача доти лише повідомляла.
	actRefreshNBU = "refresh-nbu"
)

// taskSoonDays — вікно «скоро». Одне число на всі дати навмисно: вклад, що
// гаситься через три тижні, і вікно фонду, що закривається через три тижні,
// вимагають рішення однаково скоро.
const taskSoonDays = 30

// fxStaleDays — з якого віку курс НБУ вважається застарілим. Чотири дні, а
// не два: курс пʼятниці законно діє до понеділка, а перед святами НБУ
// встановлює його на кілька днів уперед.
const fxStaleDays = 4

// backupStaleDays — з якого віку дамп вважається пропущеним. Два дні, а не
// один: прогін о 06:10, і вчорашня дата до ранку — норма.
const backupStaleDays = 2

// taskPastDays — як глибоко назад шукаємо невідмічені виплати.
//
// Не «від початку часів»: питання задачі — «гроші мали надійти, підтверди»,
// а виплата піврічної давнини без відмітки це вже не задача, а прогалина в
// журналі, і черга задач — не те місце, де її виправляють. Обмежене вікно
// заразом тримає ціну фази постійною: історія росте, робота — ні.
const taskPastDays = 90

// receiptPrevDays — скільки днів нового місяця питаємо ще й про попередній.
// Десять: зарплату кінця місяця відмічають, коли сідають за план наступного,
// а далі минулий місяць — уже історія, і черзі задач вона не до речі.
const receiptPrevDays = 10

// nbuStaleDays — після скількох днів мовчання довідник вважаємо несвіжим.
// Те саме число, що показував веб, коли ця перевірка жила в ньому.
const nbuStaleDays = 3

// uahText — гроші українською для ПРОЗИ, а не для таблиці: «1 234,56 ₴».
//
// Своя, бо x/text у залежностях немає, а тягнути його заради одного
// формату — обмін не на користь: тут потрібен рівно один вигляд, з
// нерозривними пробілами між групами.
//
// СИРА гривня. У тексті задач, порад і віх її НЕ кличуть напряму — там
// стоїть moneyText (нижче), який знає валюту звітності; напряму вона
// потрібна лише там, де гривня за законом (податковий CSV) і самому
// moneyText.
func uahText(v float64) string {
	neg := v < 0
	if neg {
		v = -v
	}
	whole := int64(v)
	cents := int64(math.Round((v - float64(whole)) * 100))
	if cents == 100 { // округлення вгору перекинуло копійки в гривню
		whole++
		cents = 0
	}
	digits := fmt.Sprintf("%d", whole)
	var b strings.Builder
	for i, r := range digits {
		if i > 0 && (len(digits)-i)%3 == 0 {
			b.WriteString(" ")
		}
		b.WriteRune(r)
	}
	sign := ""
	if neg {
		sign = "−"
	}
	return fmt.Sprintf("%s%s,%02d ₴", sign, b.String(), cents)
}

// curText — те саме в довільній валюті, символом.
func curText(v float64, code string) string {
	return strings.Replace(uahText(v), "₴", curSign(code), 1)
}

// MoneyText — сума у власній валюті прозою: «1 234,56 ₴». Для тексту, що
// відповідає на щойно введене: там людина чекає своє число, а не перекладене у
// валюту звітності.
func MoneyText(m *money.Money) string {
	return curText(float64(m.Amount())/100, m.Currency().Code)
}

// curSign — знак валюти, а без знака — її код.
func curSign(code string) string {
	return cmp.Or(map[string]string{"UAH": "₴", "USD": "$", "EUR": "€"}[code], code)
}

// moneyText — гроші в ПРОЗІ у валюті звітності: «Принести 12 000 ₴» стає
// «Принести 290,11 $», коли документ доларовий.
//
// Числа документа перекладає презентер (internal/present) за типом
// state.Money; проза — рядок, і презентер її не бачить. Тому текст
// пишеться одразу в валюті звітності, тим самим кодом і тим самим курсом,
// що бере презентер: код — settings.report_currency, курс — doc.Rates на
// сьогодні. Обидва вже лежать у документі, тож форматер будується з нього
// де завгодно, і жодного параметра через десять сигнатур тягнути не треба.
// Без курсу — гривня, як і в презентера (ReportCurrency).
//
// Гривневий і доларовий рядки ніколи не стоять в одному документі: обидва
// шари читають одне джерело, і розійтись їм нема де. Виняток один і свідомий —
// сума, яку треба сплатити: там обидві поруч (debtMoney).
type moneyText struct {
	code string
	rate float64 // гривень за одиницю code; 1 для гривні
}

func moneyTextOf(doc *state.Doc) moneyText {
	code := ""
	if doc != nil && doc.Settings != nil {
		code = doc.Settings.ReportCurrency
	}
	if code == "" || code == money.UAH || doc.Rates[code] <= 0 {
		return moneyText{code: money.UAH, rate: 1}
	}
	return moneyText{code: code, rate: doc.Rates[code]}
}

// uah — гривнева сума прозою у валюті звітності.
func (t moneyText) uah(v float64) string {
	if t.code == money.UAH || t.rate <= 0 {
		return uahText(v)
	}
	return curText(state.Major(v, money.UAH).In(t.code, t.rate).Major(), t.code)
}

// cur — сума в названій валюті: гривня — як uah, решта — як є (натуральні
// суми презентер теж не чіпає).
func (t moneyText) cur(v float64, code string) string {
	if code == money.UAH {
		return t.uah(v)
	}
	return curText(v, code)
}

// money — те саме для суми з домену. Замість money.Display(): той пише
// «18,400.00 UAH», і одне таке місце серед «18 400,00 ₴» читалось би як
// чужий екран, а гривню він ще й лишав би гривнею в доларовому документі.
func (t moneyText) money(m *money.Money) string {
	if m == nil {
		return ""
	}
	return t.cur(float64(m.Amount())/100, m.Currency().Code)
}

// moneyTextOfSrc — той самий форматер із джерел, де документа ще немає
// (routeIncome): код — src.report, курс — src.rates, тобто рівно ті два
// значення, з яких потім складуться settings.report_currency і doc.Rates.
func moneyTextOfSrc(src *sources) moneyText {
	if src == nil || src.report == "" || src.report == money.UAH || src.rates[src.report] <= 0 {
		return moneyText{code: money.UAH, rate: 1}
	}
	return moneyText{code: src.report, rate: float64(src.rates[src.report]) / 1e4}
}

var monthsGen = [...]string{"січня", "лютого", "березня", "квітня", "травня",
	"червня", "липня", "серпня", "вересня", "жовтня", "листопада", "грудня"}

// dayMonth — «10 вересня». Рік свідомо опущений: усе, про що говорить
// черга, лежить у межах кількох місяців, і рік у кожному рядку був би шумом.
func dayMonth(d domain.Date) string {
	t, err := time.Parse("2006-01-02", string(d))
	if err != nil {
		return string(d)
	}
	return fmt.Sprintf("%d %s", t.Day(), monthsGen[int(t.Month())-1])
}

// dayMonthYear — «31 березня 2027»: для дат, до яких може бути не один рік.
func dayMonthYear(iso string) string {
	d := domain.Date(iso)
	if !d.Valid() {
		return iso
	}
	return fmt.Sprintf("%s %d", dayMonth(d), d.Year())
}

// daysBetween — як domain.DaysBetween, але нуль для порожньої чи зіпсованої
// дати: задача «давно не було» не мусить спрацьовувати на відсутності даних
// (курсів ще не тягли, бекапу ще не було).
func daysBetween(from, to domain.Date) int {
	a, err1 := time.Parse("2006-01-02", string(from))
	b, err2 := time.Parse("2006-01-02", string(to))
	if err1 != nil || err2 != nil {
		return 0
	}
	return int(b.Sub(a).Hours() / 24)
}

// BuildStateTasked — документ стану разом із чергою задач.
//
// Помилка збірки порад чергу ГАСИТЬ, а не документ: стан портфеля цінний
// сам по собі, і віддати порожню чергу замість п'ятисотки — єдина розумна
// поведінка, коли впав саме помічник.
func (e *Engine) BuildStateTasked(ctx context.Context, now time.Time) (*state.Doc, error) {
	doc, err := e.BuildState(ctx, now)
	if err != nil {
		return nil, err
	}
	sug, serr := e.ReinvestSuggestions(ctx, now, doc)
	if serr != nil {
		e.log.Warn("поради для черги задач не зібрались", "err", serr)
		sug = nil
	}
	src, serr := e.loadSources(ctx, domain.NewDate(now))
	if serr != nil {
		e.log.Warn("джерела для черги задач не зібрались", "err", serr)
		return doc, nil
	}
	doc.Tasks = buildTasks(doc, sug, src, domain.NewDate(now))
	return doc, nil
}

// buildTasks — сама черга. Чиста функція над готовими даними: жодного
// запиту, тож її поведінку читають згори вниз.
func buildTasks(doc *state.Doc, sug []suggestion, src *sources, today domain.Date) []state.Task {
	var out []state.Task
	add := func(t state.Task) { out = append(out, t) }
	mt := moneyTextOf(doc)

	// ---------- порожній портфель ----------
	// Витісняє всі інші: доки портфеля немає, решта черги або порожня за
	// побудовою, або радить те, чого ще не існує.
	if !hasPortfolio(doc) {
		return []state.Task{{
			ID: "start", Sev: sevNow, Rank: 0, Kind: "bond",
			Title:  "Почни з першої покупки",
			Why:    "Додай папір — і застосунок почне вести драбину, календар і проєкції.",
			Action: actRecordBuy,
		}}
	}

	// ---------- картка: платіж до розрахункової дати ----------
	//
	// РАНГ 1, вище за все, і це єдина задача застосунку, чия ціна лежить
	// ПОЗА грошима. Пропущений платіж коштує штрафу, підвищеної ставки на
	// весь борг і запису в кредитній історії, який не виправляється
	// доплатою. Решта черги — про вигоду, ця — про шкоду.
	//
	// Два пороги в одному рядку, бо помилки дві й вони різні за ціною
	// (довід — у шапці domain/debt.go).
	for _, c := range cardTasks(src, doc, today) {
		add(c)
	}

	// ---------- резерв ----------
	// Першим не тому, що найважливіший, а тому, що на це вже спирається сам
	// помічник: гроші, які підуть у резерв, не мають брати участі в покупці.
	if r := doc.Reserve; r != nil && r.FillNowUAH.Major() > 0 {
		// Чому саме стільки — стеля чи сам розрив. Мовчати про це не можна:
		// сума без причини читається як вимога, а не як стеля, яку людина
		// сама собі поставила.
		why := fmt.Sprintf("Стеля, яку ти сам поставив: до цілі ще %s, "+
			"решта грошей лишається на папери.", mt.uah(r.GapUAH.Major()))
		if r.FillNowUAH.Cmp(r.GapUAH) >= 0 {
			why = fmt.Sprintf("Це все, чого бракує до цілі — %s, тобто %d %s витрат.",
				mt.uah(r.TargetUAH.Major()), int(r.TargetMonths),
				domain.Plural(int(r.TargetMonths), "місяць", "місяці", "місяців"))
		}
		// У ЯКІЙ ФОРМІ — те, чого задачі бракувало. Стеля каже, СКІЛЬКИ
		// відкласти; драбина доступу додає, у що саме, і порядок тут не
		// косметичний: покласти правильну суму в неправильній формі гірше,
		// ніж не покласти нічого, бо гроші стають недосяжними рівно тоді,
		// коли подушка вперше знадобиться.
		//
		// Доки голова не добрана — тільки готівка, хай би скільки було
		// грошей. Далі — сходинка на NextRungMonths місяців; те число вже
		// враховує і стелю строку, і те, що набирати треба з ДАЛЬНЬОГО
		// кінця (state/derive.go).
		//
		// Меню строків банку застосунок не знає й не вдає, що знає: 5- чи
		// 7-місячних вкладів більшість не пропонує. Тому названо і потребу,
		// і наслідок округлення.
		//
		// Кнопка — під ту саму форму грошей: сходинка — це вклад резерву, і рух
		// готівки поклав би гроші саме туди, звідки задача радить їх забрати.
		action, ref := actFillReserve, ""
		switch {
		case r.LiquidTargetUAH.Major() > 0 && r.LiquidUAH.Major()+0.005 < r.LiquidTargetUAH.Major():
			why += fmt.Sprintf(" Клади ГОТІВКОЮ: доступно миттєво %s із потрібних %s, "+
				"і вклад на цьому кроці погіршить доступ, а не покращить.",
				mt.uah(r.LiquidUAH.Major()), mt.uah(r.LiquidTargetUAH.Major()))
		case r.NextRungMonths > 0:
			action, ref = actOpenDeposit, "reserve"
			why += fmt.Sprintf(" Голова добрана, тож це вже сходинка драбини: "+
				"потрібно ≈%d %s. Якщо банк такого строку не дає, бери довший — "+
				"тоді ближчий місяць лишиться на готівці, а драбина зсунеться.",
				int(r.NextRungMonths),
				domain.Plural(int(r.NextRungMonths), "місяць", "місяці", "місяців"))
		}
		add(state.Task{
			ID: "reserve-fill", Sev: sevNow, Rank: 10, Kind: "reserve",
			Title:     fmt.Sprintf("Спершу поповнити резерв — %s", mt.uah(r.FillNowUAH.Major())),
			Why:       why,
			Action:    action,
			AmountUAH: r.FillNowUAH,
			Ref:       ref,
		})
	}

	// ---------- сходинка, що гаситься ----------
	//
	// Драбина осідає САМА, якщо рунгу не перевкласти: через її строк
	// покриття зникає, і помітити це можна лише тоді, коли гроші вже
	// знадобились. Дату застосунок знає точно, тож вигадувати тут нічого.
	//
	// Окрема задача, а не рядок у поповненні: та про НОВІ гроші, ця — про
	// гроші, які вже в подушці й от-от випадуть із неї. Злиття означало б,
	// що задача зникає в місяць, коли поповнювати нема з чого.
	// Вікно — місяць, як і в решти задач із датою: раніше про це нема чого
	// думати, пізніше вже пізно домовлятися з банком.
	if doc.Reserve != nil {
		// Погашене за позначкою раніше строку перекладати вже можна, і про це
		// каже своя задача (earmark-matured нижче): тут воно стояло б удруге.
		soon, arrived := today.AddMonths(1), domain.Arrived(src.statuses, today)
		for _, dep := range src.termDeposits {
			if !dep.IsReserve || !depositHeld(dep, arrived, today) || dep.MaturityDate.After(soon) {
				continue
			}
			// Сума — в НАТИВНІЙ валюті вкладу, а не в гривні: перевкладати
			// доведеться рівно ці гроші, і гривневий еквівалент тут був би
			// числом, якого в банку не назвуть.
			amount := money.New(dep.BalanceAt(dep.MaturityDate), dep.Currency)
			add(state.Task{
				ID:  "reserve-rung-" + dep.SyntheticISIN(),
				Sev: sevSoon, Rank: 11, Kind: "reserve",
				Title: "Перевкласти сходинку резерву — " + mt.money(amount),
				Why: fmt.Sprintf("Гаситься %s. Без перевкладення драбина осяде: "+
					"саме цей місяць резерву лишиться без покриття, а гроші "+
					"лежатимуть під нуль. Коли погаситься, відкрий у тій самій установі "+
					"новий вклад із позначкою «Це резерв» — ці гроші застосунок уже "+
					"рахує, окремий рух не потрібен.", dep.MaturityDate),
				When:   string(dep.MaturityDate),
				Action: actOpenDeposit,
				Ref:    dep.SyntheticISIN(),
			})
		}
	}

	// ---------- прострочена позика в самого себе ----------
	//
	// ОКРЕМА задача, а не рядок у поповненні, і причина та сама, що зі
	// сходинкою вище: та про НОВІ гроші й зникає в місяць, коли
	// поповнювати нема з чого, а ця — про обіцянку, яку вже порушено.
	//
	// ЛИШЕ ПРОСТРОЧЕНІ. Жива позика з дедлайном попереду вже видно в
	// картці, і задача про неї щодня повторювала б те саме без жодної
	// нової дії; позика без дедлайну взагалі нічого не порушує — людина
	// собі дати не ставила. Черга задач — про те, що треба зробити зараз.
	if doc.Reserve != nil {
		for _, l := range doc.Reserve.Loans {
			if !l.Overdue {
				continue
			}
			add(state.Task{
				ID:  fmt.Sprintf("reserve-loan-%d", l.ID),
				Sev: sevNow, Rank: 10, Kind: "reserve",
				Title: fmt.Sprintf("Повернути в резерв — %s", mt.uah(l.OwedUAH.Major())),
				Why: fmt.Sprintf("Ти взяв %s %s і обіцяв повернути до %s. "+
					"Відсоток набіг на %s і росте далі — рівно на нього піднята "+
					"ціль резерву, і опуститься вона тільки після повернення.",
					mt.uah(l.TakenUAH.Major()), l.Date, l.DueDate, mt.uah(l.InterestUAH.Major())),
				When:      l.DueDate,
				Action:    actFillReserve,
				AmountUAH: l.OwedUAH,
			})
		}
	}

	// ---------- цілі накопичення ----------
	//
	// ПІСЛЯ подушки, і саме тому рангом нижче за обидві її задачі: аварія не
	// має дати й може статись завтра, а річ, на яку збирають, дату має. Той
	// самий порядок, що й у розкладці надходження.
	//
	// ОДНА задача на ціль, а не дві. Спокуса завести окрему «відстаєш»
	// велика, але це не інша ДІЯ: робити треба те саме — відкласти, — а
	// відставання є причиною, чому саме стільки. Дві задачі на одну дію
	// заповнили б чергу дублями рівно тоді, коли цілей кілька.
	// Вклад цілі, що от-от гаситься (0062) — дзеркало reserve-rung вище, і
	// окремою задачею з того самого доводу: та про НОВІ гроші, ця — про
	// гроші, які вже під ціллю й от-от випадуть із неї під нуль. Своя,
	// а не спільна з подушкою, бо різна дія: там драбина, тут одна ціль,
	// і назвати її треба на імʼя.
	if len(doc.Goals) > 0 {
		soon, arrived := today.AddMonths(1), domain.Arrived(src.statuses, today)
		names := map[int64]string{}
		for i := range doc.Goals {
			names[doc.Goals[i].ID] = doc.Goals[i].Name
		}
		for _, dep := range src.termDeposits {
			if dep.GoalID == 0 || !depositHeld(dep, arrived, today) || dep.MaturityDate.After(soon) {
				continue
			}
			name := names[dep.GoalID]
			if name == "" {
				continue // ціль зникла; мовчати краще, ніж казати «на «»»
			}
			amount := money.New(dep.BalanceAt(dep.MaturityDate), dep.Currency)
			add(state.Task{
				ID:  fmt.Sprintf("goal-rung-%s", dep.SyntheticISIN()),
				Sev: sevSoon, Rank: 12, Kind: "goal",
				Title: fmt.Sprintf("Перевкласти вклад цілі «%s» — %s", name, mt.money(amount)),
				Why: fmt.Sprintf("Гаситься %s. Без перевкладення ці гроші "+
					"лежатимуть під нуль, а ціна цілі й далі росте на інфляцію — "+
					"саме те, від чого вклад і рятує. Коли погаситься, відкрий у тій "+
					"самій установі новий вклад під цю саму ціль — ці гроші застосунок "+
					"уже рахує, окремий рух не потрібен.", dep.MaturityDate),
				When:   string(dep.MaturityDate),
				Action: actOpenDeposit,
				Ref:    dep.SyntheticISIN(),
			})
		}
	}

	for i := range doc.Goals {
		g := doc.Goals[i]
		if g.DoneDate != "" || g.FillNowUAH.Major() <= 0 {
			continue
		}
		// Розрив називається РІВНО ОДИН раз, і в цілі з дедлайном — разом із
		// темпом, який із нього виводиться. Друга згадка тієї самої суми
		// через рядок читалась би як два різні числа, що випадково збіглись.
		why := fmt.Sprintf("Стеля, яку ти сам поставив: до цілі ще %s, "+
			"решта грошей лишається на папери.", mt.uah(g.GapUAH.Major()))
		if g.DueDate != "" {
			why = fmt.Sprintf("До %s лишилось %s, тобто ≈%s на місяць. "+
				"Береться це зі стелі, яку ти сам поставив: решта грошей "+
				"лишається на папери.",
				g.DueDate, mt.uah(g.GapUAH.Major()), mt.uah(g.RequiredUAH.Major()))
			// Ціна цілі в рік дедлайну — ОКРЕМИМ реченням і лише коли вона
			// справді більша. Саме на ній стоїть «відстаю», тож промовчати
			// про неї означало б винести вирок числом, якого на екрані
			// немає. Ставку називаємо теж: різниця між ціллю на вкладі й
			// ціллю в шухляді тут і видно.
			if g.RequiredFutureUAH.Major() > g.RequiredUAH.Major()+0.005 {
				why += fmt.Sprintf(" Але до %s ця сама ціль коштуватиме %s "+
					"(інфляція %.1f%%/рік), і щоб вистачило на НЕЇ, треба ≈%s на місяць.",
					g.DueDate, mt.uah(g.TargetFutureNative.Major()), g.InflationPct,
					mt.uah(g.RequiredFutureUAH.Major()))
				if g.RatePct <= 0 {
					why += " Зібране при цьому лежить готівкою й не працює зовсім — " +
						"вклад під ціль це змінює."
				} else {
					why += fmt.Sprintf(" Зібране працює під %.2f%% чистими — "+
						"без цього треба було б більше.", g.RatePct)
				}
			}
		}
		// Найважливіший рядок задачі, коли він є: стеля фізично не дає
		// стільки, скільки потрібно, і жодна дисципліна цього не виправить.
		// Мовчати про це означало б щомісяця радити суму, яка до дедлайну
		// не веде, і жодного разу не сказати чому.
		if g.ShortMonthUAH.Major() > 0 {
			why += fmt.Sprintf(" Сама ця сума МЕНША за потрібний темп на %s: "+
				"стільки застосунок відрізати не може за твоєю ж стелею. "+
				"Підніми частку або зсунь дату.", mt.uah(g.ShortMonthUAH.Major()))
		}
		add(state.Task{
			ID: fmt.Sprintf("goal-fill-%d", g.ID), Sev: sevNow, Rank: 12, Kind: "goal",
			Title:     fmt.Sprintf("Відкласти на «%s» — %s", g.Name, mt.uah(g.FillNowUAH.Major())),
			Why:       why,
			Action:    actFillGoal,
			AmountUAH: g.FillNowUAH,
			Ref:       fmt.Sprintf("goal:%d", g.ID),
		})
	}

	// ---------- дохід чекає ----------
	// Стрічка вже впорядкована ReinvestSuggestions — беремо першу пораду.
	// Власного сортування тут немає навмисно: два порядки на одні поради
	// означали б, що черга радить одне, а розкладка й маршрут інше.
	//
	// ПЕРШУ З КВИТКОМ, а не першу взагалі. У рядка боргу й пенсійного ціни
	// входу немає (внести можна будь-яку суму), і задача «вже тягне на
	// квиток» про них не має змісту. Доти бралась sug[0] як є, і щойно
	// першим ставав борг (режим «за дохідністю», розстрочка під 50 %),
	// задача мовчки зникала — хоч купон лежав, а папір, на який його
	// досить, стояв другим рядком. Про борг є власні задачі й власний екран.
	if best := firstTicketed(sug); best != nil && src != nil {
		if t, ok := waitingTask(mt, doc, best, src.rates); ok {
			add(t)
		}
	}

	// ---------- пенсійний внесок ----------
	for _, n := range doc.NPF {
		if !n.ContribDue {
			continue
		}
		why := "Внесок цього місяця не записаний."
		if n.ContribDay > 0 {
			why = fmt.Sprintf("Звичайний день внеску — %d числа.", n.ContribDay)
		}
		add(state.Task{
			ID: "npf-due:" + n.Name, Sev: sevNow, Rank: 30, Kind: "npf",
			Title:  fmt.Sprintf("Внеску в %s за цей місяць ще немає", n.Name),
			Why:    why,
			Action: actRecordNPF,
			// Рахунок, а не вид: із двома рахунками форма першого прийняла б
			// внесок, що належить другому.
			Ref: "npf:" + n.Name,
		})
	}

	// ---------- ціна сертифіката застаріла ----------
	//
	// Самогасне нагадування, як внесок у НПФ: зникає само, щойн зʼявиться
	// свіжа позначка. Потрібне через те, що вартість позиції й ЇЇ ДОХІДНІСТЬ
	// рахуються за останньою відомою ціною — а в накопичувального фонду
	// вона рухається лише руками, бо операцій між купівлями немає взагалі.
	//
	// Рядок на фонд, а не один спільний: фонди застарівають нарізно, і
	// «десь щось застаріло» не каже, куди йти. Порядок — за назвою, бо
	// doc.Funds уже відсортовані в Holdings, і на це спирається
	// TestBuildStateIsDeterministic.
	for _, f := range doc.Funds {
		if !f.PriceStale {
			continue
		}
		days := daysBetween(domain.Date(f.LastPriceDate), today)
		add(state.Task{
			ID: "fund-price-stale:" + f.Fund, Sev: sevWatch, Rank: 25, Kind: "fund",
			Title: fmt.Sprintf("%s: ціну не позначали %d %s", f.Fund, days,
				domain.Plural(days, "день", "дні", "днів")),
			Why: "Вартість позиції й її дохідність рахуються за цією ціною. " +
				"Доки її не оновити, зростання фонду лишається невидимим.",
			When:   dayMonth(domain.Date(f.LastPriceDate)),
			Action: actMarkFundPrice,
			Ref:    "fund:" + f.Fund,
		})
	}

	// ---------- виплати, які вже мали надійти ----------
	if t, ok := unconfirmedTask(src, today); ok {
		add(t)
	}

	// ---------- гроші, що надходять сьогодні ----------
	// Після боргу відміток навмисно: аргумент при arrivedTodayTask.
	if t, ok := arrivedTodayTask(src, today); ok {
		add(t)
	}

	// ---------- надходження плану ----------
	for _, t := range receiptTasks(src, today) {
		add(t)
	}

	// ---------- прострочена планова витрата ----------
	// Поруч із надходженням плану навмисно: обидві задачі про те саме —
	// дата минула, а факту немає.
	if t, ok := overduePlannedTask(mt, src, today); ok {
		add(t)
	}

	// ---------- вклад гаситься ----------
	if t, ok := maturingDepositTask(src, today); ok {
		add(t)
	}

	// ---------- вікно купівлі фонду ----------
	if t, ok := fundWindowTask(src, today); ok {
		add(t)
	}

	// ---------- перевищені ліміти ----------
	if over := overLimits(doc); len(over) > 0 {
		add(state.Task{
			ID: "conc", Sev: sevWatch, Rank: 10,
			Title: fmt.Sprintf("%d %s", len(over), domain.Plural(len(over),
				"ліміт перевищено", "ліміти перевищено", "лімітів перевищено")),
			// Спостереження, а не заборона — рівно як каже коментар до
			// ConcentrationRow: ліміт може бути порушений із причин, яких
			// застосунок не знає, і рішення лишається за людиною.
			Why: fmt.Sprintf("Найбільше — %s. Це спостереження, а не заборона: "+
				"поради воно не ховає.", over[0]),
			Action: actReviewLimits,
		})
	}

	// ---------- валюта нижче цілі ----------
	if t, ok := rebalanceTask(doc); ok {
		add(t)
	}

	// ---------- довідник НБУ ----------
	if d := nbuStale(doc, today); d >= nbuStaleDays {
		add(state.Task{
			ID: "nbu", Sev: sevWatch, Rank: 20,
			Title: fmt.Sprintf("Довідник НБУ не оновлювався %d %s", d,
				domain.Plural(d, "день", "дні", "днів")),
			Why:    "Ставки й графіки виплат можуть бути несвіжі.",
			Action: actRefreshNBU,
		})
	}

	// ---------- пропущені записи довідника ----------
	// Кривий запис НБУ більше не валить довідник цілком (nbu.Securities),
	// але папір, що випав, мусить бути видно: інакше в пораді його просто
	// немає, і ніхто не знає чому.
	if src != nil && src.nbuSkipped != "" {
		n := strings.Count(src.nbuSkipped, "; ") + 1
		add(state.Task{
			ID: "nbu-skip", Sev: sevWatch, Rank: 21,
			Title: fmt.Sprintf("Довідник НБУ: %d %s не розібрано", n,
				domain.Plural(n, "запис", "записи", "записів")),
			Why: "Ці папери з останнього оновлення довідника пропущено — їхніх ставок і " +
				"графіків виплат немає. Решта довідника оновилась. " + src.nbuSkipped,
		})
	}

	// ---------- курс НБУ ----------
	// Окремо від довідника: курси тягнуться своїм запитом і падають
	// незалежно, а мітка nbu_refreshed_at про них нічого не знає. Вік — за
	// датою самого курсу, а не за часом запуску: у вихідні НБУ віддає
	// пʼятничний, і поріг fxStaleDays це вміщує.
	if src != nil && src.ratesAsOf != "" {
		if d := daysBetween(src.ratesAsOf, today); d >= fxStaleDays {
			add(state.Task{
				ID: "fx-stale", Sev: sevWatch, Rank: 19,
				Title: fmt.Sprintf("Курс НБУ не оновлювався %d %s", d,
					domain.Plural(d, "день", "дні", "днів")),
				Why: fmt.Sprintf("Усі гривневі еквіваленти рахуються за курсом від %s.",
					dayMonth(src.ratesAsOf)),
				Action: actRefreshNBU,
			})
		}
	}

	// ---------- погашений вклад подушки чи цілі ----------
	// Гроші лишились подушці чи цілі (earmark_pool.go), але лежать
	// готівкою: рішення — перевкласти (новий вклад того самого
	// призначення в тому самому банку візьме їх сам) чи лишити так. Місяць
	// від надходження, не довше: «лишити готівкою» — теж законне рішення, і
	// задача, що висить вічно, перестала б щось означати.
	if src != nil {
		// Помилка тут неможлива без тієї самої помилки в самому документі:
		// він рахує той самий пул раніше.
		pools, _ := buildEarmarkPools(src, domain.Arrived(src.statuses, today), today) //nolint:errcheck
		goalName := map[int64]string{}
		for _, g := range src.goals {
			goalName[g.ID] = g.Name
		}
		keys := slices.SortedFunc(maps.Keys(pools.free), func(a, b earmarkKey) int {
			return cmp.Or(cmp.Compare(a.goal, b.goal), cmp.Compare(a.bank, b.bank), cmp.Compare(a.cur, b.cur))
		})
		for _, k := range keys {
			v := pools.free[k]
			if v <= 0 || daysBetween(pools.lastIn[k], today) > taskSoonDays {
				continue
			}
			whose, id := "резерву", fmt.Sprintf("earmark-matured:reserve:%s:%s", k.bank, k.cur)
			// Де лежать гроші, а не який вклад їх повернув: сюди збираються кілька
			// вкладів, а в резерву ще й купони його паперів. З цього форма нового
			// вкладу бере установу, валюту, суму й чиї вони.
			ref := fmt.Sprintf("reserve:%s:%s", k.cur, k.bank)
			// Папір пул теж бере, але лише в резерв: у цілей паперів немає.
			orBond, elsewhere := " чи купи там папір у резерв", " Для іншої установи вибери їх у полі «Гроші»."
			if k.goal != 0 {
				whose, orBond = "цілі «"+goalName[k.goal]+"»", ""
				elsewhere = " Відкриєш в іншій — після запису зніми ці гроші з цілі тут, інакше вони порахуються двічі."
				id = fmt.Sprintf("earmark-matured:goal-%d:%s:%s", k.goal, k.bank, k.cur)
				ref = fmt.Sprintf("goal:%d:%s:%s", k.goal, k.cur, k.bank)
			}
			title := fmt.Sprintf("Вклад %s у %s погашено — %s лежать готівкою", whose, k.bank,
				mt.cur(float64(v)/100, k.cur))
			if k.goal == 0 && slices.ContainsFunc(src.reserveLots, func(l domain.Lot) bool {
				return l.Channel == k.bank && l.PricePerBond.Currency().Code == k.cur
			}) {
				// Пул спільний для вкладів і паперів, тож назвати, що саме
				// виплатило, тут уже не можна.
				title = fmt.Sprintf("Гроші резерву в %s лежать готівкою — %s",
					cmp.Or(k.bank, "брокера"), mt.cur(float64(v)/100, k.cur))
			}
			add(state.Task{
				ID: id, Sev: sevSoon, Rank: 30,
				Title: title,
				Why: "Гроші лишились " + whose + ", а не стали вільними для паперів. Відкрий у тій самій " +
					"установі новий вклад того самого призначення" + orBond + " — ці гроші застосунок " +
					"уже рахує, окремий рух не потрібен." + elsewhere + " Або лиши їх готівкою.",
				Action: actOpenDeposit,
				Ref:    ref,
			})
		}
	}

	// ---------- добовий прогін ----------
	// Збої прогону доти жили лише в journald: бекап, що не пишеться,
	// тихо прокручував усі покоління, а пошкоджена база чекала першого
	// запиту, який об неї спіткнеться.
	if src != nil && src.integrity != "" && src.integrity != "ok" {
		add(state.Task{
			ID: "db-integrity", Sev: sevNow, Rank: 1,
			Title: "База пошкоджена — перевірка цілісності не пройшла",
			Why: "Добова PRAGMA integrity_check знайшла помилки. Не вноси нічого нового, " +
				"поки база не відновлена з останнього дампу (README → «Відновлення»): " + src.integrity,
		})
	}
	if src != nil && src.backupAt != "" {
		if d := daysBetween(src.backupAt, today); d >= backupStaleDays {
			add(state.Task{
				ID: "backup-stale", Sev: sevWatch, Rank: 18,
				Title: fmt.Sprintf("Бекап не записувався %d %s", d, domain.Plural(d, "день", "дні", "днів")),
				Why: fmt.Sprintf("Останній дамп — %s. Добовий прогін його не записав: "+
					"причина в журналі сервісу (journalctl -u oddinvestd).", src.backupAt),
			})
		}
	}

	sortTasks(out)
	return out
}

// hasPortfolio — портфель це БУДЬ-ЯКИЙ із чотирьох інструментів, не лише
// ОВДП.
//
// Дохід, що чекає, — теж: єдиний вклад погасився, капіталу вже немає, а гроші
// чекають рішення, і «почни з першої покупки» ховало б саме задачу про них.
//
// Резерв і цілі накопичення входять, хоч жодне з них не інструмент. Довід
// той самий, що робить їх частиною капіталу: це відкладені гроші, тобто
// вже РІШЕННЯ, а не залишок на рахунку. Без цього рядка людина, яка
// завела ціль і поклала на неї перші гроші, бачила б у черзі саме лише
// «Почни з першої покупки», а задача про власну ціль до неї не доходила б
// узагалі. Спіймано живцем на порожній базі.
func hasPortfolio(doc *state.Doc) bool {
	return doc.NominalUAHEq.Major() > 0 || doc.FundsUAH.Major() > 0 ||
		doc.DepositsUAH.Major() > 0 || doc.ReserveUAH.Major() > 0 || doc.GoalsUAH.Major() > 0 ||
		doc.NPFUAH.Major() > 0 || doc.UninvestedUAH.Major() > 0 ||
		// Борг — теж «портфель є»: людина, у якої лише картка й
		// розстрочка, приходить сюди саме по чергу погашення, а порада
		// «почни з першої покупки» була б знущанням.
		doc.Debt != nil
}

// waitingTask — дохід, що ще не пішов у діло, уже тягне на квиток.
//
// Доти тут стояли дві задачі на залишку рахунку: «Можеш купити X» (коли
// на рахунку вистачало) і «Купувати ще рано — бракує N» (коли ні). Рахунків
// застосунок більше не веде (ревізія 2026-10-03), тож мірою стало те, що
// він знає напевно: виплати, що прийшли, і те, що після них купили чи
// відклали (uninvested_uah, idle.go). Купон прийшов, нікуди ще не пішов, і його
// вже досить на найкращу пораду — ось і задача.
//
// «Ще рано» зникла без заміни: без рахунку застосунок не знає, скільки в
// людини лежить, і «бракує N» було б вигадкою.
func waitingTask(mt moneyText, doc *state.Doc, best *suggestion, rates fx.Rates) (state.Task, bool) {
	wait := doc.UninvestedUAH.Major()
	if wait <= 0 {
		return state.Task{}, false
	}
	cost, err := ParseMoney(best.CostPerBond.Amount, best.CostPerBond.Currency)
	if err != nil {
		return state.Task{}, false
	}
	u, err := fx.ToUAH(cost, rates)
	if err != nil || u.Amount() <= 0 || wait < float64(u.Amount())/100 {
		return state.Task{}, false
	}
	// Гілки «пенсійний» тут більше немає: у внеску в НПФ квитка немає
	// (CostPerBond нульовий), тож перевірка вище відсікала його завжди, і
	// гілка не виконувалась ні разу. Про внесок нагадує власна задача.
	action, verb, name := actRecordBuy, "купити", suggestName(best)
	switch best.Kind {
	case "deposit":
		action, verb = actTopUpDeposit, "поповнити"
		if best.depositRef == "" { // вкладу ще немає — поповнювати нічого
			action, verb, name = actOpenDeposit, "відкрити", "новий вклад"
		}
	case "fund":
		// У сертифіката ручної форми немає взагалі — його заводить виписка.
		action = actHowToFund
	}
	return state.Task{
		ID: "buy-best", Sev: sevNow, Rank: 20, Kind: best.Kind,
		Title: fmt.Sprintf("Дохід чекає: %s — можна %s %s", mt.uah(wait), verb, name),
		Why: fmt.Sprintf("Стільки з виплат ще не пішло ні в покупку, ні в резерв чи цілі. Квиток — %s.",
			mt.cur(moneyAmount(best.CostPerBond), best.Currency)),
		// Слово «реальних» обов'язкове: без нього відсоток читається як
		// ставка з договору, а це інша величина. Кома, а не крапка: решта
		// чисел у документі теж українською.
		When:      strings.Replace(fmt.Sprintf("%.1f%% реальних", best.RealPct), ".", ",", 1),
		Action:    action,
		AmountUAH: state.Major(wait, money.UAH),
		Ref:       buyRef(best),
	}, true
}

// firstTicketed — перша порада, у якої є ціна входу (довід — там, де це
// кличуть). nil, якщо такої немає.
func firstTicketed(sug []suggestion) *suggestion {
	for i := range sug {
		if moneyAmount(sug[i].CostPerBond) > 0 {
			return &sug[i]
		}
	}
	return nil
}

// FirstPick — перший рядок порад із ціною входу, у вигляді для превʼю
// політики: що «Що купити» показало б першим і з якою реальною дохідністю.
type FirstPick struct {
	Kind       string  `json:"kind"`
	Label      string  `json:"label"`
	Currency   string  `json:"currency"`
	RealPct    float64 `json:"real_pct"`
	YieldBasis string  `json:"yield_basis,omitempty"`
}

// FirstPickOf — той самий вибір, що робить задача «Дохід чекає»
// (firstTicketed), назовні. nil, якщо купити нема чого.
func FirstPickOf(sug []suggestion) *FirstPick {
	s := firstTicketed(sug)
	if s == nil {
		return nil
	}
	return &FirstPick{Kind: s.Kind, Label: suggestName(s), Currency: s.Currency,
		RealPct: s.RealPct, YieldBasis: s.YieldBasis}
}

// buyRef — що саме купити: папір (bond:<ISIN>, кнопка «Купив» відкриває
// заповнену форму лота), фонд (fund:<назва> — «Як завести» веде в сам
// фонд, а не в перший ліпший) або вклад, який поповнити (deposit:<id>).
func buyRef(s *suggestion) string {
	switch {
	case s.Kind == "fund":
		return fundRef(s)
	case s.Kind == "bond" && s.ISIN != "":
		return "bond:" + s.ISIN
	}
	return s.depositRef
}

// fundRef — рядок фонду, про який порада: сертифікат заводить виписка, і
// «Як завести» веде в сам фонд, а не в перший ліпший.
func fundRef(s *suggestion) string {
	if s.Kind != "fund" {
		return ""
	}
	return "fund:" + s.Label
}

// arrivedTodayTask — гроші, які надходять САМЕ СЬОГОДНІ.
//
// # ЧОМУ ЦЕ ОКРЕМА ЗАДАЧА, А НЕ ЧАСТИНА pay-confirm
//
// Та свідомо пропускає сьогоднішній день (`it.Date >= today` — continue), і
// правильно робить: у неї питання про МИНУЛЕ, про борг відміток, що
// назбирався. Тут питання інше й свіже — «гроші приходять зараз, і для них
// уже є маршрут». Злити їх в одну задачу означало б поставити під одну
// кнопку «звірся з випискою за три місяці» і «розклади те, що прийшло
// вранці».
//
// Порядок між ними теж не випадковий: борг відміток (ранг 40) іде першим,
// бо ті виплати чекають звірки вже давно, а сьогоднішні (45) нікуди не
// дінуться до вечора.
//
// # ЧОМУ ЗАДАЧА НЕ НАЗИВАЄ ПРИЗНАЧЕННЯ
//
// Назвати, куди саме підуть ці гроші, могла б лише збірка маршруту — а вона
// коштує другого loadSources і повного рейтингу на КОЖЕН /api/summary, тобто
// й на кожну публікацію в MQTT. Задача натомість каже суму й веде на
// сторінку, де призначення вже пораховане. Один клік дешевший за постійний
// прохід по пʼяти тисячах паперів.
//
// Оцінені дивіденди фондів сюди не входять із тієї самої причини, що й у
// сусідню задачу: позначати оцінку нема чого, її справжній запис — операція
// фонду з виписки.
//
// # ГРОШІ РЕЗЕРВУ Й ЦІЛЕЙ
//
// Виплата їхнього паперу чи вкладу в них і лишається (earmark_pool.go), тож
// ноги в маршруті не має. Сума в заголовку — уся, бо стільки прийде в банк, а
// маршрут обіцяний лише портфельній частині. Немає її — відмітка живе в
// календарі: на сторінці маршруту кнопки для цих грошей не знайти.
func arrivedTodayTask(src *sources, today domain.Date) (state.Task, bool) {
	mt := moneyTextOfSrc(src)
	due := func(lots []domain.Lot, deposits []domain.Deposit) string {
		cf, err := domain.FuturePayments(src.pays, lots, src.sales, today)
		if err != nil {
			return ""
		}
		cf = append(cf, domain.DepositCashflows(deposits, today)...)
		sum := map[string]int64{}
		for _, it := range cf {
			if it.Date != today {
				continue
			}
			// Уже позначене — гроші вже на рахунку, і помічник їх бачить.
			if src.statuses[it.ISIN+"|"+string(it.Date)] != "" {
				continue
			}
			sum[it.Amount.Currency().Code] += it.Amount.Amount()
		}
		// Суми по валютах НЕ зводяться докупи: валюти перелічуються, як їх і
		// отримають — окремими сумами на окремі рахунки. Гривнева частина при
		// цьому йде у валюті звітності, як і решта прози (moneyText), а
		// доларова лишається доларовою — тим самим правилом, що й у презентера.
		codes := slices.Sorted(maps.Keys(sum))
		parts := make([]string, 0, len(codes))
		for _, c := range codes {
			parts = append(parts, mt.cur(float64(sum[c])/100, c))
		}
		return strings.Join(parts, " + ")
	}
	total := due(src.allLots(), src.termDeposits)
	if total == "" {
		return state.Task{}, false
	}
	t := state.Task{
		ID: "route-arrived", Sev: sevNow, Rank: 45,
		Title: "Сьогодні надходить " + total,
		Why: "Маршрут уже знає, куди ці гроші ведуть за твоєю політикою. " +
			"Позначиш отриманими — і розкладка відкриється на цю саму суму.",
		When:   dayMonth(today),
		Action: actConfirmRoute,
	}
	switch own := due(src.lots, slices.DeleteFunc(slices.Clone(src.termDeposits), domain.Deposit.Earmarked)); own {
	case total:
	case "":
		t.Why = "Ці гроші й далі належать резерву чи цілі: розкладати їх не треба, лише познач отриманими."
		t.Action = actConfirmPay
	default:
		t.Why = "З них у портфель — " + own + ", решта лишається резерву чи цілі. " +
			"Позначиш отриманими — і розкладка відкриється на портфельну частину."
	}
	return t, true
}

// unconfirmedTask — виплати, дата яких минула, а відмітки немає.
//
// Це звірка, а не облік: минула дата зараховується отриманою сама
// (domain.Arrived), і відмітка не міняє жодного числа, лише цю задачу. Питати
// варто, бо графік каже, коли гроші МАЛИ прийти, а чи прийшли, знає тільки
// виписка. Статусу «не прийшла» немає свідомо: за держпаперами такого майже не
// буває, а відповідь на нього — дзвінок брокеру, а не рядок у базі.
//
// Оцінені дивіденди фондів сюди НЕ входять: у минулому оцінок не буває,
// там фактичні операції з виписки. Тому беремо лише те, що має розклад —
// купони, погашення й відсотки вкладів.
func unconfirmedTask(src *sources, today domain.Date) (state.Task, bool) {
	from := today.AddDays(-taskPastDays)
	cf, err := domain.FuturePayments(src.pays, src.allLots(), src.sales, from)
	if err != nil {
		return state.Task{}, false
	}
	cf = append(cf, domain.DepositCashflows(src.termDeposits, from)...)
	// Відсотки, що прийшли до розірвання вкладу, календар і далі показує без
	// відмітки (Calendar), тож і тут вони рахуються.
	for _, d := range src.termDeposits {
		cf = append(cf, d.PaidBeforeClose()...)
	}
	n, last := 0, domain.Date("")
	seen := map[string]bool{}
	for _, it := range cf {
		if it.Date >= today || it.Date < from {
			continue
		}
		// Купон із погашенням одного дня — одна відмітка й один рядок
		// календаря, куди веде задача.
		key := it.ISIN + "|" + string(it.Date)
		if src.statuses[key] != "" || seen[key] {
			continue
		}
		seen[key] = true
		n++
		last = max(last, it.Date)
	}
	if n == 0 {
		return state.Task{}, false
	}
	return state.Task{
		ID: "pay-confirm", Sev: sevNow, Rank: 40,
		Title: fmt.Sprintf("%d %s без відмітки", n,
			domain.Plural(n, "виплата", "виплати", "виплат")),
		Why: "Звір із випискою брокера чи банку й познач. На числа відмітка не впливає: " +
			"минулу виплату застосунок уже рахує отриманою. Не прийшла — питай там.",
		When:   dayMonth(last),
		Action: actConfirmPay,
	}, true
}

// receiptTasks — надходження, які вже мали прийти, а факту немає.
//
// По задачі на місяць: поточний, а в перші receiptPrevDays днів — ще й
// попередній. Без нього нагадування гасло саме: зарплата 29 грудня не
// відмічена, настало перше — і про неї більше ніхто не питає. Рядки двох
// місяців не змішуються, бо відмічають їх на різних сторінках чеклиста, —
// Ref називає, на якій.
func receiptTasks(src *sources, today domain.Date) []state.Task {
	exp := buildExpectedReceipts(src.planFlows, src.planReceipts, src.planRevs, today, src.rates)
	task := func(id, title, month string) (state.Task, bool) {
		var names []string
		due := domain.Date("")
		for _, e := range exp {
			if e.Month != month || e.DueDate > string(today) || e.Receipt != nil {
				continue
			}
			// Видалене джерело минулого місяця журнал іще памʼятає, але
			// відмітку на нього сервер не прийме: задача, якої не закрити,
			// стояла б до одинадцятого.
			if !slices.ContainsFunc(src.planFlows, func(f store.PlanFlow) bool { return f.ID == e.FlowID }) {
				continue
			}
			names = append(names, e.Name)
			if due == "" || domain.Date(e.DueDate) < due {
				due = domain.Date(e.DueDate)
			}
		}
		return state.Task{
			ID: id, Sev: sevNow, Rank: 50,
			Title: title + ": " + strings.Join(names, ", "),
			Why: "Дата вже минула, а факт не відмічений — без нього план і факт " +
				"розходяться мовчки.",
			When:   dayMonth(due),
			Action: actRecordReceipt,
			Ref:    "month:" + month,
		}, len(names) > 0
	}
	var out []state.Task
	if today.Day() <= receiptPrevDays {
		prev := today.AddMonthsClamp(-1)
		if t, ok := task("receipt-prev", "Запиши надходження "+monthsGen[prev.Month()-1],
			string(prev)[:7]); ok {
			out = append(out, t)
		}
	}
	if t, ok := task("receipt", "Запиши, скільки зайшло", string(today)[:7]); ok {
		out = append(out, t)
	}
	return out
}

// overduePlannedTask — планові витрати, чия дата минула, а гроші не пішли.
//
// ЄДИНЕ МІСЦЕ, ДЕ ПРОСТРОЧЕНА КРИЧИТЬ. Окремого числа на екрані місяця в
// неї немає навмисно: план і так просів, а друге число поруч відповідало б
// на питання, на яке вже відповідає задача. Черга ж для того й існує — щоб
// те, що вимагає рішення, не доводилось шукати.
//
// ОДНІЄЮ ЗАДАЧЕЮ НА ВСІ, як у надходжень: три прострочені витрати — це не
// три різні рішення, а один похід у список. Окремі рядки витіснили б із
// черги все інше рівно тоді, коли людина й так відстала.
//
// СУМА ГРИВНЕВА Й ЛИШЕ ГРИВНЕВА — тут немає курсів, а складати долари з
// гривнями не можна. Валютна витрата дає рядок без суми: назва й дата
// кажуть достатньо, щоб піти й подивитись.
//
// САМОГАСНА: щойно зʼявиться paid_date, Overdue стане хибним, і задача
// зникне сама — жодного стану поза самим рядком тримати не треба.
func overduePlannedTask(mt moneyText, src *sources, today domain.Date) (state.Task, bool) {
	var names []string
	var total int64
	allUAH := true
	due := domain.Date("")
	for _, e := range src.planExpenses {
		if !e.Overdue(today) {
			continue
		}
		names = append(names, e.Name)
		if e.Currency == money.UAH {
			total += e.Amount
		} else {
			allUAH = false
		}
		if due == "" || e.DueDate < due {
			due = e.DueDate
		}
	}
	if len(names) == 0 {
		return state.Task{}, false
	}
	title := "Сплати або перенеси: " + strings.Join(names, ", ")
	t := state.Task{
		ID: "planned-overdue", Sev: sevNow, Rank: 51,
		Title: title,
		Why: "Дата минула, а гроші не пішли. Доки не поставиш «сплачено» або " +
			"не перенесеш дату, ці витрати рахуватимуться в кожному новому " +
			"місяці, і на стільки меншими будуть план і стеля витрат.",
		When:   dayMonth(due),
		Action: actPayPlanned,
	}
	if allUAH {
		// Гривня першою, як у картки: це сума, яку переказують.
		t.Title = title + " — " + debtMoney(mt, nil, total, money.UAH)
		t.AmountUAH = state.Minor(total, money.UAH)
	}
	return t, true
}

func maturingDepositTask(src *sources, today domain.Date) (state.Task, bool) {
	var best *domain.Deposit
	bestDays := taskSoonDays + 1
	arrived := domain.Arrived(src.statuses, today)
	for i, d := range src.termDeposits {
		// Вклад подушки чи цілі має власну задачу («перевкласти сходинку»),
		// і гроші з нього на рахунок не повертаються (earmark_pool.go) — тож
		// «тіло повернеться на рахунок» було б неправдою, а резервного вкладу
		// серед рядків «Портфеля» немає, і посилання вело б у нікуди.
		//
		// Відмічене раніше за графік уже повернулось: вирішувати «наперед» нічого.
		if d.ClosedDate != "" || d.MaturityDate == "" || d.Earmarked() || arrived(d.SyntheticISIN(), d.MaturityDate) {
			continue
		}
		days := daysBetween(today, d.MaturityDate)
		if days < 0 || days > taskSoonDays || days >= bestDays {
			continue
		}
		best, bestDays = &src.termDeposits[i], days
	}
	if best == nil {
		return state.Task{}, false
	}
	return state.Task{
		ID: "dep-maturing", Sev: sevSoon, Rank: 10, Kind: "deposit",
		Title: fmt.Sprintf("Вклад %s гаситься", best.Bank),
		Why:   "Тіло повернеться на рахунок — варто вирішити наперед, куди воно піде.",
		When: fmt.Sprintf("%s · %d %s", dayMonth(best.MaturityDate), bestDays,
			domain.Plural(bestDays, "день", "дні", "днів")),
		Action: actReviewDeposit,
		Ref:    best.SyntheticISIN(),
	}, true
}

// fundWindowTask — вікно підписки фонду, що закривається. Після цієї дати
// фонд перестає з'являтись у порадах: помічник його відкидає (див.
// reinvest.go), тож попередити треба ДО того, як він зникне.
func fundWindowTask(src *sources, today domain.Date) (state.Task, bool) {
	var name string
	var until domain.Date
	bestDays := taskSoonDays + 1
	// Обхід мапи дав би документ, що змінюється між викликами без причини,
	// — на це спирається TestBuildStateIsDeterministic. Тому при рівних
	// днях перемагає менше ім'я, а не той, хто випав першим.
	for _, f := range src.fundRefs {
		if f.BuyUntil == "" {
			continue
		}
		days := daysBetween(today, domain.Date(f.BuyUntil))
		if days < 0 || days > taskSoonDays {
			continue
		}
		if days > bestDays || (days == bestDays && name != "" && f.Name >= name) {
			continue
		}
		name, until, bestDays = f.Name, domain.Date(f.BuyUntil), days
	}
	if name == "" {
		return state.Task{}, false
	}
	return state.Task{
		ID: "fund-window", Sev: sevSoon, Rank: 20, Kind: "fund",
		Title: fmt.Sprintf("%s: вікно купівлі закривається", name),
		Why:   "Після цієї дати фонд перестане з'являтись у порадах.",
		When: fmt.Sprintf("%s · %d %s", dayMonth(until), bestDays,
			domain.Plural(bestDays, "день", "дні", "днів")),
		Action: actSeeSuggest,
		Ref:    "fund:" + name,
	}, true
}

// overLimits — що важить більше за свій ліміт. Поки в портфелі одна-єдина
// позиція, мовчить: вона важить 100 % за означенням, і переглядати нема чого.
func overLimits(doc *state.Doc) []string {
	var out []string
	for _, c := range doc.Concentration {
		if c.Dimension == "isin" && c.SharePct >= 100 {
			return nil
		}
		if c.OverUAH.Major() <= 0 {
			continue
		}
		name := cmp.Or(c.Label, c.Key)
		out = append(out, name)
	}
	return out
}

func nbuStale(doc *state.Doc, today domain.Date) int {
	if doc.NBURefreshedAt == "" {
		return 0
	}
	t, err := time.Parse(time.RFC3339, doc.NBURefreshedAt)
	if err != nil {
		return 0
	}
	return daysBetween(domain.Date(t.Format("2006-01-02")), today)
}

// sortTasks — Sev, далі Rank. Порядок Sev саме такий і саме списком, а не
// алфавітом: "now" < "soon" < "watch" за змістом, а не за літерами.
func sortTasks(t []state.Task) {
	order := map[string]int{sevNow: 0, sevSoon: 1, sevWatch: 2}
	sort.SliceStable(t, func(i, j int) bool {
		if order[t[i].Sev] != order[t[j].Sev] {
			return order[t[i].Sev] < order[t[j].Sev]
		}
		return t[i].Rank < t[j].Rank
	})
}

// suggestName — як задача називає пораду. ISIN для паперу, назва для решти:
// те саме, що показує список «Що купити».
func suggestName(r *suggestion) string {
	if r.Label != "" {
		return r.Label
	}
	return r.ISIN
}

func moneyAmount(m MoneyJSON) float64 {
	var v float64
	_, _ = fmt.Sscanf(m.Amount, "%f", &v) //nolint:errcheck // нерозбірлива сума лишає нуль, і це та сама відповідь, що й порожня
	return v
}

// cardTasks — задачі про пільговий цикл карток.
//
// ТРИ РІЗНІ ПИТАННЯ, а не одне з відтінками:
//
//	платіж    — до дати треба внести стільки-то, інакше почнуть нараховувати;
//	перевитрата — картка «в плюсі», але плюс уже обіцяний виписці;
//	звірка    — числа застаріли, і всі попередні відповіді стоять на них.
//
// ПИТАННЯ РІЗНІ, ДОКИ КЛИЧУТЬ ДО РІЗНИХ ДІЙ. Про одну прострочену картку в
// черзі стояли всі три, і дві з них лише повторювали першу. Тож поруч із
// платежем не стають:
//
//   - перевитрата, коли своїх грошей на картці немає (внести — це і є платіж)
//     або платити треба вже цими днями: застереження тоді стоїть у самому
//     платежі. А доки до дати далеко, вона найгостріша — не витрачати треба
//     сьогодні, вносити ще ні, — і лишається окремою;
//   - стара звірка: кнопка в неї та сама, «Звірити картку», тож поруч із
//     платежем, перевитратою чи виходом із ліміту вона — речення в поясненні, а
//     не друга задача.
//     Прострочений платіж до звірки кличе й так.
func cardTasks(src *sources, doc *state.Doc, today domain.Date) []state.Task {
	mt := moneyTextOf(doc)
	var out []state.Task
	// Числа режиму виходу приходять ГОТОВИМИ з документа: середній дохід
	// місяців до цілі вміє порахувати лише будівник (шапка state.DebtExit).
	var exit *state.DebtExit
	if doc.Debt != nil {
		exit = doc.Debt.Exit
	}
	for _, d := range src.debts {
		if !d.IsCard() || d.Closed() {
			continue
		}
		first := len(out)
		st := domain.CardState(d, src.debtMarks, src.debtOps, src.debts, today)
		cur := d.Currency
		owed := func(minor int64) string { return debtMoney(mt, doc.Rates, minor, cur) }

		if !st.Known {
			out = append(out, state.Task{
				ID: "card-mark-" + d.Name, Sev: sevNow, Rank: 1, Kind: "debt",
				Title: "Звірити картку «" + d.Name + "» з додатком банку",
				Why: "Поки звірки немає, застосунок не знає ні балансу, ні суми до сплати — " +
					"тобто не може сказати ні скільки внести, ні скільки ще можна витратити.",
				Action: actPayCard,
			})
			continue
		}

		// Чи є у виписці що рятувати до дати: коли вся вона — готівка,
		// обіцяти «заплатиш вчасно — відсотків не буде» не можна.
		grace := !st.NoGrace
		overdue := st.DaysToDue < 0
		urgent := st.DaysToDue <= cardUrgentDays
		// Скільки ПРИНЕСТИ, а не скільки у виписці: своїх грошей на картці буває
		// досить, і «внести 0,00» — не задача.
		due := st.BringByDue > 0 && st.DaysToDue <= taskSoonDays
		// Своє на картці сума вже врахувала, і витратити його означає зробити її
		// неправдою. Доки перевитрата стоїть окремо, про це каже вона.
		keep := ""
		if st.Balance > 0 && urgent {
			keep = fmt.Sprintf(" На картці вже є %s, і сума їх враховує, тож не витрачай їх.",
				owed(st.Balance))
		}

		if due && overdue {
			// Прострочення (довід, коли воно знімається, — при CardState).
			// Застосунок не знає, чи не заплачено, чи лише не записано, тож
			// питає про обидва, а не звинувачує.
			why := "Якщо вже сплачено — запиши платіж або звір картку. Якщо ні — " +
				"внеси сьогодні: відсоток іде щодня."
			if st.DueStale {
				// Сума з тієї виписки вже нікому не потрібна: кличемо не
				// вносити її, а дізнатись нинішню.
				why = "Відтоді минула вже й наступна розрахункова дата, тож сума, " +
					"мабуть, інша. Звір картку з додатком банку: або борг закрито й " +
					"задача зникне, або буде видно, скільки внести сьогодні."
			}
			if st.InstallmentDue > 0 {
				_, next := domain.StatementCycle(d.StatementDay, today)
				why += fmt.Sprintf(" До %s ще %s спишеться частинами розстрочок.",
					dayMonth(next), owed(st.InstallmentDue))
			}
			out = append(out, state.Task{
				ID: "card-due-" + d.Name, Sev: sevNow, Rank: 1, Kind: "debt",
				Title: fmt.Sprintf("«%s»: %s минуло, а платежу на %s не записано",
					d.Name, dayMonth(st.DueDate), owed(st.BringByDue)),
				Why:       why + keep, // дата вже в заголовку, тож When порожнє
				Action:    actPayCard,
				AmountUAH: state.Major(cardAmountUAH(st.BringByDue, cur), money.UAH),
			})
		} else if due {
			// Сума й дата — у заголовку: його читають і самого (Home Assistant),
			// тож тут вони вдруге не стоять, і When порожнє.
			var why []string
			switch {
			case !grace:
			case st.NonGrace > 0:
				why = append(why, "Внесеш вчасно — нових відсотків за випискою не буде.")
			default:
				why = append(why, "Внесеш вчасно — відсотків не буде взагалі.")
			}
			if st.MinDue > 0 {
				why = append(why, fmt.Sprintf("Мінімум %s: менше — штраф і підвищена ставка на весь борг.",
					owed(st.MinDue)))
			}
			if st.InstallmentDue > 0 {
				// Частини розстрочок до цієї суми НЕ додаються: вони підуть
				// із картки до тієї ж дати, але лягають у НАСТУПНУ виписку.
				// Склавши їх разом, задача вимагала б грошей на місяць
				// раніше (спіймано вживу — див. CardStatus.BringByDue).
				why = append(why, fmt.Sprintf("Ще %s спишеться частинами розстрочок до тієї ж дати, "+
					"але вони йдуть у наступну виписку — до цієї їх вносити не треба.",
					owed(st.InstallmentDue)))
			}
			// Готівка не має пільгового ніколи, і мовчати про це не можна:
			// людина внесе «суму до сплати» й буде впевнена, що нарахувань
			// немає.
			switch {
			case !grace:
				why = append(why, "Пільговий тут не діє: це готівка або переказ, відсоток "+
					"іде щодня. Що раніше внесеш, то менше його набіжить.")
			case st.NonGrace > 0:
				why = append(why, fmt.Sprintf("%s — готівка або переказ: на них пільговий "+
					"не діє, і відсоток за минулі дні банк візьме.", owed(st.NonGrace)))
			}
			sev := sevSoon
			if urgent {
				sev = sevNow
			}
			out = append(out, state.Task{
				ID:  "card-due-" + d.Name,
				Sev: sev, Rank: 1, Kind: "debt",
				Title: fmt.Sprintf("Внести на «%s» — %s до %s",
					d.Name, owed(st.BringByDue), dayMonth(st.DueDate)),
				Why:    strings.Join(why, " ") + keep,
				Action: actPayCard,
				// Гривня — і лише вона: поле зветься AmountUAH, і покласти
				// туди долари означало б збрехати сенсору в Home Assistant,
				// який складає ці суми. Валютна картка лишається без числа,
				// а сума названа в самому заголовку.
				AmountUAH: state.Major(cardAmountUAH(st.BringByDue, cur), money.UAH),
			})
		}

		// Перевитрата — те, про що власник і просив: «виводжу в плюс і
		// потім знову просаджую». Рядок зʼявляється рівно тоді, коли плюса
		// вже не вистачає на те, що з нього мусить піти, — і коли про це ще
		// не сказав платіж вище (довід у шапці).
		if st.Free < 0 && (!due || st.Balance > 0 && !urgent) {
			var parts []string
			if st.StatementDue > 0 {
				parts = append(parts, owed(st.StatementDue)+" за випискою")
			}
			if st.InstallmentDue > 0 {
				_, next := domain.StatementCycle(d.StatementDay, today)
				parts = append(parts, fmt.Sprintf("%s частинами розстрочок до %s",
					owed(st.InstallmentDue), dayMonth(next)))
			}
			// Мінус — не гроші, які можна не витратити: застерігати тут нема від
			// чого, треба назвати, що ще спишеться. Виписки при мінусі серед
			// цього не буває: на неї є платіж.
			why := "Своїх грошей на картці немає"
			after := " Спишуть із ліміту, і сума ляже в наступну виписку."
			if st.Balance > 0 {
				why = "На картці " + owed(st.Balance)
				after = " Витратиш ці гроші — безкоштовний оборот стане боргом під ставку."
			}
			out = append(out, state.Task{
				ID: "card-overspend-" + d.Name, Sev: sevNow, Rank: 2, Kind: "debt",
				Title: fmt.Sprintf("«%s»: бракує %s до безпечного нуля",
					d.Name, owed(-st.Free)),
				Why:       why + ", а піти з неї має " + strings.Join(parts, " і ще ") + "." + after,
				Action:    actPayCard,
				AmountUAH: state.Major(cardAmountUAH(-st.Free, cur), money.UAH),
			})
		}

		// Вихід із ліміту: зʼявляється лише тоді, коли темп НЕ ВСТИГАЄ до
		// названої дати. Коли встигає — задачі немає, і це правильно:
		// черга рішень не місце для «усе гаразд».
		// План виходу СПІЛЬНИЙ на всі картки, тож задача ставиться один
		// раз — при першій із них. Інакше та сама вимога зʼявилась би в
		// черзі стільки разів, скільки карток, і читалась як кілька різних.
		whose := "" // чия звірка: у виході кілька карток, у решті задач вона одна
		if exit != nil && len(exit.Cards) > 0 && exit.Cards[0] == d.Name &&
			exit.ShortPerMonthUAH.Major() > 0 {
			if len(exit.Cards) > 1 {
				whose = " «" + d.Name + "»"
			}
			why := fmt.Sprintf(
				"Щоб вивести в нуль %s до %s, треба звільняти %s на місяць — тобто "+
					"витрачати не більше %s. Зараз виходить на %s більше.",
				strings.Join(exit.Cards, " і "), dayMonthYear(exit.ExitBy), mt.uah(exit.NeedPerMonthUAH.Major()),
				mt.uah(exit.SpendCapUAH.Major()), mt.uah(exit.ShortPerMonthUAH.Major()))
			if exit.ETADate != "" {
				why += " За нинішнім темпом вихід буде " + dayMonthYear(exit.ETADate) + "."
			} else {
				why += " За нинішнім темпом виходу не буде взагалі: витрати зʼїдають усе, що приходить."
			}
			out = append(out, state.Task{
				ID: "card-exit-" + d.Name, Sev: sevNow, Rank: 2, Kind: "debt",
				Title: "Не встигаєш вийти з лімітів до " + dayMonthYear(exit.ExitBy),
				Why:   why, Action: actPayCard,
				AmountUAH: exit.ShortPerMonthUAH,
			})
		}

		// Застаріла звірка лікується ПОКАЗОМ, а не блокуванням — той самий
		// підхід, що з ціною фонду (price_stale). Числа лишаються на
		// екрані, але вік названий.
		if st.MarkAgeDays > cardMarkStaleDays && !overdue {
			age := fmt.Sprintf("%d %s", st.MarkAgeDays, domain.Plural(int(st.MarkAgeDays), "день", "дні", "днів"))
			if len(out) > first {
				out[len(out)-1].Why += " Звірці" + whose + " вже " + age + " — спершу онови її: суми могли змінитись."
			} else {
				out = append(out, state.Task{
					ID: "card-mark-stale-" + d.Name, Sev: sevWatch, Rank: 20, Kind: "debt",
					Title: fmt.Sprintf("Звірити «%s»: числам %s", d.Name, age),
					Why: "Баланс кредитки рухається щодня. Пороги, «вільно» і черга погашення " +
						"стоять на цій звірці, тож місячної давнини число — це вже спогад.",
					Action: actPayCard,
				})
			}
		}
	}
	return out
}

// cardAmountUAH — сума задачі числом, і лише в гривні (довід при
// виклику).
func cardAmountUAH(minor int64, cur string) float64 {
	if cur != money.UAH {
		return 0
	}
	return domain.Round2(float64(minor) / 100)
}

// debtMoney — сума, яку треба СПЛАТИТИ: спершу у валюті боргу, у дужках — та
// сама у валюті звітності («80 000,00 ₴ (1 777,78 $)»). Решта прози пишеться
// одразу у валюті звітності (moneyText), а тут цього не досить: переказ роблять
// у гривні, і долари довелось би перекладати назад у голові (власник, 2026-12-29).
// Валюта та сама — дужок немає; немає й тоді, коли курсу боргу не знаємо.
//
// rates — курси документа, гривень за одиницю.
func debtMoney(mt moneyText, rates map[string]float64, minor int64, cur string) string {
	v := float64(minor) / 100
	own := curText(v, cur)
	if cur != money.UAH {
		v *= rates[cur]
	}
	if mt.code == cur || v <= 0 {
		return own
	}
	return own + " (" + mt.uah(v) + ")"
}

// cardUrgentDays — за скільки днів до дати платіж стає справою СЬОГОДНІ. Доти
// він «скоро», і сказати про гроші, які вже на картці, мусить перевитрата.
const cardUrgentDays = 7

// cardMarkStaleDays — з якого віку звірка перестає бути виміром.
//
// Два тижні, а не місяць: пільговий цикл місячний, і звірка, старша за
// півцикла, не встигає попередити про той самий цикл, про який говорить.
const cardMarkStaleDays = 14

// rebalanceTask — валюта нижче цільової частки настільки, що бракує
// бодай одного квитка (найдешевшого паперу чи мінімального вкладу в ній).
//
// Поріг — не вигаданий відсоток, а сама одиниця входу: відхилення, менше
// за квиток, виправити нічим, і задача про нього була б шумом, який
// щоранку каже «зроби те, чого зробити не можна». Готові числа — з
// rebalance (state_rebalance.go), своєї арифметики тут немає.
//
// Перебір (частка вище цілі) задачі не дає навмисно: продавати заради
// частки застосунок не радить, а нові гроші однаково підуть у дефіцитну
// валюту — про це скаже та сама задача з іншого боку.
func rebalanceTask(doc *state.Doc) (state.Task, bool) {
	var worst *state.RebalanceRow
	for i := range doc.Rebalance {
		r := &doc.Rebalance[i]
		if r.Dimension != "" && r.Dimension != "currency" {
			continue
		}
		if r.BondCostUAH.Major() <= 0 || r.DeficitUAH.Major() < r.BondCostUAH.Major() {
			continue
		}
		if worst == nil || r.DeficitUAH.Major() > worst.DeficitUAH.Major() {
			worst = r
		}
	}
	if worst == nil {
		return state.Task{}, false
	}
	why := "Бракує щонайменше одного квитка в цій валюті — відхилення вже " +
		"можна виправити новими грошима."
	return state.Task{
		ID: "rebalance-" + worst.Currency, Sev: sevWatch, Rank: 12,
		Title: fmt.Sprintf("%s нижче цілі: %s%% проти %s%%", worst.Currency,
			pct1(worst.CurrentPct), pct1(worst.TargetPct)),
		Why:       why,
		Action:    actReviewRebalance,
		AmountUAH: worst.DeficitUAH,
	}, true
}

// pct1 — відсоток з одним знаком і українською комою.
func pct1(v float64) string {
	return strings.Replace(fmt.Sprintf("%.1f", v), ".", ",", 1)
}
