// Сертифікати фондів — рядки картки й зважена дохідність.
//
// П'ята фаза розбиття BuildState. Позиція фонду — сальдо журналу
// операцій; дивіденди беруться ПІСЛЯ податку, бо купон ОВДП від нього
// звільнений, а дивіденд фонду ні, і в спільну картку доходу вони можуть
// потрапити лише в одній мірі.
//
// Головне правило файлу: усі суми рядка — у ГРН-ЕКВІВАЛЕНТІ, усі до
// одної. Доти в гривні була лише MarketValue, а собівартість, дивіденди,
// податок і реалізоване лишались НАТИВНИМИ — в одному struct, за десять
// рядків одне від одного. UI форматує їх усі як гривню, «Портфель»
// рахує pnl = market_value − cost_basis, а doc.FundsCostUAH сумує їх у
// поле, назва якого закінчується на UAH. Для гривневого фонду це
// збігається й тому не помічалось; для будь-якого іншого — ні.
//
// Виняток один і навмисний: LastPrice лишається НАТИВНОЮ. Це ціна одного
// сертифіката, показується вона поруч із Currency («11.1366 ₴», «$1.02»),
// а помічник реінвесту будує з неї money у валюті фонду. Ціна за штуку й
// підсумок — різні за природою величини, і зводити їх до однієї одиниці
// означало б зламати обидва місця.
package engine

import (
	"cmp"
	"math"
	"slices"

	"github.com/ODDsama/oddinvest/internal/domain"
	"github.com/ODDsama/oddinvest/internal/fx"
	"github.com/ODDsama/oddinvest/internal/state"
	"github.com/ODDsama/oddinvest/internal/store"

	money "github.com/Rhymond/go-money"
)

// fundsPhase — усе, що фази нижче знають про фонди.
type fundsPhase struct {
	// Rows — рядки картки «Фонди», суми в грн-екв.
	Rows []state.FundPositionRow
	// TotalUAH — ринкова вартість усіх сертифікатів, грн-екв.
	TotalUAH float64
	// Accum / Dist — позиції фондів для симуляції, розкладені по валютах
	// сертифіката й у НАТИВНІЙ валюті: рукави рахують кожен у своїй, і
	// грн-еквівалент там був би подвійним переведенням.
	//
	// Кошики різні, бо різні ролі, а не різні суми.
	//
	// Разом вони замінили одну мапу вартостей, яка йшла в ЗАМКНЕНИЙ
	// капітал рукава поруч із номіналом ОВДП. Накопичувальний там не
	// додавав НІЧОГО: потоку немає за природою, замкнене не росте за
	// побудовою. Розподільний платив ОБЛІГАЦІЙНОЮ ставкою замість власної
	// дивідендної — і лише рік, бо далі закінчувалась оцінка календаря.
	Accum map[string][]domain.Accum
	Dist  map[string][]domain.Dist
	// YieldPct / YieldRealPct — зважена ринковою вартістю дохідність,
	// номінальна й реальна. Парою навмисно: одна без одної на екрані
	// читається як помилка, бо той самий інструмент показує різні числа.
	YieldPct     float64
	YieldRealPct float64
	// YieldWeight — ринкова вартість рядків, які в цю дохідність увійшли,
	// грн-екв. Вагою в зведеній по видах іде саме вона: фонд без жодної
	// ставки у зважування не потрапляє, і в знаменнику йому теж не місце.
	YieldWeight float64
	// Split — скільки у фондовому числі зароблено, а скільки обіцяно.
	// nil, коли всі фонди міряні однаково.
	Split *state.YieldSplit
	// Mix — той самий накопичувач, збережений цілим, щоб зведена по видах
	// узяла фонди ДВОМА доданками (заробленою й обіцяною половинами), а не
	// одним усередненим. Інакше портфельний розклад не міг би сказати, куди
	// віднести фонди, які самі змішані.
	Mix yieldMix
	// Basis — ЗВІДКИ це число: та сама основа, що в рядку фонду
	// («дивіденди + зміна ціни», «обіцяно фондом», «дивіденди після
	// податку»), або «різні основи», коли рядки міряні по-різному.
	//
	// Доти зведення основи не мало взагалі, і плитка зашивала її рядком —
	// тобто називала основу, якої в числі могло й не бути.
	Basis string
}

