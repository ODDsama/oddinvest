// Чи зсувається дата мети — і через що.
//
// Прогноз каже «мета — березень 2034-го» і доти не памʼятав, що казав місяць
// тому. Тепер добовий знімок несе цю дату разом із входами, з яких її
// пораховано (0075), і тут вони порівнюються із сьогоднішніми.
//
// ПРИЧИНИ — НЕ ДРУГА МОДЕЛЬ, А ТА САМА. Сьогоднішній вхід проєкції крок за
// кроком повертається до старого: спершу темп, далі курс, ставка,
// знецінення, сама мета. Скільки місяців зрушив кожен крок — стільки ця
// причина й важить. Останній доданок, «капітал», — різниця між тим, що модель
// каже на старих умовах про сьогоднішній портфель, і тим, що вона казала тоді:
// портфель виріс швидше чи повільніше, ніж обіцяла вона сама.
//
// Доданки ЗАВЖДИ сходяться зі зсувом: це один ланцюжок, а не окремі досліди.
// Ціна названа тут: вага кожної причини залежить від порядку кроків, бо вони
// взаємодіють (темп важить більше за вищої ставки). Порядок сталий.
//
// Лише «за фактом»: дата за планом дорівнює дедлайну за побудовою
// (store.SnapshotOf). Точність — місяць, бо помісячна сама модель; вікна тому
// календарні (місяць тому, а не тридцять днів), інакше дата стрибала б на
// місяць лише від того, що вікно перетнуло перше число.
package engine

import (
	"context"
	"time"

	money "github.com/Rhymond/go-money"

	"github.com/ODDsama/oddinvest/internal/domain"
	"github.com/ODDsama/oddinvest/internal/fx"
	"github.com/ODDsama/oddinvest/internal/store"
)

// goalShiftMinDays — менший вік запису порівнювати нема сенсу: модель
// крокує місяцями.
const goalShiftMinDays = 7

// shiftLookbackDays — скільки ще назад від межі вікна шукати запис, коли самого
// того дня його немає (сервіс лежав). Старший запис — уже не «місяць тому».
const shiftLookbackDays = 14

// GoalETA — прогнозна дата: "date", "never" (не за 60 років), "reached".
type GoalETA struct {
	State string `json:"state"`
	// Month — РРРР-ММ-01, лише для State = "date".
	Month string `json:"month,omitempty"`
}

// GoalShiftSteps — на скільки місяців дату зсунула кожна причина. Плюс —
// пізніше, мінус — раніше. Сума дорівнює зсуву.
type GoalShiftSteps struct {
	Pace    int `json:"pace"`    // виміряний темп внесків
	Rate    int `json:"rate"`    // ставки реінвесту й припущення про них
	Deval   int `json:"deval"`   // очікуване знецінення гривні
	FX      int `json:"fx"`      // курс НБУ
	Goal    int `json:"goal"`    // сама сума мети
	Capital int `json:"capital"` // капітал ріс не так, як обіцяла модель
}

// GoalShiftRow — порівняння з одним минулим днем.
type GoalShiftRow struct {
	// Key — month / quarter / year / start (найдавніший запис).
	Key  string      `json:"key"`
	From domain.Date `json:"from"`
	Was  GoalETA     `json:"was"`
	// Months — зсув; nil, коли один із кінців не є датою.
	Months *int `json:"months,omitempty"`
	// Steps — nil ще й тоді, коли мета стає недосяжною на проміжному
	// кроці: відняти «ніколи» від дати нема як.
	Steps *GoalShiftSteps `json:"steps,omitempty"`
}

// MilestoneShift — зсув дати рубежу проти найближчого з тих самих вікон.
type MilestoneShift struct {
	ID     int64       `json:"id"`
	From   domain.Date `json:"from"`
	Was    GoalETA     `json:"was"`
	Months *int        `json:"months,omitempty"`
}

// GoalShiftDoc — відповідь GET /api/goal-shift.
type GoalShiftDoc struct {
	// Now — nil, коли прогнозу за фактом сьогодні немає (мета, дедлайн
	// або темп не відомі).
	Now *GoalETA `json:"now,omitempty"`
	// Since — перший день запису; порожньо — ще жодного.
	Since      domain.Date      `json:"since,omitempty"`
	Rows       []GoalShiftRow   `json:"rows"`
	Milestones []MilestoneShift `json:"milestones"`
}

