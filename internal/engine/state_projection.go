// Проєкція капіталу, місячний план і віяло прогнозів.
//
// Восьма фаза розбиття BuildState — і найбільша. Проєкція залежить від
// УСІХ інструментів одразу, тож її вхід навмисно виписаний полем за
// полем: серед сотні локальних змінних цю залежність не було видно
// взагалі, і саме тому сюди роками не потрапляли то вклади, то фонди.
//
// Модель — помісячна симуляція РЕАЛЬНИХ потоків (купони й погашення
// наявних паперів) плюс внески, з реінвестом під дохідність портфеля.
// Готівка не працює, поки не реінвестована. Це замість сухої формули
// складного відсотка: біля-термінова частина будується з фактичного
// календаря виплат.
//
// Кожна валюта — ОКРЕМИЙ рукав у нативній валюті: своя дохідність, свій
// календар, свій поріг докупівлі. Інакше гривневий папір під 16% завжди
// бив би доларовий під 4%, бо модель просто не бачила б, що гривня
// знецінюється.
package engine

import (
	"maps"
	"math"
	"sort"

	"github.com/ODDsama/oddinvest/internal/domain"
	"github.com/ODDsama/oddinvest/internal/fx"
	"github.com/ODDsama/oddinvest/internal/state"
	"github.com/ODDsama/oddinvest/internal/store"

	money "github.com/Rhymond/go-money"
)

// goalHorizonMonths — 60 років; далі ціль вважаємо недосяжною.
const goalHorizonMonths = 720

// Ширина віяла сценаріїв за замовчуванням, п.п. Не «правильні» числа, а
// розумний старт: розкид вішається на ДОВГОСТРОКОВУ ставку, бо
// сьогоднішня — факт, за яким можна купити просто зараз, а припущенням є
// те, куди вона прийде.
const (
	defaultRateSpreadPP  = 3.0
	defaultDevalSpreadPP = 4.0
)

// scenarioDef — один набір допущень віяла: що вносимо і який ринок.
//
// Тип рівня пакета, а не локальний, бо ті самі набори проганяє ще й
// крива (buildForecastCurve). Доти він жив усередині функції, і крива
// мусила б їх перелічити вдруге — з тим самим шансом розійтись, який уже
// коштував нам двох визначень капіталу.
type scenarioDef struct {
	key, label             string
	contrib, ratePP, deval float64
}

// projectionInput — усе, від чого залежить проєкція.
//
// Перелік довгий, і це не вада, а те, заради чого фаза виділена: він
// каже вголос, що проєкція бачить кожен інструмент. Доти на це питання
// відповідав лише уважний перечит 1800 рядків, і відповідь двічі
// виявлялась «не всі».
type projectionInput struct {
	// Capital — старт кривої; Cashflow — реальні майбутні потоки.
	Capital  state.Capital
	Cashflow []domain.CashflowItem
	Settings *state.SettingsDoc
	// Milestones — проміжні цілі капіталу, як їх увели.
	Milestones []store.CapitalMilestone

	// Стан по валютах: номінал ОВДП (мінорні), тіло вкладів і ринкова
	// вартість сертифікатів (мажорні, нативно). Готівки на старті немає:
	// рахунків застосунок не веде (ревізія 2026-10-03), і рукав стартує з
	// того, що вже вкладене.
	NominalByCur map[string]int64
	// ParByISIN — яка частка номіналу ОЗДП уже стоїть у NominalByCur: вони
	// там за ціною, а гасяться за номіналом (parByISIN).
	ParByISIN        map[string]float64
	DepositBodyByCur map[string]float64
	// AccruedByISIN — накопичений купон паперу чи відсотки вкладу, нативно,
	// мажорні: та сама частина наступної виплати, що вже стоїть у Capital.
	AccruedByISIN map[string]float64
	// AccumByCur / DistByCur — позиції фондів. У замкнений капітал
	// (NominalByCur + DepositBodyByCur) сертифікати не входять узагалі:
	// накопичувальні ростуть, розподільні платять власною ставкою, і
	// жодне з двох замкнене не вміє.
	AccumByCur map[string][]domain.Accum
	DistByCur  map[string][]domain.Dist
	// NPFAccumByCur — пенсійні рахунки, теж накопичувальні, але ЗАМКНЕНІ.
	//
	// Окремим входом, а не влитим у AccumByCur ще в будівнику, навмисно:
	// злиття робить фабрика, і саме тут видно, що НПФ приходить із
	// Locked, а сертифікати ні. Влите в будівнику воно виглядало б як
	// однорідний список, у якому замок — випадкова властивість елемента.
	//
	// Обовʼязковий разом із Capital.NPFUAH, а не «колись потім»: Contributed
	// стартує з Capital.TotalUAH (де НПФ уже є), а WithReinvest — із бакетів
	// рукавів, тож НПФ у капіталі без НПФ у рукавах дає відʼємний приріст
	// між колонками на портфелі, де пенсійна частка велика.
	NPFAccumByCur map[string][]domain.Accum

	// Ставки: поточна крива аукціонів (перший вибір, state_market.go),
	// дохідність портфеля по валютах без ОЗДП (state_bonds.go), запасна
	// середня для валюти, якої ще немає, і поріг докупівлі. Порядок вибору —
	// sleeveFactory.startRate.
	MarketRateByCur  map[string]marketRate
	YieldByCur       map[string]float64
	AvgRateByCur     map[string]float64
	ReinvestMinByCur map[string]state.Money

	Rates fx.Rates
	// Deval — річне знецінення гривні. Те саме число, що й у дохідностях:
	// прогноз і помічник зобов'язані виходити з одного припущення, інакше
	// вони суперечать одне одному на одному екрані.
	Deval float64

	// PlanFlows/PlanActions — фаза 9 «План»: справжні джерела доходу й
	// точкові рішення, з датами. sleeveFactory розгортає їх у
	// ContribByMonth і Lock кожного рукава; порожній план (nil) дає
	// нульові вектори всюди, тож поведінка лишається такою, як була до
	// фази «План», — це і є головний тест.
	PlanFlows   []store.PlanFlow
	PlanActions []store.PlanAction
	// PlanReceipts — відмітки фактичних надходжень (0027). Відмітка на
	// МАЙБУТНІЙ місяць заміщає планову суму того місяця, тож «відпускні
	// прийшли наперед, далі два місяці нуль» перестає бути знанням у голові
	// й стає числом у проєкції. Порожній список нічого не міняє — рівно так
	// само, як порожній PlanFlows.
	PlanReceipts []store.PlanReceipt
	// ReserveGapUAH / GoalsGapUAH — скільки подушці й цілям накопичення ще
	// бракує до їхніх цілей, грн-екв.
	//
	// Прогноз без них обіцяв у портфелі гроші, які туди не дійдуть:
	// стартовий капітал він подушку й цілі віднімав (p0 нижче), а місячні
	// внески брав із плану ЦІЛКОМ. Тобто щомісяця клав у папери й ту
	// частку, яку сам же застосунок відріже в матрац і на авто.
	//
	// Розриви, а не самі суми: стеля наповнення мусить ЗАМОВКНУТИ, коли
	// розрив закрився, — інакше прогноз різав би подушці її частку всі
	// шістдесят років горизонту. Обидва приходять готовими з будівника
	// (state.ReserveTarget і state.GoalsGapUAH), бо Derive працює ПІЗНІШЕ
	// за проєкцію, а другого означення розриву бути не має.
	ReserveGapUAH float64
	GoalsGapUAH   float64
	// Обовʼязкові платежі за боргами — ЗА ГРАФІКОМ, двома природами.
	//
	// InstallmentDueByMonth — самостійні розстрочки помісячно від поточного
	// місяця до останнього платежу (state_month.go). CardDueUAH —
	// мінімалка карток цього місяця, CardLeftUAH — непільговий залишок, до
	// вичерпання якого вона йде.
	//
	// Доти тут стояли DebtDueUAH (обовʼязкове ЦЬОГО місяця) і DebtLeftUAH
	// (сумарний залишок), і прогноз повторював перше, доки не вичерпувалось
	// друге: розстрочка, що закінчується в березні, «платилась» довше, ніж
	// насправді, картка — сумою чужого графіка, а місяць, коли розстрочку
	// доплачено й гроші вивільнились, прогноз не бачив зовсім.
	InstallmentDueByMonth []float64
	CardDueUAH            float64
	CardLeftUAH           float64
	// CardInstByMonth — розстрочки, ПРИВʼЯЗАНІ до картки, помісячно від
	// наступного місяця. План внесків їх не читає (картковий контур), читає
	// лише декумуляція — довід у drawdownDebt.
	CardInstByMonth []float64
	// PlannedByMonth — планові витрати ПОРТФЕЛЬНОГО контуру (paid_from =
	// plan), помісячно від наступного місяця: індекс 0 — місяць 1, як і
	// в InstallmentDueByMonth. Ті самі, що план місяця віднімає як
	// PlannedUAH, — інакше крива витрачала б котел лише на одному екрані.
	PlannedByMonth []float64
	// Поля DebtFillSharePct тут більше немає: прохід уперед не ріже
	// дострокового погашення взагалі, тож вимикати нема чого.
	// ActualMonthly — скільки нових грошей щомісяця ЙДЕ В ПАПЕРИ, ₴/міс. Нуль —
	// не йде нічого; чи темп узагалі виміряно, каже hasPace. Не весь темп:
	// відкладене в резерв і цілі не реінвестується, і вкладене тут, воно
	// наближало б мету грошима, яких у портфелі не буде.
	ActualMonthly float64
	// AsideMonthly — решта темпу, у резерв і цілі. Рукави її не бачать; додає
	// її лише «Усі гроші» (outlook.go), без відсотків. Не від'ємна: резерв, що
	// меншає, не меншатиме вічно.
	AsideMonthly float64
	// ContribIndexed — внесок росте разом із курсом (domain.Sleeve). Вмикає
	// його лише «Машина часу»: решта прогнозів лишається на сталій сумі.
	ContribIndexed bool
	// IncomeMonthlyNow — скільки портфель приносить УЖЕ, ₴/міс. Готове
	// число з фази доходу, а не порахуване вдруге: те саме значення на
	// двох сусідніх картках мусить бути тим самим.
	IncomeMonthlyNow float64
	Today            domain.Date
}

