package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	money "github.com/Rhymond/go-money"

	"github.com/ODDsama/oddinvest/internal/domain"
	"github.com/ODDsama/oddinvest/internal/nbu"
	"github.com/ODDsama/oddinvest/internal/store"
)

// @N у тілі — день, відстань у днях від сьогодні: тест не залежить від дати
// запуску.
var guardDay = regexp.MustCompile(`@-?\d+`)

func guardBody(s string) string {
	today := domain.NewDate(time.Now())
	return guardDay.ReplaceAllStringFunc(s, func(m string) string {
		n, _ := strconv.Atoi(m[1:])
		return string(today.AddDays(n))
	})
}

const (
	gUAH   = "UA4000227748" // 1 000 ₴
	gUAH2  = "UA4000239040" // 1 000 ₴, інший папір
	gUSD   = "UA4000200000" // 1 000 $
	gOZDP  = "XS2895055981" // 1 $ за штуку
	gOld   = "UA4000100000" // погашений 30 днів тому
	gFresh = "UA4000999999" // немає в довіднику
)

// guardServer — портфель, у якому є по одному запису кожного виду, усі з id 1:
// лот (10 шт) із продажем (2 шт), вклад із поповненням, 5 000 ₴ резерву, ціль із
// 1 000 ₴, рахунок НПФ із внеском за ЧВОПА 2,5, фонд зі 100 сертифікатами.
func guardServer(t *testing.T) (*httptest.Server, *store.Store) {
	t.Helper()
	srv, st := testServer(t)
	guardDirectory(t, st)
	for _, r := range [][2]string{
		{"lots", `{"isin":"UA4000227748","qty":10,"price_per_bond":"1000","buy_date":"@-60","channel":"nord"}`},
		{"sales", `{"lot_id":1,"qty":2,"clean_per_bond":"990","sale_date":"@-20"}`},
		{"term-deposits", `{"bank":"банк","principal":"1000","rate_pct":"15","open_date":"@-60","maturity_date":"@300"}`},
		{"term-deposits/1/topups", `{"date":"@-30","amount":"100"}`},
		{"reserve", `{"date":"@-60","amount":"5000"}`},
		{"goals", `{"name":"Авто","amount":"20000"}`},
		{"goal-ops", `{"goal_id":"1","date":"@-60","amount":"1000"}`},
		{"npf-accounts", `{"name":"НПФ"}`},
		{"npf", `{"npf_id":1,"date":"@-60","amount":"250","units":"100"}`},
		{"npf-nav", `{"npf_id":1,"points":[{"date":"@-50","nav":"2.5"}]}`},
		{"funds", `{"date":"@-60","fund":"Фонд","kind":"buy","qty":100,"amount":"1000","broker":"nord"}`},
		{"fund-prices", `{"fund_id":1,"points":[{"date":"@-50","price":"10"}]}`},
	} {
		if resp, b := do(t, "POST", srv.URL+"/api/"+r[0], guardBody(r[1])); resp.StatusCode != http.StatusCreated {
			t.Fatalf("фікстура %s: %d %s", r[0], resp.StatusCode, b)
		}
	}
	return srv, st
}

// guardDirectory — папери з довідника НБУ й курс долара.
func guardDirectory(t *testing.T, st *store.Store) {
	t.Helper()
	ctx := context.Background()
	today := domain.NewDate(time.Now())
	sec := func(isin, cur string, mat domain.Date) nbu.Security {
		m := func(v int64) *money.Money { return money.New(v, cur) }
		return nbu.Security{
			Bond: domain.Bond{ISIN: isin, Nominal: m(100_000), RateBP: 1000, Maturity: mat},
			Payments: []domain.Payment{
				{ISIN: isin, PayDate: mat, Type: domain.PayCoupon, PerBond: m(10_000)},
				{ISIN: isin, PayDate: mat, Type: domain.PayRedemption, PerBond: m(100_000)},
			},
		}
	}
	far := today.AddDays(400)
	if err := st.ReplaceDirectory(ctx, []nbu.Security{sec(gUAH, money.UAH, far), sec(gUAH2, money.UAH, far),
		sec(gUSD, money.USD, far), sec(gOZDP, money.USD, far), sec(gOld, money.UAH, today.AddDays(-30))}, time.Now()); err != nil {
		t.Fatal(err)
	}
	if err := st.SaveRate(ctx, money.USD, 400_000, today.AddDays(-90)); err != nil {
		t.Fatal(err)
	}
}

type guardCase struct{ name, method, path, body string }

// guardReply — код, текст і чи це питання.
func guardReply(t *testing.T, url string, c guardCase) (code int, text string, ask bool) {
	t.Helper()
	resp, b := do(t, c.method, url+"/api/"+c.path, guardBody(c.body))
	var out struct {
		Error   string `json:"error"`
		Confirm bool   `json:"confirm"`
	}
	if resp.StatusCode >= 400 {
		if err := json.Unmarshal([]byte(b), &out); err != nil {
			t.Fatalf("%s: %v: %s", c.name, err, b)
		}
	}
	return resp.StatusCode, out.Error, out.Confirm
}

