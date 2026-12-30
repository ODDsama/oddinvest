package store

// Довідники брокерів і фондів.
//
// Назва лишається зовнішнім інтерфейсом: API, бекап і обидва UI знають
// брокера й фонд саме як рядок. У базі натомість живе id. Перетворення
// туди-сюди ховається тут — тому нормалізація не зачепила ні домен, ні
// формат бекапу, і старі бекапи досі відновлюються.

import (
	"cmp"
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/ODDsama/oddinvest/internal/domain"
)

// refName — рядок довідника для пошуку за назвою.
type refName struct {
	id   int64
	name string
}

// refNames читає довідник для пошуку. ORDER BY id у запиті обов'язковий:
// коли одна назва лежить у двох написаннях, третє мусить щоразу вести до
// того самого рядка.
func (s *Store) refNames(ctx context.Context, query string, args ...any) ([]refName, error) {
	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []refName
	for rows.Next() {
		var r refName
		if err := rows.Scan(&r.id, &r.name); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

func (s *Store) brokerNames(ctx context.Context) ([]refName, error) {
	return s.refNames(ctx, `SELECT id, name FROM brokers WHERE portfolio_id=? ORDER BY id`, s.pid)
}

func (s *Store) fundNames(ctx context.Context) ([]refName, error) {
	return s.refNames(ctx, `SELECT id, name FROM funds ORDER BY id`)
}

// findRef — id рядка довідника за назвою, 0 — такого немає.
//
// Регістр не важить: «NORD», вписане замість «nord», заводило другого
// брокера, і зведення по установах розпадалось надвоє. Порівнює Go, а не
// SQL, бо NOCASE і LOWER у SQLite знають лише латинку, і «каштанбанк»
// лишився б для них чужим «КаштанБанку».
//
// Точна назва — перша. У довіднику вже бувають обидва написання («прут» і
// «ПРУТ»), і записи кожного мусять вести до свого.
func findRef(refs []refName, name string) int64 {
	var id int64
	for _, r := range refs {
		if r.name == name {
			return r.id
		}
		if id == 0 && strings.EqualFold(r.name, name) {
			id = r.id
		}
	}
	return id
}

// refNameFree — чи можна дати рядкові id цю назву.
//
// Незмінена назва дозволена завжди: довідник зберігається рядком цілком, і
// правка сусіднього поля приносить її разом із собою. Без цього «прут»
// поруч із «ПРУТ» не можна було б навіть зіставити з джерелом цін.
func refNameFree(refs []refName, id int64, name string) error {
	taken := ""
	for _, r := range refs {
		if r.id == id && r.name == name {
			return nil
		}
		if r.id != id && strings.EqualFold(r.name, name) {
			taken = r.name
		}
	}
	if taken != "" {
		return fmt.Errorf("«%s» уже є: перенеси записи на нього й видали цей", taken)
	}
	return nil
}

// brokerRef повертає id брокера за назвою, заводячи його за потреби.
//
// Порожня назва дає NULL, а не запис із порожнім іменем: рух без брокера —
// це ВІДСУТНІСТЬ брокера. Раніше порожній рядок був повноцінним значенням,
// і в списках подекуди спливав привид-брокер без назви.
//
// Тип результату — any, щоб nil ліг у SQL як NULL.
func (s *Store) brokerRef(ctx context.Context, name string) (any, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return nil, nil
	}
	refs, err := s.brokerNames(ctx)
	if err != nil {
		return nil, err
	}
	if id := findRef(refs, name); id != 0 {
		return id, nil
	}
	res, err := s.db.ExecContext(ctx, `INSERT INTO brokers(portfolio_id, name) VALUES(?,?)`, s.pid, name)
	if err != nil {
		return nil, err
	}
	return res.LastInsertId()
}

// fundRef повертає id фонду за назвою, заводячи його за потреби.
//
// Валюта задається лише при створенні: у вже відомого фонду вона його
// власна властивість, і операція не має права її переписати — саме через
// таку можливість валюта колись і розходилась між рядками одного фонду.
func (s *Store) fundRef(ctx context.Context, name, currency string) (int64, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return 0, fmt.Errorf("вкажіть фонд")
	}
	if strings.TrimSpace(currency) == "" {
		currency = "UAH"
	}
	refs, err := s.fundNames(ctx)
	if err != nil {
		return 0, err
	}
	if id := findRef(refs, name); id != 0 {
		return id, nil
	}
	res, err := s.db.ExecContext(ctx, `INSERT INTO funds(name, currency) VALUES(?,?)`, name, currency)
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

// knownName — як рядок зветься в довіднику; невідомий — як назвали. Тим самим
// findRef, що й запис: перевірка до нього мусить дивитись на той самий рядок.
func knownName(refs []refName, name string) string {
	id := findRef(refs, name)
	for _, r := range refs {
		if r.id == id {
			return r.name
		}
	}
	return name
}

func (s *Store) FundName(ctx context.Context, name string) (string, error) {
	refs, err := s.fundNames(ctx)
	return knownName(refs, name), err
}

func (s *Store) BrokerName(ctx context.Context, name string) (string, error) {
	refs, err := s.brokerNames(ctx)
	return knownName(refs, strings.TrimSpace(name)), err
}

// Broker — рядок довідника брокерів.
type Broker struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
	// QuoteSource — ключ цього ж брокера в джерелі ринкових цін (0059):
	// Privat24, Inzhur, Univer, BtcBroker, ICU, Kinto — або власна назва
	// для того, кому ціну вписують руками.
	//
	// Порожньо = не зіставлено, і такий брокер у вибір ціни не потрапляє
	// зовсім. Це не поломка, а чесна відповідь: мовчки підставити замість
	// його ціни чужу означало б порадити крок за числом, якого в цьому
	// брокері немає.
	QuoteSource string `json:"quote_source"`
	// Entry — як у цього брокера заходять операції з сертифікатами фондів
	// (0072): "" — їх вносять руками, BrokerEntryStatement — приносить
	// виписка, і ручний запис на такого брокера закритий (handleAddFundOp).
	Entry string `json:"entry"`
}

