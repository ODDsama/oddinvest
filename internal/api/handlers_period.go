// Підсумок місяця: чим цей період відрізнявся від попереднього.
//
// Застосунок відповідав на «що зараз» (Зараз / Портфель / Гроші) і на «що
// буде» (План). Минулого як розділу не було взагалі: щоденні знімки й
// крива «Як росте» є, журнал рішень є, звіт про рух є — а відповіді «чим
// липень відрізнявся від червня» не було, бо вона розсипана по чотирьох
// сторінках і жодна з них не бере період як ціле.
//
// ЩО ТУТ НЕ РАХУЄТЬСЯ ВДРУГЕ. Гроші періоду — це SummarizeCash
// (engine/cashflow.go), той самий виклик, яким живе «Гроші → Рухи». Дві
// реалізації тих самих п'яти сум розійшлись би мовчки, бо обидва числа
// лишились би правдоподібними; у цьому застосунку таке вже траплялось
// двічі (шапка state/capital.go). Простій рахує domain.IdleIncome —
// та сама черга «покупка з'їдає найстаріший дохід», що й у зведенні.
// Рядок рішення збирає DecisionBase (handlers_decisions.go).
//
// ЧОГО ТУТ СВІДОМО НЕМАЄ — звірки «мало прийти за графіком проти
// надійшло». Спокуса очевидна: календар знає, що папір платить, а звіт
// знає, що гроші прийшли. Але domain.Arrived зараховує МИНУЛУ дату
// отриманою без жодної позначки, тож для закритого місяця обидві сторони
// рівні за побудовою — «перевірка», яка не може не зійтися, гірша за її
// відсутність. Справжня звірка живе на сторінці «Звірка рахунку», де
// порівнюють із випискою брокера, а не із самим собою.
//
// І НЕМАЄ ОЦІНОК. Ні «добре», ні «відстаєш», ні кольору на дельті: числа
// зі знаком і порівняння з тим, що планувалось. Той самий принцип, за
// яким конфігуратор стратегій не має слова «рекомендований», а валютне
// вікно — підсвітки «дорого».
package api

import (
	"context"
	"fmt"
	"net/http"
	"sort"
	"time"

	"github.com/ODDsama/oddinvest/internal/domain"
	"github.com/ODDsama/oddinvest/internal/engine"
	"github.com/ODDsama/oddinvest/internal/state"
	"github.com/ODDsama/oddinvest/internal/store"
	money "github.com/Rhymond/go-money"
)

// periodMoney — гроші періоду, одразу у валюті звітності: кожен рух курсом
// свого дня (engine.CashLog), тож презентер їх не перекладає.
//
// Залишку на початок і кінець, конвертацій і поповнень тут немає:
// рахунків застосунок не веде (ревізія 2026-10-03). Тотожність тепер
// така: внесено в інструменти = куплено − дохід − повернуте тіло −
// переведене в резерв.
type periodMoney struct {
	// IncomeUAH — заробіток; тіло погашень і вкладів — поруч, своїм полем:
	// гроші, що повернулись, доходом не є.
	IncomeUAH    state.Money `json:"income_uah"`
	PrincipalUAH state.Money `json:"principal_uah,omitzero"`
	PurchaseUAH  state.Money `json:"purchased_uah"`
	// MovedUAH — лоти портфеля, переведені в резерв: ні покупка, ні продаж.
	// Ті самі гроші стоять плюсом в OutsideUAH.
	MovedUAH state.Money `json:"moved_uah,omitzero"`
	// ContribUAH — внесено в інструменти нетто; OutsideUAH — у подушку й
	// цілі; OwnUAH — «внесено своїх» разом, те саме означення, що в плитки
	// «Цей місяць».
	ContribUAH state.Money `json:"contributed_uah"`
	OutsideUAH state.Money `json:"outside_uah"`
	OwnUAH     state.Money `json:"own_uah"`
}

// periodMoneyOf — periodMoney з підсумку проміжку. Одне місце на «Місяць»
// і «Рік»: дві сторінки, ті самі поля.
func periodMoneyOf(sum engine.CashSummary) periodMoney {
	return periodMoney{
		IncomeUAH:    sum.Money(sum.Income),
		PrincipalUAH: sum.Money(sum.Principal),
		// Знак перевертається тут: у підсумку покупки віднімаються, і мінус
		// на мінусі читався б як помилка.
		PurchaseUAH: sum.Money(-sum.Purchase),
		MovedUAH:    sum.Money(sum.Moved),
		ContribUAH:  sum.Money(sum.Contrib()),
		OutsideUAH:  sum.Money(sum.Outside),
		OwnUAH:      sum.Money(sum.Own()),
	}
}

