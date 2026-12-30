// Рік у цифрах — GET /api/year?year=YYYY.
//
// Та сама природа, що в підсумку місяця (handlers_period.go): сторінка
// дивиться назад на ЗАКРИТИЙ період як на ціле, і нічого тут не
// рахується вдруге. Гроші — SummarizeCash, «було → стало» —
// periodStructureOf, рішення — periodDecisionsOf, місяці — та сама
// смужка серії (BuildStreak, engine/streak.go). Рік лише складає їх
// поруч і додає те, чого місяць не має:
//
//   - хітмап днів (Days) — кожен день року з рухом грошей і рівень
//     інтенсивності, порахований ТУТ, а не в браузері (CLAUDE.md §5);
//   - смужка місяців (Months) і найкращий серед них.
//
// Чого тут свідомо НЕМАЄ: податку. Податковий звіт уже є окремою
// ручкою з власним курсом на дату події (/api/tax); сторінка складає їх
// поруч сама. Другий примірник тих
// самих чисел тут розійшовся б із першим.
package api

import (
	"fmt"
	"math"
	"net/http"
	"sort"
	"strconv"
	"time"

	"github.com/ODDsama/oddinvest/internal/domain"
	"github.com/ODDsama/oddinvest/internal/engine"
	"github.com/ODDsama/oddinvest/internal/state"
	"github.com/ODDsama/oddinvest/internal/store"
	money "github.com/Rhymond/go-money"
)

type yearMonth struct {
	// Month — і дата області (present: asof): у валюті звітності місяць
	// перекладається курсом свого кінця, поточний — сьогоднішнім.
	Month string `json:"month" money:"asof"`
	// OwnUAH, ContribUAH, IncomeUAH — ті самі слова, що в periodMoney: усі
	// внесені, з них в інструменти, і дохід без повернутого тіла.
	OwnUAH     state.Money `json:"own_uah"`
	ContribUAH state.Money `json:"contributed_uah"`
	IncomeUAH  state.Money `json:"income_uah"`
	// Решта — зі смужки серії (engine.streakMark): «Треба» ТОГО місяця зі
	// знімка, і Known:false означає «сказати не можна», а не «не вистачило».
	NeedUAH    state.Money `json:"need_uah,omitzero"`
	GapOnly    bool        `json:"gap_only,omitempty"`
	PlanEnough bool        `json:"plan_enough,omitempty"`
	Known      bool        `json:"known"`
	Hit        bool        `json:"hit"`
}

// yearDay — один день із рухом грошей. Lvl — рівень інтенсивності 1..4
// за квартилями суми |подушка й цілі|+|надійшло|+|куплено| серед активних
// днів року; нуль не буває (дні без руху в списку відсутні).
//
// OutsideUAH, а не «внесено»: з ревізії 2026-10-03 внесок — це нетто на
// межі інструмента (покупки мінус виплати), тобто він уже складається з
// двох полів поруч. Окремим полем лишились лише рухи подушки й цілей, і
// назва «contributed» обіцяла б більше, ніж поле несе.
//
// ReceivedUAH — усе, що того дня надійшло, РАЗОМ із повернутим тілом:
// хітмап міряє рух, а не заробіток, і день погашення — найбільший рух.
//
// PurchaseUAH — куплене мінус продане, той самий знак, що в periodMoney.
// MovedUAH — переведене з портфеля в резерв; у резерві ті самі гроші вже
// стоять в OutsideUAH, тож у рівень дня вони йдуть один раз.
type yearDay struct {
	Date        string      `json:"date" money:"asof"`
	OutsideUAH  state.Money `json:"outside_uah,omitzero"`
	ReceivedUAH state.Money `json:"received_uah,omitzero"`
	PurchaseUAH state.Money `json:"purchased_uah,omitzero"`
	MovedUAH    state.Money `json:"moved_uah,omitzero"`
	Lvl         int         `json:"lvl"`
}

