package api

import (
	"context"
	"fmt"
	"net/http"
	"slices"
	"testing"

	"github.com/ODDsama/oddinvest/internal/domain"
)

// Перейменування брокера чи фонду не робить із наступної виписки двійників:
// операції йдуть за тими самими рядками довідника, а повтор старих рядків
// упізнає їх під новою назвою.
func TestImportFollowsRenames(t *testing.T) {
	srv, st := testServer(t)
	seed(t, st)
	ctx := context.Background()

	head := []string{"Дата", "Тип операції", "Вид цінного паперу", "Дебет", "Кредит"}
	june := [][]string{head,
		{"46190", "Купівля 5 сертифікатів", "Фонд Альфа", "", "50"},
		{"46191", "Купівля 1 облігації", "ОВДП UA4000227748", "", "1010"},
	}
	july := append(slices.Clone(june),
		[]string{"46220", "Купівля 3 сертифікатів", "Фонд Альфа", "", "30"},
		[]string{"46221", "Купівля 2 облігацій", "ОВДП UA4000227748", "", "2020"},
		[]string{"46222", "Купівля 1 сертифікату", "Фонд Бета", "", "10"},
		[]string{"46223", "Купівля 2 сертифікатів", "Фонд Бета", "", "20"})
	type result struct {
		New      int      `json:"new"`
		NewFunds []string `json:"new_funds"`
	}
	post := func(query string, sheet [][]string) result {
		t.Helper()
		importSince(t, st, "2020-01-01") // історію щоразу перебираємо всю
		resp, body := postXLSX(t, srv.URL+"/api/import"+query, sheet)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("імпорт: %d %s", resp.StatusCode, body)
		}
		var out result
		mustJSON(t, body, &out)
		return out
	}
	put := func(path, body string) {
		t.Helper()
		if resp, b := do(t, "PUT", srv.URL+path, body); resp.StatusCode != http.StatusNoContent {
			t.Fatalf("PUT %s: %d %s", path, resp.StatusCode, b)
		}
	}

	if got := post("", june); got.New != 2 || !slices.Equal(got.NewFunds, []string{"Фонд Альфа"}) {
		t.Fatalf("перша виписка: %+v", got)
	}
	brokers, err := st.ListBrokers(ctx)
	if err != nil {
		t.Fatal(err)
	}
	put(fmt.Sprintf("/api/brokers/%d", brokers[0].ID), `{"name":"Інжур","entry":"statement"}`)
	// Двічі: назва з виписки — перша, а не попередня.
	fund := fmt.Sprintf("/api/fund-catalog/%d", fundIDByName(t, srv.URL, "Фонд Альфа"))
	put(fund, `{"name":"Альфа","currency":"UAH"}`)
	put(fund, `{"name":"А","currency":"UAH"}`)

	for _, query := range []string{"?dry=1", ""} {
		if got := post(query, july); got.New != 4 || !slices.Equal(got.NewFunds, []string{"Фонд Бета"}) {
			t.Fatalf("%q: чекали 4 нові рядки й один новий фонд: %+v", query, got)
		}
	}
	if got := post("", july); got.New != 0 || got.NewFunds != nil {
		t.Errorf("повтор файла: %+v", got)
	}

	if brokers, err = st.ListBrokers(ctx); err != nil || len(brokers) != 1 || brokers[0].Name != "Інжур" {
		t.Errorf("брокер мав лишитись один: %+v (%v)", brokers, err)
	}
	ops, err := st.ListFundOps(ctx)
	if err != nil {
		t.Fatal(err)
	}
	count := map[string]int{}
	for _, op := range ops {
		count[op.Fund]++
	}
	if len(count) != 2 || count["А"] != 2 || count["Фонд Бета"] != 2 {
		t.Errorf("операції розійшлись не тими фондами: %v", count)
	}
}

// Назву фонду в довіднику набрала людина, у виписці — брокер, і регістр у них
// різний. Фонд той самий, тож файл, завантажений удруге, не додає нічого — ні
// купівель і дивідендів, ні ніг конвертації, у яких свій ключ.
func TestImportTwiceIntoFundOfOtherCase(t *testing.T) {
	srv, st := testServer(t)
	seed(t, st)
	ctx := context.Background()
	for _, name := range []string{"inzhur reit", "INZHUR ЖИТНІЙ"} {
		id, err := st.AddFundOp(ctx, domain.FundOp{Date: "2024-01-02", Fund: name, Kind: domain.FundBuy, Qty: 1, Amount: 1000})
		if err != nil {
			t.Fatal(err)
		}
		if err := st.DeleteFundOp(ctx, id); err != nil { // фонд у довіднику лишається
			t.Fatal(err)
		}
	}
	if _, err := st.AddFundPricePoints(ctx, fundIDByName(t, srv.URL, "inzhur reit"),
		[]domain.FundPrice{{Date: "2025-09-03", Price: 100_000}}); err != nil {
		t.Fatal(err)
	}
	sheet := append(statementXLSX(), conversionXLSX()[1:]...)
	importSince(t, st, "2024-01-01")
	run := func(what string, want int) {
		t.Helper()
		resp, body := postXLSX(t, srv.URL+"/api/import", sheet)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("%s: %d %s", what, resp.StatusCode, body)
		}
		if got := parseImportOut(t, body); got.New != want || got.Imported != want || len(got.Skipped) != 0 {
			t.Errorf("%s: нових %d, записано %d, пропущено %d, чекали %d: %s", what, got.New, got.Imported, len(got.Skipped), want, body)
		}
	}
	// Купівля REIT, облігація, дивіденд; три купівлі й дві ноги конвертації.
	run("перший імпорт", 8)
	run("той самий файл удруге", 0)
	importSince(t, st, "2024-01-01")
	run("удруге всю історію", 0)

	ops, err := st.ListFundOps(ctx)
	if err != nil {
		t.Fatal(err)
	}
	funds, err := st.ListFunds(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(ops) != 7 || len(funds) != 2 {
		t.Errorf("операцій %d, фондів %d, чекали 7 і 2: %+v", len(ops), len(funds), funds)
	}
}

// Позначених «випискою» кілька — за позначкою не вибрати, і лишається назва.
func TestStatementBroker(t *testing.T) {
	_, st := testServer(t)
	s := New(st, testLogger())
	ctx := context.Background()
	for _, step := range []struct{ add, want string }{
		{"", "inzhur"}, {"Інжур", "Інжур"}, {"ICU", "inzhur"},
	} {
		if step.add != "" {
			if _, err := st.AddBroker(ctx, step.add); err != nil {
				t.Fatal(err)
			}
			if err := st.MarkStatementBroker(ctx, step.add); err != nil {
				t.Fatal(err)
			}
		}
		if got, err := s.statementBroker(ctx); err != nil || got != step.want {
			t.Errorf("після «%s»: брокер %q (%v), чекали %q", step.add, got, err, step.want)
		}
	}
}
