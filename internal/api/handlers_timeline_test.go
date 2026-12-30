package api

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	money "github.com/Rhymond/go-money"

	"github.com/ODDsama/oddinvest/internal/domain"
	"github.com/ODDsama/oddinvest/internal/store"
)

type timelineDoc struct {
	Points []struct {
		Date                         string
		Value, Put, Grown, Low, High float64
		Events                       []struct {
			Kind, Label string
			Amount      float64
		}
	}
	Today int
	Bands []struct {
		Key    string
		Values []float64
	}
	Origin []struct {
		Key    string
		Values []float64
	}
	Pace    bool
	Indexed bool
	Missing []string
}

// Стрічка стикується: сьогоднішня точка — це капітал із документа стану,
// перша — місяць першої покупки, майбутнє — лінія /api/outlook, а смуги в
// кожній точці складаються у вартість. І в гривні, і в доларі.
func TestTimelineJoinsPastAndForecast(t *testing.T) {
	for _, report := range []string{"UAH", "USD"} {
		t.Run(report, func(t *testing.T) {
			srv, st := testServer(t)
			richPortfolio(t, srv.URL, st, halfYearAgo())
			// Свіжі внески: без них темп за останні пів року від'ємний — самі
			// погашення й зняття фікстури. Двох — у папери й у резерв: стрічка
			// про всі гроші.
			on := domain.NewDate(time.Now().AddDate(0, 0, -10))
			fundOp(t, st, on, domain.FundBuy, 10_000_000)
			if _, err := st.AddReserveOp(context.Background(), store.ReserveOp{
				Date: on, Amount: 5_000_000, Currency: money.UAH,
			}); err != nil {
				t.Fatal(err)
			}
			if resp, b := do(t, "PUT", srv.URL+"/api/settings",
				`{"report_currency":"`+report+`"}`); resp.StatusCode >= 300 {
				t.Fatalf("валюта: %d %s", resp.StatusCode, b)
			}
			get := func(path string, into any) {
				t.Helper()
				resp, body := do(t, "GET", srv.URL+path, "")
				if resp.StatusCode != 200 {
					t.Fatalf("%s: %d %s", path, resp.StatusCode, body)
				}
				if err := json.Unmarshal([]byte(body), into); err != nil {
					t.Fatal(err)
				}
			}
			var d timelineDoc
			get("/api/timeline", &d)
			var sum struct {
				Capital float64 `json:"capital_uah"`
			}
			get("/api/summary", &sum)
			var look struct {
				Why    string
				Points []struct{ Amount, Plan, Low, Contributed, Gain float64 }
			}
			get("/api/outlook?scope=all", &look)

			if d.Today < 1 || len(d.Points) < d.Today+60 || len(d.Missing) != 0 {
				t.Fatalf("today=%d, точок %d, без довідника %v", d.Today, len(d.Points), d.Missing)
			}
			now := d.Points[d.Today]
			if now.Date != string(domain.NewDate(time.Now())) {
				t.Errorf("сьогоднішня точка датована %s", now.Date)
			}
			if sum.Capital == 0 || !near(now.Value, sum.Capital, 0.1) {
				t.Errorf("сьогодні %.2f, капітал у стані %.2f", now.Value, sum.Capital)
			}
			if len(d.Points[0].Events) == 0 {
				t.Error("перша точка мала бути місяцем першого руху")
			}
			if d.Pace != (look.Why == "") {
				t.Errorf("pace=%v, а прогноз каже %q", d.Pace, look.Why)
			}
			for i, p := range d.Points {
				if (i <= d.Today || d.Pace) && !near(p.Value, p.Put+p.Grown, 0.011) {
					t.Fatalf("%s: %.2f ≠ внесено %.2f + наросло %.2f", p.Date, p.Value, p.Put, p.Grown)
				}
				if i > d.Today && d.Pace && p.Put < d.Points[i-1].Put {
					t.Fatalf("%s: темп додає гроші, а внесене впало з %.2f до %.2f", p.Date, d.Points[i-1].Put, p.Put)
				}
				bands := 0.0
				for _, b := range d.Bands {
					bands += b.Values[i]
				}
				if !near(bands, p.Value, 0.06) {
					t.Fatalf("%s: смуги %.2f, вартість %.2f", p.Date, bands, p.Value)
				}
				if d.Pace {
					if o := d.Origin[0].Values[i] + d.Origin[1].Values[i]; !near(o, p.Value, 0.021) {
						t.Fatalf("%s: внесене з нарослим %.2f, вартість %.2f", p.Date, o, p.Value)
					}
				}
				if m := i - d.Today; m > 0 {
					want := look.Points[m].Amount
					if !d.Pace {
						want = look.Points[m].Plan
					}
					if !near(p.Value, want, 0.02) {
						t.Fatalf("%s: %.2f, а прогноз %.2f", p.Date, p.Value, want)
					}
					// Прогноз рахує від сьогодні, стрічка — від першої покупки:
					// різниця — рівно те, що вже внесено й уже наросло.
					at, start := look.Points[m], look.Points[0].Contributed
					if d.Pace && (!near(p.Put-now.Put, at.Contributed-start, 0.03) || !near(p.Grown-now.Grown, at.Gain, 0.03)) {
						t.Fatalf("%s: від сьогодні внесено %.2f і наросло %.2f, а в прогнозі %.2f і %.2f",
							p.Date, p.Put-now.Put, p.Grown-now.Grown, at.Contributed-start, at.Gain)
					}
				}
			}
			if !d.Pace || d.Indexed {
				t.Fatalf("pace=%v indexed=%v: типово темп є, а внесок сталий", d.Pace, d.Indexed)
			}
			var grow timelineDoc
			get("/api/timeline?contrib=indexed", &grow)
			if !grow.Indexed || grow.Points[grow.Today].Value != now.Value {
				t.Errorf("внесок, що росте, сьогоднішнього не міняє: %+v", grow.Points[grow.Today])
			}
			if a, b := d.Points[d.Today+60].Value, grow.Points[grow.Today+60].Value; b <= a {
				t.Errorf("за пʼять років %.2f, а за сталого внеску %.2f", b, a)
			}
			if resp, _ := do(t, "GET", srv.URL+"/api/timeline?contrib=x", ""); resp.StatusCode != 400 {
				t.Errorf("чужий contrib: %d", resp.StatusCode)
			}
			matures := 0
			for i, p := range d.Points {
				for _, e := range p.Events {
					if e.Kind == "matures" {
						matures++
						if i < d.Today || e.Amount <= 0 {
							t.Errorf("погашення %+v у точці %s", e, p.Date)
						}
					}
				}
			}
			if matures == 0 {
				t.Error("погашення паперів мали стояти подіями в майбутньому")
			}
		})
	}
}

// Порожній портфель — порожня стрічка, а не помилка.
func TestTimelineEmpty(t *testing.T) {
	srv, _ := testServer(t)
	resp, body := do(t, "GET", srv.URL+"/api/timeline", "")
	var d timelineDoc
	if err := json.Unmarshal([]byte(body), &d); err != nil || resp.StatusCode != 200 || len(d.Points) != 0 {
		t.Errorf("%d %v %s", resp.StatusCode, err, body)
	}
}
