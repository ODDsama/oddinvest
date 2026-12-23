// GET /api/balancer?amount=&currency=&level= — «Балансир»: куди піде сума,
// що стане з частками й коли портфель вирівняється.
// GET /api/month-split — той самий поділ по надходженнях поточного місяця.
// Обидва — у engine/balancer.go; тут розбір запиту.

package api

import (
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/ODDsama/oddinvest/internal/domain"
	"github.com/ODDsama/oddinvest/internal/engine"
)

func (s *Server) handleBalancer(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	cur := strings.ToUpper(strings.TrimSpace(q.Get("currency")))
	if cur == "" {
		cur = "UAH"
	}
	amount, level := int64(-1), -1.0
	if v := strings.TrimSpace(q.Get("amount")); v != "" {
		n, err := domain.ParseDecimalToMinor(v, cur)
		if err != nil || n < 0 {
			writeErr(w, http.StatusBadRequest, engine.BadRequestf("сума: %q — потрібне невідʼємне число", v))
			return
		}
		amount = n
	}
	if v := strings.TrimSpace(q.Get("level")); v != "" {
		f, err := strconv.ParseFloat(v, 64)
		if err != nil || !(f >= 0 && f <= 100) {
			writeErr(w, http.StatusBadRequest, engine.BadRequestf("повзунок: %q — потрібне число від 0 до 100", v))
			return
		}
		level = f / 100
	}
	doc, err := s.Balancer(r.Context(), time.Now(), amount, cur, level)
	if err == nil {
		err = s.Present(r.Context(), doc)
	}
	if err != nil {
		writeStoreErr(w, err, http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusOK, doc)
}

func (s *Server) handleMonthSplit(w http.ResponseWriter, r *http.Request) {
	doc, err := s.MonthSplit(r.Context(), time.Now())
	if err == nil {
		err = s.Present(r.Context(), doc)
	}
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, doc)
}
