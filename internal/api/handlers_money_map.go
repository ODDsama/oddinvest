// GET /api/money-map — «Карта грошей»: капітал за видом, валютою й
// установою, аж до паперу. Поведінку читати в engine/money_map.go.

package api

import (
	"net/http"
	"time"
)

func (s *Server) handleMoneyMap(w http.ResponseWriter, r *http.Request) {
	doc, err := s.MoneyMap(r.Context(), time.Now())
	if err == nil {
		err = s.Present(r.Context(), doc)
	}
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, doc)
}