// Чого не буває, того не записати — ні новим записом, ні правкою, і згода
// (confirm=1) тут нічого не міняє.
func TestImpossibleInputRejected(t *testing.T) {
	srv, _ := guardServer(t)
	for _, c := range []guardCase{
		{"лот завтра", "POST", "lots", `{"isin":"UA4000227748","qty":1,"price_per_bond":"1000","buy_date":"@1"}`},
		{"лот завтра, правка", "PUT", "lots/1", `{"isin":"UA4000227748","qty":10,"price_per_bond":"1000","buy_date":"@1"}`},
		{"лот 0026 року", "POST", "lots", `{"isin":"UA4000227748","qty":1,"price_per_bond":"1000","buy_date":"0026-12-01"}`},
		{"вклад 0026 року", "POST", "term-deposits", `{"principal":"1000","rate_pct":"15","open_date":"0026-12-01","maturity_date":"@300"}`},
		{"резерв 0026 року", "POST", "reserve", `{"date":"0026-12-01","amount":"100"}`},
		{"лот без ціни", "POST", "lots", `{"isin":"UA4000227748","qty":1,"price_per_bond":"0","buy_date":"@-9"}`},
		{"лот із мінусом", "POST", "lots", `{"isin":"UA4000227748","qty":1,"price_per_bond":"-5","buy_date":"@-9"}`},
		{"два зайві нулі", "POST", "lots", `{"isin":"UA4000227748","qty":1,"price_per_bond":"104300","buy_date":"@-9"}`},
		{"бракує двох нулів", "POST", "lots", `{"isin":"UA4000227748","qty":1,"price_per_bond":"10,43","buy_date":"@-9"}`},
		{"невідомий папір за нуль", "POST", "lots", `{"isin":"UA4000999999","currency":"UAH","qty":1,"price_per_bond":"0","buy_date":"@-9"}`},
		{"відʼємна комісія", "POST", "lots", `{"isin":"UA4000227748","qty":1,"price_per_bond":"1000","fee":"-5","buy_date":"@-9"}`},
		{"купівля погашеного", "POST", "lots", `{"isin":"UA4000100000","qty":1,"price_per_bond":"1000","buy_date":"@-30"}`},
		{"лот без ISIN", "POST", "lots", `{"isin":" ","currency":"UAH","qty":1,"price_per_bond":"1000","buy_date":"@-9"}`},
		{"продаж завтра", "POST", "sales", `{"lot_id":1,"qty":1,"clean_per_bond":"1000","sale_date":"@1"}`},
		{"продаж до купівлі", "POST", "sales", `{"lot_id":1,"qty":1,"clean_per_bond":"1000","sale_date":"@-61"}`},
		{"продаж до купівлі, правка", "PUT", "sales/1", `{"lot_id":1,"qty":2,"clean_per_bond":"990","sale_date":"@-61"}`},
		{"продаж із мінусом", "POST", "sales", `{"lot_id":1,"qty":1,"clean_per_bond":"-1001","sale_date":"@-9"}`},
		{"відʼємний купон", "POST", "sales", `{"lot_id":1,"qty":1,"clean_per_bond":"1000","accrued":"-1","sale_date":"@-9"}`},
		{"продаж понад лот", "POST", "sales", `{"lot_id":1,"qty":9,"clean_per_bond":"1000","sale_date":"@-9"}`},
		{"вклад завтра", "POST", "term-deposits", `{"principal":"1000","rate_pct":"15","open_date":"@1","maturity_date":"@300"}`},
		{"відʼємна ставка", "POST", "term-deposits", `{"principal":"1000","rate_pct":"-5","open_date":"@-9","maturity_date":"@300"}`},
		{"податок 150 %", "POST", "term-deposits", `{"principal":"1000","rate_pct":"15","tax_pct":"150","open_date":"@-9","maturity_date":"@300"}`},
		{"розірвання до відкриття", "POST", "term-deposits", `{"principal":"1000","rate_pct":"15","open_date":"@-9","maturity_date":"@300","closed_date":"@-10","closed_amount":"1000"}`},
		{"розірвання завтра", "POST", "term-deposits", `{"principal":"1000","rate_pct":"15","open_date":"@-9","maturity_date":"@300","closed_date":"@1","closed_amount":"1000"}`},
		{"розірвання після погашення", "POST", "term-deposits", `{"principal":"1000","rate_pct":"15","open_date":"@-90","maturity_date":"@-30","closed_date":"@-9","closed_amount":"1000"}`},
		{"розірвання за нуль", "POST", "term-deposits", `{"principal":"1000","rate_pct":"15","open_date":"@-9","maturity_date":"@300","closed_date":"@-1","closed_amount":"0"}`},
		{"поповнення до відкриття", "POST", "term-deposits/1/topups", `{"date":"@-61","amount":"100"}`},
		{"поповнення завтра", "POST", "term-deposits/1/topups", `{"date":"@1","amount":"100"}`},
		{"відкриття після поповнення", "PUT", "term-deposits/1", `{"principal":"1000","rate_pct":"15","open_date":"@-29","maturity_date":"@300"}`},
		{"резерв завтра", "POST", "reserve", `{"date":"@1","amount":"100"}`},
		{"ціль завтра", "POST", "goal-ops", `{"goal_id":"1","date":"@1","amount":"100"}`},
		{"внесок завтра", "POST", "npf", `{"npf_id":1,"date":"@1","amount":"250","units":"100"}`},
		{"фонд завтра", "POST", "funds", `{"date":"@1","fund":"Фонд","kind":"buy","qty":1,"amount":"10","broker":"nord"}`},
		{"податок понад дивіденд", "POST", "funds", `{"date":"@-9","fund":"Фонд","kind":"dividend","amount":"60","tax":"600","broker":"nord"}`},
		{"відʼємний податок", "POST", "funds", `{"date":"@-9","fund":"Фонд","kind":"dividend","amount":"60","tax":"-6","broker":"nord"}`},
		{"продаж понад залишок фонду", "POST", "funds", `{"date":"@-9","fund":"Фонд","kind":"sell","qty":101,"amount":"900","broker":"nord"}`},
		{"продаж фонду до купівлі", "POST", "funds", `{"date":"@-61","fund":"Фонд","kind":"sell","qty":1,"amount":"10","broker":"nord"}`},
		// Позначка з майбутнього перебивала б кожну справжню ціну.
		{"ціна фонду завтра", "POST", "fund-prices", `{"fund_id":1,"points":[{"date":"@1","price":"11"}]}`},
		{"ціна фонду завтра, правка", "PUT", "fund-prices/1", `{"date":"@1","price":"11"}`},
		{"ЧВОПА завтра", "PUT", "npf-accounts/1/nav", `{"date":"@1","nav":"2.5"}`},
		{"ЧВОПА завтра, довідник", "PUT", "npf-accounts/1", `{"name":"НПФ","nav":"2.5","nav_date":"@1"}`},
		{"ЧВОПА завтра, історія", "POST", "npf-nav", `{"npf_id":1,"points":[{"date":"@1","nav":"2.5"}]}`},
		{"ЧВОПА завтра, точка", "PUT", "npf-nav/1", `{"date":"@1","nav":"2.5"}`},
		{"ручна ціна завтра", "POST", "quotes/manual", `{"isin":"UA4000227748","source":"nord","price":"1000","date":"@1"}`},
		{"ручна ціна 1 700", "POST", "quotes/manual", `{"isin":"UA4000227748","source":"nord","price":"1700"}`},
	} {
		c.path += "?confirm=1"
		code, text, ask := guardReply(t, srv.URL, c)
		if code != http.StatusBadRequest || ask {
			t.Errorf("%s: %d %s, чекали 400", c.name, code, text)
		}
		for _, raw := range []string{"parsing", "int64", "qty", "> 0"} {
			if strings.Contains(text, raw) {
				t.Errorf("%s: текст не для людини: %s", c.name, text)
			}
		}
	}
}

