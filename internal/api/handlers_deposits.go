// Банківські строкові вклади й поповнення до них.
//
// Саме інструмент (term_deposits), а не рух коштів: у вкладу є строк,
// фіксована ставка й податок на відсотки. Рух грошей — у handlers_cash.go.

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
	"github.com/ODDsama/oddinvest/internal/state"
	"github.com/ODDsama/oddinvest/internal/store"
	money "github.com/Rhymond/go-money"
)

type termDepositReq struct {
	Bank          string `json:"bank"`
	Currency      string `json:"currency"`
	Principal     string `json:"principal"`
	RatePct       string `json:"rate_pct"`
	OpenDate      string `json:"open_date"`
	MaturityDate  string `json:"maturity_date"`
	Payout        string `json:"payout"`
	Capitalized   bool   `json:"capitalized"`
	Replenishable bool   `json:"replenishable"`
	IsReserve     bool   `json:"is_reserve"`
	Revocable     bool   `json:"revocable"`
	// GoalID — вклад належить цілі накопичення (0062). Рядком, як і решта
	// числових полів тут: порожньо мусить означати «нічия», а не нуль, і
	// на json-числі ця різниця зникла б.
	GoalID       string `json:"goal_id"`
	TaxPct       string `json:"tax_pct"`
	ClosedDate   string `json:"closed_date"`
	ClosedAmount string `json:"closed_amount"`
	Note         string `json:"note"`
	// FromReserve — лише в нового вкладу: відкрито за готівку резерву.
	FromReserve *fromReserveReq `json:"from_reserve"`
}

// parsePercentBP: "16.5" -> 1650. Ставки й податок вводяться відсотками,
// а зберігаються базисними пунктами (×100), як RateBP у Bond.
func parsePercentBP(s string) (int64, error) {
	return domain.ParseDecimalToMinor(strings.TrimSpace(s), money.UAH)
}

// parsePercentBPOpt — те саме, але ПОРОЖНЄ поле означає «не задано», а не
// помилку.
//
// Відсотки їздять по API рядком саме заради цієї різниці, і в довіднику
// фондів так і написано в коментарі. Код при цьому робив протилежне:
// parsePercentBP кличеться беззастережно, а big.Rat на порожньому рядку
// віддає «невалідне десяткове число». Наслідок помітний не одразу, бо в
// обох наявних фондів обіцянка задана: щойно заведений операцією фонд —
// у якого її ще немає — не перейменовувався взагалі, PUT падав з 400.
func parsePercentBPOpt(s string) (int64, error) {
	if strings.TrimSpace(s) == "" {
		return 0, nil
	}
	return parsePercentBP(s)
}

