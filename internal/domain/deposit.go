package domain

import (
	"cmp"
	"slices"
	"sort"
	"strconv"
	"strings"

	money "github.com/Rhymond/go-money"
)

// Банківський строковий вклад.
//
// Третій інструмент поряд з ОВДП і фондами. Від облігації відрізняється
// тим, що НЕ має вторинного ринку (тобто ні ціни, ні дюрації) і що
// відсотки ОПОДАТКОВУЮТЬСЯ — купон ОВДП звільнений, а відсотки вкладу ні.
// Від фонду — тим, що має відомий наперед графік і фіксовану ставку, а не
// нерегулярну оцінку з останньої виплати.
//
// Коротко: розклад, як в облігації, але оподаткований, як фонд, і без
// вторинного ринку. Тому власна таблиця й модель, а не втискання в lots
// чи fund_ops.
//
// СЮДИ Ж ЛЯГАЄ РОЗДРІБНА КОРПОРАТИВНА ОБЛІГАЦІЯ (NovaPay і подібні), і
// слово «банківський» вище через це неточне — установа може бути й
// небанківською. Довід той самий, що й для вкладу: покупець обирає строк
// і ставку в момент купівлі, дохід із тілом приходить у кінці, вторинного
// ринку для нього немає, податок такий самий.
//
// Чому НЕ фонд, хоч Inzhur MilTech — теж корпоративні облігації всередині.
// Фонд у цій моделі — рядок ДОВІДНИКА: одна назва, одна close_date, одна
// обіцяна ставка на всіх, а вартість береться з ціни сертифіката. Для
// сертифіката це правда. Тут строк і ставка — властивість ЗАПИСУ, різна в
// кожної купівлі, тож довідник довелося б заводити на кожну угоду, а ціну,
// якої ніхто не котирував, — вигадувати (див. LastPrice у funds.go).
//
// Чому не окремий вид. Усе, чим корпоративна відрізняється від банківської,
// модель уже вміє сказати полями: Revocable=false — грошей достроково не
// забрати; TaxBP — своя ставка; Bank — контрагент, який іде в ліміт
// концентрації нарівні з брокером (state_builder.go). Гарантії ФГВФО в
// моделі немає й для банків, тож окремого прапорця «негарантований» тут
// теж немає: він не мав би за собою жодної арифметики.

// DepositPayout — коли банк виплачує відсотки.
type DepositPayout string

const (
	PayoutEnd       DepositPayout = "end"       // усі відсотки в кінці строку
	PayoutMonthly   DepositPayout = "monthly"   // щомісяця на рахунок
	PayoutQuarterly DepositPayout = "quarterly" // щокварталу на рахунок
)

// TaxBPByLaw — ставка податку вкладу «за законом»: не число в записі, а
// ставка на дату кожної виплати (DepositTaxBPOn). Сентинел, бо закон
// змінювався: число, збережене в записі, мовчки брехало б про виплати по
// інший бік зміни.
const TaxBPByLaw int64 = -1

// depositMilitaryLevyRaise — з цього дня військовий збір із відсотків
// вкладів 5% замість 1,5%: ставка ПДФО+ВЗ 23% замість 19,5%.
const depositMilitaryLevyRaise Date = "2024-12-01"

// DepositTaxBPOn — ставка податку на відсотки вкладу за законом на дату
// виплати: ПДФО 18% + військовий збір.
func DepositTaxBPOn(on Date) int64 {
	if on.Before(depositMilitaryLevyRaise) {
		return 1950
	}
	return 2300
}

// taxBPOn — ставка цього вкладу для виплати on: задана в записі, а якщо
// «за законом» — законна на ту дату.
func (d Deposit) taxBPOn(on Date) int64 {
	if d.TaxBP >= 0 {
		return d.TaxBP
	}
	return DepositTaxBPOn(on)
}

// CurrentTaxBP — ставка для ПОРІВНЯННЯ ставок (нетто-ставка, ефективна
// ставка, поради): та, що діятиме на погашенні. Для заданої вручну — вона
// сама.
func (d Deposit) CurrentTaxBP() int64 { return d.taxBPOn(d.MaturityDate) }

