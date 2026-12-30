package api

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/ODDsama/oddinvest/internal/engine"
	"github.com/ODDsama/oddinvest/internal/store"
)

// thisMonth / monthPlus — місяці відносно сьогодні, як їх бачить бекенд.
// Через ту саму арифметику над роком і місяцем, що MonthKeyAt: тест, який
// рахував би місяці інакше, ловив би не помилку, а розбіжність із собою.
func monthPlus(n int) string {
	now := time.Now()
	t := now.Year()*12 + int(now.Month()) - 1 + n
	return fmt.Sprintf("%04d-%02d", t/12, t%12+1)
}

// Чеклист розгортається з плану: завів зарплату — і в поточному місяці
// з'явився рядок, який можна відмітити одним тиком.
func TestPlanExpectedComesFromTheFlow(t *testing.T) {
	srv, _ := testServer(t)

	// Потік почався давно, щоб він точно платив і в минулих місяцях вікна.
	if resp, b := do(t, "POST", srv.URL+"/api/plan/flows",
		`{"name":"Зарплата","kind":"income","amount":"40000.00","cadence":"month",`+
			`"from_date":"2024-01-17","invest_pct":"25"}`); resp.StatusCode != http.StatusCreated {
		t.Fatalf("додавання потоку: %d %s", resp.StatusCode, b)
	}

	doc := planDoc(t, srv.URL)
	now := monthPlus(0)
	var cur *engine.ExpectedReceipt
	for i := range doc.Expected {
		if doc.Expected[i].Month == now {
			cur = &doc.Expected[i]
		}
	}
	if cur == nil {
		t.Fatalf("у чеклисті немає поточного місяця: %+v", doc.Expected)
	}
	// Сума ВАЛОВА — та, що прийде на руки, а не та, що дійде до портфеля.
	if cur.Amount.Amount != "40000.00" {
		t.Errorf("планова сума мала бути валова 40000.00, маємо %q", cur.Amount.Amount)
	}
	if cur.PlanUAH.Major() != 10000 {
		t.Errorf("plan_uah мав бути 10000 (25%% від 40000), маємо %v", cur.PlanUAH.Major())
	}
	if cur.DueDate != now+"-17" {
		t.Errorf("платіжний день мав бути 17-те: %q", cur.DueDate)
	}
	if cur.Receipt != nil {
		t.Errorf("щойно заведений потік не мав бути відмічений: %+v", cur.Receipt)
	}
	// Вікно — рік назад і рік уперед, тобто 25 місяців на щомісячному потоці.
	if len(doc.Expected) != 25 {
		t.Errorf("вікно чеклиста мало дати 25 рядків, маємо %d", len(doc.Expected))
	}
}

// Відмітка на МАЙБУТНІЙ місяць заміщає план — і це видно наскрізь, у
// plan_provides_uah. Саме заради цього фіча й потрібна: «відпускні прийшли
// наперед, далі два місяці нуль» перестає бути знанням у голові.
func TestFutureMarkLowersPlanProvides(t *testing.T) {
	srv, _ := testServer(t)
	if resp, b := do(t, "POST", srv.URL+"/api/plan/flows",
		`{"name":"Зарплата","kind":"income","amount":"12000.00","cadence":"month",`+
			`"from_date":"2024-01-17"}`); resp.StatusCode != http.StatusCreated {
		t.Fatalf("додавання потоку: %d %s", resp.StatusCode, b)
	}
	id := planFlowID(t, srv.URL)

	before := planProvides(t, srv.URL)
	if before != 12000 {
		t.Fatalf("передумова: план мав давати 12000, маємо %v", before)
	}

	// Два наступні місяці — нуль.
	for _, m := range []string{monthPlus(1), monthPlus(2)} {
		body := fmt.Sprintf(`{"flow_id":%d,"month":%q,"amount":"0"}`, id, m)
		if resp, b := do(t, "POST", srv.URL+"/api/plan/receipts", body); resp.StatusCode != http.StatusCreated {
			t.Fatalf("відмітка %s: %d %s", m, resp.StatusCode, b)
		}
	}

	// Вікно 12 місяців, два з них нульові → 12000 × 10/12 = 10000.
	if got := planProvides(t, srv.URL); got != 10000 {
		t.Errorf("після двох нулів план мав давати 10000, маємо %v", got)
	}
	// І та сама тотожність наскрізь: сума колонки == плитка.
	if rows := planFlowRows(t, srv.URL); len(rows) != 1 || rows[0].ProvidesUAH != 10000 {
		t.Errorf("колонка «дає ₴/міс» розійшлася з плиткою: %+v", rows)
	}

	// Знята відмітка повертає все як було — відмітки нічого не ламають
	// незворотно.
	recs := planReceiptIDs(t, srv.URL)
	for _, rid := range recs {
		if resp, b := do(t, "DELETE", fmt.Sprintf("%s/api/plan/receipts/%d", srv.URL, rid), ""); resp.StatusCode != http.StatusNoContent {
			t.Fatalf("зняття відмітки %d: %d %s", rid, resp.StatusCode, b)
		}
	}
	if got := planProvides(t, srv.URL); got != before {
		t.Errorf("після зняття відміток план мав повернутись до %v, маємо %v", before, got)
	}
}

