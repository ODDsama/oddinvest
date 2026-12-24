// «Карта грошей»: той самий капітал, поділений трьома способами — за видом,
// валютою й установою, — і в кожній частині аж до конкретного паперу.
//
// СУМА КОЖНОГО ПОДІЛУ — КАПІТАЛ. Складники беруться з аркуша установ
// (family_sheet.go): він єдиний знає про кожну річ і що це, і де вона лежить.
// До його сум, узятих за номіналом і тілом, додається накопичене — саме так
// річ стоїть у капіталі. Що сума сходиться, стереже
// TestMoneyMapAddsUpToCapital.
//
// ПЕРЕВИЩЕННЯ НЕ РАХУЮТЬСЯ ТУТ, а беруться з концентрації документа: два
// розрахунки одного ліміту розійшлися б на тому самому накопиченому купоні.
package engine

import (
	"cmp"
	"context"
	"slices"
	"time"

	money "github.com/Rhymond/go-money"

	"github.com/ODDsama/oddinvest/internal/domain"
	"github.com/ODDsama/oddinvest/internal/state"
)

// MapLeaf — одна річ у частині карти.
type MapLeaf struct {
	// Item — рядок списку «Портфеля»: «bond:UA…», «deposit:7», «reserve».
	Item string `json:"item"`
	// Kind — bond / fund / npf / deposit / reserve / goal.
	Kind string `json:"kind"`
	Name string `json:"name,omitempty"`
	// Place — установа; «» — готівка, «—» — не вказано.
	Place string `json:"place"`
	// Spot — де саме лежить готівка.
	Spot     string      `json:"spot,omitempty"`
	Until    domain.Date `json:"until,omitempty"`
	Amount   state.Money `json:"amount"`
	SharePct float64     `json:"share_pct"`
	// Over — на скільки ВЕСЬ папір понад ліміт, хоч би тут лежала його
	// частина.
	Over state.Money `json:"over,omitzero"`
}

// MapGroup — частина карти першого рівня.
type MapGroup struct {
	Key      string      `json:"key"`
	Amount   state.Money `json:"amount"`
	SharePct float64     `json:"share_pct"`
	Over     state.Money `json:"over,omitzero"`
	Items    []MapLeaf   `json:"items"`
}

// MoneyMap — відповідь GET /api/money-map.
type MoneyMap struct {
	Total    state.Money `json:"total"`
	Kind     []MapGroup  `json:"kind"`
	Currency []MapGroup  `json:"currency"`
	Place    []MapGroup  `json:"place"`
}

// MoneyMap збирає карту на сьогодні, у гривні: у валюту звітності її
// переводить презентер.
func (e *Engine) MoneyMap(ctx context.Context, now time.Time) (*MoneyMap, error) {
	doc, err := e.BuildState(ctx, now)
	if err != nil {
		return nil, err
	}
	sheet, err := e.FamilySheet(ctx, now)
	if err != nil {
		return nil, err
	}
	return buildMoneyMap(doc, sheet), nil
}

func buildMoneyMap(doc *state.Doc, sheet *FamilySheet) *MoneyMap {
	overPlace, overPaper := map[string]state.Money{}, map[string]state.Money{}
	for _, c := range doc.Concentration {
		switch {
		case c.OverUAH.IsZero():
		case c.Dimension == "broker":
			overPlace[c.Key] = c.OverUAH
		case c.Dimension == "isin":
			overPaper[c.Key] = c.OverUAH
		}
	}
	total := doc.CapitalUAH.Minor()
	share := func(minor int64) float64 {
		if total <= 0 {
			return 0
		}
		return domain.Round2(float64(minor) / float64(total) * 100)
	}

	type part struct {
		leaf     MapLeaf
		currency string
		minor    int64
	}
	var parts []part
	for _, pl := range sheet.Places {
		for _, it := range pl.Items {
			p := part{currency: it.cur, minor: it.uah + it.accrued}
			if p.minor == 0 {
				continue
			}
			p.leaf = MapLeaf{Item: it.id, Kind: it.Kind, Name: it.Name, Place: pl.Name,
				Spot: it.Place, Until: it.Until}
			switch it.Kind {
			case "bond":
				if it.Reserve {
					p.leaf.Kind = "reserve"
				} else {
					p.leaf.Over = overPaper[it.Name]
				}
			case "fund":
				p.leaf.Over = overPaper[domain.FundISINPrefix+it.Name]
				// Сертифікат — не валютна експозиція, хоч би в чому стояла
				// його ціна: так його рахує частка валюти (state.Capital).
				p.currency = money.UAH
			case "npf":
				p.leaf.Over = overPaper[domain.NPFSyntheticISIN(it.Name)]
			case "deposit":
				// У капіталі вклад подушки — подушка, а не вклад.
				if it.Reserve {
					p.leaf.Kind = "reserve"
				} else if it.Goal != "" {
					p.leaf.Kind, p.leaf.Name = "goal", it.Goal
				}
			}
			parts = append(parts, p)
		}
	}

	split := func(key func(part) string, over map[string]state.Money) []MapGroup {
		sums := map[string]int64{}
		items := map[string][]MapLeaf{}
		for _, p := range parts {
			k := key(p)
			sums[k] += p.minor
			p.leaf.Amount, p.leaf.SharePct = state.Minor(p.minor, money.UAH), share(p.minor)
			items[k] = append(items[k], p.leaf)
		}
		out := []MapGroup{}
		for k, leaves := range items {
			slices.SortFunc(leaves, func(a, b MapLeaf) int {
				return cmp.Or(cmp.Compare(b.Amount.Minor(), a.Amount.Minor()),
					cmp.Compare(a.Item, b.Item), cmp.Compare(a.Place, b.Place), cmp.Compare(a.Spot, b.Spot))
			})
			out = append(out, MapGroup{Key: k, Amount: state.Minor(sums[k], money.UAH),
				SharePct: share(sums[k]), Over: over[k], Items: leaves})
		}
		slices.SortFunc(out, func(a, b MapGroup) int {
			return cmp.Or(cmp.Compare(b.Amount.Minor(), a.Amount.Minor()), cmp.Compare(a.Key, b.Key))
		})
		return out
	}
	return &MoneyMap{
		Total:    doc.CapitalUAH,
		Kind:     split(func(p part) string { return p.leaf.Kind }, nil),
		Currency: split(func(p part) string { return p.currency }, nil),
		Place:    split(func(p part) string { return p.leaf.Place }, overPlace),
	}
}