// hasPace — чи виміряно темп, тобто чи є за чим вести лінію «за фактом».
//
// Нуль у папери, коли відкладають у резерв чи цілі, — теж відповідь: куплене
// росте далі своїми виплатами, а нового не додається. Без цієї відповіді лінія
// переходила на план, і людина, що пів року збирає лише резерв, бачила мету
// зібраною рівно до дедлайну.
func (in projectionInput) hasPace() bool { return in.ActualMonthly > 0 || in.AsideMonthly > 0 }

// planContrib — внесок понад план доходу на лінії «за планом». contribM
// підібрано під саму мету, тож без факту поруч він лише обіцяв би її рівно до
// дедлайну: будь-якому портфелю, навіть порожньому. Тоді «за планом» — це самі
// джерела доходу, як у рубежах (buildMilestones).
func (in projectionInput) planContrib(contribM float64) float64 {
	if in.hasPace() {
		return contribM
	}
	return 0
}

// projectionPhase — те, що проєкція віддає документу.
type projectionPhase struct {
	Rows     []state.ProjectionRow
	Forecast *state.Forecast
	// CapRatePct — ставка, ЯКУ ПРОЄКЦІЯ СПРАВДІ ВЖИЛА: середня по рукавах,
	// зважена капіталом кожного в грн-екв.
	//
	// Доти сюди йшла зведена дохідність (YTM облігацій + дохідність
	// фондів), і поле projection_rate_pct обіцяло «ставку реінвесту, що
	// використана», хоч жоден рукав її не бачив: кожен рахував за власним
	// YTM своєї валюти. Число стояло на екрані як пояснення до кривої,
	// якої воно не пояснювало.
	CapRatePct float64
	// CapRateRealPct — та сама ставка після знецінення гривні (лінійка
	// валюти звітності: у доларовому документі стоїть замість CapRatePct).
	CapRateRealPct float64
	// ContribM — місячний внесок плану, виведений із цілі й дедлайну;
	// TargetUAH — він самий грішми (нуль, якщо цілі або дедлайну немає).
	//
	// Щойно в PlanFlows зʼявляються справжні джерела доходу, ContribM
	// перестає бути «скільки треба з нуля» й стає «скільки бракує
	// ПОНАД план» — детальніше в state.Doc.PlanProvidesUAH.
	ContribM  float64
	TargetUAH *money.Money
	// PlanProvidesUAH — скільки джерела доходу плану дають щомісяця
	// зараз, незалежно від цілі й дедлайну (0, якщо потоків ще немає).
	PlanProvidesUAH float64
	// Sensitivity — «що як»: наслідки зсуву одного входу за раз
	// (state_sensitivity.go). Рахується тут, бо потребує тієї самої
	// фабрики рукавів, цілі й дедлайну; окремо вони довелось би вивести
	// вдруге, і два визначення дедлайну розійшлися б.
	Sensitivity *state.Sensitivity
	// Milestones — проміжні цілі (state_milestones.go), з тієї ж фабрики.
	Milestones []state.CapitalMilestone
	// Independence — коли дохід покриє життя (state_independence.go).
	// Теж тут і з тієї самої причини: потрібна та сама фабрика.
	Independence *state.Independence
	// Drawdown — на скільки вистачить без внесків (там само).
	Drawdown *state.Drawdown
}

// sleeveFactory — усе, що потрібно, щоб зібрати валютні рукави під
// довільний внесок і зсув ставки.
//
// Винесено з тіла buildProjection, бо рукави потрібні ще й фазі
// чутливості (state_sensitivity.go): вона проганяє ту саму модель із
// збуреним входом. Тримати збірку замиканням означало б або дублювати її
// там, або тягти всю проєкцію в чужу фазу.
type sleeveFactory struct {
	in     projectionInput
	share  map[string]float64
	coupon map[string]map[int]float64
	redeem map[string]map[int]float64
	// accrued — накопичене на старті, валюта → сума: лежить у замкненому,
	// доки не прийде виплата, частиною якої воно є.
	accrued map[string]float64
	// terminalUAH — куди прийде гривнева ставка; glideYears — за скільки
	// років вона туди сповзе. Валютні рукави лишаються на своїй ставці.
	terminalUAH float64
	glideYears  float64

	// plan — справжній план (фаза 9): валюта → помісячний вектор
	// (індекс 0 = місяць 1), уже розкладений за shareAt. planTotal —
	// той самий план ДО розкладання по валютах, для «скільки дає план
	// зараз» (PlanProvidesUAH), якому валюта байдужа. lock — та сама
	// фаза, дії «замкнути на строк»: валюта → місяць → сума.
	plan      map[string][]float64
	planTotal []float64
	// planNative — потоки, заведені у валюті: валюта → помісячний вектор у
	// ЦІЙ валюті. Повз конверсію й повз розклад за частками, бо долар,
	// який тобі платять доларом, перекладати нема з чого (див.
	// newSleeveFactory і Sleeve.ContribNativeByMonth).
	planNative map[string][]float64
	// npfContrib — план у пенсійні рахунки: ключ рахунку (npf:<id>) →
	// помісячний вектор надходжень. Друга половина руху внеску; перша —
	// звичайний мінус у plan вище. Див. newSleeveFactory.
	npfContrib map[string][]float64
	lock       map[string]map[int]float64
	// shareBreaks — точки зламу валютних часток від дій set_shares,
	// відсортовані за місяцем. Порожньо = частки з налаштувань незмінні
	// на весь горизонт, як і до фази «План».
	shareBreaks []shareBreak
}

// shareBreak — одна точка зламу валютних часток: із місяця month
// (включно) план веде гроші за share.
type shareBreak struct {
	month int
	share map[string]float64
}

// shareAt — валютні частки, чинні на місяці m: остання точка зламу з
// month <= m, а без жодної — базові частки з налаштувань.
func (f sleeveFactory) shareAt(m int) map[string]float64 {
	cur := f.share
	for _, b := range f.shareBreaks { // відсортовані зростанням за month
		if b.month > m {
			break
		}
		cur = b.share
	}
	return cur
}

