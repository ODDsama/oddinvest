// Похідні поля документа стану.
//
// Одинадцята, остання фаза розбиття BuildState — і єдина, де межа
// зсувається не всередині api, а МІЖ api і state.
//
// Доти між ними стояв state.Input на пʼятдесят полів, з яких тридцять
// були дзеркалом Doc: тридцять рядків виду `doc.X = in.X`. Тобто пакет
// state здебільшого переписував із однієї структури в іншу, а виглядало
// це як обчислення — і кожне нове поле документа коштувало трьох правок
// у трьох файлах.
//
// Тепер будівник заповнює Doc НАПРЯМУ, а Derive добудовує лише те, що
// справді виводиться з інших полів:
//
//   - вкладене й номінал у грн-екв. — із позицій;
//   - капітал і валютні частки — з переданого Capital;
//   - собівартість фондів — сума по рядках фондів;
//   - картка резерву — з резерву, налаштувань і капіталу;
//   - найближча виплата, календар, драбина, надходження місяця — з
//     календаря виплат;
//   - прогрес місяця — з внесеного й плану.
//
// Ціна рішення, чесно. Input працював ще й як чек-лист: рецензент бачив
// в одному літералі, що подано все. Тепер ця перевірка розсипана по
// фазах, і замість неї стоїть TestDocFieldsPopulated — рефлексійний обхід
// документа з вимогою ненульового. Він сильніший: ловить не лише «поле
// забули подати», а й «підключили не до того джерела, і там випадково
// нуль».
package state

import (
	"math"
	"slices"
	"strings"
	"time"

	money "github.com/Rhymond/go-money"

	"github.com/ODDsama/oddinvest/internal/domain"
	"github.com/ODDsama/oddinvest/internal/fx"
)

// DeriveInput — те, чого в документі немає, але без чого похідні не
// порахувати.
type DeriveInput struct {
	Now time.Time
	// Positions — позиції ОВДП у нативних валютах; Rates — курси ×10⁴.
	Positions []domain.Position
	Rates     fx.Rates
	// Capital приходить ГОТОВИЙ від будівника, і тут не збирається.
	//
	// Доти збирався — і це був не другий екземпляр того самого, а друге
	// ВИЗНАЧЕННЯ. Числа розходились двічі: номінал брався з
	// domain.Positions, яка (до виправлення) не відкидала погашених
	// паперів, а по валютах сумувався ПОЗИЦІЯМИ, тоді як будівник
	// конвертував агрегат по валюті — інше банківське заокруглення. Тобто
	// плитка «Частка USD» і картка ребалансу могли знову розійтись, хоч
	// саме заради їх сходження Capital і заводився.
	Capital Capital
	// Cashflow — календар виплат, уже відсортований; Ladder — драбина
	// погашень у нативних валютах.
	Cashflow []domain.CashflowItem
	Ladder   []domain.LadderEntry
	// Arrived — чи виплата вже прийшла (domain.Arrived). Календар складено від
	// сьогодні, але відмітити її можна й наперед, тож сама дата цього не каже.
	Arrived func(isin string, on domain.Date) bool
	// Резерв: те, чого в документі немає окремими полями (сам ReserveUAH
	// будівник кладе прямо в Doc, і Derive читає його звідти).
	ReserveByCur    map[string]Money
	ReservePlaces   map[string]Money
	ReserveHoldings []ReserveHolding
	ReserveRepaid   []RepaidCash
	// ReserveReturn, ReserveReturnRealPct — engine/state_xirr.go, reserveReturn.
	ReserveReturn        *TotalReturn
	ReserveReturnRealPct *float64
	// ReserveYield* — весь резерв, зважено сумами (engine/reserve_cash.go).
	ReserveYieldPct, ReserveYieldRealPct *float64
	// ReserveBonds* — папери резерву з відомою ставкою: вага й дохідність до
	// погашення (engine/reserve_bonds.go, reserveBondsYield).
	ReserveBondsUAH          Money
	ReserveBondsYieldPct     float64
	ReserveBondsYieldRealPct float64
	ReserveLastMove          string
	// Стеля поповнення резерву, порахована будівником (state_month.go):
	// ReserveFillMonthUAH — частка МІСЯЦЯ, ReserveFillNowUAH — скільки з неї
	// ще лишилось відкласти, ReserveMovedUAH — скільки вже покладено під
	// матрац цього місяця.
	//
	// Рахується там, а не тут, попри те, що живе в цій картці: ту саму
	// місячну частку потребує ще й ребаланс (він ділить гроші вже ПІСЛЯ
	// подушки), а він працює до Derive. Два обчислення розійшлись би.
	ReserveFillMonthUAH Money
	ReserveFillNowUAH   Money
	ReserveMovedUAH     Money
	// DebtCoverUAH — скільки боргу подушка мусить перекривати: майбутні
	// обовʼязкові платежі за розстрочками плюс непільгова частина карток.
	// Рахує будівник (state_debts.go), бо там курси й «сьогодні».
	DebtCoverUAH Money
	// DebtFloorUAH — та сама сума лише по боргах, яких НЕ можна вигідно
	// погасити достроково: підлога цілі подушки (ReserveTarget). Окремо від
	// DebtCoverUAH, бо картка показує рубіж по ВСІХ кредитах, а підлога з
	// усіма боргами скасовувала б стелю «місяців подушки в боргах».
	DebtFloorUAH Money
	// ReserveLiquidUAH — частина подушки, доступна СЬОГОДНІ: журнал без
	// резервних вкладів. Приходить окремим числом, бо doc.ReserveUAH це вже
	// сума обох джерел, а різницю між «є» і «є в руках» з неї не відновити.
	ReserveLiquidUAH Money
	// ReserveDeposits — резервні вклади, зведені до того, що потрібно
	// драбині. Приходять ГОТОВИМИ, а не як domain.Deposit: перевід у гривню
	// й у місяці — робота будівника (там курси й «сьогодні»), а тут лишається
	// сама арифметика покриття. Той самий поділ, що в ReservePlaces.
	ReserveDeposits []ReserveDeposit
	// Goals — цілі накопичення, ГОТОВІ до тлумачення: суми вже в обох
	// одиницях, темп уже поміряний. Той самий поділ, що в ReserveDeposits:
	// курси й «сьогодні» знає будівник (state_goals.go), а тут лишається
	// сама арифметика «скільки лишилось і чи встигаю».
	Goals []GoalInput
	// DebtCapsReserve — чи живий зараз борг, ДОРОЖЧИЙ за портфель. Від
	// нього залежить, чи діє стеля reserve_debt_months.
	//
	// Прапорцем, а не переліком боргів: тут потрібне саме рішення «так чи
	// ні», а ухвалює його будівник — лише він знає і ставки боргів, і
	// реальну дохідність портфеля, з якою їх порівнюють.
	DebtCapsReserve bool
	// InflationPct — виміряна інфляція, %/рік. НУЛЬ ОЗНАЧАЄ «немає»: усе,
	// що на ній стоїть, тоді мовчить, а не показує нулі. Другого прапорця
	// не заводимо — нульова інфляція за десять років в Україні не була
	// жодного разу, а справжня відсутність ряду буває щоразу на свіжій базі.
	//
	// Тут вона потрібна рівно для одного: цілі задають у СЬОГОДНІШНІХ
	// грошах, а купувати за них будуть у рік дедлайну.
	InflationPct float64
	// ReserveLoans — відкриті позики в самого себе (0057), уже пораховані
	// й переведені в гривню шаром api: пакет state курсів не має.
	// Закриті сюди не потрапляють — картка показує обіцянки, а не історію.
	ReserveLoans []ReserveLoan
	// TopN — скільки виплат показати в «найближчих» (0 = 5).
	TopN int
}

