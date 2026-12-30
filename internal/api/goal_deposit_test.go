package api

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/ODDsama/oddinvest/internal/domain"
	"github.com/ODDsama/oddinvest/internal/store"
	money "github.com/Rhymond/go-money"
)

// Вклад під ціль накопичення (0062) — дзеркало резервного, і перевіряється
// тим самим набором наслідків, що TestReserveDepositLeavesThePortfolio.
//
// Заради чого воно існує взагалі: доти гроші цілей лежали ЧИСТОЮ ГОТІВКОЮ
// під нуль — вкладу в них не було, — тоді як ціна самої цілі росла на
// інфляцію. Тому головна перевірка тут не «сума переїхала», а «ставка
// дійшла»: без неї потрібний темп рахувався б так, ніби вклад нічого не
// дає, і вся фіча звелась би до перекладання числа з колонки в колонку.

func addGoalWithDeposit(t *testing.T, st *store.Store, ctx context.Context,
	due domain.Date, rateBP int64) int64 {

	t.Helper()
	gid, err := st.AddGoal(ctx, store.Goal{
		Name: "Авто", TargetAmount: 1_000_000_00, Currency: money.UAH, DueDate: due,
	})
	if err != nil {
		t.Fatal(err)
	}
	today := domain.NewDate(time.Now())
	// Поповнюваний — щоб «не пропонується» не пройшло випадково через те,
	// що вклад і так не приймає поповнень. Той самий прийом, що в тесті
	// подушки.
	if _, err := st.AddTermDeposit(ctx, domain.Deposit{
		Bank: "ПРУТ", Currency: money.UAH, Principal: 200_000_00,
		RateBP: rateBP, OpenDate: today, MaturityDate: today.AddMonths(12),
		Payout: domain.PayoutEnd, TaxBP: 2300,
		Replenishable: true, GoalID: gid,
	}); err != nil {
		t.Fatal(err)
	}
	return gid
}

// TestGoalDepositLeavesThePortfolio — тіло цільового вкладу йде в цілі, а
// не у вклади портфеля, і помічник не пропонує його поповнювати.
//
// Три наслідки одного посилання, і кожен окремо тихий — рівно як у
// подушки. Найдорожчий із них третій: порада поповнити вклад, обіцяний
// авто, це порада купувати папір за гроші, яких у портфеля немає.
func TestGoalDepositLeavesThePortfolio(t *testing.T) {
	srv, st := testServer(t)
	seed(t, st)
	ctx := context.Background()
	addGoalWithDeposit(t, st, ctx, domain.NewDate(time.Now()).AddMonths(24), 1600)

	_, body := do(t, "GET", srv.URL+"/api/summary", "")
	var doc struct {
		DepositsUAH float64 `json:"deposits_uah"`
		GoalsUAH    float64 `json:"goals_uah"`
		Goals       []struct {
			ID           int64   `json:"id"`
			CollectedUAH float64 `json:"collected_uah"`
		} `json:"goals"`
	}
	if err := json.Unmarshal([]byte(body), &doc); err != nil {
		t.Fatalf("розбір: %v", err)
	}
	if doc.DepositsUAH != 0 {
		t.Errorf("цільовий вклад лишився у вкладах портфеля: %.2f ₴", doc.DepositsUAH)
	}
	if doc.GoalsUAH < 200_000 {
		t.Errorf("тіло цільового вкладу не дійшло до цілей: goals_uah = %.2f ₴", doc.GoalsUAH)
	}
	// Подвійний рахунок — саме те, чого боїться buildGoals: гроші цілі
	// зводить ОДНЕ місце, і якби будівник додав їх ще й від себе, тут
	// стояло б 400 000 при 200 000 внесених.
	if doc.GoalsUAH > 200_100 {
		t.Errorf("тіло цільового вкладу порахувалось двічі: goals_uah = %.2f ₴", doc.GoalsUAH)
	}
	if len(doc.Goals) != 1 || doc.Goals[0].CollectedUAH < 200_000 {
		t.Errorf("зібране самої цілі не бачить вкладу: %+v", doc.Goals)
	}

	_, body = do(t, "GET", srv.URL+"/api/reinvest", "")
	var got []struct {
		Kind  string `json:"kind"`
		Label string `json:"label"`
	}
	if err := json.Unmarshal([]byte(body), &got); err != nil {
		t.Fatalf("розбір: %v", err)
	}
	for _, g := range got {
		if g.Kind == "deposit" && g.Label == "ПРУТ" {
			t.Error("помічник пропонує поповнити вклад ЦІЛІ — це порада купувати папір за гроші на авто")
		}
	}
}

