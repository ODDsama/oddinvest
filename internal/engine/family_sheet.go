// Аркуш для близьких: що є, у кого воно лежить, коли гаситься й що винен.
//
// Читач тут інший, ніж у решти застосунку: людина, яка його ніколи не
// відкривала. Тому вісь — УСТАНОВА («куди йти»), а не вид інструмента, і
// немає жодної дохідності, частки чи прогнозу.
//
// СУМИ — НАТИВНІ, підсумок — у ГРИВНІ, і презентера тут немає навмисно:
// валюта звітності — звичка власника, а в банку розмовлятимуть про суму у
// валюті договору.
//
// Це НЕ капітал: ОВДП за номіналом, вклади тілом, без нарахованого купона
// й відсотків, бо саме ці числа стоять у виписках установ. За ціною — лише
// ОЗДП, які торгуються далеко від номіналу, і папери подушки, які брокер
// викуповує будь-якого дня. Тієї ж міри тримається картка концентрації, і
// TestFamilySheetMatchesConcentration стереже, щоб вони не розійшлись.
//
// Залишків на звичайних рахунках немає: застосунок їх не веде (ревізія
// 2026-10-03). Сторінка каже це словами — мовчання читалось би як «їх нуль».
package engine

import (
	"cmp"
	"context"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"

	money "github.com/Rhymond/go-money"

	"github.com/ODDsama/oddinvest/internal/domain"
	"github.com/ODDsama/oddinvest/internal/fx"
)

// FamilyItem — одна річ у одному місці.
type FamilyItem struct {
	// Kind — bond / fund / npf / deposit / reserve / goal. Останні два —
	// гроші журналу подушки й цілі; вклад під ними лишається deposit.
	Kind string `json:"kind"`
	// Name — ISIN, назва фонду чи НПФ. У грошей цілі — назва цілі.
	Name string `json:"name,omitempty"`
	// Place — де саме, коли установи немає: «сейф», «вдома».
	Place string `json:"place,omitempty"`
	Qty   int64  `json:"qty,omitempty"`
	// Amount — nil, коли суми не знаємо (паперу немає в довіднику НБУ, у НПФ
	// немає ціни одиниці). Нуль тут збрехав би.
	Amount *MoneyJSON `json:"amount,omitempty"`
	// Until — погашення паперу чи вкладу, закриття фонду, дата доступу до НПФ.
	Until domain.Date `json:"until,omitempty"`
	// Reserve / Goal — призначення вкладу.
	Reserve bool   `json:"reserve,omitempty"`
	Goal    string `json:"goal,omitempty"`
	// Revocable — вклад можна забрати достроково.
	Revocable bool `json:"revocable,omitempty"`

	uah int64
	// Далі — для карти грошей (money_map.go); на аркуш не йде. id — рядок
	// списку «Портфеля», accrued — накопичений купон чи відсотки, грн-екв.:
	// у виписці установи їх немає, а в капіталі вони є.
	id, cur string
	accrued int64
}

// FamilyPlace — установа з усім, що в ній лежить.
type FamilyPlace struct {
	// Name — "" для готівки, «—» для записів, де установу не вказано.
	Name     string       `json:"name"`
	TotalUAH MoneyJSON    `json:"total_uah"`
	Items    []FamilyItem `json:"items"`
}

// FamilyDebt — один незакритий борг.
type FamilyDebt struct {
	Name  string `json:"name"`
	Kind  string `json:"kind"`
	Place string `json:"place,omitempty"`
	Note  string `json:"note,omitempty"`
	// Owed — nil, коли картку жодного разу не звіряли.
	Owed *MoneyJSON `json:"owed,omitempty"`
	// AsOf — дата останньої звірки картки.
	AsOf domain.Date `json:"as_of,omitempty"`
	// NextDate / NextAmount — найближчий платіж, а в картки з простроченою
	// випискою — той, чия дата вже минула; LastDate — останній платіж
	// розстрочки.
	NextDate   domain.Date `json:"next_date,omitempty"`
	NextAmount *MoneyJSON  `json:"next_amount,omitempty"`
	LastDate   domain.Date `json:"last_date,omitempty"`
}