func etaOf(ym int64) GoalETA {
	switch ym {
	case store.GoalNever:
		return GoalETA{State: "never"}
	case store.GoalReached:
		return GoalETA{State: "reached"}
	}
	return GoalETA{State: "date", Month: string(domain.NewDate(
		time.Date(int(ym/100), time.Month(ym%100), 1, 0, 0, 0, 0, time.UTC)))}
}

// ymDiff — на скільки місяців a пізніше за b; false, якщо це не дві дати.
func ymDiff(a, b int64) (int, bool) {
	if a <= store.GoalReached || b <= store.GoalReached {
		return 0, false
	}
	return int((a/100-b/100)*12 + a%100 - b%100), true
}

func shiftOf(now, was int64) *int {
	if d, ok := ymDiff(now, was); ok {
		return &d
	}
	return nil
}

// shiftWindow — одне вікно порівняння й індекс запису, який у нього потрапив.
type shiftWindow struct {
	key string
	i   int
}

// shiftWindows вибирає записи для порівняння. dates — за зростанням.
//
// Запис шукається на межу вікна або трохи раніше (shiftLookbackDays).
// Найдавніший запис іде окремим рядком, якщо жодне вікно його не взяло: у
// перші тижні це єдине, що є.
func shiftWindows(dates []domain.Date, today domain.Date) []shiftWindow {
	var out []shiftWindow
	if len(dates) == 0 {
		return out
	}
	for _, w := range []struct {
		key    string
		months int
	}{{"month", 1}, {"quarter", 3}, {"year", 12}} {
		to := today.AddMonthsClamp(-w.months)
		for i := len(dates) - 1; i >= 0; i-- {
			if dates[i].After(to) {
				continue
			}
			if !dates[i].Before(to.AddDays(-shiftLookbackDays)) {
				out = append(out, shiftWindow{w.key, i})
			}
			break
		}
	}
	taken := len(out) > 0 && out[len(out)-1].i == 0
	if !taken && !dates[0].After(today.AddDays(-goalShiftMinDays)) {
		out = append(out, shiftWindow{"start", 0})
	}
	return out
}

// goalYM — дата мети за фактичним темпом на цьому вході: те саме, що
// рядок «За фактом» (buildProjection), у словнику знімка.
func goalYM(in projectionInput) int64 {
	sl := newSleeveFactory(in).buildPlanFree(in.ActualMonthly, 0)
	return store.GoalYM(in.Today, domain.MonthsToReachSleeves(
		sl, in.Deval, *in.Settings.GoalAmountUAH, goalHorizonMonths))
}

// goalShiftSteps розкладає зсув від запису sn до now. rates — курси того дня.
func goalShiftSteps(in projectionInput, now int64, sn store.Snapshot, rates fx.Rates) *GoalShiftSteps {
	// Налаштування — копією: вказівник спільний із документом.
	set := *in.Settings
	in.Settings = &set
	var out GoalShiftSteps
	prev := now
	ok := true
	step := func(dst *int) {
		cur := goalYM(in)
		d, dated := ymDiff(prev, cur)
		ok = ok && dated
		*dst, prev = d, cur
	}

	in.ActualMonthly = float64(sn.FCPaceUAH) / 100
	step(&out.Pace)

	// Мета в доларах їде разом із курсом, тож її гривневе число
	// перераховується тут, а не в кроці «мета».
	goal := *set.GoalAmountUAH
	if cur := set.GoalCurrency; cur != "" && cur != money.UAH {
		was, ok1 := fx.RateMajor(cur, rates)
		is, ok2 := fx.RateMajor(cur, in.Rates)
		if ok1 && ok2 && is > 0 {
			goal *= was / is
			set.GoalAmountUAH = &goal
		}
	}
	in.Rates = rates
	step(&out.FX)

	market := make(map[string]marketRate, len(in.MarketRateByCur))
	for cur, r := range in.MarketRateByCur {
		market[cur] = r
	}
	for cur, bp := range map[string]int64{
		money.UAH: sn.FCRateUAHBP, money.USD: sn.FCRateUSDBP, money.EUR: sn.FCRateEURBP,
	} {
		// −1 — рукава тоді не було; сьогоднішня ставка лишається.
		if bp >= 0 {
			market[cur] = marketRate{Pct: float64(bp) / 100}
		}
	}
	in.MarketRateByCur = market
	if sn.FCTerminalBP >= 0 {
		v := float64(sn.FCTerminalBP) / 100
		set.TerminalRatePct = &v
	}
	if sn.FCGlideMonths >= 0 {
		v := float64(sn.FCGlideMonths) / 12
		set.RateGlideYears = &v
	}
	step(&out.Rate)

	in.Deval = float64(sn.FCDevalBP) / 100
	step(&out.Deval)

	was := float64(sn.FCGoalUAH) / 100
	set.GoalAmountUAH = &was
	step(&out.Goal)

	d, dated := ymDiff(prev, sn.FCGoalYM)
	if !ok || !dated {
		return nil
	}
	out.Capital = d
	return &out
}

