// Операції з сертифікатами фондів (купівля, продаж, дивіденди).

package api

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/ODDsama/oddinvest/internal/domain"
	"github.com/ODDsama/oddinvest/internal/engine"
	"github.com/ODDsama/oddinvest/internal/store"
	money "github.com/Rhymond/go-money"
)

type fundOpReq struct {
	Date     string `json:"date"`
	Fund     string `json:"fund"`
	Kind     string `json:"kind"` // buy | sell | dividend
	Qty      int64  `json:"qty"`
	Amount   string `json:"amount"`
	Tax      string `json:"tax"`
	Currency string `json:"currency"`
	Broker   string `json:"broker"`
	Note     string `json:"note"`
}

func fundOpFromReq(req fundOpReq) (domain.FundOp, error) {
	var out domain.FundOp
	d := domain.NewDate(time.Now())
	if req.Date != "" {
		var err error
		if d, err = pastDate("дата операції", req.Date); err != nil {
			return out, err
		}
	}
	kind := domain.FundOpKind(strings.TrimSpace(req.Kind))
	switch kind {
	case domain.FundBuy, domain.FundSell, domain.FundDividend:
	default:
		return out, fmt.Errorf("kind має бути buy, sell або dividend, маємо %q", req.Kind)
	}
	if strings.TrimSpace(req.Fund) == "" {
		return out, errors.New("вкажіть фонд")
	}
	cur := cmp.Or(req.Currency, money.UAH)
	amount, err := domain.ParseDecimalToMinor(req.Amount, cur)
	if err != nil {
		return out, fmt.Errorf("сума: %w", err)
	}
	if amount <= 0 {
		return out, errors.New("сума має бути більшою за нуль")
	}
	var tax int64
	if strings.TrimSpace(req.Tax) != "" {
		if tax, err = domain.ParseDecimalToMinor(req.Tax, cur); err != nil {
			return out, fmt.Errorf("податок: %w", err)
		}
		if tax < 0 || tax > amount {
			return out, errors.New("податок має бути від нуля до суми операції")
		}
	}
	// Кількість обов'язкова для купівлі й продажу і безглузда для
	// дивіденда: він нараховується на позицію, а не на штуки.
	if kind == domain.FundDividend {
		req.Qty = 0
	} else if req.Qty <= 0 {
		return out, errors.New("кількість сертифікатів має бути більшою за нуль")
	}
	return domain.FundOp{Date: d, Fund: strings.TrimSpace(req.Fund), Kind: kind,
		Qty: req.Qty, Amount: amount, Tax: tax, Currency: cur,
		Broker: strings.TrimSpace(req.Broker), Note: req.Note}, nil
}