// TestGoalDepositRateReachesTheGoal — ставка цільового вкладу доходить до
// самої цілі.
//
// Це ГОЛОВНА перевірка фази: без ставки потрібний темп проти майбутньої
// ціни вважав би, що зібране лежить під нуль, і вимагав би однакового
// внеску від цілі на вкладі під 16% і від цілі в шухляді. Тобто вклад
// заводили б заради числа, яке його не помічає.
func TestGoalDepositRateReachesTheGoal(t *testing.T) {
	srv, st := testServer(t)
	seed(t, st)
	ctx := context.Background()
	addGoalWithDeposit(t, st, ctx, domain.NewDate(time.Now()).AddMonths(24), 1600)

	_, body := do(t, "GET", srv.URL+"/api/summary", "")
	var doc struct {
		Goals []struct {
			RatePct float64 `json:"rate_pct"`
		} `json:"goals"`
	}
	if err := json.Unmarshal([]byte(body), &doc); err != nil {
		t.Fatalf("розбір: %v", err)
	}
	if len(doc.Goals) != 1 {
		t.Fatalf("цілей %d, чекали одну", len(doc.Goals))
	}
	// 16% мінус податок 23% = 12.32% чистих. Число зашите навмисно: воно
	// перевіряє не «ставка не нуль», а що по дорозі не загубився саме
	// податок — без нього тут стояло б 16.00.
	if got := doc.Goals[0].RatePct; got < 12.31 || got > 12.33 {
		t.Errorf("ставка цілі %.2f%%, чекали 12.32%% (16%% мінус податок 23%%)", got)
	}
}

// TestGoalDepositIsExclusiveWithReserve — вклад не буває водночас подушкою
// й ціллю.
//
// Перевірка живе в хендлері, а не CHECK-ом у схемі (довід у шапці 0062),
// тож перевіряти її треба саме через API — інакше вона мовчки зникне
// разом із рефакторингом хендлера, а БД її не підстрахує.
func TestGoalDepositIsExclusiveWithReserve(t *testing.T) {
	srv, st := testServer(t)
	seed(t, st)
	ctx := context.Background()
	gid, err := st.AddGoal(ctx, store.Goal{
		Name: "Ремонт", TargetAmount: 500_000_00, Currency: money.UAH,
	})
	if err != nil {
		t.Fatal(err)
	}
	today := domain.NewDate(time.Now())
	body := `{"bank":"ПРУТ","currency":"UAH","principal":"1000","rate_pct":"16",` +
		`"open_date":"` + string(today) + `","maturity_date":"` + string(today.AddMonths(12)) + `",` +
		`"payout":"end","is_reserve":true,"goal_id":"` + itoa(int(gid)) + `"}`
	resp, got := do(t, "POST", srv.URL+"/api/term-deposits", body)
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("вклад і подушка, і ціль водночас пройшов: %d %s", resp.StatusCode, got)
	}
	if !strings.Contains(got, "резервом") {
		t.Errorf("помилка %q не називає причину — саме заради цього перевірка тут, а не в CHECK", got)
	}
}

