// «Якщо зникне дохід»: на скільки місяців вистачить грошей і що діставати
// першим.
//
// ЧИМ ЦЕ НЕ Є «На скільки вистачить» (domain.DrawdownMonths). Та картка питає
// про пенсію: портфель і далі працює, перевкладається, подушки й цілей у ній
// немає навмисно. Тут питання про аварію: нічого не перевкладається, подушка
// йде в хід першою, а відповідь — не лише строк, а й ЧЕРГА. Спільне в них —
// борг (drawdownDebt) і податок виходу (NetAfterExitTax), і обидва взяті ті
// самі.
//
// ПРИПУЩЕННЯ:
//
//  1. Відлік — із НАСТУПНОГО місяця, як у прогнозі: поточний вважаємо
//     прожитим на останні гроші.
//
//  2. Черга — за ціною виходу, від найдешевшого: готівка подушки, готівка
//     цілей, відкличні вклади (згорають відсотки), сертифікати фондів
//     (податок з доходу, накопичувальні останні). Купони, погашення й
//     дивіденди приходять самі й витрачаються раніше за все це.
//
//  3. Головний строк — БЕЗ продажу облігацій: ціна викупу лише оцінка
//     (needBonds), та й продають їх, коли іншого вже немає. Що дав би продаж,
//     каже другий прохід тієї самої черги з паперами в кінці. Їхня ціна, на
//     відміну від решти черги, рухається за місяцями: виплачений купон із неї
//     виходить, інакше ті самі гроші рахувались би і в ціні, і у виплатах.
//     Фонд до свого закриття коштує стільки, скільки дали б сьогодні, а на
//     закритті сам віддає те, що нарахують «Потрібні гроші» на той день
//     (needFund): продавати його тоді вже не треба, і податок інший.
//
//  4. Усе в СЬОГОДНІШНІХ цінах і за сьогоднішнім курсом. Звідси й обрій у три
//     роки: далі це припущення перестає бути дрібницею, і відповідає вже
//     картка «На скільки вистачить», де знецінення є.
//
//  5. Пільговий борг картки віддається ПЕРШОГО місяця цілком. У мирний час це
//     оборот, який закриває наступна зарплата; тут її немає.
package engine

import (
	"cmp"
	"context"
	"errors"
	"math"
	"slices"
	"time"

	money "github.com/Rhymond/go-money"

	"github.com/ODDsama/oddinvest/internal/domain"
	"github.com/ODDsama/oddinvest/internal/fx"
	"github.com/ODDsama/oddinvest/internal/state"
	"github.com/ODDsama/oddinvest/internal/store"
)

const runwayMonths = 36

// ErrRunwayIncome — запитали про джерело доходу, якого немає.
var ErrRunwayIncome = errors.New("такого джерела доходу немає")

// RunwayStep — одне місце, звідки можна взяти гроші, у порядку черги.
type RunwayStep struct {
	// Kind — reserve / goals / deposit / fund.
	Kind string `json:"kind"`
	// Name — банк вкладу чи назва фонду.
	Name  string      `json:"name,omitempty"`
	Until domain.Date `json:"until,omitempty"`
	// Reserve / Goal — призначення вкладу.
	Reserve bool   `json:"reserve,omitempty"`
	Goal    string `json:"goal,omitempty"`
	// Growth — накопичувальний фонд.
	Growth bool `json:"growth,omitempty"`
	// AmountUAH — скільки дістанеться на руки: якби продати сьогодні, а у фонду,
	// що закрився раніше за чергу, — на закритті. TaxUAH — податок, якщо
	// продати все.
	AmountUAH state.Money `json:"amount_uah"`
	TaxUAH    state.Money `json:"tax_uah,omitzero"`
	// From / To — перший і останній місяць, коли звідси беруть. Порожні —
	// до черги не дійшло.
	From string `json:"from,omitempty"`
	To   string `json:"to,omitempty"`
	// Matured — вклад погасився чи фонд закрився раніше, ніж черга забрала все.
	Matured bool `json:"matured,omitempty"`

	// key — ISIN потоків цього місця в календарі; net — скільки дадуть за все
	// місце, share — яку його частку ще не забрано. worth — net на кінець
	// кожного місяця; порожньо — ціна стоїть сьогоднішня. closing — скільки фонд
	// віддасть сам на закритті.
	key        string
	net, share float64
	worth      []float64
	closing    float64
}

