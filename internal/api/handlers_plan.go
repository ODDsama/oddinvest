// Джерела доходу й планові дії (фаза 9 «План»).
//
// CRUD за зразком handlers_deposits.go/handlers_reserve.go. Сама
// арифметика — розгортання потоку в помісячний вектор, дії set_shares/lock
// у рукавах — живе в internal/engine/state_projection.go (sleeveFactory):
// тут лише зберігання й перевірка форми.
package api

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/ODDsama/oddinvest/internal/domain"
	"github.com/ODDsama/oddinvest/internal/engine"
	"github.com/ODDsama/oddinvest/internal/fx"
	"github.com/ODDsama/oddinvest/internal/state"
	"github.com/ODDsama/oddinvest/internal/store"
	money "github.com/Rhymond/go-money"
)

// writeStoreErr розрізняє «такого id немає» й решту. Доти PUT за
// неіснуючим id віддавав 400 — той самий код, що й «сума має бути > 0», —
// і клієнт не міг відповісти на просте питання: це я надіслав дурницю чи
// рядок уже видалили в іншій вкладці.
//
// store.ErrNotFound поки читають лише планові гендлери; решта користується
// тим самим affectedOne і далі віддає 400 (див. коментар при сентинелі).
func writeStoreErr(w http.ResponseWriter, err error, fallback int) {
	if errors.Is(err, store.ErrNotFound) {
		writeErr(w, http.StatusNotFound, err)
		return
	}
	// 409 — «цей місяць уже відмічено». Той самий доказ, що й у 404 вище:
	// без окремого коду клієнт не відрізнив би дурницю у формі від гонки з
	// іншою вкладкою, а перше лікується правкою поля, друге — перезавантаженням.
	if errors.Is(err, store.ErrConflict) {
		writeErr(w, http.StatusConflict, err)
		return
	}
	writeErr(w, fallback, err)
}

// --- потоки ---

type planFlowReq struct {
	Name      string `json:"name"`
	Kind      string `json:"kind"`   // income | expense
	Amount    string `json:"amount"` // десятковий, > 0
	Currency  string `json:"currency"`
	Cadence   string `json:"cadence"` // once | month | quarter | year
	FromDate  string `json:"from_date"`
	UntilDate string `json:"until_date,omitempty"`
	GrowthPct string `json:"growth_pct,omitempty"` // порожньо = 0
	InvestPct string `json:"invest_pct,omitempty"` // порожньо = 100
	// Dest — призначення: порожньо = ліквідний портфель, "npf:<id>" =
	// внесок у пенсійний рахунок. Знак від цього не залежить: внесок
	// лишається kind=expense.
	Dest string `json:"dest,omitempty"`
	// Uses — на що ці гроші МОЖУТЬ піти: перелік кошиків
	// (reserve/goals/invest/npf). Порожньо або всі чотири = без обмежень,
	// тобто поведінка до появи поля.
	Uses []string `json:"uses,omitempty"`
	Note string   `json:"note,omitempty"`
}