// periodRow — один вимір «було → стало».
type periodRow struct {
	Key   string `json:"key"`
	Label string `json:"label"`
	// У валюті звітності «було» перекладається курсом дати першого знімка,
	// «стало» — другого (дати лежать у батьківській periodStructure), а
	// дельта — різниця перекладених (present: asof, diff): за місяць курс
	// рухається, і саме цей рух — частина відповіді.
	Before state.Money `json:"before" money:"asof=from_date"`
	After  state.Money `json:"after" money:"asof=to_date"`
	Delta  state.Money `json:"delta" money:"diff=after,before"`
}

// periodStructure — з чого складався портфель на початку періоду і з чого
// на кінці.
//
// FromDate/ToDate — СПРАВЖНІ дати знімків, а не межі періоду. Демон міг
// лежати, знімка рівно на 1 число могло не бути, і мовчазна підстановка
// сусіднього дня зробила б із дірки в даних результат місяця. Той самий
// прийом, що в engine/fx_asof.go: дату, за якою рахували, називають уголос.
type periodStructure struct {
	FromDate     string      `json:"from_date"`
	ToDate       string      `json:"to_date"`
	Rows         []periodRow `json:"rows"`
	USDShareFrom float64     `json:"usd_share_from"`
	USDShareTo   float64     `json:"usd_share_to"`
	// Частка EUR — пара до доларової, але з сентинелом: до міграції 0061
	// колонки не було, і в старих знімках стоїть −1 бп, тобто −0.01 тут.
	// Затирати його нулем НЕ можна — 0 % це законна частка («євро
	// немає»), — тож відповідь везе знак як є, а рядок малює чи мовчить
	// уже фронтенд. Те саме правило, що над kept нижче: те, чого не було
	// ні на початку, ні в кінці, з екрана зникає.
	EURShareFrom float64 `json:"eur_share_from"`
	EURShareTo   float64 `json:"eur_share_to"`
}

// periodNeed — внесене в інструменти проти «Треба» того місяця. Мірка й обидві
// ознаки — engine.MonthMeasure, і валюта в обох сум уже звітності.
type periodNeed struct {
	NeedUAH    state.Money `json:"need_uah"`
	ContribUAH state.Money `json:"contributed_uah"`
	// DonePct немає за GapOnly: відсоток від нестачі понад план нічого не каже —
	// гроші плану у внесеному є, а в ній немає.
	DonePct *int `json:"done_pct,omitempty"`
	// NeedOn — дата знімка, з якого взято «Треба»: мету міняють, і сьогоднішня
	// не є тією, що діяла в тому місяці.
	NeedOn     string `json:"need_on"`
	GapOnly    bool   `json:"gap_only,omitempty"`
	PlanEnough bool   `json:"plan_enough,omitempty"`
}

// periodDecisions — рішення місяця: що обрано й за чиєю порадою.
//
// Місяць тут — за днем ЗАПИСУ (made_on), а не покупки: рейтинг фіксується
// тієї хвилини, коли його питали (0035). Тому рішень може не бути й у місяці з
// покупками — їх записано пізніше або ще до того, як журнал зʼявився.
type periodDecisions struct {
	// Count і Followed — про ПОКУПКИ. Рухи в подушку сюди не входять і
	// мають свою пару: аргумент той самий, що в DecisionsSummary, і
	// зводити їх в одне число не можна там і тут однаково.
	Count      int     `json:"count"`
	Followed   int     `json:"followed"`
	VsTopPPAvg float64 `json:"vs_top_pp_avg,omitempty"`
	// ReserveCount / ReserveForgonePctAvg — рухи в матрац за той самий
	// місяць і дохідність доступного в ті хвилини. Не «втрачене».
	ReserveCount         int     `json:"reserve_count,omitempty"`
	ReserveForgonePctAvg float64 `json:"reserve_forgone_pct_avg,omitempty"`
	// GoalCount / GoalForgonePctAvg — те саме для цілей накопичення, і теж
	// окремою парою: подушку тримають, щоб НЕ витратити, ціль — щоб
	// витратити, і місяць мусить уміти сказати це нарізно.
	GoalCount         int     `json:"goal_count,omitempty"`
	GoalForgonePctAvg float64 `json:"goal_forgone_pct_avg,omitempty"`
	// Rows — усі рядки місяця, подушку й цілі ВКЛЮЧНО: у таблиці вид
	// підписаний, і сховати з неї половину рішень заради чистого знаменника
	// означало б відповісти на «що я вирішив у серпні» неповно.
	Rows []engine.DecisionRow `json:"rows,omitempty"`
	Note string               `json:"note,omitempty"`
}

