package api

import (
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"strconv"
	"testing"
	"time"

	money "github.com/Rhymond/go-money"

	"github.com/ODDsama/oddinvest/internal/domain"
	"github.com/ODDsama/oddinvest/internal/engine"
	"github.com/ODDsama/oddinvest/internal/nbu"
	"github.com/ODDsama/oddinvest/internal/state"
	"github.com/ODDsama/oddinvest/internal/store"
)

// endsBody — «було → стало» і «внесено своїх» з /api/period, /api/year чи /api/digest.
type endsBody struct {
	Money struct {
		Own float64 `json:"own_uah"`
	} `json:"money"`
	Causes []struct {
		Key string  `json:"key"`
		UAH float64 `json:"uah"`
	} `json:"causes"`
	Structure *struct {
		From string `json:"from_date"`
		To   string `json:"to_date"`
		Rows []struct {
			Key                  string
			Before, After, Delta float64
		} `json:"rows"`
	} `json:"structure"`
}

func (b endsBody) row(key string) (before, after, delta float64) {
	for _, r := range b.Structure.Rows {
		if r.Key == key {
			return r.Before, r.After, r.Delta
		}
	}
	return 0, 0, 0
}

// Запис, внесений через кілька днів своєю справжньою датою, заробітком не стає — ні в
// «Місяці», ні в «Році», ні в «Що змінилось», ні в «за 30 днів», у будь-якій валюті
// й у будь-якому портфелі.
//
// Доти початок проміжку брався з добового знімка, а він знає лише те, що було занесено
// того дня: уся сума такої купівлі читалась заробітком, а продажу — втратою, і в
// «Місяці» та «Році» вже назавжди. У портфелі нижче не заробляє ніщо, тож наросле
// скрізь мусить бути нулем.
func TestLateRecordIsNotProfit(t *testing.T) {
	today := domain.NewDate(time.Now())
	first := domain.Date(string(today)[:8] + "01")
	old, late := first.AddDays(-800), first.AddDays(-3)
	const isin = "UA4000555555"
	for _, slug := range []string{store.MainSlug, "peer"} {
		t.Run(slug, func(t *testing.T) {
			srv, root := testHub(t)
			ctx := t.Context()
			must := func(_ any, err error) {
				t.Helper()
				if err != nil {
					t.Fatal(err)
				}
			}
			if resp, body := doP(t, "POST", srv.URL+"/api/portfolios", `{"slug":"peer","name":"Колега"}`, nil); resp.StatusCode != http.StatusCreated {
				t.Fatalf("портфель: %d %s", resp.StatusCode, body)
			}
			p, err := root.PortfolioBySlug(ctx, slug)
			must(p, err)
			st := root.For(p.ID)
			get := func(path string, out any) {
				t.Helper()
				resp, body := doP(t, "GET", srv.URL+"/api/"+path, "", inPortfolio(slug))
				if resp.StatusCode != http.StatusOK {
					t.Fatalf("%s: %d %s", path, resp.StatusCode, body)
				}
				must(nil, json.Unmarshal([]byte(body), out))
			}

			must(nil, root.SaveRate(ctx, money.USD, 400_000, old.AddDays(-30)))
			must(nil, root.ReplaceDirectory(ctx, []nbu.Security{{
				Bond:     domain.Bond{ISIN: isin, Nominal: money.New(1000_00, money.UAH), Maturity: today.AddMonths(24)},
				Payments: []domain.Payment{{ISIN: isin, PayDate: today.AddMonths(24), Type: domain.PayRedemption, PerBond: money.New(1000_00, money.UAH)}},
			}}, time.Now()))
			lot := domain.Lot{ISIN: isin, Qty: 10, PricePerBond: money.New(1000_00, money.UAH), BuyDate: old, Channel: "nord"}
			lot.ID, err = st.AddLot(ctx, lot)
			must(lot, err)
			fund := func(on domain.Date, kind domain.FundOpKind, qty int64) {
				t.Helper()
				must(st.AddFundOp(ctx, domain.FundOp{Date: on, Fund: "Тест", Kind: kind, Qty: qty, Amount: qty * 100_00, Currency: money.UAH}))
			}
			fund(old, domain.FundBuy, 100)
			npf, err := st.AddNPFAccount(ctx, domain.NPFAccount{Name: "Дивокрай", Currency: money.UAH, Nav: 3_000_000, NavDate: old})
			must(npf, err)
			goal, err := st.AddGoal(ctx, store.Goal{Name: "Авто", TargetAmount: 100_000_00, Currency: money.UAH})
			must(goal, err)
			reserve := func(on domain.Date, amount int64) {
				t.Helper()
				must(st.AddReserveOp(ctx, store.ReserveOp{Date: on, Amount: amount, Currency: money.UAH, Place: "готівка"}))
			}
			reserve(old, 20_000_00)

			// Знімки — такі, якими вони були: до запізнілих записів.
			var doc state.Doc
			get("summary", &doc)
			for _, on := range []domain.Date{domain.Date(string(late)[:4] + "-01-01").AddDays(-1), domain.Date(string(today)[:4] + "-01-01").AddDays(-1),
				first.AddDays(-33), first.AddDays(-1), today.AddDays(-30), today.AddDays(-7), today.AddDays(-1)} {
				must(nil, st.SaveSnapshot(ctx, store.SnapshotOf(on, &doc)))
			}

			paths := []string{"digest?window=1", "digest?window=7", "digest?window=30",
				"period?month=" + string(late)[:7], "period?month=" + string(today)[:7],
				"year?year=" + string(late)[:4], "year?year=" + string(today)[:4]}
			lateOwn := 0.0
			check := func(what string, own float64) {
				t.Helper()
				lateOwn += own
				for cur, rate := range map[string]float64{money.USD: 40, money.UAH: 1} {
					must(nil, st.SetSetting(ctx, engine.ReportCurrencyKey, cur))
					for _, path := range paths {
						var b endsBody
						get(path, &b)
						if b.Structure == nil {
							t.Fatalf("%s, %s: «було → стало» немає", what, path)
						}
						put := b.Money.Own
						for _, c := range b.Causes {
							if c.Key == "own" {
								put = c.UAH
							}
						}
						if _, _, delta := b.row("capital"); math.Abs(delta-put) > 0.03 {
							t.Errorf("%s, %s у %s: капітал %+.2f, внесено %+.2f — наросло %+.2f, а не заробляв ніхто",
								what, path, cur, delta, put, delta-put)
						}
						if path == paths[3] && math.Abs(put-lateOwn/rate) > 0.03 {
							t.Errorf("%s: у місяці запису внесено %.2f %s, чекали %.2f", what, put, cur, lateOwn/rate)
						}
					}
					var s struct {
						Delta struct {
							Delta   float64 `json:"delta_uah"`
							Contrib float64 `json:"contributed_uah"`
						} `json:"capital_delta_30"`
					}
					if get("summary", &s); math.Abs(s.Delta.Delta-s.Delta.Contrib) > 0.03 {
						t.Errorf("%s, за 30 днів у %s: %+.2f, з них внесено %+.2f", what, cur, s.Delta.Delta, s.Delta.Contrib)
					}
				}
			}

			check("без запізнілих", 0)
			fund(late, domain.FundBuy, 40)
			check("купівля сертифікатів", 4_000)
			fund(late, domain.FundSell, 15)
			check("продаж сертифікатів", -1_500)
			second := lot
			second.BuyDate, second.Qty = late, 6
			must(st.AddLot(ctx, second))
			check("купівля паперу", 6_000)
			must(st.AddSale(ctx, domain.Sale{LotID: lot.ID, SaleDate: late, Qty: 2, CleanPerBond: money.New(1000_00, money.UAH), Accrued: money.New(0, money.UAH)}))
			check("продаж паперу", -2_000)
			lot.IsReserve, lot.ReserveSince = true, late
			must(nil, st.UpdateLot(ctx, lot))
			check("папір переведено в резерв", 0)
			for name, d := range map[string]domain.Deposit{"вклад": {}, "вклад резерву": {IsReserve: true}, "вклад цілі": {GoalID: goal}} {
				d.Bank, d.Currency, d.Principal, d.Payout = "ПРУТ", money.UAH, 5_000_00, domain.PayoutEnd
				d.OpenDate, d.MaturityDate = late, today.AddMonths(12)
				must(st.AddTermDeposit(ctx, d))
				check(name, 5_000)
			}
			reserve(late, 7_000_00)
			check("поповнення резерву", 7_000)
			reserve(late, -3_000_00)
			check("зняття з резерву", -3_000)
			must(st.AddGoalOp(ctx, store.GoalOp{GoalID: goal, Date: late, Amount: 2_000_00, Currency: money.UAH, Place: "готівка"}))
			check("гроші в ціль", 2_000)
			must(st.AddNPFOp(ctx, domain.NPFOp{NPFID: npf, Date: late, Units: 300_000_000, Amount: 900_00}))
			check("внесок у НПФ", 900)
			debt, err := st.AddDebt(ctx, domain.Debt{Name: "Телефон", Kind: domain.DebtInstallment, Currency: money.UAH,
				Principal: 12_000_00, PaymentsTotal: 12, FirstPaymentDate: late})
			must(debt, err)
			must(st.AddDebtOp(ctx, domain.DebtOp{DebtID: debt, Date: late, Kind: domain.DebtOpPayment, Amount: 1_000_00}))
			check("борг", 0)
		})
	}
}