// spendOutside віднімає від місячних внесків те, що піде ПОЗА портфель:
// у подушку й у цілі накопичення.
//
// # ЧОМУ ЦЕ ВЗАГАЛІ ТУТ
//
// Стартовий капітал прогноз обидва віднімає давно (p0 нижче): у купівельну
// спроможність ні матрац, ні гроші на авто не входять. А внески брались із
// плану ЦІЛКОМ — тобто крива щомісяця клала в папери й ту частку, яку
// застосунок сам же відріже на іншому екрані. Дві половини одного числа
// жили за різними правилами.
//
// # ПРОХІД УПЕРЕД, А НЕ СТАЛА ЧАСТКА
//
// Обидві стелі ЗАМОВКАЮТЬ, коли розрив закрився: подушка на шість місяців
// витрат збереться й перестане брати, зібрана ціль теж. Стала вирізка
// різала б їм частку всі шістдесят років горизонту — тобто збрехала б
// сильніше, ніж те, що було доти. Модель та сама, що в маршруту
// (routeCarry), лише без брокерів і горщиків: горизонт тут довгий, а
// питання грубше.
//
// Розриви міряються СЬОГОДНІШНІМ курсом — так само, як їх міряє deriveGoals.
// Інший вимір завів би другу правду про той самий розрив.
//
// # ЩО ЛИШАЄТЬСЯ НЕДОТОРКАНИМ
//
// planTotal. На ньому стоїть PlanProvidesUAH, а на тому — тотожність із
// ProvidesUAH кожного рядка «Що заходить» (api/handlers_plan.go). «Скільки план
// дає» — питання про план, а не про те, скільки з нього дійде до паперів,
// і зводити їх до одного числа означало б утратити обидва.
//
// Вирізка ділиться між гривневими й валютними потоками ПРОПОРЦІЙНО їхній
// частці в місяці — те саме зважування, що splitByWeights у route_income.go.
// Вибрати, що подушка наповнюється «спершу з гривні», можна лише вигаданим
// правилом, якого користувач не задавав.
//
// # ОБОВʼЯЗКОВЕ — ЯК У ПЛАНІ МІСЯЦЯ
//
// Борг і планові витрати віднімаються тим самим правилом, що в
// buildMonthPlan: обовʼязкові платежі СПЕРШУ гасять непортфельні гроші
// місяця (onCard, аналог OnCardUAH), і лише переповнення лягає на план
// (DebtFromPlanUAH); планові витрати портфельного контуру — повністю
// (PlannedUAH); і те, і те виходить із бази стелі подушки й цілей. Доти
// прогноз різав увесь платіж із портфельних грошей, не бачив планових
// витрат зовсім, і місяць 1 кривої розходився з планом наступного місяця.
func spendOutside(in projectionInput, planTotal, planUAHOnly []float64,
	planNative map[string][]float64, incReserve, incOnly, incGoals, expense, onCard []float64) {
	resGap, goalGap := in.ReserveGapUAH, in.GoalsGapUAH
	due := debtDueByMonth(in)
	resShare, goalShare := 0.0, 0.0
	if in.Settings != nil {
		if v := in.Settings.ReserveFillSharePct; v != nil {
			resShare = *v
		}
		if v := in.Settings.GoalsFillSharePct; v != nil {
			goalShare = *v
		}
	}
	if (resGap <= 0 || resShare <= 0) && (goalGap <= 0 || goalShare <= 0) &&
		len(due) == 0 && len(in.PlannedByMonth) == 0 {
		return // жодної живої стелі — прогноз лишається таким, як був
	}
	for m := range planTotal {
		debt := 0.0
		// Борг ПЕРШИМ, і тепер ОДНИМ доданком. Обовʼязкове йде, доки борг
		// живий, незалежно від стелі й від дозволів: це не вибір. Воно
		// замовкає разом із боргом, і саме тому прохід уперед, а не стала
		// вирізка: інакше платежі за девʼятимісячною розстрочкою тривали б
		// усі шістдесят років горизонту.
		//
		// ДРУГОГО ДОДАНКА — ДОСТРОКОВОГО — ТУТ БІЛЬШЕ НЕМАЄ. Він різав
		// частку від грошей, дозволених ПОДУШЦІ (третя база в застосунку,
		// відмінна і від PlanDebtUAH у документі, і від стелі маршруту), і
		// зменшував тим самим портфельні гроші на шістдесят років уперед.
		// Дострокове погашення більше не забирає портфельних грошей ніде —
		// довід у allocate.go, у місці, де стояла вирізка.
		if m < len(due) {
			debt = due[m]
		}
		// Непортфельні гроші гасять борг першими (DebtFromPlanUAH). Картка
		// при цьому гаситься однаково — залишок у debtDueByMonth зменшується
		// за будь-якого платника.
		if m < len(onCard) {
			debt = math.Max(0, debt-onCard[m])
		}
		spent := debt
		if m < len(in.PlannedByMonth) {
			spent += in.PlannedByMonth[m]
		}
		cut := spent
		if resGap > 0 && resShare > 0 {
			// База — дозволена подушці частина місяця за відрахуванням
			// витрат, боргу з плану й планових витрат, тобто рівно
			// PlanReserveUAH цього місяця.
			base := math.Max(0, incReserve[m]-expense[m]-spent)
			// Гроші «лише в резерв» — цілком, як у reserveMonthShare.
			// planTotal тут уже без витрат, тож дохід місяця — з ними.
			only := reserveOnlyNet(incOnly[m], planTotal[m]+expense[m], expense[m]+spent)
			c := math.Min(math.Max(base*resShare/100, only), resGap)
			resGap -= c
			cut += c
		}
		if goalGap > 0 && goalShare > 0 {
			base := math.Max(0, incGoals[m]-expense[m]-spent)
			c := math.Min(base*goalShare/100, goalGap)
			goalGap -= c
			cut += c
		}
		if cut <= 0 || planTotal[m] <= 0 {
			continue
		}
		if cut > planTotal[m] {
			cut = planTotal[m]
		}
		k := 1 - cut/planTotal[m]
		planUAHOnly[m] *= k
		for _, vec := range planNative {
			vec[m] *= k
		}
	}
}

// debtDueByMonth — обовʼязкове за боргами помісячно, індекс 0 — місяць 1:
// самостійні розстрочки за графіком плюс мінімалка картки, доки не
// вичерпано її непільговий залишок. Вектор закінчується разом із боргом.
//
// Окрема функція, бо читачів двоє: spendOutside ріже цим план внесків, а
// «На скільки вистачить» додає до зняття (buildProjection). Доти прохід жив
// усередині spendOutside, і картка декумуляції, яка плану не має взагалі,
// боргу не бачила зовсім.
func debtDueByMonth(in projectionInput) []float64 {
	out := append([]float64(nil), in.InstallmentDueByMonth...)
	if in.CardDueUAH <= 0 {
		return out
	}
	for m, left := 0, in.CardLeftUAH; left > 0; m++ {
		c := math.Min(in.CardDueUAH, left)
		left -= c
		if m == len(out) {
			out = append(out, 0)
		}
		out[m] += c
	}
	return out
}

// drawdownDebt — що з боргів лягає на декумуляцію: debtDueByMonth плюс
// розстрочки, привʼязані до картки.
//
// Карткові розстрочки тут Є, хоч у портфельний план вони не входять
// (шапка debtDueForMonth): там їх платить зарплата, що приходить на картку,
// а декумуляція — це якраз світ без неї. Платити їх лишається з того
// самого ліквідного, з якого йде зняття.
//
// Чого тут НЕМАЄ, і навмисно: пільгового обороту картки (це побут, він уже
// в місячних витратах, а отже в знятті); позики в самого себе з подушки
// (капітал уже менший на взяте, і подушки в рукавах немає); дострокового
// погашення (воно не обовʼязкове).
func drawdownDebt(in projectionInput) []float64 {
	out := debtDueByMonth(in)
	for m, v := range in.CardInstByMonth {
		if m == len(out) {
			out = append(out, 0)
		}
		out[m] += v
	}
	return out
}

// Джерела стартової ставки рукава — те, що бачить людина біля ставки.
const (
	rateFromAuction   = "auction"   // свіже розміщення Мінфіну
	rateFromPortfolio = "portfolio" // дохідність куплених паперів
	rateFromDirectory = "directory" // середній купон довідника
)

// startRate — сьогоднішня ставка реінвесту валюти і звідки вона взялась.
// Одна функція і для симуляції, і для рядка прогнозу: інакше підпис міг
// би назвати одне джерело, а рукав рости під інше.
func (f sleeveFactory) startRate(cur string) (float64, string, domain.Date) {
	if m, ok := f.in.MarketRateByCur[cur]; ok {
		return m.Pct, rateFromAuction, m.Date
	}
	if r, ok := f.in.YieldByCur[cur]; ok {
		return r, rateFromPortfolio, ""
	}
	return f.in.AvgRateByCur[cur], rateFromDirectory, ""
}

