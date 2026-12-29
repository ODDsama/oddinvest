// Package settings — реєстр налаштувань: одне місце, де ключ описаний повністю.
//
// Досі ключ доводилось вписувати в тринадцять місць, і машиною
// перевірялися лише два зв'язки з них. Наслідок був не теоретичний:
// `monthly_target_uah` лишився сутністю в Home Assistant після того, як
// бекенд прибрав ключ, тож кожен рух слайдера давав 400 — і дізнатись про
// це не було де.
//
// Тепер ключ описується ТУТ, а `Keys`, перевірка на число й
// заповнення SettingsDoc виводяться з опису. Схема лишається окремою
// (вона контракт, а не код), але звіряється з реєстром тестом.

package settings

import (
	"fmt"
	"maps"
	"math"
	"slices"
	"strconv"
	"strings"

	"github.com/ODDsama/oddinvest/internal/domain"
	"github.com/ODDsama/oddinvest/internal/state"
	money "github.com/Rhymond/go-money"
)

// Def — опис одного ключа.
//
// Num і Str — куди класти значення в SettingsDoc; заповнений рівно один
// із них, і саме він каже, число це чи рядок. Обидва nil означає
// «ключ приймається, але в документ не публікується» — так живе
// `import_since`: він робочий стан імпорту, а не політика портфеля, і
// споживає його сам імпорт.
type Def struct {
	Key string
	Num func(*state.SettingsDoc) **float64
	Str func(*state.SettingsDoc) *string
	// Label — підпис поля на екрані: помилка називає його, а не ключ, бо
	// ключа людина ніде не бачить. Обовʼязковий у числових — рядкові або
	// вибираються зі списку, або приймаються як є. Той самий підпис стоїть у
	// формах «Політики», і збіг звіряє TestSettingLabelsMatchPolicyForms.
	Label string
	// Why — навіщо ключ існує. Не для UI: це підказка тому, хто
	// наступного разу питатиме «а це ще потрібно?».
	Why string
	// Enum — допустимі значення СТРОКОВОГО ключа. Порожньо = приймається
	// будь-який рядок, і так живе goal_date (дата, не перелік).
	//
	// Там, де від значення залежить, ЧИ ВІДБУДЕТЬСЯ дія, цього замало:
	// друкарська помилка в reserve_fill_from мовчки вимкнула б подушку, і
	// шукати причину довелось би в чужих числах. Тому перелік, і перевірка
	// в тому самому Validate, який ділять запис і превʼю.
	//
	// reinvest_rank доти жив без переліку, з доводом «невідомий режим не
	// збігається з жодною гілкою рейтингу — гірше не стає». Довід був
	// хибний двічі: невідомий режим падає в гілку «під план» (default у
	// lessSuggestion), тобто описка мовчки міняє порядок порад на інший;
	// і схема контракту обіцяє читачеві рівно чотири значення, а документ
	// публікував рядок як є.
	Enum []string
}

// numeric — чи мусить значення бути невід'ємним числом. Виводиться з
// того, куди ключ пишеться: окремого списку більше немає, тож «додав
// ключ, забув про валідацію» стало неможливим.
func (d Def) numeric() bool { return d.Num != nil }

