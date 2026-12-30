package api

import (
	"cmp"
	"encoding/json"
	"fmt"
	"log/slog"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/ODDsama/oddinvest/internal/store"
)

// Кожен журнал і довідник, що пишеться через API, відповідає на ті самі питання:
// створене видно, виправлене видно, видаленого немає; запису, якого немає чи
// який лежить в іншому портфелі, не змінити й не видалити — 404, а не тихий
// успіх.
//
// Новий маршрут запису без рядка тут валить TestWrites: перелік звіряється з
// усіма mux.Handle у пакеті.
//
// У тілах і адресах: @N — день від сьогодні (guardBody), $назва — запис того
// портфеля, з якого пишуть (fixture), {поле} — поле самого запису.
type writeRow struct {
	name string
	path string // звідки читають; типово сюди ж створюють, а запис — path/{id}
	at   string // ключ, під яким рядки лежать у відповіді; порожньо — сама відповідь
	post string // куди створюють, коли не в path
	item string // адреса запису, коли не path/{id}
	put  string // метод і адреса правки, коли не PUT на адресу запису

	upsert bool // правка — повторний запис із тим самим ключем, а не за адресою

	add, made    string // тіло нового і чим його видно; без add запис уже у фікстурі
	edit, edited string
	odd          string // правка, про яку сервер перепитав би, якби запис був
	gone         string // як запис зветься у 404
	shared       string // чому його бачить кожен портфель
}