// RunwayRow — один місяць.
type RunwayRow struct {
	Month string `json:"month"`
	// NeedUAH — скільки треба: SpendUAH + DebtUAH + PlannedUAH.
	NeedUAH    state.Money `json:"need_uah"`
	SpendUAH   state.Money `json:"spend_uah"`
	DebtUAH    state.Money `json:"debt_uah"`
	PlannedUAH state.Money `json:"planned_uah"`
	// IncomeUAH — дохід, що лишився; PayoutsUAH — купони, погашення,
	// дивіденди.
	IncomeUAH  state.Money `json:"income_uah"`
	PayoutsUAH state.Money `json:"payouts_uah"`
	// TakenUAH — скільки довелось дістати з черги.
	TakenUAH state.Money `json:"taken_uah"`
	// LeftUAH — скільки ще можна дістати після цього місяця.
	LeftUAH state.Money `json:"left_uah"`
	// ShortUAH — скільки не вистачило; лише в останньому рядку.
	ShortUAH state.Money `json:"short_uah,omitzero"`
}

// RunwayTighter — той самий запас за менших витрат.
type RunwayTighter struct {
	CutPct   int         `json:"cut_pct"`
	SpendUAH state.Money `json:"spend_uah"`
	Months   int         `json:"months"`
	Capped   bool        `json:"capped"`
}

// RunwayIncome — джерело доходу, яке можна вимкнути окремо.
type RunwayIncome struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
}

// RunwayDoc — відповідь GET /api/runway.
type RunwayDoc struct {
	// Incomes — є завжди, решта — лише коли відомі місячні витрати.
	Incomes []RunwayIncome `json:"incomes"`
	// Known — місячні витрати задані. Без них рахувати нема від чого.
	Known bool `json:"known"`
	// Months — скільки місяців покрито повністю; Capped — вистачає на весь
	// обрій. ShortMonth — перший непокритий місяць.
	Months     int    `json:"months"`
	Capped     bool   `json:"capped"`
	ShortMonth string `json:"short_month,omitempty"`

	SpendUAH state.Money `json:"spend_uah"`
	// CashUAH — резерв і готівка цілей, «Під рукою» в ліквідності; ReachUAH —
	// усе, що в черзі.
	CashUAH  state.Money `json:"cash_uah"`
	ReachUAH state.Money `json:"reach_uah"`

	Steps   []RunwayStep    `json:"steps"`
	Rows    []RunwayRow     `json:"rows"`
	Tighter []RunwayTighter `json:"tighter"`

	// BondsUAH — скільки дали б за облігації, якби їх продати, коли решта
	// скінчиться; BondsMonths і BondsCapped — строк разом із ними.
	BondsUAH    state.Money `json:"bonds_uah,omitzero"`
	BondsMonths int         `json:"bonds_months"`
	BondsCapped bool        `json:"bonds_capped"`

	// Чого не дістати й тоді: безвідкличні вклади, пенсійні рахунки.
	LockedUAH state.Money `json:"locked_uah,omitzero"`
	NPFUAH    state.Money `json:"npf_uah,omitzero"`
}

// Runway рахує запас. lost — яке джерело доходу зникло; 0 — усі.
func (e *Engine) Runway(ctx context.Context, now time.Time, lost int64) (*RunwayDoc, error) {
	today := domain.NewDate(now)
	src, err := e.loadSources(ctx, today)
	if err != nil {
		return nil, err
	}
	market, err := e.needMarket(ctx, src, today, nil)
	if err != nil {
		return nil, err
	}
	return buildRunway(src, market, today, lost)
}

// runwayFlow — одна майбутня виплата, грн: скільки ляже на рахунок і на скільки
// фонд докупить собі сертифікатів. Докуплене — не гроші на життя: витратити його
// можна, лише коли черга дійде до самого фонду.
type runwayFlow struct {
	key           string
	uah, rebought float64
}

