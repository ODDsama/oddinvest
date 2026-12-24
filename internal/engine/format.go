// Гроші в JSON і довідкові підписи — спільні для розрахунку й обробників.
//
// Жили в api/httputil.go та handlers_*.go, але їх читає й розрахунок
// (MoneyJSON — у поле рядків розкладки й маршруту, plural — у пояснення
// задач), а розрахунок не має тягнути за собою HTTP-шар.

package engine

import (
	"fmt"
	"math/big"
	"strings"

	"github.com/ODDsama/oddinvest/internal/domain"
	money "github.com/Rhymond/go-money"
)

type MoneyJSON struct {
	Amount   string `json:"amount"` // десятковий рядок "995.00"
	Currency string `json:"currency"`
}

func ToMoneyJSON(m *money.Money) MoneyJSON {
	if m == nil {
		return MoneyJSON{Amount: "0", Currency: money.UAH}
	}
	minor := m.Amount()
	sign := ""
	if minor < 0 {
		sign, minor = "-", -minor
	}
	return MoneyJSON{
		Amount:   fmt.Sprintf("%s%d.%02d", sign, minor/100, minor%100),
		Currency: m.Currency().Code,
	}
}

func ParseMoney(amount, currency string) (*money.Money, error) {
	minor, err := domain.ParseDecimalToMinor(amount, currency)
	if err != nil {
		return nil, err
	}
	return money.New(minor, currency), nil
}

// UnitMoneyJSON — ціна ОДНОГО паперу. В ОЗДП вона зберігається за тисячу
// (domain/external.go), тож на папір виходить до пʼяти знаків після коми.
func UnitMoneyJSON(m *money.Money, isin string) MoneyJSON {
	if m == nil || domain.BondUnit(isin) == 1 {
		return ToMoneyJSON(m)
	}
	whole := new(big.Rat).SetFrac64(m.Amount(), 100*domain.BondUnit(isin)).FloatString(5)
	for strings.HasSuffix(whole, "0") && len(whole)-strings.IndexByte(whole, '.') > 3 {
		whole = whole[:len(whole)-1]
	}
	return MoneyJSON{Amount: whole, Currency: m.Currency().Code}
}

// ParseUnitPrice — зворотне: ціна одного паперу в те, що зберігається.
func ParseUnitPrice(amount, currency, isin string) (*money.Money, error) {
	if domain.BondUnit(isin) == 1 {
		return ParseMoney(amount, currency)
	}
	cur := money.GetCurrency(currency)
	if cur == nil {
		return nil, fmt.Errorf("невідома валюта %q", currency)
	}
	minor, err := domain.ParseDecimalToScale(amount, cur.Fraction+3) // ×domain.ExternalUnit
	if err != nil {
		return nil, err
	}
	return money.New(minor, currency), nil
}

// plural — українське відмінювання для довідкових підписів.
func Plural(n int, one, few, many string) string {
	d, h := n%10, n%100
	switch {
	case d == 1 && h != 11:
		return one
	case d >= 2 && d <= 4 && (h < 10 || h >= 20):
		return few
	default:
		return many
	}
}
