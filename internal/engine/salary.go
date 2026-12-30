// «Зарплата з портфеля»: скільки портфель платить щомісяця рік наперед і які
// з доступних зараз паперів заповнюють порожні місяці.
//
// ЧИМ ЦЕ НЕ Є income_12m документа. Той складає все, що ПОВЕРНЕТЬСЯ, з тілом
// погашень і з відсотками вкладів подушки. Тут питання «на що можна жити», і
// звідси три відмінності:
//
//  1. Тіло окремо від доходу. Місяць погашення інакше виглядав би
//     найбагатшим, хоч це повернення власних грошей.
//
//  2. Лише те, що ляже на рахунок: надходження — ті самі, що в маршруті
//     (routeIncome), тож рента, яку фонд перевкладає сам, і вклади подушки та
//     цілей сюди не входять.
//
//  3. Відлік — із НАСТУПНОГО місяця. Поточний уже частково виплачений, і
//     поруч із повними він завжди виглядав би провалом.
//
// НІЧОГО НЕ ЗБЕРІГАЄТЬСЯ. Кошик «що станеться, якщо купити» прибрано в ревізії
// 2026-10-03, і це не його повернення: стан не перераховується, плану
// купівель немає. Повзунки на екрані лише множать суми звідси.
package engine

import (
	"cmp"
	"context"
	"math"
	"slices"
	"time"

	money "github.com/Rhymond/go-money"

	"github.com/ODDsama/oddinvest/internal/domain"
	"github.com/ODDsama/oddinvest/internal/state"
	"github.com/ODDsama/oddinvest/internal/store"
)

const (
	salaryMonths = 12
	// salaryBatch — на скільки штук пораховані суми паперу. Не на одну: у
	// доларовій звітності купон гривневого паперу — близько двох доларів, і
	// копійка заокруглення, помножена на сотні штук, стала б видимою.
	salaryBatch = 100
)

// SalaryItem — хто платить цього місяця.
type SalaryItem struct {
	Label        string      `json:"label"`
	Kind         string      `json:"kind"` // bonds | deposits | funds
	IncomeUAH    state.Money `json:"income_uah"`
	PrincipalUAH state.Money `json:"principal_uah,omitzero"`
	// Estimate — дивіденд фонду: оцінка, а не зобовʼязання.
	Estimate bool `json:"estimate,omitempty"`
}

// SalaryMonth — один місяць уже наявного портфеля.
type SalaryMonth struct {
	Month        string       `json:"month"`
	IncomeUAH    state.Money  `json:"income_uah"`
	PrincipalUAH state.Money  `json:"principal_uah"`
	Items        []SalaryItem `json:"items"`
}

// SalaryPaper — папір чи фонд, який можна докупити. Суми — на Batch штук.
type SalaryPaper struct {
	Kind     string `json:"kind"` // bond | fund
	Label    string `json:"label"`
	Currency string `json:"currency"`
	Maturity string `json:"maturity,omitempty"`
	// Sellers — свої брокери, що продають папір, дешевші першими. Ціни
	// немає в жодного — отже, CostUAH наближена (номінал + НКД).
	Sellers    []SalarySeller `json:"sellers,omitempty"`
	NominalPct float64        `json:"nominal_pct" money:"ruler=real_pct"`
	RealPct    float64        `json:"real_pct"`
	// OverLimit — папір чи його рік уже понад ліміт концентрації.
	OverLimit bool        `json:"over_limit,omitempty"`
	CostUAH   state.Money `json:"cost_uah"`
	// PaysUAH — дохід по місяцях, індекси ті самі, що в SalaryDoc.Months.
	PaysUAH []state.Money `json:"pays_uah"`
}

// SalarySeller — брокер і його ціна за Batch штук. Без ціни — продавав під
// час останнього обходу, а той уже задавній.
type SalarySeller struct {
	Name    string      `json:"name"`
	CostUAH state.Money `json:"cost_uah,omitzero"`
}

