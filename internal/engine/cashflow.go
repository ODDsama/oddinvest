// Рух грошей, розкладений на події: підсумок місяця, рік, серія, податок.
//
// Події — той самий журнал руху на межі інструмента, що й «внесено» в
// документі стану (state_flows.go), лише у валюті звітності й із підписами,
// плюс рухи подушки й цілей. Рахунків застосунок не веде (ревізія 2026-10-03),
// тож поповнень, знять і конвертацій тут більше немає, а «внесено своїх»
// виводиться: покупки мінус виплати й виходи плюс подушка й цілі.

package engine

import (
	"context"
	"math"
	"sort"
	"strings"
	"time"

	"github.com/ODDsama/oddinvest/internal/domain"
	"github.com/ODDsama/oddinvest/internal/state"
	money "github.com/Rhymond/go-money"
)

// FlowEvent — один рух грошей у валюті звітності. Знак — з боку власника:
// плюс гроші повернулись до нього (виплата, вихід), мінус пішли в
// інструмент (покупка). У подушки й цілей — плюс відклав, мінус забрав.
type FlowEvent struct {
	Date domain.Date
	Kind string // income | purchase | moved | outside
	// Amount — мінорні одиниці валюти звітності курсом дня Date (dayRates);
	// Native — той самий рух у своїй валюті. Друге читає «Курс» дайджесту:
	// скільки внесене подорожчало відтоді.
	Amount   int64
	Native   int64
	Currency string
	Label    string
	// Principal — цей «дохід» є поверненням ТІЛА: погашення ОВДП або
	// тіло вкладу. Для звіту це той самий рух, що й купон, але заробітком
	// воно не є: гроші повернулись, а не прибули.
	Principal bool
	// Bought — на відкладене (FlowOutside) куплено папір чи вклад. «Дохід без
	// діла» така покупка закриває, як і звичайна; готівка під матрацом і лот,
	// переведений із портфеля, — ні.
	Bought bool
	// FromReserve — покупку оплачено готівкою резерву: доходу, що чекає, вона не
	// закриває.
	FromReserve bool
	// Moved — у FlowOutside це переведений лот, а не гроші; Back — instrFlow.Back,
	// у своїй валюті. З них SummarizeCash рахує Returned: скільки з Amount — гроші
	// купленого за готівку резерву, що ДО КІНЦЯ ПРОМІЖКУ лягли назад. Вільними вони
	// вже не є.
	Moved    bool
	Back     int64
	Returned int64
}

const (
	FlowIncome   = "income"
	FlowPurchase = "purchase"
	// FlowMoved — портфельний бік переведення лота в резерв, з плюсом: з
	// інструментів вийшло рівно те, що тим самим днем прийшло в резерв
	// (FlowOutside). Зворотного переведення не буває: зняти позначку резерву
	// означає, що лот ним ніколи й не був.
	FlowMoved = "moved"
	// FlowOutside — рух ПОЗА інструментами: у подушку чи ціль накопичення й
	// назад. Свої гроші, які людина відклала або забрала сама.
	FlowOutside = "outside"
)

// CashLog — рух грошей портфеля і курси, якими його переведено. Суми вже у
// валюті звітності, тож презентер їх не чіпає: рух мусить іти курсом свого
// дня, а не дня, яким датовано відповідь.
type CashLog struct {
	Events []FlowEvent
	day    dayRates
	// src, items, today — ті самі записи позиціями: ними рахуються обидва кінці
	// проміжку (Ends), рухи якого лежать в Events.
	src   *sources
	items []timelineItem
	today domain.Date
}

