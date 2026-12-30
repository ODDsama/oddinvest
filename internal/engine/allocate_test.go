package engine

import (
	"strings"
	"testing"

	money "github.com/Rhymond/go-money"

	"github.com/ODDsama/oddinvest/internal/domain"
	"github.com/ODDsama/oddinvest/internal/fx"
	"github.com/ODDsama/oddinvest/internal/state"
)

// allocDoc — портфель, у якому ОВДП добирають до цілі, а решта видів цілей
// не мають. Мінімальний, бо AllocatePlan читає з документа рівно чотири
// речі: подушку, рядки ребалансу, капітал і резерв.
func allocDoc(kinds []state.RebalanceRow, res *state.Reserve) *state.Doc {
	return &state.Doc{
		CapitalUAH: state.Major(100000, money.UAH), ReserveUAH: state.Major(0, money.UAH),
		Rebalance: kinds, Reserve: res,
	}
}

func kindRow(key string, targetPct, currentUAH float64) state.RebalanceRow {
	return state.RebalanceRow{
		Dimension: "kind", Key: key, Currency: money.UAH,
		TargetPct: targetPct, CurrentUAH: state.Major(currentUAH, money.UAH),
	}
}

// bondSug — порада «папір за 1000 ₴», тобто типовий квиток ОВДП.
func bondSug(isin string, costMajor float64, cur string) suggestion {
	return suggestion{
		Kind: "bond", Label: isin, ISIN: isin, Currency: cur,
		CostPerBond: ToMoneyJSON(money.New(int64(costMajor*100), cur)),
		RealPct:     9.4, Reason: "рік 2028",
	}
}

// Курс ×10⁴, як він і лежить у сховищі: 44.0000 ₴/$. Готовим числом, а не
// добутком на константу масштабу: масштаб за межі пакета fx не витікає
// (make fx-boundary), і рядки в state_rebalance_test.go написані так само.
var allocRates = fx.Rates{money.USD: 440000}

// Головне число фази: бюджет ділиться на ціну квитка ВНИЗ, і залишок
// лишається залишком. Половини облігації не буває.
func TestAllocateWholeTicketsOnly(t *testing.T) {
	doc := allocDoc([]state.RebalanceRow{kindRow("bonds", 100, 0)}, nil)
	got := AllocatePlan(doc, []suggestion{bondSug("UA0001", 1000, money.UAH)},
		allocRates, ToMoneyJSON(money.New(340000, money.UAH)), 3400,
		AllocAllow{ReserveUAH: 3400, GoalsUAH: 3400}, money.UAH, nil)

	if len(got.Lines) != 1 {
		t.Fatalf("рядків %d, чекали 1: %+v", len(got.Lines), got)
	}
	if got.Lines[0].Qty != 3 {
		t.Errorf("кількість %d, чекали 3 (3400 ÷ 1000 вниз)", got.Lines[0].Qty)
	}
	if got.Lines[0].TotalUAH.Major() != 3000 {
		t.Errorf("сума рядка %.2f, чекали 3000", got.Lines[0].TotalUAH.Major())
	}
	if got.RestUAH.Major() != 400 {
		t.Errorf("залишок %.2f, чекали 400", got.RestUAH.Major())
	}
	if got.RestWhy == "" {
		t.Error("залишок без причини читається як загублені гроші")
	}
}

// Подушка забирає своє ПЕРШОЮ, і коли розрив більший за суму — забирає все.
// Хвіст добере наступна відмітка; рядків покупок при цьому бути не може.
func TestAllocateReserveEatsEverything(t *testing.T) {
	doc := allocDoc([]state.RebalanceRow{kindRow("bonds", 100, 0)},
		&state.Reserve{FillNowUAH: state.Major(9000, money.UAH), FillMonthUAH: state.Major(9000, money.UAH), GapUAH: state.Major(50000, money.UAH)})
	got := AllocatePlan(doc, []suggestion{bondSug("UA0001", 1000, money.UAH)},
		allocRates, ToMoneyJSON(money.New(500000, money.UAH)), 5000,
		AllocAllow{ReserveUAH: 5000, GoalsUAH: 5000}, money.UAH, nil)

	if got.Reserve == nil || got.Reserve.AmountUAH.Major() != 5000 {
		t.Fatalf("вирізка резерву %+v, чекали всі 5000", got.Reserve)
	}
	if got.AvailUAH.Major() != 0 || len(got.Lines) != 0 {
		t.Errorf("після подушки нема чого розкладати, а маємо avail=%.2f, рядків %d",
			got.AvailUAH.Major(), len(got.Lines))
	}
	if got.Note == "" {
		t.Error("порожня відповідь без причини читається як поломка")
	}
}

