// Перевірка введеного — одна для створення й правки, з двома відповідями.
//
// ВІДХИЛИТИ (400) — чого не буває: рух із завтрашньою датою, продаж до
// купівлі, відʼємна комісія. Такий запис мовчки псував капітал і дохідність.
//
// ПЕРЕПИТАТИ (409 з confirm:true) — що буває, але частіше є одрукою: папір,
// якого ще немає в довіднику, ставка 155 %. Форма ставить питання (forms.js), і
// згода приходить тим самим запитом із ?confirm=1.
//
// У сховищі цих перевірок немає навмисно: через нього пише й відновлення, а
// копія мусить лягти такою, якою її зняли, навіть із давньою помилкою.

package api

import (
	"context"
	"fmt"
	"math"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	money "github.com/Rhymond/go-money"

	"github.com/ODDsama/oddinvest/internal/domain"
	"github.com/ODDsama/oddinvest/internal/engine"
	"github.com/ODDsama/oddinvest/internal/fx"
	"github.com/ODDsama/oddinvest/internal/store"
)

// askError — питання до людини, а не відмова: writeErr додає до нього
// confirm:true. Поле, а не код, бо 409 означає ще й «такий запис уже є»
// (store.ErrConflict), де перепитувати нема про що.
type askError struct{ text string }

func (e askError) Error() string { return e.text }

// doubts — питання до одного запису, усі разом: форма ставить їх одним вікном,
// а не ланцюжком.
type doubts []string

// except — без питань, які так само стосувались би вже збереженого запису:
// правка нотатки давнього лота не мусить перепитувати про його ціну.
func (d doubts) except(saved doubts) doubts {
	return slices.DeleteFunc(d, func(q string) bool { return slices.Contains(saved, q) })
}

// ask — питання помилкою, доки людина не відповіла «записати».
func (d doubts) ask(r *http.Request) error {
	if len(d) == 0 || r.URL.Query().Get("confirm") == "1" {
		return nil
	}
	return askError{strings.Join(d, "\n")}
}

// notFuture — запис про те, що вже сталось. Завтрашній рух ліг би в капітал
// сьогодні, а завтрашня ціна перебивала б кожну справжню, доки її не знайдуть.
// what — «дата …», тобто жіночий рід.
func notFuture(what string, d, today domain.Date) error {
	if d.After(today) {
		return engine.BadRequestf("%s ще не настала: %s", what, d)
	}
	return saneYear(what, d)
}

// saneYear — нижня межа дати, одна на минуле й майбутнє: «26», набране в полі року,
// браузер надсилає як 0026. Від такої дати зникала дохідність, стрічка малювалась за
// дві тисячі років, а розстрочка чи плановий дохід тягнулись звідти щомісяця.
func saneYear(what string, d domain.Date) error {
	if d.Before("2000-01-01") {
		return engine.BadRequestf("%s: %s — перевір рік", what, d)
	}
	return nil
}

// dateOf — дата із запиту, яка може бути й попереду: строк, дедлайн, початок потоку.
func dateOf(what, s string) (domain.Date, error) {
	d, err := domain.ParseDate(strings.TrimSpace(s))
	if err != nil {
		return d, fmt.Errorf("%s: %w", what, err)
	}
	return d, saneYear(what, d)
}

// optDate — те саме для поля, яке законно лишити порожнім.
func optDate(what, s string) (domain.Date, error) {
	if strings.TrimSpace(s) == "" {
		return "", nil
	}
	return dateOf(what, s)
}

// pastDate — дата із запиту, що проходить notFuture.
func pastDate(what, s string) (domain.Date, error) {
	d, err := domain.ParseDate(s)
	if err != nil {
		return d, err
	}
	return d, notFuture(what, d, domain.NewDate(time.Now()))
}

// checkLot — чи такий лот буває, і що в ньому схоже на одруку. b — папір із
// довідника НБУ, nil — там його немає. Без запиту й без сховища: імпорт виписки
// мусить тримати те саме правило, що й форма.
func checkLot(l domain.Lot, b *domain.Bond, today domain.Date) (doubts, error) {
	if err := notFuture("дата купівлі", l.BuyDate, today); err != nil {
		return nil, err
	}
	if l.Fee != nil && l.Fee.IsNegative() {
		return nil, engine.BadRequestf("комісія не буває відʼємною")
	}
	if err := bondPriceFits(b, l.PricePerBond); err != nil {
		return nil, err
	}
	if b == nil {
		return doubts{l.ISIN + " немає в довіднику НБУ — перевір цифри. Якщо папір щойно розміщений, онови довідник: до того його вартість і виплати невідомі."}, nil
	}
	if !l.BuyDate.Before(b.Maturity) {
		return nil, engine.BadRequestf("%s погашено %s, а купівля — %s", l.ISIN, b.Maturity, l.BuyDate)
	}
	return bondPriceDoubts(b, l.PricePerBond), nil
}