// CashEvents — усе, що рухало гроші через межу портфеля, окремими
// датованими подіями.
func (e *Engine) CashEvents(ctx context.Context) (CashLog, error) {
	today := domain.NewDate(time.Now())
	src, err := e.loadSources(ctx, today)
	if err != nil {
		return CashLog{}, err
	}
	in, err := flowInputsOf(src, today)
	if err != nil {
		return CashLog{}, err
	}
	flows, err := instrumentFlows(in)
	if err != nil {
		return CashLog{}, err
	}
	var out []FlowEvent
	add := func(ev FlowEvent, minor int64, cur string) {
		ev.Amount, ev.Native, ev.Currency = src.day.conv(minor, cur, ev.Date), minor, cur
		if ev.Amount != 0 {
			out = append(out, ev)
		}
	}
	for _, f := range flows {
		if f.aside() {
			add(FlowEvent{Date: f.Date, Kind: FlowOutside, Label: f.Label, Bought: !f.Moved, Moved: f.Moved,
				FromReserve: f.FromReserve}, -f.Amount, f.Currency)
			continue
		}
		// Продаж і розірвання для звіту — від'ємна покупка: вихід із
		// позиції, а не заробіток на ній.
		kind := FlowPurchase
		switch {
		case f.Kind == flowIncome:
			kind = FlowIncome
		case f.Moved:
			kind = FlowMoved
		}
		add(FlowEvent{Date: f.Date, Kind: kind, Label: f.Label, Principal: f.Principal, FromReserve: f.FromReserve,
			Back: f.Back}, f.Amount, f.Currency)
	}
	for _, op := range src.reserveMoves() {
		label := "у резерв"
		if op.Amount < 0 {
			label = strings.TrimSpace("з резерву " + src.reserveSpentOn(op))
		}
		add(FlowEvent{Date: op.Date, Kind: FlowOutside, Label: label}, op.Amount, op.Currency)
	}
	goalName := map[int64]string{}
	for _, g := range src.goals {
		goalName[g.ID] = g.Name
	}
	for _, op := range src.goalOps {
		label := "у ціль " + goalName[op.GoalID]
		if op.Amount < 0 {
			label = "з цілі " + goalName[op.GoalID]
		}
		add(FlowEvent{Date: op.Date, Kind: FlowOutside, Label: label}, op.Amount, op.Currency)
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Date < out[j].Date })
	items, _, err := timelineItems(src, today)
	return CashLog{Events: out, day: src.day, src: src, items: items, today: today}, err
}

// taxLine — рядок звіту про податок: один вид доходу.
type taxLine struct {
	Kind     string      `json:"kind"`
	Label    string      `json:"label"`
	GrossUAH state.Money `json:"gross_uah"`
	TaxUAH   state.Money `json:"tax_uah"`
	NetUAH   state.Money `json:"net_uah"`
	RatePct  float64     `json:"rate_pct"`
}

// TaxReport — відповідь /api/tax (api/handlers_reports.go).
type taxReport struct {
	// Year — 0, коли період заданий парою from/to, а не роком. Клієнту
	// це потрібно, щоб не підписувати довільний відрізок роком.
	Year int `json:"year,omitempty"`
	// DefaultYear — рік, який показують без вибору; ставить обробник, бо
	// правило про вибір періоду живе там (api/taxyear.go).
	DefaultYear int    `json:"default_year"`
	From        string `json:"from"`
	To          string `json:"to"`
	// Currency — завжди гривня, і сказано це явно (schema 3): податок
	// платиться в гривні за курсом на дату події, і звіт для декларації
	// у валюту звітності НЕ перекладається — єдиний такий маршрут.
	// Читач, який бере символ із summary.currency, тут мусить узяти цей.
	Currency string    `json:"currency"`
	GrossUAH float64   `json:"gross_uah"`
	TaxUAH   float64   `json:"tax_uah"`
	NetUAH   float64   `json:"net_uah"`
	RatePct  float64   `json:"rate_pct"`
	ByKind   []taxLine `json:"by_kind,omitempty"`
	// Звідки взялись гривневі числа. Читач має право знати, що це не
	// сьогоднішній курс, і наскільки в найгіршому разі відстала точка,
	// з якої курс узято: помісячний бекфіл на подіях 2019 року дає
	// відставання до тридцяти днів, і мовчати про це означало б
	// видавати оцінку за факт.
	FXBasis     string `json:"fx_basis"`
	FXMaxLagDay int    `json:"fx_max_lag_days,omitempty"`
	Note        string `json:"note,omitempty"`
	// FundGaps — місяці, у яких фонд мав заплатити (позиція була, день
	// виплати минув), а запису в журналі немає. Це НЕ дохід, який ми
	// оцінили: це зізнання, що виписку заведено не повністю. Купони
	// приходять із довідника НБУ самі, дивіденди — лише з виписки, тож
	// мовчати про пропуск означало б видавати два місяці за рік.
	FundGaps []fundGap `json:"fund_gaps,omitempty"`
}