// Вечір минулого дня, складений сьогодні з журналів, — це документ, яким він був того
// вечора: кожен рядок «було → стало» й обидві валютні частки. Пізніші курс, ціна
// сертифіката, ЧВОПА й записи його не рушать.
func TestPastEveIsTheDocumentOfThatDay(t *testing.T) {
	srv, st := testServer(t)
	ctx := t.Context()
	then := halfYearAgo()
	richPortfolio(t, srv.URL, st, then)
	// Сертифікат у доларах валютною часткою не є: він лише в знаменнику.
	if _, err := st.AddFundOp(ctx, domain.FundOp{Date: domain.NewDate(then).AddDays(-30), Fund: "Доларовий",
		Kind: domain.FundBuy, Qty: 10, Amount: 1_000_00, Currency: money.USD}); err != nil {
		t.Fatal(err)
	}
	eng := engine.New(st, nil)
	doc, err := eng.BuildState(ctx, then)
	if err != nil {
		t.Fatal(err)
	}
	day := domain.NewDate(then)
	want := engine.StandOf(day, doc)

	for cur, e4 := range map[string]int64{money.USD: 470_000, money.EUR: 530_000} {
		if err := st.SaveRate(ctx, cur, e4, day.AddDays(20)); err != nil {
			t.Fatal(err)
		}
	}
	fundOp(t, st, day.AddDays(3), domain.FundBuy, 10_000_00)
	for _, op := range []domain.FundOp{
		{Fund: "Inzhur REIT", Kind: domain.FundBuy, Qty: 10, Amount: 200_00},
		{Fund: "Строковий фонд", Kind: domain.FundSell, Qty: 1, Amount: 2_000_00},
	} {
		op.Date, op.Currency = day.AddDays(1), money.UAH
		if _, err := st.AddFundOp(ctx, op); err != nil {
			t.Fatal(err)
		}
	}
	accounts, err := st.ListNPFAccounts(ctx)
	if err != nil || len(accounts) == 0 {
		t.Fatalf("рахунків НПФ %d, %v", len(accounts), err)
	}
	if _, err := st.AddNPFOp(ctx, domain.NPFOp{NPFID: accounts[0].ID, Date: day.AddDays(1), Units: 1_000_000, Amount: 100_00}); err != nil {
		t.Fatal(err)
	}

	log, err := eng.CashEvents(ctx)
	if err != nil {
		t.Fatal(err)
	}
	got, _, ok := log.Ends(day.AddDays(1), day.AddDays(1), nil)
	if !ok || got.On != day {
		t.Fatalf("вечір %s, %v; чекали %s", got.On, ok, day)
	}
	for _, c := range []struct {
		what      string
		got, want int64
	}{
		{"ОВДП", got.Bonds, want.Bonds}, {"накопичене", got.Accrued, want.Accrued}, {"фонди", got.Funds, want.Funds},
		{"вклади", got.Deposits, want.Deposits}, {"НПФ", got.NPF, want.NPF}, {"резерв", got.Reserve, want.Reserve},
		{"цілі", got.Goals, want.Goals}, {"капітал", got.Capital(), doc.CapitalUAH.Minor()},
	} {
		// Дві копійки — округлення: документ переводить у гривню лотами, а
		// журнали — позицією.
		if c.want == 0 || math.Abs(float64(c.got-c.want)) > 2 {
			t.Errorf("%s: з журналів %d, у документі того дня %d", c.what, c.got, c.want)
		}
	}
	if !near(got.USDPct, want.USDPct, 0.01) || !near(got.EURPct, want.EURPct, 0.01) || want.EURPct == 0 {
		t.Errorf("частки $ %.3f і € %.3f, у документі %.3f і %.3f", got.USDPct, got.EURPct, want.USDPct, want.EURPct)
	}
}

