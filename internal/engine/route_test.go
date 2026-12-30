package engine

import (
	"encoding/json"
	"maps"
	"strings"
	"testing"

	"github.com/ODDsama/oddinvest/internal/domain"
	"github.com/ODDsama/oddinvest/internal/state"
	money "github.com/Rhymond/go-money"
)

var routeToday = domain.Date("2026-08-27")

func fptr(v float64) *float64 { return &v }

// RouteDoc-и тут будуються тим самим allocDoc, що й у тестах розкладки, і
// це не економія: маршрут читає з документа РІВНО те саме, що розкладка, і
// другий будівник документа мовчки дозволив би їм розійтись.
func routeSettings(expenses, months, fillSharePct float64) *state.SettingsDoc {
	return &state.SettingsDoc{
		MonthlyExpensesUAH:  fptr(expenses),
		ReserveTargetMonths: fptr(months),
		ReserveFillSharePct: fptr(fillSharePct),
	}
}

// routeFlow — надходження без повернення тіла, тобто чистий купон.
func routeFlow(date string, amountMajor float64, label string) readyFlow {
	return readyFlow{
		Date: domain.Date(date), Amount: int64(amountMajor * 100),
		Label: label, Kind: "bonds",
	}
}

func routeInc(broker, cur string, flows ...readyFlow) incomeAhead {
	return incomeAhead{brokerCur{Broker: broker, Currency: cur}: flows}
}

// routePlans — однаковий план доходу в кожному місяці горизонту.
//
// Однаковий навмисно: тест про стелю подушки перевіряє, що вона
// СКИДАЄТЬСЯ, і різні плани по місяцях сховали б різницю між «скинулась»
// і «порахувалась удруге від іншого числа».
func routePlans(planUAH float64) map[string]*state.MonthPlan {
	out := map[string]*state.MonthPlan{}
	for m := 0; m <= routeHorizonMonths; m++ {
		key := MonthKeyAt(routeToday, m)
		// Без обмежень за дозволом: підмножини дорівнюють плану, тобто
		// поведінка, яку ці тести й описують.
		out[key] = &state.MonthPlan{Month: key, PlanUAH: state.Major(planUAH, money.UAH),
			PlanReserveUAH: state.Major(planUAH, money.UAH), PlanGoalsUAH: state.Major(planUAH, money.UAH)}
	}
	return out
}

// Перша нога маршруту дорівнює розкладці на ту саму суму.
//
// ЦЕ І Є ДОКАЗ, що власної арифметики в маршруті немає жодної: подушка,
// бюджети видів і порядок беруться з AllocatePlan, а не рахуються вдруге.
// Той самий прийом, яким закріплено «порожня гіпотеза whatif == /api/summary».
//
// Порівняння через JSON, а не по полях: саме в такому вигляді обидві
// відповіді доходять до браузера, і нове поле, додане лише в один бік,
// мусить це завалити.
//
// ДВІ УМОВИ, і обидві не звуження інваріанта, а його точне формулювання.
// Подія в ПОТОЧНОМУ місяці: у наступному стеля подушки законно
// перераховується з плану того місяця, і розкладка про це не знає, бо їй
// не з чого. Подія — чистий дохід: погашення відкриває розрив свого виду
// ще до розкладки (redeem), і маршрут через це відповість краще за
// /api/allocate на ту саму суму — саме тому, що знає, звідки гроші.
func TestRouteFirstLegEqualsAllocate(t *testing.T) {
	doc := allocDoc([]state.RebalanceRow{kindRow("bonds", 100, 0)},
		&state.Reserve{FillNowUAH: state.Major(2000, money.UAH), FillMonthUAH: state.Major(2000, money.UAH), GapUAH: state.Major(40000, money.UAH)})
	doc.Settings = routeSettings(10000, 6, 40)
	sug := []suggestion{bondSug("UA0001", 1000, money.UAH)}

	got := buildRoute(doc, sug,
		routeInc("nord", money.UAH, routeFlow("2026-08-28", 5000, "UA0001")),
		routePlans(30000), nil, allocRates, nil, nil, routeToday)

	if len(got.Legs) != 1 {
		t.Fatalf("ніг %d, чекали 1: %+v", len(got.Legs), got)
	}
	want := AllocatePlan(doc, sug, allocRates,
		ToMoneyJSON(money.New(500000, money.UAH)), 5000,
		AllocAllow{ReserveUAH: 5000, GoalsUAH: 5000}, money.UAH, nil)

	gotJSON, _ := json.Marshal(got.Legs[0].allocPlan)
	wantJSON, _ := json.Marshal(want)
	if string(gotJSON) != string(wantJSON) {
		t.Errorf("перша нога розійшлася з розкладкою — тобто десь завелась друга арифметика\n"+
			"маршрут:  %s\nрозкладка: %s", gotJSON, wantJSON)
	}
}

// Той самий інваріант на осі ПОРОГА: нога, у якій поріг спрацював, і далі
// дорівнює розкладці на ту саму суму.
//
// Окремим тестом, а не рядком у попередньому: поріг — це нове місце, де
// відповідь може розійтись, і фікстура тут навмисне така, що його зачіпає
// (внесок у пенсійний на чотири гривні), тоді як головна фікстура від нього
// далеко.
func TestAllocateFloorKeepsFirstLegEqualToAllocate(t *testing.T) {
	doc := allocDoc([]state.RebalanceRow{kindRow("npf", 100, 0)}, nil)
	doc.Settings = routeSettings(10000, 6, 40)
	sug := []suggestion{npfSug("Дивокрай")}

	got := buildRoute(doc, sug,
		routeInc("nord", money.UAH, routeFlow("2026-08-28", 4, "UA0001")),
		routePlans(30000), nil, allocRates, npfOne, nil, routeToday)

	if len(got.Legs) != 1 {
		t.Fatalf("ніг %d, чекали 1: %+v", len(got.Legs), got)
	}
	if len(got.Legs[0].Lines) != 0 {
		t.Fatalf("поріг не спрацював — фікстура його більше не зачіпає: %+v",
			got.Legs[0].Lines)
	}
	want := AllocatePlan(doc, sug, allocRates,
		ToMoneyJSON(money.New(400, money.UAH)), 4,
		AllocAllow{ReserveUAH: 4, GoalsUAH: 4}, money.UAH, npfOne)

	gotJSON, _ := json.Marshal(got.Legs[0].allocPlan)
	wantJSON, _ := json.Marshal(want)
	if string(gotJSON) != string(wantJSON) {
		t.Errorf("нога з порогом розійшлася з розкладкою\nмаршрут:  %s\nрозкладка: %s",
			gotJSON, wantJSON)
	}
}