// holding — та сама фабрика під припущення «нинішня дохідність портфеля
// збережеться»: нові гроші й реінвест працюють під дохідність уже куплених
// паперів, і довгострокова ставка нікуди не сповзає.
//
// Аукціон прибирається лише там, де дохідність портфеля ВІДОМА: валюта без
// паперів «зберігати» не має чого, і для неї startRate лишає ринок.
//
// Приймач — значення, але мапи в ньому спільні, тож MarketRateByCur
// збирається нова, а не чиститься на місці.
func (f sleeveFactory) holding() sleeveFactory {
	market := map[string]marketRate{}
	for cur, r := range f.in.MarketRateByCur {
		if _, ok := f.in.YieldByCur[cur]; !ok {
			market[cur] = r
		}
	}
	f.in.MarketRateByCur = market
	f.terminalUAH, _, _ = f.startRate(money.UAH)
	f.glideYears = 0
	return f
}

func newSleeveFactory(in projectionInput) sleeveFactory {
	today := in.Today
	f := sleeveFactory{
		in:          in,
		share:       map[string]float64{},
		coupon:      map[string]map[int]float64{},
		redeem:      map[string]map[int]float64{},
		accrued:     map[string]float64{},
		terminalUAH: defaultTerminalRatePct,
		glideYears:  defaultGlideYears,
	}

	// Реальні майбутні потоки, розкладені по валютах і місяцях.
	//
	// Оцінені дивіденди фондів сюди НЕ входять, хоч у календарі й стоять.
	// Календар оцінює їх на рік уперед — рівно стільки, скільки заслуговує
	// припущення на питання «що впаде на рахунок найближчим часом». Для
	// симуляції цього мало: на тринадцятому місяці фонд замовкав би
	// назавжди, і на десятирічному горизонті дев'ять років позиція не
	// давала б нічого й не зникала. Її потік народжується в кошику Dist і
	// живе весь горизонт; лишити тут ще й оцінку означало б порахувати
	// перший рік двічі.
	//
	// НАКОПИЧЕНЕ — ТІЛО, ЯКЕ ПОВЕРНЕ НАСТУПНА ВИПЛАТА. Воно вже зароблене й
	// стоїть у капіталі, тож у старті є, а доходом першої виплати стає лише
	// решта: разом вони дають рівно купон, і вдруге його не порахує ніхто.
	left := maps.Clone(in.AccruedByISIN)
	for _, cf := range in.Cashflow { // за датою, тож перша виплата — найближча
		if domain.IsFundISIN(cf.ISIN) {
			continue
		}
		// НПФ — і тут причина ІНША, ніж у фонда. Фонд виключений, бо його
		// дивіденди платить власний кошик Dist; пенсійний потік виключений,
		// бо його вже віддає Accum за власним графіком виплат (PayoutM). Не
		// виключивши, ті самі гроші зайшли б у рукав двічі — і капітал у
		// проєкції подвоївся б рівно на пенсійну частину, залишившись
		// правдоподібним.
		if domain.IsNPFISIN(cf.ISIN) {
			continue
		}
		cur := cf.Amount.Currency().Code
		mi := max((cf.Date.Year()-today.Year())*12+int(cf.Date.Month())-int(today.Month()), 1)
		add := func(dst map[string]map[int]float64, v float64) {
			if dst[cur] == nil {
				dst[cur] = map[int]float64{}
			}
			dst[cur][mi] += v
		}
		amt := float64(cf.Amount.Amount()) / 100
		if cf.Type != domain.PayRedemption {
			if a := min(left[cf.ISIN], amt); a > 0 {
				left[cf.ISIN] -= a
				f.accrued[cur] += a
				add(f.redeem, a)
				amt -= a
			}
			add(f.coupon, amt)
			continue
		}
		// Погашення ОЗДП більше за тіло, яке рукав тримає: знижка — дохід,
		// і зняти її із замкненого означало б зменшити сусідні папери.
		if par, ok := in.ParByISIN[cf.ISIN]; ok {
			add(f.coupon, amt*(1-par))
			amt *= par
		}
		add(f.redeem, amt)
	}

	// Куди підуть майбутні поповнення: за цільовими валютними частками.
	// Це вже задано в налаштуваннях, тож нової здогадки не вводимо.
	usd, eur := 0.0, 0.0
	if in.Settings.USDTargetSharePct != nil {
		usd = *in.Settings.USDTargetSharePct / 100
	}
	if in.Settings.EURTargetSharePct != nil {
		eur = *in.Settings.EURTargetSharePct / 100
	}
	f.share = shareFromUSDEUR(usd, eur)

	if in.Settings.TerminalRatePct != nil && *in.Settings.TerminalRatePct >= 0 {
		f.terminalUAH = *in.Settings.TerminalRatePct
	}
	if in.Settings.RateGlideYears != nil && *in.Settings.RateGlideYears >= 0 {
		f.glideYears = *in.Settings.RateGlideYears
	}

	// --- план (фаза 9): точки зламу часток від set_shares ---
	//
	// Сортуємо за датою й ідемо по черзі: кожна дія перекриває лише
	// задані нею валюти (USDBP/EURBP >= 0), решту успадковує з
	// попередньої точки — включно з базовою, якщо це перша дія.
	actions := append([]store.PlanAction{}, in.PlanActions...)
	sort.Slice(actions, func(i, j int) bool { return actions[i].Date < actions[j].Date })
	prevUSD, prevEUR := usd, eur
	for _, a := range actions {
		if a.Type != "set_shares" {
			continue
		}
		if a.USDBP >= 0 {
			prevUSD = float64(a.USDBP) / 10000
		}
		if a.EURBP >= 0 {
			prevEUR = float64(a.EURBP) / 10000
		}
		f.shareBreaks = append(f.shareBreaks,
			shareBreak{month: monthOffset(today, a.Date), share: shareFromUSDEUR(prevUSD, prevEUR)})
	}

	// --- план (фаза 9): помісячний вектор реальних джерел доходу ---
	//
	// Горизонт — goalHorizonMonths (60 років): той самий, на який рахує
	// MonthsToReachSleeves, а не лише дедлайн цілі — сленеви несуть
	// вектор незалежно від того, для якого горизонту їх зрештою
	// прогонятимуть.
	// Валюта потоку вирішує, яким із двох шляхів він іде, і це не
	// косметика.
	//
	// Гривневий потік — це гроші, які ще треба РОЗКЛАСТИ: скільки лишити в
	// гривні, скільки перекласти в долар, скільки в євро. Ним і керують
	// цільові частки, і рукав чесно ділить його на курс, що росте.
	//
	// Потік у валюті нічого перекладати не треба — він уже прийшов у своїй
	// валюті. Пропустивши його через гривню сьогоднішнім курсом, а потім
	// поділивши на завтрашній (sleeves.go:contribAt), модель тихо
	// з'їдала рівно множник знецінення: $500/міс ставали ~$275 до кінця
	// десятирічного горизонту. Тому він іде НАТИВНО, прямо у свій рукав,
	// повз конверсію й повз розклад за частками.
	planTotal := make([]float64, goalHorizonMonths)   // гривневий, для розкладу
	planUAHOnly := make([]float64, goalHorizonMonths) // те саме, але лише UAH-потоки
	planNative := map[string][]float64{}              // валюта → нативний вектор
	// Відмітки заходять сюди тим самим ядром, що й сам план, а не окремим
	// проходом зверху: інакше «скільки план дає» рахувалось би з відмітками
	// в одному місці й без них у другому.
	marks := NewPlanMarks(in.PlanReceipts)
	// npfContrib — ДРУГА половина руху внеску: скільки надходить у кожен
	// пенсійний рахунок на кожен місяць.
	//
	// Перша половина працює сама собою й нічого тут не потребує: внесок
	// заведений витратою, planFlowAmount дає його мінусом, і ліквідний бік
	// худне так само, як від квартплати. Нове саме друге — ці гроші не
	// зникають, а стають пенсійним капіталом.
	//
	// Модуль, а не той самий мінус: у ліквідному боці знак означає напрям
	// руху, а тут — «скільки прийшло», і від'ємне надходження було б просто
	// безглуздим.
	npfContrib := map[string][]float64{}
	// Дозволені подушці й цілям частини плану — ОКРЕМИМИ лічильниками в
	// тому самому циклі, тим самим ядром PlanFlowMonthlyUAH і тим самим
	// правилом дозволу (domain.PlanUseAllowed), що в buildMonthPlan. Другий
	// прохід був би другим означенням «скільки цей потік платить у серпні»,
	// і розійшлись би вони саме там, де людина щось правила.
	//
	// Витрати віднімаються ПОВНІСТЮ з обох, а не пропорційно: рознести
	// комуналку між дозволеними й недозволеними доходами можна лише
	// вигаданим правилом. Довід дослівно той самий, що в шапці
	// buildMonthPlan.
	incReserve := make([]float64, goalHorizonMonths)
	incOnly := make([]float64, goalHorizonMonths)
	incGoals := make([]float64, goalHorizonMonths)
	expense := make([]float64, goalHorizonMonths)
	// onCard — непортфельна частина доходу місяця (валове мінус те, що
	// дійшло до портфеля): той самий кошик, що OnCardUAH у buildMonthPlan.
	// З нього обовʼязкові платежі гасяться ПЕРШИМИ.
	onCard := make([]float64, goalHorizonMonths)
	for _, fl := range in.PlanFlows {
		native := fl.Currency != "" && fl.Currency != money.UAH
		if native && planNative[fl.Currency] == nil {
			planNative[fl.Currency] = make([]float64, goalHorizonMonths)
		}
		if _, isNPF := domain.ParseNPFPlanDest(fl.Dest); isNPF {
			if npfContrib[fl.Dest] == nil {
				npfContrib[fl.Dest] = make([]float64, goalHorizonMonths)
			}
			for m := 1; m <= goalHorizonMonths; m++ {
				// Той самий PlanFlowMonthlyUAH, що живить ліквідний бік, а не
				// власна арифметика: періодичність, «до», індексація, частка в
				// портфель і відмітки надходжень мусять діяти однаково для
				// обох половин, інакше вони розійдуться саме там, де людина
				// щось із них змінила.
				if v := PlanFlowMonthlyUAH(fl, today, in.Rates, m, marks); v < 0 {
					npfContrib[fl.Dest][m-1] += -v
				}
			}
		}
		for m := 1; m <= goalHorizonMonths; m++ {
			// planTotal лишається гривневим і включає ВСЕ: на ньому стоїть
			// PlanProvidesUAH («скільки план дає зараз»), якому валюта
			// байдужа, і воно свідомо міряне сьогоднішнім курсом.
			v := PlanFlowMonthlyUAH(fl, today, in.Rates, m, marks)
			planTotal[m-1] += v
			if fl.Kind == "expense" {
				expense[m-1] += -v
			} else {
				gross := fl
				gross.InvestBP = 10000
				onCard[m-1] += PlanFlowMonthlyUAH(gross, today, in.Rates, m, marks) - v
				if domain.PlanUseAllowed(fl.Uses, domain.UsePlanReserve) {
					incReserve[m-1] += v
				}
				if domain.PlanUseOnly(fl.Uses, domain.UsePlanReserve) {
					incOnly[m-1] += v
				}
				if domain.PlanUseAllowed(fl.Uses, domain.UsePlanGoals) {
					incGoals[m-1] += v
				}
			}
			if native {
				planNative[fl.Currency][m-1] += planFlowNative(fl, today, m, marks)
			} else {
				planUAHOnly[m-1] += v
			}
		}
	}
	spendOutside(in, planTotal, planUAHOnly, planNative, incReserve, incOnly, incGoals, expense, onCard)
	f.planTotal = planTotal
	f.planNative = planNative
	f.npfContrib = npfContrib
	f.plan = map[string][]float64{
		money.UAH: make([]float64, goalHorizonMonths),
		money.USD: make([]float64, goalHorizonMonths),
		money.EUR: make([]float64, goalHorizonMonths),
	}
	for m := 1; m <= goalHorizonMonths; m++ {
		if planUAHOnly[m-1] == 0 {
			continue
		}
		sh := f.shareAt(m)
		for _, cur := range []string{money.UAH, money.USD, money.EUR} {
			f.plan[cur][m-1] = planUAHOnly[m-1] * sh[cur]
		}
	}

	// --- план (фаза 9): дії lock — купон/погашення в ті самі мапи, що й
	// реальні папери, плюс сама сума в f.lock ---
	f.lock = map[string]map[int]float64{}
	for _, a := range actions {
		if a.Type != "lock" {
			continue
		}
		m0, amount, coupon, redeem := planLockFlows(a, today, goalHorizonMonths)
		if amount <= 0 {
			continue
		}
		if f.lock[a.Currency] == nil {
			f.lock[a.Currency] = map[int]float64{}
		}
		f.lock[a.Currency][m0] += amount
		if f.coupon[a.Currency] == nil {
			f.coupon[a.Currency] = map[int]float64{}
		}
		if f.redeem[a.Currency] == nil {
			f.redeem[a.Currency] = map[int]float64{}
		}
		for m, v := range coupon {
			f.coupon[a.Currency][m] += v
		}
		for m, v := range redeem {
			f.redeem[a.Currency][m] += v
		}
	}

	return f
}

