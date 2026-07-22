package domain

import "testing"

// Історія Inzhur REIT із реальної виписки, зведена до суті: конвертація
// закритих фондів принесла 1943 сертифікати по 10.00, докупівля 38 по
// 10.10, потім усе продано, потім набрано заново.
func reitOps() []FundOp {
	return []FundOp{
		{Date: "2025-09-04", Fund: "Inzhur REIT", Kind: FundBuy, Qty: 1943, Amount: 1943000, Currency: "UAH"},
		{Date: "2025-09-10", Fund: "Inzhur REIT", Kind: FundBuy, Qty: 38, Amount: 38380, Currency: "UAH"},
		{Date: "2025-10-02", Fund: "Inzhur REIT", Kind: FundDividend, Amount: 16540, Tax: 2316, Currency: "UAH"},
		{Date: "2025-11-05", Fund: "Inzhur REIT", Kind: FundSell, Qty: 1981, Amount: 1999540, Tax: 4177, Currency: "UAH"},
		{Date: "2026-06-04", Fund: "Inzhur REIT", Kind: FundBuy, Qty: 13, Amount: 14274, Currency: "UAH"},
		{Date: "2026-06-05", Fund: "Inzhur REIT", Kind: FundBuy, Qty: 92, Amount: 101016, Currency: "UAH"},
		{Date: "2026-06-19", Fund: "Inzhur REIT", Kind: FundBuy, Qty: 67, Amount: 74422, Currency: "UAH"},
		{Date: "2026-07-01", Fund: "Inzhur REIT", Kind: FundBuy, Qty: 86, Amount: 95593, Currency: "UAH"},
		{Date: "2026-07-10", Fund: "Inzhur REIT", Kind: FundDividend, Amount: 1662, Tax: 233, Currency: "UAH"},
		{Date: "2026-07-16", Fund: "Inzhur REIT", Kind: FundBuy, Qty: 63, Amount: 70184, Currency: "UAH"},
		{Date: "2026-07-20", Fund: "Inzhur REIT", Kind: FundSell, Qty: 64, Amount: 70960, Tax: 158, Currency: "UAH"},
		{Date: "2026-07-21", Fund: "Inzhur REIT", Kind: FundBuy, Qty: 10, Amount: 11112, Currency: "UAH"},
	}
}

func TestFundPositionsFromRealHistory(t *testing.T) {
	p := FundPositions(reitOps())["Inzhur REIT"]
	if p == nil {
		t.Fatal("позиція не зібралась")
	}
	// 1943+38−1981+13+92+67+86+63−64+10
	if p.Qty != 267 {
		t.Errorf("залишок мав бути 267 сертифікатів, маємо %d", p.Qty)
	}
	// остання операція — купівля 10 за 111.12 -> 11.1120 ₴/серт.
	// Ціна в сотих мінорної одиниці, тож 11.1120 ₴ = 111120.
	if p.LastPrice != 111120 {
		t.Errorf("остання ціна мала бути 11.1120 ₴ (111120), маємо %d", p.LastPrice)
	}
	if p.LastPriceDate != "2026-07-21" {
		t.Errorf("дата останньої ціни: %s", p.LastPriceDate)
	}
	// 267 × 11.11 ≈ 2966 ₴
	if v := p.MarketValue(); v < 295000 || v > 298000 {
		t.Errorf("вартість позиції ≈2967 ₴, маємо %.2f", float64(v)/100)
	}
	if p.DividendsGross != 18202 || p.DividendsTax != 2549 {
		t.Errorf("дивіденди: брутто %d, податок %d", p.DividendsGross, p.DividendsTax)
	}
}

// Продаж має зменшувати собівартість пропорційно, а не обнуляти її й не
// лишати недоторканою: інакше після часткового продажу залишок виглядав
// би або безкоштовним, або дорожчим за сплачене.
func TestFundSellReducesCostProportionally(t *testing.T) {
	ops := []FundOp{
		{Date: "2026-01-01", Fund: "F", Kind: FundBuy, Qty: 100, Amount: 100000, Currency: "UAH"},
		{Date: "2026-02-01", Fund: "F", Kind: FundSell, Qty: 40, Amount: 48000, Currency: "UAH"},
	}
	p := FundPositions(ops)["F"]
	if p.Qty != 60 {
		t.Errorf("залишок 60, маємо %d", p.Qty)
	}
	if p.CostBasis != 60000 {
		t.Errorf("собівартість залишку мала стати 600.00, маємо %.2f", float64(p.CostBasis)/100)
	}
	// продано за 480 те, що коштувало 400 -> результат +80
	if p.Realized != 8000 {
		t.Errorf("реалізований результат +80.00, маємо %.2f", float64(p.Realized)/100)
	}
}

// Дохідність рахується ПІСЛЯ податку: дивіденд фонду оподатковується, на
// відміну від купона ОВДП, і порівнювати їх до податку означало б давати
// фонду фору, якої в нього немає.
func TestDividendYieldIsAfterTax(t *testing.T) {
	ops := []FundOp{
		{Date: "2026-01-01", Fund: "F", Kind: FundBuy, Qty: 1000, Amount: 1000000, Currency: "UAH"},
		{Date: "2026-04-01", Fund: "F", Kind: FundDividend, Amount: 50000, Tax: 7000, Currency: "UAH"},
		{Date: "2026-07-01", Fund: "F", Kind: FundDividend, Amount: 50000, Tax: 7000, Currency: "UAH"},
	}
	p := FundPositions(ops)["F"]
	y, ok := DividendYieldNet(ops, p, "2026-07-22")
	if !ok {
		t.Fatal("дохідність не порахувалась")
	}
	// (1000−140) чистими на 10 000 вкладених = 8.6%
	if y < 8.5 || y > 8.7 {
		t.Errorf("чиста дохідність ≈8.6%%, маємо %.2f%%", y)
	}
	// старі дивіденди поза вікном 365 днів не мають рахуватись
	old := append([]FundOp{{Date: "2024-01-01", Fund: "F", Kind: FundDividend,
		Amount: 900000, Tax: 0, Currency: "UAH"}}, ops...)
	if y2, _ := DividendYieldNet(old, FundPositions(old)["F"], "2026-07-22"); y2 != y {
		t.Errorf("дивіденд дворічної давнини потрапив у річну дохідність: %.2f vs %.2f", y2, y)
	}
}
