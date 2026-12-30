package api

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	money "github.com/Rhymond/go-money"

	"github.com/ODDsama/oddinvest/internal/domain"
	"github.com/ODDsama/oddinvest/internal/nbu"
	"github.com/ODDsama/oddinvest/internal/store"
)

// reinvestFund — заводить один накопичувальний фонд, дає довіднику
// правити його через mutate й повертає поради виду «fund».
func reinvestFund(t *testing.T, mutate func(*store.Fund)) []struct {
	Kind       string  `json:"kind"`
	Label      string  `json:"label"`
	Reason     string  `json:"reason"`
	NominalPct float64 `json:"nominal_pct"`
	YieldBasis string  `json:"yield_basis"`
} {
	t.Helper()
	ctx := context.Background()
	srv, st := testServer(t)
	seed(t, st)
	if _, err := st.AddFundOp(ctx, domain.FundOp{
		Date: domain.NewDate(time.Now().AddDate(0, 0, -30)), Fund: "MilTech",
		Kind: domain.FundBuy, Qty: 5, Amount: 500_000, Currency: money.UAH, Broker: "inzhur",
	}); err != nil {
		t.Fatal(err)
	}
	funds, err := st.ListFunds(ctx)
	if err != nil || len(funds) != 1 {
		t.Fatalf("очікували один фонд: %v %d", err, len(funds))
	}
	f := funds[0]
	f.ExpectedYieldBP, f.ExpectedYieldCur = 2500, money.UAH
	f.Kind, f.CloseDate = store.FundAccumulating, string(domain.NewDate(time.Now()).AddDays(940))
	mutate(&f)
	if err := st.RenameFund(ctx, f.ID, f); err != nil {
		t.Fatal(err)
	}

	resp, body := do(t, "GET", srv.URL+"/api/reinvest", "")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET дав %d: %s", resp.StatusCode, body)
	}
	var all []struct {
		Kind       string  `json:"kind"`
		Label      string  `json:"label"`
		Reason     string  `json:"reason"`
		NominalPct float64 `json:"nominal_pct"`
		YieldBasis string  `json:"yield_basis"`
	}
	if err := json.Unmarshal([]byte(body), &all); err != nil {
		t.Fatalf("розбір: %v (%s)", err, body)
	}
	out := all[:0]
	for _, s := range all {
		if s.Kind == "fund" {
			out = append(out, s)
		}
	}
	return out
}

// TestReinvestSkipsFundAfterBuyUntil — фонд із закритим вікном залучення
// не потрапляє в поради, а рядок про строк не бреше.
//
// Inzhur MilTech приймає гроші до 31.12.2026 і після цього не приймає
// нікого. Порада купити його в 2027-му — це порада зробити неможливе, і
// вона гірша за відсутність поради.
func TestReinvestSkipsFundAfterBuyUntil(t *testing.T) {
	open := reinvestFund(t, func(f *store.Fund) { f.BuyUntil = "2099-12-31" })
	if len(open) != 1 {
		t.Fatalf("фонд із відкритим вікном мав потрапити в поради, маємо %d", len(open))
	}
	// Рядок про строк мусить бути правдивим: фонд із датою закриття не
	// «безстроковий». Саме це речення й було неправдою на екрані.
	if strings.Contains(open[0].Reason, "без строку й погашення") {
		t.Errorf("порада про строковий фонд каже «без строку й погашення»: %s", open[0].Reason)
	}
	if !strings.Contains(open[0].Reason, "закривається "+string(domain.NewDate(time.Now()).AddDays(940))) {
		t.Errorf("порада мовчить про дату закриття: %s", open[0].Reason)
	}
	if !strings.Contains(open[0].Reason, "2099-12-31") {
		t.Errorf("порада мовчить про останню дату купівлі: %s", open[0].Reason)
	}

	closed := reinvestFund(t, func(f *store.Fund) { f.BuyUntil = "2020-01-01" })
	if len(closed) != 0 {
		t.Errorf("фонд із закритим вікном лишився в порадах: %+v", closed)
	}

	// Закритий фонд — так само, хоч вікно купівлі й не вказане.
	gone := reinvestFund(t, func(f *store.Fund) { f.CloseDate = string(domain.NewDate(time.Now())) })
	if len(gone) != 0 {
		t.Errorf("закритий фонд лишився в порадах: %+v", gone)
	}
}