// Валідація. Кожен рядок тут — окремий спосіб мовчки зіпсувати числа, і
// саме тому всі вони 400, а не «прийнято й якось порахувалось».
func TestPlanReceiptValidation(t *testing.T) {
	srv, _ := testServer(t)
	if resp, b := do(t, "POST", srv.URL+"/api/plan/flows",
		`{"name":"Зарплата","kind":"income","amount":"40000.00","cadence":"month",`+
			`"from_date":"2024-01-17"}`); resp.StatusCode != http.StatusCreated {
		t.Fatalf("додавання потоку: %d %s", resp.StatusCode, b)
	}
	if resp, b := do(t, "POST", srv.URL+"/api/plan/flows",
		`{"name":"Комуналка","kind":"expense","amount":"3000.00","cadence":"month",`+
			`"from_date":"2024-01-05"}`); resp.StatusCode != http.StatusCreated {
		t.Fatalf("додавання витрати: %d %s", resp.StatusCode, b)
	}
	rows := planFlowRows(t, srv.URL)
	var income, expense int64
	for _, r := range rows {
		if r.Kind == "income" {
			income = r.ID
		} else {
			expense = r.ID
		}
	}

	now, past, future := monthPlus(0), monthPlus(-1), monthPlus(1)
	for _, c := range []struct {
		why, body string
		want      int
	}{
		{"кривий місяць", fmt.Sprintf(`{"flow_id":%d,"month":"2026-13","amount":"1"}`, income), 400},
		{"місяць із днем", fmt.Sprintf(`{"flow_id":%d,"month":"2026-08-31","amount":"1"}`, income), 400},
		{"від'ємна сума", fmt.Sprintf(`{"flow_id":%d,"month":%q,"amount":"-5"}`, income, now), 400},
		{"порожня сума", fmt.Sprintf(`{"flow_id":%d,"month":%q,"amount":""}`, income, now), 400},
		{"чужа валюта", fmt.Sprintf(`{"flow_id":%d,"month":%q,"amount":"1","currency":"USD"}`, income, now), 400},
		{"витрата", fmt.Sprintf(`{"flow_id":%d,"month":%q,"amount":"1"}`, expense, now), 400},
		{"неіснуючий потік", fmt.Sprintf(`{"flow_id":999,"month":%q,"amount":"1"}`, now), 404},
		{"«інше» без назви", fmt.Sprintf(`{"flow_id":0,"month":%q,"amount":"1"}`, past), 400},
		{"«інше» в майбутньому", fmt.Sprintf(`{"flow_id":0,"month":%q,"name":"Премія","amount":"1"}`, future), 400},
		// А це — прохідне: нуль легальний і є суттю фічі.
		{"нуль", fmt.Sprintf(`{"flow_id":%d,"month":%q,"amount":"0"}`, income, now), 201},
		// Другий раз на той самий місяць — 409, а не 400: це гонка з
		// сусідньою вкладкою, і лікується вона перезавантаженням.
		{"дубль", fmt.Sprintf(`{"flow_id":%d,"month":%q,"amount":"0"}`, income, now), 409},
		{"«інше» за минулий", fmt.Sprintf(`{"flow_id":0,"month":%q,"name":"Премія","amount":"1"}`, past), 201},
	} {
		resp, b := do(t, "POST", srv.URL+"/api/plan/receipts", c.body)
		if resp.StatusCode != c.want {
			t.Errorf("%s: мали %d, маємо %d %s", c.why, c.want, resp.StatusCode, b)
		}
	}

	if resp, b := do(t, "PUT", srv.URL+"/api/plan/receipts/999",
		fmt.Sprintf(`{"flow_id":%d,"month":%q,"amount":"1"}`, income, now)); resp.StatusCode != http.StatusNotFound {
		t.Errorf("правка неіснуючої відмітки мала дати 404, маємо %d %s", resp.StatusCode, b)
	}
	if resp, b := do(t, "DELETE", srv.URL+"/api/plan/receipts/999", ""); resp.StatusCode != http.StatusNotFound {
		t.Errorf("видалення неіснуючої відмітки мало дати 404, маємо %d %s", resp.StatusCode, b)
	}
}