// TaxReport — скільки з доходу забрала держава за [from, to].
//
// Скільки з доходу забрала держава. Асиметрія між інструментами вже
// зашита в real_pct, але відсотком її не відчуваєш: вклад під 16% і
// папір під 16% — це різні гроші, і рядок «податок з'їв N ₴» каже це
// пряміше за будь-яку ставку.
//
// Купон ОВДП звільнений від податку, дивіденд фонду оподатковується
// (нині 14% = ПДФО 9% + військовий збір 5%), відсотки вкладу теж (23%
// = ПДФО 18% + ВЗ 5%). Ставки НЕ зашиті: у фонду беремо фактично
// утримане з операції, у вкладу — ставку з самого вкладу.
func (e *Engine) TaxReport(ctx context.Context, year int, from, to domain.Date, now time.Time) (taxReport, error) {

	lots, sales, _, pays, err := e.Portfolio(ctx)
	if err != nil {
		return taxReport{}, err
	}
	statuses, err := e.st.PaymentStatuses(ctx)
	if err != nil {
		return taxReport{}, err
	}
	marks, err := e.st.PaymentMarkDays(ctx)
	if err != nil {
		return taxReport{}, err
	}
	today := domain.NewDate(now)
	inWindow := func(d domain.Date) bool { return !d.Before(from) && !d.After(to) }
	arrived := domain.Arrived(statuses, today)
	// received — якого дня гроші прийшли і чи належить цей день звіту. Саме день
	// приходу, як у журналі руху: січневий купон, відмічений у грудні, «Рік»
	// показує в грудні, і податок за інший рік розповідав би про ті самі гроші
	// інакше.
	received := func(isin string, scheduled domain.Date) (domain.Date, bool) {
		on := marks.Arrival(isin, scheduled, today)
		return on, arrived(isin, scheduled) && inWindow(on)
	}

	// Курс НА ДАТУ ПОДІЇ, а не сьогоднішній (fx_asof.go). Доти всі валютні
	// суми переводились одним поточним курсом: на портфелі, де долар
	// купували по 27, а дивляться на нього по 44, податок за минулий рік
	// виходив у півтора раза більшим за реально сплачений.
	asOf := NewAsOfRates(e.st)
	var fxErr error
	uah := func(m *money.Money, on domain.Date) int64 {
		v, err := asOf.UAH(ctx, m, on)
		if err != nil && fxErr == nil {
			fxErr = err
		}
		return v
	}

	// bondTaxUAH — податок із купонів ОВДП. Нуль за законом: доходи з
	// державних облігацій звільнені і від ПДФО, і від військового збору.
	// Іменована константа замість голого нуля в рядку нижче — щоб було
	// видно, що це рішення законодавця, а не незаповнене поле.
	const bondTaxUAH int64 = 0

	var bondGross, bondAccrued, fundGross, fundTax, saleGross, saleTax, depGross, depTax int64

	// ОВДП: купони. Погашення — повернення власного тіла, не дохід.
	pastCF, err := domain.FuturePayments(pays, lots, sales, "1970-01-01")
	if err != nil {
		return taxReport{}, err
	}
	for _, cf := range pastCF {
		if on, ok := received(cf.ISIN, cf.Date); ok && cf.Type != domain.PayRedemption {
			bondGross += uah(cf.Amount, on)
		}
	}
	// НКД, сплачений при купівлі, — не дохід, а повернення власних грошей.
	// Купуючи папір усередині купонного періоду, платиш продавцю накопичений
	// купон у брудній ціні; купон, що приходить за кілька днів, повертає його
	// назад. Живий приклад, на якому це побачили: 7 паперів UA4000239081,
	// куплених 15 і 18 серпня 2026, дали купон 575,40 грн 26 серпня — а НКД у
	// їхній ціні був 548,77. Заробили 26,63, картка показувала всі 575,40, і
	// разом із нею брехала ставка внизу: 1,1% замість 9,3%.
	//
	// Знак ставиться ТУТ, один раз: bondAccrued тримає те, що покаже рядок.
	//
	// Фільтр received — той самий, що в циклі вище. Саме це тримає пару разом:
	// відрахування не може зʼявитись без купона, який воно гасить (інакше рядок
	// ОВДП пішов би в мінус). Немає лише перевірки на PayRedemption — елементи
	// купонодатовані за побудовою.
	accrued, err := domain.AccruedPaid(pays, lots, sales)
	if err != nil {
		return taxReport{}, err
	}
	for _, it := range accrued {
		if on, ok := received(it.ISIN, it.Date); ok {
			bondAccrued -= uah(it.Amount, on)
		}
	}
	// Фонди: беремо ФАКТИЧНО утримане, а не ставку. Ставка змінювалась і
	// ще змінюватиметься, а у виписці стоїть те, що забрали насправді.
	fundOps, err := e.st.ListFundOps(ctx)
	if err != nil {
		return taxReport{}, err
	}
	// Довідник — щоб знати день виплати й вид фонду: без них не відрізнити
	// пропущений місяць від фонду, який просто не платить (tax_coverage.go).
	fundRefs, err := e.st.ListFunds(ctx)
	if err != nil {
		return taxReport{}, err
	}
	// Дивіденди. Продаж сертифікатів рахується окремо нижче: у нього інша
	// база — не виручка, а прибуток.
	for _, op := range fundOps {
		if op.Kind != domain.FundDividend || !inWindow(op.Date) {
			continue
		}
		fundGross += uah(money.New(op.Amount, op.Currency), op.Date)
		fundTax += uah(money.New(op.Tax, op.Currency), op.Date)
	}
	// Продаж сертифікатів. База — ПРИБУТОК, а не виручка: 19 995,40 грн у
	// графі «Нараховано» сказали б, що ви заробили двадцять тисяч, тоді
	// як заробили сто вісімдесят одну.
	//
	// Собівартість проданого рахує domain.FundSales за FIFO — тією ж
	// конвенцією, що й брокер, і саме тому утримане сходиться з базою:
	// 41,77 грн = 23% від 181,60 у 2025-му, 1,58 = 23% від 6,88 у 2026-му.
	// Довід, чому тут FIFO, а в позиції середньозважена, написаний при
	// самій FundSales.
	//
	// Конвертації сюди не потрапляють: вихід із інструмента не відбувся, і
	// податку з них не тримали.
	for _, sale := range domain.FundSales(fundOps) {
		if !inWindow(sale.Date) {
			continue
		}
		// Збиток доходом не є й дивідендного не зменшує, тож у базу йде
		// лише додатний прибуток. Податок — завжди фактичний: якщо його
		// колись утримають зі збиткової угоди, краще побачити дивну
		// ставку, ніж загублену гривню.
		if sale.Gain > 0 {
			saleGross += uah(money.New(sale.Gain, sale.Currency), sale.Date)
		}
		saleTax += uah(money.New(sale.Tax, sale.Currency), sale.Date)
	}
	// Вклади: брутто й податок із того самого проходу, що й самі
	// відсотки — графік показує нетто, і ділити його назад означало б
	// накопичувати похибку.
	termDeposits, err := e.st.ListTermDeposits(ctx)
	if err != nil {
		return taxReport{}, err
	}
	for _, dep := range termDeposits {
		// Кожна виплата — окремою подією: зі своєю датою (курс того дня,
		// як у купонів і дивідендів) і лише коли вже НАДІЙШЛА. Доти відсотки
		// вікна зводились в одну суму за курсом кінця вікна, розірвання не
		// враховувалось, а поточний рік уже в вересні показував відсотки
		// жовтня–грудня. Ставка податку — на дату виплати (DepositTaxBPOn).
		for _, ev := range domain.DepositInterestEvents(dep) {
			if on, ok := received(dep.SyntheticISIN(), ev.Date); ok {
				depGross += uah(money.New(ev.Gross, dep.Currency), on)
				depTax += uah(money.New(ev.Tax, dep.Currency), on)
			}
		}
	}
	if fxErr != nil {
		return taxReport{}, fxErr
	}

	minor := func(v int64) float64 { return domain.Round2(float64(v) / 100) }
	mk := func(kind, label string, gross, tax int64) taxLine {
		l := taxLine{Kind: kind, Label: label,
			GrossUAH: state.Major(minor(gross), money.UAH), TaxUAH: state.Major(minor(tax), money.UAH), NetUAH: state.Major(minor(gross-tax), money.UAH)}
		// Ставку рахуємо лише на додатному брутто. Нуль тут не тільки рятує
		// від ділення на нуль: рядок відрахування (НКД) відʼємний, і ставка на
		// поверненні власних грошей — не мале число, а помилка категорії.
		if gross > 0 {
			l.RatePct = domain.Round2(float64(tax) / float64(gross) * 100)
		}
		return l
	}
	out := taxReport{
		Year: year, From: string(from), To: string(to),
		FXBasis:     "курс НБУ на дату події або найближчий попередній",
		FXMaxLagDay: asOf.maxLag,
	}
	coverNote, gaps := fundCoverage(fundOps, fundRefs, from, to, today)
	out.Note = joinNotes(asOf.Note(), coverNote)
	out.FundGaps = gaps
	for _, l := range []taxLine{
		// Нуль тут — не «податку немає в наших даних», а законодавче
		// звільнення: доходи з ОВДП не оподатковуються ні ПДФО, ні
		// військовим збором. Константа, а не літерал, щоб зміна закону
		// була одним правленням, а не полюванням по файлу.
		mk("bond", "Купони ОВДП", bondGross, bondTaxUAH),
		// Нуль податку тут — НЕ те саме звільнення, що рядком вище: повернення
		// власних грошей не має бази оподаткування взагалі. Тому літерал, а не
		// bondTaxUAH: змішати два різні нулі під одним іменем означало б, що
		// зміна закону про ОВДП мовчки поїде і сюди.
		//
		// Ключ bond_accrued — поверхня API, а не оформлення: фронт по ньому
		// робить відступ, показуючи, що рядок належить купонам НАД ним.
		mk("bond_accrued", "− НКД, сплачений при купівлі", bondAccrued, 0),
		mk("fund", "Дивіденди фондів", fundGross, fundTax),
		mk("fund_sale", "Прибуток із продажу сертифікатів", saleGross, saleTax),
		mk("deposit", "Відсотки вкладів", depGross, depTax),
	} {
		if l.GrossUAH.Major() != 0 {
			out.ByKind = append(out.ByKind, l)
		}
	}
	gross, tax := bondGross+bondAccrued+fundGross+saleGross+depGross, fundTax+saleTax+depTax
	out.GrossUAH, out.TaxUAH, out.NetUAH = minor(gross), minor(tax), minor(gross-tax)
	if gross > 0 {
		out.RatePct = domain.Round2(float64(tax) / float64(gross) * 100)
	}

	out.Currency = money.UAH
	return out, nil
}

