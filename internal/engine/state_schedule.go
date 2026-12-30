// Розклад портфеля — коли й скільки повертається, і що з того дохід.
//
// Четверта фаза розбиття BuildState. Тут дві сусідні, але різні речі:
// СКЛАСТИ розклад (календар виплат і драбина погашень, нативно) і
// ЗВЕСТИ з нього показники (надходження по місяцях, дохід на місяць,
// драбина в грн-екв.). Перше — про факти й оцінки, друге — про те, як
// вони показуються; змішані в одній функції, вони вимагали тримати в
// голові обидва питання одразу.
//
// ⚠️ Порядок append тут значущий. Обидва зрізи сортуються НЕПОВНИМ
// ключем — календар лише за датою, — а sort.Slice нестабільний. Тобто
// дві виплати того самого дня стоять у тому порядку, у якому їх додали,
// і переставити виклики місцями означає мовчки переставити рядки в
// календарі. Сьогодні це відтворювано (усі джерела дають сталий порядок,
// і TestBuildStateIsDeterministic це стереже), але тримається на
// відсутності повного ключа, а не на його наявності. Зробити ключ
// повним — окреме, свідоме виправлення: воно ПЕРЕСТАВИТЬ рядки, які
// зараз стоять інакше, і мусить прийти зі своїм diff-ом golden.
package engine

import (
	"cmp"
	"context"
	"fmt"
	"maps"
	"math"
	"slices"
	"sort"

	"github.com/ODDsama/oddinvest/internal/domain"
	"github.com/ODDsama/oddinvest/internal/fx"
	"github.com/ODDsama/oddinvest/internal/state"
	"github.com/ODDsama/oddinvest/internal/store"
	money "github.com/Rhymond/go-money"
)

// schedule — усе, що портфель поверне, у НАТИВНИХ валютах.
type schedule struct {
	// Cashflow — календар виплат: купони й погашення ОВДП, відсотки й тіло
	// вкладів, оцінені дивіденди фондів. Відсортований за датою.
	Cashflow []domain.CashflowItem
	// Ladder — номінал, що повертається кожного року, окремо по валютах.
	Ladder []domain.LadderEntry
}

// upcoming — виплати, які ще попереду. Відмічена «Отримано» раніше за графік
// уже в руках, а в календарі стоїть до своєї дати: хто додає календар до
// сьогоднішніх грошей, порахував би її двічі.
func upcoming(cf []domain.CashflowItem, arrived func(string, domain.Date) bool) []domain.CashflowItem {
	return slices.DeleteFunc(slices.Clone(cf), func(c domain.CashflowItem) bool { return arrived(c.ISIN, c.Date) })
}

// depositHeld — чи гроші вкладу ще в банку на дату on. Самого строку мало:
// погашення, відмічене раніше за графік, уже повернуло тіло.
func depositHeld(d domain.Deposit, arrived func(string, domain.Date) bool, on domain.Date) bool {
	return d.Active(on) && !arrived(d.SyntheticISIN(), d.MaturityDate)
}

// buildSchedule складає календар і драбину з усіх трьох інструментів.
//
// ДВІ дати, і різниця між ними суттєва. from — звідки ПОКАЗУВАТИ вже
// відомі виплати: зведенню це сьогодні, а вкладці «Календар» — 1970-й,
// бо там гортають і минуле. today — від чого рахувати ОЦІНКИ, і це
// завжди справжній сьогоднішній день: оцінених дивідендів у минулому не
// буває, там є фактичні операції фонду.
//
// Доти цієї функції існувало дві. Ендпойнт /api/calendar збирав потоки
// сам — облігації плюс вклади, — і фонди в нього не потрапляли взагалі.
// На живих даних це виглядало так: у зведенні REIT платить 10 числа
// щомісяця й дає чверть усього доходу, а у вкладці «Календар» за рік
// 26 рядків і жодного фондового. Одне питання, дві відповіді, і жодного
// способу помітити розбіжність, окрім як звірити очима.
// fundMonths — на скільки місяців уперед оцінювати дивіденди фондів.
//
// Параметр, а не константа, бо в двох питань різні горизонти. Календар і
// зведення дивляться на рік — рівно стільки заслуговує ОЦІНКА на питання
// «що впаде на рахунок найближчим часом». Профіль надходжень малює форму
// плану на весь горизонт до дедлайну, і фонд, що замовкає на тринадцятому
// місяці, лишив би там сходинку, якої в житті немає.
const scheduleFundMonths = 12

