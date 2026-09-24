package imports

import "testing"

// Рядки взято з реальної виписки Inzhur, включно з нерозривними пробілами
// в «1 981» і з тим, що податок стоїть окремим рядком після своєї події.
func statement() [][]string {
	return [][]string{
		{"Дата", "Тип операції", "Вид цінного паперу", "Дебет", "Кредит"},
		{"46224.6", "Купівля 10 сертифікатів", "Inzhur REIT", "", "111.12"},
		{"46223.4", "Купівля 1 облігації", "ОВДП UA4000237416", "", "1031.80"},
		{"46223.350012", "Сплата податку з продажу сертифікатів", "Inzhur REIT", "", "1.58"},
		{"46223.35", "Продаж 64 сертифікатів", "Inzhur REIT", "709.6"},
		{"46221.5", "Поповнення брокерського рахунку", "-", "300"},
		{"46213.00001157408", "Сплата податку", "Inzhur REIT", "", "2.33"},
		{"46213", "Нарахування дивідендів", "Inzhur REIT", "16.62"},
		{"45908.5", "Конвертація", "Inzhur REIT", "7152.30"},
		{"45900.5", "Виведення з брокерського рахунку", "-", "", "500"},
		{"45899.5", "Купівля 1 981 сертифікатів", "Inzhur REIT", "", "19995.40"},
	}
}

func find(t *testing.T, res Result, kind string) Row {
	t.Helper()
	for _, r := range res.Rows {
		if r.Kind == kind {
			return r
		}
	}
	t.Fatalf("не знайшов операцію %s", kind)
	return Row{}
}

func TestParseInzhur(t *testing.T) {
	res, err := ParseInzhur(statement())
	if err != nil {
		t.Fatal(err)
	}

	byQty := map[int64]Row{}
	for _, r := range res.Rows {
		if r.Kind == "fund_buy" {
			byQty[r.Qty] = r
		}
	}
	if b := byQty[10]; b.Date != "2026-07-21" || b.Amount != 11112 {
		t.Errorf("купівля 10 сертифікатів: %+v", b)
	}
	// нерозривний пробіл у кількості не має ламати розбір
	if b := byQty[1981]; b.Amount != 1999540 {
		t.Errorf("кількість із нерозривним пробілом: %+v", b)
	}

	// Операції мають повертатись У ХРОНОЛОГІЧНОМУ порядку: виписка йде
	// від новішого до старішого, а собівартість позиції рахується
	// послідовно, тож зворотний порядок дав би інший результат.
	for i := 1; i < len(res.Rows); i++ {
		if res.Rows[i-1].Date > res.Rows[i].Date {
			t.Errorf("порядок не хронологічний: %s після %s",
				res.Rows[i].Date, res.Rows[i-1].Date)
			break
		}
	}

	// Податок стоїть ОКРЕМИМ рядком — він має підтягнутись до своєї
	// події, інакше дохідність рахувалася б до податку.
	div := find(t, res, "dividend")
	if div.Amount != 1662 || div.Tax != 233 {
		t.Errorf("дивіденд мав отримати свій податок 2.33: %+v", div)
	}
	sell := find(t, res, "fund_sell")
	if sell.Amount != 70960 || sell.Tax != 158 {
		t.Errorf("продаж мав отримати податок 1.58: %+v", sell)
	}

	// Облігація тепер теж імпортується: ISIN береться з назви паперу,
	// а ціна за штуку виводиться із суми й кількості.
	bond := find(t, res, "bond_buy")
	if bond.Fund != "UA4000237416" || bond.Qty != 1 || bond.Amount != 103180 {
		t.Errorf("облігація: %+v", bond)
	}

	dep := find(t, res, "deposit")
	if dep.Amount != 30000 {
		t.Errorf("поповнення 300.00: %+v", dep)
	}
	wd := find(t, res, "withdrawal")
	if wd.Amount != 50000 {
		t.Errorf("виведення 500.00: %+v", wd)
	}

	// Пропуски мають бути НАЗВАНІ, а не проковтнуті.
	reasons := map[string]bool{}
	for _, s := range res.Skipped {
		reasons[s.Reason] = true
	}
	for _, want := range []string{"конвертація без другої ноги — вона поза цим файлом"} {
		if !reasons[want] {
			t.Errorf("очікували пропуск з причиною %q, маємо %+v", want, res.Skipped)
		}
	}
	if len(res.Rows)+len(res.Skipped) != len(statement())-1-2 { //nolint
		// −2, бо два рядки податку не стають окремими операціями
		t.Errorf("жоден рядок не має зникнути безслідно: %d операцій + %d пропусків",
			len(res.Rows), len(res.Skipped))
	}
}

