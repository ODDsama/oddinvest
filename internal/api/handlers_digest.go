package api

import (
	"fmt"
	"net/http"
	"strconv"
	"time"

	"github.com/ODDsama/oddinvest/internal/domain"
	"github.com/ODDsama/oddinvest/internal/engine"
	"github.com/ODDsama/oddinvest/internal/state"
	"github.com/ODDsama/oddinvest/internal/store"
	money "github.com/Rhymond/go-money"
)

// Що змінилось за вікно — і ЧОМУ саме.
//
// Питання щоденне, а відповіді доти не було ніде. capital_delta_30 у
// документі дає рівно два числа — «на скільки змінився» і «скільки з
// цього внесено ззовні», — а решта злита в неявний залишок. Причина, з
// якої там більше нічого немає, записана в ha-oddinvest (sensor.py): одне
// число «заробило» змішало б курсову переоцінку з купонами. Довід чинний;
// висновок із нього — не «мовчати», а НАЗВАТИ доданки нарізно.
//
// ЩО РОЗКЛАД СТВЕРДЖУЄ, А ЩО НІ. Власні гроші й дохід — виміряні: вони
// проходять журналом, і кожен рядок має дату. Курсова переоцінка —
// ОБЧИСЛЕНА за НИНІШНІМ валютним обсягом: обсягу на початок вікна
// застосунок не зберігає (у знімку є частка долара, але немає євро), тож
// гроші, які зайшли всередині вікна, порахуються повним рухом курсу.
// Решта — саме решта: ціни фондів, ЧВОПА НПФ, накопичений купон,
// округлення. Вона названа реш­ткою, а не розкладена, бо подобового
// джерела під нею немає, і вигадане було б гіршим за чесне «не знаю».
//
// REST-only, поза MQTT: це екран, а не стан портфеля.
//
// Сповіщень немає навмисно (рішення власника). Push вимагав би порогу
// «що вважати вартим сповіщення», тобто судження, якого застосунок не
// виносить ніде.
type digestCause struct {
	Key      string      `json:"key"`
	Label    string      `json:"label"`
	UAH      state.Money `json:"uah"`
	Measured bool        `json:"measured"`
	Why      string      `json:"why,omitempty"`
}

type digestResp struct {
	Days int `json:"days"`
	// FromDate — СПРАВЖНЯ дата знімка, а не межа вікна: демон міг лежати, і
	// підписати різницю замовленою датою означало б приписати їй проміжок,
	// якого вона не міряє. Той самий прийом, що в periodStructureOf.
	FromDate string `json:"from_date,omitempty"`
	// ToDate — завжди сьогодні, і це дата області (present: asof): «стало»
	// і причини — сьогоднішнім курсом, «було» — курсом дня знімка, дельта —
	// різниця перекладених.
	ToDate    string           `json:"to_date,omitempty" money:"asof"`
	FromUAH   state.Money      `json:"from_uah,omitzero" money:"asof=from_date"`
	ToUAH     state.Money      `json:"to_uah,omitzero"`
	DeltaUAH  state.Money      `json:"delta_uah" money:"diff=to_uah,from_uah"`
	DeltaPct  float64          `json:"delta_pct,omitempty" money:"pct=delta_uah,from_uah"`
	Causes    []digestCause    `json:"causes,omitempty"`
	Structure *periodStructure `json:"structure,omitempty"`
	Why       string           `json:"why,omitempty"`
}

// digestWindows — вікна, які має сенс питати. Три, а не довільне число:
// день («що сталося вчора»), тиждень («як пройшов тиждень») і тридцять
// днів — те саме вікно, що в capital_delta_30, щоб два екрани не давали
// різних чисел на те саме питання.
var digestWindows = map[int]bool{1: true, 7: true, 30: true}