// «26», набране в полі року, браузер надсилає як 0026. Минулу дату тримає notFuture, а
// строки, дедлайни й початки потоків бувають і попереду — межа знизу в них та сама.
func TestYearNeedsCentury(t *testing.T) {
	srv, _ := guardServer(t)
	if code, text, _ := guardReply(t, srv.URL, guardCase{"", "POST", "debts",
		`{"name":"Картка","kind":"card","limit_amount":"10000","statement_day":"1","apr_pct":"48"}`}); code != http.StatusCreated {
		t.Fatalf("картка: %d %s", code, text)
	}
	for _, c := range []guardCase{
		{"виписка", "PUT", "import/since", `{"since":"0026-12-01"}`},
		{"розстрочка 0026 року", "POST", "debts", `{"name":"Холодильник","kind":"installment","original_amount":"12000","payments_total":"12","first_payment_date":"0026-12-01"}`},
		{"картка 0026 року", "POST", "debts", `{"name":"Картка","kind":"card","limit_amount":"10000","statement_day":"1","apr_pct":"48","exit_by":"0027-06-01"}`},
		{"рух боргу 0026 року", "POST", "debt-ops", `{"debt_id":"1","date":"0026-12-01","kind":"payment","amount":"100"}`},
		{"звірка 0026 року", "POST", "debt-marks", `{"debt_id":"1","date":"0026-12-01","balance":"-100"}`},
		{"ціль на 0027 рік", "POST", "goals", `{"name":"Авто","amount":"1000","due_date":"0027-06-01"}`},
		{"закрита ціль 0026 року", "PUT", "goals/1", `{"name":"Авто","amount":"1000","done_date":"0026-12-01"}`},
		{"проміжна ціль на 0027 рік", "POST", "capital-milestones", `{"amount":"1000","due_date":"0027-06-01"}`},
		{"дохід із 0026 року", "POST", "plan/flows", `{"name":"Зарплата","kind":"income","amount":"1000","cadence":"month","from_date":"0026-12-01"}`},
		{"дохід до 0027 року", "POST", "plan/flows", `{"name":"Зарплата","kind":"income","amount":"1000","cadence":"month","from_date":"@0","until_date":"0027-06-01"}`},
		{"витрата 0026 року", "POST", "plan/expenses", `{"name":"Котел","amount":"1000","due_date":"0026-12-01"}`},
		{"сплачено 0026 року", "POST", "plan/expenses", `{"name":"Котел","amount":"1000","due_date":"@0","paid_date":"0026-12-01"}`},
		{"рішення плану 0027 року", "POST", "plan/actions", `{"type":"set_shares","date":"0027-06-01","usd_share_pct":"10"}`},
		{"позика до 0027 року", "POST", "reserve", `{"date":"@0","amount":"-1","loan":true,"loan_due":"0027-06-01"}`},
		{"фонд закрився 0027 року", "PUT", "fund-catalog/1", `{"name":"Фонд","close_date":"0027-06-01"}`},
		{"НПФ із 0051 року", "PUT", "npf-accounts/1", `{"name":"НПФ","access_date":"0051-06-01"}`},
		{"мета на 0035 рік", "PUT", "settings", `{"goal_date":"0035-06-01"}`},
	} {
		if code, text, ask := guardReply(t, srv.URL, c); code != http.StatusBadRequest || ask || !strings.Contains(text, "перевір рік") {
			t.Errorf("%s: %d %s", c.name, code, text)
		}
	}
}

