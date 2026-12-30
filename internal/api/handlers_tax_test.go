package api

import (
	"context"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/ODDsama/oddinvest/internal/domain"
	"github.com/ODDsama/oddinvest/internal/engine"
	"github.com/ODDsama/oddinvest/internal/nbu"
	"github.com/ODDsama/oddinvest/internal/store"
	money "github.com/Rhymond/go-money"
)

type taxJSON struct {
	Year     int     `json:"year"`
	From     string  `json:"from"`
	To       string  `json:"to"`
	GrossUAH float64 `json:"gross_uah"`
	TaxUAH   float64 `json:"tax_uah"`
	RatePct  float64 `json:"rate_pct"`
	Note     string  `json:"note"`
	ByKind   []struct {
		Kind     string  `json:"kind"`
		GrossUAH float64 `json:"gross_uah"`
		TaxUAH   float64 `json:"tax_uah"`
		RatePct  float64 `json:"rate_pct"`
	} `json:"by_kind"`
}

func getTax(t *testing.T, base, query string) taxJSON {
	t.Helper()
	resp, body := do(t, "GET", base+"/api/tax?"+query, "")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /api/tax?%s дав %d: %s", query, resp.StatusCode, body)
	}
	var out taxJSON
	if err := json.Unmarshal([]byte(body), &out); err != nil {
		t.Fatalf("розбір: %v (%s)", err, body)
	}
	return out
}

// TestTaxDefaultsToCalendarYear — період за замовчуванням це РІК, а не
// ковзні дванадцять місяців.
//
// Доти /api/tax типово брав «сьогодні мінус рік», а /api/export/csv поруч
// — календарний рік. Декларація річна, тож ковзне вікно не відповідало на
// жодне питання, яке справді ставлять, і головне — два маршрути про одні
// й ті самі гроші міряли різні відрізки.
func TestTaxDefaultsToCalendarYear(t *testing.T) {
	srv, st := testServer(t)
	seed(t, st)
	got := getTax(t, srv.URL, "")
	year := lastClosedMonth(domain.NewDate(time.Now())).Year()
	if got.Year != year {
		t.Errorf("рік = %d, очікували %d", got.Year, year)
	}
	// Межі рахуються від того самого року, а не зашиті числом: інакше тест
	// зеленів би до 31 січня й падав першого лютого.
	wantFrom := fmt.Sprintf("%d-01-01", year)
	wantTo := fmt.Sprintf("%d-12-31", year)
	if got.From != wantFrom || got.To != wantTo {
		t.Errorf("період %s → %s, очікували %s → %s", got.From, got.To, wantFrom, wantTo)
	}
}

// TestTaxYearParamWins — ?year= головніший за пару from/to, а сміття в
// ньому дає помилку, а не мовчазний нуль.
func TestTaxYearParamWins(t *testing.T) {
	srv, st := testServer(t)
	seed(t, st)

	got := getTax(t, srv.URL, "year=2024&from=2020-01-01&to=2020-12-31")
	if got.Year != 2024 || got.From != "2024-01-01" || got.To != "2024-12-31" {
		t.Errorf("year мав перемогти пару: %+v", got)
	}

	// Пара без року: період її, а year порожній — підписувати довільний
	// відрізок роком не можна.
	got = getTax(t, srv.URL, "from=2024-03-01&to=2024-05-31")
	if got.Year != 0 || got.From != "2024-03-01" || got.To != "2024-05-31" {
		t.Errorf("пара from/to: %+v", got)
	}

	for _, bad := range []string{"year=позаминулий", "year=20226", "year=0"} {
		if resp, body := do(t, "GET", srv.URL+"/api/tax?"+bad, ""); resp.StatusCode != http.StatusBadRequest {
			t.Errorf("%s дав %d, очікували 400: %s", bad, resp.StatusCode, body)
		}
	}
	// Перевернутий період — теж помилка, а не порожній результат.
	if resp, _ := do(t, "GET", srv.URL+"/api/tax?from=2024-12-31&to=2024-01-01", ""); resp.StatusCode != http.StatusBadRequest {
		t.Errorf("перевернутий період дав %d, очікували 400", resp.StatusCode)
	}
}

// TestTaxYearHelperIsShared — обидва маршрути беруть період з одного
// місця. Перевіряється сам помічник: інакше довелось би порівнювати
// заголовок CSV із JSON, а це тест про формат, а не про період.
func TestTaxYearHelperIsShared(t *testing.T) {
	now := time.Date(2026, 8, 14, 12, 0, 0, 0, time.UTC)
	y, from, to, err := taxYear(url.Values{}, now)
	if err != nil || y != 2026 || from != "2026-01-01" || to != "2026-12-31" {
		t.Fatalf("типовий період: %d %s→%s (%v)", y, from, to, err)
	}
	// Порожнє `to` при заданому `from` означає «по сьогодні», а не «по
	// кінець часів»: майбутніх податків не буває.
	_, _, to2, err := taxYear(url.Values{"from": {"2026-01-01"}}, now)
	if err != nil || to2 != "2026-08-14" {
		t.Errorf("from без to: %s (%v)", to2, err)
	}
}

// Період без вибору — останній закритий місяць і його рік: увесь січень це
// ще минулий рік, а з лютого — вже новий. 31-ше число стереже окремо:
// «мінус місяць» у Go дає з нього той самий місяць, тобто незакритий.
func TestDefaultPeriodIsLastClosedMonth(t *testing.T) {
	for _, c := range []struct {
		now, month string
		year       int
	}{
		{"2026-12-31", "2026-11", 2026},
		{"2027-01-01", "2026-12", 2026},
		{"2027-01-05", "2026-12", 2026},
		{"2027-01-31", "2026-12", 2026},
		{"2027-02-01", "2027-01", 2027},
		{"2027-03-01", "2027-02", 2027},
		{"2027-03-31", "2027-02", 2027},
	} {
		today := domain.Date(c.now)
		if got := string(lastClosedMonth(today))[:7]; got != c.month {
			t.Errorf("%s: місяць %s, чекали %s", c.now, got, c.month)
		}
		// Податок і CSV.
		if y, _, to, err := taxYear(url.Values{}, today.Time()); err != nil || y != c.year ||
			string(to) != fmt.Sprintf("%d-12-31", c.year) {
			t.Errorf("%s: податковий рік %d до %s (%v), чекали %d", c.now, y, to, err, c.year)
		}
		// «Рік» — той самий, якщо торік щось уже було.
		if y := defaultYear([]engine.FlowEvent{{Date: "2026-06-01"}}, today); y != c.year {
			t.Errorf("%s: «Рік» відкриває %d, чекали %d", c.now, y, c.year)
		}
	}
	// Перший рух — цього січня: торішнього року в цього портфеля немає.
	if y := defaultYear([]engine.FlowEvent{{Date: "2027-01-10"}}, "2027-01-15"); y != 2027 {
		t.Errorf("новий портфель: «Рік» відкриває %d, чекали 2027", y)
	}
}

