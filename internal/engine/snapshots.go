// «Як росте» по днях: з чого складався портфель кожного вечора і скільки в нього
// внесено.
//
// КРИВА — З ЖУРНАЛІВ, А НЕ ЗІ ЗНІМКІВ, тим самим розрахунком, що «Місяць», «Рік» і «Що
// змінилось» (standOn, довід у шапці state_delta.go). Доти вона стояла на добових
// знімках, а знімок знає лише те, що було занесено того ранку. Купівля, дописана
// заднім числом, у «Внесено» лягала своєю датою, а в капітал — днем запису: серпень
// тут утрачав стільки, скільки «Місяць» показував заробленим. А пропуск у знімках
// скидав на один місяць рух кількох.
//
// ЗНІМОК ЛИШАЄТЬСЯ АРХІВОМ (таблиця під кривою) і єдиним джерелом двох чисел, яких із
// журналів не відновити: скільки того дня бракувало до мети й скільки було боргів.
//
// «ВНЕСЕНО» — externalMoves (state_money.go), той самий склад, що скрізь.
package engine

import (
	"context"
	"sort"
	"strings"
	"time"

	money "github.com/Rhymond/go-money"

	"github.com/ODDsama/oddinvest/internal/domain"
	"github.com/ODDsama/oddinvest/internal/state"
	"github.com/ODDsama/oddinvest/internal/store"
)

// SnapshotRow — один день: що про нього записано і чим він був насправді.
type SnapshotRow struct {
	Date domain.Date
	// Snapshot — записане того ранку; nil — знімка за цей день немає.
	Snapshot *store.Snapshot
	// Live — рядок зібраний із документа на момент запиту, у БД його
	// немає. Архівна таблиця під кривою такий рядок пропускає: вона про
	// записане, а не про стан.
	Live bool
	// Put — зовнішні гроші, що зайшли до кінця дня Date включно, нето, у
	// валюті звітності: кожен рух КУРСОМ СВОГО ДНЯ (dayRates). Капітал
	// кожного дня стоїть за тодішнім курсом, і внесок, переоцінений
	// сьогоднішнім, сховав би зміну курсу в «Внесено».
	Put state.Money
	// Stand — лише в кривої (live).
	Stand *DayStand
}

// DayStand — капітал на вечір дня й види, з яких він складається. Накопичене лежить при
// своєму інструменті, як у «Структурі» й на «Машині часу»: купон — в ОВДП, відсотки — у
// вкладах. Гривня; у валюту звітності переводить презентер курсом цього дня.
type DayStand struct {
	Capital  state.Money `json:"capital"`
	Bonds    state.Money `json:"bonds"`
	Funds    state.Money `json:"funds"`
	NPF      state.Money `json:"npf"`
	Deposits state.Money `json:"deposits"`
	Reserve  state.Money `json:"reserve"`
	Goals    state.Money `json:"goals"`
	// NetWorth — капітал мінус борги. Немає поля — борги того дня невідомі.
	NetWorth state.Money `json:"net_worth,omitzero"`
}

// SnapshotSeries — добові знімки за [from, to] (порожня межа — без межі). З live —
// крива: КОЖЕН день від першого запису до сьогодні, є за нього знімок чи немає.
func (e *Engine) SnapshotSeries(ctx context.Context, from, to domain.Date, now time.Time, live bool) ([]SnapshotRow, error) {
	snaps, err := e.st.ListSnapshots(ctx, from, to)
	if err != nil {
		return nil, err
	}
	rows := make([]SnapshotRow, 0, len(snaps))
	for i := range snaps {
		rows = append(rows, SnapshotRow{Date: snaps[i].Date, Snapshot: &snaps[i]})
	}
	today := domain.NewDate(now)
	src, err := e.loadSources(ctx, today)
	if err != nil {
		return nil, err
	}
	if live {
		if rows, err = e.standByDay(ctx, src, rows, from, to, now); err != nil {
			return nil, err
		}
	}
	if err := externalByDay(src, rows, today); err != nil {
		return nil, err
	}
	return rows, nil
}

