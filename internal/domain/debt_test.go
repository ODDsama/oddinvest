package domain

import (
	"math"
	"testing"
)

// ГОЛОВНИЙ ТЕСТ ФАЗИ: «0% і комісія 1,99% на місяць» коштує близько 50%
// річних, а не 23,9%.
//
// Різниця не академічна. 23,9% — це 1,99 × 12, тобто число, яке виходить,
// якщо думати, що комісія береться від залишку. Вона береться від
// ПОЧАТКОВОЇ суми, а тіло щомісяця спадає, тож наприкінці строку ті самі
// 597 ₴ платяться за право користуватись трьома тисячами. Саме через це
// розстрочка стоїть у черзі погашення вище за все, що продає держава.
func TestDebtEffectiveRateFromSchedule(t *testing.T) {
	// Розстрочка ПРУТ «гроші частинами»: 30 000 на 9 місяців, 1,99%/міс.
	d := Debt{
		Kind: DebtInstallment, Currency: "UAH",
		Principal: 30_000_00, PaymentsTotal: 9,
		FirstPaymentDate: "2026-09-30", FeeMonthBp: 199,
	}
	rate, basis := DebtEffectiveRate(d, 0)
	if basis != DebtRateFromSchedule {
		t.Fatalf("основа ставки %q, чекали %q", basis, DebtRateFromSchedule)
	}
	// Виміряно: 49,82%. Місячна внутрішня ставка тут ≈3,42%, і за рік із
	// капіталізацією вона дає майже п'ятдесят — тобто рівно те, що ПРУТ
	// бере за власною карткою поза пільговим.
	if rate < 48 || rate > 52 {
		t.Errorf("ефективна ставка %.2f%%, чекали 48–52%%: саме тут ловиться "+
			"різниця між «1,99 × 12» і правдою", rate)
	}
	// І вона МУСИТЬ бути помітно вищою за наївні 23,88%.
	if rate < 23.88*1.5 {
		t.Errorf("ставка %.2f%% замало відрізняється від 1,99×12 = 23,88%% — "+
			"схоже, комісія порахована від залишку, а не від початкової суми", rate)
	}

	// Безкоштовна розстрочка мусить лишитись безкоштовною: інакше лавина
	// гнала б у неї гроші, яким там нема чого робити.
	free := d
	free.FeeMonthBp = 0
	if rate, _ := DebtEffectiveRate(free, 0); math.Abs(rate) > 0.01 {
		t.Errorf("розстрочка без комісії дала %.4f%%, чекали нуль", rate)
	}

	// Товарна ПРУТ: 0% перші три місяці, далі 3%. Ставка мусить лягти МІЖ
	// «3% з першого дня» і «0% назавжди» — одне число на обидва режими
	// помилялось би в один із боків.
	goods := Debt{
		Kind: DebtInstallment, Currency: "UAH",
		Principal: 12_000_00, PaymentsTotal: 12,
		FirstPaymentDate: "2026-10-05", FeeMonthBp: 300, FeeFreeMonths: 3,
	}
	always := goods
	always.FeeFreeMonths = 0
	withFree, _ := DebtEffectiveRate(goods, 0)
	withoutFree, _ := DebtEffectiveRate(always, 0)
	if !(withFree > 0 && withFree < withoutFree) {
		t.Errorf("пільгові місяці не вплинули: з ними %.2f%%, без них %.2f%%",
			withFree, withoutFree)
	}
}

// Картка: заявлена річна з місячною капіталізацією. Банк каже 47,88%
// річних, маючи на увазі 3,99% на місяць; за рік це 60,0%.
func TestCardRateCompounds(t *testing.T) {
	card := Debt{Kind: DebtCard, Currency: "UAH", StatementDay: 30, APRBp: 4788}
	rate, basis := DebtEffectiveRate(card, 10_000_00)
	if basis != DebtRateCompound {
		t.Fatalf("основа %q, чекали %q", basis, DebtRateCompound)
	}
	if rate < 59.5 || rate > 60.5 {
		t.Errorf("ставка картки %.2f%%, чекали ≈60%%", rate)
	}
	// Боргу немає — ставки теж немає. Нуль тут читався б як «безкоштовно».
	if _, basis := DebtEffectiveRate(card, 0); basis != DebtRateNone {
		t.Errorf("на нульовому боргу основа %q, чекали %q", basis, DebtRateNone)
	}
}