type periodResp struct {
	From string `json:"from"`
	// To — дата області (present: asof) для гривневих рішень. Гроші періоду,
	// простій і «Треба» презентера не потребують: вони вже у валюті звітності.
	To    string      `json:"to" money:"asof"`
	Money periodMoney `json:"money"`
	// IdleUAH — скільки з того, що надійшло У ЦЬОМУ місяці (дохід разом із
	// повернутим тілом: купує й те, й те), до кінця місяця не пішло в діло.
	// Саме місячна відповідь, а не всесвітня:
	// гроші могли піти в діло наступного числа, і рядок каже про місяць,
	// а не про долю цих грошей узагалі.
	IdleUAH       state.Money      `json:"idle_uah"`
	Structure     *periodStructure `json:"structure,omitempty"`
	StructureNote string           `json:"structure_note,omitempty"`
	Need          *periodNeed      `json:"need,omitempty"`
	NeedNote      string           `json:"need_note,omitempty"`
	Decisions     periodDecisions  `json:"decisions"`
}

// idleInputs — надходження доходу й покупки проміжку для «доходу без діла»: одне
// правило на «Місяць» і «Рік».
//
// Покупка — лише рядок, що СПИСУЄ гроші. У кошику FlowPurchase лежить і
// зворотний рух — виручка продажу паперу, гроші розірваного вкладу, — з
// плюсом; перевернутий у «покупку» зі знаком мінус, він ставав для
// IdleIncome надходженням, і продаж на 50 000 без нових покупок робив
// період «доходом без діла» на 50 000. Головне зведення продажів туди
// теж не бере (state_builder.go, incomeEvents): це вихід із позиції, а
// не заробіток.
//
// Покупки одного дня зводяться НЕТТО, перш ніж відкинути плюсові: пара
// конвертації фонду — продаж і купівля того самого дня, і без зведення
// купівля-нога лишалась би сама й з'їдала б дохід без діла на всю суму
// переставлених між фондами грошей.
func idleInputs(rows []engine.FlowEvent) (income, buys []domain.CashEvent) {
	net := map[domain.Date]int64{}
	var days []domain.Date
	buy := func(on domain.Date, v int64) {
		if _, ok := net[on]; !ok {
			days = append(days, on)
		}
		net[on] += v
	}
	for _, e := range rows {
		switch {
		case e.FromReserve:
			// Папір за готівку резерву доходу не витратив.
		case e.Kind == engine.FlowIncome:
			income = append(income, domain.CashEvent{Date: e.Date, Amount: e.Amount})
		case e.Kind == engine.FlowPurchase:
			buy(e.Date, e.Amount)
		case e.Bought:
			buy(e.Date, -e.Amount)
		}
	}
	for _, d := range days {
		if net[d] < 0 {
			buys = append(buys, domain.CashEvent{Date: d, Amount: -net[d]})
		}
	}
	return income, buys
}

// handlePeriod — GET /api/period?month=YYYY-MM.
//
// Типово — МИНУЛИЙ календарний місяць, а не поточний: підсумок має сенс
// для закритого періоду, а незакритий щодня показував би інше число й
// читався б як «місяць провалюється». Поточний доступний явним ?month —
// заборони немає, є замовчування.
func (s *Server) handlePeriod(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	now := time.Now()
	today := domain.NewDate(now)
	month := r.URL.Query().Get("month")
	if month == "" {
		month = string(lastClosedMonth(today))[:7]
	}
	from, to, err := monthBounds(month)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}

	log, err := s.CashEvents(ctx)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	sum := engine.SummarizeCash(log, from, to)
	out := periodResp{From: string(from), To: string(to), Money: periodMoneyOf(sum),
		IdleUAH: sum.Money(domain.IdleIncome(idleInputs(sum.Rows)))}

	snaps, err := s.snapshotsTill(ctx, from, to, now)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	out.Structure, out.StructureNote = periodStructureOf(snaps, from, "місяць", "місяця")
	out.Need, out.NeedNote = periodNeedOf(log.MeasureByMonth(snaps), month, sum)

	list, err := s.st.ListDecisions(ctx)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	out.Decisions = periodDecisionsOf(list, from, to, "місяць")
	if err := s.PresentLog(ctx, &out, log); err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

