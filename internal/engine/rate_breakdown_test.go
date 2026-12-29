package engine

import (
	"math"
	"testing"

	"github.com/ODDsama/oddinvest/internal/domain"
	"github.com/ODDsama/oddinvest/internal/state"
	money "github.com/Rhymond/go-money"
)

// TestBreakdownRealFXMatchesRealPct — головна перевірка всієї серії:
// розклад НІЧОГО не перерахував. RealFXPct мусить бути тим самим числом,
// яке застосунок показував як реальну дохідність, до останнього знака.
func TestBreakdownRealFXMatchesRealPct(t *testing.T) {
	rc := rateContext{deval: 6.1}
	cases := []struct {
		net float64
		cur string
	}{
		{0.1655, money.UAH},
		{0.045, money.USD},
		{0.032, money.EUR},
		{-0.02, money.UAH},
	}
	for _, c := range cases {
		want := domain.Round2(RealYield(c.net, c.cur, rc.deval) * 100)
		got := rc.Breakdown(c.net, c.net, c.cur, "тест").RealFXPct
		if got != want {
			t.Fatalf("%s %v: розклад дав %v замість %v", c.cur, c.net, got, want)
		}
	}
}

// TestBreakdownStepsAddUp — розклад читають очима зверху вниз, і рядки
// мусять складатись: від ставки до податку через кожен крок до обох
// реальних. Крок, якого для цієї ставки не було, мовчить: під папером у
// доларах доти стояло «Знецінення −5,19 п.п.», хоча нічого не віднято.
func TestBreakdownStepsAddUp(t *testing.T) {
	deposit := func(cur string, rateBP int64, payout domain.DepositPayout, to domain.Date) domain.Deposit {
		return domain.Deposit{Currency: cur, Principal: 10_000_00, RateBP: rateBP, TaxBP: 2300,
			OpenDate: "2026-01-10", MaturityDate: to, Payout: payout}
	}
	type rater func(rateContext) *state.RateBreakdown
	plain := func(gross, net float64, cur string) rater {
		return func(rc rateContext) *state.RateBreakdown { return rc.Breakdown(gross, net, cur, "тест") }
	}
	dep := func(d domain.Deposit) rater {
		return func(rc rateContext) *state.RateBreakdown { return rc.DepositBreakdown(d, "тест") }
	}
	for name, rate := range map[string]rater{
		"гривневий папір":            plain(0.16787, 0.16787, money.UAH),
		"доларовий папір":            plain(0.2003, 0.2003, money.USD),
		"гривневий папір у збитку":   plain(-0.02, -0.02, money.UAH),
		"фонд із податком":           plain(0.2051, 0.17967, money.UAH),
		"НПФ":                        plain(0.15673, 0.15673, money.UAH),
		"новий вклад у євро":         plain(0.007, 0.00539, money.EUR),
		"гривневий вклад, щомісяця":  dep(deposit(money.UAH, 1550, domain.PayoutMonthly, "2027-01-10")),
		"доларовий вклад, у кінці":   dep(deposit(money.USD, 200, domain.PayoutEnd, "2027-01-10")),
		"вклад на три роки, у кінці": dep(deposit(money.UAH, 1600, domain.PayoutEnd, "2029-01-10")),
	} {
		// Без ряду ІСЦ — це й доларова звітність: другої лінійки там немає.
		for _, rc := range []rateContext{{deval: 5.19}, {deval: 5.19, cpi: 8.4, cpiOK: true}} {
			b := rate(rc)
			same := func(what string, got, want float64) {
				t.Helper()
				if math.Abs(got-want) > 0.001 {
					t.Errorf("%s, ІСЦ %v: %s — кроки дають %.2f, а показано %.2f", name, rc.cpiOK, what, got, want)
				}
			}
			same("номінальна", b.GrossPct-b.TaxPct+b.CompoundPP, b.NetPct)
			inUAH := b.NetPct
			if b.Currency == money.UAH {
				same("реальна проти долара", b.NetPct+b.DevaluationPP, b.RealFXPct)
				if b.DevaluationPP == 0 || b.DevaluationPct != rc.deval {
					t.Errorf("%s: знецінення зникло з ланцюжка: %+v", name, b)
				}
			} else {
				same("реальна проти долара", b.NetPct, b.RealFXPct)
				inUAH += b.DevaluationPP
			}
			if rc.cpiOK {
				same("реальна проти цін", inUAH+b.InflationPP, *b.RealCPIPct)
			} else if b.Currency != money.UAH && (b.DevaluationPct != 0 || b.DevaluationPP != 0) {
				t.Errorf("%s: у валютній ставці стоїть знецінення, якого не віднято: %+v", name, b)
			}
		}
	}
}

