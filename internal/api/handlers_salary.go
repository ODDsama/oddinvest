// GET /api/salary — «Зарплата з портфеля»: дохід по місяцях на рік наперед і
// папери, якими його можна вирівняти. Поведінку читати в engine/salary.go.
//
// Окремий маршрут, а не поле документа стану: перелік паперів потрібен одній
// сторінці, а документ їде в MQTT і в знімок.

package api

import (
	"net/http"
	"time"
)

func (s *Server) handleSalary(w http.ResponseWriter, r *http.Request) {
	doc, err := s.Salary(r.Context(), time.Now())
	if err == nil {
		err = s.Present(r.Context(), doc)
	}
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, doc)
}