// Часткове закриття: подушка бере свою місячну частку, решта йде в папери.
func TestAllocateReserveThenBuys(t *testing.T) {
	doc := allocDoc([]state.RebalanceRow{kindRow("bonds", 100, 0)},
		&state.Reserve{FillNowUAH: state.Major(2000, money.UAH), FillMonthUAH: state.Major(2000, money.UAH), GapUAH: state.Major(40000, money.UAH)})
	got := AllocatePlan(doc, []suggestion{bondSug("UA0001", 1000, money.UAH)},
		allocRates, ToMoneyJSON(money.New(500000, money.UAH)), 5000,
		AllocAllow{ReserveUAH: 5000, GoalsUAH: 5000}, money.UAH, nil)

	if got.Reserve == nil || got.Reserve.AmountUAH.Major() != 2000 {
		t.Fatalf("вирізка резерву %+v, чекали 2000", got.Reserve)
	}
	if got.AvailUAH.Major() != 3000 {
		t.Fatalf("доступно %.2f, чекали 3000", got.AvailUAH.Major())
	}
	if len(got.Lines) != 1 || got.Lines[0].Qty != 3 {
		t.Errorf("чекали 3 папери з 3000 ₴, маємо %+v", got.Lines)
	}
}

// Вид у ПЕРЕКОСІ дістає нуль — це і є «на вирівнювання». Фонди тут удвічі
// понад ціль, тож усі гроші мусять піти в ОВДП, яких бракує.
func TestAllocateSkipsOvershotKind(t *testing.T) {
	doc := allocDoc([]state.RebalanceRow{
		kindRow("bonds", 50, 0),
		kindRow("funds", 50, 100000),
	}, nil)
	sug := []suggestion{
		bondSug("UA0001", 1000, money.UAH),
		{
			Kind: "fund", Label: "REIT", Currency: money.UAH,
			CostPerBond: ToMoneyJSON(money.New(10000, money.UAH)), RealPct: 3,
		},
	}
	got := AllocatePlan(doc, sug, allocRates,
		ToMoneyJSON(money.New(500000, money.UAH)), 5000,
		AllocAllow{ReserveUAH: 5000, GoalsUAH: 5000}, money.UAH, nil)

	for _, l := range got.Lines {
		if l.Kind == "fund" {
			t.Fatalf("фонди вже вдвічі понад ціль — на вирівнювання їм нуль: %+v", got.Lines)
		}
	}
	if len(got.Lines) != 1 || got.Lines[0].Qty != 5 {
		t.Errorf("чекали 5 паперів з 5000 ₴, маємо %+v", got.Lines)
	}
}

// Порада в чужій валюті НЕ ховається, але й не мовчить: позначка плюс
// сума, яку доведеться поміняти.
func TestAllocateMarksConversion(t *testing.T) {
	doc := allocDoc([]state.RebalanceRow{kindRow("bonds", 100, 0)}, nil)
	// Гривневий папір за 1000 ₴ на доларову суму: 500 $ це 22 000 ₴.
	got := AllocatePlan(doc, []suggestion{bondSug("UA0001", 1000, money.UAH)},
		allocRates, ToMoneyJSON(money.New(50000, money.USD)), 22000,
		AllocAllow{ReserveUAH: 22000, GoalsUAH: 22000}, money.USD, nil)

	if len(got.Lines) != 1 {
		t.Fatalf("рядків %d, чекали 1: %+v", len(got.Lines), got)
	}
	l := got.Lines[0]
	if !l.Convert {
		t.Error("гривневий папір за доларову суму — це конвертація, і мовчати про неї не можна")
	}
	if l.ConvertNative.Major() != 500 {
		t.Errorf("міняти %.2f, чекали 500 $ (22000 ÷ 44)", l.ConvertNative.Major())
	}
}

// Внесок у пенсійний бере бюджет виду цілком: порога входу він не має.
func TestAllocateNPFTakesWholeBudgetAndDepositDoesNot(t *testing.T) {
	doc := allocDoc([]state.RebalanceRow{
		kindRow("npf", 50, 0),
		kindRow("deposits", 50, 0),
	}, nil)
	sug := []suggestion{
		{Kind: "npf", Label: "Дивокрай", Currency: money.UAH,
			CostPerBond: ToMoneyJSON(money.New(0, money.UAH)), RealPct: 12},
		{Kind: "deposit", Label: "nord", Currency: money.UAH,
			CostPerBond: ToMoneyJSON(money.New(100000, money.UAH)), RealPct: 5},
	}
	got := AllocatePlan(doc, sug, allocRates,
		ToMoneyJSON(money.New(400000, money.UAH)), 4000,
		AllocAllow{ReserveUAH: 4000, GoalsUAH: 4000}, money.UAH,
		map[string]int64{"Дивокрай": 7})

	var npf, dep *allocLine
	for i := range got.Lines {
		switch got.Lines[i].Kind {
		case "npf":
			npf = &got.Lines[i]
		case "deposit":
			dep = &got.Lines[i]
		}
	}
	if npf == nil {
		t.Fatalf("рядка НПФ немає: %+v", got.Lines)
	}
	if npf.Ref != "7" {
		t.Errorf("ref НПФ %q, чекали id рахунку \"7\"", npf.Ref)
	}
	if npf.TotalUAH.Major() != 2000 {
		t.Errorf("внесок %.2f, чекали весь бюджет виду — 2000", npf.TotalUAH.Major())
	}
	if dep == nil {
		t.Fatalf("рядка вкладу немає: %+v", got.Lines)
	}
}

