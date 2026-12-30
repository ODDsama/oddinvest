// Поточний місяць і фактичний темп поповнень.
//
// Сьома фаза розбиття BuildState. Тут три різні відповіді на схоже
// питання «скільки я вклав», і плутати їх не можна:
//
//   - ВКЛАДЕНО цього місяця — покупки облігацій і сертифікатів, валом.
//   - ВНЕСЕНО цього місяця — зовнішні гроші НЕТТО (state_money.go):
//     покупки мінус виплати й виходи, плюс рухи резерву й цілей. Це НОВІ
//     гроші, яких у портфелі не було. Кожен рух — курсом свого дня.
//   - ТЕМП — скільки нових грошей заходить на місяць у середньому за
//     останні півроку.
//
// План міряється ВНЕСЕНИМ, а не вкладеним, і це не дрібниця. План означає
// «скільки нових грошей дають джерела доходу»; папір, куплений на купон,
// що щойно прийшов, нових грошей не приносить — покупка й виплата гасять
// одна одну, і внесено лише різницю.
package engine

import (
	"cmp"
	"fmt"
	"math"
	"slices"
	"time"

	"github.com/ODDsama/oddinvest/internal/domain"
	"github.com/ODDsama/oddinvest/internal/fx"
	"github.com/ODDsama/oddinvest/internal/state"

	money "github.com/Rhymond/go-money"
)

// actualWindowDays — вікно, за яким міряється темп: останні півроку, а не
// вся історія.
//
// Усереднення за весь час міряє не темп, а біографію: якщо портфель колись
// виходив у нуль і починався заново, внески «до» і виведення «під час»
// гасять одне одного. На реальних даних 29 місяців історії з повним
// виходом посередині дали 0% від потрібного при живих внесках — сьогоднішні
// 5 200 ₴/міс виглядали як 300.
//
// Півроку — компроміс: досить довго, щоб пропущений місяць не обвалив
// оцінку, і досить коротко, щоб показник відповідав на «як я вкладаю
// ЗАРАЗ», а саме це питання йому й ставлять.
const actualWindowDays = 183

// monthPhase — рухи поточного місяця й темп поповнень.
type monthPhase struct {
	// InvestedUAH — куплено цього місяця (папери + сертифікати), грн-екв.
	InvestedUAH *money.Money
	// DepositedUAH — внесено НЕТТО: зовнішні гроші за місяць.
	DepositedUAH *money.Money
	// OutsideUAH — з ВНЕСЕНОГО те, що пішло повз інструменти: нетто рухів
	// резерву й цілей. ContributedUAH — решта, тобто нетто інструментів.
	//
	// Deposited = Contributed + Outside ЗА ПОБУДОВОЮ: друге виводиться
	// відніманням, а не другим проходом, інакше розійшлися б вони на
	// мультивалютному округленні.
	OutsideUAH     *money.Money
	ContributedUAH *money.Money
	// MovedUAH — лоти портфеля, переведені в резерв цього місяця: в
	// OutsideUAH вони плюсом, у ContributedUAH мінусом, а куплене (InvestedUAH)
	// від них не меншає. Без цього числа плитка не пояснить, чому куплено
	// більше, ніж внесено в інструменти.
	MovedUAH *money.Money
	// ActualMonthlyUAH — темп нових грошей, ₴/міс; ActualMonths — на якій
	// довжині історії він порахований (щоб було видно, наскільки вірити).
	ActualMonthlyUAH float64
	// InvestMonthlyUAH — скільки з цих грошей іде в інструменти, те саме вікно
	// й той самий знаменник: на цьому стоїть прогноз портфеля.
	InvestMonthlyUAH float64
	ActualMonths     int
	// GrossAvgUAH — середній валовий дохід плану за ті самі ActualMonths
	// місяців (поточний і попередні): знаменник норми заощаджень у ТОМУ Ж
	// вікні, що й темп.
	GrossAvgUAH float64
	// Plan — що план доходу обіцяє САМЕ цього місяця. nil = плану немає.
	Plan *state.MonthPlan
	// Резерв цього місяця. ReserveMovedUAH — скільки вже покладено під
	// матрац (нетто, грн-екв.); ReserveMonthUAH — місячна частка подушки
	// (стеля від нових грошей, обрізана розривом); ReserveFillUAH — скільки
	// з неї ще лишилось відкласти.
	//
	// Рахується ТУТ, а не в deriveReserve, попри те, що живе воно в картці
	// резерву: споживачів двоє, і другий — поділ грошей місяця по видах
	// (spreadMonth у BuildState), який ділить уже ПІСЛЯ подушки. Він
	// стоїть після Derive заради стелі цілей, але сама подушка потрібна
	// раніше — і мати два місця, де вона рахується, не можна.
	ReserveMovedUAH float64
	ReserveMonthUAH float64
	ReserveFillUAH  float64
}

