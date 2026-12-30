package api

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

func spendGet(t *testing.T, url string, out any) {
	t.Helper()
	resp, b := do(t, "GET", url, "")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("%s: %d %s", url, resp.StatusCode, b)
	}
	if err := json.Unmarshal([]byte(b), out); err != nil {
		t.Fatal(err)
	}
}

type spendOp struct {
	ID     int64
	Date   string
	Amount struct{ Amount string }
	Bank   string
	On     string `json:"spent_on"`
}

// Лот, вклад і поповнення за готівку резерву: одним запитом і купівля, і
// зняття — на повну вартість із комісією, тим самим днем, з місця, яке назвали.
// Далі зняття йде за купівлею, а саме не правиться.
func TestBuyFromReserve(t *testing.T) {
	srv, _ := guardServer(t)
	send := func(want int, c guardCase) string {
		t.Helper()
		code, text, ask := guardReply(t, srv.URL, c)
		if code != want || ask != (want == http.StatusConflict) {
			t.Errorf("%s: %d confirm=%v %s, чекали %d", c.name, code, ask, text, want)
		}
		return text
	}
	send(http.StatusCreated, guardCase{"резерв", "POST", "reserve", `{"date":"@-50","amount":"20000","bank":"nord"}`})
	last := func() spendOp {
		t.Helper()
		var ops []spendOp
		spendGet(t, srv.URL+"/api/reserve", &ops)
		return ops[len(ops)-1]
	}
	want := func(what, date, amount, on string) spendOp {
		t.Helper()
		op := last()
		if op.Date != guardBody(date) || op.Amount.Amount != amount || op.On != on || op.Bank != "nord" {
			t.Errorf("%s: %+v, чекали %s %s %s", what, op, guardBody(date), amount, on)
		}
		return op
	}

	send(http.StatusCreated, guardCase{"лот", "POST", "lots",
		`{"isin":"UA4000239040","qty":5,"price_per_bond":"1000","fee":"15","buy_date":"@-9","is_reserve":true,"from_reserve":{"bank":" nord "}}`})
	lotOp := want("лот", "@-9", "-5015.00", "на UA4000239040")
	send(http.StatusCreated, guardCase{"вклад", "POST", "term-deposits",
		`{"bank":"ПРУТ","principal":"3000","rate_pct":"15","open_date":"@-8","maturity_date":"@300","from_reserve":{"bank":"nord"}}`})
	want("вклад", "@-8", "-3000.00", "на вклад ПРУТ")
	send(http.StatusCreated, guardCase{"поповнення", "POST", "term-deposits/2/topups",
		`{"date":"@-7","amount":"1000","from_reserve":{"bank":"nord"}}`})
	topOp := want("поповнення", "@-7", "-1000.00", "на поповнення: вклад ПРУТ")

	// Форма питає перед видаленням, і знати їй треба, що зникне ще.
	var lots []struct {
		ID   int64
		From string `json:"from_reserve"`
	}
	spendGet(t, srv.URL+"/api/lots", &lots)
	var deps []struct {
		ID     int64
		From   string `json:"from_reserve"`
		Topups []struct {
			From string `json:"from_reserve"`
		}
	}
	spendGet(t, srv.URL+"/api/term-deposits", &deps)
	for _, l := range lots {
		if (l.From == "nord") != (l.ID == 2) {
			t.Errorf("лот %d: гроші з %q", l.ID, l.From)
		}
	}
	for _, d := range deps {
		if (d.From == "nord") != (d.ID == 2) || (d.Topups[0].From == "nord") != (d.ID == 2) {
			t.Errorf("вклад %+v", d)
		}
	}

	// Правка купівлі веде зняття за собою; більшою за готівку — перепитує.
	lot := `{"isin":"UA4000239040","qty":%Q,"price_per_bond":"1000","fee":"15","buy_date":"@-6","is_reserve":true}`
	put := func(qty string) guardCase {
		return guardCase{"лот, " + qty + " шт", "PUT", "lots/2", strings.Replace(lot, "%Q", qty, 1)}
	}
	send(http.StatusNoContent, put("6"))
	if op := last(); op.ID != topOp.ID && op.ID != lotOp.ID {
		t.Errorf("правка завела новий рух: %+v", op)
	}
	want("лот, 6 шт", "@-6", "-6015.00", "на UA4000239040")
	// Лишилось 9 985: на 9 штук більше — ще вистачить, на 10 — уже ні.
	if text := send(http.StatusConflict, put("16")); !strings.Contains(text, "nord") {
		t.Errorf("питання не каже, де бракує: %s", text)
	}
	send(http.StatusNoContent, put("15"))
	send(http.StatusNoContent, put("6"))
	send(http.StatusConflict, guardCase{"вклад більший за готівку", "PUT", "term-deposits/2",
		`{"bank":"ПРУТ","principal":"13000","rate_pct":"15","open_date":"@-8","maturity_date":"@300"}`})
	send(http.StatusConflict, guardCase{"поповнення більше за готівку", "PUT", "term-deposits/2/topups/2", `{"date":"@-7","amount":"11000"}`})
	send(http.StatusNoContent, guardCase{"поповнення", "PUT", "term-deposits/2/topups/2", `{"date":"@-5","amount":"900"}`})
	want("поповнення після правки", "@-5", "-900.00", "на поповнення: вклад ПРУТ")

	// Валюту такого запису не міняють: доларів на nord ніхто не знімав.
	send(http.StatusBadRequest, guardCase{"лот у доларах", "PUT", "lots/2", `{"isin":"UA4000200000","qty":6,"price_per_bond":"1000","buy_date":"@-6"}`})
	send(http.StatusBadRequest, guardCase{"вклад у доларах", "PUT", "term-deposits/2",
		`{"bank":"ПРУТ","currency":"USD","principal":"3000","rate_pct":"15","open_date":"@-8","maturity_date":"@300"}`})

	path := "reserve/" + i64(lotOp.ID)
	if text := send(http.StatusBadRequest, guardCase{"правка зняття", "PUT", path, `{"date":"@-6","amount":"-1","bank":"nord"}`}); !strings.Contains(text, "UA4000239040") ||
		!strings.Contains(text, "спершу візьме гроші погашеного вкладу") {
		t.Errorf("відмова не каже, що правити або чим стане запис без зняття: %s", text)
	}
	send(http.StatusBadRequest, guardCase{"зняття на купівлю — не позика", "POST", "reserve/loans", `{"op_id":` + i64(lotOp.ID) + `,"rate_pct":"5"}`})

	// Видалене зняття лишає купівлю, видалена купівля забирає зняття.
	send(http.StatusNoContent, guardCase{"видалити зняття", "DELETE", path, ""})
	spendGet(t, srv.URL+"/api/lots", &lots)
	if len(lots) != 2 {
		t.Errorf("лотів %d, чекали два", len(lots))
	}
	send(http.StatusNoContent, put("100"))
	send(http.StatusNoContent, guardCase{"видалити вклад", "DELETE", "term-deposits/2", ""})
	if op := last(); op.On != "" || op.Amount.Amount != "20000.00" {
		t.Errorf("зняття на вклад лишилось: %+v", op)
	}
}