// monthProgressPct — наскільки цей місяць зробив своє для мети, %.
//
// Чисельник — внесене В ІНСТРУМЕНТИ: відкладене в резерв і цілі до мети не веде, і
// прогноз його теж не вкладає. Знаменник — «Треба», а не нестача понад план: гроші
// плану теж мусять справді прийти.
//
// Поле обовʼязкове, і Home Assistant наприкінці місяця сповіщає про кожне число,
// нижче за поріг. Тож там, де докоряти нема за що, стоїть 100, а не 0:
//   - мети немає або вносити на неї вже не треба;
//   - план сам виводить на мету, і місяць за ним закрито. «Треба» — рівний внесок
//     на весь строк, а план, поки наповнює резерв, законно дає в папери менше.
func monthProgressPct(doc *Doc) int {
	need, ok := doc.MonthNeed()
	if !ok {
		return 100
	}
	pct := domain.ProgressPct(doc.MonthContributedUAH.Minor(), need.Minor())
	if pct >= 100 || !doc.MonthTargetUAH.IsZero() {
		return pct
	}
	if doc.MonthPlan == nil || doc.MonthPlan.PlanUAH.Major() <= 0 {
		return 100 // цього місяця план нічого й не обіцяв
	}
	return max(pct, min(int(doc.MonthPlan.CoveredPct), 100))
}

// Derive добудовує документ похідними полями.
func Derive(doc *Doc, in DeriveInput) error {
	doc.Schema = SchemaVersion
	doc.SchemaMin = SchemaMinVersion
	doc.GeneratedAt = in.Now.UTC().Format(time.RFC3339)
	// Книжкова валюта: будівник рахує в гривні завжди, і саме такий документ
	// іде в добовий знімок. Валюту звітності проставляє презентер на виході.
	doc.Currency = money.UAH
	doc.Ladder = []LadderRow{}
	doc.TopPayments = []PaymentRow{}
	doc.Calendar = []PaymentRow{}

	var investedUAH, nominalUAH int64
	for _, p := range in.Positions {
		inv, err := fx.ToUAH(p.Invested, in.Rates)
		if err != nil {
			return err
		}
		nom, err := fx.ToUAH(p.Nominal, in.Rates)
		if err != nil {
			return err
		}
		investedUAH += inv.Amount()
		nominalUAH += nom.Amount()
	}
	doc.InvestedUAH = Minor(investedUAH, money.UAH)
	doc.NominalUAHEq = Minor(nominalUAH, money.UAH)

	doc.CapitalUAH = Major(in.Capital.TotalUAH(), money.UAH)
	doc.USDSharePct = in.Capital.SharePct(money.USD)
	doc.EURSharePct = in.Capital.SharePct(money.EUR)
	doc.MonthProgressPct = monthProgressPct(doc)

	// Курси віддаємо як звичайні числа: у сховищі вони ×10⁴, але це
	// внутрішня одиниця, і тягнути її в контракт означало б змусити
	// кожного споживача ділити самотужки.
	if len(in.Rates) > 0 {
		doc.Rates = make(map[string]float64, len(in.Rates))
		for code, e4 := range in.Rates {
			if e4 > 0 {
				if v, ok := fx.RateMajor(code, in.Rates); ok {
					doc.Rates[code] = v
				}
			}
		}
	}

	// Собівартість фондів — ЄДИНА сума, і зводиться вона тут, із тих самих
	// позицій, що йдуть у документ. Складати її окремо десь іще означало б
	// завести другу відповідь на те саме питання.
	doc.FundsCostUAH = Money{}
	for _, f := range doc.Funds {
		doc.FundsCostUAH = doc.FundsCostUAH.Add(f.CostBasis)
	}

	deriveReserve(doc, in)
	deriveGoals(doc, in)

	nowDate := domain.NewDate(in.Now)
	var monthIncoming int64
	for _, cf := range in.Cashflow {
		if cf.Date.Year() == in.Now.Year() && cf.Date.Month() == in.Now.Month() {
			uahAmt, err := fx.ToUAH(cf.Amount, in.Rates)
			if err != nil {
				return err
			}
			monthIncoming += uahAmt.Amount()
		}
	}
	doc.MonthIncomingUAH = Minor(monthIncoming, money.UAH)

	// Рента, яку фонд докупив без остачі, — дохід (вона вже вище), але не
	// виплата: на рахунок не прийде нічого, і сповіщати «0,00 ₴» нема про що.
	//
	// Відмічене «Отримано» наперед — теж не попереду: «наступною» ставала
	// виплата, гроші якої вже перевкладено, а Home Assistant нагадував про неї
	// ще раз у день графіка. Дохід місяця її при цьому бачить — вона в ньому є.
	arrives := slices.DeleteFunc(slices.Clone(in.Cashflow), func(cf domain.CashflowItem) bool {
		return cf.OnAccount().IsZero() || in.Arrived != nil && in.Arrived(cf.ISIN, cf.Date)
	})
	for _, cf := range arrives {
		switch np := doc.NextPayment; {
		case cf.Date.Before(nowDate):
		case np == nil:
			doc.NextPayment = &NextPayment{
				Date:     string(cf.Date),
				ISIN:     cf.ISIN,
				Type:     payTypeStr(cf.Type),
				Amount:   Of(cf.OnAccount()),
				Currency: cf.Amount.Currency().Code,
				Label:    PayLabel(cf.ISIN),
			}
		case np.ISIN == cf.ISIN && np.Date == string(cf.Date):
			// Останній купон із погашенням, відсотки з тілом вкладу — у банку це одна
			// сума й одна відмітка, як і рядок «Виплат». Без складання «надійде»
			// казало 797 ₴ у день, коли приходить 30 797.
			np.Amount = np.Amount.Add(Of(cf.OnAccount()))
			if cf.Type != domain.PayCoupon {
				np.Type = payTypeStr(cf.Type)
			}
		}
	}

	// Складаємо, а не присвоюємо. Доки в драбині були самі облігації, на
	// рік і валюту припадав рівно один запис, і різниці не було. Відколи
	// туди ж лягли вклади, їх стало два — і облігації, що гасяться того ж
	// року в тій самій валюті, зникали з рядка. Стовпчики над таблицею
	// весь цей час сумували чесно, тож числа розходились одне з одним.
	byYear := map[int]*LadderRow{}
	years := []int{}
	for _, le := range in.Ladder {
		row, ok := byYear[le.Year]
		if !ok {
			row = &LadderRow{Year: le.Year}
			byYear[le.Year] = row
			years = append(years, le.Year)
		}
		switch le.Currency {
		case money.UAH:
			row.UAH = row.UAH.Add(Minor(le.Nominal, money.UAH))
		case money.USD:
			row.USD = row.USD.Add(Minor(le.Nominal, money.USD))
		case money.EUR:
			row.EUR = row.EUR.Add(Minor(le.Nominal, money.EUR))
		}
	}
	for _, y := range years {
		doc.Ladder = append(doc.Ladder, *byYear[y])
	}

	topN := in.TopN
	if topN <= 0 {
		topN = 5
	}
	for i, cf := range arrives {
		row := PaymentRow{
			Date:           string(cf.Date),
			ISIN:           cf.ISIN,
			Type:           payTypeStr(cf.Type),
			Amount:         Of(cf.Amount),
			Currency:       cf.Amount.Currency().Code,
			Label:          PayLabel(cf.ISIN),
			NativeAmount:   Of(cf.OnAccount()),
			NativeCurrency: cf.Amount.Currency().Code,
		}
		doc.Calendar = append(doc.Calendar, row)
		if i < topN {
			doc.TopPayments = append(doc.TopPayments, row)
		}
	}
	return nil
}

