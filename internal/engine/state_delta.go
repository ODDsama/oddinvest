// Рух капіталу за 30 днів — проти добового знімка.
//
// Це перше число історії, яке документ віддає сам. Доти історію читали
// лише окремі ручки (/api/period, /api/rivals), а шапка
// веб-застосунку й герой «Огляду» стояли без «за 30 днів» і казали про
// це вголос. Правило одне: арифметика над знімками живе тут, у браузері
// її не буде (CLAUDE.md §5).
package engine

import (
	"context"

	money "github.com/Rhymond/go-money"

	"github.com/ODDsama/oddinvest/internal/domain"
	"github.com/ODDsama/oddinvest/internal/fx"
	"github.com/ODDsama/oddinvest/internal/state"
	"github.com/ODDsama/oddinvest/internal/store"
)

// deltaWindowDays — вікно дельти. Тридцять, а не календарний місяць: у
// шапці число читають щодня, і «з початку місяця» першого числа було б
// нулем, а тридцять першого — місяцем.
const deltaWindowDays = 30

// deltaLookbackDays — скільки ще назад шукати знімок, коли рівно на
// тридцятий день його немає (демон лежав). Два тижні: старший знімок уже
// не «за місяць».
const deltaLookbackDays = 14

// snapshotAgo — останній знімок на deltaWindowDays і більше днів тому в
// межах пошуку; nil, коли такого немає.
func (e *Engine) snapshotAgo(ctx context.Context, src *sources, today domain.Date) (*store.Snapshot, error) {
	to := today.AddDays(-deltaWindowDays)
	snaps, err := e.st.ListSnapshots(ctx, to.AddDays(-deltaLookbackDays), to)
	if err != nil || len(snaps) == 0 {
		return nil, err
	}
	if snaps, err = knownTill(src, snaps, today); err != nil || len(snaps) == 0 {
		return nil, err
	}
	sn := snaps[len(snaps)-1] // ListSnapshots віддає за датою
	return &sn, nil
}

// KnownTill — snaps, коли від останнього з них можна відлічувати, інакше нічого.
//
// Порожній знімок буває зроблений, доки застосунок про гроші ще не знав: давно куплене
// заносять минулими датами, і від такого знімка весь портфель читався б заробітком.
// Чи знав, кажуть журнали: коли й за ними того ранку нічого не було (ще не почалось
// або все продано), нуль справжній.
func (e *Engine) KnownTill(ctx context.Context, snaps []store.Snapshot, today domain.Date) ([]store.Snapshot, error) {
	if len(snaps) == 0 || snapshotCapitalUAH(snaps[len(snaps)-1]) != 0 {
		return snaps, nil
	}
	src, err := e.loadSources(ctx, today)
	if err != nil {
		return nil, err
	}
	return knownTill(src, snaps, today)
}

func knownTill(src *sources, snaps []store.Snapshot, today domain.Date) ([]store.Snapshot, error) {
	last := snaps[len(snaps)-1]
	if snapshotCapitalUAH(last) != 0 {
		return snaps, nil
	}
	items, _, err := timelineItems(src, today)
	// Рухи самого дня знімка до нього додають, тож питання — про вечір напередодні.
	if err != nil || levelOn(src, items, LevelAll, last.Date.AddDays(-1), last.Date) != 0 {
		return nil, err
	}
	return snaps, nil
}

