// Довідники брокерів і фондів: перейменування підхоплюють усі записи
// разом, бо записи тримаються за id.

package api

import (
	"encoding/json"
	"fmt"
	"net/http"

	"github.com/ODDsama/oddinvest/internal/store"
)

func (s *Server) handleListBrokers(w http.ResponseWriter, r *http.Request) {
	list, err := s.st.ListBrokers(r.Context())
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, list)
}

func (s *Server) handleAddBroker(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Name string `json:"name"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	id, err := s.st.AddBroker(r.Context(), req.Name)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]int64{"id": id})
}

func (s *Server) handleRenameBroker(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	// QuoteSource їде ТИМ САМИМ запитом, що й назва, а не своїм маршрутом:
	// рядок довідника правиться на місці одним PUT (inlineEdit у crud.js),
	// і другий ендпойнт для другого поля того самого рядка означав би, що
	// кит більше не покриває цю форму.
	var req struct {
		Name        string `json:"name"`
		QuoteSource string `json:"quote_source"`
		// Entry — «операції фондів приносить виписка» (0072); тим самим
		// запитом із тієї ж причини.
		Entry string `json:"entry"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	if err := s.st.RenameBroker(r.Context(), id, req.Name); err != nil {
		writeStoreErr(w, err, http.StatusBadRequest)
		return
	}
	if err := s.st.SetBrokerQuoteSource(r.Context(), id, req.QuoteSource); err != nil {
		writeStoreErr(w, err, http.StatusBadRequest)
		return
	}
	if err := s.st.SetBrokerEntry(r.Context(), id, req.Entry); err != nil {
		writeStoreErr(w, err, http.StatusBadRequest)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleDeleteBroker(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	if err := s.st.DeleteBroker(r.Context(), id); err != nil {
		writeStoreErr(w, err, http.StatusBadRequest)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleListFundCatalog(w http.ResponseWriter, r *http.Request) {
	list, err := s.st.ListFunds(r.Context())
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, list)
}

// Фонд заводиться сам при першій операції, тож окремого POST немає —
// лишається виправити назву, валюту й те, чого з операцій не вивести:
// обіцяну дохідність, день виплати і строк (вид, закриття, податок).
func (s *Server) handleUpdateFundCatalog(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	var req struct {
		Name string `json:"name"`
		// Валюта самого сертифіката (ціна, купівлі, дивіденди).
		Currency string `json:"currency"`
		// Обіцяна дохідність у відсотках рядком — як усі відсотки в API,
		// щоб порожнє поле означало «не задано», а не нуль.
		ExpectedYieldPct string `json:"expected_yield_pct"`
		// Валюта, В ЯКІЙ обіцяна дохідність. Може відрізнятись від валюти
		// фонду: гривневий сертифікат, чия ціна йде за курсом НБУ, обіцяє
		// у доларах, і гривневий штраф за знецінення до такої обіцянки
		// застосовувати не можна.
		ExpectedYieldCurrency string `json:"expected_yield_currency"`
		PayoutDay             int64  `json:"payout_day"`
		// Строковий фонд: вид, дата закриття, остання дата купівлі,
		// податок на дохід і строк, за який обіцянка задана простою.
		// Порожні поля лишають фонд таким, яким він був досі, —
		// безстроковим розподільним.
		Kind             string `json:"kind"`
		CloseDate        string `json:"close_date"`
		BuyUntil         string `json:"buy_until"`
		IncomeTaxPct     string `json:"income_tax_pct"`
		ExitTaxPct       string `json:"exit_tax_pct"`
		YieldSimpleYears int64  `json:"yield_simple_years"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	bp, err := parsePercentBPOpt(req.ExpectedYieldPct)
	if err != nil {
		writeErr(w, http.StatusBadRequest, fmt.Errorf("обіцяна дохідність: %w", err))
		return
	}
	taxBP, err := parsePercentBPOpt(req.IncomeTaxPct)
	if err != nil {
		writeErr(w, http.StatusBadRequest, fmt.Errorf("податок на дохід: %w", err))
		return
	}
	exitBP, err := parsePercentBPOpt(req.ExitTaxPct)
	if err != nil {
		writeErr(w, http.StatusBadRequest, fmt.Errorf("податок при виході: %w", err))
		return
	}
	closes, err := optDate("дата закриття фонду", req.CloseDate)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	buyUntil, err := optDate("остання дата купівлі", req.BuyUntil)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	if err := s.st.RenameFund(r.Context(), id, store.Fund{
		Name: req.Name, Currency: req.Currency,
		ExpectedYieldBP: bp, ExpectedYieldCur: req.ExpectedYieldCurrency,
		PayoutDay: req.PayoutDay, Kind: req.Kind,
		CloseDate: string(closes), BuyUntil: string(buyUntil),
		IncomeTaxBP: taxBP, YieldSimpleYears: req.YieldSimpleYears,
		ExitTaxBP: exitBP,
	}); err != nil {
		writeStoreErr(w, err, http.StatusBadRequest)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleDeleteFundCatalog(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	if err := s.st.DeleteFund(r.Context(), id); err != nil {
		writeStoreErr(w, err, http.StatusBadRequest)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// --- сертифікати фондів ---
