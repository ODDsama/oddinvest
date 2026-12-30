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
	"github.com/ODDsama/oddinvest/internal/store"
)

type digestBody struct {
	Days     int     `json:"days"`
	FromDate string  `json:"from_date"`
	ToDate   string  `json:"to_date"`
	FromUAH  float64 `json:"from_uah"`
	ToUAH    float64 `json:"to_uah"`
	DeltaUAH float64 `json:"delta_uah"`
	Why      string  `json:"why"`
	Causes   []struct {
		Key      string  `json:"key"`
		UAH      float64 `json:"uah"`
		Measured bool    `json:"measured"`
		Why      string  `json:"why"`
	} `json:"causes"`
	Structure *struct {
		FromDate string `json:"from_date"`
		ToDate   string `json:"to_date"`
		Rows     []struct {
			Key   string  `json:"key"`
			Label string  `json:"label"`
			After float64 `json:"after"`
			Delta float64 `json:"delta"`
		} `json:"rows"`
	} `json:"structure"`
}

func getDigest(t *testing.T, url string) digestBody {
	t.Helper()
	resp, body := do(t, "GET", url, "")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET дав %d: %s", resp.StatusCode, body)
	}
	var out digestBody
	if err := json.Unmarshal([]byte(body), &out); err != nil {
		t.Fatalf("розбір: %v (%s)", err, body)
	}
	return out
}

// TestDigestSilentWithoutSnapshot — без двох знімків порівнювати нема з
// чим, і це законний стан першого дня, а не помилка. Нулі тут читались би
// як «нічого не змінилось».
func TestDigestSilentWithoutSnapshot(t *testing.T) {
	srv, _ := testServer(t)
	out := getDigest(t, srv.URL+"/api/digest")
	if out.Structure != nil || out.DeltaUAH != 0 {
		t.Fatalf("без знімків зʼявились числа: %+v", out)
	}
	if out.Why == "" {
		t.Fatal("мовчазна відсутність без названої причини")
	}
	if out.Days != 7 {
		t.Fatalf("типове вікно %d, хочемо 7", out.Days)
	}
}

// Портфель завели й перенесли в нього давно куплене: порожній знімок першого дня
// — не початок, від якого все це наросло. Чи був він справді порожнім, кажуть
// журнали: гроші, що зайшли вже після нього, рахуються від нуля.
func TestOldHistoryInNewPortfolioIsNotProfit(t *testing.T) {
	today := domain.NewDate(time.Now())
	open := func(t *testing.T, put map[domain.Date]int64, snaps map[domain.Date]int64) (url string) {
		t.Helper()
		srv, st := testServer(t)
		for on, minor := range snaps {
			if err := st.SaveSnapshot(t.Context(), store.Snapshot{Date: on, ReserveUAH: minor}); err != nil {
				t.Fatal(err)
			}
		}
		for on, minor := range put {
			if _, err := st.AddReserveOp(t.Context(), store.ReserveOp{Date: on, Amount: minor, Currency: "UAH"}); err != nil {
				t.Fatal(err)
			}
		}
		return srv.URL
	}
	type delta struct {
		From    float64 `json:"from_uah"`
		Delta   float64 `json:"delta_uah"`
		Contrib float64 `json:"contributed_uah"`
	}
	month := func(t *testing.T, url string) *delta {
		t.Helper()
		var out struct {
			Delta *delta `json:"capital_delta_30"`
		}
		spendGet(t, url+"/api/summary", &out)
		return out.Delta
	}
	snaps := map[domain.Date]int64{today.AddDays(-31): 0, today.AddDays(-30): 0, today.AddDays(-15): 120_000_00, today.AddDays(-7): 120_000_00}

	// Гроші лежали ще до створення портфеля.
	url := open(t, map[domain.Date]int64{today.AddDays(-90): 120_000_00}, snaps)
	if d := month(t, url); d != nil {
		t.Errorf("за 30 днів: %+v, а порівнювати нема з чим", d)
	}
	if d := getDigest(t, url+"/api/digest?window=30"); d.Structure != nil || d.Why == "" {
		t.Errorf("30 днів: %+v, а порівнювати нема з чим", d)
	}
	if d := getDigest(t, url+"/api/digest?window=7"); d.FromUAH != 120_000 || d.DeltaUAH != 0 {
		t.Errorf("тиждень: було %.0f, зміна %.0f; чекали 120 000 і нуль", d.FromUAH, d.DeltaUAH)
	}
	rv := getRivals(t, url, engine.LevelAll)
	if cash := rv.Row(domain.RivalUAHCash); rv.OpenUAH.Major() != 120_000 || cash.DiffUAH.Major() != 0 {
		t.Errorf("суперники: на початку %.0f, різниця з матрацом %.0f; чекали 120 000 і нуль", rv.OpenUAH.Major(), cash.DiffUAH.Major())
	}

	// А тут того дня справді не було нічого: гроші зайшли пізніше або старі саме тоді
	// забрали всі. Нуль — справжній, і весь приріст — внесене.
	want := delta{From: 0, Delta: 120_000, Contrib: 120_000}
	for name, put := range map[string]map[domain.Date]int64{
		"зайшли пізніше": {today.AddDays(-20): 120_000_00},
		"забрали всі":    {today.AddDays(-60): 50_000_00, today.AddDays(-40): -50_000_00, today.AddDays(-20): 120_000_00},
	} {
		url = open(t, put, snaps)
		if d := month(t, url); d == nil || *d != want {
			t.Errorf("%s, за 30 днів: %+v, чекали %+v", name, d, want)
		}
		if d := getDigest(t, url+"/api/digest?window=30"); d.Structure == nil || d.FromUAH != 0 || d.DeltaUAH != 120_000 {
			t.Errorf("%s, 30 днів: %+v, чекали від нуля до 120 000", name, d)
		}
	}

	// Створено останнього дня року: ні січень, ні рік від нього не відлічують.
	url = open(t, map[domain.Date]int64{"2025-10-01": 120_000_00}, map[domain.Date]int64{"2025-12-31": 0, "2026-01-01": 120_000_00, "2026-01-31": 120_000_00})
	if p := periodOf(t, url, "2026-01"); p.Structure != nil || p.StructureNote == "" {
		t.Errorf("січень: %+v, а порівнювати нема з чим", p.Structure)
	}
	var year yearResp
	spendGet(t, url+"/api/year?year=2026", &year)
	if year.Structure != nil {
		t.Errorf("рік: %+v, а порівнювати нема з чим", year.Structure)
	}
}