// Рік — це сума своїх місяців, рядок у рядок і в кожній валюті звітності: вечір, яким
// закінчився один місяць, — той самий, з якого почався наступний.
func TestMonthsAddUpToYear(t *testing.T) {
	srv, st := testServer(t)
	richPortfolio(t, srv.URL, st, halfYearAgo())
	now := time.Now()
	for _, cur := range []string{money.UAH, money.USD} {
		if err := st.SetSetting(t.Context(), engine.ReportCurrencyKey, cur); err != nil {
			t.Fatal(err)
		}
		for _, year := range []int{now.Year() - 1, now.Year()} {
			sum, own, eve := map[string]float64{}, 0.0, ""
			for m := time.January; m <= time.December && (year < now.Year() || m <= now.Month()); m++ {
				var b endsBody
				spendGet(t, srv.URL+fmt.Sprintf("/api/period?month=%04d-%02d", year, m), &b)
				own += b.Money.Own
				if b.Structure == nil {
					continue
				}
				if eve != "" && b.Structure.From != eve {
					t.Errorf("%d-%02d почався з %s, а попередній закінчився %s", year, m, b.Structure.From, eve)
				}
				eve = b.Structure.To
				for _, r := range b.Structure.Rows {
					sum[r.Key] += r.Delta
				}
			}
			var y endsBody
			spendGet(t, srv.URL+"/api/year?year="+strconv.Itoa(year), &y)
			if y.Structure == nil || len(y.Structure.Rows) < 3 {
				t.Fatalf("%d: «було → стало» порожнє — тест нічого не перевіряє", year)
			}
			for key, months := range sum {
				if _, _, delta := y.row(key); !near(delta, months, 0.005) {
					t.Errorf("%d у %s, %s: рік %+.2f, місяці разом %+.2f", year, cur, key, delta, months)
				}
			}
			if !near(y.Money.Own, own, 0.005) {
				t.Errorf("%d у %s: внесено за рік %.2f, за місяці %.2f", year, cur, y.Money.Own, own)
			}
		}
	}
}