// buildMonth зводить рухи місяця, темп і план поточного місяця. flows —
// журнал руху на межі інструмента (state_flows.go), зібраний раз на
// документ.
func buildMonth(src *sources, hold domain.Holdings, flows []instrFlow, rates fx.Rates,
	now time.Time, today domain.Date, reserveUAH float64) (monthPhase, error) {
	var out monthPhase
	// Місяць складається у валюті звітності, кожен рух — курсом СВОГО дня: те
	// саме правило, що в «Русі грошей», і ті самі суми (dayRates).
	var invested, deposited, outside, moved, reserveMoved int64
	inMonth := func(d domain.Date) bool { return d.Year() == now.Year() && d.Month() == now.Month() }

	for _, l := range hold.Lots {
		// Уся куплена кількість, а не залишок: питання «скільки я вклав
		// цього місяця», і продаж наступного дня факту покупки не скасовує.
		if !inMonth(l.BuyDate) {
			continue
		}
		cost, err := domain.LotCost(l.Lot)
		if err != nil {
			return out, err
		}
		invested += src.day.conv(cost.Amount(), cost.Currency().Code, l.BuyDate)
	}
	// Сертифікати фондів — теж купівля паперів, тож у «вкладено цього
	// місяця» вони входять нарівні з облігаціями. Досі не входили лише
	// тому, що фонди прибудовувались до моделі пізніше.
	//
	// Купівля-нога конвертації — лише доплатою понад виручку (FundBuyNew):
	// переставлене з фонду у фонд уже було вкладене.
	for _, op := range src.fundOps {
		if op.Kind == domain.FundBuy && inMonth(op.Date) {
			invested += src.day.conv(max(0, domain.FundBuyNew(op, src.fundOps)), op.Currency, op.Date)
		}
	}

	// Внесено — нетто: виплата, що прийшла цього місяця, зменшує його так
	// само, як покупка збільшує.
	//
	// Резерв і ЦІЛІ — у тому самому нетто: відкладене під матрац чи на авто —
	// це гроші, які людина принесла сама. Склад дає externalMovesFrom, один на
	// всіх читачів: журнал, забутий тут, псував би місячний прогрес, темп і
	// бенчмарк — усе одразу й тихо.
	for _, m := range externalMovesFrom(flows, src) {
		if !inMonth(m.Date) {
			continue
		}
		v := src.day.conv(m.Amount, m.Currency, m.Date)
		deposited += v
		if m.Aside {
			outside += v
		}
	}
	// Скільки цього місяця пішло в резерв. Окремо від «внесено»: там питання
	// «чи побільшало капіталу», а тут — «скільки вже під матрацом», і друге не
	// залежить від того, звідки взялись гроші. Тому сумою операцій резерву, а
	// не різницею балансів.
	//
	// Папір чи вклад, куплений у резерв за нові гроші, — таке саме відкладене,
	// лише записане покупкою: без нього порада «поповнити резерв» просила б ту
	// саму суму вдруге. Переведений із портфеля лот — теж. Куплене в резерв за
	// його ж готівку сюди не потрапляє зовсім (reserveMoves).
	//
	// «Скільки пішло в цілі» тут НЕ рахується: воно вже пораховане в buildGoals
	// разом із рештою проходу по журналу, і другий лічильник розійшовся б із
	// першим.
	for _, op := range src.reserveMoves() {
		if inMonth(op.Date) {
			reserveMoved += src.day.conv(op.Amount, op.Currency, op.Date)
		}
	}
	for _, f := range flows {
		switch {
		case !inMonth(f.Date):
		case f.Reserve:
			reserveMoved -= src.day.conv(f.Amount, f.Currency, f.Date)
		case f.Moved:
			moved += src.day.conv(f.Amount, f.Currency, f.Date)
		}
	}
	out.InvestedUAH, out.MovedUAH = src.day.booked(invested, rates), src.day.booked(moved, rates)
	out.DepositedUAH, out.OutsideUAH = src.day.booked(deposited, rates), src.day.booked(outside, rates)
	out.ReserveMovedUAH = float64(src.day.booked(reserveMoved, rates).Amount()) / 100
	// Решта внесеного — інструменти. Відніманням, не проходом: див. довід
	// при OutsideUAH.
	rest, err := out.DepositedUAH.Subtract(out.OutsideUAH)
	if err != nil {
		return out, err
	}
	out.ContributedUAH = rest

	// --- фактичний темп нових грошей ---
	// Склад рівно той самий, що у «внесено» вище: externalMovesFrom тримає
	// це означення на всіх читачів разом. Курс — СЬОГОДНІШНІЙ, а не дня руху:
	// темп іде в прогноз, і питання його — скільки нових грошей заходить на
	// місяць за нинішніх цін. Відкладати по 500 $ означає 500 $ за сьогоднішнім
	// курсом, хай торік вони коштували дешевше.
	//
	// Знаменник — це +1 місяць до проміжку «перший рух … сьогодні», і це не
	// косметика. Поповнення фінансують ПЕРІОДИ, а не проміжок між собою:
	// три щомісячні внески покривають три місяці, тоді як від першого до
	// сьогодні минуло лише два. Ділення на проміжок завищувало темп у
	// півтора раза (15 000 за 60 днів давали 7 610 ₴/міс замість 5 000). Та
	// сама поправка знімає й вибух на старті: одне поповнення сьогодні дає
	// знаменник 1, а не 0.1, тож окремий поріг не потрібен.
	//
	// Поруч — та частина, що дійшла до інструментів, і рахується вона
	// СУМОЮ, а не «темп мінус відкладене»: інакше ремонт, оплачений із
	// резерву, чи куплене авто забирали б внески в папери, яких не чіпали.
	// Темп при цьому буває й меншим за неї — тоді резерв або цілі меншають.
	inWindow, first := paceMoves(externalMovesFrom(flows, src), today)
	var totalUAH, investUAH int64
	for _, m := range inWindow {
		// Нетто: виплата, яку не перевклали, теж рух капіталу — інакше
		// прогноз «За фактом» малював би дисципліну, якої немає.
		if u, cerr := fx.ToUAH(money.New(m.Amount, m.Currency), rates); cerr == nil {
			totalUAH += u.Amount()
			if !m.Aside {
				investUAH += u.Amount()
			}
		}
	}
	if totalUAH > 0 || investUAH > 0 {
		months := paceMonths(first, today)
		out.ActualMonths = int(months + 0.5)
		out.ActualMonthlyUAH = domain.Round2(float64(max(totalUAH, 0)) / 100 / months)
		out.InvestMonthlyUAH = domain.Round2(float64(max(investUAH, 0)) / 100 / months)
	}

	out.Plan = buildMonthPlan(src, rates, today, 0, float64(out.DepositedUAH.Amount())/100, "")
	// Місяць, у якому план не описує жодного доходу (потоки ще не
	// почались), — «невідомо», а не «нуль»: з нулями в знаменнику норма
	// для плану, заведеного цього місяця, виходила б у рази більшою.
	if out.Plan != nil && out.ActualMonths > 0 {
		sum, n := 0.0, 0
		for m := 0; m < out.ActualMonths; m++ {
			p := out.Plan
			if m > 0 {
				p = buildMonthPlan(src, rates, today, -m, 0, "")
			}
			if p != nil && p.GrossUAH.Major() > 0 {
				sum += p.GrossUAH.Major()
				n++
			}
		}
		if n > 0 {
			out.GrossAvgUAH = domain.Round2(sum / float64(n))
		}
	}
	// Дозвіл тут відкидається навмисно: у документі його ставить Derive з
	// doc.MonthPlan.PlanReserveUAH — того самого числа й того самого місяця.
	// Другий носій крізь buildMonth був би третьою копією одного факту.
	// Потрібен він лише проходу маршруту, де плану місяця під рукою немає.
	out.ReserveMonthUAH, out.ReserveFillUAH, _ = reserveMonthShare(
		src.settings, reserveUAH, out.Plan, out.ReserveMovedUAH,
		debtCapsReserve(src.debts, src.debtMarks, src.debtOps, src.deval, today),
		debtCoverUAH(src.debts, src.debtMarks, src.debtOps, rates, today, true),
		reserveOwedInterestUAH(reserveLoans(src.reserveLoans, src.reserveOps, today, rates)))
	return out, nil
}