// TestReinvestComparesFundNetOfTax — обіцянка фонду йде в порівняння
// після податку, як і ставка вкладу поруч.
//
// Купон ОВДП від податку звільнений, ставка вкладу в цьому ж списку вже
// нетто («ставка вкладу після податку»), а обіцянка фонду йшла брутто —
// і в спільній таблиці фонд систематично виглядав кращим, ніж він є.
func TestReinvestComparesFundNetOfTax(t *testing.T) {
	gross := reinvestFund(t, func(f *store.Fund) { f.BuyUntil = "2099-12-31" })
	net := reinvestFund(t, func(f *store.Fund) {
		f.BuyUntil, f.IncomeTaxBP = "2099-12-31", 1400
	})
	if len(gross) != 1 || len(net) != 1 {
		t.Fatalf("очікували по одній пораді: %d / %d", len(gross), len(net))
	}
	if gross[0].NominalPct != 25 {
		t.Fatalf("без податку мало лишитись 25, маємо %v", gross[0].NominalPct)
	}
	if net[0].NominalPct >= gross[0].NominalPct {
		t.Errorf("з податком 14%% ставка %v не нижча за брутто %v",
			net[0].NominalPct, gross[0].NominalPct)
	}
	// Основа каже вголос, що число вже після податку — інакше поруч із
	// «до погашення» воно читалось би як така сама брутто-величина.
	if !strings.Contains(net[0].YieldBasis, "після податку") {
		t.Errorf("основа %q мовчить про податок", net[0].YieldBasis)
	}
}