// NetRate — річна ставка вкладу ПІСЛЯ податку, часткою (0.129 = 12.9%).
//
// Одна формула на весь застосунок. Доти вона стояла в трьох місцях —
// у таблиці вкладів і двічі в помічнику реінвесту (для поповнення
// наявного й для «нового вкладу»), — і в одному з них поруч висів
// коментар-прохання, щоб вони не розійшлись. Прохання — не механізм.
//
// Аргументи в базисних пунктах ×100, як вони й лежать у Deposit: ставка
// 16.5% це 1650, податок 23% це 2300.
func NetRate(rateBP, taxBP int64) float64 {
	return float64(rateBP) / 10000 * (1 - float64(taxBP)/10000)
}

// Deposit — один вклад.
//
// Суми (Principal, ClosedAmount) — мінорні одиниці валюти вкладу.
// RateBP — річна ставка × 100 (16.5% = 1650), як RateBP у Bond.
// TaxBP — ставка податку на відсотки × 100 (23% = 2300), або TaxBPByLaw
// (−1) — «за законом», ставкою на дату кожної виплати. Зберігаємо
// саме СТАВКУ, а не суму: відсотки рахуються з контракту, тож і податок з
// них рахується, а не вводиться (на відміну від фондів, де дивіденд
// нерегулярний і податок беруть фактом із виписки).
type Deposit struct {
	ID           int64
	Bank         string // рахунок, на якому лежить вклад (як Channel у лота)
	Currency     string
	Principal    int64
	RateBP       int64
	OpenDate     Date
	MaturityDate Date
	Payout       DepositPayout
	// Capitalized — відсотки додаються до тіла й далі теж приносять
	// відсоток. Має сенс лише при Payout=end: якщо відсотки й так щомісяця
	// йдуть на рахунок, капіталізувати нема чого.
	Capitalized bool
	TaxBP       int64
	// ClosedDate/ClosedAmount — дострокове розірвання. Закритий вклад
	// живе за ФАКТОМ, а не за формулою: банк перерахував відсотки за
	// штрафною ставкою й видав суму, яку користувач і вводить (як фактичну
	// ціну при продажу лота). Штрафну ставку ми не рахуємо. "" = діє.
	ClosedDate   Date
	ClosedAmount int64
	Note         string
	// Replenishable — чи приймає вклад поповнення. Впливає лише на ПОРАДИ:
	// помічник реінвесту пропонує докласти тільки в такий вклад. Сам запис
	// поповнення прапорцем не обмежений — дані завжди сильніші за
	// налаштування, і виправляти факт через галочку було б дивно.
	Replenishable bool
	// IsReserve — цей вклад є ПОДУШКОЮ, а не інвестицією.
	//
	// Впливає на те, до якого капіталу він належить: тіло йде в резерв, а
	// не у вклади, тобто виходить зі знаменника видів (у подушки своя,
	// абсолютна ціль у місяцях витрат) і перестає бути кандидатом
	// реінвесту. Аргумент останнього написаний у шапці handlers_reserve.go:
	// злиття цих грошей із купівельною спроможністю змусило б помічника
	// радити папір за аварійні гроші.
	IsReserve bool
	// GoalID — цей вклад належить ЦІЛІ НАКОПИЧЕННЯ. 0 = нічий, тобто
	// звичайна інвестиція.
	//
	// Дзеркало IsReserve, але ПОСИЛАННЯ, а не прапорець, і це не деталь
	// реалізації: подушка одна, тож їй вистачає булевого поля, а цілей
	// багато — «на авто» і «на ремонт» лежать різними вкладами. Прапорець
	// не зміг би сказати, ЧИЇ це гроші, а розрив, темп і прогрес
	// рахуються по кожній цілі окремо.
	//
	// Наслідки ті самі, що в IsReserve: тіло йде в Capital.GoalsUAH
	// замість вкладів, вклад виходить зі знаменника видів і перестає бути
	// кандидатом реінвесту. Взаємовиключність із IsReserve стереже
	// хендлер, а не БД (0062).
	GoalID int64
	// Revocable — договір дозволяє забрати гроші ДОСТРОКОВО.
	//
	// Властивість договору, а не строку, і саме тому окреме поле. За ЦКУ
	// строковий вклад фізособи безвідкличний: дострокове повернення
	// можливе лише там, де це прямо написано. Тому дефолт — false, і він
	// же дорівнює тому, як застосунок трактував усі вклади доти.
	//
	// У подушці ця різниця вирішує все. Відкличний вклад — ШТРАФ: тіло
	// повернуть, відсотки згорять, гроші дістати можна. Безвідкличний —
	// справжній ЗАМОК до дати погашення, і подушка, замкнена глибше, ніж
	// витрачається, не подушка взагалі.
	//
	// Розмір штрафу тут НЕ рахується й не зберігається: штрафну ставку
	// знає банк, а ClosedAmount вводиться фактом (див. коментар вище).
	// Вигадати її означало б поставити в найважливіше місце число, якого
	// не буває.
	Revocable bool
	// Topups — ручні поповнення вкладу. Кожне докладання росте тіло від
	// своєї дати, і відсотки далі йдуть на більший баланс. Записи, а не
	// припущення: пропущений місяць не роздуває числа.
	Topups []DepositTopup
	// Marks — позначки «Отримано»: виплата, що прийшла раніше за графік, належить
	// дню позначки (довід при Payment.Came). Ставить сховище.
	Marks MarkDays
}

