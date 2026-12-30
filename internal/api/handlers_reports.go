// Звіти й службові дії: статуси виплат, оновлення довідника, бекап,
// знімки, експорт CSV, XIRR.

package api

import (
	"cmp"
	"context"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"mime"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/ODDsama/oddinvest/internal/domain"
	"github.com/ODDsama/oddinvest/internal/engine"
	"github.com/ODDsama/oddinvest/internal/state"
	"github.com/ODDsama/oddinvest/internal/store"
	money "github.com/Rhymond/go-money"
)

func (s *Server) handlePaymentStatus(w http.ResponseWriter, r *http.Request) {
	var req struct {
		ISIN    string `json:"isin"`
		PayDate string `json:"pay_date"`
		Status  string `json:"status"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	d, err := domain.ParseDate(req.PayDate)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	// Порожній статус (або "none") — зняти позначку. Той самий маршрут, а
	// не окремий DELETE: календар уже шле сюди isin+дату+статус, і
	// «скасувати» — це просто ще одне значення статусу для UI, яке на
	// боці сервіса означає видалення рядка.
	if req.Status == "" || req.Status == "none" {
		was, will, err := s.CashUnmarked(r.Context(), req.ISIN, d)
		if err != nil {
			writeErr(w, http.StatusInternalServerError, err)
			return
		}
		var out doubts
		for i, p := range will {
			out = append(out, sourceDoubts(was[i].Cash, p.Cash, p.Name)...)
		}
		if err := out.ask(r); err != nil {
			writeErr(w, http.StatusBadRequest, err)
			return
		}
		if err := s.st.ClearPaymentStatus(r.Context(), req.ISIN, d); err != nil {
			writeErr(w, http.StatusBadRequest, err)
			return
		}
	} else {
		// Виплати вже немає (папір продано чи видалено деінде) — позначка лягла б
		// у порожнечу під «Позначено отриманим».
		today := domain.NewDate(time.Now())
		pays, err := s.Calendar(r.Context(), d, today)
		if err != nil {
			writeErr(w, http.StatusInternalServerError, err)
			return
		}
		if !slices.ContainsFunc(pays, func(p engine.CalendarItem) bool { return p.ISIN == req.ISIN && p.Date == d }) {
			writeStoreErr(w, fmt.Errorf("виплата: %w", store.ErrNotFound), http.StatusBadRequest)
			return
		}
		if d.After(today) {
			if err := s.paperPaidToday(r.Context(), req.ISIN, d, today); err != nil {
				writeErr(w, http.StatusBadRequest, err)
				return
			}
		}
		if err := s.st.SetPaymentStatus(r.Context(), req.ISIN, d, req.Status); err != nil {
			writeErr(w, http.StatusBadRequest, err)
			return
		}
	}
	w.WriteHeader(http.StatusNoContent)
}

// paperPaidToday — чи могла виплата паперу, яка за графіком ще попереду, прийти вже
// сьогодні. Прийшла вона тим, хто мав папір до сьогодні (Payment.Came): на щойно
// куплений не дала б нічого, і рядок просто зник би під «Позначено отриманим».
// Погашення ж забирає папір цілком, тож із сьогоднішньою купівлею чи продажем не
// сходиться: куплене лишилось би ні з чим, а продане порахувалось би двічі.
func (s *Server) paperPaidToday(ctx context.Context, isin string, due, today domain.Date) error {
	lots, sales, bonds, _, err := s.Portfolio(ctx)
	if err != nil {
		return err
	}
	b, paper := bonds[isin]
	had, traded := !paper, false // вклад, фонд і пенсійний рахунок — не про це
	for _, l := range lots {
		if l.ISIN == isin {
			had = had || domain.HolderQty(l, sales, today) > 0
			traded = traded || l.BuyDate == today || slices.ContainsFunc(sales, func(x domain.Sale) bool {
				return x.LotID == l.ID && x.SaleDate == today
			})
		}
	}
	switch {
	case !had:
		return engine.BadRequestf("папір куплено сьогодні, а виплата, що вже прийшла, — тому, хто мав його до того. Перевір дату купівлі")
	case traded && due == b.Maturity:
		return engine.BadRequestf("%s сьогодні купували чи продавали, а погашення забирає папір цілком. Перевір дати", isin)
	}
	return nil
}

func (s *Server) handleRefresh(w http.ResponseWriter, r *http.Request) {
	if s.ref == nil {
		writeErr(w, http.StatusServiceUnavailable, errors.New("refresher недоступний"))
		return
	}
	if err := s.ref.RefreshAll(r.Context()); err != nil {
		writeErr(w, http.StatusBadGateway, err)
		return
	}
	// Публікація окремим кроком, відколи RefreshAll оновлює лише похідні
	// дані (див. його шапку в jobs). Доти вона їхала в його ж хвості, і
	// разом із нею — знімок із бекапом; знімок кнопці «Оновити НБУ» не
	// потрібен, а свіжий стан у HA після оновлення довідника — так.
	w.WriteHeader(http.StatusNoContent)
}

// handleBackupExport віддає повний бекап користувацьких даних як файл.
func (s *Server) handleBackupExport(w http.ResponseWriter, r *http.Request) {
	b, err := s.st.ExportAll(r.Context())
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	b.ExportedAt = time.Now().UTC().Format(time.RFC3339)
	data, err := json.MarshalIndent(b, "", "  ")
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	// Портфель — у назві: копії двох портфелів одного дня лежать в одній теці, і
	// за однаковою назвою не видно, котру відновлювати.
	fname := "oddinvest-backup-" + b.Portfolio + "-" + time.Now().Format("2006-01-02") + ".json"
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": fname}))
	w.Write(data)
}

// handleBackupImport ЗАМІНЮЄ всі користувацькі дані вмістом бекапу.
func (s *Server) handleBackupImport(w http.ResponseWriter, r *http.Request) {
	var b store.Backup
	if err := json.NewDecoder(r.Body).Decode(&b); err != nil {
		writeErr(w, http.StatusBadRequest, fmt.Errorf("не схоже на бекап: %w", err))
		return
	}
	// Страхувальна копія ДО заміни: без неї шляхом назад був лише
	// останній щоденний дамп. Не вийшло зробити копію — не відновлюємо.
	safety, err := s.st.SafetyCopy(time.Now())
	if err != nil {
		writeErr(w, http.StatusInternalServerError,
			fmt.Errorf("страхувальна копія перед відновленням не вдалась, дані не чіпали: %w", err))
		return
	}
	if err := s.st.ImportAll(r.Context(), &b); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"safety_copy": safety,
		"restored": map[string]int{
			"lots": len(b.Lots), "sales": len(b.Sales), "fund_ops": len(b.FundOps),
			"term_deposits": len(b.TermDeposits), "deposit_topups": len(b.DepositTopups),
			"funds": len(b.Funds), "brokers": len(b.Brokers),
			"settings":       len(b.Settings),
			"payment_status": len(b.PaymentStatus), "snapshots": len(b.Snapshots),
		},
	})
}

// handleSnapshots — добові знімки; з live=1 — «Як росте»: кожен день від першого
// запису до сьогодні, капітал із журналів у полі stand (engine.SnapshotSeries — там і
// довід). День, за який знімка немає, колонок знімка не має: так їх і розрізняють.
//
// live — вибір споживача, а не поведінка за замовчуванням: без нього
// відповідь рівно та, що в таблиці знімків, і кожен, кому потрібен саме
// запис (архів, звірка з бекапом), його й отримує.
func (s *Server) handleSnapshots(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	snaps, err := s.SnapshotSeries(r.Context(),
		domain.Date(q.Get("from")), domain.Date(q.Get("to")), time.Now(), q.Get("live") == "1")
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	// Рядок будується з реєстру колонок (store/snapshot.go), а не
	// неіменованим літералом на десять float64 поспіль: у такому літералі
	// кількість перевіряє компілятор, а порядок — ніхто, тож сусідні поля
	// можна поміняти місцями й отримати правильний ключ із чужим числом.
	//
	// Гроші йдуть у відповідь типом state.Money (на дроті — те саме число в
	// мажорних одиницях), а частки — з базисних пунктів у відсотки. Доти
	// обидва ділились на 100 одним рядком, і збіг дільника ховав різницю
	// природи; тепер розділяє їх apiName: що в ньому — частка, решта —
	// сума.
	//
	// apiName — усі розходження між назвою колонки й ключем відповіді, і
	// всі вони одного роду: у БД зберігаються базисні пункти, а віддаються
	// відсотки. Валютні частки тут парою, бо їх і читають парою.
	//
	// Частка EUR приходить із сентинелом: −1 бп у рядку, старшому за
	// колонку (0061), стає −0.01 після ділення й означає «тоді не
	// рахували», а не «−0.01 %». Розрізняти це — робота споживача, і
	// обидва наявні (таблиця «Як росте» й «Підсумок місяця») питають про
	// знак. Затирати сентинел тут не можна: нуль — законна частка.
	apiName := map[string]string{
		"usd_share_bp": "usd_share_pct",
		"eur_share_bp": "eur_share_pct",
	}
	//
	// put — не колонка знімка, а накопичені зовнішні гроші на кінець дня
	// (рахує розрахунок), тож іде поза реєстром. live є лише в живому рядку:
	// відсутність поля й читається як «записаний».
	cols := store.SnapshotColumns()
	out := make([]map[string]any, 0, len(snaps))
	report := ""
	for i := range snaps {
		row := make(map[string]any, len(cols)+4)
		row["date"] = string(snaps[i].Date)
		if sn := snaps[i].Snapshot; sn != nil {
			for _, c := range cols {
				// Прогноз (0075) — не стан портфеля того дня, і ділити РРРРММ на
				// 100 як копійки не можна. Його читає GET /api/goal-shift.
				if strings.HasPrefix(c, store.ForecastColPrefix) {
					continue
				}
				v := store.SnapshotValue(sn, c)
				if alt, ok := apiName[c]; ok {
					row[alt] = float64(v) / 100
					continue
				}
				row[c] = state.UAH(v)
			}
		}
		// Уже у валюті звітності, тож презентер її не чіпає, — а решту
		// перекладає в неї ж: у налаштуваннях валюта могла щойно змінитись.
		row["put"], report = snaps[i].Put, snaps[i].Put.Currency()
		if snaps[i].Live {
			row["live"] = true
		}
		if snaps[i].Stand != nil {
			row["stand"] = snaps[i].Stand
		}
		out = append(out, row)
	}
	// Кожен рядок — курсом СВОЄЇ дати: презентер читає "date" з мапи так
	// само, як money:"asof" зі структури.
	if err := s.PresentIn(r.Context(), &out, report); err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

// handlePositionHistory — GET /api/position-history?item=bond:UA4000227748
//
// Без презентера, і це не пропуск: розрахунок одразу у валюті звітності,
// бо кожен рух потрібен курсом свого дня (engine/position_history.go).
func (s *Server) handlePositionHistory(w http.ResponseWriter, r *http.Request) {
	out, err := s.PositionHistory(r.Context(), r.URL.Query().Get("item"), time.Now())
	if errors.Is(err, store.ErrNotFound) {
		writeErr(w, http.StatusNotFound, err)
		return
	}
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

// handleExportCSV — усі оподатковувані рухи за рік, одним файлом, який
// можна нести до декларації. Роздільник ';' і UTF-8 BOM — щоб
// україномовний Excel відкривав без танців.
//
// Період — через taxYear (taxyear.go), той самий, що й у /api/tax.
// Курс — через asOfRates (engine/fx_asof.go), теж той самий: на дату події, а не
// сьогоднішній.
//
// ІНВАРІАНТ, який робить розходження неповторюваним: сума колонки
// «податок_грн» тут мусить дорівнювати tax_uah з /api/tax за той самий
// період. Обидва маршрути читають ті самі події, тим самим вікном і тим
// самим курсом — і саме тому на це є тест (TestCSVTaxMatchesTaxEndpoint),
// а не лише сподівання. Це та сама роль, яку в бекенді грає
// TestCashflowStatementReconciles для зведення й руху коштів.
//
// Доти файл містив лише виплати й продажі, без жодного податку: дивіденди
// фондів і відсотки вкладів — тобто ЄДИНЕ, з чого податок реально
// утримують, — у нього не потрапляли зовсім.
func (s *Server) handleExportCSV(w http.ResponseWriter, r *http.Request) {
	yearNum, from, to, err := taxYear(r.URL.Query(), time.Now())
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	name := fmt.Sprintf("%d", yearNum)
	if yearNum == 0 {
		name = string(from) + "_" + string(to)
	}
	ctx := r.Context()
	lots, sales, _, pays, err := s.Portfolio(ctx)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	past, err := domain.FuturePayments(pays, lots, sales, from)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	fundOps, err := s.st.ListFundOps(ctx)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	termDeposits, err := s.st.ListTermDeposits(ctx)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	statuses, err := s.st.PaymentStatuses(ctx)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	marks, err := s.st.PaymentMarkDays(ctx)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	today := domain.NewDate(time.Now())
	inWindow := func(d domain.Date) bool { return !d.Before(from) && !d.After(to) }
	arrived := domain.Arrived(statuses, today)
	// paidOn — яким днем виплата стоїть у файлі: коли гроші прийшли, як і в
	// /api/tax. Сьогоднішня без позначки теж іде у файл (з приміткою), майбутня —
	// лише коли її вже відмітили.
	paidOn := func(isin string, scheduled domain.Date) (on domain.Date, got, ok bool) {
		on, got = marks.Arrival(isin, scheduled, today), arrived(isin, scheduled)
		return on, got, inWindow(on) && (got || scheduled == today)
	}
	asOf := engine.NewAsOfRates(s.st)

	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition",
		fmt.Sprintf("attachment; filename=oddinvest-%s.csv", name))
	w.Write([]byte{0xEF, 0xBB, 0xBF}) // BOM
	cw := csv.NewWriter(w)
	cw.Comma = ';'
	cw.Write([]string{"тип", "дата", "ISIN", "назва", "кількість", "сума",
		"валюта", "курс", "сума_грн", "податок_грн", "коментар"})

	// dec — числа для Excel із КРАПКОЮ: кома вже роздільник колонок, і
	// українська локаль тут зіграла б проти нас.
	dec := func(minor int64) string { return fmt.Sprintf("%.2f", float64(minor)/100) }
	// rate — курс, за яким рядок переведено. Порожньо для гривні: писати
	// «1.0000» означало б удавати конвертацію, якої не було.
	rate := func(m *money.Money, on domain.Date) string {
		if m == nil || m.Currency().Code == money.UAH {
			return ""
		}
		e4, rerr := asOf.Rate(ctx, m.Currency().Code, on)
		if rerr != nil || e4 <= 0 {
			return ""
		}
		return fmt.Sprintf("%.4f", float64(e4)/10000)
	}
	row := func(kind string, d domain.Date, isin, label, qty string,
		amt *money.Money, taxUAH int64, note string) {
		uah, uerr := asOf.UAH(ctx, amt, d)
		if uerr != nil {
			return
		}
		cur := ""
		amount := ""
		if amt != nil {
			cur = amt.Currency().Code
			amount = engine.ToMoneyJSON(amt).Amount
		}
		cw.Write([]string{kind, string(d), isin, label, qty, amount, cur,
			rate(amt, d), dec(uah), dec(taxUAH), note})
	}

	typeNames := map[domain.PayType]string{
		domain.PayCoupon: "купон", domain.PayRedemption: "погашення",
		domain.PayEarly: "дострокове погашення",
	}
	// ОВДП: податку немає за законом, тож нуль у колонці — не пропуск.
	for _, cf := range past {
		on, got, ok := paidOn(cf.ISIN, cf.Date)
		if !ok {
			continue
		}
		note := ""
		if cf.Type != domain.PayRedemption && !got {
			// Те, що ще не позначене отриманим, у /api/tax не рахується.
			// Лишаємо рядок у файлі — але з поміткою, щоб різниця з
			// карткою не виглядала розходженням.
			note = "не позначено отриманим"
		}
		row(typeNames[cf.Type], on, cf.ISIN, "", "", cf.Amount, 0, note)
	}
	// НКД, сплачений при купівлі: рядок купона вище лишається повним (гроші
	// справді надійшли, і в декларацію йде саме та сума), а це — та його
	// частина, що була поверненням власних грошей. Без цих рядків файл
	// перестав би сходитись із карткою по «нараховано», тобто інваріант
	// вгорі цього обробника став би хибним для брутто.
	//
	// Дата — КУПОНА, не купівлі: інакше грудневий НКД ліг би в інший рік,
	// ніж дохід, який він гасить. Без позначки «Отримано» рядок не зникає, а
	// дістає примітку — рівно як купон вище, щоб пара лишалась у файлі разом.
	accrued, aerr := domain.AccruedPaid(pays, lots, sales)
	if aerr != nil {
		writeErr(w, http.StatusInternalServerError, aerr)
		return
	}
	for _, it := range accrued {
		on, got, ok := paidOn(it.ISIN, it.Date)
		if !ok {
			continue
		}
		note := "сплачено при купівлі, повернувся цим купоном"
		if !got {
			note += "; не позначено отриманим"
		}
		// Мінус — не помилка знаку, а НАПРЯМОК: рядок віднімає від купона.
		row("нкд", on, it.ISIN, "", "",
			money.New(-it.Amount.Amount(), it.Amount.Currency().Code), 0, note)
	}

	lotByID := map[int64]domain.Lot{}
	for _, l := range lots {
		lotByID[l.ID] = l
	}
	for _, sl := range sales {
		if !inWindow(sl.SaleDate) {
			continue
		}
		lot := lotByID[sl.LotID]
		res, rerr := domain.RealizedResult(lot, sl, pays)
		if rerr != nil {
			continue
		}
		proceeds, _ := domain.SaleProceeds(sl, lot.ISIN) //nolint:errcheck // RealizedResult вище вже відсіяв биті продажі
		row("продаж", sl.SaleDate, lot.ISIN, "", fmt.Sprintf("%d", sl.Qty),
			proceeds, 0,
			"результат "+engine.ToMoneyJSON(res).Amount+" "+res.Currency().Code)
	}

	// Дивіденди фондів: податок ФАКТИЧНО утриманий, а не ставка. Ставка
	// змінювалась і ще змінюватиметься, у виписці стоїть те, що забрали.
	for _, op := range fundOps {
		if op.Kind != domain.FundDividend || !inWindow(op.Date) {
			continue
		}
		taxUAH, terr := asOf.UAH(ctx, money.New(op.Tax, op.Currency), op.Date)
		if terr != nil {
			continue
		}
		row("дивіденд", op.Date, "", op.Fund, "",
			money.New(op.Amount, op.Currency), taxUAH, "")
	}

	// Продаж сертифікатів — ті самі рядки, що в /api/tax (domain.FundSales, FIFO):
	// база — ПРИБУТОК, і лише додатний (збиток доходу не дає), податок —
	// фактично утриманий. Доти CSV цього рядка не мав зовсім, і його сума
	// податку була меншою за картку рівно на утримане з продажів.
	for _, sale := range domain.FundSales(fundOps) {
		if !inWindow(sale.Date) {
			continue
		}
		taxUAH, terr := asOf.UAH(ctx, money.New(sale.Tax, sale.Currency), sale.Date)
		if terr != nil {
			continue
		}
		row("продаж сертифікатів", sale.Date, "", sale.Fund, "",
			money.New(max(sale.Gain, 0), sale.Currency), taxUAH, "база — прибуток (FIFO)")
	}

	// Відсотки вкладів — ті самі події, що й у /api/tax (DepositInterestEvents):
	// кожна виплата зі своєю датою й курсом того дня, лише та, що вже
	// надійшла, з урахуванням розірвання. Доти тут стояв один рядок на вклад
	// за курсом кінця вікна — і розійтись із /api/tax було б нічим.
	for _, dep := range termDeposits {
		for _, ev := range domain.DepositInterestEvents(dep) {
			on, got, ok := paidOn(dep.SyntheticISIN(), ev.Date)
			if !ok || !got {
				continue
			}
			taxUAH, terr := asOf.UAH(ctx, money.New(ev.Tax, dep.Currency), on)
			if terr != nil {
				continue
			}
			row("відсотки вкладу", on, "", dep.Bank, "",
				money.New(ev.Gross, dep.Currency), taxUAH, "")
		}
	}

	if note := asOf.Note(); note != "" {
		cw.Write([]string{"# " + note, "", "", "", "", "", "", "", "", "", ""})
	}
	cw.Flush()
}

// --- довідники брокерів і фондів ---
//
// Досі списку брокерів як сутності не існувало: він жив CSV-рядком у
// налаштуваннях, тож перейменувати брокера означало не зачепити жодного
// лота — назва в записах лишалась старою. Тепер записи тримаються за id,
// і перейменування підхоплюють усі разом.

// handleTax — GET /api/tax?year= (або ?from=&to=)
//
// Період — через taxYear (taxyear.go), спільний із /api/export/csv.
// Доти цей обробник типово брав ковзні дванадцять місяців, а вивантаження
// поруч — календарний рік, і зійтись вони могли хіба випадково.
func (s *Server) handleTax(w http.ResponseWriter, r *http.Request) {
	now := time.Now()
	year, from, to, err := taxYear(r.URL.Query(), now)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	out, err := s.TaxReport(r.Context(), year, from, to, now)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

// Окремих ручок /api/benchmark, /api/xirr, /api/ladder і /api/accrued
// більше немає: UI бере ці числа зі зведення (/api/summary) і «Ціни
// рішень» (/api/rivals), а HA — з документа стану. Ручки жили лише для
// тестів, і кожна була другим входом до того самого числа.

// handleRivals — GET /api/rivals?level=portfolio|all
func (s *Server) handleRivals(w http.ResponseWriter, r *http.Request) {
	level := cmp.Or(r.URL.Query().Get("level"), engine.LevelPortfolio)
	if _, ok := engine.RivalLevelLabels[level]; !ok {
		writeErr(w, http.StatusBadRequest, fmt.Errorf("невідомий рівень %q — буває portfolio або all", level))
		return
	}
	ctx := r.Context()
	doc, err := s.BuildState(ctx, time.Now())
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	out, err := s.Rivals(ctx, doc, level)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	if err := s.Present(r.Context(), &out); err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}