// paceMoves — рухи, з яких міряється темп: ті, що потрапили у вікно, і день
// найдавнішого з них.
//
// ПЕРЕВЕДЕНИЙ ЛОТ — ТЕ САМЕ, ЩО КУПЛЕНИЙ ОДРАЗУ В РЕЗЕРВ: обидві ноги
// переведення стають днем і ціною купівлі (lotOrigin). Так вони гасять її
// рівно й виходять із вікна разом із нею. За власним днем вони лишались у вікні
// самі, і лот на 40 000 ₴, куплений пів року тому, читався щомісячним відпливом
// із паперів: дата мети від'їжджала на роки в день, коли ніхто нічого не
// записував.
//
// Продаж частини лота до переведення — звичайний вихід, як у будь-якого лота.
//
// КУПЛЕНОГО ЗА ГОТІВКУ РЕЗЕРВУ ТУТ НЕМАЄ, обох ніг. Нових грошей воно не
// принесло, а в папери зайшло раз: порахуване внеском, воно пів року
// обіцяло б стільки ж щомісяця. Далі такий папір живе, як куплений давно, —
// погашення, яке не перевклали, є звичайним виходом. А відкладене назад — ні
// (withReturned).
func paceMoves(moves []moneyMove, today domain.Date) (in []moneyMove, first domain.Date) {
	first = today
	for _, m := range moves {
		if m.Swap || m.Date.After(today) {
			continue
		}
		if o := m.Origin; o.Date != "" {
			m.Date = o.Date
			if m.Amount < 0 {
				m.Amount = -o.Cost
			} else {
				m.Amount = o.Cost
			}
		}
		if domain.DaysBetween(m.Date, today) > actualWindowDays {
			continue
		}
		if m.Date.Before(first) {
			first = m.Date
		}
		in = append(in, m)
	}
	return withReturned(in), first
}

// withReturned — гроші купленого за готівку резерву, що вийшли з паперів і
// лягли назад у резерв. Купівлі в темпі немає, тож і цього виходу бути не
// повинно: сам лише мінус відсував дату мети на роки, хоч гроші нікуди не
// ділись. Поруч із відкладеним стає пара — у папери плюс, повз них мінус, —
// тож увесь темп вона не міняє.
//
// Купівлі між виходом і поверненням повернутого не зменшують: звичайна
// щомісячна забирала б собі чужі гроші, і дата мети залежала б від того, на
// який день після неї записано повернення. Плата за це: коли погашене справді
// перевклали, а в резерв тим часом клали своє, те своє читається вкладеним у
// папери.
func withReturned(in []moneyMove) []moneyMove {
	for i, v := range backToReserve(in) {
		if m := in[i]; m.Aside && v > 0 {
			in = append(in, moneyMove{Date: m.Date, Amount: v, Currency: m.Currency},
				moneyMove{Date: m.Date, Amount: -v, Currency: m.Currency, Aside: true})
		}
	}
	return in
}

// backToReserve — яка частина кожного руху — гроші купленого за готівку резерву,
// що лягли назад: у виходу (Back) — скільки з нього повернулось, у відкладеного —
// скільки в ньому того, що повернулось. Номери ті самі, що в in.
//
// Читачів двоє, і правило мусить бути одне: темп (withReturned) і «дохід чекає»
// (idleIncome, SummarizeCash). Доки друге про повернення не знало, задача кликала
// купити папір за гроші, які вже лежали в резерві.
//
// Першим повертається найдавніший вихід. Ноги купівель за резерв (Swap) грошей
// назад не несуть.
//
// Рухи йдуть за датою, а в межах дня спершу вихід: відкладене раніше за нього
// цими грошима не було.
func backToReserve(in []moneyMove) []int64 {
	order := make([]int, len(in))
	for i := range order {
		order[i] = i
	}
	slices.SortStableFunc(order, func(a, b int) int {
		return cmp.Or(cmp.Compare(in[a].Date, in[b].Date), cmp.Compare(in[b].Back, in[a].Back))
	})
	out := make([]int64, len(in))
	exits := map[string][]int{}
	for _, i := range order {
		m := in[i]
		if m.Back > 0 {
			exits[m.Currency] = append(exits[m.Currency], i)
		}
		if !m.Aside || m.Swap {
			continue
		}
		for _, from := range exits[m.Currency] {
			if v := min(in[from].Back-out[from], m.Amount-out[i]); v > 0 {
				out[from], out[i] = out[from]+v, out[i]+v
			}
		}
	}
	return out
}

// paceMonths — знаменник фактичного темпу: скільки МІСЯЦІВ фінансує
// проміжок «перший рух у вікні … сьогодні».
//
// +1 місяць, і це не косметика. Внески фінансують ПЕРІОДИ, а не проміжки
// між собою: три щомісячні внески покривають три місяці, тоді як від
// першого до сьогодні минуло лише два. Ділення на голий проміжок завищувало
// темп у півтора раза (15 000 за 60 днів давали 7 610 ₴/міс замість 5 000).
// Та сама поправка знімає вибух на старті: один рух сьогодні дає знаменник
// 1, а не 0.1, тож окремий поріг не потрібен.
//
// СТЕЛЯ — САМЕ ВІКНО. Коли історія довша за нього, у суму входять рухи лише
// за 183 дні, а це шість місяців, хоч би як близько до краю стояв найстаріший.
// Без стелі ті самі рівні внески ділились на сім, і темп виходив на шосту
// частину меншим за справжній.
//
// Спільна на двох читачів — темп поповнень портфеля вище й темп кожної
// цілі накопичення (state_goals.go). Друге означення «як я відкладаю зараз»
// розійшлося б із першим, і сторінка цілі почала б хвалити або лаяти за
// дисципліну інакше, ніж сторінка портфеля.
func paceMonths(first, today domain.Date) float64 {
	m := float64(domain.DaysBetween(first, today))/30.44 + 1
	return min(max(m, 1), actualWindowDays/30.44)
}

