// Проміжні цілі капіталу: чи встигаю до кожного рубежу.
//
// МОДЕЛЬ ТА САМА, ЩО В МЕТИ, і це єдина причина, чому рахується тут, а не
// окремо: рубіж — точка на тій самій кривій. Інша формула дала б рубіж,
// досягнутий пізніше за мету, яка за ним стоїть.
//
// РУБІЖ НЕ ЗАЛЕЖИТЬ ВІД МЕТИ. Мета без дедлайну чи взагалі не задана
// гасить віяло прогнозів, але не питання «коли буде перший мільйон».
//
// ЧОМУ ДВІ ДАТИ. «За планом» — самі заведені джерела доходу, без надбавки,
// яку застосунок вивів би з мети: з надбавкою відповідь була б «якщо
// вносити скільки треба», тобто про ідеал, а не про людину. «За фактом» —
// виміряний темп. Вирок «не встигаю» стоїть на факті, а без нього — на
// плані, тим самим порядком, що в чутливості.
package engine

import (
	"math"

	money "github.com/Rhymond/go-money"

	"github.com/ODDsama/oddinvest/internal/domain"
	"github.com/ODDsama/oddinvest/internal/fx"
	"github.com/ODDsama/oddinvest/internal/state"
)

func buildMilestones(in projectionInput, factory sleeveFactory) []state.CapitalMilestone {
	if len(in.Milestones) == 0 {
		return nil
	}
	plan := factory.build(0, 0)
	var actual []domain.Sleeve
	if in.ActualMonthly > 0 {
		actual = factory.buildPlanFree(in.ActualMonthly, 0)
	}
	// Той самий старт, від якого крокує модель: інакше смужка показувала б
	// 100 %, а прогноз — «ще місяць».
	now := domain.ProjectSleeves(plan, in.Deval, 0).TodayUAH

	out := make([]state.CapitalMilestone, 0, len(in.Milestones))
	for _, m := range in.Milestones {
		row := state.CapitalMilestone{
			ID: m.ID, Name: m.Name, Currency: m.Currency, DueDate: string(m.DueDate),
			AmountNative: state.Minor(m.Amount, m.Currency),
		}
		// Без курсу рубіж нема з чим порівняти; рядок лишається, щоб його
		// було видно й можна було виправити.
		u, err := fx.ToUAH(money.New(m.Amount, m.Currency), in.Rates)
		if err != nil {
			out = append(out, row)
			continue
		}
		row.AmountUAH = state.Of(u)
		goal := row.AmountUAH.Major()

		eta := domain.MonthsToReachSleeves(plan, in.Deval, goal, goalHorizonMonths)
		row.PlanMonths, row.PlanDate = eta, goalDate(in.Today, eta)
		if actual != nil {
			eta = domain.MonthsToReachSleeves(actual, in.Deval, goal, goalHorizonMonths)
			row.ActualMonths, row.ActualDate = eta, goalDate(in.Today, eta)
		}
		row.Reached = eta == -1
		if row.Reached {
			row.DonePct = 100
			out = append(out, row)
			continue
		}
		// Вниз, а не до найближчого: 99,96 % не мають читатись як «досягнуто».
		row.DonePct = math.Floor(math.Max(0, now)/goal*1000) / 10
		if m.DueDate != "" {
			left := 0
			if m.DueDate.After(in.Today) {
				left = fullMonthsUntil(in.Today, m.DueDate)
				row.RequiredMonthly = state.Major(domain.RequiredMonthlySleeves(
					factory.buildPlanFree(1, 0), in.Deval, goal, left), money.UAH)
			}
			row.MonthsLeft = left
			row.Behind = eta == 0 || eta > left
		}
		out = append(out, row)
	}
	return out
}