// Рахунок із порожнім id — рядка немає взагалі. Вгадувати, у котрий саме
// пенсійний вносити, застосунок не буде.
func TestAllocateNPFWithoutIDSkipped(t *testing.T) {
	doc := allocDoc([]state.RebalanceRow{kindRow("npf", 100, 0)}, nil)
	got := AllocatePlan(doc, []suggestion{
		{Kind: "npf", Label: "Дивокрай", Currency: money.UAH,
			CostPerBond: ToMoneyJSON(money.New(0, money.UAH))},
	}, allocRates, ToMoneyJSON(money.New(400000, money.UAH)), 4000,
		AllocAllow{ReserveUAH: 4000, GoalsUAH: 4000}, money.UAH, nil)

	if len(got.Lines) != 0 {
		t.Fatalf("без id рахунку рядка бути не може: %+v", got.Lines)
	}
	if got.RestUAH.Major() != 4000 {
		t.Errorf("залишок %.2f, чекали всі 4000", got.RestUAH.Major())
	}
}

// Без жодної цілі за видом розкладати нема за яким правилом — і застосунок
// каже це словами, а не мовчазним порожнім списком.
func TestAllocateWithoutKindTargets(t *testing.T) {
	doc := allocDoc([]state.RebalanceRow{kindRow("bonds", 0, 50000)}, nil)
	got := AllocatePlan(doc, []suggestion{bondSug("UA0001", 1000, money.UAH)},
		allocRates, ToMoneyJSON(money.New(500000, money.UAH)), 5000,
		AllocAllow{ReserveUAH: 5000, GoalsUAH: 5000}, money.UAH, nil)

	if len(got.Lines) != 0 {
		t.Fatalf("цілей немає — рядків бути не може: %+v", got.Lines)
	}
	// Ціна є, тож «довідник порожній або без цін» поруч було б неправдою.
	if got.Note == "" || got.RestWhy != "" {
		t.Errorf("пояснення %q, причина залишку %q — чекали лише пояснення про цілі", got.Note, got.RestWhy)
	}
	if got.RestUAH.Major() != 5000 {
		t.Errorf("залишок %.2f, чекали всі 5000", got.RestUAH.Major())
	}
}

// Гроші, яким можна лише в резерв чи цілі, а план туди нічого не дає (частка
// джерела 0 %, цілі на паузі через борг). Доти відповідь була двома
// неправдами: «вони своє вже взяли», хоч не взяли нічого, і «довідник
// порожній або без цін», хоч ціни є і взагалі ні до чого.
func TestAllocateSavingsOnlyNamesRealReason(t *testing.T) {
	doc := allocDoc([]state.RebalanceRow{kindRow("bonds", 100, 0)},
		&state.Reserve{GapUAH: state.Major(50_000, money.UAH)})
	for uses, where := range map[string]string{
		domain.UsePlanReserve + "," + domain.UsePlanGoals: "лише резерв і цілі,",
		domain.UsePlanReserve:                             "лише резерв,",
		domain.UsePlanGoals:                               "лише цілі,",
	} {
		got := AllocatePlan(doc, []suggestion{bondSug("UA0001", 1000, money.UAH)},
			allocRates, ToMoneyJSON(money.New(500_000, money.UAH)), 5000,
			AllocAllow{Uses: uses}, money.UAH, nil)
		if got.RestUAH.Major() != 5000 || got.RestWhy != "" {
			t.Errorf("%s: залишок %.2f, причина %q — ціни тут ні до чого", uses, got.RestUAH.Major(), got.RestWhy)
		}
		if !strings.Contains(got.Note, where) || !strings.Contains(got.Note, "більше нічого не йде") {
			t.Errorf("%s: пояснення %q", uses, got.Note)
		}
	}
	// Резерв мовчить через політику (стеля джерела нульова, а поповнити є що):
	// це вже сказано, і «за планом нічого не йде» поруч було б неправдою.
	doc.Reserve.FillNowUAH = state.Major(5_000, money.UAH)
	got := AllocatePlan(doc, nil, allocRates, ToMoneyJSON(money.New(500_000, money.UAH)), 5000,
		AllocAllow{Uses: domain.UsePlanReserve}, money.UAH, nil)
	if got.ReserveSkipWhy == "" || strings.Contains(got.Note, "за планом") {
		t.Errorf("політика: %q, пояснення %q", got.ReserveSkipWhy, got.Note)
	}
}

