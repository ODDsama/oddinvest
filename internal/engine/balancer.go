// «Балансир»: одна сума — куди вона піде, що стане з частками й коли
// портфель вирівняється сам, без продажів.
//
// ПРАВИЛО ОДНЕ НА ВЕСЬ ЗАСТОСУНОК, і живе воно не тут: splitBudgets
// (state_rebalance.go). Ним ділять розкладка надходження, маршрут і прогноз
// за видами. Доти розкладка вела гроші туди, де бракує, прогноз ділив рівно
// за частками, а картка показувала обидва числа поруч — і звести їх у
// голові не виходило (власник, 2026-12-23).
//
// Папери дає AllocatePlan, шлях — та сама симуляція, що й прогноз
// (kindPath). Власне тут — лише питання «а якщо сума чи повзунок інші».
package engine

import (
	"context"
	"math"
	"slices"
	"time"

	money "github.com/Rhymond/go-money"

	"github.com/ODDsama/oddinvest/internal/domain"
	"github.com/ODDsama/oddinvest/internal/fx"
	"github.com/ODDsama/oddinvest/internal/state"
)

const (
	// balancerMonths — далі двадцяти років «вирівняється» нічого не значить.
	balancerMonths = 240
	// balancerNearPP — від якої відстані до цілі частка вважається вирівняною:
	// цілі квитки точніше однаково не ляжуть.
	balancerNearPP = 1.0
)

// BalancerDoc — відповідь «Балансира» на суму й повзунок.
type BalancerDoc struct {
	AmountUAH state.Money `json:"amount_uah"`
	// LevelPct — яким повзунком пораховано; SavedLevelPct — яким ділить
	// решта застосунку.
	LevelPct      float64 `json:"level_pct"`
	SavedLevelPct float64 `json:"saved_level_pct"`
	// Month — звідки береться сума за замовчуванням; nil — плану доходу немає.
	Month      *BalancerMonth `json:"month"`
	Kinds      []BalancerRow  `json:"kinds"`
	Currencies []BalancerRow  `json:"currencies"`
	Papers     []allocLine    `json:"papers"`
	// ReserveUAH, GoalsUAH — скільки решти від паперів узяли резерв і цілі.
	// Своє за місяць вони вже дістали (Month), це понад нього.
	ReserveUAH state.Money `json:"reserve_uah,omitzero"`
	GoalsUAH   state.Money `json:"goals_uah,omitzero"`
	// RestUAH — на цілий папір не вистачило, і взяти нема кому; FreeUAH — цілі
	// за видами в сумі менші за 100%.
	RestUAH state.Money `json:"rest_uah,omitzero"`
	RestWhy string      `json:"rest_why,omitempty"`
	FreeUAH state.Money `json:"free_uah,omitzero"`
	FreeWhy string      `json:"free_why,omitempty"`
	Note    string      `json:"note,omitempty"`
	// Path — відхилення часток від цілей помісячно, якщо вносити таку суму
	// щомісяця.
	Path []BalancerPath `json:"path"`
	Hit  *BalancerHit   `json:"hit"`
}

// BalancerMonth — водоспад місяця: що прийде й куди розійдеться до паперів.
type BalancerMonth struct {
	Month      string         `json:"month"`
	IncomeUAH  state.Money    `json:"income_uah"`
	SpentUAH   state.Money    `json:"spent_uah,omitzero"` // витрати й обовʼязкове за боргами
	ReserveUAH state.Money    `json:"reserve_uah,omitzero"`
	Goals      []BalancerGoal `json:"goals"`
	AvailUAH   state.Money    `json:"avail_uah"`
}

// BalancerGoal — вирізка однієї цілі накопичення.
type BalancerGoal struct {
	Name     string      `json:"name"`
	UAH      state.Money `json:"uah"`
	ShortUAH state.Money `json:"short_uah,omitzero"` // чого бракує на місяць, щоб устигнути
}

