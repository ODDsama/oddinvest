package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/ODDsama/oddinvest/internal/domain"
)

// Поповнення вкладу й точку ЧВОПА доти можна було лише додати й видалити:
// одруківку в сумі виправляли видаленням із повторним набором. Обидва PUT
// закривають цю дірку, і обидва тести перевіряють не лише «зберігає», а й
// що неіснуючий id більше не мовчить (404) — доти видалення чужого id
// поверталось успіхом.

func TestUpdateDepositTopup(t *testing.T) {
	srv, _ := testServer(t)
	body := `{"bank":"ПРУТ","currency":"UAH","principal":"100000.00","rate_pct":"16",` +
		`"open_date":"2026-01-15","maturity_date":"2027-01-15","payout":"end","replenishable":true}`
	resp, b := do(t, "POST", srv.URL+"/api/term-deposits", body)
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("створення вкладу: %d %s", resp.StatusCode, b)
	}
	var created struct {
		ID int64 `json:"id"`
	}
	if err := json.Unmarshal([]byte(b), &created); err != nil {
		t.Fatal(err)
	}
	dep := created.ID

	resp, b = do(t, "POST", srv.URL+"/api/term-deposits/"+i64(dep)+"/topups",
		`{"date":"2026-02-01","amount":"5000.00"}`)
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("поповнення: %d %s", resp.StatusCode, b)
	}
	var top struct {
		ID int64 `json:"id"`
	}
	if err := json.Unmarshal([]byte(b), &top); err != nil {
		t.Fatal(err)
	}

	path := srv.URL + "/api/term-deposits/" + i64(dep) + "/topups/" + i64(top.ID)
	if resp, b = do(t, "PUT", path, `{"date":"2026-03-01","amount":"7500.00"}`); resp.StatusCode != http.StatusNoContent {
		t.Fatalf("правка поповнення: %d %s", resp.StatusCode, b)
	}
	_, b = do(t, "GET", srv.URL+"/api/term-deposits", "")
	if !strings.Contains(b, "7500.00") || strings.Contains(b, "5000.00") {
		t.Errorf("правка не відбилась у списку: %s", b)
	}

	// Неіснуюче поповнення — 404, а не тихий успіх.
	bad := srv.URL + "/api/term-deposits/" + i64(dep) + "/topups/99999"
	if resp, _ = do(t, "PUT", bad, `{"date":"2026-03-01","amount":"1.00"}`); resp.StatusCode != http.StatusNotFound {
		t.Errorf("правка чужого поповнення мала дати 404, маємо %d", resp.StatusCode)
	}
	if resp, _ = do(t, "DELETE", bad, ""); resp.StatusCode != http.StatusNotFound {
		t.Errorf("видалення чужого поповнення мало дати 404, маємо %d", resp.StatusCode)
	}
}

// TestReopenTermDeposit — розірвання скасовується правкою: порожня дата вертає
// вклад у відкриті, навіть коли отримана сума лишилась у формі.
func TestReopenTermDeposit(t *testing.T) {
	srv, _ := testServer(t)
	body := func(date, amount string) string {
		return fmt.Sprintf(`{"bank":"ПРУТ","currency":"UAH","principal":"1000.00","rate_pct":"10",`+
			`"open_date":"2026-01-15","maturity_date":"2027-01-15","payout":"end","closed_date":%q,"closed_amount":%q}`, date, amount)
	}
	resp, b := do(t, "POST", srv.URL+"/api/term-deposits", body("2026-03-01", "1010.00"))
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("розірваний вклад: %d %s", resp.StatusCode, b)
	}
	path := srv.URL + "/api/term-deposits/" + strings.Trim(strings.TrimPrefix(strings.TrimSpace(b), `{"id":`), "}")
	if _, b = do(t, "GET", srv.URL+"/api/term-deposits", ""); !strings.Contains(b, `"closed_date":"2026-03-01"`) {
		t.Fatalf("вклад не розірвано: %s", b)
	}
	if resp, b = do(t, "PUT", path, body("", "1010.00")); resp.StatusCode != http.StatusNoContent {
		t.Fatalf("скасування розірвання: %d %s", resp.StatusCode, b)
	}
	if _, b = do(t, "GET", srv.URL+"/api/term-deposits", ""); strings.Contains(b, "closed_date") || strings.Contains(b, "1010.00") {
		t.Errorf("вклад лишився розірваним: %s", b)
	}
}

// TestTermDepositMatured — погашений вклад не позиція: його тіла в капіталі
// вже немає, і список мусить сказати це тим самим правилом, що й капітал.
func TestTermDepositMatured(t *testing.T) {
	srv, _ := testServer(t)
	today := domain.NewDate(time.Now())
	matured := func() map[string]bool {
		t.Helper()
		var rows []struct {
			Bank    string `json:"bank"`
			Matured bool   `json:"matured"`
		}
		_, b := do(t, "GET", srv.URL+"/api/term-deposits", "")
		if err := json.Unmarshal([]byte(b), &rows); err != nil {
			t.Fatal(err)
		}
		out := map[string]bool{}
		for _, r := range rows {
			out[r.Bank] = r.Matured
		}
		return out
	}
	id := ""
	for bank, on := range map[string]domain.Date{"учора": today.AddDays(-1), "сьогодні": today, "завтра": today.AddDays(1)} {
		resp, b := do(t, "POST", srv.URL+"/api/term-deposits", fmt.Sprintf(
			`{"bank":%q,"currency":"UAH","principal":"1000.00","rate_pct":"10","open_date":%q,"maturity_date":%q,"payout":"end"}`,
			bank, on.AddDays(-90), on))
		if resp.StatusCode != http.StatusCreated {
			t.Fatalf("вклад: %d %s", resp.StatusCode, b)
		}
		if on == today {
			id = strings.Trim(strings.TrimPrefix(strings.TrimSpace(b), `{"id":`), "}")
		}
	}
	if got := matured(); !got["учора"] || got["сьогодні"] || got["завтра"] {
		t.Errorf("погашені за датою: %v", got)
	}
	if resp, b := do(t, "POST", srv.URL+"/api/payments/status",
		fmt.Sprintf(`{"isin":"deposit:%s","pay_date":%q,"status":"received"}`, id, today)); resp.StatusCode != http.StatusNoContent {
		t.Fatalf("позначка: %d %s", resp.StatusCode, b)
	}
	if got := matured(); !got["сьогодні"] || got["завтра"] {
		t.Errorf("погашені після позначки «Отримано»: %v", got)
	}
}