func (s *Server) handleFundOps(w http.ResponseWriter, r *http.Request) {
	ops, err := s.st.ListFundOps(r.Context())
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	type row struct {
		ID     int64            `json:"id"`
		Date   string           `json:"date"`
		Fund   string           `json:"fund"`
		Kind   string           `json:"kind"`
		Qty    int64            `json:"qty,omitempty"`
		Amount engine.MoneyJSON `json:"amount"`
		Tax    engine.MoneyJSON `json:"tax,omitempty"`
		Broker string           `json:"broker,omitempty"`
		Note   string           `json:"note,omitempty"`
		// PairID — друга нога конвертації: питання перед видаленням мусить
		// сказати, що зникне й вона (store.DeleteFundOp видаляє обидві).
		PairID int64 `json:"pair_id,omitempty"`
	}
	out := make([]row, 0, len(ops))
	for _, op := range ops {
		out = append(out, row{ID: op.ID, Date: string(op.Date), Fund: op.Fund,
			Kind: string(op.Kind), Qty: op.Qty,
			Amount: engine.ToMoneyJSON(money.New(op.Amount, op.Currency)),
			Tax:    engine.ToMoneyJSON(money.New(op.Tax, op.Currency)),
			Broker: op.Broker, Note: op.Note, PairID: op.PairID})
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleAddFundOp(w http.ResponseWriter, r *http.Request) {
	var req fundOpReq
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	op, err := fundOpFromReq(req)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	if err := s.manualFundOpAllowed(r, op.Broker); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	// Назва — одразу з довідника: «інжур», набраний замість «Інжур», ліг би в той
	// самий фонд, а залишок і рейтинг шукають його за точною назвою.
	if op.Fund, err = s.st.FundName(r.Context(), op.Fund); err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	now := time.Now()
	if op.Kind == domain.FundSell {
		ops, err := s.st.ListFundOps(r.Context())
		if err != nil {
			writeErr(w, http.StatusInternalServerError, err)
			return
		}
		// Лише для нового запису: фонд із діркою в журналі показують навмисно
		// (FundPosition.Short), і правка його рядка не мусить спершу її латати.
		// І на сьогодні теж: проданого пізніше вдруге не продати.
		if have := min(fundQtyOn(ops, op.Fund, op.Date), fundQtyOn(ops, op.Fund, domain.NewDate(now))); op.Qty > have {
			writeErr(w, http.StatusBadRequest,
				engine.BadRequestf("продаєш %d, а сертифікатів «%s» на %s лишалось %d", op.Qty, op.Fund, op.Date, have))
			return
		}
	}
	// Рішенням вважаємо лише КУПІВЛЮ: продаж і дивіденд помічник не
	// радить, тож питання «чи послухався» до них не ставиться. Виписка
	// сюди не заходить — вона пише через сховище (handlers_import.go), і
	// саме тому пачка операцій заднім числом не засмічує журнал.
	var snap engine.DecisionSnapshot
	if op.Kind == domain.FundBuy {
		snap = s.TakeDecisionSnapshot(r.Context(), now, store.BuyFund, op.Fund)
	}
	id, err := s.st.AddFundOp(r.Context(), op)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	s.SaveDecision(r.Context(), snap, now, store.BuyFund, op.Fund,
		money.New(op.Amount, op.Currency), id, op.Note)
	writeJSON(w, http.StatusCreated, map[string]int64{"id": id})
}

// fundQtyOn — скільки сертифікатів фонду було на дату, за журналом.
func fundQtyOn(ops []domain.FundOp, fund string, on domain.Date) int64 {
	upTo := slices.DeleteFunc(slices.Clone(ops), func(o domain.FundOp) bool { return o.Date.After(on) })
	if p := domain.FundPositions(upTo, nil)[fund]; p != nil {
		return p.Qty
	}
	return 0
}

// manualFundOpAllowed — чи можна записати операцію фонду РУКАМИ на цього
// брокера.
//
// Правило одне: руками не пишуть туди, куди пише виписка (brokers.entry,
// 0072). Рядок, набраний рукою, виписка принесла б ще раз, і дедуплікація
// імпорту його не впізнала б, щойно сума чи дата розійдуться на копійку або
// день. Доти правило трималось тим, що форми додавання не було зовсім; з
// другим брокером (без виписки) форма з'явилась, і заборона переїхала сюди —
// на бекенд, бо форма лише ховає такого брокера зі списку, а POST можна
// надіслати й повз неї.
//
// Брокер обов'язковий з тієї ж причини: операція без брокера обходила б
// перевірку, а в концентрації «в одній установі» лягала б нікуди.
//
// Назви порівнюються без регістру: «Inzhur», заведений новим брокером поруч
// з «inzhur», інакше був би готовим обходом. Правки (PUT) це не стосується —
// виправити податок у рядку виписки можна, як і раніше.
func (s *Server) manualFundOpAllowed(r *http.Request, broker string) error {
	if broker == "" {
		return errors.New("вкажіть брокера")
	}
	list, err := s.st.ListBrokers(r.Context())
	if err != nil {
		return err
	}
	for _, b := range list {
		if b.Entry == store.BrokerEntryStatement && strings.EqualFold(b.Name, broker) {
			return fmt.Errorf("операції брокера %q приносить виписка — руками їх не вносять", b.Name)
		}
	}
	return nil
}

func (s *Server) handleUpdateFundOp(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	var req fundOpReq
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	op, err := fundOpFromReq(req)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	op.ID = id
	if err := s.st.UpdateFundOp(r.Context(), op); err != nil {
		writeStoreErr(w, err, http.StatusBadRequest)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleDeleteFundOp(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	if err := s.st.DeleteFundOp(r.Context(), id); err != nil {
		writeStoreErr(w, err, http.StatusInternalServerError)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// --- банківські вклади ---
