// Імпорт виписки: попередній перегляд і застосування.
//
// Розбирач один — виписка Inzhur (internal/imports/inzhur.go). Профілі
// довільних банківських виписок (CSV/XLSX за зіставленням колонок,
// зокрема виписка картки для боргів) прибрано в ревізії 2026-10-03: за
// весь час не завели жодного, а код тримав другий шлях розбору й окремий
// журнал звірки картки.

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
	"github.com/ODDsama/oddinvest/internal/engine"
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
		qty := fundQtyOn(ops, op.Fund, op.Date)
		if qty <= 0 {
			return 0, fmt.Sprintf("конвертація %s: у журналі немає сертифікатів на %s — заведи історію фонду",
				op.Fund, op.Date)
		}
		return qty, ""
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
	Date   string           `json:"date"`
	Kind   string           `json:"kind"`
	Fund   string           `json:"fund,omitempty"`
	Qty    int64            `json:"qty,omitempty"`
	Amount engine.MoneyJSON `json:"amount"`
	// Tax — лише коли його справді взяли: «податок 0,00» під купівлею читається
	// як відповідь на питання, якого ніхто не ставив.
	Tax    *engine.MoneyJSON `json:"tax,omitempty"`
	Exists bool              `json:"exists"`
	// Conflict — що в рядку перевірити: сума купона не та, яку дає графік на
	// лоти брокера, ціна паперу схожа на одруку або такий самий лот уже є в
	// іншого брокера. Рядка це не спиняє.
	Conflict string `json:"conflict,omitempty"`
}

// statementLot — лот із рядка виписки в тих самих межах, що й у формі
// (checkLot).
//
// Питати посеред файла нема де, тож питання (ask) стає приміткою в перегляді, а
// згода на нього — кнопка «Імпортувати». Чого записати не можна, іде в пропуски
// з причиною why, і водяний знак чекає на цей рядок (nextImportSince): виписка
// каже, що гроші витрачено, тож мовчки загубити його не можна.
func (s *Server) statementLot(ctx context.Context, row imports.Row, broker string, today domain.Date) (lot domain.Lot, ask doubts, why string, err error) {
	b, err := s.st.GetBond(ctx, row.Fund)
	switch {
	case err != nil:
		return lot, nil, "", err
	case b == nil:
		return lot, nil, "немає в довіднику НБУ: онови його й завантаж виписку ще раз, а погашений папір внеси руками", nil
	case b.Nominal.Currency().Code != money.UAH:
		// Ділити на курс нема чим: виписка його не називає, а курс НБУ дав би
		// іншу ціну, ніж заплачено.
		return lot, nil, "папір не гривневий, а сума в гривні: внеси руками з курсом брокера", nil
	}
	// Ціна за папір — сума ділена на кількість; залишок від ділення кладемо в
	// комісію, щоб сумарна вартість лота збіглася з випискою до копійки.
	// Зазвичай там і справді сидить комісія брокера, вшита в ціну.
	per := row.Amount * domain.BondUnit(row.Fund) / row.Qty
	lot = domain.Lot{ISIN: row.Fund, Qty: row.Qty, PricePerBond: money.New(per, money.UAH),
		BuyDate: row.Date, Channel: broker, Note: "виписка"}
	if fee := row.Amount - domain.MinorForQty(per, row.Qty, row.Fund); fee > 0 {
		lot.Fee = money.New(fee, money.UAH)
	}
	ask, refused := checkLot(lot, b, today)
	if refused != nil {
		return lot, nil, refused.Error(), nil
	}
	return lot, ask, "", nil
}

