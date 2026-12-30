// Серія внесків: місяці поспіль, у яких внесеного вистачало на мету.
//
// Жила у state_progress.go разом із віхами «Шляху». Вкладку прибрано
// (ревізія 2026-10-03), а серію читає «Рік у цифрах» (/api/year) —
// смужку місяців «вистачило / ні», тож вона переїхала сюди й лишилась
// єдиним споживачем того, що колись було гейміфікацією.

package engine

import (
	"maps"
	"slices"

	"github.com/ODDsama/oddinvest/internal/domain"
	"github.com/ODDsama/oddinvest/internal/state"
	"github.com/ODDsama/oddinvest/internal/store"
	money "github.com/Rhymond/go-money"
)

// MonthMeasure — від чого міряти внесене за місяць: слово знімка ТОГО місяця, а
// не сьогоднішніх налаштувань. Мету міняють, і сьогоднішня заднім числом робила б
// «не вистачило» з місяців, у яких тоді вистачало.
type MonthMeasure struct {
	// Amount — «Треба» (month_need_uah); у GapOnly — «бракує понад план».
	// Мінорні одиниці валюти звітності, курсом дня On: внесене, проти якого
	// воно стає, теж іде курсами свого місяця.
	Amount int64
	On     domain.Date // дата знімка, з якого взято
	// GapOnly — «Треба» тоді ще не записували (до 0081), є лише нестача понад
	// план. Потрібно було не менше за неї, а наскільки більше — не дізнатись.
	GapOnly bool
	// PlanEnough — план доходу тоді сам виводив на мету.
	PlanEnough bool
}

// MeasureByMonth — мірки за місяцями (YYYY-MM), кожна з ОСТАННЬОГО знімка, що її
// знає: він бачив місяць найповніше. Знімки — за датою, як їх віддає
// ListSnapshots. Місяця без знімка, чи без мети, в мапі немає.
func (l CashLog) MeasureByMonth(snaps []store.Snapshot) map[string]MonthMeasure {
	out := map[string]MonthMeasure{}
	for _, sn := range snaps {
		m := monthOf(sn.Date)
		switch prev, ok := out[m]; {
		case sn.MonthNeedUAH >= 0:
			out[m] = MonthMeasure{Amount: l.day.conv(sn.MonthNeedUAH, money.UAH, sn.Date), On: sn.Date,
				PlanEnough: sn.MonthTargetUAH == 0}
		case sn.MonthTargetUAH > 0 && (!ok || prev.GapOnly):
			out[m] = MonthMeasure{Amount: l.day.conv(sn.MonthTargetUAH, money.UAH, sn.Date), On: sn.Date, GapOnly: true}
		}
	}
	return out
}

// Judge — чи вистачило внесеного в інструменти. known=false — сказати не можна, і
// це не «ні»:
//   - відома лише нестача понад план, а внесено більше за неї: до «Треба» могло
//     й не вистачити. Менше за нестачу — менше й за «Треба», тут «ні» певне;
//   - внесено менше за «Треба», але план сам виводив на мету: рівного внеску від
//     місяця ніхто не чекав, а чи виконано план, знімок не каже.
func (m MonthMeasure) Judge(got int64) (known, hit bool) {
	switch {
	case m.GapOnly:
		return got < m.Amount, false
	case m.Amount == 0 || got >= m.Amount:
		return true, true
	}
	return !m.PlanEnough, false
}

// streakDoc — місяці поспіль, у яких внесеного вистачило на мету.
type streakDoc struct {
	Months int `json:"months"`
	Best   int `json:"best"`
	// BrokenOn — місяць, у якому серія почалась заново. Факт, і більше
	// нічого: жодного поля, яке б його оцінювало, тут немає навмисно.
	BrokenOn string `json:"broken_on,omitempty"`

	// KnownFrom / UnknownBefore — З ЯКОГО МІСЯЦЯ ВЗАГАЛІ Є ЩО СУДИТИ.
	//
	// Місяць зараховується, коли внесено не менше, ніж ТОДІ було треба, а
	// відомо це лише зі знімка, зробленого тоді.
	// До першого знімка судити нічим — і мовчазний нуль читався б як
	// «ти зривався», хоч насправді це «застосунок тоді ще не дивився».
	KnownFrom      string `json:"known_from,omitempty"`
	UnknownBefore  bool   `json:"unknown_before,omitempty"`
	MonthsMeasured int    `json:"months_measured"`

	// Marks — та сама серія, розкладена помісячно.
	//
	// Months рахується з неї самої, тим самим проходом, — саме тому вони не
	// можуть розійтись.
	Marks []streakMark `json:"marks,omitempty"`
}