// TestTaxAndCSVAgreeOnPeriod — картка й вивантаження бачать ОДНІ Й ТІ САМІ
// події.
//
// Це головний тест треку: доти обидва маршрути читали той самий портфель
// через різні відрізки часу, тож зійтись могли лише випадково. Купон
// поза роком не має потрапити ні туди, ні туди.
func TestTaxAndCSVAgreeOnPeriod(t *testing.T) {
	ctx := context.Background()
	srv, st := testServer(t)
	const isin = "UA4000888888"
	// Два купони у два закриті роки: рік обидва маршрути дістають явно, а
	// весняний купон поточного до весни ще не прийшов би. Погашення далеко
	// попереду, щоб папір лишався в портфелі.
	year := time.Now().Year() - 1
	q := fmt.Sprintf("year=%d", year)
	thisYear := domain.Date(time.Date(year, 3, 17, 0, 0, 0, 0, time.UTC).Format("2006-01-02"))
	lastYear := domain.Date(time.Date(year-1, 3, 17, 0, 0, 0, 0, time.UTC).Format("2006-01-02"))
	maturity := domain.Date(time.Date(year+2, 3, 17, 0, 0, 0, 0, time.UTC).Format("2006-01-02"))
	if err := st.ReplaceDirectory(ctx, []nbu.Security{{
		Bond: domain.Bond{ISIN: isin, Nominal: money.New(100000, money.UAH),
			RateBP: 1600, Maturity: maturity},
		Payments: []domain.Payment{
			{ISIN: isin, PayDate: lastYear, Type: domain.PayCoupon, PerBond: money.New(8000, money.UAH)},
			{ISIN: isin, PayDate: thisYear, Type: domain.PayCoupon, PerBond: money.New(8000, money.UAH)},
			{ISIN: isin, PayDate: maturity, Type: domain.PayRedemption, PerBond: money.New(100000, money.UAH)},
		},
	}}, time.Now()); err != nil {
		t.Fatal(err)
	}
	buy := domain.Date(time.Date(year-2, 1, 10, 0, 0, 0, 0, time.UTC).Format("2006-01-02"))
	if _, err := st.AddLot(ctx, domain.Lot{
		ISIN: isin, Qty: 10, PricePerBond: money.New(100000, money.UAH),
		Fee: money.New(0, money.UAH), BuyDate: buy, Channel: "inzhur",
	}); err != nil {
		t.Fatal(err)
	}

	// Купон цього року — у вікні обох маршрутів.
	got := getTax(t, srv.URL, q)
	if got.GrossUAH == 0 {
		t.Fatalf("податкова картка порожня, хоч купон цього року є: %+v", got)
	}
	resp, csvBody := do(t, "GET", srv.URL+"/api/export/csv?"+q, "")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("csv дав %d", resp.StatusCode)
	}
	if !strings.Contains(csvBody, string(thisYear)) {
		t.Errorf("купон %s не потрапив у CSV:\n%s", thisYear, csvBody)
	}
	if strings.Contains(csvBody, string(lastYear)) {
		t.Errorf("купон %s з ТОРІШНЬОГО року потрапив у CSV за цей рік:\n%s", lastYear, csvBody)
	}

	// Той самий рік явно — обидва маршрути мусять погодитись і на минулому.
	prev := getTax(t, srv.URL, "year="+string(lastYear)[:4])
	if prev.GrossUAH == 0 {
		t.Errorf("за минулий рік картка порожня, хоч купон там є: %+v", prev)
	}
	_, prevCSV := do(t, "GET", srv.URL+"/api/export/csv?year="+string(lastYear)[:4], "")
	if !strings.Contains(prevCSV, string(lastYear)) {
		t.Errorf("CSV за минулий рік не містить купона %s:\n%s", lastYear, prevCSV)
	}
	if strings.Contains(prevCSV, string(thisYear)) {
		t.Errorf("CSV за минулий рік містить цьогорічний купон %s", thisYear)
	}
}

// TestTaxUsesRateOnEventDate — валютний дохід переводиться курсом ТОГО
// ДНЯ, а не сьогоднішнім.
//
// Доти /api/tax брав один поточний курс на всі події. На портфелі, де
// долар купували по 27, а дивляться на нього по 44, це не похибка
// округлення: податок за минулий рік виходив у півтора раза більшим за
// реально сплачений. Історія курсів у базі лежала весь цей час.
func TestTaxUsesRateOnEventDate(t *testing.T) {
	ctx := context.Background()
	srv, st := testServer(t)
	year := time.Now().Year() - 1
	div := domain.Date(fmt.Sprintf("%d-03-10", year))

	// Курс НА ДАТУ ПОДІЇ вдвічі нижчий за сьогоднішній: якщо обробник
	// візьме сьогоднішній, сума буде вдвічі більшою, і сплутати це з
	// округленням неможливо.
	if err := st.SaveRate(ctx, money.USD, 20_0000, div); err != nil {
		t.Fatal(err)
	}
	if err := st.SaveRate(ctx, money.USD, 40_0000, domain.NewDate(time.Now())); err != nil {
		t.Fatal(err)
	}
	if _, err := st.AddFundOp(ctx, domain.FundOp{
		Date: div, Fund: "Inzhur REIT", Kind: domain.FundDividend,
		Amount: 100_00, Tax: 14_00, Currency: money.USD, Broker: "inzhur",
	}); err != nil {
		t.Fatal(err)
	}

	got := getTax(t, srv.URL, fmt.Sprintf("year=%d", year))
	// $100 × 20 = 2000 ₴, а не $100 × 40 = 4000 ₴.
	if got.GrossUAH != 2000 {
		t.Errorf("нараховано %v ₴, очікували 2000 (курс 20 на дату події, а не 40 сьогодні)", got.GrossUAH)
	}
	if got.TaxUAH != 280 {
		t.Errorf("податок %v ₴, очікували 280", got.TaxUAH)
	}
}

