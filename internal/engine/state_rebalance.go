// Ребаланс і концентрація — два різні питання про склад портфеля.
//
// Дев'ята фаза розбиття BuildState.
//
// РЕБАЛАНС відповідає на «чого бракує до цілі». Він має два виміри, і їх
// не можна плутати. Валютний каже, В ЧОМУ тримати гроші; видовий — ЧИМ
// ризикувати. Портфель на 100% в ОВДП і портфель на 100% у фондах можуть
// мати однакові валютні частки й геть різну поведінку: у першого ризик
// процентний і державний, у другого — ринковий і керуючої компанії.
//
// КОНЦЕНТРАЦІЯ відповідає на протилежне — «де зібрано надто щільно».
// Теж три виміри, теж три різні питання. Один папір: що буде, якщо саме
// цей емітент не заплатить. Одна установа: що буде, якщо цей брокер чи
// банк зникне. Один рік драбини: що буде, якщо саме тоді ставки впадуть —
// гроші повернуться всі одразу й підуть за гіршою ставкою.
//
// ЗНАМЕННИКІВ ТУТ ДВА, і різниця між ними змістовна.
//
// Валюта й концентрація міряються від УСЬОГО капіталу — того самого, що в
// плитці «Частка USD» (див. state/capital.go). Доти ребаланс рахував від
// «номінал + рахунок» і лише по облігаціях, а плитка — від усього капіталу
// з фондами, вкладами й резервом; стояли вони на одному екрані й показували
// різне: 57.6% проти 0% для тієї самої валюти.
//
// Вид інструмента — від капіталу БЕЗ РЕЗЕРВУ. Причина при kindMajor нижче,
// і коротко вона така: подушка має власну, абсолютну ціль і не конкурує з
// часткою ОВДП, а поки вона сиділа в знаменнику, сума цілей за видом не
// могла дійти до 100 в принципі.
//
// Валютний вимір при цьому резерв ЗАЛИШАЄ: $5 000 у матраці — справжня
// валютна експозиція, і виключити їх звідти означало б збрехати про ризик.
package engine

import (
	"math"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/ODDsama/oddinvest/internal/domain"
	"github.com/ODDsama/oddinvest/internal/fx"
	"github.com/ODDsama/oddinvest/internal/state"

	money "github.com/Rhymond/go-money"
)

// rebalanceInput — усе, від чого залежать ребаланс і концентрація.
type rebalanceInput struct {
	Capital  state.Capital
	Settings *state.SettingsDoc
	Rates    fx.Rates

	// MinNominalByCur / DepositMinByCur — найдешевший вхід у валюту,
	// мінорні. Готівки по валютах тут більше немає: рахунків застосунок не
	// веде (ревізія 2026-10-03), тож і «вистачає на N» не має з чого рахуватись.
	MinNominalByCur map[string]int64
	DepositMinByCur map[string]int64

	// Найдешевший вхід у КОЖЕН вид інструмента, грн-екв. (0 = невідомо).
	MinBondUAH    float64
	MinFundUAH    float64
	MinDepositUAH float64

	// Для концентрації: номінал по паперах разом із викупом паперів резерву
	// (мінорні, грн-екв.), довідник НБУ для людських назв, рядки фондів,
	// експозиція контрагентів і драбина по роках.
	NominalByISIN     map[string]int64
	Bonds             map[string]domain.Bond
	FundRows          []state.FundPositionRow
	NPFRows           []state.NPFPositionRow
	BrokerExposureUAH map[string]float64
	// CashUAH — гроші резерву й цілей БЕЗ установи (готівка, сейф): окремий
	// рядок виміру «broker» без ліміту. Див. buildRebalance.
	CashUAH   float64
	LadderUAH []state.YearAmount
	// UnnamedUAH — що саме стоїть за рядком «—» (установу не вказано):
	// «фонд Inzhur», «НПФ «…» (адміністратор)» тощо → грн-екв.
	UnnamedUAH map[string]float64
}

