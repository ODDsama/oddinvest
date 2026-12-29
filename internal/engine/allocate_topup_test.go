// Другий прохід розкладки: залишок, який не склався в цілий квиток свого
// виду, пропонується тим, хто ще недобирає до власної частки.
//
// Фікстури тут навмисне такі, щоб перший прохід ЛИШАВ хвіст: у решті
// тестів розкладки бюджети діляться націло, прохід не запускається, і
// перевіряти в них нема чого.

package engine

import (
	"fmt"
	"strings"
	"testing"

	money "github.com/Rhymond/go-money"

	"github.com/ODDsama/oddinvest/internal/domain"
	"github.com/ODDsama/oddinvest/internal/state"
)

// npfSug і allocDoc живуть у handlers_allocate_test.go — тут вони лише
// читаються: другий екземпляр тієї самої поради розійшовся б із першим
// рівно тоді, коли в suggestion додасться поле.

// fundSug — сертифікат: крок дрібний, тож саме фонд і бере чужий хвіст.
func fundSug(name string, costMajor float64) suggestion {
	return suggestion{Kind: "fund", Label: name, Currency: money.UAH, RealPct: 8.1,
		CostPerBond: ToMoneyJSON(money.New(int64(costMajor*100), money.UAH))}
}

// tailDoc — папір за 1 000 ₴ не влазить у бюджет ОВДП, фонду до частки
// бракує рівно fundGap ₴ (база після 1 900 ₴ — 101 900), НПФ порожній.
func tailDoc(fundGap float64, res *state.Reserve) *state.Doc {
	return allocDoc([]state.RebalanceRow{
		kindRow("bonds", 85, 84000), kindRow("funds", 10, 10190-fundGap), kindRow("npf", 5, 0),
	}, res)
}

var tailSug = []suggestion{bondSug("UA0001", 1000, money.UAH), fundSug("Фонд", 11), npfSug("Дивокрай")}

func allocTail(doc *state.Doc, amount float64, allow AllocAllow) allocPlan {
	return AllocatePlan(doc, tailSug, allocRates,
		ToMoneyJSON(money.New(int64(amount*100), money.UAH)), amount, allow, money.UAH, npfOne)
}

func kindTotal(p allocPlan, kind string) float64 {
	sum := 0.0
	for _, l := range p.Lines {
		if l.Kind == kind {
			sum += l.TotalUAH.Major()
		}
	}
	return sum
}

func checkAllocSum(t *testing.T, p allocPlan) {
	t.Helper()
	if r, g, l, f, rest := allocParts(p); r+g+l+f+rest != p.AmountUAH.Minor() {
		t.Errorf("резерв %d + цілі %d + рядки %d + поза частками %d + залишок %d ≠ %d",
			r, g, l, f, rest, p.AmountUAH.Minor())
	}
}

// ЧУЖОГО ХВОСТА НПФ НЕ БЕРЕ. Гроші з нього дістати можна лише на пенсії, тож
// він отримує рівно свій бюджет, хоч недобір у нього живий і взяти він може
// будь-яку суму. Доти сотні, яких не вистачило на папір, замикались у ньому
// щоразу.
func TestAllocateTopUpTailSkipsNPF(t *testing.T) {
	doc := allocDoc([]state.RebalanceRow{
		kindRow("bonds", 90, 50000),
		kindRow("npf", 10, 0),
	}, nil)
	got := allocTail(doc, 1340, AllocAllow{ReserveUAH: 1340, GoalsUAH: 1340})

	if budget := float64(splitKinds(doc, 1340, 1, "")[1]) / 100; kindTotal(got, "npf") != budget {
		t.Errorf("внесок %.2f, чекали свій бюджет %.2f", kindTotal(got, "npf"), budget)
	}
	if got.RestUAH.Major() < allocMinCutUAH {
		t.Errorf("залишок %.2f: приймачів для хвоста немає, він мав лишитись", got.RestUAH.Major())
	}
	checkAllocSum(t, got)
}

