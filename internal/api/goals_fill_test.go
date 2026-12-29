package api

import (
	"encoding/json"
	"math"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/ODDsama/oddinvest/internal/domain"
	"github.com/ODDsama/oddinvest/internal/engine"
)

// --- стеля цілей: чиста арифметика ---

// --- черга в розкладці надходження ---

// Подушка забирає своє ПЕРШОЮ, цілі — з того, що лишилось.
//
// Порядок не стилістичний: аварія не має дати й може статись завтра, а річ,
// на яку збирають, дату має. Пустити цілі поперед подушки означало б
// платити за передбачуване з грошей, відкладених на непередбачуване.
func TestAllocateReserveBeforeGoals(t *testing.T) {
	srv, _ := testServer(t)

	if resp, b := do(t, "PUT", srv.URL+"/api/settings",
		`{"monthly_expenses":"10000","monthly_expenses_currency":"UAH","reserve_target_months":"6",
		  "reserve_fill_share_pct":"30","goals_fill_share_pct":"30","target_bonds_pct":"100"}`); resp.StatusCode >= 300 {
		t.Fatalf("налаштування: %d %s", resp.StatusCode, b)
	}
	// План доходу — без нього стелі нема від чого рахувати.
	if resp, b := do(t, "POST", srv.URL+"/api/plan/flows",
		`{"name":"Зарплата","kind":"income","amount":"50000.00","cadence":"month",
		  "from_date":"2026-01-01","invest_pct":"100"}`); resp.StatusCode != http.StatusCreated {
		t.Fatalf("потік: %d %s", resp.StatusCode, b)
	}
	if resp, b := do(t, "POST", srv.URL+"/api/goals",
		`{"name":"Авто","amount":"500000","currency":"UAH"}`); resp.StatusCode != http.StatusCreated {
		t.Fatalf("ціль: %d %s", resp.StatusCode, b)
	}

	var plan struct {
		Reserve *struct {
			AmountUAH float64 `json:"amount_uah"`
		} `json:"reserve"`
		Goals []struct {
			Name      string  `json:"name"`
			AmountUAH float64 `json:"amount_uah"`
		} `json:"goals"`
		GoalsUAH float64 `json:"goals_uah"`
		AvailUAH float64 `json:"avail_uah"`
		Note     string  `json:"note"`
	}
	_, body := do(t, "POST", srv.URL+"/api/allocate", `{"amount":"20000"}`)
	if err := json.Unmarshal([]byte(body), &plan); err != nil {
		t.Fatalf("allocate: %v: %s", err, body)
	}

	// Стеля подушки — 30% від 50 000 = 15 000; стеля цілей — стільки ж, але
	// різати їй уже нема з чого: подушка забрала 15 000 із 20 000, лишилось
	// 5 000, і саме вони йдуть у ціль.
	if plan.Reserve == nil || math.Abs(plan.Reserve.AmountUAH-15_000) > 0.01 {
		t.Fatalf("подушка взяла %+v, чекали 15 000", plan.Reserve)
	}
	if len(plan.Goals) != 1 || math.Abs(plan.Goals[0].AmountUAH-5_000) > 0.01 {
		t.Fatalf("цілі взяли %+v, чекали 5 000 залишку", plan.Goals)
	}
	if plan.Goals[0].Name != "Авто" {
		t.Errorf("вирізка не названа поіменно: %q", plan.Goals[0].Name)
	}
	// Усе розібрано — і нота мусить назвати ОБОХ, а не саму подушку.
	if plan.AvailUAH > 0.01 {
		t.Errorf("до паперів дійшло %.2f, а мало нічого", plan.AvailUAH)
	}
	if plan.Note == "" || !strings.Contains(plan.Note, "цілі") {
		t.Errorf("нота не називає цілей: %q", plan.Note)
	}
}

