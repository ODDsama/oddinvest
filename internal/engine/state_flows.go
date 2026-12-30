// Рух грошей на межі інструмента — одне означення «скільки зайшло в
// портфель і скільки з нього вийшло».
//
// ЧОМУ МЕЖА ІНСТРУМЕНТА, А НЕ РАХУНОК. Доти зовнішніми грошима був журнал
// поповнень рахунку (deposits): усе, що заходило на рахунок брокера, і
// було внеском, а покупка лише переносила гроші з рахунку в папір. Власник
// рахунків у застосунку не веде (ревізія 2026-10-03, рахунки прибрано),
// тож рахунку немає — і межею стає сам інструмент:
//
//   - покупка (лот із комісією, сертифікат, внесок НПФ, тіло й поповнення
//     вкладу понад пул призначення) — гроші ЗАЙШЛИ в портфель;
//   - виплата (купон, погашення, дивіденд нетто, відсотки й тіло вкладу) і
//     вихід (продаж лота чи сертифіката, розірвання вкладу) — гроші ВИЙШЛИ.
//
// XIRR це не міняє: domain.PortfolioFlows і сусіди завжди рахували саме
// так — покупка відтік, виплата приплив, — і жодного разу не читали
// рахунку. Міняється лише «внесено»: воно стає НЕТТО за вікно (місяць із
// великим погашенням, яке не перевклали, справді від'ємний — це
// розщадження, а не похибка).
//
// Знак у instrFlow — з боку ВЛАСНИКА (як колись на рахунку): + гроші
// повернулись до нього, − пішли в інструмент. Зовнішній рух портфеля
// (externalMoves) — той самий журнал із протилежним знаком.
package engine

import (
	"cmp"

	"github.com/ODDsama/oddinvest/internal/domain"
	"github.com/ODDsama/oddinvest/internal/fx"
	money "github.com/Rhymond/go-money"
)

// Види руху на межі інструмента.
const (
	flowIncome   = "income"   // виплата з розкладу: купон, погашення, дивіденд, відсотки
	flowPurchase = "purchase" // гроші пішли в інструмент
	flowExit     = "exit"     // вихід із позиції: продаж, розірвання вкладу
)

// instrFlow — один рух на межі інструмента в нативній валюті.
type instrFlow struct {
	Date     domain.Date
	Amount   int64 // мінорні; + до власника, − в інструмент
	Currency string
	Kind     string
	// Instr — вид інструмента: bond | fund | npf | deposit. Читає «Ціна
	// моїх рішень»: рівень «портфель» — без пенсійного.
	Instr string
	// Principal — виплата, що повертає ТІЛО (погашення ОВДП, тіло вкладу):
	// для звіту це той самий рух, що й купон, а заробітком він не є.
	Principal bool
	// Reserve — папір чи вклад резерву, куплений або переведений; GoalID —
	// вклад під ціль. Гроші пішли в інструмент, але не в портфель (aside).
	Reserve bool
	GoalID  int64
	// Moved — нога переведення лота портфеля в резерв (0080). Ніхто нічого не
	// продавав і не купував: папір той самий, змінилось лише, чий він. Звіт
	// мусить це розрізняти, інакше вихід лота з портфеля зменшує «куплено».
	Moved bool
	// FromReserve — оплачено готівкою резерву (reserve_spend.go): поруч у його
	// журналі стоїть рівне зняття. Є й у ніг переведення такого лота в резерв.
	FromReserve bool
	// Back — скільки з Amount повернуло куплене за готівку резерву: погашення,
	// розірвання, продаж. Читає backToReserve.
	Back int64
	// BySpent — усе, що прийшло цим рухом, принесло лише куплене за готівку резерву:
	// і відсотки з купонами, яких Back не рахує. Відліку темпу такий рух не починає
	// (paceMoves).
	BySpent bool
	// New — для покупки: скільки з неї НОВИХ грошей (мінорні, ≥ 0). Зазвичай
	// −Amount; у купівлі-нозі конвертації фонду — лише доплата понад
	// виручку продаж-ноги (domain.FundBuyNew), а за готівку резерву — нуль.
	// Читає «дохід чекає».
	New   int64
	Label string
	// Origin — лише в ніг переведення лота в резерв (paceMoves).
	Origin lotOrigin
}