// Черга хвоста без НПФ: фонд — доки до частки бракує бодай на один
// сертифікат, далі резерв, і лише в межах дозволу місяця.
func TestAllocateTopUpTailFundThenReserve(t *testing.T) {
	doc := tailDoc(240, &state.Reserve{GapUAH: uahOf(90000), FillFromUAH: uahOf(300)})
	got := allocTail(doc, 1900, AllocAllow{ReserveUAH: 1900, GoalsUAH: 1900})

	if fund := kindTotal(got, "fund"); fund != 21*11 {
		t.Errorf("у фонд %.2f, чекали 231 — 21 сертифікат, 22-й уже понад частку", fund)
	}
	if got.Reserve == nil || got.Reserve.AmountUAH.Major() != 300 {
		t.Errorf("резерв узяв %+v, чекали весь дозвіл місяця 300", got.Reserve)
	}
	if budget := float64(splitKinds(doc, 1900, 1, "")[2]) / 100; kindTotal(got, "npf") != budget {
		t.Errorf("внесок %.2f, чекали свій бюджет %.2f", kindTotal(got, "npf"), budget)
	}
	if got.RestUAH.Major() < allocMinCutUAH {
		t.Errorf("залишок %.2f: понад дозвіл резерв не бере, решта мала лишитись", got.RestUAH.Major())
	}
	checkAllocSum(t, got)
}

// Причина залишку називає те, чого справді бракує. Фонд свою частку набрав, і
// решта чекає на папір — а доти причиною ставав сертифікат, бо він дешевший:
// «його виду ці гроші вже не потрібні», і жодного слова, скільки ще треба.
func TestAllocateRestWhyNamesStepItWaitsFor(t *testing.T) {
	// Дешевий сертифікат і дорогий, теж дешевший за папір: місця до частки у
	// фонду однаково менше, ніж коштує крок.
	for _, cert := range []float64{11, 900} {
		got := AllocatePlan(tailDoc(15, nil), []suggestion{fundSug("Фонд", cert), tailSug[0], tailSug[2]}, allocRates,
			ToMoneyJSON(money.New(190000, money.UAH)), 1900, AllocAllow{}, money.UAH, npfOne)
		want := fmt.Sprintf("(UA0001, %s) бракує %s", uahText(1000), uahText(1000-got.RestUAH.Major()))
		if !strings.Contains(got.RestWhy, want) {
			t.Errorf("сертифікат за %v: причина залишку %q, чекали %q", cert, got.RestWhy, want)
		}
	}

	// НПФ чужої решти не бере, тож і «до внеску бракує» про неї не кажуть.
	doc := allocDoc([]state.RebalanceRow{kindRow("bonds", 95, 50000), kindRow("npf", 5, 0)}, nil)
	if got := allocTail(doc, 8, AllocAllow{}); len(got.Lines) != 0 || !strings.Contains(got.RestWhy, "UA0001") {
		t.Errorf("причина залишку %q, рядки %+v", got.RestWhy, got.Lines)
	}
}

// Джерело «лише НПФ» і далі йде туди цілком: це його власний бюджет, а не
// чужий хвіст.
func TestAllocateNPFOnlySourceGoesWhole(t *testing.T) {
	got := allocTail(tailDoc(240, nil), 1900, AllocAllow{Uses: domain.UsePlanNPF})
	if len(got.Lines) != 1 || kindTotal(got, "npf") != 1900 {
		t.Errorf("чекали один внесок на всі 1 900: %+v", got.Lines)
	}
}

// ПРОХІД НЕ ПЕРЕСТРИБУЄ ЦІЛЬ. Це та властивість, яка дає право взагалі
// чіпати залишок: він уміє лише скоротити недобір і не вміє штовхнути
// вид понад його частку. Фонд тут найгостріший — сертифікат коштує кілька
// гривень, тож без обрізання недобором він з'їв би весь хвіст.
func TestAllocateTopUpNeverOvershoots(t *testing.T) {
	// До частки — один сертифікат і дріб: на другий місця вже немає.
	got := allocTail(tailDoc(15, nil), 1900, AllocAllow{})
	if fund := kindTotal(got, "fund"); fund != 11 {
		t.Errorf("у фонд %.2f, чекали 11: до частки йому бракувало 15", fund)
	}
}

