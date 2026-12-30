// «Машина часу»: одна стрічка від першого запису до дати мети — що було, що
// є і що буде.
//
// МИНУЛЕ — З ЖУРНАЛІВ, А НЕ ЗІ ЗНІМКІВ. Знімки починаються з дня
// встановлення, а журнал — з першої покупки, хай і внесеної заднім числом.
// Рухи й вартість по днях уже вміє історія позиції (position_history.go);
// тут вона складена по всіх позиціях на кінець кожного місяця. Тому крива
// може не збігтися зі знімком того дня: виправлена операція виправляє й
// минуле, а знімок лишається тим, що було записано.
//
// МАЙБУТНЄ — ТА САМА ЛІНІЯ, ЩО В «ПРОГНОЗІ КАПІТАЛУ» (outlook.go, обсяг «усі
// гроші»). Другої моделі тут немає, і дати рубежів, мети й фінансової
// незалежності беруться звідти ж, звідки їх бере прогноз.
//
// РУБЕЖІ СТОЯТЬ НА ДРУГІЙ ЛІНІЇ — вартості без резерву й цілей (Portfolio):
// саме її міряють мета й проміжні цілі. На лінії всіх грошей позначка мети
// висіла б там, де сума вже в півтора раза більша за неї.
//
// НА СТИКУ — відома нерівність: минуле стоїть у грошах свого дня, а майбутнє
// — у сьогоднішніх. Її названо в поясненні на сторінці.
//
// ВНЕСЕНЕ Й НАРОСЛЕ. Внесене — гроші, що перейшли межу портфеля, нетто:
// куплене мінус усе, що повернулось, разом із виплатами. Наросле — решта
// вартості, тож купон, забраний у життя, лишається заробленим. У майбутньому
// до сьогоднішнього внесеного додаються внески темпу, а наросле — знову
// решта.
//
// ВНЕСОК, ЩО РОСТЕ З КУРСОМ (indexed) — єдине, чим стрічка може відійти від
// «Прогнозу капіталу». Сталі гривні за десять років втрачають чи не половину
// ваги, і саме це, а не відсутність складного відсотка, випрямляє лінію.
// Рубежі тоді теж рахуються з такого внеску, інакше мета стояла б не там, де
// її сягає намальована лінія.
//
// ВАЛЮТА — одразу валюта звітності, без презентера, з доводу в шапці
// position_history.go: внесок мусить іти курсом свого дня, а не дня точки.
package engine

import (
	"cmp"
	"context"
	"slices"
	"strconv"
	"time"

	money "github.com/Rhymond/go-money"

	"github.com/ODDsama/oddinvest/internal/domain"
	"github.com/ODDsama/oddinvest/internal/state"
)

const (
	timelineMinMonths = 60
	// timelineTail — скільки показувати після останньої події: мета впритул
	// до краю читалась би як кінець прогнозу.
	timelineTail = 12
)

// Події стрічки, яких немає серед видів руху з position_history.go.
const (
	eventMoved     = "moved"     // лот портфеля переведено в резерв
	eventDrawn     = "drawn"     // куплено за готівку резерву
	eventMatures   = "matures"   // повернеться тіло паперу чи вкладу
	eventDebt      = "debt"      // останній платіж розстрочки
	eventMilestone = "milestone" // проміжна ціль капіталу
	eventGoal      = "goal"      // мета капіталу
	eventFreedom   = "freedom"   // дохід покриває цільовий
)

// timelineBands — порядок смуг: що працює → що ні. Ключі ті самі, що в
// розрізі прогнозу за видами.
var timelineBands = []string{kindBonds, kindFunds, kindNPF, kindDeposits, bandNew, bandOutside}

// TimeEvent — що сталося чи станеться того місяця. Amount додатна,
// напрямок каже Kind.
type TimeEvent struct {
	Kind   string      `json:"kind"`
	Label  string      `json:"label"`
	Amount state.Money `json:"amount,omitzero"`
}

// TimePoint — кінець місяця в минулому, сьогодні або день через N місяців.
type TimePoint struct {
	Date  domain.Date `json:"date"`
	Value state.Money `json:"value"`
	// Portfolio — те саме без резерву й цілей.
	Portfolio state.Money `json:"portfolio"`
	// Put / Grown у майбутньому є лише за темпом: внесків на лінії плану
	// прогноз окремо не рахує.
	Put   state.Money `json:"put"`
	Grown state.Money `json:"grown"`
	// GrownPct — яку частку вартості наростило, %. Порожньо, коли ділити
	// нема на що або портфель у мінусі.
	GrownPct *float64 `json:"grown_pct,omitempty"`
	// Income — у минулому: скільки виплачено за місяць; у майбутньому:
	// скільки можна буде забирати щомісяця, не проїдаючи тіла.
	Income state.Money `json:"income"`
	// Low / High — гірший і кращий ринок, лише в майбутньому й лише за темпом.
	Low    state.Money `json:"low,omitzero"`
	High   state.Money `json:"high,omitzero"`
	Events []TimeEvent `json:"events"`
}

