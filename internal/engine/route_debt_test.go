package engine

import (
	"testing"

	money "github.com/Rhymond/go-money"

	"github.com/ODDsama/oddinvest/internal/state"
)

// --- борг у проході вперед (route.go, «Борг») ---

// routeDebtDoc — документ із боргом під ставкою 3 000 ₴.
//
// СТЕЛІ ДОСТРОКОВОГО ТУТ БІЛЬШЕ НЕМАЄ: маршрут не веде гроші в борг
// (фаза 45), і скільки боргу лишиться, теж не каже (довід — у шапці
// route.go). Решта тестів файла — про платежі місяцями й рубіж покриття.
func routeDebtDoc() (*state.Doc, map[string]*state.MonthPlan) {
	doc := allocDoc([]state.RebalanceRow{kindRow("bonds", 100, 0)}, nil)
	doc.Settings = routeSettings(10000, 6, 40)
	doc.Debt = &state.DebtPlan{
		TotalUAH: state.Major(3000, money.UAH), TopName: "Розстрочка", TopRatePct: 40,
	}
	return doc, routePlans(30000)
}

func routeDebtFlows() incomeAhead {
	return routeInc("nord", money.UAH,
		routeFlow("2026-09-10", 5000, "UA0001"),
		routeFlow("2026-10-10", 5000, "UA0001"),
		routeFlow("2026-11-10", 5000, "UA0001"),
		routeFlow("2026-12-10", 5000, "UA0001"))
}

// Рубіж покриття в проході свій на кожен місяць: доки розстрочка жива, ціль
// резерву піднята до її платежів, а коли вони скінчились, резерв, зібраний
// на свої шість місяців, більше нічого не бере.
func TestRouteReserveFloorFollowsSchedule(t *testing.T) {
	doc, plans := routeDebtDoc()
	doc.ReserveUAH = state.Major(60_000, money.UAH)
	doc.Reserve = &state.Reserve{DebtCoverUAH: state.Major(90_000, money.UAH)}
	debt := map[string]routeDebtMonth{
		MonthKeyAt(routeToday, 1): {CoverUAH: 90_000},
		MonthKeyAt(routeToday, 2): {CoverUAH: 0},
	}
	c := newRouteCarry(doc, routeToday)
	c.enterMonth(1, plans, debt)
	if c.fillMonth != 12_000 {
		t.Errorf("розстрочка ще жива: стеля резерву %.2f, чекали 12 000 (40%% плану)", c.fillMonth)
	}
	c.enterMonth(2, plans, debt)
	if c.fillMonth != 0 {
		t.Errorf("розстрочка скінчилась: резерв бере %.2f понад свою ціль", c.fillMonth)
	}
}

// Таблиця місяців називає, де платежів стає менше: обовʼязкове 2 500 три
// місяці поспіль і нуль далі → у четвертому місяці drop 2 500. Без боргу в
// документі таблиці немає взагалі.
func TestRouteMonthsNameTheDrop(t *testing.T) {
	sug := []suggestion{bondSug("UA0001", 1000, money.UAH)}
	doc, plans := routeDebtDoc()
	debt := map[string]routeDebtMonth{}
	for m := 0; m <= 3; m++ {
		debt[MonthKeyAt(routeToday, m)] = routeDebtMonth{DueUAH: 2000, CardInstUAH: 500}
	}
	// У вересні непортфельних грошей забракло на 300 — їх заплатили ноги.
	plans[MonthKeyAt(routeToday, 1)].DebtFromPlanUAH = uahOf(300)
	got := buildRoute(doc, sug, routeDebtFlows(), plans, debt, allocRates, nil, nil, routeToday)
	for m, r := range got.Months {
		want := 0.0
		if m == 4 {
			want = 2500
		}
		if r.DropUAH.Major() != want {
			t.Errorf("місяць +%d: drop %.2f, чекали %.2f", m, r.DropUAH.Major(), want)
		}
	}
	if got.Months[1].DebtDueUAH.Major() != 2000 || got.Months[1].CardInstUAH.Major() != 500 {
		t.Errorf("вересень: обовʼязкове %.2f / карткові %.2f, чекали 2000 / 500",
			got.Months[1].DebtDueUAH.Major(), got.Months[1].CardInstUAH.Major())
	}

	if a, b := got.Months[1].DebtFromPlanUAH.Major(), got.Months[2].DebtFromPlanUAH.Major(); a != 300 || b != 0 {
		t.Errorf("з портфельних: вересень %.2f, жовтень %.2f, чекали 300 і 0", a, b)
	}

	plain := allocDoc([]state.RebalanceRow{kindRow("bonds", 100, 0)}, nil)
	plain.Settings = routeSettings(10000, 6, 40)
	if out := buildRoute(plain, sug, routeDebtFlows(), plans, debt, allocRates, nil, nil, routeToday); out.Months != nil {
		t.Errorf("без боргу в документі таблиця мусить мовчати, маємо %d рядків", len(out.Months))
	}
}