// BalancerRow — один вид або валюта: зараз → після цієї суми → ціль.
type BalancerRow struct {
	Key       string      `json:"key"`
	NowPct    float64     `json:"now_pct"`
	AfterPct  float64     `json:"after_pct"`
	TargetPct float64     `json:"target_pct"`
	UAH       state.Money `json:"uah,omitzero"` // скільки з цієї суми йде сюди
	// SpillUAH — куплене цього виду мінус його бюджет: мінус — не вистачило
	// на цілий крок, плюс — виду дісталась чужа решта (allocTopUp). Разом із
	// ReserveUAH, GoalsUAH і RestUAH документа дає нуль.
	SpillUAH state.Money `json:"spill_uah,omitzero"`
	// GapUAH — скільки бракує до цілі сьогодні; UnitUAH — ціна одного паперу.
	GapUAH     state.Money `json:"gap_uah,omitzero"`
	UnitUAH    state.Money `json:"unit_uah,omitzero"`
	TransitUAH state.Money `json:"transit_uah,omitzero"`
	// Infeasible — один папір важить більше за всю цільову частку.
	Infeasible bool `json:"infeasible,omitempty"`
}

// BalancerPath — відхилення виду від цілі, п.п., на кожен місяць від
// сьогодні.
type BalancerPath struct {
	Key    string    `json:"key"`
	Values []float64 `json:"values"`
}

// BalancerHit — коли всі види стануть ближче ніж за balancerNearPP до цілі.
type BalancerHit struct {
	Months         int         `json:"months"`
	Month          string      `json:"month"`
	ContributedUAH state.Money `json:"contributed_uah"`
}

// Balancer — amountMinor у валюті cur; відʼємна сума — «скільки лишається
// цього місяця». level < 0 — збережений повзунок.
func (e *Engine) Balancer(ctx context.Context, now time.Time, amountMinor int64, cur string, level float64) (*BalancerDoc, error) {
	var tap projectionTap
	doc, err := e.buildReal(ctx, now, &tap)
	if err != nil {
		return nil, err
	}
	rates, err := e.Rates(ctx)
	if err != nil {
		return nil, err
	}
	sug, err := e.ReinvestSuggestions(ctx, now, doc)
	if err != nil {
		return nil, err
	}

	saved := splitLevel(doc.Settings)
	if level < 0 {
		level = saved
	}
	level = math.Min(1, level)
	month := balancerMonth(doc)
	var amount float64
	switch {
	case amountMinor >= 0:
		m, cerr := fx.ToUAH(money.New(amountMinor, cur), rates)
		if cerr != nil {
			return nil, BadRequestf("сума: %v", cerr)
		}
		amount = float64(m.Amount()) / 100
	case month != nil:
		amount = month.AvailUAH.Major()
	default:
		// Весь темп, а не лише те, що йде в папери: питання «куди дівати
		// нові гроші», і відповідь на нього ще попереду.
		amount = tap.pace
	}

	// Повзунок підставляється в КОПІЮ налаштувань: далі всі читають правило
	// звідти, як і завжди.
	set := state.SettingsDoc{}
	if doc.Settings != nil {
		set = *doc.Settings
	}
	pct := level * 100
	set.SplitLevelPct = &pct
	trial := *withKindRows(doc)
	trial.Settings = &set
	settleMonthCuts(&trial)

	out := &BalancerDoc{
		AmountUAH: state.Major(amount, money.UAH), LevelPct: pct, SavedLevelPct: saved * 100,
		Month: month, Papers: []allocLine{},
	}
	if amount > 0 {
		plan := AllocatePlan(&trial, sug, rates, ToMoneyJSON(money.New(int64(math.Round(amount*100)), money.UAH)),
			amount, AllocAllow{ReserveUAH: amount, GoalsUAH: amount}, money.UAH, e.NPFIDByName(ctx))
		out.Papers = plan.Lines
		out.GoalsUAH = plan.GoalsUAH
		if plan.Reserve != nil {
			out.ReserveUAH = plan.Reserve.AmountUAH
		}
		out.RestUAH, out.RestWhy, out.FreeUAH, out.FreeWhy, out.Note =
			plan.RestUAH, plan.RestWhy, plan.FreeUAH, plan.FreeWhy, plan.Note
	}
	out.Kinds, out.Currencies = balancerRows(&trial, out.Papers, rates, amount, level)
	out.Path, out.Hit = balancerPath(tap.in, out.Kinds, kindShares(&set), amount, level)
	return out, nil
}