// TestTaxReportsFXBasisAndGaps — застосунок КАЖЕ, звідки взявся курс і
// чого йому забракло.
//
// Помісячний бекфіл означає, що подія може відставати від найближчої
// точки на тижні. Мовчати про це означало б видавати оцінку за факт, тож
// картка отримує і правило, і найгірше відставання, і лічильник
// пропущеного — у тій самій формі, що вже вживається в /api/rivals.
func TestTaxReportsFXBasisAndGaps(t *testing.T) {
	ctx := context.Background()
	srv, st := testServer(t)
	year := time.Now().Year() - 1

	// Курс є, але на місяць раніше за подію — саме той випадок, який дає
	// помісячна історія.
	if err := st.SaveRate(ctx, money.USD, 40_0000, domain.Date(fmt.Sprintf("%d-02-01", year))); err != nil {
		t.Fatal(err)
	}
	if _, err := st.AddFundOp(ctx, domain.FundOp{
		Date: domain.Date(fmt.Sprintf("%d-03-03", year)), Fund: "REIT",
		Kind: domain.FundDividend, Amount: 100_00, Tax: 0,
		Currency: money.USD, Broker: "inzhur",
	}); err != nil {
		t.Fatal(err)
	}
	// А цей — узагалі до початку історії курсів: врахувати нема чим.
	if _, err := st.AddFundOp(ctx, domain.FundOp{
		Date: domain.Date(fmt.Sprintf("%d-01-05", year)), Fund: "REIT",
		Kind: domain.FundDividend, Amount: 500_00, Tax: 0,
		Currency: money.EUR, Broker: "inzhur",
	}); err != nil {
		t.Fatal(err)
	}

	resp, body := do(t, "GET", fmt.Sprintf("%s/api/tax?year=%d", srv.URL, year), "")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("%d %s", resp.StatusCode, body)
	}
	var out struct {
		GrossUAH float64 `json:"gross_uah"`
		FXBasis  string  `json:"fx_basis"`
		MaxLag   int     `json:"fx_max_lag_days"`
		Note     string  `json:"note"`
	}
	if err := json.Unmarshal([]byte(body), &out); err != nil {
		t.Fatal(err)
	}
	if out.FXBasis == "" {
		t.Error("картка мовчить про те, за яким курсом рахувала")
	}
	// 30 днів між 01-02 і 03-03 (лютий 28 днів + 2).
	if out.MaxLag < 25 || out.MaxLag > 35 {
		t.Errorf("найгірше відставання %d днів — очікували близько 30", out.MaxLag)
	}
	if !strings.Contains(out.Note, "без курсу") {
		t.Errorf("про подію без курсу не сказано: %q", out.Note)
	}
	// Дохід із курсом усе одно порахований: одна подія без курсу не
	// привід не показати звіт.
	if out.GrossUAH != 4000 {
		t.Errorf("нараховано %v, очікували 4000 (лише подія з курсом)", out.GrossUAH)
	}
}

// TestCSVTaxMatchesTaxEndpoint — сума податку у файлі дорівнює числу на
// картці.
//
// Це головний тест треку. Картка й вивантаження читають ті самі події,
// тим самим вікном і тим самим курсом — і саме тому їхнє розходження має
// падати тестом, а не виявлятись у податковій. Доти CSV податку не
// містив узагалі: у нього не потрапляли ні дивіденди фондів, ні відсотки
// вкладів, тобто ЄДИНЕ, з чого податок реально утримують.
func TestCSVTaxMatchesTaxEndpoint(t *testing.T) {
	ctx := context.Background()
	srv, st := testServer(t)
	year := time.Now().Year() - 1
	seed(t, st)

	// Курси на дві різні дати: якщо котрийсь із маршрутів візьме
	// сьогоднішній замість історичного, суми розійдуться.
	if err := st.SaveRate(ctx, money.USD, 30_0000, domain.Date(fmt.Sprintf("%d-02-01", year))); err != nil {
		t.Fatal(err)
	}
	if err := st.SaveRate(ctx, money.USD, 45_0000, domain.NewDate(time.Now())); err != nil {
		t.Fatal(err)
	}
	// Валютний дивіденд із утриманим податком.
	if _, err := st.AddFundOp(ctx, domain.FundOp{
		Date: domain.Date(fmt.Sprintf("%d-02-14", year)), Fund: "Inzhur REIT",
		Kind: domain.FundDividend, Amount: 200_00, Tax: 28_00,
		Currency: money.USD, Broker: "inzhur",
	}); err != nil {
		t.Fatal(err)
	}
	// Гривневий дивіденд — щоб у сумі були обидві валюти.
	if _, err := st.AddFundOp(ctx, domain.FundOp{
		Date: domain.Date(fmt.Sprintf("%d-05-20", year)), Fund: "Inzhur Земля",
		Kind: domain.FundDividend, Amount: 5_000_00, Tax: 700_00,
		Currency: money.UAH, Broker: "inzhur",
	}); err != nil {
		t.Fatal(err)
	}
	// Вклад: відсотки оподатковуються, і вони теж мусять бути в обох.
	if _, err := st.AddTermDeposit(ctx, domain.Deposit{
		Bank: "ПРУТ", Currency: money.UAH, Principal: 100_000_00, RateBP: 1600,
		OpenDate:     domain.Date(fmt.Sprintf("%d-01-10", year)),
		MaturityDate: domain.Date(fmt.Sprintf("%d-01-10", year+2)),
		Payout:       domain.PayoutMonthly, TaxBP: 1950,
	}); err != nil {
		t.Fatal(err)
	}

	// Продаж сертифікатів з утриманим податком: картка його рахує
	// (прибуток як база), і CSV мусить мати той самий рядок.
	// Окремий гривневий фонд: REIT вище доларовий, і змішувати валюти в
	// одній позиції тест не має права.
	for _, op := range []domain.FundOp{
		{Date: domain.Date(fmt.Sprintf("%d-02-08", year)), Fund: "Inzhur Житній", Kind: domain.FundBuy,
			Qty: 100, Amount: 100_000, Currency: money.UAH, Broker: "inzhur"},
		{Date: domain.Date(fmt.Sprintf("%d-03-10", year)), Fund: "Inzhur Житній", Kind: domain.FundSell,
			Qty: 50, Amount: 60_000, Tax: 2_300, Currency: money.UAH, Broker: "inzhur"},
	} {
		if _, err := st.AddFundOp(ctx, op); err != nil {
			t.Fatal(err)
		}
	}

	q := fmt.Sprintf("year=%d", year)
	card := getTax(t, srv.URL, q)
	resp, csvBody := do(t, "GET", srv.URL+"/api/export/csv?"+q, "")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("csv дав %d", resp.StatusCode)
	}

	// Сума колонки «податок_грн». Рядки «нкд», додані поруч із купонами,
	// сюди нічого не приносять: податку на поверненні власних грошей немає.
	// Їх стереже сусідній TestCSVBondGrossMatchesTaxCard, по «сума_грн».
	var total float64
	// Знімаємо BOM, який обробник пише заради українського Excel. Саме
	// екранованою послідовністю: сам символ у тілі go-файлу компілятор
	// відкидає як illegal byte order mark.
	lines := strings.Split(strings.TrimPrefix(csvBody, "\ufeff"), "\n")
	head := strings.Split(strings.TrimSpace(lines[0]), ";")
	col := -1
	for i, h := range head {
		if h == "податок_грн" {
			col = i
		}
	}
	if col < 0 {
		t.Fatalf("у шапці CSV немає колонки податку: %q", lines[0])
	}
	for _, ln := range lines[1:] {
		ln = strings.TrimSpace(ln)
		if ln == "" || strings.HasPrefix(ln, "#") {
			continue
		}
		f := strings.Split(ln, ";")
		if len(f) <= col {
			continue
		}
		var v float64
		if _, err := fmt.Sscanf(f[col], "%f", &v); err == nil {
			total += v
		}
	}

	if card.TaxUAH == 0 {
		t.Fatalf("картка не показала податку — тест нічого не перевіряє: %+v", card)
	}
	// Копійка допуску: обидва боки округлюють до сотих незалежно.
	if diff := card.TaxUAH - total; diff > 0.01 || diff < -0.01 {
		t.Errorf("податок розійшовся: картка %.2f, CSV %.2f (різниця %.2f)\n%s",
			card.TaxUAH, total, diff, csvBody)
	}
}