// PayLabel — людська назва виплати, коли ISIN сам по собі мовчить.
//
// Один помічник на всі місця, де будуються рядки виплат (next_payment,
// calendar/top_payments і /api/calendar): доти правило жило у фронтенді, і
// другий споживач написав би його вдруге.
//
// Назви банку тут немає навмисно: domain.CashflowItem несе лише дату,
// ключ, тип і суму, а тягти сюди перелік вкладів заради одного слова
// означало б розширити вхід Derive заради оформлення. «Вклад» — рівно те,
// що показував UI, і воно відрізняє потік від облігації, а більше від
// цього поля нічого й не потрібно.
func PayLabel(isin string) string {
	if domain.IsDepositISIN(isin) {
		return "вклад"
	}
	// Пенсійна виплата ходить під ключем npf:<id>, і без підпису в календарі
	// стояло б «npf:1» — рядок, який нічого не означає для читача. Назва
	// самого фонду сюди не доходить: у ключі стоїть id саме тому, що план
	// мусить пережити перейменування рахунку (domain.NPFPlanDest), а
	// перекладати id назад у назву означало б тягнути сюди довідник.
	if domain.IsNPFISIN(isin) {
		return "пенсійна виплата"
	}
	// У фонду ключ і є назвою, лише з префіксом.
	if domain.IsFundISIN(isin) {
		return strings.TrimPrefix(isin, domain.FundISINPrefix)
	}
	return ""
}

// deriveReserve — картка резерву.
//
// Показуємо, лише коли резерв є або задано витрати: порожня картка з
// нулями нічого не додає, а «0 місяців із 3» без заданих витрат ще й
// вигадувала б ціль, якої користувач не ставив.
//
// «Резерв є» — це коли в ньому щось лежить, а не коли сума не нуль: вклад на
// 10 000 і мінус 10 000 готівки разом дають нуль, і саме тоді картка найпотрібніша
// — без неї мінуса не видно ніде.
func deriveReserve(doc *Doc, in DeriveInput) {
	monthlyExp, targetMonths := 0.0, 0.0
	if doc.Settings != nil {
		if doc.Settings.MonthlyExpensesUAH != nil {
			monthlyExp = *doc.Settings.MonthlyExpensesUAH
		}
		if doc.Settings.ReserveTargetMonths != nil {
			targetMonths = *doc.Settings.ReserveTargetMonths
		}
	}
	if doc.ReserveUAH.IsZero() && len(in.ReservePlaces)+len(in.ReserveHoldings) == 0 && monthlyExp <= 0 {
		return
	}
	// Позики в самого себе. Сума приходить порахованою з шару api (там
	// курси), тут вона лише розкладається по картці — той самий поділ, що
	// в драбини резерву.
	var owedUAH, owedInterest float64
	for _, l := range in.ReserveLoans {
		owedUAH += l.OwedUAH.Major()
		owedInterest += l.InterestUAH.Major()
	}
	r := &Reserve{
		UAH: doc.ReserveUAH, ByCurrency: in.ReserveByCur, Places: in.ReservePlaces,
		Holdings: in.ReserveHoldings, Repaid: in.ReserveRepaid, Return: in.ReserveReturn, ReturnRealPct: in.ReserveReturnRealPct,
		YieldPct: in.ReserveYieldPct, YieldRealPct: in.ReserveYieldRealPct,
		BondsUAH: in.ReserveBondsUAH, BondsYieldPct: in.ReserveBondsYieldPct, BondsYieldRealPct: in.ReserveBondsYieldRealPct,
		LastMove: in.ReserveLastMove, MonthlyExpensesUAH: Major(monthlyExp, money.UAH),
		TargetMonths: targetMonths,
		Loans:        in.ReserveLoans,
		OwedUAH:      Major(owedUAH, money.UAH), OwedInterestUAH: Major(owedInterest, money.UAH),
	}
	if total := in.Capital.TotalUAH(); total > 0 {
		r.SharePct = doc.ReserveUAH.Major() * 100 / total
	}
	if monthlyExp > 0 {
		r.Months = doc.ReserveUAH.Major() / monthlyExp
		target, gap := ReserveTarget(doc.Settings, doc.ReserveUAH.Major(),
			in.DebtCapsReserve, in.DebtFloorUAH.Major(), owedInterest)
		r.TargetUAH, r.GapUAH = Major(target, money.UAH), Major(gap, money.UAH)
		// Обрізання називається вголос і разом із тим, що було б без нього:
		// ціль, яка мовчки просіла вдвічі, читається як помилка.
		if full, _ := ReserveTarget(doc.Settings, doc.ReserveUAH.Major(),
			false, in.DebtFloorUAH.Major(), owedInterest); full > r.TargetUAH.Major() {
			r.DebtCapped, r.FullTargetUAH = true, Major(full, money.UAH)
		}
		// ДВА ЧИСЛА, А НЕ ОДНЕ, з того самого доводу, що при DebtCapped:
		// піднята ціль без базової читається як помилка застосунку.
		if owedInterest > 0 {
			r.BaseTargetUAH = Major(r.TargetUAH.Major()-owedInterest, money.UAH)
		}
	}
	// Рубіж покриття боргу — ближчий за ціль у місяцях витрат і не
	// виводиться з неї. Показується завжди, коли борг є, у тому числі коли
	// подушка його вже перекрила: «перекрито» — відповідь, а не мовчання.
	if in.DebtCoverUAH.Major() > 0 {
		r.DebtCoverUAH = in.DebtCoverUAH
		if d := in.DebtCoverUAH.Major() - doc.ReserveUAH.Major(); d > 0 {
			r.DebtCoverGapUAH = Major(d, money.UAH)
		}
	}
	// Скільки з нових грошей варто відкласти просто зараз.
	//
	// Стеля, а не черга: без неї «спершу добери резерв» зупиняло б покупки
	// на місяці, а резерв не заробляє нічого. Зі стелею частина йде в
	// матрац, решта — у папір, і рухаються обидва.
	//
	// БАЗА — ГРОШІ МІСЯЦЯ, а не готівка на рахунках. Доти рахувалось від
	// Capital.AccountUAH, і на живих даних це давало «спершу поповнити
	// резерв — 2,92 ₴» при розриві в 217 300 ₴: на рахунку лежало 7,30 ₴.
	// Готівка там — стан однієї миті, а не потік, і подушка від неї не
	// залежить; наповнюють її з нових грошей.
	//
	// Самі числа приходять із будівника (state_month.go): ту саму місячну
	// частку потребує ще й ребаланс, і рахувати її двічі означало б завести
	// два джерела правди про одну стелю.
	// Рух подушки за місяць — ЗАВЖДИ, а не лише при заданій стелі: плитка
	// «Цей місяць» і підсумок називають його поруч із «внесено», бо
	// внесено — гаманець разом із подушкою, і зняття з матраца інакше
	// читалось би як загадковий мінус (спіймано власником на подарунку).
	r.MovedMonthUAH = in.ReserveMovedUAH
	if r.GapUAH.Major() > 0 && doc.Settings != nil && doc.Settings.ReserveFillSharePct != nil {
		if share := *doc.Settings.ReserveFillSharePct; share > 0 && in.ReserveFillMonthUAH.Major() > 0 {
			r.FillSharePct = share
			r.FillMonthUAH = in.ReserveFillMonthUAH
			r.FillNowUAH = in.ReserveFillNowUAH
			r.FillMovedUAH = in.ReserveMovedUAH
			if doc.MonthPlan != nil {
				// Саме ДОЗВОЛЕНА частина плану, а не весь план: від неї
				// рахується стеля (reserveMonthShare), і показати тут інше
				// число означало б поставити на картку знаменник, з якого
				// чисельник не виводиться.
				r.FillFromUAH = doc.MonthPlan.PlanReserveUAH
				// Відкладене цього місяця зараховуємо спершу їм: журнал резерву
				// не каже, з якого надходження прийшли гроші. Але лише тим із
				// них, що вже прийшли, — подарунок, який ще попереду, відкласти
				// не могли, і чуже поповнення місця в нього не забирає.
				r.FillOnlyUAH = Major(doc.MonthPlan.ReserveOnlyUAH.Major()-
					math.Min(doc.MonthPlan.ReserveOnlyCameUAH.Major(), math.Max(0, in.ReserveMovedUAH.Major())), money.UAH)
			}
		}
	}
	deriveReserveLadder(r, doc.Settings, in)
	doc.Reserve = r
}

