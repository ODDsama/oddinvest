// Спільний журнал: усе, що записано в портфелі, однією стрічкою.
//
// Кожен запис і далі живе в журналі СВОЄЇ сутності — лоти в папері, рухи в
// резерві, — і там же його правлять. Тут їх лише зводять, щоб відповісти на
// питання, які одна сутність не бачить: «що я робив у березні», «де той
// запис на 12 000», «чи не вніс я це двічі».
//
// ЦЕ НЕ ВИПИСКА З РАХУНКУ. Рахунків застосунок не веде (ревізія 2026-10-03),
// тож залишку після рядка немає, а підсумок — сума знайдених записів, не рух
// на рахунку. Гроші, покладені в резерв і звідти на резервний вклад, стоять
// тут двома записами, бо записів і є два.
//
// ПОШУК І СУМА — НА СЕРВЕРІ. Сума знайденого мусить бути сумою ВСЬОГО
// знайденого, а не показаного, і друга арифметика в браузері вже двічі
// давала інше число на тому самому екрані (CLAUDE.md §5).
//
// Звірки карток, планові витрати, доходи плану й умови боргів сюди не
// входять: це виміри й наміри, а не рух грошей.

package engine

import (
	"cmp"
	"context"
	"slices"
	"strconv"
	"strings"
	"time"

	money "github.com/Rhymond/go-money"

	"github.com/ODDsama/oddinvest/internal/domain"
)

// JournalQuery — що шукати. Порожнє поле не обмежує нічого.
type JournalQuery struct {
	Text     string
	Kind     string // bond | fund | deposit | reserve | goal | npf | debt
	Place    string // установа, точна назва
	From, To domain.Date
	// Schedule — показати й те, чого ніхто не записував: купони,
	// погашення й відсотки, пораховані за графіком.
	Schedule bool
	// Repeats — лише записи, що збігаються з іншим.
	Repeats bool
	// ByAdded — спершу внесені останніми, а не останні за датою операції.
	ByAdded bool
	Limit   int
}

// JournalRow — один запис.
type JournalRow struct {
	ID   string      `json:"id"` // «lots:12»; порожній у порахованих
	Date domain.Date `json:"date"`
	Kind string      `json:"kind"`
	What string      `json:"what"`
	// Name — з чим: ISIN, фонд, рахунок, ціль, борг. Вклад зветься банком,
	// тож у нього вона порожня: банк уже стоїть у Place.
	Name  string `json:"name,omitempty"`
	Qty   int64  `json:"qty,omitempty"`
	Place string `json:"place,omitempty"`
	// In — гроші прийшли до власника (виплата, продаж, знято, позичено);
	// інакше пішли. Сума завжди додатна.
	In     bool      `json:"in,omitempty"`
	Amount MoneyJSON `json:"amount"`
	// Tax — утримане з виплати; Amount уже без нього.
	Tax  *MoneyJSON `json:"tax,omitempty"`
	Note string     `json:"note,omitempty"`
	// Item — рядок «Портфеля», де запис правлять («bond:UA…»), або «debts».
	Item string `json:"item"`
	// Added — день внесення; порожній, коли невідомий (0076).
	Added     string `json:"added,omitempty"`
	Scheduled bool   `json:"scheduled,omitempty"`
	// Repeat — є ще один такий самий запис того ж дня.
	Repeat bool `json:"repeat,omitempty"`

	minor int64
	rec   int64  // id запису: новіший вище в межах дня
	at    string // мить внесення, UTC
}

// JournalTotal — підсумок знайденого в одній валюті. Валюти не складаються:
// курс на дату кожного запису був свій, а сума «за сьогоднішнім» відповіла б
// на питання, якого журнал не ставить.
type JournalTotal struct {
	Out MoneyJSON `json:"out"`
	In  MoneyJSON `json:"in"`
}

// JournalDoc — відповідь GET /api/journal.
type JournalDoc struct {
	Rows []JournalRow `json:"rows"` // перші Limit зі знайдених
	// Count і Totals — про ВСЕ знайдене, а не лише про показане.
	Count  int            `json:"count"`
	Totals []JournalTotal `json:"totals"`
	// Places і Repeats — про весь журнал: з них складається фільтр.
	Places  []string `json:"places"`
	Repeats int      `json:"repeats"`
	// Recorded — скільки записів узагалі: відрізняє «нічого не знайдено»
	// від «ще нічого не записано».
	Recorded int `json:"recorded"`
}