// statementBroker — під ким пише виписка: брокер, якого довідник позначив
// «фонди: виписка», коли такий один.
//
// За самою назвою імпорт після перейменування «inzhur» заводив поруч другого
// брокера, без джерела цін, і позиції розпадались між двома. Позначених
// кілька — тоді розсудити може лише назва.
func (s *Server) statementBroker(ctx context.Context) (string, error) {
	list, err := s.st.ListBrokers(ctx)
	if err != nil {
		return "", err
	}
	var marked []string
	for _, b := range list {
		if b.Entry == store.BrokerEntryStatement {
			marked = append(marked, b.Name)
		}
	}
	if len(marked) == 1 {
		return marked[0], nil
	}
	return inzhurProfile, nil
}

// directoryFund — як фонд із виписки зветься в довіднику; порожньо — його там
// немає. Назва, яку лишило перейменування, важить більше за збіг із чинною:
// вона каже, який саме фонд вела виписка.
func directoryFund(list []store.Fund, name string) string {
	name = strings.TrimSpace(name)
	found := ""
	for _, f := range list {
		switch {
		case name != "" && f.ImportName == name:
			return f.Name
		case f.Name == name || (found == "" && strings.EqualFold(f.Name, name)):
			found = f.Name
		}
	}
	return found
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

// handleImport — POST /api/import: виписка Inzhur.
func (s *Server) handleImport(w http.ResponseWriter, r *http.Request) {
	s.importStatement(w, r)
}

// importSinceKey — водяний знак виписки (стан портфеля, app_state).
//
// Ключ лишився «на профіль» (import_since:inzhur) з часів, коли виписок
// було кілька видів: перейменувати його означало б загубити водяний знак,
// уже записаний на бойовому, і перший імпорт після оновлення перебирав би
// всю історію з нуля.
func importSinceKey(profile string) string {
	return "import_since:" + strings.ToLower(strings.TrimSpace(profile))
}

// importSince — водяний знак виписки; без нього — старий спільний ключ,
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
		next = max(next, r.Date)
	}
	for _, sk := range skipped {
		if sk.Date != "" && sk.Date < next {
			next = sk.Date
		}
	}
	return next
}

