package api

import (
	"testing"
	"time"

	money "github.com/Rhymond/go-money"

	"github.com/ODDsama/oddinvest/internal/domain"
	"github.com/ODDsama/oddinvest/internal/engine"
	"github.com/ODDsama/oddinvest/internal/store"
)

// growthRow — день «Як росте»: капітал із журналів і, коли той день записано, колонки знімка.
type growthRow struct {
	Date  string  `json:"date"`
	Live  bool    `json:"live"`
	Put   float64 `json:"put"`
	Stand struct {
		Capital  float64  `json:"capital"`
		Bonds    float64  `json:"bonds"`
		Funds    float64  `json:"funds"`
		NPF      float64  `json:"npf"`
		Deposits float64  `json:"deposits"`
		Reserve  float64  `json:"reserve"`
		Goals    float64  `json:"goals"`
		NetWorth *float64 `json:"net_worth"`
	} `json:"stand"`
	Invested *float64 `json:"invested_uah"`
}

// Місяць на «Як росте» — той самий, що в «Місяці», а рік — що в «Році»: і без жодного
// знімка, і з пропуском у них, і коли в знімку лежить давно виправлене число, в обох
// валютах звітності.
//
// Доти стовпчики рахувались зі знімків: дописана заднім числом купівля ставала заробітком
// (чи втратою) не того місяця, а пропуск зводив рух кількох місяців в один.
func TestGrowthMonthsAreThePeriods(t *testing.T) {
	srv, st := testServer(t)
	ctx, today := t.Context(), domain.NewDate(time.Now())
	richPortfolio(t, srv.URL, st, halfYearAgo())
	check := func(what string, recorded int) {
		t.Helper()
		for _, cur := range []string{money.UAH, money.USD} {
			if err := st.SetSetting(ctx, engine.ReportCurrencyKey, cur); err != nil {
				t.Fatal(err)
			}
			var days []growthRow
			spendGet(t, srv.URL+"/api/snapshots?live=1", &days)
			ends, order, seen := map[string]growthRow{}, []string{}, 0
			for i, d := range days {
				if want := string(today.AddDays(i + 1 - len(days))); d.Date != want {
					t.Fatalf("%s: день %d — %s, чекали %s", what, i, d.Date, want)
				}
				if d.Invested != nil && !d.Live {
					seen++
				}
				s := d.Stand
				if sum := s.Bonds + s.Funds + s.NPF + s.Deposits + s.Reserve + s.Goals; !near(sum, s.Capital, 0.04) {
					t.Errorf("%s у %s, %s: види разом %.2f, капітал %.2f", what, cur, d.Date, sum, s.Capital)
				}
				month := d.Date[:7]
				if _, ok := ends[month]; !ok {
					order = append(order, month)
				}
				ends[month] = d
			}
			if seen != recorded || len(order) < 14 {
				t.Fatalf("%s: записаних днів %d із %d, місяців %d — тест нічого не перевіряє", what, seen, recorded, len(order))
			}
			var doc struct {
				Capital  float64 `json:"capital_uah"`
				NetWorth float64 `json:"net_worth_uah"`
			}
			spendGet(t, srv.URL+"/api/summary", &doc)
			if last := days[len(days)-1]; !last.Live || last.Stand.Capital != doc.Capital ||
				last.Stand.NetWorth == nil || *last.Stand.NetWorth != doc.NetWorth {
				t.Errorf("%s у %s: крива закінчується %+v, а в шапці %+v", what, cur, last.Stand, doc)
			}

			var prev growthRow
			years := map[string][2]float64{}
			for _, month := range order {
				end := ends[month]
				grew, put := end.Stand.Capital-prev.Stand.Capital, end.Put-prev.Put
				var b endsBody
				spendGet(t, srv.URL+"/api/period?month="+month, &b)
				if _, _, delta := b.row("capital"); !near(delta, grew, 0.005) || !near(b.Money.Own, put, 0.005) {
					t.Errorf("%s у %s, %s: стовпчик %+.2f і внесено %+.2f, а «Місяць» — %+.2f і %+.2f",
						what, cur, month, grew, put, delta, b.Money.Own)
				}
				for key, v := range map[string]float64{"funds": end.Stand.Funds, "npf": end.Stand.NPF,
					"reserve": end.Stand.Reserve, "goals": end.Stand.Goals} {
					if _, after, _ := b.row(key); !near(after, v, 0.005) {
						t.Errorf("%s у %s, %s, %s: на кривій %.2f, у «Місяці» %.2f", what, cur, month, key, v, after)
					}
				}
				y := years[month[:4]]
				years[month[:4]] = [2]float64{y[0] + grew, y[1] + put}
				prev = end
			}
			for year, sum := range years {
				var b endsBody
				spendGet(t, srv.URL+"/api/year?year="+year, &b)
				if _, _, delta := b.row("capital"); !near(delta, sum[0], 0.005) || !near(b.Money.Own, sum[1], 0.005) {
					t.Errorf("%s у %s, %s: стовпчики разом %+.2f і %+.2f, а «Рік» — %+.2f і %+.2f",
						what, cur, year, sum[0], sum[1], delta, b.Money.Own)
				}
			}
		}
	}
	check("без знімків", 0)
	// Записано три дні з пів року, і в усіх — не те, що стоїть у журналах тепер.
	for _, ago := range []int{170, 169, 40} {
		if err := st.SaveSnapshot(ctx, store.Snapshot{Date: today.AddDays(-ago), NominalUAHEq: 1_00, InvestedUAH: 1_00}); err != nil {
			t.Fatal(err)
		}
	}
	check("з пропуском у знімках", 3)
	// Дописано сьогодні, а датовано серединою пропуску.
	fundOp(t, st, today.AddDays(-75), domain.FundBuy, 30_000_00)
	check("запис заднім числом", 3)
}