// ЗАБОРОНЕНИЙ ДОЗВОЛОМ ВИД ЗАЛИШКУ НЕ ДІСТАЄ — навіть коли недобір у нього
// живий, а крок дешевий.
//
// Перший прохід гасить такий вид ціллю ще до поділу, тож у бюджетах його
// немає; кандидати ж другого проходу будуються окремо, і без власної
// перевірки він пролазив би туди чорним ходом. Гроші «лише в НПФ», якому
// нема куди їх вести (дві однакові назви рахунку), мають чекати, а не
// ставати сертифікатом.
func TestAllocateTopUpRespectsUses(t *testing.T) {
	got := AllocatePlan(tailDoc(240, nil), tailSug, allocRates,
		ToMoneyJSON(money.New(190000, money.UAH)), 1900,
		AllocAllow{Uses: domain.UsePlanNPF}, money.UAH, map[string]int64{"Дивокрай": 0})
	if len(got.Lines) != 0 || got.RestUAH.Major() != 1900 {
		t.Errorf("гроші «лише в НПФ» пішли деінде: %+v, залишок %.2f", got.Lines, got.RestUAH.Major())
	}
}

// Залишок нижче порога руху лишається залишком: порада «віднеси в резерв
// чотири гривні» не варта самого руху.
func TestAllocateTopUpKeepsFloor(t *testing.T) {
	// Два папери за 1 000 ₴ і хвіст 4 ₴. Розрив і дозвіл у резерву величезні
	// — тобто приймач для цих 4 ₴ Є, і не бере він їх саме через поріг.
	doc := allocDoc([]state.RebalanceRow{kindRow("bonds", 100, 0)},
		&state.Reserve{GapUAH: uahOf(90000), FillFromUAH: uahOf(2004)})
	got := allocTail(doc, 2004, AllocAllow{ReserveUAH: 2004, GoalsUAH: 2004})

	if got.RestUAH.Major() != 4 || got.Reserve != nil {
		t.Errorf("залишок %.2f, резерв %+v — хвіст нижче порога %d мав лишитись залишком",
			got.RestUAH.Major(), got.Reserve, allocMinCutUAH)
	}
	if got.RestWhy == "" {
		t.Error("залишок без причини читається як загублені гроші")
	}
}

// БОРГ ЗАЛИШКУ НЕ ДІСТАЄ, і після фази 45 це вже не про чергу приймачів, а
// про весь контур: дострокове погашення не забирає портфельних грошей
// ніде. Симетрія з подушкою й цілями здається очевидною — «борг під
// пʼятдесят відсотків дорожчий за будь-який вид», — тож саме сюди
// потягнеться наступний автор.
//
// Перевіряється це тепер сумою: усе, що не пішло в подушку й цілі, або
// куплене, або лишилось у залишку. Третього призначення немає, і поля під
// нього в allocPlan теж немає.
func TestAllocateTopUpLeavesDebtAlone(t *testing.T) {
	doc := allocDoc([]state.RebalanceRow{kindRow("bonds", 100, 50000)}, nil)
	// Борг живий, дорогий і зі стелею — усе, що колись вмикало вирізку.
	doc.Debt = &state.DebtPlan{
		TotalUAH: state.Major(90000, money.UAH), TopRatePct: 49.8, TopName: "Холодильник",
		FillMonthUAH: state.Major(2000, money.UAH), FillNowUAH: state.Major(2000, money.UAH),
	}
	got := AllocatePlan(doc, []suggestion{bondSug("UA0001", 1000, money.UAH)},
		allocRates, ToMoneyJSON(money.New(134000, money.UAH)), 1340,
		AllocAllow{ReserveUAH: 1340, GoalsUAH: 1340}, money.UAH, nil)

	spent := 0.0
	for _, l := range got.Lines {
		spent += l.TotalUAH.Major()
	}
	if d := spent + got.RestUAH.Major() - 1340; d > 0.01 || d < -0.01 {
		t.Errorf("куплено %.2f + залишок %.2f ≠ 1340: частина грошей пішла кудись ще",
			spent, got.RestUAH.Major())
	}
	if got.RestUAH.Major() <= 0 {
		t.Error("залишок мав лишитись: інших приймачів у фікстурі немає")
	}
}

