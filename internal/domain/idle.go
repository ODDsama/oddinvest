package domain

import "sort"

// CashEvent — сума в грн-еквіваленті з датою.
type CashEvent struct {
	Date   Date
	Amount int64 // мінорні, грн-екв.
}

// RemainingInflows — які надходження ще лежать і з якого дня.
//
// Події зі знаком в одній черзі: додатна — гроші прийшли, відʼємна — пішли.
// Правило те саме, що в «доходу, що чекає» (engine/idle.go, там і довід): списання
// зʼїдає НАЙСТАРІШЕ надходження з датою не пізніше за своє; те, що надійшло
// після списання, воно не чіпає. Повертає уцілілі надходження в порядку
// дат, кожне зі своєю початковою датою й тим, що від нього лишилось.
//
// Тут усе вже в одній валюті; та черга розрізняє валюти й те, звідки гроші. Цією
// живе темп (engine/state_month.go, unplaced).
func RemainingInflows(events []CashEvent) []CashEvent {
	var inc, out []CashEvent
	for _, e := range events {
		switch {
		case e.Amount > 0:
			inc = append(inc, e)
		case e.Amount < 0:
			out = append(out, CashEvent{Date: e.Date, Amount: -e.Amount})
		}
	}
	sort.SliceStable(inc, func(i, j int) bool { return inc[i].Date < inc[j].Date })
	sort.SliceStable(out, func(i, j int) bool { return out[i].Date < out[j].Date })

	left := make([]int64, len(inc))
	for i, e := range inc {
		left[i] = e.Amount
	}
	for _, b := range out {
		need := b.Amount
		for i := range inc {
			if need <= 0 {
				break
			}
			// Черга відсортована, тож перший «пізніший за списання» означає,
			// що далі теж усі пізніші.
			if inc[i].Date.After(b.Date) {
				break
			}
			if left[i] <= 0 {
				continue
			}
			take := min(left[i], need)
			left[i] -= take
			need -= take
		}
	}
	var rest []CashEvent
	for i, v := range left {
		if v > 0 {
			rest = append(rest, CashEvent{Date: inc[i].Date, Amount: v})
		}
	}
	return rest
}
