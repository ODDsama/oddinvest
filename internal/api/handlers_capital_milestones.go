// Проміжні цілі капіталу: рубежі дорогою до мети (міграція 0074).

package api

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"

	money "github.com/Rhymond/go-money"

	"github.com/ODDsama/oddinvest/internal/domain"
	"github.com/ODDsama/oddinvest/internal/engine"
	"github.com/ODDsama/oddinvest/internal/store"
)

type capitalMilestoneReq struct {
	Name     string `json:"name"`
	Amount   string `json:"amount"` // десятковим, у валюті рубежу
	Currency string `json:"currency"`
	DueDate  string `json:"due_date"` // порожньо = без дати
}

func capitalMilestoneFromReq(r *http.Request) (store.CapitalMilestone, error) {
	var req capitalMilestoneReq
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		return store.CapitalMilestone{}, err
	}
	cur := cmp.Or(strings.TrimSpace(req.Currency), money.UAH)
	// Валюта без курсу дала б рубіж, який мовчки ні з чим не порівнюється.
	if !slices.Contains([]string{money.UAH, money.USD, money.EUR}, cur) {
		return store.CapitalMilestone{}, fmt.Errorf("невідома валюта %q", cur)
	}
	minor, err := domain.ParseDecimalToMinor(req.Amount, cur)
	if err != nil {
		return store.CapitalMilestone{}, err
	}
	if minor <= 0 {
		return store.CapitalMilestone{}, errors.New("сума проміжної цілі має бути більшою за нуль")
	}
	m := store.CapitalMilestone{Name: strings.TrimSpace(req.Name), Amount: minor, Currency: cur}
	if d := strings.TrimSpace(req.DueDate); d != "" {
		if m.DueDate, err = domain.ParseDate(d); err != nil {
			return store.CapitalMilestone{}, err
		}
	}
	return m, nil
}

func (s *Server) handleAddCapitalMilestone(w http.ResponseWriter, r *http.Request) {
	m, err := capitalMilestoneFromReq(r)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	id, err := s.st.AddCapitalMilestone(r.Context(), m)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]int64{"id": id})
}

func (s *Server) handleUpdateCapitalMilestone(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	m, err := capitalMilestoneFromReq(r)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	m.ID = id
	if err := s.st.UpdateCapitalMilestone(r.Context(), m); err != nil {
		writeStoreErr(w, err, http.StatusBadRequest)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleDeleteCapitalMilestone(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	if err := s.st.DeleteCapitalMilestone(r.Context(), id); err != nil {
		writeStoreErr(w, err, http.StatusBadRequest)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// handleListCapitalMilestones віддає СИРІ рубежі — те, що ввів
// користувач, для форм правки. Пораховане (прогрес, темп, коли) живе в
// /api/summary (capital_milestones), і другого джерела тут немає навмисно.
func (s *Server) handleListCapitalMilestones(w http.ResponseWriter, r *http.Request) {
	list, err := s.st.ListCapitalMilestones(r.Context())
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	type rowJSON struct {
		ID      int64            `json:"id"`
		Name    string           `json:"name"`
		Amount  engine.MoneyJSON `json:"amount"`
		DueDate string           `json:"due_date"`
	}
	out := make([]rowJSON, 0, len(list))
	for _, m := range list {
		out = append(out, rowJSON{m.ID, m.Name,
			engine.ToMoneyJSON(money.New(m.Amount, m.Currency)), string(m.DueDate)})
	}
	writeJSON(w, http.StatusOK, out)
}
