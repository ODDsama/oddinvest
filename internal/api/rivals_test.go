package api

import (
	"context"
	"encoding/json"
	"math"
	"net/http"
	"testing"
	"time"

	money "github.com/Rhymond/go-money"

	"github.com/ODDsama/oddinvest/internal/domain"
	"github.com/ODDsama/oddinvest/internal/engine"
	"github.com/ODDsama/oddinvest/internal/nbu"
	"github.com/ODDsama/oddinvest/internal/store"
)

// getRivals — відповідь ручки на одному рівні.
func getRivals(t *testing.T, base, level string) engine.RivalsResp {
	t.Helper()
	var out engine.RivalsResp
	_, body := do(t, "GET", base+"/api/rivals?level="+level, "")
	if err := json.Unmarshal([]byte(body), &out); err != nil {
		t.Fatalf("rivals %s: %v: %s", level, err, body)
	}
	return out
}

// openWindow — перший добовий знімок, від якого починається порівняння.
//
// Без нього порівнювати нема з чим за побудовою: вікно починається з нього.
// Тому знімок стоїть у КОЖНОМУ тесті нижче — це
// не декорація набору, а умова існування відповіді.
func openWindow(t *testing.T, st *store.Store, on domain.Date, sn store.Snapshot) {
	t.Helper()
	sn.Date = on
	if err := st.SaveSnapshot(context.Background(), sn); err != nil {
		t.Fatal(err)
	}
}

// twoRatePoints — курс торік і сьогодні, щоб валютні суперники мали чим
// жити.
func twoRatePoints(t *testing.T, st *store.Store, code string, thenE4, nowE4 int64) {
	t.Helper()
	ctx := context.Background()
	if err := st.SaveRate(ctx, code, thenE4, "2025-01-01"); err != nil {
		t.Fatal(err)
	}
	if err := st.SaveRate(ctx, code, nowE4, domain.NewDate(time.Now())); err != nil {
		t.Fatal(err)
	}
}

// fundOp — рух на межі інструмента без жодних виплат: купівля сертифікатів
// — гроші зайшли в портфель, продаж — вийшли. Доти бенчмарк годувався
// журналом поповнень рахунку; рахунків більше немає (ревізія 2026-10-03),
// і зовнішніми грошима портфеля став сам рух на межі інструмента. Фонд без
// дивідендів зручний тим, що нетто тут рівно записана сума.
func fundOp(t *testing.T, st *store.Store, on domain.Date, kind domain.FundOpKind, amount int64) {
	t.Helper()
	if _, err := st.AddFundOp(context.Background(), domain.FundOp{Date: on, Fund: "Тест",
		Kind: kind, Qty: 10, Amount: amount, Currency: "UAH"}); err != nil {
		t.Fatal(err)
	}
}

// «Гривня під матрацом» — це сума внесків, і вона ж in_uah.
//
// Сторож зібраності потоку на рівні ручки: 10 000 + 10 000 внесених — це
// 20 000 незалежно від того, що з ними сталось далі.
func TestRivalsUAHCashEqualsContributions(t *testing.T) {
	srv, st := testServer(t)
	twoRatePoints(t, st, "USD", 400000, 400000)
	openWindow(t, st, "2025-06-01", store.Snapshot{})
	for _, on := range []domain.Date{"2025-06-15", domain.NewDate(time.Now())} {
		fundOp(t, st, on, domain.FundBuy, 1_000_000)
	}
	rv := getRivals(t, srv.URL, engine.LevelPortfolio)
	cash := rv.Row(domain.RivalUAHCash)
	if math.Abs(cash.TerminalUAH.Major()-20000) > 0.01 {
		t.Errorf("сума внесків = %.2f, очікували 20 000", cash.TerminalUAH.Major())
	}
	if math.Abs(rv.InUAH.Major()-cash.TerminalUAH.Major()) > 0.005 {
		t.Errorf("in_uah (%.2f) мусить дорівнювати гривні під матрацом (%.2f)",
			rv.InUAH.Major(), cash.TerminalUAH.Major())
	}
}