// TestDigestRejectsUnknownWindow — вікна три, і довільне число не
// приймається: воно виглядало б як відповідь на питання, якого застосунок
// не ставить.
func TestDigestRejectsUnknownWindow(t *testing.T) {
	srv, _ := testServer(t)
	resp, _ := do(t, "GET", srv.URL+"/api/digest?window=42", "")
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("вікно 42 дало %d", resp.StatusCode)
	}
	for _, w := range []string{"1", "7", "30"} {
		resp, body := do(t, "GET", srv.URL+"/api/digest?window="+w, "")
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("вікно %s дало %d: %s", w, resp.StatusCode, body)
		}
	}
}

// TestDigestCausesSumToDelta — ГОЛОВНИЙ інваріант: сума названих причин
// разом із решткою дорівнює різниці, яку вони пояснюють. Решта тут не
// «щось невідоме», а рівно доповнення до цілого, і якщо доданок
// зникне з відповіді або поїде знаком, зійтись перестане саме це.
func TestDigestCausesSumToDelta(t *testing.T) {
	srv, st := testServer(t)
	seed(t, st)
	seedDigestHistory(t, st)

	out := getDigest(t, srv.URL+"/api/digest?window=30")
	if out.Structure == nil {
		t.Fatalf("на двох знімках розділ мовчить: %s", out.Why)
	}
	var total float64
	seen := map[string]bool{}
	for _, c := range out.Causes {
		total += c.UAH
		seen[c.Key] = true
		if !c.Measured && c.Why == "" {
			t.Fatalf("необчислена причина %q без пояснення", c.Key)
		}
	}
	for _, k := range []string{"own", "income", "fx", "rest"} {
		if !seen[k] {
			t.Fatalf("причини %q немає у відповіді", k)
		}
	}
	if diff := total - out.DeltaUAH; diff > 0.02 || diff < -0.02 {
		t.Fatalf("сума причин %.2f проти різниці %.2f (розбіжність %.2f)",
			total, out.DeltaUAH, diff)
	}
	if out.FromDate != out.Structure.FromDate || out.ToDate != out.Structure.ToDate {
		t.Fatalf("дати відповіді й таблиці розійшлись: %s..%s проти %s..%s",
			out.FromDate, out.ToDate, out.Structure.FromDate, out.Structure.ToDate)
	}
}