func planFlowFromReq(req planFlowReq) (store.PlanFlow, error) {
	var out store.PlanFlow
	switch req.Kind {
	case "income", "expense":
	default:
		return out, fmt.Errorf("kind має бути income або expense, маємо %q", req.Kind)
	}
	switch req.Cadence {
	case "once", "month", "quarter", "year":
	default:
		return out, fmt.Errorf("cadence має бути once, month, quarter або year, маємо %q", req.Cadence)
	}
	cur := cmp.Or(strings.TrimSpace(req.Currency), money.UAH)
	amt, err := domain.ParseDecimalToMinor(req.Amount, cur)
	if err != nil {
		return out, fmt.Errorf("сума: %w", err)
	}
	if amt <= 0 {
		return out, errors.New("сума потоку має бути > 0")
	}
	from, err := domain.ParseDate(req.FromDate)
	if err != nil {
		return out, fmt.Errorf("дата початку: %w", err)
	}
	var until domain.Date
	if strings.TrimSpace(req.UntilDate) != "" {
		if until, err = domain.ParseDate(req.UntilDate); err != nil {
			return out, fmt.Errorf("дата завершення: %w", err)
		}
		if from.After(until) {
			return out, errors.New("дата завершення має бути не раніше початку")
		}
	}
	growth := int64(0)
	if strings.TrimSpace(req.GrowthPct) != "" {
		if growth, err = parsePercentBP(req.GrowthPct); err != nil {
			return out, fmt.Errorf("індексація: %w", err)
		}
	}
	// Межі, бо індексація складається щороку на весь горизонт: описка
	// «1000» замість «10» дає ×11 на рік, тобто на десятирічному прогнозі
	// число, у яке ніхто не вдивлятиметься — воно просто зробить ціль
	// «досягнутою». −100% знизу виключено: потік, що за рік зникає
	// повністю, описується датою завершення, а не індексацією.
	if growth <= -10000 || growth > 10000 {
		return out, errors.New("індексація має бути більшою за -100% і не більшою за 100%/рік")
	}
	// invest_pct за замовчуванням 100%: типовий випадок — уся сума йде в
	// портфель — не має вимагати вписувати очевидне число.
	invest := int64(10000)
	if strings.TrimSpace(req.InvestPct) != "" {
		if invest, err = parsePercentBP(req.InvestPct); err != nil {
			return out, fmt.Errorf("частка в портфель: %w", err)
		}
	}
	if invest < 0 || invest > 10000 {
		return out, errors.New("частка в портфель має бути від 0 до 100%")
	}
	name := strings.TrimSpace(req.Name)
	if name == "" {
		return out, errors.New("назва потоку не може бути порожньою")
	}
	dest := strings.TrimSpace(req.Dest)
	// Невідоме призначення — не «ліквідний портфель»: такий потік випадає і з
	// витрат, і з внесків, тобто мовчки не рахується ніде (0077).
	if _, ok := domain.ParseNPFPlanDest(dest); dest != "" && !ok {
		return out, fmt.Errorf("невідоме призначення %q: буває порожнє або npf:<id рахунку>", dest)
	}
	// ПРИЗНАЧЕННЯ МАЄ ЛИШЕ ВИТРАТА, і відхиляється воно тут, а не ховається
	// самою формою.
	//
	// Проєкція розгортає внесок рівно з відʼємної місячної суми
	// (engine/state_projection.go: `if v := PlanFlowMonthlyUAH(...); v < 0`), тож
	// на доході призначення не робить НІЧОГО. Мовчазний нуль там гірший за
	// помилку: поле лишалось видимим, список малював під рядком пігулку
	// «переказ, а не витрата», і застосунок стверджував рух, якого не було
	// в жодному числі. Прийняти й тихо стерти теж не годиться — людина
	// вибрала рахунок і мала б право думати, що вибір записався.
	if req.Kind == "income" && dest != "" {
		return out, errors.New(
			"призначення має лише витрата: внесок у пенсійний — це рух ІЗ ліквідного боку, " +
				"і на доході проєкція його не бачить")
	}
	uses, err := domain.ParsePlanUses(req.Uses)
	if err != nil {
		return out, fmt.Errorf("дозвіл: %w", err)
	}
	// ДЗЕРКАЛЬНО ДО ПРИЗНАЧЕННЯ: дозвіл має лише ДОХІД.
	//
	// «На що ці гроші можуть піти» — питання про гроші, які приходять.
	// Витрата нікуди не «йде»: вона зникає, і жоден кошик її не бачить.
	// Мовчки стерти було б не краще, ніж мовчки прийняти: людина зняла б
	// галочку й мала б право думати, що заборона записалась.
	if req.Kind == "expense" && uses != "" {
		return out, errors.New(
			"дозвіл має лише дохід: витрачені гроші нікуди не йдуть, " +
				"і жоден кошик їх не бачить")
	}
	return store.PlanFlow{
		Name: name, Kind: req.Kind, Amount: amt, Currency: cur, Cadence: req.Cadence,
		FromDate: from, UntilDate: until, GrowthBP: growth, InvestBP: invest,
		Dest: dest, Uses: uses, Note: req.Note,
	}, nil
}