// TestDepositBreakdownKeepsTaxATax — номінальна вкладу ефективна: щомісячна
// виплата піднімає її над простою. Різницю, що лишалась, доти звали
// податком, і 23 % від 16 % виходили меншими за 3,68.
func TestDepositBreakdownKeepsTaxATax(t *testing.T) {
	b := rateContext{deval: 6.1}.DepositBreakdown(domain.Deposit{Currency: money.UAH,
		Principal: 10_000_00, RateBP: 1600, TaxBP: 2300, OpenDate: "2026-01-10",
		MaturityDate: "2027-01-10", Payout: domain.PayoutMonthly}, "ставка вкладу")
	if b.TaxPct != 3.68 {
		t.Errorf("податок %.2f п.п., а 23%% від 16%% — це 3,68", b.TaxPct)
	}
	if b.CompoundPP <= 0 {
		t.Errorf("щомісячна виплата мала додати до простої ставки, а дала %.2f", b.CompoundPP)
	}
}

// TestBreakdownNamesTaxWithoutRecomputingIt — податок сюди приходить уже
// відрахованим (domain.NetRate у вкладів, domain.NetOfTax у фондів, нуль
// в ОВДП). Розклад його лише НАЗИВАЄ; друге означення податку тут було б
// тим самим, від чого застерігає розбір у api/handlers_whatif.go.
func TestBreakdownNamesTaxWithoutRecomputingIt(t *testing.T) {
	rc := rateContext{deval: 6.1}

	dep := rc.Breakdown(0.16, 0.1232, money.UAH, "ставка вкладу") // 16% і 23% податку
	if dep.GrossPct != 16 || dep.NetPct != 12.32 {
		t.Fatalf("валова/чиста = %v/%v", dep.GrossPct, dep.NetPct)
	}
	if math.Abs(dep.TaxPct-3.68) > 0.01 {
		t.Fatalf("податок = %v в.п., хочемо 3.68", dep.TaxPct)
	}

	// ОВДП: податку немає взагалі, і рядок про нього не малюється.
	bond := rc.Breakdown(0.1712, 0.1712, money.UAH, "до погашення")
	if bond.TaxPct != 0 {
		t.Fatalf("в ОВДП зʼявився податок %v", bond.TaxPct)
	}
}

// TestBreakdownSilentWithoutCPI — ряду цін може ще не бути (перший
// запуск, обірваний бекфіл). Тоді друга лінійка МОВЧИТЬ, а не показує
// нуль: нуль читався б як «інфляції немає».
func TestBreakdownSilentWithoutCPI(t *testing.T) {
	b := rateContext{deval: 6.1}.Breakdown(0.16, 0.16, money.UAH, "тест")
	if b.InflationPct != nil || b.RealCPIPct != nil {
		t.Fatalf("без ряду ІСЦ зʼявились числа: %v / %v", b.InflationPct, b.RealCPIPct)
	}
	if b.RealFXPct == 0 {
		t.Fatal("перша лінійка мусить лишатись")
	}
}

// TestBreakdownCPIConvertsForeignBeforeDeflating — саме тут ІСЦ і робить
// те, заради чого заводився.
//
// RealYield для валюти повертає ставку НЕТОРКАНОЮ: у моделі зашито, що
// долар купівельну спроможність тримає. Друга лінійка це припущення не
// повторює — вона переводить валютну ставку в гривневі терміни
// знеціненням (гроші прийдуть у долар, витрачати їх тут) і лише тоді
// дефлює цінами.
func TestBreakdownCPIConvertsForeignBeforeDeflating(t *testing.T) {
	rc := rateContext{deval: 6.1, cpi: 8.4, cpiOK: true}

	usd := rc.Breakdown(0.045, 0.045, money.USD, "до погашення")
	if usd.RealFXPct != 4.5 {
		t.Fatalf("перша лінійка зрушила: %v", usd.RealFXPct)
	}
	if usd.RealCPIPct == nil {
		t.Fatal("друга лінійка мовчить при наявному ряді")
	}
	// (1.045 × 1.061) / 1.084 − 1 = 2.28%
	if math.Abs(*usd.RealCPIPct-2.28) > 0.02 {
		t.Fatalf("проти цін = %v%%, хочемо ≈2.28%%", *usd.RealCPIPct)
	}

	// Для гривні кроку конвертації немає — лише інший дефлятор.
	uah := rc.Breakdown(0.16, 0.16, money.UAH, "ставка вкладу")
	want := domain.Round2(((1+0.16)/(1+8.4/100) - 1) * 100)
	if *uah.RealCPIPct != want {
		t.Fatalf("гривня проти цін = %v, хочемо %v", *uah.RealCPIPct, want)
	}
	// Дві лінійки НЕ складаються: кожна відраховує своє, і жодна не є
	// поправкою до іншої.
	if *uah.RealCPIPct == uah.RealFXPct {
		t.Fatal("обидві лінійки дали те саме число — дефлятор не змінився")
	}
}