// early — день, коли виплата графіка on прийшла раніше за нього; інакше порожньо.
func (d Deposit) early(on Date) Date { return d.Marks.Early(d.SyntheticISIN(), on) }

// came — день, яким виплата графіка on стала грошима.
func (d Deposit) came(on Date) Date { return cmp.Or(d.early(on), on) }

// Returned — якого дня тіло повернулось чи повернеться за договором.
func (d Deposit) Returned() Date { return d.came(d.MaturityDate) }

// DepositTopup — одне поповнення вкладу. Amount — мінорні, у валюті вкладу.
type DepositTopup struct {
	ID        int64
	DepositID int64
	Date      Date
	Amount    int64
}

// BalanceAt — тіло вкладу, накопичене до дати on (включно): початкове
// плюс усі поповнення з датою ≤ on. Без поповнень дорівнює Principal, тож
// уся решта логіки на вкладах без топапів поводиться як раніше.
func (d Deposit) BalanceAt(on Date) int64 {
	b := d.Principal
	for _, t := range d.Topups {
		if !t.Date.After(on) {
			b += t.Amount
		}
	}
	return b
}

// topupDatesIn — дати поповнень СТРОГО в (from, to), відсортовані: точки,
// де баланс стрибає всередині періоду нарахування.
func (d Deposit) topupDatesIn(from, to Date) []Date {
	var out []Date
	for _, t := range d.Topups {
		if from.Before(t.Date) && t.Date.Before(to) {
			out = append(out, t.Date)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i] < out[j] })
	return out
}

// topupsBetween — сума поповнень у (from, to] (from виключно, to включно).
func (d Deposit) topupsBetween(from, to Date) int64 {
	var sum int64
	for _, t := range d.Topups {
		if from.Before(t.Date) && !to.Before(t.Date) {
			sum += t.Amount
		}
	}
	return sum
}

// accruedInterest — брутто прості відсотки за (from, to] на балансі, що
// росте: проміжок ділиться датами поповнень, на кожному сегменті відсоток
// рахується від балансу на його початку.
func (d Deposit) accruedInterest(from, to Date) int64 {
	var gross int64
	segStart := from
	for _, t := range d.topupDatesIn(from, to) {
		gross += simpleInterest(d.BalanceAt(segStart), d.RateBP, DaysBetween(segStart, t))
		segStart = t
	}
	gross += simpleInterest(d.BalanceAt(segStart), d.RateBP, DaysBetween(segStart, to))
	return gross
}