// Податок без своєї події не можна тихо викидати: це або обрізаний файл,
// або помилка розбору, і про обидва треба сказати.
func TestOrphanTaxIsReported(t *testing.T) {
	res, err := ParseInzhur([][]string{
		{"Дата", "Тип операції", "Вид цінного паперу", "Дебет", "Кредит"},
		{"46213.5", "Сплата податку", "Inzhur REIT", "", "5.00"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Rows) != 0 {
		t.Errorf("самотній податок не мав стати операцією: %+v", res.Rows)
	}
	if len(res.Skipped) != 1 || res.Skipped[0].Reason == "" {
		t.Errorf("самотній податок мав потрапити в пропуски: %+v", res.Skipped)
	}
}

// Купон ОВДП — рядок з ISIN і сумою в Дебеті, як у виписці 23.09.2026.
// Податку в нього немає, і чужий податок, що стоїть поруч, до нього не
// липне: він лишається самотнім і йде в пропуски.
func TestInzhurCoupon(t *testing.T) {
	res, err := ParseInzhur([][]string{
		{"Дата", "Тип операції", "Вид цінного паперу", "Дебет", "Кредит"},
		{"46288.4", "Нарахування купону", "ОВДП UA4000238976", "78.4", ""},
		{"46288.41", "Сплата податку", "ОВДП UA4000238976", "", "1.00"},
		{"46288.4", "Нарахування купону", "ОВДП без номера", "10", ""},
	})
	if err != nil {
		t.Fatal(err)
	}
	c := find(t, res, "coupon")
	if c.Date != "2026-09-23" || c.Fund != "UA4000238976" || c.Amount != 7840 || c.Tax != 0 {
		t.Errorf("купон: %+v", c)
	}
	if len(res.Rows) != 1 {
		t.Errorf("мав бути один рядок купона: %+v", res.Rows)
	}
	// купон без ISIN і самотній податок
	if len(res.Skipped) != 2 {
		t.Errorf("пропуски: %+v", res.Skipped)
	}
}

func TestExcelDate(t *testing.T) {
	for _, c := range []struct{ in, want string }{
		{"46224.6", "2026-07-21"},
		{"46213", "2026-07-10"},
		{"2026-07-10", "2026-07-10"}, // звичайна дата теж має проходити
	} {
		got, err := excelDate(c.in)
		if err != nil || string(got) != c.want {
			t.Errorf("excelDate(%q) = %q, %v; очікували %q", c.in, got, err, c.want)
		}
	}
	if _, err := excelDate("не дата"); err == nil {
		t.Error("сміття мало дати помилку")
	}
}

func TestMoneyParsing(t *testing.T) {
	for _, c := range []struct {
		in   string
		want int64
	}{
		{"111.12", 11112}, {"1 234,56", 123456}, {"19995.40", 1999540},
		{"", 0}, {"—", 0},
	} {
		if got := money(c.in); got != c.want {
			t.Errorf("money(%q) = %d, очікували %d", c.in, got, c.want)
		}
	}
}

// Конвертація — одна подія двома рядками, і розбір мусить бачити її саме
// так. Рядки взято з виписки: Житній віддав 7152.30 (Дебет), REIT забрав
// ту саму суму (Кредит), і згори лягла доплата 7.70.
func conversionStatement() [][]string {
	return [][]string{
		{"Дата", "Тип операції", "Вид цінного паперу", "Дебет", "Кредит"},
		{"45903.000023148146", "Доплата", "Inzhur REIT", "", "7.70"},
		{"45903.00001157408", "Конвертація", "Inzhur REIT", "", "7152.30"},
		{"45903", "Конвертація", "Inzhur Житній", "7152.30", ""},
	}
}

func TestInzhurPairsConversion(t *testing.T) {
	res, err := ParseInzhur(conversionStatement())
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Skipped) != 0 {
		t.Fatalf("нічого не мало пропаснути: %+v", res.Skipped)
	}
	if len(res.Rows) != 2 {
		t.Fatalf("конвертація — рівно дві ноги, маємо %d: %+v", len(res.Rows), res.Rows)
	}
	sell, buy := find(t, res, "fund_sell"), find(t, res, "fund_buy")
	if sell.Fund != "Inzhur Житній" || buy.Fund != "Inzhur REIT" {
		t.Errorf("напрямок переплутано: продано %q, куплено %q", sell.Fund, buy.Fund)
	}
	if sell.Pair == 0 || sell.Pair != buy.Pair {
		t.Errorf("ноги не зв'язані: продаж %d, купівля %d", sell.Pair, buy.Pair)
	}
	// Кількості тут БУТИ НЕ МОЖЕ: виписка її не несе. Проставляє обробник.
	if sell.Qty != 0 || buy.Qty != 0 {
		t.Errorf("кількість вигадано з нічого: продаж %d, купівля %d", sell.Qty, buy.Qty)
	}
}

// Доплата доливається в суму КУПІВЛІ. Без неї 7152.30 замість 7160.00 дасть
// 715 сертифікатів замість 716, і далі розійдеться вся позиція.
func TestInzhurFoldsSurchargeIntoConversion(t *testing.T) {
	res, err := ParseInzhur(conversionStatement())
	if err != nil {
		t.Fatal(err)
	}
	buy := find(t, res, "fund_buy")
	if buy.Amount != 716000 {
		t.Errorf("сума купівлі = %d, хочемо 716000 (7152.30 + 7.70)", buy.Amount)
	}
	sell := find(t, res, "fund_sell")
	if sell.Amount != 715230 {
		t.Errorf("доплата не мала чіпати ногу продажу: %d", sell.Amount)
	}
}

// Доплата без своєї конвертації — не привід тихо її ковтнути.
func TestInzhurLoneSurchargeSkipped(t *testing.T) {
	res, err := ParseInzhur([][]string{
		{"Дата", "Тип операції", "Вид цінного паперу", "Дебет", "Кредит"},
		{"45903.000023148146", "Доплата", "Inzhur REIT", "", "7.70"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Rows) != 0 {
		t.Errorf("доплата сама по собі не операція: %+v", res.Rows)
	}
	if len(res.Skipped) != 1 {
		t.Fatalf("пропуск мав бути названий: %+v", res.Skipped)
	}
}

// Дві конвертації в один файл, різні суми й дати — кожна знаходить СВОЮ
// половину, а не сусідню.
func TestInzhurPairsTwoConversionsIndependently(t *testing.T) {
	res, err := ParseInzhur([][]string{
		{"Дата", "Тип операції", "Вид цінного паперу", "Дебет", "Кредит"},
		{"45904.000023148146", "Доплата", "Inzhur REIT", "", "5.70"},
		{"45904.00001157408", "Конвертація", "Inzhur REIT", "", "12264.30"},
		{"45904", "Конвертація", "Inzhur Ocean", "12264.30", ""},
		{"45903.000023148146", "Доплата", "Inzhur REIT", "", "7.70"},
		{"45903.00001157408", "Конвертація", "Inzhur REIT", "", "7152.30"},
		{"45903", "Конвертація", "Inzhur Житній", "7152.30", ""},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Skipped) != 0 {
		t.Fatalf("нічого не мало пропаснути: %+v", res.Skipped)
	}
	if len(res.Rows) != 4 {
		t.Fatalf("дві конвертації — чотири ноги, маємо %d", len(res.Rows))
	}
	pairs := map[int][]Row{}
	for _, r := range res.Rows {
		if r.Pair == 0 {
			t.Fatalf("нога без пари: %+v", r)
		}
		pairs[r.Pair] = append(pairs[r.Pair], r)
	}
	if len(pairs) != 2 {
		t.Fatalf("пар мало бути дві, маємо %d", len(pairs))
	}
	// Доплата кожної пари мала лягти на СВОЮ купівлю: 7160.00 і 12270.00.
	sums := map[int64]bool{}
	for _, r := range res.Rows {
		if r.Kind == "fund_buy" {
			sums[r.Amount] = true
		}
	}
	if !sums[716000] || !sums[1227000] {
		t.Errorf("доплати розійшлись не по своїх конвертаціях: %+v", res.Rows)
	}
}

// Числа так, як їх пишуть виписки: кома й крапка тисяч, дужки для
// мінуса, знак «−», суфікс «грн». Доти все це давало 0 — а нуль у сумі
// купівлі сертифікатів записувався як купівля за нуль.
func TestMoneyParsingLocalFormats(t *testing.T) {
	for _, c := range []struct {
		in   string
		want int64
	}{
		{"1.234,56", 123456}, {"1,234.56", 123456}, {"(123,45)", -12345},
		{"−100,00", -10000}, {"1 234,56", 123456}, {"250,00 грн", 25000},
	} {
		if got := money(c.in); got != c.want {
			t.Errorf("money(%q) = %d, очікували %d", c.in, got, c.want)
		}
	}
	for _, c := range []struct {
		in   string
		want int64
	}{{"12,00", 12}, {"1 234", 1234}, {"3", 3}} {
		if got := qtyOf(c.in); got != c.want {
			t.Errorf("qtyOf(%q) = %d, очікували %d", c.in, got, c.want)
		}
	}
}

// Виписка картки з ОКРЕМИМИ беззнаковими колонками: «списано» — витрата,
// а не надходження. Доти вид виводився лише зі знаку, і кожна покупка з
// колонки «списано» ставала card_in — платежем на картку.
func TestCardKindBySeparateColumns(t *testing.T) {
	if k := cardKindBySign(0, 50000, true, "5411"); k != "card_out" {
		t.Errorf("беззнакове «списано» — покупка, а не %s", k)
	}
	if k := cardKindBySign(0, 50000, true, "6011"); k != "card_cash" {
		t.Errorf("беззнакове «списано» в банкоматі — готівка, а не %s", k)
	}
	if k := cardKindBySign(50000, 0, true, ""); k != "card_in" {
		t.Errorf("«надійшло» — надходження, а не %s", k)
	}
	if k := cardKindBySign(-50000, -50000, false, "5411"); k != "card_out" {
		t.Errorf("одна знакова колонка: мінус — покупка, а не %s", k)
	}
	// Одна знакова колонка, вписана як «списано», а «надійшло» — немає:
	// це НЕ окремі колонки, плюс лишається надходженням.
	one := Profile{Debit: -1, Credit: 4}
	if one.separateAmounts() {
		t.Error("колонка без пари — не окремі колонки")
	}
	if !(Profile{Debit: 3, Credit: 4}).separateAmounts() {
		t.Error("дві різні колонки — окремі")
	}
	if (Profile{Debit: 3, Credit: 3}).separateAmounts() {
		t.Error("та сама колонка двічі — одна знакова")
	}
}