// TimeBand — смуга складу, індекси ті самі, що в Points.
type TimeBand struct {
	Key    string        `json:"key"`
	Values []state.Money `json:"values"`
}

// TimelineDoc — відповідь GET /api/timeline.
type TimelineDoc struct {
	// Points порожні, коли в портфелі ще нічого не сталося.
	Points []TimePoint `json:"points"`
	// Today — індекс сьогоднішньої точки: до неї минуле, після — прогноз.
	Today int        `json:"today"`
	Bands []TimeBand `json:"bands"`
	// Origin — та сама вартість двома смугами: внесене й наросле. Коли
	// портфель у мінусі, внесене обрізане вартістю: смуги складаються в
	// лінію завжди. Порожньо без темпу: внесків на лінії плану немає.
	Origin []TimeBand `json:"origin"`
	// Pace — прогноз іде за виміряним темпом; false — темпу немає, і лінія
	// стоїть на самому плані доходу.
	Pace bool `json:"pace"`
	// Indexed — внесок росте разом із курсом, а не стоїть сталою сумою.
	Indexed bool `json:"indexed"`
	// Missing — папери, яких немає в довіднику: їхньої вартості по днях не
	// порахувати, тож у минулому їх немає зовсім.
	Missing []string `json:"missing"`
}

// Ключі смуг TimelineDoc.Origin.
const (
	originPut   = "put"
	originGrown = "grown"
)

// timelineItem — одна позиція: чия вона смуга і як її назвати в події.
type timelineItem struct {
	item, band, label string
	hs                historySource
}

// timelineItems — усе, що в портфелі є чи колись було.
func timelineItems(src *sources, today domain.Date) (items []timelineItem, missing []string, err error) {
	seen := map[string]bool{}
	add := func(item, band, label string) {
		if err != nil || seen[item] {
			return
		}
		seen[item] = true
		hs, herr := historyOf(src, item, today)
		switch {
		case herr != nil:
			err = herr
		case hs.note != "":
			missing = append(missing, label)
		case len(hs.moves) > 0:
			items = append(items, timelineItem{item, band, label, hs})
		}
	}
	for _, l := range src.lots {
		add("bond:"+l.ISIN, kindBonds, l.ISIN)
	}
	for _, op := range src.fundOps {
		add("fund:"+op.Fund, kindFunds, op.Fund)
	}
	for _, a := range src.npfAccounts {
		add("npf:"+a.Name, kindNPF, a.Name)
	}
	for _, d := range src.termDeposits {
		// Вклад резерву чи цілі вже сидить у їхній історії.
		if !d.Earmarked() {
			add("deposit:"+strconv.FormatInt(d.ID, 10), kindDeposits, depositLabel(d))
		}
	}
	add("reserve", bandOutside, "резерв")
	for _, g := range src.goals {
		add("goal:"+strconv.FormatInt(g.ID, 10), bandOutside, "ціль «"+g.Name+"»")
	}
	return items, missing, err
}

// firstMove — день найдавнішого руху; порожньо — рухів немає.
func firstMove(items []timelineItem) (first domain.Date) {
	for _, it := range items {
		for _, mv := range it.hs.moves {
			if first == "" || mv.day.Before(first) {
				first = mv.day
			}
		}
	}
	return first
}

func depositLabel(d domain.Deposit) string {
	if d.Bank == "" {
		return "вклад"
	}
	return "вклад " + d.Bank
}

// timelineRow — точка до перетворення на гроші, мінорні у валюті звітності.
type timelineRow struct {
	date               domain.Date
	value, put, income int64
	low, high          int64
	bands              map[string]int64
	events             []TimeEvent
	eventMinor         map[[2]string]int64
}