// Гроші цілі, які вже зняли, не видалити мовчки: ні рух, ні погашений вклад. Коли
// готівки вистачає, питання немає — і тоді, коли гроші вкладу вже в пролонгації.
func TestGoalSourceAsksWhenSpent(t *testing.T) {
	srv, st := testServer(t)
	guardDirectory(t, st)
	dep := func(sum, open, until string) string {
		return `{"bank":"nord","principal":"` + sum + `","rate_pct":"0","open_date":"` + open + `","maturity_date":"` + until + `","goal_id":"1"}`
	}
	move := func(goal, on, sum, cur string) string {
		return `{"goal_id":"` + goal + `","date":"` + on + `","amount":"` + sum + `","currency":"` + cur + `","bank":"nord"}`
	}
	for _, c := range []struct {
		want int
		text string
		guardCase
	}{
		{201, "", guardCase{"ціль", "POST", "goals", `{"name":"Авто","amount":"50000"}`}},
		{201, "", guardCase{"друга ціль", "POST", "goals", `{"name":"Ремонт","amount":"50000"}`}},
		{201, "", guardCase{"погашений вклад", "POST", "term-deposits", dep("10000", "@-100", "@-20")}},
		{201, "", guardCase{"зняття", "POST", "goal-ops", move("1", "@-10", "-7000", "UAH")}},
		{409, "Готівки цілі «Авто» 75,00 $, а стане −25,00 $", guardCase{"зняття понад зібране", "POST", "goal-ops", move("1", "@-9", "-100", "USD")}},
		{409, "Готівки цілі «Авто» тут (nord) 3 000,00 ₴, а стане −7 000,00 ₴", guardCase{"видалити погашений вклад", "DELETE", "term-deposits/1", ""}},
		{409, "Готівки цілі «Авто» тут (nord) 3 000,00 ₴, а стане −1 000,00 ₴", guardCase{"менший погашений вклад", "PUT", "term-deposits/1", dep("6000", "@-100", "@-20")}},
		{409, "Готівки цілі «Авто» тут (nord) 3 000,00 ₴, а стане −7 000,00 ₴", guardCase{"погашений вклад більше не цілі", "PUT", "term-deposits/1",
			strings.Replace(dep("10000", "@-100", "@-20"), `"goal_id":"1"`, `"goal_id":""`, 1)}},
		{204, "", guardCase{"рівно зняте", "PUT", "term-deposits/1", dep("7000", "@-100", "@-20")}},
		{201, "", guardCase{"поповнення вкладу", "POST", "term-deposits/1/topups", `{"date":"@-60","amount":"3000"}`}},
		{201, "", guardCase{"і його зняття", "POST", "goal-ops", move("1", "@-10", "-2000", "UAH")}},
		{409, "Готівки цілі «Авто» тут (nord) 1 000,00 ₴, а стане −1 500,00 ₴", guardCase{"менше поповнення вкладу", "PUT", "term-deposits/1/topups/1", `{"date":"@-60","amount":"500"}`}},
		{409, "Готівки цілі «Авто» тут (nord) 1 000,00 ₴, а стане −2 000,00 ₴", guardCase{"видалити поповнення вкладу", "DELETE", "term-deposits/1/topups/1", ""}},
		{204, "", guardCase{"видалити друге зняття", "DELETE", "goal-ops/2", ""}},
		{204, "", guardCase{"видалити поповнення, коли воно вільне", "DELETE", "term-deposits/1/topups/1", ""}},
		{404, "", guardCase{"поповнення, якого вже немає", "DELETE", "term-deposits/1/topups/1", ""}},
		{204, "", guardCase{"повернути", "PUT", "term-deposits/1", dep("10000", "@-100", "@-20")}},
		{201, "", guardCase{"поповнення", "POST", "goal-ops", move("1", "@-9", "9000", "UAH")}},
		{204, "", guardCase{"вклад, без якого вистачає", "DELETE", "term-deposits/1", ""}},
		{409, "Готівки цілі «Авто» тут (nord) 2 000,00 ₴, а стане −7 000,00 ₴", guardCase{"видалити поповнення", "DELETE", "goal-ops/3", ""}},
		{409, "Готівки цілі «Авто» тут (nord) 2 000,00 ₴, а стане −7 000,00 ₴", guardCase{"поповнення в іншу ціль", "PUT", "goal-ops/3", move("2", "@-9", "9000", "UAH")}},
		{204, "", guardCase{"видалити зняття", "DELETE", "goal-ops/1", ""}},
		{204, "", guardCase{"видалити поповнення, коли воно вільне", "DELETE", "goal-ops/3", ""}},

		{201, "", guardCase{"погашений", "POST", "term-deposits", dep("10000", "@-100", "@-60")}},
		{201, "", guardCase{"пролонгація", "POST", "term-deposits", dep("10000", "@-50", "@200")}},
		{409, "Готівки цілі «Авто» 0,00 ₴, а стане −5 000,00 ₴", guardCase{"зняття того, що у вкладі", "POST", "goal-ops", move("1", "@-5", "-5000", "UAH")}},
		{201, "", guardCase{"згода", "POST", "goal-ops?confirm=1", move("1", "@-5", "-5000", "UAH")}},
		{204, "", guardCase{"гроші погашеного вже в пролонгації", "DELETE", "term-deposits/1", ""}},
		{204, "", guardCase{"сама пролонгація: готівки від неї не меншає", "DELETE", "term-deposits/2", ""}},
		// Погашене сьогодні й уже отримане — у пулі, а не ще й у вкладі.
		{201, "", guardCase{"погашення сьогодні", "POST", "term-deposits", dep("10000", "@-100", "@0")}},
		{204, "", guardCase{"отримано", "POST", "payments/status", `{"isin":"deposit:1","pay_date":"@0","status":"received"}`}},
		{409, "Готівки цілі «Авто» тут (nord) 5 000,00 ₴, а стане −5 000,00 ₴", guardCase{"його ж видалити", "DELETE", "term-deposits/1", ""}},
		{404, "", guardCase{"чого вже немає", "DELETE", "goal-ops/9", ""}},
	} {
		code, text, ask := guardReply(t, srv.URL, c.guardCase)
		if code != c.want || ask != (c.want == http.StatusConflict) || !strings.Contains(strings.ReplaceAll(text, "\u00a0", " "), c.text) {
			t.Errorf("%s: %d confirm=%v %q, чекали %d %q", c.name, code, ask, text, c.want, c.text)
		}
	}
}