type planFlowRow struct {
	ID        int64            `json:"id"`
	Name      string           `json:"name"`
	Kind      string           `json:"kind"`
	Amount    engine.MoneyJSON `json:"amount"`
	Cadence   string           `json:"cadence"`
	FromDate  string           `json:"from_date"`
	UntilDate string           `json:"until_date,omitempty"`
	GrowthPct float64          `json:"growth_pct,omitempty"`
	InvestPct float64          `json:"invest_pct"`
	Dest      string           `json:"dest,omitempty"`
	// Uses — дозвіл ПЕРЕЛІКОМ, завжди повний: назовні «без обмежень» має
	// виглядати як «можна всюди», інакше браузеру довелось би знати про
	// порожній рядок те саме, що знає сховище. Для витрати — nil: там
	// питання не ставиться.
	Uses []string `json:"uses,omitempty"`
	Note string   `json:"note,omitempty"`
	// ProvidesUAH — скільки цей рядок дає в середньому за найближчі 12
	// місяців, ₴/міс; GrossUAH — те саме до «частки в портфель».
	//
	// БЕЗ omitempty обидва: нуль тут осмислена відповідь («цей потік
	// почнеться пізніше ніж за рік»), і колонка мусить його намалювати, а
	// не лишити порожнє місце, яке читається як помилка.
	//
	// Сума ProvidesUAH по всіх рядках == summary.plan_provides_uah. Це не
	// збіг, а те саме означення з переставленими сумами — і воно закріплене
	// тестом, бо саме на ньому стоїть підсумок таблиці.
	ProvidesUAH state.Money `json:"provides_uah"`
	GrossUAH    state.Money `json:"gross_uah"`

	// Далі — три різні відповіді на «скільки це в гривні», і плутати їх не
	// можна, бо саме плутанина між ними й породила цей набір полів.
	//
	// AmountUAH — САМА сума за сьогоднішнім курсом: без частки, без
	// періоду, без вікна. Єдине число, яке для разової виплати показує її
	// справжній розмір. Рахувати його в браузері як GrossUAH×12 не можна:
	// у разової поза вікном GrossUAH нуль, і множення сказало б, що премії
	// немає.
	AmountUAH state.Money `json:"amount_uah"`
	// MonthlyUAH — СТАЛА ставка на місяць (сума ÷ період, частка
	// застосована); MonthlyGrossUAH — вона ж до частки. Для разової обидва
	// нулі: у неї немає «щомісяця».
	MonthlyUAH      state.Money `json:"monthly_uah"`
	MonthlyGrossUAH state.Money `json:"monthly_gross_uah"`
	// NextMonthUAH — скільки потік дає в НАЙБЛИЖЧОМУ місяці плану (місяць 1
	// моделі). Саме тут разова виплата показує повну суму — того місяця
	// вона справді приходить.
	NextMonthUAH state.Money `json:"next_month_uah"`
	// Expired — цей потік більше не заплатить ЖОДНОГО разу.
	//
	// Рахує бекенд, а не браузер, і це та сама межа, що в MaturityDate
	// сусіднього рядка плану купівель: «чи платить іще цей потік» уже
	// означено періодичністю, датою «до» й разовістю (planFlowAmount), і
	// друге означення в JS розійшлося б із першим на першій же правці
	// періодичності — тихо, бо обидва повертали б правдоподібне.
	//
	// Нулів у гривневих колонках для цього не досить: потік, який
	// ПОЧНЕТЬСЯ через два роки, теж дає нулі у вікні, і він не завершений,
	// а ще не почався.
	Expired bool `json:"expired,omitempty"`
}

