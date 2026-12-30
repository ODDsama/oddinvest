package state

import (
	"encoding/json"
	"os"
	"testing"
	"time"

	money "github.com/Rhymond/go-money"

	"github.com/ODDsama/oddinvest/internal/domain"
	"github.com/ODDsama/oddinvest/internal/fx"
)

// sampleDoc — документ у тому вигляді, у якому його заповнює будівник:
// прямі поля кладуться в Doc, похідні добудовує Derive.
//
// Доти тут був один літерал Input на пʼятдесят полів, і він працював ще й
// як чек-лист: видно було, що подано все. Тепер прямі поля й входи
// похідних розділені, і саме це розділення й перевіряється.
//
// ІНВАРІАНТ, який дорожчий за все інше в цьому файлі: тут мусить бути
// КОЖНЕ поле, яке читає інтеграція Home Assistant.
//
// Причина механічна. З цього документа генерується contract/fixtures/
// basic.json, і ця фікстура — ЄДИНЕ, проти чого тестується репозиторій
// ha-oddinvest: його pytest бачить лише її. Поле, якого тут немає,
// приїжджає в парсер інтеграції неперевіреним — не «перевіреним слабко»,
// а взагалі. Тож коли в HA додається читання нового поля, першим кроком
// воно додається сюди.
func sampleDoc(t *testing.T) (*Doc, DeriveInput) {
	t.Helper()
	monthDep := money.New(450_000, money.UAH)
	monthTarget := money.New(500_000, money.UAH)
	settings := func() *SettingsDoc {
		tgt, u := 5000.0, 50.0
		// Витрати й ціль резерву задані, щоб deriveReserve добудував
		// картку цілком: без них він віддає саму лише суму, і поля
		// months/target_uah/gap_uah у фікстурі не зʼявились би.
		exp, months := 30_000.0, 3.0
		// Ціль НПФ — щоб фікстура показувала її заповненою.
		npfTgt := 10.0
		// Голова подушки й стеля строку — щоб драбина доступу зʼявилась у
		// фікстурі заповненою. Без них deriveReserveLadder віддає профіль
		// без вимоги до голови, і половина полів лишилась би нулями.
		liquidM, maxTerm := 1.0, 6.0
		return &SettingsDoc{
			MonthlyTargetUAH: &tgt, USDTargetSharePct: &u,
			// Витрати ТРЬОМА полями, бо їх у документі три: введена сума,
			// її валюта і виведене гривневе число. Тут вони збігаються —
			// пакет state курсів не має й перекласти нічого не може
			// (переклад робить settings.ResolveUAH у будівнику), — але
			// фікстура мусить показати кожне поле заповненим: саме проти
			// неї тестується інтеграція.
			MonthlyExpenses: &exp, MonthlyExpensesCurrency: "UAH",
			MonthlyExpensesUAH: &exp, ReserveTargetMonths: &months,
			ReserveLiquidMonths:  &liquidM,
			ReserveMaxTermMonths: &maxTerm,
			TargetNPFPct:         &npfTgt,
			// Публічна адреса: інтеграція читає її з документа, тож у
			// фікстурі вона мусить бути заповнена (шапка функції).
			PublicURL: "https://oddinvest.example.com",
		}
	}()
	doc := &Doc{
		MonthInvestedUAH:  Of(money.New(450_000, money.UAH)),
		MonthDepositedUAH: Of(monthDep),
		// Усе внесене — в інструменти: month_progress_pct міряється саме від нього.
		MonthContributedUAH: Of(monthDep),
		MonthTargetUAH:      Of(monthTarget),
		// Плану доходу немає, тож «треба» й «бракує» — те саме число.
		Forecast: &Forecast{Date: "2030-01-01", Months: 41, GoalAmount: Major(1_000_000, money.UAH),
			ContribPlan: Of(monthTarget), Rows: []ForecastRow{{Key: "realistic", Label: "Реалістично",
				Amount: Major(1_000_000, money.UAH), RequiredMonthly: Of(monthTarget),
				RequiredTotalMonthly: Of(monthTarget), ContribMonthly: Of(monthTarget), RatePct: 15, DevaluationPct: 6}}},
		UninvestedUAH: Of(money.New(0, money.UAH)),
		Settings:      settings,
		XIRRPct:       map[string]float64{"UAH": 16.51, "USD": 3.22},
		// Гривня має і річну ставку, і результат за фактом; долар —
		// лише факт, бо його гроші ще молодші за поріг. Саме ця пара і є
		// суть контракту: realized є завжди, xirr — не завжди.
		Realized: map[string]RealizedRow{
			"UAH": {Gain: Major(1240.55, money.UAH), GainPct: 3.31, MoneyDays: 74.2, MinDays: 30},
			"USD": {Gain: Major(-12.40, money.USD), GainPct: -0.62, MoneyDays: 18.5, MinDays: 30},
		},
		// Дві валюти, щоб у фікстурі було видно, що строки не змішуються
		// в одну криву: 16% гривні й 3% долара — це різні шкали.
		//
		// VsPortfolioPP тут проставлено руками: різницю рахує buildMarket
		// в internal/api, а цей пакет її лише несе. Знаки різні навмисно —
		// ринок буває і вищим за портфель, і нижчим, і споживач мусить
		// побачити обидва випадки, а не лише приємний.
		MarketYield: []MarketYieldRow{
			{Currency: "UAH", Bucket: "1.5y", Pct: 15.65, Date: "2026-07-14",
				ISIN: "UA4000239040", VsPortfolioPP: 0.72},
			{Currency: "USD", Bucket: "2y", Pct: 3.15, Date: "2026-05-05",
				ISIN: "UA4000239032", VsPortfolioPP: -0.4},
		},
		// Валютне вікно. Три рядки на одну валюту, бо саме так їх бачить
		// споживач, і саме на трьох видно те, заради чого вікон три:
		// перцентиль за рік і за десять різний, і різниця змістовна.
		//
		// VsMedianNative тут теж проставлено руками (як VsPortfolioPP
		// вище): різницю рахує buildFXWindow в internal/api. Знак
		// відʼємний — «сьогодні дорожче за звичне», тобто той випадок,
		// заради якого поле й існує; у рядку без валютної цілі його немає
		// зовсім, і третій рядок показує саме це.
		FXWindow: []FXWindowRow{
			{Currency: "USD", Years: 1, Points: 12, Percentile: 91.67,
				NowRate: 44.1234, MedianRate: 43.2, MinRate: 41.8, MaxRate: 44.5,
				VsMedianNative: Major(-42.19, "USD")},
			{Currency: "USD", Years: 3, Points: 36, Percentile: 78.5,
				NowRate: 44.1234, MedianRate: 40.15, MinRate: 36.57, MaxRate: 44.5,
				VsMedianNative: Major(-178.4, "USD")},
			{Currency: "USD", Years: 10, Points: 120, Percentile: 96.25,
				NowRate: 44.1234, MedianRate: 27.9, MinRate: 24.6, MaxRate: 44.5},
		},
		// Нижче — поля, які читає інтеграція. Числа тут не мусять бути
		// звʼязними з портфелем вище (Derive їх не рахує й не звіряє), але
		// мусять бути НЕНУЛЬОВИМИ: нуль у фікстурі не відрізнити від
		// відсутнього поля, і тест «старий сервіс не надсилає» на тому боці
		// перестав би щось означати.
		ReserveUAH: Major(60_000, money.UAH),
		// GoalsUAH — сума під цілями. Мусить збігатися з in.Goals нижче й з
		// Capital.GoalsUAH: фікстура, у якій ці три числа розходяться,
		// описувала б неможливий портфель.
		GoalsUAH: Major(30_000, money.UAH),
		// НПФ. npf_uah читає інтеграція (він іде в атрибути капіталу й у
		// резервну суму capital()), npf_contrib_due — новий binary_sensor,
		// тож обидва мусять бути тут і обидва ненульовими. Для bool це
		// означає саме true: false у фікстурі не відрізнити від
		// відсутнього поля.
		NPFUAH:        Major(45_000, money.UAH),
		NPFCostUAH:    Major(40_000, money.UAH),
		NPFContribDue: true,
		NPF: []NPFPositionRow{{
			Name: "Дивокрай", Currency: money.UAH,
			Units: 12_960.55, Nav: 3.472156, NavDate: "2026-06-30",
			CostUAH: Major(40_000, money.UAH), ValueUAH: Major(45_000, money.UAH), GainUAH: Major(5_000, money.UAH),
			// Обидві дохідності заповнені разом навмисно: пара «обіцяли /
			// фактично» і є головним, що показує картка, а yield_basis каже,
			// котре з двох потрапило в real_pct.
			NavReturnPct: 12.40, ExpectedPct: 15, RealPct: 4.85,
			YieldBasis: "зростання ЧВОПА",
			AccessDate: "2051-04-01", ContribDay: 5, ContribDue: true,
			Administrator: "ЦПО",
		}},
		IncomeMonthlyNow:    Major(1_240.50, money.UAH),
		AccruedUAH:          Major(812.33, money.UAH),
		PortfolioYieldPct:   14.93,
		FundsYieldPct:       11.20,
		BlendedYieldPct:     14.10,
		BlendedYieldRealPct: 6.85,
		// Три види з чотирьох: НПФ у фікстурі навмисно немає ключа —
		// саме так документ і виглядає, коли виду в портфелі нема.
		KindYieldRealPct: map[string]float64{
			"bonds": 7.10, "funds": 5.62, "deposits": 5.50,
		},
		// Дві задачі з різних ярусів: споживач фікстури мусить побачити і
		// те, що черга впорядкована (now перед watch), і те, що kind буває
		// порожнім — задача про довідник НБУ не про інструмент.
		Tasks: []Task{
			{
				ID: "reserve-fill", Sev: "now", Rank: 10, Kind: "reserve",
				Title:     "Спершу поповнити резерв — 12 400,00 ₴",
				Why:       "Стеля, яку ти сам поставив: до цілі ще 47 600,00 ₴, решта грошей лишається на папери.",
				Action:    "fill-reserve",
				AmountUAH: Major(12_400, money.UAH),
			},
			{
				ID: "nbu", Sev: "watch", Rank: 20,
				Title: "Довідник НБУ не оновлювався 5 днів",
				Why:   "Ставки й графіки виплат можуть бути несвіжі.",
			},
		},
		NBURefreshedAt: "2026-07-15T06:10:00Z",
		Liquidity: &Liquidity{
			// «Під рукою» — готівка подушки ПЛЮС цілі (schema 4: рахунків
			// застосунок не веде).
			AvailableNowUAH: Major(90_000, money.UAH),
			In30UAH:         Major(94_137.50, money.UAH), In90UAH: Major(98_275, money.UAH),
			ReserveUAH: Major(60_000, money.UAH), GoalsUAH: Major(30_000, money.UAH),
			LockedUAH: Major(120_000, money.UAH), UnlockDate: "2027-03-17",
			// Зламне — ОКРЕМО від замкненого, і навмисно не нуль: це різні
			// твердження, а не відтінки одного, і фікстура мусить показати
			// обидва. 40 000 у відкличному вкладі — тіло повернуть, відсотки
			// згорять; 120 000 замкнено намертво.
			BreakableUAH: Major(40_000, money.UAH),
			// Замкнене в НПФ — частина LockedUAH, а не додаток до нього, і
			// саме тому менша за нього: 120 000 замкнено всього, з них
			// 45 000 у пенсійному, решта у вкладі. Рівність двох чисел
			// приховала б підполе, а сума понад LockedUAH описувала б
			// неможливий портфель.
			LockedNPFUAH: Major(45_000, money.UAH),
			// Подушка всередині замкненого й зламного — такі самі підполя, і
			// теж не нулі: 20 000 із 75 000 вкладених намертво та 10 000 із
			// 40 000 відкличних належать подушці, а не портфелю.
			LockedReserveUAH: Major(20_000, money.UAH), BreakableReserveUAH: Major(10_000, money.UAH),
		},
		Independence: &Independence{
			TargetUAH: Major(30_000, money.UAH), IncomeNowUAH: Major(1_240.50, money.UAH), TargetFrom: "expenses",
			PlanMonths: 214, PlanDate: "2044-05-15",
			ActualMonths: 262, ActualDate: "2048-05-15",
		},
		// Два рядки з різними вимірами й лише ОДИН із перевищенням:
		// споживачеві треба вміти відрізнити «ліміт заданий і дотриманий»
		// від «перевищено», а з однорідного переліку це не видно.
		Concentration: []ConcentrationRow{
			{Dimension: "isin", Key: "UA4000230114", AmountUAH: Major(88_246.80, money.UAH),
				SharePct: 34.2, LimitPct: 25, OverUAH: Major(23_746.80, money.UAH),
				Label: "валютні військові"},
			{Dimension: "year", Key: "2027", AmountUAH: Major(138_246.80, money.UAH),
				SharePct: 100, LimitPct: 100},
		},
		// Дельта за 30 днів: знімок місячної давнини є, капітал виріс на
		// 5 000, з яких 4 500 — власний внесок місяця (monthDep нижче).
		// Обидва числа поруч навмисно: саме їх пара й є контрактом.
		CapitalDelta30: &CapitalDelta{
			FromDate: "2026-06-15", FromUAH: Major(268_246.80, money.UAH),
			DeltaUAH: Major(5_000, money.UAH), DeltaPct: 1.86, ContribUAH: Major(4_500, money.UAH),
		},
		// Борг: одна картка зі звіркою. Доти фікстура боргу не мала
		// взагалі, тобто інтеграція HA не бачила блоку debt у жодному
		// тесті. Числа узгоджені між собою: борг 17 000 при ліміті
		// 200 000 — 8,5 %; принести до дати 15 400, мінімум 510; вільно
		// відʼємне рівно на суму виписки — картка в мінусі. Чистий капітал
		// — капітал мінус увесь борг картки, включно з пільговим: 273 246.80
		// − 17 000 (у DeriveInput нижче капітал саме такий).
		NetWorthUAH: Major(256_246.80, money.UAH),
		Debt: &DebtPlan{
			TotalUAH: Major(5_000, money.UAH), TopRatePct: 60, TopName: "Моя кредитка",
			DueThisMonthUAH: Major(510, money.UAH), FillMonthUAH: Major(2_000, money.UAH), FillNowUAH: Major(2_000, money.UAH),
			CardsWatched: 1,
			Cards: []DebtCard{{
				Name: "Моя кредитка", Known: true,
				MarkDate: "2026-07-10", MarkAgeDays: 5,
				DueDate: "2026-07-30", DaysToDue: 15,
				BringByDueUAH: Major(15_400, money.UAH), MinDueUAH: Major(510, money.UAH), FreeUAH: Major(-15_400, money.UAH),
				DebtUAH: Major(17_000, money.UAH), UsedPct: 8.5, ExitBy: "2027-05-11",
			}},
		},
	}
	in := DeriveInput{
		Now: time.Date(2026, 7, 15, 10, 0, 0, 0, time.UTC),
		Positions: []domain.Position{
			{ISIN: "UA4000227748", Currency: "UAH", Qty: 50,
				Invested: money.New(4_950_000, money.UAH), Nominal: money.New(5_000_000, money.UAH),
				Maturity: "2027-03-17"},
			{ISIN: "UA4000230114", Currency: "USD", Qty: 2,
				Invested: money.New(199_000, money.USD), Nominal: money.New(200_000, money.USD),
				Maturity: "2027-09-17"},
		},
		// Перший рядок — ВКЛАД, і він тут не для повноти переліку.
		//
		// Вклад ходить у розкладі під синтетичним ключем "deposit:<id>", і
		// саме він може опинитися найближчою виплатою. Доти схема вимагала
		// від next_payment.isin патерн UA[0-9A-Z]{10}, тобто документ у
		// цьому випадку не проходив власної схеми — і жодна фікстура цього
		// не показувала, бо вкладів у них не було. Тепер показує.
		//
		// Заразом це єдине місце, де в фікстурі непорожній label.
		Cashflow: []domain.CashflowItem{
			{Date: "2026-07-18", ISIN: "deposit:1", Type: domain.PayCoupon, Amount: money.New(30_000, money.UAH)},
			{Date: "2026-07-20", ISIN: "UA4000227748", Type: domain.PayCoupon, Amount: money.New(413_750, money.UAH)},
			{Date: "2026-09-16", ISIN: "UA4000227748", Type: domain.PayCoupon, Amount: money.New(413_750, money.UAH)},
			{Date: "2027-03-17", ISIN: "UA4000227748", Type: domain.PayRedemption, Amount: money.New(5_000_000, money.UAH)},
		},
		Ladder: []domain.LadderEntry{
			{Year: 2027, Currency: "UAH", Nominal: 5_000_000},
			{Year: 2027, Currency: "USD", Nominal: 200_000},
		},
		Rates: fx.Rates{"USD": 441234},
		// Capital подається ГОТОВИМ, як і в живому будівнику: цей пакет
		// його більше не збирає. Числа мусять відповідати Positions вище —
		// 50 000 ₴ номіналу гривневих плюс $2 000 × 44.1234 = 88 246.80 ₴.
		//
		// Резерв тут ОБОВʼЯЗКОВО той самий, що й doc.ReserveUAH: капітал за
		// визначенням містить його (див. Capital.TotalUAH), і фікстура, у
		// якій резерв є, а в капіталі його немає, описувала б неможливий
		// портфель. ReserveByCur порожній — матрац гривневий, валютної
		// експозиції не додає.
		// НПФ тут ОБОВʼЯЗКОВО той самий, що й doc.NPFUAH, і з тієї ж
		// причини, що резерв: капітал за визначенням його містить
		// (Capital.TotalUAH). NPFByCur гривневий, тобто валютної експозиції
		// не додає — але сам по собі НПФ у чисельник часток входить, на
		// відміну від сертифікатів.
		Capital: Capital{
			BondsUAH:   Major(50_000+88_246.80, money.UAH),
			ReserveUAH: Major(60_000, money.UAH),
			GoalsUAH:   Major(30_000, money.UAH),
			NPFUAH:     Major(45_000, money.UAH),
			BondsByCur: map[string]Money{money.USD: Major(88_246.80, money.USD)},
			// Цілі гривневі, як і резерв: валютної експозиції не додають.
			GoalsByCur: map[string]Money{money.UAH: Major(30_000, money.UAH)},
		},
		// Драбина доступу. ReserveLiquidUAH тут МЕНШИЙ за doc.ReserveUAH
		// навмисно: різниця й є резервний вклад, і фікстура, у якій вони
		// рівні, показувала б подушку без драбини — тобто саме той стан,
		// який ці поля й додані розрізняти.
		ReserveLiquidUAH: Major(35_000, money.UAH),
		ReserveDeposits: []ReserveDeposit{
			// Відкличний: у профілі він дає РОЗМІН, а не діру, і без нього
			// reachable_uah у фікстурі дорівнював би available_uah скрізь —
			// тобто друге число ніколи не перевірялось би.
			{Months: 2, AmountUAH: Major(25_000, money.UAH), Revocable: true, EarnsUAH: 3_000},
		},
		// Ціль накопичення — доларова з гривневими рухами й дедлайном.
		//
		// Саме ця комбінація заповнює картку цілком: fx_mixed, розрив у двох
		// одиницях, потрібний темп, фактичний темп і прогноз. Гривнева ціль
		// без дати лишила б порожньою більшість полів, а нуль у фікстурі не
		// відрізнити від відсутнього поля — той самий довід, що вгорі.
		//
		// Суми подаються ГОТОВИМИ в обох одиницях: цей пакет курсів не має
		// (переклад робить state_goals.go у будівнику), і $680 тут — це
		// 30 000 ₴ за курсом фікстури 44.1234.
		Goals: []GoalInput{{
			ID: 1, Name: "Авто", Currency: money.USD,
			TargetNative: Major(20_000, money.USD), TargetUAH: Major(882_468, money.USD),
			CollectedNative: Major(679.93, money.USD), CollectedUAH: Major(30_000, money.USD),
			ByCurrency: map[string]Money{money.UAH: Major(30_000, money.UAH)},
			Places:     map[string]Money{"готівка": Major(30_000, money.USD)},
			LastMove:   "2026-07-10", DueDate: "2027-05-01",
			ActualNative: Major(113.32, money.USD), ActualUAH: Major(5_000, money.USD),
		}},
		TopN: 5,
	}
	return doc, in
}