// Вклад цілі, датований між погашенням попереднього й зняттям тих грошей, забирає їх
// собі заднім числом. Зібране від цього не міняється — тіло вкладу ховає мінус
// готівки, — тож питання ставиться до самої готівки, як у резерву.
func TestGoalDepositBeforeWithdrawalAsks(t *testing.T) {
	const active = `{"bank":"nord","principal":"500","rate_pct":"0","open_date":"@-50","maturity_date":"@200","goal_id":"1"}`
	dep := func(open, extra string) string {
		return `{"bank":"nord","principal":"10000","rate_pct":"0","open_date":"` + open + `","maturity_date":"@200","goal_id":"1"` + extra + `}`
	}
	for _, c := range []struct {
		bank string // звідки записано зняття
		want int
		text string
		guardCase
	}{
		{"nord", 409, "Готівки цілі «Авто» тут (nord) 0,00 ₴, а стане −10 000,00 ₴.", guardCase{"до зняття", "POST", "term-deposits", dep("@-40", "")}},
		{"", 409, "Готівки цілі «Авто» 0,00 ₴, а стане −10 000,00 ₴.", guardCase{"зняття без місця", "POST", "term-deposits", dep("@-40", "")}},
		{"nord", 201, "", guardCase{"згода", "POST", "term-deposits?confirm=1", dep("@-40", "")}},
		{"nord", 201, "", guardCase{"після зняття", "POST", "term-deposits", dep("@-10", "")}},
		{"nord", 201, "", guardCase{"за готівку резерву", "POST", "term-deposits", dep("@-40", `,"from_reserve":{"bank":"nord"}`)}},
		{"nord", 409, "Готівки цілі «Авто» тут (nord) 0,00 ₴, а стане −3 000,00 ₴.", guardCase{"поповнення до зняття", "POST", "term-deposits/2/topups", `{"date":"@-40","amount":"3000"}`}},
		{"nord", 201, "", guardCase{"поповнення після", "POST", "term-deposits/2/topups", `{"date":"@-10","amount":"3000"}`}},
		{"nord", 409, "Готівки цілі «Авто» тут (nord) 0,00 ₴, а стане −9 500,00 ₴.", guardCase{"правка на більший", "PUT", "term-deposits/2", dep("@-40", "")}},
	} {
		srv, st := testServer(t)
		guardDirectory(t, st)
		for _, r := range [][2]string{
			{"goals", `{"name":"Авто","amount":"50000"}`},
			{"reserve", `{"date":"@-90","amount":"20000","bank":"nord"}`},
			{"term-deposits", `{"bank":"nord","principal":"10500","rate_pct":"0","open_date":"@-100","maturity_date":"@-60","goal_id":"1"}`},
			{"term-deposits", active}, // бере свої 500 із погашеного
			{"goal-ops", `{"goal_id":"1","date":"@-20","amount":"-10000","bank":"` + c.bank + `"}`},
		} {
			if code, text, _ := guardReply(t, srv.URL, guardCase{"", "POST", r[0], r[1]}); code != http.StatusCreated {
				t.Fatalf("%s: %d %s", r[0], code, text)
			}
		}
		code, text, ask := guardReply(t, srv.URL, c.guardCase)
		if code != c.want || ask != (c.want == http.StatusConflict) || !strings.Contains(strings.ReplaceAll(text, "\u00a0", " "), c.text) {
			t.Errorf("%s: %d confirm=%v %q, чекали %d %q", c.name, code, ask, text, c.want, c.text)
		}
	}
}