// Назви видів для пошуку: «вклад березень» мусить знаходити вклад, хоч
// слова «вклад» у самому записі немає.
var journalKind = map[string]string{
	"bond": "облігація овдп", "fund": "фонд", "deposit": "вклад",
	"reserve": "резерв", "goal": "ціль", "npf": "нпф пенсійний", "debt": "борг",
}

// Journal — знайти записи портфеля.
func (e *Engine) Journal(ctx context.Context, now time.Time, q JournalQuery) (*JournalDoc, error) {
	today := domain.NewDate(now)
	src, err := e.loadSources(ctx, today)
	if err != nil {
		return nil, err
	}
	added, err := e.st.AddedAt(ctx)
	if err != nil {
		return nil, err
	}
	rows, err := journalRecords(src, added)
	if err != nil {
		return nil, err
	}
	markRepeats(rows)
	doc := &JournalDoc{Recorded: len(rows)}
	if q.Schedule {
		scheduled, err := journalSchedule(src, today)
		if err != nil {
			return nil, err
		}
		rows = append(rows, scheduled...)
	}
	for _, r := range rows {
		if r.Repeat {
			doc.Repeats++
		}
		if r.Place != "" {
			doc.Places = append(doc.Places, r.Place)
		}
	}
	slices.Sort(doc.Places)
	doc.Places = slices.Compact(doc.Places)

	match := journalMatcher(q)
	rows = slices.DeleteFunc(rows, func(r JournalRow) bool { return !match(r) })
	sortJournal(rows, q.ByAdded)
	doc.Count, doc.Totals = len(rows), journalTotals(rows)
	if q.Limit > 0 && len(rows) > q.Limit {
		rows = rows[:q.Limit]
	}
	doc.Rows = rows
	return doc, nil
}

