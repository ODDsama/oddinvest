// GET /api/journal — усі записи портфеля однією стрічкою, з пошуком.
// Що в неї входить і чому сума рахується тут, а не в браузері, —
// engine/journal.go.
//
//	q=…            слово, сума, ISIN, банк, нотатка
//	kind=, place=  вид і установа
//	from=, to=     дні операції, включно
//	schedule=1     додати пораховані виплати
//	repeats=1      лише схожі на повтор
//	sort=added     спершу внесені останніми
//	limit=         скільки рядків віддати; підсумок завжди про все знайдене
//
// Без Present: суми у валюті самого запису, валюта звітності їх не чіпає.

package api

import (
	"errors"
	"net/http"
	"strconv"
	"time"

	"github.com/ODDsama/oddinvest/internal/domain"
	"github.com/ODDsama/oddinvest/internal/engine"
)

const journalLimit = 200

func (s *Server) handleJournal(w http.ResponseWriter, r *http.Request) {
	v := r.URL.Query()
	q := engine.JournalQuery{Text: v.Get("q"), Kind: v.Get("kind"), Place: v.Get("place"),
		Schedule: v.Get("schedule") == "1", Repeats: v.Get("repeats") == "1",
		ByAdded: v.Get("sort") == "added", Limit: journalLimit}
	for name, dst := range map[string]*domain.Date{"from": &q.From, "to": &q.To} {
		if raw := v.Get(name); raw != "" {
			d, err := domain.ParseDate(raw)
			if err != nil {
				writeErr(w, http.StatusBadRequest, err)
				return
			}
			*dst = d
		}
	}
	if raw := v.Get("limit"); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 1 {
			writeErr(w, http.StatusBadRequest, errors.New("limit — додатне ціле число"))
			return
		}
		q.Limit = n
	}
	doc, err := s.Journal(r.Context(), time.Now(), q)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, doc)
}
