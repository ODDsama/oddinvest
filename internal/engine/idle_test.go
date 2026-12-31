package engine

import (
	"context"
	"testing"
	"time"

	money "github.com/Rhymond/go-money"

	"github.com/ODDsama/oddinvest/internal/domain"
	"github.com/ODDsama/oddinvest/internal/store"
)

// Що з'їдає «дохід чекає», а що ні. Дні — січень і лютий 2026; долар коштував 40 до
// двадцятого січня і 44 після.
func TestIdleIncomeRules(t *testing.T) {
	const uah, usd = money.UAH, money.USD
	day := dayRates{books: map[string]*presenter{usd: {quotes: domain.Quotes{{On: "2026-01-01", V: 40}, {On: "2026-01-20", V: 44}}}}}
	on := func(d string) domain.Date { return domain.Date("2026-" + d) }
	paid := func(d string, v int64, cur string) moneyMove {
		return moneyMove{Date: on(d), Amount: -v, Currency: cur, Income: true}
	}
	bought := func(d string, v int64) moneyMove {
		return moneyMove{Date: on(d), Amount: v, New: v, Currency: uah}
	}
	// Рух резерву чи цілі: плюс — поповнення, мінус — зняття.
	put := func(d string, v int64, cur string) moneyMove {
		return moneyMove{Date: on(d), Amount: v, Currency: cur, Aside: true}
	}
	// Погашене (виплата) й продане (не виплата) з купленого за готівку резерву.
	redeemed := func(d string, v int64) moneyMove {
		return moneyMove{Date: on(d), Amount: -v, Back: v, Currency: uah, Income: true}
	}
	sold := func(d string, v int64) moneyMove {
		return moneyMove{Date: on(d), Amount: -v, Back: v, Currency: uah}
	}
	coupon := paid("01-05", 1_000_00, uah)

	for _, c := range []struct {
		name  string
		moves []moneyMove
		want  int64 // мінорні валюти того, що лишилось
	}{
		{"нічого не купували", []moneyMove{coupon}, 1_000_00},
		{"купували без доходу", []moneyMove{bought("01-05", 700_00)}, 0},
		// Купон замалий, щоб купити щось сам: покупка робиться зі своїми грішми, і
		// купон у неї входить.
		{"папір, дорожчий за купон", []moneyMove{coupon, bought("01-06", 45_000_00)}, 0},
		{"папір того самого дня", []moneyMove{bought("01-05", 1_000_00), coupon}, 0},
		{"папір до купона", []moneyMove{coupon, bought("01-04", 45_000_00)}, 1_000_00},
		{"кілька покупок", []moneyMove{coupon, paid("02-01", 2_000_00, uah), paid("03-01", 3_000_00, uah),
			bought("02-15", 2_500_00)}, 3_500_00},
		{"проданий папір доходом не є", []moneyMove{coupon, {Date: on("01-20"), Amount: -50_000_00, Currency: uah},
			bought("01-25", 400_00)}, 600_00},
		// Переставлене між фондами вже було вкладене: новою є лише доплата.
		{"конвертація фонду з доплатою 200", []moneyMove{coupon, {Date: on("01-20"), Amount: -9_000_00, Currency: uah},
			{Date: on("01-20"), Amount: 9_200_00, New: 200_00, Currency: uah}}, 800_00},

		{"поповнення резерву", []moneyMove{coupon, put("01-06", 700_00, uah)}, 300_00},
		{"поповнення того самого дня", []moneyMove{put("01-05", 700_00, uah), coupon}, 300_00},
		{"зарплата, більша за купон", []moneyMove{coupon, put("01-06", 20_000_00, uah)}, 0},
		{"поповнення до купона", []moneyMove{coupon, put("01-04", 700_00, uah)}, 1_000_00},
		// Вклад резерву за нові гроші теж має New: з'їдає він раз, а не двічі.
		{"вклад резерву за нові гроші", []moneyMove{coupon,
			{Date: on("01-06"), Amount: 700_00, New: 700_00, Currency: uah, Aside: true}}, 300_00},
		{"зняття", []moneyMove{coupon, put("01-06", -700_00, uah)}, 1_000_00},
		{"зняли, а назавтра поклали", []moneyMove{coupon, put("01-06", -700_00, uah), put("01-07", 700_00, uah)}, 300_00},

		{"з місця на місце чи в ціль", []moneyMove{coupon, put("01-06", 700_00, uah), put("01-06", -700_00, uah)}, 1_000_00},
		{"переклали 700 і доклали 200", []moneyMove{coupon, put("01-06", -700_00, uah), put("01-06", 900_00, uah)}, 800_00},
		{"зняли з резерву й відкрили його ж вклад", []moneyMove{coupon, put("01-06", -700_00, uah),
			{Date: on("01-06"), Amount: 700_00, New: 700_00, Currency: uah, Aside: true}}, 1_000_00},
		// 4 000 ₴ стали 100 $ за курсом того дня. За сьогоднішнім вийшло б, що резерв
		// поповнили на 400 ₴.
		{"гривня резерву на долари", []moneyMove{coupon, put("01-06", -4_000_00, uah), put("01-06", 100_00, usd)}, 1_000_00},

		{"доларовий купон у доларовий резерв за іншим курсом",
			[]moneyMove{paid("01-05", 100_00, usd), put("01-25", 100_00, usd)}, 0},
		{"гривневий купон у долари", []moneyMove{paid("01-05", 4_000_00, uah), put("01-06", 50_00, usd)}, 2_000_00},
		{"доларовий купон у гривню", []moneyMove{paid("01-05", 100_00, usd), put("01-25", 1_100_00, uah)}, 75_00},

		// За готівку резерву: нових грошей немає, а поповнення того ж дня — є.
		{"папір за готівку резерву", []moneyMove{coupon, {Date: on("01-06"), Amount: 9_000_00, Currency: uah, Swap: true},
			{Date: on("01-06"), Amount: -9_000_00, Currency: uah, Aside: true, Swap: true}, put("01-06", 300_00, uah)}, 700_00},
		{"вклад під ціль за готівку резерву", []moneyMove{coupon,
			{Date: on("01-06"), Amount: 9_000_00, Currency: uah, Aside: true, Swap: true},
			{Date: on("01-06"), Amount: -9_000_00, Currency: uah, Aside: true, Swap: true}}, 1_000_00},
		{"лот, переведений у резерв", []moneyMove{coupon,
			{Date: on("01-06"), Amount: -9_000_00, Currency: uah, Origin: lotOrigin{Date: on("01-02"), Cost: 1}},
			{Date: on("01-06"), Amount: 9_000_00, Currency: uah, Aside: true, Origin: lotOrigin{Date: on("01-02"), Cost: 1}}}, 1_000_00},

		{"погашене повернулось у резерв", []moneyMove{coupon, redeemed("01-10", 5_000_00), put("01-12", 5_000_00, uah)}, 1_000_00},
		{"повернулась частина", []moneyMove{coupon, redeemed("01-10", 5_000_00), put("01-12", 2_000_00, uah)}, 4_000_00},
		{"повернулось і доклали 700", []moneyMove{coupon, redeemed("01-10", 5_000_00), put("01-12", 5_700_00, uah)}, 300_00},
		// Погашене давно в папері, і повертати нічого: відкладений купон — купон.
		{"погашене перевклали, а купон відклали", []moneyMove{redeemed("01-02", 5_000_00), bought("01-03", 5_000_00),
			coupon, put("01-06", 1_000_00, uah)}, 0},
		{"продане повернулось у резерв", []moneyMove{coupon, sold("01-10", 5_000_00), put("01-12", 5_000_00, uah)}, 1_000_00},
		{"продане повернулось, а папір куплено на купон", []moneyMove{coupon, sold("01-10", 5_000_00),
			bought("01-11", 400_00), put("01-12", 5_000_00, uah)}, 600_00},
		// Повертаються ті самі гроші: гривня за продані долари — своє поповнення.
		{"продали за долари, а відклали гривню", []moneyMove{coupon,
			{Date: on("01-10"), Amount: -500_00, Back: 500_00, Currency: usd}, put("01-12", 700_00, uah)}, 300_00},
		{"продане перевклали, а купон відклали", []moneyMove{sold("01-02", 5_000_00), bought("01-03", 5_000_00),
			coupon, put("01-06", 1_000_00, uah)}, 0},
	} {
		var got int64
		for _, m := range idleIncome(c.moves, "", day) {
			got += m.Amount
		}
		if got != c.want {
			t.Errorf("%s: чекає %d, а мало б %d", c.name, got, c.want)
		}
	}

	// «Місяць» рахує виплату курсом її дня, як і свій дохід, а не курсом кінця місяця.
	dollars := CashLog{day: day, moves: []moneyMove{paid("01-05", 100_00, usd), put("01-25", 25_00, usd)}}
	if got := dollars.Idle(on("01-01"), on("01-31")).Minor(); got != 3_000_00 {
		t.Errorf("з 100 $ відкладено 25: чекає %d, а мало б 3 000 ₴ — 75 $ по 40", got)
	}

	// Найстаріше — першим: з'їдено травневу виплату, червнева ціла й зі своєю датою.
	left := idleIncome([]moneyMove{paid("06-01", 300_00, uah), paid("05-01", 100_00, uah), put("07-01", 100_00, uah)}, "", day)
	if len(left) != 1 || left[0].Date != on("06-01") || left[0].Amount != 300_00 {
		t.Errorf("мала лишитись червнева виплата, лишилось %+v", left)
	}

	// Лютий питає лише про лютневі виплати. Погашене в січні й повернуте в лютому
	// лютневого купона не з'їдає, а перевкладене в січні повернутись не може.
	feb := paid("02-01", 800_00, uah)
	for _, c := range []struct {
		name  string
		moves []moneyMove
		want  int64
	}{
		{"січневе ще чекає", []moneyMove{coupon, feb}, 800_00},
		{"січневе погашення повернулось", []moneyMove{coupon, redeemed("01-30", 5_000_00), feb, put("02-02", 5_000_00, uah)}, 800_00},
		{"січневу покупку оплатив купон, а погашене повернулось", []moneyMove{coupon, redeemed("01-10", 5_000_00),
			bought("01-12", 1_000_00), feb, put("02-02", 5_000_00, uah)}, 800_00},
		{"його перевклали, а купон відклали", []moneyMove{redeemed("01-10", 5_000_00), bought("01-12", 5_000_00),
			feb, put("02-02", 800_00, uah)}, 0},
		{"відклали купон, а січневий ще чекає", []moneyMove{coupon, feb, put("02-02", 800_00, uah)}, 0},
	} {
		var got int64
		for _, m := range idleIncome(c.moves, "2026-02-01", day) {
			got += m.Amount
		}
		if got != c.want {
			t.Errorf("лютий, %s: чекає %d, а мало б %d", c.name, got, c.want)
		}
	}
}