// Довідник НБУ тримає майже дві сотні паперів і показує їх однаково
// купованими. Насправді на аукціонах за рік буває три десятки: решту
// взяти можна хіба на вторинному ринку й за ціною, якої застосунок не
// знає, — а ціна в рядку поради рахується саме за номіналом, тобто за
// первинним розміщенням.
//
// Несвіжий папір тут НАВМИСНО вигідніший за свіжий (16.55% проти 14%):
// без опускання він стояв би зверху, тож тест стереже саме його.
func TestReinvestDemotesPapersNotPlacedInAYear(t *testing.T) {
	ctx := context.Background()
	srv, st := testServer(t)
	const fresh, stale = "UA4000239016", "UA4000227748"
	redeem := domain.NewDate(time.Now()).AddDays(580)
	bond := func(isin string, rateBP int64, coupon int64) nbu.Security {
		return nbu.Security{
			Bond: domain.Bond{ISIN: isin, Nominal: money.New(100000, money.UAH),
				RateBP: rateBP, Maturity: redeem},
			Payments: []domain.Payment{
				{ISIN: isin, PayDate: redeem, Type: domain.PayCoupon, PerBond: money.New(coupon, money.UAH)},
				{ISIN: isin, PayDate: redeem, Type: domain.PayRedemption, PerBond: money.New(100000, money.UAH)},
			},
		}
	}
	if err := st.ReplaceDirectory(ctx, []nbu.Security{
		bond(fresh, 1400, 8000), bond(stale, 1655, 12000),
	}, time.Now()); err != nil {
		t.Fatal(err)
	}
	if err := st.SaveRate(ctx, "USD", 441234, "2026-07-15"); err != nil {
		t.Fatal(err)
	}
	// Один розміщували вчора, другий — два роки тому.
	now := time.Now()
	if err := st.SaveAuctions(ctx, []nbu.Auction{
		{Date: domain.NewDate(now.AddDate(0, 0, -1)), ISIN: fresh, Num: "91",
			Currency: money.UAH, Bucket: "1.5y", IncomeBP: 1519, DaysToRepay: 580},
		{Date: domain.NewDate(now.AddDate(-2, 0, 0)), ISIN: stale, Num: "12",
			Currency: money.UAH, Bucket: "3y", IncomeBP: 1655, DaysToRepay: 1100},
	}); err != nil {
		t.Fatal(err)
	}

	_, body := do(t, "GET", srv.URL+"/api/reinvest", "")
	var got []struct {
		Kind           string  `json:"kind"`
		ISIN           string  `json:"isin"`
		Reason         string  `json:"reason"`
		LastAuction    string  `json:"last_auction"`
		LastAuctionPct float64 `json:"last_auction_pct"`
	}
	if err := json.Unmarshal([]byte(body), &got); err != nil {
		t.Fatalf("%v: %s", err, body)
	}
	var bonds []int
	for i, g := range got {
		if g.Kind == "bond" {
			bonds = append(bonds, i)
		}
	}
	if len(bonds) != 2 {
		t.Fatalf("очікували дві облігації, маємо %d: %s", len(bonds), body)
	}
	first, second := got[bonds[0]], got[bonds[1]]
	if first.ISIN != fresh {
		t.Errorf("зверху мав бути свіжо розміщений %s, маємо %s (%s)", fresh, first.ISIN, body)
	}
	if second.ISIN != stale {
		t.Errorf("несвіжий %s мав опуститись, маємо %s", stale, second.ISIN)
	}
	// Свіжий каже, коли й під скільки; несвіжий — що його там не було.
	if first.LastAuction == "" || first.LastAuctionPct != 15.19 {
		t.Errorf("свіжий рядок мовчить про розміщення: %+v", first)
	}
	// Свіже розміщення попереджати нема про що: сам факт їде полями, а
	// проза лишається чистою.
	if strings.Contains(first.Reason, "вторинний ринок") {
		t.Errorf("свіжий рядок не мав попереджати: %q", first.Reason)
	}
	// Несвіжий, але ВІДОМИЙ папір каже саме «відтоді»: сказати про нього
	// «не розміщувався» було б неправдою — він існує, застаріла лише ціна,
	// і дата з рівнем поруч це показують.
	if !strings.Contains(second.Reason, "відтоді лише вторинний ринок") {
		t.Errorf("причина несвіжого: %q", second.Reason)
	}
	if second.LastAuction == "" || second.LastAuctionPct != 16.55 {
		t.Errorf("несвіжий рядок мав зберегти дату й рівень: %+v", second)
	}
	// Нічого не сховано: обидва лишаються в переліку.
	if len(bonds) != 2 {
		t.Error("порада зникла — ліміти й несвіжість опускають, а не ховають")
	}
}

// Поки історії аукціонів немає (свіжа інсталяція, бекфіл ще в фоні),
// про них не сказано ні слова. Написати «не розміщувався» там, де ми
// просто не дивились, означало б видати незнання за факт.
func TestReinvestSilentWithoutAuctionHistory(t *testing.T) {
	srv, st := testServer(t)
	seed(t, st)
	_, body := do(t, "GET", srv.URL+"/api/reinvest", "")
	for _, word := range []string{"вторинний ринок", "останнє розміщення", "last_auction"} {
		if strings.Contains(body, word) {
			t.Errorf("без історії аукціонів згадки про них бути не мало (%q): %s", word, body)
		}
	}
}