// Нова ЧВОПА з кабінету закритих місяців не рушить: ріст пенсійного стоїть у тому
// місяці, у якому його записали, а не весь в останньому.
//
// Кабінетне число лежить у фонді одне, і доти нове затирало попереднє без сліду. Вечір
// минулого місяця тоді рахувався за ЧВОПА останнього внеску, хай би йому було пів року.
func TestNavUpdateKeepsClosedMonths(t *testing.T) {
	srv, _ := testServer(t)
	first := domain.Date(string(domain.NewDate(time.Now()))[:8] + "01")
	send := func(method, path, body string) {
		t.Helper()
		if resp, b := do(t, method, srv.URL+"/api/"+path, body); resp.StatusCode >= 300 {
			t.Fatalf("%s: %d %s", path, resp.StatusCode, b)
		}
	}
	opened := first.AddMonths(-6)
	send("POST", "npf-accounts", fmt.Sprintf(`{"name":"Дивокрай","currency":"UAH","nav":"3.00","nav_date":%q}`, opened))
	send("POST", "npf", fmt.Sprintf(`{"npf_id":1,"date":%q,"units":"10000","amount":"30000"}`, opened))
	for i, nav := range []string{"3.10", "3.20", "3.25"} { // останнім днем кожного з трьох місяців
		on := first.AddMonths(i - 2).AddDays(-1)
		body := fmt.Sprintf(`{"nav":%q,"date":%q}`, nav, on)
		if i == 1 { // та сама дія правкою рахунку
			send("PUT", "npf-accounts/1", fmt.Sprintf(`{"name":"Дивокрай","currency":"UAH","nav":%q,"nav_date":%q}`, nav, on))
			continue
		}
		send("PUT", "npf-accounts/1/nav", body)
	}
	for i, want := range []float64{1_000, 1_000, 500, 0} {
		month := string(first.AddMonths(i - 3))[:7]
		var b endsBody
		spendGet(t, srv.URL+"/api/period?month="+month, &b)
		if _, _, delta := b.row("npf"); delta != want {
			t.Errorf("%s: пенсійний зріс на %.2f, чекали %.2f", month, delta, want)
		}
	}
	// Того самого дня — виправлення, і затерте число ніде не лишається.
	send("PUT", "npf-accounts/1/nav", fmt.Sprintf(`{"nav":"3.24","date":%q}`, first.AddDays(-1)))
	var points []struct{ Nav float64 }
	spendGet(t, srv.URL+"/api/npf-nav", &points)
	if len(points) != 3 || points[2].Nav != 3.2 {
		t.Errorf("в історії %+v, чекали 3.00, 3.10 і 3.20", points)
	}
}

