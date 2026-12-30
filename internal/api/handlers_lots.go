// Лоти ОВДП: купівля, правка, видалення, список.

package api

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"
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
	// FromReserve — з якого місця резерву взято гроші; порожньо — за нові.
	FromReserve string `json:"from_reserve,omitempty"`
	// Maturity — погашення паперу за довідником. У проданого чи погашеного
	// позиції вже немає, тож спитати про дату більше нема в кого.
	Maturity string `json:"maturity,omitempty"`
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
	// FromReserve — лише в нового лота: куплено за готівку резерву.
	FromReserve *fromReserveReq `json:"from_reserve"`
}

// lotFromReq — розбір тіла запиту в лот. Спільний для POST і PUT: інакше
// дві копії правил (валюта з довідника, комісія, дата) неминуче розійшлись
// би, і редагування почало б поводитись інакше за створення.
//
// id — який лот правлять, 0 — новий: у правки свої відмови (lotKeepsSales), а
// про те, що не змінилось, вона не перепитує.
//
// Рух — зняття готівки резерву на новий лот, nil — куплено за нові гроші.
func (s *Server) lotFromReq(r *http.Request, req lotReq, id int64) (domain.Lot, *store.ReserveOp, error) {
	ctx := r.Context()
	var out domain.Lot
	isin := strings.ToUpper(strings.TrimSpace(req.ISIN))
	if isin == "" {
		return out, nil, errors.New("впиши ISIN паперу")
	}
	if req.Qty <= 0 {
		return out, nil, errors.New("кількість має бути більшою за нуль")
	}
	bd, err := domain.ParseDate(req.BuyDate)
	if err != nil {
		return out, nil, err
	}
	today := domain.NewDate(time.Now())
	var since domain.Date
	if req.IsReserve && req.ReserveSince != "" && req.ReserveSince != req.BuyDate {
		if since, err = domain.ParseDate(req.ReserveSince); err != nil {
			return out, nil, err
		}
		if since.Before(bd) || since.After(today) {
			return out, nil, errors.New("дата переведення в резерв має бути від дня купівлі до сьогодні")
		}
	}
	price, fee, err := s.bondPrice(ctx, isin, req.Currency, req.Rate, req.Price, req.Fee)
	if err != nil {
		return out, nil, err
	}
	channel, err := s.st.BrokerName(ctx, req.Channel)
	if err != nil {
		return out, nil, err
	}
	lot := domain.Lot{ID: id, ISIN: isin, Qty: req.Qty, PricePerBond: price, Fee: fee,
		BuyDate: bd, Channel: channel, Note: req.Note, IsReserve: req.IsReserve, ReserveSince: since}
	b, err := s.bondLife(ctx, isin)
	if err != nil {
		return out, nil, err
	}
	ask, err := checkLot(lot, b, today)
	if err != nil {
		return out, nil, err
	}
	if b != nil && since != "" && !since.Before(b.Maturity) {
		return out, nil, engine.BadRequestf("%s погашено %s, а переведено в резерв — %s: переводити вже нічого", isin, b.Maturity, since)
	}
	cost, err := domain.LotCost(lot)
	if err != nil {
		return out, nil, err
	}
	var from *store.ReserveOp
	var short doubts
	if id != 0 {
		saved, err := s.lotByID(ctx, id)
		if err != nil {
			return out, nil, err
		}
		sales, err := s.st.ListSales(ctx)
		if err != nil {
			return out, nil, err
		}
		if err := lotKeepsSales(lot, saved, sales); err != nil {
			return out, nil, err
		}
		if b, err = s.st.GetBond(ctx, saved.ISIN); err != nil {
			return out, nil, err
		}
		was, _ := checkLot(saved, b, today) //nolint:errcheck // відмови нова версія лота вже пройшла
		ask = ask.except(was)
		if short, err = s.respendReserve(ctx, spendKey{lot: id}, cost, bd, nil, &lot); err != nil {
			return out, nil, err
		}
	} else {
		if req.FromReserve != nil && strings.TrimSpace(req.Rate) != "" {
			// Заплачено гривнею, а лот тримає лише валютну вартість: зняття за
			// нею не мало б звідки взяти гривневу суму після правки.
			return out, nil, engine.BadRequestf("за курсом брокера заплачено гривнею — запиши лот за нові гроші, а гривню зніми в журналі резерву")
		}
		fresh := lot
		fresh.ID = newRecord
		if from, short, err = s.spendReserve(ctx, req.FromReserve, spendKey{lot: fresh.ID}, cost, bd, nil, &fresh); err != nil {
			return out, nil, err
		}
	}
	rate, err := s.rateDoubts(ctx, price.Currency().Code, req.Rate, bd)
	if err != nil {
		return out, nil, err
	}
	return lot, from, slices.Concat(ask, rate, short).ask(r)
}