// settleMonthCuts — документ, у якому резерв і цілі своє за місяць уже взяли.
//
// Сума «Балансира» — це гроші ПІСЛЯ них, тож першому проходу розкладки
// віддавати тут нічого. А решту від паперів вони беруть і тут, інакше
// «Балансир» казав би «лишиться 500 ₴» там, де розкладка тих самих грошей
// веде їх у резерв.
func settleMonthCuts(doc *state.Doc) {
	if doc.Reserve != nil {
		r := *doc.Reserve
		r.GapUAH, r.FillMovedUAH = r.GapUAH.Sub(r.FillNowUAH), r.FillMovedUAH.Add(r.FillNowUAH)
		r.FillOnlyUAH = state.Major(math.Max(0, r.FillOnlyUAH.Major()-r.FillNowUAH.Major()), money.UAH)
		r.FillNowUAH = state.Money{}
		doc.Reserve = &r
	}
	doc.Goals = slices.Clone(doc.Goals)
	for i := range doc.Goals {
		doc.Goals[i].Put(doc.Goals[i].FillNowUAH.Major())
	}
}

// balancerMonth — nil, коли плану доходу немає.
func balancerMonth(doc *state.Doc) *BalancerMonth {
	p := doc.MonthPlan
	if p == nil {
		return nil
	}
	out := &BalancerMonth{
		Month: p.Month, IncomeUAH: p.IncomeUAH.Add(p.ExtraUAH),
		SpentUAH: monthSpent(p),
		Goals:    []BalancerGoal{},
	}
	left := p.PlanUAH.Major() - goalsMonthUAH(doc.Goals)
	if doc.Reserve != nil {
		out.ReserveUAH = doc.Reserve.FillMonthUAH
		left -= out.ReserveUAH.Major()
	}
	for _, g := range doc.Goals {
		if g.DoneDate == "" && (g.FillMonthUAH.Major() > 0 || g.ShortMonthUAH.Major() > 0) {
			out.Goals = append(out.Goals, BalancerGoal{Name: g.Name, UAH: g.FillMonthUAH, ShortUAH: g.ShortMonthUAH})
		}
	}
	out.AvailUAH = state.Major(math.Max(0, left), money.UAH)
	return out
}

// monthSpent — що місяць забирає ще до резерву, цілей і паперів.
func monthSpent(p *state.MonthPlan) state.Money {
	return p.ExpenseUAH.Add(p.DebtFromPlanUAH).Add(p.PlannedUAH)
}

// monthIncome — надходження місяця: скільки з кожного доходить до портфеля й
// скільки з того забирають витрати, копійками.
//
// Витрати знімаються з усіх надходжень пропорційно: яке саме з них їх
// оплатить, план не знає. Читачів двоє — смуги під надходженнями (monthSplit)
// і розкладка (receiptKeep), — і друге правило дало б під одним рядком дві
// різні суми.
func monthIncome(items []monthItem, spentUAH state.Money) (in []monthItem, whole, spent []int64) {
	have, w := int64(0), []float64{}
	for _, it := range items {
		if v := int64(math.Round(it.UAH * 100)); !it.Expense && v > 0 {
			in, whole, w, have = append(in, it), append(whole, v), append(w, float64(v)), have+v
		}
	}
	return in, whole, splitByWeights(min(spentUAH.Minor(), have), w)
}