// Registry — усі ключі застосунку.
//
// Порядок групами, як їх бачить користувач у «Налаштуваннях».
var Registry = []Def{
	{Key: "usd_target_share_pct", Label: "Цільова частка USD, %", Num: func(s *state.SettingsDoc) **float64 { return &s.USDTargetSharePct },
		Why: "цільова частка валюти в капіталі"},
	{Key: "eur_target_share_pct", Label: "Цільова частка EUR, %", Num: func(s *state.SettingsDoc) **float64 { return &s.EURTargetSharePct },
		Why: "цільова частка валюти в капіталі"},
	// Мета — ПАРОЮ, як витрати нижче, і перелік валют обовʼязковий з того
	// самого доводу.
	{Key: "goal_amount", Label: "Мета капіталу", Num: func(s *state.SettingsDoc) **float64 { return &s.GoalAmount },
		Why: "скільки хочу накопичити; з нього виводиться місячний план"},
	{Key: "goal_currency", Str: func(s *state.SettingsDoc) *string { return &s.GoalCurrency },
		Enum: []string{"UAH", "USD", "EUR"},
		Why:  "у якій валюті названа мета; порожньо = гривня"},
	{Key: "goal_date", Str: func(s *state.SettingsDoc) *string { return &s.GoalDate },
		Why: "дедлайн цілі"},
	{Key: "uah_devaluation_pct", Label: "Гривня слабшає, %/рік", Num: func(s *state.SettingsDoc) **float64 { return &s.UAHDevaluationPct },
		Why: "очікуване знецінення гривні; порожньо = виміряне з курсів"},
	{Key: "terminal_rate_pct", Label: "Довгострокова ставка ОВДП, %", Num: func(s *state.SettingsDoc) **float64 { return &s.TerminalRatePct },
		Why: "довгострокова ставка ОВДП, до якої сповзає сьогоднішня"},
	{Key: "rate_glide_years", Label: "Ставка сповзає туди за, років", Num: func(s *state.SettingsDoc) **float64 { return &s.RateGlideYears },
		Why: "за скільки років ставка туди сповзає"},

	{Key: "reinvest_rank", Str: func(s *state.SettingsDoc) *string { return &s.ReinvestRank },
		Why:  "критерій порядку порад: розкладка, маршрут, задача «Дохід чекає»",
		Enum: []string{"plan", "rate", "short", "ladder"}},
	// Відповіді опитування стратегії (JSON {питання: відповідь}). Не
	// політика — на числа не впливають, — тож у документ не публікуються;
	// але й не чернетка браузера: доти жили в localStorage і зникали з
	// іншого пристрою чи після чистки сайту, а набір без них показує не ті
	// збіги. Ключ налаштувань, а не app_state, бо відповіді належать
	// портфелю й мусять їхати з його бекапом.
	{Key: "strategy_answers", Why: "відповіді опитування стратегії, JSON; читає лише UI"},
	// Примітки аркуша для близьких: {"general": "…", "places": {установа: "…"}}.
	// Тут, а не таблицею: їх пише одна форма цілком, запитів до них немає, і
	// вони мусять їхати з бекапом портфеля. Ключем установи є її НАЗВА, бо
	// банк вкладу й адміністратор НПФ — текст без запису в довіднику;
	// примітку перейменованої установи сторінка показує окремо, а не губить.
	{Key: "family_notes", Why: "примітки аркуша для близьких, JSON; читає лише UI"},

	// Валюта ЗВІТНОСТІ — у чому документ і застосунок показують гроші.
	// Облік лишається в гривні: база, домен і добовий знімок валюти звітності
	// не бачать, перекладає на неї лише шар презентації на виході
	// (internal/present). Тут, у settings, а не в app_state: це фінансова
	// політика портфеля — HA дістає документ у цій валюті, тож вона мусить
	// їхати разом із портфелем, а не з браузером. Перелік обов'язковий з
	// того самого доводу, що в monthly_expenses_currency нижче.
	{Key: "report_currency", Str: func(s *state.SettingsDoc) *string { return &s.ReportCurrency },
		Enum: []string{"UAH", "USD", "EUR"},
		Why:  "у якій валюті звітує документ і застосунок; порожньо = гривня, облік завжди в гривні"},

	{Key: "deposit_min_usd", Label: "Мінімум вкладу USD", Num: func(s *state.SettingsDoc) **float64 { return &s.DepositMinUSD },
		Why: "мінімальне вкладення у вклад; воно ж поріг «готовий до реінвесту»"},
	{Key: "deposit_min_eur", Label: "Мінімум вкладу EUR", Num: func(s *state.SettingsDoc) **float64 { return &s.DepositMinEUR }},
	{Key: "deposit_min_uah", Label: "Мінімум вкладу UAH", Num: func(s *state.SettingsDoc) **float64 { return &s.DepositMinUAH }},
	{Key: "deposit_rate_usd_pct", Label: "Ставка нового вкладу USD, %", Num: func(s *state.SettingsDoc) **float64 { return &s.DepositRateUSDPct },
		Why: "ставка НОВОГО вкладу; без неї поради у цій валюті немає"},
	{Key: "deposit_rate_eur_pct", Label: "Ставка нового вкладу EUR, %", Num: func(s *state.SettingsDoc) **float64 { return &s.DepositRateEURPct }},
	{Key: "deposit_rate_uah_pct", Label: "Ставка нового вкладу UAH, %", Num: func(s *state.SettingsDoc) **float64 { return &s.DepositRateUAHPct }},

	// Витрати ДВОМА ключами, а не одним. Сума й валюта нарізно тому, що
	// перевіряються вони по-різному: сума — невід'ємне число, валюта —
	// перелік. Перелік тут обов'язковий, і не для охайності: описка в коді
	// валюти мовчки помножила б ціль резерву на курс (fx.ToUAH на
	// невідомому коді віддає помилку, а гілка помилки веде в дефолт), і
	// шукати причину довелось би в чужих числах — рівно той випадок, що
	// названий при Enum вище про reserve_fill_from.
	{Key: "monthly_expenses", Label: "Місячні витрати", Num: func(s *state.SettingsDoc) **float64 { return &s.MonthlyExpenses },
		Why: "скільки коштує місяць життя; від нього достатність резерву"},
	{Key: "monthly_expenses_currency", Str: func(s *state.SettingsDoc) *string { return &s.MonthlyExpensesCurrency },
		Enum: []string{"UAH", "USD", "EUR"},
		Why:  "у якій валюті мисляться витрати; порожньо = гривня"},
	// Спадкових ключів monthly_expenses_uah (до 0038) і goal_*_uah (до 0008)
	// тут більше немає: міграція 0065 прибрала й самі рядки.
	{Key: "reserve_target_months", Label: "Резерв, місяців витрат", Num: func(s *state.SettingsDoc) **float64 { return &s.ReserveTargetMonths },
		Why: "на скільки місяців витрат хочеться запас"},
	// Ціль резерву казала, СКІЛЬКИ треба, і не казала нічого про те, звідки
	// воно візьметься: розрив до неї стояв у картці й ні на що не впливав.
	// Цей ключ і є механізм під нею — стеля на частку вільних грошей, доки
	// резерв не добраний. Порожньо = застосунок про резерв не заговорить,
	// тобто той, хто про це не просив, не побачить жодної зміни.
	{Key: "reserve_fill_share_pct", Label: "З планового доходу в резерв, %", Num: func(s *state.SettingsDoc) **float64 { return &s.ReserveFillSharePct },
		Why: "яка частка вільних грошей іде в резерв, доки він не добраний; порожньо = не пропонувати"},
	// А цей — з ЯКИХ саме грошей та стеля ріже. Стеля вже міряється від
	// планового доходу місяця, тож без цього ключа застосунок казав одне
	// («подушку наповнює план») і робив інше (різ із купонів).
	{Key: "reserve_fill_from", Str: func(s *state.SettingsDoc) *string { return &s.ReserveFillFrom },
		Enum: []string{"any", "redeem", "plan"},
		Why:  "з яких грошей наповнювати подушку: з усіх, з планових і погашень, чи лише з планових"},

	// Подушку можна тримати на строкових вкладах — але лише в темпі, у
	// якому її витрачають. Ці два числа виводити не можна: перше залежить
	// від того, якою аварією людина боїться, друге — від того, що пропонує
	// її банк. Обидва вона знає про себе сама, як і решта питань набору.
	{Key: "reserve_liquid_months", Label: "Доступно миттєво, місяців витрат", Num: func(s *state.SettingsDoc) **float64 { return &s.ReserveLiquidMonths },
		Why: "скільки місяців витрат подушки має лишатись доступними СЬОГОДНІ, поза вкладом; " +
			"аварія не витрачається помісячно, і драбина її не покриває"},
	{Key: "reserve_max_term_months", Label: "Найдовша сходинка драбини, місяців", Num: func(s *state.SettingsDoc) **float64 { return &s.ReserveMaxTermMonths },
		Why: "найдовша сходинка драбини подушки, місяців; порожньо або 0 = подушку не замикати"},
	// Ціна користування власною подушкою. У НАБОРИ СТРАТЕГІЙ вона не
	// входить навмисно: набір відповідає на питання «як я вкладаю», а це —
	// про дисципліну, і однакове при будь-якому розподілі. Дописати її
	// десятим питанням означало б питати те, що від стратегії не залежить.
	{Key: "reserve_loan_rate_pct", Label: "Ставка позики в себе, % річних", Num: func(s *state.SettingsDoc) **float64 { return &s.ReserveLoanRatePct },
		Why: "під скільки річних ти позичаєш сам у себе, коли береш із подушки; " +
			"у вже взяту позику ставка потрапила знімком, тож правка діє лише на наступні"},
	// Цілі накопичення. Стеля ОДНА на всі цілі разом, а не частка в рядку
	// кожної, і це рішення, а не спрощення.
	//
	// Частка в рядку — це число, яке треба тримати в синхроні з дедлайном
	// РУКАМИ, і воно розійдеться з ним на першій же правці дати. Потрібний
	// темп застосунок виводить сам (розрив ÷ місяців до дати), а стеля
	// відповідає на інше питання — скільки місяць узагалі витримає.
	//
	// Коли сума потрібних темпів не влазить у стелю, це й Є сигнал
	// відставання, і сказати його треба словами, а не мовчки порізати.
	{Key: "goals_fill_share_pct", Label: "З планового доходу в цілі, %", Num: func(s *state.SettingsDoc) **float64 { return &s.GoalsFillSharePct },
		Why: "яка частка планового доходу місяця йде в цілі накопичення РАЗОМ, після подушки; " +
			"порожньо = не пропонувати"},
	{Key: "goals_fill_from", Str: func(s *state.SettingsDoc) *string { return &s.GoalsFillFrom },
		Enum: []string{"any", "redeem", "plan"},
		Why:  "з яких грошей наповнювати цілі: з усіх, з планових і погашень, чи лише з планових"},

	// Борг (0045). Стеля дострокового погашення — рівно такої ж природи, що
	// й дві попередні; обовʼязкові платежі стелі не мають і в реєстрі не
	// зʼявляються, бо вони не політика, а зобовʼязання.
	{Key: "debt_fill_share_pct", Label: "З карткових грошей на дострокове погашення, %", Num: func(s *state.SettingsDoc) **float64 { return &s.DebtFillSharePct },
		Why: "яка частка КАРТКОВИХ грошей місяця (те, що лишається після обовʼязкового " +
			"платежу) варта дострокового погашення; це порада на сторінці боргу, а не " +
			"вирізка — портфельних грошей борг не забирає; порожньо = не пропонувати"},
	// Ключа debt_fill_from тут більше немає: розкладка не веде гроші в борг,
	// тож питання «з яких грошей гасити» стало питанням без механізму.
	// Дострокове погашення тепер робить людина, а стеля на сторінці боргу
	// міряється від КАРТКОВИХ грошей — вибирати їх джерело нема з чого.
	{Key: "reserve_debt_months", Label: "Стеля резерву на час боргу, місяців витрат", Num: func(s *state.SettingsDoc) **float64 { return &s.ReserveDebtMonths },
		Why: "до скількох місяців витрат обрізати ціль подушки, доки живий борг дорожчий за портфель; " +
			"порожньо = не обрізати"},
	{Key: "goals_while_debt", Str: func(s *state.SettingsDoc) *string { return &s.GoalsWhileDebt },
		Enum: []string{"keep", "pause"},
		Why:  "чи наповнювати цілі накопичення, доки є дорогий борг"},

	{Key: "income_target_uah", Label: "Достатній дохід, ₴/міс", Num: func(s *state.SettingsDoc) **float64 { return &s.IncomeTargetUAH },
		Why: "який пасивний дохід вважати достатнім; порожньо = місячні витрати"},
	{Key: "withdraw_monthly_uah", Label: "Знімати щомісяця, ₴", Num: func(s *state.SettingsDoc) **float64 { return &s.WithdrawMonthlyUAH },
		Why: "скільки знімати щомісяця в розрахунку «на скільки вистачить»; порожньо = місячні витрати"},

	// Ширина віяла сценаріїв. Доти це були дві константи в коді, і
	// «песимістично» означало рівно те, що хтось одного разу вирішив за
	// користувача. Числа лишились ті самі за замовчуванням, але тепер це
	// його припущення, а не наше.
	{Key: "rate_spread_pp", Label: "Розкид ставки, п.п.", Num: func(s *state.SettingsDoc) **float64 { return &s.RateSpreadPP },
		Why: "на скільки п.п. розходяться ставки сценаріїв; порожньо = 3"},
	{Key: "deval_spread_pp", Label: "Розкид знецінення, п.п.", Num: func(s *state.SettingsDoc) **float64 { return &s.DevalSpreadPP },
		Why: "на скільки п.п. розходиться знецінення сценаріїв; порожньо = 4"},

	{Key: "target_bonds_pct", Label: "Цільова частка ОВДП, %", Num: func(s *state.SettingsDoc) **float64 { return &s.TargetBondsPct },
		Why: "цільова частка за видом інструмента"},
	{Key: "target_funds_pct", Label: "Цільова частка фондів, %", Num: func(s *state.SettingsDoc) **float64 { return &s.TargetFundsPct }},
	{Key: "target_deposits_pct", Label: "Цільова частка вкладів, %", Num: func(s *state.SettingsDoc) **float64 { return &s.TargetDepositsPct }},
	{Key: "target_npf_pct", Label: "Цільова частка НПФ, %", Num: func(s *state.SettingsDoc) **float64 { return &s.TargetNPFPct }},
	{Key: "split_level_pct", Label: "Пропорція ↔ вирівняти", Num: func(s *state.SettingsDoc) **float64 { return &s.SplitLevelPct },
		Why: "як ділити нові гроші між видами: 100 — вести до цілей, 0 — тримати пропорцію, " +
			"між ними — суміш; порожньо = 100. Задається повзунком «Балансира»"},

	{Key: "limit_isin_pct", Label: "Макс. в одному папері, %", Num: func(s *state.SettingsDoc) **float64 { return &s.LimitISINPct },
		Why: "стеля концентрації; дефолту немає навмисно — це була б порада"},
	{Key: "limit_broker_pct", Label: "Макс. в одній установі, %", Num: func(s *state.SettingsDoc) **float64 { return &s.LimitBrokerPct }},
	{Key: "limit_year_pct", Label: "Макс. погашень в один рік, %", Num: func(s *state.SettingsDoc) **float64 { return &s.LimitYearPct }},

	// Публічна адреса застосунку — та, з якої він відкривається З
	// ТЕЛЕФОНА. Пишеться сама, коли тунель підключають зі сторінки
	// «Доступ ззовні» (internal/tunnel), і лишається редагованою для тих,
	// у кого свій реверс-проксі.
	//
	// НАЛАШТУВАННЯ, А НЕ СЕКРЕТ: адреса публічна за визначенням, і саме
	// тому вона в документі стану — Home Assistant бере її звідти для
	// посилань у сповіщеннях, замість того щоб питати вдруге у власному
	// майстрі налаштування. Реквізити тунелю поруч із нею НЕ лежать: вони
	// в таблиці secrets (міграція 0053).
	{Key: "public_url", Str: func(s *state.SettingsDoc) *string { return &s.PublicURL },
		Why: "адреса, з якої застосунок відкривається ззовні; звідси її бере HA"},

	// Не публікується в документ: це стан імпорту, а не політика.
	//
	// ЗАСТАРІЛИЙ спільний знак. Відколи знак свій у кожного профілю
	// (app_state, api/handlers_import.go importSinceKey, 2026-09-24), цей
	// ключ лише читається як початкове значення для профілю, у якого свого
	// ще немає, — щоб перше оновлення не перебирало всю історію з нуля.
	{Key: "import_since", Why: "застарілий спільний водяний знак імпорту (початкове значення профілю)"},
}