// EffectiveNetRate — ЕФЕКТИВНА річна ставка вкладу після податку, часткою.
//
// # НАВІЩО ВОНА, КОЛИ ПОРУЧ Є NetRate
//
// NetRate віддає ПРОСТУ номінальну ставку з договору, і як опис договору
// вона правильна. Але поруч у тій самій сортованій колонці «Що купити» і
// в тому самому зваженому blendedYield стоїть YTM облігації — а це IRR,
// тобто ставка ЕФЕКТИВНА. Два різні означення річної ставки в одній
// колонці, і похибка йде в обидва боки:
//
//   - тризначний вклад із виплатою в кінці БЕЗ капіталізації нараховує
//     прості відсотки за весь строк, тобто 16% × 3 роки = 48%, а це
//     13.9% ефективних. Показувався як 16% — завищення на 2.1 в.п.;
//   - вклад із щомісячною виплатою під 16% дає ~17.2% ефективних, бо
//     виплати приходять раніше. Показувався як 16% — заниження на 1.2 в.п.
//
// Тайбрейкери компаратора порад спрацьовують на різниці 0.01 в.п., тобто
// похибка була на два порядки більша за роздільну здатність рейтингу.
//
// # ЧОМУ IRR, А НЕ ФОРМУЛА НА КОЖЕН ВИПАДОК
//
// Випадків троє (кінець строку, кінець строку з капіталізацією,
// періодичні виплати), у кожного своя арифметика, і вся вона вже написана
// в interestPayments. Три окремі формули поруч із нею означали б друге
// означення того самого договору — рівно те, від чого застерігає розбір у
// state/capital.go. IRR же питає в самого графіка виплат і збігається з
// тим, як міряється облігація, за побудовою: це та сама XIRR.
//
// Той самий недуг у фондів лікує CompoundFromSimple (accum.go). Тут вона
// не годиться саме через періодичні виплати: вона знає лише «скільки
// всього за N років», а не КОЛИ гроші приходять.
//
// # ЩО СЮДИ НЕ ВХОДИТЬ І ЧОМУ
//
// Поповнення. Ставка — властивість ДОГОВОРУ, а не того, скільки грошей
// туди встигли докласти: докладене йде під ті самі умови, і рахувати
// «ставку цього конкретного вкладу разом із його історією» означало б
// давати двом однаковим договорам різні числа в колонці, яка їх порівнює.
//
// Штрафна ставка дострокового розірвання. Її знає банк (див. ClosedDate).
//
// Порожній результат IRR (битий строк, від'ємне тіло) відкочується на
// NetRate: гірше показати просту ставку, ніж не показати жодної.
func (d Deposit) EffectiveNetRate() float64 {
	if d.RateBP <= 0 || d.Principal <= 0 || !d.MaturityDate.After(d.OpenDate) {
		return NetRate(d.RateBP, d.CurrentTaxBP())
	}
	// Копія БЕЗ поповнень — довід вище. Решта полів визначає гроші.
	c := Deposit{
		Currency: d.Currency, Principal: d.Principal, RateBP: d.RateBP,
		OpenDate: d.OpenDate, MaturityDate: d.MaturityDate,
		Payout: d.Payout, Capitalized: d.Capitalized, TaxBP: d.TaxBP,
	}
	flows := []Flow{{Date: c.OpenDate, Amount: -c.Principal}}
	for _, p := range c.interestPayments() {
		flows = append(flows, Flow{Date: p.Date, Amount: p.Net()})
	}
	// Тіло повертається в кінці строку. Для виплати в кінці воно приходить
	// тією ж датою, що й відсотки, — XIRR це витримує: однакова дата дає
	// однаковий дисконт, і два потоки складаються.
	flows = append(flows, Flow{Date: c.MaturityDate, Amount: c.Principal})
	r, err := XIRR(flows)
	if err != nil {
		return NetRate(d.RateBP, d.CurrentTaxBP())
	}
	return r
}

// Earmarked — гроші вкладу вже комусь обіцяні: подушці або цілі.
//
// Одне питання, на яке трьом місцям потрібна та сама відповідь — поділ
// капіталу (state_builder.go), ліквідність (state_risk.go) і перелік
// порад (engine/reinvest.go). Доти кожне питало «IsReserve», і поява
// цілей зробила б із трьох перевірок шість, які мовчки розійшлися б на
// першій же правці.
//
// Назва не «не інвестиція»: цільовий вклад цілком собі заробляє, і саме
// заради цього його й завели. Він просто не є ВІЛЬНИМИ грішми, а
// помічник реінвесту питає саме про них.
func (d Deposit) Earmarked() bool { return d.IsReserve || d.GoalID != 0 }

// Active — чи вклад ще діє (не розірваний і не погашений на дату asOf).
func (d Deposit) Active(asOf Date) bool {
	if d.ClosedDate != "" {
		return false
	}
	return !d.MaturityDate.Before(asOf)
}

// simpleInterest — прості відсотки на base за period днів, ACT/365, у
// мінорних одиницях (брутто, до податку).
func simpleInterest(base, rateBP int64, days int) int64 {
	if days <= 0 || base <= 0 {
		return 0
	}
	return base * rateBP * int64(days) / (10000 * 365)
}