// Схоже на одруку — перепитати, і згода записує те саме тіло.
func TestSuspiciousInputAsks(t *testing.T) {
	srv, _ := guardServer(t)
	for _, c := range []guardCase{
		{"папір поза довідником", "POST", "lots", `{"isin":" ua4000999999","currency":"UAH","qty":1,"price_per_bond":"1000","buy_date":"@-9"}`},
		{"ціна лота", "POST", "lots", `{"isin":"UA4000227748","qty":1,"price_per_bond":"1310","buy_date":"@-9"}`},
		{"ціна лота, правка", "PUT", "lots/1", `{"isin":"UA4000227748","qty":10,"price_per_bond":"690","buy_date":"@-60"}`},
		{"курс брокера", "POST", "lots", `{"isin":"UA4000200000","qty":1,"price_per_bond":"47000","rate":"47","buy_date":"@-9"}`},
		{"ціна продажу", "POST", "sales", `{"lot_id":1,"qty":1,"clean_per_bond":"600","sale_date":"@-9"}`},
		{"ціна продажу, правка", "PUT", "sales/1", `{"lot_id":1,"qty":2,"clean_per_bond":"600","sale_date":"@-20"}`},
		{"ручна ціна", "POST", "quotes/manual", `{"isin":"UA4000227748","source":"nord","price":"1400"}`},
		{"ставка вкладу", "POST", "term-deposits", `{"principal":"1000","rate_pct":"155","open_date":"@-9","maturity_date":"@300"}`},
		{"ставка вкладу, правка", "PUT", "term-deposits/1", `{"principal":"1000","rate_pct":"155","open_date":"@-60","maturity_date":"@300"}`},
		{"зняття понад резерв", "POST", "reserve", `{"date":"@-9","amount":"-5000,01"}`},
		{"зняття з порожньої валюти", "POST", "reserve", `{"date":"@-9","amount":"-1","currency":"EUR"}`},
		{"зняття понад ціль", "POST", "goal-ops", `{"goal_id":"1","date":"@-9","amount":"-1500"}`},
		{"сума й одиниці навпаки", "POST", "npf", `{"npf_id":1,"date":"@-9","amount":"100","units":"250"}`},
		{"ЧВОПА із зайвим нулем", "PUT", "npf-accounts/1/nav", `{"date":"@-9","nav":"25"}`},
		{"ЧВОПА в довіднику", "PUT", "npf-accounts/1", `{"name":"НПФ","nav":"250","nav_date":"@-8"}`},
		{"ЧВОПА в історії", "POST", "npf-nav", `{"npf_id":1,"points":[{"date":"@-58","nav":"2.5"},{"date":"@-57","nav":"2500"}]}`},
		{"точка ЧВОПА", "PUT", "npf-nav/1", `{"date":"@-50","nav":"0.25"}`},
	} {
		if code, text, ask := guardReply(t, srv.URL, c); code != http.StatusConflict || !ask || text == "" {
			t.Errorf("%s: %d confirm=%v %q, чекали питання", c.name, code, ask, text)
			continue
		}
		c.path += "?confirm=1"
		if code, text, _ := guardReply(t, srv.URL, c); code != http.StatusCreated && code != http.StatusNoContent {
			t.Errorf("%s після згоди: %d %s", c.name, code, text)
		}
	}
}