func buildSchedule(src *sources, hold domain.Holdings, from, today domain.Date, fundMonths int) (schedule, error) {
	cashflow, err := domain.FuturePayments(src.pays, src.allLots(), src.sales, from)
	if err != nil {
		return schedule{}, err
	}
	ladder := domain.Ladder(src.bonds, src.allLots(), src.sales, today)

	// Вклади мають розклад, тож їхні відсотки й повернення тіла входять у
	// той самий календар і ту саму драбину, що й купони й погашення ОВДП.
	cashflow = append(cashflow, domain.DepositCashflows(src.termDeposits, from)...)
	ladder = append(ladder, domain.DepositLadder(src.termDeposits, today)...)

	// Фонди теж — але ОЦІНКОЮ, і лише коли відомий день виплати.
	//
	// Доти межа була суворою: у календарі стояли самі зобовʼязання. Ціна
	// суворості виявилась вищою за користь — календар показував дві
	// третини потоку й мовчав про решту, а «скільки я отримую щомісяця»
	// рахувалось із фондами в одному місці й без них у сусідньому.
	//
	// Оцінка лишається впізнаваною (ключ fund:<назва>), і там, де їй не
	// місце, вона відсіюється: у ціновому ризику сертифікат не
	// переоцінюється ставками ОВДП, а в ризику перевкладення дивіденд не
	// є поверненням тіла.
	for i := range hold.Funds {
		fp := &hold.Funds[i].FundPosition
		// Накопичувальний фонд не платить нічого — увесь його дохід сидить
		// у ціні сертифіката й виходить назовні лише на закритті.
		//
		// Доти цієї перевірки не було, і оцінка трималась виключно на
		// домовленості «в accum-рядка payout_day лишають нулем». Варто
		// комусь його проставити — і календар вигадав би щомісячні
		// дивіденди фонду, який їх не платить.
		if src.fundRefs[fp.Fund].Kind == store.FundAccumulating {
			continue
		}
		// Ставка — ВЛАСНА фондова, і береться вона тією самою функцією,
		// що й кошик виплат у симуляції (state_funds.go): обіцянка
		// фонду, якщо задана, інакше виміряна дивідендна. Два різні
		// числа на той самий потік означали б, що картка «найближчі
		// виплати» і крива капіталу говорять про різні фонди.
		//
		// Доти тут стояло сире expected_yield_bp — тобто на фонді з
		// простою обіцянкою бралось число, яке модель компаундить
		// інакше, ніж мав на увазі фонд.
		measured, _ := domain.DividendYieldNet(src.fundOps, fp, today)
		ref := src.fundRefs[fp.Fund]
		y := fundPayoutRatePct(ref, measured) // виплати — після податку
		// У КАЛЕНДАРІ СТОЇТЬ УСЯ НАРАХОВАНА РЕНТА, а в маршруті (route_income.go)
		// — лише готівкова її частина. Це не дві відповіді на одне питання, а
		// одна відповідь на два різні: тут «скільки портфель ЗАРОБЛЯЄ», там
		// «що впаде на рахунок і що з цим робити». Арифметика спільна —
		// SplitFundDividend, — і розходяться лише два поля одного розколу.
		//
		// Чому саме брутто: звідси живиться IncomeMonthlyNow, а з нього віха
		// «Дохід покриває чверть життя», яка міряє заробіток проти витрат.
		// Якби реінвестована рента з неї випадала, прогрес просідав би від
		// самого перемикача в довіднику — хоча фонд заробляє те саме, а
		// реінвест можна вимкнути будь-якого місяця.
		for _, f := range domain.FundDividendFlows(fp, y, fundMonths, today,
			ref.Kind == store.FundReinvesting) {
			item := f.CashflowItem
			if f.Split.Units > 0 {
				item.Cash = f.Amount
			}
			item.Amount = money.New(f.Split.Gross, fp.Currency)
			cashflow = append(cashflow, item)
		}
	}

	// Пенсійні виплати — так само ОЦІНКОЮ, під ключем npf:<id>.
	//
	// Сума беруться з AccumCloseValue, тобто з того самого числа, яким
	// живиться подія «пенсія доступна» в профілі й закриття позиції в
	// симуляції. Власного означення «скільки буде на пенсії» тут не
	// зʼявляється: такі пари в цьому застосунку розходяться завжди.
	//
	// Обрій той самий fundMonths, і назва параметра тут уже вужча за його
	// роль — це горизонт ОЦІНОК узагалі. Календарю досить року, і виплата з
	// 2051-го в нього просто не потрапить; профіль плану дивиться до
	// дедлайну й побачить її.
	npfPositions := domain.NPFPositions(src.npfAccounts, src.npfOps)
	for _, acc := range src.npfAccounts {
		p := npfPositions[acc.ID]
		if p == nil || acc.AccessDate == "" {
			continue
		}
		closeM := domain.NPFAccessMonths(acc, today)
		rate, _ := domain.NPFOwnRatePct(acc,
			domain.NPFNavPoints(src.npfNav, src.npfOps, acc.ID), today)
		if closeM < 1 {
			// Місяць доступу вже настав: рости нема коли, віддають те, що є. Сам
			// день виплати при цьому ще може бути попереду, а за ним і решта графіка.
			closeM, rate = 1, 0
		}
		total := domain.AccumCloseValue(domain.Accum{
			Value0: float64(p.Value()) / 100, Cost0: float64(p.Cost) / 100,
			RatePct: rate, CloseM: closeM, TaxPct: float64(acc.IncomeTaxBP) / 100,
			TaxOnPayout: true, // з усієї виплати (ПКУ 164.2.16)
		})
		if total <= 0 {
			continue
		}
		for _, cf := range domain.NPFPayoutSchedule(acc, int64(math.Round(total*100)), today.AddMonths(fundMonths)) {
			if !cf.Date.Before(today) {
				cashflow = append(cashflow, cf)
			}
		}
	}

	// next_payment бере перший потік, драбина йде по роках — обидва
	// покладаються на порядок, який append порушив.
	sort.Slice(cashflow, func(i, j int) bool { return cashflow[i].Date < cashflow[j].Date })
	sort.Slice(ladder, func(i, j int) bool {
		if ladder[i].Year != ladder[j].Year {
			return ladder[i].Year < ladder[j].Year
		}
		return ladder[i].Currency < ladder[j].Currency
	})
	return schedule{Cashflow: cashflow, Ladder: ladder}, nil
}

