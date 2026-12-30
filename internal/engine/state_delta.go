// Рух капіталу за проміжок — обидва кінці з журналів.
//
// Одна арифметика на пʼятьох: «за 30 днів» у документі (шапка, «Сьогодні», Home
// Assistant), «Що змінилось», «Місяць», «Рік» і «Як росте» (snapshots.go). Питання в
// них одне, і друга копія розійшлась би з першою (CLAUDE.md §5).
//
// ЧОМУ НЕ ДОБОВІ ЗНІМКИ. Знімок каже, що застосунок ЗНАВ того ранку. Купівлі, занесеної
// через кілька днів її справжньою датою, у ньому немає, а серед рухів проміжку її немає
// теж — вона ж датована раніше. Тож уся її сума читалась заробітком, і в «Місяці» та
// «Році» вже назавжди: знімок не переписується. Журнал виправляється разом із записом.
// Ціна відома: виправлений запис міняє й минуле. Той самий договір у «Машини часу»,
// «Як росло» й «Ціни моїх рішень», і позиції тут ті самі (timelineItems).
//
// ВЕЧІР, А НЕ РАНОК. Стан — на кінець дня On, а рухи проміжку — від наступного дня.
// Тому вечір останнього дня місяця — це і «стало» цього місяця, і «було» наступного,
// а рік дорівнює сумі своїх місяців.
//
// ЦІНА Й КУРС — ТОГО ДНЯ, за правилами position_history.go: ОВДП — номінал із
// накопиченим купоном, ОЗДП і сертифікат — остання відома на той день ціна, НПФ —
// остання відома ЧВОПА. Нової ціни минулому тут ніхто не вигадує.
package engine

import (
	"slices"

	money "github.com/Rhymond/go-money"

	"github.com/ODDsama/oddinvest/internal/domain"
	"github.com/ODDsama/oddinvest/internal/fx"
	"github.com/ODDsama/oddinvest/internal/state"
)

// deltaWindowDays — вікно дельти. Тридцять, а не календарний місяць: у
// шапці число читають щодня, і «з початку місяця» першого числа було б
// нулем, а тридцять першого — місяцем.
const deltaWindowDays = 30

// Stand — з чого складався капітал увечері дня On, види — рядки «Було → стало».
// Грн-екв. курсом того дня, мінорні одиниці.
type Stand struct {
	On domain.Date
	// Bonds і Deposits — без ще не виплаченого: купони паперів разом із відсотками
	// вкладів лежать в Accrued.
	Bonds, Accrued, Funds, Deposits int64
	NPF, Reserve, Goals             int64
	// USDPct, EURPct — частки валют за означенням state.Capital: сертифікати фондів
	// стоять лише в знаменнику.
	USDPct, EURPct float64
	// USD, EUR — самі гроші в цих валютах, із мінусом: їх переоцінює курс (DigestFX).
	// Із частки їх не вивести — мінус у неї не входить. Лише з журналів (standOn).
	USD, EUR int64
}

// Capital — усе разом, те саме, що state.Capital.TotalUAH.
func (s Stand) Capital() int64 { return s.level(LevelAll) }

// level — гроші рівня «Ціни моїх рішень»: «портфель» — це все, крім резерву, цілей і
// пенсійного.
//
// Накопичене — частина портфеля на обох рівнях: папір купують разом із купоном, тож у
// внесеному він сидить, і без нього в моїй сумі суперник був би попереду рівно на купон.
func (s Stand) level(level string) int64 {
	sum := s.Bonds + s.Accrued + s.Funds + s.Deposits
	if level == LevelAll {
		sum += s.NPF + s.Reserve + s.Goals
	}
	return sum
}

// StandOf — те саме з документа стану: кінець проміжку, що ще триває, мусить дорівнювати
// капіталу в шапці до копійки.
//
// Тому ОВДП — залишком, як і в «Усіх портфелях», а не полем nominal_uah_eq: те складене
// позиціями, а капітал лотами, і на валютних паперах вони розходяться на центи. А ще те
// поле не знає часткових погашень, які з капіталу вже вийшли.
func StandOf(today domain.Date, doc *state.Doc) Stand {
	owed := doc.DepositsAccruedUAH.Minor()
	s := Stand{On: today, Accrued: doc.AccruedUAH.Minor() + owed,
		Funds: doc.FundsUAH.Minor(), Deposits: doc.DepositsUAH.Minor() - owed,
		NPF: doc.NPFUAH.Minor(), Reserve: doc.ReserveUAH.Minor(), Goals: doc.GoalsUAH.Minor(),
		USDPct: doc.USDSharePct, EURPct: doc.EURSharePct}
	s.Bonds = doc.CapitalUAH.Minor() - s.Capital()
	return s
}

