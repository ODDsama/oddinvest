// Package engine — розрахунковий шар застосунку: усе, що з портфеля
// (сховища, звуженого до одного портфеля) і часу виводить числа, — без
// HTTP.
//
// Доти ці методи висіли на *api.Server разом з обробниками, авторизацією й
// публікацією в MQTT, хоч потребували лише сховища й журналу. Через це
// алгоритм не можна було викликати, не збудувавши сервер, а межа між «що
// це рахує» і «як це віддається» трималась лише на звичці. Тепер вона —
// пакет: тут немає ні запиту, ні відповіді, ні замка, ні публікатора, а
// api імпортує engine і ніколи навпаки.
//
// Експортоване — рівно те, що потрібне обробникам і їхнім тестам (список
// виведено сканером на go/types, а не на око). Джерела (sources) і поля
// гіпотези лишаються закритими: обробник не складає документ стану сам, а
// просить готовий — BuildState, Route, WhatIf, Progress…
package engine

import (
	"context"
	"log/slog"
	"slices"
	"strings"

	"github.com/ODDsama/oddinvest/internal/domain"
	"github.com/ODDsama/oddinvest/internal/fx"
	"github.com/ODDsama/oddinvest/internal/store"
)

type Engine struct {
	st  *store.Store
	log *slog.Logger
}

// New — розрахунки над сховищем одного портфеля.
func New(st *store.Store, log *slog.Logger) *Engine {
	return &Engine{st: st, log: log}
}

// portfolio — все, що треба домену, одним заходом.
func (e *Engine) Portfolio(ctx context.Context) (lots []domain.Lot, sales []domain.Sale,
	bonds map[string]domain.Bond, pays []domain.Payment, err error) {
	lots, err = e.st.ListLots(ctx)
	if err != nil {
		return
	}
	sales, err = e.st.ListSales(ctx)
	if err != nil {
		return
	}
	seen := map[string]bool{}
	var isins []string
	for _, l := range lots {
		if !seen[l.ISIN] {
			seen[l.ISIN] = true
			isins = append(isins, l.ISIN)
		}
	}
	bonds, err = e.st.BondsFor(ctx, isins)
	if err != nil {
		return
	}
	pays, err = e.st.PaymentsFor(ctx, isins)
	if err != nil {
		return
	}
	if err = e.markExternal(ctx, lots, bonds, pays); err != nil {
		return
	}
	err = e.markReserve(ctx, lots)
	return
}

// quotesBroker — чи ціна цього продавця є ціною мого брокера: зіставленого з
// джерелом або вписаного руками під власною назвою.
func quotesBroker(q *store.Quote, b store.Broker) bool {
	return strings.EqualFold(q.Source, b.Name) || (b.QuoteSource != "" && strings.EqualFold(q.Source, b.QuoteSource))
}

// markReserve дає лотам резерву ціни їхнього брокера після купівлі. Чужі не
// годяться: без спреду викуповує лише той, хто продав.
func (e *Engine) markReserve(ctx context.Context, lots []domain.Lot) error {
	var isins []string
	for _, l := range lots {
		if l.IsReserve && l.Channel != "" {
			isins = append(isins, l.ISIN)
		}
	}
	if len(isins) == 0 {
		return nil
	}
	quotes, err := e.st.QuoteHistory(ctx, isins)
	if err != nil {
		return err
	}
	brokers, err := e.st.ListBrokers(ctx)
	if err != nil {
		return err
	}
	for i := range lots {
		l := &lots[i]
		b := slices.IndexFunc(brokers, func(b store.Broker) bool { return strings.EqualFold(b.Name, l.Channel) })
		if !l.IsReserve || b < 0 {
			continue
		}
		for j := range quotes {
			q := &quotes[j]
			if q.ISIN == l.ISIN && q.Date.After(l.BuyDate) && quotesBroker(q, brokers[b]) &&
				q.Currency == l.PricePerBond.Currency().Code {
				l.Quotes = append(l.Quotes, domain.PriceMark{Date: q.Date, Minor: q.PriceMinor})
			}
		}
	}
	return nil
}

// markExternal дає ОЗДП відомі ціни: власні купівлі й вписані котировки.
//
// Тут, а не в збирачі стану: вартість паперу питають ще позиції, журнал
// рішень і крива позиції, і кожен бере портфель саме звідси.
func (e *Engine) markExternal(ctx context.Context, lots []domain.Lot,
	bonds map[string]domain.Bond, pays []domain.Payment) error {
	dirty := map[string][]domain.PriceMark{}
	var isins []string
	for _, l := range lots {
		b, ok := bonds[l.ISIN]
		// Ціна в іншій валюті про вартість доларового паперу не каже.
		if !ok || !domain.IsExternal(l.ISIN) ||
			l.PricePerBond.Currency().Code != b.Nominal.Currency().Code {
			continue
		}
		if dirty[l.ISIN] == nil {
			isins = append(isins, l.ISIN)
		}
		dirty[l.ISIN] = append(dirty[l.ISIN],
			domain.PriceMark{Date: l.BuyDate, Minor: l.PricePerBond.Amount(), Bought: true})
	}
	if len(isins) == 0 {
		return nil
	}
	quotes, err := e.st.QuoteHistory(ctx, isins)
	if err != nil {
		return err
	}
	for _, q := range quotes {
		if b := bonds[q.ISIN]; q.Currency == b.Nominal.Currency().Code {
			dirty[q.ISIN] = append(dirty[q.ISIN], domain.PriceMark{Date: q.Date, Minor: q.PriceMinor})
		}
	}
	for _, isin := range isins {
		b := bonds[isin]
		b.Marks = domain.CleanMarks(isin, dirty[isin], pays)
		bonds[isin] = b
	}
	return nil
}

// parByISIN — ціна кожного ОЗДП часткою номіналу, для проєкцій.
func parByISIN(hold domain.Holdings, today domain.Date) map[string]float64 {
	out := map[string]float64{}
	for _, l := range hold.Lots {
		if l.Held() && len(l.Bond.Marks) > 0 && l.Bond.Nominal.Amount() > 0 {
			out[l.ISIN] = float64(l.Bond.Worth(today)) / float64(l.Bond.Nominal.Amount())
		}
	}
	return out
}

func (e *Engine) Rates(ctx context.Context) (fx.Rates, error) {
	r := fx.Rates{}
	for _, code := range []string{"USD", "EUR"} {
		v, err := e.st.LatestRate(ctx, code)
		if err != nil {
			return nil, err
		}
		if v > 0 {
			r[code] = v
		}
	}
	return r, nil
}
