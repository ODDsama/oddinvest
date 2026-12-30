// Резерв («матрац») — гроші на чорний день.
//
// Окремо від handlers_cash.go навмисно, хоч форма запиту майже та сама:
// там рух коштів НА РАХУНКАХ БРОКЕРІВ, тобто грошей, які чекають на
// вкладення, а тут — грошей, які вкладати не збираються. Злиття цих двох
// журналів зробило б резерв купівельною спроможністю, і помічник
// реінвесту запропонував би купити папір за аварійні гроші.

package api

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/ODDsama/oddinvest/internal/domain"
	"github.com/ODDsama/oddinvest/internal/engine"
	"github.com/ODDsama/oddinvest/internal/settings"
	"github.com/ODDsama/oddinvest/internal/store"
	money "github.com/Rhymond/go-money"
)

type reserveReq struct {
	Date     string `json:"date"`
	Amount   string `json:"amount"` // десятковий; + відклав, − узяв
	Currency string `json:"currency"`
	// Bank — установа з довідника брокерів (0069); порожньо = готівка,
	// сейф, тобто ні за ким. Нова назва заводить брокера, як у вкладу.
	Bank  string `json:"bank"`
	Place string `json:"place"`
	Note  string `json:"note"`
	// Loan — це ЗНЯТТЯ є позикою в самого себе (0057): поверну з
	// відсотком, і доти ціль подушки піднята. Діє лише на відʼємній сумі:
	// «позичити, кладучи гроші в подушку» не означає нічого.
	Loan bool `json:"loan"`
	// LoanRatePct — ставка цієї позики. Порожньо = з налаштування
	// reserve_loan_rate_pct. У позику вона йде ЗНІМКОМ, тож пізніша
	// правка налаштування її не переписує.
	LoanRatePct string `json:"loan_rate_pct"`
	LoanDue     string `json:"loan_due"`
	// LoanID — це ПОПОВНЕННЯ гасить названу позику. Порожньо (0) на
	// поповненні не означає «нічого не гасить»: без привʼязки гроші
	// розливаються по відкритих позиках у порядку узяття (довід — шапка
	// engine/state_reserve_loans.go).
	LoanID int64 `json:"loan_id"`
}

func reserveFromReq(req reserveReq) (store.ReserveOp, error) {
	d := domain.NewDate(time.Now())
	if req.Date != "" {
		var err error
		if d, err = pastDate("дата руху", req.Date); err != nil {
			return store.ReserveOp{}, err
		}
	}
	cur := cmp.Or(req.Currency, money.UAH)
	minor, err := domain.ParseDecimalToMinor(req.Amount, cur)
	if err != nil {
		return store.ReserveOp{}, fmt.Errorf("сума: %w", err)
	}
	// Нуль відхиляємо: рух на нуль нічого не змінює, але засмічує журнал і
	// зсуває «останній рух» на дату, коли насправді нічого не сталось.
	if minor == 0 {
		return store.ReserveOp{}, errors.New("сума руху не може бути нульовою")
	}
	op := store.ReserveOp{Date: d, Amount: minor, Currency: cur,
		Bank: strings.TrimSpace(req.Bank), Place: strings.TrimSpace(req.Place), Note: req.Note}
	if minor > 0 {
		op.LoanID = req.LoanID
	}
	return op, nil
}

// reserveLoanFromReq — умови позики для щойно записаного зняття.
//
// Ставка береться з налаштування, коли поле порожнє, і саме ТУТ, а не при
// читанні: у сховище вона лягає знімком, і другий раз її ніхто не питає.
func (s *Server) reserveLoanFromReq(ctx context.Context, req reserveReq, opID int64) (store.ReserveLoan, error) {
	l := store.ReserveLoan{OpID: opID, Note: req.Note}
	bp, err := parsePercentBPOpt(req.LoanRatePct)
	if err != nil {
		return l, fmt.Errorf("ставка позики: %w", err)
	}
	if bp > 0 {
		l.RateBP = bp
	} else if strings.TrimSpace(req.LoanRatePct) == "" {
		// Поле не заповнене — ставку бере налаштування. ЯВНИЙ НУЛЬ сюди не
		// потрапляє й дефолтом не підміняється: «позичаю без відсотка» —
		// теж рішення, і мовчки дописувати до нього 12% не можна.
		raw, err := s.st.AllSettings(ctx)
		if err != nil {
			return l, err
		}
		if set := settings.Load(raw); set.ReserveLoanRatePct != nil {
			l.RateBP = int64(math.Round(*set.ReserveLoanRatePct * 100))
		}
	}
	if l.RateBP < 0 {
		return l, errors.New("ставка позики не може бути відʼємною")
	}
	due, err := optDate("дата повернення", req.LoanDue)
	l.DueDate = string(due)
	return l, err
}