func termDepositFromReq(req termDepositReq) (domain.Deposit, error) {
	var out domain.Deposit
	cur := cmp.Or(strings.TrimSpace(req.Currency), money.UAH)
	principal, err := domain.ParseDecimalToMinor(req.Principal, cur)
	if err != nil {
		return out, fmt.Errorf("сума: %w", err)
	}
	if principal <= 0 {
		return out, errors.New("сума вкладу має бути більшою за нуль")
	}
	rate, err := parsePercentBP(req.RatePct)
	if err != nil {
		return out, fmt.Errorf("ставка: %w", err)
	}
	if rate < 0 {
		return out, errors.New("ставка не буває відʼємною")
	}
	open, err := domain.ParseDate(req.OpenDate)
	if err != nil {
		return out, fmt.Errorf("дата відкриття: %w", err)
	}
	today := domain.NewDate(time.Now())
	if err := notFuture("дата відкриття", open, today); err != nil {
		return out, err
	}
	mat, err := domain.ParseDate(req.MaturityDate)
	if err != nil {
		return out, fmt.Errorf("дата погашення: %w", err)
	}
	if !open.Before(mat) {
		return out, errors.New("дата погашення має бути пізніше за відкриття")
	}
	payout := domain.DepositPayout(strings.TrimSpace(req.Payout))
	switch payout {
	case "":
		payout = domain.PayoutEnd
	case domain.PayoutEnd, domain.PayoutMonthly, domain.PayoutQuarterly:
	default:
		return out, fmt.Errorf("payout має бути end, monthly або quarterly, маємо %q", req.Payout)
	}
	// Порожнє поле — «за законом» (domain.TaxBPByLaw): ставка на дату
	// кожної виплати, 19,5% до грудня 2024 і 23% після. Не «без податку»:
	// нуль задається явно, числом.
	tax := domain.TaxBPByLaw
	if strings.TrimSpace(req.TaxPct) != "" {
		if tax, err = parsePercentBP(req.TaxPct); err != nil {
			return out, fmt.Errorf("податок: %w", err)
		}
		if tax < 0 || tax > 10000 {
			return out, errors.New("податок має бути від 0 до 100 %")
		}
	}
	out = domain.Deposit{
		Bank: strings.TrimSpace(req.Bank), Currency: cur, Principal: principal,
		RateBP: rate, OpenDate: open, MaturityDate: mat, Payout: payout,
		Capitalized: req.Capitalized, TaxBP: tax, Note: req.Note,
		Replenishable: req.Replenishable,
		IsReserve:     req.IsReserve,
		Revocable:     req.Revocable,
	}
	// Ціль і подушка — ВЗАЄМОВИКЛЮЧНІ, і перевірка тут, а не CHECK у схемі:
	// зрозуміла 400 замість сирої відмови БД (довід у шапці 0062). Гроші
	// або аварійні, або на авто; «і те, і те» означало б, що на аварію їх
	// заберуть саме тоді, коли вони вже витрачені.
	if gs := strings.TrimSpace(req.GoalID); gs != "" {
		gid, err := strconv.ParseInt(gs, 10, 64)
		if err != nil || gid <= 0 {
			return out, fmt.Errorf("ціль: %q не схоже на номер цілі", req.GoalID)
		}
		if req.IsReserve {
			return out, fmt.Errorf("вклад не може бути водночас резервом і ціллю накопичення")
		}
		out.GoalID = gid
	}
	// Дострокове розірвання: обидва поля разом або жодного.
	if strings.TrimSpace(req.ClosedDate) != "" {
		cd, err := domain.ParseDate(req.ClosedDate)
		if err != nil {
			return out, fmt.Errorf("дата розірвання: %w", err)
		}
		if err := notFuture("дата розірвання", cd, today); err != nil {
			return out, err
		}
		if cd.Before(open) || cd.After(mat) {
			return out, fmt.Errorf("розірвання %s поза строком вкладу: %s — %s", cd, open, mat)
		}
		ca, err := domain.ParseDecimalToMinor(req.ClosedAmount, cur)
		if err != nil {
			return out, fmt.Errorf("сума розірвання: %w", err)
		}
		if ca <= 0 {
			return out, errors.New("сума розірвання має бути більшою за нуль")
		}
		out.ClosedDate, out.ClosedAmount = cd, ca
	}
	return out, nil
}

func (s *Server) depositByID(ctx context.Context, id int64) (domain.Deposit, error) {
	deps, err := s.st.ListTermDeposits(ctx)
	if err != nil {
		return domain.Deposit{}, err
	}
	for _, d := range deps {
		if d.ID == id {
			return d, nil
		}
	}
	return domain.Deposit{}, fmt.Errorf("вклад: %w", store.ErrNotFound)
}

// depositsWith — вклади разом із новим чи виправленим d, в установі, на яку його
// запише сховище: «NORD» — це той самий nord, де лежить погашене.
func (s *Server) depositsWith(ctx context.Context, d domain.Deposit) ([]domain.Deposit, error) {
	deps, err := s.st.ListTermDeposits(ctx)
	if err != nil {
		return nil, err
	}
	d.Bank, err = s.st.BrokerName(ctx, d.Bank)
	return append(slices.DeleteFunc(deps, func(x domain.Deposit) bool { return x.ID == d.ID }), d), err
}

