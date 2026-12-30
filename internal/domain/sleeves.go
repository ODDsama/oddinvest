package domain

import "math"

// Валютні рукави: симуляція, у якій гривня, долар і євро поводяться
// по-різному.
//
// Раніше все зводилось у гривню за сьогоднішнім курсом ОДИН раз, і далі
// курс вважався вічним. Наслідок: гривневий папір під 16% завжди бив
// доларовий під 4%, бо єдине, чим вони відрізнялись, — цифра купона.
// Насправді 4% у доларі при девальвації 6%/рік ≈ 10% у гривні, тож
// модель систематично недооцінювала валютну частину портфеля.
//
// Тепер кожна валюта симулюється ОКРЕМО і в НАТИВНІЙ валюті — свій
// календар виплат, своя дохідність, свій поріг докупівлі. Девальвація
// входить у двох місцях: гривневі поповнення валютних рукавів щомісяця
// купують менше валюти, а гривневий рукав наприкінці переводиться в
// сьогоднішню купівельну спроможність.

// Sleeve — один валютний рукав. Усі суми, крім ContribUAH, — у нативній
// валюті рукава (major).
type Sleeve struct {
	Currency  string
	Cash0     float64         // готівка на рахунку
	Nominal0  float64         // номінал наявних паперів
	RatePct   float64         // річна дохідність реінвесту в цій валюті
	Threshold float64         // ціна найдешевшого паперу (0 = докупівля без порога)
	Coupon    map[int]float64 // реальні купони по місяцях (індекс 1..)
	Redeem    map[int]float64 // реальні погашення по місяцях
	// ContribUAH — скільки ГРИВЕНЬ на місяць спрямовується в цей рукав.
	// Саме гривень: заробіток гривневий, і саме він конвертується.
	//
	// Це ЄДИНИЙ флет-внесок: ним рахуються гіпотетичні сценарії
	// («що якщо вносити X/міс»), і саме його підбирає бісекція в
	// RequiredMonthlySleeves.
	ContribUAH float64
	// ContribIndexed — флет-внесок росте разом із курсом: щомісяця та сама
	// сума в СЬОГОДНІШНІХ гривнях, а не та сама цифра на папері. Стосується
	// лише ContribUAH: план (ContribByMonth) несе власні суми з датами.
	ContribIndexed bool
	// ContribByMonth — РЕАЛЬНИЙ план: скільки гривень цей рукав отримує
	// на місяці m (індекс m-1), поверх ContribUAH. nil або коротший за m
	// = нуль на цьому місяці — план не обіцяє нічого далі обрію, який
	// сам собі задав.
	//
	// Окреме поле, а не заміна ContribUAH, навмисно: ContribUAH лишається
	// «а що якщо» (сценарії, бісекція шукає, скільки ще потрібно), а
	// ContribByMonth — «що вже є» (справжні джерела доходу з датами).
	// Разом вони й дають повну відповідь: RequiredMonthlySleeves, шукаючи
	// флет-надбавку до сценарію на сленевах, що вже несуть ContribByMonth
	// із плану, автоматично рахує «скільки бракує ПОНАД план» — жодної
	// окремої функції для цього не треба, бо бісекція чіпає лише
	// ContribUAH і лишає ContribByMonth незайманим.
	ContribByMonth []float64
	// ContribNativeByMonth — внесок у НАТИВНІЙ валюті рукава (індекс 1..),
	// курс до нього не застосовується.
	//
	// Потрібне для потоків, заведених у валюті. Гривневий вектор вище
	// описує гроші, які треба ще купити за курсом, і contribAt чесно
	// ділить його на курс, що росте. Але зарплата в доларах доларом і
	// приходить: переклавши її в гривню сьогоднішнім курсом і поділивши
	// потім на завтрашній, модель тихо з'їдала рівно множник знецінення —
	// $500/міс перетворювались на ~$275 до кінця десятирічного горизонту.
	// Тут вони лишаються $500.
	//
	// Наслідок, який варто знати: такий потік обходить розклад за
	// цільовими частками. Це навмисно — частки кажуть, у ЩО перекладати
	// гривню, а не в чому тобі платять.
	ContribNativeByMonth []float64
	// Rate0 — сьогоднішній курс, ₴ за одиницю валюти. Для UAH = 1.
	Rate0 float64
	// RateTerminalPct — довгострокова ставка, до якої сповзає RatePct за
	// GlideYears років. GlideYears = 0 вимикає спуск і лишає ставку вічною.
	//
	// Без цього модель припускала, що папери, куплені через десять років,
	// матимуть сьогоднішній воєнний купон. Гривневі 16-17% — це наслідок
	// війни та інфляції, а не норма; закладати їх на весь горизонт означає
	// малювати капітал, якого не буде. RatePct лишається фактом (за такою
	// ставкою можна купити сьогодні), а припущенням стає саме RateTerminalPct.
	RateTerminalPct float64
	GlideYears      float64
	// Accum / Dist — позиції фондів (accum.go, dist.go). Жодна з них не
	// входить ані в Cash0, ані в Nominal0, і причини різні.
	//
	// Накопичувальна в замкненому лежала б цеглиною: воно не росте, а
	// весь її дохід саме в зростанні. Розподільна в замкненому платила б
	// ОБЛІГАЦІЙНОЮ ставкою замість власної дивідендної — і лише рік, бо
	// далі оцінка календаря закінчувалась.
	Accum []Accum
	Dist  []Dist
	// Lock — планова дія «замкнути суму на строк»: місяць (індекс 1..) →
	// сума в нативній валюті, яка ЦЬОГО місяця переходить із ліквідного
	// (invested, потім cash) у locked. Купон і повернення тіла замка —
	// це ЗВИЧАЙНІ записи в Coupon/Redeem, нового поля під них не треба:
	// замок економічно не відрізняється від вкладу чи облігації, щойно
	// гроші в ньому опинились.
	//
	// Поля Spend (планована купівля накопичувального фонду — гроші йдуть
	// із ліквідного, але не в замкнене) більше немає: план купівель
	// прибрано (ревізія 2026-10-03), а іншого джерела в нього не було.
	Lock map[int]float64
}