// BrokerEntryStatement — операції фондів цього брокера приносить виписка.
const BrokerEntryStatement = "statement"

// ListBrokers — довідник плюс ті, що вже зустрічались в операціях.
// Раніше цей список був CSV-рядком у settings('channels').
func (s *Store) ListBrokers(ctx context.Context) ([]Broker, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, name, quote_source, entry FROM brokers
		WHERE portfolio_id=? ORDER BY name COLLATE NOCASE`, s.pid)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Broker{}
	for rows.Next() {
		var b Broker
		if err := rows.Scan(&b.ID, &b.Name, &b.QuoteSource, &b.Entry); err != nil {
			return nil, err
		}
		out = append(out, b)
	}
	return out, rows.Err()
}

func (s *Store) AddBroker(ctx context.Context, name string) (int64, error) {
	id, err := s.brokerRef(ctx, name)
	if err != nil {
		return 0, err
	}
	if id == nil {
		return 0, fmt.Errorf("вкажіть назву брокера")
	}
	return id.(int64), nil
}

// RenameBroker — те, чого не було з CSV-списком узагалі: перейменування
// підхоплюють усі лоти, поповнення, конвертації й операції фондів разом,
// бо вони посилаються на id, а не на текст.
func (s *Store) RenameBroker(ctx context.Context, id int64, name string) error {
	name = strings.TrimSpace(name)
	if name == "" {
		return fmt.Errorf("вкажіть назву брокера")
	}
	refs, err := s.brokerNames(ctx)
	if err != nil {
		return err
	}
	if err := refNameFree(refs, id, name); err != nil {
		return err
	}
	res, err := s.db.ExecContext(ctx, `UPDATE brokers SET name=? WHERE id=? AND portfolio_id=?`, name, id, s.pid)
	if err != nil {
		return err
	}
	return affectedOne(res, "брокер")
}

// SetBrokerQuoteSource — зіставити брокера з джерелом цін (або зняти
// зіставлення порожнім рядком).
//
// Окремим методом, а не полем у RenameBroker: перейменування правлять,
// коли помилились у назві, а зіставлення — коли завели нового брокера, і
// зводити їх в одну форму означало б щоразу підтверджувати чуже.
func (s *Store) SetBrokerQuoteSource(ctx context.Context, id int64, source string) error {
	res, err := s.db.ExecContext(ctx, `UPDATE brokers SET quote_source=? WHERE id=? AND portfolio_id=?`,
		strings.TrimSpace(source), id, s.pid)
	if err != nil {
		return err
	}
	return affectedOne(res, "брокер")
}

// SetBrokerEntry — сказати, чи операції фондів цього брокера приносить
// виписка ("statement"), чи їх вносять руками ("").
func (s *Store) SetBrokerEntry(ctx context.Context, id int64, entry string) error {
	entry = strings.TrimSpace(entry)
	if entry != "" && entry != BrokerEntryStatement {
		return fmt.Errorf("entry має бути порожнім або %q, маємо %q", BrokerEntryStatement, entry)
	}
	res, err := s.db.ExecContext(ctx, `UPDATE brokers SET entry=? WHERE id=? AND portfolio_id=?`,
		entry, id, s.pid)
	if err != nil {
		return err
	}
	return affectedOne(res, "брокер")
}

// MarkStatementBroker — брокер, під яким щойно писала виписка, стає
// «випискою» сам. Без цього на свіжій базі (міграція 0072 брокера ще не
// бачила) перший же імпорт лишив би ручний вхід відкритим — рівно для того
// брокера, заради якого його й закривали.
//
// Брокера, якого немає, не заводить: файл без жодного рядка брокера не
// створює, і вигадувати його тут було б побічним ефектом позначки.
func (s *Store) MarkStatementBroker(ctx context.Context, name string) error {
	refs, err := s.brokerNames(ctx)
	if err != nil {
		return err
	}
	_, err = s.db.ExecContext(ctx, `UPDATE brokers SET entry=? WHERE portfolio_id=? AND id=?`,
		BrokerEntryStatement, s.pid, findRef(refs, strings.TrimSpace(name)))
	return err
}

// DeleteBroker прибирає брокера, лише якщо на нього ніхто не посилається:
// мовчки знеособити півсотні лотів — не те, чого чекають від кнопки «✕».
//
// ТАБЛИЦЬ СІМ (рухи резерву й цілей дістали установу в 0069, папери без
// спреду — у 0079), і перелік мусить збігатися з тим, які насправді
// посилаються на brokers(id). Довго не збігався: перевірка написана,
// коли їх було чотири, а term_deposits (0013) і npf_ops (0028) додали
// broker_id пізніше й сюди не вписали. Наслідок був не «зайве
// видалення», а гірший різновид — брокер, ужитий лише у вкладі або
// внеску НПФ, проходив перевірку й падав уже на рівні бази сирим
// «FOREIGN KEY constraint failed» замість зрозумілого рядка нижче.
// Рівно ту саму пастку описує DeleteFund, і там її свого часу закрили.
// Були ще plan_buys (0043, прибрано в 0067) і deposits/conversions
// (рахунки, прибрано в 0068).
//
// Тримається це тепер тестом, а не увагою: TestDeleteBrokerCoversAllRefs
// звіряє перелік із sqlite_master, тож нова таблиця з broker_id завалить
// збірку, а не тихо проскочить.
func (s *Store) DeleteBroker(ctx context.Context, id int64) error {
	var used int
	if err := s.db.QueryRowContext(ctx, `SELECT
		(SELECT COUNT(*) FROM lots          WHERE broker_id=? AND portfolio_id=?) +
		(SELECT COUNT(*) FROM fund_ops      WHERE broker_id=? AND portfolio_id=?) +
		(SELECT COUNT(*) FROM term_deposits WHERE broker_id=? AND portfolio_id=?) +
		(SELECT COUNT(*) FROM npf_ops       WHERE broker_id=? AND portfolio_id=?) +
		(SELECT COUNT(*) FROM reserve_ops   WHERE broker_id=? AND portfolio_id=?) +
		(SELECT COUNT(*) FROM goal_ops      WHERE broker_id=? AND portfolio_id=?) +
		(SELECT COUNT(*) FROM buyback_offers WHERE broker_id=? AND portfolio_id=?)`,
		id, s.pid, id, s.pid, id, s.pid, id, s.pid, id, s.pid, id, s.pid, id, s.pid).Scan(&used); err != nil {
		return err
	}
	if used > 0 {
		return fmt.Errorf("брокера використано в %d %s — спершу перенеси все на іншого", used,
			domain.Plural(used, "записі", "записах", "записах"))
	}
	res, err := s.db.ExecContext(ctx, `DELETE FROM brokers WHERE id=? AND portfolio_id=?`, id, s.pid)
	if err != nil {
		return err
	}
	return affectedOne(res, "брокер")
}

// Fund — рядок довідника фондів.
//
// ExpectedYieldBP — обіцяна фондом дохідність × 100 (9.5% = 950), 0 = не
// задана. ExpectedYieldCur — валюта, В ЯКІЙ вона обіцяна: сертифікат може
// бути гривневим, а обіцянка доларовою, і тоді гривневий штраф за
// знецінення до неї не застосовується. Порожньо = валюта самого фонду.
// PayoutDay — число місяця, коли платять дивіденди (0 = невідомо).
//
// Kind, CloseDate, BuyUntil, IncomeTaxBP і YieldSimpleYears — те, чим
// строковий фонд відрізняється від безстрокового (міграція 0022).
// Порожні для звичайного REIT, і доти застосунок поводиться як раніше.
type Fund struct {
	ID               int64  `json:"id"`
	Name             string `json:"name"`
	Currency         string `json:"currency"`
	ExpectedYieldBP  int64  `json:"expected_yield_bp"`
	ExpectedYieldCur string `json:"expected_yield_currency"`
	PayoutDay        int64  `json:"payout_day"`
	// Kind — що стається з доходом фонду: FundDistributing (''),
	// FundReinvesting ('drip') або FundAccumulating ('accum'). Довід за
	// кожне значення — біля самих констант нижче.
	Kind string `json:"kind"`
	// CloseDate — коли фонд закривається й повертає гроші; BuyUntil —
	// остання дата, коли його ще можна купити. Порожньо = безстроковий,
	// купувати можна завжди.
	CloseDate string `json:"close_date"`
	BuyUntil  string `json:"buy_until"`
	// IncomeTaxBP — податок на дохід фонду × 100 (14% = 1400), коли фонд
	// доживає до закриття й віддає дохід дивідендами. ExitTaxBP — податок
	// при ДОСТРОКОВОМУ виході, тобто на різницю між купівлею й продажем
	// сертифікатів (для Inzhur MilTech це 23%). Настає рівно одна з двох
	// подій, тож і чисел два.
	IncomeTaxBP int64 `json:"income_tax_bp"`
	ExitTaxBP   int64 `json:"exit_tax_bp"`
	// YieldSimpleYears — за скільки років обіцянка задана ПРОСТОЮ
	// середньорічною. 0 = обіцянка складна, як усі ставки застосунку.
	YieldSimpleYears int64 `json:"yield_simple_years"`
	// ImportName — як фонд зветься у виписці, коли тут його перейменували
	// (0083); порожньо — так само. Пише його лише RenameFund, читає імпорт.
	ImportName string `json:"-"`
}

// Вид фонду. Розподільний лишається порожнім рядком навмисно: усі наявні
// записи такі, і міграція не мусить їх переписувати.
//
// FundReinvesting — фонд, який платить, але виплата не доходить до
// рахунку: він утримує її й одразу докуповує на неї СВОЇ Ж сертифікати
// цілими штуками, а на рахунок падає лише те, чого не стало на ще один
// папір. Inzhur REIT на живих даних: 648 сертифікатів по 11,12 ₴, рента
// 57,07 ₴ на місяць — це 5 паперів на 55,62 ₴ і 1,45 ₴ грошима.
//
// ТРЕТЄ ЗНАЧЕННЯ, А НЕ ОКРЕМА КОЛОНКА reinvest, і довід не в економії
// поля. Пара «вид + прапорець» зробила б представимою комбінацію
// accum+реінвест, яка не означає нічого: накопичувальний і так не платить,
// реінвестувати в ньому нічого. Кожне місце, що читає фонд, мусило б її
// відсіювати — а тут її просто немає (CLAUDE.md §3). Заразом рядок
// довідника лишається з ОДНІЄЮ випадайкою: галочки він не вміє взагалі
// (inlineEdit збирає значення через f.value.trim(), у чекбокса це завжди
// "on"), тож друга колонка все одно була б другою випадайкою.
//
// Міграції під це немає навмисно: kind уже TEXT NOT NULL DEFAULT ”, і
// нове значення схеми не міняє. Файл-міграція з самим коментарем змусив би
// migrate.go зняти VACUUM INTO копію всієї бази заради нічого.
//
// Позначки «реінвестовано» на ОКРЕМІЙ виплаті тут немає й не буде:
// payment_status='reinvested' уже жив і був знятий міграціями 0017 і 0044
// з доводом «гроші незлічувані». Це властивість ФОНДУ, а не платежу.
const (
	FundDistributing = ""
	FundAccumulating = "accum"
	FundReinvesting  = "drip"
)

// checkFundDate — порожньо або YYYY-MM-DD, інакше помилка з назвою поля.
//
// Перевірка стоїть у сховищі, а не лише в обробнику, бо писати в довідник
// уміє ще й відновлення бекапу: дата з чужого файла інакше лягла б у базу
// як завгодно, а зламалась би вже в моделі, за три фази звідси.
func checkFundDate(what, v string) (string, error) {
	v = strings.TrimSpace(v)
	if v == "" {
		return "", nil
	}
	if _, err := time.Parse("2006-01-02", v); err != nil {
		return "", fmt.Errorf("%s: очікується РРРР-ММ-ДД, маємо %q", what, v)
	}
	return v, nil
}

// checkFundKind — вид фонду разом із днем виплати, бо вони звʼязані.
//
// Спільна на правку довідника й на відновлення бекапу з того самого
// доводу, що й checkFundDate поруч: дамп із чужого файла інакше поклав би
// в kind що завгодно, а зламалось би це вже в моделі, за три фази звідси.
// Доти відновлення взагалі не перевіряло виду — лише обрізало пробіли.
//
// Реінвест без дня виплати відхиляється, і це не причіпка. FundDividendFlows
// виходить на PayoutDay <= 0, тобто такий фонд мовчки не породив би жодного
// потоку: налаштування виглядало б увімкненим, не роблячи нічого. У
// накопичувального нуль там означає «дня немає», і це правда, тож вимога
// стосується саме реінвесту.
func checkFundKind(kind string, payoutDay int64) (string, error) {
	kind = strings.TrimSpace(kind)
	switch kind {
	case FundDistributing, FundAccumulating:
	case FundReinvesting:
		if payoutDay <= 0 {
			return "", fmt.Errorf("фонд, який докуповує сертифікати, мусить мати день виплати: без нього застосунок не знає, коли він це робить")
		}
	default:
		return "", fmt.Errorf("вид фонду має бути порожнім (розподільний), %q або %q", FundAccumulating, FundReinvesting)
	}
	return kind, nil
}

func (s *Store) ListFunds(ctx context.Context) ([]Fund, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, name, currency,
		expected_yield_bp, expected_yield_currency, payout_day,
		kind, close_date, buy_until, income_tax_bp, yield_simple_years,
		exit_tax_bp, import_name
		FROM funds ORDER BY name COLLATE NOCASE`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Fund{}
	for rows.Next() {
		var f Fund
		if err := rows.Scan(&f.ID, &f.Name, &f.Currency,
			&f.ExpectedYieldBP, &f.ExpectedYieldCur, &f.PayoutDay,
			&f.Kind, &f.CloseDate, &f.BuyUntil, &f.IncomeTaxBP,
			&f.YieldSimpleYears, &f.ExitTaxBP, &f.ImportName); err != nil {
			return nil, err
		}
		out = append(out, f)
	}
	return out, rows.Err()
}

