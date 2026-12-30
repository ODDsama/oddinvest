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
	"github.com/ODDsama/oddinvest/internal/store"
)

// Відповідь читається числами, як її бачить браузер.
type householdJSON struct {
	Portfolios []householdRowJSON    `json:"portfolios"`
	Total      householdRowJSON      `json:"total"`
	Kinds      []householdSpreadJSON `json:"kinds"`
	Places     []householdSpreadJSON `json:"places"`
	Papers     []householdSpreadJSON `json:"papers"`
	LimitBrk   float64               `json:"limit_broker_pct"`
}

type householdRowJSON struct {
	Slug    string  `json:"slug"`
	Capital float64 `json:"capital_uah"`
	Debt    float64 `json:"debt_uah"`
	Net     float64 `json:"net_worth_uah"`
	USD     float64 `json:"usd_share_pct"`
	Delta   *struct {
		From    string  `json:"from_date"`
		Delta   float64 `json:"delta_uah"`
		Contrib float64 `json:"contributed_uah"`
	} `json:"delta"`
}

type householdSpreadJSON struct {
	Kind    string    `json:"kind"`
	Name    string    `json:"name"`
	Amounts []float64 `json:"amounts_uah"`
	Total   float64   `json:"total_uah"`
	Share   float64   `json:"share_pct"`
	Over    float64   `json:"over_uah"`
}

func getHousehold(t *testing.T, url, slug string) householdJSON {
	t.Helper()
	resp, body := doP(t, "GET", url+"/api/household", "", inPortfolio(slug))
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /api/household: %d %s", resp.StatusCode, body)
	}
	var got householdJSON
	if err := json.Unmarshal([]byte(body), &got); err != nil {
		t.Fatal(err)
	}
	return got
}

func TestHousehold(t *testing.T) {
	srv, st := testHub(t)
	ctx := context.Background()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	near := func(what string, got, want float64) {
		t.Helper()
		if math.Abs(got-want) > 0.011 {
			t.Errorf("%s: %v, чекали %v", what, got, want)
		}
	}
	day := func(n int) domain.Date { return domain.NewDate(time.Now().AddDate(0, 0, n)) }
	must(st.SaveRate(ctx, money.USD, 400_000, day(0)))
	if resp, body := doP(t, "POST", srv.URL+"/api/portfolios", `{"slug":"peer","name":"Колега"}`, nil); resp.StatusCode != http.StatusCreated {
		t.Fatalf("створення: %d %s", resp.StatusCode, body)
	}
	p, err := st.PortfolioBySlug(ctx, "peer")
	must(err)
	peer := st.For(p.ID)

	// Мій: 30 000 ₴ у nord й 70 000 ₴ у ПРУТ. Колеги: 2 500 $ (100 000 ₴)
	// у «Nord » — той самий банк — і борг 12 000 ₴.
	for _, op := range []struct {
		st *store.Store
		op store.ReserveOp
	}{
		{st, store.ReserveOp{Date: day(-9), Amount: 3_000_000, Currency: money.UAH, Bank: "nord"}},
		{st, store.ReserveOp{Date: day(-9), Amount: 7_000_000, Currency: money.UAH, Bank: "ПРУТ"}},
		{peer, store.ReserveOp{Date: day(-9), Amount: 250_000, Currency: money.USD, Bank: "Nord"}},
	} {
		_, err := op.st.AddReserveOp(ctx, op.op)
		must(err)
	}
	_, err = peer.AddDebt(ctx, domain.Debt{Name: "Телефон", Kind: domain.DebtInstallment, Currency: money.UAH,
		Principal: 1_200_000, PaymentsTotal: 12, FirstPaymentDate: day(5)})
	must(err)
	must(st.SetSetting(ctx, "limit_broker_pct", "60"))

	got := getHousehold(t, srv.URL, "main")
	if len(got.Portfolios) != 2 || got.Portfolios[0].Slug != "main" || got.Portfolios[1].Slug != "peer" {
		t.Fatalf("портфелі: %+v", got.Portfolios)
	}
	near("капітал", got.Total.Capital, 200_000)
	near("борг", got.Total.Debt, 12_000)
	near("чистий", got.Total.Net, 188_000)
	// Зважено капіталом: 0% від 100 000 і 100% від 100 000.
	near("частка USD", got.Total.USD, 50)
	if d := got.Total.Delta; d == nil || d.From != string(day(-30)) || d.Delta != 200_000 {
		t.Errorf("за 30 днів: %+v, а все зайшло в обидва девʼять днів тому", d)
	}

	if len(got.Places) != 2 || got.Places[0].Name != "nord" {
		t.Fatalf("«Nord» і «nord» — один банк: %+v", got.Places)
	}
	nord := got.Places[0]
	near("nord мій", nord.Amounts[0], 30_000)
	near("nord колеги", nord.Amounts[1], 100_000)
	near("nord частка", nord.Share, 65)
	near("nord понад ліміт", nord.Over, 10_000)
	near("ПРУТ у межах", got.Places[1].Over, 0)
	if len(got.Kinds) != 1 || got.Kinds[0].Kind != "reserve" {
		t.Errorf("склад: %+v", got.Kinds)
	}

	// Ліміт і валюта звітності — відкритого портфеля; склад той самий.
	must(peer.SetSetting(ctx, "report_currency", "USD"))
	that := getHousehold(t, srv.URL, "peer")
	near("капітал у доларах", that.Total.Capital, 5_000)
	if that.LimitBrk != 0 || that.Places[0].Over != 0 {
		t.Errorf("ліміт не свого портфеля: %+v", that)
	}
	if resp, _ := doP(t, "GET", srv.URL+"/api/household", "", inPortfolio("nobody")); resp.StatusCode != http.StatusNotFound {
		t.Errorf("невідомий портфель: %d, хочемо 404", resp.StatusCode)
	}
}