// ДОЗВІЛ МІСЯЦЯ ТРИМАЄ І ДРУГИЙ ПРОХІД. Це латка живого дефекту, не нова
// властивість.
//
// Прохід має право обійти ТЕМП (goals_fill_share_pct): гроші, яким інакше
// нема куди подітись, краще віддати цілі, що не встигає до дати. Але темп і
// ДОЗВІЛ місяця (PlanGoalsUAH — «скільки з доходу взагалі можна вести в
// цілі») були перемножені в FillMonthUAH одним числом, тож обходячи стелю,
// прохід обходив і дозвіл. Ціль діставала більше, ніж місяць їй дає.
//
// Саме через цей витік у чергу не пускали подушку — а цілі пропустили.
func TestAllocateTopUpGoalRespectsMonthAllowance(t *testing.T) {
	doc := allocDoc([]state.RebalanceRow{kindRow("bonds", 100, 50000)}, nil)
	doc.Goals = []state.Goal{{
		ID: 1, Name: "Авто", Currency: money.UAH,
		GapUAH: state.Major(500_000, money.UAH), DueDate: "2027-06-01",
		// Не встигає — отже кандидат першого ярусу.
		ShortMonthUAH: state.Major(30_000, money.UAH),
		// А місяць дозволяє їй лише тисячу.
		FillFromUAH: state.Major(1000, money.UAH),
	}}
	// Папір НЕДОСЯЖНИЙ навмисно: інакше бюджет ОВДП зʼїв би 1 000 ₴, у
	// залишок пішло б 340, і тест не дійшов би до дозволу взагалі —
	// перевіряв би те, що менше за нього самого.
	got := AllocatePlan(doc, []suggestion{bondSug("UA0001", 5000, money.UAH)},
		allocRates, ToMoneyJSON(money.New(134000, money.UAH)), 1340,
		AllocAllow{ReserveUAH: 1340, GoalsUAH: 1340}, money.UAH, nil)

	if got.GoalsUAH.Major() > 1000.01 {
		t.Errorf("ціль узяла %.2f при дозволі місяця 1000 — прохід обійшов не лише темп",
			got.GoalsUAH.Major())
	}
}

// Дзеркально: дозвіл нульовий — місяць увесь позначено «не в цілі», і прохід
// не дає нічого, хоч ціль і не встигає. Нуль тут означає заборону, а не
// «без обмежень», і саме тому поле не має omitempty-семантики «немає».
func TestAllocateTopUpGoalSilentWithoutAllowance(t *testing.T) {
	doc := allocDoc([]state.RebalanceRow{kindRow("bonds", 100, 50000)}, nil)
	doc.Goals = []state.Goal{{
		ID: 1, Name: "Авто", Currency: money.UAH,
		GapUAH: state.Major(500_000, money.UAH), DueDate: "2027-06-01", ShortMonthUAH: state.Major(30_000, money.UAH),
	}}
	got := AllocatePlan(doc, []suggestion{bondSug("UA0001", 1000, money.UAH)},
		allocRates, ToMoneyJSON(money.New(134000, money.UAH)), 1340,
		AllocAllow{ReserveUAH: 1340, GoalsUAH: 1340}, money.UAH, nil)

	if got.GoalsUAH.Major() > 0.005 {
		t.Errorf("ціль узяла %.2f без дозволу місяця", got.GoalsUAH.Major())
	}
}

// Подушка тепер У ЧЕРЗІ — термінальним приймачем, — і теж під дозволом.
func TestAllocateTopUpReserveTakesTailWithinAllowance(t *testing.T) {
	doc := allocDoc([]state.RebalanceRow{kindRow("bonds", 100, 50000)},
		// Стелю темпу вже вибрано (FillNowUAH = 0), розрив великий, дозвіл
		// місяця — 200 ₴. Прохід має взяти рівно 200, а не весь хвіст.
		&state.Reserve{FillNowUAH: state.Major(0, money.UAH), FillMonthUAH: state.Major(0, money.UAH), GapUAH: state.Major(90000, money.UAH), FillFromUAH: state.Major(200, money.UAH)})
	got := AllocatePlan(doc, []suggestion{bondSug("UA0001", 1000, money.UAH)},
		allocRates, ToMoneyJSON(money.New(134000, money.UAH)), 1340,
		AllocAllow{ReserveUAH: 1340, GoalsUAH: 1340}, money.UAH, nil)

	if got.Reserve == nil {
		t.Fatal("подушка не взяла нічого, хоч розрив живий і дозвіл є")
	}
	if got.Reserve.AmountUAH.Major() > 200.01 {
		t.Errorf("подушка взяла %.2f при дозволі місяця 200", got.Reserve.AmountUAH.Major())
	}
}