// kindBaseUAH — капітал, від якого міряються частки: без резерву й цілей.
func kindBaseUAH(doc *state.Doc) float64 {
	return doc.CapitalUAH.Major() - doc.ReserveUAH.Major() - doc.GoalsUAH.Major()
}

// splitKinds — скільки з amount дістається кожному рядку rebalance, у
// копійках. uses — дозвіл джерела; порожній — без обмежень.
func splitKinds(doc *state.Doc, amount, level float64, uses string) []int64 {
	rows := make([]state.RebalanceRow, len(doc.Rebalance))
	copy(rows, doc.Rebalance)
	for i := range rows {
		rows[i].MonthShareUAH, rows[i].MonthBalanceUAH = state.Money{}, state.Money{}
		if rows[i].Dimension == "kind" && allocKindForbidden(uses, rows[i].Key) {
			rows[i].TargetPct = 0
		}
	}
	spreadMonth(rows, amount, kindBaseUAH(doc))
	return splitBudgets(rows, level)
}

// balancerRows — види міряються бюджетом, валюти — купленими паперами.
//
// Різниця навмисна. Бюджет — це правило, те саме, що в смугах під
// надходженнями й у прогнозі, і з ними рядки виду мусять сходитись. Куплене ж
// від нього відходить на решту, якої не вистачило на цілий крок: її беруть
// інші види, резерв або цілі, а коли нема кому — вона чекає. Цю різницю несе
// SpillUAH. У валюти бюджету немає — вона наслідок того, які саме папери
// куплено.
func balancerRows(doc *state.Doc, lines []allocLine, rates fx.Rates, amount, level float64) (kinds, curs []BalancerRow) {
	base := kindBaseUAH(doc)
	parts := splitKinds(doc, amount, level, "")
	bought, spent := map[string]float64{}, 0.0
	ofKind := map[string]int64{}
	for _, l := range lines {
		ofKind[allocKind[l.Kind]] += l.TotalUAH.Minor()
		bought[l.Currency] += l.TotalUAH.Major()
		spent += l.TotalUAH.Major()
	}
	kinds, curs = []BalancerRow{}, []BalancerRow{}
	for i, r := range doc.Rebalance {
		row := BalancerRow{
			Key: r.Key, NowPct: r.CurrentPct, AfterPct: r.CurrentPct, TargetPct: r.TargetPct,
			GapUAH: r.DeficitUAH, UnitUAH: r.BondCostUAH, TransitUAH: r.TransitUAH, Infeasible: !r.Feasible,
		}
		if r.Dimension == "kind" {
			row.UAH = state.Minor(parts[i], money.UAH)
			row.SpillUAH = state.Minor(ofKind[r.Key]-parts[i], money.UAH)
			if base+amount > 0 {
				row.AfterPct = domain.Round2((r.CurrentUAH.Major() + row.UAH.Major()) / (base + amount) * 100)
			}
			kinds = append(kinds, row)
			continue
		}
		if row.Key == "" {
			row.Key = r.Currency
		}
		row.UAH = state.Major(bought[row.Key], money.UAH)
		// Знаменник — той самий, від якого порахована CurrentPct (Capital.ShareBaseUAH).
		if total := r.TargetUAH.Major() * 100 / r.TargetPct; total+spent > 0 {
			row.AfterPct = domain.Round2((r.CurrentPct/100*total + bought[row.Key]) / (total + spent) * 100)
		}
		curs = append(curs, row)
	}
	return kinds, curs
}

