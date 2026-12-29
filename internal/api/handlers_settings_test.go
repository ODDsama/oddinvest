package api

import (
	"encoding/json"
	"math"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"

	"github.com/ODDsama/oddinvest/internal/settings"
)

// Число з комою й пробілами тисяч проходить увесь шлях: запис, перегляд
// політики до запису й зведення після нього.
func TestSettingsTakeLocalNumbers(t *testing.T) {
	srv, st := testServer(t)
	seed(t, st)
	const body = `{"target_bonds_pct":"84,5","goal_amount":"4 000 000","goal_currency":"UAH"}`

	if resp, b := do(t, "POST", srv.URL+"/api/policy/preview", `{"settings":`+body+`}`); resp.StatusCode != http.StatusOK {
		t.Errorf("перегляд політики: %d %s", resp.StatusCode, b)
	}
	if resp, b := do(t, "PUT", srv.URL+"/api/settings", body); resp.StatusCode != http.StatusNoContent {
		t.Fatalf("запис: %d %s", resp.StatusCode, b)
	}
	resp, b := do(t, "GET", srv.URL+"/api/summary", "")
	var doc struct {
		Settings struct {
			TargetBondsPct float64 `json:"target_bonds_pct"`
			GoalAmount     float64 `json:"goal_amount"`
		} `json:"settings"`
	}
	if err := json.Unmarshal([]byte(b), &doc); resp.StatusCode != http.StatusOK || err != nil {
		t.Fatalf("зведення: %d %v %.200s", resp.StatusCode, err, b)
	}
	if doc.Settings.TargetBondsPct != 84.5 || doc.Settings.GoalAmount != 4_000_000 {
		t.Errorf("у зведенні %+v, чекали 84.5 і 4000000", doc.Settings)
	}
	for _, path := range []string{"PUT /api/settings", "POST /api/policy/preview"} {
		method, url, _ := strings.Cut(path, " ")
		bad := `{"limit_isin_pct":"NaN"}`
		if method == "POST" {
			bad = `{"settings":` + bad + `}`
		}
		if resp, b := do(t, method, srv.URL+url, bad); resp.StatusCode != http.StatusBadRequest {
			t.Errorf("%s з NaN: %d %s", path, resp.StatusCode, b)
		}
	}
}

// Документ, який не кодується, — помилка сервера, а не 200 без тіла: на
// порожнє тіло екран мовчить, і шукати причину нема з чого.
func TestWriteJSONReportsEncodeError(t *testing.T) {
	rec := httptest.NewRecorder()
	writeJSON(rec, http.StatusOK, map[string]float64{"x": math.NaN()})
	if rec.Code != http.StatusInternalServerError || !strings.Contains(rec.Body.String(), `"error"`) {
		t.Errorf("відповідь %d %q, чекали 500 з поясненням", rec.Code, rec.Body)
	}
}

// Підпис поля стоїть двічі — у формі й у реєстрі, з якого його бере текст
// помилки. Розійшлись би — помилка називала б поле, якого на екрані немає.
func TestSettingLabelsMatchPolicyForms(t *testing.T) {
	src, err := webFS.ReadFile("web/js/views/policy-view.js")
	if err != nil {
		t.Fatal(err)
	}
	form := map[string]string{}
	for _, m := range regexp.MustCompile(`\{ key: "([a-z_]+)", label: "([^"]+)"`).FindAllStringSubmatch(string(src), -1) {
		form[m[1]] = m[2]
	}
	matched := 0
	for _, d := range settings.Registry {
		if label, ok := form[d.Key]; ok && d.Label != "" {
			matched++
			if label != d.Label {
				t.Errorf("%s: у формі «%s», у реєстрі «%s»", d.Key, label, d.Label)
			}
		}
	}
	if matched < 20 {
		t.Errorf("звірено лише %d підписів — форми змінили вигляд, і сторож їх не бачить", matched)
	}
}