// rateAt — ставка реінвесту на місяці m: лінійний спуск від сьогоднішньої
// до довгострокової за GlideYears років, далі рівно довгострокова.
func (s Sleeve) rateAt(m int) float64 {
	if s.GlideYears <= 0 {
		return s.RatePct
	}
	w := max(1-float64(m)/(12*s.GlideYears), 0)
	return s.RateTerminalPct + (s.RatePct-s.RateTerminalPct)*w
}

// SleeveResult — підсумок симуляції у двох одиницях.
type SleeveResult struct {
	// TodayUAH — капітал у гривні СЬОГОДНІШНЬОЇ купівельної спроможності.
	// Це та цифра, яку можна порівнювати з ціллю, заданою сьогодні.
	TodayUAH float64
	// NominalUAH — те саме в гривні МАЙБУТНЬОГО дня, тобто скільки
	// намальовано буде на рахунку. Більше за TodayUAH рівно настільки,
	// наскільки знецінилась гривня.
	NominalUAH float64
	// ByCurrency — підсумок кожного рукава в його нативній валюті.
	ByCurrency map[string]float64
	// IncomeMonthlyTodayUAH — скільки капітал приноситиме ЩОМІСЯЦЯ на
	// кінець періоду, у сьогоднішніх гривнях: потік, який можна забирати,
	// не проїдаючи тіло. Погашення сюди не входять — це повернення
	// власних грошей, а не дохід. «Не проїдаючи» — у РЕАЛЬНИХ грошах:
	// гривнева частина за вирахуванням знецінення (realIncomeMonthly).
	IncomeMonthlyTodayUAH float64
}

// ProjectSleeves жене всі рукави months місяців і зводить підсумок.
// devalPct — річне знецінення гривні до твердої валюти, %.
func ProjectSleeves(sleeves []Sleeve, devalPct float64, months int) SleeveResult {
	dM := MonthlyRate(devalPct)
	out := SleeveResult{ByCurrency: map[string]float64{}}
	for _, s := range sleeves {
		st := s.newState()
		for m := 1; m <= months; m++ {
			st.stepSleeve(s, m, s.contribAt(m, dM))
		}
		total := st.total()
		out.ByCurrency[s.Currency] += total
		today, nominal := s.toUAH(total, dM, months)
		out.TodayUAH += today
		out.NominalUAH += nominal
		// Реальний дохід — той самий, що міряє «незалежність»
		// (MonthsToIncomeSleeves): картки «скільки приноситиме» й «коли
		// покриє життя» відповідають одним числом.
		incToday, _ := s.toUAH(st.realIncomeMonthly(s, months, dM), dM, months)
		out.IncomeMonthlyTodayUAH += incToday
	}
	return out
}