// Усе забрав резерв другим проходом — так і сказано, а не «гроші чекають»:
// чекати вже нічому. І причина одна на рядок резерву й на примітку: «забирає
// своє першим» поруч із «добирає залишком» — дві протилежні відповіді.
func TestAllocateAllToReserveLeavesNothingWaiting(t *testing.T) {
	for _, c := range []struct {
		uses   string
		target float64
		why    string
	}{
		{"", 100, "не склались у цілий крок"},
		{domain.UsePlanReserve, 100, "в інструменти цим грошам не можна"},
		{"", 0, "часток видів не задано"},
	} {
		doc := allocDoc([]state.RebalanceRow{kindRow("bonds", c.target, 0)},
			&state.Reserve{GapUAH: state.Major(50_000, money.UAH), FillFromUAH: state.Major(50_000, money.UAH)})
		got := AllocatePlan(doc, []suggestion{bondSug("UA0001", 1000, money.UAH)},
			allocRates, ToMoneyJSON(money.New(50_000, money.UAH)), 500,
			AllocAllow{ReserveUAH: 500, GoalsUAH: 500, Uses: c.uses}, money.UAH, nil)
		if got.Reserve == nil || got.Reserve.AmountUAH.Major() != 500 || !got.RestUAH.IsZero() {
			t.Fatalf("резерв мав добрати всі 500: %+v, залишок %.2f", got.Reserve, got.RestUAH.Major())
		}
		if !strings.Contains(got.Note, "пішло в резерв") || !strings.Contains(got.Note, c.why) ||
			!strings.Contains(got.Reserve.Why, c.why) {
			t.Errorf("пояснення %q під рядком %q, чекали «%s» в обох", got.Note, got.Reserve.Why, c.why)
		}
	}
}

// Вкладеного ще немає (або лежить самий резерв) — а частки задані, і розкладка
// йде за ними. Так само маршрут, і то кожною ногою, а не лише першою, і смуги під
// надходженнями: рядків за видом у документі на нулі немає.
func TestAllocateEmptyPortfolioByTargets(t *testing.T) {
	sug := []suggestion{bondSug("UA0001", 1000, money.UAH),
		{Kind: "fund", Label: "REIT", Currency: money.UAH, CostPerBond: ToMoneyJSON(money.New(100_00, money.UAH))}}
	check := func(where string, p allocPlan) {
		t.Helper()
		got := map[string]float64{}
		for _, l := range p.Lines {
			got[l.Kind] += l.TotalUAH.Major()
		}
		if got["bond"] != 8_000 || got["fund"] != 2_000 || p.Note != "" {
			t.Errorf("%s: %v, %q — чекали 8 000 в ОВДП і 2 000 у фонд", where, got, p.Note)
		}
	}
	for _, reserve := range []float64{0, 20_000} {
		doc := &state.Doc{CapitalUAH: uahOf(reserve), ReserveUAH: uahOf(reserve),
			Settings:  &state.SettingsDoc{TargetBondsPct: fptr(80), TargetFundsPct: fptr(20)},
			MonthPlan: &state.MonthPlan{Month: "2026-08", PlanUAH: uahOf(10_000)}}
		check("розкладка", AllocatePlan(doc, sug, allocRates, ToMoneyJSON(money.New(10_000_00, money.UAH)), 10_000,
			AllocAllow{}, money.UAH, nil))
		legs := buildRoute(doc, sug, routeInc("nord", money.UAH,
			routeFlow("2026-08-28", 10_000, "перше"), routeFlow("2026-09-28", 10_000, "друге")),
			nil, nil, allocRates, nil, nil, routeToday).Legs
		if len(legs) != 2 {
			t.Fatalf("ніг %d, чекали 2", len(legs))
		}
		check("перша нога", legs[0].allocPlan)
		check("друга нога", legs[1].allocPlan)
		split := monthSplit(doc, []monthItem{{UAH: 10_000}}).Sources[0]
		if len(split.Kinds) != 2 || split.Kinds[0].UAH.Major() != 8_000 || !split.FreeUAH.IsZero() {
			t.Errorf("смуги: %+v", split)
		}
	}

	// Нога бачить куплене попередньою: перше надходження в пенсійний іти не
	// могло, тож друге дає йому більше за голу частку.
	doc := &state.Doc{Settings: &state.SettingsDoc{TargetBondsPct: fptr(80), TargetNPFPct: fptr(20)}}
	first, second := routeFlow("2026-08-28", 10_000, "перше"), routeFlow("2026-09-28", 10_000, "друге")
	first.Uses = "invest"
	legs := buildRoute(doc, []suggestion{sug[0], npfSug("Дивокрай")}, routeInc("nord", money.UAH, first, second),
		nil, nil, allocRates, npfOne, nil, routeToday).Legs
	if got := kindTotal(legs[1].allocPlan, "npf"); got <= 2_500 {
		t.Errorf("друга нога дала пенсійному %.0f із 10 000 — першої вона не бачила", got)
	}
}