// Стеля подушки ЩОМІСЯЦЯ СКИДАЄТЬСЯ, і це найлегша помилка в усьому файлі.
//
// FillNowUAH — не «скільки лишилось до цілі», а частка одного місяця. Прохід
// уперед, який просто зменшував би розрив, віддав би подушці всю стелю з
// першого ж купона й замовк би; прохід, який стелі не поновлює, віддав би їй
// рівно один місяць за весь рік. Правильна відповідь — по стелі щомісяця,
// доки не закриється розрив.
//
// План 30 000 ₴ × 40% = 12 000 ₴ стелі на місяць. Три купони по 20 000 ₴ у
// трьох різних місяцях при розриві 40 000 ₴ мусять дати 12 000 + 12 000 +
// 12 000 = 36 000 ₴.
func TestRouteReserveCeilingResetsEachMonth(t *testing.T) {
	doc := allocDoc([]state.RebalanceRow{kindRow("bonds", 100, 0)},
		&state.Reserve{FillNowUAH: state.Major(12000, money.UAH), FillMonthUAH: state.Major(12000, money.UAH), GapUAH: state.Major(40000, money.UAH)})
	doc.Settings = routeSettings(10000, 6, 40)     // ціль 60 000, стеля 40%
	doc.ReserveUAH = state.Major(20000, money.UAH) // 60 000 − 20 000 = розрив 40 000

	got := buildRoute(doc, []suggestion{bondSug("UA0001", 1000, money.UAH)},
		routeInc("nord", money.UAH,
			routeFlow("2026-09-10", 20000, "UA0001"),
			routeFlow("2026-10-10", 20000, "UA0001"),
			routeFlow("2026-11-10", 20000, "UA0001")),
		routePlans(30000), nil, allocRates, nil, nil, routeToday)

	if len(got.Legs) != 3 {
		t.Fatalf("ніг %d, чекали 3", len(got.Legs))
	}
	total := 0.0
	for i, leg := range got.Legs {
		if leg.Reserve == nil {
			t.Fatalf("нога %d без вирізки подушки — стеля не поновилась", i)
		}
		if leg.Reserve.AmountUAH.Major() != 12000 {
			t.Errorf("нога %d: у подушку %.2f, чекали 12000 (30000 × 40%%)",
				i, leg.Reserve.AmountUAH.Major())
		}
		total += leg.Reserve.AmountUAH.Major()
	}
	if total != 36000 {
		t.Errorf("усього в подушку %.2f, чекали 36000 — три місяці по стелі", total)
	}
}

// Дві виплати ОДНОГО місяця ділять одну стелю, а не беруть по стелі кожна.
//
// Дзеркало попереднього тесту: разом вони фіксують, що стеля міряється
// місяцем, а не подією.
func TestRouteReserveCeilingSharedWithinMonth(t *testing.T) {
	doc := allocDoc([]state.RebalanceRow{kindRow("bonds", 100, 0)},
		&state.Reserve{FillNowUAH: state.Major(12000, money.UAH), FillMonthUAH: state.Major(12000, money.UAH), GapUAH: state.Major(40000, money.UAH)})
	doc.Settings = routeSettings(10000, 6, 40)
	doc.ReserveUAH = state.Major(20000, money.UAH)

	got := buildRoute(doc, []suggestion{bondSug("UA0001", 1000, money.UAH)},
		routeInc("nord", money.UAH,
			routeFlow("2026-09-10", 8000, "UA0001"),
			routeFlow("2026-09-20", 8000, "UA0001")),
		routePlans(30000), nil, allocRates, nil, nil, routeToday)

	total := 0.0
	for _, leg := range got.Legs {
		if leg.Reserve != nil {
			total += leg.Reserve.AmountUAH.Major()
		}
	}
	if total != 12000 {
		t.Errorf("за місяць у подушку %.2f, чекали 12000 — стеля одна на місяць", total)
	}
}

// Розрив закривається — і подушка замовкає, хай би скільки лишалось стелі.
func TestRouteReserveStopsAtGap(t *testing.T) {
	doc := allocDoc([]state.RebalanceRow{kindRow("bonds", 100, 0)},
		&state.Reserve{FillNowUAH: state.Major(5000, money.UAH), FillMonthUAH: state.Major(5000, money.UAH), GapUAH: state.Major(5000, money.UAH)})
	doc.Settings = routeSettings(10000, 6, 40)
	doc.ReserveUAH = state.Major(55000, money.UAH) // ціль 60 000 → розрив 5 000

	got := buildRoute(doc, []suggestion{bondSug("UA0001", 1000, money.UAH)},
		routeInc("nord", money.UAH,
			routeFlow("2026-09-10", 20000, "UA0001"),
			routeFlow("2026-10-10", 20000, "UA0001")),
		routePlans(30000), nil, allocRates, nil, nil, routeToday)

	total := 0.0
	for _, leg := range got.Legs {
		if leg.Reserve != nil {
			total += leg.Reserve.AmountUAH.Major()
		}
	}
	if total != 5000 {
		t.Errorf("у подушку %.2f, чекали рівно 5000 — більше за розрив класти нема куди", total)
	}
}

