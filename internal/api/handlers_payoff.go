// GET /api/payoff — коли борги скінчаться і скільки коштуватиме дорогою.
//
// ЧОМУ ЦЕ REST, А НЕ ПОЛЕ ДОКУМЕНТА СТАНУ. План погашення — ПРОЄКЦІЯ, а не
// стан: він залежить від питання («а якщо кидати ще тисячу?») і від
// стратегії, яку обрала людина. Документ стану їде в MQTT і в знімок, тобто
// описує те, що Є. Той самий поділ, що вже проведено для /api/decisions.
//
// ТРИ СТРАТЕГІЇ РАХУЮТЬСЯ ЗАВЖДИ, а не лише обрана. Без «лише мінімалки»
// немає з чим порівняти, а «швидше на 7 місяців» — це і є та відповідь, по
// яку сюди приходять. Дешево: прохід уперед — це десятки місяців на
// десяток боргів.
package api

import (
	"math"
	"net/http"
	"strings"
	"time"

	money "github.com/Rhymond/go-money"

	"github.com/ODDsama/oddinvest/internal/domain"
	"github.com/ODDsama/oddinvest/internal/engine"
	"github.com/ODDsama/oddinvest/internal/payoff"
	"github.com/ODDsama/oddinvest/internal/state"
)

type payoffDebtJSON struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
	Kind string `json:"kind"`
	// Rate — ефективна річна, %. Basis каже, звідки вона: виведена з
	// графіка платежів чи перерахована із заявленої банком.
	Rate  float64 `json:"rate_pct"`
	Basis string  `json:"rate_basis"`
	// RealPct — та сама ставка за вирахуванням знецінення, щоб її можна
	// було покласти поруч із реальною дохідністю портфеля.
	RealPct float64 `json:"real_pct"`
	// RateParts — розклад тієї самої ставки (engine/rate_breakdown.go). Ключ
	// спільний із рештою екранів саме тому, що розклад малює один
	// компонент; імʼя поля тут інше, бо Rate вище вже зайняте самою
	// ставкою.
	RateParts *state.RateBreakdown `json:"rate_parts,omitempty"`
	Left      engine.MoneyJSON     `json:"left"`
	// PrepayHelps — чи доходять до цього боргу гроші ПОНАД обовʼязкове;
	// PrepayBasis — чому. Друге поле не прикраса до першого: «банк бере
	// комісії за всі місяці» вимагає лишити борг у спокої, а «не з'ясовано»
	// — сходити в банк, і одне «ні» на обидва сховало б другу дію.
	PrepayHelps bool   `json:"prepay_helps"`
	PrepayBasis string `json:"prepay_basis,omitempty"`
	// CloseDate — коли цей борг закриється за обраною стратегією.
	CloseDate string `json:"close_date,omitempty"`
}

type payoffPlanJSON struct {
	Strategy string `json:"strategy"`
	Months   int    `json:"months"`
	// FreeDate — місяць, у якому не лишиться жодного боргу.
	FreeDate string           `json:"free_date,omitempty"`
	Paid     engine.MoneyJSON `json:"paid"`
	// Cost — скільки з Paid лишається банку: комісії розстрочок і відсотки
	// картки. Саме воно, а не сума платежів, є ціною боргу.
	Cost engine.MoneyJSON `json:"cost"`
	// Unfunded — за цієї стратегії борг не гаситься взагалі: мінімалка не
	// покриває навіть відсотка. Не помилка розрахунку, а стан, який треба
	// побачити.
	Unfunded bool `json:"unfunded,omitempty"`
}

type payoffMonthJSON struct {
	Month string           `json:"month"`
	Paid  engine.MoneyJSON `json:"paid"`
	Cost  engine.MoneyJSON `json:"cost"`
	Left  engine.MoneyJSON `json:"left"`
}