// Стара розкладка НЕ протікає в нову. spreadMonth виходить одразу, коли
// ділити нема чого, і чужих чисел за собою не прибирає — тож рядки
// документа, які вже несуть поділ ПЛАНУ МІСЯЦЯ, мусять обнулятись перед
// викликом. Без цього розкладка 500 ₴ порадила б купити на тридцять тисяч.
func TestAllocateIgnoresMonthSplitFromDoc(t *testing.T) {
	row := kindRow("bonds", 100, 0)
	row.MonthBalanceUAH = state.Major(30000, money.UAH) // поділ плану місяця, що вже лежить у документі
	doc := allocDoc([]state.RebalanceRow{row}, nil)
	got := AllocatePlan(doc, []suggestion{bondSug("UA0001", 1000, money.UAH)},
		allocRates, ToMoneyJSON(money.New(50000, money.UAH)), 500,
		AllocAllow{ReserveUAH: 500, GoalsUAH: 500}, money.UAH, nil)

	for _, l := range got.Lines {
		if l.TotalUAH.Major() > 500 {
			t.Fatalf("розкладка 500 ₴ порадила %.2f — числа з плану місяця протекли", l.TotalUAH.Major())
		}
	}
	if got.RestUAH.Major() != 500 {
		t.Errorf("залишок %.2f, чекали 500: на квиток 1000 ₴ не вистачає", got.RestUAH.Major())
	}
}

// --- дозвіл самого надходження (0041) ---
//
// Політика (reserve_fill_from) каже, З ЯКИХ ГРОШЕЙ узагалі можна
// наповнювати подушку; дозвіл каже, чи можна з ЦИХ конкретних. Друга межа
// поверх першої, і жодна з них не має права розширити іншу.

// Заборонене джерело не дає вирізки — і причина називає САМЕ ЙОГО.
//
// Текст перевіряється не з педантизму: рядок «її наповнює лише плановий
// дохід» під відміткою планового доходу читається як поломка застосунку.
func TestAllocateSourceForbidsReserve(t *testing.T) {
	doc := allocDoc([]state.RebalanceRow{kindRow("bonds", 100, 0)},
		&state.Reserve{FillNowUAH: state.Major(2000, money.UAH), FillMonthUAH: state.Major(2000, money.UAH), GapUAH: state.Major(50000, money.UAH)})

	got := AllocatePlan(doc, []suggestion{bondSug("UA0001", 1000, money.UAH)},
		allocRates, ToMoneyJSON(money.New(500000, money.UAH)), 5000,
		// Стеля подушки нульова, бо джерело їй заборонене; цілям — ні.
		AllocAllow{ReserveUAH: 0, GoalsUAH: 5000, Uses: "goals,invest"},
		money.UAH, nil)

	if got.Reserve != nil {
		t.Errorf("вирізка подушки %+v — джерело їй заборонене", got.Reserve)
	}
	if got.ReserveSkipWhy == "" {
		t.Fatal("вирізки немає й причини немає — це читається як поломка")
	}
	if !strings.Contains(got.ReserveSkipWhy, "надходження") {
		t.Errorf("причина %q не називає джерело — вона веде в «Політику», де все правильно",
			got.ReserveSkipWhy)
	}
	// Гроші не зникли: усе, що подушка не взяла, пішло в папери.
	if got.AvailUAH.Major() != 5000 {
		t.Errorf("доступно %v, очікували всі 5000", got.AvailUAH.Major())
	}
}

// Заборонений ВИД гаситься ціллю, а не викидається після поділу: його
// частка перетікає в дозволені види, і сума розкладки лишається сумою
// надходження. Інакше застосунок казав би «не набралось на крок» там, де
// правда інша — «цим грошам туди не можна».
func TestAllocateForbiddenNPFRedistributes(t *testing.T) {
	rows := []state.RebalanceRow{kindRow("bonds", 50, 0), kindRow("npf", 50, 0)}
	sug := []suggestion{
		bondSug("UA0001", 1000, money.UAH),
		{Kind: "npf", Label: "Дивокрай", Currency: money.UAH,
			CostPerBond: ToMoneyJSON(money.New(0, money.UAH))},
	}
	npf := map[string]int64{"Дивокрай": 7}

	free := AllocatePlan(allocDoc(rows, nil), sug, allocRates,
		ToMoneyJSON(money.New(400000, money.UAH)), 4000,
		AllocAllow{ReserveUAH: 4000, GoalsUAH: 4000}, money.UAH, npf)
	if !hasKind(free.Lines, "npf") {
		t.Fatal("без заборони рядка НПФ немає — тест перевіряв би не те")
	}

	got := AllocatePlan(allocDoc(rows, nil), sug, allocRates,
		ToMoneyJSON(money.New(400000, money.UAH)), 4000,
		AllocAllow{ReserveUAH: 4000, GoalsUAH: 4000, Uses: "reserve,goals,invest"},
		money.UAH, npf)
	if hasKind(got.Lines, "npf") {
		t.Error("рядок НПФ лишився, хоч джерело його забороняє")
	}
	// Ті самі 4 000 ₴, лише всі в дозволений вид: заборона не має
	// перетворювати гроші на безіменний залишок.
	if spent := linesTotal(got.Lines); spent != 4000 {
		t.Errorf("у папери пішло %v, очікували всі 4000 — частка НПФ мусить перетекти", spent)
	}
	if got.RestUAH.Major() != 0 {
		t.Errorf("залишок %v, очікували 0", got.RestUAH.Major())
	}
}