// runwayInput — усе по місяцях; індекс 0 — наступний місяць.
type runwayInput struct {
	steps                 []RunwayStep
	flows                 [runwayMonths][]runwayFlow
	matures               map[string]int // ключ вкладу чи фонду → місяць, коли гроші вернуться самі
	income, debt, planned [runwayMonths]float64
}

func buildRunway(src *sources, market needMarket, today domain.Date, lost int64) (*RunwayDoc, error) {
	out := &RunwayDoc{Incomes: []RunwayIncome{}, Steps: []RunwayStep{},
		Rows: []RunwayRow{}, Tighter: []RunwayTighter{}}
	in := runwayInput{matures: map[string]int{}}

	marks := NewPlanMarks(src.planReceipts)
	for _, f := range src.planFlows {
		if f.UntilDate != "" && MonthOffsetRaw(today, f.UntilDate) < 1 {
			continue
		}
		switch {
		case f.Kind == "income":
			out.Incomes = append(out.Incomes, RunwayIncome{ID: f.ID, Name: f.Name})
			if lost == 0 || f.ID == lost {
				continue
			}
			// Валове, а не «частка в портфель»: на життя йде вся зарплата.
			f.InvestBP = 10000
			for m := range runwayMonths {
				in.income[m] += PlanFlowMonthlyUAH(f, today, src.rates, m+1, marks)
			}
		case f.Dest == "":
			// Витратний потік — те, що людина сама назвала неминучим. Внесок
			// у НПФ (Dest) без доходу просто не роблять.
			for m := range runwayMonths {
				in.planned[m] -= PlanFlowMonthlyUAH(f, today, src.rates, m+1, marks)
			}
		}
	}
	if lost != 0 && !slices.ContainsFunc(out.Incomes, func(i RunwayIncome) bool { return i.ID == lost }) {
		return nil, ErrRunwayIncome
	}

	spend := 0.0
	if v := src.settings.MonthlyExpensesUAH; v != nil {
		spend = *v
	}
	if spend <= 0 {
		return out, nil
	}
	out.Known = true

	for m := range runwayMonths {
		for _, from := range []string{domain.PaidFromPlan, domain.PaidFromCard} {
			in.planned[m] += plannedInMonth(src, src.rates, today, m+1, "", from)
			if m == 0 {
				// Прострочена чи цьогомісячна витрата ще не сплачена, отже
				// нікуди не поділась.
				in.planned[m] += plannedInMonth(src, src.rates, today, 0, "", from)
			}
		}
	}

	_, cardDue := debtDueParts(src, src.rates, today, 0)
	for m, v := range drawdownDebt(projectionInput{
		InstallmentDueByMonth: installmentDueByMonth(src, src.rates, today),
		CardDueUAH:            cardDue,
		CardLeftUAH:           cardLeftUAH(src, src.rates, today),
		CardInstByMonth:       cardInstallmentsByMonth(src, src.rates, today),
	}) {
		if m < runwayMonths {
			in.debt[m] = v
		}
	}
	card := -cardLeftUAH(src, src.rates, today)
	for _, d := range src.debts {
		if d.IsCard() && !d.Closed() {
			card += runwayUAH(src.rates, debtOwed(src, d, today), d.Currency)
		}
	}
	in.debt[0] += math.Max(0, card)

	arrived := domain.Arrived(src.statuses, today)
	hold := domain.NewHoldings(src.lots, src.sales, src.bonds, src.fundOps, src.fundPrices,
		src.payoutDays(), today, arrived)
	steps, err := runwaySteps(src, hold, arrived, today)
	if err != nil {
		return nil, err
	}
	in.steps = steps

	// Папери резерву стоять у черзі грошима резерву, тож їхніх виплат у
	// календарі тут немає.
	sch, err := buildSchedule(src.withoutReserveBonds(), hold, today, today, runwayMonths)
	if err != nil {
		return nil, err
	}
	rebought := map[string]int64{} // скільки фонд докупить до закриття, мінорні
	for _, cf := range upcoming(sch.Cashflow, arrived) {
		m := max(MonthOffsetRaw(today, cf.Date), 1) - 1
		if m >= runwayMonths {
			continue
		}
		got, cur := cf.OnAccount().Amount(), cf.Amount.Currency().Code
		in.flows[m] = append(in.flows[m], runwayFlow{key: cf.ISIN,
			uah: runwayUAH(src.rates, got, cur), rebought: runwayUAH(src.rates, cf.Amount.Amount()-got, cur)})
		if cf.Type == domain.PayRedemption && domain.IsDepositISIN(cf.ISIN) {
			in.matures[cf.ISIN] = m
		}
		rebought[cf.ISIN] += cf.Amount.Amount() - got
	}
	for i := range hold.Funds {
		f := &hold.Funds[i].FundPosition
		closes := domain.Date(src.fundRefs[f.Fund].CloseDate)
		if closes == "" {
			continue
		}
		// Закритий раніше, а досі в позиціях, віддає гроші одразу, як прострочена виплата.
		m := max(MonthOffsetRaw(today, closes), 1) - 1
		if m >= runwayMonths {
			continue
		}
		key := domain.FundISINPrefix + f.Fund
		got := needFund(src, f, rebought[key], today, closes).net
		in.matures[key] = m
		in.flows[m] = append(in.flows[m], runwayFlow{key: key, uah: got})
		for j := range in.steps {
			if in.steps[j].key == key {
				in.steps[j].closing = got
			}
		}
	}

	cash, reach := 0.0, 0.0
	for _, s := range in.steps {
		reach += s.net
		if s.Kind == "reserve" || s.Kind == "goals" {
			cash += s.net
		}
	}
	out.SpendUAH = state.Major(spend, money.UAH)
	out.CashUAH, out.ReachUAH = state.Major(cash, money.UAH), state.Major(reach, money.UAH)
	out.Steps, out.Rows, out.Months = in.walk(today, spend)
	out.Capped = out.Months == runwayMonths
	if !out.Capped {
		out.ShortMonth = out.Rows[out.Months].Month
	}
	for _, cut := range []int{20, 40} {
		v := spend * float64(100-cut) / 100
		_, _, n := in.walk(today, v)
		out.Tighter = append(out.Tighter, RunwayTighter{CutPct: cut,
			SpendUAH: state.Major(v, money.UAH), Months: n, Capped: n == runwayMonths})
	}

	// Решта — станом на кінець розрахунку: те, що гаситься раніше, уже
	// витрачено.
	last := min(out.Months, runwayMonths-1)
	papers, err := runwayBonds(src, market, hold, arrived, today)
	if err != nil {
		return nil, err
	}
	bonds := 0.0
	for _, s := range papers {
		bonds += s.worth[last]
	}
	in.steps = append(in.steps, papers...)
	_, _, out.BondsMonths = in.walk(today, spend)
	out.BondsCapped = out.BondsMonths == runwayMonths
	locked, npf := lockedMoney(src, arrived, today, monthStart(today, last+2))
	out.BondsUAH, out.LockedUAH, out.NPFUAH = state.Major(bonds, money.UAH),
		state.Major(locked, money.UAH), state.Major(npf, money.UAH)
	return out, nil
}

