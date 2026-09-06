package domain

import (
	"fmt"
	"math"
	"testing"
)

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
	p := FundPositions(reitOps(), nil)["Inzhur REIT"]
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
	p := FundPositions(ops, nil)["F"]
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
	p := FundPositions(ops, nil)["F"]
	y, ok := DividendYieldNet(ops, p, "2026-07-22")
	if !ok {
		t.Fatal("дохідність не порахувалась")
	}
	// Остання виплата 430 чистими, ритм 91 день (квітень→липень), вартість
	// 10 000: 430 × 365/91 ÷ 10 000 ≈ 17.25% річних. До податку вийшло б
	// 20.06% — саме цю фору податок і забирає.
	if y < 17.0 || y > 17.5 {
		t.Errorf("чиста дохідність ≈17.25%%, маємо %.2f%%", y)
	}

	// старі дивіденди поза вікном 365 днів не чіпають ні суму, ні ритм
	old := append([]FundOp{{Date: "2024-01-01", Fund: "F", Kind: FundDividend,
		Amount: 900000, Tax: 0, Currency: "UAH"}}, ops...)
	if y2, _ := DividendYieldNet(old, FundPositions(old, nil)["F"], "2026-07-22"); y2 != y {
		t.Errorf("дивіденд дворічної давнини потрапив у річну дохідність: %.2f vs %.2f", y2, y)
	}
}

// Коротка історія більше не занижує дохідність: показник має міряти
// папір, а не те, скільки місяців він у тебе пролежав.
//
// Приклад із життя: після підчищення журналу в Inzhur REIT лишилась одна
// виплата, і стара формула («сума за 365 днів») дала 0.48% — не тому, що
// фонд погано платить, а тому, що інші одинадцять виплат просто ще не
// настали.
func TestDividendYieldDoesNotPunishShortHistory(t *testing.T) {
	// Той самий місячний фонд: 267 сертифікатів по 11.11, виплата 16.62
	// брутто / 2.33 податку.
	ops := []FundOp{
		{Date: "2026-06-04", Fund: "F", Kind: FundBuy, Qty: 267, Amount: 295700, Currency: "UAH"},
		{Date: "2026-07-10", Fund: "F", Kind: FundDividend, Amount: 1662, Tax: 233, Currency: "UAH"},
	}
	p := FundPositions(ops, nil)["F"]
	y, ok := DividendYieldNet(ops, p, "2026-07-22")
	if !ok {
		t.Fatal("дохідність не порахувалась")
	}
	// 14.29 × 12 ≈ 171 на рік від 2957 вкладених ≈ 5.8%
	if y < 5.5 || y > 6.1 {
		t.Errorf("одна місячна виплата має давати ≈5.8%% річних, маємо %.2f%%", y)
	}

	// Дванадцять таких виплат за рік дають ту саму відповідь — показник
	// не залежить від довжини історії, лише від ритму й останньої суми.
	full := []FundOp{ops[0]}
	for m := 8; m <= 12; m++ {
		full = append(full, FundOp{Date: Date(fmt.Sprintf("2025-%02d-10", m)), Fund: "F",
			Kind: FundDividend, Amount: 1662, Tax: 233, Currency: "UAH"})
	}
	for m := 1; m <= 7; m++ {
		full = append(full, FundOp{Date: Date(fmt.Sprintf("2026-%02d-10", m)), Fund: "F",
			Kind: FundDividend, Amount: 1662, Tax: 233, Currency: "UAH"})
	}
	yFull, _ := DividendYieldNet(full, FundPositions(full, nil)["F"], "2026-07-22")
	if math.Abs(yFull-y) > 0.6 {
		t.Errorf("рік історії дав %.2f%%, а один місяць %.2f%% — показник залежить від довжини історії", yFull, y)
	}
}