// Джерело, якому не можна в жоден інструмент, після подушки й цілей
// лишається залишком — але залишком НАЗВАНИМ. Мовчазна сума тут читалась
// би як загублена, а типова причина («цілей за видом не задано») повела б
// у налаштування, де все правильно.
func TestAllocateSavingsOnlyNamesItsReason(t *testing.T) {
	doc := allocDoc([]state.RebalanceRow{kindRow("bonds", 100, 0)}, nil)
	got := AllocatePlan(doc, []suggestion{bondSug("UA0001", 1000, money.UAH)},
		allocRates, ToMoneyJSON(money.New(500000, money.UAH)), 5000,
		AllocAllow{ReserveUAH: 5000, GoalsUAH: 5000, Uses: "reserve,goals"},
		money.UAH, nil)

	if len(got.Lines) != 0 {
		t.Errorf("рядки покупок є, хоч інструменти заборонені: %+v", got.Lines)
	}
	if got.RestUAH.Major() != 5000 {
		t.Errorf("залишок %v, очікували 5000", got.RestUAH.Major())
	}
	if !strings.Contains(got.Note, "дозволено") {
		t.Errorf("причина %q не про дозвіл — вона веде не туди", got.Note)
	}
}

func hasKind(lines []allocLine, kind string) bool {
	for _, l := range lines {
		if l.Kind == kind {
			return true
		}
	}
	return false
}

func linesTotal(lines []allocLine) float64 {
	var sum float64
	for _, l := range lines {
		sum += l.TotalUAH.Major()
	}
	return sum
}

// --- поріг призначення ---

// npfSug — порада «внести в пенсійний». Ціни кроку в неї немає й бути не
// може: фонд приймає будь-яку суму, а поріг у ній — від людини (allocMinCutUAH).
func npfSug(name string) suggestion {
	return suggestion{
		Kind: "npf", Label: name, Currency: money.UAH,
		CostPerBond: ToMoneyJSON(money.New(0, money.UAH)),
	}
}

var npfOne = map[string]int64{"Дивокрай": 1}

// Внесок нижче порога рядком не стає, а гроші лишаються в залишку.
//
// Доки порога не було, застосунок радив віднести в пенсійний двадцять шість
// копійок — і в шістнадцяти ногах маршруту з сорока семи це була його ЄДИНА
// порада.
func TestAllocateNPFBelowFloorSkipped(t *testing.T) {
	doc := allocDoc([]state.RebalanceRow{kindRow("npf", 100, 0)}, nil)
	got := AllocatePlan(doc, []suggestion{npfSug("Дивокрай")},
		allocRates, ToMoneyJSON(money.New(400, money.UAH)), 4,
		AllocAllow{ReserveUAH: 4, GoalsUAH: 4}, money.UAH, npfOne)

	if len(got.Lines) != 0 {
		t.Fatalf("рядок нижче порога: %+v", got.Lines)
	}
	if got.RestUAH.Major() != 4 {
		t.Errorf("залишок %.2f, чекали всі 4 — гроші не гинуть", got.RestUAH.Major())
	}
	// Причина мусить назвати поріг і рахунок: «інструментів із відомою ціною
	// немає» тут було б неправдою про наявний пенсійний.
	if !strings.Contains(got.RestWhy, "Дивокрай") ||
		!strings.Contains(got.RestWhy, uahText(allocMinCutUAH)) {
		t.Errorf("причина залишку не називає порога й рахунку: %q", got.RestWhy)
	}
}

// Рівно поріг проходить: межа включна, інакше «менше за 10» і «10» читались
// би однаково.
func TestAllocateNPFAtFloorTaken(t *testing.T) {
	doc := allocDoc([]state.RebalanceRow{kindRow("npf", 100, 0)}, nil)
	got := AllocatePlan(doc, []suggestion{npfSug("Дивокрай")},
		allocRates, ToMoneyJSON(money.New(1000, money.UAH)), allocMinCutUAH,
		AllocAllow{ReserveUAH: allocMinCutUAH, GoalsUAH: allocMinCutUAH},
		money.UAH, npfOne)

	if len(got.Lines) != 1 {
		t.Fatalf("рядків %d, чекали 1 — рівно поріг проходить: %+v", len(got.Lines), got)
	}
	if got.Lines[0].TotalUAH.Major() != allocMinCutUAH {
		t.Errorf("сума рядка %.2f, чекали %d", got.Lines[0].TotalUAH.Major(), allocMinCutUAH)
	}
}