func (s *Server) handleDigest(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	days := 7
	if q := r.URL.Query().Get("window"); q != "" {
		n, err := strconv.Atoi(q)
		if err != nil || !digestWindows[n] {
			writeErr(w, http.StatusBadRequest,
				fmt.Errorf("вікно може бути 1, 7 або 30 днів, не %q", q))
			return
		}
		days = n
	}
	now := time.Now()
	today := domain.NewDate(now)
	from := today.AddDays(-days)
	out := digestResp{Days: days}

	doc, err := s.BuildState(ctx, now)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	snaps, err := s.st.ListSnapshots(ctx, "", today.AddDays(-1))
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	// Кінець — стан на зараз, а не сьогоднішній ранковий знімок: рухи нижче
	// беруться по сьогодні включно, і покупка, записана вдень, стояла б у
	// «Своїх грошах» і не стояла в «Стало» — тобто йшла в «Решту» мінусом.
	snaps = append(snaps, store.SnapshotOf(today, doc))
	// Початок — ранок дня from, той самий знімок, що в capital_delta_30:
	// «до from+1», тобто останній не пізніший за from.
	st, why := periodStructureOf(snaps, from.AddDays(1), "проміжок", "проміжку")
	if st == nil {
		out.Why = why
		writeJSON(w, http.StatusOK, out)
		return
	}
	out.Structure = st
	out.FromDate, out.ToDate = st.FromDate, st.ToDate
	for _, row := range st.Rows {
		if row.Key == "capital" {
			out.FromUAH, out.ToUAH, out.DeltaUAH = row.Before, row.After, row.Delta
			if row.Before.Major() > 0 {
				out.DeltaPct = domain.Round2(row.Delta.Major() / row.Before.Major() * 100)
			}
		}
	}

	// Проміжок для потоків — ТОЙ САМИЙ, що між знімком і зараз. Інакше
	// причини покривали б інші дні, ніж різниця, яку вони пояснюють, і
	// залишок приймав би на себе чужі гроші. День знімка входить: знімок
	// ранковий, а гроші вносять удень (довід при buildCapitalDelta).
	events, err := s.CashEvents(ctx)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	fromD := domain.Date(st.FromDate)
	sum := engine.SummarizeCash(events, fromD, today)

	// Тіло погашення НЕ дохід: це повернення власних грошей. Капітал без
	// рахунків від нього падає, і те саме падіння стоїть у «Своїх грошах»
	// мінусом — тож причини й далі складаються в зміну. Той самий поділ,
	// що в «Рік у цифрах» (buildYear).
	var principal int64
	for _, e := range sum.Rows {
		if e.Principal {
			principal += e.UAH
		}
	}
	earned := sum.IncomeUAH - principal

	fx, fxWhy := s.DigestFX(ctx, doc, fromD)
	own, income := sum.Major(sum.OwnUAH()), sum.Major(earned)

	out.Causes = []digestCause{
		{Key: "own", Label: "Свої гроші", UAH: state.Major(own, money.UAH), Measured: true,
			Why: "гроші, вкладені в інструменти, мінус те, що з них повернулось, разом із резервом і цілями"},
		{Key: "income", Label: "Отримані виплати", UAH: state.Major(income, money.UAH), Measured: true,
			Why: "купони, дивіденди й відсотки, що надійшли; тіло погашення сюди не входить — це повернення власних грошей, а не заробіток"},
		{Key: "fx", Label: "Курс", UAH: state.Major(fx, money.UAH), Measured: false, Why: fxWhy},
		// Решта — ПІСЛЯ перекладу (нижче), а не тут: у доларовому вигляді
		// дельта — різниця перекладених «було» й «стало», кожне своїм
		// курсом, і гривнева решта, перекладена одним курсом, не зводила б
		// причини до дельти.
		{Key: "rest", Label: "Решта", UAH: state.Major(0, money.UAH), Measured: false,
			Why: "ціни фондів, ЧВОПА НПФ, накопичений купон, округлення — тут немає подобового джерела, тож це чесно решта, а не розкладка"},
	}
	if err := s.Present(ctx, &out); err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	rest := out.DeltaUAH
	for _, c := range out.Causes[:len(out.Causes)-1] {
		rest = rest.Sub(c.UAH)
	}
	out.Causes[len(out.Causes)-1].UAH = rest
	writeJSON(w, http.StatusOK, out)
}