// Дрібні надходження чекають одне одного, доки не набереться цілий квиток.
//
// 340 + 1 200 + 900 при квитку 1 000 ₴: перші дві ноги нічого не купують,
// третя купує два папери й називає, з чого гроші склались.
func TestRoutePoolsUntilWholeTicket(t *testing.T) {
	doc := allocDoc([]state.RebalanceRow{kindRow("bonds", 100, 0)}, nil)
	got := buildRoute(doc, []suggestion{bondSug("UA0001", 1000, money.UAH)},
		routeInc("nord", money.UAH,
			routeFlow("2026-09-10", 340, "UA0001"),
			routeFlow("2026-10-10", 1200, "UA0002"),
			routeFlow("2026-11-10", 900, "UA0003")),
		routePlans(0), nil, allocRates, nil, nil, routeToday)

	if len(got.Legs) != 3 {
		t.Fatalf("ніг %d, чекали 3", len(got.Legs))
	}
	if n := len(got.Legs[0].Lines); n != 0 {
		t.Errorf("перша нога купила %d рядків — на квиток не набралось", n)
	}
	if got.Legs[1].CarryInUAH.Major() != 340 {
		t.Errorf("у другу ногу перенесено %.2f, чекали 340", got.Legs[1].CarryInUAH.Major())
	}
	// Надійде саме 1 200 — решта горщика чекала з минулого разу. Це те
	// число, яким нога підписується на екрані, і плутати його з горщиком
	// означало б обіцяти прихід, якого банк не зробить.
	if got.Legs[1].InflowUAH.Major() != 1200 {
		t.Errorf("надійде %.2f, чекали 1200 — це подія, а не горщик",
			got.Legs[1].InflowUAH.Major())
	}
	if got.Legs[1].AmountUAH.Major() != 1540 {
		t.Errorf("горщик %.2f, чекали 1540 = 340 + 1200", got.Legs[1].AmountUAH.Major())
	}
	// 340 + 1 200 = 1 540 → один папір, 540 лишається.
	if n := len(got.Legs[1].Lines); n != 1 || got.Legs[1].Lines[0].Qty != 1 {
		t.Fatalf("друга нога: %+v — чекали один папір", got.Legs[1].Lines)
	}
	if got.Legs[1].Via == nil {
		t.Error("нога, що витратила гроші з двох надходжень, мусить їх назвати")
	}
	if got.Legs[2].CarryInUAH.Major() != 540 {
		t.Errorf("у третю ногу перенесено %.2f, чекали 540", got.Legs[2].CarryInUAH.Major())
	}
	// 540 + 900 = 1 440 → ще один папір.
	if n := len(got.Legs[2].Lines); n != 1 || got.Legs[2].Lines[0].Qty != 1 {
		t.Fatalf("третя нога: %+v — чекали один папір", got.Legs[2].Lines)
	}
}

// Гроші в різних брокерів НЕ складаються: гривня в nord не купить папір в
// inzhur. Ті самі суми, розкидані по двох рахунках, не дають квитка.
func TestRouteSeparatePools(t *testing.T) {
	doc := allocDoc([]state.RebalanceRow{kindRow("bonds", 100, 0)}, nil)
	inc := incomeAhead{
		brokerCur{Broker: "nord", Currency: money.UAH}: []readyFlow{
			routeFlow("2026-09-10", 600, "UA0001")},
		brokerCur{Broker: "inzhur", Currency: money.UAH}: []readyFlow{
			routeFlow("2026-09-11", 600, "UA0002")},
	}
	got := buildRoute(doc, []suggestion{bondSug("UA0001", 1000, money.UAH)},
		inc, routePlans(0), nil, allocRates, nil, nil, routeToday)

	for i, leg := range got.Legs {
		if len(leg.Lines) != 0 {
			t.Errorf("нога %d (%s) купила щось на 600 ₴ при квитку 1000 ₴: %+v",
				i, leg.Broker, leg.Lines)
		}
		if leg.CarryInUAH.Major() != 0 {
			t.Errorf("нога %d дістала перенос %.2f — горщики різних брокерів злились",
				i, leg.CarryInUAH.Major())
		}
	}
}

// Розрив виду ЗМЕНШУЄТЬСЯ від покупки: другі гроші йдуть уже в інший вид.
//
// Без цього маршрут вантажив би весь рік в один вид, бо його розрив
// лишався б таким самим, як сьогодні.
func TestRouteKindDeficitShrinks(t *testing.T) {
	// Ціль порівну, ОВДП порожні, фонди набрані. Перші гроші мусять піти в
	// ОВДП; після великої покупки перевага має перейти до фондів.
	doc := allocDoc([]state.RebalanceRow{
		kindRow("bonds", 50, 0),
		kindRow("funds", 50, 50000),
	}, nil)
	doc.CapitalUAH = state.Major(100000, money.UAH)

	sug := []suggestion{
		bondSug("UA0001", 1000, money.UAH),
		{Kind: "fund", Label: "ІНЖУР", Currency: money.UAH,
			CostPerBond: ToMoneyJSON(money.New(100000, money.UAH)),
			RealPct:     8.1, Reason: "сертифікат"},
	}
	got := buildRoute(doc, sug,
		routeInc("nord", money.UAH,
			routeFlow("2026-09-10", 40000, "UA0001"),
			routeFlow("2026-10-10", 40000, "UA0002")),
		routePlans(0), nil, allocRates, nil, nil, routeToday)

	if len(got.Legs) != 2 {
		t.Fatalf("ніг %d, чекали 2", len(got.Legs))
	}
	bondsIn := func(leg RouteLeg) float64 {
		v := 0.0
		for _, l := range leg.Lines {
			if l.Kind == "bond" {
				v += l.TotalUAH.Major()
			}
		}
		return v
	}
	first, second := bondsIn(got.Legs[0]), bondsIn(got.Legs[1])
	if first <= 0 {
		t.Fatalf("перші гроші не пішли в порожній вид: %+v", got.Legs[0].Lines)
	}
	if second >= first {
		t.Errorf("в ОВДП пішло %.2f, потім %.2f — розрив виду не зменшився, "+
			"тобто перенос між подіями не працює", first, second)
	}
}