// runwayUAH — мінорні одиниці валюти в гривні; без курсу — нуль, як скрізь у
// документі.
func runwayUAH(rates fx.Rates, minor int64, cur string) float64 {
	u, err := fx.ToUAH(money.New(minor, cur), rates)
	if err != nil {
		return 0
	}
	return float64(u.Amount()) / 100
}

// earmarkedCash — готівка резерву й кожної цілі, грн: журнал і гроші погашених
// вкладів та паперів (earmark_pool.go). Самі папери резерву сюди не входять.
func earmarkedCash(src *sources, arrived func(string, domain.Date) bool,
	today domain.Date) (reserve float64, goals map[int64]float64, err error) {
	goals = map[int64]float64{}
	for _, op := range src.reserveOps {
		reserve += runwayUAH(src.rates, op.Amount, op.Currency)
	}
	for _, op := range src.goalOps {
		goals[op.GoalID] += runwayUAH(src.rates, op.Amount, op.Currency)
	}
	pools, err := buildEarmarkPools(src, arrived, today)
	if err != nil {
		return 0, nil, err
	}
	for k, v := range pools.left {
		if v <= 0 {
			continue
		}
		if k.goal == 0 {
			reserve += runwayUAH(src.rates, v, k.cur)
		} else {
			goals[k.goal] += runwayUAH(src.rates, v, k.cur)
		}
	}
	return reserve, goals, nil
}