// snapshotsTill — знімки проміжку й ті, що до нього, за датою. Коли від останнього перед
// from відлічувати не можна (KnownTill), їх немає.
//
// ПРОМІЖОК, ЩО ЩЕ ТРИВАЄ, закінчується станом НА ЗАРАЗ, а не сьогоднішнім
// ранковим знімком: рухи грошей беруться по цю хвилину, і покупка, записана
// вдень, стояла б у «внесено» і не стояла в «стало». До того ж ранкова гривня
// ділилась би на найновіший курс (НБУ вдень дає завтрашній), і «стало»
// розходилось би з капіталом у шапці.
func (s *Server) snapshotsTill(ctx context.Context, from, to domain.Date, now time.Time) ([]store.Snapshot, error) {
	today := domain.NewDate(now)
	live := !to.Before(today)
	if live {
		to = today.AddDays(-1)
	}
	snaps, err := s.st.ListSnapshots(ctx, "", to)
	if err != nil {
		return nil, err
	}
	n := sort.Search(len(snaps), func(i int) bool { return !snaps[i].Date.Before(from) })
	before, err := s.KnownTill(ctx, snaps[:n], today)
	if err != nil {
		return nil, err
	}
	if snaps = append(before, snaps[n:]...); !live {
		return snaps, nil
	}
	doc, err := s.BuildState(ctx, now)
	if err != nil {
		return nil, err
	}
	return append(snaps, store.SnapshotOf(today, doc)), nil
}

// monthBounds — межі календарного місяця «YYYY-MM».
func monthBounds(month string) (domain.Date, domain.Date, error) {
	if len(month) != 7 || month[4] != '-' {
		return "", "", fmt.Errorf("місяць має вигляд YYYY-MM, а не %q", month)
	}
	from, err := domain.ParseDate(month + "-01")
	if err != nil {
		return "", "", fmt.Errorf("місяць має вигляд YYYY-MM, а не %q", month)
	}
	return from, from.AddMonths(1).AddDays(-1), nil
}

// periodStructureOf — знімки на межах періоду й різниця між ними.
//
// Відкритий знімок — останній ДО початку періоду: саме він описує стан, з
// якого місяць почався. Закритий — останній у межах періоду, а доки період
// триває — стан на зараз (snapshotsTill). Коли ні того, ні того немає,
// розділ мовчить із названою причиною: порожня таблиця «було → стало» з
// нулями стверджувала б, що капітал був нульовим.
func periodStructureOf(snaps []store.Snapshot, from domain.Date, acc, gen string) (*periodStructure, string) {
	var before, after *store.Snapshot
	for i := range snaps {
		sn := snaps[i]
		if sn.Date.Before(from) {
			before = &snaps[i]
			continue
		}
		after = &snaps[i]
	}
	if after == nil {
		return nil, "знімків за цей " + acc + " немає — застосунок тоді ще не працював"
	}
	if before == nil {
		return nil, "немає знімка до початку " + gen + ", тож порівнювати немає з чим"
	}
	row := func(key, label string, b, a int64) periodRow {
		return periodRow{Key: key, Label: label,
			Before: state.Minor(b, money.UAH), After: state.Minor(a, money.UAH),
			Delta: state.Minor(a-b, money.UAH)}
	}
	// Капітал — у ОДНАКОВОМУ складі на обох кінцях (SnapshotCapitalPair), і
	// рядок купона — лише коли його знають обидва знімки: місяць міграції
	// 0063 інакше показав би весь накопичений купон приростом.
	capB, capA := engine.SnapshotCapitalPair(*before, *after)
	var accB, accA int64
	if engine.AccruedKnown(*before) && engine.AccruedKnown(*after) {
		accB, accA = before.AccruedUAH, after.AccruedUAH
	}
	// Імена рядків — за складом колонок знімка, а не за плитками «Структури».
	// У колонці накопиченого лежать купони РАЗОМ із відсотками вкладів, а у
	// вкладах — саме тіло (store.SnapshotOf). Під іменами «Накопичений купон»
	// і «Вклади» обидва рядки сперечалися з плитками, де все навпаки:
	// різниця та сама, лише з різними знаками. Перекласти відсотки назад у
	// вклади не можна: минулі знімки поділу не знають, і «було → стало»
	// показало б вигаданий стрибок.
	out := &periodStructure{
		FromDate:     string(before.Date),
		ToDate:       string(after.Date),
		USDShareFrom: domain.Round2(float64(before.USDShareBP) / 100),
		USDShareTo:   domain.Round2(float64(after.USDShareBP) / 100),
		EURShareFrom: domain.Round2(float64(before.EURShareBP) / 100),
		EURShareTo:   domain.Round2(float64(after.EURShareBP) / 100),
		Rows: []periodRow{
			row("capital", "Капітал", capB, capA),
			row("bonds", "ОВДП (номінал)", before.NominalUAHEq, after.NominalUAHEq),
			row("accrued", "Накопичені купони й відсотки", accB, accA),
			row("funds", "Фонди", before.FundsUAH, after.FundsUAH),
			row("deposits", "Вклади (тіло)", before.DepositsUAH, after.DepositsUAH),
			row("npf", "НПФ", before.NPFUAH, after.NPFUAH),
			row("reserve", "Резерв", before.ReserveUAH, after.ReserveUAH),
			row("goals", "Цілі накопичення", before.GoalsUAH, after.GoalsUAH),
		},
	}
	// Вид, якого не було ні на початку, ні на кінці, з таблиці зникає:
	// рядок «Фонди 0 → 0» не є фактом про місяць, це просто інструмент,
	// якого в тебе немає. Капітал лишається завжди — він і є підсумком.
	kept := out.Rows[:1]
	for _, r := range out.Rows[1:] {
		if r.Before.Major() != 0 || r.After.Major() != 0 {
			kept = append(kept, r)
		}
	}
	out.Rows = kept
	return out, ""
}

