package api

import (
	"context"
	"encoding/json"
	"math"
	"net/url"
	"strconv"
	"testing"
	"time"

	"github.com/ODDsama/oddinvest/internal/domain"
	"github.com/ODDsama/oddinvest/internal/store"
	money "github.com/Rhymond/go-money"
)

type histSum struct {
	Month   string  `json:"month"`
	Added   float64 `json:"added"`
	Removed float64 `json:"removed"`
	Payouts float64 `json:"payouts"`
	Grown   float64 `json:"grown"`
	Value   float64 `json:"value"`
}

type histDoc struct {
	Points []struct {
		Date     string  `json:"date"`
		Value    float64 `json:"value"`
		Invested float64 `json:"invested"`
		Total    float64 `json:"total"`
	} `json:"points"`
	Moves []struct {
		Date, Kind, Label string
		Value             float64
	} `json:"moves"`
	Months []histSum `json:"months"`
	Totals histSum   `json:"totals"`
	FX     float64   `json:"fx"`
	Note   string    `json:"note"`
}

func getHistory(t *testing.T, srv, item string) histDoc {
	t.Helper()
	resp, body := do(t, "GET", srv+"/api/position-history?item="+url.QueryEscape(item), "")
	if resp.StatusCode != 200 {
		t.Fatalf("%s: %d %s", item, resp.StatusCode, body)
	}
	var h histDoc
	if err := json.Unmarshal([]byte(body), &h); err != nil {
		t.Fatal(err)
	}
	return h
}

func near(a, b, tol float64) bool { return math.Abs(a-b) <= tol }

// Остання точка кривої кожного рядка — це число, яке стоїть у документі
// стану. Розійдись вони, і графік та рядок списку ліворуч казали б різне
// про ту саму позицію. Заразом — рівняння «наросло» й те, що місяці
// складаються в підсумок.
func TestPositionHistoryEndsAtState(t *testing.T) {
	for _, report := range []string{"UAH", "USD"} {
		t.Run(report, func(t *testing.T) {
			srv, st := testServer(t)
			richPortfolio(t, srv.URL, st, halfYearAgo())
			if resp, b := do(t, "PUT", srv.URL+"/api/settings",
				`{"report_currency":"`+report+`"}`); resp.StatusCode >= 300 {
				t.Fatalf("валюта: %d %s", resp.StatusCode, b)
			}
			var doc struct {
				Nominal  float64 `json:"nominal_uah_eq"`
				Accrued  float64 `json:"accrued_uah"`
				Deposits float64 `json:"deposits_uah"`
				Reserve  float64 `json:"reserve_uah"`
				Funds    []struct {
					Fund  string  `json:"fund"`
					Value float64 `json:"market_value"`
				} `json:"funds"`
				NPF []struct {
					Name  string  `json:"name"`
					Value float64 `json:"value_uah"`
				} `json:"npf"`
				Goals []struct {
					ID    int64   `json:"id"`
					Value float64 `json:"collected_uah"`
				} `json:"goals"`
			}
			_, body := do(t, "GET", srv.URL+"/api/summary", "")
			if err := json.Unmarshal([]byte(body), &doc); err != nil {
				t.Fatal(err)
			}

			check := func(item string) float64 {
				t.Helper()
				h := getHistory(t, srv.URL, item)
				if len(h.Points) == 0 {
					t.Fatalf("%s: крива порожня (%s)", item, h.Note)
				}
				last, sum := h.Points[len(h.Points)-1], h.Totals
				if last.Date != string(domain.NewDate(time.Now())) {
					t.Errorf("%s: остання точка %s, чекали сьогодні", item, last.Date)
				}
				if !near(sum.Grown, sum.Value+sum.Payouts+sum.Removed-sum.Added, 0.011) ||
					!near(last.Total-last.Invested, sum.Grown, 0.011) {
					t.Errorf("%s: рівняння «наросло» не сходиться: %+v, %+v", item, sum, last)
				}
				var m histSum
				for _, x := range h.Months {
					m.Added, m.Removed = m.Added+x.Added, m.Removed+x.Removed
					m.Payouts, m.Grown = m.Payouts+x.Payouts, m.Grown+x.Grown
				}
				if !near(m.Added, sum.Added, 0.05) || !near(m.Removed, sum.Removed, 0.05) ||
					!near(m.Payouts, sum.Payouts, 0.05) || !near(m.Grown, sum.Grown, 0.05) {
					t.Errorf("%s: місяці %+v не складаються в підсумок %+v", item, m, sum)
				}
				return last.Value
			}
			want := func(what string, got, exp float64) {
				t.Helper()
				if !near(got, exp, 0.03) {
					t.Errorf("%s: крива закінчується на %.2f, у стані %.2f", what, got, exp)
				}
			}

			want("ОВДП", check("bond:UA4000227748")+check("bond:UA4000230114")+
				check("bond:UA4000239065")+check("bond:UA4000000001"), doc.Nominal+doc.Accrued)
			for _, f := range doc.Funds {
				want(f.Fund, check("fund:"+f.Fund), f.Value)
			}
			for _, n := range doc.NPF {
				want(n.Name, check("npf:"+n.Name), n.Value)
			}
			want("резерв", check("reserve"), doc.Reserve)
			for _, g := range doc.Goals {
				if g.Value != 0 {
					want("ціль", check("goal:"+strconv.FormatInt(g.ID, 10)), g.Value)
				}
			}
			deps, err := st.ListTermDeposits(context.Background())
			if err != nil {
				t.Fatal(err)
			}
			total := 0.0
			for _, dep := range deps {
				v := check("deposit:" + strconv.FormatInt(dep.ID, 10))
				if !dep.Earmarked() {
					total += v
				}
			}
			want("вклади", total, doc.Deposits)
		})
	}
}