// Розрахункова дата — ЧИСЛО МІСЯЦЯ, і 30 у лютому означає останній день
// лютого, а не 2 березня.
func TestStatementCycleAnchorsOnDay(t *testing.T) {
	for _, c := range []struct {
		name             string
		day              int64
		from             Date
		wantClosed, want Date
	}{
		{"звичайний місяць", 30, "2026-09-14", "2026-08-30", "2026-09-30"},
		{"лютий обрізає 30 до 28", 30, "2026-02-14", "2026-01-30", "2026-02-28"},
		{"високосний лютий", 30, "2028-02-14", "2028-01-30", "2028-02-29"},
		{"перехід року", 10, "2026-12-15", "2026-12-10", "2027-01-10"},
		// Рівність читається як «платити сьогодні»: ціна помилки в цей бік —
		// зайвий день напруження, у другий — штраф і 62%.
		{"сьогодні і є дата", 20, "2026-09-20", "2026-08-20", "2026-09-20"},
		{"день після дати", 20, "2026-09-21", "2026-09-20", "2026-10-20"},
	} {
		closed, due := StatementCycle(c.day, c.from)
		if due != c.want || closed != c.wantClosed {
			t.Errorf("%s: цикл %s…%s, чекали %s…%s",
				c.name, closed, due, c.wantClosed, c.want)
		}
	}
	// Картці без розрахункової дати цикл не вигадується: показаний поріг,
	// якого банк не виставляв, гірший за жодного.
	if closed, due := StatementCycle(0, "2026-09-14"); closed != "" || due != "" {
		t.Errorf("без розрахункової дати вийшов цикл %s…%s", closed, due)
	}
}

// Сума графіка мусить дорівнювати тілу плюс усі комісії ДО КОПІЙКИ:
// остача від ділення йде в останній платіж, як у банку.
func TestInstallmentScheduleSumsExactly(t *testing.T) {
	d := Debt{
		Kind: DebtInstallment, Currency: "UAH",
		Principal: 30_000_00, PaymentsTotal: 9,
		FirstPaymentDate: "2026-09-30", FeeMonthBp: 199,
	}
	sched := InstallmentSchedule(d)
	if len(sched) != 9 {
		t.Fatalf("платежів %d, чекали 9", len(sched))
	}
	var principal, fee int64
	for _, p := range sched {
		principal += p.Principal
		fee += p.Fee
		if p.Amount != p.Principal+p.Fee {
			t.Errorf("платіж %d не сходиться: %d ≠ %d + %d", p.No, p.Amount, p.Principal, p.Fee)
		}
	}
	if principal != d.Principal {
		t.Errorf("тіло графіка %d, чекали %d", principal, d.Principal)
	}
	if want := int64(597_00) * 9; fee != want {
		t.Errorf("комісії разом %d, чекали %d", fee, want)
	}
	// Дати тримають число місяця першого платежу, з обрізанням у лютому.
	if sched[0].Date != "2026-09-30" || sched[4].Date != "2027-01-30" ||
		sched[5].Date != "2027-02-28" {
		t.Errorf("дати графіка поїхали: %s / %s / %s",
			sched[0].Date, sched[4].Date, sched[5].Date)
	}
}

// Пільгові місяці не платять комісії — і саме тому вони окрема колонка.
func TestInstallmentFeeFreeMonths(t *testing.T) {
	d := Debt{
		Kind: DebtInstallment, Currency: "UAH",
		Principal: 12_000_00, PaymentsTotal: 12,
		FirstPaymentDate: "2026-10-05", FeeMonthBp: 300, FeeFreeMonths: 3,
	}
	sched := InstallmentSchedule(d)
	for i, p := range sched {
		want := int64(360_00)
		if i < 3 {
			want = 0
		}
		if p.Fee != want {
			t.Errorf("платіж %d: комісія %d, чекали %d", p.No, p.Fee, want)
		}
	}
}

// «Вільно» — головне число картки, і воно рахується від ТРЬОХ речей:
// балансу, суми до сплати й найближчих частин розстрочок.
func TestCardFreeExcludesStatementAndInstallments(t *testing.T) {
	card := Debt{
		ID: 1, Kind: DebtCard, Currency: "UAH", StatementDay: 30,
		LimitAmount: 200_000_00, APRBp: 4788, MinPaymentBp: 300,
		MinPaymentFloor: 100_00,
	}
	inst := Debt{
		ID: 2, Kind: DebtInstallment, Currency: "UAH", CardID: 1,
		Principal: 30_000_00, PaymentsTotal: 9,
		FirstPaymentDate: "2026-09-30", FeeMonthBp: 199,
	}
	marks := []DebtMark{{
		DebtID: 1, Date: "2026-09-01",
		Balance: 40_000_00, StatementDue: 18_400_00,
	}}
	st := CardState(card, marks, nil, []Debt{inst}, "2026-09-10")

	if !st.Known || st.MarkAgeDays != 9 {
		t.Fatalf("вік звірки %d днів (known=%v)", st.MarkAgeDays, st.Known)
	}
	if st.DueDate != "2026-09-30" {
		t.Errorf("дата платежу %s, чекали 2026-09-30", st.DueDate)
	}
	// Частина розстрочки 30-го числа спишеться ДО дати платежу — отже, ці
	// гроші вже не вільні, хоч у суму цієї виписки й не входять.
	if st.InstallmentDue != 3_930_33 {
		t.Errorf("частина розстрочки %d, чекали 3 930,33", st.InstallmentDue)
	}
	if want := int64(40_000_00 - 18_400_00 - 3_930_33); st.Free != want {
		t.Errorf("вільно %d, чекали %d", st.Free, want)
	}
	// Плюс на картці ще не означає, що все це можна витратити: саме про це
	// й було питання власника.
	if st.Balance <= 0 || st.Free >= st.Balance {
		t.Errorf("вільно (%d) мусить бути меншим за баланс (%d)", st.Free, st.Balance)
	}
}