// Точка, вклеєна в історію ЧВОПА й новіша за число з кабінету, — остання відома і для
// минулого, і для капіталу. Доти її знало лише минуле: місяць закінчувався за нею, а
// «зараз» — за старішою, і різниця читалась збитком місяця, у якому не було нічого.
func TestPastedNavCountsInCapital(t *testing.T) {
	srv, st := testServer(t)
	first := domain.Date(string(domain.NewDate(time.Now()))[:8] + "01")
	opened := first.AddMonths(-6)
	npf, err := st.AddNPFAccount(t.Context(), domain.NPFAccount{Name: "Дивокрай", Currency: money.UAH, Nav: 3_100_000, NavDate: opened.AddDays(1)})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.AddNPFOp(t.Context(), domain.NPFOp{NPFID: npf, Date: opened, Units: 10_000_000_000, Amount: 30_000_00}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.AddNPFNavPoints(t.Context(), npf, []domain.NPFNav{{Date: first.AddDays(-1), Nav: 3_400_000}}); err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Capital float64 `json:"capital_uah"`
	}
	spendGet(t, srv.URL+"/api/summary", &doc)
	var b endsBody
	spendGet(t, srv.URL+"/api/period?month="+string(first)[:7], &b)
	if before, after, _ := b.row("npf"); doc.Capital != 34_000 || before != 34_000 || after != 34_000 {
		t.Errorf("капітал %.2f, за місяць %.2f → %.2f; чекали скрізь 34 000", doc.Capital, before, after)
	}
	// Доти діяло кабінетне число, і новіша точка його з минулого не прибирає.
	spendGet(t, srv.URL+"/api/period?month="+string(first.AddMonths(-1))[:7], &b)
	if before, after, _ := b.row("npf"); before != 31_000 || after != 34_000 {
		t.Errorf("попередній місяць %.2f → %.2f, чекали 31 000 → 34 000", before, after)
	}
}

// «Стало» проміжку, що триває, — капітал із шапки до копійки: і тоді, коли частину
// паперу вже погашено, і коли кожен лот округлюється до цента сам.
func TestOpenPeriodEndsAtCapital(t *testing.T) {
	srv, st := testServer(t)
	ctx, today := t.Context(), domain.NewDate(time.Now())
	must := func(_ any, err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(nil, st.SaveRate(ctx, money.USD, 441_234, today.AddDays(-90)))
	const part, ext = "UA4000666666", "XS4000666666"
	must(nil, st.ReplaceDirectory(ctx, []nbu.Security{{
		Bond: domain.Bond{ISIN: part, Nominal: money.New(1000_00, money.UAH), Maturity: today.AddMonths(12)},
		Payments: []domain.Payment{
			{ISIN: part, PayDate: today.AddDays(-20), Type: domain.PayEarly, PerBond: money.New(250_00, money.UAH)},
			{ISIN: part, PayDate: today.AddMonths(12), Type: domain.PayRedemption, PerBond: money.New(750_00, money.UAH)}},
	}, {
		Bond:     domain.Bond{ISIN: ext, Nominal: money.New(1000_00, money.USD), Maturity: today.AddMonths(60)},
		Payments: []domain.Payment{{ISIN: ext, PayDate: today.AddMonths(60), Type: domain.PayRedemption, PerBond: money.New(1000_00, money.USD)}},
	}}, time.Now()))
	must(st.AddLot(ctx, domain.Lot{ISIN: part, Qty: 8, PricePerBond: money.New(1000_00, money.UAH), BuyDate: today.AddDays(-60), Channel: "nord"}))
	for range 3 {
		must(st.AddLot(ctx, domain.Lot{ISIN: ext, Qty: 107, PricePerBond: money.New(703_45, money.USD), BuyDate: today.AddDays(-50), Channel: "nord"}))
	}
	for _, cur := range []string{money.UAH, money.USD} {
		must(nil, st.SetSetting(ctx, engine.ReportCurrencyKey, cur))
		var doc struct {
			Capital float64 `json:"capital_uah"`
		}
		spendGet(t, srv.URL+"/api/summary", &doc)
		for _, path := range []string{"digest?window=7", "period?month=" + string(today)[:7], "year?year=" + string(today)[:4]} {
			var b endsBody
			spendGet(t, srv.URL+"/api/"+path, &b)
			if _, after, _ := b.row("capital"); after != doc.Capital || after == 0 {
				t.Errorf("%s у %s: стало %.2f, а в шапці %.2f", path, cur, after, doc.Capital)
			}
		}
	}
}