type payoffSensitivityJSON struct {
	Extra engine.MoneyJSON `json:"extra"`
	// MonthsSaved / CostSaved — скільки місяців і грошей дає ця добавка
	// ПРОТИ обраної суми. Різницею, а не абсолютом: питання тут «що дасть
	// іще тисяча», і відповідь на нього — різниця.
	MonthsSaved int              `json:"months_saved"`
	CostSaved   engine.MoneyJSON `json:"cost_saved"`
}

type payoffGraceJSON struct {
	DebtID int64  `json:"debt_id"`
	Name   string `json:"name"`
	// DueDate — до якого числа треба внести (минуле й відʼємне DaysToDue —
	// прострочено); FullDue — скільки, щоб не платити відсотків зовсім;
	// MinDue — щоб не отримати штраф і підвищену ставку. Два пороги, бо
	// помилки дві.
	DueDate   string           `json:"due_date,omitempty"`
	DaysToDue int              `json:"days_to_due,omitempty"`
	FullDue   engine.MoneyJSON `json:"full_due"`
	MinDue    engine.MoneyJSON `json:"min_due"`
	// BringByDue — скільки треба ПРИНЕСТИ до дати: виписка за вирахуванням
	// своїх грошей на картці. Окремо від Free, бо Free рахує ще й частини
	// розстрочок, у яких СВІЙ строк (довід — при CardStatus.BringByDue).
	BringByDue engine.MoneyJSON `json:"bring_by_due"`
	// NonGrace — готівка й перекази. Поруч із порогом, бо він про них
	// мовчить: на них відсоток іде й тоді, коли виписку закрито вчасно.
	NonGrace engine.MoneyJSON `json:"non_grace"`
	// NoGrace і DueStale — ті самі дві ознаки, за якими говорить задача на
	// «Сьогодні» (довід — при CardStatus). Готовими, щоб плитка тут не
	// вирішувала вдруге й не радила протилежного.
	NoGrace  bool `json:"no_grace,omitempty"`
	DueStale bool `json:"due_stale,omitempty"`
	// Free — скільки СВОЇХ грошей лишається після виписки й найближчих
	// частин розстрочок.
	Free engine.MoneyJSON `json:"free"`
	// InstallmentDue — ті самі частини окремим числом. Окремим, бо в них
	// СВІЙ строк: вони спишуться до розрахункової дати, але потраплять у
	// наступну виписку (довід — при CardStatus.BringByDue).
	InstallmentDue engine.MoneyJSON `json:"installment_due,omitempty"`
	// MissFullCost / MissMinCost — ціна кожної з двох помилок за місяць.
	MissFullCost engine.MoneyJSON `json:"miss_full_cost"`
	MissMinCost  engine.MoneyJSON `json:"miss_min_cost"`
	// Exit — режим виходу з ліміту, якщо на картці названа дата. Тут, а не
	// окремим блоком відповіді: питання те саме («що з цією карткою»), і
	// два списки з однаковими рядками довелося б звіряти очима.
	Exit *payoffExitJSON `json:"exit,omitempty"`
	// MarkDate / MarkAgeDays — на чому це все стоїть. Вік звірки
	// показується завжди: місячної давнини баланс кредитки — це спогад.
	MarkDate    string `json:"mark_date,omitempty"`
	MarkAgeDays int    `json:"mark_age_days,omitempty"`
	Known       bool   `json:"known"`
}