// Два пороги — два різні твердження. Мінімалка рятує від штрафу й 62%,
// повна сума — від відсотків узагалі, і зводити їх в одне не можна.
func TestCardTwoThresholdsDiffer(t *testing.T) {
	card := Debt{
		ID: 1, Kind: DebtCard, Currency: "UAH", StatementDay: 30,
		APRBp: 4788, MinPaymentBp: 300, MinPaymentFloor: 100_00,
	}
	marks := []DebtMark{{DebtID: 1, Date: "2026-09-01",
		Balance: -12_000_00, StatementDue: 18_400_00}}
	st := CardState(card, marks, nil, nil, "2026-09-10")

	if st.MinDue != 552_00 {
		t.Errorf("мінімалка %d, чекали 3%% від 18 400 = 552,00", st.MinDue)
	}
	if st.StatementDue != 18_400_00 {
		t.Errorf("повний поріг %d", st.StatementDue)
	}
	if st.MinDue >= st.StatementDue {
		t.Error("пороги злилися — саме цього не мусить статись")
	}

	// Підлога працює: 3% від дрібного боргу менші за неї.
	small := []DebtMark{{DebtID: 1, Date: "2026-09-01",
		Balance: -1_000_00, StatementDue: 1_000_00}}
	if st := CardState(card, small, nil, nil, "2026-09-10"); st.MinDue != 100_00 {
		t.Errorf("мінімалка при малому боргу %d, чекали підлогу 100,00", st.MinDue)
	}
	// Але мінімалка не буває більшою за весь борг: «внеси 100 при боргу
	// 40» читалось би як вимога переплатити.
	tiny := []DebtMark{{DebtID: 1, Date: "2026-09-01",
		Balance: -40_00, StatementDue: 40_00}}
	if st := CardState(card, tiny, nil, nil, "2026-09-10"); st.MinDue != 40_00 {
		t.Errorf("мінімалка при боргу 40,00 дорівнює %d", st.MinDue)
	}
}

// Рухи після звірки зміщують БАЛАНС, а суму виписки зменшує лише платіж:
// покупка сьогодні потрапить у наступну виписку, а не в уже виставлену.
func TestCardOpsAfterMarkMoveBalanceNotStatement(t *testing.T) {
	card := Debt{
		ID: 1, Kind: DebtCard, Currency: "UAH", StatementDay: 30,
		LimitAmount: 100_000_00, APRBp: 4788, MinPaymentBp: 300,
	}
	marks := []DebtMark{{DebtID: 1, Date: "2026-09-01",
		Balance: 10_000_00, StatementDue: 8_000_00}}
	ops := []DebtOp{
		// Того самого дня, що й звірка, — уже В НІЙ. Інакше зарплата,
		// занесена в день звірки, порахувалась би двічі.
		{DebtID: 1, Date: "2026-09-01", Kind: DebtOpPayment, Amount: 5_000_00},
		{DebtID: 1, Date: "2026-09-03", Kind: DebtOpDraw, Amount: 3_000_00},
		{DebtID: 1, Date: "2026-09-05", Kind: DebtOpPayment, Amount: 2_000_00},
		{DebtID: 1, Date: "2026-09-07", Kind: DebtOpCash, Amount: 1_000_00},
		// Майбутнє не рахуємо: сьогодні його ще не сталося.
		{DebtID: 1, Date: "2026-09-20", Kind: DebtOpDraw, Amount: 50_000_00},
	}
	st := CardState(card, marks, ops, nil, "2026-09-10")

	if want := int64(10_000_00 - 3_000_00 + 2_000_00 - 1_000_00); st.Balance != want {
		t.Errorf("баланс %d, чекали %d", st.Balance, want)
	}
	if want := int64(8_000_00 - 2_000_00); st.StatementDue != want {
		t.Errorf("сума до сплати %d, чекали %d: покупка йде в НАСТУПНУ виписку", st.StatementDue, want)
	}
	// Готівка стає боргом під відсоток одразу, без пільгового.
	if st.NonGrace != 1_000_00 {
		t.Errorf("поза пільговим %d, чекали 1 000,00", st.NonGrace)
	}
}