// CashSummary — рух грошей за проміжок, у мінорних одиницях валюти звітності.
//
// Спільний для «Підсумку місяця» й «Року»: дві сторінки питають про той
// самий проміжок, і два обчислення тих самих сум розійшлись би мовчки.
// Знаки сирі, як у самих подіях: покупка від'ємна. Перевертає її той, хто
// показує.
//
// Складаються ВЖЕ ПЕРЕВЕДЕНІ рухи, тож тотожності виписки точні в кожній
// валюті, а рік дорівнює сумі своїх місяців.
type CashSummary struct {
	// Income — заробіток: купони, дивіденди, відсотки. Principal — повернуте
	// тіло. Поля два, а не сума з уточненням: доки тіло лежало в доході,
	// вирахувати його мусив кожен читач сам, і місяць із погашенням показував
	// власні гроші заробітком.
	Income    int64
	Principal int64
	Purchase  int64
	// Moved — лоти портфеля, переведені в резерв.
	Moved int64
	// Outside — у подушку й цілі, нетто.
	Outside int64
	Rows    []FlowEvent

	currency string
}

// Contrib — внесено в інструменти нетто: покупки мінус виплати, виходи й
// переведене в резерв. Не поле, а вираз: збережене поле можна забути оновити.
func (c CashSummary) Contrib() int64 { return -(c.Income + c.Principal + c.Purchase + c.Moved) }