// Політика «звідки наповнювати» в цілей СВОЯ.
//
// Подушку багато хто свідомо наповнює лише зарплатою, а цілі — усім, що
// прийде. Спільний ключ віддав би обом найсуворішу з двох політик, а
// зникла вирізка без пояснення читається як поломка — тому перевіряється
// ще й причина.
func TestGoalsFillFromIsIndependentOfReserve(t *testing.T) {
	srv, _ := testServer(t)

	if resp, b := do(t, "PUT", srv.URL+"/api/settings",
		`{"goals_fill_share_pct":"50","goals_fill_from":"plan","target_bonds_pct":"100"}`); resp.StatusCode >= 300 {
		t.Fatalf("налаштування: %d %s", resp.StatusCode, b)
	}
	if resp, b := do(t, "POST", srv.URL+"/api/plan/flows",
		`{"name":"Зарплата","kind":"income","amount":"50000.00","cadence":"month",
		  "from_date":"2026-01-01","invest_pct":"100"}`); resp.StatusCode != http.StatusCreated {
		t.Fatalf("потік: %d %s", resp.StatusCode, b)
	}
	if resp, b := do(t, "POST", srv.URL+"/api/goals",
		`{"name":"Авто","amount":"500000","currency":"UAH"}`); resp.StatusCode != http.StatusCreated {
		t.Fatalf("ціль: %d %s", resp.StatusCode, b)
	}

	var plan struct {
		GoalsUAH     float64 `json:"goals_uah"`
		GoalsSkipWhy string  `json:"goals_skip_why"`
	}
	// Купон — це дохід ПОРТФЕЛЯ, а політика каже «лише плановий».
	_, body := do(t, "POST", srv.URL+"/api/allocate",
		`{"amount":"20000","source":"portfolio"}`)
	if err := json.Unmarshal([]byte(body), &plan); err != nil {
		t.Fatalf("allocate: %v: %s", err, body)
	}
	if plan.GoalsUAH > 0.01 {
		t.Errorf("цілі взяли %.2f з купона при політиці «лише планові»", plan.GoalsUAH)
	}
	if plan.GoalsSkipWhy == "" {
		t.Error("вирізка зникла мовчки — це читається як поломка, а не як рішення")
	}
}

// --- дозвіл конкретного надходження (0041) ---