// Мінімалка, менша за місячний відсоток, не гасить борг ніколи — і графік
// мусить це показувати, а не мовчати.
func TestCardScheduleShowsDebtThatOutgrowsMinimum(t *testing.T) {
	card := Debt{
		ID: 1, Kind: DebtCard, Currency: "UAH", StatementDay: 30,
		APRBp: 4788, MinPaymentBp: 300,
	}
	sched := DebtSchedule(card, 50_000_00, "2026-09-01", "2027-09-01")
	if len(sched) == 0 {
		t.Fatal("графіка картки немає")
	}
	// 3% мінімалки проти 3,99% відсотка на місяць: тіла в платежі немає.
	if sched[0].Principal != 0 {
		t.Errorf("перший платіж гасить тіло на %d, хоча відсоток більший за мінімалку",
			sched[0].Principal)
	}
	if sched[0].Fee <= sched[0].Amount {
		t.Errorf("відсоток %d мусить перевищувати платіж %d", sched[0].Fee, sched[0].Amount)
	}
	// Гасити нема чого — графіка теж немає.
	if got := DebtSchedule(card, 0, "2026-09-01", "2027-09-01"); got != nil {
		t.Errorf("на нульовому боргу графік із %d рядків", len(got))
	}
}

// Відʼємний баланс НЕ подвоює суму до сплати.
//
// Спіймано на бойових даних, не тестом: борг 131 481, виписка 129 315 —
// і «вільно» виходило −260 796, бо той самий борг стояв у формулі двічі.
// Банк так не рахує: платіж гасить виписку й піднімає баланс однією дією,
// тож додатний баланс і жива виписка разом не існують.
func TestCardFreeDoesNotDoubleCountNegativeBalance(t *testing.T) {
	card := Debt{
		ID: 1, Kind: DebtCard, Currency: "UAH", StatementDay: 30,
		LimitAmount: 131_480_60, APRBp: 4788, MinPaymentBp: 300,
	}
	// Ліміт вибраний до дна, уся сума до сплати — пільгова.
	marks := []DebtMark{{
		DebtID: 1, Date: "2026-09-01",
		Balance: -131_480_60, StatementDue: 129_315_40,
	}}
	st := CardState(card, marks, nil, nil, "2026-09-10")

	if st.Free != -129_315_40 {
		t.Errorf("вільно %d, чекали −129 315,40 — рівно стільки треба принести", st.Free)
	}
	if st.Debt != 131_480_60 {
		t.Errorf("борг %d", st.Debt)
	}
	// Використано весь ліміт — і це видно.
	if st.UsedPct < 99.9 {
		t.Errorf("використано %.2f%% ліміту", st.UsedPct)
	}
	// Пільговий оборот у чергу погашення не входить: нараховувати ще нема
	// на що.
	if st.NonGrace != 0 {
		t.Errorf("поза пільговим %d, чекали нуль", st.NonGrace)
	}

	// А коли зарплата покрила виписку, вільним стає рівно її залишок.
	ops := []DebtOp{{DebtID: 1, Date: "2026-09-05", Kind: DebtOpPayment, Amount: 185_000_00}}
	st = CardState(card, marks, ops, nil, "2026-09-10")
	if st.StatementDue != 0 {
		t.Errorf("після платежу до сплати лишилось %d", st.StatementDue)
	}
	if want := int64(185_000_00 - 131_480_60); st.Free != want {
		t.Errorf("вільно %d, чекали %d", st.Free, want)
	}
}

// ГОЛОВНЕ ЧИСЛО ФАЗИ: скільки можна витрачати на місяць, щоб вийти з
// ліміту до названої дати. Числа вигадані, форма — з життя.
func TestCardExitSpendCap(t *testing.T) {
	in := CardExitInput{
		DebtUAH:   131_480_60, // ліміт вибраний до дна
		GrossUAH:  140_100_00, // 1 400 $ + 1 600 $ + 6 400 ₴
		InvestUAH: 27_300_00,  // те, що явно виводиться в інструменти
		SpendUAH:  40_095_00,  // заявлені 900 $
		Today:     "2026-09-01",
		ExitBy:    "2026-10-31",
		Months:    2, // вересень і жовтень: серпень уже прожитий
	}
	got := CardExit(in)
	if !got.Known || !got.Feasible {
		t.Fatalf("вихід оголошено неможливим: %+v", got)
	}
	// На картці лишається 112 800; треба звільняти ≈65 740 → витрачати
	// можна ≈47 100. Допуск на округлення місяців.
	if got.SpendCap < 45_000_00 || got.SpendCap > 49_000_00 {
		t.Errorf("стеля витрат %d, чекали ≈47 100 ₴", got.SpendCap)
	}
	if got.NeedPerMonth < 64_000_00 || got.NeedPerMonth > 68_000_00 {
		t.Errorf("треба звільняти %d, чекали ≈65 740 ₴", got.NeedPerMonth)
	}
	// Заявлені витрати в стелю вкладаються — відставання немає.
	if got.ShortPerMonth != 0 {
		t.Errorf("бракує %d, хоча витрати нижчі за стелю", got.ShortPerMonth)
	}
	// Докинути інвестиційну частку — стеля росте рівно на неї.
	if want := got.SpendCap + in.InvestUAH; got.WithInvestSpendCap != want {
		t.Errorf("зі скинутою інвестчасткою стеля %d, чекали %d",
			got.WithInvestSpendCap, want)
	}
	// ОБЕРНЕНЕ ПИТАННЯ: на скільки ще можна залізти. Стеля мінус витрати,
	// помножене на місяці; гранична глибина — борг плюс запас.
	if want := int64(math.Round(in.Months * float64(got.SpendCap-in.SpendUAH))); got.Headroom != want {
		t.Errorf("запас %d, чекали %d", got.Headroom, want)
	}
	if got.Headroom <= 0 {
		t.Errorf("запас %d, хоча витрати нижчі за стелю", got.Headroom)
	}
	if want := in.DebtUAH + got.Headroom; got.MaxDebt != want {
		t.Errorf("гранична глибина %d, чекали %d", got.MaxDebt, want)
	}
	if want := got.Headroom + int64(math.Round(in.Months*float64(in.InvestUAH))); got.WithInvestHeadroom != want {
		t.Errorf("запас з інвестчасткою %d, чекали %d", got.WithInvestHeadroom, want)
	}

	// За один місяць не виходить навіть при нульових витратах — і це
	// окреме твердження, а не «мало».
	in.ExitBy, in.Months = "2026-09-30", 1
	if got := CardExit(in); got.Feasible || got.SpendCap > 0 {
		t.Errorf("за місяць оголошено можливим: стеля %d", got.SpendCap)
	}
}