// lotOrigin — якого дня й за скільки (мінорні, з комісією) куплено штуки, що
// переходять у резерв.
type lotOrigin struct {
	Date domain.Date
	Cost int64
}

// aside — гроші відкладено в резерв чи ціль. Їхні папери й вклади поза
// вартістю портфеля, тож і внеском у нього не є: те саме, що готівка,
// покладена під матрац.
func (f instrFlow) aside() bool { return f.Reserve || f.GoalID != 0 }

// flowInputs — те, з чого складається журнал. Окремою структурою, бо
// читачів двоє з різних боків: збирач стану (sources уже в пам'яті) і
// CashEvents (читає сховище сам).
type flowInputs struct {
	lots        []domain.Lot
	reserveLots []domain.Lot
	sales       []domain.Sale
	pays        []domain.Payment
	arrived     func(string, domain.Date) bool
	markDays    domain.MarkDays
	fundOps     []domain.FundOp
	npfAccounts []domain.NPFAccount
	npfOps      []domain.NPFOp
	deposits    []domain.Deposit
	pools       earmarkPools
	spent       map[earmarkDraw]bool // reserveSpent
	today       domain.Date
}

// lotSpent — лот куплено за готівку резерву; id половини переведеного лота
// теж годиться (takeReserveLots).
func (in flowInputs) lotSpent(id int64) bool {
	return in.spent[earmarkDraw{lot: max(id, -id)}]
}

// idleIncome — «дохід чекає» (мінорні, грн-екв.): виплати, після яких ще не було
// ні покупки, ні запису, що гроші лягли назад у резерв. Купівлі з'їдають дохід за
// чергою, найстаріший першим (domain.IdleIncome).
//
// ПОВЕРНУТЕ В РЕЗЕРВ ПОКУПКОЮ НЕ Є, і чергою не йде: воно знімається з тієї самої
// виплати (backToReserve). Покупкою воно з'їло б найстаріший дохід — купон, який
// справді чекає.
//
// Стелі «скільки лежить на рахунках» немає — рахунків застосунок не веде (ревізія
// 2026-10-03).
func idleIncome(flows []instrFlow, src *sources, rates fx.Rates) int64 {
	moves := externalMovesFrom(flows, src) // журнал інструментів стоїть першим
	for i := range moves {
		// Переведений лот грошей у резерв не приніс: виплату вже з'їла його
		// власна покупка.
		moves[i].Swap = moves[i].Swap || moves[i].Origin != (lotOrigin{})
	}
	back := backToReserve(moves)
	var income, buys []domain.CashEvent
	add := func(dst *[]domain.CashEvent, f instrFlow, minor int64) {
		if u, err := fx.ToUAH(money.New(minor, f.Currency), rates); err == nil {
			*dst = append(*dst, domain.CashEvent{Date: f.Date, Amount: u.Amount()})
		}
	}
	for i, f := range flows {
		switch f.Kind {
		case flowIncome:
			add(&income, f, f.Amount-back[i])
		case flowPurchase:
			add(&buys, f, max(0, f.New-back[i]))
		}
	}
	return domain.IdleIncome(income, buys)
}