// fundWeight — внесок одного фонду в зведену дохідність.
//
// Номінальна й реальна тут ідуть ПАРОЮ з одного джерела. Тримати їх
// нарізно означає рано чи пізно зважити реальну з обіцянки поруч із
// номінальною з виміру — і отримати реальну, вищу за номінальну.
type fundWeight struct {
	MarketValue float64
	NominalPct  float64
	RealPct     float64
	Basis       string
	// Measured — це факт по прожитому, а не обіцянка фонду. Ставиться в
	// тій самій гілці, що й Basis, і саме тому не виводиться з нього
	// рядком: підпис писаний для людини й міняється разом із прозою.
	Measured bool
}

// fundOwnRatePct — ВЛАСНА ставка фонду, складна річна: обіцянка, якщо
// задана, інакше виміряна дивідендна.
//
// Одна функція на календар і на симуляцію навмисно. Календар оцінює
// найближчі виплати, симуляція жене той самий потік до горизонту, і два
// різні числа означали б, що сусідні картки говорять про різні фонди.
//
// Поправка тут одна — на ОДИНИЦЮ: фонд може називати дохідність простою
// середньорічною, а вся модель компаундить щомісяця. 25% простих за три
// роки це ×1.75, а не ×1.95.
func fundOwnRatePct(ref store.Fund, measured float64) float64 {
	if ref.ExpectedYieldBP <= 0 {
		return measured
	}
	return domain.CompoundFromSimple(
		float64(ref.ExpectedYieldBP)/100, int(ref.YieldSimpleYears))
}

// fundPayoutRatePct — ставка ВИПЛАТ фонду (розподільного й
// реінвестуючого): обіцянка — після податку, який фонд утримує з кожного
// дивіденду; виміряна — як є, бо DividendYieldNet уже нетто.
//
// Окремо від fundOwnRatePct, бо та описує ще й ЗРОСТАННЯ накопичувального
// фонду, де податок береться один раз на виході (Accum.TaxPct), а не з
// кожної виплати. Доти обіцяна ставка йшла у виплати брутто: календар,
// маршрут і кошик Dist показували дивіденди до податку, а «Що купити»
// (reinvest.go) — після, і сусідні екрани розходились на 14–23%.
func fundPayoutRatePct(ref store.Fund, measured float64) float64 {
	if ref.ExpectedYieldBP <= 0 {
		return measured
	}
	return domain.NetOfTax(fundOwnRatePct(ref, measured), float64(ref.IncomeTaxBP)/100, 0)
}

// fundPayouts — оцінені виплати фонду на months місяців уперед. Одна на
// календар (buildSchedule) і маршрут (routeIncome): вони беруть різні поля
// одного розколу, але котрі виплати взагалі будуть, вирішувати нарізно не можуть.
//
// Накопичувальний фонд не платить нічого — увесь його дохід сидить у ціні
// сертифіката й виходить назовні лише на закритті. Доти оцінка трималась
// виключно на домовленості «в accum-рядка payout_day лишають нулем». Варто
// комусь його проставити — і календар вигадав би щомісячні дивіденди фонду,
// який їх не платить.
//
// Після закриття платити нема кому: того дня фонд віддає все разом (needFund).
//
// Ставка — ВЛАСНА фондова, і береться вона тією самою функцією, що й кошик
// виплат у симуляції: обіцянка фонду, якщо задана, інакше виміряна дивідендна.
// Два різні числа на той самий потік означали б, що картка «найближчі виплати» і
// крива капіталу говорять про різні фонди.
func fundPayouts(src *sources, fp *domain.FundPosition, months int, today domain.Date) []domain.FundPayout {
	ref := src.fundRefs[fp.Fund]
	if ref.Kind == store.FundAccumulating {
		return nil
	}
	measured, _ := domain.DividendYieldNet(src.fundOps, fp, today)
	return slices.DeleteFunc(domain.FundDividendFlows(fp, fundPayoutRatePct(ref, measured), months, today,
		ref.Kind == store.FundReinvesting),
		func(f domain.FundPayout) bool { return fundClosed("", ref.CloseDate, f.Date) })
}