// timelinePast — кінець кожного місяця від першого руху й сьогодні.
func timelinePast(items []timelineItem, conv historyConv, today domain.Date) []timelineRow {
	var rows []timelineRow
	for m := MonthOffsetRaw(today, firstMove(items)); m < 0; m++ {
		// Нульовий день місяця — останній день попереднього.
		end := time.Date(today.Year(), today.Month()+time.Month(m)+1, 0, 0, 0, 0, 0, time.UTC)
		rows = append(rows, timelineRow{date: domain.NewDate(end)})
	}
	rows = append(rows, timelineRow{date: today})

	for i := range rows {
		rows[i].bands, rows[i].eventMinor = map[string]int64{}, map[[2]string]int64{}
	}
	for _, it := range items {
		for i := range rows {
			for cur, v := range it.hs.value(rows[i].date) {
				u := conv(v, cur, rows[i].date)
				rows[i].value += u
				rows[i].bands[it.band] += u
			}
		}
		for _, mv := range it.hs.moves {
			i := len(rows) - 1 + MonthOffsetRaw(today, mv.day)
			if mv.day.After(today) || i < 0 {
				continue
			}
			v := conv(mv.minor, mv.Currency, mv.day)
			switch mv.Kind {
			case moveAdded:
				rows[i].put += v
			case moveRemoved:
				rows[i].put -= v
			case movePayout:
				rows[i].put -= v
				rows[i].income += v
			case moveEarned:
				rows[i].income += v
			}
			// Гроші, що перейшли між портфелем і резервом, ніхто не вносив і
			// не забирав: дві ноги — одна подія, і називає її куплене, а не
			// резерв.
			switch {
			case mv.Kind == moveEarned:
			case mv.moved && mv.Kind == moveRemoved:
				rows[i].eventMinor[[2]string{eventMoved, it.label}] += v
			case mv.moved:
			case mv.fromReserve && mv.Kind == moveAdded:
				rows[i].eventMinor[[2]string{eventDrawn, it.label}] += v
			case mv.fromReserve:
			default:
				rows[i].eventMinor[[2]string{mv.Kind, it.label}] += v
			}
		}
	}
	for i := 1; i < len(rows); i++ {
		rows[i].put += rows[i-1].put
	}
	return rows
}

// timelineLandmarks — рубежі на лінії прогнозу: місяць від сьогодні → подія.
// Суми — у гривні, перекладає їх Timeline. Досягнуте вже (−1) і недосяжне (0) рубежем на дорозі не є.
//
// УСІ — З ОДНИХ РУКАВІВ, тих самих, якими йде лінія: за темпом, а без нього —
// самим планом доходу (buildOutlook). Рубіж із факту поруч із метою за внеском,
// підібраним під неї, стояв би пізніше за мету, яка за ним.
func timelineLandmarks(in projectionInput) map[int][]TimeEvent {
	out := map[int][]TimeEvent{}
	add := func(months int, kind, label string, sum state.Money) {
		if months > 0 && months <= OutlookMonths {
			out[months] = append(out[months], TimeEvent{Kind: kind, Label: label, Amount: sum})
		}
	}
	f := newSleeveFactory(in)
	sl := f.build(0, 0)
	if in.hasPace() {
		sl = f.buildPlanFree(in.ActualMonthly, 0)
	}
	reach := func(sum float64) int {
		return domain.MonthsToReachSleeves(sl, in.Deval, sum, goalHorizonMonths)
	}
	prj := buildProjection(in)
	for _, m := range prj.Milestones {
		add(reach(m.AmountUAH.Major()), eventMilestone, m.Name, m.AmountUAH)
	}
	if g := in.Settings.GoalAmountUAH; g != nil && *g > 0 {
		add(reach(*g), eventGoal, "", state.Major(*g, money.UAH))
	}
	if ind := prj.Independence; ind != nil {
		add(domain.MonthsToIncomeSleeves(sl, in.Deval, ind.TargetUAH.Major(), goalHorizonMonths),
			eventFreedom, "", ind.TargetUAH)
	}
	return out
}