// standOn — те саме з журналів на кінець дня on, курсом дня rateOn.
//
// Дні різні лише у «Ціни моїх рішень»: гроші, що вже лежали, суперники купують курсом
// ПЕРШОГО дня вікна, а лежали вони напередодні.
func standOn(src *sources, items []timelineItem, on, rateOn domain.Date) Stand {
	day := src.day
	day.report = money.UAH
	s, byCur := Stand{On: on}, map[string]int64{}
	for _, it := range items {
		var sum, accrued int64
		for cur, v := range it.hs.value(on) {
			u := day.conv(v, cur, rateOn)
			sum += u
			if it.band != kindFunds {
				byCur[cur] += u
			}
		}
		if it.hs.accrued != nil {
			for cur, v := range it.hs.accrued(on) {
				accrued += day.conv(v, cur, rateOn)
			}
		}
		s.Accrued += accrued
		switch sum -= accrued; {
		case it.band == kindBonds:
			s.Bonds += sum
		case it.band == kindFunds:
			s.Funds += sum
		case it.band == kindDeposits:
			s.Deposits += sum
		case it.band == kindNPF:
			s.NPF += sum
		case it.item == "reserve":
			s.Reserve += sum
		default:
			s.Goals += sum
		}
	}
	s.USD, s.EUR = byCur[money.USD], byCur[money.EUR]
	// Частку рахує той самий Capital, що й у документі: власний поділ казав тут
	// «261 %», коли гривня в мінусі. Їй байдуже, хто саме тримає валюту.
	held := state.Capital{ReserveUAH: state.Minor(s.Capital(), money.UAH), ReserveByCur: map[string]state.Money{}}
	for cur, v := range byCur {
		held.ReserveByCur[cur] = state.Minor(v, money.UAH)
	}
	s.USDPct, s.EURPct = held.SharePct(money.USD), held.SharePct(money.EUR)
	return s
}

// Ends — портфель на обох кінцях проміжку [from, to]: увечері напередодні й увечері
// дня to. Доки проміжок триває, він закінчується ЗАРАЗ — документом now: рухи беруться
// по цю хвилину, і записане вдень мусить стояти й у «стало».
//
// ok=false — порівнювати нема чого: до кінця проміжку в портфелі не було жодного запису.
// А початок, на який ще нічого не куплено, — справжній нуль: журнали знають і те, що
// занесли згодом.
func (l CashLog) Ends(from, to domain.Date, now *state.Doc) (was, is Stand, ok bool) {
	if first := firstMove(l.items); first == "" || first.After(min(to, l.today)) || from.After(l.today) {
		return was, is, false
	}
	eve := from.AddDays(-1)
	was = standOn(l.src, l.items, eve, eve)
	if now != nil {
		return was, StandOf(l.today, now), true
	}
	return was, standOn(l.src, l.items, to, to), true
}

// Unpriced — чому кінців немає, хоч гроші рухались: куплено лише папір, якого ще немає
// в довіднику НБУ. Ні номіналу, ні виплат його застосунок не знає, тож у капіталі його
// не видно, — але сказати «ще нічого не було» поруч із «Куплено 10 000 ₴» неправда.
func (l CashLog) Unpriced(from, to domain.Date) bool {
	_, _, ok := l.Ends(from, to, nil)
	return !ok && !from.After(l.today) &&
		slices.ContainsFunc(l.Events, func(e FlowEvent) bool { return !e.Date.After(to) })
}

// buildCapitalDelta — рух капіталу за 30 днів. nil — записів у портфелі ще немає.
//
// ContribUAH — зовнішні гроші після того вечора, кожен рух курсом свого дня (dayRates):
// те саме число, що «Свої гроші» дайджесту за тридцять днів. Означення складу —
// externalMoves (state_money.go), те саме, що в «усіх грошах» ціни рішень.
func buildCapitalDelta(src *sources, capitalNow state.Money, moves []moneyMove, rates fx.Rates,
	today domain.Date) (*state.CapitalDelta, error) {
	items, _, err := timelineItems(src, today)
	if err != nil {
		return nil, err
	}
	if first := firstMove(items); first == "" || first.After(today) {
		return nil, nil
	}
	from := today.AddDays(-deltaWindowDays)
	was := state.Minor(standOn(src, items, from, from).Capital(), money.UAH)
	out := &state.CapitalDelta{FromDate: string(from), FromUAH: was, DeltaUAH: capitalNow.Sub(was)}
	// Гривневий: у валюті звітності відсоток виводить презентер, із сум, перекладених
	// кожна своїм курсом (present: pct).
	if was.Minor() > 0 {
		out.DeltaPct = domain.Round2(out.DeltaUAH.Major() / was.Major() * 100)
	}
	out.ContribUAH = contribAfter(src.day, moves, from, rates)
	return out, nil
}

// contribAfter — внесене після вечора from у валюті day.report, гривнею документа.
func contribAfter(day dayRates, moves []moneyMove, from domain.Date, rates fx.Rates) state.Money {
	var sum int64
	for _, m := range moves {
		if m.Date.After(from) {
			sum += day.conv(m.Amount, m.Currency, m.Date)
		}
	}
	return state.Of(day.booked(sum, rates))
}