func (s *Server) handleTermDeposits(w http.ResponseWriter, r *http.Request) {
	deps, err := s.st.ListTermDeposits(r.Context())
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	type topupJSON struct {
		ID     int64            `json:"id"`
		Date   string           `json:"date"`
		Amount engine.MoneyJSON `json:"amount"`
		// FromReserve — як у лота: з якого місця резерву взято гроші.
		FromReserve string `json:"from_reserve,omitempty"`
	}
	type row struct {
		ID        int64            `json:"id"`
		Bank      string           `json:"bank,omitempty"`
		Principal engine.MoneyJSON `json:"principal"`
		// Balance — накопичене тіло (початкове + поповнення) на сьогодні:
		// UI показує саме його, а principal лишається сумою відкриття.
		Balance       engine.MoneyJSON `json:"balance"`
		RatePct       float64          `json:"rate_pct"`
		OpenDate      string           `json:"open_date"`
		MaturityDate  string           `json:"maturity_date"`
		Payout        string           `json:"payout"`
		Capitalized   bool             `json:"capitalized,omitempty"`
		Replenishable bool             `json:"replenishable"`
		IsReserve     bool             `json:"is_reserve"`
		Revocable     bool             `json:"revocable"`
		// GoalID/GoalName — ціль, якій належить вклад (0062). Імʼя поруч із
		// id, бо таблиця показує його людині, а другий запит по цілях
		// заради одного рядка був би дорожчим за саме поле.
		GoalID   int64   `json:"goal_id,omitempty"`
		GoalName string  `json:"goal_name,omitempty"`
		TaxPct   float64 `json:"tax_pct"`
		// TaxByLaw — ставку не задано: вона за законом на дату виплати, а
		// TaxPct показує чинну (на погашенні). Форма правки тоді лишає поле
		// порожнім — інакше збереження перетворило б «за законом» на число.
		TaxByLaw     bool             `json:"tax_by_law,omitempty"`
		ClosedDate   string           `json:"closed_date,omitempty"`
		ClosedAmount engine.MoneyJSON `json:"closed_amount,omitempty"`
		// Matured — тіло вже повернулось: строк минув, або погашення
		// позначене «Отримано» в сам його день. Грошей у вкладі немає (так
		// само рахує капітал), тож немає його й серед позицій.
		Matured     bool        `json:"matured,omitempty"`
		Note        string      `json:"note,omitempty"`
		FromReserve string      `json:"from_reserve,omitempty"`
		Topups      []topupJSON `json:"topups,omitempty"`
		// NetPct — ставка після податку, але ДО знецінення: номінальний
		// двійник до RealPct. Поруч уже є RatePct, але це ставка з
		// договору, до податку, і показувати її як «номінальну дохідність»
		// означало б порівнювати з реальною через дві поправки одразу.
		//
		// RealPct — та сама після знецінення, тобто в базі, спільній із
		// ОВДП і фондами. Ставка вкладу зафіксована, як і купон, тож це
		// обіцянка, а не оцінка.
		NetPct     float64 `json:"net_pct,omitempty"`
		RealPct    float64 `json:"real_pct,omitempty"`
		YieldBasis string  `json:"yield_basis,omitempty"`
		// Rate — усі три числа разом із податком і обома лінійками
		// реальності (engine/rate_breakdown.go). Саме на вкладі розклад видно
		// найкраще: між договірною ставкою й чистою тут 23 в.п.
		RateParts *state.RateBreakdown `json:"rate_parts,omitempty"`
	}
	deval := s.Devaluation(r.Context())
	rc := s.NewRateContext(r.Context(), deval)
	today := domain.NewDate(time.Now())
	arrived, err := s.Arrived(r.Context(), today)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	// Імена цілей одним запитом на всю таблицю: цілей одиниці, а запит на
	// кожен рядок був би N звернень на один екран.
	goalNames := map[int64]string{}
	if gs, gerr := s.st.ListGoals(r.Context()); gerr == nil {
		for _, g := range gs {
			goalNames[g.ID] = g.Name
		}
	}
	spent, err := s.spentFrom(r.Context())
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	out := make([]row, 0, len(deps))
	for _, d := range deps {
		tj := make([]topupJSON, 0, len(d.Topups))
		for _, t := range d.Topups {
			tj = append(tj, topupJSON{ID: t.ID, Date: string(t.Date),
				Amount:      engine.ToMoneyJSON(money.New(t.Amount, d.Currency)),
				FromReserve: spent[spendKey{dep: d.ID, topup: t.ID}]})
		}
		dr := row{
			ID: d.ID, Bank: d.Bank,
			Principal: engine.ToMoneyJSON(money.New(d.Principal, d.Currency)),
			Balance:   engine.ToMoneyJSON(money.New(d.BalanceAt(today), d.Currency)),
			RatePct:   float64(d.RateBP) / 100,
			OpenDate:  string(d.OpenDate), MaturityDate: string(d.MaturityDate),
			Payout: string(d.Payout), Capitalized: d.Capitalized,
			Replenishable: d.Replenishable,
			IsReserve:     d.IsReserve,
			Revocable:     d.Revocable,
			GoalID:        d.GoalID,
			GoalName:      goalNames[d.GoalID],
			TaxPct:        float64(d.CurrentTaxBP()) / 100,
			TaxByLaw:      d.TaxBP == domain.TaxBPByLaw,
			ClosedDate:    string(d.ClosedDate),
			ClosedAmount:  engine.ToMoneyJSON(money.New(d.ClosedAmount, d.Currency)),
			Matured:       arrived(d.SyntheticISIN(), d.MaturityDate),
			Note:          d.Note, Topups: tj,
			FromReserve: spent[spendKey{dep: d.ID}],
		}
		// EffectiveNetRate — та сама формула, що й у реінвест-помічнику:
		// ставка мінус податок, далі знецінення. Доти вона стояла тут і
		// ще двічі там, із проханням у коментарі не розходитись.
		if d.RateBP > 0 {
			net := d.EffectiveNetRate()
			dr.NetPct = domain.Round2(net * 100)
			dr.RealPct = domain.Round2(engine.RealYield(net, d.Currency, deval) * 100)
			dr.YieldBasis = "ставка вкладу"
			dr.RateParts = rc.DepositBreakdown(d, "ставка вкладу")
		}
		out = append(out, dr)
	}
	writeJSON(w, http.StatusOK, out)
}