var writeRows = []writeRow{
	{name: "лоти", path: "lots", gone: "лот",
		add:  `{"isin":"UA4000227748","qty":3,"price_per_bond":"1000","buy_date":"@-9","channel":"nord","note":"новий"}`,
		made: `"note":"новий"`,
		edit: `{"isin":"UA4000227748","qty":4,"price_per_bond":"1000","buy_date":"@-9","channel":"nord","note":"новий"}`, edited: `"qty":4`,
		odd: `{"isin":"UA4000227748","qty":4,"price_per_bond":"500","buy_date":"@-9"}`},
	{name: "продажі", path: "sales", gone: "продаж",
		add:  `{"lot_id":$lot,"qty":1,"clean_per_bond":"990","sale_date":"@-9","note":"новий"}`,
		made: `"note":"новий"`,
		edit: `{"lot_id":$lot,"qty":1,"clean_per_bond":"991","sale_date":"@-9","note":"новий"}`, edited: `"991.00"`,
		odd: `{"lot_id":$lot,"qty":1,"clean_per_bond":"500","sale_date":"@-9"}`},
	{name: "вклади", path: "term-deposits", gone: "вклад",
		add:  `{"bank":"банк","principal":"700","rate_pct":"15","open_date":"@-60","maturity_date":"@300","goal_id":"$goal","note":"новий"}`,
		made: `"note":"новий"`,
		edit: `{"bank":"банк","principal":"710","rate_pct":"15","open_date":"@-60","maturity_date":"@300","goal_id":"$goal","note":"новий"}`, edited: `"710.00"`,
		odd: `{"principal":"710","rate_pct":"155","open_date":"@-60","maturity_date":"@300"}`},
	{name: "розірвання вкладу", path: "term-deposits", gone: "вклад",
		add:  `{"bank":"банк","principal":"720","rate_pct":"15","open_date":"@-60","maturity_date":"@300"}`,
		made: `"720.00"`,
		edit: `{"bank":"банк","principal":"720","rate_pct":"15","open_date":"@-60","maturity_date":"@300","closed_date":"@-1","closed_amount":"725"}`, edited: `"725.00"`},
	{name: "поповнення вкладу", path: "term-deposits", at: "topups", gone: "поповнення вкладу",
		post: "term-deposits/$deposit/topups", item: "term-deposits/$deposit/topups/{id}",
		add: `{"date":"@-9","amount":"77"}`, made: `"77.00"`,
		edit: `{"date":"@-9","amount":"78"}`, edited: `"78.00"`},

	{name: "рухи резерву", path: "reserve", gone: "рух резерву",
		add: `{"date":"@-9","amount":"50","loan_id":$loan,"note":"новий"}`, made: `"note":"новий"`,
		edit: `{"date":"@-9","amount":"55","note":"новий"}`, edited: `"55.00"`,
		odd: `{"date":"@-9","amount":"-99999"}`},
	{name: "позики з резерву", path: "reserve/loans", gone: "позика з резерву",
		add: `{"op_id":$op,"rate_pct":"12","note":"новий"}`, made: `"note":"новий"`,
		edit: `{"rate_pct":"13","note":"новий"}`, edited: `"rate_pct":13`},
	{name: "папери без спреду", path: "reserve/offers", gone: "папір без спреду",
		add: `{"broker":"nord","isin":"UA4000227748"}`, made: `"UA4000227748"`,
		edit: `{"broker":"nord","isin":"UA4000239040"}`, edited: `"UA4000239040"`},

	{name: "цілі", path: "goals", gone: "ціль",
		add: `{"name":"Човен","amount":"900"}`, made: `"Човен"`,
		edit: `{"name":"Човен","amount":"910"}`, edited: `"910.00"`},
	{name: "рухи цілей", path: "goal-ops", gone: "рух цілі",
		add: `{"goal_id":"$goal","date":"@-9","amount":"60","note":"новий"}`, made: `"note":"новий"`,
		edit: `{"goal_id":"$goal","date":"@-9","amount":"65","note":"новий"}`, edited: `"65.00"`,
		odd: `{"goal_id":"$goal","date":"@-9","amount":"-99999"}`},
	{name: "проміжні цілі", path: "capital-milestones", gone: "проміжна ціль",
		add: `{"name":"Рубіж","amount":"1000"}`, made: `"Рубіж"`,
		edit: `{"name":"Рубіж","amount":"1100"}`, edited: `"1100.00"`},

	{name: "борги", path: "debts", gone: "борг",
		add: `{"name":"Картка 2","kind":"card","statement_day":"10","apr_pct":"40"}`, made: `"Картка 2"`,
		edit: `{"name":"Картка 2","kind":"card","statement_day":"20","apr_pct":"40"}`, edited: `"statement_day":20`},
	{name: "розстрочки", path: "debts", gone: "борг",
		add:  `{"name":"Диван","kind":"installment","card_id":"$card","principal":"1200","payments_total":"12","first_payment_date":"@-9"}`,
		made: `"Диван"`,
		edit: `{"name":"Диван","kind":"installment","card_id":"$card","principal":"1300","payments_total":"12","first_payment_date":"@-9"}`, edited: `"1300.00"`},
	{name: "рухи боргу", path: "debt-ops", gone: "рух боргу",
		add: `{"debt_id":"$card","date":"@-9","kind":"payment","amount":"30","note":"новий"}`, made: `"note":"новий"`,
		edit: `{"debt_id":"$card","date":"@-9","kind":"payment","amount":"35","note":"новий"}`, edited: `"35.00"`},
	{name: "звірки боргу", path: "debt-marks", gone: "звірка боргу",
		add: `{"debt_id":"$card","date":"@-9","balance":"-40","note":"новий"}`, made: `"note":"новий"`,
		edit: `{"debt_id":"$card","date":"@-9","balance":"-45","note":"новий"}`, edited: `"-45.00"`},

	{name: "операції фондів", path: "funds", gone: "операція фонду",
		add:  `{"date":"@-9","fund":"Фонд","kind":"buy","qty":2,"amount":"20","broker":"nord","note":"новий"}`,
		made: `"note":"новий"`,
		edit: `{"date":"@-9","fund":"Фонд","kind":"buy","qty":2,"amount":"21","broker":"nord","note":"новий"}`, edited: `"21.00"`},
	{name: "довідник фондів", path: "fund-catalog", gone: "фонд", made: `"Порожній"`,
		edit: `{"name":"Перейменований"}`, edited: `"Перейменований"`,
		shared: "фонд — той самий у всіх, свої в портфеля лише операції"},
	{name: "ціни фондів", path: "fund-prices", gone: "позначка ціни",
		add: `{"fund_id":$fund,"points":[{"date":"@-9","price":"10.5"}]}`, made: `"price":10.5`,
		edit: `{"date":"@-9","price":"10.6"}`, edited: `"price":10.6`,
		shared: "ціна сертифіката одна для всіх"},

	{name: "рахунки НПФ", path: "npf-accounts", gone: "пенсійний рахунок",
		add: `{"name":"НПФ новий"}`, made: `"НПФ новий"`,
		edit: `{"name":"НПФ новий","contrib_day":7}`, edited: `"contrib_day":7`},
	{name: "остання ЧВОПА рахунку", path: "npf-accounts", gone: "пенсійний рахунок",
		put: "PUT npf-accounts/{id}/nav",
		add: `{"name":"НПФ новий"}`, made: `"НПФ новий"`,
		edit: `{"nav":"3.1","date":"@-1"}`, edited: `"nav":3.1`},
	{name: "внески НПФ", path: "npf", gone: "внесок",
		add: `{"npf_id":$npf,"date":"@-9","amount":"25","units":"10","note":"новий"}`, made: `"note":"новий"`,
		edit: `{"npf_id":$npf,"date":"@-9","amount":"26","units":"10","note":"новий"}`, edited: `"26.00"`,
		odd: `{"npf_id":$npf,"date":"@-9","amount":"260","units":"10"}`},
	{name: "історія ЧВОПА", path: "npf-nav", gone: "точка ЧВОПА",
		add: `{"npf_id":$npf,"points":[{"date":"@-9","nav":"2.6"}]}`, made: `"nav":2.6`,
		edit: `{"date":"@-9","nav":"2.7"}`, edited: `"nav":2.7`},

	{name: "потоки плану", path: "plan/flows", gone: "плановий потік",
		add:  `{"name":"Внесок","kind":"expense","amount":"10","cadence":"month","from_date":"@-60","dest":"npf:$npf"}`,
		made: `"Внесок"`,
		edit: `{"name":"Внесок","kind":"expense","amount":"11","cadence":"month","from_date":"@-60","dest":"npf:$npf"}`, edited: `"11.00"`},
	{name: "відмітки надходжень", path: "plan/receipts", gone: "відмітка надходження",
		add: `{"flow_id":$flow,"month":"$month","amount":"900","note":"новий"}`, made: `"note":"новий"`,
		edit: `{"flow_id":$flow,"month":"$month","amount":"910","note":"новий"}`, edited: `"910.00"`},
	{name: "планові витрати", path: "plan/expenses", gone: "планова витрата",
		add: `{"name":"Зимова гума","amount":"400","due_date":"@30"}`, made: `"Зимова гума"`,
		edit: `{"name":"Зимова гума","amount":"400","due_date":"@30","paid_date":"@-1"}`, edited: `"paid_date":"@-1"`},
	{name: "дії плану", path: "plan/actions", gone: "планова дія",
		add: `{"date":"@30","type":"set_shares","usd_share_pct":"40","note":"новий"}`, made: `"note":"новий"`,
		edit: `{"date":"@30","type":"set_shares","usd_share_pct":"41","note":"новий"}`, edited: `"usd_share_pct":41`},

	{name: "брокери", path: "brokers", gone: "брокер",
		add: `{"name":"Новий"}`, made: `"Новий"`,
		edit: `{"name":"Виправлений"}`, edited: `"Виправлений"`},
	{name: "ручні ціни", path: "quotes", at: "rows", gone: "ручна ціна",
		post: "quotes/manual", put: "POST quotes/manual", upsert: true,
		item: "quotes/manual/{isin}?source={source}&date={date}",
		add:  `{"isin":"UA4000227748","source":"сусід","date":"@-9","price":"1001"}`, made: `"сусід"`,
		edit: `{"isin":"UA4000227748","source":"сусід","date":"@-9","price":"1002"}`, edited: `"1002.00"`,
		shared: "папір у продавця коштує однаково, хто б його не питав"},
	{name: "портфелі", path: "portfolios", item: "portfolios/{slug}", gone: "портфель",
		add: `{"slug":"mum","name":"Мама"}`, made: `"Мама"`,
		edit: `{"name":"Матуся"}`, edited: `"Матуся"`,
		shared: "перелік портфелів один на всіх"},
}