func TestDerive(t *testing.T) {
	doc, in := sampleDoc(t)
	if err := Derive(doc, in); err != nil {
		t.Fatal(err)
	}
	if doc.Schema != 4 {
		t.Errorf("schema = %d", doc.Schema)
	}
	if doc.Currency != "UAH" {
		t.Errorf("будівник кладе книжкову валюту, а не %q", doc.Currency)
	}
	// invested: 49500 грн + $1990×44.1234 = 49500 + 87805.57 (банківське) = 137305.57
	if doc.InvestedUAH.Major() != 137305.57 {
		t.Errorf("invested_uah = %v", doc.InvestedUAH.Major())
	}
	// Найближча виплата — відсотки ВКЛАДУ, і разом із нею перевіряється
	// підпис: голий "deposit:1" на екрані показувати не можна, тож правило
	// живе в документі, а не в трьох клієнтах.
	if doc.NextPayment == nil || doc.NextPayment.Date != "2026-07-18" ||
		doc.NextPayment.Type != "coupon" || doc.NextPayment.ISIN != "deposit:1" {
		t.Errorf("next_payment: %+v", doc.NextPayment)
	}
	if doc.NextPayment != nil && doc.NextPayment.Label != "вклад" {
		t.Errorf("виплата вкладу без підпису: %+v", doc.NextPayment)
	}
	// В облігації підпис порожній навмисно: її ISIN і є назвою.
	if doc.Calendar[1].ISIN != "UA4000227748" || doc.Calendar[1].Label != "" {
		t.Errorf("облігація дістала зайвий підпис: %+v", doc.Calendar[1])
	}
	// 4 500 в інструменти з потрібних 5 000.
	if doc.MonthProgressPct != 90 {
		t.Errorf("progress = %d", doc.MonthProgressPct)
	}
	if doc.MonthDepositedUAH.Major() != 4500 {
		t.Errorf("month_deposited = %v", doc.MonthDepositedUAH.Major())
	}
	// 4137.50 купона + 300.00 відсотків вкладу: у «надходженнях місяця»
	// вклад рахується нарівні з папером.
	if doc.MonthIncomingUAH.Major() != 4437.50 {
		t.Errorf("month_incoming = %v", doc.MonthIncomingUAH.Major())
	}
	if len(doc.Ladder) != 1 || doc.Ladder[0].UAH.Major() != 50000 || doc.Ladder[0].USD.Major() != 2000 {
		t.Errorf("ladder: %+v", doc.Ladder)
	}
	// $2 000 × 44.1234 = 88 246.80 ₴ від капіталу 273 246.80 ₴ (номінал
	// 138 246.80 + резерв 60 000 + цілі 30 000 + НПФ 45 000) — тобто ~32.3%.
	// Резерв, цілі й НПФ стоять у ЗНАМЕННИКУ, хоч усі троє гривневі: вони
	// частина капіталу, і саме тому поповнення матраца, відкладання на авто
	// чи внесок у пенсійний зменшують валютну частку, нічого не продаючи.
	//
	// Число переїжджало двічі, і обидва рази не регресією, а тим, заради
	// чого сутність і заводили: з ~44.5% на ~36.3%, коли в капітал увійшов
	// НПФ, і звідти на ~32.3%, коли ввійшли цілі накопичення. Доти будь-яка
	// частка при наявних цілях була завищеною.
	if doc.USDSharePct < 32 || doc.USDSharePct > 33 {
		t.Errorf("usd_share_pct = %v", doc.USDSharePct)
	}
	if len(doc.Calendar) != 4 || doc.Calendar[3].Type != "redemption" {
		t.Errorf("calendar: %+v", doc.Calendar)
	}
	if doc.Settings == nil || *doc.Settings.MonthlyTargetUAH != 5000 {
		t.Errorf("settings: %+v", doc.Settings)
	}
	if doc.XIRRPct["UAH"] != 16.51 {
		t.Errorf("xirr: %+v", doc.XIRRPct)
	}
	// Долар без XIRR, але з результатом: контракт обіцяє саме це.
	if _, ok := doc.XIRRPct["EUR"]; ok {
		t.Errorf("xirr: євро взялось нізвідки: %+v", doc.XIRRPct)
	}
	if r := doc.Realized["USD"]; r.MoneyDays != 18.5 || r.MinDays != 30 {
		t.Errorf("realized[USD]: %+v", r)
	}
}

