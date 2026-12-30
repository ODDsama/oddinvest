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
		{409, "3 000,00 ₴, а не 2 000,00 ₴", guardCase{"вклад резерву раніше", "PUT", "term-deposits/5", dep("nord", "1000", "@-55", "@200", reserve)}},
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
		// Правка питає так само, хоч 5 000 є ще й без місця.
		{409, "1 000,00 ₴, а стане −8 900,00 ₴", guardCase{"менше поповнення", "PUT", "reserve/3", `{"date":"@-60","amount":"100","bank":"nord"}`}},
		{409, "1 000,00 ₴, а стане −9 000,00 ₴", guardCase{"поповнення в інше місце", "PUT", "reserve/3", `{"date":"@-60","amount":"10000","bank":"ПРУТ"}`}},
		{204, "", guardCase{"те саме місце, інший регістр", "PUT", "reserve/3", `{"date":"@-60","amount":"10000","bank":"NORD"}`}},
		{204, "", guardCase{"рівно витрачене", "PUT", "reserve/3", `{"date":"@-60","amount":"9000","bank":"nord"}`}},
		{204, "", guardCase{"повернути", "PUT", "reserve/3", `{"date":"@-60","amount":"10000","bank":"nord"}`}},
		{201, "", guardCase{"зняття з місця, де бракує, а гроші є деінде", "POST", "reserve", `{"date":"@-1","amount":"-2000","bank":"nord"}`}},
		{204, "", guardCase{"і його правка", "PUT", "reserve/6", `{"date":"@-1","amount":"-2500","bank":"nord"}`}},
		{204, "", guardCase{"видалити зняття", "DELETE", "reserve/6", ""}},
		{204, "", guardCase{"видалити лот", "DELETE", "lots/2", ""}},
		{204, "", guardCase{"видалити поповнення, коли воно вільне", "DELETE", "reserve/3", ""}},
	} {
		code, text, ask := guardReply(t, srv.URL, c.guardCase)
		if code != c.want || ask != (c.want == http.StatusConflict) || !strings.Contains(strings.ReplaceAll(text, "\u00a0", " "), c.text) {
			t.Errorf("%s: %d confirm=%v %q, чекали %d %q", c.name, code, ask, text, c.want, c.text)
		}
	}
}