// planUsesRow — дозвіл для рядка API. У витрати його немає взагалі, і
// nil тут чесніший за повний перелік: «витраті можна всюди» — відповідь
// на питання, якого не ставлять (planFlowFromReq його ж і відхиляє).
func planUsesRow(f store.PlanFlow) []string {
	if f.Kind != "income" {
		return nil
	}
	return domain.PlanUsesList(f.Uses)
}

// planFlowExpired — потік вичерпаний: попереду в нього виплат немає.
//
// Дві причини, і обидві вже названі в ядрі:
//
//	дата «до» позаду — planFlowAmount відкидає все, де m > end, а для
//	                   закритого потоку end уже нульовий чи відʼємний;
//	разова позаду     — у неї немає «наступного разу», де можна було б
//	                   надолужити (гілка "once" у planFlowNative).
//
// Перебором вікна це рахувати не можна: дванадцять нулів попереду однаково
// дає й потік, який почнеться на третій рік, — а він не завершений.
func planFlowExpired(f store.PlanFlow, today domain.Date) bool {
	if f.UntilDate != "" && engine.MonthOffsetRaw(today, f.UntilDate) < 1 {
		return true
	}
	return f.Cadence == "once" && engine.MonthOffsetRaw(today, f.FromDate) < 1
}

// toPlanFlowRow. marks обов'язковий саме тут, і забути його було б тихо:
// сума колонки ProvidesUAH мусить дорівнювати плитці «План дає», а та
// рахується з відмітками (engine/state_projection.go). Без них таблиця показувала
// б план так, ніби майбутніх нулів ніхто не відмічав, а підсумок під нею —
// уже з ними. Тест тримає рівність.
func toPlanFlowRow(f store.PlanFlow, today domain.Date, rates fx.Rates, marks engine.PlanMarks) planFlowRow {
	return planFlowRow{
		ID: f.ID, Name: f.Name, Kind: f.Kind,
		Amount: engine.ToMoneyJSON(money.New(f.Amount, f.Currency)), Cadence: f.Cadence,
		FromDate: string(f.FromDate), UntilDate: string(f.UntilDate),
		GrowthPct: domain.Round2(float64(f.GrowthBP) / 100), InvestPct: domain.Round2(float64(f.InvestBP) / 100),
		Dest:        f.Dest,
		Uses:        planUsesRow(f),
		Note:        f.Note,
		Expired:     planFlowExpired(f, today),
		ProvidesUAH: state.Major(engine.PlanFlowProvidesUAH(f, today, rates, engine.PlanProvidesMonths, marks), money.UAH),
		GrossUAH:    state.Major(engine.PlanFlowGrossUAH(f, today, rates, engine.PlanProvidesMonths, marks), money.UAH),

		AmountUAH: state.Major(engine.PlanFlowUAH(float64(f.Amount)/100, f.Currency, rates), money.UAH),
		// Стала ставка відміток НЕ бачить, і це навмисно: вона відповідає на
		// «скільки цей потік платить, коли платить», — питання без місяця,
		// тож і замістити в ньому нема чого.
		MonthlyUAH:      state.Major(engine.PlanFlowUAH(engine.PlanFlowSteadyNative(f, today, true), f.Currency, rates), money.UAH),
		MonthlyGrossUAH: state.Major(engine.PlanFlowUAH(engine.PlanFlowSteadyNative(f, today, false), f.Currency, rates), money.UAH),
		NextMonthUAH:    state.Major(engine.PlanFlowMonthlyUAH(f, today, rates, 1, marks), money.UAH),
	}
}