// Keys — ключі, які приймає API. Виводяться з реєстру.
var Keys = func() []string {
	out := make([]string, 0, len(Registry))
	for _, d := range Registry {
		out = append(out, d.Key)
	}
	return out
}()

var byKey = func() map[string]Def {
	out := make(map[string]Def, len(Registry))
	for _, d := range Registry {
		out[d.Key] = d
	}
	return out
}()

// Canonical перекладає спадковий ключ goal_amount_uah у чинну пару
// goal_amount + goal_currency (0074).
//
// Читачів двоє, і обидва живі: число «Мета капіталу» в Home Assistant, яке
// пише саме в гривневий ключ, і бекапи, зроблені до 0074. Без перекладу
// перший діставав би 400, а другі мовчки відновлювались би без мети.
//
// Чинний ключ поруч зі спадковим перемагає. Вхід не змінюється.
//
// Числа ж перекладаються з людського запису («84,5», «4 000 000») у той,
// яким їх читають із бази: читає їх ParseFloat, і читачів багато, а запис
// один — тут. Кома працює в кожній іншій формі, і «Політика» не виняток.
// Нерозбірливе лишається як є: відмовить Validate, і в помилці людина
// побачить те, що ввела.
func Canonical(raw map[string]string) map[string]string {
	out := maps.Clone(raw)
	if old, ok := out["goal_amount_uah"]; ok {
		delete(out, "goal_amount_uah")
		if _, has := out["goal_amount"]; !has {
			out["goal_amount"], out["goal_currency"] = old, "UAH"
		}
	}
	for k, v := range out {
		if !byKey[k].numeric() {
			continue
		}
		if n, err := domain.NormalizeDecimal(v); err == nil {
			if _, err := parseNumber(n); err == nil || n == "" {
				out[k] = n
			}
		}
	}
	return out
}