// balancerPath — та сама симуляція, що й у прогнозі капіталу: купони й
// погашення реінвестуються, продажів немає. Нульова точка — справжні частки
// з документа, а не модельні: її видно поруч у рядках.
func balancerPath(in projectionInput, kinds []BalancerRow, strategy []OutlookShare,
	amount, level float64) ([]BalancerPath, *BalancerHit) {
	if len(strategy) == 0 {
		return []BalancerPath{}, nil
	}
	now := map[string]float64{}
	for _, k := range kinds {
		now[k.Key] = k.NowPct
	}
	sleeves := newSleeveFactory(in).buildPlanFree(amount, 0)
	months := kindPath(domain.ProjectSleevesSeries(sleeves, in.Deval, balancerMonths, 1), in, strategy, level)
	out := make([]BalancerPath, len(strategy))
	for i, s := range strategy {
		out[i] = BalancerPath{Key: s.Key, Values: []float64{domain.Round2(now[s.Key] - s.Pct)}}
	}
	hit := -1
	for m := range months {
		total := 0.0
		for _, v := range months[m] {
			total += v
		}
		near := true
		for i, s := range strategy {
			if m > 0 {
				share := 0.0
				if total > 0 {
					share = months[m][s.Key] / total * 100
				}
				out[i].Values = append(out[i].Values, domain.Round2(share-s.Pct))
			}
			near = near && math.Abs(out[i].Values[m]) <= balancerNearPP
		}
		if near && hit < 0 {
			hit = m
		}
	}
	show := 60
	if hit >= 0 {
		show = min(max(hit+6, 24), balancerMonths)
	}
	for i := range out {
		out[i].Values = out[i].Values[:min(show+1, len(out[i].Values))]
	}
	if hit < 0 {
		return out, nil
	}
	return out, &BalancerHit{Months: hit, Month: MonthKeyAt(in.Today, hit),
		ContributedUAH: state.Major(amount*float64(hit), money.UAH)}
}

// ---------- поділ по надходженнях ----------

// MonthSplitDoc — той самий місяць, розкладений по джерелах.
type MonthSplitDoc struct {
	Month   string            `json:"month"`
	Sources []MonthSplitEntry `json:"sources"`
	// Differs — заборони окремих надходжень змінили поділ між видами, тож
	// суми смуг розходяться з «Балансиром».
	Differs bool `json:"differs,omitempty"`
}

// MonthSplitEntry — одне надходження й куди розійдеться його частка.
type MonthSplitEntry struct {
	Ref        string           `json:"ref"`
	Name       string           `json:"name"`
	UAH        state.Money      `json:"uah"` // скільки доходить до портфеля
	SpentUAH   state.Money      `json:"spent_uah,omitzero"`
	ReserveUAH state.Money      `json:"reserve_uah,omitzero"`
	GoalsUAH   state.Money      `json:"goals_uah,omitzero"`
	Kinds      []MonthSplitKind `json:"kinds"`
	FreeUAH    state.Money      `json:"free_uah,omitzero"`
}

// MonthSplitKind — гроші у вид і як він зрушить від цього надходження.
type MonthSplitKind struct {
	Key       string      `json:"key"`
	UAH       state.Money `json:"uah"`
	FromPct   float64     `json:"from_pct"`
	ToPct     float64     `json:"to_pct"`
	TargetPct float64     `json:"target_pct"`
}

// MonthSplit — поділ поточного місяця по надходженнях.
func (e *Engine) MonthSplit(ctx context.Context, now time.Time) (*MonthSplitDoc, error) {
	doc, err := e.BuildState(ctx, now)
	if err != nil {
		return nil, err
	}
	today := domain.NewDate(now)
	src, err := e.loadSources(ctx, today)
	if err != nil {
		return nil, err
	}
	return monthSplit(doc, monthItems(src, src.rates, today, 0, "")), nil
}