// build збирає рукави під заданий сумарний внесок і зсув ставки.
func (f sleeveFactory) build(contribTotal, ratePP float64) []domain.Sleeve {
	in, share := f.in, f.share
	var sleeves []domain.Sleeve
	for _, cur := range []string{money.UAH, money.USD, money.EUR} {
		// Замкнений капітал — це НЕ лише номінал ОВДП. Тіло вкладу
		// поводиться точно як номінал паперу: лежить, платить за
		// відомим графіком і повертається в кінці строку, — а
		// сертифікат лежить безстроково й платить дивідендами. Обидва
		// потоки вже стоять у Coupon/Redeem нижче.
		//
		// Доти в базі рукава їх не було, і з цього виходило дві біди.
		// Перша: погашення вкладу приходило в готівку з тіла, якого
		// модель не тримала, — гроші зʼявлялись нізвідки. Друга:
		// колонка «Внесено» стартувала з усього капіталу, а «З
		// реінвестом» — лише з облігацій і рахунку, тож приріст між
		// ними був занижений рівно на фонди й вклади, а на портфелі,
		// де їх більшість, ставав відʼємним.
		//
		// Сертифікатів фондів тут немає — жодного виду. Замкнене вміє
		// рівно одне: лежати за номіналом і віддавати купони за
		// графіком. Так поводяться ОВДП і тіло вкладу, і саме їхній
		// купон задає ставку рукава.
		//
		// Накопичувальний у замкненому не додавав анічого: потоку немає
		// за природою, замкнене не росте за побудовою. Розподільний
		// платив облігаційною ставкою замість власної — і лише рік, доки
		// вистачало оцінки календаря. Обидва пішли у власні кошики.
		nom := float64(in.NominalByCur[cur])/100 + in.DepositBodyByCur[cur] + f.accrued[cur]
		// НПФ додається до того самого кошика: він накопичувальний за
		// природою. Різницю несе сам елемент (Locked), а не окремий список —
		// рости й закриватись на CloseM він мусить як усі, і лише продати
		// його не можна.
		accum, dist := in.AccumByCur[cur], in.DistByCur[cur]
		if npf := in.NPFAccumByCur[cur]; len(npf) > 0 {
			// Копія, а не той самий зріз: сюди дописуються планові внески, а
			// projectionInput живе довше за один рукав — фабрика збирає його
			// шість разів під різні сценарії, і мутація вхідних даних
			// означала б, що другий прогін бачить внески, дописані першим.
			withContrib := make([]domain.Accum, len(npf))
			copy(withContrib, npf)
			for i := range withContrib {
				if v := f.npfContrib[withContrib[i].Key]; len(v) > 0 {
					withContrib[i].ContribByMonth = v
				}
			}
			accum = append(append([]domain.Accum{}, accum...), withContrib...)
		}
		contrib := contribTotal * share[cur]
		// План (фаза 9): справжній вектор внеску й дії lock — незалежно
		// від contribTotal/ratePP цього виклику, вони приходять із f і
		// стоять на кожному рукаві, який factory будь-коли збирає.
		planVec, lockMap := f.plan[cur], f.lock[cur]
		nativeVec := f.planNative[cur]
		if nom == 0 && contrib == 0 && len(accum) == 0 && len(dist) == 0 &&
			!anyNonZero(planVec) && !anyNonZero(nativeVec) && len(lockMap) == 0 {
			continue // валюти немає і не планується
		}
		rate, _, _ := f.startRate(cur)
		if rate > 40 {
			rate = 40 // стеля, щоб компаунд не вибухав
		}
		// Сьогоднішня ставка — факт: за нею можна купити просто зараз.
		// Припущенням є те, куди вона прийде, тож розкид сценаріїв
		// вішаємо на довгострокову ставку, а не на сьогоднішню.
		terminal := rate
		if cur == money.UAH {
			terminal = f.terminalUAH
		}
		if terminal += ratePP; terminal < 0 {
			terminal = 0
		}
		terminal = min(terminal, 40)
		rate0 := 1.0
		if cur != money.UAH {
			u, err := fx.ToUAH(money.New(100, cur), in.Rates)
			if err != nil {
				continue // курсу немає — рукав порахувати чесно не вийде
			}
			rate0 = float64(u.Amount()) / 100
		}
		sleeves = append(sleeves, domain.Sleeve{
			Currency: cur, Nominal0: nom, RatePct: rate,
			RateTerminalPct: terminal, GlideYears: f.glideYears,
			Threshold: in.ReinvestMinByCur[cur].Major(), Coupon: f.coupon[cur],
			Redeem: f.redeem[cur], ContribUAH: contrib, ContribIndexed: in.ContribIndexed, Rate0: rate0,
			Accum: accum, Dist: dist,
			ContribByMonth: planVec, ContribNativeByMonth: nativeVec, Lock: lockMap,
		})
	}
	return sleeves
}

