// Ринкові ціни ОВДП: обхід на вимогу, зріз для екрана й ручна ціна.
//
// # ЧОМУ ОБХІД СИНХРОННИЙ
//
// Прохід по шістдесяти сторінках чужого сайту з паузою в секунду — це
// хвилина, поки кнопка мовчить. Асинхронність коштувала б сховища
// прогресу, ендпойнта статусу й прапорця «вже біжить» — три нові шви
// заради дії, яку роблять кілька разів на місяць (CLAUDE.md §3).
// Прецедент поруч: POST /api/refresh теж уміє йти десятки секунд.
//
// # І ЧОМУ ПЕРЕЛІК ПАПЕРІВ ЗБИРАЄТЬСЯ ТУТ, А НЕ В jobs
//
// «Які папери мене цікавлять» — питання портфеля й рейтингу, тобто цього
// пакета. «Як сходити назовні, не нарвавшись» — питання пауз і таймаутів,
// тобто jobs. Зібрати перелік там означало б потягнути в фонову частину
// побудову документа стану.

package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/ODDsama/oddinvest/internal/domain"
	"github.com/ODDsama/oddinvest/internal/engine"
	"github.com/ODDsama/oddinvest/internal/finomo"
	"github.com/ODDsama/oddinvest/internal/store"
)

// quotesRunTimeout — стеля на весь прохід.
//
// Відколи обхід покриває ВЕСЬ довідник (близько двохсот сторінок по
// півсекунди плюс відповіді), найгірший випадок — близько трьох хвилин;
// п'ять дають запас, не перетворюючи зависання джерела на вічно відкрите
// з'єднання.
const quotesRunTimeout = 5 * time.Minute

// quoteRow — рядок зрізу для екрана: ціна плюс те, що про неї треба знати.
type quoteRow struct {
	store.Quote
	// Mine — назва ТВОГО брокера, з яким зіставлено це джерело. Порожньо
	// означає, що рахунку тут немає, і саме тому ця ціна в квиток не
	// потрапляє: показуємо її як орієнтир, а не як пораду.
	Mine string `json:"mine,omitempty"`
	// Price — та сама ціна грошима. Мінорні одиниці поруч лишаються, бо на
	// них тримається порівняння, а гроші — щоб екран не ділив на сто сам.
	Price engine.MoneyJSON `json:"price"`
}

type quotesDoc struct {
	FetchedAt string     `json:"fetched_at,omitempty"`
	Rows      []quoteRow `json:"rows"`
	// Sources — які ключі джерел взагалі бувають, і чи зіставлений кожен.
	// Потрібне формі зіставлення: перелік продавців не сутність у базі, а
	// властивість джерела, тож refSelect для нього не годиться.
	Sources []quoteSource `json:"sources"`
}

type quoteSource struct {
	Key string `json:"key"`
	// Label — назва продавця людською мовою. Без неї у випадайці стояли б
	// самі латинські ключі, і «BtcBroker» довелось би вгадувати.
	Label string `json:"label,omitempty"`
	Mine  string `json:"mine,omitempty"`
}