// reserveMonthShare — скільки з грошей місяця належить подушці й скільки з
// того ще лишилось відкласти.
//
// # ЧОМУ БАЗА — НОВІ ГРОШІ, А НЕ ГОТІВКА НА РАХУНКАХ
//
// Доти стеля рахувалась від Capital.AccountUAH, і на живих даних це давало
// пораду «спершу поповнити резерв — 2,92 ₴» при розриві в 217 300 ₴: на
// брокерському рахунку лежало 7,30 ₴. Готівка там — стан однієї миті, а не
// потік: учора це була зарплата, сьогодні вона вже в папері, і подушка від
// цього не залежить ніяк. Наповнюють її з НОВИХ грошей, тож стеля й
// прикладається до них.
//
// # ЧОМУ ВІДНІМАЄТЬСЯ ВЖЕ ВІДКЛАДЕНЕ
//
// Без цього порада висіла б незмінною хоч би скільки ти відкладав: розрив
// зменшується повільно, а стеля від плану стала. Тепер записав рух у резерв
// — порада зменшилась рівно на цю суму, добрав місячну частку — зникла.
//
// Обрізаємо розривом ПЛЮС уже відкладеним, а не самим розривом: розрив уже
// не бачить того, що ти цього місяця поклав, і без поправки місячна частка
// сама себе з'їдала б — після переказу вона впала б на ту саму суму двічі.
//
// owedInterestUAH — надбавка до цілі за відкритими позиками в самого себе
// (0057). Вона проходить сюди, а не лише в картку, бо стеля міряється
// РОЗРИВОМ: без неї застосунок вважав би подушку зібраною рівно тоді, коли
// борг перед нею ще висить, і сам би переставав пропонувати його гасити.
func reserveMonthShare(set *state.SettingsDoc, reserveUAH float64,
	mp *state.MonthPlan, moved float64, debtCaps bool,
	coverUAH, owedInterestUAH float64) (monthUAH, fillUAH, fromUAH float64) {
	if set == nil || set.ReserveFillSharePct == nil || mp == nil {
		return 0, 0, 0
	}
	share := *set.ReserveFillSharePct
	// БАЗА — ДОЗВОЛЕНА ЧАСТИНА ПЛАНУ, а не весь план (0041). Доти стеля
	// міряла частку від усіх грошей місяця, а різати їх могла лише з
	// дозволених — тобто застосунок обіцяв подушці більше, ніж план їй
	// узагалі дозволяє, і різниця осідала в reserve_skip_why кожної
	// розкладки. Той самий довід, що привів сюди reserve_fill_from, лише
	// на рівні джерела замість рівня політики.
	if share <= 0 || mp.PlanReserveUAH.Major() <= 0 {
		return 0, 0, 0
	}
	_, gap := state.ReserveTarget(set, reserveUAH, debtCaps, coverUAH, owedInterestUAH)
	room := gap + moved
	if room <= 0 {
		return 0, 0, 0 // ціль зібрана — стеля мовчить, і правильно робить
	}
	// ГРОШІ «ТІЛЬКИ В РЕЗЕРВ» ІДУТЬ ТУДИ ЦІЛКОМ. Частка — про швидкість, з
	// якою резерв ділить гроші з рештою кошиків, а цим ділити нема з ким: усе
	// понад частку лишалось би «не розписаним» при незібраному резерві
	// (власник, 2026-12-24: подарунок лише в резерв, а в резерв
	// ішло 40%). Вони ж закривають частку першими, тож решта надходжень
	// докладає лише те, чого до неї бракує.
	monthUAH = max(mp.PlanReserveUAH.Major()*share/100, mp.ReserveOnlyUAH.Major())
	monthUAH = min(monthUAH, room)
	if fillUAH = monthUAH - moved; fillUAH < 0 {
		fillUAH = 0
	}
	// ТРЕТЄ ЧИСЛО — САМ ДОЗВІЛ, БЕЗ ТЕМПУ.
	//
	// Рядок вище перемножує дві різні за природою речі: ДОЗВІЛ (скільки з
	// доходу місяця взагалі можна вести в подушку — plan_flows.uses) і ТЕМП
	// (reserve_fill_share_pct). Назад добуток не ділиться, бо його ще й
	// обрізає розрив, — а розрізняти їх доводиться: темп це рішення про
	// швидкість, і обійти його заради грошей, яким інакше нема куди подітись,
	// можна; дозвіл обійти не можна ніколи.
	//
	// Віддається звідси, а не рахується читачем, з того самого доводу, що
	// need у spreadMonth: друге означення розійшлося б із першим рівно в тих
	// гілках, де ця функція мовчить.
	return domain.Round2(monthUAH), domain.Round2(fillUAH), domain.Round2(mp.PlanReserveUAH.Major())
}