// Внесене кожного портфеля — у валюті відкритого й курсом дня кожного внеску, хай би
// в чому рахував сам портфель. Доти внесене доларового портфеля показувалось у гривні
// сьогоднішнім курсом, і подорожчання долара ставало внеском.
func TestHouseholdContribInOpenCurrency(t *testing.T) {
	srv, st := testHub(t)
	ctx := t.Context()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	day := func(n int) domain.Date { return domain.NewDate(time.Now().AddDate(0, 0, n)) }
	must(st.SaveRate(ctx, money.USD, 400_000, day(-60)))
	must(st.SaveRate(ctx, money.USD, 500_000, day(-5)))
	if resp, body := doP(t, "POST", srv.URL+"/api/portfolios", `{"slug":"peer","name":"Колега"}`, nil); resp.StatusCode != http.StatusCreated {
		t.Fatalf("створення: %d %s", resp.StatusCode, body)
	}
	p, err := st.PortfolioBySlug(ctx, "peer")
	must(err)
	peer := st.For(p.ID)
	// У кожного по 1 000 $ за курсом 40 і по 20 000 ₴ за курсом 50.
	for _, s := range []*store.Store{st, peer} {
		for _, op := range []store.ReserveOp{
			{Date: day(-20), Amount: 1_000_00, Currency: money.USD, Bank: "nord"},
			{Date: day(-2), Amount: 20_000_00, Currency: money.UAH, Bank: "nord"},
		} {
			_, err := s.AddReserveOp(ctx, op)
			must(err)
		}
	}
	want := map[string]float64{money.UAH: 60_000, money.USD: 1_400}
	for _, mine := range []string{money.UAH, money.USD} {
		for _, that := range []string{money.UAH, money.USD} {
			must(st.SetSetting(ctx, "report_currency", mine))
			must(peer.SetSetting(ctx, "report_currency", that))
			for slug, cur := range map[string]string{"main": mine, "peer": that} {
				got := getHousehold(t, srv.URL, slug)
				for _, r := range append(got.Portfolios, got.Total) {
					sum := want[cur]
					if r.Slug == "" {
						sum *= 2
					}
					if r.Delta == nil || math.Abs(r.Delta.Contrib-sum) > 0.01 {
						t.Errorf("мій у %s, її в %s, відкрито %s: рядок «%s» — %+v, чекали внесено %.0f %s",
							mine, that, slug, r.Slug, r.Delta, sum, cur)
					}
				}
			}
		}
	}
}

// Сторінка лежить за тим самим замком, що й решта: вона показує гроші
// обох.
func TestHouseholdLocked(t *testing.T) {
	srv, _ := testHub(t)
	if resp, body := doP(t, "POST", srv.URL+"/api/auth/setup", `{"password":"correct horse","confirm":"correct horse"}`, nil); resp.StatusCode != http.StatusNoContent {
		t.Fatalf("пароль: %d %s", resp.StatusCode, body)
	}
	if resp, _ := doP(t, "GET", srv.URL+"/api/household", "", nil); resp.StatusCode != http.StatusUnauthorized {
		t.Errorf("без входу: %d, хочемо 401", resp.StatusCode)
	}
}