// Доларовий резерв у гривневому звіті: внесок — курсом свого дня, і весь
// приріст — курс, а не заробіток. Зняття при цьому не «збиток».
func TestPositionHistoryReserveGrowthIsFX(t *testing.T) {
	srv, st := testServer(t)
	ctx := context.Background()
	for _, r := range []struct {
		on domain.Date
		e4 int64
	}{{d(-100), 400000}, {d(-50), 420000}, {d(-1), 450000}} {
		if err := st.SaveRate(ctx, money.USD, r.e4, r.on); err != nil {
			t.Fatal(err)
		}
	}
	for _, op := range []store.ReserveOp{
		{Date: d(-90), Amount: 1000_00, Currency: money.USD, Place: "готівка"},
		{Date: d(-40), Amount: -200_00, Currency: money.USD, Place: "готівка"},
	} {
		if _, err := st.AddReserveOp(ctx, op); err != nil {
			t.Fatal(err)
		}
	}
	h := getHistory(t, srv.URL, "reserve")
	// 1000×40 внесено, 200×42 забрано, лишилось 800×45.
	got := h.Totals
	if got.Added != 40000 || got.Removed != 8400 || got.Value != 36000 || got.Grown != 4400 {
		t.Errorf("підсумок: %+v", got)
	}
	if h.FX != 4400 {
		t.Errorf("курсова частина %.2f, чекали всі 4400", h.FX)
	}
	if days := domain.DaysBetween(d(-90), domain.NewDate(time.Now())); len(h.Points) != days+1 || len(h.Moves) != 2 || h.Moves[1].Kind != "removed" {
		t.Errorf("точок %d, рухи %+v", len(h.Points), h.Moves)
	}
}

// Погашений резервний вклад: тіло повернулось у резерв, відсотки там і
// лишились — вартість виросла рівно на них, а внесок один.
func TestPositionHistoryMaturedReserveDeposit(t *testing.T) {
	srv, st := testServer(t)
	if _, err := st.AddTermDeposit(context.Background(), domain.Deposit{
		Bank: "ПРУТ", Currency: money.UAH, Principal: 36500_00, RateBP: 1000,
		OpenDate: d(-110), MaturityDate: d(-10), Payout: domain.PayoutEnd, TaxBP: 0, IsReserve: true,
	}); err != nil {
		t.Fatal(err)
	}
	h := getHistory(t, srv.URL, "reserve")
	if got := h.Totals; got.Added != 36500 || got.Removed != 0 || got.Grown != 1000 || got.Value != 37500 {
		t.Errorf("підсумок: %+v", got)
	}
	if h.FX != 0 {
		t.Errorf("гривневий резерв не має курсової частини: %.2f", h.FX)
	}
}

func TestPositionHistoryUnknownItem(t *testing.T) {
	srv, _ := testServer(t)
	for _, item := range []string{"", "bond:UA0", "fund:Нема", "npf:Нема", "deposit:9", "goal:9", "щось:1"} {
		resp, body := do(t, "GET", srv.URL+"/api/position-history?item="+url.QueryEscape(item), "")
		if resp.StatusCode != 404 {
			t.Errorf("%q: %d %s", item, resp.StatusCode, body)
		}
	}
}