// Повернення тіла НЕ є приростом капіталу, і вид, що погасився, худне.
//
// Купон на 10 000 ₴ і погашення на 10 000 ₴ — це різні події для проходу:
// перша додає капіталу, друга лише перекладає власне з паперу в готівку.
// Без різниці маршрут завищував би капітал і занижував би розрив ОВДП саме
// в місяці погашення.
func TestRoutePrincipalIsNotIncome(t *testing.T) {
	mk := func(principal int64) *routeCarry {
		doc := allocDoc([]state.RebalanceRow{kindRow("bonds", 100, 50000)}, nil)
		doc.CapitalUAH = state.Major(100000, money.UAH)
		c := newRouteCarry(doc, routeToday)
		// Той самий порядок, що й у проході: тіло виходить із виду ДО
		// розкладки, дохід стає капіталом ПІСЛЯ.
		c.redeem(float64(principal)/100, "bonds")
		c.earn(10000 - float64(principal)/100)
		return c
	}
	coupon := mk(0)
	if coupon.capitalUAH != 110000 {
		t.Errorf("купон: капітал %.2f, чекали 110000 — купон це нові гроші", coupon.capitalUAH)
	}
	if coupon.kindUAH["bonds"] != 50000 {
		t.Errorf("купон: ОВДП %.2f, чекали 50000 — купон паперів не зменшує",
			coupon.kindUAH["bonds"])
	}

	redeem := mk(1000000)
	if redeem.capitalUAH != 100000 {
		t.Errorf("погашення: капітал %.2f, чекали 100000 — тіло лише змінило форму",
			redeem.capitalUAH)
	}
	if redeem.kindUAH["bonds"] != 40000 {
		t.Errorf("погашення: ОВДП %.2f, чекали 40000 — папери погасились",
			redeem.kindUAH["bonds"])
	}
}

// Документ, з якого будується маршрут, НЕ мутується.
//
// Той самий *state.Doc далі читають черга задач і обробник, і мовчки
// просунутий у них капітал був би найгіршим виглядом помилки —
// правдоподібним.
func TestRouteDoesNotMutateDoc(t *testing.T) {
	doc := allocDoc([]state.RebalanceRow{kindRow("bonds", 100, 0)},
		&state.Reserve{FillNowUAH: state.Major(2000, money.UAH), FillMonthUAH: state.Major(2000, money.UAH), GapUAH: state.Major(40000, money.UAH)})
	doc.Settings = routeSettings(10000, 6, 40)
	before, _ := json.Marshal(doc)

	buildRoute(doc, []suggestion{bondSug("UA0001", 1000, money.UAH)},
		routeInc("nord", money.UAH,
			routeFlow("2026-09-10", 20000, "UA0001"),
			routeFlow("2026-10-10", 20000, "UA0002")),
		routePlans(30000), nil, allocRates, nil, nil, routeToday)

	after, _ := json.Marshal(doc)
	if string(before) != string(after) {
		t.Errorf("маршрут змінив документ:\nбуло:  %s\nстало: %s", before, after)
	}
}

// Горизонт — рік. Виплата за ним у маршрут не потрапляє.
func TestRouteHorizonIsTwelveMonths(t *testing.T) {
	doc := allocDoc([]state.RebalanceRow{kindRow("bonds", 100, 0)}, nil)
	got := buildRoute(doc, []suggestion{bondSug("UA0001", 1000, money.UAH)},
		routeInc("nord", money.UAH,
			routeFlow("2027-08-20", 5000, "UA0001"),  // у межах
			routeFlow("2027-09-10", 5000, "UA0002")), // за межею
		routePlans(0), nil, allocRates, nil, nil, routeToday)

	if len(got.Legs) != 1 {
		t.Fatalf("ніг %d, чекали 1 — за горизонтом маршрут мовчить: %+v", len(got.Legs), got)
	}
	if got.To != "2027-08-27" {
		t.Errorf("горизонт %q, чекали 2027-08-27", got.To)
	}
}

// Порожній маршрут повертає названу причину, а не мовчазний нуль.
func TestRouteEmptyHasReason(t *testing.T) {
	doc := allocDoc([]state.RebalanceRow{kindRow("bonds", 100, 0)}, nil)
	got := buildRoute(doc, nil, incomeAhead{}, routePlans(0),
		nil, allocRates, nil, nil, routeToday)

	if len(got.Legs) != 0 {
		t.Fatalf("ніг %d, чекали 0", len(got.Legs))
	}
	if got.Note == "" {
		t.Error("порожня відповідь без причини читається як поломка")
	}
	if got.Legs == nil {
		t.Error("legs мусить бути [] а не null — інакше браузер отримає null.length")
	}
}

// Два прогони на тих самих даних дають той самий маршрут.
//
// incomeAhead — мапа, а Go обходить її в довільному порядку. Без повного
// ключа сортування дві виплати одного дня в різних брокерів мінялися б
// місцями, а разом із ними — і те, кому дістанеться стеля подушки.
func TestRouteDeterministic(t *testing.T) {
	inc := incomeAhead{}
	for _, b := range []string{"nord", "inzhur", "privat", "sense"} {
		inc[brokerCur{Broker: b, Currency: money.UAH}] = []readyFlow{
			routeFlow("2026-09-10", 12000, "UA0001")}
	}
	run := func() string {
		doc := allocDoc([]state.RebalanceRow{kindRow("bonds", 100, 0)},
			&state.Reserve{FillNowUAH: state.Major(12000, money.UAH), FillMonthUAH: state.Major(12000, money.UAH), GapUAH: state.Major(40000, money.UAH)})
		doc.Settings = routeSettings(10000, 6, 40)
		doc.ReserveUAH = state.Major(20000, money.UAH)
		b, _ := json.Marshal(buildRoute(doc,
			[]suggestion{bondSug("UA0001", 1000, money.UAH)},
			inc, routePlans(30000), nil, allocRates, nil, nil, routeToday))
		return string(b)
	}
	first := run()
	for i := 0; i < 8; i++ {
		if got := run(); got != first {
			t.Fatalf("прогін %d розійшовся з першим:\n%s\n%s", i+2, first, got)
		}
	}
}