// Рух цілі дивиться на її готівку, як рух резерву на свою: того, що лежить у вкладі,
// рухом не зняти. Доти питання рахувало зібране разом із вкладом і мовчало.
func TestGoalMoveAsksAboutCash(t *testing.T) {
	dep := func(sum, open, until string) [2]string {
		return [2]string{"term-deposits", `{"bank":"nord","principal":"` + sum + `","rate_pct":"0","open_date":"` + open + `","maturity_date":"` + until + `","goal_id":"1"}`}
	}
	body := func(on, sum, cur, bank string) string {
		return `{"goal_id":"1","date":"` + on + `","amount":"` + sum + `","currency":"` + cur + `","bank":"` + bank + `"}`
	}
	move := func(on, sum string) [2]string { return [2]string{"goal-ops", body(on, sum, "UAH", "nord")} }
	rolled := [][2]string{dep("10000", "@-150", "@-100"), dep("10000", "@-60", "@200")}
	locked := [][2]string{move("@-100", "5000"), dep("20000", "@-60", "@200")}
	swapped := [][2]string{move("@-100", "90000"), {"goal-ops", body("@-90", "500", "USD", "nord")}, {"goal-ops", body("@-10", "-1500", "USD", "nord")}}
	for _, c := range []struct {
		have [][2]string
		want int
		text string
		guardCase
	}{
		{rolled, 409, "Готівки цілі «Авто» тут (nord) стане 0,00 ₴, а не −10 000,00 ₴: ці гроші вже пішли в пізніший вклад, і",
			guardCase{"зняття до пролонгації", "POST", "goal-ops", body("@-80", "-10000", "UAH", "nord")}},
		{rolled, 409, "Готівки цілі «Авто» тут (nord) стане 0,00 ₴", guardCase{"те саме, NORD", "POST", "goal-ops", body("@-80", "-10000", "UAH", " NORD")}},
		{rolled, 409, "Готівки цілі «Авто» 0,00 ₴, а стане −10 000,00 ₴.", guardCase{"зняття після неї", "POST", "goal-ops", body("@-20", "-10000", "UAH", "nord")}},
		{locked, 409, "Готівки цілі «Авто» 5 000,00 ₴, а стане −20 000,00 ₴.", guardCase{"зняття разом із вкладом", "POST", "goal-ops", body("@0", "-25000", "UAH", "nord")}},
		{locked, 201, "", guardCase{"зняття самої готівки", "POST", "goal-ops", body("@0", "-5000", "UAH", "nord")}},
		{append(slices.Clone(locked), move("@-70", "-5000")), 409, "Готівки цілі «Авто» тут (nord) 0,00 ₴, а стане −5 000,00 ₴.",
			guardCase{"видалити поповнення, яке зняли", "DELETE", "goal-ops/1", ""}},
		{append(slices.Clone(locked), move("@-70", "-5000")), 409, "Готівки цілі «Авто» тут (nord) 0,00 ₴, а стане −5 000,00 ₴.",
			guardCase{"поповнення в іншому місці", "PUT", "goal-ops/1", body("@-100", "5000", "UAH", "ПРУТ")}},
		// Курс фікстури — 40: ціль у доларах збирають гривнею, і мінус самих доларів законний.
		{swapped, 204, "", guardCase{"менше доларів, коли є гривня", "PUT", "goal-ops/2", body("@-90", "480", "USD", "nord")}},
		{swapped, 201, "", guardCase{"ще долари, коли є гривня", "POST", "goal-ops", body("@0", "-1250", "USD", "nord")}},
		// Погашений вклад у гривні покривав долари, які зняли: видалити його — та сама втрата.
		{append([][2]string{dep("40000", "@-150", "@-100")}, [2]string{"goal-ops", body("@-10", "-900", "USD", "nord")}), 409,
			"Готівки цілі «Авто» 4 000,00 ₴, а стане −36 000,00 ₴.", guardCase{"видалити вклад, що покривав долари", "DELETE", "term-deposits/1", ""}},
		{swapped, 409, "Готівки цілі «Авто» 1 250,00 $, а стане −50,00 $.", guardCase{"долари понад усе", "POST", "goal-ops", body("@0", "-1300", "USD", "")}},
	} {
		srv, st := testServer(t)
		guardDirectory(t, st)
		for _, r := range append([][2]string{{"goals", `{"name":"Авто","amount":"50000","currency":"USD"}`}}, c.have...) {
			if code, text, _ := guardReply(t, srv.URL, guardCase{"", "POST", r[0], r[1]}); code != http.StatusCreated {
				t.Fatalf("%s: %s %d %s", c.name, r[0], code, text)
			}
		}
		code, text, ask := guardReply(t, srv.URL, c.guardCase)
		if code != c.want || ask != (c.want == http.StatusConflict) || !strings.Contains(strings.ReplaceAll(text, "\u00a0", " "), c.text) {
			t.Errorf("%s: %d confirm=%v %q, чекали %d %q", c.name, code, ask, text, c.want, c.text)
		}
	}
}