// Без дозволу місяця подушка мовчить — той самий випадок, що
// TestRouteMonthCeilingBindsCouponToo, лише в другому проході.
func TestAllocateTopUpReserveSilentWithoutAllowance(t *testing.T) {
	doc := allocDoc([]state.RebalanceRow{kindRow("bonds", 100, 50000)},
		&state.Reserve{FillNowUAH: state.Major(0, money.UAH), FillMonthUAH: state.Major(0, money.UAH), GapUAH: state.Major(90000, money.UAH)})
	got := AllocatePlan(doc, []suggestion{bondSug("UA0001", 1000, money.UAH)},
		allocRates, ToMoneyJSON(money.New(134000, money.UAH)), 1340,
		AllocAllow{ReserveUAH: 1340, GoalsUAH: 1340}, money.UAH, nil)

	if got.Reserve != nil {
		t.Errorf("подушка взяла %+v без дозволу місяця", got.Reserve)
	}
}

// Вибір паперу діє й у другому проході. Інакше тому, хто обрав дорогий
// папір, мовчки купили б рейтинговий із хвоста — рівно те, від чого людина
// втекла, обираючи.
func TestAllocateTopUpHonoursPick(t *testing.T) {
	doc := allocDoc([]state.RebalanceRow{
		kindRow("bonds", 90, 50000),
		kindRow("npf", 10, 0),
	}, nil)
	got := AllocatePlan(doc, []suggestion{
		bondSug("UA0001", 1000, money.UAH),
		bondSug("UA0002", 5000, money.UAH),
		npfSug("Дивокрай"),
	}, allocRates, ToMoneyJSON(money.New(134000, money.UAH)), 1340,
		AllocAllow{ReserveUAH: 1340, GoalsUAH: 1340, PickISIN: "UA0002"},
		money.UAH, map[string]int64{"Дивокрай": 7})

	for _, l := range got.Lines {
		if l.Kind == "bond" && l.Ref != "UA0002" {
			t.Errorf("куплено не обраний папір: %+v", l)
		}
	}
}

// ДОЗВІЛ ДЖЕРЕЛА ВІДНІМАЄТЬСЯ ОДИН РАЗ. goalsElig приїжджає з першого
// проходу вже за вирахуванням його вирізок, а topUpGoal віднімав від нього
// ще й out.GoalsUAH — тобто ті самі вирізки вдруге. Дві цілі не
// встигають, дозвіл джерела 800: перша бере 300 першим проходом, і другий
// прохід мав би дати ще 500, а давав 200.
func TestAllocateTopUpGoalsEligSubtractedOnce(t *testing.T) {
	doc := allocDoc([]state.RebalanceRow{kindRow("bonds", 100, 50000)}, nil)
	doc.Goals = []state.Goal{
		{ID: 1, Name: "Авто", Currency: money.UAH, DueDate: "2027-06-01",
			GapUAH: state.Major(500_000, money.UAH), ShortMonthUAH: state.Major(10_000, money.UAH),
			FillNowUAH: state.Major(300, money.UAH), FillMonthUAH: state.Major(300, money.UAH),
			FillFromUAH: state.Major(1000, money.UAH)},
		{ID: 2, Name: "Ремонт", Currency: money.UAH, DueDate: "2027-03-01",
			GapUAH: state.Major(500_000, money.UAH), ShortMonthUAH: state.Major(30_000, money.UAH),
			FillFromUAH: state.Major(1000, money.UAH)},
	}
	// Папір недосяжний — увесь хвіст іде в другий прохід.
	got := AllocatePlan(doc, []suggestion{bondSug("UA0001", 5000, money.UAH)},
		allocRates, ToMoneyJSON(money.New(134000, money.UAH)), 1340,
		AllocAllow{ReserveUAH: 1340, GoalsUAH: 800}, money.UAH, nil)

	if d := got.GoalsUAH.Major() - 800; d > 0.01 || d < -0.01 {
		t.Errorf("цілі взяли %.2f, чекали весь дозвіл джерела 800 (300 першим проходом + 500 другим)",
			got.GoalsUAH.Major())
	}
}