// Основа їде з подією й називається словом, а не порожнім рядком.
func TestRouteLegNamesItsBasis(t *testing.T) {
	doc := allocDoc([]state.RebalanceRow{kindRow("bonds", 100, 0)}, nil)
	div := routeFlow("2026-09-10", 500, "Inzhur REIT")
	div.Kind, div.Basis = "funds", basisEstimate

	got := buildRoute(doc, []suggestion{bondSug("UA0001", 1000, money.UAH)},
		routeInc("inzhur", money.UAH, div), routePlans(0), nil, allocRates, nil, nil, routeToday)

	if len(got.Legs) != 1 {
		t.Fatalf("ніг %d, чекали 1", len(got.Legs))
	}
	if got.Legs[0].Basis != basisEstimate {
		t.Errorf("основа %q, чекали %q — оцінка мусить лишатись видимою",
			got.Legs[0].Basis, basisEstimate)
	}
}

// Зобовʼязання називається СЛОВОМ, а не порожнечею.
//
// futureIncome лишає Basis порожнім, і це правильно всередині: інших основ
// вона не знає. Але порожня комірка в колонці «основа» читається як
// «невідомо», а не як «портфель це винен», тож назовні воно мусить бути
// названим.
func TestRouteOwedBasisIsNamed(t *testing.T) {
	doc := allocDoc([]state.RebalanceRow{kindRow("bonds", 100, 0)}, nil)
	got := buildRoute(doc, []suggestion{bondSug("UA0001", 1000, money.UAH)},
		routeInc("nord", money.UAH, routeFlow("2026-09-10", 500, "UA0001")),
		routePlans(0), nil, allocRates, nil, nil, routeToday)

	if got.Legs[0].Basis != basisOwed {
		t.Errorf("основа %q, чекали %q", got.Legs[0].Basis, basisOwed)
	}
}

// Горщик, у якому зійшлись зобовʼязання й оцінка, каже про це прямо.
//
// ЦЕ І Є ТЕ, ЩО ДОЗВОЛЯЄ МАРШРУТУ ПОКАЗУВАТИ ОЦІНКИ там, де дата «коли
// вистачить» їх не показує: припущення не зникає в спільному числі, воно
// лишається підписаним. Купон 600 ₴ і дивіденд 600 ₴ на одному рахунку
// складаються в квиток за 1 000 ₴ — і ця нога basisMixed, а не basisOwed.
func TestRouteMixedPotSaysSo(t *testing.T) {
	doc := allocDoc([]state.RebalanceRow{kindRow("bonds", 100, 0)}, nil)
	div := routeFlow("2026-10-10", 600, "Inzhur REIT")
	div.Kind, div.Basis = "funds", basisEstimate

	got := buildRoute(doc, []suggestion{bondSug("UA0001", 1000, money.UAH)},
		routeInc("inzhur", money.UAH,
			routeFlow("2026-09-10", 600, "UA0001"), div),
		routePlans(0), nil, allocRates, nil, nil, routeToday)

	if len(got.Legs) != 2 {
		t.Fatalf("ніг %d, чекали 2", len(got.Legs))
	}
	if got.Legs[0].Basis != basisOwed {
		t.Errorf("перша нога: основа %q, чекали %q", got.Legs[0].Basis, basisOwed)
	}
	if got.Legs[1].Basis != basisMixed {
		t.Errorf("друга нога: основа %q, чекали %q — у горщику зійшлись купон і оцінка",
			got.Legs[1].Basis, basisMixed)
	}
	if len(got.Legs[1].Lines) != 1 {
		t.Fatalf("600 + 600 мали скластись у папір за 1000: %+v", got.Legs[1].Lines)
	}
}

// Спорожнілий горщик не переносить чужу основу на наступні гроші.
func TestRoutePotBasisResetsWhenEmpty(t *testing.T) {
	doc := allocDoc([]state.RebalanceRow{kindRow("bonds", 100, 0)}, nil)
	div := routeFlow("2026-09-10", 1000, "Inzhur REIT")
	div.Kind, div.Basis = "funds", basisEstimate

	got := buildRoute(doc, []suggestion{bondSug("UA0001", 1000, money.UAH)},
		routeInc("inzhur", money.UAH, div,
			routeFlow("2026-10-10", 1000, "UA0001")),
		routePlans(0), nil, allocRates, nil, nil, routeToday)

	if got.Legs[0].Basis != basisEstimate {
		t.Fatalf("перша нога: основа %q, чекали %q", got.Legs[0].Basis, basisEstimate)
	}
	if got.Legs[0].RestUAH.Major() != 0 {
		t.Fatalf("перша нога мала витратити все: залишок %.2f", got.Legs[0].RestUAH.Major())
	}
	if got.Legs[1].Basis != basisOwed {
		t.Errorf("друга нога: основа %q, чекали %q — оцінка вже пішла в діло",
			got.Legs[1].Basis, basisOwed)
	}
}