func (s *Server) handleListPlanFlows(w http.ResponseWriter, r *http.Request) {
	flows, err := s.st.ListPlanFlows(r.Context())
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	// Курс ковтаємо свідомо: без нього валютні потоки дадуть 0 у гривневій
	// колонці — рівно те, що вже робить plan_provides_uah, тож тотожність
	// не ламається. Єдина поверхня правки плану не має вмирати від того,
	// що довідник НБУ сьогодні не оновився.
	today := domain.NewDate(time.Now())
	rates, _ := s.Rates(r.Context()) //nolint:errcheck // свідомо: див. вище
	// Відмітки ковтаємо з тієї ж причини й з тим самим наслідком: без них
	// колонка покаже чистий план. Порожні відмітки — звичайний стан.
	receipts, _ := s.st.ListPlanReceipts(r.Context()) //nolint:errcheck // свідомо: див. вище
	marks := engine.NewPlanMarks(receipts)
	out := make([]planFlowRow, 0, len(flows))
	for _, f := range flows {
		out = append(out, toPlanFlowRow(f, today, rates, marks))
	}
	if err := s.Present(r.Context(), &out); err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleAddPlanFlow(w http.ResponseWriter, r *http.Request) {
	var req planFlowReq
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	f, err := planFlowFromReq(req)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	id, err := s.st.AddPlanFlow(r.Context(), f)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]int64{"id": id})
}

