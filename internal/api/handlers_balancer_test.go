package api

import (
	"encoding/json"
	"math"
	"net/http"
	"testing"
)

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