// Відлік — від боргу на ПОЧАТОК вікна, а гранична глибина — від боргу
// ЗАРАЗ; дата виходу стоїть на лінійці таблиці (від початку вікна), а не
// від сьогодні.
func TestCardExitStartDebtVsNow(t *testing.T) {
	in := CardExitInput{
		DebtUAH:    132_900_00, // на початок вересня
		DebtNowUAH: 57_340_00,  // після авансу 1-го
		GrossUAH:   139_980_00, InvestUAH: 6_400_00, InstallmentUAH: 7_850_00,
		SpendUAH: 40_060_20,
		From:     "2026-09-01", Today: "2026-09-02", ExitBy: "2026-10-31", Months: 2,
	}
	got := CardExit(in)
	if !got.Known || !got.Feasible {
		t.Fatalf("вихід оголошено неможливим: %+v", got)
	}
	// Потреба — від боргу на початок: 132 900 / 2.
	if want := int64(math.Ceil(132_900_00.0 / 2)); got.NeedPerMonth != want {
		t.Errorf("треба звільняти %d, чекали %d", got.NeedPerMonth, want)
	}
	if want := got.Headroom + in.DebtNowUAH; got.MaxDebt != want {
		t.Errorf("гранична глибина %d, чекали борг зараз + запас = %d", got.MaxDebt, want)
	}
	// 132 900 / 85 670 ≈ 1,55 міс від 1 вересня — жовтень, не 21 вересня.
	if got.ETADate < "2026-10-01" || got.ETADate > "2026-10-31" {
		t.Errorf("дата виходу %s, чекали в жовтні", got.ETADate)
	}

	// На початок вікна боргу не було (був у плюсі), у мінус зайшов після:
	// блок живий, потреба нуль, стеля — усе, що лишається на картці.
	in.DebtUAH = -5_000_00
	got = CardExit(in)
	if !got.Known || got.NeedPerMonth != 0 {
		t.Fatalf("при плюсі на початок: %+v", got)
	}
	if want := in.GrossUAH - in.InvestUAH - in.InstallmentUAH; got.SpendCap != want {
		t.Errorf("стеля %d, чекали весь залишок на картці %d", got.SpendCap, want)
	}
	if got.ETADate == "" || got.ETADate < in.Today {
		t.Errorf("дата виходу %q, чекали не раніше за сьогодні", got.ETADate)
	}
}

// Гранична глибина — досяжна: борг рівно в MaxDebt при тих самих витратах
// ще вкладається в стелю, і запасу при ньому вже немає.
func TestCardExitMaxDebtIsReachable(t *testing.T) {
	in := CardExitInput{
		DebtUAH: 131_480_60, GrossUAH: 140_100_00, InvestUAH: 27_300_00,
		SpendUAH: 40_095_00, Today: "2026-09-01", ExitBy: "2026-10-31", Months: 2,
	}
	first := CardExit(in)
	if first.MaxDebt <= in.DebtUAH {
		t.Fatalf("гранична глибина %d не більша за борг %d", first.MaxDebt, in.DebtUAH)
	}
	in.DebtUAH = first.MaxDebt
	got := CardExit(in)
	if !got.Feasible || got.ShortPerMonth != 0 {
		t.Errorf("на граничній глибині вихід оголошено недосяжним: %+v", got)
	}
	// Потреба округлюється вгору до копійки на місяць — звідси допуск.
	if got.Headroom > 0 || got.Headroom < -int64(in.Months) {
		t.Errorf("на граничній глибині запас %d, чекали ≈0", got.Headroom)
	}
}