// FamilySheet — відповідь GET /api/family-sheet.
type FamilySheet struct {
	Date     domain.Date   `json:"date"`
	TotalUAH MoneyJSON     `json:"total_uah"`
	DebtUAH  MoneyJSON     `json:"debt_uah"`
	Places   []FamilyPlace `json:"places"`
	Debts    []FamilyDebt  `json:"debts"`
}

// FamilySheet збирає аркуш на сьогодні.
func (e *Engine) FamilySheet(ctx context.Context, now time.Time) (*FamilySheet, error) {
	today := domain.NewDate(now)
	src, err := e.loadSources(ctx, today)
	if err != nil {
		return nil, err
	}
	return buildFamilySheet(src, today)
}

func goalItem(id int64) string { return "goal:" + strconv.FormatInt(id, 10) }

func buildFamilySheet(src *sources, today domain.Date) (*FamilySheet, error) {
	arrived := domain.Arrived(src.statuses, today)
	pools, err := buildEarmarkPools(src, arrived, today)
	if err != nil {
		return nil, err
	}
	hold := domain.NewHoldings(src.lots, src.sales, src.bonds, src.fundOps, src.fundPrices,
		src.payoutDays(), today, arrived)
	goalName := map[int64]string{}
	for _, g := range src.goals {
		goalName[g.ID] = g.Name
	}

	inUAH := func(minor int64, cur string) int64 {
		u, err := fx.ToUAH(money.New(minor, cur), src.rates)
		if err != nil {
			return 0
		}
		return u.Amount()
	}
	places := map[string][]FamilyItem{}
	// minor < 0 буває в журналі подушки чи цілі: зняли не звідти, куди
	// клали. Рядок лишається від'ємним, бо інакше підсумок завищено.
	add := func(place string, it FamilyItem, minor int64, cur string) {
		m := money.New(minor, cur)
		j := ToMoneyJSON(m)
		it.Amount = &j
		it.uah = inUAH(minor, cur)
		it.cur = cur
		places[place] = append(places[place], it)
	}

	// Папери — за ISIN у межах установи: лоти — це історія покупок, а
	// депозитарій показує один рядок.
	type paper struct{ place, isin string }
	qty := map[paper]int64{}
	byISIN := map[string]domain.LotHolding{}
	for _, l := range hold.Lots {
		if l.Remaining <= 0 || l.Matured {
			continue
		}
		qty[paper{cmp.Or(l.Channel, "—"), l.ISIN}] += l.Remaining
		byISIN[l.ISIN] = l
	}
	for k, n := range qty {
		l := byISIN[k.isin]
		it := FamilyItem{Kind: "bond", Name: k.isin, Qty: n, id: "bond:" + k.isin}
		if !l.Known {
			places[k.place] = append(places[k.place], it)
			continue
		}
		it.Until = l.Bond.Maturity
		if acc, err := domain.EstimateAccrued(src.pays, k.isin, today); err == nil && acc != nil {
			it.accrued = inUAH(domain.MinorForQty(acc.Amount(), n, k.isin), acc.Currency().Code)
		}
		add(k.place, it, domain.MinorForQty(l.Bond.Worth(today), n, k.isin), l.Bond.Nominal.Currency().Code)
	}

	// Папери резерву — за ціною викупу й без накопиченого купона, як у
	// капіталі (reserve_bonds.go).
	resQty, resWorth := map[paper]int64{}, map[paper]*money.Money{}
	resUntil := map[string]domain.Date{}
	for _, b := range reserveBonds(src, arrived, today) {
		k := paper{cmp.Or(b.Channel, "—"), b.ISIN}
		resQty[k] += b.Remaining
		resUntil[b.ISIN] = b.Bond.Maturity
		if resWorth[k] == nil {
			resWorth[k] = b.worth
		} else if resWorth[k], err = resWorth[k].Add(b.worth); err != nil {
			return nil, err
		}
	}
	for k, w := range resWorth {
		add(k.place, FamilyItem{Kind: "bond", Name: k.isin, Qty: resQty[k], Until: resUntil[k.isin],
			Reserve: true, id: "reserve"}, w.Amount(), w.Currency().Code)
	}

	bought := fundBoughtByBroker(src.fundOps)
	for _, f := range hold.Funds {
		total := int64(0)
		for _, v := range bought[f.Fund] {
			total += v
		}
		if total == 0 || f.CostBasis == 0 {
			continue
		}
		for b, v := range bought[f.Fund] {
			it := FamilyItem{Kind: "fund", Name: f.Fund, id: "fund:" + f.Fund,
				Until: domain.Date(src.fundRefs[f.Fund].CloseDate)}
			// Сертифікати між двома брокерами діляться лише приблизно, за
			// вкладеним, тож штук тоді не називаємо.
			if len(bought[f.Fund]) == 1 {
				it.Qty = f.Qty
			}
			add(b, it, f.MarketValue()*v/total, f.Currency)
		}
	}

	positions := domain.NPFPositions(src.npfAccounts, src.npfOps)
	for _, a := range src.npfAccounts {
		p := positions[a.ID]
		if p == nil || p.Units <= 0 {
			continue
		}
		it := FamilyItem{Kind: "npf", Name: a.Name, Until: a.AccessDate, id: "npf:" + a.Name}
		place := cmp.Or(a.Administrator, "—")
		if v := p.Value(); v > 0 {
			add(place, it, v, cmp.Or(p.Currency, money.UAH))
		} else {
			places[place] = append(places[place], it)
		}
	}

	for _, d := range src.termDeposits {
		if !d.Active(today) || arrived(d.SyntheticISIN(), d.MaturityDate) {
			continue
		}
		it := FamilyItem{Kind: "deposit", Until: d.MaturityDate,
			Reserve: d.IsReserve, Goal: goalName[d.GoalID], Revocable: d.Revocable}
		switch {
		case d.GoalID != 0:
			it.id = goalItem(d.GoalID)
		case d.IsReserve:
			it.id = "reserve"
		default:
			// Вклади подушки й цілі стоять у капіталі лише тілом.
			it.id = "deposit:" + strconv.FormatInt(d.ID, 10)
			it.accrued = inUAH(d.AccruedNet(today), d.Currency)
		}
		add(cmp.Or(d.Bank, "—"), it, d.BalanceAt(today), d.Currency)
	}

	// Гроші подушки й цілей — нетто: поклав і зняв звідти ж дає нуль, а не
	// два рядки. Пул погашеного вкладу лежить у його ж банку.
	type pot struct {
		goal             int64
		bank, where, cur string
	}
	pots := map[pot]int64{}
	move := func(goal int64, bank, where, cur string, v int64) {
		if bank != "" {
			where = ""
		}
		pots[pot{goal, bank, strings.TrimSpace(where), cur}] += v
	}
	for _, op := range src.reserveOps {
		move(0, op.Bank, op.Place, op.Currency, op.Amount)
	}
	for _, op := range src.goalOps {
		move(op.GoalID, op.Bank, op.Place, op.Currency, op.Amount)
	}
	for k, v := range pools.left {
		if v > 0 {
			move(k.goal, cmp.Or(k.bank, "—"), "", k.cur, v)
		}
	}
	for k, v := range pots {
		if v == 0 {
			continue
		}
		it := FamilyItem{Kind: "reserve", Place: k.where, id: "reserve"}
		if k.goal != 0 {
			it.Kind, it.Name, it.id = "goal", goalName[k.goal], goalItem(k.goal)
		}
		add(k.bank, it, v, k.cur)
	}

	out := FamilySheet{Date: today, Places: []FamilyPlace{}, Debts: []FamilyDebt{}}
	totals := map[string]int64{}
	all := int64(0)
	for name, items := range places {
		slices.SortFunc(items, func(a, b FamilyItem) int {
			return cmp.Or(cmp.Compare(a.Kind, b.Kind), cmp.Compare(a.Until, b.Until),
				cmp.Compare(a.Name, b.Name), cmp.Compare(a.Place, b.Place),
				cmp.Compare(b.uah, a.uah))
		})
		for _, it := range items {
			totals[name] += it.uah
		}
		all += totals[name]
	}
	// Найбільше — першим; готівка й невказане — у кінці, бо «куди йти» там
	// відповіді не має.
	nameless := func(n string) int {
		return slices.Index([]string{"", "—"}, n)
	}
	for _, name := range slices.SortedFunc(maps.Keys(places), func(a, b string) int {
		return cmp.Or(cmp.Compare(nameless(a), nameless(b)),
			cmp.Compare(totals[b], totals[a]), cmp.Compare(a, b))
	}) {
		out.Places = append(out.Places, FamilyPlace{Name: name,
			TotalUAH: ToMoneyJSON(money.New(totals[name], money.UAH)), Items: places[name]})
	}
	out.TotalUAH = ToMoneyJSON(money.New(all, money.UAH))

	owedUAH := int64(0)
	for _, d := range src.debts {
		if d.Closed() {
			continue
		}
		row := FamilyDebt{Name: d.Name, Kind: d.Kind, Place: d.Place, Note: d.Note}
		owed := money.New(debtOwed(src, d, today), d.Currency)
		if !d.IsCard() && owed.IsZero() {
			// Графік вичерпано, а дату «Погашено» ніхто не проставив. Решті
			// екранів байдуже — нуль у них ні на що не впливає, — а тут
			// рядок «0,00 ₴» питав би близьких про борг, якого немає. Картка
			// з нулем лишається: нею ще можуть прийти списання.
			continue
		}
		known := true
		if d.IsCard() {
			st := domain.CardState(d, src.debtMarks, src.debtOps, src.debts, today)
			known, row.AsOf = st.Known, st.MarkDate
			if st.BringByDue > 0 {
				j := ToMoneyJSON(money.New(st.BringByDue, d.Currency))
				row.NextDate, row.NextAmount = st.DueDate, &j
			}
		} else {
			for _, p := range domain.InstallmentSchedule(d) {
				if p.Date.Before(today) {
					continue
				}
				if row.NextDate == "" {
					j := ToMoneyJSON(money.New(p.Amount, d.Currency))
					row.NextDate, row.NextAmount = p.Date, &j
				}
				row.LastDate = p.Date
			}
		}
		if known {
			j := ToMoneyJSON(owed)
			row.Owed = &j
			if u, err := fx.ToUAH(owed, src.rates); err == nil {
				owedUAH += u.Amount()
			}
		}
		out.Debts = append(out.Debts, row)
	}
	out.DebtUAH = ToMoneyJSON(money.New(owedUAH, money.UAH))
	return &out, nil
}

// fundBoughtByBroker — скільки вкладено в кожен фонд через кожного брокера,
// мінорні: фонд → брокер → сума купівель. Нею ділиться позиція фонду, коли
// брокерів двоє. Читають картка концентрації й аркуш вище.
func fundBoughtByBroker(ops []domain.FundOp) map[string]map[string]int64 {
	out := map[string]map[string]int64{}
	for _, op := range ops {
		if op.Kind != domain.FundBuy {
			continue
		}
		if out[op.Fund] == nil {
			out[op.Fund] = map[string]int64{}
		}
		out[op.Fund][cmp.Or(op.Broker, "—")] += op.Amount
	}
	return out
}