// payoffExitJSON — вихід із кредитного ліміту: скільки можна витрачати.
type payoffExitJSON struct {
	// Cards — усі картки, що входять у цей план. Гроші в них спільні, тож
	// план один; назви потрібні, щоб було видно, про які саме борги мова.
	Cards  []string `json:"cards"`
	ExitBy string   `json:"exit_by"`
	Months float64  `json:"months"`
	// Installments — щомісячні платежі карткових розстрочок. Третій відтік
	// із картки поруч із витратами й портфелем, і саме тому окремо.
	Installments engine.MoneyJSON `json:"installments"`
	// Planned — планові разові витрати з картки, у середньому за місяцями
	// вікна. Четвертий відтік, і окремо від Installments з тієї ж причини,
	// з якої ті окремо від витрат: розстрочка — графік банку, планова
	// витрата — рішення власника, яке можна зсунути або скасувати.
	Planned engine.MoneyJSON `json:"planned,omitempty"`
	// SpendCap — головне число: скільки можна витрачати на місяць, щоб
	// устигнути. NeedPerMonth — скільки треба звільняти.
	SpendCap     engine.MoneyJSON `json:"spend_cap"`
	NeedPerMonth engine.MoneyJSON `json:"need_per_month"`
	// Feasible — стеля додатна. Хибне означає «не встигнути навіть при
	// нульових витратах»: окреме твердження, а не «мало».
	Feasible bool `json:"feasible"`
	// ShortPerMonth — наскільки нинішні витрати перевищують стелю.
	ShortPerMonth engine.MoneyJSON `json:"short_per_month,omitempty"`
	// ETADate — коли вийдеш за НИНІШНІМИ витратами; порожньо, коли борг не
	// меншає.
	ETADate string `json:"eta_date,omitempty"`
	// GrossUAH / InvestUAH — з чого це пораховано: увесь дохід місяця й та
	// його частина, яку зараз виводять в інструменти. Показуються, бо без
	// них стеля виглядає взятою зі стелі.
	Gross  engine.MoneyJSON `json:"gross"`
	Invest engine.MoneyJSON `json:"invest"`
	// SpendUsed — витрати, з якими рахували; SpendBasis — «виміряно» чи
	// «заявлено»; SpendDeclared / SpendMeasured — обидва числа поруч, а
	// BurnWhy каже, чому виміру немає (рішення власника: розбіжність
	// вголос).
	SpendUsed     engine.MoneyJSON `json:"spend_used"`
	SpendBasis    string           `json:"spend_basis"`
	SpendDeclared engine.MoneyJSON `json:"spend_declared,omitempty"`
	// ВКАЗІВНИКОМ, а не значенням, і це не стиль: omitempty на структурі
	// НЕ ДІЄ (та сама пастка, що вже названа при allocLine.Amount).
	// Значенням поле їхало б у браузер як {"amount":"","currency":""} і
	// читалось як «виміряно 0,00 ₴» — тобто застосунок стверджував би
	// нульові витрати там, де виміру не було зовсім. Спіймано вживу.
	SpendMeasured *engine.MoneyJSON `json:"spend_measured,omitempty"`
	BurnWhy       string            `json:"burn_why,omitempty"`
	BurnFrom      string            `json:"burn_from,omitempty"`
	BurnTo        string            `json:"burn_to,omitempty"`
	// WithInvest* — те саме, якщо на картку піде й інвестиційна частка.
	// Другий рядок, а не перемикач: рішення власника — вирішувати щомісяця,
	// а застосунок називає ціну числом.
	WithInvestSpendCap engine.MoneyJSON `json:"with_invest_spend_cap"`
	WithInvestETADate  string           `json:"with_invest_eta_date,omitempty"`
	// OnCard — залишок: скільки з валового доходу лишається на картці ПІСЛЯ
	// портфельної частки, платежів карткових розстрочок і планових разових
	// витрат. Саме ці гроші й воюють із побутовими витратами; без
	// віднімання розстрочок рядок обіцяв би на їхню суму більше, ніж є (на
	// бойових даних — на 6 187,30 ₴/міс). Саме він гасить борг, і саме
	// його не було видно ніде.
	//
	// ЧИСЛО РАХУЄТЬСЯ ТУТ, а не приходить готовим, і тому мусить
	// повторювати onCard із domain.CardExit доданок у доданок: розійшовшись
	// із ним, воно не завалить нічого — просто ланцюг на екрані перестане
	// сходитися зі стелею під ним.
	OnCard engine.MoneyJSON `json:"on_card"`
	// Headroom — обернене питання: на скільки ще можна залізти в ліміт при
	// цих витратах і все одно вийти до дати. Зі знаком: відʼємне — той
	// самий перебір, що й ShortPerMonth, разом за всі місяці. MaxDebt —
	// гранична глибина боргу (борг плюс запас). WithInvestHeadroom — те
	// саме з докинутою інвестиційною часткою.
	Headroom           engine.MoneyJSON `json:"headroom"`
	MaxDebt            engine.MoneyJSON `json:"max_debt"`
	WithInvestHeadroom engine.MoneyJSON `json:"with_invest_headroom"`
	// LimitLeft — скільки ще дозволяють самі ліміти карток. Вказівник з
	// тієї самої причини, що й SpendMeasured: «ліміт не заданий» мусить
	// доїхати до браузера як відсутність, а не як «0,00 ₴».
	LimitLeft *engine.MoneyJSON `json:"limit_left,omitempty"`
	// StartDebt — борг на початок вікна, від якого йде відлік; DebtNow —
	// зараз. Коли вікно починається з місяця звірки (MarkDate непорожнє),
	// три *BeforeMark кажуть, із чого борг на початок відновлено. Вказівники
	// з тієї самої причини, що й SpendMeasured.
	StartDebt              engine.MoneyJSON  `json:"start_debt"`
	DebtNow                engine.MoneyJSON  `json:"debt_now"`
	StartMonth             string            `json:"start_month"`
	MarkDate               string            `json:"mark_date,omitempty"`
	PaidBeforeMark         *engine.MoneyJSON `json:"paid_before_mark,omitempty"`
	InstallmentsBeforeMark *engine.MoneyJSON `json:"installments_before_mark,omitempty"`
	SpendBeforeMark        *engine.MoneyJSON `json:"spend_before_mark,omitempty"`
	// Schedule — прохід балансу вперед. Порожній, коли борг не меншає.
	Schedule []payoffExitStepJSON `json:"schedule,omitempty"`
}