// lockedMoney — що дістати не можна зовсім: безвідкличні вклади зі строком не
// раніше end і пенсійні рахунки, грн.
func lockedMoney(src *sources, arrived func(string, domain.Date) bool,
	today, end domain.Date) (deposits, npf float64) {
	for _, d := range src.termDeposits {
		if !d.Revocable && !d.MaturityDate.Before(end) && depositHeld(d, arrived, today) {
			deposits += runwayUAH(src.rates, d.BalanceAt(today), d.Currency)
		}
	}
	for _, p := range domain.NPFPositions(src.npfAccounts, src.npfOps) {
		if p != nil {
			npf += runwayUAH(src.rates, p.Value(), cmp.Or(p.Currency, money.UAH))
		}
	}
	return deposits, npf
}

// runwaySteps складає чергу. Порядок — у шапці файла.
func runwaySteps(src *sources, hold domain.Holdings, arrived func(string, domain.Date) bool,
	today domain.Date) ([]RunwayStep, error) {

	goalName := map[int64]string{}
	for _, g := range src.goals {
		goalName[g.ID] = g.Name
	}
	reserve, goalCash, err := earmarkedCash(src, arrived, today)
	if err != nil {
		return nil, err
	}
	for _, b := range reserveBonds(src, arrived, today) {
		reserve += runwayUAH(src.rates, b.worth.Amount(), b.worth.Currency().Code)
	}
	goals := 0.0
	for _, v := range goalCash {
		goals += v
	}

	var out []RunwayStep
	add := func(s RunwayStep, net, tax float64) {
		if net < 0.005 {
			return
		}
		s.net, s.AmountUAH = net, state.Major(net, money.UAH)
		if tax >= 0.005 {
			s.TaxUAH = state.Major(tax, money.UAH)
		}
		out = append(out, s)
	}
	add(RunwayStep{Kind: "reserve"}, reserve, 0)
	add(RunwayStep{Kind: "goals"}, goals, 0)

	// Серед вкладів — спершу резервні (для цього їх і відкривали), далі за
	// ставкою від меншої: там згорає найменше. Цільові останні.
	purpose := func(d domain.Deposit) int {
		switch {
		case d.IsReserve:
			return 0
		case d.GoalID == 0:
			return 1
		}
		return 2
	}
	deps := slices.Clone(src.termDeposits)
	slices.SortFunc(deps, func(a, b domain.Deposit) int {
		return cmp.Or(cmp.Compare(purpose(a), purpose(b)),
			cmp.Compare(a.RateBP, b.RateBP), cmp.Compare(a.ID, b.ID))
	})
	for _, d := range deps {
		if !d.Revocable || !depositHeld(d, arrived, today) {
			continue
		}
		add(RunwayStep{Kind: "deposit", Name: d.Bank, Until: d.MaturityDate, Reserve: d.IsReserve,
			Goal: goalName[d.GoalID], key: d.SyntheticISIN()},
			runwayUAH(src.rates, d.BalanceAt(today), d.Currency), 0)
	}

	for _, growth := range []bool{false, true} {
		for i := range hold.Funds {
			f := &hold.Funds[i].FundPosition
			ref := src.fundRefs[f.Fund]
			if (ref.Kind == store.FundAccumulating) != growth {
				continue
			}
			value := runwayUAH(src.rates, f.MarketValue(), f.Currency)
			net := domain.NetAfterExitTax(value, runwayUAH(src.rates, f.CostBasis, f.Currency),
				float64(ref.ExitTaxBP)/100)
			add(RunwayStep{Kind: "fund", Name: f.Fund, Growth: growth, Until: domain.Date(ref.CloseDate),
				key: domain.FundISINPrefix + f.Fund}, net, value-net)
		}
	}
	return out, nil
}

