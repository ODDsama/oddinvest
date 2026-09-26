// Імпорт виписки: попередній перегляд і застосування.
//
// Два розбирачі, один шлях. Виписка Inzhur має власний розбирач (він не
// зводиться до зіставлення колонок — аргумент у internal/imports/
// profile.go), решта читається за ПРОФІЛЕМ, який людина задає раз.
// Усе, що йде після розбору, спільне й формату не знає взагалі.

package api

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/ODDsama/oddinvest/internal/domain"
	"github.com/ODDsama/oddinvest/internal/imports"
	"github.com/ODDsama/oddinvest/internal/store"
	money "github.com/Rhymond/go-money"
)

// pairLegQty — скільки сертифікатів у нозі конвертації. У виписці цього
// числа немає ні для джерела, ні для призначення, тож обидва виводяться.
//
// ДЖЕРЕЛО: конвертація забирає фонд ЦІЛКОМ, тож кількість — позиція на ту
// дату. Питати її в людини було б зайвим: журнал її вже знає.
//
// ПРИЗНАЧЕННЯ: сума ділена на ціну сертифіката з позначки на дату або
// найближчу попередню. Позначка ціни — це рівно та величина, якої бракує,
// і в неї вже є своя сутність, свій екран і своє сховище; окреме поле в
// перегляді імпорту довелось би тягнути через multipart, вигадувати ключ
// рядка, стабільний між сухим і справжнім прогоном, і жило б воно тільки
// там. Позначка ж лишається корисною далі — вона малює криву фонду.
//
// Порожня причина означає успіх; непорожня — текст для пропуску, і він
// мусить казати, ЩО зробити, а не лише що не вийшло.
func pairLegQty(op domain.FundOp, ops []domain.FundOp, marks []domain.FundPrice) (int64, string) {
	if op.Kind == domain.FundSell {
		upTo := make([]domain.FundOp, 0, len(ops))
		for _, o := range ops {
			if !o.Date.After(op.Date) {
				upTo = append(upTo, o)
			}
		}
		p := domain.FundPositions(upTo, nil)[op.Fund]
		if p == nil || p.Qty <= 0 {
			return 0, fmt.Sprintf("конвертація %s: у журналі немає сертифікатів на %s — заведи історію фонду",
				op.Fund, op.Date)
		}
		return p.Qty, ""
	}
	var price int64
	var on domain.Date
	for _, m := range marks {
		if m.Fund != op.Fund || m.Price <= 0 || m.Date.After(op.Date) {
			continue
		}
		if on == "" || m.Date.After(on) {
			price, on = m.Price, m.Date
		}
	}
	if price <= 0 {
		return 0, fmt.Sprintf("конвертація %s: додай позначку ціни сертифіката на %s, і рядок зайде",
			op.Fund, op.Date)
	}
	// Ціна — у 1/10000 гривні, сума — в копійках (див. FundPosition.LastPrice).
	// Заокруглюємо до найближчого: конвертують ціле число сертифікатів, а
	// зрізання давало б на 1943 паперах розбіжність у цілий сертифікат.
	qty := (op.Amount*100 + price/2) / price
	if qty <= 0 {
		return 0, fmt.Sprintf("конвертація %s: ціна %d на %s дає нуль сертифікатів", op.Fund, price, on)
	}
	return qty, ""
}

// couponWindow — наскільки дата купона у виписці може відійти від дати
// графіка НБУ. Брокер зараховує в день графіка або поруч (вихідні,
// пізно ввечері — вже наступним днем), а сусідні купони одного паперу
// стоять за пів року, тож тиждень нікого чужого не зачепить.
const couponWindow = 7

// matchCoupon — виплата купона з графіка, якій відповідає рядок виписки:
// найближча за датою серед купонів того самого паперу в межах вікна.
func matchCoupon(pays []domain.Payment, isin string, on domain.Date) (domain.Payment, bool) {
	var best domain.Payment
	bestGap := couponWindow + 1
	for _, p := range pays {
		if p.ISIN != isin || p.Type != domain.PayCoupon {
			continue
		}
		gap := domain.DaysBetween(p.PayDate, on)
		if gap < 0 {
			gap = -gap
		}
		if gap < bestGap {
			best, bestGap = p, gap
		}
	}
	return best, bestGap <= couponWindow
}