// standByDay — рядок на кожен день вікна, із капіталом того вечора.
//
// Сьогодні — з документа, а не з журналів: кінець кривої мусить дорівнювати капіталу в
// шапці до копійки. Він ЗАМІНЮЄ ранковий знімок і в БД не пишеться. Якщо документ не
// зібрався, сьогоднішній день рахується як решта — крива без живої точки краща за
// п'ятисотку.
func (e *Engine) standByDay(ctx context.Context, src *sources, snaps []SnapshotRow,
	from, to domain.Date, now time.Time) ([]SnapshotRow, error) {
	today := domain.NewDate(now)
	items, _, err := timelineItems(src, today)
	if err != nil {
		return nil, err
	}
	// Вид — початок ключа позиції: «bond:ISIN», «goal:id», «reserve».
	byKind := map[string][]timelineItem{}
	for _, it := range items {
		kind, _, _ := strings.Cut(it.item, ":")
		byKind[kind] = append(byKind[kind], it)
	}
	start := firstMove(items)
	if len(snaps) > 0 && (start == "" || snaps[0].Date.Before(start)) {
		start = snaps[0].Date
	}
	if start == "" {
		start = today
	}
	end := today
	if to != "" {
		end = min(to, today)
	}
	var rows []SnapshotRow
	for day := max(start, from); !day.After(end); day = day.AddDays(1) {
		row := SnapshotRow{Date: day}
		if len(snaps) > 0 && snaps[0].Date == day {
			row, snaps = snaps[0], snaps[1:]
		}
		if day == today {
			doc, err := e.BuildState(ctx, now)
			if err == nil {
				sn := store.SnapshotOf(today, doc)
				row.Snapshot, row.Live, row.Stand = &sn, true, dayStandOf(today, doc)
				rows = append(rows, row)
				break
			}
			if e.log != nil {
				e.log.Warn("жива точка кривої не зібралась", "err", err)
			}
		}
		on := func(kind string) Stand { return standOn(src, byKind[kind], day, day) }
		bonds, deposits := on("bond"), on("deposit")
		row.Stand = newDayStand(bonds.Capital(), on("fund").Capital(), on("npf").Capital(),
			deposits.Capital(), on("reserve").Capital(), on("goal").Capital())
		if owed, ok := debtOf(row.Snapshot, bonds.Accrued+deposits.Accrued); ok {
			row.Stand.NetWorth = row.Stand.Capital.Sub(state.Minor(owed, money.UAH))
		}
		rows = append(rows, row)
	}
	return rows, nil
}

func newDayStand(bonds, funds, npf, deposits, reserve, goals int64) *DayStand {
	uah := func(v int64) state.Money { return state.Minor(v, money.UAH) }
	return &DayStand{Capital: uah(bonds + funds + npf + deposits + reserve + goals),
		Bonds: uah(bonds), Funds: uah(funds), NPF: uah(npf),
		Deposits: uah(deposits), Reserve: uah(reserve), Goals: uah(goals)}
}

func dayStandOf(today domain.Date, doc *state.Doc) *DayStand {
	s, owed := StandOf(today, doc), doc.DepositsAccruedUAH.Minor()
	out := newDayStand(s.Bonds+s.Accrued-owed, s.Funds, s.NPF, s.Deposits+owed, s.Reserve, s.Goals)
	out.NetWorth = doc.NetWorthUAH
	return out
}

// debtOf — борги того дня: капітал знімка мінус його ж чистий. Саме різниця, а не готовий
// чистий капітал: той стоїть за тодішніми записами, а смуги під ним — за нинішніми, і
// дописана заднім числом купівля читалась би боргом.
//
// accrued — накопичене з журналів: у знімках, старших за 0063, його не записано, хоч у
// чистому капіталі воно вже було. false — тоді боргів не рахували.
func debtOf(sn *store.Snapshot, accrued int64) (int64, bool) {
	if sn == nil || sn.NetWorthUAH == 0 {
		return 0, false
	}
	if sn.AccruedUAH >= 0 {
		accrued = sn.AccruedUAH
	}
	return sn.NominalUAHEq + accrued + sn.FundsUAH + sn.DepositsUAH + sn.NPFUAH +
		sn.ReserveUAH + sn.GoalsUAH - sn.NetWorthUAH, true
}

// externalByDay — накопичені зовнішні гроші на кінець дня кожного рядка.
//
// Курс — дня руху, те саме правило, що в плитці «Внесено за місяць»: під
// кривою стоїть «Внесено цього місяця», і воно мусить збігатись із нею до
// копійки, інакше два числа про те саме розійдуться на першому ж валютному
// поповненні.
func externalByDay(src *sources, rows []SnapshotRow, today domain.Date) error {
	moves, err := externalMoves(src, today)
	if err != nil {
		return err
	}
	sort.SliceStable(moves, func(i, j int) bool { return moves[i].Date.Before(moves[j].Date) })

	var put int64
	mi := 0
	for i := range rows {
		for ; mi < len(moves) && !rows[i].Date.Before(moves[mi].Date); mi++ {
			put += src.day.conv(moves[mi].Amount, moves[mi].Currency, moves[mi].Date)
		}
		rows[i].Put = state.Minor(put, src.report)
	}
	return nil
}