// TestDigestNamesRealSnapshotDates — демон міг лежати, і різниця мусить
// бути підписана справжніми датами знімків, а не межами вікна.
func TestDigestNamesRealSnapshotDates(t *testing.T) {
	srv, st := testServer(t)
	seedDigestHistory(t, st)

	out := getDigest(t, srv.URL+"/api/digest?window=7")
	if out.FromDate == "" || out.ToDate == "" {
		t.Fatalf("дати не названі: %+v", out)
	}
	if out.FromDate >= out.ToDate {
		t.Fatalf("дати не в порядку: %s → %s", out.FromDate, out.ToDate)
	}
}

func (d digestBody) cause(t *testing.T, key string) float64 {
	t.Helper()
	for _, c := range d.Causes {
		if c.Key == key {
			return c.UAH
		}
	}
	t.Fatalf("причини %q немає: %+v", key, d.Causes)
	return 0
}

// TestDigestEndsNow — записане сьогодні вдень мусить стояти в «Стало», а не
// лише в «Своїх грошах». Доти кінець брався з ранкового знімка, і кожен
// денний внесок ішов у «Решту» мінусом: гроші є, а капітал їх не бачить.
func TestDigestEndsNow(t *testing.T) {
	srv, st := testServer(t)
	seedDigestHistory(t, st)
	today := domain.NewDate(time.Now())
	if err := st.SaveSnapshot(t.Context(), store.Snapshot{Date: today, NominalUAHEq: 135_000_00}); err != nil {
		t.Fatal(err)
	}
	was := getDigest(t, srv.URL+"/api/digest?window=7")
	if _, err := st.AddReserveOp(t.Context(), store.ReserveOp{
		Date: today, Amount: 1_000_00, Currency: "UAH", Place: "готівка"}); err != nil {
		t.Fatal(err)
	}
	now := getDigest(t, srv.URL+"/api/digest?window=7")
	if now.ToDate != string(today) {
		t.Errorf("кінець проміжку %s, а сьогодні %s", now.ToDate, today)
	}
	if d := now.ToUAH - was.ToUAH; d != 1000 {
		t.Errorf("«Стало» зрушило на %.2f, а внесено 1000", d)
	}
	if d := now.cause(t, "own") - was.cause(t, "own"); d != 1000 {
		t.Errorf("«Свої гроші» зрушили на %.2f, а внесено 1000", d)
	}
	if a, b := was.cause(t, "rest"), now.cause(t, "rest"); a != b {
		t.Errorf("внесок зрушив «Решту»: %.2f → %.2f", a, b)
	}
}

// TestDigestMatchesCapitalDelta30 — «30 днів» тут і «за 30 днів» на
// «Сьогодні» — те саме питання: той самий знімок на початку й ті самі рухи,
// разом із днем самого знімка. Перевіряється в обох валютах: у доларі кожен
// кінець має свій курс, і на завтрашньому легко розійтись.
func TestDigestMatchesCapitalDelta30(t *testing.T) {
	srv, st := testServer(t)
	seedDigestHistory(t, st)
	today := domain.NewDate(time.Now())
	from := today.AddDays(-30)
	for _, on := range []domain.Date{from.AddDays(-1), from, from.AddDays(1)} {
		if err := st.SaveSnapshot(t.Context(), store.Snapshot{
			Date: on, NominalUAHEq: 100_000_00 + int64(on.Day())*1_000_00}); err != nil {
			t.Fatal(err)
		}
	}
	for on, amount := range map[domain.Date]int64{from: 3_000_00, today: 1_000_00} {
		if _, err := st.AddReserveOp(t.Context(), store.ReserveOp{
			Date: on, Amount: amount, Currency: "UAH", Place: "готівка"}); err != nil {
			t.Fatal(err)
		}
	}
	for on, e4 := range map[domain.Date]int64{from: 400000, today: 420000, today.AddDays(1): 450000} {
		if err := st.SaveRate(t.Context(), "USD", e4, on); err != nil {
			t.Fatal(err)
		}
	}
	for _, cur := range []string{"UAH", "USD"} {
		if err := st.SetSetting(t.Context(), engine.ReportCurrencyKey, cur); err != nil {
			t.Fatal(err)
		}
		var doc struct {
			Delta struct {
				From    string  `json:"from_date"`
				Delta   float64 `json:"delta_uah"`
				Contrib float64 `json:"contributed_uah"`
			} `json:"capital_delta_30"`
		}
		_, body := do(t, "GET", srv.URL+"/api/summary", "")
		if err := json.Unmarshal([]byte(body), &doc); err != nil {
			t.Fatal(err)
		}
		d := getDigest(t, srv.URL+"/api/digest?window=30")
		if d.FromDate != string(from) || d.FromDate != doc.Delta.From {
			t.Errorf("%s: початок %s, у «за 30 днів» %s, а мало бути %s", cur, d.FromDate, doc.Delta.From, from)
		}
		if math.Abs(d.DeltaUAH-doc.Delta.Delta) > 0.011 || d.DeltaUAH == 0 {
			t.Errorf("%s: зміна %.2f, а «за 30 днів» %.2f", cur, d.DeltaUAH, doc.Delta.Delta)
		}
		if own := d.cause(t, "own"); math.Abs(own-doc.Delta.Contrib) > 0.011 || own == 0 {
			t.Errorf("%s: своїх %.2f, а «внесено» %.2f", cur, own, doc.Delta.Contrib)
		}
	}
}