// SOURCE_REF І Є ПРИЧИНА, ЧОМУ ДОЗВІЛ ЖИВЕ НЕ ЛИШЕ В СТЕЛІ МІСЯЦЯ.
//
// Стеля вже звужена (month_plan.plan_reserve_uah), але вона агрегатна:
// «цього місяця подушці належить 15 000» не знає, ЯКЕ саме надходження ти
// тримаєш у руках. Дозволені гроші могли прийти із зарплати, а розкладаєш
// ти оренду — і вирізки в неї бути не має.
//
// Наскрізно через справжній обробник навмисно: між дозволом і людиною
// стоять пошук потоку за посиланням, зведення з політикою й сама
// розкладка, і кожна з цих ланок уміє мовчки все дозволити.
func TestAllocateSourceRefRespectsFlowPermission(t *testing.T) {
	srv, _ := testServer(t)

	if resp, b := do(t, "PUT", srv.URL+"/api/settings",
		`{"monthly_expenses":"10000","monthly_expenses_currency":"UAH","reserve_target_months":"6",
		  "reserve_fill_share_pct":"30","target_bonds_pct":"100"}`); resp.StatusCode >= 300 {
		t.Fatalf("налаштування: %d %s", resp.StatusCode, b)
	}
	// Зарплата подушці дозволена, оренда — ні. Стеля місяця при цьому
	// НЕ нульова: саме тому агрегатного числа тут не досить.
	if resp, b := do(t, "POST", srv.URL+"/api/plan/flows",
		`{"name":"Зарплата","kind":"income","amount":"50000.00","cadence":"month",
		  "from_date":"2026-01-01","invest_pct":"100"}`); resp.StatusCode != http.StatusCreated {
		t.Fatalf("зарплата: %d %s", resp.StatusCode, b)
	}
	if resp, b := do(t, "POST", srv.URL+"/api/plan/flows",
		`{"name":"Оренда","kind":"income","amount":"20000.00","cadence":"month",
		  "from_date":"2026-01-01","invest_pct":"100","uses":["invest"]}`); resp.StatusCode != http.StatusCreated {
		t.Fatalf("оренда: %d %s", resp.StatusCode, b)
	}
	month := string(domain.NewDate(time.Now()))[:7]
	for _, flow := range []string{"1", "2"} {
		if resp, b := do(t, "POST", srv.URL+"/api/plan/receipts",
			`{"flow_id":`+flow+`,"month":"`+month+`","amount":"10000"}`); resp.StatusCode != http.StatusCreated {
			t.Fatalf("відмітка: %d %s", resp.StatusCode, b)
		}
	}

	var plan struct {
		Reserve *struct {
			AmountUAH float64 `json:"amount_uah"`
		} `json:"reserve"`
		ReserveSkipWhy string  `json:"reserve_skip_why"`
		AvailUAH       float64 `json:"avail_uah"`
	}
	get := func(bodyReq string) {
		plan.Reserve, plan.ReserveSkipWhy, plan.AvailUAH = nil, "", 0
		_, body := do(t, "POST", srv.URL+"/api/allocate", bodyReq)
		if err := json.Unmarshal([]byte(body), &plan); err != nil {
			t.Fatalf("allocate: %v: %s", err, body)
		}
	}

	// Без посилання — поведінка до появи поля: вирізка є.
	get(`{"amount":"10000"}`)
	if plan.Reserve == nil || plan.Reserve.AmountUAH <= 0 {
		t.Fatalf("без source_ref вирізки немає: %+v — тест перевіряв би не те", plan.Reserve)
	}
	before := plan.Reserve.AmountUAH

	// Зарплата — та сама вирізка: дозвіл у неї повний.
	get(`{"amount":"10000","source_ref":"receipt:1"}`)
	if plan.Reserve == nil || math.Abs(plan.Reserve.AmountUAH-before) > 0.01 {
		t.Errorf("зарплата дала вирізку %+v, чекали ту саму %.2f", plan.Reserve, before)
	}

	// Оренда — вирізки немає, і причина називає САМЕ ЇЇ.
	get(`{"amount":"10000","source_ref":"receipt:2"}`)
	if plan.Reserve != nil {
		t.Errorf("оренда дала вирізку %+v — вона подушці заборонена", plan.Reserve)
	}
	if !strings.Contains(plan.ReserveSkipWhy, "надходження") {
		t.Errorf("причина %q не про джерело: вона повела б у «Політику», де все правильно",
			plan.ReserveSkipWhy)
	}
	if math.Abs(plan.AvailUAH-10_000) > 0.01 {
		t.Errorf("до паперів дійшло %.2f, чекали всі 10 000", plan.AvailUAH)
	}
}

// Невідоме посилання — ПОМИЛКА, а не «обмежень немає».
//
// Мовчазний дефолт тут був би найгіршим виглядом збою: розкладка
// виглядала б звичайною й різала б подушку з грошей, яким це заборонено.
func TestAllocateUnknownSourceRefFails(t *testing.T) {
	srv, _ := testServer(t)

	if resp, _ := do(t, "POST", srv.URL+"/api/allocate",
		`{"amount":"1000","source_ref":"receipt:404"}`); resp.StatusCode != http.StatusNotFound {
		t.Errorf("неіснуюча відмітка мала дати 404, маємо %d", resp.StatusCode)
	}
	if resp, _ := do(t, "POST", srv.URL+"/api/allocate",
		`{"amount":"1000","source_ref":"хтозна"}`); resp.StatusCode != http.StatusBadRequest {
		t.Errorf("сміття в посиланні мало дати 400, маємо %d", resp.StatusCode)
	}
}