// РОЗКЛАДКА МАЙБУТНІХ ГРОШЕЙ ВПОРЯДКОВУЄ ПОРАДИ САМА (futureOrder), а не
// бере порядок, у якому їх віддали. Доти вхід приходив піднятим за
// «вистачає вже зараз» (CanBuy), і сторож тримав, щоб розкладка того
// порядку не успадкувала; рахунків уже немає, а правило те саме: гроші, що
// ПРИЙДУТЬ, ідуть у кращий папір, хай би який стояв першим на вході.
func TestAllocateOrdersFutureMoneyItself(t *testing.T) {
	doc := allocDoc([]state.RebalanceRow{kindRow("bonds", 100, 50000)}, nil)
	worse := bondSug("UA_WORSE", 1000, money.UAH)
	worse.RealPct = 5
	better := bondSug("UA_BETTER", 1000, money.UAH)
	better.RealPct = 9
	// Гірший навмисно першим на вході.
	got := AllocatePlan(doc, []suggestion{worse, better}, allocRates,
		ToMoneyJSON(money.New(100000, money.UAH)), 1000,
		AllocAllow{ReserveUAH: 1000, GoalsUAH: 1000}, money.UAH, nil)
	if len(got.Lines) != 1 || got.Lines[0].Ref != "UA_BETTER" {
		t.Errorf("на майбутні 1 000 ₴ мав піти кращий папір, маємо %+v", got.Lines)
	}
}

// Дозвіл місяця — один на всі його надходження. Резерв бере решту останнім, і
// доки пам'яті про вже віддане не було, кожне надходження діставало дозвіл
// заново: місяць, з якого в резерв можна 300 ₴, віддавав по 300 з кожного.
func TestTopUpReserveAllowanceIsPerMonth(t *testing.T) {
	doc := tailDoc(15, &state.Reserve{GapUAH: uahOf(60000), FillFromUAH: uahOf(300)})
	doc.Settings = routeSettings(10000, 6, 1)
	// Папір недосяжний, тож решта є в кожного надходження.
	got := buildRoute(doc, []suggestion{bondSug("UA0001", 50000, money.UAH)},
		routeInc("nord", money.UAH,
			routeFlow("2026-08-28", 1900, "UA0001"), routeFlow("2026-08-30", 1900, "UA0002"),
			routeFlow("2026-09-10", 1900, "UA0003"), routeFlow("2026-09-20", 1900, "UA0004")),
		routePlans(300), nil, allocRates, npfOne, nil, routeToday)
	byMonth := map[string]float64{}
	for _, leg := range got.Legs {
		if leg.Reserve != nil {
			byMonth[leg.Date[:7]] += leg.Reserve.AmountUAH.Major()
		}
	}
	if byMonth["2026-08"] != 300 || byMonth["2026-09"] != 300 {
		t.Errorf("у резерв %v, чекали по 300 — дозвіл місяця", byMonth)
	}
	// Те саме в розкладці: уже відкладене цього місяця дозвіл зменшує.
	doc.Reserve.FillMovedUAH = uahOf(200)
	if p := allocTail(doc, 1900, AllocAllow{ReserveUAH: 1900}); p.Reserve == nil || p.Reserve.AmountUAH.Major() != 100 {
		t.Errorf("резерв узяв %+v, а з 300 дозволених 200 уже відкладено", p.Reserve)
	}
}

// Дзеркало для цілі, що не встигає: дозвіл той самий за природою.
func TestTopUpGoalAllowanceIsPerMonth(t *testing.T) {
	goal := state.Goal{ID: 1, Name: "Авто", Currency: money.UAH, DueDate: "2027-06-01",
		GapUAH: uahOf(500_000), ShortMonthUAH: uahOf(30_000), FillFromUAH: uahOf(300)}
	doc := tailDoc(15, nil)
	doc.Goals = []state.Goal{goal}
	got := buildRoute(doc, []suggestion{bondSug("UA0001", 50000, money.UAH)},
		routeInc("nord", money.UAH,
			routeFlow("2026-08-28", 1900, "UA0001"), routeFlow("2026-08-30", 1900, "UA0002")),
		routePlans(300), nil, allocRates, npfOne, nil, routeToday)
	if sum := got.Legs[0].GoalsUAH.Major() + got.Legs[1].GoalsUAH.Major(); sum != 300 {
		t.Errorf("у ціль %.2f за місяць, чекали дозволені 300", sum)
	}
	// Рух закритої цілі дозволу не займає.
	doc.Goals[0].MovedUAH = uahOf(200)
	doc.Goals = append(doc.Goals, state.Goal{ID: 2, DoneDate: "2026-08-20", MovedUAH: uahOf(50)})
	if p := allocTail(doc, 1900, AllocAllow{GoalsUAH: 1900}); p.GoalsUAH.Major() != 100 {
		t.Errorf("ціль узяла %.2f, а з 300 дозволених 200 уже відкладено", p.GoalsUAH.Major())
	}
}