// TestDigestFXIsTheWholeChange — за тиждень рухався лише курс: уся зміна,
// крім внесеного, мусить стояти в «Курсі», а «Решта» — нулем, у якій би
// валюті не звітували. Долар до гривні дорожчає, євро дешевшає — тож у кожній
// валюті звітності рухаються інші дві, і одна з них своїм боком. Сертифікат у
// портфелі навмисно: він теж гривневий залишок.
//
// Гроші всередині тижня — в усіх трьох валютах, за проміжним курсом: на них
// курсові належить лише рух від дня внеску, а не від початку.
func TestDigestFXIsTheWholeChange(t *testing.T) {
	srv, st := testServer(t)
	today := domain.NewDate(time.Now())
	from, mid, before := today.AddDays(-7), today.AddDays(-4), today.AddDays(-60)
	for _, op := range []store.ReserveOp{
		{Date: before, Amount: 110_000_00, Currency: "UAH"},
		{Date: before, Amount: 1_000_00, Currency: "USD"},
		{Date: before, Amount: 500_00, Currency: "EUR"},
		{Date: mid, Amount: 200_00, Currency: "USD"},
		{Date: mid, Amount: 100_00, Currency: "EUR"},
	} {
		op.Place = "готівка"
		if _, err := st.AddReserveOp(t.Context(), op); err != nil {
			t.Fatal(err)
		}
	}
	fundOp(t, st, before, domain.FundBuy, 25_000_00)
	// Куплене — теж, і тією самою ціною, щоб не переоцінити старе.
	if _, err := st.AddFundOp(t.Context(), domain.FundOp{Date: mid, Fund: "Тест",
		Kind: domain.FundBuy, Qty: 2, Amount: 5_000_00, Currency: "UAH"}); err != nil {
		t.Fatal(err)
	}
	for _, r := range []struct {
		cur string
		on  domain.Date
		e4  int64
	}{
		{"USD", from, 400000}, {"USD", mid, 410000}, {"USD", today, 420000},
		{"EUR", from, 500000}, {"EUR", mid, 510000}, {"EUR", today, 490000},
	} {
		if err := st.SaveRate(t.Context(), r.cur, r.e4, r.on); err != nil {
			t.Fatal(err)
		}
	}
	// 200 000 ₴: долар — 20 %, євро — 12,5 %, решта гривня.
	if err := st.SaveSnapshot(t.Context(), store.Snapshot{Date: from, FundsUAH: 25_000_00,
		ReserveUAH: 175_000_00, USDShareBP: 2000, EURShareBP: 1250}); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		report string
		fx     float64
		why    string
	}{
		{"UAH", 1_000*(42.-40) + 500*(49.-50) + 200*(42.-41) + 100*(49.-51),
			"долар подорожчав: 40,00 → 42,00 ₴ за $; євро подешевшало: 50,00 → 49,00 ₴ за €. "},
		{"USD", 135_000*(1/42.-1/40.) + 500*(49/42.-50/40.) + 5_000*(1/42.-1/41.) + 100*(49/42.-51/41.),
			"гривня подешевшала: 40,00 → 42,00 ₴ за $; євро подешевшало: 1,2500 → 1,1667 $ за €. "},
		{"EUR", 135_000*(1/49.-1/50.) + 1_000*(42/49.-40/50.) + 5_000*(1/49.-1/51.) + 200*(42/49.-41/51.),
			"гривня подорожчала: 50,00 → 49,00 ₴ за €; долар подорожчав: 0,8000 → 0,8571 € за $. "},
	} {
		if err := st.SetSetting(t.Context(), engine.ReportCurrencyKey, c.report); err != nil {
			t.Fatal(err)
		}
		d := getDigest(t, srv.URL+"/api/digest?window=7")
		if got := d.cause(t, "fx"); math.Abs(got-c.fx) > 0.011 {
			t.Errorf("%s: «Курс» %.2f, а рух курсу дав %.2f", c.report, got, c.fx)
		}
		// Дві копійки — округлення трьох внесків і самої статті.
		if rest := d.cause(t, "rest"); math.Abs(rest) > 0.021 {
			t.Errorf("%s: крім курсу не сталось нічого, а в «Решті» %.2f із %.2f", c.report, rest, d.DeltaUAH)
		}
		for _, cause := range d.Causes {
			if cause.Key == "fx" && !strings.HasPrefix(cause.Why, c.why) {
				t.Errorf("%s: пояснення %q, хочемо %q", c.report, cause.Why, c.why)
			}
		}
	}
}

