// Цілі накопичення — переклад зі сховища в те, з чого state.deriveGoals
// рахує прогрес.
//
// ЧОМУ ОКРЕМИЙ ФАЙЛ, А НЕ РЯДОК У БУДІВНИКУ. Той самий довід, що в шапці
// state_reserve_ladder.go: тут чотири перекази, і кожен потребує того,
// чого в пакеті state немає, — курсу (ціль у доларах, гроші в гривні),
// «сьогодні» (вікно темпу) і розкладки по місцях зберігання. Сама ж
// арифметика «скільки лишилось і чи встигаю» курсів не потребує взагалі й
// живе там, де її видно поруч із рештою правил.
//
// ГОЛОВНЕ РІШЕННЯ ЦЬОГО ФАЙЛА: ЗІБРАНЕ МІРЯЄТЬСЯ СЬОГОДНІШНІМ КУРСОМ.
//
// Ціль у доларах, а відкладати можна й гривнею — отже, питання «скільки
// зібрано» має два різні чесні прочитання. Перше: перевести кожен рух у
// долари курсом ЙОГО ДНЯ й скласти. Друге: скласти в гривні й перевести
// сьогоднішнім курсом. Взято друге, і це не зручність.
//
// Питання, на яке відповідає ціль, — «чи вистачить мені на авто». Гривні,
// відкладені торік, купують сьогодні стільки доларів, скільки за них дають
// СЬОГОДНІ; скільки вони купували торік, для покупки авто не важить ніяк.
// Перший спосіб намалював би прогрес, якого немає, — і рівно в той момент,
// коли девальвація відкинула тебе назад, застосунок казав би «усе за
// планом».
//
// Курс на дату події (fx_asof.go) тут ні до чого: він відповідає на інше
// питання — «скільки коштувала подія, коли вона сталась», і потрібен
// податковому звіту, де база рахується саме на дату.
package engine

import (
	"cmp"
	"context"
	"strings"
	"time"

	money "github.com/Rhymond/go-money"

	"github.com/ODDsama/oddinvest/internal/domain"
	"github.com/ODDsama/oddinvest/internal/fx"
	"github.com/ODDsama/oddinvest/internal/state"
	"github.com/ODDsama/oddinvest/internal/store"
)

// goalsBuilt — усе, що будівник дістає з цілей за один прохід.
//
// Структурою, а не чотирма поверненнями: три з чотирьох потрібні різним
// споживачам (документ, капітал, валютні частки), і нумерувати їх у
// сигнатурі означало б плутати місцями два map[string]float64.
type goalsBuilt struct {
	// Input — готові рядки для state.deriveGoals.
	Input []state.GoalInput
	// UAH — усі цілі разом, грн-екв.; ByCur — валютна експозиція за валютою
	// САМИХ ГРОШЕЙ, а не за валютою цілі (аргумент — у capital.go).
	UAH   float64
	ByCur map[string]state.Money
	// CashUAH — частина UAH, яку можна взяти сьогодні: журнал і пул, БЕЗ тіл
	// цільових вкладів. Читає її лише ліквідність: там вклад цілі проходить
	// звичайним строковим, і повна сума порахувала б його двічі — і «під
	// рукою», і «замкнено». Той самий поділ, що в reserveLiquidUAH.
	CashUAH float64
	// MovedUAH — скільки покладено в цілі за ПОТОЧНИЙ місяць, нетто.
	// Дзеркалить ReserveMovedUAH і потрібне тому самому: стеля наповнення
	// віднімає вже відкладене, інакше порада висіла б незмінною.
	MovedUAH float64
	// ByBank — журнал і пул цілей за установою, грн-екв., нетто; ключ "" —
	// без установи (готівка). Для картки концентрації. Вкладів цілей тут
	// немає: їхній банк будівник рахує сам, разом з усіма вкладами.
	ByBank map[string]float64
}