// parseNumber — число налаштування.
//
// ParseFloat розуміє й «NaN» та «Inf», а таке значення проходить крізь будь-яке
// порівняння й валить кодування документа в JSON — тобто весь застосунок.
// Тому відмова тут, у спільному місці, а не лише на вході: база чи бекап
// можуть нести його з часів, коли вхід його пускав.
func parseNumber(s string) (float64, error) {
	f, err := strconv.ParseFloat(strings.TrimSpace(s), 64)
	if err == nil && (math.IsNaN(f) || math.IsInf(f, 0)) {
		return 0, strconv.ErrSyntax
	}
	return f, err
}

// Load збирає SettingsDoc одним проходом по реєстру.
//
// Доти двадцять ключів читались циклом, ще шість — окремими блоками
// поруч, і два (uah_devaluation_pct, import_since) мали ТРЕТЄ читання в
// інших файлах. Тепер прохід один; хто потребує сирого значення поза
// документом, бере його з тієї самої мапи, але вже знає, що список
// ключів не в нього.
//
// МАПА, А НЕ КОНТЕКСТ, і це не стиль. Доти кожен ключ реєстру читався
// власним SELECT — сорок один запит на кожну збірку документа, тобто на
// кожній із шести десятків мутацій і на кожному читанні, до таблиці, яка
// цілком менша за один рядок лоту. Тепер її читають ОДИН раз (AllSettings)
// там, де вже читають усе інше, — у loadSources.
//
// Відсутній ключ дає порожній рядок — рівно те, що робив GetSetting, тож
// «не задано» веде до дефолту так само, як і раніше.
func Load(raw map[string]string) *state.SettingsDoc {
	doc := &state.SettingsDoc{}
	for _, d := range Registry {
		apply(doc, d, raw[d.Key])
	}
	return doc
}