// GoalInput — ціль накопичення у вигляді, потрібному для тлумачення.
//
// Кожна сума ПАРОЮ (нативно + гривня), і збирає цю пару будівник: тут
// немає ні курсів, ні дат курсів, а брати їх сюди означало б провести fx
// через увесь пакет заради двох ділень. Той самий довід, що при
// ReserveDeposit нижче.
//
// ActualUAH/ActualNative — фактичний темп: скільки в цю ціль реально
// відкладається за місяць. Міряється тим самим вікном, що й темп поповнень
// портфеля, і рахується там само (state_month.go) — двох означень «як я
// відкладаю зараз» бути не мусить.
type GoalInput struct {
	ID       int64
	Name     string
	Currency string
	// Target/Collected — обидва в обох одиницях. Collected — те, що вже
	// відкладено, переведене в валюту цілі за СЬОГОДНІШНІМ курсом: гривні в
	// шухляді коштують стільки доларів, скільки за них дають зараз.
	TargetNative, TargetUAH       Money
	CollectedNative, CollectedUAH Money
	// ByCurrency — у чому лежить зібране (нативно); Places — де (грн-екв.).
	ByCurrency map[string]Money
	Places     map[string]Money
	Repaid     []RepaidCash
	LastMove   string
	DueDate    string
	DoneDate   string
	// ActualNative/ActualUAH — темп за вікном; нуль означає «нічого не
	// відкладалось», і дати «коли збереться» тоді немає.
	ActualNative, ActualUAH Money
	// MovedUAH — скільки вже покладено в цю ціль ЦЬОГО МІСЯЦЯ, нетто.
	// Стеля наповнення його віднімає: без цього порада висіла б незмінною,
	// хай би скільки ти відкладав.
	MovedUAH Money
	// RatePct — під скільки річних працює вже зібране, чистими після
	// податку. Нуль = лежить готівкою, і це не «невідомо», а стан: журнал
	// цілі відсотків не нараховує, тож нуль тут — вимір.
	//
	// Число ВИМІРЯНЕ, а не припущене: воно зважене тілом цільових вкладів
	// (0062). Саме на ньому стоїть потрібний темп проти майбутньої ціни —
	// без нього застосунок вимагав би однакового темпу від цілі на вкладі
	// під 16% і від цілі в шухляді.
	RatePct float64
}

// deriveGoals — картки цілей накопичення.
//
// ЗАКРИТІ ЦІЛІ ЛИШАЮТЬСЯ В СПИСКУ. Куплене авто — це не помилка, яку треба
// прибрати з екрана: журнал під ним і є історія того, як на нього збирали,
// а сама ціль — єдине, що пояснює, куди поділись гроші. Із наповнення й із
// підсумків вона випадає (Done()), але зі списку — ні.
//
// Гроші закритої цілі при цьому вже НЕ в GoalsUAH: залишок під нею нульовий
// (річ куплена — гроші пішли), а якщо ні, то вони й справді лежать. Тобто
// окремого правила тут не треба, і його свідомо немає: сума рухів сама
// каже правду.
func deriveGoals(doc *Doc, in DeriveInput) {
	if len(in.Goals) == 0 {
		return
	}
	today := domain.NewDate(in.Now)
	out := make([]Goal, 0, len(in.Goals))
	for _, g := range in.Goals {
		row := Goal{
			ID: g.ID, Name: g.Name, Currency: g.Currency,
			TargetNative: g.TargetNative, TargetUAH: g.TargetUAH,
			CollectedNative: g.CollectedNative, CollectedUAH: g.CollectedUAH,
			ByCurrency: g.ByCurrency, Places: g.Places, Repaid: g.Repaid, LastMove: g.LastMove,
			DueDate: g.DueDate, DoneDate: g.DoneDate,
			ActualNative: g.ActualNative, ActualUAH: g.ActualUAH,
			RatePct:  g.RatePct,
			MovedUAH: g.MovedUAH,
		}
		// Розрив — у ВАЛЮТІ ЦІЛІ, гривневий іде поруч. Від'ємного не буває:
		// зібрано більше, ніж треба, — це не «мінус розрив», а нуль плюс
		// перевищення, і показує його сама пара «зібрано / ціль».
		if d := g.TargetNative.Major() - g.CollectedNative.Major(); d > 0 {
			row.GapNative = Major(d, g.Currency)
		}
		if d := g.TargetUAH.Major() - g.CollectedUAH.Major(); d > 0 {
			row.GapUAH = Major(d, money.UAH)
		}
		// Відсоток — у НАТИВНІЙ валюті. У гривневій він ріс би сам собою від
		// девальвації: та сама сума в шухляді, більше гривень, «ближче до
		// цілі» — при тому, що авто подорожчало рівно на стільки ж.
		if g.TargetNative.Major() > 0 {
			row.DonePct = domain.Round2(g.CollectedNative.Major() * 100 / g.TargetNative.Major())
		}
		// Гроші лежать не в тій валюті, у якій названа ціль. Саме тоді курс
		// рухає розрив без жодного руху в журналі, і сказати це треба прямо.
		for cur, v := range g.ByCurrency {
			if v.Major() != 0 && cur != g.Currency {
				row.FXMixed = true
				break
			}
		}
		// ЗАКРИТА ЦІЛЬ МОВЧИТЬ ПРО РОЗРИВ, і це не косметика.
		//
		// Розрив рахується від НИНІШНЬОГО залишку, а в закритої цілі він
		// нульовий — гроші пішли на річ, заради якої їх і збирали. Тобто
		// куплене авто показувало б «зібрано 0%, бракує $20 000»: рівно
		// протилежне тому, що сталось насправді. Те саме з темпом — устигати
		// вже нема куди.
		//
		// Ціль при цьому лишається в списку разом із сумою й датою закриття:
		// саме вона й пояснює, куди поділись гроші.
		if row.DoneDate != "" {
			row.GapNative, row.GapUAH, row.DonePct = Money{}, Money{}, 0
		} else {
			deriveGoalPace(&row, today)
			deriveGoalFuture(&row, in.InflationPct)
			// Вирок — ОСТАННІМ, і це не стиль, а порядок залежності: він
			// стоїть на майбутній ціні, а її рахує крок вище. Доти
			// «відстаю» жило всередині deriveGoalPace і не могло знати
			// нічого, крім сьогоднішніх грошей.
			row.Behind = row.RequiredPaceUAH() > 0 &&
				row.ActualUAH.Major()+0.005 < row.RequiredPaceUAH()
			// ETA — ТІЄЮ САМОЮ лінійкою, що й вирок, інакше картка
			// суперечить сама собі. Спіймано живцем на екрані: поруч
			// стояли «за нинішнім темпом збереться 2035-10» і «⚠ до
			// 2036-09 не збереться». Обидва рядки поодинці були
			// правильні — перший ділив СЬОГОДНІШНІЙ розрив на темп,
			// другий міряв майбутню ціну, — і саме тому суперечність
			// читалась як поломка розрахунку.
			if row.RequiredFutureUAH.Major() > 0 {
				row.ETADate = goalETAFuture(today, &row)
			}
		}
		out = append(out, row)
	}
	// Стеля наповнення — ПІСЛЯ того, як пораховані розриви й темпи: вона
	// ріже саме їх. Плану доходу немає — GoalsFill мовчить, і це правильно:
	// частку рахувати нема від чого.
	if doc.MonthPlan != nil {
		// Дозволена цілям частина плану, а не весь план (0041): дохід,
		// позначений «лише на інвестиції», цілі наповнювати не має права,
		// і власна стеля в них саме тому й окрема від подушчиної.
		GoalsFill(doc.Settings, out, doc.MonthPlan.PlanGoalsUAH.Major(), in.DebtCapsReserve)
	}
	doc.Goals = out
}