// TestLotsCarryMaturity — дата погашення їде з лотом: у паперу, якого вже
// немає, позиції немає, і сказати, коли він скінчився, більше нікому.
func TestLotsCarryMaturity(t *testing.T) {
	srv, st := testServer(t)
	seed(t, st)
	if resp, b := do(t, "POST", srv.URL+"/api/lots", seedLot(1, "1000.00")); resp.StatusCode != http.StatusCreated {
		t.Fatalf("лот: %d %s", resp.StatusCode, b)
	}
	if _, b := do(t, "GET", srv.URL+"/api/lots", ""); !strings.Contains(b, `"maturity":"`+string(seedMaturity())+`"`) {
		t.Errorf("лот без дати погашення: %s", b)
	}
}

func TestUpdateNPFNavPoint(t *testing.T) {
	srv, st := testServer(t)
	ctx := context.Background()
	id, err := st.AddNPFAccount(ctx, domain.NPFAccount{Name: "ОТП Пенсія", Currency: "UAH"})
	if err != nil {
		t.Fatal(err)
	}
	resp, b := do(t, "POST", srv.URL+"/api/npf-nav",
		`{"npf_id":`+i64(id)+`,"points":[{"date":"2026-01-31","nav":"2.500000"},`+
			`{"date":"2026-02-28","nav":"2.600000"}]}`)
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("вклеювання точок: %d %s", resp.StatusCode, b)
	}
	pts, err := st.ListNPFNav(ctx)
	if err != nil || len(pts) != 2 {
		t.Fatalf("очікували 2 точки, маємо %v (%v)", len(pts), err)
	}

	first := pts[0]
	path := srv.URL + "/api/npf-nav/" + i64(first.ID)
	if resp, b = do(t, "PUT", path, `{"date":"2026-01-31","nav":"2.550000"}`); resp.StatusCode != http.StatusNoContent {
		t.Fatalf("правка точки: %d %s", resp.StatusCode, b)
	}
	_, b = do(t, "GET", srv.URL+"/api/npf-nav", "")
	if !strings.Contains(b, "2.55") {
		t.Errorf("виправлена ЧВОПА не видно: %s", b)
	}

	// Перенесення на зайняту дату — конфлікт, а не «невірний ввід».
	if resp, _ = do(t, "PUT", path, `{"date":"2026-02-28","nav":"2.550000"}`); resp.StatusCode != http.StatusConflict {
		t.Errorf("зіткнення дат мало дати 409, маємо %d", resp.StatusCode)
	}
	if resp, _ = do(t, "PUT", srv.URL+"/api/npf-nav/99999", `{"date":"2026-05-05","nav":"1.0"}`); resp.StatusCode != http.StatusNotFound {
		t.Errorf("правка неіснуючої точки мала дати 404, маємо %d", resp.StatusCode)
	}
}

// TestNPFAccountConflictsAre409 — зіткнення з наявним фондом називається
// своїм імʼям. Довідник НПФ спільний (0070), і обидва випадки стали
// можливими саме з ним: другий рахунок у вже наявному фонді й перейменування
// фонду на назву іншого (злиття фондів немає).
func TestNPFAccountConflictsAre409(t *testing.T) {
	srv, st := testServer(t)
	ctx := context.Background()
	id, err := st.AddNPFAccount(ctx, domain.NPFAccount{Name: "Дивокрай", Currency: "UAH"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.AddNPFAccount(ctx, domain.NPFAccount{Name: "Емерит", Currency: "UAH"}); err != nil {
		t.Fatal(err)
	}
	if resp, b := do(t, "POST", srv.URL+"/api/npf-accounts", `{"name":"Дивокрай"}`); resp.StatusCode != http.StatusConflict {
		t.Errorf("другий рахунок у тому самому фонді мав дати 409, маємо %d %s", resp.StatusCode, b)
	}
	if resp, b := do(t, "PUT", srv.URL+"/api/npf-accounts/"+i64(id), `{"name":"Емерит"}`); resp.StatusCode != http.StatusConflict {
		t.Errorf("перейменування на назву іншого фонду мало дати 409, маємо %d %s", resp.StatusCode, b)
	}
	// Звичайна правка тим самим шляхом проходить.
	if resp, b := do(t, "PUT", srv.URL+"/api/npf-accounts/"+i64(id), `{"name":"Дивокрай","administrator":"АЦПО"}`); resp.StatusCode != http.StatusNoContent {
		t.Errorf("правка рахунку: %d %s", resp.StatusCode, b)
	}
}

// Локальний перетворювач: itoa() у сусідньому тесті бере int, а всі id тут
// int64, і зводити їх приведенням означало б мовчки різати на 32 бітах.
func i64(n int64) string { return strconv.FormatInt(n, 10) }