// Зняти рівно те, що зібрано, — не мінус: гривня й долари переведені за курсом, і копійка
// різниці — округлення.
func TestGoalTakeEverythingDoesNotAsk(t *testing.T) {
	for i, cur := range []string{"USD", "UAH", "USD", "UAH", "USD", "UAH"} {
		srv, st := testServer(t)
		guardDirectory(t, st)
		if err := st.SaveRate(t.Context(), money.USD, 412_345, domain.NewDate(time.Now())); err != nil {
			t.Fatal(err)
		}
		for _, r := range [][2]string{
			{"goals", `{"name":"Авто","amount":"50000","currency":"USD"}`},
			{"goal-ops", `{"goal_id":"1","date":"@-9","amount":"` + itoa(20000+i*37) + `.17","bank":"nord"}`},
			{"goal-ops", `{"goal_id":"1","date":"@-8","amount":"475.9` + itoa(i) + `","currency":"USD","bank":"ПРУТ"}`},
			{"goal-ops", `{"goal_id":"1","date":"@-7","amount":"13.0` + itoa(i) + `","currency":"USD","place":"сейф"}`},
			// Двоє доларів в одному місці: у зібраному обидва заокруглені вгору, а разом — униз.
			{"goal-ops", `{"goal_id":"1","date":"@-6","amount":"475.08","currency":"USD","bank":"Бета"}`},
			{"goal-ops", `{"goal_id":"1","date":"@-5","amount":"475.08","currency":"USD","bank":"Бета"}`},
		} {
			if code, text, _ := guardReply(t, srv.URL, guardCase{"", "POST", r[0], r[1]}); code != http.StatusCreated {
				t.Fatalf("%s: %d %s", r[0], code, text)
			}
		}
		var doc struct {
			Goals []struct {
				UAH json.Number `json:"collected_uah"`
				USD json.Number `json:"collected_native"`
			}
		}
		if _, body := do(t, "GET", srv.URL+"/api/summary", ""); json.Unmarshal([]byte(body), &doc) != nil || len(doc.Goals) != 1 {
			t.Fatalf("зведення: %s", body)
		}
		all := doc.Goals[0].USD
		if cur == money.UAH {
			all = doc.Goals[0].UAH
		}
		if code, text, _ := guardReply(t, srv.URL, guardCase{"", "POST", "goal-ops",
			`{"goal_id":"1","date":"@0","amount":"-` + all.String() + `","currency":"` + cur + `"}`}); code != http.StatusCreated {
			t.Errorf("зняти все, %s %s: %d %s", all, cur, code, text)
		}
	}
}