// GoalsGapUAH — скільки цілям накопичення разом ще бракує, грн-екв.
//
// Те саме правило, що в deriveGoals: розрив лише додатний, закрита ціль не
// рахується (гроші пішли на річ, заради якої їх збирали). Живе тут, поруч
// із деривацією, саме щоб правило лишилось одним — читач у нього другий і
// далекий: прогноз (state_projection.go), який мусить знати, доки взагалі
// триматимуться стелі наповнення, і робить це ДО того, як Derive побудує
// картки цілей.
func GoalsGapUAH(goals []GoalInput) float64 {
	var sum float64
	for _, g := range goals {
		if g.DoneDate != "" {
			continue
		}
		if d := g.TargetUAH.Major() - g.CollectedUAH.Major(); d > 0 {
			sum += d
		}
	}
	return sum
}

// GoalsFill розкладає місячну стелю цілей по самих цілях.
//
// # СТЕЛЯ ОДНА, ПОТРІБНИЙ ТЕМП — У КОЖНОЇ СВІЙ
//
// Скільки цілі належить за місяць, вирішує вона сама: розрив ÷ місяців до
// дати. Стеля відповідає на інше питання — скільки місяць узагалі
// витримає, — і тому вона не розподіляє, а обмежує. Доки сума потрібних
// темпів у неї влазить, кожна ціль бере рівно своє.
//
// # ЩО РОБИТИ, КОЛИ НЕ ВЛАЗИТЬ
//
// Не ділити пропорційно. Пропорція дала б кожній цілі трохи менше, ніж
// треба, — тобто гарантовано провалила б УСІ дедлайни одразу й не сказала
// б про це жодним числом. Замість цього цілі беруть по черзі за
// пріоритетом, а тим, кому не дісталось, виставляється ShortMonthUAH:
// «щоб устигнути, бракує стільки-то на місяць». Це й перетворює
// відставання на дію — підняти стелю або зсунути дату.
//
// # ЦІЛЬ БЕЗ ДЕДЛАЙНУ БЕРЕ ВЕСЬ СВІЙ РОЗРИВ
//
// Потрібного темпу в неї немає (немає дати), тож обмежити її можна лише
// самою ціллю. Порядок при цьому рятує від жадібності: ListGoals ставить
// цілі без дати В КІНЕЦЬ свого пріоритету, тож датовані встигають узяти
// своє першими. Якщо ж користувач сам поставив бездедлайновій цілі вищий
// пріоритет — це його рішення, і застосунок його виконує.
//
// Публічна, бо читачів двоє: сам документ і прохід маршруту вперед
// (route.go), якому стеля потрібна ЗАНОВО на кожен місяць. Друге
// означення розійшлося б із першим — рівно та пастка, що вже коштувала
// червоного тесту подушці.
func GoalsFill(set *SettingsDoc, goals []Goal, planUAH float64, debtPressure bool) {
	if set == nil || set.GoalsFillSharePct == nil || planUAH <= 0 {
		return
	}
	// ПАУЗА ЦІЛЕЙ НА ЧАС БОРГУ. Ключ заведено разом зі стелею подушки, і
	// доти його не читав ніхто — мертвий шов, який CLAUDE.md §3 забороняє.
	//
	// Замовчування «keep»: мовчазна зупинка накопичення була б найгіршим
	// виглядом помилки. Але коли людина обрала «pause», вона обрала саме
	// це — і доки борг дорожчий за нуль, гроші йдуть туди, а не на авто.
	if debtPressure && strings.TrimSpace(set.GoalsWhileDebt) == "pause" {
		return
	}
	share := *set.GoalsFillSharePct
	if share <= 0 {
		return
	}
	// Кімната — сума розривів ПЛЮС уже покладене цього місяця. Плюс
	// покладене з тієї ж причини, що в подушки: розрив уже не бачить того,
	// що ти цього місяця відклав, і без поправки місячна частка сама себе
	// зʼїдала б.
	moved, room := 0.0, 0.0
	for _, g := range goals {
		if g.DoneDate != "" {
			continue
		}
		moved += g.MovedUAH.Major()
		// Розрив у тій самій лінійці, що й потреба нижче (GapPaceUAH):
		// сьогоднішній розрив зібраної сьогодні цілі — нуль, хоч у майбутніх
		// грошах їй іще бракує.
		room += g.GapPaceUAH()
	}
	room += moved
	if room <= 0 {
		return // усі цілі зібрані — стеля мовчить, і правильно робить
	}
	ceiling := min(planUAH*share/100, room)
	left := max(ceiling-moved, 0)
	for i := range goals {
		g := &goals[i]
		if g.DoneDate != "" || g.GapPaceUAH() <= 0 {
			continue
		}
		// ДОЗВІЛ МІСЯЦЯ — у кожен рядок, і саме тут: усі ранні виходи вище
		// (стелі немає, план порожній, цілі на паузі через борг, усе
		// зібрано) означають «цього місяця цілям не йде нічого», і нуль у
		// цьому полі каже рівно це. Довід, чому число одне на всіх і чому
		// воно взагалі потрібне, — при самому полі.
		g.FillFromUAH = Major(planUAH, money.UAH)
		// Потреба — ТИМ САМИМ темпом, яким виноситься вирок «відстаю»
		// (RequiredPaceUAH). Інакше застосунок казав би «не встигаєш» і
		// тут-таки відрізав рівно стільки, скільки треба було, щоб не
		// встигнути: два числа про одну ціль, які суперечать одне одному.
		need := g.RequiredPaceUAH()
		if g.DueDate == "" || need <= 0 {
			need = g.GapPaceUAH()
		}
		// Стеля потреби — розрив у ТІЙ САМІЙ лінійці, що й темп. Обрізати
		// майбутній темп сьогоднішнім розривом означало б зрізати саме ту
		// добавку, заради якої вирок і переїхав на майбутню ціну.
		if whole := g.GapPaceUAH(); need > whole {
			need = whole
		}
		want := max(need-g.MovedUAH.Major(), 0)
		take := min(want, left)
		// FillMonthUAH — скільки цей місяць РЕАЛЬНО дає цілі, а не скільки
		// їй потрібно. Різниця принципова: потрібний темп уже стоїть окремим
		// числом (RequiredUAH), і повторити його тут означало б показати на
		// одній картці «місячна частка 24 360» поруч із «відкласти 12 500» —
		// два числа, які суперечать одне одному без жодного пояснення.
		// Спіймано живцем на екрані, а не тестом.
		//
		// Так само влаштована подушка: у неї FillMonthUAH теж стеля, а не
		// потреба. Одна назва на дві сутності мусить означати одне й те саме.
		if v := g.MovedUAH.Major() + take; v > 0.005 {
			g.FillMonthUAH = Major(v, money.UAH)
		}
		if take > 0.005 {
			g.FillNowUAH = Major(take, money.UAH)
		}
		// А ЧОГО НЕ ВИСТАЧАЄ — окремим числом, і саме воно перетворює
		// «відстаю» на дію: стеля фізично не дає стільки, скільки треба.
		//
		// ЛИШЕ ПРИ ДЕДЛАЙНІ. У цілі без дати потреба дорівнює всьому
		// розриву, тож «бракує» вийшло б рівним усій цілі — і застосунок
		// щомісяця кричав би «щоб устигнути, бракує 300 000 на місяць» про
		// ціль, якій нікуди не поспішати. Спіймано живцем на екрані.
		//
		// Те, що стеля не дійшла до бездедлайнової цілі цього місяця, —
		// звичайний стан черги, а не тривога: дійде наступного.
		if short := want - take; short > 0.005 && g.DueDate != "" {
			g.ShortMonthUAH = Major(short, money.UAH)
		}
		left -= take
	}
}