// Own — свої гроші за проміжок: інструменти плюс подушка й цілі. Те саме
// означення, що в плитки «Цей місяць» (state_month.go).
func (c CashSummary) Own() int64 { return c.Contrib() + c.Outside }

// Money — сума проміжку для JSON, у валюті журналу.
func (c CashSummary) Money(v int64) state.Money { return state.Minor(v, c.currency) }

// SummarizeCash — підсумок журналу за [from, to].
func SummarizeCash(log CashLog, from, to domain.Date) CashSummary {
	out := CashSummary{currency: log.day.currency()}
	for _, e := range log.Events {
		if e.Date.Before(from) || e.Date.After(to) {
			continue
		}
		switch e.Kind {
		case FlowIncome:
			if e.Principal {
				out.Principal += e.Amount
			} else {
				out.Income += e.Amount
			}
		case FlowPurchase:
			out.Purchase += e.Amount
		case FlowMoved:
			out.Moved += e.Amount
		case FlowOutside:
			out.Outside += e.Amount
		}
		out.Rows = append(out.Rows, e)
	}
	moves := make([]moneyMove, len(out.Rows))
	for i, e := range out.Rows {
		moves[i] = moneyMove{Date: e.Date, Amount: e.Native, Currency: e.Currency,
			Aside: e.Kind == FlowOutside, Swap: e.FromReserve || e.Moved, Back: e.Back}
	}
	for i, v := range backToReserve(moves) {
		if e := &out.Rows[i]; v > 0 {
			e.Returned = int64(math.Round(float64(e.Amount) * float64(v) / float64(e.Native)))
		}
	}
	return out
}