// baseContribUAH — сумарний гривневий внесок рукава на місяці m: флет
// ContribUAH (сценарій/бісекція) плюс ContribByMonth[m-1] (справжній
// план), якщо є.
func (s Sleeve) baseContribUAH(m int) float64 {
	total := s.ContribUAH
	if s.ContribByMonth != nil && m >= 1 && m-1 < len(s.ContribByMonth) {
		total += s.ContribByMonth[m-1]
	}
	return total
}

// contribAt — внесок у НАТИВНІЙ валюті на місяці m. Для гривні це просто
// сума з baseContribUAH; для валютних рукавів гривневий внесок щомісяця
// купує менше валюти, бо курс росте.
//
// ContribNativeByMonth додається ПІСЛЯ ділення й саме тому окремим
// доданком: він уже в потрібній валюті, курс до нього не застосовується
// взагалі (див. поле).
func (s Sleeve) contribAt(m int, dM float64) float64 {
	native := s.nativeContribAt(m)
	total := s.baseContribUAH(m)
	if s.ContribIndexed {
		total += s.ContribUAH * (math.Pow(1+dM, float64(m)) - 1)
	}
	if s.isUAH() {
		return total + native
	}
	if s.Rate0 <= 0 {
		return native
	}
	return total/(s.Rate0*math.Pow(1+dM, float64(m))) + native
}

func (s Sleeve) nativeContribAt(m int) float64 {
	if s.ContribNativeByMonth != nil && m >= 1 && m-1 < len(s.ContribNativeByMonth) {
		return s.ContribNativeByMonth[m-1]
	}
	return 0
}

// toUAH переводить підсумок рукава в сьогоднішні й номінальні гривні.
func (s Sleeve) toUAH(total, dM float64, months int) (today, nominal float64) {
	infl := math.Pow(1+dM, float64(months))
	if s.isUAH() {
		// Гривня номінально лишається собою, але купує менше.
		return total / infl, total
	}
	// Валюта тримає купівельну спроможність, зате в гривні дорожчає.
	return total * s.Rate0, total * s.Rate0 * infl
}

func (s Sleeve) isUAH() bool { return s.Currency == "UAH" || s.Currency == "" }

// RealContributed — скільки коштують у СЬОГОДНІШНІХ грошах стартовий
// капітал плюс номінальні внески, які просто відкладали й не вкладали.
//
// Потрібна, щоб порівняння «вклав vs просто відкладав» лишалось у одній
// одиниці. Внесок на місяці m — це номінальні гривні того місяця, тож
// сьогодні вони коштують менше рівно на знецінення за m місяців.
func RealContributed(start, contribMonthly, devalPct float64, months int) float64 {
	dM := MonthlyRate(devalPct)
	out := start
	for m := 1; m <= months; m++ {
		out += contribMonthly / math.Pow(1+dM, float64(m))
	}
	return out
}

// MonthsToReachSleeves — за скільки місяців капітал у СЬОГОДНІШНІХ
// гривнях сягне цілі. -1 = вже досягнуто, 0 = не досягається за maxMonths.
//
// Рукави крокують у лок-степі, бо ціль порівнюється із загальною сумою,
// а не з окремою валютою.
func MonthsToReachSleeves(sleeves []Sleeve, devalPct, target float64, maxMonths int) int {
	if target <= 0 {
		return 0
	}
	dM := MonthlyRate(devalPct)
	sts := make([]projState, len(sleeves))
	for i, s := range sleeves {
		sts[i] = s.newState()
	}
	totalToday := func(m int) float64 {
		sum := 0.0
		for i, s := range sleeves {
			today, _ := s.toUAH(sts[i].total(), dM, m)
			sum += today
		}
		return sum
	}
	if totalToday(0) >= target {
		return -1
	}
	for m := 1; m <= maxMonths; m++ {
		for i, s := range sleeves {
			sts[i].stepSleeve(s, m, s.contribAt(m, dM))
		}
		if totalToday(m) >= target {
			return m
		}
	}
	return 0
}

