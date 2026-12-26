// GET /api/need?amount=&currency=&by=&bid= — «Потрібні гроші»: звідки
// найдешевше дістати суму. Поведінку читати в engine/need.go.
//
// bid повторюється: «ISIN|брокер=ціна» — скільки брокер дає за один папір.
// Запитом, а не записом: ціна живе годину, рядок у базі — вічно (той самий
// довід, що при POST /api/switch).

package api

import (
	"net/http"
	"strings"
	"time"

	"github.com/ODDsama/oddinvest/internal/domain"
	"github.com/ODDsama/oddinvest/internal/engine"
)

func (s *Server) handleNeed(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	in := engine.NeedQuery{Amount: -1, Currency: strings.ToUpper(strings.TrimSpace(q.Get("currency"))),
		Bids: map[string]string{}}
	if in.Currency == "" {
		in.Currency = "UAH"
	}
	if v := strings.TrimSpace(q.Get("amount")); v != "" {
		n, err := domain.ParseDecimalToMinor(v, in.Currency)
		if err != nil || n < 0 {
			writeErr(w, http.StatusBadRequest, engine.BadRequestf("сума: %q — потрібне невідʼємне число", v))
			return
		}
		in.Amount = n
	}
	if v := strings.TrimSpace(q.Get("by")); v != "" {
		if in.By = domain.Date(v); !in.By.Valid() {
			writeErr(w, http.StatusBadRequest, engine.BadRequestf("дата: %q — потрібна РРРР-ММ-ДД", v))
			return
		}
	}
	for _, v := range q["bid"] {
		i := strings.LastIndex(v, "=")
		if i <= 0 {
			writeErr(w, http.StatusBadRequest, engine.BadRequestf("ціна: %q — потрібно ISIN|брокер=ціна", v))
			return
		}
		in.Bids[v[:i]] = strings.TrimSpace(v[i+1:])
	}
	doc, err := s.Need(r.Context(), time.Now(), in)
	if err == nil {
		err = s.Present(r.Context(), doc)
	}
	if err != nil {
		writeCalcErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, doc)
}