// Курс НБУ на завтра вже в базі: мій капітал рахується ним, тож і суперник
// мусить — і купуючи долар сьогодні, і оцінюючи його ввечері. Інакше
// долар, відкладений доларом, «вигравав» би в себе самого.
func TestRivalsPriceTodayLikeTheDocument(t *testing.T) {
	srv, st := testServer(t)
	ctx := context.Background()
	today := domain.NewDate(time.Now())
	twoRatePoints(t, st, "USD", 400000, 400000)
	if err := st.SaveRate(ctx, "USD", 440000, today.AddDays(1)); err != nil {
		t.Fatal(err)
	}
	openWindow(t, st, today.AddDays(-3), store.Snapshot{})
	if _, err := st.AddReserveOp(ctx, store.ReserveOp{
		Date: today, Amount: 1_000_00, Currency: "USD", Place: "готівка"}); err != nil {
		t.Fatal(err)
	}
	rv := getRivals(t, srv.URL, engine.LevelAll)
	usd := rv.Row(domain.RivalUSDCash)
	if rv.ActualUAH.Major() != 44_000 || usd.TerminalUAH.Major() != 44_000 || rv.InUAH.Major() != 44_000 {
		t.Errorf("маю %.0f, доларом %.0f, внесено %.0f — усі три мусять бути 44 000",
			rv.ActualUAH.Major(), usd.TerminalUAH.Major(), rv.InUAH.Major())
	}
}