// apply кладе СИРЕ значення ключа в документ.
//
// Винесене з циклу вище не заради охайності, а тому, що споживачів стало
// двоє: прочитане зі сховища й НАКЛАДКА (Override нижче). Другий
// розбір тих самих рядків означав би, що превʼю політики вміє прочитати
// число інакше, ніж його прочитає застосунок після запису, — і різницю
// між ними ніхто б не побачив, бо обидва відповіді виглядають правдиво.
//
// Порожнє значення ПРИБИРАЄ налаштування — те саме, що в PUT /api/settings,
// і саме тому тут явний nil, а не "пропустити". У свіжому документі різниці
// немає, у накладці поверх прочитаного вона вся: набір, який мовчить про
// ціль НПФ, мусить її стерти, а не лишити від попереднього.
//
// Сміття лишає значення незайманим: сюди воно доходить лише повз
// Validate, тобто ніколи, — а падати на розборі того, що вже
// лежить у базі, довелось би на кожній сторінці.
func apply(doc *state.SettingsDoc, d Def, raw string) {
	raw = strings.TrimSpace(raw)
	switch {
	case d.Num != nil:
		if raw == "" {
			*d.Num(doc) = nil
			return
		}
		if f, err := parseNumber(raw); err == nil {
			*d.Num(doc) = &f
		}
	case d.Str != nil:
		*d.Str(doc) = raw
	}
}