// rateDoubts — курс брокера далі ніж на 15 % від курсу НБУ на день угоди.
// Саме того дня: сьогоднішній питав би про кожну купівлю минулих років.
func (s *Server) rateDoubts(ctx context.Context, cur, rate string, on domain.Date) (doubts, error) {
	if strings.TrimSpace(rate) == "" {
		return nil, nil
	}
	got, err := domain.ParseDecimalToScale(rate, rateScale)
	if err != nil {
		return nil, err
	}
	nbu, err := s.st.RatePointOnOrBefore(ctx, cur, on)
	if err != nil {
		return nil, err
	}
	if nbu.RateE4 == 0 || (got*100 <= nbu.RateE4*115 && got*100 >= nbu.RateE4*85) {
		return nil, nil
	}
	return doubts{fmt.Sprintf("Курс %s далекий від курсу НБУ %s на %s — перевір.",
		decText(got, rateScale), decText(nbu.RateE4, rateScale), nbu.Date)}, nil
}

// depositDoubts — ставка, якої банки не дають: 15,5 без коми стає 155.
func depositDoubts(d domain.Deposit) doubts {
	if d.RateBP <= 4000 {
		return nil
	}
	return doubts{fmt.Sprintf("Ставка %s %% річних — перевір, чи не загубилась кома.", decText(d.RateBP, 2))}
}

// topupFits — поповнення живе лише всередині вкладу: покладене до відкриття чи
// після погашення не заробляє нічого й ніколи не повертається.
func topupFits(d domain.Deposit, on domain.Date) error {
	end, what := d.MaturityDate, "погашення"
	if d.ClosedDate != "" {
		end, what = d.ClosedDate, "розірвання"
	}
	if on.Before(d.OpenDate) || on.After(end) {
		return engine.BadRequestf("поповнення від %s поза строком вкладу: відкриття %s, %s %s", on, d.OpenDate, what, end)
	}
	return nil
}

// askReserve — рух, після якого готівки резерву стане менше нуля або не
// поменшає на всю суму (takenDoubts).
//
// Готівка — разом із грошима погашених вкладів і паперів, а не сумою рухів, і
// по всій валюті: місце зняття часто не пишуть. У поповнення воно відоме, тож
// його правка (op.ID) питає про місце, як і видалення (askSource).
func (s *Server) askReserve(r *http.Request, op store.ReserveOp) error {
	ops, err := s.st.ListReserveOps(r.Context())
	if err != nil {
		return err
	}
	if op.Bank, err = s.st.BrokerName(r.Context(), op.Bank); err != nil {
		return err
	}
	source := false
	if i := slices.IndexFunc(ops, func(o store.ReserveOp) bool { return o.ID == op.ID }); i >= 0 {
		source = ops[i].Amount > 0
		ops = slices.Delete(ops, i, i+1)
	}
	was, will, err := s.ReserveCash(r.Context(), append(ops, op), nil, nil, nil)
	if err != nil {
		return err
	}
	out := totalDoubts(was, will, "в резерві")
	if source {
		out = sourceDoubts(was, will, "")
	}
	return append(out, takenDoubts(will, "")...).ask(r)
}

// askGoal — те саме, що askReserve, для готівки цілі. op.ID — правка.
func (s *Server) askGoal(r *http.Request, op store.GoalOp) error {
	ops, err := s.st.ListGoalOps(r.Context())
	if err != nil {
		return err
	}
	if op.Bank, err = s.st.BrokerName(r.Context(), op.Bank); err != nil {
		return err
	}
	source := false
	if op.ID != 0 {
		i := slices.IndexFunc(ops, func(o store.GoalOp) bool { return o.ID == op.ID })
		if i < 0 {
			return fmt.Errorf("рух цілі: %w", store.ErrNotFound)
		}
		source = ops[i].Amount > 0
		ops = slices.Delete(ops, i, i+1)
	}
	return s.askGoals(r, append(ops, op), source, op.Currency)
}