// Купони ОВДП звільнені від податку — це закон, а не налаштування, тож
// нуль у рядку «Купони ОВДП» мусить лишатись нулем.
func TestTaxBondCouponsAreExempt(t *testing.T) {
	srv, st := testServer(t)
	seed(t, st)
	got := getTax(t, srv.URL, "")
	for _, l := range got.ByKind {
		if l.Kind == "bond" && l.TaxUAH != 0 {
			t.Errorf("з купонів ОВДП утримано %v — вони звільнені", l.TaxUAH)
		}
	}
}

// seedAccruedBond — папір, куплений УСЕРЕДИНІ купонного періоду, тобто
// нормальний випадок, а не рідкісний: на вторинному ринку інакше майже не
// буває, і саме на ньому картка брехала.
//
// Відтворює живий UA4000239081. У графіку НБУ лише МАЙБУТНІ виплати, тож
// попереднього купона там немає — період відновлюється з кроку сітки
// (couponStart), і початок виходить на coupon−182. Купон 82.20; лот на
// 171-й день періоду дає НКД 77.23, на 174-й — 78.59.
//
// Дати відносні: купон має бути в МИНУЛОМУ, інакше domain.Arrived чесно
// відсіє і його, і відрахування (це перевіряє окремий тест нижче).
func seedAccruedBond(t *testing.T, st *store.Store, isin string, coupon domain.Date) {
	t.Helper()
	next := coupon.AddDays(182)
	maturity := coupon.AddDays(182 * 4)
	secs := []nbu.Security{{
		Bond: domain.Bond{ISIN: isin, Nominal: money.New(100000, money.UAH),
			RateBP: 1644, Maturity: maturity, Descr: "середньострокові"},
		Payments: []domain.Payment{
			{ISIN: isin, PayDate: coupon, Type: domain.PayCoupon, PerBond: money.New(8220, money.UAH)},
			{ISIN: isin, PayDate: next, Type: domain.PayCoupon, PerBond: money.New(8220, money.UAH)},
			{ISIN: isin, PayDate: maturity, Type: domain.PayRedemption, PerBond: money.New(100000, money.UAH)},
		},
	}}
	if err := st.ReplaceDirectory(context.Background(), secs, time.Now()); err != nil {
		t.Fatal(err)
	}
	for _, l := range []struct {
		qty  int64
		back int
	}{{1, 11}, {6, 8}} {
		if _, err := st.AddLot(context.Background(), domain.Lot{
			ISIN: isin, Qty: l.qty, PricePerBond: money.New(108600, money.UAH),
			Fee: money.New(0, money.UAH), BuyDate: coupon.AddDays(-l.back), Channel: "privat24",
		}); err != nil {
			t.Fatal(err)
		}
	}
}

func kinds(got taxJSON) map[string]float64 {
	m := map[string]float64{}
	for _, l := range got.ByKind {
		m[l.Kind] = l.GrossUAH
	}
	return m
}

// Наскрізна регресія: НКД, сплачений при купівлі, не дохід.
//
// Живий випадок, з якого все почалось: 7 паперів UA4000239081, куплених за
// 11 і 8 днів до купона, дали 575,40 грн — а 548,77 з них були поверненням
// накопиченого купона, сплаченого в брудній ціні. Картка показувала всі
// 575,40 як «нараховано».
func TestTaxNetsAccruedPaidOnPurchase(t *testing.T) {
	srv, st := testServer(t)
	coupon := domain.NewDate(time.Now()).AddDays(-8)
	seedAccruedBond(t, st, "UA4000239081", coupon)

	got := getTax(t, srv.URL, "from="+string(coupon.AddDays(-30))+"&to="+string(coupon))
	by := kinds(got)
	if by["bond"] != 575.40 {
		t.Errorf("купон = %.2f, хочемо 575.40", by["bond"])
	}
	if by["bond_accrued"] != -548.77 {
		t.Errorf("НКД = %.2f, хочемо -548.77", by["bond_accrued"])
	}
	if got.GrossUAH != 26.63 {
		t.Errorf("нараховано = %.2f, хочемо 26.63", got.GrossUAH)
	}
	for _, l := range got.ByKind {
		if l.Kind == "bond_accrued" {
			// Нуль податку — бо бази немає взагалі, а не бо ставка нульова.
			// Ставка на поверненні власних грошей безглузда за визначенням.
			if l.TaxUAH != 0 || l.RatePct != 0 {
				t.Errorf("рядок НКД: податок %.2f, ставка %.2f — обидва мали бути нулем", l.TaxUAH, l.RatePct)
			}
		}
	}
}