// interestDates — дати виплат відсотків від OpenDate до MaturityDate за
// кроком payout (місяць / квартал). Остання дата — рівно MaturityDate,
// навіть якщо крок у неї не влучає: банк доплачує залишок за строком.
func (d Deposit) interestDates() []Date {
	step := 0
	switch d.Payout {
	case PayoutMonthly:
		step = 1
	case PayoutQuarterly:
		step = 3
	default:
		return []Date{d.MaturityDate} // end: одна виплата в кінці
	}
	// Від ПОЧАТКОВОЇ дати, з притиском до кінця місяця: вклад від 31-го
	// платить 28 (29) лютого, 31 березня, 30 квітня — а не 3 березня й далі
	// третього числа, як давав ланцюжок AddMonths із переповненням.
	var dates []Date
	for k := 1; ; k++ {
		cur := d.OpenDate.AddMonthsClamp(k * step)
		if !cur.Before(d.MaturityDate) {
			break
		}
		dates = append(dates, cur)
	}
	dates = append(dates, d.MaturityDate)
	return dates
}

// DepositSchedule — МАЙБУТНІ потоки вкладу від asOf: відсотки (нетто,
// після податку) і повернення тіла на дату погашення.
//
// Закритий вклад майбутніх потоків не має: його розірвання — минула
// подія, і сума вже на рахунку. Так само нічого не повертаємо для вкладу,
// що вже погасився до asOf.
//
// Потоки — CashflowItem із синтетичним ISIN "deposit:<id>": так вони
// лягають у той самий календар і ту саму механіку статусів, що й купони,
// без окремої таблиці. Type: PayCoupon для відсотків, PayRedemption для
// тіла.
func DepositSchedule(d Deposit, asOf Date) []CashflowItem {
	if !d.Active(asOf) {
		return nil
	}
	var out []CashflowItem
	// Відсотки на дату asOf і пізніше: минулі у майбутнє не входять.
	for _, cf := range d.interestFlows() {
		if !cf.Date.Before(asOf) {
			out = append(out, cf)
		}
	}
	// Повернення НАКОПИЧЕНОГО тіла (початкове + усі поповнення) на дату
	// погашення. Active гарантує, що вона ≥ asOf.
	out = append(out, CashflowItem{Date: d.MaturityDate, Early: d.early(d.MaturityDate), ISIN: d.SyntheticISIN(),
		Type: PayRedemption, Amount: money.New(d.BalanceAt(d.MaturityDate), d.Currency)})
	return out
}

// DepositInterest — одна виплата відсотків: скільки нарахував банк, що
// забрав податок і що дійшло на рахунок.
//
// Тримаються разом навмисно. Графік і календар показують НЕТТО (саме
// стільки надійде), а податковий звіт питає БРУТТО — і виводити одне з
// одного діленням означало б накопичувати похибку округлення на кожній
// виплаті. Рахуємо обидва там, де відомий кожен інтервал.
type DepositInterest struct {
	Date  Date
	Gross int64
	Tax   int64
}

// Net — те, що дійде на рахунок.
func (i DepositInterest) Net() int64 { return i.Gross - i.Tax }

// interestPayments — усі виплати відсотків за ВЕСЬ строк, без огляду на
// asOf і статус розірвання. Спільне ядро: графік (DepositSchedule)
// фільтрує його по даті, XIRR (DepositFlows) бере реалізовані, а
// податковий звіт — брутто. Тіло сюди не входить.
func (d Deposit) interestPayments() []DepositInterest {
	var out []DepositInterest
	add := func(date Date, gross int64) {
		if gross <= 0 {
			return
		}
		// Округлення донизу цілочисельним діленням: копійка похибки на
		// вклад тут дешевша за плутанину з half-to-even у контексті, де
		// сам податок — оцінка.
		tax := gross * d.taxBPOn(date) / 10000
		if gross-tax > 0 {
			out = append(out, DepositInterest{Date: date, Gross: gross, Tax: tax})
		}
	}
	if d.Payout == PayoutEnd {
		// Одна виплата в кінці. Капіталізація — складний відсоток помісячно
		// до погашення; без неї — прості за весь строк на балансі, що росте.
		gross := d.accruedInterest(d.OpenDate, d.MaturityDate)
		if d.Capitalized {
			gross = d.compoundInterestTo(d.MaturityDate)
		}
		add(d.MaturityDate, gross)
		return out
	}
	// Періодичні виплати: прості відсотки на баланс за кожен проміжок.
	//
	// Докладене вже після того, як виплата прийшла раніше за графік, її не міняє:
	// його відсотки за ці дні (late) несе перша з тих, що ще попереду.
	prev, late := d.OpenDate, int64(0)
	for _, pd := range d.interestDates() {
		gross := d.accruedInterest(prev, pd)
		if on := d.early(pd); on != "" && pd != d.MaturityDate {
			before := d
			before.Topups = slices.DeleteFunc(slices.Clone(d.Topups), func(t DepositTopup) bool { return !t.Date.Before(on) })
			paid := before.accruedInterest(prev, pd)
			gross, late = paid, late+gross-paid
		} else {
			gross, late = gross+late, 0
		}
		add(pd, gross)
		prev = pd
	}
	return out
}