// Override — політика, якої ще немає, поверх прочитаної.
//
// Перебирається РЕЄСТР, а не мапа: порядок тоді сталий, а ключ, якого в
// реєстрі немає, не має шансу дійти сюди мовчки (його вже відхилив
// Validate).
func Override(doc *state.SettingsDoc, over map[string]string) {
	for _, d := range Registry {
		if raw, ok := over[d.Key]; ok {
			apply(doc, d, raw)
		}
	}
}

// Validate — чи можна такі значення взагалі приймати.
//
// Спільна для запису (PUT /api/settings) і для превʼю політики. Доти
// перевірка жила всередині циклу запису, і превʼю мусило б завести другу —
// тобто рівно той випадок, від якого застережено в шапці цього файлу:
// ключ, описаний у двох місцях, розходиться тихо.
//
// Порожнє значення дозволене й означає «прибрати»: саме так знецінення
// повертається з ручного на виміряне.
//
// Чекає мапу після Canonical — кома тут уже помилка.
func Validate(req map[string]string) error {
	for k, v := range req {
		d, ok := byKey[k]
		if !ok {
			return fmt.Errorf("невідомий ключ %q", k)
		}
		if v == "" {
			continue
		}
		if !d.numeric() {
			// Перелік є не в кожного строкового ключа — аргумент при Enum.
			if len(d.Enum) > 0 && !slices.Contains(d.Enum, strings.TrimSpace(v)) {
				return fmt.Errorf("%s: %q — не одне з %s", k, v, strings.Join(d.Enum, ", "))
			}
			continue
		}
		f, err := parseNumber(v)
		if err != nil {
			return fmt.Errorf("«%s»: «%s» — не число", d.Label, v)
		}
		if f < 0 {
			return fmt.Errorf("«%s»: відʼємне значення %s", d.Label, v)
		}
		// Частки, ставки й знецінення понад сотню — зайва цифра, а не намір.
		if f > 100 && strings.HasSuffix(k, "_pct") {
			return fmt.Errorf("«%s»: %s — більше за 100", d.Label, v)
		}
	}
	return nil
}