// payoffExitStepJSON — один місяць проходу до нуля.
type payoffExitStepJSON struct {
	Month        string           `json:"month"`
	Gross        engine.MoneyJSON `json:"gross"`
	Invest       engine.MoneyJSON `json:"invest"`
	Installments engine.MoneyJSON `json:"installments"`
	Planned      engine.MoneyJSON `json:"planned,omitempty"`
	Spend        engine.MoneyJSON `json:"spend"`
	Left         engine.MoneyJSON `json:"left"`
}

type payoffResp struct {
	Strategy string           `json:"strategy"`
	Extra    engine.MoneyJSON `json:"extra"`
	// ExtraFrom — звідки взялося це число. Сума без походження читається
	// як вимога застосунку, а не як те, що людина сама собі поставила.
	ExtraFrom string           `json:"extra_from,omitempty"`
	Debts     []payoffDebtJSON `json:"debts"`
	Total     engine.MoneyJSON `json:"total"`
	Plan      payoffPlanJSON   `json:"plan"`
	// Compare — усі три стратегії поруч, у місяцях і в гривнях.
	Compare     []payoffPlanJSON        `json:"compare"`
	Schedule    []payoffMonthJSON       `json:"schedule,omitempty"`
	Sensitivity []payoffSensitivityJSON `json:"sensitivity,omitempty"`
	// Grace — пільговий цикл карток. Не входить у чергу погашення (довід у
	// internal/payoff), але саме тут його ціна стає видимою.
	Grace []payoffGraceJSON `json:"grace,omitempty"`
	// PrepayNone — дострокові гроші нема куди подіти: у жодному боргу вони
	// нічого не скасовують. Окремим прапорцем, бо на екрані це не «нуль
	// економії», а причина, з якої три стратегії збігаються за побудовою;
	// без нього сторінка показала б три однакові рядки мовчки.
	PrepayNone bool `json:"prepay_none,omitempty"`
	// InvestInsteadPct — реальна дохідність портфеля, щоб покласти її
	// поруч зі ставками боргів. Без вироку: рядки порівнює людина, а
	// застосунок лише ставить числа в одну колонку.
	InvestInsteadPct float64 `json:"invest_instead_pct,omitempty"`
	// DevaluationPct — знецінення, яким переведені номінальні ставки в
	// реальні. Показується, бо без нього real_pct читається як магія.
	DevaluationPct float64 `json:"devaluation_pct"`
	// Note — чого в цих числах свідомо немає.
	Note string `json:"note,omitempty"`
}