// writeStates — те, що пишуть цілком, без окремих записів: друге значення
// замінює перше.
var writeStates = []struct {
	name, get, put string
	first, sees    string
	second, then   string
	lost           string // тіло про те, чого в портфелі немає
	shared         string
}{
	{name: "налаштування", get: "settings", put: "PUT settings",
		first: `{"usd_target_share_pct":"31"}`, sees: `"usd_target_share_pct":"31"`,
		second: `{"usd_target_share_pct":"32"}`, then: `"usd_target_share_pct":"32"`},
	{name: "приховані рядки", get: "hidden-rows", put: "PUT hidden-rows",
		first: `["bond:A"]`, sees: `"bond:A"`, second: `["bond:B"]`, then: `"bond:B"`},
	{name: "звідки читати виписку", get: "import/since", put: "PUT import/since",
		first: `{"since":"@-9"}`, sees: `"@-9"`, second: `{"since":"@-8"}`, then: `"@-8"`},
	{name: "«Отримано»", get: "calendar", put: "POST payments/status",
		first: `{"isin":"UA4000227748","pay_date":"@400","status":"received"}`, sees: `"status":"received"`,
		second: `{"isin":"UA4000227748","pay_date":"@400","status":"none"}`, then: `"UA4000227748"`,
		lost: `{"isin":"UA4000239040","pay_date":"@400","status":"received"}`},
	{name: "порядок рядків", get: "nav-order", put: "PUT nav-order",
		first: `{"portfolio":["a","b"]}`, sees: `["a","b"]`, second: `{"portfolio":["b","a"]}`, then: `["b","a"]`,
		shared: "звичка людини, а не властивість портфеля"},
}