// Кнопка «Розкласти» пише КНИЖКОВІ суми, хоч би в чому звітував документ.
//
// Модалка записувала подушку й цілі з amount_uah — числа, яке презентер
// уже переклав у валюту звітності, — під currency "UAH". У доларовому
// вигляді 15 000 ₴ ставали записом на ~340 ₴. Тепер поруч є book_uah
// (тег native): те саме число в гривні, якого переклад не чіпає, і пише
// саме його.
func TestAllocateCarriesBookAmountsInReportCurrency(t *testing.T) {
	srv, st := testServer(t)
	seed(t, st) // курс USD 44.1234
	if resp, b := do(t, "PUT", srv.URL+"/api/settings",
		`{"monthly_expenses":"10000","monthly_expenses_currency":"UAH","reserve_target_months":"6",
		  "reserve_fill_share_pct":"30","goals_fill_share_pct":"30","target_bonds_pct":"100",
		  "report_currency":"USD"}`); resp.StatusCode >= 300 {
		t.Fatalf("налаштування: %d %s", resp.StatusCode, b)
	}
	if resp, b := do(t, "POST", srv.URL+"/api/plan/flows",
		`{"name":"Зарплата","kind":"income","amount":"50000.00","cadence":"month",
		  "from_date":"2026-01-01","invest_pct":"100"}`); resp.StatusCode != http.StatusCreated {
		t.Fatalf("потік: %d %s", resp.StatusCode, b)
	}
	if resp, b := do(t, "POST", srv.URL+"/api/goals",
		`{"name":"Авто","amount":"500000","currency":"UAH"}`); resp.StatusCode != http.StatusCreated {
		t.Fatalf("ціль: %d %s", resp.StatusCode, b)
	}
	var plan struct {
		Reserve *struct {
			AmountUAH float64 `json:"amount_uah"`
			BookUAH   float64 `json:"book_uah"`
		} `json:"reserve"`
		Goals []struct {
			AmountUAH float64 `json:"amount_uah"`
			BookUAH   float64 `json:"book_uah"`
		} `json:"goals"`
	}
	_, body := do(t, "POST", srv.URL+"/api/allocate", `{"amount":"20000"}`)
	if err := json.Unmarshal([]byte(body), &plan); err != nil {
		t.Fatalf("allocate: %v: %s", err, body)
	}
	if plan.Reserve == nil || math.Abs(plan.Reserve.BookUAH-15_000) > 0.01 {
		t.Fatalf("подушка для запису %+v, чекали 15 000 ₴", plan.Reserve)
	}
	if math.Abs(plan.Reserve.AmountUAH-15_000) < 1 {
		t.Errorf("показна сума мала бути в доларах, а лишилась гривнею: %.2f", plan.Reserve.AmountUAH)
	}
	if len(plan.Goals) != 1 || math.Abs(plan.Goals[0].BookUAH-5_000) > 0.01 {
		t.Fatalf("ціль для запису %+v, чекали 5 000 ₴", plan.Goals)
	}
}