// handleImportSince — водяний знак виписки: показати й посунути руками
// («перезавантажити позаминулий місяць» інакше неможливе).
func (s *Server) handleImportSince(w http.ResponseWriter, r *http.Request) {
	profile := inzhurProfile
	if r.Method == http.MethodPut {
		var req struct {
			Since string `json:"since"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeErr(w, http.StatusBadRequest, err)
			return
		}
		if req.Since != "" {
			if _, err := dateOf("дата виписки", req.Since); err != nil {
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

// inzhurProfile — назва розбору. Іменем, а не літералом: воно й ключ
// водяного знака, і брокер, якого заводить перша виписка.
const inzhurProfile = "inzhur"

// importStatement — розбір виписки й усе, що йде далі: перегляд,
// дедуплікація, водяний знак, звірка купонів із графіком.
// Механізми працюють із рядками, а не з файлом.
//
// Два режими одним ендпойнтом: ?dry=1 лише показує, що буде зроблено, без
// запису. Стан між викликами не зберігаємо — файл лежить у користувача,
// і повторно надіслати його дешевше, ніж тримати серверну сесію, яку
// потім треба протухати.
//
// Дедуплікація обов'язкова: щомісячна виписка містить і старі рядки, тож
// без неї другий імпорт подвоїв би позицію.
func (s *Server) importStatement(w http.ResponseWriter, r *http.Request) {
	dry := r.URL.Query().Get("dry") == "1"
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
	res, err := parseStatement(buf)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}

	ctx := r.Context()
	broker, err := s.statementBroker(ctx)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	// Фонди виписки — одразу назвами довідника: за ними далі йдуть і
	// дедуплікація, і позиція для конвертації, і позначка ціни.
	funds, err := s.st.ListFunds(ctx)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	inDirectory := map[string]bool{}
	for i, row := range res.Rows {
		if name := directoryFund(funds, row.Fund); name != "" {
			res.Rows[i].Fund = name
			inDirectory[name] = true
		}
	}
	// Помилку тут ковтати не можна: порожній набір означав би «нічого не
	// бачив раніше», і вся виписка лягла б дублями поверх наявного.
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
	// AddFundOp/AddLot, у яких свої BeginTx, — переробки сховища
	// заради рідкісного збою диска. Єдине, чого повтор не вилікує: пара
	// переказу фонду, розірвана між ногами, лишиться незвʼязаною (перша
	// нога вже «є», і її id повтор не дізнається). Якщо цей випадок
	// колись трапиться насправді — тоді й робити транзакцію, не раніше.
	//
	// Лот вважаємо тим самим за папером, датою й кількістю. Ціну в ключ
	// не беремо: та сама купівля, внесена вручну, могла бути округлена
	// інакше, і розбіжність у копійці не робить її іншою купівлею. А брокер
	// важить: стільки ж паперів того дня в іншого — інша купівля, і без нього
	// вона губилась мовчки. Лот без брокера міг бути й цим.
	lotKey := func(isin string, on domain.Date, qty int64) string { return fmt.Sprintf("%s|%s|%d", isin, on, qty) }
	lotSeen := newTwins()
	// elsewhere — у кого ще є такий лот: купівлю могли записати не на того
	// брокера, тож рядок заходить із приміткою.
	elsewhere := map[string]string{}
	// own — лоти брокера виписки, з ними звіряється купон. Той самий папір
	// буває ще й в іншого брокера, але за нього платить інша виписка.
	var own []domain.Lot
	for _, l := range lots {
		key := lotKey(l.ISIN, l.BuyDate, l.Qty)
		switch {
		case strings.EqualFold(l.Channel, broker):
			lotSeen.have(key)
			own = append(own, l)
		case l.Channel == "":
			lotSeen.have(key)
		default:
			elsewhere[key] = l.Channel
		}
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
	// fundOp — операція, якою рядок виписки стане в журналі фондів.
	fundOp := func(row imports.Row) domain.FundOp {
		kind := domain.FundBuy
		if row.Kind == "fund_sell" {
			kind = domain.FundSell
		} else if row.Kind == "dividend" {
			kind = domain.FundDividend
		}
		return domain.FundOp{Date: row.Date, Fund: row.Fund, Kind: kind, Qty: row.Qty,
			Amount: row.Amount, Tax: row.Tax, Currency: money.UAH, Broker: broker, Note: "виписка"}
	}
	// inBase — рядок виписки вже записано. Питати про кожен лише раз: twins
	// рахують побачене.
	inBase := func(row imports.Row) bool {
		switch row.Kind {
		case "bond_buy":
			return lotSeen.seen(lotKey(row.Fund, row.Date, row.Qty))
		case "coupon":
			// Без виплати в графіку позначати нема чого, тож і бракувати нічому.
			pay, ok := matchCoupon(couponPays, row.Fund, row.Date)
			return !ok || arrived(row.Fund, pay.PayDate)
		}
		op := fundOp(row)
		if row.Pair != 0 {
			return pairSeen[pairKey(op)]
		}
		return fundSeen.seen(fundKey(op))
	}

	// Водяний знак: усе, що старше за нього, не розглядаємо взагалі.
	// Виписка щомісяця приносить повну історію, і покладатись лише на
	// дедуплікацію більше не можна — після ручного підчищення журналу
	// старі рядки почали проситися назад.
	since, err := s.importSince(ctx, inzhurProfile)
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
		Since string `json:"since,omitempty"`
		// NewFunds — фонди, яких у довіднику немає і яких імпорт заведе. Окремо
		// від рядків, бо це частіше знак не новинки, а іншої назви того самого.
		NewFunds []string `json:"new_funds,omitempty"`
		Before   int      `json:"before,omitempty"`
		// BeforeNew — скількох із відсіяних у базі немає. Решта — норма: повну
		// історію виписка приносить щоразу, і кричати про неї ні до чого.
		BeforeNew int `json:"before_new,omitempty"`
		// BeforeFrom/BeforeTo — за який період відсіяне. Самої кількості
		// мало: «117 рядків не розглядались» читається як службова дрібниця
		// й пропускається очима. Саме так два з половиною роки дивідендів
		// не потрапляли в базу при кожному імпорті — екран не брехав,
		// але й не казав, ЩО саме він мовчки викинув.
		BeforeFrom string `json:"before_from,omitempty"`
		BeforeTo   string `json:"before_to,omitempty"`
		// Cash — скільки рядків руху самого рахунку (поповнення й
		// виведення) пропущено. Рахунків застосунок не веде (ревізія
		// 2026-10-03), тож ці рядки нікуди не пишуться. Окремим лічильником,
		// а не в skipped: пропущене звідти тримає водяний знак (його ще можна
		// виправити й завести), а ці рядки не заведуться ніколи — у skipped
		// вони заморозили б знак на найстарішому поповненні.
		Cash int `json:"cash,omitempty"`
	}{Rows: []outRow{}, Skipped: res.Skipped, Since: since}

	parserSkipped := len(out.Skipped) // далі — пропуски самого імпорту, з датами
	skip := func(row imports.Row, op, why string) {
		out.Skipped = append(out.Skipped, imports.Skipped{Date: string(row.Date), Op: op, Reason: why})
	}
	for _, row := range res.Rows {
		if row.Kind == "deposit" || row.Kind == "withdrawal" {
			out.Cash++
			continue
		}
		exists := inBase(row)
		if since != "" && string(row.Date) < since {
			out.Before++
			if !exists {
				out.BeforeNew++
			}
			if d := string(row.Date); out.BeforeFrom == "" || d < out.BeforeFrom {
				out.BeforeFrom = d
			}
			if d := string(row.Date); d > out.BeforeTo {
				out.BeforeTo = d
			}
			continue
		}
		// Завтрашній рядок пересунув би водяний знак у майбутнє, і справжні
		// рядки до того дня вже не зайшли б.
		if err := notFuture("дата операції", row.Date, today); err != nil {
			skip(row, row.Fund, err.Error())
			continue
		}
		cur := money.UAH
		var conflict string
		switch row.Kind {
		case "fund_buy", "fund_sell", "dividend":
			op := fundOp(row)
			if row.Pair != 0 {
				// Нога конвертації. Перевірка тотожності (inBase) стоїть ДО
				// обчислення кількості: рахувати позицію, вже зіпсовану
				// власним попереднім імпортом, означало б отримати іншу
				// кількість, інший ключ і другий запис тієї самої події.
				key := pairKey(op)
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
							skip(row, row.Fund, why)
						}
						continue
					}
					op.Qty = pairQty[row.Pair][op.Kind]
					row.Qty = op.Qty
				}
			}
			if !exists {
				if !inDirectory[op.Fund] {
					inDirectory[op.Fund] = true
					out.NewFunds = append(out.NewFunds, op.Fund)
				}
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
			if !exists {
				lot, ask, why, lerr := s.statementLot(ctx, row, broker, today)
				if lerr != nil {
					writeErr(w, http.StatusInternalServerError, lerr)
					return
				}
				if why != "" {
					// Кількість і сума теж: частину таких рядків вносять руками.
					skip(row, fmt.Sprintf("%s, %d шт. за %s", row.Fund, row.Qty,
						engine.MoneyText(money.New(row.Amount, cur))), why)
					continue
				}
				if other := elsewhere[lotKey(row.Fund, row.Date, row.Qty)]; other != "" {
					ask = append(ask, fmt.Sprintf("Такий самий лот того дня є в «%s» — якщо це та сама купівля, видали зайвий.", other))
				}
				conflict = strings.Join(ask, " ")
				// Купон цього ж файлу рахується й на лот, який файл щойно
				// заводить, — у сухому прогоні теж, інакше перегляд
				// показував би нестачу, якої справжній імпорт не матиме.
				own = append(own, lot)
				if !dry {
					if _, aerr := s.st.AddLot(ctx, lot); aerr != nil {
						writeErr(w, http.StatusInternalServerError, aerr)
						return
					}
				}
			}

		case "coupon":
			pay, ok := matchCoupon(couponPays, row.Fund, row.Date)
			if !ok {
				skip(row, row.Fund, fmt.Sprintf("купона %s біля %s немає в графіку НБУ — онови довідник", row.Fund, row.Date))
				continue
			}
			cur = pay.PerBond.Currency().Code
			key := row.Fund + "|" + string(pay.PayDate)
			exists = exists || couponSeen[key]
			couponSeen[key] = true
			if !exists && !dry {
				on := time.Date(row.Date.Year(), row.Date.Month(), row.Date.Day(), 12, 0, 0, 0, time.Local)
				if serr := s.st.MarkReceived(ctx, row.Fund, pay.PayDate, on); serr != nil {
					writeErr(w, http.StatusInternalServerError, serr)
					return
				}
			}
			// Звірка з графіком. Позначка ставиться на виплату, а суму
			// рахує графік на лоти, тож розбіжність тут означає, що лотів
			// у журналі не стільки, скільки в брокера: зайвий, забутий чи
			// не той продаж. Рядок не пропускаємо — гроші справді прийшли.
			if !exists { // щойно позначена чи та, яку позначив би цей файл
				pay.Early = domain.MarkDays{key: row.Date}.Early(row.Fund, pay.PayDate)
			}
			cf, cerr := domain.FuturePayments([]domain.Payment{pay}, own, sales, pay.PayDate)
			if cerr != nil {
				writeErr(w, http.StatusInternalServerError, cerr)
				return
			}
			var want int64
			for _, c := range cf {
				want += c.Amount.Amount()
			}
			if want != row.Amount {
				conflict = fmt.Sprintf("у виписці %s, а графік на лоти в «%s» дає %s — перевір лоти %s",
					engine.MoneyText(money.New(row.Amount, cur)), broker, engine.MoneyText(money.New(want, cur)), row.Fund)
			}
		}
		if !exists {
			out.New++
			if !dry {
				out.Imported++
			}
		}
		shown := outRow{Date: string(row.Date), Kind: row.Kind, Fund: row.Fund, Qty: row.Qty,
			Amount: engine.ToMoneyJSON(money.New(row.Amount, cur)), Exists: exists, Conflict: conflict}
		if row.Tax > 0 {
			tax := engine.ToMoneyJSON(money.New(row.Tax, cur))
			shown.Tax = &tax
		}
		out.Rows = append(out.Rows, shown)
	}
	// Куди стає водяний знак — nextImportSince. Рухаємо й тоді, коли нового не
	// знайшлось: розглянуте вдруге перебирати ні до чого. Але не при перегляді:
	// інакше кнопка «Переглянути» тихо з'їдала б період.
	if !dry {
		next := nextImportSince(since, out.Rows, out.Skipped[parserSkipped:])
		if serr := s.st.SetOwnState(ctx, importSinceKey(inzhurProfile), next); serr != nil {
			writeErr(w, http.StatusInternalServerError, serr)
			return
		}
		out.Since = next
		// Брокер, під яким писала виписка, відтепер «виписка»: ручний запис
		// операцій фонду на нього закривається (handleAddFundOp). Міграція
		// 0072 позначила тих, хто вже був; цей рядок — для брокера, якого
		// завів саме цей імпорт.
		if serr := s.st.MarkStatementBroker(ctx, broker); serr != nil {
			writeErr(w, http.StatusInternalServerError, serr)
			return
		}
	}
	if err := s.Present(r.Context(), &out); err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

// parseStatement — файл на рядки операцій. Виписка Inzhur буває лише
// в xlsx.
func parseStatement(buf []byte) (imports.Result, error) {
	sheet, err := imports.ReadXLSX(bytes.NewReader(buf), int64(len(buf)))
	if err != nil {
		return imports.Result{}, err
	}
	return imports.ParseInzhur(sheet)
}