// Брокер оціненого дивіденду — мажоритарний, а нічия дає «—».
//
// Точної відповіді немає в принципі: операція фонду несе брокера, виплата
// ні. Ділити оцінку пропорційно означало б розбити її на суми, менші за
// будь-який квиток, тобто зробити маршрут гіршим заради видимості точності.
func TestFundBrokerIsMajorityAndTieIsNobody(t *testing.T) {
	ops := []domain.FundOp{
		{Fund: "REIT", Kind: domain.FundBuy, Broker: "inzhur", Amount: 300_00},
		{Fund: "REIT", Kind: domain.FundBuy, Broker: "nord", Amount: 100_00},
		// Продаж не рахується: питання «де його купували», а не «скільки лишилось».
		{Fund: "REIT", Kind: domain.FundSell, Broker: "nord", Amount: 900_00},
	}
	if got := fundBroker(ops, "REIT"); got != "inzhur" {
		t.Errorf("брокер %q, чекали inzhur — там куплено більше", got)
	}
	tie := []domain.FundOp{
		{Fund: "REIT", Kind: domain.FundBuy, Broker: "inzhur", Amount: 200_00},
		{Fund: "REIT", Kind: domain.FundBuy, Broker: "nord", Amount: 200_00},
	}
	if got := fundBroker(tie, "REIT"); got != NoBrokerLabel {
		t.Errorf("нічия дала %q, чекали %q — вгадувати навмання не можна",
			got, NoBrokerLabel)
	}
	if got := fundBroker(nil, "REIT"); got != NoBrokerLabel {
		t.Errorf("без операцій %q, чекали %q", got, NoBrokerLabel)
	}
}

// Вибір паперу діє НА ОДНУ НОГУ, а його наслідок — на наступні.
//
// Дві ноги по 5 000 ₴ на одному рахунку; рейтинг радить UA0001 за 1 000 ₴,
// на першу ногу людина обрала UA0002 за 1 500 ₴. Перша купує 3 × 1 500 і
// переносить 500; друга бере 5 500 і купує 5 × UA0001 — тобто вибір не
// перейшов на неї, а його залишок перейшов.
func TestRoutePickIsPerLeg(t *testing.T) {
	doc := allocDoc([]state.RebalanceRow{kindRow("bonds", 100, 0)}, nil)
	sug := []suggestion{
		bondSug("UA0001", 1000, money.UAH),
		bondSug("UA0002", 1500, money.UAH),
	}
	picks := map[routeKey]string{
		{Date: "2026-09-10", Broker: "nord", Currency: money.UAH, Source: "UA0001"}: "UA0002",
	}
	got := buildRoute(doc, sug,
		routeInc("nord", money.UAH,
			routeFlow("2026-09-10", 5000, "UA0001"),
			routeFlow("2026-09-20", 5000, "UA0001")),
		routePlans(0), nil, allocRates, nil, picks, routeToday)

	if len(got.Legs) != 2 {
		t.Fatalf("ніг %d, чекали 2", len(got.Legs))
	}
	first := got.Legs[0]
	if len(first.Lines) != 1 || first.Lines[0].Ref != "UA0002" || !first.Lines[0].Picked {
		t.Fatalf("перша нога: %+v — чекали один рядок обраного UA0002", first.Lines)
	}
	if first.Lines[0].Qty != 3 || first.RestUAH.Major() != 500 {
		t.Errorf("перша нога: %d шт, залишок %.2f — чекали 3 × 1500 і 500",
			first.Lines[0].Qty, first.RestUAH.Major())
	}
	second := got.Legs[1]
	if second.CarryInUAH.Major() != 500 {
		t.Errorf("у другу ногу перенесено %.2f, чекали 500 — залишок вибору їде далі",
			second.CarryInUAH.Major())
	}
	if len(second.Lines) != 1 || second.Lines[0].Ref != "UA0001" || second.Lines[0].Picked {
		t.Errorf("друга нога: %+v — вибір першої ноги не мав на неї перейти", second.Lines)
	}
}

// Дві виплати одного брокера того самого дня — дві ноги, і вибір стосується лише
// названої. Доти ключем були дата, рахунок і валюта, тож обраний папір ставав в
// обидві. Так само розрізняються планові доходи одного дня, у яких ключа немає, а є
// назва, — з рискою включно.
func TestRoutePickOneOfTwoSameDay(t *testing.T) {
	doc := allocDoc([]state.RebalanceRow{kindRow("bonds", 100, 0)}, nil)
	sug := []suggestion{bondSug("UA0001", 1000, money.UAH), bondSug("UA0002", 1500, money.UAH)}
	paper := func(ref string) readyFlow {
		f := routeFlow("2026-09-10", 3000, "вклад nord")
		f.Ref = ref
		return f
	}
	for _, c := range []struct {
		raw   string
		flows []readyFlow
	}{
		{"UA0002|2026-09-10|nord|UAH|deposit:2", []readyFlow{paper("deposit:1"), paper("deposit:2")}},
		{"UA0002|2026-09-10|nord|UAH|Премія | друга", []readyFlow{
			routeFlow("2026-09-10", 3000, "Премія"), routeFlow("2026-09-10", 3000, "Премія | друга")}},
	} {
		picks, err := routePicks([]string{c.raw}, sug)
		if err != nil {
			t.Fatal(err)
		}
		got := buildRoute(doc, sug, routeInc("nord", money.UAH, c.flows...),
			routePlans(0), nil, allocRates, nil, picks, routeToday)
		if len(got.Legs) != 2 {
			t.Fatalf("ніг %d, чекали 2", len(got.Legs))
		}
		for i, want := range []string{"UA0001", "UA0002"} {
			if l := got.Legs[i].Lines; len(l) != 1 || l[0].Ref != want || l[0].Picked != (i == 1) {
				t.Errorf("%s, нога %d: %+v — чекали %s", c.raw, i+1, l, want)
			}
		}
	}
}