// buildMonthPlan — скільки план доходу заводить у портфель ЦЬОГО місяця.
//
// # ЧОМУ ЦЕ НЕ PlanProvidesUAH
//
// Те число — СЕРЕДНЄ за дванадцять місяців НАПЕРЕД, і поточний місяць у нього
// не входить узагалі: вектор проєкції починається з місяця 1. Тобто на
// питання «скільки мені закинути в серпні» воно не відповідає ніяк — разова
// премія у вересні його підіймає, а зарплата, яка прийшла сімнадцятого
// серпня, на нього не впливає. Питання ставлять щомісяця, і відповіді в
// документі не було.
//
// # ВЛАСНОЇ АРИФМЕТИКИ ТУТ НЕМАЄ
//
// Періодичність, дата «до», індексація, частка в портфель і підстановка
// відмітки — усе це живе в planFlowAtMonth, тобто в тому самому ядрі, з якого
// рахуються проєкція, профіль надходжень і колонка «дає ₴/міс». Друге
// означення «скільки цей потік платить у серпні» розійшлося б із першим на
// першій же правці періодичності, і помітили б це не одразу.
//
// # ЗСУВ МІСЯЦЯ
//
// m — на скільки місяців уперед від сьогодні. Нуль — поточний місяць, і
// саме його бере buildMonth: MonthKeyAt(today, 0) дає його ключ, а
// planFlowAtMonth для m <= 0 іде в гілку минулого, де дата початку НЕ
// підтягується до першого місяця. Для поточного це правильно: потік,
// заведений завтра, у серпні ще не платив.
//
// Другий читач — маршрут (route.go): щомісячна стеля подушки міряється від
// плану СВОГО місяця, і без зсуву прохід уперед мусив би завести друге
// означення «скільки план дає в березні». Параметр узагальнено рівно тому,
// що читачів справді два, а не про запас.
//
// # ДОЗВОЛИ: ТРИ ЧИСЛА ЗАМІСТЬ ОДНОГО
//
// PlanUAH каже, скільки план дає ВСЬОГО. Але подушка й цілі мають право не
// на всі ці гроші: потік уміє сказати про себе «цей дохід — лише на
// інвестиції» (plan_flows.uses, 0041). Тому поруч рахуються PlanReserveUAH
// і PlanGoalsUAH — ті самі гроші, звужені дозволом, — і саме від них
// міряються стелі наповнення.
//
// ВИТРАТИ ВІДНІМАЮТЬСЯ ПОВНІСТЮ З КОЖНОГО, а не пропорційно. Рознести
// комуналку між дозволеними й недозволеними доходами можна лише вигаданим
// правилом (порівну? пропорційно? з першої зарплати?) — рівно та відмова,
// що вже стоїть у шапці planAhead. Повне віднімання не вимагає вибирати:
// воно каже «витрати з'їдають спершу ті гроші, які подушці й так
// дозволені», консервативне в потрібний бік і за побудовою ніколи не дає
// більше за PlanUAH.
//
// Коли жоден потік нічого не забороняє, обидва числа дорівнюють PlanUAH —
// тобто для плану, набраного до 0041, не змінюється нічого.
//
// after — НЕПОРОЖНЄ лише для місяця звірки картки: тоді входять самі потоки,
// чий платіжний день СТРОГО ПІЗНІШИЙ за цю дату. Дохід, що прийшов на дату
// звірки або раніше, уже сидить у її балансі, і рахувати його ще раз
// означало б обіцяти ті самі гроші двічі. Фільтр живе тут, а не другим
// циклом у виході з ліміту, бо «чи платить потік цього місяця» мусить мати
// одне означення.
func buildMonthPlan(src *sources, rates fx.Rates, today domain.Date,
	m int, depositedUAH float64, after domain.Date) *state.MonthPlan {
	if len(src.planFlows) == 0 && len(src.planReceipts) == 0 {
		return nil // плану доходу немає — це не «план обіцяє нуль»
	}
	out := &state.MonthPlan{Month: MonthKeyAt(today, m)}

	// Дозволені суми накопичуються ОКРЕМИМИ лічильниками в тому самому
	// циклі: другий прохід по тих самих потоках був би другим означенням
	// «скільки цей потік платить у серпні».
	incReserve, incGoals, incOnly, cameOnly := 0.0, 0.0, 0.0, 0.0
	for _, it := range monthItems(src, rates, today, m, after) {
		uah := state.Major(it.UAH, money.UAH)
		if it.Expense {
			// У потоках витрата від'ємна; у контракті вона додатна, бо поле
			// зветься «витрати», і знак у ньому читався б як помилка.
			out.ExpenseUAH = out.ExpenseUAH.Add(state.Major(-it.UAH, money.UAH))
			continue
		}
		out.GrossUAH = out.GrossUAH.Add(state.Major(it.GrossUAH, money.UAH))
		if domain.PlanUseAllowed(it.Uses, domain.UsePlanReserve) {
			incReserve += it.UAH
		}
		if domain.PlanUseOnly(it.Uses, domain.UsePlanReserve) {
			incOnly += it.UAH
			if it.Came {
				cameOnly += it.UAH
			}
		}
		if domain.PlanUseAllowed(it.Uses, domain.UsePlanGoals) {
			incGoals += it.UAH
		}
		if it.Extra {
			out.ExtraUAH = out.ExtraUAH.Add(uah)
			continue
		}
		out.IncomeUAH = out.IncomeUAH.Add(uah)
		out.Sources++
		if it.Marked {
			out.ReceivedUAH = out.ReceivedUAH.Add(uah)
			out.Marked++
		}
	}

	// ОБОВʼЯЗКОВІ ПЛАТЕЖІ ГАСЯТЬ СПЕРШУ НЕПОРТФЕЛЬНІ ГРОШІ, і лише
	// переповнення доходить до плану.
	//
	// Доти вони віднімались від портфельних нарівні з витратами, і на
	// бойових даних це давало подвійне віднімання. Власник виставив двом
	// найбільшим потокам частку в портфель 0 % саме тому, що ці гроші
	// йдуть на життя й на борг: 140 100 ₴ лишались на картці, 6 400 ₴
	// доходили до портфеля, а розстрочка на 1 563,20 ₴ віднімалась від
	// ДРУГИХ. План місяця казав 4 836,80 ₴ там, де планові надходження —
	// 6 400 ₴, і жоден екран не називав різниці.
	//
	// Попередження при MonthPlan.DebtDueUAH («не вписуй платежі вдруге у
	// витрати й не занижуй ними invest_bp») застосунок порушував сам: у
	// нього не було поняття, з якого кошика платять. Той самий довід уже
	// стоїть нижче, у шапці debtDueForMonth, — але доти його застосували
	// лише до розстрочок, ПРИВʼЯЗАНИХ ДО КАРТКИ. Решта обовʼязкового
	// лишалась на портфельних грошах без жодної причини.
	//
	// Кошик — OnCardUAH: валовий дохід мінус те, що дійшло до портфеля.
	// Коли всі потоки на 100 %, він нульовий і не змінюється НІЧОГО —
	// саме той випадок, у якому це рахувалось правильно й доти.
	//
	// ВИТРАТИ ТАК НЕ ПОВОДЯТЬСЯ, і це рішення, а не забудькуватість. У
	// витратного потоку є ВЛАСНА частка в портфель: поставити їй 0 % і
	// означає сказати «ця витрата не з портфельних грошей»
	// (planFlowAmount множить на неї й витрату теж). У боргу такої ручки
	// немає й бути не може — розстрочка не потік, — тож те, що для
	// витрати вибір користувача, для боргу мусить бути правилом.
	//
	// ЧОГО З OnCardUAH НЕ ВІДНІМАЄТЬСЯ: побут. Це валовий залишок, а не
	// профіцит картки — з нього ж і живуть. Тож у місяці, де картка й так
	// вибрана до ліміту, застосунок тут оптимістичний рівно на суму
	// обовʼязкового. Питання «чи вистачає карткових грошей» має власний
	// екран (buildDebtExit), і зводити два контури в один тут означало б
	// завести третє означення побутових витрат.
	//
	// У РЕЖИМІ after (місяць звірки картки) обовʼязкове датою НЕ
	// фільтрується, а валове й портфельне — фільтруються, тож
	// переповнення в тому виклику завищене. Читачі того виклику
	// (state_debts.go) беруть лише GrossUAH та IncomeUAH+ExtraUAH, а
	// PlanUAH звідти не читає ніхто. Якщо почне — фільтр треба завести
	// тут, а не другим циклом.
	out.OnCardUAH = state.Major(math.Max(0, out.GrossUAH.Major()-out.IncomeUAH.Major()-out.ExtraUAH.Major()), money.UAH)
	out.DebtDueUAH = state.Major(debtDueForMonth(src, rates, today, m), money.UAH)
	// Округлене OnCardUAH, а не сире: поглинати мусить те саме число, яке
	// показує екран, інакше вилізе переповнення на півкопійки, якого він
	// не пояснить.
	out.DebtFromPlanUAH = state.Major(math.Max(0, out.DebtDueUAH.Major()-out.OnCardUAH.Major()), money.UAH)
	// Планові витрати — та сама неминучість, що витратний потік, і тому
	// віднімаються так само: повністю з кожного з чотирьох чисел. Але лише
	// ПОРТФЕЛЬНИЙ контур: рядок із paid_from=card тисне на стелю витрат, а
	// не на план, і зайшовши сюди, витратив би ті самі гроші двічі.
	//
	// Поглинання OnCardUAH, як у боргу, тут не робиться навмисно: контур
	// вибрала людина, і «спершу з картки, потім із плану» було б третім
	// правилом поверх її власного вибору.
	out.PlannedUAH = state.Major(plannedInMonth(src, rates, today, m, after, domain.PaidFromPlan)+
		paidFromPlanInMonth(src, rates, today, m, after), money.UAH)
	spent := out.ExpenseUAH.Major() + out.DebtFromPlanUAH.Major() + out.PlannedUAH.Major()

	out.PlanUAH = state.Major(out.IncomeUAH.Major()+out.ExtraUAH.Major()-spent, money.UAH)
	out.PlanReserveUAH = state.Major(math.Max(0, incReserve-spent), money.UAH)
	out.PlanGoalsUAH = state.Major(math.Max(0, incGoals-spent), money.UAH)
	income := out.IncomeUAH.Major() + out.ExtraUAH.Major()
	out.ReserveOnlyUAH = state.Major(reserveOnlyNet(incOnly, income, spent), money.UAH)
	out.ReserveOnlyCameUAH = state.Major(reserveOnlyNet(cameOnly, income, spent), money.UAH)

	// Лишилось закинути — проти ВНЕСЕНОГО, а не проти купленого: план
	// означає «скільки нових грошей принести», а купівля лише переносить їх
	// з рахунку в папери (та сама межа, що названа в шапці цього файла).
	if left := out.PlanUAH.Major() - depositedUAH; left > 0 {
		out.LeftUAH = state.Major(left, money.UAH)
	}
	if out.PlanUAH.Major() > 0 {
		out.CoveredPct = domain.Round2(depositedUAH / out.PlanUAH.Major() * 100)
	}

	// OnCardUAH порахований ВИЩЕ, разом із боргом, і саме там, бо він у
	// ньому бере участь. Тут лишається його довід: це «все інше» — гроші,
	// які нікуди не розподіляються, бо просто лишаються там, куди прийшли:
	// на картці, і витрачаються з неї.
	//
	// Окремим числом, а не відніманням у голові: питання «скільки лишається
	// на життя» ставлять щомісяця, і два доданки поруч без різниці між ними
	// змушують рахувати очима.

	return out
}