func (s *Server) handlePayoff(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	now := time.Now()
	today := domain.NewDate(now)

	strategy := strings.TrimSpace(r.URL.Query().Get("strategy"))
	switch strategy {
	case payoff.Avalanche, payoff.Snowball, payoff.Minimum:
	default:
		// Замовчування — лавина: спершу найдорожчий за ставкою, найзвичніше
		// правило. Найдешевшою вона буває не завжди (довід — при
		// payoff.Avalanche), тому відповідь несе всі три поруч.
		strategy = payoff.Avalanche
	}

	rates, err := s.Rates(ctx)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	debts, err := s.st.ListDebts(ctx)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	marks, err := s.st.ListDebtMarks(ctx)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	ops, err := s.st.ListDebtOps(ctx)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}

	// Скільки є ПОНАД обовʼязкове. Без параметра береться не нуль, а
	// власна стеля застосунку (doc.debt.fill_now_uah) — те саме число, яке
	// розкладка вирізає на борг із кожного надходження.
	//
	// Нуль замовчуванням був би гіршим за відсутність відповіді: на
	// мінімалках картковий борг не гаситься НІКОЛИ, тож усі три стратегії
	// казали б «ніколи», і сторінка мовчала б рівно про те, по що на неї
	// приходять. Друге означення «скільки в мене є» при цьому не заводиться
	// — воно береться з документа.
	extra, extraFrom := int64(0), "стеля дострокового погашення"
	investPct := 0.0
	var exitDoc *state.DebtExit
	if doc, derr := s.BuildState(ctx, now); derr == nil && doc != nil {
		if doc.Debt != nil {
			exitDoc = doc.Debt.Exit
		}
		if doc.Debt != nil && doc.Debt.FillNowUAH.Major() > 0 {
			extra = int64(math.Round(doc.Debt.FillNowUAH.Major() * 100))
		}
		// ЗАПАСНОГО ЗНАЧЕННЯ З ГРОШЕЙ МІСЯЦЯ ТУТ БІЛЬШЕ НЕМАЄ.
		//
		// Стояло MonthPlan.LeftUAH — «те, що лишилось закинути цього
		// місяця», — і це ПОРТФЕЛЬНІ гроші. Відколи стеля дострокового
		// міряється від карткових, підставляти сюди портфельні означало б
		// змішати два контури в одному числі: сторінка казала б «за такого
		// темпу борг закриється тоді-то», маючи на увазі гроші, які на борг
		// не підуть.
		//
		// Коли стеля мовчить (share не заданий або на картці нічого не
		// лишається), extra чесно дорівнює нулю, і сторінка каже про це
		// прямо — разом із полем «своє число».
		investPct = doc.BlendedYieldRealPct
	}
	if raw := strings.TrimSpace(r.URL.Query().Get("extra")); raw != "" {
		if extra, err = domain.ParseDecimalToMinor(raw, money.UAH); err != nil {
			writeErr(w, http.StatusBadRequest, err)
			return
		}
		extra = max(extra, 0)
		extraFrom = "твоє число"
	}

	deval := s.Devaluation(ctx)
	rc := s.NewRateContext(ctx, deval)
	list := payoff.BuildDebts(debts, marks, ops, rates, today)

	out := payoffResp{
		Strategy:         strategy,
		Extra:            engine.ToMoneyJSON(money.New(extra, money.UAH)),
		ExtraFrom:        extraFrom,
		DevaluationPct:   deval,
		InvestInsteadPct: investPct,
		Debts:            make([]payoffDebtJSON, 0, len(list)),
		Note: "У черзі лише те, на що нараховують: розстрочки й непільгова частина картки. " +
			"Оборот у межах пільгового періоду сюди не входить — його ціна показана окремо. " +
			"Коли борг закривається, його обовʼязковий платіж із наступного місяця йде на " +
			"дострокове погашення наступного в черзі — увесь, а не частка; «лише мінімалки» " +
			"цього не роблять. Стеля дострокового на картці боргу росте повільніше, тож " +
			"ці дати — за умови, що ви й далі платите в борги стільки ж.",
	}
	run := payoff.Simulate(list, strategy, extra)
	out.PrepayNone = len(list) > 0
	var total int64
	// Порядок рядків — це ЧЕРГА ПОГАШЕННЯ обраної стратегії, а не порядок
	// зі сховища. Список, у якому перший рядок не той, що гаситься першим,
	// довелося б читати очима проти власного заголовка.
	for _, i := range payoff.Order(list, strategy) {
		d := list[i]
		total += d.Left
		row := payoffDebtJSON{
			ID: d.ID, Name: d.Name, Kind: d.Kind,
			Rate:        domain.Round2(d.Rate),
			Basis:       d.RateBasis,
			Left:        engine.ToMoneyJSON(money.New(d.Left, money.UAH)),
			PrepayHelps: d.Prepayable,
			PrepayBasis: d.PrepayBasis,
		}
		if d.Prepayable {
			out.PrepayNone = false
		}
		if d.RateBasis != domain.DebtRateNone {
			// RealYield приймає ЧАСТКУ, а ставка боргу — у відсотках.
			row.RealPct = domain.Round2(engine.RealYield(d.Rate/100, money.UAH, deval) * 100)
			// Погашення боргу нічого не заробляє — воно перестає
			// витрачати, — тож податку тут немає й валова дорівнює чистій.
			row.RateParts = rc.Breakdown(d.Rate/100, d.Rate/100, money.UAH, d.RateBasis)
		}
		if m, ok := run.CloseAt[d.ID]; ok {
			row.CloseDate = engine.MonthKeyAt(today, m)
		}
		out.Debts = append(out.Debts, row)
	}
	out.Total = engine.ToMoneyJSON(money.New(total, money.UAH))
	out.Plan = payoffPlanToJSON(strategy, run, today)

	for _, alt := range []string{payoff.Avalanche, payoff.Snowball, payoff.Minimum} {
		r := run
		if alt != strategy {
			r = payoff.Simulate(list, alt, extra)
		}
		out.Compare = append(out.Compare, payoffPlanToJSON(alt, r, today))
	}

	out.Schedule = payoffSchedule(run, total, today)

	// Чутливість — рівно про те, що людина може зробити завтра: додати
	// тисячу чи пʼять. Абсолютних чисел тут немає навмисно, лише різниця
	// проти нинішнього темпу.
	// Чутливість мовчить, коли база не гаситься взагалі: «на 591 місяць
	// швидше» — це різниця з пʼятдесятирічною стелею проходу, тобто число
	// про стелю, а не про гроші.
	//
	// І мовчить, коли дострокові гроші нема куди подіти: усі різниці там
	// нульові за побудовою, а рядок «що дасть іще тисяча» з нулями читався
	// б як поломка розрахунку замість відповіді «нічого, і ось чому».
	if len(list) > 0 && strategy != payoff.Minimum && !run.Unfunded && !out.PrepayNone {
		for _, step := range []int64{1_000_00, 5_000_00} {
			alt := payoff.Simulate(list, strategy, extra+step)
			out.Sensitivity = append(out.Sensitivity, payoffSensitivityJSON{
				Extra:       engine.ToMoneyJSON(money.New(step, money.UAH)),
				MonthsSaved: run.Months - alt.Months,
				CostSaved:   engine.ToMoneyJSON(money.New(run.Cost-alt.Cost, money.UAH)),
			})
		}
	}

	for _, d := range debts {
		if !d.IsCard() || d.Closed() {
			continue
		}
		st := domain.CardState(d, marks, ops, debts, today)
		missFull, missMin := payoff.GraceCost(d, st)
		row := payoffGraceJSON{
			DebtID: d.ID, Name: d.Name,
			DueDate: string(st.DueDate), DaysToDue: st.DaysToDue,
			FullDue:    engine.ToMoneyJSON(money.New(st.StatementDue, d.Currency)),
			MinDue:     engine.ToMoneyJSON(money.New(st.MinDue, d.Currency)),
			BringByDue: engine.ToMoneyJSON(money.New(st.BringByDue, d.Currency)),
			NonGrace:   engine.ToMoneyJSON(money.New(st.NonGrace, d.Currency)),
			NoGrace:    st.NoGrace, DueStale: st.DueStale,
			Free:           engine.ToMoneyJSON(money.New(st.Free, d.Currency)),
			InstallmentDue: engine.ToMoneyJSON(money.New(st.InstallmentDue, d.Currency)),
			MissFullCost:   engine.ToMoneyJSON(money.New(missFull, d.Currency)),
			MissMinCost:    engine.ToMoneyJSON(money.New(missMin, d.Currency)),
			MarkDate:       string(st.MarkDate), MarkAgeDays: st.MarkAgeDays,
			Known: st.Known,
		}
		// Числа режиму виходу приходять ГОТОВИМИ з документа: середній
		// дохід місяців до цілі вміє порахувати лише будівник (шапка
		// state.DebtExit), і другий його екземпляр тут розійшовся б із
		// першим на першому ж перехідному місяці.
		row.Exit = exitJSONOf(exitDoc, d.Name)
		out.Grace = append(out.Grace, row)
	}

	if err := s.Present(r.Context(), &out); err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