// askGoals — те саме питання до всього журналу рухів ops. source — запис, що приніс
// гроші, міняється чи зникає, і тоді спершу питають про його місце.
func (s *Server) askGoals(r *http.Request, ops []store.GoalOp, source bool, cur string) error {
	out, err := s.goalDoubts(r.Context(), ops, nil, source, cur)
	if err != nil {
		return err
	}
	return out.ask(r)
}

// goalDoubts — цілі, де готівки стане менше нуля, коли рухами будуть ops, а вкладами
// deps (engine.GoalCash). cur — валюта запису, нею й відповідаємо.
//
// Дивиться на ГОТІВКУ, а не на зібране: гроші в діючому вкладі рухом не зняти. Доки
// рахувалось зібране разом із вкладом, зняття 25 000 ₴ із цілі, де готівкою 5 000,
// а решта у вкладі, проходило мовчки.
func (s *Server) goalDoubts(ctx context.Context, ops []store.GoalOp, deps []domain.Deposit, source bool, cur string) (doubts, error) {
	was, will, err := s.GoalCash(ctx, ops, deps)
	if err != nil {
		return nil, err
	}
	rates, err := s.Rates(ctx)
	if err != nil {
		return nil, err
	}
	var out doubts
	for i, g := range will {
		var short doubts
		switch {
		case deps != nil: // вклад бере й повертає гроші лише у своїй валюті
			short = sourceDoubts(was[i].Cash, g.Cash, g.Name)
		case source:
			short = cashDoubts(inOneCurrency(was[i].Cash, true, cur, rates), inOneCurrency(g.Cash, true, cur, rates), cashOf(g.Name))
		}
		if len(short) == 0 {
			short = totalDoubts(inOneCurrency(was[i].Cash, false, cur, rates), inOneCurrency(g.Cash, false, cur, rates), cashOf(g.Name))
		}
		out = append(append(out, short...), takenDoubts(g.Cash, g.Name)...)
		out = append(out, movedDoubts(was[i], deps)...)
	}
	return out, nil
}

// inOneCurrency — готівка цілі, уся у валюті cur: за місцями чи разом. Ціль у доларах збирають і
// гривнею, а платять за неї доларами, тож по валютах мінус буває законно. Валюта — та,
// що в запису: «лежить 220 000 ₴» нічого не каже тому, хто знімає долари.
//
// Мінус до гривні — округлення: кожен рух переведено за курсом окремо.
func inOneCurrency(cash map[engine.ReserveSpot]engine.SpotCash, places bool, cur string, rates fx.Rates) map[engine.ReserveSpot]engine.SpotCash {
	uah := map[engine.ReserveSpot]int64{}
	for at, c := range cash {
		if u, err := fx.ToUAH(money.New(c.Total(), at.Currency), rates); err == nil {
			if at.Currency = cur; !places {
				at.Bank, at.Place = "", ""
			}
			uah[at] += u.Amount()
		}
	}
	out := map[engine.ReserveSpot]engine.SpotCash{}
	for at, v := range uah {
		if v < 0 && v >= -100 {
			v = 0
		}
		if own, err := fx.FromUAH(money.New(v, money.UAH), cur, rates); err == nil {
			out[at] = engine.SpotCash{Journal: own.Amount()}
		}
	}
	return out
}

// depositGoalDoubts — те саме, коли міняються самі вклади: погашений вклад цілі —
// джерело її грошей, і їх уже могли зняти. А вклад, датований між погашенням
// попереднього і зняттям цих грошей, «бере» їх собі.
func (s *Server) depositGoalDoubts(ctx context.Context, deps []domain.Deposit, cur string) (doubts, error) {
	return s.goalDoubts(ctx, nil, deps, false, cur)
}