// deriveGoalPace — «чи встигаю»: місяці до дати, потрібний темп, прогноз.
//
// Мовчить у трьох випадках, і кожен із них — законний стан, а не брак
// даних: ціль без дати (нікуди не поспішає), ціль зібрана (відставати нема
// від чого), дата вже минула (розрив є, а місяців — нуль; ділити на нуль
// нема сенсу, і «треба нескінченність на місяць» нікому не допомагає).
func deriveGoalPace(row *Goal, today domain.Date) {
	if row.DueDate == "" || row.GapNative.Major() <= 0 {
		// Дата «коли збереться» тут теж не потрібна: зібраній цілі нема куди
		// збиратись, а без дедлайну прогноз усе одно рахується нижче.
		if row.DueDate == "" && row.GapUAH.Major() > 0 && row.ActualUAH.Major() > 0 {
			row.ETADate = goalETA(today, row.GapUAH.Major()/row.ActualUAH.Major())
		}
		// Зібрана в СЬОГОДНІШНІХ грошах ціль із датою попереду в майбутніх
		// грошах може бути ще не зібраною: місяці до дати потрібні
		// deriveGoalFuture, щоб це порахувати. Доти вихід тут лишав
		// MonthsLeft нулем, і ціль, що відстає лише через інфляцію, не
		// бачив ніхто — ні вирок, ні стеля наповнення.
		if row.DueDate != "" {
			if due := domain.Date(row.DueDate); due.Valid() {
				if months := float64(domain.DaysBetween(today, due)) / 30.44; months > 0 {
					row.MonthsLeft = domain.Round2(months)
				}
			}
		}
		return
	}
	due := domain.Date(row.DueDate)
	if !due.Valid() {
		return
	}
	months := float64(domain.DaysBetween(today, due)) / 30.44
	if months <= 0 {
		return
	}
	row.MonthsLeft = domain.Round2(months)
	row.RequiredNative = Major(row.GapNative.Major()/months, row.Currency)
	row.RequiredUAH = Major(row.GapUAH.Major()/months, money.UAH)
	if row.ActualUAH.Major() > 0 {
		row.ETADate = goalETA(today, row.GapUAH.Major()/row.ActualUAH.Major())
	}
	// Вирок «відстаю» тут БІЛЬШЕ НЕ ВИНОСИТЬСЯ: він переїхав до
	// deriveGoals, під deriveGoalFuture, бо міряється майбутньою ціною, а
	// її на цьому кроці ще немає. Правило лишилось те саме — нульовий темп
	// теж відставання: ціль із датою, у яку нічого не кладуть, не
	// збереться ніколи.
}

// RequiredPaceUAH — темп, ПРОТИ ЯКОГО ВИНОСИТЬСЯ ВИРОК «встигаю».
//
// Доти вироком був RequiredUAH — розрив у сьогоднішніх грошах, поділений
// на місяці, — і це порівнювало майбутній дедлайн із сьогоднішньою ціною.
// Обидві сторони стояли в одних грошах, тобто внутрішньо все сходилось; не
// сходились ДАТИ. Ціль купують у рік дедлайну, і на десятирічній цілі при
// 10.7%/рік те саме коштує втричі — а екран при цьому казав «темп
// тримається».
//
// Тепер вирок стоїть на майбутній ціні, коли її є з чого порахувати
// (гривнева ціль, є ряд ІСЦ, є дедлайн попереду). Валютна ціль лишається
// на старому темпі, і це не недогляд: індексу цін країни валюти в
// застосунку немає, а вигадати його означало б поставити найважливіше
// число на здогад.
//
// СЬОГОДНІШНІЙ ТЕМП НЕ ЗНИКАЄ. RequiredUAH лишається в документі й у
// картці поруч: людина тримає ціль у голові в сьогоднішніх грошах, і
// різниця між двома числами — це і є те, заради чого все робилось.
func (g Goal) RequiredPaceUAH() float64 {
	if g.RequiredFutureUAH.Major() > 0 {
		return g.RequiredFutureUAH.Major()
	}
	return g.RequiredUAH.Major()
}

// GapPaceUAH — розрив у тих самих грошах, що й RequiredPaceUAH.
//
// Потрібен рівно там, де темп чимось обмежують: стеля наповнення не має
// права просити більше, ніж ціль узагалі коштує, — але «коштує» мусить
// бути в тій самій лінійці, що й темп. Обмежити майбутній темп
// сьогоднішнім розривом означало б зрізати саме ту добавку, заради якої
// вирок і переїхав.
func (g Goal) GapPaceUAH() float64 {
	if g.RequiredFutureUAH.Major() > 0 {
		return g.GapFutureUAH.Major()
	}
	return g.GapUAH.Major()
}

// Put — у ціль відклали uah: так її просувають розкладки, що йдуть уперед
// (маршрут, «Балансир»).
//
// Меншають ОБИДВА розриви. Темп і стеля міряються майбутнім (GapPaceUAH), тож
// доки меншав лише сьогоднішній, маршрут відкладав у вже зібрану ціль щомісяця
// до кінця горизонту. Відсоток, який відкладене ще встигне дати на вкладі, тут
// не рахується: зібраною така ціль стає трохи пізніше, а не раніше.
func (g *Goal) Put(uah float64) {
	less := func(m Money) Money { return Major(max(0, m.Major()-uah), money.UAH) }
	g.GapUAH, g.GapFutureUAH, g.FillNowUAH = less(g.GapUAH), less(g.GapFutureUAH), less(g.FillNowUAH)
	g.MovedUAH = Major(g.MovedUAH.Major()+uah, money.UAH)
}

