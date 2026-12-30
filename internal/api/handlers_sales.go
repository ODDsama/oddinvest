// Продажі паперів до погашення.

package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"slices"

	"github.com/ODDsama/oddinvest/internal/domain"
	"github.com/ODDsama/oddinvest/internal/engine"
	"github.com/ODDsama/oddinvest/internal/store"
	money "github.com/Rhymond/go-money"
)

type saleReq struct {
	LotID    int64  `json:"lot_id"`
	SaleDate string `json:"sale_date"`
	Qty      int64  `json:"qty"`
	Clean    string `json:"clean_per_bond"`
	Accrued  string `json:"accrued"` // сумарний НКД, опційно
	Currency string `json:"currency"`
	Rate     string `json:"rate"` // курс брокера, коли ціна й НКД у гривні; опційно
	Note     string `json:"note"`
}

// saleFromReq — розбір тіла запиту в продаж. Спільний для POST і PUT,
// за тією ж причиною, що й lotFromReq: дві копії правил (дата, валюта,
// НКД) розійшлись би, і редагування почало б приймати не те, що
// створення.
//
// Метод, бо масштаб ціни залежить від паперу, а папір знає лише лот.
//
// id — який продаж правлять, 0 — новий: про ціну, що не змінилась, правка не
// перепитує.
func (s *Server) saleFromReq(r *http.Request, req saleReq, id int64) (domain.Sale, error) {
	ctx := r.Context()
	var out domain.Sale
	sd, err := pastDate("дата продажу", req.SaleDate)
	if err != nil {
		return out, err
	}
	lot, err := s.lotByID(ctx, req.LotID)
	if err != nil {
		return out, err
	}
	if sd.Before(lot.BuyDate) {
		return out, engine.BadRequestf("лот куплено %s, а продаж — %s", lot.BuyDate, sd)
	}
	clean, accrued, err := s.bondPrice(ctx, lot.ISIN, req.Currency, req.Rate, req.Clean, req.Accrued)
	if err != nil {
		return out, err
	}
	if accrued == nil {
		accrued = money.New(0, clean.Currency().Code)
	}
	if accrued.IsNegative() {
		return out, engine.BadRequestf("накопичений купон не буває відʼємним")
	}
	b, err := s.st.GetBond(ctx, lot.ISIN)
	if err != nil {
		return out, err
	}
	// Сам день погашення — теж пізно: гроші за весь лот уже прийшли, і продаж
	// порахував би їх удруге.
	if b != nil && !sd.Before(b.Maturity) {
		return out, engine.BadRequestf("%s погашено %s, а продаж — %s", lot.ISIN, b.Maturity, sd)
	}
	sales, err := s.st.ListSales(ctx)
	if err != nil {
		return out, err
	}
	out = domain.Sale{ID: id, LotID: req.LotID, SaleDate: sd, Qty: req.Qty,
		CleanPerBond: clean, Accrued: accrued, Note: req.Note}
	ask := bondPriceDoubts(b, clean)
	if id != 0 {
		i := slices.IndexFunc(sales, func(sl domain.Sale) bool { return sl.ID == id })
		if i < 0 {
			return out, fmt.Errorf("продаж: %w", store.ErrNotFound)
		}
		ask = ask.except(bondPriceDoubts(b, sales[i].CleanPerBond))
		sales = slices.Delete(sales, i, i+1)
	}
	rate, err := s.rateDoubts(ctx, clean.Currency().Code, req.Rate, sd)
	if err != nil {
		return out, err
	}
	// Відмова — раніше за питання: інакше на продаж понад лот людина спершу
	// відповідала б «Записати», а тоді чула б, що не можна.
	if _, err := s.st.SaleFits(ctx, out); err != nil {
		return out, err
	}
	short, err := s.saleDoubts(ctx, append(sales, out))
	if err != nil {
		return out, err
	}
	return out, slices.Concat(ask, rate, short).ask(r)
}

func (s *Server) handleAddSale(w http.ResponseWriter, r *http.Request) {
	var req saleReq
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	sale, err := s.saleFromReq(r, req, 0)
	if err != nil {
		writeStoreErr(w, err, http.StatusBadRequest)
		return
	}
	id, err := s.st.AddSale(r.Context(), sale)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]int64{"id": id})
}

// handleUpdateSale — виправлення вже записаного продажу.
//
// Доти продаж був єдиною операцією, яку не можна ні виправити, ні
// скасувати: у роутері стояли самі POST і GET. А помилка в ньому не
// косметична — від кількості й ціни залежать і реалізований результат,
// і залишок лота, і XIRR, тобто рівно ті числа, заради яких застосунок
// існує. Перерахувати їх «в голові» не можна: вони зводяться з усієї
// історії.
func (s *Server) handleUpdateSale(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	var req saleReq
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	sale, err := s.saleFromReq(r, req, id)
	if err != nil {
		writeStoreErr(w, err, http.StatusBadRequest)
		return
	}
	if err := s.st.UpdateSale(r.Context(), sale); err != nil {
		writeStoreErr(w, err, http.StatusBadRequest)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleDeleteSale(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	sales, err := s.st.ListSales(r.Context())
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	short, err := s.saleDoubts(r.Context(), slices.DeleteFunc(sales, func(sl domain.Sale) bool { return sl.ID == id }))
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	if err := short.ask(r); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	if err := s.st.DeleteSale(r.Context(), id); err != nil {
		writeStoreErr(w, err, http.StatusBadRequest)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleListSales(w http.ResponseWriter, r *http.Request) {
	sales, err := s.st.ListSales(r.Context())
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	lots, err := s.st.ListLots(r.Context())
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	lotByID := map[int64]domain.Lot{}
	isins := []string{}
	for _, l := range lots {
		lotByID[l.ID] = l
		isins = append(isins, l.ISIN)
	}
	pays, err := s.st.PaymentsFor(r.Context(), isins)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	type saleJSON struct {
		ID       int64            `json:"id"`
		LotID    int64            `json:"lot_id"`
		ISIN     string           `json:"isin"`
		SaleDate string           `json:"sale_date"`
		Qty      int64            `json:"qty"`
		Clean    engine.MoneyJSON `json:"clean_per_bond"`
		Accrued  engine.MoneyJSON `json:"accrued"`
		Result   engine.MoneyJSON `json:"realized_result"`
		// Нотатка — щоб правка в рядку (bonds.js) могла надіслати її назад:
		// PUT замінює продаж цілком, і без неї виправлена ціна стирала б
		// нотатку.
		Note string `json:"note,omitempty"`
	}
	out := make([]saleJSON, 0, len(sales))
	for _, sl := range sales {
		lot := lotByID[sl.LotID]
		res, err := domain.RealizedResult(lot, sl, pays)
		if err != nil {
			writeErr(w, http.StatusInternalServerError, err)
			return
		}
		out = append(out, saleJSON{sl.ID, sl.LotID, lot.ISIN, string(sl.SaleDate),
			sl.Qty, engine.UnitMoneyJSON(sl.CleanPerBond, lot.ISIN), engine.ToMoneyJSON(sl.Accrued), engine.ToMoneyJSON(res),
			sl.Note})
	}
	writeJSON(w, http.StatusOK, out)
}