// writesElsewhere — маршрути запису, яким у таблиці не місце.
var writesElsewhere = map[string]string{
	"POST /api/refresh":              "ходить у НБУ; пише лише довідник і курси",
	"POST /api/quotes/refresh":       "ходить на сайт цін",
	"POST /api/import":               "файл, а не запис: TestImport…",
	"POST /api/restore":              "замінює все одразу: TestRestore… і store/backup_test.go",
	"POST /api/allocate":             "лише рахує",
	"POST /api/switch":               "лише рахує",
	"POST /api/policy/preview":       "лише рахує",
	"POST /api/auth/setup":           "вхід: auth_test.go",
	"PUT /api/auth/password":         "вхід: auth_test.go",
	"POST /api/auth/token":           "вхід: auth_test.go",
	"DELETE /api/auth/token":         "вхід: auth_test.go",
	"POST /api/auth/sessions/revoke": "вхід: auth_test.go",
	"POST /api/login":                "вхід: auth_test.go",
	"POST /api/logout":               "вхід: auth_test.go",
	"POST /api/remote/connect":       "тунель: internal/tunnel",
	"POST /api/remote/cert":          "тунель: internal/tunnel",
	"POST /api/remote/disconnect":    "тунель: internal/tunnel",
}

const writesOther = "other"

var handleCall = regexp.MustCompile(`\.Handle(?:Func)?\("([^"]+)"`)

// writeRoutes — усі зареєстровані маршрути, що не лише читають.
func writeRoutes(t *testing.T) []string {
	t.Helper()
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		src, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range handleCall.FindAllStringSubmatch(string(src), -1) {
			if !strings.HasPrefix(m[1], "GET ") {
				out = append(out, m[1])
			}
		}
	}
	return out
}

// writesHub — два портфелі з однаковою фікстурою й перелік маршрутів, які
// відповіли успіхом.
type writesHub struct {
	url  string
	refs map[string]map[string]string // портфель → $назва → id

	mu  sync.Mutex
	hit map[string]bool
}

func newWritesHub(t *testing.T) *writesHub {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	guardDirectory(t, st)
	log := slog.New(slog.DiscardHandler)
	routes := NewHub(st, New(st, log), log, nil).Handler()
	h := &writesHub{hit: map[string]bool{}, refs: map[string]map[string]string{}}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sw := &statusWriter{ResponseWriter: w}
		routes.ServeHTTP(sw, r)
		if sw.code < http.StatusBadRequest {
			h.mu.Lock()
			h.hit[r.Pattern] = true
			h.mu.Unlock()
		}
	}))
	t.Cleanup(srv.Close)
	h.url = srv.URL + "/api/"
	if code, b := h.do(t, store.MainSlug, "POST", "portfolios", `{"slug":"other","name":"Інший"}`); code != http.StatusCreated {
		t.Fatalf("портфель: %d %s", code, b)
	}
	for _, slug := range []string{store.MainSlug, writesOther} {
		h.fixture(t, slug)
	}
	return h
}