// Погашений вклад цілі перевклали в інший банк: гроші лежать у старому, і новий вклад їх
// не бере. Питаємо, доки їх не зняли, — а про дрібний залишок ні.
func TestGoalDepositMovedToOtherBankAsks(t *testing.T) {
	dep := func(bank, sum, open, goal string) string {
		return `{"bank":"` + bank + `","principal":"` + sum + `","rate_pct":"0","open_date":"` + open + `","maturity_date":"@200","goal_id":"` + goal + `"}`
	}
	const lying = "Погашене цілі «Човен» і далі лежить готівкою (Гамма): 951,00 ₴. Якщо це ті самі гроші"
	const both = "+951" // лежить і в Беті, тож новий вклад там бере своє
	for _, c := range []struct {
		taken string // що вже зняли з Гамми
		want  int
		text  string
		guardCase
	}{
		{"", 409, lying, guardCase{"інший банк", "POST", "term-deposits", dep("Бета", "951", "@0", "1")}},
		{"", 409, lying, guardCase{"інший банк, разом із новими", "POST", "term-deposits", dep("Бета", "4000", "@0", "1")}},
		{"", 201, "", guardCase{"згода", "POST", "term-deposits?confirm=1", dep("Бета", "951", "@0", "1")}},
		{"", 201, "", guardCase{"той самий банк", "POST", "term-deposits", dep("гамма", "951", "@0", "1")}},
		{"", 201, "", guardCase{"той самий банк і нові гроші", "POST", "term-deposits", dep("Гамма", "5000", "@0", "1")}},
		{"", 201, "", guardCase{"відкритий до погашення", "POST", "term-deposits", dep("Бета", "951", "@-30", "1")}},
		{"", 201, "", guardCase{"інша ціль", "POST", "term-deposits", dep("Бета", "951", "@0", "2")}},
		{"", 201, "", guardCase{"значно більший", "POST", "term-deposits", dep("Бета", "9000", "@0", "1")}},
		{"", 409, lying, guardCase{"поповнення", "POST", "term-deposits/2/topups", `{"date":"@0","amount":"951"}`}},
		{"-951", 201, "", guardCase{"спершу зняли", "POST", "term-deposits", dep("Бета", "951", "@0", "1")}},
		{"-900", 201, "", guardCase{"лишок", "POST", "term-deposits", dep("Бета", "900", "@0", "1")}},
		{"", 201, "", guardCase{"вклад в іншій валюті", "POST", "term-deposits", strings.Replace(dep("Бета", "951", "@0", "1"), `{`, `{"currency":"USD",`, 1)}},
		{both, 201, "", guardCase{"тут лежить своє", "POST", "term-deposits", dep("Бета", "951", "@0", "1")}},
		{both, 409, lying, guardCase{"своїх тут замало", "POST", "term-deposits", dep("Бета", "1900", "@0", "1")}},
	} {
		srv, st := testServer(t)
		guardDirectory(t, st)
		have := [][2]string{
			{"goals", `{"name":"Човен","amount":"20000"}`}, {"goals", `{"name":"Авто","amount":"20000"}`},
			{"term-deposits", `{"bank":"Гамма","principal":"951","rate_pct":"0","open_date":"@-100","maturity_date":"@-5","goal_id":"1"}`},
			{"term-deposits", dep("Бета", "100", "@-60", "1")},
		}
		if c.taken == both {
			have = append(have, [2]string{"term-deposits", strings.Replace(have[2][1], "Гамма", "Бета", 1)})
		} else if c.taken != "" {
			have = append(have, [2]string{"goal-ops", `{"goal_id":"1","date":"@0","amount":"` + c.taken + `","bank":"Гамма"}`})
		}
		for _, r := range have {
			if code, text, _ := guardReply(t, srv.URL, guardCase{"", "POST", r[0], r[1]}); code != http.StatusCreated {
				t.Fatalf("%s: %d %s", r[0], code, text)
			}
		}
		code, text, ask := guardReply(t, srv.URL, c.guardCase)
		if code != c.want || ask != (c.want == http.StatusConflict) || !strings.Contains(strings.ReplaceAll(text, "\u00a0", " "), c.text) {
			t.Errorf("%s: %d confirm=%v %q, чекали %d %q", c.name, code, ask, text, c.want, c.text)
		}
	}
}

