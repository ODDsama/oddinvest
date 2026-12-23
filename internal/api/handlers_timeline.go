// GET /api/timeline — «Машина часу»: минуле з журналів, сьогодні й прогноз
// однією стрічкою. Поведінку читати в engine/timeline.go.
//
// Без презентера, як і /api/position-history: розрахунок одразу у валюті
// звітності, бо кожен внесок потрібен курсом свого дня.

package api

import (
	"net/http"
	"time"
)

func (s *Server) handleTimeline(w http.ResponseWriter, r *http.Request) {
	doc, err := s.Timeline(r.Context(), time.Now())
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, doc)
}