// fixture — по одному запису кожного виду, на який посилаються інші.
func (h *writesHub) fixture(t *testing.T, slug string) {
	t.Helper()
	refs := map[string]string{"month": guardBody("@0")[:7]}
	h.refs[slug] = refs
	for _, r := range []struct{ ref, path, body string }{
		{"lot", "lots", `{"isin":"UA4000227748","qty":10,"price_per_bond":"1000","buy_date":"@-60","channel":"nord"}`},
		{"deposit", "term-deposits", `{"bank":"банк","principal":"1000","rate_pct":"15","open_date":"@-60","maturity_date":"@300"}`},
		{"", "reserve", `{"date":"@-60","amount":"5000"}`},
		{"op", "reserve", `{"date":"@-50","amount":"-100"}`},
		{"lent", "reserve", `{"date":"@-40","amount":"-200"}`},
		{"loan", "reserve/loans", `{"op_id":$lent,"rate_pct":"10"}`},
		{"goal", "goals", `{"name":"Авто","amount":"20000"}`},
		{"card", "debts", `{"name":"Картка","kind":"card","statement_day":"10","apr_pct":"40"}`},
		{"npf", "npf-accounts", `{"name":"НПФ ` + slug + `"}`},
		{"", "npf", `{"npf_id":$npf,"date":"@-60","amount":"250","units":"100"}`},
		{"flow", "plan/flows", `{"name":"Зарплата","kind":"income","amount":"1000","cadence":"month","from_date":"@-60"}`},
		{"", "funds", `{"date":"@-60","fund":"Фонд","kind":"buy","qty":100,"amount":"1000","broker":"nord"}`},
		{"spare", "funds", `{"date":"@-60","fund":"Порожній","kind":"buy","qty":1,"amount":"10","broker":"nord"}`},
	} {
		code, b := h.do(t, slug, "POST", r.path, h.fill(slug, r.body))
		var out struct{ ID json.Number }
		if code != http.StatusCreated || json.Unmarshal([]byte(b), &out) != nil {
			t.Fatalf("фікстура %s, %s: %d %s", slug, r.path, code, b)
		}
		if r.ref != "" {
			refs[r.ref] = out.ID.String()
		}
	}
	refs["fund"] = fmt.Sprint(h.find(t, slug, writeRow{path: "fund-catalog"}, `"Фонд"`)["id"])
	// Фонд без операцій: довідник заповнюють самі операції, окремого POST немає.
	if code, b := h.do(t, slug, "DELETE", "funds/"+refs["spare"], ""); code != http.StatusNoContent {
		t.Fatalf("фікстура %s: %d %s", slug, code, b)
	}
}

func (h *writesHub) do(t *testing.T, slug, method, path, body string) (int, string) {
	t.Helper()
	resp, b := doP(t, method, h.url+path, body, inPortfolio(slug))
	return resp.StatusCode, b
}

var writeRef = regexp.MustCompile(`\$[a-z]+`)

// fill — дні й записи портфеля slug; порожній slug — записи, яких немає ніде.
func (h *writesHub) fill(slug, s string) string {
	return writeRef.ReplaceAllStringFunc(guardBody(s), func(m string) string {
		if slug == "" && m != "$month" {
			return "999999"
		}
		return h.refs[cmp.Or(slug, store.MainSlug)][m[1:]]
	})
}

var rowField = regexp.MustCompile(`\{([a-z]+)\}`)

// address — адреса запису з полями rec, якою її склав би портфель slug: у
// поповнення в ній стоїть ще й свій вклад.
func (h *writesHub) address(slug string, r writeRow, rec map[string]any) string {
	return rowField.ReplaceAllStringFunc(h.fill(slug, cmp.Or(r.item, r.path+"/{id}")), func(m string) string {
		return fmt.Sprint(rec[m[1:len(m)-1]])
	})
}