// handleListQuotes — увесь відомий зріз цін.
func (s *Server) handleListQuotes(w http.ResponseWriter, r *http.Request) {
	book, err := s.QuotesFor(r.Context(), nil, domain.NewDate(time.Now()))
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	doc := quotesDoc{FetchedAt: book.FetchedAt, Rows: []quoteRow{}}
	seen := map[string]bool{}
	for _, q := range book.All {
		doc.Rows = append(doc.Rows, quoteRow{Quote: q, Mine: book.Mine[q.Source], Price: engine.UnitMoneyJSON(q.Money(), q.ISIN)})
		seen[q.Source] = true
	}
	// Зіставлені джерела показуються навіть тоді, коли ціни від них ще
	// немає: інакше форма зіставлення була б порожня рівно доти, доки не
	// натиснуто кнопку, і виглядало б це як поломка зіставлення.
	for src := range book.Mine {
		seen[src] = true
	}
	// І ВІДОМІ ПРОДАВЦІ — ТЕЖ, НАВІТЬ КОЛИ ЦІН ЩЕ НЕМА ЖОДНОЇ.
	//
	// Без цього виходило замкнене коло, у яке робота й потрапила на
	// бойовому: ціна не йде в квиток без зіставлення, а зіставляти нема з
	// чим, доки не набрано цін. Перелік — засів (finomo.KnownSellers), і
	// саме тому він ЗВОДИТЬСЯ з тим, що реально прийшло, а не підміняє
	// його: новий продавець у джерела з'явиться сам після першого обходу.
	for src := range finomo.KnownSellers {
		seen[src] = true
	}
	for src := range seen {
		doc.Sources = append(doc.Sources, quoteSource{
			Key: src, Label: finomo.KnownSellers[src], Mine: book.Mine[src],
		})
	}
	sort.Slice(doc.Sources, func(i, j int) bool { return doc.Sources[i].Key < doc.Sources[j].Key })
	writeJSON(w, http.StatusOK, doc)
}