// deriveGoalFuture — скільки ця сама ціль коштуватиме в рік дедлайну.
//
// Ціль задають у сьогоднішніх грошах — так її й тримають у голові («сто
// тисяч на ремонт»), — а купувати за неї будуть у рік дедлайну. Доти
// застосунок про цю різницю мовчав, і мовчав найдорожче саме на
// найдовших цілях: за десять років при 10.7%/рік те саме коштує втричі.
//
// МОВЧИТЬ У ЧОТИРЬОХ ВИПАДКАХ, і кожен законний, а не «бракує даних»:
// немає ряду ІСЦ (свіжа база), немає дедлайну (нікуди не поспішає), дата
// вже минула (MonthsLeft нульовий), ціль не гривнева — останнє тому, що
// для валютної потрібен індекс цін країни валюти, якого тут немає.
//
// Старих чисел НЕ ЧІПАЄ: на GapNative і RequiredUAH стоять черга задач,
// стеля наповнення й прогноз, і перевести їх у майбутні гроші означало б
// переписати те, що людина щомісяця відкладає.
func deriveGoalFuture(row *Goal, inflationPct float64) {
	if inflationPct <= 0 || row.MonthsLeft <= 0 || row.Currency != money.UAH {
		return
	}
	months := int(math.Round(row.MonthsLeft))
	if months <= 0 {
		return
	}
	row.InflationPct = inflationPct
	row.TargetFutureNative = Major(domain.CPIProject(row.TargetNative.Major(), inflationPct, months), row.Currency)
	// ЗІБРАНЕ РОСТЕ РІВНО НА СВОЮ СТАВКУ, і це відповідь на питання «а ДЕ
	// воно лежить», яке тут колись оголосили не стосовним до цілі.
	//
	// Доти стояло «зібране не індексується», і майбутній розрив рахувався
	// як майбутня ціна мінус сьогоднішні гроші. Для цілі в шухляді це було
	// правильно випадково: у неї ставка нульова. Відколи ціль може лежати
	// на вкладі (0062), те саме припущення почало вимагати з неї внесків,
	// ніби вклад нічого не дає.
	//
	// RatePct — ВИМІРЯНА ставка цих грошей, чистими після податку, і нуль у
	// ній теж вимір: журнал цілі відсотків не нараховує. Тому при нулі
	// обидві формули нижче сходяться до старих (af == months), і в цілі
	// готівкою жодне число не зрушило.
	r := domain.MonthlyRate(row.RatePct)
	grown := row.CollectedNative.Major() * math.Pow(1+r, float64(months))
	if gap := row.TargetFutureNative.Major() - grown; gap > 0 {
		row.GapFutureNative = Major(gap, row.Currency)
		// Ануїтет: внески щомісяця в кінці місяця, кожен встигає
		// попрацювати решту строку. Ділити розрив на місяці можна лише
		// коли ставка нульова — і саме цим af і стає.
		af := annuityFactor(r, months)
		if af > 0 {
			row.RequiredFutureNative = Major(gap/af, row.Currency)
		}
		// Гривневі двійники. Множник тут одиниця за побудовою — блок
		// рахується тільки для гривневих цілей, — і саме тому він написаний
		// явно: коли (і якщо) охорона зміниться, це місце мусить упасти в
		// очі, а не мовчки почати міряти долари гривнями.
		row.GapFutureUAH = row.GapFutureNative
		row.RequiredFutureUAH = row.RequiredFutureNative
	}
}

// annuityFactor — у скільки разів виросте потік «одиниця щомісяця» за
// months місяців під місячну ставку r. При r == 0 це просто кількість
// місяців, і саме тому формула не розгалужується десь вище: нульова
// ставка тут не окремий випадок, а законне значення.
func annuityFactor(r float64, months int) float64 {
	if months <= 0 {
		return 0
	}
	if math.Abs(r) < 1e-12 {
		return float64(months)
	}
	return (math.Pow(1+r, float64(months)) - 1) / r
}

// goalETA — дата, коли ціль закриється за нинішнім темпом.
//
// Округлення ВГОРУ: половини місяця не буває, а сказати «зберешся в
// березні», коли насправді в квітні, гірше за протилежну помилку. Стеля в
// 1200 місяців (сто років) не для краси — темп у копійку на місяць дав би
// дату, яку не вміє показати ні календар, ні людина.
func goalETA(today domain.Date, months float64) string {
	if months <= 0 || math.IsNaN(months) || math.IsInf(months, 0) || months > 1200 {
		return ""
	}
	return string(today.AddMonths(int(math.Ceil(months))))
}

// goalETAFuture — коли ціль справді збереться, якщо темп не зміниться.
//
// Крок за місяцем, а не діленням, і це не примха: тут ДВІ величини
// рухаються назустріч одна одній. Зібране росте на власну ставку й на
// внесок, а сама ціна росте на інфляцію — тобто «розрив поділити на
// темп» відповідає на питання, якого ніхто не ставив, і саме воно
// суперечило вироку на екрані.
//
// Стеля 1200 місяців — та сама, що в goalETA: сто років попереду це вже
// не дата, а спосіб сказати «ніколи». Порожньо тоді й означає «ніколи».
//
// Інваріант, заради якого все це й написане: якщо темпу вистачає
// (Behind == false), дата не може бути пізнішою за дедлайн, і навпаки.
// На нього є тест.
func goalETAFuture(today domain.Date, row *Goal) string {
	if row.ActualUAH.Major() <= 0 && row.CollectedUAH.Major() <= 0 {
		return ""
	}
	r := domain.MonthlyRate(row.RatePct)
	infl := domain.MonthlyRate(row.InflationPct)
	have, price := row.CollectedUAH, row.TargetUAH
	for m := 1; m <= 1200; m++ {
		have = Major(have.Major()*(1+r)+row.ActualUAH.Major(), money.UAH)
		price = Major(price.Major()*(1+infl), money.UAH)
		if have.Cmp(price) >= 0 {
			return string(today.AddMonths(m))
		}
	}
	return ""
}

// ReserveDeposit — резервний вклад у вигляді, потрібному драбині.
type ReserveDeposit struct {
	// Months — за скільки місяців від сьогодні тіло звільниться само.
	Months float64
	// AmountUAH — тіло, грн-екв.
	AmountUAH Money
	// Revocable — договір дозволяє забрати достроково. Властивість
	// ДОГОВОРУ, не строку: за ЦКУ строковий вклад фізособи безвідкличний,
	// доки в договорі не написано інакше.
	Revocable bool
	// EarnsUAH — скільки цей вклад приносить за рік після податку.
	//
	// Float, а не Money, і це навмисно: сума по драбині доти складалась із
	// НЕЗАОКРУГЛЕНИХ доданків і округлялась раз, у кінці. Округлити кожен
	// вклад до копійки перед сумою означало б зрушити ladder_earns_uah на
	// копійку — тобто змінити число заради типу.
	EarnsUAH float64
}