// shareGroups — частки, кожна група яких ділить ОДНУ сотню.
//
// Групи дві, а не одна, і саме тому вони не складаються між собою:
// валютна частка міряється від усього капіталу, видова — від портфеля
// без резерву й цілей (engine/state_rebalance.go). Перевищена сотня в
// групі — не «амбітна ціль», а ціль, недосяжна для всіх рядків одразу:
// ребаланс показував би дефіцит кожному, і жоден не закрився б.
var shareGroups = []struct {
	name string
	keys []string
}{
	{"валютні частки (USD + EUR)", []string{"usd_target_share_pct", "eur_target_share_pct"}},
	{"частки видів (ОВДП + фонди + вклади + НПФ)",
		[]string{"target_bonds_pct", "target_funds_pct", "target_deposits_pct", "target_npf_pct"}},
}

// ValidateCombined — перевірки МІЖ полями, над тим, що вийде після запису.
//
// Окремо від Validate, бо питання інше: Validate дивиться на кожне
// значення саме по собі, а сума часток залежить і від тих, яких у запиті
// немає, — PUT частковий, і форма валют не несе видових часток. Тому
// перевіряється злиття чинного з накладкою, а не сама накладка.
func ValidateCombined(current, patch map[string]string) error {
	val := func(k string) float64 {
		v, ok := patch[k]
		if !ok {
			v = current[k]
		}
		f, err := parseNumber(v)
		if err != nil {
			return 0 // порожньо = без цілі; сміття вже відсіяв Validate
		}
		return f
	}
	for _, g := range shareGroups {
		sum := 0.0
		for _, k := range g.keys {
			sum += val(k)
		}
		// Допуск на округлення: 33.33 × 3 мусить пройти.
		if sum > 100.01 {
			return fmt.Errorf("%s разом %s%% — більше за 100", g.name,
				strconv.FormatFloat(sum, 'f', -1, 64))
		}
	}
	return nil
}

// DepositMinMinorByCur — мінімальне вкладення у вклад по валютах, у МІНОРНИХ
// одиницях. Це водночас поріг «простій готовий до реінвесту» і крок поради
// «відкрити новий вклад». USD/EUR за замовчуванням 100.00 (=10000 мінорних):
// порожній ключ = дефолт, явний 0 (чи сміття) = вимкнено (валюти в мапі
// немає). UAH — лише якщо задано явно.
func DepositMinMinorByCur(raw map[string]string) map[string]int64 {
	out := map[string]int64{}
	for _, sp := range []struct {
		cur, key string
		def      int64 // мінорні; 0 = без дефолту
	}{
		{money.USD, "deposit_min_usd", 10000},
		{money.EUR, "deposit_min_eur", 10000},
		{money.UAH, "deposit_min_uah", 0},
	} {
		v := raw[sp.key]
		if v == "" {
			if sp.def > 0 {
				out[sp.cur] = sp.def
			}
			continue
		}
		f, err := parseNumber(v)
		if err != nil || f <= 0 {
			continue // явний 0 або сміття = вимкнено
		}
		out[sp.cur] = int64(math.Round(f * 100))
	}
	return out
}
