package api

import (
	"encoding/json"
	"math"
	"net/http"
	"slices"
	"testing"
)

// Поки нічого не куплено, «Балансир» ділить суму за заданими частками — так само,
// як розкладка.
func TestBalancerOnEmptyPortfolio(t *testing.T) {
	srv, _ := testServer(t)
	if resp, b := do(t, "PUT", srv.URL+"/api/settings", `{"target_bonds_pct":"60","target_funds_pct":"40"}`); resp.StatusCode >= 300 {
		t.Fatalf("налаштування: %d %s", resp.StatusCode, b)
	}
	var out struct {
		Kinds []struct {
			Key   string  `json:"key"`
			UAH   float64 `json:"uah"`
			After float64 `json:"after_pct"`
		} `json:"kinds"`
	}
	_, b := do(t, "GET", srv.URL+"/api/balancer?amount=1000", "")
	if err := json.Unmarshal([]byte(b), &out); err != nil {
		t.Fatal(err)
	}
	if len(out.Kinds) != 2 || out.Kinds[0].UAH != 600 || out.Kinds[0].After != 60 || out.Kinds[1].UAH != 400 {
		t.Errorf("види: %+v", out.Kinds)
	}
}

// «Балансир», збережений повзунок і розкладка надходження ділять однаково:
// правило одне, і саме заради цього воно заводилось.
func TestBalancerRouteSharesTheRule(t *testing.T) {
	url := splitEnv(t, "10")
	if resp, b := do(t, "PUT", url+"/api/settings", `{"target_bonds_pct":"60","target_funds_pct":"40","split_level_pct":"0"}`); resp.StatusCode >= 300 {
		t.Fatalf("налаштування: %d %s", resp.StatusCode, b)
	}
	type answer struct {
		Amount float64 `json:"amount_uah"`
		Level  float64 `json:"level_pct"`
		Saved  float64 `json:"saved_level_pct"`
		Month  struct {
			Avail float64 `json:"avail_uah"`
		} `json:"month"`
		Kinds []struct {
			Key string  `json:"key"`
			UAH float64 `json:"uah"`
		} `json:"kinds"`
	}
	get := func(q string) (out answer) {
		t.Helper()
		resp, b := do(t, "GET", url+"/api/balancer"+q, "")
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("%s: %d %s", q, resp.StatusCode, b)
		}
		if err := json.Unmarshal([]byte(b), &out); err != nil {
			t.Fatal(err)
		}
		return out
	}
	def := get("")
	if def.Amount <= 0 || def.Amount != def.Month.Avail || def.Level != 0 || def.Saved != 0 {
		t.Fatalf("без параметрів: %+v", def)
	}
	for _, k := range def.Kinds {
		want := map[string]float64{"bonds": 0.6, "funds": 0.4}[k.Key] * def.Amount
		if math.Abs(k.UAH-want) > 0.02 {
			t.Errorf("%s: %.2f, за часткою %.2f", k.Key, k.UAH, want)
		}
	}
	// Повзунок із запиту — лише «а якщо»: збережений лишається.
	lv := get("?amount=1000&level=100")
	if lv.Level != 100 || lv.Saved != 0 || lv.Amount != 1000 {
		t.Errorf("запит із повзунком: %+v", lv)
	}
	for _, k := range lv.Kinds {
		// У портфелі самі фонди, тож вирівнювання веде все в ОВДП.
		if want := map[string]float64{"bonds": 1000}[k.Key]; k.UAH != want {
			t.Errorf("%s: %.2f, чекали %.2f", k.Key, k.UAH, want)
		}
	}
	for _, q := range []string{"?amount=абв", "?amount=-5", "?level=101", "?level=NaN", "?amount=5&currency=XXX"} {
		if resp, _ := do(t, "GET", url+"/api/balancer"+q, ""); resp.StatusCode != http.StatusBadRequest {
			t.Errorf("%s: %d, чекали 400", q, resp.StatusCode)
		}
	}

	var sp struct {
		Differs bool `json:"differs"`
		Sources []struct {
			Kinds []struct {
				Key string  `json:"key"`
				UAH float64 `json:"uah"`
			} `json:"kinds"`
		} `json:"sources"`
	}
	_, b := do(t, "GET", url+"/api/month-split", "")
	if err := json.Unmarshal([]byte(b), &sp); err != nil || len(sp.Sources) != 1 || sp.Differs {
		t.Fatalf("поділ по надходженнях: %v %s", err, b)
	}
	for i, k := range sp.Sources[0].Kinds {
		if k.UAH != def.Kinds[i].UAH {
			t.Errorf("%s: у смузі %.2f, у «Балансирі» %.2f", k.Key, k.UAH, def.Kinds[i].UAH)
		}
	}
}