// fromReserveReq — місце готівки резерву (reserve.holdings), з якого взято
// гроші на новий лот, вклад чи поповнення.
type fromReserveReq struct {
	Bank  string `json:"bank"`
	Place string `json:"place"`
}

// spendKey — на що пішло зняття; у поповнення названий і його вклад.
type spendKey struct{ lot, dep, topup int64 }

// newRecord — id запису, якого ще немає: у розрахунку готівки він стоїть поруч із
// записаними й у парі зі своїм зняттям. Не відʼємний: такий у портфельної половини
// переведеного лота (engine/reserve_bonds.go).
const newRecord = math.MaxInt64

// spendReserve — зняття готівки резерву на новий запис key вартістю cost і питання,
// чи її там вистачає. from == nil — запис за нові гроші, але й він у резерві бере
// спершу погашене. deps і lot — як у ReserveCash, разом із самим записом: забутий
// вклад, уже погашений, узяте повернув.
//
// Готівка — саме ЦЬОГО місця, а не всього резерву, як в askReserve: людина щойно
// вибрала його зі списку, де поруч стояла сума.
func (s *Server) spendReserve(ctx context.Context, from *fromReserveReq, key spendKey, cost *money.Money, on domain.Date, deps []domain.Deposit, lot *domain.Lot) (*store.ReserveOp, doubts, error) {
	ops, err := s.st.ListReserveOps(ctx)
	if err != nil {
		return nil, nil, err
	}
	if from == nil {
		out, err := s.reserveDoubts(ctx, ops, deps, lot)
		return nil, out, err
	}
	op := store.ReserveOp{Date: on, Amount: -cost.Amount(), Currency: cost.Currency().Code,
		Bank: strings.TrimSpace(from.Bank), Place: strings.TrimSpace(from.Place),
		LotID: key.lot, DepositID: key.dep, TopupID: key.topup}
	was, will, err := s.ReserveCash(ctx, append(ops, op), deps, lot, nil)
	if err != nil {
		return nil, nil, err
	}
	at := engine.ReserveSpot{Bank: op.Bank, Place: op.Place, Currency: op.Currency}
	if have := was[at].Total(); have <= 0 && will[at].Total()-will[at].Rolled < have {
		return nil, nil, engine.BadRequestf("у резерві (%s) немає готівки в %s", spotName(op.Bank, op.Place), op.Currency)
	}
	return &op, append(cashDoubts(was, will, "резерву"), takenDoubts(will, "")...), nil
}

// respendReserve — чи вистачить готівки на нову вартість запису, купленого за
// неї раніше: його зняття піде за правкою, і сумою, і днем (store.updateSpending).
// deps і lot — уже з виправленим записом, як у spendReserve.
func (s *Server) respendReserve(ctx context.Context, key spendKey, cost *money.Money, on domain.Date, deps []domain.Deposit, lot *domain.Lot) (doubts, error) {
	ops, err := s.st.ListReserveOps(ctx)
	if err != nil {
		return nil, err
	}
	for i := range ops {
		op := &ops[i]
		if !op.Spends() || op.LotID != key.lot || op.DepositID != key.dep {
			continue
		}
		// Разом із вкладом у нову валюту переїхали б і його поповнення.
		if op.Currency != cost.Currency().Code {
			return nil, engine.BadRequestf("оплачено готівкою резерву в %s — іншої валюти не постави, доки не видалиш зняття в журналі резерву", op.Currency)
		}
		if op.TopupID == key.topup {
			op.Date, op.Amount = on, -cost.Amount()
		}
	}
	return s.reserveDoubts(ctx, ops, deps, lot)
}