// Вирізка подушки нижче порога не робиться, а гроші лишаються доступними
// паперам цієї ж ноги.
func TestAllocateReserveBelowFloorSkippedButMoneyStays(t *testing.T) {
	doc := allocDoc([]state.RebalanceRow{kindRow("bonds", 100, 0)},
		&state.Reserve{FillNowUAH: state.Major(3, money.UAH), FillMonthUAH: state.Major(3, money.UAH), GapUAH: state.Major(50000, money.UAH)})
	got := AllocatePlan(doc, []suggestion{bondSug("UA0001", 1000, money.UAH)},
		allocRates, ToMoneyJSON(money.New(340000, money.UAH)), 3400,
		AllocAllow{ReserveUAH: 3400, GoalsUAH: 3400}, money.UAH, nil)

	if got.Reserve != nil {
		t.Fatalf("вирізка нижче порога: %+v", got.Reserve)
	}
	if got.AvailUAH.Major() != 3400 {
		t.Errorf("доступно %.2f, чекали всі 3400 — пропущена вирізка нікуди не поділась",
			got.AvailUAH.Major())
	}
	// Причина саме порогова: політика й дозвіл тут ні при чому, і послати
	// людину в «Політику» означало б збрехати про місце поломки.
	if got.ReserveSkipWhy == "" {
		t.Fatal("зникла вирізка без причини читається як поломка")
	}
	if strings.Contains(got.ReserveSkipWhy, "політикою") ||
		strings.Contains(got.ReserveSkipWhy, "позначене") {
		t.Errorf("причина вказує не туди: %q", got.ReserveSkipWhy)
	}
}

// Виняток із порога: вирізка, якої досить, щоб розрив ЗНИК, робиться попри
// поріг. Інакше остання пʼятірка гривень до цілі не закрилась би ніколи.
func TestAllocateReserveBelowFloorClosesGap(t *testing.T) {
	doc := allocDoc([]state.RebalanceRow{kindRow("bonds", 100, 0)},
		&state.Reserve{FillNowUAH: state.Major(4, money.UAH), FillMonthUAH: state.Major(4, money.UAH), GapUAH: state.Major(4, money.UAH)})
	got := AllocatePlan(doc, []suggestion{bondSug("UA0001", 1000, money.UAH)},
		allocRates, ToMoneyJSON(money.New(340000, money.UAH)), 3400,
		AllocAllow{ReserveUAH: 3400, GoalsUAH: 3400}, money.UAH, nil)

	if got.Reserve == nil || got.Reserve.AmountUAH.Major() != 4 {
		t.Fatalf("розрив не закрився: %+v", got.Reserve)
	}
}

// Те саме дзеркально для цілі накопичення.
func TestAllocateGoalBelowFloorClosesGap(t *testing.T) {
	doc := allocDoc([]state.RebalanceRow{kindRow("bonds", 100, 0)}, nil)
	doc.Goals = []state.Goal{
		{ID: 1, Name: "майже зібрана", FillNowUAH: state.Major(4, money.UAH), FillMonthUAH: state.Major(4, money.UAH), GapUAH: state.Major(4, money.UAH)},
		{ID: 2, Name: "далека", FillNowUAH: state.Major(6, money.UAH), FillMonthUAH: state.Major(6, money.UAH), GapUAH: state.Major(50000, money.UAH)},
	}
	got := AllocatePlan(doc, []suggestion{bondSug("UA0001", 1000, money.UAH)},
		allocRates, ToMoneyJSON(money.New(340000, money.UAH)), 3400,
		AllocAllow{ReserveUAH: 3400, GoalsUAH: 3400}, money.UAH, nil)

	if len(got.Goals) != 1 || got.Goals[0].ID != 1 {
		t.Fatalf("цілі взяли не те: %+v", got.Goals)
	}
	if got.GoalsSkipWhy == "" {
		t.Error("друга ціль мовчки не взяла своїх шести гривень")
	}
}

