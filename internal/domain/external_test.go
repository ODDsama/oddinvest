package domain

import (
	"testing"

	money "github.com/Rhymond/go-money"
)

const xs = "XS2895055981"

// Частки цента не губляться: 0,0225 $ × 350 = 7,875 → 7,88, а не 7,00.
func TestMoneyForQtyExternalKeepsSubCents(t *testing.T) {
	per := money.New(2250, money.USD) // 22,50 $ на тисячу
	if got := MoneyForQty(per, 350, xs).Amount(); got != 788 {
		t.Errorf("ОЗДП: %d, чекали 788", got)
	}
	if got := MoneyForQty(per, 350, "UA4000227748").Amount(); got != 2250*350 {
		t.Errorf("ОВДП мала лишитись множенням: %d", got)
	}
}

// Ціна зберігається чистою: брудну з накопиченим купоном капітал порахував
// би двічі. Раніше за першу ціну діє перша, далі — остання відома.
func TestWorthUsesLastCleanMark(t *testing.T) {
	pays := []Payment{
		{ISIN: xs, PayDate: "2027-02-01", Type: PayCoupon, PerBond: money.New(2250, money.USD)},
		{ISIN: xs, PayDate: "2027-08-01", Type: PayCoupon, PerBond: money.New(2250, money.USD)},
	}
	b := Bond{ISIN: xs, Nominal: money.New(100000, money.USD), Maturity: "2029-02-01"}
	if b.Worth("2027-05-01") != 100000 {
		t.Error("без цін папір коштує номінал")
	}
	b.Marks = CleanMarks(xs, []PriceMark{
		{Date: "2027-02-01", Minor: 70000, Bought: true},
		{Date: "2027-05-02", Minor: 81125},
	}, pays)
	for on, want := range map[Date]int64{"2027-01-01": 70000, "2027-03-01": 70000, "2027-05-02": 80006} {
		if got := b.Worth(on); got != want {
			t.Errorf("%s: %d, чекали %d", on, got, want)
		}
	}
	if got := b.NominalOn(pays, "2027-03-01"); got != 70000 {
		t.Errorf("NominalOn: %d", got)
	}
}