// --- дрібні читачі відповіді, щоб тести вище лишались про суть ---

type planDocResp struct {
	Expected []engine.ExpectedReceipt  `json:"expected"`
	Receipts []engine.ReceiptRow       `json:"receipts"`
	History  []engine.PlanHistoryPoint `json:"history"`
}

func planDoc(t *testing.T, base string) planDocResp {
	t.Helper()
	_, body := do(t, "GET", base+"/api/plan", "")
	var doc planDocResp
	if err := json.Unmarshal([]byte(body), &doc); err != nil {
		t.Fatalf("розбір /api/plan: %v (%s)", err, body)
	}
	return doc
}

type planFlowIDRow struct {
	ID          int64   `json:"id"`
	Kind        string  `json:"kind"`
	ProvidesUAH float64 `json:"provides_uah"`
}

func planFlowRows(t *testing.T, base string) []planFlowIDRow {
	t.Helper()
	_, body := do(t, "GET", base+"/api/plan/flows", "")
	var rows []planFlowIDRow
	if err := json.Unmarshal([]byte(body), &rows); err != nil {
		t.Fatalf("розбір потоків: %v (%s)", err, body)
	}
	return rows
}

func planFlowID(t *testing.T, base string) int64 {
	t.Helper()
	rows := planFlowRows(t, base)
	if len(rows) == 0 {
		t.Fatal("потоків немає")
	}
	return rows[0].ID
}

func planReceiptIDs(t *testing.T, base string) []int64 {
	t.Helper()
	_, body := do(t, "GET", base+"/api/plan/receipts", "")
	var rows []engine.ReceiptRow
	if err := json.Unmarshal([]byte(body), &rows); err != nil {
		t.Fatalf("розбір відміток: %v (%s)", err, body)
	}
	out := make([]int64, 0, len(rows))
	for _, r := range rows {
		out = append(out, r.ID)
	}
	return out
}

func planProvides(t *testing.T, base string) float64 {
	t.Helper()
	_, body := do(t, "GET", base+"/api/summary", "")
	var sum struct {
		PlanProvidesUAH float64 `json:"plan_provides_uah"`
	}
	if err := json.Unmarshal([]byte(body), &sum); err != nil {
		t.Fatalf("розбір зведення: %v", err)
	}
	return sum.PlanProvidesUAH
}