// Політика вріже частину, а решта не дотягує до порога — обидві причини
// мусять бути названі. Одна замість двох повела б у настройку, яка не
// пояснює всього.
func TestAllocateFloorReasonsDoNotCollide(t *testing.T) {
	doc := allocDoc([]state.RebalanceRow{kindRow("bonds", 100, 0)},
		&state.Reserve{FillNowUAH: state.Major(3000, money.UAH), FillMonthUAH: state.Major(3000, money.UAH), GapUAH: state.Major(50000, money.UAH)})
	got := AllocatePlan(doc, []suggestion{bondSug("UA0001", 1000, money.UAH)},
		allocRates, ToMoneyJSON(money.New(340000, money.UAH)), 3400,
		// Дозволено лише пʼять гривень: решту ріже політика, а й ці пʼять
		// не дотягують до порога.
		AllocAllow{ReserveUAH: 5, GoalsUAH: 3400}, money.UAH, nil)

	if got.Reserve != nil {
		t.Fatalf("вирізка нижче порога: %+v", got.Reserve)
	}
	if !strings.Contains(got.ReserveSkipWhy, "політикою") {
		t.Errorf("причина мовчить про політику: %q", got.ReserveSkipWhy)
	}
	if !strings.Contains(got.ReserveSkipWhy, uahText(allocMinCutUAH)) {
		t.Errorf("причина мовчить про поріг: %q", got.ReserveSkipWhy)
	}
}

// --- обраний папір ---

// Обраний папір бере бюджет виду ЗАМІСТЬ вершини рейтингу, а не після неї.
// UA0001 стоїть у рейтингу першим, але людина обрала UA0002 — і рядок ОВДП
// рівно один, він її.
func TestAllocatePickTakesBondsBudget(t *testing.T) {
	doc := allocDoc([]state.RebalanceRow{kindRow("bonds", 100, 0)}, nil)
	sug := []suggestion{
		bondSug("UA0001", 1000, money.UAH),
		bondSug("UA0002", 1500, money.UAH),
	}
	got := AllocatePlan(doc, sug, allocRates,
		ToMoneyJSON(money.New(340000, money.UAH)), 3400,
		AllocAllow{ReserveUAH: 3400, GoalsUAH: 3400, PickISIN: "UA0002"}, money.UAH, nil)

	if len(got.Lines) != 1 {
		t.Fatalf("рядків %d, чекали 1: %+v", len(got.Lines), got.Lines)
	}
	l := got.Lines[0]
	if l.Ref != "UA0002" || !l.Picked {
		t.Errorf("рядок %+v — чекали обраний UA0002 із позначкою picked", l)
	}
	if l.Qty != 2 || l.TotalUAH.Major() != 3000 {
		t.Errorf("кількість %d на %.2f, чекали 2 × 1500 (3400 ÷ 1500 вниз)", l.Qty, l.TotalUAH.Major())
	}
	if !strings.HasPrefix(l.Why, "твій вибір") {
		t.Errorf("причина %q мусить починатись із «твій вибір» — інакше вибір і порада однакові", l.Why)
	}
	if got.RestUAH.Major() != 400 {
		t.Errorf("залишок %.2f, чекали 400", got.RestUAH.Major())
	}
}

// Обраний папір, що не вміщується, НЕ підмінюється вершиною рейтингу:
// рядка ОВДП немає, гроші чекають, а причина називає саме обраний папір.
//
// Мовчазна підміна була б найгіршим виглядом помилки: людина обрала папір
// саме тому, що не хотіла порадженого, і побачила б у плані рівно його.
func TestAllocatePickTooExpensiveWaits(t *testing.T) {
	doc := allocDoc([]state.RebalanceRow{kindRow("bonds", 100, 0)}, nil)
	sug := []suggestion{
		bondSug("UA0001", 1000, money.UAH),
		bondSug("UA0002", 5000, money.UAH),
	}
	got := AllocatePlan(doc, sug, allocRates,
		ToMoneyJSON(money.New(340000, money.UAH)), 3400,
		AllocAllow{ReserveUAH: 3400, GoalsUAH: 3400, PickISIN: "UA0002"}, money.UAH, nil)

	if len(got.Lines) != 0 {
		t.Fatalf("рядки %+v — обраний папір не вміщується, а щось куплено", got.Lines)
	}
	if got.RestUAH.Major() != 3400 {
		t.Errorf("залишок %.2f, чекали всі 3400", got.RestUAH.Major())
	}
	if !strings.Contains(got.RestWhy, "UA0002") {
		t.Errorf("причина залишку %q мусить називати обраний папір", got.RestWhy)
	}
}

// Невідомий ISIN — відмова, а не тиха нога без паперів.
func TestPickSuggestionRejectsUnknown(t *testing.T) {
	sug := []suggestion{bondSug("UA0001", 1000, money.UAH)}
	if got, err := PickSuggestion(sug, " ua0001 "); err != nil || got != "UA0001" {
		t.Errorf("очищений відомий ISIN: %q, %v — чекали UA0001 без помилки", got, err)
	}
	if got, err := PickSuggestion(sug, ""); err != nil || got != "" {
		t.Errorf("порожній вибір: %q, %v — чекали порожньо без помилки", got, err)
	}
	if _, err := PickSuggestion(sug, "UA0009"); err == nil {
		t.Error("невідомий ISIN мусить давати помилку — інакше нога мовчки лишиться без паперів")
	}
}