// inFundCurrency — обіцянка, дана в ЧУЖІЙ валюті, приведена до валюти
// сертифіката.
//
// Гривневий сертифікат, чия ціна йде за курсом НБУ, обіцяє у доларах.
// Така обіцянка вже РЕАЛЬНА: приріст ціни в гривні і є компенсацією
// знецінення. Тож гривнева вартість такого паперу росте на знецінення
// понад обіцянку — дзеркало RealYield, який ходить у зворотний бік.
//
// Застосовується ЛИШЕ до зростання, і це головне в цій функції. Виплати
// нею чіпати не можна: цінова частина доларової обіцянки сидить у ціні
// сертифіката, а не приходить готівкою. Перевести 9.5% USD у 17.2% UAH і
// назвати це дивідендами означало б пообіцяти на рахунок гроші, яких фонд
// не платить, — на живих даних виміряна дивідендна тієї самої позиції
// близько 8%, тобто поруч із самою обіцянкою, а не з переведеною.
func inFundCurrency(rate float64, expCur, fundCur string, deval float64) float64 {
	if rate <= 0 || expCur == "" || expCur == fundCur {
		return rate
	}
	if fundCur != money.UAH {
		// Обіцянка в одній чужій валюті, сертифікат в іншій. Курсу між
		// ними модель не тримає, і вигадувати його гірше, ніж лишити
		// ставку як є.
		return rate
	}
	return ((1+rate/100)*(1+deval/100) - 1) * 100
}

// fundCloseM — на якому місяці симуляції фонд закривається; 0 — не закривається.
//
// Закриття цього місяця — перший крок, як і купон цього місяця. І те, що вже
// минуло, теж: фонд, закритий раніше, а досі в позиціях, віддає гроші одразу, як
// прострочена виплата («Якщо зникне дохід»). Нуль означав би тут «не закриється
// ніколи», і такий фонд ріс чи платив би в прогнозі вічно.
func fundCloseM(closeDate string, today domain.Date) int {
	if closeDate == "" {
		return 0
	}
	d, err := domain.ParseDate(closeDate)
	if err != nil {
		return 0
	}
	return max(1, domain.MonthsBetween(today, d))
}

