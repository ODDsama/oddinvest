// Ціна паперу з запиту — у валюті самого паперу.

package api

import (
	"context"
	"math/big"
	"strings"

	"github.com/ODDsama/oddinvest/internal/domain"
	"github.com/ODDsama/oddinvest/internal/engine"
	money "github.com/Rhymond/go-money"
)

// rateScale — чотири знаки курсу: стільки ж публікує НБУ.
const rateScale = 4

// bondPrice — ціна за штуку і сума поруч із нею (комісія чи НКД).
//
// Брокер продає доларовий папір за гривню і показує гривневу ціну. Лот
// при цьому мусить лишитись у валюті паперу: виплати й погашення йдуть у
// ній, і гривнева ціна проти доларового номіналу давала дохідність −35 %.
// Тож rate — курс брокера, і з ним обидва числа приходять у гривні.
//
// Ділимо на курс БРОКЕРА, а не НБУ: саме за ним списано гроші, і саме з
// ним дохідність збігається з його екраном.
func (s *Server) bondPrice(ctx context.Context, isin, cur, rate, price, extra string) (unit, sum *money.Money, err error) {
	b, err := s.st.GetBond(ctx, isin)
	if err != nil {
		return nil, nil, err
	}
	cur = strings.ToUpper(strings.TrimSpace(cur))
	switch {
	case b == nil && cur == "":
		return nil, nil, engine.BadRequestf("%s немає в довіднику — перевір цифри або вибери валюту", isin)
	case b == nil:
	case cur == "":
		cur = b.Nominal.Currency().Code
	case cur != b.Nominal.Currency().Code:
		return nil, nil, engine.BadRequestf("%s випущений у %s, а ціна вказана в %s: постав валюту %s, а для гривневої ціни впиши курс брокера",
			isin, b.Nominal.Currency().Code, cur, b.Nominal.Currency().Code)
	}

	rateMinor, in := int64(0), cur
	if strings.TrimSpace(rate) != "" {
		if cur == money.UAH {
			return nil, nil, engine.BadRequestf("папір гривневий — курс не потрібен")
		}
		if rateMinor, err = domain.ParseDecimalToScale(rate, rateScale); err != nil {
			return nil, nil, engine.BadRequestf("курс: %v", err)
		}
		if rateMinor <= 0 {
			return nil, nil, engine.BadRequestf("курс має бути більшим за нуль")
		}
		in = money.UAH
	}
	toBond := func(m *money.Money, perr error) (*money.Money, error) {
		if perr != nil || rateMinor == 0 {
			return m, perr
		}
		r := new(big.Rat).SetFrac(
			new(big.Int).Mul(big.NewInt(m.Amount()), big.NewInt(10_000)), big.NewInt(rateMinor))
		minor, perr := domain.RatToInt64HalfEven(r)
		return money.New(minor, cur), perr
	}

	if unit, err = toBond(engine.ParseUnitPrice(price, in, isin)); err != nil {
		return nil, nil, engine.BadRequestf("ціна: %v", err)
	}
	if err = bondPriceFits(b, unit); err != nil {
		return nil, nil, err
	}
	if strings.TrimSpace(extra) != "" {
		if sum, err = toBond(engine.ParseMoney(extra, in)); err != nil {
			return nil, nil, engine.BadRequestf("комісія чи накопичений купон: %v", err)
		}
	}
	return unit, sum, nil
}

// bondPriceFits — ціна, якої в паперу не буває. b == nil — номіналу не знаємо.
//
// Гривнева ціна без курсу (26,10 «долара» за папір на 1 $) завищила б капітал у
// 45 разів, а зайвий нуль — удесятеро. Межі широкі навмисно: у 2022-му
// єврооблігації коштували й 17 % номіналу.
func bondPriceFits(b *domain.Bond, unit *money.Money) error {
	if !unit.IsPositive() {
		return engine.BadRequestf("ціна має бути більшою за нуль")
	}
	if b == nil {
		return nil
	}
	par, cur := b.Nominal.Amount(), b.Nominal.Currency().Code
	high, low := unit.Amount() > 2*par, unit.Amount() < par/20
	switch {
	case !high && !low:
		return nil
	case cur == money.UAH:
		return engine.BadRequestf("ціна %s за папір із номіналом %s — перевір нулі",
			engine.MoneyText(unit), engine.MoneyText(b.Nominal))
	case high:
		return engine.BadRequestf("ціна більша за два номінали — якщо вона в гривні, впиши курс брокера")
	default:
		return engine.BadRequestf("ціна менша за 5 %% номіналу — якщо вона вже у %s, курс не потрібен", cur)
	}
}

// bondPriceDoubts — ОВДП торгуються біля номіналу, тож ціна далі ніж на 30 % від
// нього — майже завжди одрука. Про ОЗДП не питаємо: для них і 17 % бувало ціною.
func bondPriceDoubts(b *domain.Bond, unit *money.Money) doubts {
	if b == nil || domain.IsExternal(b.ISIN) {
		return nil
	}
	if got, par := unit.Amount(), b.Nominal.Amount(); got*10 >= par*7 && got*10 <= par*13 {
		return nil
	}
	return doubts{"Ціна " + engine.MoneyText(unit) + " далека від номіналу " + engine.MoneyText(b.Nominal) + " — перевір."}
}