// Рядок місяця нічого не губить і не додає: надійшло стільки, скільки в його ногах,
// а «було чекало + надійшло» розходиться на призначення й «лишилось чекати».
// Три горщики, резерв, ціль, погашення й частки, менші за сотню й уже добрані, —
// щоб кожен шматок рядка був живий; наприкінці тест це й перевіряє.
func TestRouteTotalsAddUp(t *testing.T) {
	doc := allocDoc([]state.RebalanceRow{kindRow("bonds", 60, 66000), kindRow("funds", 20, 24000)},
		&state.Reserve{FillNowUAH: state.Major(700, money.UAH), FillMonthUAH: state.Major(700, money.UAH), GapUAH: state.Major(40000, money.UAH)})
	// Резерв і ціль беруть лише в серпні, з документа: стелі на дальші місяці не
	// задано, інакше вони добирали б і залишки, і чекати не було б чому.
	doc.Settings = &state.SettingsDoc{}
	doc.Goals = []state.Goal{{ID: 1, Name: "Авто", FillNowUAH: state.Major(350, money.UAH),
		FillMonthUAH: state.Major(350, money.UAH), GapUAH: state.Major(90000, money.UAH)}}
	redeemed := routeFlow("2026-11-10", 2900, "UA0001")
	redeemed.Principal = 2000_00
	inc := routeInc("nord", money.UAH, routeFlow("2026-08-30", 3300, "UA0001"), routeFlow("2026-09-20", 450, "UA0001"), redeemed)
	maps.Copy(inc, routeInc("inzhur", money.UAH, routeFlow("2026-09-15", 640, "Фонд"), routeFlow("2026-12-15", 640, "Фонд")))
	maps.Copy(inc, routeInc("nord", money.USD, routeFlow("2026-11-05", 6, "XS0001")))
	got := buildRoute(doc, []suggestion{bondSug("UA0001", 1000, money.UAH), fundSug("Фонд", 11)}, inc,
		routePlans(7000), nil, allocRates, nil, nil, routeToday)

	want := map[string]map[string]int64{}
	add := func(month, key string, m state.Money) {
		if want[month] == nil {
			want[month] = map[string]int64{}
		}
		if !m.IsZero() {
			want[month][key] += m.Minor()
		}
	}
	pots := map[brokerCur]int64{}
	for _, leg := range got.Legs {
		m := leg.Date[:7]
		add(m, "надійде", leg.InflowUAH)
		add(m, "тіло", leg.PrincipalUAH)
		if leg.Reserve != nil {
			add(m, "reserve", leg.Reserve.AmountUAH)
		}
		add(m, "goals", leg.GoalsUAH)
		add(m, "free", leg.FreeUAH)
		for _, l := range leg.Lines {
			add(m, allocKind[l.Kind], l.TotalUAH)
		}
		pots[brokerCur{Broker: leg.Broker, Currency: leg.Currency}] = leg.RestUAH.Minor()
	}
	if len(got.Totals) != 4 {
		t.Fatalf("місяців %d, чекали 4 — серпень, вересень, листопад, грудень: %+v", len(got.Totals), got.Totals)
	}
	waited, alive := int64(0), map[string]bool{}
	for _, m := range got.Totals {
		have, spent := map[string]int64{"надійде": m.InflowUAH.Minor()}, int64(0)
		if !m.PrincipalUAH.IsZero() {
			have["тіло"] = m.PrincipalUAH.Minor()
		}
		for _, p := range m.Parts {
			have[p.Key] = p.UAH.Minor()
			spent += p.UAH.Minor()
		}
		if !maps.Equal(have, want[m.Month]) {
			t.Errorf("%s: рядок каже %v, ноги — %v", m.Month, have, want[m.Month])
		}
		for k := range have {
			alive[k] = true
		}
		if waited+m.InflowUAH.Minor() != spent+m.RestUAH.Minor() {
			t.Errorf("%s: чекало %d + надійшло %d ≠ пішло %d + чекає %d", m.Month,
				waited, m.InflowUAH.Minor(), spent, m.RestUAH.Minor())
		}
		waited = m.RestUAH.Minor()
	}
	for _, k := range []string{"тіло", "reserve", "goals", "bonds", "funds", "free"} {
		if !alive[k] {
			t.Errorf("у жодному місяці немає «%s» — фікстура цього шматка не перевіряє", k)
		}
	}
	for k, rest := range pots {
		if rest == 0 {
			t.Errorf("горщик %v порожній — фікстура не перевіряє, що чекають усі", k)
		}
	}
}

// Порада, чинна сьогодні, до дня надходження може погаснути: папір погасили,
// строк вкладу вийшов. Маршрут бере її сьогоднішньою, а ноги розписує на рік, тож
// вирішує день самої ноги. У день погашення гроші вже повертаються — це теж пізно.
func TestRouteStopsAdvisingWhatMatured(t *testing.T) {
	short, long := bondSug("UA0001", 1000, money.UAH), bondSug("UA0002", 1000, money.UAH)
	short.Maturity, long.Maturity = "2026-11-10", "2028-05-10"
	dep := suggestion{Kind: "deposit", Label: "ПРУТ", Currency: money.UAH, Maturity: "2026-11-10",
		CostPerBond: ToMoneyJSON(money.New(1000_00, money.UAH)), RealPct: 5}
	flows := []readyFlow{routeFlow("2026-09-10", 1000, "купон"), routeFlow("2026-11-10", 1000, "купон"),
		routeFlow("2026-12-10", 1000, "купон")}
	for name, c := range map[string]struct {
		kind string
		sug  []suggestion
		want []string
	}{
		"папір": {"bonds", []suggestion{short, long}, []string{"UA0001", "UA0002", "UA0002"}},
		"вклад": {"deposits", []suggestion{dep}, []string{"ПРУТ", "", ""}},
	} {
		got := buildRoute(allocDoc([]state.RebalanceRow{kindRow(c.kind, 100, 0)}, nil), c.sug,
			routeInc("nord", money.UAH, flows...), routePlans(0), nil, allocRates, nil, nil, routeToday)
		if len(got.Legs) != len(flows) {
			t.Fatalf("%s: ніг %d, чекали %d", name, len(got.Legs), len(flows))
		}
		for i, leg := range got.Legs {
			label := ""
			if len(leg.Lines) > 0 {
				label = leg.Lines[0].Label
			}
			if label != c.want[i] {
				t.Errorf("%s, %s: радить %q, чекали %q", name, leg.Date, label, c.want[i])
			}
			// Довідник тут ні до чого: вклад погасили, а нового ще немає.
			if label == "" && !strings.Contains(leg.RestWhy, "ні вкладу, який можна поповнити") {
				t.Errorf("%s, %s: причина не каже про вклад: %q", name, leg.Date, leg.RestWhy)
			}
		}
	}
}