func (s *Server) handleUpdatePlanFlow(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	var req planFlowReq
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	f, err := planFlowFromReq(req)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	f.ID = id
	if err := s.st.UpdatePlanFlow(r.Context(), f); err != nil {
		writeStoreErr(w, err, http.StatusBadRequest)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleDeletePlanFlow(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	if err := s.st.DeletePlanFlow(r.Context(), id); err != nil {
		writeStoreErr(w, err, http.StatusInternalServerError)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// --- дії ---

type planActionReq struct {
	Date        string `json:"date"`
	Type        string `json:"type"` // set_shares | lock
	USDSharePct string `json:"usd_share_pct,omitempty"`
	EURSharePct string `json:"eur_share_pct,omitempty"`
	Amount      string `json:"amount,omitempty"`
	Currency    string `json:"currency,omitempty"`
	RatePct     string `json:"rate_pct,omitempty"`
	Months      int    `json:"months,omitempty"`
	Name        string `json:"name,omitempty"`
	Note        string `json:"note,omitempty"`
}

// bpOrUnset — рядок відсотка → базисні пункти, -1 якщо порожньо.
// -1, а не 0: 0 тут легальна ціль («долара не лишається зовсім»), і
// NOT NULL DEFAULT 0 тихо означав би протилежне.
func bpOrUnset(s string) (int64, error) {
	if strings.TrimSpace(s) == "" {
		return -1, nil
	}
	bp, err := parsePercentBP(s)
	if err != nil {
		return 0, err
	}
	if bp < 0 || bp > 10000 {
		return 0, errors.New("частка має бути від 0 до 100%")
	}
	return bp, nil
}

func planActionFromReq(req planActionReq) (store.PlanAction, error) {
	var out store.PlanAction
	d, err := domain.ParseDate(req.Date)
	if err != nil {
		return out, fmt.Errorf("дата: %w", err)
	}
	out = store.PlanAction{Date: d, Type: req.Type, USDBP: -1, EURBP: -1, Name: strings.TrimSpace(req.Name), Note: req.Note}
	switch req.Type {
	case "set_shares":
		if out.USDBP, err = bpOrUnset(req.USDSharePct); err != nil {
			return out, fmt.Errorf("частка USD: %w", err)
		}
		if out.EURBP, err = bpOrUnset(req.EURSharePct); err != nil {
			return out, fmt.Errorf("частка EUR: %w", err)
		}
		if out.USDBP < 0 && out.EURBP < 0 {
			return out, errors.New("задай хоча б одну валютну частку")
		}
		usd, eur := out.USDBP, out.EURBP
		usd = max(usd, 0)
		eur = max(eur, 0)
		if usd+eur > 10000 {
			return out, errors.New("сума часток USD і EUR не може перевищувати 100%")
		}
	case "lock":
		cur := cmp.Or(strings.TrimSpace(req.Currency), money.UAH)
		amt, err := domain.ParseDecimalToMinor(req.Amount, cur)
		if err != nil {
			return out, fmt.Errorf("сума: %w", err)
		}
		if amt <= 0 {
			return out, errors.New("сума замка має бути > 0")
		}
		rate, err := parsePercentBP(req.RatePct)
		if err != nil {
			return out, fmt.Errorf("ставка: %w", err)
		}
		if rate < 0 {
			return out, errors.New("ставка не може бути відʼємною")
		}
		if req.Months < 0 {
			return out, errors.New("строк не може бути відʼємним")
		}
		if out.Name == "" {
			return out, errors.New("задай назву — нею підпишеться стрічка")
		}
		out.Amount, out.Currency, out.RateBP, out.Months = amt, cur, rate, req.Months
	default:
		return out, fmt.Errorf("type має бути set_shares або lock, маємо %q", req.Type)
	}
	return out, nil
}

type planActionRow struct {
	ID   int64  `json:"id"`
	Date string `json:"date"`
	Type string `json:"type"`
	// USDSharePct/EURSharePct — покажчики, а не float64: 0 тут ЛЕГАЛЬНА
	// задана частка («долара не лишається зовсім»), а omitempty на
	// float64 мовчки з'їв би її так само, як і незадану. nil = не задано.
	USDSharePct *float64          `json:"usd_share_pct,omitempty"`
	EURSharePct *float64          `json:"eur_share_pct,omitempty"`
	Amount      *engine.MoneyJSON `json:"amount,omitempty"`
	RatePct     float64           `json:"rate_pct,omitempty"`
	Months      int               `json:"months,omitempty"`
	Name        string            `json:"name,omitempty"`
	Note        string            `json:"note,omitempty"`
}

func toPlanActionRow(a store.PlanAction) planActionRow {
	out := planActionRow{ID: a.ID, Date: string(a.Date), Type: a.Type, Name: a.Name, Note: a.Note}
	if a.USDBP >= 0 {
		v := domain.Round2(float64(a.USDBP) / 100)
		out.USDSharePct = &v
	}
	if a.EURBP >= 0 {
		v := domain.Round2(float64(a.EURBP) / 100)
		out.EURSharePct = &v
	}
	if a.Type == "lock" {
		v := engine.ToMoneyJSON(money.New(a.Amount, a.Currency))
		out.Amount = &v
		out.RatePct = domain.Round2(float64(a.RateBP) / 100)
		out.Months = a.Months
	}
	return out
}

func (s *Server) handleListPlanActions(w http.ResponseWriter, r *http.Request) {
	actions, err := s.st.ListPlanActions(r.Context())
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	out := make([]planActionRow, 0, len(actions))
	for _, a := range actions {
		out = append(out, toPlanActionRow(a))
	}
	// Грошей у діях немає (частки й ставка), але той самий шлях, що в
	// потоків: одна форма на файл дешевша за виняток у гейті.
	if err := s.Present(r.Context(), &out); err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleAddPlanAction(w http.ResponseWriter, r *http.Request) {
	var req planActionReq
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	a, err := planActionFromReq(req)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	id, err := s.st.AddPlanAction(r.Context(), a)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]int64{"id": id})
}

func (s *Server) handleUpdatePlanAction(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	var req planActionReq
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	a, err := planActionFromReq(req)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	a.ID = id
	if err := s.st.UpdatePlanAction(r.Context(), a); err != nil {
		writeStoreErr(w, err, http.StatusBadRequest)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleDeletePlanAction(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	if err := s.st.DeletePlanAction(r.Context(), id); err != nil {
		writeStoreErr(w, err, http.StatusInternalServerError)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