// Timeline складає стрічку; indexed — внесок росте разом із курсом.
func (e *Engine) Timeline(ctx context.Context, now time.Time, indexed bool) (*TimelineDoc, error) {
	today := domain.NewDate(now)
	out := &TimelineDoc{Points: []TimePoint{}, Bands: []TimeBand{},
		Origin: []TimeBand{}, Missing: []string{}, Indexed: indexed}
	src, err := e.loadSources(ctx, today)
	if err != nil {
		return nil, err
	}
	items, missing, err := timelineItems(src, today)
	if err != nil {
		return nil, err
	}
	out.Missing = append(out.Missing, missing...)
	if len(items) == 0 {
		return out, nil
	}
	conv := src.day.conv
	tap, err := e.realProjectionTap(ctx, now)
	if err != nil {
		return nil, err
	}
	tap.in.ContribIndexed = indexed

	rows := timelinePast(items, conv, today)
	out.Today, out.Pace = len(rows)-1, tap.in.hasPace()
	marks := timelineLandmarks(tap.in)
	// Дохід, що покриває життя, стрічки не подовжує: він буває на десятки
	// років далі за мету, і минуле поруч із ним стискалось би в риску.
	horizon := timelineMinMonths
	for m, events := range marks {
		if events[0].Kind != eventFreedom {
			horizon = max(horizon, m+timelineTail)
		}
		for i := range events {
			events[i].Amount = state.Minor(conv(events[i].Amount.Minor(), money.UAH, today), src.report)
		}
	}
	horizon = min(horizon, OutlookMonths)

	// Прогноз — у гривні; у валюту звітності йде сьогоднішнім курсом.
	uah := func(v state.Money) int64 { return conv(v.Minor(), money.UAH, today) }
	look := buildOutlook(tap, horizon, OutlookAll)
	putNow := rows[out.Today].put
	for m := 1; m < len(look.Points); m++ {
		p := look.Points[m]
		r := timelineRow{date: p.Date, value: uah(p.Amount), income: uah(p.Income),
			low: uah(p.Low), high: uah(p.High), bands: map[string]int64{},
			events: marks[m], eventMinor: map[[2]string]int64{}}
		if out.Pace {
			// Самі внески, без старту: він у прогнозі разом із тим, що вже
			// наросло, а тут внесене до сьогодні пораховано з рухів.
			r.put = putNow + uah(p.Contributed) - uah(look.Points[0].Contributed)
		} else {
			r.value, r.income = uah(p.Plan), uah(p.IncomePlan)
		}
		for _, b := range look.ByKind {
			r.bands[b.Key] = uah(b.Values[m])
		}
		rows = append(rows, r)
	}

	ahead, err := futureIncome(src, today)
	if err != nil {
		return nil, err
	}
	at := func(on domain.Date) *timelineRow {
		if i := out.Today + MonthOffsetRaw(today, on); !on.Before(today) && i < len(rows) {
			return &rows[i]
		}
		return nil
	}
	for k, flows := range ahead {
		for _, f := range flows {
			if r := at(f.Date); r != nil && f.Principal > 0 {
				r.eventMinor[[2]string{eventMatures, f.Label}] += conv(f.Principal, k.Currency, today)
			}
		}
	}
	for _, d := range src.debts {
		if s := domain.InstallmentSchedule(d); !d.Closed() && !d.IsCard() && len(s) > 0 {
			if r := at(s[len(s)-1].Date); r != nil {
				r.events = append(r.events, TimeEvent{Kind: eventDebt, Label: d.Name})
			}
		}
	}
	out.fill(rows, src.report)
	return out, nil
}

// fill — рядки в гроші валюти звітності.
func (d *TimelineDoc) fill(rows []timelineRow, report string) {
	m := func(v int64) state.Money { return state.Minor(v, report) }
	for i := range rows {
		r := &rows[i]
		p := TimePoint{Date: r.date, Value: m(r.value), Portfolio: m(r.value - r.bands[bandOutside]), Put: m(r.put),
			Income: m(r.income), Low: m(r.low), High: m(r.high),
			Events: append([]TimeEvent{}, r.events...)}
		if i <= d.Today || d.Pace {
			p.Grown = m(r.value - r.put)
			if r.value > 0 && r.value >= r.put {
				// Забрано більше, ніж внесено, — наросле все, а не 120 %.
				pct := domain.Round2(min(float64(r.value-r.put)/float64(r.value)*100, 100))
				p.GrownPct = &pct
			}
		}
		var dated []TimeEvent
		for id, v := range r.eventMinor {
			if v != 0 {
				dated = append(dated, TimeEvent{Kind: id[0], Label: id[1], Amount: m(v)})
			}
		}
		slices.SortFunc(dated, func(a, b TimeEvent) int {
			return cmp.Or(b.Amount.Cmp(a.Amount), cmp.Compare(a.Kind, b.Kind), cmp.Compare(a.Label, b.Label))
		})
		p.Events = append(p.Events, dated...)
		d.Points = append(d.Points, p)
	}
	if d.Pace {
		put := TimeBand{Key: originPut, Values: make([]state.Money, len(rows))}
		grown := TimeBand{Key: originGrown, Values: make([]state.Money, len(rows))}
		for i := range rows {
			v := max(0, min(rows[i].put, rows[i].value))
			put.Values[i], grown.Values[i] = m(v), m(rows[i].value-v)
		}
		d.Origin = append(d.Origin, put, grown)
	}
	for _, key := range timelineBands {
		b, any := TimeBand{Key: key, Values: make([]state.Money, len(rows))}, false
		for i := range rows {
			v := rows[i].bands[key]
			b.Values[i] = m(v)
			any = any || v != 0
		}
		if any {
			d.Bands = append(d.Bands, b)
		}
	}
}