// buildPlanFree — ті самі рукави, але БЕЗ плану надходжень: відповідь на
// питання «скільки треба вносити, якби плану не було зовсім».
//
// Потрібне, щоб «треба», «дає план» і «заходить фактично» стояли на одній
// основі й порівнювались напряму. Без цього єдине число, яке застосунок
// умів назвати «треба вносити», насправді означало нестачу ПОНАД план — і
// з тією ж назвою стояло поруч із самим планом.
//
// Приймач у sleeveFactory — значення, і build теж бере значення, тож копія
// з зануленим планом нічого спільного не псує. Три речі лишаються
// НАВМИСНО:
//
//   - lock, а разом із ним spend/planAccum. Причина МЕХАНІЧНА, і саме
//     її варто тримати першою: обидві половини кожного з цих рухів
//     нероздільні, а купон і погашення замка вже вмішані в
//     coupon/redeem — занулити сам lock означало б загубити рукав, у
//     якому, крім замка, нічого немає, або зняти гроші, не поклавши їх
//     нікуди. Колись тут стояв простіший довід — «замок капітало-
//     нейтральний, total() від переносу не міняється», — і для самого
//     переносу він досі правдивий; неправдивим він став для того, що за
//     переносом іде: замкнене платить купон, а Accum росте власною
//     ставкою. Отже це не нейтральність, а названа МЕЖА ТОЧНОСТІ
//     базової лінії: плану в ній немає, а куплене за планом лишилось.
//   - coupon/redeem. Це реальні папери, вони від плану не залежать.
//   - shareBreaks. Дії set_shares описують політику, а не гроші.
//
// А npfContrib, навпаки, ЗАНУЛЮЄТЬСЯ — і це не четвертий виняток, а
// протилежний випадок: вона не самостійна сутність, а друга половина
// того самого plan. Лишити її при зануленому плані означало б зарахувати
// пенсійному внески, яких ліквідний бік не платив.
//
// Наслідок, який треба знати: валюта, що існує ВИКЛЮЧНО завдяки плану
// (нативний потік або set_shares у неї, при нульовій базовій частці й
// порожньому рахунку), у плановільному розрахунку зникає — і це
// правильно, бо питання звучить «а якби плану не було». Валюта, у якій
// лежать гроші, не зникає ніколи: сторож у build дивиться ще й на
// готівку, номінал і фонди.
//
// І чесна межа точності: без плану замок може загнати cash у мінус
// (projection.go це допускає навмисно). Сума зберігається, але відʼємна
// готівка не заробляє, тож для портфеля з великими майбутніми замками
// «треба» виходить трохи ЗАНИЖЕНИМ. Прибирати замки було б гірше — це
// змінило б форму моделі, а не лише її фінансування.
func (f sleeveFactory) buildPlanFree(contribTotal, ratePP float64) []domain.Sleeve {
	f.plan = nil
	f.planNative = nil
	// npfContrib — ДРУГА половина руху внеску в пенсійний, і занулюється
	// вона РАЗОМ із першою. Доти тут стояли лише plan/planNative: дебет
	// зникав, кредит лишався, і базова лінія «якби плану не було»
	// зараховувала пенсійному рахунку гроші, які нізвідки не пішли.
	// Капітал у ній виходив завищеним, а «скільки треба було б вносити»
	// — рівно на стільки ж заниженим.
	//
	// Це виправлення, а не вибір: половини цього руху нероздільні за
	// побудовою (див. коментар над npfContrib у newSleeveFactory), і
	// тримати одну без другої означає або друкувати гроші, або їх палити.
	f.npfContrib = nil
	return f.build(contribTotal, ratePP)
}

// realContributed — «Внесено» в сьогоднішніх гривнях: старт, внесок під
// ціль І плановий внесок — ті самі вектори, що живлять «З реінвестом».
// Доти тут стояв голий domain.RealContributed(start, contribM), і план
// надходжень потрапляв лише в другу колонку: приріст «від вкладання»
// дорівнював самим внескам плану.
//
// Гривневі частини плану (і пенсійні внески — другу половину руху, що в
// ліквідному боці стоїть мінусом) дисконтуються знеціненням, як і внесок
// під ціль. Валютні — ні: вони тримають купівельну спроможність і в
// сьогоднішніх гривнях коштують суму × сьогоднішній курс, так само як
// рукав рахує TodayUAH.
func (f sleeveFactory) realContributed(start, contribM, devalPct float64, months int) float64 {
	out := domain.RealContributed(start, contribM, devalPct, months)
	dM := domain.MonthlyRate(devalPct)
	for m := 1; m <= months; m++ {
		v := 0.0
		for _, vec := range f.plan {
			if m <= len(vec) {
				v += vec[m-1]
			}
		}
		for _, vec := range f.npfContrib {
			if m <= len(vec) {
				v += vec[m-1]
			}
		}
		out += v / math.Pow(1+dM, float64(m))
	}
	for cur, vec := range f.planNative {
		u, err := fx.ToUAH(money.New(100, cur), f.in.Rates)
		if err != nil {
			continue // курсу немає — рукав цієї валюти build теж пропускає
		}
		rate0 := float64(u.Amount()) / 100
		for m := 1; m <= months && m <= len(vec); m++ {
			out += vec[m-1] * rate0
		}
	}
	return out
}

// fullMonthsUntil — скільки ПОВНИХ місяців від today до d: день теж
// важить. Доти рахувались лише рік і місяць, і ціль на 10 липня від 15
// липня попереднього року мала 12 місяців замість 11 — прогноз і «треба
// вносити» дивились на місяць далі за дату. Дата в майбутньому, ближча за
// місяць, дає один крок, а не жодного: інакше ціль за три тижні лишалась
// би без прогнозу зовсім.
func fullMonthsUntil(today, d domain.Date) int {
	m := domain.MonthsBetween(today, d)
	if d.Day() < today.Day() {
		m--
	}
	if m < 1 && d.After(today) {
		m = 1
	}
	return m
}

// anyNonZero — чи є в векторі хоч одне ненульове значення. build()
// пропускає валюту, у якій немає нічого; порожній чи нульовий план не
// має рятувати валюту від пропуску сам по собі.
func anyNonZero(v []float64) bool {
	for _, x := range v {
		if x != 0 {
			return true
		}
	}
	return false
}

// projectionSpreads — ширина віяла сценаріїв, п.п. ставки й знецінення.
//
// Окремою функцією, бо віяло малюють двоє: прогноз до дедлайну мети тут і
// прогноз за нинішнім темпом (outlook.go). «Гірший ринок» на двох сусідніх
// картках мусить означати одне й те саме.
func projectionSpreads(set *state.SettingsDoc) (ratePP, devalPP float64) {
	ratePP, devalPP = defaultRateSpreadPP, defaultDevalSpreadPP
	if set.RateSpreadPP != nil && *set.RateSpreadPP >= 0 {
		ratePP = *set.RateSpreadPP
	}
	if set.DevalSpreadPP != nil && *set.DevalSpreadPP >= 0 {
		devalPP = *set.DevalSpreadPP
	}
	return ratePP, devalPP
}

// projectionStart — із чого стартує проєкція: капітал без резерву й цілей
// накопичення. Довід — там, де це число вживається в buildProjection; тут
// воно лише має одне означення на обох читачів.
func projectionStart(c state.Capital) float64 {
	return c.TotalUAH() - c.ReserveUAH.Major() - c.GoalsUAH.Major()
}