// buildGoals зводить цілі та їхні журнали.
//
// Рухи розкладаються по цілях ОДНИМ проходом: ListGoalOps віддає весь
// журнал разом навмисно (див. її коментар), і запит на кожну ціль означав
// би N звернень до сховища на кожен /api/summary.
// deps — вклади, позначені ціллю (0062), розкладені за її id. Вони
// заходять сюди, а не додаються будівником окремо, бо гроші цілі мусить
// зводити ОДНЕ місце: два додавання роздули б капітал на тіло вкладу, і
// побачити це можна було б лише на інваріанті зведення.
//
// flows — журнал руху на межі інструмента (state_flows.go): вклад під ціль,
// відкритий чи поповнений новими грошима, — таке саме відкладене, як рух у
// журналі цілі. Без нього темп цілі, на яку збирають вкладом, був нулем.
func buildGoals(goals []store.Goal, ops []store.GoalOp,
	deps map[int64][]domain.Deposit, pools earmarkPools, flows []instrFlow,
	rates fx.Rates, today domain.Date, now time.Time) goalsBuilt {

	out := goalsBuilt{ByCur: map[string]state.Money{}, ByBank: map[string]float64{}}
	if len(goals) == 0 {
		return out
	}

	type acc struct {
		uah        float64
		byCur      map[string]state.Money
		places     map[string]state.Money
		lastMove   string
		windowUAH  float64
		windowFrom domain.Date
		hasWindow  bool
		movedUAH   float64
	}
	per := make(map[int64]*acc, len(goals))
	for _, g := range goals {
		per[g.ID] = &acc{byCur: map[string]state.Money{}, places: map[string]state.Money{}}
	}

	put := func(a *acc, on domain.Date, v float64, swap bool) {
		// Темп — за тим самим вікном і без разових переходів із резерву, як і
		// темп поповнень портфеля (paceMoves).
		if n := domain.DaysBetween(on, today); !swap && n >= 0 && n <= actualWindowDays {
			a.windowUAH += v
			if !a.hasWindow || on.Before(a.windowFrom) {
				a.windowFrom, a.hasWindow = on, true
			}
		}
		// Покладене цього місяця — нетто, як і в резерву: воно віднімається
		// зі стелі наповнення, тож зняття мусить її повертати.
		if on.Year() == now.Year() && int(on.Month()) == int(now.Month()) {
			a.movedUAH += v
			out.MovedUAH += v
		}
	}

	for _, op := range ops {
		a := per[op.GoalID]
		if a == nil {
			// Рух під ціллю, якої немає. FK це унеможливлює, але сирий рядок
			// із бекапу старшої схеми міг би дійти сюди — і мовчки роздути
			// капітал на суму, яку нема до чого віднести.
			continue
		}
		u, err := fx.ToUAH(money.New(op.Amount, op.Currency), rates)
		if err != nil {
			// Невідомий код валюти. Пропускаємо саме рух, а не всю ціль:
			// решта журналу правдива, і показати її краще, ніж не показати
			// нічого (той самий підхід, що в reserveLadderInput).
			continue
		}
		v := float64(u.Amount()) / 100
		a.uah += v
		a.byCur[op.Currency] = a.byCur[op.Currency].Add(state.Minor(op.Amount, op.Currency))
		place := cmp.Or(op.Bank, strings.TrimSpace(op.Place), "—")
		a.places[place] = a.places[place].Add(state.Major(v, money.UAH))
		out.ByBank[op.Bank] += v
		if string(op.Date) > a.lastMove {
			a.lastMove = string(op.Date)
		}
		put(a, op.Date, v, false)
	}
	// Лише рух: саме тіло вкладу в «зібрано» додається нижче, з deps.
	for _, f := range flows {
		a := per[f.GoalID]
		if a == nil {
			continue
		}
		if u, err := fx.ToUAH(money.New(-f.Amount, f.Currency), rates); err == nil {
			put(a, f.Date, float64(u.Amount())/100, f.FromReserve)
		}
	}

	// Пул цілі — гроші її погашених вкладів, ще не перевкладені
	// (earmark_pool.go). Зібране, як і журнал, але не новий рух: у темп і
	// «покладено цього місяця» не входить.
	for k, v := range pools.left {
		a := per[k.goal]
		if k.goal == 0 || a == nil || v <= 0 {
			continue
		}
		u, err := fx.ToUAH(money.New(v, k.cur), rates)
		if err != nil {
			continue
		}
		uv := float64(u.Amount()) / 100
		a.uah += uv
		a.byCur[k.cur] = a.byCur[k.cur].Add(state.Minor(v, k.cur))
		a.places[k.bank] = a.places[k.bank].Add(state.Major(uv, money.UAH))
		// Пул — гроші погашеного вкладу, тобто вони в банку, навіть коли
		// назви банку вклад не мав: «—», як у самого вкладу, а не готівка.
		out.ByBank[cmp.Or(k.bank, "—")] += uv
	}

	for _, g := range goals {
		out.CashUAH += per[g.ID].uah
	}

	// Вклади цілі — те саме зібране, лише в іншій формі зберігання, тож
	// вони лягають у той самий накопичувач: тіло йде в «зібрано», банк —
	// у місця, валюта — в експозицію. Окремої суми немає навмисно (довід
	// у шапці параметра deps).
	//
	// Ставка збирається ПОРУЧ і зважується тілом. Вона й є те, заради чого
	// цільовий вклад заводять: доти гроші цілі лежали під нуль, а ціна
	// цілі росла на інфляцію, і потрібний темп рахувався так, ніби це
	// нікого не стосується.
	rateWeighted := map[int64]float64{}
	rateWeight := map[int64]float64{}
	for id, list := range deps {
		a := per[id]
		if a == nil {
			continue // вклад на цілі, якої немає: той самий довід, що з рухом
		}
		for _, d := range list {
			body := d.BalanceAt(today)
			u, err := fx.ToUAH(money.New(body, d.Currency), rates)
			if err != nil {
				continue
			}
			v := float64(u.Amount()) / 100
			a.uah += v
			a.byCur[d.Currency] = a.byCur[d.Currency].Add(state.Minor(body, d.Currency))
			place := cmp.Or(strings.TrimSpace(d.Bank), "—")
			a.places[place] = a.places[place].Add(state.Major(v, money.UAH))
			// Вклад без ставки у зважування не входить узагалі — нуль там
			// був би не «нульова дохідність», а «невідома». Той самий
			// довід, що у зведеній дохідності (state_builder.go).
			if d.RateBP > 0 && v > 0 {
				rateWeighted[id] += d.EffectiveNetRate() * 100 * v
				rateWeight[id] += v
			}
		}
	}

	for _, g := range goals {
		a := per[g.ID]
		rate := goalRate(g.Currency, rates)
		in := state.GoalInput{
			ID: g.ID, Name: g.Name, Currency: g.Currency,
			TargetNative: state.Minor(g.TargetAmount, g.Currency),
			TargetUAH:    state.Major(float64(g.TargetAmount)/100*rate, money.UAH),
			CollectedUAH: state.Major(a.uah, money.UAH),
			// У валюту цілі — СЬОГОДНІШНІМ курсом; довід у шапці файла.
			CollectedNative: state.Major(a.uah/rate, g.Currency),
			ByCurrency:      pruneZero(a.byCur),
			Places:          pruneZero(a.places),
			Repaid:          pools.repaid(g.ID),
			LastMove:        a.lastMove,
			DueDate:         string(g.DueDate),
			DoneDate:        string(g.DoneDate),
			MovedUAH:        state.Major(a.movedUAH, money.UAH),
		}
		if w := rateWeight[g.ID]; w > 0 {
			in.RatePct = domain.Round2(rateWeighted[g.ID] / w)
		}
		if a.hasWindow && a.windowUAH > 0 {
			months := paceMonths(a.windowFrom, today)
			in.ActualUAH = state.Major(a.windowUAH/months, money.UAH)
			in.ActualNative = state.Major(in.ActualUAH.Major()/rate, g.Currency)
		}
		out.Input = append(out.Input, in)

		// У капітал і в експозицію йдуть гроші, які ПІД ціллю ще лежать.
		// Закрита ціль потрапляє сюди на тих самих правах: якщо річ куплена,
		// журнал уже має зняття й залишок нульовий, а якщо ні — гроші справді
		// є. Окремого правила для done_date тут свідомо немає.
		out.UAH += a.uah
		for cur, v := range a.byCur {
			if u, err := fx.ToUAH(money.New(v.Minor(), cur), rates); err == nil {
				out.ByCur[cur] = out.ByCur[cur].Add(state.Of(u))
			}
		}
	}
	out.MovedUAH = domain.Round2(out.MovedUAH)
	return out
}