// journalRecords — усі записані руками (чи випискою) операції.
func journalRecords(src *sources, added map[string]map[int64]string) ([]JournalRow, error) {
	var out []JournalRow
	add := func(table string, id, minor int64, cur string, r JournalRow) {
		r.ID, r.rec, r.at = table+":"+strconv.FormatInt(id, 10), id, added[table][id]
		if at, err := time.Parse(time.RFC3339, r.at); err == nil {
			r.Added = string(domain.NewDate(at.Local()))
		}
		r.minor, r.Amount = minor, ToMoneyJSON(money.New(minor, cur))
		out = append(out, r)
	}
	// Знак руху накопичення: + відклав, − узяв. Власник бачить навпаки.
	saved := func(minor int64, to, from string) (int64, bool, string) {
		if minor < 0 {
			return -minor, true, from
		}
		return minor, false, to
	}

	lots := make(map[int64]domain.Lot, len(src.lotRecords))
	for _, l := range src.lotRecords {
		lots[l.ID] = l
		cost, err := domain.LotCost(l)
		if err != nil {
			return nil, err
		}
		what := "купівля"
		if l.IsReserve && l.ReserveSince == "" {
			what = "купівля в резерв"
		}
		add("lots", l.ID, cost.Amount(), cost.Currency().Code, JournalRow{Date: l.BuyDate, Kind: "bond",
			What: what, Name: l.ISIN, Qty: l.Qty, Place: l.Channel, Note: l.Note, Item: "bond:" + l.ISIN})
	}
	for _, s := range src.saleRecords {
		l := lots[s.LotID]
		got, err := domain.SaleProceeds(s, l.ISIN)
		if err != nil {
			return nil, err
		}
		add("sales", s.ID, got.Amount(), got.Currency().Code, JournalRow{Date: s.SaleDate, Kind: "bond",
			What: "продаж", Name: l.ISIN, Qty: s.Qty, Place: l.Channel, In: true, Note: s.Note, Item: "bond:" + l.ISIN})
	}
	for _, o := range src.fundOps {
		r := JournalRow{Date: o.Date, Kind: "fund", Name: o.Fund, Qty: o.Qty, Place: o.Broker,
			Note: o.Note, Item: "fund:" + o.Fund, In: o.Kind != domain.FundBuy}
		switch {
		case o.PairID != 0 && r.In:
			r.What = "конвертація, з фонду"
		case o.PairID != 0:
			r.What = "конвертація, у фонд"
		default:
			r.What = map[domain.FundOpKind]string{domain.FundBuy: "купівля",
				domain.FundSell: "продаж", domain.FundDividend: "дивіденд"}[o.Kind]
		}
		net := o.Amount
		if r.In {
			net -= o.Tax
			if o.Tax != 0 {
				tax := ToMoneyJSON(money.New(o.Tax, o.Currency))
				r.Tax = &tax
			}
		}
		add("fund_ops", o.ID, net, o.Currency, r)
	}
	for _, d := range src.termDeposits {
		item := "deposit:" + strconv.FormatInt(d.ID, 10)
		add("term_deposits", d.ID, d.Principal, d.Currency, JournalRow{Date: d.OpenDate, Kind: "deposit",
			What: "відкриття вкладу", Place: d.Bank, Note: d.Note, Item: item})
		for _, t := range d.Topups {
			add("deposit_topups", t.ID, t.Amount, d.Currency, JournalRow{Date: t.Date, Kind: "deposit",
				What: "поповнення вкладу", Place: d.Bank, Item: item})
		}
		if d.ClosedDate != "" {
			add("term_deposits", d.ID, d.ClosedAmount, d.Currency, JournalRow{Date: d.ClosedDate, Kind: "deposit",
				What: "розірвання вкладу", Place: d.Bank, Note: d.Note, In: true, Item: item})
			// Розірвання — правка вкладу, а не новий рядок: день внесення в
			// базі лише від відкриття, і приписати його сюди означало б
			// збрехати.
			last := &out[len(out)-1]
			last.ID, last.at, last.Added = last.ID+":closed", "", ""
		}
	}
	for _, o := range src.reserveOps {
		amount, in, what := saved(o.Amount, "у резерв", "з резерву")
		add("reserve_ops", o.ID, amount, o.Currency, JournalRow{Date: o.Date, Kind: "reserve", Name: src.reserveSpentOn(o),
			What: what, Place: cmp.Or(o.Bank, o.Place), In: in, Note: o.Note, Item: "reserve"})
	}
	goals := map[int64]string{}
	for _, g := range src.goals {
		goals[g.ID] = g.Name
	}
	for _, o := range src.goalOps {
		amount, in, what := saved(o.Amount, "у ціль", "з цілі")
		add("goal_ops", o.ID, amount, o.Currency, JournalRow{Date: o.Date, Kind: "goal", What: what,
			Name: goals[o.GoalID], Place: cmp.Or(o.Bank, o.Place), In: in, Note: o.Note,
			Item: "goal:" + strconv.FormatInt(o.GoalID, 10)})
	}
	accounts := map[int64]domain.NPFAccount{}
	for _, a := range src.npfAccounts {
		accounts[a.ID] = a
	}
	for _, o := range src.npfOps {
		a := accounts[o.NPFID]
		add("npf_ops", o.ID, o.Amount, cmp.Or(a.Currency, money.UAH), JournalRow{Date: o.Date, Kind: "npf",
			What: "внесок", Name: a.Name, Place: o.Broker, Note: o.Note, Item: "npf:" + a.Name})
	}
	debts := map[int64]domain.Debt{}
	for _, d := range src.debts {
		debts[d.ID] = d
	}
	for _, o := range src.debtOps {
		d := debts[o.DebtID]
		add("debt_ops", o.ID, o.Amount, d.Currency, JournalRow{Date: o.Date, Kind: "debt",
			What: map[string]string{domain.DebtOpPayment: "унесено в борг", domain.DebtOpDraw: "покупка в борг",
				domain.DebtOpCash: "готівка в борг"}[o.Kind],
			Name: d.Name, In: o.Kind != domain.DebtOpPayment, Note: o.Note, Item: "debts"})
	}
	return out, nil
}

// journalSchedule — виплати, які застосунок порахував сам і які вже надійшли.
// Майбутніх тут немає: для них є календар виплат.
func journalSchedule(src *sources, today domain.Date) ([]JournalRow, error) {
	arrived := domain.Arrived(src.statuses, today)
	var out []JournalRow
	add := func(cf domain.CashflowItem, kind, what, name, place, item string) {
		if !arrived(cf.ISIN, cf.Date) {
			return
		}
		out = append(out, JournalRow{Date: src.markDays.Arrival(cf.ISIN, cf.Date, today), Kind: kind, What: what,
			Name: name, Place: place, In: true, Amount: ToMoneyJSON(cf.Amount), Item: item,
			Scheduled: true, minor: cf.Amount.Amount()})
	}
	bonds, err := domain.FuturePayments(src.pays, src.allLots(), src.sales, "1970-01-01")
	if err != nil {
		return nil, err
	}
	for _, cf := range bonds {
		what := map[domain.PayType]string{domain.PayCoupon: "купон", domain.PayRedemption: "погашення",
			domain.PayEarly: "дострокове погашення"}[cf.Type]
		// Установи немає: папір може лежати в кількох брокерів, а виплата
		// порахована одна на всі.
		add(cf, "bond", what, cf.ISIN, "", "bond:"+cf.ISIN)
	}
	for _, d := range src.termDeposits {
		flows := domain.DepositSchedule(d, "1970-01-01")
		if d.ClosedDate != "" {
			flows = d.PaidBeforeClose()
		}
		for _, cf := range flows {
			what := "відсотки"
			if cf.Type == domain.PayRedemption {
				what = "повернення вкладу"
			}
			add(cf, "deposit", what, "", d.Bank, "deposit:"+strconv.FormatInt(d.ID, 10))
		}
	}
	return out, nil
}