// deriveReserveLadder — коли подушка стає доступною.
//
// # ЧОМУ ЦЕ НЕ ОДНЕ ЧИСЛО
//
// Питання «на скільки місяців вистачить» (Months вище) і «коли я до цього
// дістануся» різні, і друге не виводиться з першого. Подушка на 600 000 ₴
// при витратах 50 000 ₴ дає рівно 12 місяців у обох випадках — і коли вона
// лежить готівкою, і коли вона в одному річному вкладі. У другому випадку
// на третій місяць безробіття в руках не буде нічого.
//
// # ГОЛОВА Й ХВІСТ
//
// ГОЛОВА — тверда вимога, і єдина, що має право сказати «не сходиться».
// Аварія не витрачається помісячно: машина ламається на всю суму одразу.
// Скільки саме тримати миттєво доступним, знає лише людина, тож це
// налаштування (reserve_liquid_months), а не виведене число.
//
// ХВІСТ — не вимога, а РОЗМІН, і саме тому горизонт несе три числа замість
// прапорця. Строковий вклад в Україні безвідкличний за замовчуванням, але
// договір може дозволяти дострокове повернення — і тоді замок це штраф:
// тіло віддадуть, відсотки згорять. Порахувати той штраф застосунок не
// може (ставку знає банк), тож він називає лише те, що знає: доки драбина
// тягне сама, доки дотягує з розірванням, і скільки заробляє за це.
//
// Правило «сходинка на кожен місяць» тут навмисно НЕ діє. Воно змушувало б
// дробити подушку тим дрібніше, чим вона глибша — дванадцять сходинок на
// дванадцять місяців, — і оголошувало б порушенням цілком розумний стан:
// голова готівкою плюс один річний відкличний вклад на решту.
func deriveReserveLadder(r *Reserve, s *SettingsDoc, in DeriveInput) {
	if r.MonthlyExpensesUAH.Major() <= 0 {
		return // без витрат жодне з цих питань не має відповіді
	}
	liquidMonths, maxTerm := 0.0, 0.0
	if s != nil {
		if s.ReserveLiquidMonths != nil {
			liquidMonths = *s.ReserveLiquidMonths
		}
		if s.ReserveMaxTermMonths != nil {
			maxTerm = *s.ReserveMaxTermMonths
		}
	}
	r.LiquidUAH = in.ReserveLiquidUAH
	r.LiquidTargetUAH = Major(liquidMonths*r.MonthlyExpensesUAH.Major(), money.UAH)
	earns := 0.0
	for _, d := range in.ReserveDeposits {
		r.LadderRungs++
		earns += d.EarnsUAH
	}
	r.LadderEarnsUAH = Major(earns, money.UAH)
	// Горизонти рахуємо лише до ЦІЛІ подушки: далі витрачати вже нічого, і
	// рядок «на 13-й місяць бракує» описував би подушку, якої ніхто не
	// обіцяв.
	horizon := int(math.Ceil(r.TargetMonths))
	if horizon <= 0 {
		return
	}
	// Скільки сходинок треба НА РЕЖИМІ: хвіст (ціль мінус голова), але не
	// більше стелі строку — сходинку, довшу за стелю, відкрити не можна, а
	// коротших, ніж хвіст, вистачає.
	if tail := r.TargetMonths - liquidMonths; tail > 0 && maxTerm > 0 {
		r.LadderRungsTarget = int(math.Ceil(math.Min(tail, maxTerm)))
	}
	var firstGapH, lastUncovered float64
	covers, reach := 0.0, 0.0
	coversOpen, reachOpen := true, true
	for h := 1; h <= horizon; h++ {
		hf := float64(h)
		avail, reachable := in.ReserveLiquidUAH, in.ReserveLiquidUAH
		for _, d := range in.ReserveDeposits {
			switch {
			case d.Months <= hf:
				avail = avail.Add(d.AmountUAH)
				reachable = reachable.Add(d.AmountUAH)
			case d.Revocable:
				// Ще не погашений, але договір дозволяє забрати: у
				// «доступно» він не входить, у «дістати можна» — входить.
				reachable = reachable.Add(d.AmountUAH)
			}
		}
		spent := hf * r.MonthlyExpensesUAH.Major()
		// «Доки тягне» — до ПЕРШОГО недобору, а не до останнього: покриття
		// з дірою посередині це не покриття, і рахувати його далі означало
		// б назвати драбину справною через місяць після того, як вона
		// перестала бути такою.
		if coversOpen && avail.Major()+0.005 >= spent {
			covers = hf
		} else {
			coversOpen = false
		}
		if reachOpen && reachable.Major()+0.005 >= spent {
			reach = hf
		} else {
			reachOpen = false
		}
		if reachable.Major()+0.005 < spent && firstGapH == 0 {
			firstGapH, r.LadderGapUAH = hf, Major(spent-reachable.Major(), money.UAH)
		}
		if avail.Major()+0.005 < spent {
			lastUncovered = hf
		}
		r.Ladder = append(r.Ladder, ReserveRung{
			Months: hf, AvailableUAH: avail,
			ReachableUAH: reachable, SpentUAH: Major(spent, money.UAH),
		})
	}
	r.LadderCoversMonths, r.LadderReachMonths, r.LadderGapMonth = covers, reach, firstGapH
	// НАСТУПНА СХОДИНКА — і порядок тут головне.
	//
	// Доки голова не добрана, вкладу не пропонуємо взагалі, хай би скільки
	// було грошей: покласти правильну суму в неправильній формі гірше, ніж
	// не покласти нічого — гроші стануть недосяжними рівно тоді, коли
	// подушка вперше знадобиться.
	//
	// Далі беремо НАЙДАЛЬШИЙ непокритий місяць, а не найближчий: ближні
	// тримає готівка голови, а гроші, які не знадобляться півроку, мусять
	// півроку й заробляти. Стеля строку обрізає результат — і саме тому
	// картка окремо каже, що робити, коли банк такого строку не пропонує.
	if maxTerm > 0 && r.LiquidUAH.Major()+0.005 >= r.LiquidTargetUAH.Major() && lastUncovered > 0 {
		r.NextRungMonths = math.Min(lastUncovered, maxTerm)
	}
}

// ReserveTarget — ціль резерву в гривнях і розрив до неї.
//
// Винесене з deriveReserve, бо споживачів стало двоє: сама картка резерву й
// план поточного місяця (state_month.go), який відраховує подушці її стелю
// від НОВИХ грошей. Друга копія цих двох рядків розійшлася б із першою рівно
// тоді, коли хтось поправить одну з них, — а помітити це було б нічим: обидва
// числа виглядають правдоподібно поодинці.
//
// Gap лише додатний: «перебір» резерву не є браком, і від'ємне число тут UI
// прочитав би як «докласти −5 000». Ціль без місячних витрат або без цілі в
// місяцях не існує — обидва нулі означають «міряти нема чим».
// owedInterestUAH — нарахований відсоток за ВІДКРИТИМИ позиками в самого
// себе (0057). ДОДАЄТЬСЯ, а не стоїть третім обмежувачем поруч зі стелею й
// підлогою, і це не смак: max(150 000, 5 000) дав би ту саму ціль, тобто
// розрив рівно в тіло, і «поверну з відсотком» не означало б нічого.
// Стеля й підлога відповідають на питання «якої ВЕЛИЧИНИ потрібна
// подушка», надбавка — на інше, «скільки я винен згори», тож сперечатися
// за одну ціль вони не можуть.
//
// Тіла позики тут НЕМАЄ навмисно: воно вже вирахуване з подушки самим
// зняттям, і додати його вдруге означало б порахувати ту саму гривню двічі.
// Через це на повній подушці розрив сам собою дорівнює залишку боргу, а на
// недобраній — більший рівно на те, чого бракувало й до позики (0057).
func ReserveTarget(s *SettingsDoc, reserveUAH float64, debtCaps bool,
	coverUAH, owedInterestUAH float64) (target, gap float64) {
	if s == nil || s.MonthlyExpensesUAH == nil || s.ReserveTargetMonths == nil {
		return 0, 0
	}
	exp, months := *s.MonthlyExpensesUAH, *s.ReserveTargetMonths
	// Стеля на час боргу. Обрізає лише ВНИЗ і лише доки борг живий:
	// порожній ключ, нуль і більше за саму ціль не роблять нічого, тобто
	// поведінка до появи ключа зберігається за побудовою. Довід, чому це
	// стеля, а не вимикач, — при самому полі.
	if debtCaps && s.ReserveDebtMonths != nil {
		if cap := *s.ReserveDebtMonths; cap > 0 && cap < months {
			months = cap
		}
	}
	if exp <= 0 || months <= 0 {
		return 0, 0
	}
	target = exp * months
	// ПІДЛОГА: борг, який не можна погасити достроково.
	//
	// Стеля вище обрізає ціль, бо гроші корисніші в борзі. Там, де борг не
	// можна погасити раніше, це міркування перевертається: єдиний захист
	// від нього — мати чим його закрити, коли дохід зникне. Підлога стоїть
	// ПІСЛЯ стелі саме тому: вони описують різні борги й не можуть
	// сперечатися за одну ціль (довід — при debtCapsReserve).
	//
	// Порожня ціль підлогою не піднімається: коли подушки не задано зовсім,
	// вигадати її за людину означало б завести ціль, якої вона не ставила.
	// Сам рубіж покриття від цього не зникає — він показується окремими
	// полями картки.
	target = max(target, coverUAH)
	// Надбавка ПІСЛЯ обох — див. довід при сигнатурі. Порожня базова ціль
	// її не отримує зовсім (ранній return вище): вигадати подушку за
	// людину, яка її не ставила, не можна навіть заради боргу. Сама позика
	// від цього не зникає — вона показується власним блоком картки.
	if owedInterestUAH > 0 {
		target += owedInterestUAH
	}
	if d := target - reserveUAH; d > 0 {
		gap = d
	}
	return target, gap
}