// Ставка внизу картки рахується з нетто-доходу. Саме вона й брехала
// найгучніше: на бойових даних 1,1% замість 9,3% — податок виглядав
// увосьмеро легшим, ніж він є.
func TestTaxRateUsesNettedTotal(t *testing.T) {
	ctx := context.Background()
	srv, st := testServer(t)
	coupon := domain.NewDate(time.Now()).AddDays(-8)
	seedAccruedBond(t, st, "UA4000239081", coupon)
	if _, err := st.AddFundOp(ctx, domain.FundOp{
		Date: coupon.AddDays(-2), Fund: "Inzhur REIT", Kind: domain.FundDividend,
		Amount: 5987, Tax: 838, Currency: money.UAH, Broker: "inzhur",
	}); err != nil {
		t.Fatal(err)
	}

	got := getTax(t, srv.URL, "from="+string(coupon.AddDays(-30))+"&to="+string(coupon))
	if got.GrossUAH != 86.50 {
		t.Errorf("нараховано = %.2f, хочемо 86.50 (26.63 купона + 59.87 дивіденда)", got.GrossUAH)
	}
	if got.TaxUAH != 8.38 {
		t.Errorf("податок = %.2f, хочемо 8.38", got.TaxUAH)
	}
	// Без віднімання НКД знаменником було б 635,27, і та сама вісімка
	// податку виглядала б як 1,3%. Тут вона 9,69% — тобто справжня.
	if got.RatePct != 9.69 {
		t.Errorf("ставка = %.2f, хочемо 9.69", got.RatePct)
	}
}

// Відрахування належить даті КУПОНА, а не купівлі: вікно, що містить
// купівлю й не містить купона, мусить лишитись порожнім з обох боків.
// Річна межа — окремий випадок цього ж правила (домен: TestAccruedPaidAttributesToCouponDate).
func TestTaxAccruedLandsOnCouponNotPurchase(t *testing.T) {
	srv, st := testServer(t)
	coupon := domain.NewDate(time.Now()).AddDays(-8)
	seedAccruedBond(t, st, "UA4000239081", coupon)

	before := kinds(getTax(t, srv.URL, "from="+string(coupon.AddDays(-30))+"&to="+string(coupon.AddDays(-1))))
	if _, ok := before["bond_accrued"]; ok {
		t.Errorf("НКД потрапив у вікно без купона: %+v", before)
	}
	if _, ok := before["bond"]; ok {
		t.Errorf("купон потрапив у вікно, що його не містить: %+v", before)
	}
	after := kinds(getTax(t, srv.URL, "from="+string(coupon)+"&to="+string(coupon)))
	if after["bond"] == 0 || after["bond_accrued"] == 0 {
		t.Errorf("у вікні з купоном мали бути обидва рядки: %+v", after)
	}
}

// Непозначений майбутній купон не зараховується — і відрахування разом із
// ним. Це та сама пара: якби НКД лишився сам, рядок ОВДП пішов би в мінус
// і картка показала б збиток там, де просто ще нічого не сталось.
func TestTaxAccruedRequiresArrivedCoupon(t *testing.T) {
	srv, st := testServer(t)
	coupon := domain.NewDate(time.Now()).AddDays(30)
	seedAccruedBond(t, st, "UA4000239081", coupon)

	by := kinds(getTax(t, srv.URL, "from="+string(coupon.AddDays(-60))+"&to="+string(coupon.AddDays(60))))
	if _, ok := by["bond"]; ok {
		t.Errorf("майбутній купон зарахували: %+v", by)
	}
	if _, ok := by["bond_accrued"]; ok {
		t.Errorf("НКД без свого купона: %+v", by)
	}
}

// Інваріант із domain.AccruedPaid, перевірений на межі API: НКД не може
// перевищити купон, який його повертає, тож пара рядків у мінус не йде.
func TestTaxBondLineNeverGoesNegative(t *testing.T) {
	srv, st := testServer(t)
	coupon := domain.NewDate(time.Now()).AddDays(-8)
	seedAccruedBond(t, st, "UA4000239081", coupon)

	by := kinds(getTax(t, srv.URL, "from="+string(coupon.AddDays(-30))+"&to="+string(coupon)))
	if by["bond"]+by["bond_accrued"] < 0 {
		t.Errorf("купони мінус НКД = %.2f, а мінусом бути не може", by["bond"]+by["bond_accrued"])
	}
}

// csvColumn — сума колонки по рядках заданих типів, із фільтром по
// коментарю. Дрібний хелпер, але без нього перевірка звірки перетворюється
// на двадцять рядків розбору CSV усередині тесту.
func csvColumn(t *testing.T, body, column string, types map[string]bool, skipNote string) float64 {
	t.Helper()
	lines := strings.Split(strings.TrimPrefix(body, "\ufeff"), "\n")
	head := strings.Split(strings.TrimSpace(lines[0]), ";")
	col, noteCol := -1, -1
	for i, h := range head {
		switch h {
		case column:
			col = i
		case "коментар":
			noteCol = i
		}
	}
	if col < 0 {
		t.Fatalf("колонки %q немає: %v", column, head)
	}
	var total float64
	for _, ln := range lines[1:] {
		f := strings.Split(strings.TrimSpace(ln), ";")
		if len(f) <= col || !types[f[0]] {
			continue
		}
		if skipNote != "" && noteCol >= 0 && len(f) > noteCol && strings.Contains(f[noteCol], skipNote) {
			continue
		}
		var v float64
		if _, err := fmt.Sscanf(f[col], "%f", &v); err != nil {
			t.Fatalf("не розібрали %q у рядку %q", f[col], ln)
		}
		total += v
	}
	return total
}

// Купонна частина файлу мусить сходитись із карткою по НАРАХОВАНОМУ, а не
// лише по податку. Файл — реєстр подій, тож повний купон у ньому
// лишається, а НКД стоїть окремим рядком; сума пари і є те число, яке
// картка показує рядками «Купони ОВДП» та «− НКД».
//
// Сусідній TestCSVTaxMatchesTaxEndpoint цього не ловить: він підсумовує
// колонку «податок_грн», а в обох цих рядків вона нульова.
func TestCSVBondGrossMatchesTaxCard(t *testing.T) {
	srv, st := testServer(t)
	coupon := domain.NewDate(time.Now()).AddDays(-8)
	seedAccruedBond(t, st, "UA4000239081", coupon)

	q := "from=" + string(coupon.AddDays(-30)) + "&to=" + string(coupon)
	card := kinds(getTax(t, srv.URL, q))
	resp, csvBody := do(t, "GET", srv.URL+"/api/export/csv?"+q, "")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("csv дав %d: %s", resp.StatusCode, csvBody)
	}

	got := csvColumn(t, csvBody, "сума_грн",
		map[string]bool{"купон": true, "нкд": true}, "не позначено отриманим")
	want := card["bond"] + card["bond_accrued"]
	if diff := got - want; diff > 0.01 || diff < -0.01 {
		t.Errorf("CSV дає %.2f, картка %.2f:\n%s", got, want, csvBody)
	}
	if want <= 0 {
		t.Fatalf("фікстура мала дати додатний купонний дохід, маємо %.2f", want)
	}
}

