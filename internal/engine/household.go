// Усі портфелі разом: скільки в домі грошей, у яких валютах і де вони
// лежать.
//
// Портфелі ізольовані навмисно (0054): у кожного своя стратегія, подушка,
// борги й брокери, і ЖОДНЕ їхнє число від цієї сторінки не залежить. Вона
// лише складає вже готові документи.
//
// ЧАСТКА РАЗОМ НЕ БУВАЄ БІЛЬШОЮ ЗА НАЙБІЛЬШУ З ОКРЕМИХ — це середнє,
// зважене капіталом. Тобто прихованого перевищення тут не знайти; видно
// інше: скільки ГРОШЕЙ дому стоїть за однією установою і чи вирівнює один
// портфель перекіс другого.
//
// ЧОГО ТУТ НЕМАЄ. Спільної мети, запасу в місяцях, дохідності й порад: це
// політика, а вона в кожного своя, і середнє двох стратегій не є нічиєю.
// Спільної кривої теж немає: портфелі заведено в різні дні, і день появи
// другого читався б як стрибок капіталу.
package engine

import (
	"cmp"
	"context"
	"slices"
	"strings"
	"time"

	money "github.com/Rhymond/go-money"

	"github.com/ODDsama/oddinvest/internal/domain"
	"github.com/ODDsama/oddinvest/internal/state"
)

// HouseholdRow — один портфель або, без назви, усі разом.
type HouseholdRow struct {
	Slug        string      `json:"slug,omitempty"`
	Name        string      `json:"name,omitempty"`
	CapitalUAH  state.Money `json:"capital_uah"`
	DebtUAH     state.Money `json:"debt_uah"`
	NetWorthUAH state.Money `json:"net_worth_uah"`
	USDSharePct float64     `json:"usd_share_pct"`
	EURSharePct float64     `json:"eur_share_pct"`
	// Delta — рух за 30 днів; порожньо — записів у портфелі ще немає.
	Delta *state.CapitalDelta `json:"delta,omitempty"`
}

// HouseholdSpread — одна річ, розкладена по портфелях. Amounts іде в
// порядку Household.Portfolios.
type HouseholdSpread struct {
	// Kind — вид інструмента; у рядка установи порожній.
	Kind string `json:"kind,omitempty"`
	// Name — установа, ISIN чи назва фонду. «» — готівка, «—» — установу
	// не вказано, як і в аркуші.
	Name     string        `json:"name"`
	Amounts  []state.Money `json:"amounts_uah"`
	TotalUAH state.Money   `json:"total_uah"`
	SharePct float64       `json:"share_pct"`
	OverUAH  state.Money   `json:"over_uah,omitzero"`
}

// Household — відповідь GET /api/household.
type Household struct {
	Portfolios []HouseholdRow    `json:"portfolios"`
	Total      HouseholdRow      `json:"total"`
	Kinds      []HouseholdSpread `json:"kinds"`
	Places     []HouseholdSpread `json:"places"`
	Papers     []HouseholdSpread `json:"papers"`
	// Ліміти — відкритого портфеля, бо спільної політики немає. Нуль — не
	// задано, і перевищень тоді не буває.
	LimitBrokerPct float64 `json:"limit_broker_pct,omitempty"`
	LimitISINPct   float64 `json:"limit_isin_pct,omitempty"`
}

// HouseholdPart — один портфель на вході зведення.
type HouseholdPart struct {
	Slug, Name string
	Doc        *state.Doc
	Sheet      *FamilySheet
}

// HouseholdPart збирає внесок цього портфеля. Установи беруться з аркуша
// для близьких, а не з концентрації документа: та мовчить, доки в портфелі
// не задано ліміту, а тут установи потрібні завжди. Що обидва рахують
// однаково, стереже TestFamilySheetMatchesConcentration.
//
// ВНЕСЕНЕ — У ВАЛЮТІ ВІДКРИТОГО (report), кожен рух курсом свого дня. Документ рахує
// його у валюті СВОГО портфеля, і складене в доларах, а показане в гривні йшло
// сьогоднішнім курсом: зміна курсу ховалась у внеску, і приросту понад нього лишалось
// на стільки ж менше.
func (e *Engine) HouseholdPart(ctx context.Context, now time.Time, report string) (HouseholdPart, error) {
	doc, err := e.BuildState(ctx, now)
	if err != nil {
		return HouseholdPart{}, err
	}
	if d := doc.CapitalDelta30; d != nil {
		today := domain.NewDate(now)
		src, err := e.loadSources(ctx, today)
		if err != nil {
			return HouseholdPart{}, err
		}
		moves, err := externalMoves(src, today)
		if err != nil {
			return HouseholdPart{}, err
		}
		src.day.report = report
		d.ContribUAH = contribAfter(src.day, moves, domain.Date(d.FromDate), src.rates)
	}
	sheet, err := e.FamilySheet(ctx, now)
	return HouseholdPart{Doc: doc, Sheet: sheet}, err
}

