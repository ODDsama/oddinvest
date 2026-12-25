// GET /api/timeline?contrib=flat|indexed — «Машина часу»: минуле з журналів, сьогодні й прогноз
// однією стрічкою. Поведінку читати в engine/timeline.go.
//
// Без презентера, як і /api/position-history: розрахунок одразу у валюті
// звітності, бо кожен внесок потрібен курсом свого дня.
//
// contrib — що далі з місячним внеском: та сама сума в гривні (flat, типово)
// чи росте разом із курсом (indexed). Чуже значення — 400, як у /api/outlook.

package api

import (
	"errors"
	"net/http"
	"time"
)

func (s *Server) handleTimeline(w http.ResponseWriter, r *http.Request) {
	contrib := r.URL.Query().Get("contrib")
	if contrib != "" && contrib != "flat" && contrib != "indexed" {
		writeErr(w, http.StatusBadRequest, errors.New("contrib буває flat або indexed"))
		return
	}
	doc, err := s.Timeline(r.Context(), time.Now(), contrib == "indexed")
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, doc)
}