// movedDoubts — новий вклад цілі g чи поповнення, коли її погашене лежить в іншій
// установі. Там воно й лишиться: погашене дістає лише вклад у тій самій
// (engine/earmark_pool.go), — і перекладені в новий банк гроші порахувались би двічі.
// Резерв це місце вибирає в полі «Гроші», а в цілі такого поля немає, тож питаємо.
//
// Менше пʼятої частини того, чого не взято тут, — не джерело вкладу, а залишок: тіло
// переклали, зняли рухом, а відсотки лишили. Про такий не питаємо.
func movedDoubts(g engine.GoalHeld, deps []domain.Deposit) doubts {
	for _, d := range deps {
		if d.GoalID != g.ID {
			continue
		}
		cost, on := int64(0), d.OpenDate
		if d.ID == newRecord {
			cost = d.Principal
		}
		for _, t := range d.Topups {
			if t.ID == newRecord {
				cost, on = t.Amount, t.Date
			}
		}
		var lying int64
		var out doubts
		for _, r := range g.Repaid {
			switch {
			case r.Currency != d.Currency || domain.Date(r.Since).After(on):
			case r.Bank == d.Bank:
				cost -= r.Amount.Minor()
			default:
				lying += r.Amount.Minor()
				out = append(out, fmt.Sprintf("Погашене цілі «%s» і далі лежить готівкою (%s): %s. Якщо це ті самі гроші, після запису зніми їх звідти рухом цілі, інакше вони порахуються двічі.",
					g.Name, spotName(r.Bank, ""), engine.MoneyText(money.New(r.Amount.Minor(), r.Currency))))
			}
		}
		if cost > 0 && lying*5 >= cost {
			return out
		}
	}
	return nil
}

// askNav — ЧВОПА, що більш ніж у півтора раза розходиться з обома найближчими за
// датою відомими: так виглядають переплутані сума й одиниці або зайвий нуль.
// Питання одне на всю вклеєну історію — перше.
//
// Відоме — усе записане, разом із тим, що саме правлять: незмінне число
// збігається саме із собою, і правка нотатки ні про що не питає. Тому ж однієї
// найближчої мало: коли правлять одруку, найближча — вона сама, і питання
// підозрювало б правильне число.
func (s *Server) askNav(r *http.Request, npfID int64, check string, fresh ...domain.NPFNav) error {
	var all []domain.NPFNav
	accounts, err := s.st.ListNPFAccounts(r.Context())
	if err != nil {
		return err
	}
	for _, a := range accounts {
		if a.ID == npfID {
			all = append(all, domain.NPFNav{Date: a.NavDate, Nav: a.Nav})
		}
	}
	pts, err := s.st.ListNPFNav(r.Context())
	if err != nil {
		return err
	}
	for _, p := range pts {
		if p.NPFID == npfID {
			all = append(all, p)
		}
	}
	ops, err := s.st.ListNPFOps(r.Context())
	if err != nil {
		return err
	}
	for _, o := range ops {
		if o.NPFID == npfID {
			all = append(all, domain.NPFNav{Date: o.Date, Nav: o.NavE6()})
		}
	}
	return navDoubts(fresh, all, check).ask(r)
}

func navDoubts(fresh, known []domain.NPFNav, check string) doubts {
	all := append(slices.Clone(known), fresh...)
	days := make([]int64, len(all)) // історію вклеюють тисячами рядків
	for i, p := range all {
		days[i] = p.Date.Time().Unix() / 86400
	}
	far := func(a, b int64) bool { return a*2 > b*3 || a*3 < b*2 }
	for i, p := range fresh {
		var near, next domain.NPFNav
		best, second := int64(math.MaxInt64), int64(math.MaxInt64)
		for j, k := range all {
			gap := max(days[j]-days[len(known)+i], days[len(known)+i]-days[j])
			if j == len(known)+i || k.Nav <= 0 {
				continue
			}
			// З рівновіддалених перша та, з якою число сходиться.
			fits := !far(p.Nav, k.Nav)
			if gap < best || (gap == best && fits) {
				near, best, next, second = k, gap, near, best
			} else if gap < second || (gap == second && fits) {
				next, second = k, gap
			}
		}
		if near.Nav > 0 && p.Nav > 0 && far(p.Nav, near.Nav) && (next.Nav == 0 || far(p.Nav, next.Nav)) {
			return doubts{fmt.Sprintf("ЧВОПА %s на %s далека від %s на %s — перевір %s.",
				decText(p.Nav, npfScaleDigits), p.Date, decText(near.Nav, npfScaleDigits), near.Date, check)}
		}
	}
	return nil
}

// decText — число з цілого масштабу так, як його пишуть: «44,1», а не 441000.
func decText(v int64, scale int) string {
	return strings.Replace(strconv.FormatFloat(float64(v)/math.Pow10(scale), 'f', -1, 64), ".", ",", 1)
}
