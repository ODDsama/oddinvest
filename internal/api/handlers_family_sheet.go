// GET /api/family-sheet — аркуш для близьких. Поведінку й довід, чому без
// презентера (суми у валюті договору, підсумок у гривні), читати в
// engine/family_sheet.go. Примітки власника їдуть окремо, налаштуванням
// family_notes: сервер їх не читає.

package api

import (
	"net/http"
	"time"
)

func (s *Server) handleFamilySheet(w http.ResponseWriter, r *http.Request) {
	doc, err := s.FamilySheet(r.Context(), time.Now())
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, doc)
}