func (s *Server) handleAddLot(w http.ResponseWriter, r *http.Request) {
	var req lotReq
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	lot, from, err := s.lotFromReq(r, req, 0)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	// Знімок рейтингу — ДО запису: після нього частки вже зрушені, і
	// папір, що стояв першим, опинився б п'ятим (шапка engine/decisions.go).
	now := time.Now()
	snap := s.TakeDecisionSnapshot(r.Context(), now, store.BuyBond, lot.ISIN)
	id, err := s.st.AddLotFrom(r.Context(), lot, from)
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
	lot, _, err := s.lotFromReq(r, req, id)
	if err != nil {
		writeStoreErr(w, err, http.StatusBadRequest)
		return
	}
	if err := s.st.UpdateLot(r.Context(), lot); err != nil {
		writeStoreErr(w, err, http.StatusBadRequest)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// bondLife — папір із довідника, строк якого скінчився того дня, коли погашення
// прийшло насправді. Відмічене раніше за графік — такий самий кінець: купленого після
// нього вже нічим не погасять, а продане порахувало б ті самі гроші вдруге.
func (s *Server) bondLife(ctx context.Context, isin string) (*domain.Bond, error) {
	b, err := s.st.GetBond(ctx, isin)
	if err != nil || b == nil {
		return b, err
	}
	marks, err := s.st.PaymentMarkDays(ctx)
	b.Maturity = cmp.Or(marks.Early(isin, b.Maturity), b.Maturity)
	return b, err
}

// lotByID — збережений лот: у правці з ним звіряють нову версію, у продажу з
// нього беруть папір і день купівлі.
func (s *Server) lotByID(ctx context.Context, id int64) (domain.Lot, error) {
	lots, err := s.st.ListLots(ctx)
	if err != nil {
		return domain.Lot{}, err
	}
	for _, l := range lots {
		if l.ID == id {
			return l, nil
		}
	}
	return domain.Lot{}, fmt.Errorf("лот: %w", store.ErrNotFound)
}

// lotKeepsSales — правка лота, після якої його продажі лишаються правдою.
//
// Кількість нижче проданої зробила б залишок відʼємним. Інша валюта чи масштаб
// ціни (ОЗДП рахують тисячами) робить результат продажу невимірним, і разом зі
// списком продажів падала вся сторінка позицій, тобто виправити було нічим.
// Інший ISIN у тій самій валюті дозволений: одруку в папері правлять на місці, а
// продажі йдуть за лотом.
func lotKeepsSales(lot, saved domain.Lot, sales []domain.Sale) error {
	var sold int64
	for _, sl := range sales {
		if sl.LotID != lot.ID {
			continue
		}
		sold += sl.Qty
		if sl.SaleDate.Before(lot.BuyDate) {
			return fmt.Errorf("з лота є продаж від %s — купівля не може бути пізнішою", sl.SaleDate)
		}
	}
	if lot.Qty < sold {
		return fmt.Errorf("з лота вже продано %d %s — кількість не може бути меншою", sold,
			domain.Plural(int(sold), "папір", "папери", "паперів"))
	}
	if sold > 0 && (lot.PricePerBond.Currency().Code != saved.PricePerBond.Currency().Code ||
		domain.BondUnit(lot.ISIN) != domain.BondUnit(saved.ISIN)) {
		return errors.New("з лота є продажі — на папір з іншою валютою чи номіналом його не перевести, спершу видали їх")
	}
	return nil
}

func (s *Server) handleDeleteLot(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	lot, err := s.lotByID(r.Context(), id)
	if err != nil {
		writeStoreErr(w, err, http.StatusInternalServerError)
		return
	}
	ops, err := s.st.ListReserveOps(r.Context())
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	// Погашений папір резерву приніс у нього готівку, як і погашений вклад.
	lot.Qty = 0
	if err := s.askSource(r, slices.DeleteFunc(ops, func(op store.ReserveOp) bool { return op.LotID == id }), nil, &lot); err != nil {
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
	spent, err := s.spentFrom(r.Context())
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	isins := make([]string, 0, len(lots))
	for _, l := range lots {
		isins = append(isins, l.ISIN)
	}
	bonds, err := s.st.BondsFor(r.Context(), isins)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	out := make([]lotJSON, 0, len(lots))
	for _, l := range lots {
		out = append(out, lotJSON{l.ID, l.ISIN, l.Qty, domain.RemainingQtyNow(l, sales),
			engine.UnitMoneyJSON(l.PricePerBond, l.ISIN), engine.ToMoneyJSON(l.Fee), string(l.BuyDate), l.Channel, l.Note, l.IsReserve, string(l.ReserveSince),
			spent[spendKey{lot: l.ID}], string(bonds[l.ISIN].Maturity)})
	}
	writeJSON(w, http.StatusOK, out)
}