// streakMark — один місяць смужки.
//
// Known і Hit — РІЗНІ ПИТАННЯ, і саме тому їх двоє. Known:false означає
// «судити нічим» (MonthMeasure.Judge або знімка немає зовсім), а Hit:false —
// «внеску не вистачило». Один прапорець змусив би малювати власну сліпоту як
// зрив — рівно те, проти чого стоїть уся шапка цього файлу.
type streakMark struct {
	Month string `json:"month"`
	Known bool   `json:"known"`
	Hit   bool   `json:"hit"`

	// NeedUAH з ознаками є, лише коли їх знає знімок; ContribUAH — завжди: внесок
	// береться з подій руху грошей і від знімків не залежить зовсім.
	NeedUAH    state.Money `json:"need_uah,omitzero"`
	GapOnly    bool        `json:"gap_only,omitempty"`
	PlanEnough bool        `json:"plan_enough,omitempty"`
	ContribUAH state.Money `json:"contrib_uah,omitzero"`
}

// BuildStreak — місяці поспіль, у яких внесено не менше, ніж тоді було треба.
//
// ВНЕСЕНО береться з подій руху грошей (cashflow.go), а не зі знімків:
// це той самий журнал на межі інструмента, з якого рахується й «внесено»
// в документі стану.
//
// ТРЕБА береться зі ЗНІМКА того місяця (MeasureByMonth), а не з сьогоднішніх
// налаштувань: інакше ми переписували б минуле щоразу, коли мету змінюють, —
// підняв удвічі й заднім числом «зривався» пів року.
func BuildStreak(snaps []store.Snapshot, log CashLog, today domain.Date) streakDoc {
	// Внесено В ІНСТРУМЕНТИ, те саме означення, що CashSummary.Contrib:
	// покупки мінус виплати й виходи (знак події — з боку власника, тож мінус).
	// Папір, куплений на купон, що щойно прийшов, внеском не є: вони гасять одне
	// одного. Резерву й цілей тут немає: до мети вони не ведуть.
	got := map[string]int64{}
	for _, e := range log.Events {
		if e.Kind != FlowOutside {
			got[monthOf(e.Date)] -= e.Amount
		}
	}
	measures, cur := log.MeasureByMonth(snaps), log.day.currency()
	if len(measures) == 0 {
		return streakDoc{UnknownBefore: len(snaps) == 0}
	}
	first := slices.Min(slices.Collect(maps.Keys(measures)))
	out := streakDoc{KnownFrom: first, MonthsMeasured: len(measures)}

	// Смужка: СУЦІЛЬНИЙ ряд від першого відомого місяця до попереднього.
	//
	// Суцільний, а не «лише виміряні»: діра в знімках дає клітинку
	// known:false, і саме вона показує розрив ЗНАННЯ. Стиснувши ряд до
	// відомих місяців, ми поставили б поруч два місяці, між якими
	// насправді лежить третій.
	//
	// ВІКНА НЕМАЄ. Смужка віддається цілком, скільки її є: коротка й
	// обрізана виглядають однаково, а означають різне.
	//
	// Поточного місяця в ній немає: він ще не закінчився, і зарахувати його
	// означало б святкувати наперед, а не зарахувати — обірвати серію першого ж
	// числа.
	for m := first; m != "" && m < monthOf(today); m = domain.ShiftMonth(m, 1) {
		mk := streakMark{Month: m, ContribUAH: state.Minor(got[m], cur)}
		if ms, ok := measures[m]; ok {
			mk.Known, mk.Hit = ms.Judge(got[m])
			mk.NeedUAH, mk.GapOnly, mk.PlanEnough = state.Minor(ms.Amount, cur), ms.GapOnly, ms.PlanEnough
		}
		out.Marks = append(out.Marks, mk)
		if mk.Hit {
			out.Months++
			out.Best = max(out.Best, out.Months)
			continue
		}
		// Невідомий місяць обриває серію, але зривом не є: обрив знання — не
		// пропущений внесок.
		if mk.Known && out.Months > 0 {
			out.BrokenOn = m
		}
		out.Months = 0
	}
	return out
}

func monthOf(d domain.Date) string { return string(d)[:7] }