// reserveDoubts — питання до готівки резерву, коли записи стануть такими
// (ReserveCash): менший погашений вклад чи папір — та сама втрата, що й видалений.
func (s *Server) reserveDoubts(ctx context.Context, ops []store.ReserveOp, deps []domain.Deposit, lot *domain.Lot) (doubts, error) {
	was, will, err := s.ReserveCash(ctx, ops, deps, lot, nil)
	if err != nil {
		return nil, err
	}
	return append(sourceDoubts(was, will, ""), takenDoubts(will, "")...), nil
}

// saleDoubts — те саме, коли міняються продажі: виручка за папір резерву —
// його готівка.
func (s *Server) saleDoubts(ctx context.Context, sales []domain.Sale) (doubts, error) {
	ops, err := s.st.ListReserveOps(ctx)
	if err != nil {
		return nil, err
	}
	was, will, err := s.ReserveCash(ctx, ops, nil, nil, sales)
	if err != nil {
		return nil, err
	}
	return append(sourceDoubts(was, will, ""), takenDoubts(will, "")...), nil
}

// askSource — видалення запису, що приніс готівку в резерв: її вже могли
// витратити. Лишаються рухи ops і вклади deps, а лот lot іде (ReserveCash).
func (s *Server) askSource(r *http.Request, ops []store.ReserveOp, deps []domain.Deposit, lot *domain.Lot) error {
	out, err := s.reserveDoubts(r.Context(), ops, deps, lot)
	if err != nil {
		return err
	}
	return out.ask(r)
}

// askDepositGone — видалення вкладу чи його поповнення: погашений — джерело
// готівки резерву або грошей цілі. deps — вклади без нього, ops — рухи резерву
// без його зняття, cur — валюта вкладу.
func (s *Server) askDepositGone(r *http.Request, ops []store.ReserveOp, deps []domain.Deposit, cur string) error {
	if err := s.askSource(r, ops, deps, nil); err != nil {
		return err
	}
	out, err := s.depositGoalDoubts(r.Context(), deps, cur)
	if err != nil {
		return err
	}
	return out.ask(r)
}

// sourceDoubts — чи не витрачено вже те, що приніс запис: спершу в його місці, а
// коли там вистачає — по всій валюті, бо зняття могли записати й без місця. goal —
// назва цілі, чия це готівка; порожньо — резерву.
func sourceDoubts(was, will map[engine.ReserveSpot]engine.SpotCash, goal string) doubts {
	whose, all := cashOf(goal), "в резерві"
	if goal != "" {
		all = whose
	}
	if out := cashDoubts(was, will, whose); len(out) > 0 {
		return out
	}
	return totalDoubts(was, will, all)
}

// cashOf — чия готівка: цілі з назвою goal, а без неї — резерву.
func cashOf(goal string) string {
	if goal == "" {
		return "резерву"
	}
	return "цілі «" + goal + "»"
}

// totalDoubts — валюти, де готівки разом стане менше нуля.
func totalDoubts(was, will map[engine.ReserveSpot]engine.SpotCash, whose string) doubts {
	have, left := map[string]int64{}, map[string]int64{}
	for at, c := range was {
		have[at.Currency] += c.Total()
	}
	for at, c := range will {
		left[at.Currency] += c.Total()
	}
	var out doubts
	for cur, v := range left {
		if v < 0 && v < have[cur] {
			out = append(out, fmt.Sprintf("Готівки %s %s, а стане %s.", whose,
				engine.MoneyText(money.New(have[cur], cur)), engine.MoneyText(money.New(v, cur))))
		}
	}
	slices.Sort(out)
	return out
}