// Коли витрати зʼїдають увесь дохід, дати виходу НЕМАЄ — і це чесніше за
// «через шістсот місяців».
func TestCardExitETAWhenSpendingExceedsIncome(t *testing.T) {
	in := CardExitInput{
		DebtUAH: 131_480_60, GrossUAH: 140_100_00, InvestUAH: 27_300_00,
		SpendUAH: 112_800_00, // рівно те, що лишається на картці
		Today:    "2026-09-01", ExitBy: "2026-12-31", Months: 4,
	}
	got := CardExit(in)
	if got.ETADate != "" {
		t.Errorf("дата виходу %s при нульовому профіциті", got.ETADate)
	}
	// Але стеля існує й каже, наскільки треба врізатись.
	if got.ShortPerMonth <= 0 {
		t.Error("не сказано, наскільки витрати перевищують стелю")
	}
	// Запас при цьому ВІДʼЄМНИЙ і дорівнює тому самому перебору за всі
	// місяці разом: два числа не мають права суперечити одне одному.
	if want := -int64(math.Round(in.Months * float64(got.ShortPerMonth))); got.Headroom != want {
		t.Errorf("запас %d, чекали %d (перебір за %v міс)", got.Headroom, want, in.Months)
	}
	if got.MaxDebt >= in.DebtUAH {
		t.Errorf("гранична глибина %d не менша за борг %d при перевищених витратах",
			got.MaxDebt, in.DebtUAH)
	}
	// А з інвестиційною часткою профіцит зʼявляється — і дата теж.
	if got.WithInvestETADate == "" {
		t.Error("з докинутою інвестчасткою дати виходу теж немає")
	}
}

// Витрати міряються ЗМІНОЮ БАЛАНСУ між звірками, а записані покупки в цій
// формулі скорочуються: вони вже сидять у виміряному балансі.
func TestCardBurnFromTwoMarks(t *testing.T) {
	card := Debt{ID: 1, Kind: DebtCard, Currency: "UAH", StatementDay: 30, APRBp: 4788}
	marks := []DebtMark{
		{DebtID: 1, Date: "2026-08-01", Balance: -100_000_00},
		{DebtID: 1, Date: "2026-08-31", Balance: -150_000_00},
	}
	ops := []DebtOp{
		{DebtID: 1, Date: "2026-08-05", Kind: DebtOpPayment, Amount: 180_000_00},
		// Покупка записана — і НЕ мусить змінити результат: вона вже в
		// балансі другої звірки.
		{DebtID: 1, Date: "2026-08-10", Kind: DebtOpDraw, Amount: 30_000_00},
		// Рух того самого дня, що й перша звірка, уже в ній.
		{DebtID: 1, Date: "2026-08-01", Kind: DebtOpPayment, Amount: 9_999_00},
	}
	got := CardBurnFrom(card, marks, ops, "2026-09-01")
	if !got.Known {
		t.Fatalf("вимір не відбувся: %q", got.Why)
	}
	// 180 000 внесено, баланс просів на 50 000 → витрачено 230 000.
	if got.Spent != 230_000_00 {
		t.Errorf("витрачено %d, чекали 230 000,00", got.Spent)
	}
	if got.Days != 30 || got.PerMonth < 229_000_00 || got.PerMonth > 234_000_00 {
		t.Errorf("за місяць %d за %d днів", got.PerMonth, got.Days)
	}
}

// Мовчить, коли міряти нема чим, і КАЖЕ, чого бракує.
func TestCardBurnSilentWithoutSecondMark(t *testing.T) {
	card := Debt{ID: 1, Kind: DebtCard, Currency: "UAH", StatementDay: 30}
	one := []DebtMark{{DebtID: 1, Date: "2026-08-31", Balance: -100_000_00}}
	got := CardBurnFrom(card, one, nil, "2026-09-01")
	if got.Known || got.Why == "" {
		t.Errorf("на одній звірці: known=%v why=%q", got.Known, got.Why)
	}

	// Баланс зріс, а надходжень не записано — це прогалина в журналі, а не
	// відʼємні витрати.
	marks := []DebtMark{
		{DebtID: 1, Date: "2026-08-01", Balance: -100_000_00},
		{DebtID: 1, Date: "2026-08-31", Balance: -10_000_00},
	}
	got = CardBurnFrom(card, marks, nil, "2026-09-01")
	if got.Known || got.Why == "" {
		t.Errorf("баланс зріс без надходжень: known=%v why=%q", got.Known, got.Why)
	}
}