// Прогрес місяця — внесене в інструменти проти «Треба», і нуля немає там, де
// докоряти нема за що: по ньому Home Assistant сповіщає про провалений місяць.
func TestMonthProgress(t *testing.T) {
	uah := func(v float64) Money { return Major(v, money.UAH) }
	// doc — на мету треба 10 000: з них план дає toGoal, решти бракує.
	doc := func(contributed, toGoal float64, plan *MonthPlan) *Doc {
		return &Doc{MonthContributedUAH: uah(contributed), MonthDepositedUAH: uah(contributed + 9_000),
			MonthTargetUAH: uah(10_000 - toGoal), MonthPlan: plan,
			Forecast: &Forecast{GoalAmount: uah(1_000_000), Rows: []ForecastRow{
				{Key: "optimistic", RequiredTotalMonthly: uah(1)},
				{Key: "realistic", RequiredTotalMonthly: uah(10_000)}}}}
	}
	collected := doc(0, 10_000, &MonthPlan{PlanUAH: uah(15_000), CoveredPct: 10})
	collected.Forecast.Rows[1].RequiredTotalMonthly = Money{}
	noDeadline := doc(0, 0, nil)
	noDeadline.Forecast = nil

	for name, c := range map[string]struct {
		doc  *Doc
		want int
	}{
		"відкладене в резерв не рахується":        {doc(2_500, 0, nil), 25},
		"нестачу понад план закрито, а треба ні":  {doc(6_000, 5_000, &MonthPlan{PlanUAH: uah(5_000), CoveredPct: 300}), 60},
		"без копійки — ще не сто":                 {doc(9_999.99, 0, nil), 99},
		"більше, ніж треба":                       {doc(12_000, 0, nil), 120},
		"погашення без покупок":                   {doc(-4_000, 0, nil), 0},
		"мети немає":                              {noDeadline, 100},
		"мета збереться й так":                    {collected, 100},
		"план виводить, місяць закрито за планом": {doc(6_000, 10_000, &MonthPlan{PlanUAH: uah(15_000), CoveredPct: 101.5}), 100},
		"план виводить, а внесено пів плану":      {doc(3_000, 10_000, &MonthPlan{PlanUAH: uah(24_000), CoveredPct: 50}), 50},
		"план виводить, а місяця в ньому немає":   {doc(0, 10_000, &MonthPlan{}), 100},
	} {
		if err := Derive(c.doc, DeriveInput{Now: time.Date(2026, 7, 15, 10, 0, 0, 0, time.UTC)}); err != nil {
			t.Fatal(err)
		}
		if c.doc.MonthProgressPct != c.want {
			t.Errorf("%s: %d%%, чекали %d%%", name, c.doc.MonthProgressPct, c.want)
		}
	}
}