// Решта від паперів у «Балансирі» йде туди ж, куди її веде розкладка тих самих
// грошей, і пояснює різницю між бюджетом виду й купленим.
//
// 50 000 плану: резерву 17 500, цілям 5 000, на папери 27 500. Сертифікат
// коштує 10 000 — два куплено, 7 500 лишились, і взяти їх може лише резерв.
func TestBalancerSpillMatchesAllocate(t *testing.T) {
	url := splitEnv(t, "10")
	if resp, b := do(t, "PUT", url+"/api/settings", `{"target_bonds_pct":"","target_funds_pct":"100","reserve_fill_share_pct":"35"}`); resp.StatusCode >= 300 {
		t.Fatalf("налаштування: %d %s", resp.StatusCode, b)
	}
	// З дохідністю фонд потрапляє в поради, інакше купити нема чого.
	if resp, b := do(t, "PUT", url+"/api/fund-catalog/1", `{"name":"Тест","expected_yield_pct":"12"}`); resp.StatusCode >= 300 {
		t.Fatalf("фонд: %d %s", resp.StatusCode, b)
	}
	type line struct {
		Kind string  `json:"kind"`
		UAH  float64 `json:"total_uah"`
	}
	var bal struct {
		Kinds []struct {
			Key   string  `json:"key"`
			UAH   float64 `json:"uah"`
			Spill float64 `json:"spill_uah"`
		} `json:"kinds"`
		Papers  []line  `json:"papers"`
		Reserve float64 `json:"reserve_uah"`
		Goals   float64 `json:"goals_uah"`
		Rest    float64 `json:"rest_uah"`
		Month   struct {
			Reserve float64 `json:"reserve_uah"`
		} `json:"month"`
	}
	_, b := do(t, "GET", url+"/api/balancer", "")
	if err := json.Unmarshal([]byte(b), &bal); err != nil {
		t.Fatal(err)
	}
	var alloc struct {
		Lines   []line `json:"lines"`
		Reserve struct {
			UAH float64 `json:"amount_uah"`
		} `json:"reserve"`
	}
	_, b = do(t, "POST", url+"/api/allocate", `{"amount":"50000"}`)
	if err := json.Unmarshal([]byte(b), &alloc); err != nil {
		t.Fatal(err)
	}
	if len(bal.Papers) != 1 || !slices.Equal(bal.Papers, alloc.Lines) {
		t.Fatalf("папери «Балансира» %+v, розкладки %+v", bal.Papers, alloc.Lines)
	}
	if bal.Reserve != 7_500 || bal.Month.Reserve+bal.Reserve != alloc.Reserve.UAH {
		t.Errorf("резерв: місячна частка %.2f + решта %.2f, а розкладка дає %.2f",
			bal.Month.Reserve, bal.Reserve, alloc.Reserve.UAH)
	}
	sum := bal.Reserve + bal.Goals + bal.Rest
	for _, k := range bal.Kinds {
		if k.Key == "funds" && k.UAH+k.Spill != bal.Papers[0].UAH {
			t.Errorf("бюджет %.2f + перетік %.2f ≠ куплене %.2f", k.UAH, k.Spill, bal.Papers[0].UAH)
		}
		sum += k.Spill
	}
	if math.Abs(sum) > 0.001 {
		t.Errorf("перетік не сходиться в нуль: %.2f", sum)
	}
}