// TestStructureRowsNameWhatTheyHold — «Накопичені купони й відсотки» і
// «Вклади (тіло)» у «було → стало» ділять відсотки вкладів не так, як плитки
// «Накопичений купон» і «Вклади». Різниця мусить бути названа в рядку й
// дорівнювати рівно цим відсоткам — інакше два екрани сперечаються мовчки.
func TestStructureRowsNameWhatTheyHold(t *testing.T) {
	srv, st := testServer(t)
	richPortfolio(t, srv.URL, st, halfYearAgo())
	if err := st.SaveSnapshot(t.Context(), store.Snapshot{
		Date: domain.NewDate(time.Now()).AddDays(-7), NominalUAHEq: 100_000_00}); err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Accrued         float64 `json:"accrued_uah"`
		Deposits        float64 `json:"deposits_uah"`
		DepositsAccrued float64 `json:"deposits_accrued_uah"`
	}
	_, body := do(t, "GET", srv.URL+"/api/summary", "")
	if err := json.Unmarshal([]byte(body), &doc); err != nil {
		t.Fatal(err)
	}
	if doc.DepositsAccrued <= 0 {
		t.Fatalf("фікстура без відсотків вкладу нічого не перевіряє: %+v", doc)
	}
	want := map[string]struct {
		label string
		after float64
	}{
		"accrued":  {"Накопичені купони й відсотки", doc.Accrued + doc.DepositsAccrued},
		"deposits": {"Вклади (тіло)", doc.Deposits - doc.DepositsAccrued},
	}
	for _, r := range getDigest(t, srv.URL+"/api/digest?window=7").Structure.Rows {
		w, ok := want[r.Key]
		if !ok {
			continue
		}
		delete(want, r.Key)
		if r.Label != w.label || math.Abs(r.After-w.after) > 0.011 {
			t.Errorf("рядок %s: «%s» %.2f, хочемо «%s» %.2f", r.Key, r.Label, r.After, w.label, w.after)
		}
	}
	if len(want) > 0 {
		t.Errorf("рядків немає в таблиці: %v", want)
	}
}

// seedDigestHistory — два знімки й рухи між ними: рівно те, з чого
// дайджест і рахує. Дати відносні, бо вікно відлічується від сьогодні.
func seedDigestHistory(t *testing.T, st *store.Store) {
	t.Helper()
	ctx := t.Context()
	today := domain.NewDate(time.Now())

	// Знімок ДО початку вікна — з нього починається порівняння, і саме
	// його дату мусить назвати відповідь.
	if err := st.SaveSnapshot(ctx, store.Snapshot{
		Date: today.AddDays(-40), NominalUAHEq: 110_000_00,
		InvestedUAH: 100_000_00,
	}); err != nil {
		t.Fatal(err)
	}
	// Знімок у межах вікна — «стало».
	if err := st.SaveSnapshot(ctx, store.Snapshot{
		Date: today.AddDays(-1), NominalUAHEq: 135_000_00,
		InvestedUAH: 125_000_00,
	}); err != nil {
		t.Fatal(err)
	}
	// Свої гроші всередині вікна: без них причина «Свої гроші» була б
	// нулем, і головний інваріант сходився б на порожньому розкладі.
	// Купівля — гроші зайшли на межі інструмента (рахунків більше немає).
	fundOp(t, st, today.AddDays(-5), domain.FundBuy, 25_000_00)
}