// TestDeriveNextPaymentSkipsPast — «найближча виплата» не може бути
// вчорашньою.
//
// Сьогодні цю перевірку не видно ні в golden, ні у фікстурі: будівник
// складає календар уже відфільтрованим від сьогоднішнього дня, тож
// минулих виплат у ньому не буває, і мутація «прибрати фільтр» нічого не
// ламає. Тобто вона захисна, а не жива.
//
// Прибирати її через це не варто: Derive — публічна межа пакета, і
// нізвідки не випливає, що календар завжди прийде обрізаним. Але
// незакрита захисна перевірка нічим не краща за її відсутність, тож
// перевіряємо прямо — подаємо календар із минулим у ньому.
func TestDeriveNextPaymentSkipsPast(t *testing.T) {
	now := time.Date(2026, 7, 15, 10, 0, 0, 0, time.UTC)
	doc := &Doc{}
	err := Derive(doc, DeriveInput{
		Now: now,
		Cashflow: []domain.CashflowItem{
			{Date: "2026-06-01", ISIN: "UA1", Type: domain.PayCoupon, Amount: money.New(100_00, money.UAH)},
			{Date: "2026-08-01", ISIN: "UA2", Type: domain.PayCoupon, Amount: money.New(200_00, money.UAH)},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if doc.NextPayment == nil {
		t.Fatal("найближчої виплати немає, хоч майбутня в календарі є")
	}
	if doc.NextPayment.Date != "2026-08-01" {
		t.Errorf("найближча виплата %q — це вчорашній день, а не наступний",
			doc.NextPayment.Date)
	}
	// Календар при цьому лишається ПОВНИМ: він відповідає на інше питання,
	// і викидати з нього минуле означало б зламати звірку.
	if len(doc.Calendar) != 2 {
		t.Errorf("у календарі %d рядків, очікували 2 — минуле з нього не зникає", len(doc.Calendar))
	}
}

// Відсотки з тілом вкладу чи останній купон із погашенням приходять однією сумою:
// нею й названо наступну виплату, а тип у неї — погашення. Чужа виплата того ж дня
// до неї не додається, а рядки календаря лишаються окремими: Home Assistant складає
// їх сам.
func TestDeriveNextPaymentIsWholeArrival(t *testing.T) {
	row := func(isin string, typ domain.PayType, minor int64) domain.CashflowItem {
		return domain.CashflowItem{Date: "2027-02-09", ISIN: isin, Type: typ, Amount: money.New(minor, money.UAH)}
	}
	interest, body := row("deposit:1", domain.PayCoupon, 797_42), row("deposit:1", domain.PayRedemption, 30_000_00)
	other, later := row("UA4000196331", domain.PayCoupon, 500_00), row("deposit:1", domain.PayCoupon, 1_00)
	later.Date = "2027-03-09"
	for _, cf := range [][]domain.CashflowItem{{interest, other, body, later}, {body, interest, other, later}} {
		doc := &Doc{}
		if err := Derive(doc, DeriveInput{Now: time.Date(2026, 12, 31, 10, 0, 0, 0, time.UTC), Cashflow: cf}); err != nil {
			t.Fatal(err)
		}
		if np := doc.NextPayment; np == nil || np.Amount.Minor() != 30_797_42 || np.Type != "redemption" || np.ISIN != "deposit:1" {
			t.Errorf("наступна виплата %+v, чекали 30 797,42 погашенням", np)
		}
		if len(doc.Calendar) != 4 || len(doc.TopPayments) != 4 {
			t.Errorf("рядків у календарі %d і %d, чекали по 4", len(doc.Calendar), len(doc.TopPayments))
		}
	}
}

// Фонд докуповує сам: у документі поруч уся рента й те, що ляже на рахунок. А
// докуплене без остачі виплатою не є — сповіщати про 0,00 ₴ нема про що, — хоч
// доходом місяця лишається.
func TestDerivePaymentIsWhatReachesTheAccount(t *testing.T) {
	uah := func(minor int64) *money.Money { return money.New(minor, money.UAH) }
	rent := func(on domain.Date, amount, cash int64) domain.CashflowItem {
		return domain.CashflowItem{Date: on, ISIN: "fund:REIT", Type: domain.PayCoupon, Amount: uah(amount), Cash: uah(cash)}
	}
	doc := &Doc{}
	if err := Derive(doc, DeriveInput{
		Now:  time.Date(2026, 7, 15, 10, 0, 0, 0, time.UTC),
		TopN: 1,
		Cashflow: []domain.CashflowItem{
			rent("2026-07-20", 60_00, 0), rent("2026-08-20", 62_00, 4_50),
			{Date: "2026-09-01", ISIN: "UA1", Type: domain.PayCoupon, Amount: uah(100_00)},
		},
	}); err != nil {
		t.Fatal(err)
	}
	if len(doc.Calendar) != 2 || doc.Calendar[0].Amount.Minor() != 62_00 || doc.Calendar[0].NativeAmount.Minor() != 4_50 ||
		doc.Calendar[1].NativeAmount.Minor() != 100_00 {
		t.Errorf("виплати: %+v", doc.Calendar)
	}
	if len(doc.TopPayments) != 1 || doc.NextPayment == nil || doc.NextPayment.Date != "2026-08-20" ||
		doc.NextPayment.Amount.Minor() != 4_50 {
		t.Errorf("найближчі: %+v, наступна %+v", doc.TopPayments, doc.NextPayment)
	}
	if doc.MonthIncomingUAH.Minor() != 60_00 {
		t.Errorf("дохід місяця %d, чекали всю ренту", doc.MonthIncomingUAH.Minor())
	}
}

// Поповнення резерву: скільки ще відкласти й від чого це пораховано.
//
// САМА АРИФМЕТИКА ТУТ БІЛЬШЕ НЕ ЖИВЕ. Стеля рахується в будівнику
// (api.reserveMonthShare), бо ту саму місячну частку потребує ще й ребаланс,
// а він працює до Derive; сюди числа лише приходять. Тому тест перевіряє те,
// що лишилось за цією фазою: чи потрапляють вони в картку разом із базою — і
// чи мовчить картка, коли ціль зібрана.
//
// База стелі змінилась разом із механізмом: доти це була готівка на
// брокерських рахунках, і 40% від 7,30 ₴ давали пораду «спершу поповнити
// резерв — 2,92 ₴» при розриві в 217 300 ₴. Тепер це гроші МІСЯЦЯ.
//
// sampleDoc задає витрати 30 000 ₴ і ціль 3 місяці, тобто 90 000 ₴, а
// резерву в ньому 60 000 ₴ — розрив рівно 30 000 ₴.
func TestReserveFillCarriesMonthNumbers(t *testing.T) {
	share := 25.0
	doc, in := sampleDoc(t)
	doc.Settings.ReserveFillSharePct = &share
	doc.MonthPlan = &MonthPlan{Month: "2026-08", PlanUAH: Major(40_000, money.UAH),
		PlanReserveUAH: Major(40_000, money.UAH), PlanGoalsUAH: Major(40_000, money.UAH),
		ReserveOnlyUAH: Major(5_000, money.UAH), ReserveOnlyCameUAH: Major(3_000, money.UAH)}
	in.ReserveFillMonthUAH, in.ReserveFillNowUAH, in.ReserveMovedUAH = Major(10_000, money.UAH), Major(6_000, money.UAH), Major(4_000, money.UAH)
	if err := Derive(doc, in); err != nil {
		t.Fatal(err)
	}
	r := doc.Reserve
	if r == nil {
		t.Fatal("картки резерву немає")
	}
	if r.GapUAH.Major() != 30_000 {
		t.Fatalf("розрив = %v, очікували 30000 — змінився sampleDoc", r.GapUAH.Major())
	}
	if r.FillMonthUAH.Major() != 10_000 || r.FillNowUAH.Major() != 6_000 || r.FillMovedUAH.Major() != 4_000 {
		t.Errorf("частка місяця %v, лишилось %v, уже відкладено %v — очікували 10000/6000/4000",
			r.FillMonthUAH.Major(), r.FillNowUAH.Major(), r.FillMovedUAH.Major())
	}
	// Із 5 000 «лише в резерв» прийшло 3 000, і відкладені 4 000 їх уже
	// покрили. Решта ще попереду, і зайва тисяча в резерві її місця не займає.
	if r.FillOnlyUAH.Major() != 2_000 {
		t.Errorf("гроші «лише в резерв» ще принесуть %v, очікували 2000", r.FillOnlyUAH.Major())
	}
	// База й стеля перевіряються разом із сумою навмисно: число без «звідки»
	// нема чим перевірити, і саме тому їх у документі кілька.
	if r.FillFromUAH.Major() != 40_000 || r.FillSharePct != share {
		t.Errorf("з чого пораховано: від %v за стелею %v%%, очікували від 40000 за 25%% — "+
			"базою мусять бути гроші місяця, а не готівка на рахунках",
			r.FillFromUAH.Major(), r.FillSharePct)
	}

	// Ціль зібрана — механізм мовчить цілком, хай би що прийшло з будівника:
	// нулі в документі читались би як «працює і радить нуль».
	doc, in = sampleDoc(t)
	doc.Settings.ReserveFillSharePct = &share
	doc.ReserveUAH = Major(90_000, money.UAH)
	doc.MonthPlan = &MonthPlan{Month: "2026-08", PlanUAH: Major(40_000, money.UAH),
		PlanReserveUAH: Major(40_000, money.UAH), PlanGoalsUAH: Major(40_000, money.UAH)}
	in.ReserveFillMonthUAH, in.ReserveFillNowUAH = Major(10_000, money.UAH), Major(10_000, money.UAH)
	if err := Derive(doc, in); err != nil {
		t.Fatal(err)
	}
	if r := doc.Reserve; r.FillNowUAH.Major() != 0 || r.FillMonthUAH.Major() != 0 || r.FillFromUAH.Major() != 0 {
		t.Errorf("ціль зібрана, а картка радить відкласти %v з %v — механізм мусить мовчати",
			r.FillNowUAH.Major(), r.FillFromUAH.Major())
	}
}

// Вимкнений механізм мовчить — і мовчить ОДНАКОВО в обох випадках.
// Той, хто про поповнення не просив, не побачить жодної зміни.
func TestReserveFillSilentWhenOff(t *testing.T) {
	zero := 0.0
	for _, c := range []struct {
		name  string
		share *float64
	}{
		{"стеля не задана", nil},
		{"стеля нуль", &zero},
	} {
		t.Run(c.name, func(t *testing.T) {
			doc, in := sampleDoc(t)
			doc.Settings.ReserveFillSharePct = c.share
			if err := Derive(doc, in); err != nil {
				t.Fatal(err)
			}
			r := doc.Reserve
			if r.FillNowUAH.Major() != 0 || r.FillFromUAH.Major() != 0 || r.FillSharePct != 0 {
				t.Errorf("механізм заговорив, хоч його не вмикали: %v ₴ від %v за %v%%",
					r.FillNowUAH.Major(), r.FillFromUAH.Major(), r.FillSharePct)
			}
			// Решта картки при цьому лишається на місці: вимкнена стеля — це
			// не вимкнений резерв.
			if r.GapUAH.Major() != 30_000 {
				t.Errorf("розрив зник разом зі стелею: %v", r.GapUAH.Major())
			}
		})
	}
}

// Ціль зібрана — сказати нема чого. Перебір резерву не є браком, і це вже
// так працює для GapUAH; тут перевіряється, що поповнення від нього не
// відірвалось.
func TestReserveFillZeroWhenTargetReached(t *testing.T) {
	doc, in := sampleDoc(t)
	share := 40.0
	doc.Settings.ReserveFillSharePct = &share
	doc.ReserveUAH, in.Capital.ReserveUAH = Major(120_000, money.UAH), Major(120_000, money.UAH) // ціль 90 000
	if err := Derive(doc, in); err != nil {
		t.Fatal(err)
	}
	if r := doc.Reserve; r.GapUAH.Major() != 0 || r.FillNowUAH.Major() != 0 {
		t.Errorf("резерву 120 000 при цілі 90 000, а застосунок радить докласти %v ₴ (розрив %v)",
			r.FillNowUAH.Major(), r.GapUAH.Major())
	}
}

func TestDeriveEmptyPortfolio(t *testing.T) {
	doc := &Doc{}
	err := Derive(doc, DeriveInput{Now: time.Date(2026, 7, 15, 10, 0, 0, 0, time.UTC)})
	if err != nil {
		t.Fatal(err)
	}
	if doc.InvestedUAH.Major() != 0 || doc.NextPayment != nil || len(doc.Calendar) != 0 {
		t.Errorf("порожній портфель: %+v", doc)
	}
}

// TestFixtureUpToDate гарантує, що фікстура контракту в contract/fixtures
// зібрана саме цим кодом: інтеграція (репо ha-oddinvest) тестується проти неї.
func TestFixtureUpToDate(t *testing.T) {
	doc, in := sampleDoc(t)
	if err := Derive(doc, in); err != nil {
		t.Fatal(err)
	}
	got, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	want, err := os.ReadFile("../../contract/fixtures/basic.json")
	if err != nil {
		t.Fatalf("фікстура відсутня: %v (перегенеруй: go test ./internal/state -run TestFixtureUpToDate -update)", err)
	}
	if string(got)+"\n" != string(want) {
		t.Errorf("фікстура застаріла — перегенеруй з -update\nмаємо:\n%s", got)
	}
}

// Стеля цілей міряється від ДОЗВОЛЕНОЇ їм частини плану (0041).
//
// Читачів у цього правила двоє — документ і прохід маршруту вперед, — і
// обидва беруть те саме число з MonthPlan. Тест тримає перший; другий
// перевіряється в api.TestRoutePlanLegCappedByAllowedPlan.
//
// Незалежність від подушки перевіряється прямо в тому ж рядку: PlanUAH
// лишається великим, а звужується лише те число, яке належить цілям.
// Спільне число на два кошики мусило б вибрати одну з двох неправд.
func TestGoalsFillUsesAllowedBase(t *testing.T) {
	share := 50.0
	doc, in := sampleDoc(t)
	doc.Settings.GoalsFillSharePct = &share
	// План дає 40 000, але цілям із них дозволено лише 10 000: решта —
	// дохід, позначений «не в накопичення».
	doc.MonthPlan = &MonthPlan{Month: "2026-08", PlanUAH: Major(40_000, money.UAH),
		PlanReserveUAH: Major(40_000, money.UAH), PlanGoalsUAH: Major(10_000, money.UAH)}
	if err := Derive(doc, in); err != nil {
		t.Fatal(err)
	}
	if len(doc.Goals) != 1 {
		t.Fatalf("цілей %d, чекали 1", len(doc.Goals))
	}
	// 50% від дозволених 10 000, а не від усього плану (там було б 20 000).
	if got := doc.Goals[0].FillNowUAH; got.Major() != 5_000 {
		t.Errorf("цілі належить %v, чекали 5000 — 50%% від ДОЗВОЛЕНИХ 10 000", got.Major())
	}
}
