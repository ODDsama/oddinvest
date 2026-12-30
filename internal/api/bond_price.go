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
	// Гривнева ціна без курсу (26,10 «долара» за папір на 1 $) завищила б
	// капітал у 45 разів, а курс до вже доларової ціни — занизила б. Межі
	// широкі навмисно: у 2022-му єврооблігації коштували й 17 % номіналу.
	if b != nil && cur != money.UAH {
		par := b.Nominal.Amount()
		if unit.Amount() > 2*par {
			return nil, nil, engine.BadRequestf("ціна більша за два номінали — якщо вона в гривні, впиши курс брокера")
		}
		if unit.Amount() < par/20 {
			return nil, nil, engine.BadRequestf("ціна менша за 5 %% номіналу — якщо вона вже у %s, курс не потрібен", cur)
		}
	}
	if strings.TrimSpace(extra) != "" {
		if sum, err = toBond(engine.ParseMoney(extra, in)); err != nil {
			return nil, nil, engine.BadRequestf("комісія чи накопичений купон: %v", err)
		}
	}
	return unit, sum, nil
}