// buildProjection рахує криву капіталу, місячний план і віяло прогнозів.
func buildProjection(in projectionInput) projectionPhase {
	out := projectionPhase{TargetUAH: money.New(0, money.UAH)}
	today := in.Today
	factory := newSleeveFactory(in)
	buildSleeves := factory.build
	glideYears := factory.glideYears

	// Скільки план дає ЗАРАЗ: середнє за найближчий рік (чи коротший
	// горизонт, якщо факторі побудовано на менше) — щоб разова стаття
	// (премія, ремонт) не смикала число вгору-вниз щомісяця.
	if n := len(factory.planTotal); n > 0 {
		n = min(n, PlanProvidesMonths)
		var sum float64
		for i := 0; i < n; i++ {
			sum += factory.planTotal[i]
		}
		out.PlanProvidesUAH = domain.Round2(sum / float64(n))
	}

	// Ширина віяла — з налаштувань, зі спадом на ті самі числа, що доти
	// стояли константами. Доти «песимістично» означало рівно те, що хтось
	// одного разу вирішив за користувача, і змінити це можна було лише
	// перезбіркою.
	rateSpreadPP, devalSpreadPP := projectionSpreads(in.Settings)

	if sl := buildSleeves(0, 0); len(sl) > 0 {
		var w, wr, wreal float64
		for _, s := range sl {
			base := (s.Cash0 + s.Nominal0) * s.Rate0
			w += base
			wr += base * s.RatePct
			// Реальний двійник — зважуванням реальних ставок рукавів, а не
			// поділом готової суміші: знецінення торкається лише гривневого
			// рукава (той самий довід, що в зведеній дохідності).
			wreal += base * RealYield(s.RatePct/100, s.Currency, in.Deval) * 100
		}
		if w > 0 {
			out.CapRatePct = domain.Round2(wr / w)
			out.CapRateRealPct = domain.Round2(wreal / w)
		}
	}

	rate0USD := 0.0
	if u, err := fx.ToUAH(money.New(100, money.USD), in.Rates); err == nil {
		rate0USD = float64(u.Amount()) / 100
	}

	// --- місячний план: скільки треба вносити, щоб дійти до цілі ---
	//
	// Раніше це було ручне число в налаштуваннях. Воно дублювало ціль і
	// дедлайн, які вже задані, і нічого не заважало їм суперечити: можна
	// було планувати 5 000/міс під ціль, для якої треба 20 000.
	//
	// Тепер план — це відповідь на «скільки треба». Наслідок, про який
	// варто пам'ятати: реалістичний сценарій тепер за побудовою впирається
	// рівно в ціль, тож питання «чи досяжна ціль» переїхало в рядок «За
	// фактом» — порівняння потрібного темпу з тим, що є насправді.
	deadlineMonths := 0
	if gd := domain.Date(in.Settings.GoalDate); gd.Valid() {
		deadlineMonths = fullMonthsUntil(today, gd)
	}
	goalAmount := 0.0
	if in.Settings.GoalAmountUAH != nil {
		goalAmount = *in.Settings.GoalAmountUAH
	}
	if goalAmount > 0 && deadlineMonths > 0 {
		// Рукави тут потрібні лише щоб задати ПРОПОРЦІЇ між валютами;
		// саму суму підбирає бісекція, тож стартове число довільне.
		out.ContribM = domain.Round2(domain.RequiredMonthlySleeves(
			buildSleeves(1, 0), in.Deval, goalAmount, deadlineMonths))
		out.TargetUAH = money.New(int64(math.Round(out.ContribM*100)), money.UAH)
	}

	// «Що як» — від ФАКТИЧНОГО темпу, коли він відомий: людина стоїть
	// там, де стоїть, і «×2 від плану, якого вона не тягне» — марна
	// відповідь. Розкид ставки й знецінення береться той самий, що задає
	// ширину віяла, інакше «песимістично» в одній картці й «гірший ринок»
	// у сусідній означали б різне.
	contribBase, baseFrom := out.ContribM, "plan"
	if in.hasPace() {
		contribBase, baseFrom = in.ActualMonthly, "actual"
	}
	out.Sensitivity = buildSensitivity(sensitivityInput{
		Factory: factory, Deval: in.Deval, Goal: goalAmount, Deadline: deadlineMonths,
		ContribBase: contribBase, BaseFrom: baseFrom,
		RateSpreadPP: rateSpreadPP, DevalSpreadPP: devalSpreadPP, Today: today,
	})

	out.Milestones = buildMilestones(in, factory)

	// Достатній дохід — з налаштувань, зі спадом на місячні витрати.
	// Спад найчастіший, але не єдиний розумний, тож у документ іде ще й
	// звідки взято: читач має право знати, з чим саме порівнюють.
	incomeTarget, targetFrom := 0.0, "expenses"
	if in.Settings.MonthlyExpensesUAH != nil {
		incomeTarget = *in.Settings.MonthlyExpensesUAH
	}
	if in.Settings.IncomeTargetUAH != nil && *in.Settings.IncomeTargetUAH > 0 {
		incomeTarget, targetFrom = *in.Settings.IncomeTargetUAH, "setting"
	}
	out.Independence = buildIndependence(independenceInput{
		Factory: factory, Deval: in.Deval,
		ContribPlan: in.planContrib(out.ContribM), ContribActual: in.ActualMonthly, HasActual: in.hasPace(),
		TargetUAH: incomeTarget, TargetFrom: targetFrom,
		IncomeNowUAH: in.IncomeMonthlyNow, Today: today,
	})

	// Скільки знімати — окреме питання від того, який дохід достатній:
	// жити можна й скромніше за ціль. Спад той самий, на витрати.
	withdraw, withdrawFrom := 0.0, "expenses"
	if in.Settings.MonthlyExpensesUAH != nil {
		withdraw = *in.Settings.MonthlyExpensesUAH
	}
	if in.Settings.WithdrawMonthlyUAH != nil && *in.Settings.WithdrawMonthlyUAH > 0 {
		withdraw, withdrawFrom = *in.Settings.WithdrawMonthlyUAH, "setting"
	}
	out.Drawdown = buildDrawdown(drawdownInput{
		Factory: factory, Deval: in.Deval,
		WithdrawUAH: withdraw, WithdrawFrom: withdrawFrom,
		DebtByMonth:  drawdownDebt(in),
		IncomeNowUAH: in.IncomeMonthlyNow, Today: today,
	})

	// Старт проєкції — капітал БЕЗ резерву. Решта входить уся, разом із
	// сертифікатами й вкладами: інакше крива починалась би нижче за
	// плитку «Капітал» на ту саму суму (доти так і було — вклади сюди не
	// потрапляли зовсім).
	//
	// Резерв — свідомий виняток, і саме тому він тут віднімається явно, а
	// не «просто не додається»: він не інвестується й не компаундиться,
	// тож включити його означало б показати приріст на гроші, які лежать
	// без руху. Через це проєкція стартує нижче за плитку рівно на суму
	// матраца — і це правильно, а не розбіжність, яку треба ховати.
	// Цілі накопичення — той самий виняток, що й резерв, і навіть різкіший:
	// подушку хоч тримають безстроково, а гроші під авто ПІДУТЬ із портфеля
	// у названу дату. Компаундити їх означало б малювати приріст на гроші,
	// яких у портфелі вже не буде.
	p0 := projectionStart(in.Capital)
	out.Rows = make([]state.ProjectionRow, 0, 4)
	for _, y := range []int{1, 3, 5, 10} {
		m := y * 12
		res := domain.ProjectSleeves(buildSleeves(out.ContribM, 0), in.Deval, m)
		row := state.ProjectionRow{
			Years: y,
			// Обидві колонки — у сьогоднішніх гривнях, інакше таблиця
			// віднімала б номінальні гроші від реальних і на коротких
			// горизонтах показувала б від'ємний приріст.
			Contributed:   state.Major(factory.realContributed(p0, out.ContribM, in.Deval, m), money.UAH),
			WithReinvest:  state.Major(res.TodayUAH, money.UAH),
			IncomeMonthly: state.Major(res.IncomeMonthlyTodayUAH, money.UAH),
		}
		if in.hasPace() {
			// Факт ЗАМІНЮЄ план, а не додається: у фактичному темпі вже є й
			// ті гроші, що план описує зарплатою. Доти тут
			// стояв buildSleeves (з плановими векторами), і план 20 000 плюс
			// факт 20 000 давали 40 000 на місяць.
			act := domain.ProjectSleeves(factory.buildPlanFree(in.ActualMonthly, 0), in.Deval, m)
			row.WithReinvestActual = state.Major(act.TodayUAH, money.UAH)
			row.IncomeMonthlyActual = state.Major(act.IncomeMonthlyTodayUAH, money.UAH)
		}
		out.Rows = append(out.Rows, row)
	}

	// --- віяло прогнозів на дедлайн ---
	//
	// Ціль — ОДНА сума-орієнтир. Дата в усіх рядків одна (дедлайн), тож
	// суми між собою порівнянні.
	//
	// Три сценарії описують РИНОК і відрізняються лише ринковими
	// допущеннями — ставкою й знеціненням; внесок в усіх трьох плановий.
	// Окремий рядок «За фактом» описує ТЕБЕ: плановий внесок замінено на
	// фактичний темп поповнень за ринкових допущень реалістичного
	// сценарію. Так різниця між ним і «Реалістично» — це рівно твоя
	// поведінка, без домішки ринку.
	//
	// Раніше фактичний темп підмішувався в межі внеску песимістичного й
	// оптимістичного сценаріїв, і два різні джерела невизначеності —
	// ринок і дисципліна — злипались в одне число.
	if deadlineMonths <= 0 {
		return out
	}
	defs := []scenarioDef{
		{"optimistic", "Оптимістично", out.ContribM, rateSpreadPP, math.Max(0, in.Deval-devalSpreadPP)},
		{"realistic", "Реалістично", out.ContribM, 0, in.Deval},
		{"pessimistic", "Песимістично", out.ContribM, -rateSpreadPP, in.Deval + devalSpreadPP},
	}
	if in.hasPace() {
		defs = append(defs, scenarioDef{"actual", "За фактом", in.ActualMonthly, 0, in.Deval})
	}
	f := &state.Forecast{
		// Дедлайн — як його задано, а не «сьогодні + повні місяці» моделі: той
		// щодня показував іншу дату, до місяця раніше за справжню.
		Date:        in.Settings.GoalDate,
		Months:      deadlineMonths,
		GoalAmount:  state.Major(goalAmount, money.UAH),
		ContribPlan: state.Major(out.ContribM, money.UAH),
		Rate0USD:    domain.Round2(rate0USD),
		GlideYears:  glideYears,
	}
	// rowFor — один рядок прогнозу. fact: внесок d.contrib — фактичний темп,
	// і він ЗАМІНЮЄ план (див. рядки вище), а не додається до нього.
	rowFor := func(fac sleeveFactory, d scenarioDef, fact bool) state.ForecastRow {
		sl := fac.build(d.contrib, d.ratePP)
		if fact {
			sl = fac.buildPlanFree(d.contrib, d.ratePP)
		}
		res := domain.ProjectSleeves(sl, d.deval, deadlineMonths)
		row := state.ForecastRow{Key: d.key, Label: d.label,
			Amount:         state.Major(res.TodayUAH, money.UAH),
			ContribMonthly: state.Major(d.contrib, money.UAH), DevaluationPct: domain.Round2(d.deval)}
		// Скільки треба вносити САМЕ ЗА ЦИХ допущень. За гіршого ринку
		// той самий фінансовий результат коштує більшого внеску — це і
		// показує, наскільки ціль посильна, а не лише чи вона досяжна.
		if goalAmount > 0 && d.key != "actual" {
			row.RequiredMonthly = state.Major(domain.RequiredMonthlySleeves(
				fac.build(1, d.ratePP), d.deval, goalAmount, deadlineMonths), money.UAH)
			// Те саме, але з нуля: план ігнорується, тож число стає
			// порівнянним із «дає план» і «заходить фактично».
			row.RequiredTotalMonthly = state.Major(domain.RequiredMonthlySleeves(
				fac.buildPlanFree(1, d.ratePP), d.deval, goalAmount, deadlineMonths), money.UAH)
		}
		// Ставку показуємо ту, під яку реально росте основна валюта
		// портфеля, а не середню по лікарні.
		for _, s := range sl {
			if s.Currency == money.UAH {
				row.RatePct = domain.Round2(s.RatePct)
				row.RateTerminalPct = domain.Round2(s.RateTerminalPct)
			}
			_, src, srcDate := fac.startRate(s.Currency)
			row.ByCurrency = append(row.ByCurrency, state.SleeveRow{
				Currency: s.Currency, RatePct: domain.Round2(s.RatePct),
				RateTerminalPct: domain.Round2(s.RateTerminalPct),
				RateSource:      src, RateDate: string(srcDate),
				// Гривня, а не валюта рукава: це ₴/міс, що ЙДУТЬ у рукав.
				// З міткою USD презентер його не перекладав, і в доларовому
				// вигляді гривня стояла під знаком долара.
				ContribMonthly: state.Major(s.ContribUAH, money.UAH),
				Amount:         state.Major(res.ByCurrency[s.Currency], s.Currency),
			})
		}
		if goalAmount > 0 {
			row.GoalPct = math.Round(res.TodayUAH/goalAmount*1000) / 10
			hit := domain.MonthsToReachSleeves(sl, d.deval, goalAmount, goalHorizonMonths)
			row.GoalMonths = hit
			if hit > 0 {
				row.GoalDate = string(today.AddMonthsClamp(hit))
			}
		}
		return row
	}
	for _, d := range defs {
		row := rowFor(factory, d, d.key == "actual")
		// Скільки з плану доходить до мети — з ТИХ САМИХ двох чисел
		// реалістичного рядка, з яких плитка складає «бракує … до
		// потрібних …», щоб третє сходилось із ними до копійки.
		if d.key == "realistic" {
			if v := row.RequiredTotalMonthly.Major() - out.ContribM; v > 0 {
				f.PlanToGoal = state.Major(v, money.UAH)
			}
		}
		f.Rows = append(f.Rows, row)
	}
	// «Якщо дохідність збережеться» — окремим полем, а не рядком віяла:
	// віяло розкидає РИНОК навколо одного припущення, а це саме інше
	// припущення, і у вилку «від — до» воно не входить.
	//
	// Без куплених паперів поля немає: зберігати нема чого.
	if len(in.YieldByCur) > 0 {
		hold := rowFor(factory.holding(), scenarioDef{"hold", "Якщо дохідність збережеться",
			contribBase, 0, in.Deval}, baseFrom == "actual")
		f.Hold = &hold
	}
	f.Curve = buildForecastCurve(factory, defs, in.Deval, goalAmount, deadlineMonths)
	out.Forecast = f
	return out
}