// periodNeedOf — «Треба» того місяця проти внесеного В ІНСТРУМЕНТИ: резерв і цілі
// до мети не ведуть. Те саме число за той самий місяць дають смужка «Року»
// (engine.BuildStreak) і month_progress_pct документа.
func periodNeedOf(measures map[string]engine.MonthMeasure, month string, sum engine.CashSummary) (*periodNeed, string) {
	ms, ok := measures[month]
	if !ok {
		return nil, "скільки тоді треба було на мету, не записано, тож міряти внесене нема від чого"
	}
	out := &periodNeed{
		NeedUAH:    sum.Money(ms.Amount),
		ContribUAH: sum.Money(sum.Contrib()),
		NeedOn:     string(ms.On), GapOnly: ms.GapOnly, PlanEnough: ms.PlanEnough,
	}
	if !ms.GapOnly {
		pct := domain.ProgressPct(sum.Contrib(), ms.Amount)
		out.DonePct = &pct
	}
	return out, ""
}

// periodDecisionsOf — рішення, ухвалені в цьому періоді; acc — його назва
// («місяць», «рік») для примітки.
//
// Зведення тут БЕЗ порога DecisionsMinRows, і це не суперечність із
// сусіднім розділом. Там зведення відповідає на «який режим рейтингу мені
// підходить» — висновок, який на трьох рядках був би шумом. Тут же
// питання інше й дрібніше: що я купив цього місяця і чи це були верхні
// рядки. На нього два рішення відповідають чесно, бо це переказ, а не
// висновок.
func periodDecisionsOf(list []store.Decision, from, to domain.Date, acc string) periodDecisions {
	out := periodDecisions{}
	var sum, forgone, goalForgone float64
	var withTop int
	for _, d := range list {
		if d.MadeOn.Before(from) || d.MadeOn.After(to) {
			continue
		}
		row := engine.DecisionBase(d)
		out.Rows = append(out.Rows, row)
		if d.Kind == engine.DecisionKindReserve {
			out.ReserveCount++
			forgone += row.ForgonePct
			continue
		}
		if d.Kind == engine.DecisionKindGoal {
			out.GoalCount++
			goalForgone += row.ForgonePct
			continue
		}
		out.Count++
		if row.RankPos == 1 {
			out.Followed++
		}
		if row.TopLabel != "" {
			sum += row.VsTopPP
			withTop++
		}
	}
	if withTop > 0 {
		out.VsTopPPAvg = domain.Round2(sum / float64(withTop))
	}
	if out.ReserveCount > 0 {
		out.ReserveForgonePctAvg = domain.Round2(forgone / float64(out.ReserveCount))
	}
	if out.GoalCount > 0 {
		out.GoalForgonePctAvg = domain.Round2(goalForgone / float64(out.GoalCount))
	}
	// Не «нічого не куплено»: журнал знає про рішення, а не про покупки, і в
	// місяці з покупками такий напис сперечався б із «Рухом грошей» вище.
	if len(out.Rows) == 0 {
		out.Note = "рішень за цей " + acc + " не записано"
	}
	return out
}