// Відмічають валову суму, а в портфель іде ЧАСТКА джерела — розкладається
// вона, а не вся зарплата. Доти зарплата з часткою 10 % розписувалась по
// паперах цілком, і вирізка резерву, яку модалка записує, бралась із неї ж.
func TestAllocateTakesPortfolioShareOfSource(t *testing.T) {
	srv, _ := testServer(t)
	post := func(path, body string) {
		t.Helper()
		if resp, b := do(t, "POST", srv.URL+path, body); resp.StatusCode != http.StatusCreated {
			t.Fatalf("%s: %d %s", path, resp.StatusCode, b)
		}
	}
	if resp, b := do(t, "PUT", srv.URL+"/api/settings",
		`{"monthly_expenses":"10000","monthly_expenses_currency":"UAH","reserve_target_months":"6",
		  "reserve_fill_share_pct":"30","target_bonds_pct":"100"}`); resp.StatusCode >= 300 {
		t.Fatalf("налаштування: %d %s", resp.StatusCode, b)
	}
	// Платіжний день не важить: цей місяць розкладається за теперішнім планом.
	post("/api/plan/flows", `{"name":"Зарплата","kind":"income","amount":"20000.00","cadence":"month",
		"from_date":"2026-01-01","invest_pct":"10"}`)
	post("/api/plan/flows", `{"name":"На картку","kind":"income","amount":"30000.00","cadence":"month",
		"from_date":"2026-01-01","invest_pct":"0"}`)
	month := string(domain.NewDate(time.Now()))[:7]
	post("/api/plan/receipts", `{"flow_id":1,"month":"`+month+`","amount":"20000"}`)
	post("/api/plan/receipts", `{"flow_id":0,"month":"`+month+`","name":"Премія","amount":"8000.01","invest_pct":"25"}`)
	post("/api/plan/receipts", `{"flow_id":2,"month":"`+month+`","amount":"30000"}`)

	type alloc struct {
		Amount    engine.MoneyJSON  `json:"amount"`
		Gross     *engine.MoneyJSON `json:"gross"`
		Share     *engine.MoneyJSON `json:"share"`
		Spent     *engine.MoneyJSON `json:"spent"`
		AmountUAH float64           `json:"amount_uah"`
		Reserve   *struct {
			BookUAH float64 `json:"book_uah"`
		} `json:"reserve"`
	}
	get := func(body string) (a alloc) {
		t.Helper()
		resp, b := do(t, "POST", srv.URL+"/api/allocate", body)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("%s: %d %s", body, resp.StatusCode, b)
		}
		if err := json.Unmarshal([]byte(b), &a); err != nil {
			t.Fatal(err)
		}
		return a
	}

	// Сума розкладки дорівнює смузі під рядком цього надходження
	// (GET /api/month-split).
	var split struct {
		Sources []struct {
			Ref string  `json:"ref"`
			UAH float64 `json:"uah"`
		} `json:"sources"`
	}
	_, b := do(t, "GET", srv.URL+"/api/month-split", "")
	if err := json.Unmarshal([]byte(b), &split); err != nil {
		t.Fatal(err)
	}
	inSplit := map[string]float64{}
	for _, s := range split.Sources {
		inSplit[s.Ref] = s.UAH
	}
	a := get(`{"amount":"20000","source_ref":"receipt:1"}`)
	if a.AmountUAH != 2_000 || a.Amount.Amount != "2000.00" || a.AmountUAH != inSplit["flow:1"] {
		t.Errorf("розкладено %.2f (%+v), чекали 2000 — 10 %% від 20 000, у смузі %.2f",
			a.AmountUAH, a.Amount, inSplit["flow:1"])
	}
	if a.Gross == nil || a.Gross.Amount != "20000.00" {
		t.Errorf("уся сума не названа: %+v — розкладка 2 000 із 20 000 читалась би як загублені гроші", a.Gross)
	}
	// Паперів із ціною тут немає, тож резерв добирає все — і це число
	// модалка запише. Більше за частку воно бути не може.
	if a.Reserve == nil || a.Reserve.BookUAH != 2_000 {
		t.Errorf("у резерв %+v, чекали 2000", a.Reserve)
	}
	// Позапланове має власну частку.
	if a := get(`{"amount":"8000.01","source_ref":"receipt:2"}`); a.AmountUAH != 2_000 || a.AmountUAH != inSplit["receipt:2"] {
		t.Errorf("премія: розкладено %.2f, чекали 2000 — 25 %% від 8 000,01, у смузі %.2f", a.AmountUAH, inSplit["receipt:2"])
	}
	// Без посилання — виплата портфеля чи ручна сума: вся й без пояснення.
	if a := get(`{"amount":"20000"}`); a.AmountUAH != 20_000 || a.Gross != nil {
		t.Errorf("без посилання: %.2f, уся сума %+v", a.AmountUAH, a.Gross)
	}
	// Витрат місяця немає — про них і мови немає.
	if a := get(`{"amount":"20000","source_ref":"receipt:1"}`); a.Share == nil || a.Share.Amount != "2000.00" || a.Spent != nil {
		t.Errorf("частка %+v, витрати %+v", a.Share, a.Spent)
	}
	// Частка 0 % — розкладати нічого, і це сказано словами.
	if resp, b := do(t, "POST", srv.URL+"/api/allocate", `{"amount":"30000","source_ref":"receipt:3"}`); resp.StatusCode != http.StatusBadRequest || !strings.Contains(b, "в портфель не йде нічого") {
		t.Errorf("частка 0 %%: %d %s", resp.StatusCode, b)
	}
}

