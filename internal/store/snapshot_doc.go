// Рядок знімка з документа стану — одне відображення на двох читачів.
//
// Доти воно жило літералом у jobs.Runner.Snapshot, і ранковий знімок був
// єдиним, хто його збирав. Тепер той самий рядок потрібен і живій точці
// кривої «Як росте» (engine.SnapshotSeries): сьогоднішній стан, зібраний
// на момент запиту, а не о 06:10. Два літерали розійшлися б на першій же
// новій колонці — жива точка мовчки показувала б нуль там, де знімок
// пише число, і крива смикалась би на останньому дні.
//
// Тут, а не в jobs чи engine: jobs engine не імпортує (документ йому дають
// функцією), а engine — не те місце, куди має ходити джоба. store уже знає
// про знімок усе; state від store не залежить, тож циклу немає.

package store

import (
	"math"

	money "github.com/Rhymond/go-money"

	"github.com/ODDsama/oddinvest/internal/domain"
	"github.com/ODDsama/oddinvest/internal/state"
)

// SnapshotOf — рядок знімка за дату date з документа стану.
func SnapshotOf(date domain.Date, doc *state.Doc) Snapshot {
	return Snapshot{
		Date:         date,
		InvestedUAH:  doc.InvestedUAH.Minor(),
		NominalUAHEq: doc.NominalUAHEq.Minor(),
		USDShareBP:   int64(math.Round(doc.USDSharePct * 100)),
		// Документ ЗАВЖДИ дає виміряну частку, зокрема й нуль: «євро немає»
		// — це факт про день, а не порожнеча. Сентинел −1 із міграції 0061
		// лишається виключно в рядках, старших за саму колонку, і саме на
		// цьому стоїть право таблиці знімків показувати їх прочерком.
		EURShareBP:    int64(math.Round(doc.EURSharePct * 100)),
		UninvestedUAH: doc.UninvestedUAH.Minor(),
		FundsUAH:      doc.FundsUAH.Minor(),
		// Тіло вкладів — без накопичених відсотків: вони йдуть у колонку
		// накопиченого разом із купоном (нижче), щоб порівняння зі знімками,
		// старшими за колонку, лишалось «яблука з яблуками».
		DepositsUAH: doc.DepositsUAH.Minor() - doc.DepositsAccruedUAH.Minor(),
		// Собівартість фондів беремо готовою з документа, а не складаємо
		// тут заново: без неї крива не може показати прибуток (InvestedUAH —
		// це лише облігації), а друга копія суми рано чи пізно розійшлася б
		// із тією, що показує плитка «Вкладено».
		FundsCostUAH: doc.FundsCostUAH.Minor(),
		// Резерв — частина капіталу, тож без нього крива показувала б
		// портфель меншим за фактичний. Собівартості в нього немає: вона
		// дорівнює самій сумі, і в прибуток він не додає нічого.
		ReserveUAH: doc.ReserveUAH.Minor(),
		// Цілі накопичення — окремою колонкою, а не всередині резерву.
		// Інакше «Як росте» показувала б приріст резерву того дня, коли
		// людина просто відклала на авто, і пояснити його не було б чим
		// (аргумент — у міграції 0040; «Місяць» і «Рік» знімків більше не
		// читають).
		GoalsUAH: doc.GoalsUAH.Minor(),
		// НПФ — обидва числа, і друге не для симетрії: собівартість тут
		// РЕАЛЬНА (внески) і відрізняється від вартості, тож без неї крива
		// малювала б прибуток, завищений на весь пенсійний баланс. Резерву
		// така пара не потрібна саме тому, що в нього вони збігаються.
		NPFUAH:     doc.NPFUAH.Minor(),
		NPFCostUAH: doc.NPFCostUAH.Minor(),
		// Чистий капітал — готовим числом із документа, а не відніманням
		// тут: борг картки складається зі звірки й рухів після неї, і
		// друга його копія розійшлася б із першою (0048).
		NetWorthUAH: doc.NetWorthUAH.Minor(),
		// Накопичений купон — частина облігацій у капіталі (0063). Документ
		// дає його ЗАВЖДИ, нуль теж: −1 лишається лише в рядках, старших за
		// колонку, і на цьому стоїть порівняння «яблука з яблуками».
		// З 0064 — купон і нараховані відсотки вкладів разом: усе
		// накопичене, що сидить у капіталі.
		AccruedUAH: doc.AccruedUAH.Minor() + doc.DepositsAccruedUAH.Minor(),
	}.WithGoal(doc)
}

// WithGoal — той самий рядок із відповідями про мету з документа: скільки
// треба, скільки бракує й коли вона збереться. Грошей дня не чіпає, тож ними
// можна дописати й ранковий знімок (jobs.Runner.Snapshot).
func (sn Snapshot) WithGoal(doc *state.Doc) Snapshot {
	sn.MonthTargetUAH, sn.MonthNeedUAH = doc.MonthTargetUAH.Minor(), monthNeed(doc)
	return withForecast(sn, doc)
}

// monthNeed — «Треба» місяця; −1, коли мети чи дедлайну немає: тоді й питання
// «скільки треба» немає, а нуль у колонці — вимір.
func monthNeed(doc *state.Doc) int64 {
	if need, ok := doc.MonthNeed(); ok {
		return need.Minor()
	}
	return -1
}

// GoalYM — «через скільки місяців» документа (ForecastRow.GoalMonths:
// −1 вже, 0 ніколи) датою, яку можна порівнювати між днями: РРРРММ.
//
// Саме датою, а не числом місяців: «97 місяців» сьогодні й «98» місяць тому —
// це та сама мета, що нікуди не зсунулась.
func GoalYM(today domain.Date, months int) int64 {
	switch {
	case months < 0:
		return GoalReached
	case months == 0:
		return GoalNever
	}
	d := today.AddMonthsClamp(months)
	return int64(d.Year()*100 + int(d.Month()))
}

// withForecast дописує прогноз дати мети — з рядка «За фактом», цілком.
//
// Лише факт, без плану: плановий внесок виводиться з дедлайну, тож дата за
// планом дорівнює дедлайну за побудовою і рухатись не вміє. Немає мети,
// дедлайну чи темпу — немає й рядка, і колонки лишаються на −1.
func withForecast(sn Snapshot, doc *state.Doc) Snapshot {
	sn = noForecast(sn)
	if doc.Forecast == nil || doc.Forecast.GoalAmount.IsZero() {
		return sn
	}
	bp := func(pct float64) int64 { return int64(math.Round(pct * 100)) }
	for _, r := range doc.Forecast.Rows {
		if r.Key != "actual" {
			continue
		}
		sn.FCGoalYM = GoalYM(sn.Date, r.GoalMonths)
		sn.FCGoalUAH = doc.Forecast.GoalAmount.Minor()
		sn.FCPaceUAH = r.ContribMonthly.Minor()
		sn.FCDevalBP = bp(r.DevaluationPct)
		sn.FCGlideMonths = int64(math.Round(doc.Forecast.GlideYears * 12))
		for _, c := range r.ByCurrency {
			switch c.Currency {
			case money.UAH:
				sn.FCRateUAHBP, sn.FCTerminalBP = bp(c.RatePct), bp(c.RateTerminalPct)
			case money.USD:
				sn.FCRateUSDBP = bp(c.RatePct)
			case money.EUR:
				sn.FCRateEURBP = bp(c.RatePct)
			}
		}
	}
	return sn
}