// RenameFund — виправлення назви більше не розщеплює позицію: операції
// тримаються за id. Досі друкарська помилка в назві мовчки створювала
// другий фонд, і помічалось це вже за фактом.
//
// Виписка id не знає, тож назву, під якою вона вела фонд, лишає в import_name
// перше ж перейменування (далі назви вже свої). І лише фондові, який виписка
// справді вела: інакше назва, вписана руками помилково й виправлена, тягла б до
// себе чужі рядки.
func (s *Store) RenameFund(ctx context.Context, id int64, f Fund) error {
	name := strings.TrimSpace(f.Name)
	if name == "" {
		return fmt.Errorf("вкажіть назву фонду")
	}
	cur := cmp.Or(strings.TrimSpace(f.Currency), "UAH")
	if f.PayoutDay < 0 || f.PayoutDay > 31 {
		return fmt.Errorf("день виплати має бути від 1 до 31")
	}
	if f.ExpectedYieldBP < 0 {
		return fmt.Errorf("обіцяна дохідність не може бути відʼємною")
	}
	kind, err := checkFundKind(f.Kind, f.PayoutDay)
	if err != nil {
		return err
	}
	closeDate, err := checkFundDate("дата закриття", f.CloseDate)
	if err != nil {
		return err
	}
	buyUntil, err := checkFundDate("остання дата купівлі", f.BuyUntil)
	if err != nil {
		return err
	}
	if f.IncomeTaxBP < 0 || f.IncomeTaxBP >= 10000 {
		return fmt.Errorf("податок на дохід має бути від 0 до 100%%")
	}
	if f.ExitTaxBP < 0 || f.ExitTaxBP >= 10000 {
		return fmt.Errorf("податок при виході має бути від 0 до 100%%")
	}
	// Стеля на строк обіцянки — не примха: yield_simple_years стоїть у
	// показнику 1/n, і нуль там дав би ділення на нуль, а сто років —
	// число, яке нічого не означає.
	if f.YieldSimpleYears < 0 || f.YieldSimpleYears > 50 {
		return fmt.Errorf("строк простої дохідності має бути від 1 до 50 років")
	}
	refs, err := s.fundNames(ctx)
	if err != nil {
		return err
	}
	if err := refNameFree(refs, id, name); err != nil {
		return err
	}
	res, err := s.db.ExecContext(ctx, `UPDATE funds SET name=?, currency=?,
		expected_yield_bp=?, expected_yield_currency=?, payout_day=?,
		kind=?, close_date=?, buy_until=?, income_tax_bp=?, yield_simple_years=?,
		exit_tax_bp=?,
		import_name=CASE WHEN import_name='' AND name<>? AND EXISTS (
			SELECT 1 FROM fund_ops o JOIN brokers b ON b.id=o.broker_id
			WHERE o.fund_id=funds.id AND b.entry=?) THEN name ELSE import_name END
		WHERE id=?`,
		name, cur, f.ExpectedYieldBP, strings.TrimSpace(f.ExpectedYieldCur), f.PayoutDay,
		kind, closeDate, buyUntil, f.IncomeTaxBP, f.YieldSimpleYears, f.ExitTaxBP,
		name, BrokerEntryStatement, id)
	if err != nil {
		return err
	}
	return affectedOne(res, "фонд")
}