// Законне проходить мовчки: питання, на яке завжди «так», перестають читати.
func TestOrdinaryInputIsSilent(t *testing.T) {
	srv, _ := guardServer(t)
	for _, c := range []guardCase{
		{"ОЗДП за 17 % номіналу", "POST", "lots", `{"isin":"XS2895055981","qty":100,"price_per_bond":"0,17","buy_date":"@-9"}`},
		{"папір зі знижкою", "POST", "lots", `{"isin":"UA4000227748","qty":1,"price_per_bond":"700","buy_date":"@0"}`},
		{"ISIN малими з пробілом", "POST", "lots", `{"isin":" ua4000227748 ","qty":1,"price_per_bond":"1000","buy_date":"@0"}`},
		{"купівля давніх років", "POST", "lots", `{"isin":"UA4000227748","qty":1,"price_per_bond":"1000","buy_date":"@-3000"}`},
		{"продаж у день купівлі", "POST", "sales", `{"lot_id":1,"qty":1,"clean_per_bond":"1000","sale_date":"@-60"}`},
		{"курс у межах", "POST", "lots", `{"isin":"UA4000200000","qty":1,"price_per_bond":"45000","rate":"45","buy_date":"@-9"}`},
		{"курс давніший за історію", "POST", "lots", `{"isin":"UA4000200000","qty":1,"price_per_bond":"8000","rate":"8","buy_date":"@-3000"}`},
		{"вклад під 40 %", "POST", "term-deposits", `{"principal":"1000","rate_pct":"40","open_date":"@0","maturity_date":"@300"}`},
		{"розірвання сьогодні", "PUT", "term-deposits/1", `{"principal":"1000","rate_pct":"15","open_date":"@-60","maturity_date":"@300","closed_date":"@0","closed_amount":"990"}`},
		{"весь резерв", "POST", "reserve", `{"date":"@0","amount":"-5000","loan":true}`},
		{"уся ціль", "POST", "goal-ops", `{"goal_id":"1","date":"@0","amount":"-1000"}`},
		{"внесок за новою ЧВОПА", "POST", "npf", `{"npf_id":1,"date":"@0","amount":"300","units":"100"}`},
		{"історія ЧВОПА з першого року НПФ", "POST", "npf-nav", `{"npf_id":1,"points":[{"date":"2004-06-01","nav":"2,5"}]}`},
		{"рівно залишок фонду", "POST", "funds", `{"date":"@0","fund":"Фонд","kind":"sell","qty":100,"amount":"1100","tax":"20","broker":"nord"}`},
		{"ручна ціна", "POST", "quotes/manual", `{"isin":"UA4000227748","source":"nord","price":"1071,06"}`},
	} {
		if code, text, _ := guardReply(t, srv.URL, c); code != http.StatusCreated && code != http.StatusNoContent {
			t.Errorf("%s: %d %s", c.name, code, text)
		}
	}
}

// Правка питає лише про те, що змінила: на «ціна далека від номіналу» людина
// вже відповіла, коли записувала, і нотатка тут ні до чого.
func TestEditAsksOnlyAboutTheChange(t *testing.T) {
	srv, _ := guardServer(t)
	for _, c := range []guardCase{
		{"лот", "PUT", "lots/1", `{"isin":"UA4000999999","currency":"UAH","qty":10,"price_per_bond":"1000","buy_date":"@-60"}`},
		{"продаж", "PUT", "sales/1", `{"lot_id":1,"qty":2,"clean_per_bond":"600","sale_date":"@-20"}`},
		{"вклад", "PUT", "term-deposits/1", `{"principal":"1000","rate_pct":"155","open_date":"@-60","maturity_date":"@300"}`},
		{"резерв", "PUT", "reserve/1", `{"date":"@-60","amount":"-100"}`},
		{"ціль", "PUT", "goal-ops/1", `{"goal_id":"1","date":"@-60","amount":"-100"}`},
		{"внесок", "PUT", "npf/1", `{"npf_id":1,"date":"@-60","amount":"100","units":"250"}`},
		{"точка ЧВОПА", "PUT", "npf-nav/1", `{"date":"@-50","nav":"25"}`},
	} {
		if c.name == "продаж" { // папір лота вже невідомий, а номінал потрібен
			if code, text, _ := guardReply(t, srv.URL, guardCase{"повернути лот", "PUT", "lots/1",
				`{"isin":"UA4000227748","qty":10,"price_per_bond":"1000","buy_date":"@-60"}`}); code != http.StatusNoContent {
				t.Fatalf("повернути лот: %d %s", code, text)
			}
		}
		if code, text, ask := guardReply(t, srv.URL, c); !ask {
			t.Errorf("%s: %d %s, чекали питання", c.name, code, text)
		}
		yes := c
		yes.path += "?confirm=1"
		if code, text, _ := guardReply(t, srv.URL, yes); code != http.StatusNoContent {
			t.Fatalf("%s після згоди: %d %s", c.name, code, text)
		}
		c.body = strings.Replace(c.body, "{", `{"note":"виправлено",`, 1)
		if code, text, _ := guardReply(t, srv.URL, c); code != http.StatusNoContent {
			t.Errorf("%s, лише нотатка: %d %s", c.name, code, text)
		}
	}
	// Мінус, який уже є, правка на краще не затримує, а на гірше — перепитує.
	if code, text, _ := guardReply(t, srv.URL, guardCase{"менше зняття", "PUT", "reserve/1", `{"date":"@-60","amount":"-50"}`}); code != http.StatusNoContent {
		t.Errorf("менше зняття: %d %s", code, text)
	}
	if code, text, ask := guardReply(t, srv.URL, guardCase{"більше зняття", "PUT", "reserve/1", `{"date":"@-60","amount":"-70"}`}); !ask {
		t.Errorf("більше зняття: %d %s", code, text)
	}
}