// Порожній портфель: сьогоднішній день і нуль.
func TestGrowthOfEmptyPortfolio(t *testing.T) {
	srv, _ := testServer(t)
	var days []growthRow
	spendGet(t, srv.URL+"/api/snapshots?live=1", &days)
	if len(days) != 1 || !days[0].Live || days[0].Stand.Capital != 0 || days[0].Put != 0 {
		t.Errorf("чекали один живий нульовий день: %+v", days)
	}
}

// Борги дня — зі знімка, бо в журналах їхньої історії немає, а капітал — ні: купівля,
// дописана заднім числом, боргом не стає. Де знімка немає чи він боргів ще не рахував,
// поля немає. А знімок, старший за всі записи, з архіву не зникає.
func TestGrowthDebtComesFromSnapshot(t *testing.T) {
	srv, st := testServer(t)
	today := domain.NewDate(time.Now())
	fundOp(t, st, today.AddDays(-6), domain.FundBuy, 10_000_00)
	// Щодня наростають відсотки: у капіталі вони є, а боргом не стають.
	if _, err := st.AddTermDeposit(t.Context(), domain.Deposit{Bank: "ПРУТ", Currency: money.UAH, Principal: 100_000_00,
		RateBP: 1500, OpenDate: today.AddDays(-6), MaturityDate: today.AddDays(90), Payout: domain.PayoutEnd, TaxBP: 2300}); err != nil {
		t.Fatal(err)
	}
	for _, sn := range []store.Snapshot{
		{Date: today.AddDays(-8), InvestedUAH: 1_000_00},
		// Купівлі ще не занесено, боргів тоді не рахували.
		{Date: today.AddDays(-5), FundsUAH: 4_000_00},
		// Борг 3 000: із занесеною купівлею, без неї і до появи колонки купона.
		{Date: today.AddDays(-4), FundsUAH: 10_000_00, NetWorthUAH: 7_000_00},
		{Date: today.AddDays(-3), FundsUAH: 4_000_00, NetWorthUAH: 1_000_00},
		{Date: today.AddDays(-2), FundsUAH: 10_000_00, DepositsUAH: 100_000_00, NetWorthUAH: 107_000_00, AccruedUAH: -1},
	} {
		if err := st.SaveSnapshot(t.Context(), sn); err != nil {
			t.Fatal(err)
		}
	}
	var days []growthRow
	spendGet(t, srv.URL+"/api/snapshots?live=1", &days)
	if len(days) != 9 || days[0].Invested == nil || *days[0].Invested != 1_000 {
		t.Fatalf("чекали 9 днів від найдавнішого знімка: %+v", days)
	}
	for i, owed := range []float64{0, 0, 0, 0, 3_000, 3_000, 3_000, 0} {
		s, got := days[i].Stand, 0.0
		if s.NetWorth != nil {
			got = s.Capital - *s.NetWorth
		}
		if (s.NetWorth != nil) != (owed != 0) || !near(got, owed, 0.005) {
			t.Errorf("%s: борг %.2f, чекали %.0f", days[i].Date, got, owed)
		}
	}
	if d := days[6].Stand; d.Deposits <= 100_000 {
		t.Errorf("%s: вклади %.2f — відсотків немає, тест нічого не перевіряє", days[6].Date, d.Deposits)
	}
}