// Погашення відмітили раніше за графік, гроші зняли, а потім позначку прибирають:
// вклад знов живий, і знятого «не було звідки» взяти. Доки гроші на місці, питання
// немає.
func TestUnmarkSpentPayoutAsks(t *testing.T) {
	for _, c := range []struct {
		whose, move, text string
	}{
		{`"is_reserve":true`, `reserve {"date":"@-1","amount":"-10000","bank":"nord"}`, "Готівки резерву тут (nord) 0,00 ₴, а стане −10 000,00 ₴."},
		{`"is_reserve":true`, `reserve {"date":"@-1","amount":"-4000"}`, "Готівки в резерві 6 000,00 ₴, а стане −4 000,00 ₴."},
		{`"goal_id":"1"`, `goal-ops {"goal_id":"1","date":"@-1","amount":"-10000","bank":"nord"}`, "Готівки цілі «Авто» тут (nord) 0,00 ₴, а стане −10 000,00 ₴."},
		{`"is_reserve":true`, "", ""},
		{`"goal_id":"1"`, "", ""},
	} {
		srv, st := testServer(t)
		guardDirectory(t, st)
		mark := `{"isin":"deposit:1","pay_date":"@5","status":"received"}`
		steps := [][2]string{
			{"goals", `{"name":"Авто","amount":"50000"}`},
			{"term-deposits", `{"bank":"nord","principal":"10000","rate_pct":"0","open_date":"@-100","maturity_date":"@5",` + c.whose + `}`},
			{"payments/status", mark},
		}
		if path, body, ok := strings.Cut(c.move, " "); ok {
			steps = append(steps, [2]string{path, body})
		}
		for _, r := range steps {
			if code, text, _ := guardReply(t, srv.URL, guardCase{"", "POST", r[0], r[1]}); code >= 300 {
				t.Fatalf("%s: %d %s", r[0], code, text)
			}
		}
		unmark := guardCase{"", "POST", "payments/status", strings.Replace(mark, "received", "none", 1)}
		code, text, ask := guardReply(t, srv.URL, unmark)
		if ask != (c.text != "") || (code == http.StatusNoContent) != (c.text == "") || !strings.Contains(strings.ReplaceAll(text, "\u00a0", " "), c.text) {
			t.Errorf("%s %s: %d confirm=%v %q, чекали %q", c.whose, c.move, code, ask, text, c.text)
		}
		if c.text != "" {
			unmark.path += "?confirm=1"
			if code, text, _ := guardReply(t, srv.URL, unmark); code != http.StatusNoContent {
				t.Errorf("згода: %d %s", code, text)
			}
		}
	}
}

// Задачі про погашені вклади складаються з мапи, а черга мусить бути сталою:
// інакше вони міняються місцями від запиту до запиту.
func TestMaturedGoalDepositTasksKeepOrder(t *testing.T) {
	srv, st := testServer(t)
	guardDirectory(t, st)
	for i, c := range []guardCase{
		{"", "POST", "goals", `{"name":"Авто","amount":"50000"}`},
		{"", "POST", "goals", `{"name":"Ремонт","amount":"50000"}`},
		{"", "POST", "term-deposits", `{"bank":"nord","principal":"5000","rate_pct":"0","open_date":"@-100","maturity_date":"@-5","goal_id":"1"}`},
		{"", "POST", "term-deposits", `{"bank":"nord","principal":"5000","rate_pct":"0","open_date":"@-100","maturity_date":"@-5","goal_id":"2"}`},
	} {
		if code, text, _ := guardReply(t, srv.URL, c); code != http.StatusCreated {
			t.Fatalf("запис %d: %d %s", i, code, text)
		}
	}
	var first string
	for range 20 {
		var doc struct{ Tasks []struct{ ID string } }
		spendGet(t, srv.URL+"/api/summary", &doc)
		var order string
		for _, x := range doc.Tasks {
			if strings.HasPrefix(x.ID, "earmark-matured:") {
				order += x.ID + " "
			}
		}
		if strings.Count(order, "goal-") != 2 {
			t.Fatalf("задачі %q, чекали дві", order)
		}
		if first == "" {
			first = order
		}
		if order != first {
			t.Fatalf("порядок змінився: %q → %q", first, order)
		}
	}
}