// Витрати місяця розкладка знімає так само, як смуга під рядком: скільки на
// смузі лишається після витрат, стільки й розкладається, а разом надходження
// дають рівно план місяця. Доти під зарплатою стояло 12 000, а кнопка поруч
// розписувала всі 30 000.
func TestAllocateTakesMonthSpendingLikeStrip(t *testing.T) {
	srv, st := testServer(t)
	seed(t, st) // курс: премія в доларах
	post := func(path, body string) {
		t.Helper()
		if resp, b := do(t, "POST", srv.URL+path, body); resp.StatusCode != http.StatusCreated {
			t.Fatalf("%s: %d %s", path, resp.StatusCode, b)
		}
	}
	month := string(domain.NewDate(time.Now()))[:7]
	post("/api/plan/flows", `{"name":"Зарплата","kind":"income","amount":"60000.00","cadence":"month",
		"from_date":"2026-01-01","invest_pct":"50"}`)
	post("/api/plan/flows", `{"name":"Комуналка","kind":"expense","amount":"18000.00","cadence":"month",
		"from_date":"2026-01-01","invest_pct":"100"}`)
	post("/api/plan/receipts", `{"flow_id":1,"month":"`+month+`","amount":"60000"}`)

	type alloc struct {
		Amount, Gross, Share, Spent *engine.MoneyJSON
		AmountUAH                   float64 `json:"amount_uah"`
	}
	get := func(ref, amount, cur string) (a alloc) {
		t.Helper()
		resp, b := do(t, "POST", srv.URL+"/api/allocate", `{"amount":"`+amount+`","currency":"`+cur+`","source_ref":"`+ref+`"}`)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("%s: %d %s", ref, resp.StatusCode, b)
		}
		if err := json.Unmarshal([]byte(b), &a); err != nil {
			t.Fatal(err)
		}
		return a
	}
	strips := func() map[string]float64 {
		t.Helper()
		var split struct {
			Sources []struct {
				Ref   string  `json:"ref"`
				UAH   float64 `json:"uah"`
				Spent float64 `json:"spent_uah"`
			} `json:"sources"`
		}
		_, b := do(t, "GET", srv.URL+"/api/month-split", "")
		if err := json.Unmarshal([]byte(b), &split); err != nil {
			t.Fatal(err)
		}
		out := map[string]float64{}
		for _, s := range split.Sources {
			out[s.Ref] = s.UAH - s.Spent
		}
		return out
	}

	a := get("receipt:1", "60000", "UAH")
	if a.AmountUAH != 12_000 || strips()["flow:1"] != 12_000 {
		t.Errorf("розкладено %.2f, на смузі %.2f, чекали 12 000", a.AmountUAH, strips()["flow:1"])
	}
	if a.Gross == nil || a.Share == nil || a.Spent == nil ||
		a.Gross.Amount != "60000.00" || a.Share.Amount != "30000.00" || a.Spent.Amount != "18000.00" {
		t.Errorf("пояснення: усе %+v, частка %+v, витрати %+v", a.Gross, a.Share, a.Spent)
	}

	// Премія бере на себе свою частину витрат, і обидві суми йдуть за смугами.
	// Долар округлено до цента — у гривні це до 23 копійок.
	post("/api/plan/receipts", `{"flow_id":0,"month":"`+month+`","name":"Премія","amount":"333.33","currency":"USD","invest_pct":"100"}`)
	left := strips()
	salary, bonus := get("receipt:1", "60000", "UAH"), get("receipt:2", "333.33", "USD")
	if salary.AmountUAH != left["flow:1"] || math.Abs(bonus.AmountUAH-left["receipt:2"]) > 0.23 {
		t.Errorf("зарплата %.2f, премія %.2f; на смугах %.2f і %.2f",
			salary.AmountUAH, bonus.AmountUAH, left["flow:1"], left["receipt:2"])
	}
	if bonus.Share != nil || bonus.Spent == nil {
		t.Errorf("премія йде в портфель уся: частка %+v, витрати %+v", bonus.Share, bonus.Spent)
	}

	// Витрати більші за все, що зайшло: розкладати нічого, і це сказано словами.
	post("/api/plan/flows", `{"name":"Ремонт","kind":"expense","amount":"90000.00","cadence":"month",
		"from_date":"2026-01-01","invest_pct":"100"}`)
	if resp, b := do(t, "POST", srv.URL+"/api/allocate", `{"amount":"60000","source_ref":"receipt:1"}`); resp.StatusCode != http.StatusBadRequest || !strings.Contains(b, "витрати") {
		t.Errorf("витрати понад дохід: %d %s", resp.StatusCode, b)
	}
}