// Без названої валютної цілі валютного виміру НЕ ІСНУЄ.
//
// Доти target["UAH"] рахувався як 100 − USD − EUR беззастережно, тобто при
// жодній заданій цілі дорівнював 100, і кожен гривневий рядок ніс причину
// «добирає UAH (…% → ціль 100%)». Це не косметична неправда: def входив у
// planScore, тож застосунок ще й РАНЖУВАВ за ціллю, якої ніхто не ставив.
// Ребаланс поруч валютного рядка без цілі не малює взагалі — цей тест
// зводить помічника з ним.
//
// Долар у портфелі обовʼязковий: без нього cur["UAH"] дорівнює 100, стара
// формула теж дала б нуль, і тест пройшов би на зламаному коді.
func TestReinvestInventsNoCurrencyTargetWithoutPolicy(t *testing.T) {
	srv, st := testServer(t)
	seed(t, st)
	// $500 у матраці — справжня доларова експозиція (готівка брокера нею не
	// є, див. Capital.ExposureUAH), тож usd_share_pct стає ненульовим.
	if resp, b := do(t, "POST", srv.URL+"/api/reserve",
		`{"date":"2026-07-20","amount":"500.00","currency":"USD","place":"готівка"}`); resp.StatusCode != http.StatusCreated {
		t.Fatalf("резерв: %d %s", resp.StatusCode, b)
	}
	var sum struct {
		USDSharePct float64 `json:"usd_share_pct"`
	}
	_, body := do(t, "GET", srv.URL+"/api/summary", "")
	if err := json.Unmarshal([]byte(body), &sum); err != nil {
		t.Fatalf("summary: %v: %s", err, body)
	}
	if sum.USDSharePct <= 0 {
		t.Fatalf("доларової частки немає (%.2f) — тест перевіряв би порожнечу", sum.USDSharePct)
	}

	// Валютних цілей НЕ ставимо. Ранжування лишаємо дефолтним ("plan"), бо
	// саме воно й спиралось на вигадане число.
	_, body = do(t, "GET", srv.URL+"/api/reinvest", "")
	for _, word := range []string{"добирає UAH", "добирає USD", "добирає EUR", "→ ціль"} {
		if strings.Contains(body, word) {
			t.Errorf("валютної цілі ніхто не ставив, а помічник її називає (%q): %s", word, body)
		}
	}
}

// Названа ціль — навіть одна з двох — лишається чинною, і гривня добирає
// залишок від НАЗВАНИХ часток, а не від вигаданих.
func TestReinvestKeepsCurrencyTargetWhenOneIsSet(t *testing.T) {
	srv, st := testServer(t)
	seed(t, st)
	// Долара мусить бути БІЛЬШЕ за ціль, інакше гривні до її власної цілі не
	// бракує й клауза не спрацює взагалі: $10 000 × 44.1234 = 441 234 ₴ проти
	// 500 000 ₴ гривневих, тобто доларова частка ≈47% при цілі 40%.
	if resp, b := do(t, "POST", srv.URL+"/api/reserve",
		`{"date":"2026-07-20","amount":"10000.00","currency":"USD","place":"готівка"}`); resp.StatusCode != http.StatusCreated {
		t.Fatalf("резерв: %d %s", resp.StatusCode, b)
	}
	if resp, b := do(t, "PUT", srv.URL+"/api/settings",
		`{"usd_target_share_pct":"40"}`); resp.StatusCode != http.StatusNoContent {
		t.Fatalf("налаштування: %d %s", resp.StatusCode, b)
	}
	_, body := do(t, "GET", srv.URL+"/api/reinvest", "")
	// 100 − 40 = 60, а не 100: EUR не названий, тож у залишок не входить.
	if !strings.Contains(body, "ціль 60%") {
		t.Errorf("гривнева ціль мала вийти 60%% (100 − 40), маємо: %s", body)
	}
	if strings.Contains(body, "ціль 100%") {
		t.Errorf("гривнева ціль лишилась вигаданою сотнею: %s", body)
	}
	// Про EUR не сказано нічого: неназвана валюта лишається нулем.
	if strings.Contains(body, "добирає EUR") {
		t.Errorf("EUR не називали, а помічник по ньому радить: %s", body)
	}
}