// «Принести до дати» — це сума ВИПИСКИ за вирахуванням своїх грошей, і
// частини розстрочок до неї НЕ додаються.
//
// Спіймано вживу на другій картці власника: «вільно −9 877,30» стояло з
// підписом «стільки треба принести до 30.09», хоча до 30.09 треба було
// 3 690 — решта була частинами розстрочок, які підуть у НАСТУПНУ виписку,
// зі строком через місяць. Два різні дедлайни склались в одне число під
// підписом найближчого з них.
func TestCardBringByDueExcludesInstallments(t *testing.T) {
	card := Debt{
		ID: 1, Kind: DebtCard, Currency: "UAH", StatementDay: 30,
		APRBp: 4788, MinPaymentBp: 300,
	}
	inst := Debt{
		ID: 2, Kind: DebtInstallment, Currency: "UAH", CardID: 1,
		Principal: 38_700_00, PaymentsTotal: 10, FirstPaymentDate: "2026-07-01",
	}
	marks := []DebtMark{{DebtID: 1, Date: "2026-08-31",
		Balance: -3_690_00, StatementDue: 3_690_00}}

	st := CardState(card, marks, nil, []Debt{inst}, "2026-08-31")

	if st.BringByDue != 3_690_00 {
		t.Errorf("принести до дати %d, чекали 3 690,00 — рівно виписку", st.BringByDue)
	}
	if st.InstallmentDue <= 0 {
		t.Fatal("частина розстрочки не порахована")
	}
	// «Вільно» лишається ширшим — воно про інше питання, і саме тому це
	// ДВА числа, а не одне.
	if st.Free >= -st.BringByDue {
		t.Errorf("вільно %d не врахувало частин розстрочок", st.Free)
	}

	// А коли на картці є СВОЇ гроші, принести треба менше рівно на них.
	own := []DebtMark{{DebtID: 1, Date: "2026-08-31",
		Balance: 2_000_00, StatementDue: 3_690_00}}
	if st := CardState(card, own, nil, nil, "2026-08-31"); st.BringByDue != 1_690_00 {
		t.Errorf("з плюсом на картці принести %d, чекали 1 690,00", st.BringByDue)
	}
}

// Строк тримається за ТУ виписку, суму якої зняла звірка: доти наступного
// ранку після пропущеної дати та сама сума діставала ще місяць, і картка
// мовчала рівно тоді, коли починалось прострочення.
func TestCardOverdueUntilPaidOrReconciled(t *testing.T) {
	card := Debt{
		ID: 1, Kind: DebtCard, Currency: "UAH", StatementDay: 30,
		APRBp: 4788, MinPaymentBp: 300,
	}
	// Частини платяться 5 числа: у вікно до наступної дати потрапляє рівно
	// одна, і прострочення не мусить її загубити.
	inst := Debt{
		ID: 2, Kind: DebtInstallment, Currency: "UAH", CardID: 1,
		Principal: 9_000_00, PaymentsTotal: 9, FirstPaymentDate: "2026-09-05",
	}
	mark := DebtMark{DebtID: 1, Date: "2026-12-10", Balance: -18_400_00, StatementDue: 18_400_00}
	pay := func(d Date, amount int64) DebtOp {
		return DebtOp{DebtID: 1, Date: d, Kind: DebtOpPayment, Amount: amount}
	}
	for _, c := range []struct {
		name  string
		marks []DebtMark
		ops   []DebtOp
		today Date
		due   Date
		days  int
		bring int64
	}{
		{"у день дати ще не прострочено", []DebtMark{mark}, nil,
			"2026-12-30", "2026-12-30", 0, 18_400_00},
		{"наступного дня дата лишається минулою", []DebtMark{mark}, nil,
			"2026-12-31", "2026-12-30", -1, 18_400_00},
		{"неповний платіж прострочення не знімає", []DebtMark{mark},
			[]DebtOp{pay("2026-12-29", 8_000_00)},
			"2026-12-31", "2026-12-30", -1, 10_400_00},
		{"повний знімає, хай і запізно", []DebtMark{mark},
			[]DebtOp{pay("2027-01-02", 18_400_00)},
			"2027-01-03", "2027-01-30", 27, 0},
		{"звірка після дати має свій строк", []DebtMark{mark,
			{DebtID: 1, Date: "2027-01-02", Balance: -7_000_00, StatementDue: 7_000_00}}, nil,
			"2027-01-03", "2027-01-30", 27, 7_000_00},
		{"стара звірка не переїжджає щомісяця", []DebtMark{mark}, nil,
			"2027-03-15", "2026-12-30", -75, 18_400_00},
		{"своїх на картці досить — принести нема чого", []DebtMark{
			{DebtID: 1, Date: "2026-12-10", Balance: 20_000_00, StatementDue: 18_400_00}}, nil,
			"2026-12-31", "2027-01-30", 30, 0},
		{"без звірки відома лише дата", nil, nil,
			"2026-12-31", "2027-01-30", 30, 0},
		// На 30 грудня своїх вистачало, і виписку закрито; покупка січня —
		// вже наступний строк, а не прострочення заднім числом.
		{"пізніша покупка строку не скасовує", []DebtMark{
			{DebtID: 1, Date: "2026-12-10", Balance: 5_000_00, StatementDue: 3_000_00}},
			[]DebtOp{{DebtID: 1, Date: "2027-01-05", Kind: DebtOpDraw, Amount: 4_000_00}},
			"2027-01-08", "2027-01-30", 22, 2_000_00},
		{"а покупка до дати — скасовує", []DebtMark{
			{DebtID: 1, Date: "2026-12-10", Balance: 5_000_00, StatementDue: 3_000_00}},
			[]DebtOp{{DebtID: 1, Date: "2026-12-20", Kind: DebtOpDraw, Amount: 4_000_00}},
			"2027-01-08", "2026-12-30", -9, 2_000_00},
		{"звірка в сам день: сьогодні — ще сьогодні", []DebtMark{
			{DebtID: 1, Date: "2026-12-30", Balance: -9_000_00, StatementDue: 9_000_00}}, nil,
			"2026-12-30", "2026-12-30", 0, 9_000_00},
		{"а назавтра — нова виписка, не прострочення", []DebtMark{
			{DebtID: 1, Date: "2026-12-30", Balance: -9_000_00, StatementDue: 9_000_00}},
			[]DebtOp{pay("2026-12-30", 9_000_00)},
			"2026-12-31", "2027-01-30", 30, 9_000_00},
	} {
		st := CardState(card, c.marks, c.ops, []Debt{inst}, c.today)
		if st.DueDate != c.due || st.DaysToDue != c.days || st.BringByDue != c.bring {
			t.Errorf("%s: %d до %s (%d дн.), чекали %d до %s (%d дн.)", c.name,
				st.BringByDue, st.DueDate, st.DaysToDue, c.bring, c.due, c.days)
		}
	}
	for today, want := range map[Date]bool{"2026-12-31": false, "2027-01-30": false, "2027-01-31": true} {
		if st := CardState(card, []DebtMark{mark}, nil, nil, today); st.DueStale != want {
			t.Errorf("%s: сума застаріла = %v, чекали %v", today, st.DueStale, want)
		}
	}
	// Без розрахункового числа строку немає — і простроченню нема з чого взятись.
	dayless := card
	dayless.StatementDay = 0
	if st := CardState(dayless, []DebtMark{mark}, nil, nil, "2027-03-15"); st.DueDate != "" || st.DaysToDue != 0 {
		t.Errorf("без числа місяця: %q, %d дн.", st.DueDate, st.DaysToDue)
	}
	// «Вільно» прострочення не чіпає: частина розстрочки спишеться до
	// НАСТУПНОЇ дати, хоч строк виписки вже в минулому.
	st := CardState(card, []DebtMark{mark}, nil, []Debt{inst}, "2026-12-31")
	if st.InstallmentDue != 1_000_00 || st.Free != -19_400_00 {
		t.Errorf("частини %d, вільно %d: чекали 1 000,00 і −19 400,00", st.InstallmentDue, st.Free)
	}
}