// markRepeats — позначити записи, у яких збігається все, крім нотатки: той
// самий день, та сама річ, та сама сума, та сама установа. Саме так
// виглядає випадково внесене двічі — але так само виглядають і дві справжні
// однакові купівлі, тож це питання, а не помилка.
func markRepeats(rows []JournalRow) {
	type key struct {
		date                          domain.Date
		kind, what, name, place, item string
		qty, minor                    int64
		currency                      string
	}
	of := func(r JournalRow) key {
		k := key{r.Date, r.Kind, r.What, r.Name, r.Place, r.Item, r.Qty, r.minor, r.Amount.Currency}
		// Два однакові вклади — два різні рядки «Портфеля», і саме так
		// подвоєний вклад і виглядає.
		if r.What == "відкриття вкладу" {
			k.item = ""
		}
		return k
	}
	seen := map[key]int{}
	for _, r := range rows {
		seen[of(r)]++
	}
	for i := range rows {
		rows[i].Repeat = seen[of(rows[i])] > 1
	}
}

// journalMatcher — чи підходить запис під запит.
func journalMatcher(q JournalQuery) func(JournalRow) bool {
	text := strings.ToLower(strings.TrimSpace(q.Text))
	words := strings.Fields(text)
	// Суму набирають по-різному — «12 000», «12000,50», — а в записі вона
	// одна. Число шукають ВІД ПОЧАТКУ суми: інакше «100» знаходило б
	// 12 100 і 5 100 разом із сотнею.
	number := strings.ReplaceAll(strings.Join(words, ""), ",", ".")
	if _, err := strconv.ParseFloat(number, 64); err != nil {
		number = ""
	} else {
		// «12 000» — одне число, а не слова «12» і «000»: останнє є в кожному
		// другому ISIN, а перше — у кожній грудневій даті.
		words = []string{strings.Join(words, "")}
	}
	return func(r JournalRow) bool {
		switch {
		case q.Kind != "" && r.Kind != q.Kind,
			q.Place != "" && r.Place != q.Place,
			q.From != "" && r.Date.Before(q.From),
			q.To != "" && r.Date.After(q.To),
			q.Repeats && !r.Repeat:
			return false
		}
		if number != "" && strings.HasPrefix(r.Amount.Amount, number) {
			return true
		}
		hay := strings.ToLower(strings.Join([]string{string(r.Date), journalKind[r.Kind], r.What,
			r.Name, r.Place, r.Note}, " "))
		for _, w := range words {
			if !strings.Contains(hay, w) {
				return false
			}
		}
		return true
	}
}

// sortJournal — новіші вгорі. За днем внесення записи без нього йдуть після
// всіх, і між собою — за датою операції.
func sortJournal(rows []JournalRow, byAdded bool) {
	slices.SortStableFunc(rows, func(a, b JournalRow) int {
		if byAdded {
			if c := cmp.Compare(b.at, a.at); c != 0 {
				return c
			}
		}
		return cmp.Or(cmp.Compare(b.Date, a.Date), cmp.Compare(b.at, a.at), cmp.Compare(b.rec, a.rec))
	})
}

// journalTotals — «пішло» і «прийшло» по валютах, гривня перша.
func journalTotals(rows []JournalRow) []JournalTotal {
	type sum struct{ out, in int64 }
	by := map[string]*sum{}
	var order []string
	for _, r := range rows {
		s := by[r.Amount.Currency]
		if s == nil {
			s = &sum{}
			by[r.Amount.Currency] = s
			order = append(order, r.Amount.Currency)
		}
		if r.In {
			s.in += r.minor
		} else {
			s.out += r.minor
		}
	}
	slices.SortFunc(order, func(a, b string) int {
		if (a == money.UAH) != (b == money.UAH) {
			if a == money.UAH {
				return -1
			}
			return 1
		}
		return cmp.Compare(a, b)
	})
	out := make([]JournalTotal, 0, len(order))
	for _, c := range order {
		out = append(out, JournalTotal{Out: ToMoneyJSON(money.New(by[c].out, c)), In: ToMoneyJSON(money.New(by[c].in, c))})
	}
	return out
}