// TestReinvestCarriesNoDeadFields — у рядку немає нічого, чого не читає
// жоден екран.
//
// Тест негативний навмисно, бо обидва поля видалили не за помилковість, а
// за невживаність, і саме таке легко повертається «на всяк випадок»:
//
//   - duration_now/duration_after рахувались на КОЖНОГО кандидата (Duration
//     плюс перевід у гривню, при вибірці в п'ять тисяч паперів довідника) і
//     не читались ніде — ані у вебі, ані в інтеграції;
//   - rate_pct у ОБЛІГАЦІЇ — те саме: UI малює це поле лише під
//     kind == "deposit", а купонна ставка незіставна між валютами.
//
// Для вкладу rate_pct лишається і мусить бути на місці: це його договірна
// ставка, і саме її там показують.
func TestReinvestCarriesNoDeadFields(t *testing.T) {
	srv, st := testServer(t)
	seed(t, st)
	// Щоб у переліку був і вклад: без ставки й суми відкриття його немає.
	if resp, b := do(t, "PUT", srv.URL+"/api/settings",
		`{"deposit_rate_uah_pct":"15","deposit_min_uah":"10000"}`); resp.StatusCode != http.StatusNoContent {
		t.Fatalf("налаштування вкладу: %d %s", resp.StatusCode, b)
	}

	_, body := do(t, "GET", srv.URL+"/api/reinvest", "")
	for _, dead := range []string{"duration_now", "duration_after"} {
		if strings.Contains(body, dead) {
			t.Errorf("мертве поле %q повернулось у відповідь: %s", dead, body)
		}
	}

	var got []struct {
		Kind    string `json:"kind"`
		RatePct string `json:"rate_pct"`
	}
	if err := json.Unmarshal([]byte(body), &got); err != nil {
		t.Fatalf("розбір: %v (%s)", err, body)
	}
	var bonds, deposits int
	for _, g := range got {
		switch g.Kind {
		case "bond":
			bonds++
			if g.RatePct != "" {
				t.Errorf("в облігації лишилась купонна ставка %q — її не показує жоден екран", g.RatePct)
			}
		case "deposit":
			deposits++
			if g.RatePct == "" {
				t.Error("у вкладу зникла договірна ставка — саме її UI і малює")
			}
		}
	}
	if bonds == 0 || deposits == 0 {
		t.Fatalf("тест нічого не перевірив: облігацій %d, вкладів %d (%s)", bonds, deposits, body)
	}
}