// monthSplit — чиста частина.
//
// Витрати знімає monthIncome. Резерв і цілі — лише з тих, кому це дозволено, і
// СПЕРШУ з тих, кому більше нікуди: інакше в них лишався б нерозписаний
// хвіст, поки ту саму частку платить зарплата, якій можна й деінде.
// Кожен крок ділить ціле число копійок, тож сума смуг дорівнює
// «Балансирові» точно, а не «приблизно».
func monthSplit(doc *state.Doc, items []monthItem) *MonthSplitDoc {
	doc = withKindRows(doc)
	out := &MonthSplitDoc{Sources: []MonthSplitEntry{}}
	m := balancerMonth(doc)
	if m == nil {
		return out
	}
	out.Month = m.Month
	in, whole, spent := monthIncome(items, m.SpentUAH)
	left := make([]int64, len(in))
	for i := range left {
		left[i] = whole[i] - spent[i]
	}
	// take — зняти total з дозволених, не більше ніж у них лишилось.
	take := func(total int64, from func(uses string) bool) []int64 {
		w, have := make([]float64, len(in)), int64(0)
		for i, it := range in {
			if from(it.Uses) {
				w[i] = float64(left[i])
				have += left[i]
			}
		}
		cut := splitByWeights(min(total, have), w)
		for i := range cut {
			left[i] -= cut[i]
		}
		return cut
	}
	takeFor := func(total int64, bucket string) []int64 {
		cut := take(total, func(uses string) bool { return domain.PlanUseOnly(uses, bucket) })
		for _, v := range cut {
			total -= v
		}
		for i, v := range take(total, func(uses string) bool { return domain.PlanUseAllowed(uses, bucket) }) {
			cut[i] += v
		}
		return cut
	}
	reserve := takeFor(m.ReserveUAH.Minor(), domain.UsePlanReserve)
	goals := takeFor(int64(math.Round(goalsMonthUAH(doc.Goals)*100)), domain.UsePlanGoals)

	level, base := splitLevel(doc.Settings), kindBaseUAH(doc)
	var avail int64
	for _, v := range left {
		avail += v
	}
	common := splitKinds(doc, float64(avail)/100, level, "")
	sums := make([]int64, len(common))
	for i, it := range in {
		row := MonthSplitEntry{
			Ref: it.Ref, Name: it.Name, UAH: state.Minor(whole[i], money.UAH),
			SpentUAH: state.Minor(spent[i], money.UAH), ReserveUAH: state.Minor(reserve[i], money.UAH),
			GoalsUAH: state.Minor(goals[i], money.UAH), Kinds: []MonthSplitKind{},
		}
		weights, total := common, avail
		for _, r := range doc.Rebalance {
			if r.Dimension == "kind" && r.TargetPct > 0 && allocKindForbidden(it.Uses, r.Key) {
				weights, total = splitKinds(doc, float64(left[i])/100, level, it.Uses), left[i]
				break
			}
		}
		w, given := make([]float64, len(weights)), int64(0)
		for j, v := range weights {
			w[j] = float64(v)
			given += v
		}
		part := int64(0)
		if total > 0 {
			part = int64(math.Round(float64(left[i]) * float64(given) / float64(total)))
		}
		for j, v := range splitByWeights(min(part, left[i]), w) {
			sums[j] += v
			if v == 0 {
				continue
			}
			left[i] -= v
			r := doc.Rebalance[j]
			k := MonthSplitKind{Key: r.Key, UAH: state.Minor(v, money.UAH),
				FromPct: r.CurrentPct, ToPct: r.CurrentPct, TargetPct: r.TargetPct}
			if after := base + float64(whole[i]-spent[i]-reserve[i]-goals[i])/100; after > 0 {
				k.ToPct = domain.Round2((r.CurrentUAH.Major() + float64(v)/100) / after * 100)
			}
			row.Kinds = append(row.Kinds, k)
		}
		row.FreeUAH = state.Minor(left[i], money.UAH)
		out.Sources = append(out.Sources, row)
	}
	for j := range sums {
		// Копійки округлення на кожне надходження — не розбіжність.
		if d := sums[j] - common[j]; d > int64(len(in)) || d < -int64(len(in)) {
			out.Differs = true
		}
	}
	return out
}