// Прив'язана відмітка бере дозвіл ІЗ ПОТОКУ, а свого не має.
//
// Та сама межа, що вже проведена для частки в портфель, і потрібна вона з
// тієї ж причини: інакше в одного надходження стало б два дозволи —
// власний і джерела, — і котрий із них правда, не сказав би жоден екран.
// Перевіряється НАСКРІЗЬ, бо підстановка живе в ReceiptRows, а не в
// сховищі: у колонці лежить порожньо, і взяти дозвіл звідти означало б
// показати «можна всюди» там, де заборона є.
func TestBoundReceiptTakesUsesFromFlow(t *testing.T) {
	srv, _ := testServer(t)

	if resp, body := do(t, "POST", srv.URL+"/api/plan/flows",
		`{"name":"Оренда","kind":"income","amount":"10000.00","cadence":"month",`+
			`"from_date":"2020-01-05","uses":["invest"]}`); resp.StatusCode != http.StatusCreated {
		t.Fatalf("потік: %d %s", resp.StatusCode, body)
	}
	// Відмітка НЕ несе uses узагалі — саме так її шле чеклист.
	if resp, body := do(t, "POST", srv.URL+"/api/plan/receipts",
		fmt.Sprintf(`{"flow_id":1,"month":%q,"amount":"10000.00"}`, monthPlus(0)),
	); resp.StatusCode != http.StatusCreated {
		t.Fatalf("відмітка: %d %s", resp.StatusCode, body)
	}

	_, body := do(t, "GET", srv.URL+"/api/plan", "")
	var doc struct {
		Receipts []struct {
			FlowID int64    `json:"flow_id"`
			Uses   []string `json:"uses"`
		} `json:"receipts"`
	}
	if err := json.Unmarshal([]byte(body), &doc); err != nil {
		t.Fatalf("%v: %s", err, body)
	}
	if len(doc.Receipts) != 1 {
		t.Fatalf("відміток %d, чекали 1: %s", len(doc.Receipts), body)
	}
	if got := doc.Receipts[0].Uses; len(got) != 1 || got[0] != "invest" {
		t.Errorf("дозвіл відмітки %v, чекали [invest] — успадкований від потоку", got)
	}
}

// У «іншого» дозвіл ВЛАСНИЙ: потоку за ним немає, успадкувати нема від
// кого. Дзеркало попереднього тесту — разом вони й описують межу.
func TestOtherReceiptKeepsOwnUses(t *testing.T) {
	srv, _ := testServer(t)

	if resp, body := do(t, "POST", srv.URL+"/api/plan/receipts",
		fmt.Sprintf(`{"flow_id":0,"month":%q,"name":"Премія","amount":"5000.00","uses":["goals"]}`,
			monthPlus(0))); resp.StatusCode != http.StatusCreated {
		t.Fatalf("позапланове: %d %s", resp.StatusCode, body)
	}

	_, body := do(t, "GET", srv.URL+"/api/plan/receipts", "")
	if !strings.Contains(body, `"uses":["goals"]`) {
		t.Errorf("власний дозвіл позапланового не зберігся: %s", body)
	}
}