// cashDoubts — місця, де готівки стане менше нуля.
func cashDoubts(was, will map[engine.ReserveSpot]engine.SpotCash, whose string) doubts {
	var out doubts
	for at, c := range will {
		if have, left := was[at].Total(), c.Total(); left < 0 && left < have {
			out = append(out, fmt.Sprintf("Готівки %s тут (%s) %s, а стане %s.", whose, spotName(at.Bank, at.Place),
				engine.MoneyText(money.New(have, at.Currency)), engine.MoneyText(money.New(left, at.Currency))))
		}
	}
	slices.Sort(out)
	return out
}

// takenDoubts — місця, де рух заднім числом забирає гроші, які згодом пішли в
// пролонгацію (earmark_pool.go): вона стає купленою за нові, і готівки меншає не
// на всю суму. goal — як у sourceDoubts.
func takenDoubts(will map[engine.ReserveSpot]engine.SpotCash, goal string) doubts {
	into := "вклад чи папір"
	if goal != "" {
		into = "вклад" // паперів у цілей немає
	}
	var out doubts
	for at, c := range will {
		if c.Rolled > 0 {
			out = append(out, fmt.Sprintf("Готівки %s тут (%s) стане %s, а не %s: ці гроші вже пішли в пізніший %s, і його частину буде пораховано новими грошима.",
				cashOf(goal), spotName(at.Bank, at.Place), engine.MoneyText(money.New(c.Total(), at.Currency)),
				engine.MoneyText(money.New(c.Total()-c.Rolled, at.Currency)), into))
		}
	}
	slices.Sort(out)
	return out
}

// spotName — місце руху для людини.
func spotName(bank, place string) string { return cmp.Or(bank, place, "без місця") }

// spentFrom — з якого місця резерву оплачено кожен запис.
func (s *Server) spentFrom(ctx context.Context) (map[spendKey]string, error) {
	ops, err := s.st.ListReserveOps(ctx)
	out := map[spendKey]string{}
	for _, op := range ops {
		if op.Spends() {
			out[spendKey{op.LotID, op.DepositID, op.TopupID}] = spotName(op.Bank, op.Place)
		}
	}
	return out, err
}

// spentOn — на що пішло зняття; порожньо — звичайний рух.
func (s *Server) spentOn(ctx context.Context, ops []store.ReserveOp) (map[int64]string, error) {
	lots, err := s.st.ListLots(ctx)
	if err != nil {
		return nil, err
	}
	deps, err := s.st.ListTermDeposits(ctx)
	out := map[int64]string{}
	for _, op := range ops {
		out[op.ID] = engine.ReserveSpentOn(op, lots, deps)
	}
	return out, err
}

func (s *Server) handleAddReserveOp(w http.ResponseWriter, r *http.Request) {
	var req reserveReq
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	op, err := reserveFromReq(req)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	// Знімок рейтингу — ДО запису, тим самим порядком, що й у покупок
	// (див. шапку engine/decisions.go): після нього подушка вже підросла, стеля
	// місяця впала, і «від чого ці гроші відмовились» стало б відповіддю
	// про портфель, у якому вони вже відмовились.
	//
	// ЛИШЕ НА ПОПОВНЕННІ. Зняття з подушки — рішення протилежного знаку,
	// і альтернатива в ньому не при чому: гроші звідти беруть тоді, коли
	// сталось те, заради чого подушку й тримали. Записати таке рядком
	// «відмовився від 9.4%» означало б назвати аварію вибором.
	now := time.Now()
	var snap engine.DecisionSnapshot
	if op.Amount > 0 {
		snap = s.TakeOutsideSnapshot(r.Context(), now)
	}
	// Умови позики розбираються ДО запису руху: помилка в ставці чи даті
	// має лишити журнал недоторканим, а не зняття без позики, яке потім
	// доведеться шукати руками.
	var loan store.ReserveLoan
	wantLoan := req.Loan && op.Amount < 0
	if wantLoan {
		if loan, err = s.reserveLoanFromReq(r.Context(), req, 0); err != nil {
			writeErr(w, http.StatusBadRequest, err)
			return
		}
	}
	if err := s.askReserve(r, op); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	id, err := s.st.AddReserveOp(r.Context(), op)
	if err != nil {
		writeStoreErr(w, err, http.StatusInternalServerError)
		return
	}
	if wantLoan {
		loan.OpID = id
		if _, err := s.st.AddReserveLoan(r.Context(), loan); err != nil {
			writeErr(w, http.StatusInternalServerError, err)
			return
		}
	}
	if op.Amount > 0 {
		s.SaveDecision(r.Context(), snap, now, engine.DecisionKindReserve, cmp.Or(op.Bank, op.Place),
			money.New(op.Amount, op.Currency), id, op.Note)
	}
	writeJSON(w, http.StatusCreated, map[string]int64{"id": id})
}