// Вклад портфеля погасився вчора, 2 000 ₴ записано в резерв, 6 000 ₴ у ціль: чекає
// решта, і так само каже «рух грошей». Чого в портфель не додали, те доходу не чіпає.
func TestTopUpsLeaveTheRestWaiting(t *testing.T) {
	ctx := context.Background()
	st := testStore(t)
	e := New(st, testLogger())
	today := domain.NewDate(time.Now())
	must := func(id int64, err error) int64 {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	reserve := func(on domain.Date, minor int64, bank, place string) {
		t.Helper()
		must(st.AddReserveOp(ctx, store.ReserveOp{Date: on, Amount: minor, Currency: money.UAH, Bank: bank, Place: place}))
	}
	goal := must(st.AddGoal(ctx, store.Goal{Name: "Авто", TargetAmount: 900_000_00, Currency: money.UAH}))
	save := func(on domain.Date, minor int64) {
		t.Helper()
		must(st.AddGoalOp(ctx, store.GoalOp{GoalID: goal, Date: on, Amount: minor, Currency: money.UAH, Bank: "nord"}))
	}
	check := func(when string, want int64) {
		t.Helper()
		if got := mustState(t, e).UninvestedUAH.Minor(); got != want {
			t.Errorf("%s: дохід чекає %d, чекали %d", when, got, want)
		}
		log, err := e.CashEvents(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if got := log.Idle(today.AddDays(-5), today).Minor(); got != want {
			t.Errorf("%s: у «русі грошей» не пішло в діло %d, чекали %d", when, got, want)
		}
	}
	yesterday := today.AddDays(-1)
	dep := reserveDeposit("ПРУТ", 10_000_00, today.AddDays(-100), yesterday)
	dep.IsReserve = false
	must(st.AddTermDeposit(ctx, dep))
	reserve(today.AddDays(-2), 50_000_00, "nord", "") // раніше за погашення
	check("вклад погасився", 10_000_00)
	reserve(today, 2_000_00, "nord", "")
	check("у резерв", 8_000_00)
	save(today, 6_000_00)
	check("і в ціль", 2_000_00)

	reserve(yesterday, -20_000_00, "nord", "")
	reserve(yesterday, 15_000_00, "", "готівка")
	save(yesterday, 5_000_00)
	check("переклали з nord в готівку й у ціль", 2_000_00)
	reserve(today, -30_000_00, "nord", "")
	check("зняли більше, ніж того дня поклали", 10_000_00)
}

// Доларова виплата чекає доларами: те саме зведення, що рахує її сьогоднішнім курсом,
// знімає відкладене курсом дня поповнення.
func TestWaitingDollars(t *testing.T) {
	ctx := context.Background()
	st := testStore(t)
	e := New(st, testLogger())
	today := domain.NewDate(time.Now())
	for on, rate := range map[domain.Date]int64{today.AddDays(-60): 40_0000, today.AddDays(-2): 44_0000} {
		if err := st.SaveRate(ctx, money.USD, rate, on); err != nil {
			t.Fatal(err)
		}
	}
	dep := reserveDeposit("ПРУТ", 200_00, today.AddDays(-50), today.AddDays(-10))
	dep.IsReserve, dep.Currency = false, money.USD
	if _, err := st.AddTermDeposit(ctx, dep); err != nil {
		t.Fatal(err)
	}
	check := func(when string, want int64) {
		t.Helper()
		if got := mustState(t, e).UninvestedUAH.Minor(); got != want {
			t.Errorf("%s: чекає %d, чекали %d", when, got, want)
		}
	}
	check("вклад на 200 $ погасився", 8_800_00)
	for _, op := range []store.ReserveOp{
		{Date: today.AddDays(-5), Amount: 50_00, Currency: money.USD, Place: "сейф"},
		{Date: today.AddDays(-4), Amount: 2_000_00, Currency: money.UAH, Place: "сейф"},
	} {
		if _, err := st.AddReserveOp(ctx, op); err != nil {
			t.Fatal(err)
		}
	}
	check("50 $ і 2 000 ₴ (ще 50 $ по 40) відкладено", 4_400_00)
}