// Правило дострокового: чотири «ні» різного ґатунку й два «так».
//
// Головне тут — що ПОРОЖНЄ поле поводиться як «банк бере за всі місяці».
// Це рішення, а не замовчування: обіцяти економію, якої ніхто не
// перевіряв, гірше, ніж не обіцяти нічого (міграція 0049).
func TestDebtPrepayBasis(t *testing.T) {
	inst := Debt{Kind: DebtInstallment, Currency: "UAH",
		Principal: 30_000_00, PaymentsTotal: 9, FirstPaymentDate: "2026-09-30",
		FeeMonthBp: 199}

	for _, c := range []struct {
		what   string
		debt   Debt
		basis  string
		cancel bool
	}{
		{"картка", Debt{Kind: DebtCard, APRBp: 4788}, DebtPrepayCard, true},
		{"договір скасовує комісії", with(inst, DebtFeeCancel), DebtPrepayCancel, true},
		{"банк бере за всі місяці", with(inst, DebtFeeKeep), DebtPrepayKeep, false},
		{"договір не звірений", inst, DebtPrepayUnknown, false},
		{"комісії немає", Debt{Kind: DebtInstallment, Principal: 30_000_00,
			PaymentsTotal: 9, FirstPaymentDate: "2026-09-30",
			FeeOnPrepay: DebtFeeCancel}, DebtPrepayFree, false},
	} {
		if got := DebtPrepayBasis(c.debt); got != c.basis {
			t.Errorf("%s: основа %q, чекали %q", c.what, got, c.basis)
		}
		if got := DebtPrepayCancels(c.debt); got != c.cancel {
			t.Errorf("%s: скасовує=%v, чекали %v", c.what, got, c.cancel)
		}
	}

	// Погашений борг не скасовує нічого: гасити нема чого.
	closed := with(inst, DebtFeeCancel)
	closed.ClosedDate = "2026-09-01"
	if DebtPrepayCancels(closed) {
		t.Error("погашений борг далі приймає дострокові гроші")
	}
}

func with(d Debt, onPrepay string) Debt {
	d.FeeOnPrepay = onPrepay
	return d
}