func (s *Server) handleUpdateReserveOp(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	var req reserveReq
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	op, err := reserveFromReq(req)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	op.ID = id
	if err := s.ownReserveOp(r.Context(), id); err != nil {
		writeStoreErr(w, err, http.StatusBadRequest)
		return
	}
	if err := s.askReserve(r, op); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	if err := s.st.UpdateReserveOp(r.Context(), op); err != nil {
		writeStoreErr(w, err, http.StatusBadRequest)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// ownReserveOp — рух правиться сам. Зняття на купівлю — її частина: виправлене
// окремо, воно розійшлося б із тим, скільки за неї заплачено.
func (s *Server) ownReserveOp(ctx context.Context, id int64) error {
	ops, err := s.st.ListReserveOps(ctx)
	if err != nil {
		return err
	}
	i := slices.IndexFunc(ops, func(op store.ReserveOp) bool { return op.ID == id })
	if i < 0 {
		return fmt.Errorf("рух резерву: %w", store.ErrNotFound)
	}
	if !ops[i].Spends() {
		return nil
	}
	on, err := s.spentOn(ctx, ops[i:i+1])
	if err != nil {
		return err
	}
	return engine.BadRequestf("це зняття %s — виправ сам запис, і сума з датою підуть за ним. Якщо гроші були не звідси, видали зняття: запис лишиться як за нові, а коли він у резерві чи цілі, спершу візьме гроші погашеного вкладу в цій самій установі", on[id])
}

func (s *Server) handleDeleteReserveOp(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	ops, err := s.st.ListReserveOps(r.Context())
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	ops = slices.DeleteFunc(ops, func(op store.ReserveOp) bool { return op.ID == id })
	if err := s.askSource(r, ops, nil, nil); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	if err := s.st.DeleteReserveOp(r.Context(), id); err != nil {
		writeStoreErr(w, err, http.StatusInternalServerError)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleListReserveOps(w http.ResponseWriter, r *http.Request) {
	ops, err := s.st.ListReserveOps(r.Context())
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	// Які зняття є позиками — щоб журнал не мовчав про те, чого сам не
	// показує: без цього рядок «−12 000» нічим не відрізнявся б від
	// звичайної витрати подушки.
	loans, err := s.st.ListReserveLoans(r.Context())
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	loanOf := map[int64]store.ReserveLoan{}
	for _, l := range loans {
		loanOf[l.OpID] = l
	}
	type opJSON struct {
		ID     int64            `json:"id"`
		Date   string           `json:"date"`
		Amount engine.MoneyJSON `json:"amount"`
		Bank   string           `json:"bank,omitempty"`
		Place  string           `json:"place"`
		Note   string           `json:"note"`
		// Позика, відкрита цим зняттям (0 = звичайний рух).
		LoanID      int64   `json:"loan_id,omitempty"`
		LoanRatePct float64 `json:"loan_rate_pct,omitempty"`
		LoanDue     string  `json:"loan_due,omitempty"`
		// Позика, яку гасить це поповнення.
		RepaysLoanID int64 `json:"repays_loan_id,omitempty"`
		// SpentOn — «на UA…»: зняття записане разом із купівлею й само не
		// правиться.
		SpentOn string `json:"spent_on,omitempty"`
	}
	on, err := s.spentOn(r.Context(), ops)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	out := make([]opJSON, 0, len(ops))
	for _, op := range ops {
		row := opJSON{ID: op.ID, Date: string(op.Date),
			Amount: engine.ToMoneyJSON(money.New(op.Amount, op.Currency)),
			Bank:   op.Bank, Place: op.Place, Note: op.Note, RepaysLoanID: op.LoanID, SpentOn: on[op.ID]}
		if l, ok := loanOf[op.ID]; ok {
			row.LoanID, row.LoanRatePct, row.LoanDue = l.ID, float64(l.RateBP)/100, l.DueDate
		}
		out = append(out, row)
	}
	writeJSON(w, http.StatusOK, out)
}

// handleReserveBonds — ОВДП, позначені резервом, за ціною викупу. Самі лоти
// правляться там, де й решта, — у рядку паперу.
func (s *Server) handleReserveBonds(w http.ResponseWriter, r *http.Request) {
	rows, err := s.ReserveBonds(r.Context(), time.Now())
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, rows)
}

// --- папери без спреду (0079) ---

type reserveOfferReq struct {
	Broker string `json:"broker"`
	ISIN   string `json:"isin"`
}

func (s *Server) handleReserveOffers(w http.ResponseWriter, r *http.Request) {
	rows, err := s.ReserveOffers(r.Context())
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, rows)
}

// reserveOfferFromReq — спільний для POST і PUT. Папір мусить бути в
// довіднику: описка в ISIN інакше стояла б у списку «можна купити» назавжди
// без ціни.
func (s *Server) reserveOfferFromReq(r *http.Request) (store.BuybackOffer, error) {
	var req reserveOfferReq
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		return store.BuybackOffer{}, err
	}
	isin := strings.ToUpper(strings.TrimSpace(req.ISIN))
	b, err := s.st.GetBond(r.Context(), isin)
	if err != nil {
		return store.BuybackOffer{}, err
	}
	if b == nil {
		return store.BuybackOffer{}, engine.BadRequestf("паперу %q немає в довіднику", req.ISIN)
	}
	return store.BuybackOffer{Broker: req.Broker, ISIN: isin}, nil
}

func (s *Server) handleAddReserveOffer(w http.ResponseWriter, r *http.Request) {
	o, err := s.reserveOfferFromReq(r)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	id, err := s.st.AddBuybackOffer(r.Context(), o)
	if err != nil {
		writeStoreErr(w, err, http.StatusBadRequest)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]int64{"id": id})
}