// reserveOnlyNet — скільки з грошей «лише в резерв» лишається після витрат.
//
// Тут витрати знімаються ПРОПОРЦІЙНО, а не повністю: саме так їх ділять і
// смуги під надходженнями (monthSplit), і ноги маршруту, тож усі три
// називають одну суму. Читачів двоє: план місяця й прогноз (spendOutside).
func reserveOnlyNet(only, income, spent float64) float64 {
	if only <= 0 || income <= 0 {
		return 0
	}
	return only * math.Max(0, 1-spent/income)
}

// monthItem — один рядок грошей місяця: потік плану або позапланове
// надходження, вже в гривні.
type monthItem struct {
	Ref  string // flow:<id> або receipt:<id> — той самий ключ, що в розкладці
	Name string
	Uses string
	// UAH — скільки доходить до портфеля (витрата — від'ємна); GrossUAH —
	// уся сума.
	UAH, GrossUAH float64
	Expense       bool
	Extra         bool // позапланове
	Marked        bool // потік уже відмічено
	Came          bool // гроші вже прийшли (flowArrived)
}

// monthItems — з чого складається місяць m. Читачів двоє: план місяця
// (buildMonthPlan) і поділ по надходженнях (MonthSplit), — і другий перелік
// означав би, що смуги під рядками й план місяця рахують різні гроші.
func monthItems(src *sources, rates fx.Rates, today domain.Date, m int, after domain.Date) []monthItem {
	month := MonthKeyAt(today, m)
	marks := NewPlanMarks(src.planReceipts)
	var out []monthItem
	// ПОТОЧНИЙ місяць читає потоки через planFlowsOfMonth: надходження, що
	// вже прийшло, тримається частки й дозволу, які діяли на мить приходу.
	// Спіймано власником 25 листопада: перерозподіл надходжень по кошиках
	// перерахував ціль місяця, усі надходження якого вже були.
	//
	// Лише m == 0. Викликачі з m < 0 (середнє валове, звірка картки) міряють
	// теперішнє джерело назад, і їм досить теперішньої таблиці; якими потоки
	// були насправді, веде стрічка плану.
	flows := src.planFlows
	if m == 0 {
		flows = planFlowsOfMonth(flows, src.planRevs, marks, today, 0)
	}
	for _, f := range flows {
		// Валова копія — з часткою в портфель 100%. Той самий фокус, що в
		// PlanFlowGrossUAH, і потрібен він тут ДВІЧІ: для самого валового
		// числа й для охорони нижче.
		gross := f
		gross.InvestBP = 10000

		// Чи платить потік цього місяця, вирішує ЧИСТИЙ план (marks = nil), а
		// не сума з відмітками. Різниця видна на відмітці «не прийшло»: вона
		// робить суму нулем, і за нею рядок зник би зі списку джерел — тобто
		// «зарплати цього місяця не було» перестало б відрізнятись від
		// «зарплати тут ніколи й не планувалось».
		//
		// І рахується вона на ВАЛОВІЙ копії, а не на самому потоці. Питання
		// тут КАЛЕНДАРНЕ — «чи є виплата в цьому місяці», — а сума потоку
		// множиться на частку в портфель, тож нульова частка давала нуль і
		// читалась як «не платить». Потік зникав цілком: не лише з
		// income_uah (де його справді немає), а й із валового доходу та зі
		// списку джерел.
		//
		// Спіймано на бойових даних. Власник свідомо виставив 0% двом
		// найбільшим потокам («поки виходжу з ліміту, у портфель не йде
		// нічого»), і застосунок оголосив його дохід 29 640 ₴/міс замість
		// 117 300, а стелю витрат — відʼємною. Нульова частка означає
		// «нічого не інвестую», а не «нічого не отримую».
		if planFlowAtMonth(gross, today, m, nil) == 0 {
			continue
		}
		// Платіжний день — день from_date (єдине означення, receiptDueDate).
		// Спіймано власником 1 вересня: звірка того ж дня робила прожитим
		// увесь вересень, хоч три зарплати місяця ще були попереду.
		if after != "" && !domain.Date(receiptDueDate(month, f.FromDate.Day())).After(after) {
			continue
		}
		_, marked := marks.at(f.ID, today, m)
		out = append(out, monthItem{
			Ref: fmt.Sprintf("%s%d", allocRefFlow, f.ID), Name: f.Name, Uses: f.Uses,
			Expense: f.Kind == "expense", Marked: marked, Came: flowArrived(f, marks, today, m),
			UAH:      PlanFlowUAH(planFlowAtMonth(f, today, m, marks), f.Currency, rates),
			GrossUAH: PlanFlowUAH(planFlowAtMonth(gross, today, m, marks), f.Currency, rates),
		})
	}

	// Позапланове — окремо, і не з примхи: у PlanMarks воно не входить
	// навмисно (немає потоку, який можна замістити), тож без цього циклу
	// премія просто зникла б із місяця, у якому вона прийшла.
	for _, r := range src.planReceipts {
		if r.FlowID != 0 || r.Month != month {
			continue
		}
		// Після звірки позапланове не рахується: записане надходження — це
		// гроші, які ВЖЕ прийшли, тобто вони в балансі звірки, а дати, за
		// якою можна було б відрізнити «до» від «після», у нього немає.
		if after != "" {
			continue
		}
		// Дозвіл і частка тут ВЛАСНІ: потоку за позаплановим немає, тож
		// успадкувати нема від кого.
		amount := float64(r.Amount) / 100
		out = append(out, monthItem{
			Ref: fmt.Sprintf("%s%d", allocRefReceipt, r.ID), Name: r.Name, Uses: r.Uses, Extra: true, Came: true,
			UAH:      PlanFlowUAH(amount*float64(r.InvestBP)/10000, r.Currency, rates),
			GrossUAH: PlanFlowUAH(amount, r.Currency, rates),
		})
	}
	return out
}