// GoalShift — GET /api/goal-shift.
func (e *Engine) GoalShift(ctx context.Context, now time.Time) (*GoalShiftDoc, error) {
	today := domain.NewDate(now)
	out := &GoalShiftDoc{Rows: []GoalShiftRow{}, Milestones: []MilestoneShift{}}
	tap, err := e.realProjectionTap(ctx, now)
	if err != nil {
		return nil, err
	}
	in := tap.in
	prj := buildProjection(in)

	all, err := e.st.ListSnapshots(ctx, "", today.AddDays(-1))
	if err != nil {
		return nil, err
	}
	var snaps []store.Snapshot
	var dates []domain.Date
	for i := range all {
		if all[i].FCGoalYM != store.GoalNotCounted {
			snaps, dates = append(snaps, all[i]), append(dates, all[i].Date)
		}
	}
	if len(dates) > 0 {
		out.Since = dates[0]
	}
	if prj.Forecast != nil && !prj.Forecast.GoalAmount.IsZero() && in.hasPace() {
		nowYM := goalYM(in)
		eta := etaOf(nowYM)
		out.Now = &eta
		for _, w := range shiftWindows(dates, today) {
			sn := snaps[w.i]
			row := GoalShiftRow{Key: w.key, From: sn.Date, Was: etaOf(sn.FCGoalYM),
				Months: shiftOf(nowYM, sn.FCGoalYM)}
			if row.Months != nil {
				rates, rerr := e.ratesOn(ctx, in.Rates, sn.Date)
				if rerr != nil {
					return nil, rerr
				}
				row.Steps = goalShiftSteps(in, nowYM, sn, rates)
			}
			out.Rows = append(out.Rows, row)
		}
	}

	if !in.hasPace() {
		return out, nil
	}
	etas, err := e.st.ListMilestoneETAs(ctx)
	if err != nil {
		return nil, err
	}
	for _, m := range prj.Milestones {
		if m.AmountUAH.IsZero() {
			continue
		}
		var past []store.MilestoneETA
		var pd []domain.Date
		for _, h := range etas {
			// Та сама сума: дата до мільйона не відповідає на питання про
			// півтора.
			if h.MilestoneID == m.ID && h.Amount == m.AmountNative.Minor() &&
				h.Currency == m.Currency && h.Date.Before(today) {
				past, pd = append(past, h), append(pd, h.Date)
			}
		}
		// Одне вікно, найближче: у рядку таблиці місця на чотири немає.
		ws := shiftWindows(pd, today)
		if len(ws) == 0 {
			continue
		}
		h := past[ws[0].i]
		out.Milestones = append(out.Milestones, MilestoneShift{ID: m.ID, From: h.Date,
			Was: etaOf(h.YM), Months: shiftOf(store.GoalYM(today, m.ActualMonths), h.YM)})
	}
	return out, nil
}

// ratesOn — курси дня on для тих самих валют, що в cur. Валюта без точки
// історії лишається на сьогоднішньому курсі: крок «курс» про неї мовчить.
func (e *Engine) ratesOn(ctx context.Context, cur fx.Rates, on domain.Date) (fx.Rates, error) {
	out := make(fx.Rates, len(cur))
	for code, r := range cur {
		p, err := e.st.RatePointOnOrBefore(ctx, code, on)
		if err != nil {
			return nil, err
		}
		if p.RateE4 > 0 {
			r = p.RateE4
		}
		out[code] = r
	}
	return out, nil
}