// unnamedLabel — підпис рядка «—»: що в ньому, найбільше першим.
func unnamedLabel(m map[string]float64) string {
	what := make([]string, 0, len(m))
	for k, v := range m {
		if v > 0.005 {
			what = append(what, k)
		}
	}
	sort.Slice(what, func(i, j int) bool {
		if m[what[i]] != m[what[j]] {
			return m[what[i]] > m[what[j]]
		}
		return what[i] < what[j]
	})
	if len(what) == 0 {
		return ""
	}
	return "Установу не вказано: " + strings.Join(what, ", ")
}

// fillPct — наскільки ціль закрита, %. Нульова ціль дає нуль, а не
// нескінченність: «цілі немає» і «ціль закрита на нуль відсотків» —
// різні речі, і перша з них не має права стати числом узагалі.
func fillPct(now, target float64) float64 {
	if target <= 0 {
		return 0
	}
	return now / target * 100
}

// withKindRows — doc із рядками за видом і тоді, коли вкладеного ще немає.
//
// Документ їх на нулі не дає: частка від нічого ні про що не каже. А розкладці
// вистачає самих цілей — бракує всього, і ділиться сума, що прийшла. Без цих
// рядків перша купівля чула б, що цілей за видом не задано.
func withKindRows(doc *state.Doc) *state.Doc {
	if doc.Settings == nil || slices.ContainsFunc(doc.Rebalance,
		func(r state.RebalanceRow) bool { return r.Dimension == "kind" }) {
		return doc
	}
	d := *doc
	d.Rebalance = slices.Clone(doc.Rebalance)
	for _, t := range targetShares(doc.Settings) {
		d.Rebalance = append(d.Rebalance, state.RebalanceRow{
			Dimension: "kind", Key: t.Key, Currency: money.UAH, TargetPct: domain.Round2(t.Pct), Feasible: true})
	}
	return &d
}