// ІНВАРІАНТ ДВОХ РІВНІВ: різниця баз — це рівно подушка, цілі й пенсійний,
// і різниця внесків — рівно ті самі три журнали.
//
// Саме він робить законним читання двох чисел поруч. Якби рівні збирались
// із різних доданків, «усі гроші мінус портфель» не означало б нічого, а
// виглядало б осмислено.
func TestRivalsLevelGapEqualsThreeJournals(t *testing.T) {
	srv, st := testServer(t)
	ctx := context.Background()
	twoRatePoints(t, st, "USD", 400000, 400000)
	openWindow(t, st, "2025-06-01", store.Snapshot{})

	fundOp(t, st, "2025-06-15", domain.FundBuy, 1_000_000)
	// Подушка й ціль — власними журналами, повз інструменти (саме так їх і
	// заводить застосунок).
	if _, err := st.AddReserveOp(ctx, store.ReserveOp{
		Date: "2025-07-01", Amount: 500_000, Currency: "UAH", Place: "готівка"}); err != nil {
		t.Fatal(err)
	}
	gid, err := st.AddGoal(ctx, store.Goal{Name: "Авто", TargetAmount: 10_000_000, Currency: "UAH"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.AddGoalOp(ctx, store.GoalOp{
		GoalID: gid, Date: "2025-07-02", Amount: 300_000, Currency: "UAH"}); err != nil {
		t.Fatal(err)
	}

	one := getRivals(t, srv.URL, engine.LevelPortfolio)
	all := getRivals(t, srv.URL, engine.LevelAll)

	// Внески: 10 000 проти 10 000 + 5 000 + 3 000.
	gapIn := all.InUAH.Major() - one.InUAH.Major()
	if math.Abs(gapIn-8000) > 0.01 {
		t.Errorf("різниця внесків = %.2f, а три журнали дають 8 000", gapIn)
	}
	// Бази: те саме, бо в цьому наборі подушка й ціль лежать грішми.
	gapBase := all.ActualUAH.Major() - one.ActualUAH.Major()
	if math.Abs(gapBase-8000) > 0.01 {
		t.Errorf("різниця баз = %.2f, а подушка+ціль дають 8 000", gapBase)
	}
	if all.LevelLabel != "Усі гроші" || one.LevelLabel != "Портфель" {
		t.Errorf("рівні мусять називатись: %q / %q", one.LevelLabel, all.LevelLabel)
	}
}

// Накопичений купон — теж мої гроші, і на обох рівнях: папір куплено разом із
// ним, тож у внесеному він сидить.
//
// Доти «портфель» його губив: різниця рівнів була більша за резерв, цілі й
// пенсійний рівно на купон, а картка писала, що я програю ринковій ОВДП, хоч я
// був попереду.
func TestRivalsPortfolioCountsAccrued(t *testing.T) {
	srv, st := testServer(t)
	ctx := t.Context()
	seed(t, st)
	today := domain.NewDate(time.Now())
	on := today.AddDays(-30)
	openWindow(t, st, on, store.Snapshot{})
	if _, err := st.AddLot(ctx, domain.Lot{ISIN: "UA4000227748", Qty: 40,
		PricePerBond: money.New(1000_00, money.UAH), BuyDate: on, Channel: "nord"}); err != nil {
		t.Fatal(err)
	}
	fundOp(t, st, on, domain.FundBuy, 5_000_00)
	if _, err := st.AddTermDeposit(ctx, domain.Deposit{Bank: "ПРУТ", Currency: "UAH", Principal: 20_000_00,
		RateBP: 1400, OpenDate: on, MaturityDate: on.AddMonths(12), Payout: domain.PayoutEnd}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.AddReserveOp(ctx, store.ReserveOp{Date: on, Amount: 7_000_00, Currency: "UAH", Place: "готівка"}); err != nil {
		t.Fatal(err)
	}
	goal, err := st.AddGoal(ctx, store.Goal{Name: "Авто", TargetAmount: 100_000_00, Currency: "UAH"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.AddGoalOp(ctx, store.GoalOp{GoalID: goal, Date: on, Amount: 3_000_00, Currency: "UAH"}); err != nil {
		t.Fatal(err)
	}
	npf, err := st.AddNPFAccount(ctx, domain.NPFAccount{Name: "Дивокрай", Currency: "UAH", Nav: 3_000_000, NavDate: on})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.AddNPFOp(ctx, domain.NPFOp{NPFID: npf, Date: on, Units: 300_000_000, Amount: 900_00}); err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Accrued         float64 `json:"accrued_uah"`
		DepositsAccrued float64 `json:"deposits_accrued_uah"`
		Reserve         float64 `json:"reserve_uah"`
		Goals           float64 `json:"goals_uah"`
		NPF             float64 `json:"npf_uah"`
	}
	_, body := do(t, "GET", srv.URL+"/api/summary", "")
	if err := json.Unmarshal([]byte(body), &doc); err != nil {
		t.Fatal(err)
	}
	if doc.Accrued <= 0 || doc.DepositsAccrued <= 0 || doc.Reserve <= 0 || doc.Goals <= 0 || doc.NPF <= 0 {
		t.Fatalf("фікстура не перевіряє всіх доданків: %+v", doc)
	}
	one, all := getRivals(t, srv.URL, engine.LevelPortfolio), getRivals(t, srv.URL, engine.LevelAll)
	if got, want := all.ActualUAH.Major()-one.ActualUAH.Major(), doc.Reserve+doc.Goals+doc.NPF; math.Abs(got-want) > 0.02 {
		t.Errorf("різниця рівнів %.2f, а резерв, цілі й НПФ — %.2f (накопичений купон %.2f)", got, want, doc.Accrued)
	}
}

// Мої гроші на кожен день — з журналів, а не зі знімків. Перший знімок порожній, хоч
// папір і вклад куплено давніше (занесли їх згодом), а другий зроблено серед дня і
// куплене того дня вже містить. Від знімків перше читалось би заробітком, а друге
// лягло б супернику двічі.
func TestRivalsCountMoneyByItsDates(t *testing.T) {
	srv, st := testServer(t)
	seed(t, st)
	twoRatePoints(t, st, "USD", 400000, 400000)
	today := domain.NewDate(time.Now())
	old, first := today.AddDays(-40), today.AddDays(-20)
	if resp, body := do(t, "POST", srv.URL+"/api/lots",
		`{"isin":"UA4000227748","qty":10,"price_per_bond":"1000.00","buy_date":"`+string(old)+`","channel":"nord"}`); resp.StatusCode != http.StatusCreated {
		t.Fatalf("лот: %d %s", resp.StatusCode, body)
	}
	dep := domain.Deposit{Bank: "ПРУТ", Currency: "UAH", Principal: 5_000_00, RateBP: 1400, TaxBP: domain.TaxBPByLaw,
		OpenDate: old, MaturityDate: old.AddMonths(12), Payout: domain.PayoutEnd}
	if _, err := st.AddTermDeposit(t.Context(), dep); err != nil {
		t.Fatal(err)
	}
	fundOp(t, st, first.AddDays(1), domain.FundBuy, 1_000_00)
	openWindow(t, st, first, store.Snapshot{})
	openWindow(t, st, first.AddDays(1), store.Snapshot{NominalUAHEq: 10_000_00, DepositsUAH: 5_000_00, FundsUAH: 1_000_00, AccruedUAH: -1})

	pays, err := st.PaymentsFor(t.Context(), []string{"UA4000227748"})
	if err != nil {
		t.Fatal(err)
	}
	// Тіло 10 000 + 5 000 і накопичене на день on, грн.
	held := func(on domain.Date) float64 {
		acc, err := domain.EstimateAccrued(pays, "UA4000227748", on)
		if err != nil || acc.Amount() <= 0 || dep.AccruedNet(on) <= 0 {
			t.Fatalf("накопичене на %s: купон %v, вклад %d, %v", on, acc, dep.AccruedNet(on), err)
		}
		return 15_000 + float64(10*acc.Amount()+dep.AccruedNet(on))/100
	}
	open := held(first.AddDays(-1))
	for _, level := range []string{engine.LevelPortfolio, engine.LevelAll} {
		rv := getRivals(t, srv.URL, level)
		for _, c := range []struct {
			what      string
			got, want float64
		}{
			{"відкриття", rv.OpenUAH.Major(), open},
			{"зайшло в гру", rv.InUAH.Major(), open + 1_000},
			{"перший день", rv.Actual[0].Major(), held(first)},
			{"день купівлі фонду", rv.Actual[1].Major(), held(first.AddDays(1)) + 1_000},
			{"проти матраца", rv.Row(domain.RivalUAHCash).DiffUAH.Major(), held(today) - open},
		} {
			if math.Abs(c.got-c.want) > 0.02 {
				t.Errorf("%s, %s: %.2f, чекали %.2f", level, c.what, c.got, c.want)
			}
		}
	}
}

// Валюта, що лежала до першого дня, входить у порівняння курсом ТОГО Ж дня, яким
// її дістають суперники. Курс дня напередодні лишив би всю різницю курсів моїм
// виграшем — і назавжди, бо відкриття далі не міняється.
func TestRivalsOpenAtTheRateRivalsBuyAt(t *testing.T) {
	srv, st := testServer(t)
	first := domain.NewDate(time.Now()).AddDays(-5)
	for on, e4 := range map[domain.Date]int64{first.AddDays(-30): 440000, first: 450000} {
		if err := st.SaveRate(t.Context(), "USD", e4, on); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := st.AddReserveOp(t.Context(), store.ReserveOp{
		Date: first.AddDays(-60), Amount: 1_000_00, Currency: "USD", Place: "готівка"}); err != nil {
		t.Fatal(err)
	}
	openWindow(t, st, first, store.Snapshot{})
	rv := getRivals(t, srv.URL, engine.LevelAll)
	if rv.OpenUAH.Major() != 45_000 || rv.Row(domain.RivalUSDCash).DiffUAH.Major() != 0 {
		t.Errorf("на початку %.0f, проти долара %+.0f — чекали 45 000 і 0",
			rv.OpenUAH.Major(), rv.Row(domain.RivalUSDCash).DiffUAH.Major())
	}
}

// Папір, якого немає в довіднику, не стоїть по жоден бік порівняння: вартості
// його застосунок не знає, і внесок без неї весь читався б утратою. Названо його
// в примітці — і тоді, коли крім нього порівнювати нема чого.
func TestRivalsLeaveOutPaperWithoutNominal(t *testing.T) {
	srv, st := testServer(t)
	twoRatePoints(t, st, "USD", 400000, 400000)
	first := domain.NewDate(time.Now()).AddDays(-3)
	openWindow(t, st, first, store.Snapshot{})
	if _, err := st.AddReserveOp(t.Context(), store.ReserveOp{
		Date: first.AddDays(-30), Amount: 5_000_00, Currency: "UAH", Place: "готівка"}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.AddLot(t.Context(), domain.Lot{ISIN: "UA4000999999", Qty: 10,
		PricePerBond: money.New(1010_00, money.UAH), BuyDate: first.AddDays(1), Channel: "nord"}); err != nil {
		t.Fatal(err)
	}
	const note = "Без паперів, яких немає в довіднику НБУ (UA4000999999): скільки вони варті, невідомо"
	all, one := getRivals(t, srv.URL, engine.LevelAll), getRivals(t, srv.URL, engine.LevelPortfolio)
	if in, diff := all.InUAH.Major(), all.Row(domain.RivalUAHCash).DiffUAH.Major(); in != 5_000 || diff != 0 || all.Note != note {
		t.Errorf("усі гроші: зайшло %.0f, проти матраца %+.0f, примітка %q", in, diff, all.Note)
	}
	if one.Why == "" || one.Note != note {
		t.Errorf("портфель: причина %q, примітка %q", one.Why, one.Note)
	}
}

// Вклад резерву чи цілі на рівні «портфель» не існує: ні в тому, що є, ні в
// тому, що внесено.
//
// Доти його тіло стояло у внесеному й не стояло у вартості, тож кожна
// відкладена тисяча читалась як тисяча, втрачена рішеннями.
func TestRivalsEarmarkedDepositIsNotPortfolioMoney(t *testing.T) {
	srv, st := testServer(t)
	ctx := context.Background()
	twoRatePoints(t, st, "USD", 400000, 400000)
	openWindow(t, st, "2025-06-01", store.Snapshot{})
	fundOp(t, st, "2025-06-15", domain.FundBuy, 1_000_000)
	goal, err := st.AddGoal(ctx, store.Goal{Name: "Авто", TargetAmount: 10_000_000, Currency: "UAH"})
	if err != nil {
		t.Fatal(err)
	}
	today := domain.NewDate(time.Now())
	for _, d := range []domain.Deposit{{IsReserve: true}, {GoalID: goal}} {
		one, all := getRivals(t, srv.URL, engine.LevelPortfolio), getRivals(t, srv.URL, engine.LevelAll)
		d.Bank, d.Currency, d.Principal, d.RateBP = "ПРУТ", "UAH", 5_000_00, 1200
		d.OpenDate, d.MaturityDate, d.Payout = today, today.AddMonths(12), domain.PayoutEnd
		if _, err := st.AddTermDeposit(ctx, d); err != nil {
			t.Fatal(err)
		}
		one2, all2 := getRivals(t, srv.URL, engine.LevelPortfolio), getRivals(t, srv.URL, engine.LevelAll)
		if one2.InUAH != one.InUAH || one2.ActualUAH != one.ActualUAH {
			t.Errorf("портфель: внесено %v → %v, є %v → %v — вклад %+v його не стосується",
				one.InUAH, one2.InUAH, one.ActualUAH, one2.ActualUAH, d)
		}
		if in, act := all2.InUAH.Minor()-all.InUAH.Minor(), all2.ActualUAH.Minor()-all.ActualUAH.Minor(); in != 5_000_00 || act != 5_000_00 {
			t.Errorf("усі гроші: внесено +%d, є +%d — чекали по 500000", in, act)
		}
	}
}

// Переказ між журналами НЕ створює нових грошей.
//
// Окремої сутності переказу в застосунку немає — він записується парою
// «вихід з інструмента + рух подушки», — і саме на цьому стоїть право
// підсумувати журнали. Без цієї властивості рівень «усі гроші» роздувався б
// на кожному перекладанні з портфеля під матрац, лишаючись правдоподібним.
func TestRivalsTransferIsNotContribution(t *testing.T) {
	srv, st := testServer(t)
	ctx := context.Background()
	twoRatePoints(t, st, "USD", 400000, 400000)
	openWindow(t, st, "2025-06-01", store.Snapshot{})

	fundOp(t, st, "2025-06-15", domain.FundBuy, 1_000_000)
	before := getRivals(t, srv.URL, engine.LevelAll).InUAH

	// Продали сертифікатів на 4 000 ₴ і поклали їх під матрац.
	fundOp(t, st, "2025-07-01", domain.FundSell, 400_000)
	if _, err := st.AddReserveOp(ctx, store.ReserveOp{
		Date: "2025-07-01", Amount: 400_000, Currency: "UAH", Place: "готівка"}); err != nil {
		t.Fatal(err)
	}
	after := getRivals(t, srv.URL, engine.LevelAll).InUAH

	if math.Abs(after.Major()-before.Major()) > 0.01 {
		t.Errorf("переказ додав %.2f нових грошей, а мав нуль (було %.2f, стало %.2f)",
			after.Major()-before.Major(), before.Major(), after.Major())
	}
}

// Ринковий суперник бере рівень розміщення Мінфіну на дату внеску.
func TestRivalsOVDPUsesAuctionLevel(t *testing.T) {
	srv, st := testServer(t)
	ctx := context.Background()
	twoRatePoints(t, st, "USD", 400000, 400000)
	if err := st.SaveAuctions(ctx, []nbu.Auction{{
		Date: "2025-01-10", Num: "1", ISIN: "UA4000000001", Currency: "UAH",
		Bucket: engine.RivalOVDPBucket, DaysToRepay: 365, IncomeBP: 1500,
	}}); err != nil {
		t.Fatal(err)
	}
	// Рік тому рівно: 100 000 ₴ під 15% мали стати ≈115 000 ₴.
	yearAgo := domain.NewDate(time.Now().AddDate(-1, 0, 0))
	openWindow(t, st, yearAgo.AddDays(-1), store.Snapshot{})
	fundOp(t, st, yearAgo, domain.FundBuy, 10_000_000)
	rv := getRivals(t, srv.URL, engine.LevelPortfolio)
	ovdp := rv.Row(domain.RivalOVDPMarket)
	if ovdp.Why != "" {
		t.Fatalf("рівень розміщення є, а суперник мовчить: %s", ovdp.Why)
	}
	if ovdp.TerminalUAH.Major() < 114_500 || ovdp.TerminalUAH.Major() > 115_500 {
		t.Errorf("рік під 15%% мав дати ≈115 000, а маємо %.2f", ovdp.TerminalUAH.Major())
	}
	if rv.OVDPBucket != engine.RivalOVDPBucket {
		t.Errorf("строк суперника мусить бути названий у відповіді, а маємо %q", rv.OVDPBucket)
	}
}

// Без історії аукціонів ринковий суперник мовчить із причиною, а не
// показує нуль: нуль на графіку читався б як «ринок нічого не платив».
func TestRivalsOVDPSilentWithoutAuctions(t *testing.T) {
	srv, st := testServer(t)
	twoRatePoints(t, st, "USD", 400000, 400000)
	openWindow(t, st, "2025-06-01", store.Snapshot{})
	fundOp(t, st, "2025-06-15", domain.FundBuy, 1_000_000)
	ovdp := getRivals(t, srv.URL, engine.LevelPortfolio).Row(domain.RivalOVDPMarket)
	if ovdp.Why == "" {
		t.Fatal("без жодного аукціону суперник мусив назвати причину мовчання")
	}
	if len(ovdp.PointsDiff) != 0 || ovdp.TerminalUAH.Major() != 0 {
		t.Errorf("мовчазний суперник не має віддавати чисел: точок %d, термінал %.2f",
			len(ovdp.PointsDiff), ovdp.TerminalUAH.Major())
	}
}

// Крива факту й криві суперників стоять на ОДНІЙ сітці.
//
// Різна довжина намалювала б зсув у часі як розбіжність у грошах — те
// саме, від чого DaysGrid і живе в domain поруч із рушієм.
func TestRivalsCurvesShareOneGrid(t *testing.T) {
	srv, st := testServer(t)
	twoRatePoints(t, st, "USD", 400000, 400000)
	openWindow(t, st, "2025-06-01", store.Snapshot{})
	fundOp(t, st, "2025-06-15", domain.FundBuy, 1_000_000)
	rv := getRivals(t, srv.URL, engine.LevelPortfolio)
	if rv.DayCount != len(rv.Days) || len(rv.Actual) != len(rv.Days) {
		t.Fatalf("сітка %d, дат %d, факту %d", rv.DayCount, len(rv.Days), len(rv.Actual))
	}
	for _, row := range rv.Rivals {
		if row.Why != "" {
			continue
		}
		if len(row.PointsDiff) != len(rv.Days) {
			t.Errorf("%s: точок %d при сітці %d", row.Key, len(row.PointsDiff), len(rv.Days))
		}
	}
	if rv.Days[len(rv.Days)-1] != string(domain.NewDate(time.Now())) {
		t.Errorf("сітка мусить доходити до сьогодні, а закінчується %s", rv.Days[len(rv.Days)-1])
	}
	if rv.Young {
		t.Error("рік історії вже не молодий: прапорець вмикає прозу про момент входу, і тут вона зайва")
	}
}

// Порожня база — не привід малювати нулі: без жодного внеску порівнювати
// нема з чим, і відповідь мусить це сказати, а не показати чотири нулі.
func TestRivalsEmptyBaseSaysNothingToCompare(t *testing.T) {
	srv, _ := testServer(t)
	rv := getRivals(t, srv.URL, engine.LevelPortfolio)
	if rv.Flows != 0 || rv.DayCount != 0 || len(rv.Rivals) != 0 {
		t.Errorf("на порожній базі: рухів %d, днів %d, суперників %d — усе мало бути нулем",
			rv.Flows, rv.DayCount, len(rv.Rivals))
	}
	if rv.Why == "" {
		t.Error("порожнеча мусить бути названою: чотири нулі читались би як «усе втрачено»")
	}
}

// Невідомий рівень — помилка запиту, а не тихий портфель: інакше
// одруківка в адресі показувала б не ті гроші, і мовчки.
func TestRivalsRejectsUnknownLevel(t *testing.T) {
	srv, _ := testServer(t)
	res, _ := do(t, "GET", srv.URL+"/api/rivals?level=everything", "")
	if res.StatusCode != http.StatusBadRequest {
		t.Errorf("невідомий рівень мав дати 400, а дав %d", res.StatusCode)
	}
}

// Рух У САМ ДЕНЬ відкриття вікна рахується, а не зникає.
//
// Добовий знімок кладеться о 06:10 Києва, тобто описує ранок дня, а не
// його кінець; операції люди вносять удень. Перше формулювання відсікало
// потоки «<= відкриття» — і мовчки з'їдало все, зроблене першого дня
// після сніданку. Гроші, що зникають без сліду, роблять портфель кращим,
// ніж він є, і саме тому це окремий тест, а не рядок в іншому.
func TestRivalsOpeningDayFlowCounts(t *testing.T) {
	srv, st := testServer(t)
	twoRatePoints(t, st, "USD", 400000, 400000)
	openWindow(t, st, "2025-06-01", store.Snapshot{})
	fundOp(t, st, "2025-06-01", domain.FundBuy, 700_000)
	rv := getRivals(t, srv.URL, engine.LevelPortfolio)
	if math.Abs(rv.InUAH.Major()-7000) > 0.01 {
		t.Errorf("у грі %.2f ₴, а внесок дня відкриття — 7 000 ₴", rv.InUAH.Major())
	}
	if rv.Flows != 1 {
		t.Errorf("рухів %d, а мав бути один", rv.Flows)
	}
}

// Вікно без жодних грошей мовчить, а не показує чотири нулі.
//
// Так виглядає перший день життя бази: демон кладе знімок одразу, а
// грошей ще немає. Нулі в таблиці читаються як «усе втрачено» — тобто
// найгірша з можливих відповідей на «нічого не сталось».
func TestRivalsEmptyWindowSaysNothingToCompare(t *testing.T) {
	srv, st := testServer(t)
	twoRatePoints(t, st, "USD", 400000, 400000)
	openWindow(t, st, domain.NewDate(time.Now()), store.Snapshot{})
	rv := getRivals(t, srv.URL, engine.LevelPortfolio)
	if rv.Why == "" {
		t.Fatal("порожнє вікно мусить бути назване, а не показане нулями")
	}
	if len(rv.Rivals) != 0 {
		t.Errorf("суперників %d, а мало бути нуль", len(rv.Rivals))
	}
}

// Остання точка кривої різниці дорівнює числу в таблиці.
//
// Крива й таблиця відповідають на одне питання, і розійтись їм не можна:
// на екрані вони стоять поруч, тож розбіжність читалась би не як помилка,
// а як два різні факти.
func TestRivalsDiffCurveEndsAtDiffNumber(t *testing.T) {
	srv, st := testServer(t)
	twoRatePoints(t, st, "USD", 250000, 500000)
	openWindow(t, st, "2025-06-01", store.Snapshot{})
	fundOp(t, st, "2025-06-15", domain.FundBuy, 1_000_000)
	rv := getRivals(t, srv.URL, engine.LevelPortfolio)
	for _, r := range rv.Rivals {
		if r.Why != "" {
			continue
		}
		if len(r.PointsDiff) != rv.DayCount {
			t.Errorf("%s: точок різниці %d при сітці %d", r.Key, len(r.PointsDiff), rv.DayCount)
			continue
		}
		last := r.PointsDiff[len(r.PointsDiff)-1]
		if math.Abs(last.Major()-r.DiffUAH.Major()) > 0.01 {
			t.Errorf("%s: кінець кривої %.2f, а в таблиці %.2f", r.Key, last.Major(), r.DiffUAH.Major())
		}
	}
}