// Залишок у питанні — той, що справді стане: новий чи виправлений запис рахується
// разом зі своїми виплатами й тим, що взяв із погашеного. Після згоди готівка nord
// рівно така, яку обіцяли.
func TestReserveQuestionCountsTheRecordItself(t *testing.T) {
	dep := func(bank, sum, open, until, more string) string {
		return `{"bank":"` + bank + `","principal":"` + sum + `","rate_pct":"0","open_date":"` + open + `","maturity_date":"` + until + `","is_reserve":true` + more + `}`
	}
	lot := func(isin, qty, on, more string) string {
		return `{"isin":"` + isin + `","qty":` + qty + `,"price_per_bond":"1000","buy_date":"` + on + `","channel":"nord","is_reserve":true` + more + `}`
	}
	move := func(on, sum string) [2]string {
		return [2]string{"reserve", `{"date":"` + on + `","amount":"` + sum + `","bank":"nord"}`}
	}
	const spend = `,"from_reserve":{"bank":"nord"}`
	partly := [][2]string{move("@-100", "5000"), move("@-5", "-3000")}
	taken := [][2]string{move("@-100", "5000"), move("@-5", "-5000")}
	repaid := [][2]string{{"term-deposits", dep("nord", "10000", "@-100", "@-60", "")}, move("@-5", "-8000")}
	rolled := [][2]string{{"term-deposits", dep("nord", "10000", "@-100", "@-60", "")},
		{"term-deposits", dep("nord", "10000", "@-50", "@200", "")}}
	// Пролонгація з довнесенням: погашеного 10 000, решта 2 000 — нові гроші.
	grown := [][2]string{{"term-deposits", dep("nord", "10000", "@-100", "@-60", "")},
		{"term-deposits", dep("nord", "12000", "@-30", "@200", "")}}
	regrown := [][2]string{move("@-100", "5000"), {"term-deposits", dep("nord", "5000", "@-90", "@-60", spend)},
		{"term-deposits", dep("nord", "8000", "@-50", "@200", "")}}
	topped := [][2]string{move("@-100", "500"), {"term-deposits", dep("nord", "3000", "@-90", "@-20", "")},
		{"term-deposits/1/topups", `{"date":"@-60","amount":"500"` + spend + `}`}, move("@-5", "-3400")}
	// Чотири продано ще з портфеля, решту переведено в резерв і там погашено.
	moved := append(partly, [2]string{"lots", lot(gOld, "10", "@-95", `,"reserve_since":"@-60"`)},
		[2]string{"sales", `{"lot_id":1,"qty":4,"clean_per_bond":"1000","sale_date":"@-70"}`})
	toppedNew := [][2]string{{"term-deposits", dep("nord", "3000", "@-90", "@-20", "")},
		{"term-deposits/1/topups", `{"date":"@-60","amount":"500"}`}, move("@-5", "-3400")}
	sale := func(qty string) string {
		return `{"lot_id":1,"qty":` + qty + `,"clean_per_bond":"1000","sale_date":"@-20"}`
	}
	sold := [][2]string{{"lots", lot(gUAH, "10", "@-50", "")}, {"sales", sale("10")}, move("@-5", "-9000")}
	nowhere := [][2]string{move("@-100", "5000"), {"reserve", `{"date":"@-5","amount":"-3000"}`}}
	gone := [2]string{"reserve", `{"date":"@-5","amount":"-8000"}`}
	repaidNowhere := [][2]string{{"term-deposits", dep("nord", "8000", "@-100", "@-60", "")},
		{"term-deposits/1/topups", `{"date":"@-80","amount":"2000"}`}, gone}
	redeemedNowhere := [][2]string{{"lots", lot(gOld, "10", "@-90", "")}, gone}
	redeemed := [][2]string{move("@-100", "5000"), {"lots", lot(gOld, "4", "@-90", spend)}, move("@-5", "-5300")}
	for _, c := range []struct {
		was  [][2]string
		want int
		text string
		cash float64
		guardCase
	}{
		{partly, 201, "", 2000, guardCase{"забутий вклад, уже погашений", "POST", "term-deposits", dep("nord", "5000", "@-90", "@-20", spend)}},
		{partly, 409, "2 000,00 ₴, а стане −3 000,00 ₴", -3000, guardCase{"живий вклад", "POST", "term-deposits", dep("nord", "5000", "@-90", "@200", spend)}},
		{partly, 409, "2 000,00 ₴, а стане −3 000,00 ₴", -3000, guardCase{"повернувся в інший банк", "POST", "term-deposits", dep("ПРУТ", "5000", "@-90", "@-20", spend)}},
		{partly, 201, "", 2400, guardCase{"забутий папір, уже погашений", "POST", "lots", lot(gOld, "4", "@-90", spend)}},
		{taken, 201, "", 0, guardCase{"забутий вклад, а готівки вже нуль", "POST", "term-deposits", dep("nord", "5000", "@-90", "@-20", spend)}},
		{taken, 400, "немає готівки", 0, guardCase{"живий вклад, а готівки нуль", "POST", "term-deposits", dep("nord", "5000", "@-90", "@200", spend)}},
		{moved, 409, "8 600,00 ₴, а стане −1 400,00 ₴", -1400, guardCase{"поруч із переведеним лотом", "POST", "lots", lot(gUAH, "10", "@-4", spend)}},

		{repaid, 409, "2 000,00 ₴, а стане −3 000,00 ₴", -3000, guardCase{"вклад до зняття", "POST", "term-deposits", dep("nord", "5000", "@-50", "@200", "")}},
		{repaid, 409, "2 000,00 ₴, а стане −3 000,00 ₴", -3000, guardCase{"папір до зняття", "POST", "lots", lot(gUAH, "5", "@-50", "")}},
		// Сховище запише їх на той самий nord.
		{repaid, 409, "2 000,00 ₴, а стане −3 000,00 ₴", -3000, guardCase{"вклад до зняття, NORD", "POST", "term-deposits", dep("NORD", "5000", "@-50", "@200", "")}},
		{repaid, 409, "2 000,00 ₴, а стане −3 000,00 ₴", -3000, guardCase{"папір до зняття, NORD", "POST", "lots", strings.Replace(lot(gUAH, "5", "@-50", ""), "nord", " NORD", 1)}},
		{partly, 201, "", 2000, guardCase{"забутий вклад, NORD", "POST", "term-deposits", dep("NORD", "5000", "@-90", "@-20", spend)}},
		{repaid, 201, "", 0, guardCase{"вклад після зняття", "POST", "term-deposits", dep("nord", "5000", "@-4", "@200", "")}},
		{repaid, 201, "", 2000, guardCase{"вклад в іншому банку", "POST", "term-deposits", dep("ПРУТ", "5000", "@-50", "@200", "")}},
		{append(repaid, [2]string{"term-deposits", dep("nord", "1000", "@-4", "@200", "")}), 201, "", 0,
			guardCase{"поповнення після зняття", "POST", "term-deposits/2/topups", `{"date":"@-3","amount":"3000"}`}},
		{append(repaid, [2]string{"term-deposits", dep("nord", "1000", "@-50", "@200", "")}), 409, "1 000,00 ₴, а стане −2 000,00 ₴", -2000,
			guardCase{"поповнення до зняття", "POST", "term-deposits/2/topups", `{"date":"@-40","amount":"3000"}`}},

		{append(rolled, move("@-20", "8000")), 409, "16 000,00 ₴, а не 8 000,00 ₴", 16000,
			guardCase{"забутий вклад забрав гроші пролонгації", "POST", "term-deposits", dep("nord", "8000", "@-55", "@-30", spend)}},
		{append(rolled, move("@-20", "8000")), 201, "", 8000,
			guardCase{"повернув ще до пролонгації", "POST", "term-deposits", dep("nord", "8000", "@-55", "@-52", spend)}},
		{grown, 201, "", 0, guardCase{"повернув до пролонгації з довнесенням", "POST", "term-deposits", dep("nord", "4000", "@-55", "@-45", spend)}},
		{append(grown, move("@-20", "5000")), 201, "", 5000,
			guardCase{"те саме, коли готівка є", "POST", "term-deposits", dep("nord", "4000", "@-55", "@-45", spend)}},
		{regrown, 204, "", 0, guardCase{"більший вклад, а пролонгація бере стільки ж", "PUT", "term-deposits/1", dep("nord", "8000", "@-90", "@-60", "")}},
		{rolled, 204, "", 4000, guardCase{"менша сама пролонгація", "PUT", "term-deposits/2", dep("nord", "6000", "@-50", "@200", "")}},
		{rolled, 400, "немає готівки", 0, guardCase{"усе забрала пролонгація", "POST", "term-deposits", dep("nord", "8000", "@-55", "@200", spend)}},

		{topped, 204, "", 100, guardCase{"більше поповнення погашеного вкладу", "PUT", "term-deposits/1/topups/1", `{"date":"@-60","amount":"700"}`}},
		{redeemed, 204, "", 200, guardCase{"більший лот погашеного паперу", "PUT", "lots/1", lot(gOld, "5", "@-90", "")}},
		{redeemed, 409, "100,00 ₴, а стане −200,00 ₴", -200, guardCase{"менший лот погашеного паперу", "PUT", "lots/1", lot(gOld, "1", "@-90", "")}},
		{redeemed, 409, "100,00 ₴, а стане −300,00 ₴", -300, guardCase{"видалити лот погашеного паперу", "DELETE", "lots/1", ""}},
		{moved, 204, "", 2000, guardCase{"видалити переведений лот, коли вистачає", "DELETE", "lots/1", ""}},
		{append(moved, move("@-4", "-8000")), 409, "600,00 ₴, а стане −6 000,00 ₴", -6000, guardCase{"видалити переведений лот", "DELETE", "lots/1", ""}},
		{topped, 204, "", 100, guardCase{"поповнення іде разом зі своїм зняттям", "DELETE", "term-deposits/1/topups/1", ""}},
		{toppedNew, 409, "100,00 ₴, а стане −400,00 ₴", -400, guardCase{"видалити поповнення погашеного вкладу", "DELETE", "term-deposits/1/topups/1", ""}},
		{sold, 409, "1 000,00 ₴, а стане −8 000,00 ₴", -8000, guardCase{"менший продаж паперу резерву", "PUT", "sales/1", sale("1")}},
		{sold, 409, "1 000,00 ₴, а стане −9 000,00 ₴", -9000, guardCase{"видалити продаж паперу резерву", "DELETE", "sales/1", ""}},
		{sold, 400, "в лоті лишилось 10", 1000, guardCase{"продаж понад лот", "PUT", "sales/1", sale("11")}},
		{sold, 204, "", 0, guardCase{"рівно зняте", "PUT", "sales/1", sale("9")}},
		{moved, 204, "", 13000, guardCase{"видалити продаж ще з портфеля", "DELETE", "sales/1", ""}},
		{nowhere, 409, "Готівки в резерві 2 000,00 ₴, а стане −3 000,00 ₴", 0, guardCase{"видалити поповнення, а зняття без місця", "DELETE", "reserve/1", ""}},
		{repaidNowhere, 409, "Готівки в резерві 2 000,00 ₴, а стане −3 000,00 ₴", 5000, guardCase{"менший погашений вклад, а зняття без місця", "PUT", "term-deposits/1", dep("nord", "3000", "@-100", "@-60", "")}},
		{repaidNowhere, 409, "Готівки в резерві 2 000,00 ₴, а стане −8 000,00 ₴", 0, guardCase{"ще не погашений, а зняття без місця", "PUT", "term-deposits/1", dep("nord", "8000", "@-100", "@60", "")}},
		{repaidNowhere, 204, "", 8500, guardCase{"менший, але знятого без місця вистачає", "PUT", "term-deposits/1", dep("nord", "6500", "@-100", "@-60", "")}},
		{append(repaidNowhere, move("@-4", "500")), 409, "Готівки в резерві 2 500,00 ₴, а стане −1 000,00 ₴", 7000,
			guardCase{"вклад за нові гроші, а погашене знято без місця", "POST", "term-deposits", dep("nord", "3500", "@-50", "@200", "")}},
		{append(repaidNowhere, [2]string{"reserve", `{"date":"@-4","amount":"-1500"}`}), 409, "Готівки в резерві 500,00 ₴, а стане −1 000,00 ₴", 8500,
			guardCase{"менше поповнення погашеного, а зняття без місця", "PUT", "term-deposits/1/topups/1", `{"date":"@-80","amount":"500"}`}},
		{redeemedNowhere, 409, "Готівки в резерві 3 000,00 ₴, а стане −5 800,00 ₴", 2200, guardCase{"менший лот погашеного, а зняття без місця", "PUT", "lots/1", lot(gOld, "2", "@-90", "")}},
	} {
		t.Run(c.name, func(t *testing.T) {
			srv, st := testServer(t)
			guardDirectory(t, st)
			for _, r := range c.was {
				if code, text, _ := guardReply(t, srv.URL, guardCase{"доти", "POST", r[0] + "?confirm=1", r[1]}); code != http.StatusCreated {
					t.Fatalf("%s: %d %s", r[1], code, text)
				}
			}
			code, text, ask := guardReply(t, srv.URL, c.guardCase)
			if code != c.want || ask != (c.want == http.StatusConflict) || !strings.Contains(strings.ReplaceAll(text, "\u00a0", " "), c.text) {
				t.Errorf("%d confirm=%v %q, чекали %d %q", code, ask, text, c.want, c.text)
			}
			if code >= http.StatusBadRequest {
				c.path += "?confirm=1"
				if code, text, _ := guardReply(t, srv.URL, c.guardCase); (code < http.StatusBadRequest) != ask {
					t.Errorf("зі згодою: %d %s", code, text)
				}
			}
			var doc struct {
				Reserve struct {
					Holdings []struct {
						Bank   string
						Amount float64
					}
				}
			}
			spendGet(t, srv.URL+"/api/summary", &doc)
			var cash float64
			for _, h := range doc.Reserve.Holdings {
				if h.Bank == "nord" {
					cash = h.Amount
				}
			}
			if cash != c.cash {
				t.Errorf("готівки nord стало %v, чекали %v", cash, c.cash)
			}
		})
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