// topupFromReq — розбір поповнення: id 0 — нове, і тоді з ним іде зняття
// готівки резерву, якщо гроші звідти.
//
// Спільний для створення й правки, як lotFromReq для лота: валюта, дата в межах
// строку вкладу й сума мусять означати те саме в обох.
//
// Статус повертається окремо, бо гілки тут різні за природою: невідомий
// вклад — 404, а невалідна сума — 400, і зводити їх до одного коду
// означало б збіднити відповідь.
func (s *Server) topupFromReq(r *http.Request, depID, id int64) (domain.DepositTopup, *store.ReserveOp, int, error) {
	var req struct {
		Date        string          `json:"date"`
		Amount      string          `json:"amount"`
		FromReserve *fromReserveReq `json:"from_reserve"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		return domain.DepositTopup{}, nil, http.StatusBadRequest, err
	}
	// Валюта поповнення = валюта вкладу; тягнемо вклад, щоб її знати.
	dep, err := s.depositByID(r.Context(), depID)
	if errors.Is(err, store.ErrNotFound) {
		return domain.DepositTopup{}, nil, http.StatusNotFound, err
	}
	if err != nil {
		return domain.DepositTopup{}, nil, http.StatusInternalServerError, err
	}
	d, err := pastDate("дата поповнення", req.Date)
	if err != nil {
		return domain.DepositTopup{}, nil, http.StatusBadRequest, err
	}
	if err := topupFits(dep, d); err != nil {
		return domain.DepositTopup{}, nil, http.StatusBadRequest, err
	}
	// Повернувся — отже, поповнювати нічого: докладене того дня чи пізніше стало б
	// тілом, що вже прийшло, і змінило б ту суму заднім числом.
	arrived, err := s.Arrived(r.Context(), domain.NewDate(time.Now()))
	if err != nil {
		return domain.DepositTopup{}, nil, http.StatusInternalServerError, err
	}
	if back := dep.Returned(); dep.ClosedDate == "" && arrived(dep.SyntheticISIN(), dep.MaturityDate) && !d.Before(back) {
		return domain.DepositTopup{}, nil, http.StatusBadRequest,
			engine.BadRequestf("поповнення від %s: вклад уже повернувся %s. Відкрий новий або зніми з погашення «Отримано»", d, back)
	}
	amt, err := domain.ParseDecimalToMinor(req.Amount, dep.Currency)
	if err != nil {
		return domain.DepositTopup{}, nil, http.StatusBadRequest, fmt.Errorf("сума: %w", err)
	}
	if amt <= 0 {
		return domain.DepositTopup{}, nil, http.StatusBadRequest,
			errors.New("сума поповнення має бути більшою за нуль")
	}
	t := domain.DepositTopup{ID: id, DepositID: depID, Date: d, Amount: amt}
	fresh := t
	fresh.ID = cmp.Or(id, newRecord)
	dep.Topups = append(slices.DeleteFunc(dep.Topups, func(x domain.DepositTopup) bool { return x.ID == id }), fresh)
	deps, err := s.depositsWith(r.Context(), dep)
	if err != nil {
		return t, nil, http.StatusInternalServerError, err
	}
	var from *store.ReserveOp
	var short doubts
	key, cost := spendKey{dep: depID, topup: fresh.ID}, money.New(amt, dep.Currency)
	if id != 0 {
		short, err = s.respendReserve(r.Context(), key, cost, d, deps, nil)
	} else {
		from, short, err = s.spendReserve(r.Context(), req.FromReserve, key, cost, d, deps, nil)
	}
	if err == nil && from == nil {
		var goals doubts
		goals, err = s.depositGoalDoubts(r.Context(), deps, dep.Currency)
		short = append(short, goals...)
	}
	if err == nil {
		err = short.ask(r)
	}
	return t, from, http.StatusBadRequest, err
}

// handleAddDepositTopup — POST /api/term-deposits/{id}/topups.
// Сума в валюті вкладу.
func (s *Server) handleAddDepositTopup(w http.ResponseWriter, r *http.Request) {
	depID, err := pathID(r)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	t, from, code, err := s.topupFromReq(r, depID, 0)
	if err != nil {
		writeErr(w, code, err)
		return
	}
	id, err := s.st.AddDepositTopupFrom(r.Context(), t, from)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]int64{"id": id})
}

// handleUpdateDepositTopup — PUT /api/term-deposits/{id}/topups/{topupId}.
//
// Тіло те саме, що й у POST, і розбирає його той самий topupFromReq: банк і
// валюту він бере з самого вкладу, тож правка не може перевести поповнення
// в іншу валюту навіть помилково.
func (s *Server) handleUpdateDepositTopup(w http.ResponseWriter, r *http.Request) {
	depID, err := pathID(r)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	tid, err := strconv.ParseInt(r.PathValue("topupId"), 10, 64)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	t, _, code, err := s.topupFromReq(r, depID, tid)
	if err != nil {
		writeErr(w, code, err)
		return
	}
	if err := s.st.UpdateDepositTopup(r.Context(), t); err != nil {
		writeStoreErr(w, err, http.StatusBadRequest)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// handleDeleteDepositTopup — DELETE /api/term-deposits/{id}/topups/{topupId}.
func (s *Server) handleDeleteDepositTopup(w http.ResponseWriter, r *http.Request) {
	depID, err := pathID(r)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	tid, err := strconv.ParseInt(r.PathValue("topupId"), 10, 64)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	dep, err := s.depositByID(r.Context(), depID)
	if err != nil {
		writeStoreErr(w, err, http.StatusInternalServerError)
		return
	}
	ops, err := s.st.ListReserveOps(r.Context())
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	dep.Topups = slices.DeleteFunc(dep.Topups, func(t domain.DepositTopup) bool { return t.ID == tid })
	deps, err := s.depositsWith(r.Context(), dep)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	if err := s.askDepositGone(r, slices.DeleteFunc(ops, func(op store.ReserveOp) bool { return op.TopupID == tid }), deps, dep.Currency); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	if err := s.st.DeleteDepositTopup(r.Context(), depID, tid); err != nil {
		writeStoreErr(w, err, http.StatusInternalServerError)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleAddTermDeposit(w http.ResponseWriter, r *http.Request) {
	var req termDepositReq
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	d, err := termDepositFromReq(req)
	var deps []domain.Deposit
	if err == nil {
		fresh := d
		fresh.ID = newRecord
		deps, err = s.depositsWith(r.Context(), fresh)
	}
	var from *store.ReserveOp
	var short doubts
	if err == nil {
		from, short, err = s.spendReserve(r.Context(), req.FromReserve, spendKey{dep: newRecord}, money.New(d.Principal, d.Currency), d.OpenDate, deps, nil)
	}
	// Відкритий за готівку резерву грошей цілі не бере.
	if err == nil && from == nil {
		var goals doubts
		goals, err = s.depositGoalDoubts(r.Context(), deps, d.Currency)
		short = append(short, goals...)
	}
	if err == nil {
		err = append(depositDoubts(d), short...).ask(r)
	}
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	// Помічник називає вклад банком — тими самими словами, що й сам
	// вклад. Знімок до запису, з тієї ж причини, що й у лоті.
	now := time.Now()
	snap := s.TakeDecisionSnapshot(r.Context(), now, store.BuyDeposit, d.Bank)
	id, err := s.st.AddTermDepositFrom(r.Context(), d, from)
	if err != nil {
		writeStoreErr(w, err, http.StatusInternalServerError)
		return
	}
	s.SaveDecision(r.Context(), snap, now, store.BuyDeposit, d.Bank,
		money.New(d.Principal, d.Currency), id, d.Note)
	writeJSON(w, http.StatusCreated, map[string]int64{"id": id})
}

func (s *Server) handleUpdateTermDeposit(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	var req termDepositReq
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	d, err := termDepositFromReq(req)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	d.ID = id
	saved, err := s.depositByID(r.Context(), id)
	if err != nil {
		writeStoreErr(w, err, http.StatusInternalServerError)
		return
	}
	// Правка дат не мусить лишити поповнення поза вкладом: нового такого
	// створити не можна.
	for _, t := range saved.Topups {
		if err := topupFits(d, t.Date); err != nil {
			writeErr(w, http.StatusBadRequest, err)
			return
		}
	}
	// Погашений вклад резерву — джерело його готівки: правка міняє її не лише
	// зняттям на сам вклад.
	d.Topups, d.Marks = saved.Topups, saved.Marks
	deps, err := s.depositsWith(r.Context(), d)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	short, err := s.respendReserve(r.Context(), spendKey{dep: id}, money.New(d.Principal, d.Currency), d.OpenDate, deps, nil)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	goals, err := s.depositGoalDoubts(r.Context(), deps, d.Currency)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	if err := slices.Concat(depositDoubts(d).except(depositDoubts(saved)), short, goals).ask(r); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	if err := s.st.UpdateTermDeposit(r.Context(), d); err != nil {
		writeStoreErr(w, err, http.StatusBadRequest)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleDeleteTermDeposit(w http.ResponseWriter, r *http.Request) {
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
	deps, err := s.st.ListTermDeposits(r.Context())
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	// Незнайдений вклад відхилить сховище.
	if i := slices.IndexFunc(deps, func(d domain.Deposit) bool { return d.ID == id }); i >= 0 {
		cur := deps[i].Currency
		deps = slices.Delete(deps, i, i+1)
		if err := s.askDepositGone(r, slices.DeleteFunc(ops, func(op store.ReserveOp) bool { return op.DepositID == id }), deps, cur); err != nil {
			writeErr(w, http.StatusBadRequest, err)
			return
		}
	}
	if err := s.st.DeleteTermDeposit(r.Context(), id); err != nil {
		writeStoreErr(w, err, http.StatusInternalServerError)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// --- імпорт виписки ---