// runwayBonds — облігації портфеля кроками тієї самої черги. Крок — папір, хоч
// у скількох брокерів він лежить: виплати в календарі теж за папером.
func runwayBonds(src *sources, market needMarket, hold domain.Holdings,
	arrived func(string, domain.Date) bool, today domain.Date) ([]RunwayStep, error) {
	var out []RunwayStep
	for m := range runwayMonths {
		end := monthStart(today, m+2).AddDays(-1)
		rows, err := needBonds(src, market, hold, func(isin string, d domain.Date) bool {
			return !d.After(end) || arrived(isin, d)
		}, end)
		if err != nil {
			return nil, err
		}
		for _, r := range rows {
			i := slices.IndexFunc(out, func(s RunwayStep) bool { return s.key == r.Name })
			if i < 0 {
				i, out = len(out), append(out, RunwayStep{key: r.Name, worth: make([]float64, runwayMonths)})
			}
			out[i].worth[m] += r.net
		}
	}
	return out, nil
}

// walk проходить місяць за місяцем, доки вистачає. Повертає чергу з датами,
// рядки (останній — непокритий, якщо такий є) і кількість покритих місяців.
func (in *runwayInput) walk(today domain.Date, spend float64) ([]RunwayStep, []RunwayRow, int) {
	steps := make([]RunwayStep, len(in.steps))
	copy(steps, in.steps)
	byKey := map[string]*RunwayStep{}
	for i := range steps {
		steps[i].share = 1
		if steps[i].key != "" {
			byKey[steps[i].key] = &steps[i]
		}
	}
	rows := []RunwayRow{}
	pot := 0.0 // виплати й залишки, які ще не витрачено
	for m := range runwayMonths {
		month := MonthKeyAt(today, m+1)
		for i := range steps {
			if w := steps[i].worth; w != nil {
				steps[i].net = w[m]
			}
		}
		payouts := 0.0
		for _, f := range in.flows[m] {
			k := 1.0
			if s := byKey[f.key]; s != nil {
				// Продане й розірване більше не платить і не докуповує.
				k = s.share
				s.net += f.rebought
			}
			payouts += f.uah * k
		}
		for key, mm := range in.matures {
			if s := byKey[key]; mm == m && s != nil && s.share > 0 {
				s.share, s.Matured, s.To = 0, true, month
				if s.closing > 0 && s.From == "" {
					s.AmountUAH = state.Major(s.closing, money.UAH)
				}
			}
		}
		need := spend + in.debt[m] + in.planned[m]
		pot += payouts + in.income[m]

		taken := 0.0
		for i := range steps {
			s := &steps[i]
			miss := need - pot
			if miss < 0.005 {
				break
			}
			left := s.share * s.net
			if left < 0.005 {
				continue
			}
			got := math.Min(miss, left)
			if s.Kind == "deposit" {
				got = left // вклад розривають цілком
			}
			s.share = (left - got) / s.net
			s.To = month
			if s.From == "" {
				s.From = month
			}
			pot += got
			taken += got
		}

		row := RunwayRow{Month: month, NeedUAH: state.Major(need, money.UAH),
			SpendUAH: state.Major(spend, money.UAH), DebtUAH: state.Major(in.debt[m], money.UAH),
			PlannedUAH: state.Major(in.planned[m], money.UAH),
			IncomeUAH:  state.Major(in.income[m], money.UAH),
			PayoutsUAH: state.Major(payouts, money.UAH), TakenUAH: state.Major(taken, money.UAH)}
		short := need - pot
		pot = math.Max(0, pot-need)
		left := pot
		for _, s := range steps {
			left += s.share * s.net
		}
		row.LeftUAH = state.Major(left, money.UAH)
		if short >= 0.005 {
			row.ShortUAH = state.Major(short, money.UAH)
			return steps, append(rows, row), m
		}
		rows = append(rows, row)
	}
	return steps, rows, runwayMonths
}