// Продано більше, ніж куплено — це не «позиція 0», а неповний журнал, і
// сказати про це має сам домен.
//
// Приклад узятий з життя: у Inzhur REIT виявилось продано 2045 сертифікатів
// проти 369 куплених — решта надійшла обміном, якого імпорт не переніс.
// Застосунок показував правдоподібні 267 і мовчав, тож майже дві тисячі
// сертифікатів «нізвідки» ніхто не помітив.
func TestSellingMoreThanBoughtIsReported(t *testing.T) {
	ops := []FundOp{
		{Date: "2026-01-01", Fund: "F", Kind: FundBuy, Qty: 38, Amount: 38380, Currency: "UAH"},
		{Date: "2026-02-01", Fund: "F", Kind: FundSell, Qty: 1981, Amount: 1999540, Currency: "UAH"},
		{Date: "2026-03-01", Fund: "F", Kind: FundBuy, Qty: 267, Amount: 295700, Currency: "UAH"},
	}
	p := FundPositions(ops, nil)["F"]
	if p.Qty != 267 {
		t.Errorf("залишок %d, хочемо 267", p.Qty)
	}
	if p.Short != 1943 {
		t.Errorf("нестача %d сертифікатів, хочемо 1943 (1981 продано проти 38 куплених)", p.Short)
	}
	if !p.Inconsistent() {
		t.Error("позиція з нестачею має вважатись суперечливою")
	}

	// Повний журнал не має нічого повідомляти.
	ok := []FundOp{
		{Date: "2026-01-01", Fund: "F", Kind: FundBuy, Qty: 100, Amount: 100000, Currency: "UAH"},
		{Date: "2026-02-01", Fund: "F", Kind: FundSell, Qty: 40, Amount: 44000, Currency: "UAH"},
	}
	if q := FundPositions(ok, nil)["F"]; q.Short != 0 || q.Inconsistent() {
		t.Errorf("повний журнал позначено як суперечливий: Short=%d", q.Short)
	}
}

// TestNetOfTaxTakesTaxWhenItIsActuallyTaken — податок береться тоді, коли
// його справді беруть, і це дає різні числа.
//
// Безстроковий фонд платить виплатами, і кожна оподатковується одразу:
// ставка просто меншає на податок. Строковий накопичує дохід усередині й
// платить один раз у кінці — тоді податок б'є по СУМАРНОМУ приросту.
// Оподаткувати щороку було б неправильно: держава не бере податок із
// паперу, якого ти не продавав.
func TestNetOfTaxTakesTaxWhenItIsActuallyTaken(t *testing.T) {
	// Безстроковий: 20% під 14% податку — просто 17.2%.
	if got := NetOfTax(20, 14, 0); math.Abs(got-17.2) > 0.01 {
		t.Errorf("безстроковий: %v, очікували 17.2", got)
	}
	// Строковий на три роки: 20.51% це ×1.75, приріст 0.75, після 14%
	// лишається 0.645 → ×1.645 → 18.05% річних.
	got := NetOfTax(20.51, 14, 3)
	if math.Abs(got-18.05) > 0.02 {
		t.Errorf("строковий на 3 роки: %v, очікували ≈18.05", got)
	}
	// І він мусить бути ВИЩИМ за щорічне оподаткування тієї самої
	// ставки — саме тому строк і враховується.
	if yearly := NetOfTax(20.51, 14, 0); got <= yearly {
		t.Errorf("податок у кінці строку (%v) не може бути гіршим за щорічний (%v)", got, yearly)
	}
	// Без податку ставка не чіпається взагалі.
	if got := NetOfTax(20.51, 0, 3); got != 20.51 {
		t.Errorf("без податку ставка мала лишитись 20.51, маємо %v", got)
	}
}