// Виплата, яку відмітили раніше за графік, — дохід того року, коли гроші
// прийшли: «Рік» рахує її там, і податок із файлом мусять так само. Навпаки не
// буває: відмічене згодом лишається на дні графіка.
func TestTaxYearIsWhenMoneyArrived(t *testing.T) {
	ctx := context.Background()
	srv, st := testServer(t)
	year := time.Now().Year()
	next := func(md string) domain.Date { return domain.Date(fmt.Sprintf("%d-%s", year, md)) }
	prev := func(md string) domain.Date { return domain.Date(fmt.Sprintf("%d-%s", year-1, md)) }
	mark := func(key string, due, on domain.Date) {
		t.Helper()
		at, err := time.ParseInLocation("2006-01-02 15:04", string(on)+" 12:00", time.Local)
		if err != nil {
			t.Fatal(err)
		}
		if err := st.MarkReceived(ctx, key, due, at); err != nil {
			t.Fatal(err)
		}
	}
	deposit := func(due domain.Date) string {
		t.Helper()
		id, err := st.AddTermDeposit(ctx, domain.Deposit{Bank: "Вигаданий", Currency: money.UAH,
			Principal: 10_000_00, RateBP: 1200, OpenDate: due.AddDays(-365), MaturityDate: due,
			Payout: domain.PayoutEnd, TaxBP: 2300})
		if err != nil {
			t.Fatal(err)
		}
		return domain.Deposit{ID: id}.SyntheticISIN()
	}
	const isin = "UA4000239081"
	early := next("01-06")
	seedAccruedBond(t, st, isin, early)
	mark(isin, early, prev("12-30"))
	mark(deposit(early), early, prev("12-30"))
	late := prev("12-28")
	mark(deposit(late), late, next("01-03"))

	for _, c := range []struct {
		year                  int
		accrued, deposit, tax float64
	}{
		{year - 1, -548.77, 2400, 552},
		// Лишається хіба липневий купон, коли він уже прийшов.
		{year, 0, 0, 0},
	} {
		q := fmt.Sprintf("year=%d", c.year)
		card := getTax(t, srv.URL, q)
		by := kinds(card)
		if by["bond_accrued"] != c.accrued || by["deposit"] != c.deposit || card.TaxUAH != c.tax {
			t.Errorf("податок за %d: НКД %.2f, відсотки %.2f, податок %.2f — чекали %+v",
				c.year, by["bond_accrued"], by["deposit"], card.TaxUAH, c)
		}
		paid := by["bond"] + by["deposit"] - card.TaxUAH
		if got := yearOf(t, srv.URL, fmt.Sprint(c.year)).Money.IncomeUAH.Major(); math.Abs(got-paid) > 0.005 {
			t.Errorf("«Рік» %d: виплат %.2f, а податковий звіт каже %.2f", c.year, got, paid)
		}
		_, csvBody := do(t, "GET", srv.URL+"/api/export/csv?"+q, "")
		if got := csvColumn(t, csvBody, "сума_грн",
			map[string]bool{"купон": true, "нкд": true, "відсотки вкладу": true}, "не позначено отриманим"); math.Abs(got-card.GrossUAH) > 0.005 {
			t.Errorf("CSV за %d: нараховано %.2f, картка %.2f\n%s", c.year, got, card.GrossUAH, csvBody)
		}
	}
}

// Відмічене наперед стоїть у файлі днем, коли гроші прийшли, і за курсом того
// самого дня — не за курсом дня графіка. Невідмічене майбутнє у файл не йде, а
// невідмічене сьогоднішнє йде з приміткою.
func TestTaxEarlyPaymentTakesArrivalDayRate(t *testing.T) {
	ctx := context.Background()
	srv, st := testServer(t)
	now := time.Now()
	today := domain.NewDate(now)
	due, paid := today.AddDays(10), today.AddDays(-1)
	for on, rate := range map[domain.Date]int64{today.AddDays(-40): 40_0000, today.AddDays(5): 50_0000} {
		if err := st.SaveRate(ctx, money.USD, rate, on); err != nil {
			t.Fatal(err)
		}
	}
	const early, open = "UA4000239099", "UA4000239107"
	sec := func(isin string, coupons ...domain.Date) nbu.Security {
		out := nbu.Security{Bond: domain.Bond{ISIN: isin, Nominal: money.New(100000, money.USD),
			RateBP: 1000, Maturity: today.AddDays(400), Descr: "вигадані"}}
		for _, d := range coupons {
			out.Payments = append(out.Payments, domain.Payment{ISIN: isin, PayDate: d, Type: domain.PayCoupon, PerBond: money.New(5000, money.USD)})
		}
		return out
	}
	if err := st.ReplaceDirectory(ctx, []nbu.Security{sec(early, due, due.AddDays(182)), sec(open, today, today.AddDays(182))}, now); err != nil {
		t.Fatal(err)
	}
	for _, isin := range []string{early, open} {
		if _, err := st.AddLot(ctx, domain.Lot{ISIN: isin, Qty: 2, PricePerBond: money.New(101000, money.USD),
			Fee: money.New(0, money.USD), BuyDate: today.AddDays(-30), Channel: "Вигаданий"}); err != nil {
			t.Fatal(err)
		}
	}
	dep, err := st.AddTermDeposit(ctx, domain.Deposit{Bank: "Вигаданий", Currency: money.USD, Principal: 10_000_00,
		RateBP: 1200, OpenDate: due.AddDays(-365), MaturityDate: due, Payout: domain.PayoutEnd, TaxBP: 2300})
	if err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{early, domain.Deposit{ID: dep}.SyntheticISIN()} {
		if err := st.MarkReceived(ctx, key, due, now.AddDate(0, 0, -1)); err != nil {
			t.Fatal(err)
		}
	}

	q := fmt.Sprintf("from=%s&to=%s", today.AddDays(-60), today.AddDays(300))
	card := getTax(t, srv.URL, q)
	by := kinds(card)
	// 100 $ купона, 1200 $ відсотків і 276 $ податку — по 40, а не по 50.
	if by["bond"] != 4000 || by["deposit"] != 48000 || card.TaxUAH != 11040 {
		t.Errorf("купон %.2f, відсотки %.2f, податок %.2f — чекали 4000, 48000 і 11040", by["bond"], by["deposit"], card.TaxUAH)
	}
	_, csvBody := do(t, "GET", srv.URL+"/api/export/csv?"+q, "")
	r := csv.NewReader(strings.NewReader(strings.TrimPrefix(csvBody, "\ufeff")))
	r.Comma = ';'
	rows, err := r.ReadAll()
	if err != nil {
		t.Fatal(err)
	}
	var gross, tax float64
	var waiting int
	for _, row := range rows[1:] {
		uah, err1 := strconv.ParseFloat(row[8], 64)
		kept, err2 := strconv.ParseFloat(row[9], 64)
		if err := errors.Join(err1, err2); err != nil {
			t.Fatal(err)
		}
		switch {
		case row[1] == string(paid) && row[7] == "40.0000":
			gross, tax = gross+uah, tax+kept
		// Купон іншого паперу разом зі своїм накопиченим.
		case row[1] == string(today) && strings.Contains(row[10], "не позначено отриманим"):
			waiting++
		default:
			t.Errorf("зайвий рядок у файлі: %v", row)
		}
	}
	if math.Abs(gross-card.GrossUAH) > 0.005 || tax != card.TaxUAH || waiting != 2 {
		t.Errorf("файл: нараховано %.2f, податок %.2f, чекає %d — на картці %.2f і %.2f", gross, tax, waiting, card.GrossUAH, card.TaxUAH)
	}
}