func payoffPlanToJSON(strategy string, run payoff.Run, today domain.Date) payoffPlanJSON {
	out := payoffPlanJSON{
		Strategy: strategy,
		Months:   run.Months,
		Paid:     engine.ToMoneyJSON(money.New(run.Paid, money.UAH)),
		Cost:     engine.ToMoneyJSON(money.New(run.Cost, money.UAH)),
		Unfunded: run.Unfunded,
	}
	if !run.Unfunded && run.Months > 0 {
		out.FreeDate = engine.MonthKeyAt(today, run.Months-1)
	}
	return out
}

// payoffSchedule зводить кроки в помісячні рядки: скільки віддано, скільки
// з того лишилось банку й скільки боргу ще попереду.
func payoffSchedule(run payoff.Run, total int64, today domain.Date) []payoffMonthJSON {
	if len(run.Steps) == 0 {
		return nil
	}
	type acc struct{ paid, cost, principal int64 }
	per := map[int]*acc{}
	last := 0
	for _, st := range run.Steps {
		a := per[st.Month]
		if a == nil {
			a = &acc{}
			per[st.Month] = a
		}
		a.paid += st.Paid
		a.cost += st.Cost
		a.principal += st.Principal
		last = max(last, st.Month)
	}
	left := total
	out := make([]payoffMonthJSON, 0, last+1)
	for m := 0; m <= last; m++ {
		a := per[m]
		if a == nil {
			a = &acc{}
		}
		left -= a.principal
		left = max(left, 0)
		out = append(out, payoffMonthJSON{
			Month: engine.MonthKeyAt(today, m),
			Paid:  engine.ToMoneyJSON(money.New(a.paid, money.UAH)),
			Cost:  engine.ToMoneyJSON(money.New(a.cost, money.UAH)),
			Left:  engine.ToMoneyJSON(money.New(left, money.UAH)),
		})
	}
	return out
}