// TestDepositRankedByTransitNotKindTarget — вклад пояснюється чергою до
// наступного паперу, а не власною ціллю.
//
// Доти вклад діставав ОБИДВА дефіцити — валютний і видовий — за одну й ту
// саму роботу, і ціль за вкладами піднімала його тим вище, чим менше їх
// було. Тепер той самий факт працює в протилежний бік: доки на папір не
// зібрано, рядок каже, скільки бракує; щойно зібрано — опускається.
//
// Обидва стани на ОДНОМУ наборі даних, бо різниця між ними — рівно розмір
// вкладу, і перевіряти їх окремими фікстурами означало б дозволити їм
// розійтись.
func TestDepositRankedByTransitNotKindTarget(t *testing.T) {
	srv, st := testServer(t)
	seed(t, st)
	ctx := context.Background()
	// Капітал потрібен справжній: транзит — це залишок ЦІЛЬОВОЇ СУМИ після
	// цілих паперів, і на порожньому портфелі він чесно нульовий. Гривневий
	// фонд, а не поповнення рахунку (рахунків немає з ревізії 2026-10-03):
	// доларовий дефіцит лишається цілим.
	fundOp(t, st, domain.NewDate(time.Now()).AddDays(-30), domain.FundBuy, 500_000_00)
	// Валютна ціль є, ціль за вкладами не задана — саме той стан, який
	// тепер ставлять сім наборів із восьми.
	if resp, b := do(t, "PUT", srv.URL+"/api/settings",
		`{"usd_target_share_pct":"40","target_bonds_pct":"90",`+
			`"deposit_rate_usd_pct":"3","deposit_min_usd":"100"}`); resp.StatusCode != http.StatusNoContent {
		t.Fatalf("налаштування: %d %s", resp.StatusCode, b)
	}

	usdDeposit := func() (reason string, ok bool) {
		_, body := do(t, "GET", srv.URL+"/api/reinvest", "")
		var got []struct {
			Kind     string `json:"kind"`
			Currency string `json:"currency"`
			Reason   string `json:"reason"`
		}
		if err := json.Unmarshal([]byte(body), &got); err != nil {
			t.Fatalf("розбір: %v (%s)", err, body)
		}
		for _, g := range got {
			if g.Kind == "deposit" && g.Currency == money.USD {
				return g.Reason, true
			}
		}
		return "", false
	}

	// Черга триває: доларових вкладів немає, до паперу бракує всього.
	reason, ok := usdDeposit()
	if !ok {
		t.Fatal("доларового вкладу немає в переліку — тест нічого не перевіряє")
	}
	if !strings.Contains(reason, "до наступного паперу") {
		t.Errorf("причина %q не називає, скільки бракує до паперу", reason)
	}
	if strings.Contains(reason, "в.п. до цілі") {
		t.Errorf("причина %q досі пояснює вклад ЦІЛЛЮ за вкладами, якої більше немає", reason)
	}

	// Тепер у доларових вкладах свідомо БІЛЬШЕ, ніж треба на наступний
	// папір. Той самий рядок мусить перестати вдавати, що він про папір.
	today := domain.NewDate(time.Now())
	if _, err := st.AddTermDeposit(ctx, domain.Deposit{
		Bank: "nord", Currency: money.USD, Principal: 500_000_00,
		RateBP: 300, OpenDate: today, MaturityDate: today.AddMonths(12),
		Payout: domain.PayoutEnd, TaxBP: 1950,
	}); err != nil {
		t.Fatal(err)
	}
	reason, ok = usdDeposit()
	if !ok {
		t.Fatal("доларовий вклад зник із переліку — понад транзит його треба ОПУСКАТИ, а не ховати")
	}
	if !strings.Contains(reason, "понад транзит") {
		t.Errorf("причина %q не каже, що черга вже відстояна", reason)
	}
}

// TestReserveDepositLeavesThePortfolio — вклад, позначений подушкою,
// виходить із портфеля цілком і одразу з трьох місць.
//
// Три наслідки одного прапорця, і кожен окремо тихий. Він перестає бути
// вкладом у складі портфеля (тобто виходить зі знаменника видів, де в
// подушки своя абсолютна ціль), перестає бути кандидатом реінвесту
// (аргумент у шапці handlers_reserve.go: помічник радив би папір за
// аварійні гроші) і перестає рахуватись чергою до валютного паперу —
// резервний долар у тій черзі не стоїть.
func TestReserveDepositLeavesThePortfolio(t *testing.T) {
	srv, st := testServer(t)
	seed(t, st)
	ctx := context.Background()
	if resp, b := do(t, "PUT", srv.URL+"/api/settings",
		`{"usd_target_share_pct":"40","target_bonds_pct":"90",`+
			`"deposit_rate_usd_pct":"3","deposit_min_usd":"100"}`); resp.StatusCode != http.StatusNoContent {
		t.Fatalf("налаштування: %d %s", resp.StatusCode, b)
	}
	today := domain.NewDate(time.Now())
	// Поповнюваний — щоб «не пропонується» не пройшло випадково через те,
	// що вклад і так не приймає поповнень.
	if _, err := st.AddTermDeposit(ctx, domain.Deposit{
		Bank: "ПРУТ", Currency: money.USD, Principal: 500_000_00,
		RateBP: 300, OpenDate: today, MaturityDate: today.AddMonths(6),
		Payout: domain.PayoutEnd, TaxBP: 1950,
		Replenishable: true, IsReserve: true,
	}); err != nil {
		t.Fatal(err)
	}

	_, body := do(t, "GET", srv.URL+"/api/summary", "")
	var doc struct {
		DepositsUAH float64 `json:"deposits_uah"`
		ReserveUAH  float64 `json:"reserve_uah"`
	}
	if err := json.Unmarshal([]byte(body), &doc); err != nil {
		t.Fatalf("розбір: %v", err)
	}
	if doc.DepositsUAH != 0 {
		t.Errorf("резервний вклад лишився у вкладах портфеля: %.2f ₴", doc.DepositsUAH)
	}
	if doc.ReserveUAH <= 0 {
		t.Errorf("резервний вклад не дійшов до подушки: %.2f ₴", doc.ReserveUAH)
	}

	_, body = do(t, "GET", srv.URL+"/api/reinvest", "")
	var got []struct {
		Kind     string `json:"kind"`
		Label    string `json:"label"`
		Currency string `json:"currency"`
		Reason   string `json:"reason"`
	}
	if err := json.Unmarshal([]byte(body), &got); err != nil {
		t.Fatalf("розбір: %v", err)
	}
	var newDeposit bool
	for _, g := range got {
		if g.Kind != "deposit" {
			continue
		}
		if g.Label == "ПРУТ" {
			t.Error("помічник пропонує поповнити ПОДУШКУ — це порада купувати за аварійні гроші")
		}
		if g.Currency == money.USD {
			newDeposit = true
			// Черга до паперу не відстояна: подушка в ній не рахується.
			if !strings.Contains(g.Reason, "до наступного паперу") {
				t.Errorf("причина %q — резервний вклад зарахувався транзитом", g.Reason)
			}
		}
	}
	if !newDeposit {
		t.Fatal("рядка «Новий вклад» у USD немає — тест транзиту нічого не перевірив")
	}
}