// debtDueForMonth — обовʼязкові платежі за боргами в місяці зі зсувом m.
//
// ЩО САМЕ ВВАЖАЄТЬСЯ ОБОВʼЯЗКОВИМ: частини розстрочок (тіло + комісія) і
// мінімалка на НЕПІЛЬГОВУ частину картки — готівку й перекази, на які
// відсоток нараховують з першого дня. Пільговий оборот сюди не входить, і
// це головна межа фази: довід — у полі MonthPlan.DebtDueUAH і в шапці
// міграції 0045.
//
// РОЗСТРОЧКА, ПРИВʼЯЗАНА ДО КАРТКИ, СЮДИ НЕ ВХОДИТЬ, і це виправлення,
// знайдене на бойових даних.
//
// Вона списується З КАРТКИ, тобто живе в побутовому контурі — там само, де
// сам пільговий оборот. Доти її платежі віднімались від ПОРТФЕЛЬНИХ
// грошей: на живих даних 6 187,30 ₴/міс уронили план місяця з 17 950 до
// 11 763, хоча з тих 6 400, що доходять до портфеля, ніхто цих розстрочок
// не платить. Ті самі платежі при цьому не віднімались там, де вони
// справді відбуваються, — у проході виходу з ліміту.
//
// Тепер вони цілком у картковому контурі (cardInstallmentsInMonth), а тут
// лишаються САМОСТІЙНІ розстрочки — ті, що платяться з інших грошей, — і
// мінімалка на непільгову частину картки.
//
// «ІНШІ ГРОШІ» ТЕПЕР НАЗВАНІ: це OnCardUAH — дохід, який до портфеля не
// доходить (buildMonthPlan вище). Доти той самий довід застосовувався
// лише до половини випадків: розстрочку картки з портфельних грошей
// прибрали, а самостійну й мінімалку — ні.
//
// АСИМЕТРІЯ, ЯКУ ТРЕБА ЗНАТИ: CardExitInput.InstallmentUAH (domain/debt.go)
// рахує лише розстрочки, ПРИВʼЯЗАНІ ДО КАРТКИ, тож ліміт витрат ще не
// бачить, що на ті самі карткові гроші претендує й самостійна розстрочка.
// Одна гривня обіцяна двом контурам. Не виправлено тут навмисно: правка
// зсуне головне число «скільки можна витрачати», і в неї має бути власний
// коміт із власним доводом.
func debtDueForMonth(src *sources, rates fx.Rates, today domain.Date, m int) float64 {
	inst, card := debtDueParts(src, rates, today, m)
	return inst + card
}

// debtDueParts — те саме обовʼязкове місяця, розкладене на дві природи:
// самостійні розстрочки (графік, що закінчується своєю датою) і
// мінімалка непільгової частини картки (від СЬОГОДНІШНЬОГО залишку, тож
// на будь-який місяць уперед вона та сама). Прогнозу ця різниця потрібна:
// розстрочку він веде графіком, а картку — до вичерпання залишку
// (state_projection.go, spendOutside).
func debtDueParts(src *sources, rates fx.Rates, today domain.Date, m int) (inst, card float64) {
	if len(src.debts) == 0 {
		return 0, 0
	}
	first := monthStart(today, m)
	last := monthStart(today, m+1).AddDays(-1)

	for _, d := range src.debts {
		if d.Closed() {
			continue
		}
		if !d.IsCard() && d.CardID != 0 {
			continue // карткова розстрочка — це картковий контур
		}
		balance := int64(0)
		if d.IsCard() {
			st := domain.CardState(d, src.debtMarks, src.debtOps, nil, today)
			balance = st.NonGrace
			if st.Debt > 0 && balance > st.Debt {
				balance = st.Debt
			}
			if balance <= 0 {
				continue
			}
		}
		for _, p := range domain.DebtSchedule(d, balance, first, last) {
			if u, err := fx.ToUAH(money.New(p.Amount, d.Currency), rates); err == nil {
				if d.IsCard() {
					card += float64(u.Amount()) / 100
				} else {
					inst += float64(u.Amount()) / 100
				}
			}
		}
	}
	return inst, card
}

// installmentDueByMonth — обовʼязкові платежі самостійних розстрочок
// помісячно від НАСТУПНОГО місяця (індекс 0 — місяць 1 прогнозу), до
// останнього платежу включно. Далі — нулі, тобто вектор просто
// закінчується.
//
// Від наступного, а не від поточного: вектор читає прогноз, чий місяць 1
// — наступний. Доти індекс 0 був поточним місяцем, і крива щомісяця
// віднімала платіж на місяць раніше, ніж його віднімає план того місяця.
func installmentDueByMonth(src *sources, rates fx.Rates, today domain.Date) []float64 {
	var lastPay domain.Date
	for _, d := range src.debts {
		if d.Closed() || d.IsCard() || d.CardID != 0 {
			continue
		}
		for _, p := range domain.InstallmentSchedule(d) {
			if p.Date.After(lastPay) {
				lastPay = p.Date
			}
		}
	}
	if lastPay == "" || lastPay.Before(today) {
		return nil
	}
	var out []float64
	for m := 1; !monthStart(today, m).After(lastPay); m++ {
		inst, _ := debtDueParts(src, rates, today, m)
		out = append(out, inst)
	}
	return out
}

// plannedByMonth — планові витрати портфельного контуру помісячно від
// наступного місяця (індекс 0 — місяць 1), ті самі, що й PlannedUAH плану
// місяця: разом із тими, за які записано майбутню дату сплати. nil — таких
// витрат попереду немає.
func plannedByMonth(src *sources, rates fx.Rates, today domain.Date) []float64 {
	last := 0
	for _, p := range src.planExpenses {
		if p.PaidFrom != domain.PaidFromPlan {
			continue
		}
		m := p.PressMonth(today)
		if p.Paid() {
			m = MonthOffsetRaw(today, p.PaidDate)
		}
		last = max(last, m)
	}
	if last < 1 {
		return nil
	}
	out := make([]float64, last)
	for m := 1; m <= last; m++ {
		out[m-1] = plannedInMonth(src, rates, today, m, "", domain.PaidFromPlan) +
			paidFromPlanInMonth(src, rates, today, m, "")
	}
	return out
}