type outRow struct {
	Date   string `json:"date"`
	Kind   string `json:"kind"`
	Fund   string `json:"fund,omitempty"`
	Qty    int64  `json:"qty,omitempty"`
	Amount string `json:"amount"`
	Tax    string `json:"tax,omitempty"`
	Exists bool   `json:"exists"`
	// Conflict — та сама сума вже лежить у гаманці ручним рухом.
	// Поки обліку фондів не було, купівлі й продажі сертифікатів
	// доводилось записувати як поповнення/зняття; тепер операція фонду
	// теж рухає гаманець, тож стара пара стала б подвійним рахунком.
	// Для купона тут же — розбіжність суми виписки з графіком на лоти.
	Conflict string `json:"conflict,omitempty"`
}

// twins — дедуплікація ЛІЧИЛЬНИКОМ, а не множиною ключів.
//
// Множина робила з двох СПРАВДІ однакових рядків файлу один запис:
// автоінвест двічі за день на ту саму суму, два зняття в банкоматі, дві
// купівлі тієї самої кількості паперу. Тепер n-й однаковий рядок файлу —
// дубль лише коли таких у базі щонайменше n: два рядки заходять двома
// записами, а повтор того самого файлу не додає нічого.
type twins struct{ db, file map[string]int }

func newTwins() *twins { return &twins{db: map[string]int{}, file: map[string]int{}} }

// have — такий запис уже є в базі.
func (t *twins) have(key string) { t.db[key]++ }

// seen — ще один такий рядок у файлі; true — він уже має близнюка в базі.
func (t *twins) seen(key string) bool {
	t.file[key]++
	return t.file[key] <= t.db[key]
}

func abs64(v int64) int64 {
	if v < 0 {
		return -v
	}
	return v
}

// handleImportInzhur — POST /api/import/inzhur, історичний шлях.
//
// Лишається псевдонімом на один реліз, як робить таблиця LEGACY у
// web/js/routes.js: адреса, названа форматом, пережила появу профілів, і
// різко зламати її означало б зламати чиюсь закладку заради чистоти імені.
func (s *Server) handleImportInzhur(w http.ResponseWriter, r *http.Request) {
	s.importStatement(w, r, nil)
}

// handleImport — POST /api/import?profile=<назва>.
//
// Порожній profile (і «inzhur») означає вбудований розбір виписки Inzhur:
// він не профіль і профілем стати не може — аргумент у шапці міграції
// 0036 і в internal/imports/profile.go.
func (s *Server) handleImport(w http.ResponseWriter, r *http.Request) {
	name := strings.TrimSpace(r.URL.Query().Get("profile"))
	if name == "" || strings.EqualFold(name, inzhurProfile) {
		s.importStatement(w, r, nil)
		return
	}
	prof, err := s.st.GetImportProfile(r.Context(), name)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	if prof == nil {
		writeErr(w, http.StatusNotFound, fmt.Errorf("профілю %q немає", name))
		return
	}
	s.importStatement(w, r, prof)
}

// importSinceKey — водяний знак ПРОФІЛЮ (стан портфеля, app_state).
//
// Доти ключ був один на всі виписки (settings.import_since): імпорт
// картки 25-го ховав рядки брокерської виписки, старші за 25-те, і
// навпаки. Рішення власника (2026-09-24): свій для кожного профілю.
func importSinceKey(profile string) string {
	return "import_since:" + strings.ToLower(strings.TrimSpace(profile))
}

// importSince — водяний знак профілю; без нього — старий спільний ключ,
// щоб перше оновлення не почало перебирати всю історію з нуля.
func (s *Server) importSince(ctx context.Context, profile string) (string, error) {
	v, err := s.st.GetOwnState(ctx, importSinceKey(profile))
	if err != nil || v != "" {
		return v, err
	}
	return s.st.GetSetting(ctx, "import_since")
}