// instrumentFlows — журнал руху на межі інструмента, за датою не
// впорядкований (порядок — за видом, як у збирачі).
func instrumentFlows(in flowInputs) ([]instrFlow, error) {
	var out []instrFlow
	add := func(f instrFlow) {
		if f.Amount != 0 {
			out = append(out, f)
		}
	}

	// Купони й погашення ОВДП, що вже надійшли. Позначена наперед виплата
	// лягає днем позначки (domain.MarkDays).
	pastCF, err := domain.FuturePayments(in.pays, in.lots, in.sales, "1970-01-01")
	if err != nil {
		return nil, err
	}
	for _, cf := range pastCF {
		if !in.arrived(cf.ISIN, cf.Date) {
			continue
		}
		f := instrFlow{Instr: "bond", Date: in.markDays.Arrival(cf.ISIN, cf.Date, in.today), Amount: cf.Amount.Amount(),
			Currency: cf.Amount.Currency().Code, Kind: flowIncome,
			Principal: cf.Type == domain.PayRedemption, Label: cf.ISIN}
		var all, spent int64
		for _, l := range in.lots {
			if l.ISIN == cf.ISIN {
				qty := domain.HolderQty(l, in.sales, cf.Came())
				if all += qty; in.lotSpent(l.ID) {
					spent += qty
				}
			}
		}
		f.BySpent = spent == all
		if f.Principal {
			f.Back = f.Amount / all * spent
		}
		add(f)
	}

	// Лоти — ціна разом із комісією; продаж на вторинці — вихід (чиста
	// ціна + НКД).
	lotISIN := make(map[int64]string, len(in.lots))
	bought := make(map[int64]lotOrigin, len(in.lots))
	lotQty := make(map[int64]int64, len(in.lots))
	for _, l := range in.lots {
		lotISIN[l.ID] = l.ISIN
		cost, cerr := domain.LotCost(l)
		if cerr != nil {
			return nil, cerr
		}
		bought[l.ID], lotQty[l.ID] = lotOrigin{l.BuyDate, cost.Amount()}, l.Qty
		f := instrFlow{Instr: "bond", Date: l.BuyDate, Amount: -cost.Amount(), Currency: cost.Currency().Code,
			Kind: flowPurchase, New: cost.Amount(), Label: l.ISIN}
		if in.lotSpent(l.ID) {
			f.New, f.FromReserve = 0, true
		}
		add(f)
	}
	// Портфельна половина переведеного лота має відʼємний id (takeReserveLots).
	origin := func(lotID, qty int64) lotOrigin {
		o := bought[lotID]
		o.Cost = o.Cost * qty / max(lotQty[lotID], 1)
		return o
	}
	// Папери резерву: зайшло лише те, що понад пул, а виплати й продаж у
	// пулі й лишаються — те саме правило, що у вкладів резерву нижче.
	for _, l := range in.reserveLots {
		if l.ReserveSince == "" && in.lotSpent(l.ID) {
			continue // гроші були в резерві й лишились у ньому
		}
		cost, cerr := domain.LotCost(l)
		if cerr != nil {
			return nil, cerr
		}
		if v := cost.Amount() - in.pools.drawn[earmarkDraw{lot: l.ID}]; v > 0 {
			f := instrFlow{Instr: "bond", Date: l.BuyDate, Amount: -v, Currency: cost.Currency().Code,
				Kind: flowPurchase, New: v, Label: l.ISIN, Reserve: true}
			if l.ReserveSince != "" {
				// Переведений лот нових грошей не взяв: поруч стоїть рівний
				// йому вихід із портфеля.
				f.New, f.Moved, f.Label, f.Origin = 0, true, "переведено в резерв "+l.ISIN, origin(-l.ID, l.Qty)
				f.FromReserve = in.lotSpent(l.ID)
			}
			add(f)
		}
	}
	for _, sl := range in.sales {
		if _, own := lotISIN[sl.LotID]; !own {
			continue // продаж паперу резерву
		}
		proceeds, serr := domain.SaleProceeds(sl, lotISIN[sl.LotID])
		if serr != nil {
			return nil, serr
		}
		// Продаж без запису — вихід переведеного лота (takeReserveLots).
		label, moved, from := "продаж ", sl.LotID < 0 && sl.ID == 0, lotOrigin{}
		if moved {
			label, from = "переведено в резерв ", origin(sl.LotID, sl.Qty)
		}
		f := instrFlow{Instr: "bond", Date: sl.SaleDate, Amount: proceeds.Amount(), Currency: proceeds.Currency().Code,
			Kind: flowExit, Moved: moved, Origin: from, FromReserve: moved && in.lotSpent(sl.LotID),
			Label: label + lotISIN[sl.LotID]}
		if !moved && in.lotSpent(sl.LotID) {
			f.Back, f.BySpent = f.Amount, true
		}
		add(f)
	}

	// Фонди. Купівля — повна сума: ноги конвертації йдуть покупкою з
	// протилежними знаками й гасять одна одну, а різниця (доплата) — рівно
	// те, що справді зайшло. Новими грошима при цьому вважається лише
	// доплата (FundBuyNew).
	for _, op := range in.fundOps {
		what := op.Fund
		if op.PairID != 0 {
			what = "конвертація " + op.Fund
		}
		switch op.Kind {
		case domain.FundBuy:
			label := "сертифікати " + what
			if op.PairID != 0 {
				label = what
			}
			add(instrFlow{Instr: "fund", Date: op.Date, Amount: -op.Amount, Currency: op.Currency,
				Kind: flowPurchase, New: max(0, domain.FundBuyNew(op, in.fundOps)), Label: label})
		case domain.FundDividend:
			add(instrFlow{Instr: "fund", Date: op.Date, Amount: op.Amount - op.Tax, Currency: op.Currency,
				Kind: flowIncome, Label: "дивіденд " + op.Fund})
		case domain.FundSell:
			label := "продаж " + op.Fund
			if op.PairID != 0 {
				label = what
			}
			add(instrFlow{Instr: "fund", Date: op.Date, Amount: op.Amount - op.Tax, Currency: op.Currency,
				Kind: flowExit, Label: label})
		}
	}

	// Внески в НПФ — гроші йдуть в один бік: зворотного руху до пенсійного
	// віку немає. Записаний факт, тож arrived() не потрібен — лише дата.
	npfCur, npfName := map[int64]string{}, map[int64]string{}
	for _, a := range in.npfAccounts {
		npfCur[a.ID], npfName[a.ID] = cmp.Or(a.Currency, money.UAH), a.Name
	}
	for _, op := range in.npfOps {
		if op.Date.After(in.today) {
			continue
		}
		cur := cmp.Or(npfCur[op.NPFID], money.UAH)
		add(instrFlow{Instr: "npf", Date: op.Date, Amount: -op.Amount, Currency: cur,
			Kind: flowPurchase, New: op.Amount, Label: "внесок " + npfName[op.NPFID]})
	}

	// Вклади. Тіло й поповнення вкладу подушки чи цілі спершу беруть гроші
	// з пулу свого призначення (earmark_pool.go), і зайшло лише те, що
	// понад пул. Виплати таких вкладів у пулі й лишаються — їх рахує
	// подушка чи ціль, тож і руху назовні немає.
	for _, dep := range in.deposits {
		var spent int64 // тіло, покладене готівкою резерву
		debit := func(on domain.Date, amount int64, draw earmarkDraw, label string) {
			f := instrFlow{Instr: "deposit", Date: on, Currency: dep.Currency, Kind: flowPurchase, Label: label,
				Reserve: dep.IsReserve, GoalID: dep.GoalID, FromReserve: in.spent[draw]}
			if f.Reserve && f.FromReserve {
				return // гроші були в резерві й лишились у ньому
			}
			if f.FromReserve {
				spent += amount
			}
			if amount -= in.pools.drawn[draw]; amount > 0 {
				if f.Amount = -amount; !f.FromReserve {
					f.New = amount
				}
				add(f)
			}
		}
		if !dep.OpenDate.After(in.today) {
			debit(dep.OpenDate, dep.Principal, earmarkDraw{dep: dep.ID}, "вклад "+dep.Bank)
		}
		for _, t := range dep.Topups {
			if !t.Date.After(in.today) {
				debit(t.Date, t.Amount, earmarkDraw{dep: dep.ID, topup: t.ID}, "поповнення вкладу "+dep.Bank)
			}
		}
		if dep.Earmarked() {
			continue
		}
		bySpent := spent > 0 && spent == dep.BalanceAt(in.today) // своїх грошей у ньому немає
		credit := func(cf domain.CashflowItem) {
			if !in.arrived(cf.ISIN, cf.Date) {
				return
			}
			f := instrFlow{Instr: "deposit", Date: in.markDays.Arrival(cf.ISIN, cf.Date, in.today), Amount: cf.Amount.Amount(),
				Currency: cf.Amount.Currency().Code, Kind: flowIncome,
				Principal: cf.Type == domain.PayRedemption, Label: "відсотки " + dep.Bank, BySpent: bySpent}
			if f.Principal {
				f.Label, f.Back = "тіло вкладу "+dep.Bank, spent
			}
			add(f)
		}
		if dep.ClosedDate != "" {
			// Відсотки, що надійшли ДО розірвання, лишаються виплатою; саме
			// розірвання — вихід, а не дохід.
			for _, cf := range dep.PaidBeforeClose() {
				credit(cf)
			}
			if !dep.ClosedDate.After(in.today) {
				add(instrFlow{Instr: "deposit", Date: dep.ClosedDate, Amount: dep.ClosedAmount, Currency: dep.Currency,
					Kind: flowExit, Label: "розірвано " + dep.Bank, Back: min(spent, dep.ClosedAmount), BySpent: bySpent})
			}
			continue
		}
		for _, cf := range domain.DepositSchedule(dep, "1970-01-01") {
			credit(cf)
		}
	}
	return out, nil
}