// DeleteFund — лише порожній: у фонду з операціями видалення означало б
// тихо втратити історію дивідендів разом із податками.
func (s *Store) DeleteFund(ctx context.Context, id int64) error {
	var used int
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM fund_ops WHERE fund_id=?`, id).Scan(&used); err != nil {
		return err
	}
	if used > 0 {
		return fmt.Errorf("у фонді %s", blocked(used, "операція", "операції", "операцій", "її"))
	}
	// Позначки ціни (0034) — так само перешкода, і відмова тут навмисна
	// замість каскаду. У НПФ історія ЧВОПА йде слідом за ОСТАННІМ рахунком
	// у фонді (pruneOrphanNPFFundsIn), і там це законно: фонд НПФ видно лише
	// через рахунок, без нього історія нікому не належить. Тут фонд можна
	// прибрати з довідника й помилково — а разом із ним пішла б вклеєна
	// руками історія цін, якої немає більше ніде. Без цієї перевірки
	// видалення падало б сирою помилкою FK, тобто говорило б те саме, але
	// незрозуміло.
	var marked int
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM fund_prices WHERE fund_id=?`, id).Scan(&marked); err != nil {
		return err
	}
	if marked > 0 {
		return fmt.Errorf("у фонді %s", blocked(marked, "позначка ціни", "позначки ціни", "позначок ціни", "її"))
	}
	res, err := s.db.ExecContext(ctx, `DELETE FROM funds WHERE id=?`, id)
	if err != nil {
		return err
	}
	return affectedOne(res, "фонд")
}