// SalaryDoc — відповідь GET /api/salary.
type SalaryDoc struct {
	Months []SalaryMonth `json:"months"`
	// ExpensesUAH — місячні витрати з «Політики»; немає — не задані.
	ExpensesUAH state.Money `json:"expenses_uah,omitzero"`
	Batch       int         `json:"batch"`
	// QuotesOn — день останнього повного обходу цін брокерів; немає — ще не
	// питали. QuotesStale — він задавній, тож ціни паперів наближені, а
	// перелік — те, що свої брокери продавали того дня.
	QuotesOn    string `json:"quotes_on,omitempty"`
	QuotesStale bool   `json:"quotes_stale,omitempty"`
	// AnyBond — обходу не було або брокерів не зіставлено з продавцями, тож
	// відсіяти нема за чим і в переліку весь довідник.
	AnyBond bool `json:"any_bond,omitempty"`
	// Papers — у порядку порад «Що купити».
	Papers []SalaryPaper `json:"papers"`
}

// Salary складає дохід по місяцях і папери, якими його можна вирівняти.
func (e *Engine) Salary(ctx context.Context, now time.Time) (*SalaryDoc, error) {
	today := domain.NewDate(now)
	src, err := e.loadSources(ctx, today)
	if err != nil {
		return nil, err
	}
	out := &SalaryDoc{Batch: salaryBatch, Papers: []SalaryPaper{}}
	if out.Months, err = salaryBase(src, today); err != nil {
		return nil, err
	}
	if v := src.settings.MonthlyExpensesUAH; v != nil && *v > 0 {
		out.ExpensesUAH = state.Major(*v, money.UAH)
	}

	doc, err := e.BuildState(ctx, now)
	if err != nil {
		return nil, err
	}
	sug, err := e.ReinvestSuggestions(ctx, now, doc)
	if err != nil {
		return nil, err
	}
	quotes, err := e.QuotesFor(ctx, nil, today)
	if err != nil {
		return nil, err
	}
	out.QuotesOn, out.QuotesStale = string(quotes.sweptOn), !quotes.sweptFresh
	// Зі свіжим обходом поради вже без недоступних паперів. З давнім вони
	// вертають увесь довідник, і тут це означало б повзунки для паперів,
	// яких у жодного свого брокера не було.
	sellers := quotes.sellers(today)
	out.AnyBond = out.QuotesStale && (quotes.sweptOn == "" || len(quotes.Mine) == 0)
	if out.QuotesStale && !out.AnyBond {
		sug = slices.DeleteFunc(sug, func(s suggestion) bool {
			return s.Kind == "bond" && len(sellers[s.ISIN]) == 0
		})
	}
	isins := []string{}
	for _, s := range sug {
		if s.Kind == "bond" {
			isins = append(isins, s.ISIN)
		}
	}
	pays, err := e.st.PaymentsFor(ctx, isins)
	if err != nil {
		return nil, err
	}
	coupons := map[string][]domain.Payment{}
	for _, p := range pays {
		if p.Type != domain.PayRedemption {
			coupons[p.ISIN] = append(coupons[p.ISIN], p)
		}
	}
	fundPays := salaryFundPays(src, today)

	for _, s := range sug {
		var minor [salaryMonths]int64
		switch s.Kind {
		case "bond":
			for _, p := range coupons[s.ISIN] {
				// Купон, що вже прийшов, новий папір не принесе (Payment.Came).
				if m := MonthOffsetRaw(today, p.Came()) - 1; m >= 0 && m < salaryMonths {
					minor[m] += p.PerBond.Amount() * salaryBatch
				}
			}
		case "fund":
			minor = fundPays[s.Label]
		default:
			continue // вклад — не місяць, а сума відкриття
		}
		// Безкупонний папір і фонд, що не платить, жодного місяця не закриють.
		if minor == ([salaryMonths]int64{}) {
			continue
		}
		cost, err := ParseMoney(s.CostPerBond.Amount, s.CostPerBond.Currency)
		if err != nil {
			return nil, err
		}
		p := SalaryPaper{Kind: s.Kind, Label: s.Label, Currency: s.Currency, Maturity: s.Maturity,
			NominalPct: s.NominalPct, RealPct: s.RealPct, OverLimit: s.overLimit,
			CostUAH: state.Major(runwayUAH(src.rates, cost.Amount()*salaryBatch, s.Currency), money.UAH),
			PaysUAH: make([]state.Money, salaryMonths)}
		// Без курсу валюти папір коштував би нуль.
		if p.CostUAH.IsZero() {
			continue
		}
		if s.Kind == "bond" {
			for _, q := range sellers[s.ISIN] {
				sl := SalarySeller{Name: quotes.Mine[q.Source]}
				if quoteFresh(q, today) {
					sl.CostUAH = state.Major(runwayUAH(src.rates, q.PriceMinor*salaryBatch, q.Currency), money.UAH)
				}
				p.Sellers = append(p.Sellers, sl)
			}
		}
		for m, v := range minor {
			p.PaysUAH[m] = state.Major(runwayUAH(src.rates, v, s.Currency), money.UAH)
		}
		out.Papers = append(out.Papers, p)
	}
	return out, nil
}

