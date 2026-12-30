// Лоти ОВДП: купівля, правка, видалення, список.

package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"time"

	"github.com/ODDsama/oddinvest/internal/domain"
	"github.com/ODDsama/oddinvest/internal/engine"
	"github.com/ODDsama/oddinvest/internal/store"
)

type lotJSON struct {
	ID        int64            `json:"id"`
	ISIN      string           `json:"isin"`
	Qty       int64            `json:"qty"`
	Remaining int64            `json:"remaining"`
	Price     engine.MoneyJSON `json:"price_per_bond"`
	Fee       engine.MoneyJSON `json:"fee"`
	BuyDate   string           `json:"buy_date"`
	Channel   string           `json:"channel"`
	Note      string           `json:"note"`
	IsReserve bool             `json:"is_reserve"`
	// ReserveSince — порожньо: резерв від дня купівлі.
	ReserveSince string `json:"reserve_since,omitempty"`
}

type lotReq struct {
	ISIN     string `json:"isin"`
	Qty      int64  `json:"qty"`
	Price    string `json:"price_per_bond"` // десятковий рядок
	Currency string `json:"currency"`
	Rate     string `json:"rate"` // курс брокера, коли ціна й комісія в гривні; опційно
	Fee      string `json:"fee"`  // сумарна комісія за лот, десятковий рядок; опційно
	BuyDate  string `json:"buy_date"`
	Channel  string `json:"channel"`
	Note     string `json:"note"`
	// IsReserve — папір резерву (0078): брокер викуповує без спреду.
	IsReserve bool `json:"is_reserve"`
	// ReserveSince — від якого дня (0080); порожньо — від купівлі.
	ReserveSince string `json:"reserve_since"`
}

// lotFromReq — розбір тіла запиту в лот. Спільний для POST і PUT: інакше
// дві копії правил (валюта з довідника, комісія, дата) неминуче розійшлись
// би, і редагування почало б поводитись інакше за створення.
func (s *Server) lotFromReq(r *http.Request, req lotReq) (domain.Lot, error) {
	var out domain.Lot
	if req.Qty <= 0 {
		return out, errors.New("кількість має бути більшою за нуль")
	}
	bd, err := domain.ParseDate(req.BuyDate)
	if err != nil {
		return out, err
	}
	var since domain.Date
	if req.IsReserve && req.ReserveSince != "" && req.ReserveSince != req.BuyDate {
		if since, err = domain.ParseDate(req.ReserveSince); err != nil {
			return out, err
		}
		if since.Before(bd) || since.After(domain.NewDate(time.Now())) {
			return out, errors.New("дата переведення в резерв має бути від дня купівлі до сьогодні")
		}
	}
	price, fee, err := s.bondPrice(r.Context(), req.ISIN, req.Currency, req.Rate, req.Price, req.Fee)
	if err != nil {
		return out, err
	}
	return domain.Lot{ISIN: req.ISIN, Qty: req.Qty, PricePerBond: price, Fee: fee,
		BuyDate: bd, Channel: req.Channel, Note: req.Note, IsReserve: req.IsReserve, ReserveSince: since}, nil
}

func (s *Server) handleAddLot(w http.ResponseWriter, r *http.Request) {
	var req lotReq
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	lot, err := s.lotFromReq(r, req)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	// Знімок рейтингу — ДО запису: після нього частки вже зрушені, і
	// папір, що стояв першим, опинився б п'ятим (шапка engine/decisions.go).
	now := time.Now()
	snap := s.TakeDecisionSnapshot(r.Context(), now, store.BuyBond, lot.ISIN)
	id, err := s.st.AddLot(r.Context(), lot)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	// Папір резерву — не вибір із рейтингу: його беруть за викуп, а не за
	// дохідність, і в «Ціні моїх рішень» він рахувався б помилкою.
	if cost, cerr := domain.LotCost(lot); cerr == nil && !lot.IsReserve {
		s.SaveDecision(r.Context(), snap, now, store.BuyBond, lot.ISIN, cost, id, lot.Note)
	}
	writeJSON(w, http.StatusCreated, map[string]int64{"id": id})
}

// handleUpdateLot — правка лота БЕЗ видалення. Видалити й створити заново
// не те саме: продажі посилаються на лот через lot_id, тож така «правка»
// осиротила б історію продажів.
func (s *Server) handleUpdateLot(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	var req lotReq
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	lot, err := s.lotFromReq(r, req)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	lot.ID = id
	// Не даємо зменшити кількість нижче вже проданої — інакше залишок
	// став би від'ємним, а календар виплат порахувався б на мінус.
	sales, err := s.st.ListSales(r.Context())
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	var sold int64
	for _, sl := range sales {
		if sl.LotID == id {
			sold += sl.Qty
		}
	}
	if lot.Qty < sold {
		writeErr(w, http.StatusBadRequest,
			fmt.Errorf("з лота вже продано %d паперів — кількість не може бути меншою", sold))
		return
	}
	if err := s.st.UpdateLot(r.Context(), lot); err != nil {
		writeStoreErr(w, err, http.StatusBadRequest)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleDeleteLot(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	if err := s.st.DeleteLot(r.Context(), id); err != nil {
		writeStoreErr(w, err, http.StatusInternalServerError)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleListLots(w http.ResponseWriter, r *http.Request) {
	lots, err := s.st.ListLots(r.Context())
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	sales, err := s.st.ListSales(r.Context())
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	out := make([]lotJSON, 0, len(lots))
	for _, l := range lots {
		out = append(out, lotJSON{l.ID, l.ISIN, l.Qty, domain.RemainingQtyNow(l, sales),
			engine.UnitMoneyJSON(l.PricePerBond, l.ISIN), engine.ToMoneyJSON(l.Fee), string(l.BuyDate), l.Channel, l.Note, l.IsReserve, string(l.ReserveSince)})
	}
	writeJSON(w, http.StatusOK, out)
}