// spreadMonth розкладає гроші поточного місяця по видах — двома різними
// способами, бо питання «куди покласти місячні гроші» має дві однаково
// законні відповіді, і вибір між ними не арифметичний.
//
// ЗА ЧАСТКОЮ (MonthShareUAH) — просто цільова частка від доступного. Тримає
// пропорцію, але перекосу не виправляє: вид, який уже вдвічі понад ціль,
// дістає свою половину й далі. Сума часток не мусить давати 100, тож
// нерозподілений залишок тут не з'являється жодним рядком — його називає UI.
//
// НА ВИРІВНЮВАННЯ (MonthBalanceUAH) — скільки треба, щоб довести кожен вид
// до його частки. Цілі рахуються від капіталу ПІСЛЯ місяця, а не від
// сьогоднішнього, і це не педантизм: ціль у частках росте разом із
// капіталом, тож міряючи від сьогоднішнього, ми щомісяця недобирали б рівно
// частку від власного внеску. Коли потреб більше, ніж грошей, ділимо
// ПРОПОРЦІЙНО потребам — черговості видів застосунок не знає (її задають
// пріоритети, яких у налаштуваннях поки немає), і вигадувати її означало б
// вирішити за людину, що важливіше. Коли грошей більше — закриваємо все, а
// лишок ділимо за частками, тобто тим самим правилом, що й перша колонка.
//
// База обох — avail, тобто гроші ПІСЛЯ подушки Й ПІСЛЯ цілей накопичення:
// обидві забирають своє раніше за види, і ділити суму, з якої вони ще не
// відраховані, означало б порадити ті самі гроші двічі. Порядок той самий,
// що в розкладці надходження (allocate.go) і на маршруті:
// подушка → цілі → види. Саму базу складає той, хто викликає.
//
// ПОВЕРТАЄ need — недобір кожного рядка до його частки, у гривнях, з
// індексами рядків. Не «про запас»: другий прохід розкладки (той, що
// пропонує залишок тим, хто ще недобирає) упорядковує приймачі саме за цим
// числом, і порахувати його на місці означало б завести ДРУГЕ означення
// того, з чого вже вирахувані бюджети. Розійшлись би вони рівно тоді, коли
// потреб більше, ніж грошей, — тобто в найцікавішому випадку.
//
// nil, коли ділити нема чого: порожній зріз і «усі потреби нульові» — різні
// стани, і другий прохід мусить їх розрізняти.
func spreadMonth(rows []state.RebalanceRow, avail, kindMajor float64) []float64 {
	if avail <= 0 {
		return nil
	}
	// База після місяця росте рівно на avail, а НЕ на весь план: гроші, що
	// пішли в подушку, з цього знаменника виходять зовсім — резерв у ньому
	// не рахується (див. аргумент при kindMajor). Доти тут стояв повний
	// план, і майбутня ціль через це виходила завищеною на розмір подушки —
	// саме через це вид у переборі діставав удвічі більше, ніж мав.
	after := kindMajor + avail
	need := make([]float64, len(rows))
	var needSum, sharePct float64
	for i := range rows {
		r := &rows[i]
		if r.Dimension != "kind" || r.TargetPct <= 0 {
			continue
		}
		sharePct += r.TargetPct
		r.MonthShareUAH = state.Major(avail*r.TargetPct/100, money.UAH)
		if d := after*r.TargetPct/100 - r.CurrentUAH.Major(); d > 0 {
			need[i] = d
			needSum += d
		}
	}
	if sharePct <= 0 {
		return need
	}
	// Лишок понад усі потреби ділиться за частками — але за частками ВІД
	// НАЗВАНИХ, а не від сотні: інакше нерозподілені відсотки мовчки
	// дісталися б тим видам, у яких ціль є, тобто застосунок сам вирішив би
	// долю грошей, які користувач лишив собі.
	rest := 0.0
	if needSum < avail {
		rest = avail - needSum
	}
	// КОПІЙКАМИ, НАЙБІЛЬШИМИ ОСТАЧАМИ. Доти кожен рядок округлявся сам, і
	// бюджети в сумі розходились з avail на копійку-дві — розкладка потім
	// ділила не ті гроші, що прийшли. Ваги ті самі, що були: недобір, а
	// коли потреби закриті — ще й лишок за частками.
	w := make([]float64, len(rows))
	wSum := 0.0
	for i := range rows {
		r := &rows[i]
		if r.Dimension != "kind" || r.TargetPct <= 0 {
			continue
		}
		w[i] = need[i]
		if needSum <= avail && rest > 0 {
			w[i] += rest * r.TargetPct / 100
		}
		wSum += w[i]
	}
	// Коли потреб більше, ніж грошей, ділиться весь avail. Коли менше —
	// рівно стільки, скільки дають НАЗВАНІ частки, і не більше за avail:
	// частки в сумі понад сотню не мають права роздати гроші, яких немає.
	total := int64(math.Round(avail * 100))
	if needSum <= avail {
		if t := int64(math.Round(wSum * 100)); t < total {
			total = t
		}
	}
	parts := splitByWeights(total, w)
	for i := range rows {
		r := &rows[i]
		if r.Dimension != "kind" || r.TargetPct <= 0 {
			continue
		}
		r.MonthBalanceUAH = state.Minor(parts[i], money.UAH)
	}
	return need
}

// splitLevel — наскільки нові гроші ведуть портфель до цілей: 1 — лише
// туди, де бракує, 0 — рівно за частками. Не задано — 1: так розкладка
// ділила завжди, до появи налаштування.
func splitLevel(set *state.SettingsDoc) float64 {
	if set == nil || set.SplitLevelPct == nil {
		return 1
	}
	return math.Max(0, math.Min(1, *set.SplitLevelPct/100))
}

// splitBudgets — скільки з грошей дістається кожному рядку, у копійках:
// суміш двох колонок, які щойно порахував spreadMonth.
//
// СУМІШ, А НЕ ВИБІР ОДНІЄЇ З ДВОХ. Обидві колонки в сумі дають те саме —
// названу частину грошей, — тож проміжне значення так само роздає рівно
// стільки, скільки прийшло, і повзунок не має стрибка посередині.
func splitBudgets(rows []state.RebalanceRow, level float64) []int64 {
	w := make([]float64, len(rows))
	sum := 0.0
	for i, r := range rows {
		w[i] = (1-level)*float64(r.MonthShareUAH.Minor()) + level*float64(r.MonthBalanceUAH.Minor())
		sum += w[i]
	}
	return splitByWeights(int64(math.Round(sum)), w)
}