// Обраний папір, якого до дня ноги вже не буде, — відмова з причиною. Мовчки
// викинути його означало б ногу без ОВДП і причину, у якій його не названо.
func TestRoutePickMaturedBeforeLeg(t *testing.T) {
	sug := []suggestion{bondSug("UA0001", 1000, money.UAH)}
	sug[0].Maturity = "2026-09-15"
	if _, err := routePicks([]string{"UA0001|2026-09-10|nord|UAH|UA0003"}, sug); err != nil {
		t.Errorf("до погашення папір обрати можна: %v", err)
	}
	_, err := routePicks([]string{"UA0001|2026-09-20|nord|UAH|UA0003"}, sug)
	if err == nil || !strings.Contains(err.Error(), "UA0001") || !strings.Contains(err.Error(), "15 вересня") {
		t.Errorf("після погашення чекали відмову з папером і датою, маємо %v", err)
	}
}

// Головний інваріант тримається й з вибором: перша нога з обраним папером
// дорівнює розкладці з тим самим обраним папером.
func TestRouteFirstLegEqualsAllocateWithPick(t *testing.T) {
	doc := allocDoc([]state.RebalanceRow{kindRow("bonds", 100, 0)},
		&state.Reserve{FillNowUAH: state.Major(2000, money.UAH), FillMonthUAH: state.Major(2000, money.UAH), GapUAH: state.Major(40000, money.UAH)})
	doc.Settings = routeSettings(10000, 6, 40)
	sug := []suggestion{
		bondSug("UA0001", 1000, money.UAH),
		bondSug("UA0002", 1500, money.UAH),
	}
	picks := map[routeKey]string{
		{Date: "2026-08-28", Broker: "nord", Currency: money.UAH, Source: "UA0001"}: "UA0002",
	}
	got := buildRoute(doc, sug,
		routeInc("nord", money.UAH, routeFlow("2026-08-28", 5000, "UA0001")),
		routePlans(30000), nil, allocRates, nil, picks, routeToday)
	if len(got.Legs) != 1 {
		t.Fatalf("ніг %d, чекали 1", len(got.Legs))
	}
	want := AllocatePlan(doc, sug, allocRates,
		ToMoneyJSON(money.New(500000, money.UAH)), 5000,
		AllocAllow{ReserveUAH: 5000, GoalsUAH: 5000, PickISIN: "UA0002"}, money.UAH, nil)

	gotJSON, _ := json.Marshal(got.Legs[0].allocPlan)
	wantJSON, _ := json.Marshal(want)
	if string(gotJSON) != string(wantJSON) {
		t.Errorf("нога з вибором розійшлася з розкладкою з тим самим вибором\n"+
			"маршрут:  %s\nрозкладка: %s", gotJSON, wantJSON)
	}
	if len(want.Lines) != 1 || !want.Lines[0].Picked {
		t.Errorf("фікстура не зачіпає вибору: %+v", want.Lines)
	}
}

// Борг перед подушкою в проході вперед: ціль щомісяця РОСТЕ на відсоток,
// тож розрив мусить рости разом із нею.
//
// Це єдине місце в маршруті, де gapUAH збільшується. Шапка файла тому й
// перелічує перенесені числа поіменно: без цього прохід обіцяв би закриту
// подушку там, де борг перед нею ще висить.
//
// Фікстура навмисне впирається в РОЗРИВ, а не в стелю: подушка майже
// зібрана (59 500 із 60 000), тож без позики в неї піде рівно 500 ₴ і на
// цьому все. З позикою під 12% ціль щомісяця підростає, і маршрут щомісяця
// знаходить, що туди донести.
func TestRouteReserveGapGrowsWithLoanInterest(t *testing.T) {
	build := func(res *state.Reserve) float64 {
		doc := allocDoc([]state.RebalanceRow{kindRow("bonds", 100, 0)}, res)
		doc.Settings = routeSettings(10000, 6, 40) // ціль 60 000
		doc.ReserveUAH = state.Major(59500, money.UAH)

		got := buildRoute(doc, []suggestion{bondSug("UA0001", 1000, money.UAH)},
			routeInc("nord", money.UAH,
				routeFlow("2026-09-10", 20000, "UA0001"),
				routeFlow("2026-10-10", 20000, "UA0001"),
				routeFlow("2026-11-10", 20000, "UA0001")),
			routePlans(30000), nil, allocRates, nil, nil, routeToday)
		total := 0.0
		for _, leg := range got.Legs {
			if leg.Reserve != nil {
				total += leg.Reserve.AmountUAH.Major()
			}
		}
		return total
	}

	plain := build(&state.Reserve{FillNowUAH: state.Major(500, money.UAH), FillMonthUAH: state.Major(500, money.UAH), GapUAH: state.Major(500, money.UAH)})
	if plain != 500 {
		t.Fatalf("без позики в подушку пішло %.2f, чекали 500 — фікстура більше не впирається в розрив", plain)
	}
	withLoan := build(&state.Reserve{
		FillNowUAH: state.Major(500, money.UAH), FillMonthUAH: state.Major(500, money.UAH), GapUAH: state.Major(500, money.UAH),
		OwedUAH: state.Major(12000, money.UAH), OwedInterestUAH: state.Major(0, money.UAH),
		Loans: []state.ReserveLoan{{ID: 1, RatePct: 12, OwedUAH: state.Major(12000, money.UAH)}},
	})
	if withLoan <= plain {
		t.Fatalf("з позикою в подушку пішло %.2f проти %.2f без неї — відсоток не набігає",
			withLoan, plain)
	}
}