// GoalHeld — зібране в цілі й готівка з нього за місцями.
type GoalHeld struct {
	state.GoalInput
	Cash map[ReserveSpot]SpotCash
}

// GoalsCollected — цілі зараз і такі, якими стануть, коли рухами будуть ops, а
// вкладами deps (nil — ті, що є). Правдиве тут лише зібране: темп рахують ще й за
// журналом інструментів, а його тут немає.
//
// Перераховується цілком, як ReserveCash: гроші погашеного вкладу могла вже взяти
// пролонгація, і відняти його суму було б неправдою.
func (e *Engine) GoalsCollected(ctx context.Context, ops []store.GoalOp, deps []domain.Deposit) (was, will []GoalHeld, err error) {
	now := time.Now()
	today := domain.NewDate(now)
	src, err := e.loadSources(ctx, today)
	if err != nil {
		return nil, nil, err
	}
	arrived := domain.Arrived(src.statuses, today)
	count := func() ([]GoalHeld, error) {
		held := map[int64][]domain.Deposit{}
		for _, d := range src.termDeposits {
			if d.GoalID != 0 && depositHeld(d, arrived, today) {
				held[d.GoalID] = append(held[d.GoalID], d)
			}
		}
		pools, err := buildEarmarkPools(src, arrived, today)
		var out []GoalHeld
		for _, g := range buildGoals(src.goals, src.goalOps, held, pools, nil, src.rates, today, now).Input {
			out = append(out, GoalHeld{g, src.spotCash(pools, g.ID)})
		}
		return out, err
	}
	if was, err = count(); err != nil {
		return nil, nil, err
	}
	if src.goalOps = ops; deps != nil {
		src.termDeposits = deps
	}
	will, err = count()
	return was, will, err
}

// goalRate — курс валюти цілі в гривні. Одиниця для гривні й для
// невідомого: нуль пішов би в знаменник (та сама причина, що в allocRate).
func goalRate(cur string, rates fx.Rates) float64 {
	if r, ok := fx.RateMajor(cur, rates); ok && r > 0 {
		return r
	}
	return 1
}

// pruneZero прибирає копійчані залишки, які лишаються після нетто.
//
// Ціль, куди поклали 5 000 ₴ і звідти ж їх узяли, не мусить показувати
// «UAH — 0,00 ₴»: рядок є, суми немає, і читається це як загублені гроші.
// Той самий прийом уже стоїть для місць резерву в state_builder.go.
func pruneZero(m map[string]state.Money) map[string]state.Money {
	for k, v := range m {
		if v.IsZero() {
			delete(m, k)
		}
	}
	if len(m) == 0 {
		return nil
	}
	return m
}
