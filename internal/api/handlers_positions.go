// Позиції, календар виплат і драбина погашень.

package api

import (
	"net/http"
	"time"

	"github.com/ODDsama/oddinvest/internal/domain"
	"github.com/ODDsama/oddinvest/internal/engine"
	"github.com/ODDsama/oddinvest/internal/state"
	money "github.com/Rhymond/go-money"
)

func (s *Server) handlePositions(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	lots, sales, bonds, pays, err := s.Portfolio(ctx)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	today := domain.NewDate(time.Now())
	arrived, err := s.Arrived(ctx, today)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	pos, err := domain.Positions(bonds, pays, lots, sales, today, arrived)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	// ownJSON — портфельна частина паперу, що лежить і в резерві: у списку
	// позицій резерв стоїть окремо, і його папери серед ОВДП були б другим
	// разом.
	type ownJSON struct {
		Qty     int64            `json:"qty"`
		Nominal engine.MoneyJSON `json:"nominal"`
		RealPct float64          `json:"real_pct,omitempty"`
	}
	type posJSON struct {
		ISIN     string `json:"isin"`
		Currency string `json:"currency"`
		Qty      int64  `json:"qty"`
		// ReserveQty — скільки з них куплено в резерв (0078).
		ReserveQty int64 `json:"reserve_qty,omitempty"`
		// ReserveWorth — за скільки брокер викупить їх сьогодні; Own — решта.
		// Немає Own — папір лежить лише в одному з двох.
		ReserveWorth *engine.MoneyJSON `json:"reserve_worth,omitempty"`
		Own          *ownJSON          `json:"own,omitempty"`
		// ReserveRealPct — реальна дохідність резервної частини.
		ReserveRealPct float64          `json:"reserve_real_pct,omitempty"`
		Invested       engine.MoneyJSON `json:"invested"`
		Nominal        engine.MoneyJSON `json:"nominal"`
		Maturity       string           `json:"maturity"`
		DaysToMat      int              `json:"days_to_maturity"`
		NextDate       string           `json:"next_pay_date,omitempty"`
		NextAmt        engine.MoneyJSON `json:"next_pay_amount"`
		// YTMPct — дохідність до погашення за ТВОЄЮ собівартістю (з
		// комісією), а не за сьогоднішньою ціною довідника: питання тут
		// «скільки заробляю я», а не «скільки платить папір».
		// RealPct — вона ж після знецінення, тобто в сьогоднішній
		// купівельній спроможності. Саме RealPct порівнянний із фондом і
		// вкладом; YieldBasis каже, з чого число взялося.
		YTMPct     float64 `json:"ytm_pct,omitempty"`
		RealPct    float64 `json:"real_pct,omitempty"`
		YieldBasis string  `json:"yield_basis,omitempty"`
		// Rate — розклад тієї самої ставки (engine/rate_breakdown.go). Податку в
		// ОВДП немає взагалі, тож валова й чиста тут збігаються, і саме це
		// розклад і каже: у вкладі поруч між ними 23 в.п.
		RateParts *state.RateBreakdown `json:"rate_parts,omitempty"`
		// Unknown — паперу немає в кеші довідника НБУ. Кількість і вкладені
		// гроші відомі з самого лота, а номінал, дата погашення й виплати —
		// ні, тож вони приходять нулями.
		//
		// Прапорець існував у домені з коментарем «щоб UI не видавав ці нулі
		// за справжні» — і до UI не доходив: у цю відповідь його просто не
		// клали. Тобто нулі UI за справжні й видавав.
		Unknown bool `json:"unknown,omitempty"`
		// ОЗДП: nominal тут — вартість за ціною на ValuedOn; ValuedByLot —
		// та ціна з власної купівлі, бо котировки ще не вписали. NoRedemption —
		// у графіку НБУ немає погашення, тож прогноз цього паперу неповний.
		ValuedOn     string `json:"valued_on,omitempty"`
		ValuedByLot  bool   `json:"valued_by_lot,omitempty"`
		NoRedemption bool   `json:"no_redemption,omitempty"`
	}
	redeems := map[string]bool{}
	for _, p := range pays {
		if p.Type == domain.PayRedemption {
			redeems[p.ISIN] = true
		}
	}

	// Дохідність рахуємо по ISIN: позиція — це всі непродані лоти одного
	// паперу, і взята вона зважено по вкладеному, як і зведена цифра.
	deval := s.Devaluation(ctx)
	rc := s.NewRateContext(ctx, deval)
	ytmByISIN := map[string][]domain.YTMLot{}
	ownYTM := map[string][]domain.YTMLot{}
	reserveYTM := map[string][]domain.YTMLot{}
	reserveQty := map[string]int64{}
	var ownLots []domain.Lot
	for _, l := range lots {
		if !l.IsReserve {
			ownLots = append(ownLots, l)
		} else {
			reserveQty[l.ISIN] += domain.RemainingQtyNow(l, sales)
		}
		b, ok := bonds[l.ISIN]
		if !ok || b.Maturity.Before(today) {
			continue
		}
		q := domain.RemainingQtyNow(l, sales)
		if q == 0 {
			continue
		}
		ytmByISIN[l.ISIN] = append(ytmByISIN[l.ISIN], engine.YTMLot(l, q))
		if !l.IsReserve {
			ownYTM[l.ISIN] = append(ownYTM[l.ISIN], engine.YTMLot(l, q))
		} else {
			reserveYTM[l.ISIN] = append(reserveYTM[l.ISIN], engine.YTMLot(l, q))
		}
	}
	ownPos := map[string]domain.Position{}
	reserveWorth := map[string]int64{}
	if len(ownLots) < len(lots) {
		own, err := domain.Positions(bonds, pays, ownLots, sales, today, arrived)
		if err != nil {
			writeErr(w, http.StatusInternalServerError, err)
			return
		}
		for _, p := range own {
			ownPos[p.ISIN] = p
		}
		held, err := s.ReserveBonds(ctx, time.Now())
		if err != nil {
			writeErr(w, http.StatusInternalServerError, err)
			return
		}
		for _, b := range held {
			reserveWorth[b.ISIN] += b.Minor
		}
	}

	out := make([]posJSON, 0, len(pos))
	for _, p := range pos {
		row := posJSON{ISIN: p.ISIN, Currency: p.Currency, Qty: p.Qty,
			Invested: engine.ToMoneyJSON(p.Invested), Nominal: engine.ToMoneyJSON(p.Nominal),
			Maturity: string(p.Maturity), DaysToMat: p.DaysToMat,
			NextDate: string(p.NextPayDate), NextAmt: engine.ToMoneyJSON(p.NextPayAmt),
			Unknown: p.Unknown, ReserveQty: reserveQty[p.ISIN]}
		if m := bonds[p.ISIN].MarkOn(today); m != nil {
			row.ValuedOn, row.ValuedByLot = string(m.Date), m.Bought
		}
		row.NoRedemption = domain.IsExternal(p.ISIN) && !p.Unknown && !redeems[p.ISIN]
		// WeightedYTM віддає вже ВІДСОТКИ (ytm.go), на відміну від YTM,
		// що віддає частку. RealYield же працює з часткою — звідси /100.
		if y, ok := domain.WeightedYTM(ytmByISIN[p.ISIN], pays); ok {
			row.YTMPct = domain.Round2(y)
			row.RealPct = domain.Round2(engine.RealYield(y/100, p.Currency, deval) * 100)
			row.YieldBasis = "до погашення"
			row.RateParts = rc.Breakdown(y/100, y/100, p.Currency, "до погашення")
		}
		if row.ReserveQty > 0 {
			worth := engine.ToMoneyJSON(money.New(reserveWorth[p.ISIN], p.Currency))
			row.ReserveWorth = &worth
			if y, ok := domain.WeightedYTM(reserveYTM[p.ISIN], pays); ok {
				row.ReserveRealPct = domain.Round2(engine.RealYield(y/100, p.Currency, deval) * 100)
			}
			if o, ok := ownPos[p.ISIN]; ok {
				row.Own = &ownJSON{Qty: o.Qty, Nominal: engine.ToMoneyJSON(o.Nominal)}
				if y, ok := domain.WeightedYTM(ownYTM[p.ISIN], pays); ok {
					row.Own.RealPct = domain.Round2(engine.RealYield(y/100, p.Currency, deval) * 100)
				}
			}
		}
		out = append(out, row)
	}
	// Через презентер, як і решта відповідей. Гроші тут — MoneyJSON
	// (нативно, переклад їх не чіпає), але розклад ставки несе поля
	// money:"uah-only" (ІСЦ): без проходу вони лишались у доларовому
	// вигляді, де означали б «реальна проти гривневих цін» під доларами.
	if err := s.Present(ctx, &out); err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

// handleCalendar — усі рухи грошей від `from` (типово сьогодні) до `to`
// (типово без межі).
//
// `to` тут зʼявилось пізніше за `from`, і саме тому вкладка «Майбутнє»
// довго просила `from=1970-01-01` і малювала ВЕСЬ архів одним столом.
// /api/tax і /api/cashflow обидва беруть пару from+to; календар лишався
// винятком без причини.
//
// Межа, а не сторінка: помічник реінвесту відмовляється обмежувати свій
// перелік, бо «у таблиці є фільтри, сортування й пагінація»
// (engine/reinvest.go). Правильне прочитання цього для календаря —
// дати таблиці фільтр, а не дати API курсор: серверна пагінація забрала б
// клієнтське сортування, тобто виміняла б одну ваду на гіршу.
//
// Порожнє `to` означає «без межі» — тому додавання параметра нічого не
// змінює для того, хто його не передає.
//
// ОДИН РЯДОК НА ПАПІР І ДЕНЬ. Останній купон завжди приходить разом із
// погашенням, відсотки вкладу — разом із тілом, і в банку це одне
// надходження. Відмітка в них теж одна (ключ — ISIN і дата), тож два рядки
// давали дві кнопки: натиснута ставила «отримано» обом, а в розкладку йшла
// лише своя сума. Тіло їде окремим полем, бо для розкладки воно не дохід.
func (s *Server) handleCalendar(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	today := domain.NewDate(time.Now())
	from := today
	if q := r.URL.Query().Get("from"); q != "" {
		if d, err := domain.ParseDate(q); err == nil {
			from = d
		}
	}
	var to domain.Date
	if q := r.URL.Query().Get("to"); q != "" {
		if d, err := domain.ParseDate(q); err == nil {
			to = d
		}
	}
	cf, err := s.Calendar(ctx, from, today)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	type cfJSON struct {
		Date  string `json:"date"`
		ISIN  string `json:"isin"`
		Label string `json:"label,omitempty"`
		Type  int    `json:"type"`
		// Уся сума: стільки прийде в банк, а у фонду — стільки він заробив.
		engine.PayoutPart
		// KeptIn — у рядку є гроші резерву («reserve») чи цілі («goal») або те, на
		// що фонд сам докупив сертифікати («fund»). Own —
		// решта, яку можна розкладати; немає поля — нема й решти.
		KeptIn string             `json:"kept_in,omitempty"`
		Own    *engine.PayoutPart `json:"own,omitempty"`
		Status string             `json:"status,omitempty"`
	}
	// arrival — усе, що надійде за одним папером одного дня.
	type arrival struct {
		engine.CalendarItem
		body, keptBody int64
	}
	var days []arrival
	at := map[string]int{}
	key := func(it engine.CalendarItem) string { return it.ISIN + "|" + string(it.Date) }
	for _, item := range cf {
		if to != "" && item.Date > to {
			continue
		}
		a := arrival{CalendarItem: item}
		if item.Type != domain.PayCoupon {
			a.body, a.keptBody = item.Amount.Amount(), item.Kept
		}
		i, seen := at[key(item)]
		if !seen {
			at[key(item)] = len(days)
			days = append(days, a)
			continue
		}
		// Рядок із погашенням зветься погашенням, хоч би що в ньому ще було.
		d := &days[i]
		d.Type = max(d.Type, a.Type)
		d.Amount = money.New(d.Amount.Amount()+a.Amount.Amount(), a.Amount.Currency().Code)
		d.body += a.body
		d.Kept += a.Kept
		d.keptBody += a.keptBody
	}
	out := make([]cfJSON, 0, len(days))
	for _, d := range days {
		cur := d.Amount.Currency().Code
		row := cfJSON{Date: string(d.Date), ISIN: d.ISIN, Label: d.Label, Type: int(d.Type),
			PayoutPart: engine.NewPayoutPart(d.Amount.Amount(), d.body, cur), KeptIn: d.KeptIn, Status: d.Status}
		if own := d.Amount.Amount() - d.Kept; d.KeptIn != "" && own > 0 {
			p := engine.NewPayoutPart(own, d.body-d.keptBody, cur)
			row.Own = &p
		}
		out = append(out, row)
	}
	writeJSON(w, http.StatusOK, out)
}