// find — запис портфеля slug, у якому є made; nil — такого немає.
func (h *writesHub) find(t *testing.T, slug string, r writeRow, made string) map[string]any {
	t.Helper()
	code, b := h.do(t, slug, "GET", r.path, "")
	if code != http.StatusOK {
		t.Fatalf("GET %s: %d %s", r.path, code, b)
	}
	for _, raw := range rowsAt(t, json.RawMessage(b), r.at) {
		if !strings.Contains(string(raw), guardBody(made)) {
			continue
		}
		var rec map[string]any
		dec := json.NewDecoder(strings.NewReader(string(raw)))
		dec.UseNumber() // id — цілим, а не 1e+06
		if err := dec.Decode(&rec); err != nil {
			t.Fatal(err)
		}
		return rec
	}
	return nil
}

// rowsAt — рядки відповіді: вона сама або все, що лежить у ній під ключем at.
func rowsAt(t *testing.T, doc json.RawMessage, at string) []json.RawMessage {
	t.Helper()
	var list []json.RawMessage
	if json.Unmarshal(doc, &list) == nil {
		if at == "" {
			return list
		}
		var out []json.RawMessage
		for _, x := range list {
			out = append(out, rowsAt(t, x, at)...)
		}
		return out
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(doc, &fields); err != nil {
		t.Fatalf("%v: %s", err, doc)
	}
	if fields[at] == nil {
		return nil
	}
	return rowsAt(t, fields[at], "")
}

func TestWrites(t *testing.T) {
	h := newWritesHub(t)
	ran := 0
	for _, r := range writeRows {
		t.Run(r.name, func(t *testing.T) { ran++; h.crud(t, r) })
	}
	for _, s := range writeStates {
		t.Run(s.name, func(t *testing.T) {
			ran++
			see := func(slug string) string {
				t.Helper()
				_, b := h.do(t, slug, "GET", s.get, "")
				return b
			}
			write := func(body string, want int) {
				t.Helper()
				method, path, _ := strings.Cut(s.put, " ")
				if code, b := h.do(t, store.MainSlug, method, path, guardBody(body)); code != want {
					t.Fatalf("%s %s: %d %s, чекали %d", s.put, body, code, b, want)
				}
			}
			first, second := guardBody(s.sees), guardBody(s.then)
			foreign := see(writesOther)
			write(s.first, http.StatusNoContent)
			if b := see(store.MainSlug); !strings.Contains(b, first) {
				t.Errorf("записане не видно: %s", b)
			}
			if s.shared == "" && see(writesOther) != foreign {
				t.Errorf("записане в одному портфелі видно в іншому: %s", see(writesOther))
			}
			if s.lost != "" {
				write(s.lost, http.StatusNotFound)
			}
			write(s.second, http.StatusNoContent)
			if b := see(store.MainSlug); !strings.Contains(b, second) || strings.Contains(b, first) {
				t.Errorf("друге значення не замінило першого: %s", b)
			}
		})
	}
	if ran < len(writeRows)+len(writeStates) {
		return // -run вибрав частину рядків: про маршрути казати рано
	}
	routes := writeRoutes(t)
	if len(routes) < 80 {
		t.Fatalf("маршрутів запису знайдено %d — перелік читається не так", len(routes))
	}
	for _, route := range routes {
		if why := writesElsewhere[route]; !h.hit[route] && why == "" {
			t.Errorf("%s: немає рядка у writeRows (або причини у writesElsewhere)", route)
		} else if h.hit[route] && why != "" {
			t.Errorf("%s: і в таблиці, і серед винятків", route)
		}
	}
	for route := range maps.Keys(writesElsewhere) {
		if !slices.Contains(routes, route) {
			t.Errorf("%s: виняток на маршрут, якого немає", route)
		}
	}
}

// crud — один рядок таблиці.
func (h *writesHub) crud(t *testing.T, r writeRow) {
	const mine = store.MainSlug
	list := func() string {
		t.Helper()
		_, b := h.do(t, mine, "GET", r.path, "")
		return b
	}
	post := cmp.Or(r.post, r.path)
	if ref := writeRef.FindString(post + r.add); ref != "" {
		// На запис, якого немає чи який лежить в іншому портфелі, не послатись.
		// Фонд — спільний, чужим він не буває.
		refused := func(from, whose string) {
			if code, b := h.do(t, from, "POST", h.fill(whose, post), h.fill(whose, r.add)); code != http.StatusNotFound {
				t.Errorf("з портфеля %q послались на %s портфеля %q: %d %s", from, ref, whose, code, b)
			}
		}
		refused(mine, "")
		if ref != "$fund" {
			refused(writesOther, mine)
		}
	}
	if r.add != "" {
		if code, b := h.do(t, mine, "POST", h.fill(mine, post), h.fill(mine, r.add)); code >= http.StatusBadRequest {
			t.Fatalf("створення: %d %s", code, b)
		}
	}
	rec := h.find(t, mine, r, r.made)
	if rec == nil {
		t.Fatalf("створеного не видно: %s", list())
	}
	item := h.address(mine, r, rec)
	ghost := map[string]any{}
	for k := range rec {
		ghost[k] = "999999"
	}

	change := func(slug string, rec map[string]any, body string) (int, string) {
		t.Helper()
		method, path := "PUT", h.address(slug, r, rec)
		if r.put != "" {
			method, path, _ = strings.Cut(r.put, " ")
			path = h.address(slug, writeRow{item: path}, rec)
		}
		return h.do(t, slug, method, path, h.fill(slug, body))
	}
	remove := func(slug string, rec map[string]any) (int, string) {
		t.Helper()
		return h.do(t, slug, "DELETE", h.address(slug, r, rec), "")
	}
	missing := func(what string) func(int, string) {
		return func(code int, b string) {
			t.Helper()
			if code != http.StatusNotFound || !strings.Contains(b, r.gone+": не знайдено") {
				t.Errorf("%s: %d %s, чекали 404 «%s: не знайдено»", what, code, b, r.gone)
			}
		}
	}

	if there := h.find(t, writesOther, r, r.made) != nil; there != (r.shared != "") {
		t.Errorf("з іншого портфеля запис видно: %v, спільний: %q", there, r.shared)
	}
	before := list()
	if r.shared == "" {
		missing("правка з іншого портфеля")(change(writesOther, rec, r.edit))
		missing("видалення з іншого портфеля")(remove(writesOther, rec))
	}
	if !r.upsert {
		missing("правка неіснуючого")(change(mine, ghost, cmp.Or(r.odd, r.edit)))
		// Нові назви з такої правки в довідниках не лишаються.
		name := `"Привид: ` + r.name + `"`
		missing("правка неіснуючого, нові назви")(change(mine, ghost,
			strings.NewReplacer(`"nord"`, name, `"банк"`, name, `"Фонд"`, name).Replace(r.edit)))
		for _, dir := range []string{"brokers", "fund-catalog"} {
			if _, b := h.do(t, mine, "GET", dir, ""); strings.Contains(b, name) {
				t.Errorf("запису немає, а назва лишилась у %s: %s", dir, b)
			}
		}
	}
	missing("видалення неіснуючого")(remove(mine, ghost))
	if after := list(); after != before {
		t.Errorf("відмова щось змінила:\n%s\n%s", before, after)
	}

	if code, b := change(mine, rec, r.edit); code >= http.StatusBadRequest {
		t.Fatalf("правка: %d %s", code, b)
	}
	if got := h.find(t, mine, r, r.edited); got == nil || h.address(mine, r, got) != item {
		t.Errorf("виправленого не видно за адресою %s: %s", item, list())
	}
	if code, b := remove(mine, rec); code != http.StatusNoContent {
		t.Fatalf("видалення: %d %s", code, b)
	}
	for _, sign := range []string{r.made, r.edited} {
		if got := h.find(t, mine, r, sign); got != nil && h.address(mine, r, got) == item {
			t.Errorf("видалене ще є: %v", got)
		}
	}
	missing("видалення вдруге")(remove(mine, rec))
	if !r.upsert {
		missing("правка видаленого")(change(mine, rec, r.edit))
	}
}