func (s *Server) handleUpdateReserveOffer(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	o, err := s.reserveOfferFromReq(r)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	o.ID = id
	if err := s.st.UpdateBuybackOffer(r.Context(), o); err != nil {
		writeStoreErr(w, err, http.StatusBadRequest)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleDeleteReserveOffer(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	if err := s.st.DeleteBuybackOffer(r.Context(), id); err != nil {
		writeStoreErr(w, err, http.StatusInternalServerError)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// --- позики в самого себе (0057) ---

// reserveLoanReq — умови позики. Тіла й дати тут немає: вони живуть у
// русі, на якому позика стоїть, і другого їх означення не буде.
type reserveLoanReq struct {
	// OpID — зняття, яке стає позикою. Потрібен лише на створенні: при
	// правці рух не перевішується, інакше задним числом змінились би й
	// сума, і дата.
	OpID    int64  `json:"op_id"`
	RatePct string `json:"rate_pct"`
	DueDate string `json:"due_date"`
	Note    string `json:"note"`
}

func (s *Server) handleAddReserveLoan(w http.ResponseWriter, r *http.Request) {
	var req reserveLoanReq
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	if req.OpID == 0 {
		writeErr(w, http.StatusBadRequest, errors.New("не названо рух, який стає позикою"))
		return
	}
	// Позикою може стати лише ЗНЯТТЯ. Поповнення, оголошене позикою, не
	// означає нічого: подушка на нього не впала, повертати нічого. Зняття на
	// купівлю теж ні: воно зникає разом із нею, а повернення позики
	// лишились би без того, що вони гасять.
	ops, err := s.st.ListReserveOps(r.Context())
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	i := slices.IndexFunc(ops, func(op store.ReserveOp) bool { return op.ID == req.OpID })
	if i < 0 {
		writeStoreErr(w, fmt.Errorf("рух резерву: %w", store.ErrNotFound), http.StatusBadRequest)
		return
	}
	if ops[i].Amount >= 0 || ops[i].Spends() {
		writeErr(w, http.StatusBadRequest, errors.New("позикою може стати лише зняття з резерву, і не те, що пішло на купівлю"))
		return
	}
	loan, err := s.reserveLoanFromReq(r.Context(),
		reserveReq{LoanRatePct: req.RatePct, LoanDue: req.DueDate, Note: req.Note}, req.OpID)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	id, err := s.st.AddReserveLoan(r.Context(), loan)
	if err != nil {
		writeStoreErr(w, err, http.StatusBadRequest)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]int64{"id": id})
}

func (s *Server) handleUpdateReserveLoan(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	var req reserveLoanReq
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	loan, err := s.reserveLoanFromReq(r.Context(),
		reserveReq{LoanRatePct: req.RatePct, LoanDue: req.DueDate, Note: req.Note}, 0)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	loan.ID = id
	if err := s.st.UpdateReserveLoan(r.Context(), loan); err != nil {
		writeStoreErr(w, err, http.StatusBadRequest)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// handleDeleteReserveLoan знімає з руху статус позики — сам рух лишається.
// «Це була не позика, а витрата за призначенням» — законне виправлення, і
// платити за нього стертим журналом подушки не треба.
func (s *Server) handleDeleteReserveLoan(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	if err := s.st.DeleteReserveLoan(r.Context(), id); err != nil {
		writeStoreErr(w, err, http.StatusBadRequest)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// handleListReserveLoans віддає ВСІ позики, зокрема закриті, — на відміну
// від картки подушки, яка показує лише відкриті.
//
// Різниця навмисна: картка відповідає на «що я винен», а це — журнал, і
// закрита позика в ньому потрібна, щоб її можна було виправити чи зняти
// статус із руху, який позикою не був.
func (s *Server) handleListReserveLoans(w http.ResponseWriter, r *http.Request) {
	loans, err := s.st.ListReserveLoans(r.Context())
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	ops, err := s.st.ListReserveOps(r.Context())
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	// Залишок рахується у ВЛАСНІЙ валюті позики, а не в гривні: це журнал
	// рядків, а не зведення. Курс тут не потрібен зовсім — і добре, бо
	// журнал мусить читатись і тоді, коли курсу на сьогодні ще немає.
	today := domain.NewDate(time.Now())
	repays := engine.ReserveRepays(loans, ops, today)
	type loanJSON struct {
		ID      int64            `json:"id"`
		OpID    int64            `json:"op_id"`
		Date    string           `json:"date"`
		Taken   engine.MoneyJSON `json:"taken"`
		RatePct float64          `json:"rate_pct"`
		DueDate string           `json:"due_date,omitempty"`
		Note    string           `json:"note,omitempty"`
		// Owed/Interest — лише у відкритих; закрита каже про себе Closed.
		Owed     engine.MoneyJSON `json:"owed,omitempty"`
		Interest engine.MoneyJSON `json:"interest,omitempty"`
		Closed   bool             `json:"closed,omitempty"`
	}
	out := make([]loanJSON, 0, len(loans))
	for _, l := range loans {
		row := loanJSON{ID: l.ID, OpID: l.OpID, Date: string(l.TakenDate),
			Taken:   engine.ToMoneyJSON(money.New(l.TakenAmount, l.TakenCurrency)),
			RatePct: float64(l.RateBP) / 100, DueDate: l.DueDate, Note: l.Note}
		owed, interest := domain.ReserveLoanBalance(l.TakenAmount, l.RateBP,
			l.TakenDate, repays[l.ID], today)
		row.Closed = owed <= 0
		if !row.Closed {
			row.Owed = engine.ToMoneyJSON(money.New(owed, l.TakenCurrency))
			row.Interest = engine.ToMoneyJSON(money.New(interest, l.TakenCurrency))
		}
		out = append(out, row)
	}
	writeJSON(w, http.StatusOK, out)
}