// interestFlows — ті самі виплати у вигляді потоків (нетто).
func (d Deposit) interestFlows() []CashflowItem {
	isin := d.SyntheticISIN()
	out := make([]CashflowItem, 0, 4)
	for _, p := range d.interestPayments() {
		out = append(out, CashflowItem{Date: p.Date, Early: d.early(p.Date), ISIN: isin,
			Type: PayCoupon, Amount: money.New(p.Net(), d.Currency)})
	}
	return out
}

// PaidBeforeClose — виплати відсотків розірваного вкладу, що прийшли ДО
// розірвання: вони вже лежать на рахунку, і розірвання їх не повертає.
// Порожньо для діючого вкладу.
//
// Доти розірваний вклад у гаманці, русі грошей і XIRR давав лише тіло
// розірвання, а весь графік пропускався — разом із відсотками, що
// надійшли за місяці до того. Запис розірвання тоді зменшував баланс
// банку заднім числом на суму всіх виплат. Виплата в сам день розірвання
// сюди не входить: її, якщо була, несе сума розірвання. Відмічена раніше за
// графік — інша річ: того дня вона вже була в грошах (paidBeforeClose).
func (d Deposit) PaidBeforeClose() []CashflowItem {
	if d.ClosedDate == "" {
		return nil
	}
	var out []CashflowItem
	for _, cf := range d.interestFlows() {
		if d.paidBeforeClose(cf.Date) {
			out = append(out, cf)
		}
	}
	return out
}

// paidBeforeClose — чи виплата графіка on встигла прийти до розірвання. Остання —
// ніколи: вона приходить разом із тілом, а в розірваного тіло несе сума розірвання.
func (d Deposit) paidBeforeClose(on Date) bool {
	if early := d.early(on); early != "" && on != d.MaturityDate {
		return !early.After(d.ClosedDate)
	}
	return on.Before(d.ClosedDate)
}

// DepositInterestEvents — податкові події вкладу за весь його час: кожна
// виплата відсотків зі своєю датою за графіком (під ставку того дня).
//
// Розірваний вклад дає виплати ДО розірвання (графікових після нього не
// існувало) і відсотки в сумі розірвання: банк видає їх нетто, понад
// тіло, тож брутто відновлюється за ставкою на ту дату. Доти звіт брав
// повний договірний графік і для розірваного вкладу — показував рік
// відсотків і податку, яких не було.
//
// Чи виплата вже НАДІЙШЛА і якого дня (дата минула чи позначка), вирішує той,
// хто кличе: домен не знає ні сьогодні, ні позначок. Через це немає тут і вікна
// звіту: рік міряють днем приходу, а не датою графіка.
func DepositInterestEvents(d Deposit) []DepositInterest {
	var out []DepositInterest
	for _, p := range d.interestPayments() {
		if d.ClosedDate != "" && !d.paidBeforeClose(p.Date) {
			continue
		}
		out = append(out, p)
	}
	if d.ClosedDate != "" {
		if net := d.ClosedAmount - d.BalanceAt(d.ClosedDate); net > 0 {
			rate := d.taxBPOn(d.ClosedDate)
			gross := net
			if rate > 0 && rate < 10000 {
				// Округлення вгору: брутто, з якого після податку лишається
				// рівно net.
				gross = (net*10000 + (10000 - rate) - 1) / (10000 - rate)
			}
			out = append(out, DepositInterest{Date: d.ClosedDate, Gross: gross, Tax: gross - net})
		}
	}
	return out
}

// DepositCashflows — майбутні потоки ВСІХ вкладів від asOf, відсортовані.
// Лягають у той самий календар, що й купони.
func DepositCashflows(deposits []Deposit, asOf Date) []CashflowItem {
	var out []CashflowItem
	for _, d := range deposits {
		out = append(out, DepositSchedule(d, asOf)...)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Date < out[j].Date })
	return out
}