// BuildHousehold складає портфелі. limits — налаштування відкритого.
func BuildHousehold(parts []HouseholdPart, limits state.SettingsDoc) Household {
	out := Household{Portfolios: []HouseholdRow{}}
	if v := limits.LimitBrokerPct; v != nil {
		out.LimitBrokerPct = *v
	}
	if v := limits.LimitISINPct; v != nil {
		out.LimitISINPct = *v
	}
	total := int64(0)
	for _, p := range parts {
		total += p.Doc.CapitalUAH.Minor()
	}

	kinds, places, papers := newSpreads(len(parts)), newSpreads(len(parts)), newSpreads(len(parts))
	for i, p := range parts {
		d := p.Doc
		out.Portfolios = append(out.Portfolios, HouseholdRow{
			Slug: p.Slug, Name: p.Name,
			CapitalUAH: d.CapitalUAH, NetWorthUAH: d.NetWorthUAH,
			DebtUAH:     d.CapitalUAH.Sub(d.NetWorthUAH),
			USDSharePct: d.USDSharePct, EURSharePct: d.EURSharePct,
			Delta: d.CapitalDelta30,
		})

		// Облігації — залишком: у документі є лише їхній номінал, а в
		// капіталі вони стоять разом із накопиченим купоном.
		bonds := d.CapitalUAH
		for _, k := range []struct {
			kind string
			sum  state.Money
		}{
			{"fund", d.FundsUAH}, {"deposit", d.DepositsUAH}, {"reserve", d.ReserveUAH},
			{"goal", d.GoalsUAH}, {"npf", d.NPFUAH},
		} {
			bonds = bonds.Sub(k.sum)
			kinds.add(i, k.kind, "", k.sum.Minor())
		}
		kinds.add(i, "bond", "", bonds.Minor())

		for _, pl := range p.Sheet.Places {
			for _, it := range pl.Items {
				places.add(i, "", pl.Name, it.uah)
				if it.Kind == "bond" || it.Kind == "fund" || it.Kind == "npf" {
					papers.add(i, it.Kind, it.Name, it.uah)
				}
			}
		}
	}
	out.Total = householdTotal(out.Portfolios, total)
	out.Kinds = kinds.rows(total, 0)
	out.Places = places.rows(total, out.LimitBrokerPct)
	out.Papers = papers.rows(total, out.LimitISINPct)
	return out
}

func householdTotal(rows []HouseholdRow, total int64) HouseholdRow {
	uah := func(v int64) state.Money { return state.Minor(v, money.UAH) }
	var net, from, contrib int64
	var usd, eur float64
	since := ""
	for _, r := range rows {
		net += r.NetWorthUAH.Minor()
		usd += r.USDSharePct * float64(r.CapitalUAH.Minor())
		eur += r.EURSharePct * float64(r.CapitalUAH.Minor())
		if d := r.Delta; d != nil {
			// Початок в усіх той самий: рівно 30 днів тому (state_delta.go).
			since = d.FromDate
			from += d.FromUAH.Minor()
			contrib += d.ContribUAH.Minor()
		}
	}
	out := HouseholdRow{CapitalUAH: uah(total), NetWorthUAH: uah(net), DebtUAH: uah(total - net)}
	if total > 0 {
		out.USDSharePct = domain.Round2(usd / float64(total))
		out.EURSharePct = domain.Round2(eur / float64(total))
	}
	if since != "" {
		out.Delta = &state.CapitalDelta{FromDate: since, FromUAH: uah(from),
			DeltaUAH: uah(total - from), ContribUAH: uah(contrib)}
		if from > 0 {
			out.Delta.DeltaPct = domain.Round2(float64(total-from) / float64(from) * 100)
		}
	}
	return out
}

// spreads збирає суми «річ × портфель».
type spreads struct {
	n     int
	byKey map[string]*spread
}

type spread struct {
	kind, name string
	minor      []int64
}

func newSpreads(n int) spreads { return spreads{n: n, byKey: map[string]*spread{}} }

// add — ключ без регістру й пробілів: довідник брокерів у кожного портфеля
// свій, і «Nord» поруч із «nord» — той самий банк, набраний двічі. На
// екрані лишається написання першого портфеля, тобто головного.
func (s spreads) add(i int, kind, name string, minor int64) {
	if minor == 0 {
		return
	}
	key := kind + "\x00" + strings.ToLower(strings.TrimSpace(name))
	if s.byKey[key] == nil {
		s.byKey[key] = &spread{kind: kind, name: strings.TrimSpace(name), minor: make([]int64, s.n)}
	}
	s.byKey[key].minor[i] += minor
}

// rows — найбільше першим; готівка й невказане в кінці й без ліміту, як у
// картці концентрації: установи, яка могла б зникнути, за ними не названо.
func (s spreads) rows(total int64, limitPct float64) []HouseholdSpread {
	out := []HouseholdSpread{}
	for _, v := range s.byKey {
		row := HouseholdSpread{Kind: v.kind, Name: v.name}
		sum := int64(0)
		for _, m := range v.minor {
			sum += m
			row.Amounts = append(row.Amounts, state.Minor(m, money.UAH))
		}
		row.TotalUAH = state.Minor(sum, money.UAH)
		if total > 0 {
			row.SharePct = domain.Round2(float64(sum) / float64(total) * 100)
			if over := float64(sum) - float64(total)*limitPct/100; limitPct > 0 && over > 0 && !nameless(v.name) {
				row.OverUAH = state.Minor(int64(over+0.5), money.UAH)
			}
		}
		out = append(out, row)
	}
	last := func(r HouseholdSpread) int {
		if r.Kind == "" && nameless(r.Name) {
			return 1
		}
		return 0
	}
	slices.SortFunc(out, func(a, b HouseholdSpread) int {
		return cmp.Or(cmp.Compare(last(a), last(b)),
			cmp.Compare(b.TotalUAH.Minor(), a.TotalUAH.Minor()),
			cmp.Compare(a.Kind, b.Kind), cmp.Compare(a.Name, b.Name))
	})
	return out
}

func nameless(name string) bool { return name == "" || name == "—" }
