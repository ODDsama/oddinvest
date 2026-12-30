package domain

import (
	"testing"

	money "github.com/Rhymond/go-money"
)

func buybackPays() []Payment {
	p := func(d Date, typ PayType, v int64) Payment {
		return Payment{ISIN: "UA4000238976", PayDate: d, Type: typ, PerBond: money.New(v, money.UAH)}
	}
	return []Payment{p("2026-09-23", PayCoupon, 78_40), p("2027-03-24", PayCoupon, 78_40), p("2027-03-24", PayRedemption, 1000_00)}
}

func buybackLot(on Date, price int64) Lot {
	return Lot{ISIN: "UA4000238976", Qty: 10, PricePerBond: money.New(price, money.UAH), BuyDate: on, IsReserve: true}
}

func arrivedBy(today Date) func(string, Date) bool { return Arrived(nil, today) }

// Справжній папір «без спреду»: у день купівлі — рівно сплачене, далі росте
// до погашення.
func TestBuybackPriceGrowsFromPurchase(t *testing.T) {
	price := BuybackPrice(buybackLot("2026-12-24", 1041_17), buybackPays(), arrivedBy("2027-03-01"), "2027-03-01")
	if got := price("2026-12-24"); got != 1041_17 {
		t.Errorf("у день купівлі %d, чекали 104117", got)
	}
	// 1041,17 × (1078,40/1041,17)^(30/90).
	if got := price("2027-01-23"); got < 1053_00 || got > 1054_00 {
		t.Errorf("через місяць %d, чекали близько 105344", got)
	}
}

// З купоном ціна падає: ці гроші вже прийшли. А доки не прийшли — лишаються
// в ціні, навіть у сам день виплати.
func TestBuybackPriceDropsWithCoupon(t *testing.T) {
	lot := buybackLot("2026-08-24", 1065_00)
	before := BuybackPrice(lot, buybackPays(), arrivedBy("2026-09-23"), "2026-09-23")("2026-09-23")
	after := BuybackPrice(lot, buybackPays(), arrivedBy("2026-09-24"), "2026-09-24")("2026-09-24")
	if d := before - after; d < 77_00 || d > 78_40 {
		t.Errorf("ціна впала на %d, чекали майже купон 7840 (%d → %d)", d, before, after)
	}
}

// Ціна брокера важить від свого дня, до нього — своя купівля.
func TestBuybackPriceFollowsBrokerQuote(t *testing.T) {
	lot := buybackLot("2026-12-24", 1041_17)
	lot.Quotes = []PriceMark{{Date: "2027-01-10", Minor: 1040_00}}
	price := BuybackPrice(lot, buybackPays(), arrivedBy("2027-01-20"), "2027-01-20")
	if got := price("2027-01-10"); got != 1040_00 {
		t.Errorf("у день ціни брокера %d, чекали 104000", got)
	}
	if got := price("2027-01-09"); got <= 1041_17 {
		t.Errorf("за день до неї %d — мала ще рости від купівлі", got)
	}
	if got := price("2027-01-20"); got <= 1040_00 {
		t.Errorf("після неї %d — мала рости від неї", got)
	}
}

// Без графіка виплат лишається сама ціна — і так само, коли в графіку є купони,
// а погашення немає: інакше папір коштував би стільки, скільки лишилось купонів.
func TestBuybackPriceWithoutSchedule(t *testing.T) {
	coupons := buybackPays()[:2]
	for _, c := range []struct {
		what string
		pays []Payment
		on   Date
	}{
		{"без графіка", nil, "2026-09-10"},
		{"самі купони, до купона", coupons, "2026-09-10"},
		{"самі купони, після купона", coupons, "2027-01-20"},
		{"самі купони, після останнього", coupons, "2027-04-01"},
	} {
		lot := buybackLot("2026-08-24", 1041_17)
		if got := BuybackPrice(lot, c.pays, arrivedBy(c.on), c.on)(c.on); got != 1041_17 {
			t.Errorf("%s: %d, чекали 104117", c.what, got)
		}
		lot.Quotes = []PriceMark{{Date: "2026-09-01", Minor: 1035_00}}
		if got := BuybackPrice(lot, c.pays, arrivedBy(c.on), c.on)(c.on); got != 1035_00 {
			t.Errorf("%s, з ціною брокера: %d, чекали 103500", c.what, got)
		}
	}
}