// cardLeftUAH — непільговий борг карток (те, на що йде мінімалка), грн.
// Ту саму частину бере debtLeftUAH; тут вона окремо, бо прогноз гасить
// картку до вичерпання саме цього залишку.
func cardLeftUAH(src *sources, rates fx.Rates, today domain.Date) float64 {
	total := 0.0
	for _, d := range src.debts {
		if d.Closed() || !d.IsCard() {
			continue
		}
		st := domain.CardState(d, src.debtMarks, src.debtOps, nil, today)
		balance := st.NonGrace
		if st.Debt > 0 && balance > st.Debt {
			balance = st.Debt
		}
		if balance <= 0 {
			continue
		}
		if u, err := fx.ToUAH(money.New(balance, d.Currency), rates); err == nil {
			total += float64(u.Amount()) / 100
		}
	}
	return total
}

// plannedInMonth — планові витрати (0056), що тиснуть у місяці зі зсувом m
// і платяться з контуру from, у гривні.
//
// ОДНЕ ОЗНАЧЕННЯ НА ТРЬОХ ЧИТАЧІВ: план місяця (контур plan), вихід із
// кредитного ліміту й таблиця боргу на горизонті (обидва — контур card).
// Друге сказало б, що котел тисне в жовтні, а перше — що в листопаді, і
// помітили б це не одразу.
//
// «Чи тисне вона в цьому місяці» рахує не цикл, а domain.PlanExpense:
// прострочена падає в поточний місяць, сплачена не тисне ніде, і обидва
// правила мусять читатись однаково скрізь. План місяця додає сплачені сам
// (paidFromPlanInMonth): він один питає не «скільки ще піде».
//
// ПОСЛІДОВНІСТЬ ІЗ БОРГОМ: контур card сюди НЕ входить і не має входити.
// OnCardUAH — валовий залишок, а не профіцит картки; побут із нього тут не
// віднімається навмисно (довід — при DebtFromPlanUAH), і планова витрата з
// картки — це той самий побут, лише названий. Її місце — buildDebtExit,
// тобто екран, який і питає «чи вистачає карткових грошей».
//
// after — НЕПОРОЖНЄ лише для місяця звірки картки: тоді входять самі
// витрати, чий день СТРОГО ПІЗНІШИЙ за цю дату. ПРОСТРОЧЕНА фільтром не
// відсікається НІКОЛИ, хай яка в неї дата: її не сплатили, отже в балансі
// звірки її немає за визначенням. Без цього винятку прострочена страховка
// зникала б рівно в тому місяці, у якому власник дивиться на екран.
func plannedInMonth(src *sources, rates fx.Rates, today domain.Date,
	m int, after domain.Date, from string) float64 {

	if m < 0 {
		// У минулому не тисне жодна: прострочена вже тисне в поточному, а −1 у
		// PressMonth — це «сплачена», а не «минулий місяць».
		return 0
	}
	total := 0.0
	for _, p := range src.planExpenses {
		if p.PaidFrom != from || p.PressMonth(today) != m {
			continue
		}
		if after != "" && !p.Overdue(today) && !p.PressDate(today).After(after) {
			continue
		}
		total += PlanFlowUAH(float64(p.Amount)/100, p.Currency, rates)
	}
	return domain.Round2(total)
}

// paidFromPlanInMonth — планові витрати портфельного контуру, СПЛАЧЕНІ в
// місяці зі зсувом m, у гривні.
//
// ПЛАН МІСЯЦЯ — ПРО ВЕСЬ МІСЯЦЬ, а не про те, що лишилось до його кінця:
// зарплата стоїть у ньому й після того, як прийшла, оренда — і після того, як
// її заплатили. Витрата, яка після позначки «сплачено» виходила б із нього,
// повертала б у план гроші, яких уже немає, і розкладка тієї самої зарплати
// розписувала б їх по паперах.
//
// Місяць — дати СПЛАТИ, а не тієї, на яку витрату планували: жовтнева, за яку
// заплатили в грудні, забрала грудневі гроші.
//
// Решті читачів plannedInMonth сплачена не потрібна. Картка її вже бачить — у
// балансі звірки чи у виміряному спаленні, — а «Якщо зникне дохід» міряє
// гроші, які лишились.
func paidFromPlanInMonth(src *sources, rates fx.Rates, today domain.Date, m int, after domain.Date) float64 {
	total := 0.0
	for _, p := range src.planExpenses {
		if !p.Paid() || p.PaidFrom != domain.PaidFromPlan || MonthOffsetRaw(today, p.PaidDate) != m {
			continue
		}
		if after != "" && !p.PaidDate.After(after) {
			continue
		}
		total += PlanFlowUAH(float64(p.Amount)/100, p.Currency, rates)
	}
	return domain.Round2(total)
}

// monthStart — перше число місяця зі зсувом m від сьогодні. Окремо від
// MonthKeyAt, бо тому потрібен ключ "YYYY-MM", а тут — сама дата.
func monthStart(today domain.Date, m int) domain.Date {
	t := today.Time()
	return domain.NewDate(time.Date(t.Year(), t.Month(), 1, 0, 0, 0, 0, time.UTC).AddDate(0, m, 0))
}

// savingsRatePct — норма заощаджень: яка частка валового доходу справді
// відкладається.
//
// Чисельник — темп нових грошей за трьома журналами зовнішніх грошей
// (гаманець, подушка, цілі); знаменник — валовий дохід місяця. Обидва вже
// пораховані, і жодне з них тут не перераховується: друге означення
// «скільки зайшло ззовні» коштувало б рівно того, що коштувало минулого
// разу, коли їх було три.
//
// Мовчить без плану доходу — тобто число не існує, доки нема з чим
// ділити. Нуль у цьому місці читався б як «нічого не відкладаю», а це
// зовсім інше твердження.
//
// Стеля 100% НЕ ставиться навмисно: відкладати більше, ніж заробив цього
// місяця, можна (продав щось, дістав із-під матраца, прийшов бонус повз
// план), і зрізати такий місяць до сотні означало б сховати саме те, що
// сталось. Число називає факт, а не оцінює його.
// savingsBase — знаменник, опублікований поруч із нормою; мовчить разом
// із нею.
func savingsBase(actualMonthly, grossAvg float64) state.Money {
	if savingsRatePct(actualMonthly, grossAvg) == 0 {
		return state.Money{}
	}
	return state.Major(grossAvg, money.UAH)
}

func savingsRatePct(actualMonthly, grossAvg float64) float64 {
	if grossAvg <= 0 || actualMonthly <= 0 {
		return 0
	}
	return domain.Round2(actualMonthly / grossAvg * 100)
}