// incomeSummary — розклад, зведений у показники для документа.
type incomeSummary struct {
	// LadderUAH — драбина в грн-еквіваленті, для стовпчиків.
	LadderUAH []state.YearAmount
	// Income12m — усі надходження по місяцях на рік наперед; Coupons12m —
	// те саме БЕЗ погашень.
	Income12m  []state.MonthAmount
	Coupons12m []state.MonthAmount
	// MonthlyNow — скільки виходить на місяць у середньому за рік.
	MonthlyNow float64
}

// summarizeIncome зводить розклад у грн-еквівалент.
//
// Купони рахуються ОКРЕМО від погашень навмисно: погашення — це
// повернення власного тіла, а не дохід, і на питання «скільки я отримую»
// відповідають лише купони. Плутанина тут дала б число, яке стрибає
// вчетверо в місяць погашення й повертається назад наступного.
func summarizeIncome(sch schedule, rates fx.Rates, today domain.Date) incomeSummary {
	ladderByYear := map[int]int64{}
	for _, e := range sch.Ladder {
		if u, err := fx.ToUAH(money.New(e.Nominal, e.Currency), rates); err == nil {
			ladderByYear[e.Year] += u.Amount()
		}
	}
	years := slices.Sorted(maps.Keys(ladderByYear))
	out := incomeSummary{LadderUAH: make([]state.YearAmount, 0, len(years))}
	for _, y := range years {
		out.LadderUAH = append(out.LadderUAH,
			state.YearAmount{Year: y, UAH: state.Minor(ladderByYear[y], money.UAH)})
	}

	incByMonth := map[string]float64{}
	couByMonth := map[string]float64{}
	for _, cf := range sch.Cashflow {
		u, err := fx.ToUAH(cf.Amount, rates)
		if err != nil {
			continue
		}
		key := fmt.Sprintf("%04d-%02d", cf.Date.Year(), int(cf.Date.Month()))
		v := float64(u.Amount()) / 100
		incByMonth[key] += v
		if cf.Type != domain.PayRedemption {
			couByMonth[key] += v
		}
	}
	out.Income12m = make([]state.MonthAmount, 0, 12)
	out.Coupons12m = make([]state.MonthAmount, 0, 12)
	couponSum := 0.0
	for i := 0; i < 12; i++ {
		// Місяць — арифметикою місяців (MonthKeyAt), а не today + i
		// (AddDate): 31 січня + 1 міс у Go — березень, і з 29–31 числа п'ять
		// місяців зникали, а п'ять ішли двічі.
		key := MonthKeyAt(today, i)
		out.Income12m = append(out.Income12m,
			state.MonthAmount{Month: key, Amount: state.Major(incByMonth[key], money.UAH)})
		out.Coupons12m = append(out.Coupons12m,
			state.MonthAmount{Month: key, Amount: state.Major(couByMonth[key], money.UAH)})
		couponSum += couByMonth[key]
	}
	// Число ЧИСТЕ, і це не збіг трьох різних правил, а наслідок одного:
	// сюди все потрапляє вже після податку. Купон ОВДП від нього
	// звільнений (брутто = нетто), відсотки вкладу графік віддає після
	// утримання, дивіденди фондів додаються теж чистими. Скільки саме
	// забрав податок — окремо, у /api/tax.
	out.MonthlyNow = domain.Round2(couponSum / 12)
	return out
}