// Джерело видалили, а місяць, у якому воно ще платило, лишився в чеклисті: його
// кнопки мусять працювати, інакше задача «запиши надходження» висітиме без
// способу її виконати. Відмітка бере джерело таким, яким воно тоді було, — разом
// із валютою.
func TestMarkMonthOfDeletedSource(t *testing.T) {
	path := filepath.Join(t.TempDir(), "t.db")
	st, err := store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	srv := httptest.NewServer(New(st, testLogger()).Handler())
	t.Cleanup(srv.Close)

	flow := func(name, cur string) string {
		return fmt.Sprintf(`{"name":%q,"kind":"income","amount":"1000.00","currency":%q,`+
			`"cadence":"month","from_date":"2024-01-17"}`, name, cur)
	}
	ids := map[string]int64{}
	for _, f := range [][2]string{{"Видалене", "UAH"}, {"Змінене", "USD"}} {
		resp, b := do(t, "POST", srv.URL+"/api/plan/flows", flow(f[0], f[1]))
		var out struct{ ID int64 }
		if err := json.Unmarshal([]byte(b), &out); err != nil || resp.StatusCode != http.StatusCreated {
			t.Fatalf("додавання потоку: %d %s", resp.StatusCode, b)
		}
		ids[f[0]] = out.ID
	}
	gone, changed := ids["Видалене"], ids["Змінене"]
	// Заведені давно: мить журнал ставить сам, тож дату — окремим зʼєднанням.
	db, err := sql.Open("sqlite3", "file:"+path+"?_busy_timeout=5000")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(`UPDATE plan_flow_revisions SET changed_at='2024-01-01T00:00:00Z'`); err != nil {
		t.Fatal(err)
	}
	if resp, b := do(t, "DELETE", fmt.Sprintf("%s/api/plan/flows/%d", srv.URL, gone), ""); resp.StatusCode != http.StatusNoContent {
		t.Fatalf("видалення джерела: %d %s", resp.StatusCode, b)
	}
	if resp, b := do(t, "PUT", fmt.Sprintf("%s/api/plan/flows/%d", srv.URL, changed), flow("Змінене", "UAH")); resp.StatusCode != http.StatusNoContent {
		t.Fatalf("зміна валюти: %d %s", resp.StatusCode, b)
	}

	past := monthPlus(-1)
	mark := func(method, path string, flowID int64, month, amount string) (*http.Response, string) {
		t.Helper()
		return do(t, method, srv.URL+path, fmt.Sprintf(`{"flow_id":%d,"month":%q,"amount":%q}`, flowID, month, amount))
	}
	row := func(flowID int64) *engine.ExpectedReceipt {
		t.Helper()
		for _, e := range planDoc(t, srv.URL).Expected {
			if e.FlowID == flowID && e.Month == past {
				return &e
			}
		}
		t.Fatalf("у чеклисті за %s немає джерела %d", past, flowID)
		return nil
	}
	if r := row(gone); r.Receipt != nil {
		t.Fatalf("ще не відмічене: %+v", r.Receipt)
	}
	if resp, b := mark("POST", "/api/plan/receipts", gone, past, "1000"); resp.StatusCode != http.StatusCreated {
		t.Fatalf("«Отримано» за видаленим джерелом: %d %s", resp.StatusCode, b)
	}
	rec := row(gone).Receipt
	if rec == nil {
		t.Fatal("відмітки в чеклисті немає")
	}
	if resp, b := mark("PUT", fmt.Sprintf("/api/plan/receipts/%d", rec.ID), gone, past, "900"); resp.StatusCode != http.StatusNoContent {
		t.Fatalf("правка суми: %d %s", resp.StatusCode, b)
	}
	if got := row(gone).Receipt.Amount.Amount; got != "900.00" {
		t.Errorf("сума після правки %q", got)
	}
	// Джерело, заведене щойно, за минулий місяць відмітити далі можна.
	if resp, b := do(t, "POST", srv.URL+"/api/plan/flows", flow("Нове", "UAH")); resp.StatusCode != http.StatusCreated {
		t.Fatalf("додавання потоку: %d %s", resp.StatusCode, b)
	}
	if resp, b := mark("POST", "/api/plan/receipts", changed+1, past, "1000"); resp.StatusCode != http.StatusCreated {
		t.Errorf("щойно заведене джерело: %d %s", resp.StatusCode, b)
	}
	// Цього місяця видаленого вже немає ні в плані, ні в чеклисті.
	if resp, b := mark("POST", "/api/plan/receipts", gone, monthPlus(0), "1000"); resp.StatusCode != http.StatusNotFound {
		t.Errorf("поточний місяць видаленого джерела: %d %s", resp.StatusCode, b)
	}
	// Кнопка шле суму без валюти, і в рядку минулого місяця це долари.
	if resp, b := mark("POST", "/api/plan/receipts", changed, past, "1000"); resp.StatusCode != http.StatusCreated {
		t.Fatalf("джерело зі зміненою валютою: %d %s", resp.StatusCode, b)
	}
	if got := row(changed).Receipt.Amount.Currency; got != "USD" {
		t.Errorf("тисячу доларів записано як %s", got)
	}
}