// Рядок боргу в порадах — голова черги погашення, а не найдорожчий борг.
//
// Найдорожчим буває той, де дострокове нічого не скасовує (комісія
// лишається). Радити гасити його «бо 60 % річних» — неправда: віддана
// раніше гривня там не заощаджує нічого, і черга /api/payoff грошей йому
// не дає. Рядок порад мусить казати те саме, що вона.
func TestReinvestDebtRowFollowsPayoffQueue(t *testing.T) {
	srv, st := testServer(t)
	seed(t, st)
	first := time.Now().AddDate(0, 1, 0).Format("2006-01-02")
	debtRow := func() string {
		t.Helper()
		_, body := do(t, "GET", srv.URL+"/api/reinvest", "")
		var rows []struct {
			Kind  string `json:"kind"`
			Label string `json:"label"`
		}
		if err := json.Unmarshal([]byte(body), &rows); err != nil {
			t.Fatalf("reinvest: %v: %s", err, body[:min(len(body), 300)])
		}
		for _, r := range rows {
			if r.Kind == "debt" {
				return r.Label
			}
		}
		return ""
	}

	// Лише борг, де комісія при достроковому лишається: рядка немає.
	addDebt(t, srv.URL, `{"name":"Дорога без скасування","kind":"installment","currency":"UAH",
		"principal":"12000","payments_total":"12","first_payment_date":"`+first+`",
		"fee_month_pct":"2.90","fee_on_prepay":"keep"}`)
	if got := debtRow(); got != "" {
		t.Errorf("дострокове тут нічого не скасовує, а помічник радить гасити %q", got)
	}

	// Поруч дешевший борг, де дострокове комісію скасовує: рядок — про нього.
	addDebt(t, srv.URL, `{"name":"Дешевша зі скасуванням","kind":"installment","currency":"UAH",
		"principal":"12000","payments_total":"12","first_payment_date":"`+first+`",
		"fee_month_pct":"1.99","fee_on_prepay":"cancel"}`)
	if got := debtRow(); got != "Дешевша зі скасуванням" {
		t.Errorf("рядок боргу називає %q, а черга погашення несе гроші в «Дешевша зі скасуванням»", got)
	}
}