// rebalancePhase — рядки обох карток.
//
// KindMajorUAH віддається назовні тому, що поділ грошей місяця по видах
// робиться вже НЕ тут (див. довід при spreadMonth нижче й у місці виклику
// в state_builder.go), а знаменник «капітал без подушки й цілей» рахується
// саме тут і другого разу мати не має.
type rebalancePhase struct {
	Rebalance     []state.RebalanceRow
	Concentration []state.ConcentrationRow
	KindMajorUAH  float64
}

// buildRebalance рахує ребаланс за валютою й видом, а також концентрацію.
func buildRebalance(in rebalanceInput) rebalancePhase {
	var out rebalancePhase
	cap, set := in.Capital, in.Settings
	totalMajor := cap.TotalUAH()

	// --- валютний ребаланс ---
	//
	// Окремо перевіряємо здійсненність: найдешевший папір може бути
	// більший за всю цільову суму — тоді ціль поки недосяжна без перекосу
	// структури.
	// ТРАНЗИТ — скільки з валютних цілей фізично не може бути облігацією.
	//
	// Валютний папір коштує $1000. Доки цільова сума у валюті не ділиться
	// на нього націло, залишок чекає у вкладі — не тому, що вклад комусь
	// подобається, а тому, що на папір іще не зібрано. Це і є та роль,
	// заради якої вклад тут узагалі є (див. одиницю входу нижче), і вона
	// НЕ є політикою: довжина цієї черги залежить від розміру портфеля, а
	// не від того, чого людина хоче. Саме тому окремої цілі за вкладами
	// набори більше не задають — число, яке при капіталі 100 000 ₴ мусить
	// бути 40, а при 3 000 000 ₴ — 0.8, не можна записати константою.
	//
	// Гривня сюди не входить, і це не пропуск: квиток гривневої ОВДП
	// ≈1000 ₴, тож залишок від ділення копійчаний, а гривневий вклад до
	// того ж програє купону — відсотки оподатковані, купон ні. Черги
	// в гривні просто немає.
	//
	// Накопичуємо в ГРОШАХ, а не у відсотках, і це принципово: у цьому
	// файлі два знаменники (шапка попереджає саме про їх змішування).
	// Валютні цілі міряються від усього капіталу, видові — від капіталу
	// без резерву; сума ж грошей одна й та сама, і у відсоток вона
	// переводиться рівно один раз — там, де стає вирізкою з цілі ОВДП.
	transitUAH := 0.0
	targets := map[string]*float64{money.USD: set.USDTargetSharePct, money.EUR: set.EURTargetSharePct}
	for _, cur := range []string{money.USD, money.EUR} {
		tp := targets[cur]
		if tp == nil || *tp <= 0 {
			continue
		}
		rateMajor, ok := fx.RateMajor(cur, in.Rates)
		if !ok {
			continue // курсу немає — рядок чесніше не малювати
		}
		curUAH := cap.ExposureUAH(cur)
		currentPct := cap.SharePct(cur)
		targetUAH := cap.ShareBaseUAH() * (*tp) / 100
		deficitUAH := math.Max(0, targetUAH-curUAH)
		// Одиниця входу з ПРІОРИТЕТОМ облігації: якщо найдешевший папір
		// вписується в цільову частку — радимо його (безподатковий купон,
		// справжній інструмент). Вклад ($100/€100) — запасний, менший вхід
		// лише коли до облігації ще не доросли: доти картка казала «ще
		// зарано» на $1000-й папір, хоча частку добирає й вклад на $100.
		bondNative := float64(in.MinNominalByCur[cur]) / 100
		bondUAH := bondNative * rateMajor
		depNative := 0.0
		if dm, ok := in.DepositMinByCur[cur]; ok {
			depNative = float64(dm) / 100
		}
		var unitNative, unitUAH float64
		var unitKind string
		switch {
		case bondNative > 0 && bondUAH <= targetUAH:
			unitNative, unitUAH, unitKind = bondNative, bondUAH, "bond"
		case depNative > 0:
			unitNative, unitUAH, unitKind = depNative, depNative*rateMajor, "deposit"
		default:
			unitNative, unitUAH, unitKind = bondNative, bondUAH, "bond"
		}
		// Транзит цієї валюти: залишок цільової суми після цілих паперів.
		// Без паперу в довіднику взагалі транзитом є ВСЯ ціль — купити
		// нічого, і чекати доведеться всьому.
		transitCur := targetUAH
		if bondUAH > 0 {
			transitCur = math.Mod(targetUAH, bondUAH)
		}
		transitUAH += transitCur
		out.Rebalance = append(out.Rebalance, state.RebalanceRow{
			Dimension: "currency", Key: cur,
			Currency: cur, TargetPct: *tp, CurrentPct: domain.Round2(currentPct),
			DeficitUAH: state.Major(deficitUAH, money.UAH), DeficitNative: state.Major(deficitUAH/rateMajor, cur),
			BondCostNative:  state.Major(unitNative, cur),
			BondCostUAH:     state.Major(unitUAH, money.UAH),
			MinPortfolioUAH: state.Major(unitUAH/(*tp/100), money.UAH),
			Feasible:        unitUAH > 0 && unitUAH <= targetUAH,
			UnitKind:        unitKind,
			TargetUAH:       state.Major(targetUAH, money.UAH),
			CurrentUAH:      state.Major(curUAH, money.UAH),
			FillPct:         domain.Round2(fillPct(curUAH, targetUAH)),
			TransitUAH:      state.Major(transitCur, money.UAH),
			TransitNative:   state.Major(transitCur/rateMajor, cur),
		})
	}

	// --- ребаланс за ВИДОМ інструмента ---
	//
	// ЗНАМЕННИК ТУТ — КАПІТАЛ БЕЗ РЕЗЕРВУ, і це головне рішення фази.
	//
	// Доти цілі за видом міряли частку від УСЬОГО капіталу, а капітал
	// містить подушку. Наслідок був не косметичний: сума цілей не могла
	// дійти до 100 в принципі — чотири види по 100% плюс резерв уже понад
	// капітал, — і саме тому п'ять готових наборів із восьми давали 75–90%,
	// лишаючи «місце під резерв». Гірше інше: щойно подушку зібрано, вона
	// з'їдає простір під цілі, і набір довелося б переписувати рівно тоді,
	// коли він нарешті спрацював. При цілі резерву в шість місяців витрат і
	// молодому портфелі «ОВДП 50%» ставало недосяжним назавжди.
	//
	// Резерв у знаменнику й не мав чого робити: у нього СВОЯ ціль, абсолютна
	// (місяці витрат), і вона не конкурує з часткою ОВДП. Тепер сума цілей
	// за видом МУСИТЬ давати 100, і це перевірна властивість, а не побажання.
	//
	// ГОТІВКА НА РАХУНКАХ ЛИШАЄТЬСЯ ВСЕРЕДИНІ, і це теж навмисно. Вона —
	// капітал, який ще не став інструментом, тож поки вона лежить, усі види
	// разом просідають під ціль. Це не вада виміру, а видимий факт «гроші
	// лежать без діла»; викинувши її, ми б сховали саме те, що варто бачити.
	//
	// Валютні цілі вище знаменника НЕ міняють: $5 000 у матраці — справжня
	// валютна експозиція (див. state/capital.go), і виключати їх звідти було
	// б неправдою про валютний ризик.
	// Цілі накопичення — з того самого доводу, що резерв, і тим самим
	// відніманням: гроші під авто в капіталі є, але видом інструмента вони
	// не стануть ніколи.
	kindMajor := totalMajor - cap.ReserveUAH.Major() - cap.GoalsUAH.Major()
	kindTargets := []struct {
		key    string
		nowUAH float64
		target *float64
		unit   float64 // найдешевший вхід у цей вид, грн-екв.; 0 = невідомо
	}{
		{"bonds", cap.BondsUAH.Major(), set.TargetBondsPct, in.MinBondUAH},
		{"funds", cap.FundsUAH.Major(), set.TargetFundsPct, in.MinFundUAH},
		{"deposits", cap.DepositsUAH.Major(), set.TargetDepositsPct, in.MinDepositUAH},
		// НПФ із одиницею входу 0 — і це не «не дізнались», а «її немає»:
		// внести в пенсійний можна будь-яку суму, порога входу він не має.
		// Нуль тут вимикає перевірку здійсненності, як і в резерву.
		{"npf", cap.NPFUAH.Major(), set.TargetNPFPct, 0},
	}
	// ВИРІЗКА ТРАНЗИТУ З ЦІЛІ ОВДП.
	//
	// Транзитні гроші — це гроші НА ШЛЯХУ В ПАПІР, тож і місце їм у цілі
	// ОВДП, а не поруч із нею. Друга ціль збоку зробила б суму часток
	// більшою за сотню й поставила б у список два числа про одну частку
	// капіталу; ця ж вирізка лишає суму недоторканою, а картка каже
	// «ОВДП 90% — з них 6.4 в.п. поки у валютному вкладі».
	//
	// Обрізаємо ціллю ОВДП: на малому портфелі з великою валютною ціллю
	// транзит переважить усю ціль, і вирізка більша за те, з чого ріжуть,
	// означала б від'ємну досяжну частку паперів. Без заданої цілі ОВДП
	// («Тільки банк») вирізки немає взагалі — там вклад не транзит, а
	// призначення, і ціль за ним стоїть навмисно.
	transitPct, transitCarveUAH := 0.0, 0.0
	if kindMajor > 0 && transitUAH > 0 && set.TargetBondsPct != nil && *set.TargetBondsPct > 0 {
		transitPct = math.Min(transitUAH/kindMajor*100, *set.TargetBondsPct)
		transitCarveUAH = kindMajor * transitPct / 100
	}
	for _, k := range kindTargets {
		if k.target == nil || *k.target <= 0 || kindMajor <= 0 {
			continue
		}
		currentPct := k.nowUAH / kindMajor * 100
		targetUAH := kindMajor * (*k.target) / 100
		row := state.RebalanceRow{
			Dimension: "kind", Key: k.key, Currency: money.UAH,
			TargetPct: domain.Round2(*k.target), CurrentPct: domain.Round2(currentPct),
			DeficitUAH: state.Major(math.Max(0, targetUAH-k.nowUAH), money.UAH),
			// Одиниця входу тут завжди в гривні-еквіваленті: питання «яким
			// інструментом», а не «якою валютою», і мішати сюди ще й
			// нативні суми означало б два виміри в одному рядку.
			BondCostUAH: state.Major(k.unit, money.UAH), UnitKind: k.key,
			// Без заданої одиниці входу здійсненність не перевіряється:
			// у резерв кладуть будь-яку суму, а не «мінімальний внесок».
			Feasible: k.unit == 0 || k.unit <= targetUAH,
			// Ті самі ціль і факт у грошах. Питання «скільки ще докласти»
			// ставиться в гривнях, і рахувати їх зі згаданих поруч відсотків
			// означало б відповідати на нього з похибкою округлення.
			TargetUAH:  state.Major(targetUAH, money.UAH),
			CurrentUAH: state.Major(k.nowUAH, money.UAH),
			FillPct:    domain.Round2(fillPct(k.nowUAH, targetUAH)),
		}
		if k.unit > 0 {
			row.MinPortfolioUAH = state.Major(k.unit/(*k.target/100), money.UAH)
		}
		// Транзит бачать двоє, і бачать по-різному. ОВДП — як частину
		// власної цілі, якої поки не досягти папером (тому і в.п., і
		// гривні). Вклади — лише як гроші: скільки з того, що лежить у
		// банку, ця потреба виправдовує. Частки вкладам не даємо й тут,
		// інакше вирізка знову стала б другою ціллю.
		switch k.key {
		case "bonds":
			row.TransitPct, row.TransitUAH = domain.Round2(transitPct), state.Major(transitCarveUAH, money.UAH)
		case "deposits":
			row.TransitUAH = state.Major(transitCarveUAH, money.UAH)
		}
		out.Rebalance = append(out.Rebalance, row)
	}
	// Гроші місяця по видах рахуються ПІСЛЯ цієї фази — у state_builder.go,
	// одразу за state.Derive. Тут для них ще немає половини бази: стелю
	// цілей накопичення виставляє GoalsFill усередині Derive, а порахувати
	// її на місці означало б завести ДРУГЕ означення тієї самої стелі —
	// рівно та пастка, проти якої написана шапка GoalsFill.
	//
	// Знаменник же лишається тутешнім і йде назовні числом.
	out.KindMajorUAH = kindMajor

	// РЯДКА РЕЗЕРВУ В ЦЬОМУ ВИМІРІ БІЛЬШЕ НЕМАЄ, і це наслідок нового
	// знаменника, а не втрата.
	//
	// Він стояв тут заради повноти картини: без нього частки видів не
	// сходились із очевидним «а решта де?». Тепер вони сходяться самі —
	// резерв із знаменника вийшов, — і рядок став би ЄДИНИМ у переліку з
	// іншою базою: усі інші відсотки від капіталу без подушки, а його — від
	// капіталу з нею. Два знаменники в одному списку це рівно та помилка,
	// проти якої написана шапка цього файла.
	//
	// Частка резерву в капіталі нікуди не поділась: вона в Reserve.SharePct,
	// де поруч стоять місяці витрат і ціль — тобто там, де її можна
	// прочитати правильно.
	//
	// ВИД БЕЗ ЗАДАНОЇ ЦІЛІ лишається ДОВІДКОВИМ рядком: гроші в ньому
	// стоять у тому самому знаменнику, що й решта, і без рядка вони
	// зникали б із картини складу, лишаючи інші види «недобраними» без
	// жодного пояснення, куди ж поділась решта.
	//
	// Доти виняток був іменний — лише НПФ, — і це коштувало рівно тоді,
	// коли ціль за вкладами перестала бути ціллю: вклади щезли б із
	// «Структури за видом» цілком, разом із транзитом, який їх і виправдує.
	// Правило те саме для всіх, тож і перебір тепер спільний.
	//
	// Резерву тут немає й не буде: він поза цим знаменником, і його частка
	// живе у власній картці разом із місяцями витрат.
	for _, k := range kindTargets {
		if k.nowUAH <= 0 || kindMajor <= 0 || (k.target != nil && *k.target > 0) {
			continue
		}
		row := state.RebalanceRow{
			Dimension: "kind", Key: k.key, Currency: money.UAH,
			CurrentPct: domain.Round2(k.nowUAH / kindMajor * 100),
			CurrentUAH: state.Major(k.nowUAH, money.UAH),
			UnitKind:   k.key, Feasible: true,
		}
		if k.key == "deposits" {
			row.TransitUAH = state.Major(transitCarveUAH, money.UAH)
		}
		out.Rebalance = append(out.Rebalance, row)
	}

	// --- концентрація ---
	//
	// Показуємо ВСІ рядки з заданим лімітом, а не самі порушення: «45% при
	// ліміті 50%» теж варте знання, а список, що з'являється лише коли вже
	// пізно, читається як аварія, а не як приладова панель.
	addConc := func(dim, key, label string, amount, base, limit float64) {
		if base <= 0 {
			return
		}
		share := amount / base * 100
		row := state.ConcentrationRow{
			Dimension: dim, Key: key, Label: label,
			AmountUAH: state.Major(amount, money.UAH), SharePct: domain.Round2(share), LimitPct: limit,
		}
		if share > limit {
			row.OverUAH = state.Major(amount-base*limit/100, money.UAH)
		}
		out.Concentration = append(out.Concentration, row)
	}
	if set.LimitISINPct != nil && *set.LimitISINPct > 0 {
		for isin, minor := range in.NominalByISIN {
			label := ""
			if b, ok := in.Bonds[isin]; ok {
				label = b.Descr
			}
			addConc("isin", isin, label, float64(minor)/100, totalMajor, *set.LimitISINPct)
		}
		// Фонди — сюди ж. Питання виміру не «скільки в облігаціях», а
		// «скільки залежить від ОДНОГО емітента», і сертифікат відповідає
		// на нього так само, як папір. Без цього список брехав найгучніше
		// саме там, де ризик найбільший: на живих даних один фонд важив
		// 16.7% капіталу — більше за будь-яку окрему облігацію в списку.
		for _, row := range in.FundRows {
			if row.MarketValue.Major() <= 0 {
				continue
			}
			addConc("isin", domain.FundISINPrefix+row.Fund, row.Fund,
				row.MarketValue.Major(), totalMajor, *set.LimitISINPct)
		}
		// НПФ — тим самим виміром і з тієї ж причини. «Що буде, якщо ця КУА
		// не заплатить» — те саме питання, що про емітента паперу, і на
		// довгому горизонті воно навіть гостріше: вийти з фонду до пенсії не
		// можна, тобто помилку концентрації тут не виправити продажем.
		for _, row := range in.NPFRows {
			if row.ValueUAH.Major() <= 0 {
				continue
			}
			addConc("isin", domain.NPFSyntheticISIN(row.Name), row.Name,
				row.ValueUAH.Major(), totalMajor, *set.LimitISINPct)
		}
	}
	if set.LimitBrokerPct != nil && *set.LimitBrokerPct > 0 {
		for name, v := range in.BrokerExposureUAH {
			label := ""
			if name == "—" {
				label = unnamedLabel(in.UnnamedUAH)
			}
			addConc("broker", name, label, v, totalMajor, *set.LimitBrokerPct)
		}
		// Готівка — рядком, а не підписом під списком. Без неї частки
		// установ у сумі не дають 100%, і «24% у найбільшій» читалось би так,
		// ніби решта грошей загубилась. Ліміту в неї немає: питання виміру —
		// «скільки я втрачу, якщо установа зникне», а за готівкою установи
		// немає. Порожній ключ і нульовий ліміт — саме те, що це каже
		// (контракт); перевищення не буває, тож і сповіщення HA мовчить.
		if in.CashUAH > 0.005 && totalMajor > 0 {
			out.Concentration = append(out.Concentration, state.ConcentrationRow{
				Dimension: "broker", Label: "Готівка, без установи",
				AmountUAH: state.Major(in.CashUAH, money.UAH),
				SharePct:  domain.Round2(in.CashUAH / totalMajor * 100),
			})
		}
	}
	if set.LimitYearPct != nil && *set.LimitYearPct > 0 {
		// База тут — УСІ погашення, а не капітал: питання «чи рівномірно
		// рознесені повернення», і міряти його від капіталу означало б
		// вважати порушенням будь-яку драбину в портфелі, де більшість
		// грошей у фондах, — тобто там, де погашень немає взагалі.
		ladderTotal := 0.0
		for _, y := range in.LadderUAH {
			ladderTotal += y.UAH.Major()
		}
		for _, y := range in.LadderUAH {
			addConc("year", strconv.Itoa(y.Year), "", y.UAH.Major(), ladderTotal, *set.LimitYearPct)
		}
	}
	// Найщільніше — зверху: список читають згори, і перше, що впадає в
	// око, має бути найбільшим ризиком, а не найдавнішим роком.
	//
	// Ключ третім критерієм — не косметика. Рядки сюди приходять обходом
	// МАПИ, а sort.Slice нестабільний: два папери з однаковою часткою
	// ставали б у випадковому порядку, різному від запуску до запуску.
	// Сьогодні часток-двійників у жодному вимірі немає, тож порядок від
	// цього не змінився — але без ключа golden став би блимати того дня,
	// коли вони зʼявляться, і шукали б причину довго.
	sort.Slice(out.Concentration, func(i, j int) bool {
		a, b := out.Concentration[i], out.Concentration[j]
		if a.Dimension != b.Dimension {
			return a.Dimension < b.Dimension
		}
		// Готівка (порожній ключ) — останньою у своєму вимірі, хоч би яка
		// велика: блок читають як список установ і їхніх лімітів, а рядок
		// без ліміту на початку забрав би перше місце в того, хто ризикує.
		if (a.Key == "") != (b.Key == "") {
			return b.Key == ""
		}
		if a.SharePct != b.SharePct {
			return a.SharePct > b.SharePct
		}
		return a.Key < b.Key
	})
	return out
}