// Усі питання — одним вікном, і рядок «такий запис уже є» питанням не стає.
func TestDoubtsComeTogether(t *testing.T) {
	srv, _ := guardServer(t)
	_, text, ask := guardReply(t, srv.URL, guardCase{"папір і курс", "POST", "lots",
		`{"isin":"UA4000999999","currency":"USD","qty":1,"price_per_bond":"4000","rate":"4","buy_date":"@-9"}`})
	if !ask || len(strings.Split(text, "\n")) != 2 {
		t.Errorf("чекали два питання разом, маємо %q", text)
	}
	resp, b := do(t, "POST", srv.URL+"/api/npf-accounts", `{"name":"НПФ"}`)
	if resp.StatusCode != http.StatusConflict || strings.Contains(b, "confirm") {
		t.Errorf("другий рахунок у фонді — відмова, а не питання: %d %s", resp.StatusCode, b)
	}
}

// Лот із продажами: одруку в ISIN виправити можна, а валюту, масштаб ціни й
// день купівлі після продажу — ні. Доти після такої правки GET /api/sales падав,
// і сторінка позицій зникала разом із ним.
func TestLotWithSalesStaysMeasurable(t *testing.T) {
	srv, _ := guardServer(t)
	usd := `{"isin":"UA4000200000","qty":10,"price_per_bond":"1000","buy_date":"@-60"}`
	for _, c := range []guardCase{
		{"інша валюта", "PUT", "lots/1", usd},
		{"купівля після продажу", "PUT", "lots/1", `{"isin":"UA4000227748","qty":10,"price_per_bond":"1000","buy_date":"@-19"}`},
		{"менше за продане", "PUT", "lots/1", `{"isin":"UA4000227748","qty":1,"price_per_bond":"1000","buy_date":"@-60"}`},
	} {
		if code, text, _ := guardReply(t, srv.URL, c); code != http.StatusBadRequest {
			t.Errorf("%s: %d %s", c.name, code, text)
		}
	}
	// Та сама валюта, але ОЗДП рахують тисячами.
	for _, r := range [][2]string{{"lots", usd}, {"sales", `{"lot_id":2,"qty":1,"clean_per_bond":"1000","sale_date":"@-9"}`}} {
		if resp, b := do(t, "POST", srv.URL+"/api/"+r[0], guardBody(r[1])); resp.StatusCode != http.StatusCreated {
			t.Fatalf("%s: %d %s", r[0], resp.StatusCode, b)
		}
	}
	if code, text, _ := guardReply(t, srv.URL, guardCase{"ОВДП → ОЗДП", "PUT", "lots/2",
		`{"isin":"XS2895055981","qty":10,"price_per_bond":"0,8","buy_date":"@-60"}`}); code != http.StatusBadRequest {
		t.Errorf("ОВДП → ОЗДП: %d %s", code, text)
	}
	if code, text, _ := guardReply(t, srv.URL, guardCase{"не той ISIN", "PUT", "lots/1",
		`{"isin":"UA4000239040","qty":10,"price_per_bond":"1000","buy_date":"@-20"}`}); code != http.StatusNoContent {
		t.Errorf("виправити ISIN у тій самій валюті: %d %s", code, text)
	}
	if resp, b := do(t, "GET", srv.URL+"/api/sales", ""); resp.StatusCode != http.StatusOK || !strings.Contains(b, gUAH2) {
		t.Errorf("продажі після правки: %d %s", resp.StatusCode, b)
	}
}

// Погашений папір не продати: погашення вже повернуло гроші за весь лот, і
// продаж порахував би їх удруге.
func TestRedeemedBondIsNotSold(t *testing.T) {
	srv, _ := guardServer(t)
	for _, c := range []guardCase{
		{"купівля", "POST", "lots", `{"isin":"UA4000100000","qty":1,"price_per_bond":"1000","buy_date":"@-90"}`},
		{"продаж напередодні погашення", "POST", "sales", `{"lot_id":2,"qty":1,"clean_per_bond":"1000","sale_date":"@-31"}`},
	} {
		if code, text, _ := guardReply(t, srv.URL, c); code != http.StatusCreated {
			t.Fatalf("%s: %d %s", c.name, code, text)
		}
	}
	for _, c := range []guardCase{
		{"продаж у день погашення", "PUT", "sales/2", `{"lot_id":2,"qty":1,"clean_per_bond":"1000","sale_date":"@-30"}`},
		{"продаж після погашення", "PUT", "sales/2", `{"lot_id":2,"qty":1,"clean_per_bond":"1000","sale_date":"@-29"}`},
		{"у резерв у день погашення", "POST", "lots",
			`{"isin":"UA4000100000","qty":1,"price_per_bond":"1000","buy_date":"@-90","is_reserve":true,"reserve_since":"@-30"}`},
	} {
		if code, text, _ := guardReply(t, srv.URL, c); code != http.StatusBadRequest || !strings.Contains(text, "погашено") {
			t.Errorf("%s: %d %s", c.name, code, text)
		}
	}
}