// Бойова регресія: FIFO відтворює УТРИМАНЕ, середньозважена — ні.
//
// Обидва продажі взято з виписки Inzhur разом із податком, який брокер
// справді зняв. Це і є перевірка конвенції: ставка мусить вийти 23%, а
// не 189%, і не тому, що ми її десь зашили.
func TestFundSalesFIFOMatchesWithheldTax(t *testing.T) {
	got := FundSales(reitOps())
	if len(got) != 2 {
		t.Fatalf("очікували два продажі, маємо %d: %+v", len(got), got)
	}

	full := got[0] // 05.11.2025, повна ліквідація
	if full.Gain != 18160 {
		t.Errorf("прибуток ліквідації = %d, хочемо 18160", full.Gain)
	}
	part := got[1] // 20.07.2026, частковий продаж — саме тут конвенції розходяться
	if part.Gain != 688 {
		t.Errorf("прибуток часткового продажу = %d, хочемо 688 (середньозважена дала б 84)", part.Gain)
	}

	for _, sale := range got {
		if sale.Gain <= 0 {
			t.Fatalf("%s: прибуток мав бути додатним, маємо %d", sale.Date, sale.Gain)
		}
		rate := float64(sale.Tax) / float64(sale.Gain) * 100
		if math.Abs(rate-23) > 0.1 {
			t.Errorf("%s: ставка %.2f%% при прибутку %d і податку %d — мала вийти 23%%",
				sale.Date, rate, sale.Gain, sale.Tax)
		}
	}
}

// Конвертація між фондами — не продаж: виходу з інструмента немає, і
// податку з неї Inzhur не тримає. Партії при цьому списуються, бо
// сертифікати справді пішли, — і це видно на наступному, СПРАВЖНЬОМУ
// продажі, який бере собівартість уже наступної партії.
func TestFundSalesIgnoresPairedOps(t *testing.T) {
	ops := []FundOp{
		{Date: "2025-01-10", Fund: "Ocean", Kind: FundBuy, Qty: 100, Amount: 100000, Currency: "UAH"},
		{Date: "2025-02-10", Fund: "Ocean", Kind: FundBuy, Qty: 100, Amount: 120000, Currency: "UAH"},
		{Date: "2025-03-10", Fund: "Ocean", Kind: FundSell, Qty: 100, Amount: 110000, PairID: 7, Currency: "UAH"},
		{Date: "2025-04-10", Fund: "Ocean", Kind: FundSell, Qty: 100, Amount: 130000, Tax: 2300, Currency: "UAH"},
	}
	got := FundSales(ops)
	if len(got) != 1 {
		t.Fatalf("парний продаж не мав стати податковою подією: %+v", got)
	}
	// Перша партія пішла в конвертацію, тож справжній продаж рахується від
	// ДРУГОЇ: 130000 - 120000. Якби конвертація не списала партію, вийшло б
	// 30000 і податок виглядав би вдвічі легшим.
	if got[0].Gain != 10000 {
		t.Errorf("прибуток = %d, хочемо 10000", got[0].Gain)
	}
}

// Та сама пара очима позиції: сертифікати перейшли, результату немає.
// Без цього вересень 2025-го отримав би 291,60 грн прибутку, якого не було.
func TestFundPositionsPairedSellHasNoRealized(t *testing.T) {
	ops := []FundOp{
		{Date: "2025-01-10", Fund: "Житній", Kind: FundBuy, Qty: 7, Amount: 704850, Currency: "UAH"},
		{Date: "2025-09-03", Fund: "Житній", Kind: FundSell, Qty: 7, Amount: 715230, PairID: 42, Currency: "UAH"},
	}
	p := FundPositions(ops, nil)["Житній"]
	if p == nil {
		t.Fatal("позиції немає")
	}
	if p.Qty != 0 {
		t.Errorf("сертифікатів лишилось %d, а конвертація забирає весь фонд", p.Qty)
	}
	if p.Realized != 0 {
		t.Errorf("результат = %d, а переказ між фондами результату не дає", p.Realized)
	}
	if p.Short != 0 {
		t.Errorf("розбіжність %d там, де журнал повний", p.Short)
	}
}