// buildFunds зводить позиції фондів у рядки картки.
//
// Окремої перевірки «а чи є взагалі операції» тут немає: порожній журнал
// дає порожній hold.Funds, і цикл просто не виконається.
func buildFunds(src *sources, hold domain.Holdings, rates fx.Rates,
	deval float64, today domain.Date) fundsPhase {
	out := fundsPhase{
		Accum: map[string][]domain.Accum{},
		Dist:  map[string][]domain.Dist{},
	}
	weights := make([]fundWeight, 0, len(hold.Funds))
	// Позиції зведені раз, у Holdings, і вже у сталому порядку за назвою —
	// сортувати тут більше нема чого.
	for i := range hold.Funds {
		fp := &hold.Funds[i].FundPosition
		mv := money.New(fp.MarketValue(), fp.Currency)
		mvUAH := float64(fp.MarketValue()) / 100
		if u, cerr := fx.ToUAH(mv, rates); cerr == nil {
			mvUAH = float64(u.Amount()) / 100
		}
		out.TotalUAH += mvUAH
		fcur := cmp.Or(fp.Currency, money.UAH)

		toUAH := func(minor int64) float64 {
			if u, cerr := fx.ToUAH(money.New(minor, fp.Currency), rates); cerr == nil {
				return domain.Round2(float64(u.Amount()) / 100)
			}
			return domain.Round2(float64(minor) / 100)
		}
		// Довідник і день виплати проставлені в Holdings, разом із потоками.
		ref := src.fundRefs[fp.Fund]
		y, _ := domain.DividendYieldNet(src.fundOps, fp, today)
		row := state.FundPositionRow{
			Fund: fp.Fund, Currency: fp.Currency, Qty: fp.Qty,
			CostBasis:     state.Major(toUAH(fp.CostBasis), money.UAH),
			LastPrice:     math.Round(float64(fp.LastPrice)) / 10000,
			LastPriceDate: string(fp.LastPriceDate),
			PriceMarked:   fp.PriceMarked,
			PriceStale:    fp.PriceStale(today),
			MarketValue:   state.Major(mvUAH, money.UAH),
			DividendsNet:  state.Major(toUAH(fp.DividendsGross-fp.DividendsTax), money.UAH),
			DividendsTax:  state.Major(toUAH(fp.DividendsTax), money.UAH),
			Realized:      state.Major(toUAH(fp.Realized), money.UAH),
			YieldNetPct:   y,
			Short:         fp.Short,
		}
		// Зростання самої ціни сертифіката — окремим полем, не в yield_basis.
		// Це «як спрацював фонд» незалежно від дат моїх купівель, тобто інше
		// питання, ніж повна дохідність нижче; воно й дозволяє звірити
		// обіцянку, а не замінити її. Порожньо, доки точок менше двох або
		// відрізок коротший за пів року.
		//
		// Список точок піднято в змінну: його читають два виміри підряд, і
		// друге злиття тих самих позначок з тими самими операціями було б
		// рівно тією ж роботою вдруге.
		pricePts := domain.FundPricePoints(src.fundPrices, src.fundOps, fp.Fund)
		if pr, ok := domain.FundPriceReturn(pricePts, today); ok {
			row.PriceReturnPct = pr
		}
		// А це — проста зміна за весь відрізок кривої, без ануалізації.
		// Потрібна саме тоді, коли попереднє мовчить: крива в UI малюється
		// вже з двох точок, і без підпису «за скільки днів» її вісь, що не
		// починається з нуля, читалася б як стрімке зростання.
		if pc, days, ok := domain.FundPriceChange(pricePts, today); ok {
			row.PriceChangePct = pc
			row.PriceChangeDays = days
		}
		// Дохідність позиції — ПОВНА: дивіденди разом зі зміною ціни.
		// Самі дивіденди поряд з облігацією нечесні, бо YTM ловить і
		// купон, і дисконт, тобто весь дохід паперу. Якщо історії ще
		// замало для ануалізації, відступаємо до дивідендної частини —
		// краще менше, ніж вигадані сотні відсотків із трьох днів.
		cur := cmp.Or(fp.Currency, money.UAH)
		if d, ok := domain.NextPayoutDate(int(ref.PayoutDay), today); ok && !fundClosed("", ref.CloseDate, d) {
			row.NextPayout = string(d)
		}
		// Строк фонду — у документ як є. Помічник реінвесту й таблиця
		// позицій читають документ, а не довідник, і без цих полів обидва
		// говорили про сертифікат як про безстроковий.
		row.Kind = ref.Kind
		row.CloseDate, row.BuyUntil = ref.CloseDate, ref.BuyUntil
		row.IncomeTaxPct = float64(ref.IncomeTaxBP) / 100
		// Обіцянка заповнюється ЗАВЖДИ, коли задана, — навіть якщо рядок
		// портфеля показує виміряну повну дохідність. Помічник реінвесту
		// бере саме її: там питання про майбутнє, і минулий приріст ціни
		// туди не годиться.
		//
		// І заповнюється вона СКЛАДНОЮ річною, хоч би як її назвав фонд.
		// Це не косметика: ExpectedPct стоїть поруч із YTM облігації в
		// одній таблиці, іде в помічник реінвесту й задає ставку росту в
		// проєкції — усюди як складна. Фонд же обіцяє «середньорічну
		// ПРОСТУ 25% за три роки», і це ×1.75, а не ×1.95. Переводимо
		// тут, один раз, щоб далі по застосунку їздила одна одиниця.
		//
		// Обіцянка «як її назвав фонд» лишається поруч окремими полями:
		// інакше людина бачила б у картці 20.5% там, де сама вписала 25,
		// і не мала б жодного способу зрозуміти, звідки взялась різниця.
		if ref.ExpectedYieldBP > 0 {
			simple := float64(ref.ExpectedYieldBP) / 100
			row.ExpectedPct = domain.Round2(domain.CompoundFromSimple(simple, int(ref.YieldSimpleYears)))
			row.ExpectedCurrency = ref.ExpectedYieldCur
			if ref.YieldSimpleYears > 0 {
				row.ExpectedSimplePct = simple
				row.ExpectedSimpleYears = int(ref.YieldSimpleYears)
			}
		}
		// Обидва види йдуть у власні кошики симуляції, і жоден більше не
		// потрапляє в замкнений капітал рукава.
		//
		// Ставка в обох випадках власна фондова, але валютна поправка —
		// лише в накопичувального. У нього обіцянка описує ЗРОСТАННЯ
		// вартості, і гривнева вартість доларової обіцянки справді росте
		// на знецінення. У розподільного та сама обіцянка описує
		// ВИПЛАТИ, а цінова частина доларової обіцянки сидить у ціні
		// сертифіката й готівкою не приходить.
		value := float64(fp.MarketValue()) / 100
		cost := float64(fp.CostBasis) / 100
		rate := fundOwnRatePct(ref, y)
		exitTax := float64(ref.ExitTaxBP) / 100
		// Закриття — в усіх трьох видів однакове: того місяця фонд віддає все разом,
		// з податком на дохід, і далі ні росте, ні платить (fundPayouts, needFund).
		closeM, closeTax := fundCloseM(ref.CloseDate, today), float64(ref.IncomeTaxBP)/100
		switch ref.Kind {
		case store.FundAccumulating:
			out.Accum[fcur] = append(out.Accum[fcur], domain.Accum{
				Value0:  value,
				Cost0:   cost,
				RatePct: inFundCurrency(rate, ref.ExpectedYieldCur, fcur, deval),
				CloseM:  closeM,
				TaxPct:  closeTax,
				// Дострокова ставка — окреме число: дожити до закриття й
				// вийти раніше це різні події з різними податками.
				ExitTaxPct: exitTax,
			})
		case store.FundReinvesting:
			// Фонд, що докуповує сам, у симуляції РОСТЕ, а не платить, — тож
			// йому місце в кошику Accum, хоч він і розподільний за природою.
			// Dist означає «капітал, що не росте й платить власною ставкою»
			// (dist.go), тобто рівно навпаки.
			//
			// Росте він докупленим за виплату, з якої податок уже взято
			// (Accum.Rebuys), тож при закритті чи продажу оподатковується лише
			// подорожчання, що набігло до сьогодні.
			//
			// inFundCurrency НЕ ЗАСТОСОВУЄТЬСЯ, і це найлегша помилка в
			// усій гілці, бо сусідня accum-гілка його застосовує. Поправка
			// існує для обіцянки, яка описує ЗРОСТАННЯ ціни; обіцянка цього
			// фонду описує ВИПЛАТИ — вони просто негайно вертаються в папір.
			// Перевести 9.5% USD у 17.2% UAH тут означало б пообіцяти
			// подорожчання, якого фонд не обіцяв.
			//
			// Ставка — ВИПЛАТ, після податку з кожного дивіденду: реінвестує
			// фонд уже утримане (fundPayoutRatePct).
			out.Accum[fcur] = append(out.Accum[fcur], domain.Accum{
				Value0: value, Cost0: cost, RatePct: fundPayoutRatePct(ref, y), Rebuys: true,
				CloseM: closeM, TaxPct: closeTax, ExitTaxPct: exitTax,
			})
		default:
			out.Dist[fcur] = append(out.Dist[fcur], domain.Dist{
				Value: value, Cost: cost, RatePct: fundPayoutRatePct(ref, y),
				CloseM: closeM, TaxPct: closeTax, ExitTaxPct: exitTax,
			})
		}
		// nominalPct — НОМІНАЛЬНИЙ ДВІЙНИК RealPct: те саме число до
		// поправки на знецінення, з того самого джерела.
		//
		// Тримається поруч навмисно. Доти зведення брало номінальну окремо
		// (TotalPct зі спадом на YieldNetPct), і в гілці «обіцяно фондом»
		// це давало пару з РІЗНИХ джерел: реальна з доларової обіцянки
		// (9.5%), номінальна з виміряних гривневих дивідендів (2.77%).
		// Плитка ставила їх поруч як «реальна / номінальна», хоч друге не
		// є першим до поправки, і виходило неможливе — реальна ВИЩА за
		// номінальну.
		var nominalPct float64
		measured := false
		if tot, ok := domain.FundTotalReturn(src.fundOps, src.fundPrices, fp.Fund, today); ok {
			measured = true
			row.TotalPct = tot
			row.RealPct = domain.Round2(RealYield(tot/100, cur, deval) * 100)
			row.YieldBasis = "дивіденди + зміна ціни"
			nominalPct = tot
		} else if ref.ExpectedYieldBP > 0 {
			// Обіцянка фонду — між виміряною повною і самою дивідендною.
			// Доти, доки повної немає, дивідендна частина в парі з
			// гривневим знеціненням давала число, яке вводить в оману:
			// фонд, що обіцяє 9.5% у доларі, показувався як −2.9%
			// реальних, бо приросту ціни ще не видно, а штраф уже
			// відняли. Обіцянка ближча до правди — але це саме обіцянка,
			// і yield_basis каже про це вголос.
			//
			// Валюта береться з ОБІЦЯНКИ, а не з сертифіката: 9.5% у
			// доларі вже є реальною дохідністю, і гривневий штраф до неї
			// застосовувати не можна — приріст ціни в гривні і є тією
			// компенсацією знецінення.
			expCur := cmp.Or(ref.ExpectedYieldCur, cur)
			// Обіцянка береться з РЯДКА, а не заново з довідника, і це не
			// економія рядка. У довіднику вона лежить так, як її назвав
			// фонд, — а назвати він міг простою середньорічною. Порахувати
			// реальну з сирих 25%, поки номінальна в тому ж рядку вже
			// 20.5% складних, означає поставити поруч дві величини з
			// однією назвою й різними одиницями. Рівно те, від чого
			// стереже коментар нижче про пару.
			exp := row.ExpectedPct
			row.RealPct = domain.Round2(RealYield(exp/100, expCur, deval) * 100)
			row.YieldBasis = "обіцяно фондом"
			// Номінальна тут — сама обіцянка, ЯК ВОНА ЗАДАНА, без переводу
			// в гривню. Це та сама угода, що й для валютних ОВДП: доларовий
			// папір під 4% показує 4% і номінальних, і реальних, бо ставка
			// котирується у своїй валюті, а не в гривневому еквіваленті.
			// Пара знову стає парою, і real <= nominal тримається за
			// побудовою.
			nominalPct = exp
		} else if y > 0 {
			// Виміряна дивідендна — теж ФАКТ: фонд ці гроші справді
			// заплатив. Обіцянкою є лише гілка вище.
			measured = true
			row.RealPct = domain.Round2(RealYield(y/100, cur, deval) * 100)
			row.YieldBasis = "дивіденди після податку"
			nominalPct = y
		}
		out.Rows = append(out.Rows, row)
		weights = append(weights, fundWeight{
			MarketValue: row.MarketValue.Major(), NominalPct: nominalPct,
			RealPct: row.RealPct, Basis: row.YieldBasis, Measured: measured,
		})
	}

	// Дивідендний потік фондів сюди НЕ додається окремо: його оцінка
	// стоїть у cashflow, тож у couponSum вона вже прийшла, і друге
	// додавання рахувало б той самий потік двічі.
	//
	// Дохідність фондів — зважена ринковою вартістю: більший фонд має
	// важити більше, ніж дрібний із гучним відсотком.
	// Зважування й поділ на зароблене/обіцяне робить спільний yieldMix
	// (state_bonds.go): правило «нуль не потрапляє у ваги» й правило «різні
	// основи» однакові для фондів, НПФ і зведеної по видах, і три копії
	// розійшлись би на першій правці.
	var mix yieldMix
	for _, k := range weights {
		mix.add(k.NominalPct, k.RealPct, k.MarketValue, k.Measured, k.Basis)
	}
	out.YieldPct, out.YieldRealPct, out.YieldWeight, out.Basis = mix.result()
	out.Split = mix.split()
	out.Mix = mix
	return out
}