// Дірка в журналі фонду лишається видною, але рядок у ній правиться: перевірка
// залишку — лише для нового продажу. Продане пізніше вдруге не продати й
// заднім числом.
func TestFundHoleStaysEditable(t *testing.T) {
	srv, st := guardServer(t)
	ctx := context.Background()
	today := domain.NewDate(time.Now())
	id, err := st.AddFundOp(ctx, domain.FundOp{Date: today.AddDays(-10), Fund: "Фонд", Kind: domain.FundSell,
		Qty: 150, Amount: 150_000, Currency: money.UAH, Broker: "nord"})
	if err != nil {
		t.Fatal(err)
	}
	if code, text, _ := guardReply(t, srv.URL, guardCase{"нотатка", "PUT", "funds/" + strconv.FormatInt(id, 10),
		`{"date":"@-10","fund":"Фонд","kind":"sell","qty":150,"amount":"1500","broker":"nord","note":"немає історії"}`}); code != http.StatusNoContent {
		t.Errorf("нотатка в дірці: %d %s", code, text)
	}
	if code, text, _ := guardReply(t, srv.URL, guardCase{"заднім числом", "POST", "funds",
		`{"date":"@-20","fund":"Фонд","kind":"sell","qty":1,"amount":"10","broker":"nord"}`}); code != http.StatusBadRequest {
		t.Errorf("продаж уже проданого: %d %s", code, text)
	}
}

// Копія лягає такою, якою її зняли: перевірки введеного стоять в обробниках, а
// не в сховищі, інакше давня помилка робила б копію невідновною.
func TestRestoreKeepsOldMistakes(t *testing.T) {
	srv, st := guardServer(t)
	for _, on := range []domain.Date{domain.NewDate(time.Now()).AddDays(30), "0026-12-01"} {
		if _, err := st.AddLot(context.Background(), domain.Lot{ISIN: gFresh, Qty: 1,
			PricePerBond: money.New(-500, money.UAH), BuyDate: on}); err != nil {
			t.Fatal(err)
		}
	}
	_, dump := do(t, "GET", srv.URL+"/api/backup", "")
	if resp, b := do(t, "POST", srv.URL+"/api/restore", dump); resp.StatusCode != http.StatusOK {
		t.Fatalf("відновлення: %d %s", resp.StatusCode, b)
	}
	if lots, err := st.ListLots(context.Background()); err != nil || len(lots) != 3 {
		t.Errorf("після відновлення лотів %d (%v), чекали 3", len(lots), err)
	}
}

// checkLot — те саме правило без HTTP: ним користується не лише форма.
func TestCheckLot(t *testing.T) {
	const today = domain.Date("2026-06-01")
	uah := func(v int64) *money.Money { return money.New(v, money.UAH) }
	b := &domain.Bond{ISIN: gUAH, Nominal: uah(100_000), Maturity: "2026-05-20"}
	for _, c := range []struct {
		name  string
		lot   domain.Lot
		bond  *domain.Bond
		asks  int
		fails bool
	}{
		{"звичайний", domain.Lot{ISIN: gUAH, PricePerBond: uah(99_500), BuyDate: "2026-01-10"}, b, 0, false},
		{"не в довіднику", domain.Lot{ISIN: gFresh, PricePerBond: uah(99_500), BuyDate: "2026-01-10"}, nil, 1, false},
		{"далекий від номіналу", domain.Lot{ISIN: gUAH, PricePerBond: uah(140_000), BuyDate: "2026-01-10"}, b, 1, false},
		{"у день погашення", domain.Lot{ISIN: gUAH, PricePerBond: uah(99_500), BuyDate: "2026-05-20"}, b, 0, true},
		{"завтра", domain.Lot{ISIN: gFresh, PricePerBond: uah(99_500), BuyDate: "2026-06-02"}, nil, 0, true},
		{"рік із двох цифр", domain.Lot{ISIN: gUAH, PricePerBond: uah(99_500), BuyDate: "0026-01-10"}, b, 0, true},
		{"комісія з мінусом", domain.Lot{ISIN: gUAH, PricePerBond: uah(99_500), Fee: uah(-1), BuyDate: "2026-01-10"}, b, 0, true},
		{"гривнева сума за доларовий папір", domain.Lot{ISIN: gUSD, PricePerBond: money.New(4_100_000, money.USD), BuyDate: "2026-01-10"},
			&domain.Bond{ISIN: gUSD, Nominal: money.New(100_000, money.USD), Maturity: "2027-05-20"}, 0, true},
	} {
		asks, err := checkLot(c.lot, c.bond, today)
		if len(asks) != c.asks || (err != nil) != c.fails {
			t.Errorf("%s: питань %d (%v), відмова %v", c.name, len(asks), asks, err)
		}
	}
}