// setFundRef доводить щойно створений операцією фонд до потрібного вигляду:
// сам по собі він заводиться порожнім, а покриттю потрібні день виплати й
// вид. Через RenameFund, бо іншого шляху правити довідник у сховищі немає.
func setFundRef(t *testing.T, st *store.Store, name string, payoutDay int64, kind string) {
	t.Helper()
	ctx := context.Background()
	funds, err := st.ListFunds(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range funds {
		if f.Name != name {
			continue
		}
		f.PayoutDay = payoutDay
		f.Kind = kind
		if err := st.RenameFund(ctx, f.ID, f); err != nil {
			t.Fatal(err)
		}
		return
	}
	t.Fatalf("фонду %q немає в довіднику", name)
}

// Картка мусить називати межу власного знання.
//
// Купони приходять із довідника НБУ самі, дивіденди — лише з виписки. Тому
// картка може бачити рік рівно двома місяцями й показати їх як рік. На
// бойовій базі так і було: журнал фондів починався з 04.06.2026, за 2026-й
// стояло 59,87 грн, а 2023-2025 були порожні — не «даних немає», а просто
// порожні.
func TestTaxNoteDeclaresFundCoverage(t *testing.T) {
	ctx := context.Background()
	srv, st := testServer(t)
	today := domain.NewDate(time.Now())
	earliest := today.AddDays(-60)
	if _, err := st.AddFundOp(ctx, domain.FundOp{
		Date: earliest, Fund: "Inzhur REIT", Kind: domain.FundBuy,
		Qty: 100, Amount: 100_000, Currency: money.UAH, Broker: "inzhur",
	}); err != nil {
		t.Fatal(err)
	}

	// Вікно ПОЧИНАЄТЬСЯ раніше за журнал: часткове покриття.
	partial := getTax(t, srv.URL, "from="+string(today.AddDays(-400))+"&to="+string(today))
	if !strings.Contains(partial.Note, "по фондах дані з") {
		t.Errorf("картка змовчала про межу даних: %q", partial.Note)
	}
	if !strings.Contains(partial.Note, engine.HumanDate(earliest)) {
		t.Errorf("у примітці немає дати початку журналу %s: %q", engine.HumanDate(earliest), partial.Note)
	}

	// Вікно ЦІЛКОМ раніше за журнал: інше твердження, не те саме.
	before := getTax(t, srv.URL, "from="+string(today.AddDays(-400))+"&to="+string(today.AddDays(-300)))
	if !strings.Contains(before.Note, "записів немає") {
		t.Errorf("порожня картка мала пояснити свою порожнечу: %q", before.Note)
	}

	// Вікно ВСЕРЕДИНІ журналу: скаржитись нема на що.
	inside := getTax(t, srv.URL, "from="+string(today.AddDays(-30))+"&to="+string(today))
	if strings.Contains(inside.Note, "по фондах") {
		t.Errorf("примітка на порожньому місці: %q", inside.Note)
	}
}

// Дірка всередині покриття: позиція є, день виплати минув, а запису немає.
// Користувач каже «мені платять щомісяця» — і картка мусить уміти сказати,
// за який саме місяць вона виплати не бачила.
func TestTaxReportsMissingDividendMonths(t *testing.T) {
	ctx := context.Background()
	srv, st := testServer(t)
	today := domain.NewDate(time.Now())
	from := today.AddDays(-100)

	add := func(fund string, kind domain.FundOpKind, d domain.Date, amount, tax int64) {
		t.Helper()
		if _, err := st.AddFundOp(ctx, domain.FundOp{
			Date: d, Fund: fund, Kind: kind, Qty: 100, Amount: amount, Tax: tax,
			Currency: money.UAH, Broker: "inzhur",
		}); err != nil {
			t.Fatal(err)
		}
	}
	add("Inzhur REIT", domain.FundBuy, from, 100_000, 0)
	add("Inzhur MilTech", domain.FundBuy, from, 500_000, 0)
	setFundRef(t, st, "Inzhur REIT", 10, store.FundDistributing)
	// День виплати накопичувальному теж проставлений НАВМИСНО: він мусить
	// випасти зі списку через ВИД фонду, а не через порожнє поле.
	setFundRef(t, st, "Inzhur MilTech", 10, store.FundAccumulating)

	// Один місяць виписки заведено — саме він і не має потрапити в дірки.
	paidMonth := string(today.AddDays(-40))[:7]
	add("Inzhur REIT", domain.FundDividend, domain.Date(paidMonth+"-10"), 5_987, 838)

	var got struct {
		FundGaps []struct {
			Fund   string   `json:"fund"`
			Months []string `json:"months"`
		} `json:"fund_gaps"`
	}
	_, body := do(t, "GET", srv.URL+"/api/tax?from="+string(from)+"&to="+string(today), "")
	if err := json.Unmarshal([]byte(body), &got); err != nil {
		t.Fatalf("розбір: %v (%s)", err, body)
	}
	if len(got.FundGaps) != 1 {
		t.Fatalf("очікували дірки рівно по одному фонду, маємо %+v", got.FundGaps)
	}
	g := got.FundGaps[0]
	if g.Fund != "Inzhur REIT" {
		t.Errorf("фонд = %q, а накопичувальний сюди не мав потрапити", g.Fund)
	}
	if len(g.Months) == 0 {
		t.Fatal("за сто днів щомісячних виплат мала бути хоч одна дірка")
	}
	for _, m := range g.Months {
		if m == paidMonth {
			t.Errorf("місяць %s заведено, а він у дірках: %v", paidMonth, g.Months)
		}
	}
}

// seedFundSale — купівлі й один ЧАСТКОВИЙ продаж: саме там, де конвенція
// собівартості вирішує все. 100 сертифікатів по 10.00, продано 50 за
// 600.00, утримано 23.00 — тобто рівно 23% від прибутку в 100.00.
func seedFundSale(t *testing.T, st *store.Store, day domain.Date) {
	t.Helper()
	ctx := context.Background()
	for _, op := range []domain.FundOp{
		{Date: day.AddDays(-30), Fund: "Inzhur REIT", Kind: domain.FundBuy,
			Qty: 100, Amount: 100_000, Currency: money.UAH, Broker: "inzhur"},
		{Date: day, Fund: "Inzhur REIT", Kind: domain.FundSell,
			Qty: 50, Amount: 60_000, Tax: 2_300, Currency: money.UAH, Broker: "inzhur"},
	} {
		if _, err := st.AddFundOp(ctx, op); err != nil {
			t.Fatal(err)
		}
	}
}

// Податок із продажу сертифікатів більше не невидимий.
//
// Доти картка бачила лише дивіденди, і 41,77 грн, утримані з продажу
// 05.11.2025, не потрапляли нікуди. База — ПРИБУТОК, і саме тому ставка
// виходить статутними 23%, а не часткою від виручки.
func TestTaxCountsFundSaleGain(t *testing.T) {
	srv, st := testServer(t)
	day := domain.NewDate(time.Now()).AddDays(-10)
	seedFundSale(t, st, day)

	got := getTax(t, srv.URL, "from="+string(day.AddDays(-60))+"&to="+string(day))
	var line struct {
		gross, tax, rate float64
		found            bool
	}
	for _, l := range got.ByKind {
		if l.Kind == "fund_sale" {
			line.gross, line.tax, line.rate, line.found = l.GrossUAH, l.TaxUAH, l.RatePct, true
		}
	}
	if !line.found {
		t.Fatalf("рядка продажу немає: %+v", got.ByKind)
	}
	if line.gross != 100 {
		t.Errorf("база = %.2f, хочемо 100.00 (прибуток, не виручка 600.00)", line.gross)
	}
	if line.tax != 23 {
		t.Errorf("податок = %.2f, хочемо 23.00", line.tax)
	}
	if line.rate != 23 {
		t.Errorf("ставка = %.2f%%, хочемо 23", line.rate)
	}
}

// Виручка в «Нараховано» сказала б, що ви заробили шістсот гривень.
func TestTaxFundSaleUsesGainNotProceeds(t *testing.T) {
	srv, st := testServer(t)
	day := domain.NewDate(time.Now()).AddDays(-10)
	seedFundSale(t, st, day)

	got := getTax(t, srv.URL, "from="+string(day.AddDays(-60))+"&to="+string(day))
	if got.GrossUAH != 100 {
		t.Errorf("нараховано = %.2f, хочемо 100.00", got.GrossUAH)
	}
}

// Конвертація між фондами не є продажем: вихід із інструмента не
// відбувся, і податку з неї не тримали. Без цього вересень 2025-го дав би
// 291,60 грн вигаданого доходу.
func TestTaxIgnoresConvertedFundLegs(t *testing.T) {
	ctx := context.Background()
	srv, st := testServer(t)
	day := domain.NewDate(time.Now()).AddDays(-10)

	buy, err := st.AddFundOp(ctx, domain.FundOp{Date: day.AddDays(-30), Fund: "Inzhur Житній",
		Kind: domain.FundBuy, Qty: 7, Amount: 704_850, Currency: money.UAH, Broker: "inzhur"})
	if err != nil {
		t.Fatal(err)
	}
	_ = buy
	out, err := st.AddFundOp(ctx, domain.FundOp{Date: day, Fund: "Inzhur Житній",
		Kind: domain.FundSell, Qty: 7, Amount: 715_230, Currency: money.UAH, Broker: "inzhur"})
	if err != nil {
		t.Fatal(err)
	}
	in, err := st.AddFundOp(ctx, domain.FundOp{Date: day, Fund: "Inzhur REIT",
		Kind: domain.FundBuy, Qty: 716, Amount: 716_000, Currency: money.UAH, Broker: "inzhur"})
	if err != nil {
		t.Fatal(err)
	}
	if err := st.LinkFundOps(ctx, out, in); err != nil {
		t.Fatal(err)
	}

	got := getTax(t, srv.URL, "from="+string(day.AddDays(-60))+"&to="+string(day))
	for _, l := range got.ByKind {
		if l.Kind == "fund_sale" {
			t.Errorf("конвертація стала продажем: %+v", l)
		}
	}
	if got.GrossUAH != 0 {
		t.Errorf("нараховано = %.2f, а переказ доходу не дає", got.GrossUAH)
	}
}

// Криві дати в запиті — 400, а не паніка чи не те вікно.
//
// Вікно порівнюється рядками, тож «2026-1-5» мовчки давало не той період.
// Виписки руху рахунку (/api/cashflow), яку коротке ?to= роняло на зрізі
// [:8], більше немає — рахунки прибрано ревізією 2026-10-03.
func TestReportsRejectMalformedDates(t *testing.T) {
	srv, _ := testServer(t)
	for _, u := range []string{
		"/api/tax?from=2026-1-5&to=2026-12-31",
		"/api/tax?from=2026-01-01&to=31.12.2026",
	} {
		if resp, body := do(t, "GET", srv.URL+u, ""); resp.StatusCode != http.StatusBadRequest {
			t.Errorf("%s: %d %s, чекали 400", u, resp.StatusCode, body)
		}
	}
}