// SeriesPoint — капітал у сьогоднішніх гривнях на місяці Month.
type SeriesPoint struct {
	Month int
	UAH   float64
	// NominalUAH — та сама точка в гривні СВОГО місяця: скільки буде
	// намальовано на рахунку (SleeveResult.NominalUAH, але на кожному
	// зрізі). Потрібна прогнозу з повзунком: головне число там у
	// сьогоднішніх гривнях, а поруч стоїть «на рахунку буде».
	NominalUAH float64
	// IncomeUAH — скільки капітал приносить щомісяця на цьому зрізі, у
	// сьогоднішніх гривнях: SleeveResult.IncomeMonthlyTodayUAH, але на
	// кожному місяці. Той самий realIncomeMonthly, що в ProjectSleeves і
	// MonthsToIncomeSleeves, — третьої формули доходу немає.
	IncomeUAH float64
	// BySleeve — та сама точка по рукавах і кошиках: розрізи «за
	// валютами», «за видами», «наявне й нове». У сумі дають UAH.
	BySleeve []SleeveSlice
}

// SleeveSlice — один рукав на одному зрізі: скільки в ньому нативно і з
// чого це складено (projState.buckets), у сьогоднішніх гривнях.
type SleeveSlice struct {
	Currency                            string
	Native                              float64
	LockedUAH, FundsUAH, NPFUAH, NewUAH float64
}

// ProjectSleevesSeries — та сама симуляція, що й ProjectSleeves, але з
// відліком на кожному кроці, а не лише на кінці.
//
// Потрібна кривій до дедлайну: чотири точки (1/3/5/10 років) кажуть, чим
// усе скінчиться, і мовчать про те, КОЛИ саме траєкторія розходиться з
// планом. А розходиться вона не рівномірно: біля-термінова частина
// будується з фактичного календаря виплат, тож перші роки мають форму,
// якої в сухому складному відсотку немає.
//
// Рукави крокують у лок-степі — як у MonthsToReachSleeves і з тієї самої
// причини: підсумок береться по всіх валютах разом, і кожна мусить бути
// на тому самому місяці.
//
// step — крок у місяцях, щоб не роздувати документ. Точка на нулі є
// завжди (це сьогоднішній капітал), і остання точка завжди дорівнює
// months, навіть якщо крок туди не потрапляє: інакше кінець кривої
// розходився б із сумою, яку та сама модель показує в картці прогнозу.
func ProjectSleevesSeries(sleeves []Sleeve, devalPct float64, months, step int) []SeriesPoint {
	if months <= 0 {
		return nil
	}
	step = max(step, 1)
	dM := MonthlyRate(devalPct)
	sts := make([]projState, len(sleeves))
	for i, s := range sleeves {
		sts[i] = s.newState()
	}
	at := func(m int) SeriesPoint {
		p := SeriesPoint{Month: m, BySleeve: make([]SleeveSlice, 0, len(sleeves))}
		for i, s := range sleeves {
			today, nominal := s.toUAH(sts[i].total(), dM, m)
			p.UAH += today
			p.NominalUAH += nominal
			inc, _ := s.toUAH(sts[i].realIncomeMonthly(s, m, dM), dM, m)
			p.IncomeUAH += inc
			// toUAH лінійний за сумою, тож кошики, перекладені поодинці,
			// у сумі дають рівно today.
			sl := SleeveSlice{Currency: s.Currency, Native: sts[i].total()}
			locked, funds, npf, fresh := sts[i].buckets()
			sl.LockedUAH, _ = s.toUAH(locked, dM, m)
			sl.FundsUAH, _ = s.toUAH(funds, dM, m)
			sl.NPFUAH, _ = s.toUAH(npf, dM, m)
			sl.NewUAH, _ = s.toUAH(fresh, dM, m)
			p.BySleeve = append(p.BySleeve, sl)
		}
		return p
	}
	out := []SeriesPoint{at(0)}
	for m := 1; m <= months; m++ {
		for i, s := range sleeves {
			sts[i].stepSleeve(s, m, s.contribAt(m, dM))
		}
		if m%step == 0 || m == months {
			out = append(out, at(m))
		}
	}
	return out
}