// --- планові витрати на горизонті (0056) ---

// Планова витрата з картки стоїть у таблиці «Борг на горизонті» окремою
// колонкою — у своєму місяці, а не розмазана. Ноги маршруту вона не чіпає:
// це не портфельні гроші.
func TestRouteMonthsShowCardPlanned(t *testing.T) {
	sug := []suggestion{bondSug("UA0001", 1000, money.UAH)}
	doc, plans := routeDebtDoc()
	debt := map[string]routeDebtMonth{}
	for m := 0; m <= routeHorizonMonths; m++ {
		row := routeDebtMonth{DueUAH: 2000}
		if m == 2 {
			row.PlannedUAH = 30000 // котел
		}
		debt[MonthKeyAt(routeToday, m)] = row
	}
	got := buildRoute(doc, sug, routeDebtFlows(), plans, debt, allocRates, nil, nil, routeToday)
	for m, r := range got.Months {
		want := 0.0
		if m == 2 {
			want = 30000
		}
		if r.PlannedUAH.Major() != want {
			t.Errorf("місяць +%d: планові %.2f, чекали %.2f", m, r.PlannedUAH.Major(), want)
		}
	}
}

// СТОРОЖ. Місяць ПІСЛЯ разової витрати не має показувати «тут щось
// закрилось»: drop означає, що платити стало менше НАЗАВЖДИ (розстрочка
// доплачена, картка звільнилась), а котел зник просто тому, що він разовий.
// І дзеркально — місяць самого котла не має гасити drop, який справді
// стався поруч.
func TestRouteDropIgnoresPlanned(t *testing.T) {
	sug := []suggestion{bondSug("UA0001", 1000, money.UAH)}
	doc, plans := routeDebtDoc()
	debt := map[string]routeDebtMonth{}
	for m := 0; m <= routeHorizonMonths; m++ {
		row := routeDebtMonth{}
		if m <= 3 {
			row.DueUAH = 2000 // закривається після четвертого місяця
		}
		if m == 1 {
			row.PlannedUAH = 30000
		}
		debt[MonthKeyAt(routeToday, m)] = row
	}
	got := buildRoute(doc, sug, routeDebtFlows(), plans, debt, allocRates, nil, nil, routeToday)
	for m, r := range got.Months {
		want := 0.0
		if m == 4 {
			want = 2000 // саме тут обовʼязкове справді скінчилось
		}
		if r.DropUAH.Major() != want {
			t.Errorf("місяць +%d: drop %.2f, чекали %.2f — разова витрата "+
				"нічого не закриває, тож у drop не входить", m, r.DropUAH.Major(), want)
		}
	}
}

// Портфельна планова витрата худне ноги сама, без окремої ноги: вони
// діляться з PlanUAH, а той уже за вирахуванням витрати. Ногу «мінус
// котел» заводити не можна — нога маршруту це горщик грошей, що ПРИЙДУТЬ.
func TestRouteLegsShrinkOnPlanPlanned(t *testing.T) {
	sug := []suggestion{bondSug("UA0001", 1000, money.UAH)}
	doc, plans := routeDebtDoc()
	base := buildRoute(doc, sug, routeDebtFlows(), plans, nil, allocRates, nil, nil, routeToday)

	doc2, plans2 := routeDebtDoc()
	// Те саме, що зробив би buildMonthPlan із витратою 10 000 у вересні.
	sep := MonthKeyAt(routeToday, 1)
	plans2[sep].PlannedUAH = state.Major(10000, money.UAH)
	plans2[sep].PlanUAH = plans2[sep].PlanUAH.Sub(state.Major(10000, money.UAH))
	with := buildRoute(doc2, sug, routeDebtFlows(), plans2, nil, allocRates, nil, nil, routeToday)

	if len(base.Months) == 0 || len(with.Months) == 0 {
		t.Skip("таблиці місяців без боргу немає — перевіряємо самі ноги")
	}
	if with.Months[1].PlanUAH.Cmp(base.Months[1].PlanUAH) >= 0 {
		t.Errorf("вересень: план %.2f не менший за %.2f — витрата не дійшла до маршруту",
			with.Months[1].PlanUAH.Major(), base.Months[1].PlanUAH.Major())
	}
	if diff := base.Months[1].PlanUAH.Major() - with.Months[1].PlanUAH.Major(); diff != 10000 {
		t.Errorf("план схуд на %.2f, чекали рівно 10000", diff)
	}
}