// DepositLadder — повернення тіла вкладів по роках погашення, окремо по
// валютах: у драбину поряд із номіналом ОВДП. Розірвані й погашені вклади
// тіла в майбутньому не повертають, тож не входять.
func DepositLadder(deposits []Deposit, asOf Date) []LadderEntry {
	type key struct {
		year int
		cur  string
	}
	agg := map[key]int64{}
	for _, d := range deposits {
		if !d.Active(asOf) {
			continue
		}
		agg[key{d.MaturityDate.Year(), d.Currency}] += d.BalanceAt(d.MaturityDate)
	}
	out := make([]LadderEntry, 0, len(agg))
	for k, v := range agg {
		out = append(out, LadderEntry{Year: k.year, Currency: k.cur, Nominal: v})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Year != out[j].Year {
			return out[i].Year < out[j].Year
		}
		return out[i].Currency < out[j].Currency
	})
	return out
}

// compoundInterestTo — брутто-відсоток від відкриття до end (погашення —
// для виплати, сьогодні — для накопиченого) при помісячній
// капіталізації: тіло щомісяця приростає на простий відсоток за той
// місяць і далі теж приносить відсоток. Повертає САМ відсоток — різницю
// між кінцевим балансом і всім внесеним тілом (початкове + поповнення).
//
// Поповнення місяця додаються до бази ПІСЛЯ нарахування відсотка того
// місяця, тобто починають працювати з наступного місяця. Це трохи
// консервативно (докладене мід-місяця не заробляє частину місяця), зате
// просто й ніколи не завищує.
func (d Deposit) compoundInterestTo(end Date) int64 {
	base := d.Principal
	prev := d.OpenDate
	// Той самий графік місяців, що й у виплат (interestDates): від початкової
	// дати з притиском до кінця місяця.
	for k := 1; ; k++ {
		cur := d.OpenDate.AddMonthsClamp(k)
		if !cur.Before(end) {
			break
		}
		base += simpleInterest(base, d.RateBP, DaysBetween(prev, cur))
		base += d.topupsBetween(prev, cur)
		prev = cur
	}
	base += simpleInterest(base, d.RateBP, DaysBetween(prev, end))
	base += d.topupsBetween(prev, end)
	return base - d.BalanceAt(end)
}

// AccruedNet — відсотки, НАРАХОВАНІ від останньої виплати (чи відкриття)
// до asOf, ще не виплачені, нетто після податку за ставкою дня наступної
// виплати. Мінорні одиниці валюти вкладу; нуль для закритого, погашеного
// чи ще не відкритого, а після виплати, що прийшла раніше за графік, — до її
// дати: ці відсотки вже в грошах.
//
// Дзеркало накопиченого купона облігацій (рішення власника, 2026-09-23):
// капітал і XIRR рахують вклад не лише тілом. Без цього вклад із виплатою
// в кінці до погашення показував дохідність близько нуля, а в день
// погашення — стрибок; облігації від того ж вилікувано в раунді 2.
func (d Deposit) AccruedNet(asOf Date) int64 {
	if !d.Active(asOf) || !asOf.After(d.OpenDate) {
		return 0
	}
	prev, next := d.OpenDate, d.MaturityDate
	for _, p := range d.interestDates() {
		if d.came(p).After(asOf) {
			next = p
			break
		}
		prev = p
	}
	if !asOf.After(prev) {
		return 0 // виплата сьогодні — нарахованого понад неї немає
	}
	gross := d.accruedInterest(prev, asOf)
	if d.Payout == PayoutEnd && d.Capitalized {
		gross = d.compoundInterestTo(asOf)
	}
	return gross - gross*d.taxBPOn(next)/10000
}

// DepositISINPrefix — префікс синтетичного ключа вкладу.
const DepositISINPrefix = "deposit:"

// SyntheticISIN — ключ вкладу для календаря й статусів виплат. Вклад
// справжнього ISIN не має, тож синтезуємо стабільний із id.
func (d Deposit) SyntheticISIN() string {
	return DepositISINPrefix + strconv.FormatInt(d.ID, 10)
}

// IsDepositISIN — чи належить потік вкладу, а не облігації. Знадобилось,
// коли процентний ризик довелось рахувати роздільно: облігація має
// вторинний ринок і переоцінюється, вклад — ні, і рахувати йому просадку
// від зміни ставок означає вигадувати збиток, якого не буде.
func IsDepositISIN(isin string) bool {
	return strings.HasPrefix(isin, DepositISINPrefix)
}