// Звіряють із найближчою за датою, а не з останньою: за двадцять років ЧВОПА
// виростає вдесятеро, і вклеєна історія питала б про кожен рядок.
func TestNavComparedWithNearest(t *testing.T) {
	p := func(d string, nav int64) domain.NPFNav { return domain.NPFNav{Date: domain.Date(d), Nav: nav} }
	history := []domain.NPFNav{p("2006-01-01", 1_000_000), p("2012-01-01", 1_400_000), p("2018-01-01", 2_000_000), p("2024-01-01", 2_900_000)}
	known := []domain.NPFNav{p("2026-01-01", 3_500_000)}
	if d := navDoubts(history, known, "число"); len(d) != 0 {
		t.Errorf("рівна історія без питань, маємо %v", d)
	}
	history[2].Nav *= 10
	if d := navDoubts(history, known, "число"); len(d) != 1 {
		t.Errorf("зайвий нуль — одне питання, маємо %v", d)
	}
	// Дві відомі на один день: досить, що сходиться з однією.
	if d := navDoubts([]domain.NPFNav{p("2026-01-01", 3_500_000)}, []domain.NPFNav{p("2026-01-01", 35_000_000), known[0], p("2026-01-01", 350_000)}, "число"); len(d) != 0 {
		t.Errorf("збіг із відомою того дня — без питань, маємо %v", d)
	}
	if d := navDoubts(known, nil, "число"); len(d) != 0 {
		t.Errorf("першу ЧВОПА звіряти нема з чим, маємо %v", d)
	}
	// Одрука, яку правлять, лежить серед відомих найближчою. Судить друга за
	// датою, і порядок записів не важить.
	saved := []domain.NPFNav{p("2026-02-01", 101_000_000), p("2026-01-01", 10_000_000), p("2020-01-01", 1_000_000)}
	for range saved {
		if d := navDoubts([]domain.NPFNav{p("2026-02-01", 10_100_000)}, saved, "число"); len(d) != 0 {
			t.Errorf("виправлена одрука сходиться з сусідньою, маємо %v", d)
		}
		if d := navDoubts([]domain.NPFNav{p("2026-02-01", 1_000_000)}, saved, "число"); len(d) != 1 {
			t.Errorf("далеке від обох найближчих — питання, хоч третя й збігається, маємо %v", d)
		}
		saved = append(saved[1:], saved[0])
	}
}

// Одруку виправляють мовчки: питання «10 далека від 0,1» підозрювало б правильне
// число. А зіпсувати правильне так само тихо не можна.
func TestFixingNavTypoIsSilent(t *testing.T) {
	srv, _ := guardServer(t) // у фікстурі внесок і точка за ЧВОПА 2,5
	for _, c := range []struct{ name, method, path, wrong, right string }{
		{"внесок", "PUT", "npf/1", `{"npf_id":1,"date":"@-60","amount":"100","units":"250"}`, `{"npf_id":1,"date":"@-60","amount":"250","units":"100"}`},
		{"точка", "PUT", "npf-nav/1", `{"date":"@-50","nav":"25"}`, `{"date":"@-50","nav":"2,5"}`},
		{"та сама дата наново", "POST", "npf-nav", `{"npf_id":1,"points":[{"date":"@-50","nav":"25"}]}`, `{"npf_id":1,"points":[{"date":"@-50","nav":"2,5"}]}`},
	} {
		typo := guardCase{c.name, c.method, c.path, c.wrong}
		if code, text, ask := guardReply(t, srv.URL, typo); !ask {
			t.Errorf("%s, одрука: %d %s, чекали питання", c.name, code, text)
		}
		typo.path += "?confirm=1"
		if code, text, _ := guardReply(t, srv.URL, typo); code >= http.StatusBadRequest {
			t.Fatalf("%s, одрука після згоди: %d %s", c.name, code, text)
		}
		if code, text, _ := guardReply(t, srv.URL, guardCase{c.name, c.method, c.path, c.right}); code >= http.StatusBadRequest {
			t.Errorf("%s, виправлення: %d %s", c.name, code, text)
		}
	}
}

// Фонд, набраний іншим регістром, — той самий: залишок для продажу рахується
// його, а купівля лишає рядок у журналі рішень. Доти законний продаж відхилявся
// зі словами «лишалось 0».
func TestFundOpFindsFundOfOtherCase(t *testing.T) {
	srv, st := testServer(t)
	seed(t, st)
	ctx := context.Background()
	buy := func(fund string) {
		t.Helper()
		if resp, b := do(t, "POST", srv.URL+"/api/funds",
			guardBody(`{"date":"@-9","fund":"`+fund+`","kind":"buy","qty":2,"amount":"2000","broker":"nord"}`)); resp.StatusCode != http.StatusCreated {
			t.Fatalf("купівля «%s»: %d %s", fund, resp.StatusCode, b)
		}
	}
	buy("Фонд Альфа")
	funds, err := st.ListFunds(ctx)
	if err != nil {
		t.Fatal(err)
	}
	f := funds[0]
	f.ExpectedYieldBP = 2500 // без обіцянки фонду в рейтингу немає
	if err := st.RenameFund(ctx, f.ID, f); err != nil {
		t.Fatal(err)
	}
	was := len(decisions(t, srv.URL).Rows)
	buy("фонд альфа")
	if rows := decisions(t, srv.URL).Rows; len(rows) != was+1 || rows[0].Ref != "Фонд Альфа" {
		t.Errorf("рішення про купівлю не записалось: %+v", rows)
	}
	// На руках 4: чотири продати можна, п'ятий — ні.
	for _, c := range []struct {
		qty  string
		want int
	}{{"5", http.StatusBadRequest}, {"4", http.StatusCreated}} {
		if resp, b := do(t, "POST", srv.URL+"/api/funds",
			guardBody(`{"date":"@0","fund":"ФОНД АЛЬФА","kind":"sell","qty":`+c.qty+`,"amount":"4400","broker":"nord"}`)); resp.StatusCode != c.want {
			t.Errorf("продаж %s: %d %s", c.qty, resp.StatusCode, b)
		}
	}
	if funds, err = st.ListFunds(ctx); err != nil || len(funds) != 1 {
		t.Errorf("фонд мав лишитись один: %+v (%v)", funds, err)
	}
}