type yearResp struct {
	Year int `json:"year"`
	// DefaultYear — рік, який відкривається без вибору. Сторінка звіряє з
	// ним показаний: збіг означає «останній», і памʼятати його числом не
	// можна — за рік воно стало б торішнім.
	DefaultYear int    `json:"default_year"`
	From        string `json:"from"`
	// To — дата області для підсумків року (present: asof), як у періоду.
	To string `json:"to" money:"asof"`
	// Partial — рік ще триває: числа «поки що», і сторінка каже це
	// вголос замість того, щоб читатись як провал.
	Partial bool `json:"partial"`
	// Years — які роки є взагалі: від першого руху грошей до сьогодні.
	Years []int `json:"years"`

	Money   periodMoney `json:"money"`
	IdleUAH state.Money `json:"idle_uah"`

	Structure     *periodStructure `json:"structure,omitempty"`
	StructureNote string           `json:"structure_note,omitempty"`

	Months    []yearMonth `json:"months"`
	BestMonth *yearMonth  `json:"best_month,omitempty"`

	Decisions periodDecisions `json:"decisions"`
	Days      []yearDay       `json:"days"`
}

func (s *Server) handleYear(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	today := domain.NewDate(time.Now())
	events, err := s.CashEvents(ctx)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	def := defaultYear(events, today)
	year := def
	if q := r.URL.Query().Get("year"); q != "" {
		y, err := strconv.Atoi(q)
		if err != nil || y < 2000 || y > 2200 {
			writeErr(w, http.StatusBadRequest, fmt.Errorf("рік має вигляд YYYY, а не %q", q))
			return
		}
		year = y
	}
	from := domain.Date(fmt.Sprintf("%04d-01-01", year))
	to := domain.Date(fmt.Sprintf("%04d-12-31", year))

	snaps, err := s.st.ListSnapshots(ctx, "", to)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	list, err := s.st.ListDecisions(ctx)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	out := buildYear(year, from, to, today, events, snaps, list)
	out.DefaultYear = def
	if err := s.Present(r.Context(), &out); err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

// buildYear — чиста функція над готовими даними (як buildProgress).
func buildYear(year int, from, to, today domain.Date, events []engine.FlowEvent,
	snaps []store.Snapshot, list []store.Decision) yearResp {

	sum := engine.SummarizeCash(events, from, to)
	out := yearResp{
		Year: year, From: string(from), To: string(to),
		Partial: to.After(today),
		Years:   yearsOf(events, snaps, today),
		Money:   periodMoneyOf(sum, sum.IncomeUAH, sum.PrincipalUAH, sum.PurchaseUAH, sum.MovedUAH, sum.OutsideUAH),
		Months:  []yearMonth{},
		Days:    []yearDay{},
	}

	byDay := map[string]*yearDay{}
	for _, e := range sum.Rows {
		d := byDay[string(e.Date)]
		if d == nil {
			d = &yearDay{Date: string(e.Date)}
			byDay[string(e.Date)] = d
		}
		switch e.Kind {
		case engine.FlowIncome:
			d.ReceivedUAH = d.ReceivedUAH.Add(state.Minor(e.UAH, money.UAH))
		case engine.FlowPurchase:
			d.PurchaseUAH = d.PurchaseUAH.Add(state.Minor(-e.UAH, money.UAH))
		case engine.FlowMoved:
			d.MovedUAH = d.MovedUAH.Add(state.Minor(e.UAH, money.UAH))
		case engine.FlowOutside:
			// День, коли відклав у подушку чи ціль, — теж день із рухом.
			d.OutsideUAH = d.OutsideUAH.Add(state.Minor(e.UAH, money.UAH))
		}
	}
	out.IdleUAH = state.Major(sum.Major(domain.IdleIncome(idleInputs(sum.Rows))), money.UAH)
	out.Days = heatDays(byDay)

	out.Structure, out.StructureNote = periodStructureOf(snaps, from, "рік", "року")
	out.Decisions = periodDecisionsOf(list, from, to, "рік")

	// Місяці — зі смужки серії. Поточного місяця вона не містить (він ще
	// триває), і тут його теж немає — за тим самим доводом.
	prefix := fmt.Sprintf("%04d-", year)
	for _, mk := range engine.BuildStreak(snaps, events, today).Marks {
		if len(mk.Month) < 4 || mk.Month[:5] != prefix {
			continue
		}
		first := domain.Date(mk.Month + "-01")
		ms := engine.SummarizeCash(events, first, first.AddMonths(1).AddDays(-1))
		out.Months = append(out.Months, yearMonth{
			Month: mk.Month, OwnUAH: state.Minor(ms.OwnUAH(), money.UAH),
			ContribUAH: mk.ContribUAH, IncomeUAH: state.Minor(ms.IncomeUAH, money.UAH),
			NeedUAH: mk.NeedUAH, GapOnly: mk.GapOnly, PlanEnough: mk.PlanEnough,
			Known: mk.Known, Hit: mk.Hit,
		})
	}
	// Найкращий — за всіма внесеними, разом із резервом: плитка поруч зі
	// «Внесено своїх» каже про те саме число.
	for i := range out.Months {
		if out.BestMonth == nil || out.Months[i].OwnUAH.Cmp(out.BestMonth.OwnUAH) > 0 {
			out.BestMonth = &out.Months[i]
		}
	}
	if out.BestMonth != nil && out.BestMonth.OwnUAH.Major() <= 0 {
		out.BestMonth = nil
	}
	return out
}

// heatDays — дні з рухом, за датою, з рівнем 1..4 за квартилями величини
// руху серед активних днів. Квартилі, а не частка від максимуму: один
// великий внесок інакше зробив би решту року блідою.
func heatDays(byDay map[string]*yearDay) []yearDay {
	out := make([]yearDay, 0, len(byDay))
	mags := make([]float64, 0, len(byDay))
	magOf := func(d *yearDay) float64 {
		return max(math.Abs(d.OutsideUAH.Major()), d.MovedUAH.Major()) +
			math.Abs(d.ReceivedUAH.Major()) + math.Abs(d.PurchaseUAH.Major())
	}
	for _, d := range byDay {
		mag := magOf(d)
		if mag == 0 {
			continue
		}
		out = append(out, *d)
		mags = append(mags, mag)
	}
	sort.Float64s(mags)
	q := func(p float64) float64 {
		if len(mags) == 0 {
			return 0
		}
		i := int(p * float64(len(mags)-1))
		return mags[i]
	}
	q1, q2, q3 := q(0.25), q(0.5), q(0.75)
	for i := range out {
		mag := magOf(&out[i])
		switch {
		case mag > q3:
			out[i].Lvl = 4
		case mag > q2:
			out[i].Lvl = 3
		case mag > q1:
			out[i].Lvl = 2
		default:
			out[i].Lvl = 1
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Date < out[j].Date })
	return out
}

// defaultYear — рік останнього закритого місяця (lastClosedMonth), але не
// раніший за перший рух грошей: хто почав у січні, тому минулий рік
// показав би порожнечу, якої серед кнопок року й немає.
func defaultYear(events []engine.FlowEvent, today domain.Date) int {
	years := yearsOf(events, nil, today)
	return max(lastClosedMonth(today).Year(), years[len(years)-1])
}

// yearsOf — роки від першого руху грошей (або знімка) до сьогодні.
func yearsOf(events []engine.FlowEvent, snaps []store.Snapshot, today domain.Date) []int {
	first := today.Year()
	for _, e := range events {
		if y := e.Date.Year(); y < first {
			first = y
		}
	}
	for _, sn := range snaps {
		if y := sn.Date.Year(); y < first {
			first = y
		}
	}
	out := make([]int, 0, today.Year()-first+1)
	for y := today.Year(); y >= first; y-- {
		out = append(out, y)
	}
	return out
}