// Чиї гроші виплати, коли вони не портфельні. keptFund — фонд докупив на них
// сертифікати сам, і до рахунку вони не дійдуть.
const (
	keptReserve = "reserve"
	keptGoal    = "goal"
	keptFund    = "fund"
)

// CalendarItem — виплата розкладу разом із тим, чого сам потік не знає.
type CalendarItem struct {
	domain.CashflowItem
	// Label — назва там, де ключ людині нічого не каже; у паперу порожньо.
	Label  string
	Status string // позначка «Отримано»
	// Kept — скільки з Amount належить резерву чи цілі або вже пішло в
	// сертифікати, KeptIn — куди саме. Ці гроші там і лишаються (earmark_pool.go,
	// domain.SplitFundDividend), тож розкладати можна лише решту: інакше вони
	// записались би вдруге.
	Kept   int64
	KeptIn string
}

// PayoutPart — сума й скільки з неї є поверненням тіла: рівно те, що про
// надходження питає розкладка.
type PayoutPart struct {
	Amount MoneyJSON `json:"amount"`
	// Principal — у самого купона поля немає.
	Principal *MoneyJSON `json:"principal,omitempty"`
}

func NewPayoutPart(amount, body int64, cur string) PayoutPart {
	p := PayoutPart{Amount: ToMoneyJSON(money.New(amount, cur))}
	if body > 0 {
		b := ToMoneyJSON(money.New(body, cur))
		p.Principal = &b
	}
	return p
}

// calendar — розклад виплат від from (GET /api/calendar).
func (e *Engine) Calendar(ctx context.Context, from, today domain.Date) ([]CalendarItem, error) {
	// Розклад збирає buildSchedule — та сама функція, що й для зведення.
	// Доти цей обробник мав власного збирача: облігації плюс вклади, і
	// фонди повз нього. На живих даних REIT платив 10 числа щомісяця, у
	// зведенні давав чверть доходу, а тут його не було взагалі — одне
	// питання, дві відповіді.
	//
	// from і today різні навмисно: показуємо з дати запиту (вкладка
	// гортає й минуле), а оцінки рахуємо від справжнього сьогодні —
	// оцінених дивідендів у минулому не буває, там фактичні операції.
	src, err := e.loadSources(ctx, today)
	if err != nil {
		return nil, err
	}
	hold := domain.NewHoldings(src.lots, src.sales, src.bonds, src.fundOps,
		src.fundPrices, src.payoutDays(), today, domain.Arrived(src.statuses, today))
	sch, err := buildSchedule(src, hold, from, today, scheduleFundMonths)
	if err != nil {
		return nil, err
	}
	// Розірваного вкладу в розкладі немає, але відсотки, що прийшли до розірвання,
	// нікуди не поділись: без них архів губив би отримане.
	for _, d := range src.termDeposits {
		for _, cf := range d.PaidBeforeClose() {
			if !cf.Date.Before(from) {
				sch.Cashflow = append(sch.Cashflow, cf)
			}
		}
	}
	slices.SortStableFunc(sch.Cashflow, func(a, b domain.CashflowItem) int { return cmp.Compare(a.Date, b.Date) })
	// Рядок одного ISIN змішаний: частина паперів портфельна, частина — резерв.
	reserve, err := domain.FuturePayments(src.pays, src.reserveLots, src.sales, from)
	if err != nil {
		return nil, err
	}
	out := make([]CalendarItem, 0, len(sch.Cashflow))
	for _, cf := range sch.Cashflow {
		it := CalendarItem{CashflowItem: cf, Label: state.PayLabel(cf.ISIN),
			Status: src.statuses[cf.ISIN+"|"+string(cf.Date)]}
		if spent := cf.Amount.Amount() - cf.OnAccount().Amount(); spent > 0 {
			it.Kept, it.KeptIn = spent, keptFund
		}
		for _, r := range reserve {
			if r.ISIN == cf.ISIN && r.Date == cf.Date && r.Type == cf.Type {
				it.Kept, it.KeptIn = r.Amount.Amount(), keptReserve
			}
		}
		for _, d := range src.termDeposits {
			if d.SyntheticISIN() != cf.ISIN {
				continue
			}
			it.Label = depositLabel(d)
			if d.Earmarked() {
				it.Kept, it.KeptIn = cf.Amount.Amount(), keptReserve
			}
			if d.GoalID != 0 {
				it.KeptIn = keptGoal
			}
		}
		out = append(out, it)
	}
	return out, nil
}
