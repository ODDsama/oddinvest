// GET /api/goal-shift — чи зсунулась прогнозна дата мети проти записаної
// місяць, квартал і рік тому, і через що. Поведінку читати в
// engine/goal_shift.go. Грошей у відповіді немає, самі дати й місяці, тож
// презентер тут ні до чого.
//
// Окремий маршрут, а не поле документа стану: довід той самий, що при
// /api/outlook — кожне вікно це пʼять прогонів моделі, а документ збирається
// на кожен запис і їде в MQTT.

package api

import (
	"net/http"
	"time"
)

func (s *Server) handleGoalShift(w http.ResponseWriter, r *http.Request) {
	doc, err := s.GoalShift(r.Context(), time.Now())
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, doc)
}