// Готівки цього місця в цій валюті немає — відмова; бракує — питання, разом з
// усіма іншими в одному вікні. Без згоди не записано нічого.
func TestBuyFromReserveNeedsCash(t *testing.T) {
	srv, st := guardServer(t)
	if resp, b := do(t, "POST", srv.URL+"/api/reserve", guardBody(`{"date":"@-50","amount":"3000","currency":"USD","place":"скриня"}`)); resp.StatusCode != http.StatusCreated {
		t.Fatalf("%d %s", resp.StatusCode, b)
	}
	for _, c := range []guardCase{
		{"інша установа", "POST", "lots", `{"isin":"UA4000227748","qty":1,"price_per_bond":"1000","buy_date":"@-9","from_reserve":{"bank":"nord"}}`},
		{"інша валюта", "POST", "lots", `{"isin":"UA4000200000","qty":1,"price_per_bond":"1000","buy_date":"@-9","from_reserve":{}}`},
		{"гривня за доларовий папір", "POST", "lots", `{"isin":"UA4000200000","qty":1,"price_per_bond":"40000","rate":"40","buy_date":"@-9","from_reserve":{"place":"скриня"}}`},
		{"вклад у євро", "POST", "term-deposits", `{"currency":"EUR","principal":"10","rate_pct":"1","open_date":"@-9","maturity_date":"@300","from_reserve":{}}`},
		{"поповнення звідки немає", "POST", "term-deposits/1/topups", `{"date":"@-9","amount":"10","from_reserve":{"place":"сейф"}}`},
	} {
		if code, text, ask := guardReply(t, srv.URL, c); code != http.StatusBadRequest || ask || text == "" {
			t.Errorf("%s: %d confirm=%v %q, чекали відмову", c.name, code, ask, text)
		}
	}
	for _, c := range []guardCase{
		{"лот", "POST", "lots", `{"isin":"UA4000227748","qty":4,"price_per_bond":"1310","buy_date":"@-9","from_reserve":{}}`},
		{"вклад", "POST", "term-deposits", `{"principal":"5000,01","rate_pct":"155","open_date":"@-9","maturity_date":"@300","from_reserve":{}}`},
		{"поповнення", "POST", "term-deposits/1/topups", `{"date":"@-9","amount":"5000,01","from_reserve":{}}`},
	} {
		code, text, ask := guardReply(t, srv.URL, c)
		if n := len(strings.Split(text, "\n")); !ask || (c.name != "поповнення" && n != 2) {
			t.Errorf("%s: %d %q, чекали питання одним вікном", c.name, code, text)
		}
	}
	lots, err := st.ListLots(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	deps, err := st.ListTermDeposits(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	ops, err := st.ListReserveOps(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if len(lots) != 1 || len(deps) != 1 || len(deps[0].Topups) != 1 || len(ops) != 2 {
		t.Errorf("без згоди записано: лотів %d, вкладів %d, рухів %d", len(lots), len(deps), len(ops))
	}
	if code, text, _ := guardReply(t, srv.URL, guardCase{"після згоди", "POST", "term-deposits/1/topups?confirm=1",
		`{"date":"@-9","amount":"5000,01","from_reserve":{}}`}); code != http.StatusCreated {
		t.Errorf("після згоди: %d %s", code, text)
	}
}

// Гроші погашеного вкладу пішли в пролонгацію, а рух заднім числом забирає їх ще
// раньше за неї. Резерв тоді меншає не на всю суму, і людина мусить це побачити
// до запису: і новим записом, і правкою дня.
func TestReserveAsksAboutCashAlreadyRolledOver(t *testing.T) {
	srv, _ := guardServer(t)
	dep := func(bank, sum, open, until, more string) string {
		return `{"bank":"` + bank + `","principal":"` + sum + `","rate_pct":"0","open_date":"` + open + `","maturity_date":"` + until + `"` + more + `}`
	}
	const reserve, spend = `,"is_reserve":true`, `,"from_reserve":{"bank":"nord"}`
	for _, c := range []struct {
		want int
		text string
		guardCase
	}{
		{201, "", guardCase{"погашений", "POST", "term-deposits", dep("nord", "10000", "@-100", "@-60", reserve)}},
		{201, "", guardCase{"пролонгація", "POST", "term-deposits", dep("nord", "10000", "@-50", "@200", reserve)}},
		{201, "", guardCase{"готівка", "POST", "reserve", `{"date":"@-20","amount":"8000","bank":"nord"}`}},
		{409, "8 000,00 ₴, а не 0,00 ₴", guardCase{"вклад", "POST", "term-deposits", dep("ПРУТ", "8000", "@-55", "@200", spend)}},
		{409, "8 000,00 ₴, а не 7 000,00 ₴", guardCase{"лот", "POST", "lots",
			`{"isin":"UA4000227748","qty":1,"price_per_bond":"1000","buy_date":"@-55","from_reserve":{"bank":"nord"}}`}},
		{409, "8 000,00 ₴, а не 5 000,00 ₴", guardCase{"зняття", "POST", "reserve", `{"date":"@-55","amount":"-3000","bank":"nord"}`}},
		// Після пролонгації там лише ті 8 000, і питати нема про що.
		{201, "", guardCase{"вклад потім", "POST", "term-deposits", dep("ПРУТ", "2000", "@-10", "@200", spend)}},
		{201, "", guardCase{"зняття потім", "POST", "reserve", `{"date":"@-10","amount":"-3000","bank":"nord"}`}},
		{201, "", guardCase{"вклад резерву там само", "POST", "term-deposits", dep("nord", "1000", "@-9", "@200", reserve+spend)}},
		// Лишилось 2 000: правка повертає їх на день, коли їх уже забрала пролонгація.
		{409, "5 000,00 ₴, а не 2 000,00 ₴", guardCase{"зняття раніше", "PUT", "reserve/4", `{"date":"@-55","amount":"-3000","bank":"nord"}`}},
		{409, "4 000,00 ₴, а не 2 000,00 ₴", guardCase{"вклад раніше", "PUT", "term-deposits/4", dep("ПРУТ", "2000", "@-55", "@200", "")}},
		{204, "", guardCase{"нотатка", "PUT", "term-deposits/4", dep("ПРУТ", "2000", "@-10", "@200", `,"note":"так"`)}},
	} {
		code, text, ask := guardReply(t, srv.URL, c.guardCase)
		if code != c.want || ask != (c.want == http.StatusConflict) || !strings.Contains(strings.ReplaceAll(text, "\u00a0", " "), c.text) {
			t.Errorf("%s: %d confirm=%v %q, чекали %d %q", c.name, code, ask, text, c.want, c.text)
		}
	}
}

// Поповнення чи погашений вклад, гроші якого вже витрачено, не зменшити й не
// видалити мовчки: готівки резерву стало б менше нуля. Решта правок не питає.
func TestReserveSourceAsksWhenSpent(t *testing.T) {
	srv, _ := guardServer(t)
	dep := func(bank, sum, until, more string) string {
		return `{"bank":"` + bank + `","principal":"` + sum + `","rate_pct":"0","open_date":"@-100","maturity_date":"` + until + `"` + more + `}`
	}
	const reserve = `,"is_reserve":true`
	for _, c := range []struct {
		want int
		text string
		guardCase
	}{
		{201, "", guardCase{"погашений вклад", "POST", "term-deposits", dep("nord", "10000", "@-60", reserve)}}, // 2
		{201, "", guardCase{"куплено за нього", "POST", "term-deposits",
			`{"bank":"ПРУТ","principal":"9000","rate_pct":"0","open_date":"@-20","maturity_date":"@200","from_reserve":{"bank":"nord"}}`}}, // 3
		{409, "1 000,00 ₴, а стане −5 000,00 ₴", guardCase{"менший вклад", "PUT", "term-deposits/2", dep("nord", "4000", "@-60", reserve)}},
		{409, "1 000,00 ₴, а стане −9 000,00 ₴", guardCase{"інший банк", "PUT", "term-deposits/2", dep("ПРУТ", "10000", "@-60", reserve)}},
		{409, "1 000,00 ₴, а стане −9 000,00 ₴", guardCase{"не резерв", "PUT", "term-deposits/2", dep("nord", "10000", "@-60", "")}},
		{409, "1 000,00 ₴, а стане −9 000,00 ₴", guardCase{"ще не погашений", "PUT", "term-deposits/2", dep("nord", "10000", "@60", reserve)}},
		{409, "1 000,00 ₴, а стане −9 000,00 ₴", guardCase{"видалити вклад", "DELETE", "term-deposits/2", ""}},
		{204, "", guardCase{"саме стільки, скільки витрачено", "PUT", "term-deposits/2", dep("nord", "9000", "@-60", reserve)}},
		{204, "", guardCase{"більший вклад", "PUT", "term-deposits/2", dep("nord", "9500", "@-60", reserve)}},
		{204, "", guardCase{"згода", "DELETE", "term-deposits/2?confirm=1", ""}},
		{204, "", guardCase{"мінус уже є, купівля його лише меншить", "PUT", "term-deposits/3",
			`{"bank":"ПРУТ","principal":"8000","rate_pct":"0","open_date":"@-20","maturity_date":"@200"}`}},
		{204, "", guardCase{"видалити купівлю", "DELETE", "term-deposits/3", ""}},

		{201, "", guardCase{"поповнення", "POST", "reserve", `{"date":"@-60","amount":"10000","bank":"nord"}`}}, // рух 3: зняття на вклад був другим
		{201, "", guardCase{"вклад за нього", "POST", "term-deposits",
			`{"bank":"nord","principal":"10000","rate_pct":"0","open_date":"@-50","maturity_date":"@-10","is_reserve":true,"from_reserve":{"bank":"nord"}}`}},
		{201, "", guardCase{"лот за нього", "POST", "lots",
			`{"isin":"UA4000227748","qty":9,"price_per_bond":"1000","buy_date":"@-5","from_reserve":{"bank":"nord"}}`}},
		{204, "", guardCase{"вклад іде разом зі своїм зняттям", "DELETE", "term-deposits/2", ""}},
		{409, "1 000,00 ₴, а стане −9 000,00 ₴", guardCase{"видалити поповнення", "DELETE", "reserve/3", ""}},
		{204, "", guardCase{"видалити лот", "DELETE", "lots/2", ""}},
		{204, "", guardCase{"видалити поповнення, коли воно вільне", "DELETE", "reserve/3", ""}},
	} {
		code, text, ask := guardReply(t, srv.URL, c.guardCase)
		if code != c.want || ask != (c.want == http.StatusConflict) || !strings.Contains(strings.ReplaceAll(text, "\u00a0", " "), c.text) {
			t.Errorf("%s: %d confirm=%v %q, чекали %d %q", c.name, code, ask, text, c.want, c.text)
		}
	}
}

// Папір за готівку резерву доходу не витратив: «не пішло в діло» місяця й року
// від нього не меншає, хоч куплено того самого дня.
func TestReservePurchaseLeavesIncomeWaiting(t *testing.T) {
	srv, _ := guardServer(t)
	idle := func() float64 {
		t.Helper()
		var y struct {
			Idle float64 `json:"idle_uah"`
		}
		spendGet(t, srv.URL+"/api/period?month="+guardBody("@0")[:7], &y)
		return y.Idle
	}
	for _, c := range []guardCase{
		{"дивіденд", "POST", "funds", `{"date":"@0","fund":"Фонд","kind":"dividend","amount":"700","broker":"nord"}`},
		{"лот", "POST", "lots", `{"isin":"UA4000227748","qty":1,"price_per_bond":"1000","buy_date":"@0","from_reserve":{}}`},
	} {
		if code, text, _ := guardReply(t, srv.URL, c); code != http.StatusCreated {
			t.Fatalf("%s: %d %s", c.name, code, text)
		}
	}
	if got := idle(); got != 700 {
		t.Errorf("не пішло в діло %v, чекали 700", got)
	}
	if code, text, _ := guardReply(t, srv.URL, guardCase{"лот за нові", "POST", "lots",
		`{"isin":"UA4000227748","qty":1,"price_per_bond":"1000","buy_date":"@0"}`}); code != http.StatusCreated {
		t.Fatalf("%d %s", code, text)
	}
	if got := idle(); got != 0 {
		t.Errorf("після звичайної купівлі %v, чекали нуль", got)
	}
}