// exitJSONOf — спільний блок виходу, показаний при НАЗВАНІЙ картці.
//
// Блок один на всі картки з ціллю (гроші в них спільні), тож звірка за
// назвою відповідає на інше питання: чи бере ця картка участь у плані.
// Показуємо його лише при ПЕРШІЙ зі своїх карток, інакше той самий план
// намалювався б двічі й читався як два різні.
func exitJSONOf(e *state.DebtExit, card string) *payoffExitJSON {
	if e == nil || len(e.Cards) == 0 || e.Cards[0] != card {
		return nil
	}
	uah := func(v float64) engine.MoneyJSON {
		return engine.ToMoneyJSON(money.New(int64(math.Round(v*100)), money.UAH))
	}
	out := &payoffExitJSON{
		Cards:  e.Cards,
		ExitBy: e.ExitBy, Months: e.Months,
		Installments: uah(e.InstallmentsUAH.Major()), Planned: uah(e.PlannedUAH.Major()),
		SpendCap: uah(e.SpendCapUAH.Major()), NeedPerMonth: uah(e.NeedPerMonthUAH.Major()),
		Feasible: e.Feasible, ShortPerMonth: uah(e.ShortPerMonthUAH.Major()),
		ETADate: e.ETADate,
		Gross:   uah(e.GrossUAH.Major()), Invest: uah(e.InvestUAH.Major()),
		SpendUsed: uah(e.SpendUsedUAH.Major()), SpendBasis: e.SpendBasis,
		SpendDeclared: uah(e.SpendDeclaredUAH.Major()),
		BurnWhy:       e.BurnWhy, BurnFrom: e.BurnFrom, BurnTo: e.BurnTo,
		WithInvestSpendCap: uah(e.WithInvestSpendCapUAH.Major()),
		WithInvestETADate:  e.WithInvestETADate,
		OnCard:             uah(e.GrossUAH.Major() - e.InvestUAH.Major() - e.InstallmentsUAH.Major() - e.PlannedUAH.Major()),
		Headroom:           uah(e.HeadroomUAH.Major()),
		MaxDebt:            uah(e.MaxDebtUAH.Major()),
		WithInvestHeadroom: uah(e.WithInvestHeadroomUAH.Major()),
		StartDebt:          uah(e.StartDebtUAH.Major()), DebtNow: uah(e.DebtNowUAH.Major()),
		StartMonth: e.StartMonth, MarkDate: e.MarkDate,
	}
	if e.LimitLeftUAH != nil {
		l := uah((*e.LimitLeftUAH).Major())
		out.LimitLeft = &l
	}
	if e.MarkDate != "" {
		p, i, s := uah(e.PaidBeforeMarkUAH.Major()), uah(e.InstallmentsBeforeMarkUAH.Major()), uah(e.SpendBeforeMarkUAH.Major())
		out.PaidBeforeMark, out.InstallmentsBeforeMark, out.SpendBeforeMark = &p, &i, &s
	}
	for _, st := range e.Schedule {
		out.Schedule = append(out.Schedule, payoffExitStepJSON{
			Month: st.Month, Gross: uah(st.GrossUAH.Major()), Invest: uah(st.InvestUAH.Major()),
			Installments: uah(st.InstallmentsUAH.Major()), Planned: uah(st.PlannedUAH.Major()),
			Spend: uah(st.SpendUAH.Major()), Left: uah(st.LeftUAH.Major()),
		})
	}
	if e.SpendMeasuredUAH.Major() > 0 {
		m := uah(e.SpendMeasuredUAH.Major())
		out.SpendMeasured = &m
	}
	return out
}