// buildForecastCurve — помісячна траєкторія кожного сценарію.
//
// Одна симуляція на сценарій, тобто чотири разом: ProjectSleevesSeries
// проходить місяці один раз і віддає зрізи, а не перезапускається на
// кожну точку.
//
// Крок підбирається так, щоб точок було близько дюжини. Помісячна крива
// на десятирічному горизонті — це 120 точок на серію, тобто півтисячі
// чисел у документі заради лінії, у якій сусідні місяці візуально не
// відрізняються.
func buildForecastCurve(factory sleeveFactory, defs []scenarioDef,
	deval, goal float64, months int) *state.ForecastCurve {
	if months <= 0 {
		return nil
	}
	step := max(months/12, 1)
	// Ключ сценарію → зрізи. Місяці в усіх однакові, бо крок і горизонт
	// одні; збирати їх у точки можна за індексом.
	series := map[string][]domain.SeriesPoint{}
	for _, d := range defs {
		sl := factory.build(d.contrib, d.ratePP)
		if d.key == "actual" {
			// Факт замість плану — те саме правило, що в рядку «За фактом»,
			// інакше крива закінчувалась би не тим числом, що рядок над нею.
			sl = factory.buildPlanFree(d.contrib, d.ratePP)
		}
		series[d.key] = domain.ProjectSleevesSeries(sl, d.deval, months, step)
	}
	plan := series["realistic"]
	if len(plan) == 0 {
		return nil
	}
	at := func(key string, i int) float64 {
		s := series[key]
		if i >= len(s) {
			return 0
		}
		return domain.Round2(s[i].UAH)
	}
	out := &state.ForecastCurve{StepMonths: step, GoalUAH: state.Major(goal, money.UAH)}
	for i, p := range plan {
		out.Points = append(out.Points, state.ForecastCurvePoint{
			Month: p.Month, Plan: state.Major(p.UAH, money.UAH),
			Optimistic:  state.Major(at("optimistic", i), money.UAH),
			Pessimistic: state.Major(at("pessimistic", i), money.UAH),
			Actual:      state.Major(at("actual", i), money.UAH),
		})
	}
	return out
}