// MonthsToIncomeSleeves — за скільки місяців МІСЯЧНИЙ ДОХІД портфеля в
// сьогоднішніх гривнях сягне target. -1 = вже, 0 = не досягається за
// maxMonths.
//
// Дзеркало MonthsToReachSleeves, і різниця між ними — не технічна.
// Капітал відповідає на «скільки я накопичу», дохід — на «коли можна
// перестати». Це різні питання й різні відповіді: капітал у 4 млн і
// потік, який покриває життя, настають у різні місяці, бо потік залежить
// ще й від того, під яку ставку капітал працює на той момент.
//
// Окрема функція, а не ProjectSleeves у циклі, з тієї самої причини, що й
// у MonthsToReachSleeves: та віддає дохід ЛИШЕ на кінці періоду, тож
// пошук місяця перетину коштував би однієї повної симуляції на кожен
// пробний місяць. Тут рукави крокують раз, у лок-степі.
//
// Дохід рахує projState.incomeMonthly — буквально та сама функція, що й у
// ProjectSleeves. Доти формула стояла двома копіями за сто рядків одна
// від одної: сусідні картки відповідали на те саме питання власним
// підрахунком, і нова сутність капіталу мусила бути дописана в обидві.
func MonthsToIncomeSleeves(sleeves []Sleeve, devalPct, target float64, maxMonths int) int {
	if target <= 0 {
		return 0
	}
	dM := MonthlyRate(devalPct)
	sts := make([]projState, len(sleeves))
	for i, s := range sleeves {
		sts[i] = s.newState()
	}
	incomeToday := func(m int) float64 {
		sum := 0.0
		for i, s := range sleeves {
			// РЕАЛЬНИЙ дохід, що зберігає капітал (рішення власника
			// 2026-09-24): «можна жити з портфеля» — це жити, не проїдаючи
			// його. Доти тут стояв номінальний дохід, і при 16% і 6%
			// знецінення мільйон «покривав» 12,4 тис./міс замість 7,5 тис.
			today, _ := s.toUAH(sts[i].realIncomeMonthly(s, m, dM), dM, m)
			sum += today
		}
		return sum
	}
	if incomeToday(0) >= target {
		return -1
	}
	for m := 1; m <= maxMonths; m++ {
		for i, s := range sleeves {
			sts[i].stepSleeve(s, m, s.contribAt(m, dM))
		}
		if incomeToday(m) >= target {
			return m
		}
	}
	return 0
}

// RequiredMonthlySleeves — бісекцією підбирає ФЛЕТ-НАДБАВКУ (ContribUAH)
// понад те, що вже закладено в рукавах, за якої капітал у сьогоднішніх
// гривнях сягає цілі рівно на місяці months. Внесок розкладається по
// рукавах у тих самих пропорціях, що й зараз, — щоб відповідь була про
// суму, а не про зміну стратегії.
//
// «Понад те, що вже закладено» — не застереження, а вбудована поведінка:
// бісекція чіпає лише ContribUAH кожного рукава (withContrib нижче),
// ContribByMonth лишається незайманим. Тож коли sleeves несуть справжній
// план (ContribByMonth заповнений через sleeveFactory), результат
// автоматично стає «скільки бракує ПОНАД план» — жодної окремої функції
// для цього не знадобилось. На порожньому плані (ContribByMonth усюди
// нуль) це рівно стара поведінка: «скільки треба з нуля».
func RequiredMonthlySleeves(sleeves []Sleeve, devalPct, goal float64, months int) float64 {
	if months <= 0 || goal <= 0 {
		return 0
	}
	base := 0.0
	for _, s := range sleeves {
		base += s.ContribUAH
	}
	shares := make([]float64, len(sleeves))
	for i, s := range sleeves {
		if base > 0 {
			shares[i] = s.ContribUAH / base
		} else if i == 0 {
			shares[i] = 1 // внеску ще немає — умовно ллємо в перший рукав
		}
	}
	withContrib := func(total float64) []Sleeve {
		out := make([]Sleeve, len(sleeves))
		copy(out, sleeves)
		for i := range out {
			out[i].ContribUAH = total * shares[i]
		}
		return out
	}
	reaches := func(total float64) bool {
		return ProjectSleeves(withContrib(total), devalPct, months).TodayUAH >= goal
	}
	// Цілої мети щомісяця досить завжди, крім дедлайну за місяць: внесок устигає
	// знецінитись, і з порожнього портфеля треба трохи більше за саму мету. Без цього
	// «скільки треба» давало 99,6 % мети й дату після дедлайну.
	lo, hi := 0.0, goal
	for k := 1.0; k <= 8; k *= 2 {
		if reaches(goal * k) {
			hi = goal * k
			break
		}
	}
	for i := 0; i < 60; i++ {
		mid := (lo + hi) / 2
		if !reaches(mid) {
			lo = mid
		} else {
			hi = mid
		}
	}
	return (lo + hi) / 2
}