// salaryBase — що платить портфель, який уже є.
func salaryBase(src *sources, today domain.Date) ([]SalaryMonth, error) {
	// +1: рік починається з наступного місяця.
	ahead, err := routeIncome(src, today, salaryMonths+1)
	if err != nil {
		return nil, err
	}
	type key struct {
		m           int
		label, kind string
	}
	type sums struct{ income, principal float64 }
	by := map[key]*sums{}
	for k, flows := range ahead {
		for _, f := range flows {
			m := MonthOffsetRaw(today, f.Date) - 1
			if m < 0 || m >= salaryMonths {
				continue
			}
			id := key{m, f.Label, f.Kind}
			if by[id] == nil {
				by[id] = &sums{}
			}
			by[id].income += runwayUAH(src.rates, f.Amount-f.Principal, k.Currency)
			by[id].principal += runwayUAH(src.rates, f.Principal, k.Currency)
		}
	}
	months := make([]SalaryMonth, salaryMonths)
	for m := range months {
		months[m] = SalaryMonth{Month: MonthKeyAt(today, m+1), Items: []SalaryItem{}}
	}
	for id, s := range by {
		mo := &months[id.m]
		it := SalaryItem{Label: id.label, Kind: id.kind, Estimate: id.kind == "funds",
			IncomeUAH:    state.Major(s.income, money.UAH),
			PrincipalUAH: state.Major(s.principal, money.UAH)}
		mo.Items = append(mo.Items, it)
		mo.IncomeUAH = mo.IncomeUAH.Add(it.IncomeUAH)
		mo.PrincipalUAH = mo.PrincipalUAH.Add(it.PrincipalUAH)
	}
	for m := range months {
		slices.SortFunc(months[m].Items, func(a, b SalaryItem) int {
			return cmp.Or(b.IncomeUAH.Cmp(a.IncomeUAH), cmp.Compare(a.Label, b.Label),
				cmp.Compare(a.Kind, b.Kind))
		})
	}
	return months, nil
}

// salaryFundPays — виплати на партію сертифікатів, у валюті фонду, мінорні.
//
// Реінвестуючий фонд пропущено разом із накопичувальним: готівкою він віддає
// лише остачу, що не поділилась на сертифікати, і вона залежить від усієї
// позиції, а не від докупленого.
func salaryFundPays(src *sources, today domain.Date) map[string][salaryMonths]int64 {
	out := map[string][salaryMonths]int64{}
	hold := domain.NewHoldings(src.lots, src.sales, src.bonds, src.fundOps, src.fundPrices,
		src.payoutDays(), today, domain.Arrived(src.statuses, today))
	for i := range hold.Funds {
		fp := hold.Funds[i].FundPosition
		ref := src.fundRefs[fp.Fund]
		if ref.Kind == store.FundAccumulating || ref.Kind == store.FundReinvesting || fp.PayoutDay <= 0 {
			continue
		}
		measured, _ := domain.DividendYieldNet(src.fundOps, &fp, today)
		// Без FundDividendFlows: та рахує від позиції й заокруглює до копійки
		// на кожному кроці, а тут потрібна рівна частка на партію.
		per := int64(math.Round(float64(salaryBatch*fp.LastPrice) / 100 *
			fundPayoutRatePct(ref, measured) / 100 / 12))
		var m [salaryMonths]int64
		for j := range m {
			// Після закриття фонд не платить (fundPayouts).
			on, _ := domain.NextPayoutDate(int(fp.PayoutDay), monthStart(today, j+1))
			if !fundClosed("", ref.CloseDate, on) {
				m[j] = per
			}
		}
		out[fp.Fund] = m
	}
	return out
}
