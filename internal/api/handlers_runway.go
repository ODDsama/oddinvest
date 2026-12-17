// GET /api/runway?lost=<id потоку> — на скільки вистачить грошей, якщо зникне
// дохід, і в якому порядку їх діставати. Без lost зникає весь дохід.
// Поведінку читати в engine/runway.go.
//
// Окремий маршрут, а не поле документа стану: довід той самий, що при
// /api/fx-shock — питання з параметром, а документ їде в MQTT і в знімок.

package api

import (
	"errors"
	"net/http"
	"strconv"
	"time"

	"github.com/ODDsama/oddinvest/internal/engine"
)

func (s *Server) handleRunway(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	lost := int64(0)
	if q := r.URL.Query().Get("lost"); q != "" {
		v, err := strconv.ParseInt(q, 10, 64)
		if err != nil {
			writeErr(w, http.StatusBadRequest, engine.ErrRunwayIncome)
			return
		}
		lost = v
	}
	doc, err := s.Runway(ctx, time.Now(), lost)
	if errors.Is(err, engine.ErrRunwayIncome) {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	if err == nil {
		err = s.Present(ctx, doc)
	}
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, doc)
}