// handleRefreshQuotes — сходити по ціни для паперів, які зараз важать.
func (s *Server) handleRefreshQuotes(w http.ResponseWriter, r *http.Request) {
	if s.ref == nil {
		writeErr(w, http.StatusServiceUnavailable, errors.New("refresher недоступний"))
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), quotesRunTimeout)
	defer cancel()
	isins, err := s.quoteISINs(ctx, time.Now())
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	if len(isins) == 0 {
		writeErr(w, http.StatusBadRequest,
			engine.BadRequestf("немає паперів, для яких питати ціну: ані в портфелі, ані в порадах"))
		return
	}
	res, err := s.ref.RefreshQuotes(ctx, isins)
	if err != nil {
		// Обірваний обхід своє вже міг записати: папери портфеля він питає
		// першими. А publishAfterWrite після помилки стан не публікує.
		if res.Stored > 0 {
			s.publishAsync()
		}
		writeErr(w, http.StatusBadGateway, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

// quoteISINs — папери, для яких ціна має значення: спершу свої, далі весь
// довідник.
//
// ПОРЯДОК ЗНАЧУЩИЙ, бо прохід має стелю (quotesCap у jobs). Портфель іде
// першим, бо за ці папери вже заплачено й переоцінка стосується їх
// напевно; далі — довідник за датою погашення. Порядок щоразу той самий, тож
// хвіст, який не вліз у стелю, не влізе й наступного разу: стеля мусить бути
// більша за довідник, а повторний обхід її не замінює.
func (s *Server) quoteISINs(ctx context.Context, now time.Time) ([]string, error) {
	out := []string{}
	seen := map[string]bool{}
	add := func(isin string) {
		isin = strings.ToUpper(strings.TrimSpace(isin))
		if isin == "" || seen[isin] {
			return
		}
		seen[isin] = true
		out = append(out, isin)
	}
	// Свої папери — тим самим завантаженням, що й сторінка позицій: другий
	// спосіб дізнатись «що я тримаю» розійшовся б із першим рівно на
	// погашених паперах.
	lots, sales, bonds, pays, err := s.Portfolio(ctx)
	if err != nil {
		return nil, err
	}
	today := domain.NewDate(now)
	arrived, err := s.Arrived(ctx, today)
	if err != nil {
		return nil, err
	}
	pos, err := domain.Positions(bonds, pays, lots, sales, today, arrived)
	if err != nil {
		return nil, err
	}
	for _, p := range pos {
		// ОЗДП джерело не знає взагалі (404 на кожен).
		if p.Qty > 0 && !domain.IsExternal(p.ISIN) {
			add(p.ISIN)
		}
	}
	// ДАЛІ — УВЕСЬ ДОВІДНИК, А НЕ ПОРАДИ, і це не розширення, а розрив
	// замикання. Порада тепер ховається, коли ціни від свого брокера немає
	// (engine/reinvest.go); якби перелік на обхід брався з порад, то
	// схований папір не потрапляв би в обхід, а без обходу не діставав би
	// ціни — і не з'явився б уже ніколи. Коло, яке фільтрує, і коло, яке
	// питає, мусять бути одним і тим самим.
	all, err := s.st.AllBondsFrom(ctx, today)
	if err != nil {
		return nil, err
	}
	for _, b := range all {
		add(b.ISIN)
	}
	return out, nil
}

// --- ручна ціна ---

type manualQuoteReq struct {
	ISIN   string `json:"isin"`
	Source string `json:"source"`
	Date   string `json:"date"`
	Price  string `json:"price"`
	// Currency порожня = валюта паперу з довідника. Питати її в людини
	// означало б дати їй помилитись там, де відповідь уже відома.
	Currency string `json:"currency,omitempty"`
	Rate     string `json:"rate,omitempty"` // курс брокера, коли ціна в гривні
}

// handleSetManualQuote — вписати ціну руками.
//
// Потрібне там, де джерело не покриває брокера: nord ОВДП продає, а цін не
// публікує ніде. Без цього брокер, у якому лежать гроші, просто випадав би
// з порівняння «у кого дешевше», і застосунок радив би крок за ціною, якої
// в ньому немає.
func (s *Server) handleSetManualQuote(w http.ResponseWriter, r *http.Request) {
	var req manualQuoteReq
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	isin := strings.ToUpper(strings.TrimSpace(req.ISIN))
	b, err := s.st.GetBond(r.Context(), isin)
	if err != nil {
		writeStoreErr(w, err, http.StatusBadRequest)
		return
	}
	if b == nil {
		writeErr(w, http.StatusBadRequest, engine.BadRequestf("паперу %q немає в довіднику", req.ISIN))
		return
	}
	price, _, err := s.bondPrice(r.Context(), isin, req.Currency, req.Rate, req.Price, "")
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	date := domain.NewDate(time.Now())
	if d := strings.TrimSpace(req.Date); d != "" {
		if date, err = pastDate("дата ціни", d); err != nil {
			writeErr(w, http.StatusBadRequest, err)
			return
		}
	}
	// Ціні ОВДП далеко від номіналу розрахунок не вірить (engine.QuoteSane), тож
	// і «записати попри це» тут не пропонуємо: вона лежала б без діла.
	if !domain.IsExternal(isin) && !engine.QuoteSane(price.Amount(), b.Nominal.Amount()) {
		writeErr(w, http.StatusBadRequest, engine.BadRequestf("ціна %s далека від номіналу %s — перевір",
			engine.MoneyText(price), engine.MoneyText(b.Nominal)))
		return
	}
	rate, err := s.rateDoubts(r.Context(), price.Currency().Code, req.Rate, date)
	if err == nil {
		err = append(bondPriceDoubts(b, price), rate...).ask(r)
	}
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	// БРУДНА, як і ціни обходу, і сказати це людині мусить форма: число з
	// додатка брокера — це те, що з тебе спишуть за штуку, разом із НКД.
	// Дві різні за складом ціни в одній таблиці зробили б дохідність
	// несумісною між рядками.
	q := store.Quote{
		ISIN: isin, Source: strings.TrimSpace(req.Source), Date: date,
		PriceMinor: price.Amount(), Currency: price.Currency().Code, Origin: store.QuoteOriginManual,
	}
	if err := s.st.SaveQuotes(r.Context(), []store.Quote{q}); err != nil {
		writeStoreErr(w, err, http.StatusBadRequest)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleDeleteManualQuote(w http.ResponseWriter, r *http.Request) {
	isin := r.PathValue("isin")
	source := r.URL.Query().Get("source")
	date := domain.Date(r.URL.Query().Get("date"))
	if source == "" || date == "" {
		writeErr(w, http.StatusBadRequest,
			engine.BadRequestf("вкажіть продавця й дату: ?source=…&date=YYYY-MM-DD"))
		return
	}
	if err := s.st.DeleteManualQuote(r.Context(), isin, source, date); err != nil {
		writeStoreErr(w, err, http.StatusBadRequest)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