// buildCapitalDelta — дельта проти знімка з sources, або nil.
//
// ContribUAH — зовнішні гроші від дати знімка (включно, з того самого
// доводу, що в rivalFlows: знімок кладеться о 06:10, люди вносять удень)
// до сьогодні, кожен рух курсом свого дня (dayRates) — те саме число, що
// «Свої гроші» дайджесту за тридцять днів.
//
// accruedNow — сьогоднішній накопичений купон, мажорні: потрібен, щоб
// порівняти з давнім знімком без купона в однаковому складі (comparableNow).
func buildCapitalDelta(src *sources, capitalNow, accruedNow float64, rates fx.Rates, today domain.Date) *state.CapitalDelta {
	if src.capitalAgo == nil {
		return nil
	}
	capitalNow = comparableNow(capitalNow, accruedNow, *src.capitalAgo)
	from := src.capitalAgo.Date
	fromUAH := float64(snapshotCapitalUAH(*src.capitalAgo)) / 100
	out := &state.CapitalDelta{
		FromDate: string(from),
		FromUAH:  state.Major(fromUAH, money.UAH),
		DeltaUAH: state.Major(capitalNow-fromUAH, money.UAH),
	}
	// Відсоток — у валюті звітності: старт за курсом СВОЄЇ дати, сьогодні
	// за сьогоднішнім. Суми лишаються гривневими (їх перекладе презентер тими
	// самими курсами), а відсоток — не сума, і презентер його не бачить;
	// поділити гривневий відсоток нема на що — він би не змінився, хоч за
	// місяць курс міг зʼїсти половину росту.
	fromRep, nowRep := fromUAH, capitalNow
	if src.report != "" && src.report != money.UAH {
		q := make(domain.Quotes, 0, len(src.fxHistory[src.report]))
		for _, p := range src.fxHistory[src.report] {
			q = append(q, domain.Quote{On: p.Date, V: fx.Major(p.RateE4)})
		}
		// Сьогоднішній — той самий, яким зібрано капітал: курс НБУ буває
		// датований завтра, і шукати його за сьогоднішньою датою не можна.
		r1 := fx.Major(rates[src.report])
		if r0, ok := q.AsOf(from); ok && r0 > 0 && r1 > 0 {
			fromRep, nowRep = fromUAH/r0, capitalNow/r1
		}
	}
	if fromRep > 0 {
		out.DeltaPct = domain.Round2((nowRep - fromRep) / fromRep * 100)
	}
	// Той самий склад, що в «усіх грошах» ціни рішень (rivalFlows,
	// LevelAll): рух на межі інструментів, подушка, цілі. Означення й довід
	// — externalMoves (state_money.go), а не переписаний тут перелік. Журнал
	// не зібрався — дельти немає: половинна дельта без внесків читалась би
	// як заробіток.
	moves, err := externalMoves(src, today)
	if err != nil {
		return nil
	}
	var contrib int64
	for _, m := range moves {
		if !m.Date.Before(from) {
			contrib += src.day.conv(m.Amount, m.Currency, m.Date)
		}
	}
	out.ContribUAH = state.Of(src.day.booked(contrib, rates))
	return out
}

// snapshotCapitalUAH — капітал зі знімка, мінорні одиниці.
//
// У знімка немає колонки capital_uah: він старший за state.Capital, а
// дописувати її заднім числом означало б лишити нулі в усіх минулих
// рядках, тобто зробити колонку брехливою рівно там, де на неї дивляться.
// Сума збирається з тих самих доданків, що й у документі стану, і
// ЄДИНИЙ її двійник — запасна гілка capitalUAH у web/js/format.js, яка
// існує для старішого бекенда. Міняєш склад капіталу — дивись і туди.
//
// Через snapshotPortfolioUAH, а не сімома доданками: різниця між двома
// рівнями «Ціни моїх рішень» — це рівно три останні доданки, і записана
// вона тут одним рядком, щоб не бути домовленістю. Читачі: підсумок
// місяця, ціна рішень, віхи капіталу й ця дельта — одне означення на всіх.
//
// Накопичений купон (0063) — у портфелі, коли знімок його знає: облігації в
// капіталі — «номінал + накопичений купон». Знімок, старший за колонку
// (−1), дає капітал БЕЗ купона — і порівнювати його треба з таким самим
// (comparableNow).
func snapshotCapitalUAH(sn store.Snapshot) int64 {
	return snapshotPortfolioUAH(sn) + sn.ReserveUAH + sn.GoalsUAH + sn.NPFUAH
}

// SnapshotCapitalPair — капітал двох знімків у ОДНАКОВОМУ складі: якщо
// бодай один старший за колонку купона, купон знімається з обох. Інакше
// місяць, на який припала міграція 0063, показав би весь накопичений купон
// рядком приросту.
func SnapshotCapitalPair(a, b store.Snapshot) (int64, int64) {
	if AccruedKnown(a) && AccruedKnown(b) {
		return snapshotCapitalUAH(a), snapshotCapitalUAH(b)
	}
	strip := func(sn store.Snapshot) int64 { return snapshotCapitalUAH(sn) - max(0, sn.AccruedUAH) }
	return strip(a), strip(b)
}

// AccruedKnown — чи знімок знає накопичений купон (0063).
func AccruedKnown(sn store.Snapshot) bool { return sn.AccruedUAH >= 0 }

// comparableNow — сьогоднішній капітал у ТОМУ Ж складі, що й знімок: якщо
// знімок старший за колонку купона, купон знімається й звідси. Інакше
// перші тридцять днів після 0063 «за 30 днів» показувало б увесь
// накопичений купон як приріст.
func comparableNow(capitalNow, accruedNowMajor float64, from store.Snapshot) float64 {
	if AccruedKnown(from) {
		return capitalNow
	}
	return capitalNow - accruedNowMajor
}