// nextImportSince — новий водяний знак після справжнього імпорту.
//
// Доти він ставав «сьогодні». Але рядки, пропущені з причиною, яку можна
// виправити («додай позначку ціни… і рядок зайде», «онови довідник»),
// після цього опинялись старшими за знак — і не заходили вже НІКОЛИ.
// Тепер: найпізніша дата розглянутих рядків (записаних чи вже наявних),
// але не пізніша за найраніший пропущений — його ще має бути видно.
// Рядки на самій межі розглянуться вдруге, і дедуплікація їх відкине.
func nextImportSince(prev string, rows []outRow, skipped []imports.Skipped) string {
	next := prev
	for _, r := range rows {
		if r.Date > next {
			next = r.Date
		}
	}
	for _, sk := range skipped {
		if sk.Date != "" && sk.Date < next {
			next = sk.Date
		}
	}
	return next
}

// handleImportSince — водяний знак профілю: показати й посунути руками
// («перезавантажити позаминулий місяць» інакше неможливе).
func (s *Server) handleImportSince(w http.ResponseWriter, r *http.Request) {
	profile := r.URL.Query().Get("profile")
	if profile == "" {
		profile = inzhurProfile
	}
	if r.Method == http.MethodPut {
		var req struct {
			Since string `json:"since"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeErr(w, http.StatusBadRequest, err)
			return
		}
		if req.Since != "" {
			if _, err := domain.ParseDate(req.Since); err != nil {
				writeErr(w, http.StatusBadRequest, err)
				return
			}
		}
		if err := s.st.SetOwnState(r.Context(), importSinceKey(profile), req.Since); err != nil {
			writeErr(w, http.StatusInternalServerError, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
		return
	}
	since, err := s.importSince(r.Context(), profile)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"since": since})
}

// inzhurProfile — назва вбудованого розбору. Іменем, а не літералом у
// трьох місцях: воно їде і в маршрут, і в UI-список профілів, і в
// значення брокера за замовчуванням.
const inzhurProfile = "inzhur"

// importStatement — спільний шлях імпорту: розбір за профілем (або
// вбудованим розбором Inzhur) і все, що йде далі.
//
// А далі йде те, що формату не знає взагалі: перегляд, дедуплікація,
// водяний знак, виявлення конфліктів із ручними рухами. Саме тому поява
// другого формату не зачепила жодного з цих механізмів — вони від початку
// працювали з рядками, а не з файлом.
//
// Два режими одним ендпойнтом: ?dry=1 лише показує, що буде зроблено, без
// запису. Стан між викликами не зберігаємо — файл лежить у користувача,
// і повторно надіслати його дешевше, ніж тримати серверну сесію, яку
// потім треба протухати.
//
// Дедуплікація обов'язкова: щомісячна виписка містить і старі рядки, тож
// без неї другий імпорт подвоїв би позицію.
func (s *Server) importStatement(w http.ResponseWriter, r *http.Request, prof *store.ImportProfile) {
	dry := r.URL.Query().Get("dry") == "1"
	broker := strings.TrimSpace(r.URL.Query().Get("broker"))
	if broker == "" {
		// Брокер за замовчуванням — назва профілю: у людини з двома
		// брокерами саме вона й відрізняє рахунки, а «inzhur» для чужої
		// виписки поклав би гроші не туди.
		broker = inzhurProfile
		if prof != nil {
			broker = prof.Name
		}
	}
	file, _, err := r.FormFile("file")
	if err != nil {
		writeErr(w, http.StatusBadRequest, fmt.Errorf("очікували файл у полі file: %w", err))
		return
	}
	defer file.Close()
	buf, err := io.ReadAll(io.LimitReader(file, 16<<20))
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	res, err := parseStatement(buf, prof)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}

	ctx := r.Context()
	// Помилку тут ковтати не можна: порожній набір означав би «нічого не
	// бачив раніше», і вся виписка лягла б дублями поверх наявного.
	deps, err := s.st.ListDeposits(ctx)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	lots, err := s.st.ListLots(ctx)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	// ЧОМУ ЗАПИС НЕ В ОДНІЙ ТРАНЗАКЦІЇ. Рядки пишуться по одному, і
	// помилка бази посеред файла лишає імпорт половинним. Це свідомо:
	// ключі «вже є» нижче засіяні рядками з бази, тож повторний імпорт того
	// самого файла пропускає записане й дописує решту — половинний імпорт
	// лікується повтором. Транзакція вимагала б протягти *sql.Tx крізь
	// AddFundOp/AddLot/AddDeposit, у яких свої BeginTx, — переробки сховища
	// заради рідкісного збою диска. Єдине, чого повтор не вилікує: пара
	// переказу фонду, розірвана між ногами, лишиться незвʼязаною (перша
	// нога вже «є», і її id повтор не дізнається). Якщо цей випадок
	// колись трапиться насправді — тоді й робити транзакцію, не раніше.
	//
	// Лот вважаємо тим самим за папером, датою й кількістю. Ціну в ключ
	// не беремо: та сама купівля, внесена вручну, могла бути округлена
	// інакше, і розбіжність у копійці не робить її іншою купівлею.
	lotSeen := newTwins()
	for _, l := range lots {
		lotSeen.have(fmt.Sprintf("%s|%s|%d", l.ISIN, l.BuyDate, l.Qty))
	}
	// Брокер — без регістру: ручне «Inzhur» і профільне «inzhur» — той
	// самий рахунок, і дубль між ними не мав ховатись за великою літерою.
	depSeen := newTwins()
	for _, d := range deps {
		depSeen.have(fmt.Sprintf("%s|%d|%s|%s", d.Date, d.Amount, d.Currency, strings.ToLower(d.Broker)))
	}
	// Операції фондів і позначки цін. Перші — щоб знати позицію фонду на
	// дату конвертації, другі — щоб перевести її суму в сертифікати.
	fundOps, err := s.st.ListFundOps(ctx)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	marks, err := s.st.ListFundPrices(ctx)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	// Тотожність операції фонду — МНОЖИНОЮ, засіяною з бази й поповнюваною
	// в циклі, як це вже зроблено для лотів і поповнень вище.
	//
	// Доти на кожен рядок ішов запит у базу, і два СПРАВДІ РІЗНІ рядки
	// одного файлу з однаковими датою, фондом, видом, кількістю й сумою
	// (автоінвест двічі за день на ту саму суму) давали один запис: перша
	// операція заходила, друга бачила її ж і вважала дублем СЕБЕ. У
	// перегляді обидві рахувались новими, у справжньому імпорті зникала
	// одна — і наступного разу вона зникала знову.
	fundKey := func(op domain.FundOp) string {
		return fmt.Sprintf("%s|%s|%s|%d|%d", op.Date, op.Fund, op.Kind, op.Qty, op.Amount)
	}
	// Ключ ноги конвертації — без кількості, і це не послаблення, а точніше
	// означення тотожності. Суму виписка СТВЕРДЖУЄ про обидві ноги;
	// кількість ми з неї ВИВОДИМО — джерелу з позиції фонду, призначенню з
	// ціни сертифіката. Після першого імпорту позиція джерела вже нульова,
	// тож ключ із кількістю при повторному прогоні не збігся б і в базу ліг
	// би другий, порожній продаж.
	pairKey := func(op domain.FundOp) string {
		return fmt.Sprintf("%s|%s|%s|%d", op.Date, op.Fund, op.Kind, op.Amount)
	}
	fundSeen, pairSeen := newTwins(), map[string]bool{}
	// orphanLeg — нога конвертації, що вже в базі, але БЕЗ пари: слід
	// імпорту, який упав між ногами. Повтор дописує другу ногу й
	// звʼязує її саме з цією (TestImportHealsHalfWrittenConversion).
	orphanLeg := map[string]int64{}
	for _, op := range fundOps {
		fundSeen.have(fundKey(op))
		pairSeen[pairKey(op)] = true
		if op.PairID == 0 && (op.Kind == domain.FundBuy || op.Kind == domain.FundSell) {
			orphanLeg[pairKey(op)] = op.ID
		}
	}
	// Купони. Грошей у журнал вони не пишуть — виплату рахує графік НБУ
	// на лоти (domain.FuturePayments), — тож «імпортувати купон» означає
	// поставити на виплату графіка позначку «Отримано», ту саму, що й
	// кнопка в календарі. «Вже є» — те, що Arrived і так вважає прийшлим:
	// минула дата або вже поставлена позначка.
	today := domain.NewDate(time.Now())
	var couponISINs []string
	for _, row := range res.Rows {
		if row.Kind == "coupon" {
			couponISINs = append(couponISINs, row.Fund)
		}
	}
	var couponPays []domain.Payment
	var sales []domain.Sale
	arrived := func(string, domain.Date) bool { return false }
	if len(couponISINs) > 0 {
		if couponPays, err = s.st.PaymentsFor(ctx, couponISINs); err != nil {
			writeErr(w, http.StatusInternalServerError, err)
			return
		}
		if sales, err = s.st.ListSales(ctx); err != nil {
			writeErr(w, http.StatusInternalServerError, err)
			return
		}
		statuses, serr := s.st.PaymentStatuses(ctx)
		if serr != nil {
			writeErr(w, http.StatusInternalServerError, serr)
			return
		}
		arrived = domain.Arrived(statuses, today)
	}
	couponSeen := map[string]bool{}
	// applied — журнал, яким він СТАНЕ: база плюс усе, що цей файл додає.
	// Потрібен позиції фонду на дату конвертації, і в сухому прогоні теж,
	// інакше перегляд показував би не ті кількості, що справжній імпорт.
	applied := append([]domain.FundOp(nil), fundOps...)
	// Перша нога кожної пари: id, до якого прив'яжеться друга.
	pairFirst := map[int]int64{}
	// Кількості пари рахуються РАЗОМ і одразу цілком, на першій же нозі.
	//
	// Наполовину заведена конвертація гірша за незаведену: у базі лишився
	// б вихід із фонду без входу в інший, тобто рівно та вигадка, якої
	// уникає парність. Тому якщо не виходить хоч одна нога — не заходить
	// жодна, і причина називається один раз, а не двічі.
	pairQty := map[int]map[domain.FundOpKind]int64{}
	pairSkip := map[int]string{}
	pairTold := map[int]bool{}
	planPair := func(pair int) {
		if _, done := pairQty[pair]; done {
			return
		}
		if _, bad := pairSkip[pair]; bad {
			return
		}
		qty := map[domain.FundOpKind]int64{}
		for _, r := range res.Rows {
			if r.Pair != pair {
				continue
			}
			kind := domain.FundBuy
			if r.Kind == "fund_sell" {
				kind = domain.FundSell
			}
			leg := domain.FundOp{Date: r.Date, Fund: r.Fund, Kind: kind, Amount: r.Amount}
			// Нога, що вже в базі, кількості не потребує — і рахувати її не
			// можна: позиція джерела вже містить цей самий продаж, дала б
			// нуль, і вся пара пропускалась би з «заведи історію фонду».
			if pairSeen[pairKey(leg)] {
				continue
			}
			q, why := pairLegQty(leg, applied, marks)
			if why != "" {
				pairSkip[pair] = why
				return
			}
			qty[kind] = q
		}
		pairQty[pair] = qty
	}

	// Водяний знак: усе, що старше за нього, не розглядаємо взагалі.
	// Виписка щомісяця приносить повну історію, і покладатись лише на
	// дедуплікацію більше не можна — після ручного підчищення журналу
	// старі рядки почали проситися назад.
	profName := inzhurProfile
	if prof != nil {
		profName = prof.Name
	}
	since, err := s.importSince(ctx, profName)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	out := struct {
		Rows     []outRow          `json:"rows"`
		Skipped  []imports.Skipped `json:"skipped"`
		Imported int               `json:"imported"`
		New      int               `json:"new"`
		// Since — від якої дати враховуємо, Before — скільки рядків
		// відсіяно як старіші. Списком їх не віддаємо: у файлі їх сотні,
		// і перегляд перетворився б на портянку.
		Since  string `json:"since,omitempty"`
		Before int    `json:"before,omitempty"`
		// BeforeFrom/BeforeTo — за який період відсіяне. Самої кількості
		// мало: «117 рядків не розглядались» читається як службова дрібниця
		// й пропускається очима. Саме так два з половиною роки дивідендів
		// не потрапляли в базу при кожному імпорті — екран не брехав,
		// але й не казав, ЩО саме він мовчки викинув.
		BeforeFrom string `json:"before_from,omitempty"`
		BeforeTo   string `json:"before_to,omitempty"`
		// Card — лише для карткового профілю (handlers_import_card.go).
		Card *importCard `json:"card,omitempty"`
	}{Rows: []outRow{}, Skipped: res.Skipped, Since: since}

	// Виписка картки йде своїм шляхом: у неї інші журнали (debt_ops,
	// debt_marks), інше означення дубля й звірка, яку пише не файл, а
	// людина. Тут лишається лише спільне — водяний знак і перегляд.
	var card *cardImport
	if prof != nil && prof.DebtID > 0 {
		var cerr error
		if card, cerr = s.newCardImport(ctx, prof.DebtID, r.URL.Query()); cerr != nil {
			writeErr(w, http.StatusBadRequest, cerr)
			return
		}
	}

	parserSkipped := len(out.Skipped) // далі — пропуски самого імпорту, з датами
	for _, row := range res.Rows {
		if since != "" && string(row.Date) < since {
			out.Before++
			if d := string(row.Date); out.BeforeFrom == "" || d < out.BeforeFrom {
				out.BeforeFrom = d
			}
			if d := string(row.Date); d > out.BeforeTo {
				out.BeforeTo = d
			}
			continue
		}
		cur := money.UAH
		var exists bool
		var conflict string
		if imports.IsCardKind(row.Kind) {
			if card == nil {
				out.Skipped = append(out.Skipped, imports.Skipped{Date: string(row.Date), Op: row.Note,
					Reason: "профіль не привʼязаний до картки"})
				continue
			}
			var cerr error
			if exists, cerr = card.take(ctx, row, dry); cerr != nil {
				writeErr(w, http.StatusInternalServerError, cerr)
				return
			}
			if !exists {
				out.New++
				if !dry {
					out.Imported++
				}
			}
			out.Rows = append(out.Rows, outRow{Date: string(row.Date), Kind: row.Kind,
				Fund: row.MCC, Amount: money.New(row.Amount, cur).Display(),
				Tax: money.New(0, cur).Display(), Exists: exists})
			continue
		}
		switch row.Kind {
		case "fund_buy", "fund_sell", "dividend":
			kind := domain.FundBuy
			if row.Kind == "fund_sell" {
				kind = domain.FundSell
			} else if row.Kind == "dividend" {
				kind = domain.FundDividend
			}
			op := domain.FundOp{Date: row.Date, Fund: row.Fund, Kind: kind, Qty: row.Qty,
				Amount: row.Amount, Tax: row.Tax, Currency: cur, Broker: broker, Note: "виписка"}
			key := fundKey(op)
			if row.Pair != 0 {
				// Нога конвертації. Перевірка тотожності стоїть ДО
				// обчислення кількості: рахувати позицію, вже зіпсовану
				// власним попереднім імпортом, означало б отримати іншу
				// кількість, інший ключ і другий запис тієї самої події.
				key = pairKey(op)
				exists = pairSeen[key]
				// Наявна нога без пари — половина пари з перерваного
				// імпорту: вона стає тією ногою, з якою звʼяжеться друга
				// (або звʼязується з уже записаною другою).
				if id, orphan := orphanLeg[key]; exists && orphan && !dry {
					if first, ok := pairFirst[row.Pair]; ok {
						if lerr := s.st.LinkFundOps(ctx, first, id); lerr != nil {
							writeErr(w, http.StatusInternalServerError, lerr)
							return
						}
					} else {
						pairFirst[row.Pair] = id
					}
					delete(orphanLeg, key)
				}
				if !exists {
					planPair(row.Pair)
					if why, bad := pairSkip[row.Pair]; bad {
						if !pairTold[row.Pair] {
							pairTold[row.Pair] = true
							out.Skipped = append(out.Skipped, imports.Skipped{
								Date: string(row.Date), Op: row.Fund, Reason: why})
						}
						continue
					}
					op.Qty = pairQty[row.Pair][kind]
					row.Qty = op.Qty
				}
			} else {
				exists = fundSeen.seen(key)
			}
			if !exists {
				pairSeen[pairKey(op)] = true
				applied = append(applied, op)
				if !dry {
					id, aerr := s.st.AddFundOp(ctx, op)
					if aerr != nil {
						writeErr(w, http.StatusInternalServerError, aerr)
						return
					}
					// Друга нога пари зв'язується з першою: кожна показує на
					// іншу, і далі читачі знають, що це переказ, а не угода.
					if row.Pair != 0 {
						if first, ok := pairFirst[row.Pair]; ok {
							if lerr := s.st.LinkFundOps(ctx, first, id); lerr != nil {
								writeErr(w, http.StatusInternalServerError, lerr)
								return
							}
						} else {
							pairFirst[row.Pair] = id
						}
					}
				}
			}
		case "bond_buy":
			key := fmt.Sprintf("%s|%s|%d", row.Fund, row.Date, row.Qty)
			exists = lotSeen.seen(key)
			if !exists {
				// Купон цього ж файлу рахується й на лот, який файл щойно
				// заводить, — у сухому прогоні теж, інакше перегляд
				// показував би нестачу, якої справжній імпорт не матиме.
				lots = append(lots, domain.Lot{ISIN: row.Fund, Qty: row.Qty, BuyDate: row.Date})
				if !dry {
					// Ціна за папір — сума ділена на кількість; залишок від
					// ділення кладемо в комісію, щоб сумарна вартість лота
					// збіглася з випискою до копійки. Зазвичай там і справді
					// сидить комісія брокера, вшита в ціну.
					per := row.Amount / row.Qty
					fee := row.Amount - per*row.Qty
					cur := money.UAH
					if b, berr := s.st.GetBond(ctx, row.Fund); berr == nil && b != nil {
						cur = b.Nominal.Currency().Code
					}
					var feeM *money.Money
					if fee > 0 {
						feeM = money.New(fee, cur)
					}
					if _, aerr := s.st.AddLot(ctx, domain.Lot{ISIN: row.Fund, Qty: row.Qty,
						PricePerBond: money.New(per, cur), Fee: feeM, BuyDate: row.Date,
						Channel: broker, Note: "виписка"}); aerr != nil {
						writeErr(w, http.StatusInternalServerError, aerr)
						return
					}
				}
			}

		case "coupon":
			pay, ok := matchCoupon(couponPays, row.Fund, row.Date)
			if !ok {
				out.Skipped = append(out.Skipped, imports.Skipped{Date: string(row.Date), Op: row.Fund,
					Reason: fmt.Sprintf("купона %s біля %s немає в графіку НБУ — онови довідник", row.Fund, row.Date)})
				continue
			}
			cur = pay.PerBond.Currency().Code
			key := row.Fund + "|" + string(pay.PayDate)
			exists = couponSeen[key] || arrived(row.Fund, pay.PayDate)
			couponSeen[key] = true
			if !exists && !dry {
				if serr := s.st.SetPaymentStatus(ctx, row.Fund, pay.PayDate, domain.StatusReceived); serr != nil {
					writeErr(w, http.StatusInternalServerError, serr)
					return
				}
			}
			// Звірка з графіком. Позначка ставиться на виплату, а суму
			// рахує графік на лоти, тож розбіжність тут означає, що лотів
			// у журналі не стільки, скільки в брокера: зайвий, забутий чи
			// не той продаж. Рядок не пропускаємо — гроші справді прийшли.
			cf, cerr := domain.FuturePayments([]domain.Payment{pay}, lots, sales, pay.PayDate)
			if cerr != nil {
				writeErr(w, http.StatusInternalServerError, cerr)
				return
			}
			var want int64
			for _, c := range cf {
				want += c.Amount.Amount()
			}
			if want != row.Amount {
				conflict = fmt.Sprintf("у виписці %s, а графік на твої лоти дає %s — перевір лоти %s",
					money.New(row.Amount, cur).Display(), money.New(want, cur).Display(), row.Fund)
			}

		case "deposit", "withdrawal":
			amt := row.Amount
			if row.Kind == "withdrawal" {
				amt = -amt
			}
			key := fmt.Sprintf("%s|%d|%s|%s", row.Date, amt, cur, strings.ToLower(broker))
			exists = depSeen.seen(key)
			if !exists {
				if !dry {
					if _, aerr := s.st.AddDeposit(ctx, store.Deposit{Date: row.Date, Amount: amt,
						Currency: cur, Broker: broker, Note: "виписка"}); aerr != nil {
						writeErr(w, http.StatusInternalServerError, aerr)
						return
					}
				}
			}
		}
		if !exists {
			out.New++
			if !dry {
				out.Imported++
			}
		}
		// Шукаємо ручний рух, який СТОЇТЬ ЗАМІСТЬ цієї операції.
		//
		// Напрямок вирішальний. Купівля списує гроші, тож її ручним
		// відповідником було б ЗНЯТТЯ; продаж, дивіденд і купон зараховують —
		// отже ПОПОВНЕННЯ. Порівняння за модулем, як було спершу, ловило
		// й цілком нормальну пару «поповнив 12 076,50 і того ж дня купив
		// на 12 076,50»: гроші прийшли й пішли, ніякого подвоєння немає.
		// Хибні тривоги тут дорого коштують — на них перестають зважати
		// саме тоді, коли трапляється справжня.
		switch row.Kind {
		case "fund_buy", "fund_sell", "dividend", "bond_buy", "coupon":
			want := row.Amount
			if row.Kind == "dividend" {
				want = row.Amount - row.Tax
			}
			outflow := row.Kind == "fund_buy" || row.Kind == "bond_buy"
			for _, d := range deps {
				if (d.Amount < 0) != outflow {
					continue // рух у той самий бік, що й операція, — не заміна їй
				}
				if abs64(d.Amount) != want && abs64(d.Amount) != row.Amount {
					continue
				}
				if n := domain.DaysBetween(d.Date, row.Date); n < -2 || n > 2 {
					continue
				}
				conflict = fmt.Sprintf("та сама сума вже є ручним рухом від %s (%s) — видали його, інакше гроші порахуються двічі",
					d.Date, d.Broker)
				break
			}
		}
		out.Rows = append(out.Rows, outRow{Date: string(row.Date), Kind: row.Kind,
			Fund: row.Fund, Qty: row.Qty,
			Amount: money.New(row.Amount, cur).Display(),
			Tax:    money.New(row.Tax, cur).Display(), Exists: exists, Conflict: conflict})
	}
	// Водяний знак рухаємо на ДЕНЬ ЗАПУСКУ, а не на найпізніший рядок
	// файлу: файл міг закінчитись тижнем раніше, ніж його завантажили, і
	// брати дату з даних означало б щоразу знову перебирати той тиждень.
	//
	// Рухаємо навіть коли нічого не імпортовано: «переглянув і нічого
	// нового не було» — теж відповідь, і наступного разу перебирати ті
	// самі рядки ні до чого. Але не при перегляді: dry нічого не змінює,
	// інакше кнопка «Переглянути» тихо з'їдала б період.
	if card != nil {
		var cerr error
		if out.Card, cerr = card.finish(ctx, dry); cerr != nil {
			writeErr(w, http.StatusInternalServerError, cerr)
			return
		}
		if out.Card.MarkWritten {
			out.Imported++
		}
	}
	if !dry {
		next := nextImportSince(since, out.Rows, out.Skipped[parserSkipped:])
		if serr := s.st.SetOwnState(ctx, importSinceKey(profName), next); serr != nil {
			writeErr(w, http.StatusInternalServerError, serr)
			return
		}
		out.Since = next
		if out.Imported > 0 {
			s.publishAsync()
		}
	}
	if err := s.Present(r.Context(), &out); err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

// parseStatement — файл на рядки операцій.
//
// Читач вибирає ПРОФІЛЬ, а не розширення надісланого файлу: та сама
// виписка часто доступна в обох виглядах, а розширення в multipart
// приходить від браузера й буває будь-яким. Вбудований розбір Inzhur
// читає лише xlsx — інших виписок у цьому форматі не буває.
func parseStatement(buf []byte, prof *store.ImportProfile) (imports.Result, error) {
	if prof == nil {
		sheet, err := imports.ReadXLSX(bytes.NewReader(buf), int64(len(buf)))
		if err != nil {
			return imports.Result{}, err
		}
		return imports.ParseInzhur(sheet)
	}
	var sheet [][]string
	var err error
	if strings.EqualFold(prof.Format, "csv") {
		sheet, err = imports.ReadCSV(bytes.NewReader(buf))
	} else {
		sheet, err = imports.ReadXLSX(bytes.NewReader(buf), int64(len(buf)))
	}
	if err != nil {
		return imports.Result{}, err
	}
	kinds, err := imports.ParseOps(prof.Ops)
	if err != nil {
		return imports.Result{}, fmt.Errorf("профіль %q: %w", prof.Name, err)
	}
	return imports.Parse(sheet, imports.Profile{
		Name: prof.Name, Header: prof.Header,
		Date: prof.Date, Op: prof.Op, Ref: prof.Ref, Qty: prof.Qty,
		Debit: prof.Debit, Credit: prof.Credit,
		Balance: prof.Balance, MCC: prof.MCC, Card: prof.DebtID > 0, Kinds: kinds,
	})
}