// Дзеркало до попереднього: без пари той самий продаж результат дає.
// Тест стоїть поруч, щоб було видно, що нуль вище — рішення, а не поломка.
func TestFundPositionsUnpairedSellStillRealizes(t *testing.T) {
	ops := []FundOp{
		{Date: "2025-01-10", Fund: "Житній", Kind: FundBuy, Qty: 7, Amount: 704850, Currency: "UAH"},
		{Date: "2025-09-03", Fund: "Житній", Kind: FundSell, Qty: 7, Amount: 715230, Currency: "UAH"},
	}
	p := FundPositions(ops, nil)["Житній"]
	if p.Realized != 10380 {
		t.Errorf("результат = %d, хочемо 10380", p.Realized)
	}
}

// KeepPrice — гіпотетична купівля НЕ переоцінює те, що вже лежить.
//
// Доти stepPosition ставив ціну на кожній купівлі, а MarketValue множить
// її на ВЕСЬ залишок, тож рядок плану на кілька сертифікатів переоцінював
// цілий пакет. Кількість і собівартість при цьому рухатись мусять: гроші
// справді сплачено.
func TestKeepPriceBuyLeavesPriceOfHeldPosition(t *testing.T) {
	ops := []FundOp{
		{Date: "2026-08-01", Fund: "F", Kind: FundBuy, Qty: 100, Amount: 100000, Currency: "UAH"},
		{Date: "2026-09-06", Fund: "F", Kind: FundBuy, Qty: 3, Amount: 3468,
			Currency: "UAH", KeepPrice: true},
	}
	p := FundPositions(ops, nil)["F"]
	if p.LastPrice != 100000 || p.LastPriceDate != "2026-08-01" {
		t.Errorf("гіпотеза переоцінила пакет: %d від %s (мало лишитись 100000 від 2026-08-01)",
			p.LastPrice, p.LastPriceDate)
	}
	if p.Qty != 103 {
		t.Errorf("сертифікати мали додатись: %d замість 103", p.Qty)
	}
	if p.CostBasis != 103468 {
		t.Errorf("собівартість мала вирости на сплачене: %d замість 103468", p.CostBasis)
	}
	// І головне число: 103 сертифікати по 10.00, а не по 11.56.
	if p.MarketValue() != 103000 {
		t.Errorf("вартість мала бути 103000, маємо %d", p.MarketValue())
	}
}

// А фонд, якого в портфелі ЩЕ НЕМАЄ, ціну отримати мусить — інакше
// LastPrice лишиться нулем, MarketValue дасть нуль, і капітал просяде на
// всю покупку. Це той бік, який забороняє наївне «ніколи не ставити».
func TestKeepPriceBuyOfUnheldFundStillSetsPrice(t *testing.T) {
	ops := []FundOp{
		{Date: "2026-09-06", Fund: "F", Kind: FundBuy, Qty: 3, Amount: 3468,
			Currency: "UAH", KeepPrice: true},
	}
	p := FundPositions(ops, nil)["F"]
	if p.LastPrice != 115600 || p.LastPriceDate != "2026-09-06" {
		t.Errorf("першій покупці ціна потрібна: %d від %s", p.LastPrice, p.LastPriceDate)
	}
	if p.MarketValue() != 3468 {
		t.Errorf("вартість мала дорівнювати сплаченому (3468), маємо %d", p.MarketValue())
	}
}

// Позиція може ІСНУВАТИ ще до першої купівлі — з самих дивідендів. Ціни
// в неї немає, тож покупка мусить її принести, інакше MarketValue дасть
// нуль на вже сплачені сертифікати.
//
// Тут же видно, чому сторож питає про ЗАЛИШОК, а не про ціну: залишку
// немає, ціни немає, і покупка мусить принести обидва.
func TestKeepPriceBuyIntoDividendOnlyPositionSetsPrice(t *testing.T) {
	ops := []FundOp{
		{Date: "2026-08-01", Fund: "F", Kind: FundDividend, Amount: 500, Currency: "UAH"},
		{Date: "2026-09-06", Fund: "F", Kind: FundBuy, Qty: 3, Amount: 3468,
			Currency: "UAH", KeepPrice: true},
	}
	p := FundPositions(ops, nil)["F"]
	if p.LastPrice != 115600 {
		t.Errorf("ціни не було — покупка мала її принести, маємо %d", p.LastPrice)
	}
}
