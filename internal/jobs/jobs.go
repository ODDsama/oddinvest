// Package jobs — фонові процеси: добове оновлення довідника НБУ і курсу,
// щоденний знімок портфеля, публікація стану в MQTT.
package jobs

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/ODDsama/oddinvest/internal/domain"
	"github.com/ODDsama/oddinvest/internal/finomo"
	"github.com/ODDsama/oddinvest/internal/mqtt"
	"github.com/ODDsama/oddinvest/internal/nbu"
	"github.com/ODDsama/oddinvest/internal/state"
	"github.com/ODDsama/oddinvest/internal/store"
)

type Runner struct {
	st  *store.Store
	nbu *nbu.Client
	// finomo — джерело ринкових цін ОВДП, nil = вимкнено. Поруч із nbu, бо
	// це другий і поки останній хтось, до кого демон ходить назовні; на
	// відміну від нього, кличе його не розклад, а кнопка (quotes.go).
	finomo *finomo.Client
	// pub — публікатор MQTT, nil = вимкнено. Під мʼютексом, бо сателіту
	// його ставлять і знімають SetPublisher-ом, доки прогони вже йдуть
	// (створення портфеля, видалення — Retire).
	pubMu sync.Mutex
	pub   *mqtt.Publisher
	// refreshMu — RefreshAll по черзі, а не паралельно. Його кличуть
	// добовий прогін, наздоганяння при старті й кнопка «Оновити НБУ» (з
	// будь-якого портфеля — див. Satellite); разом вони читали ту саму
	// позначку і тягнули ті самі дні з НБУ двічі. По черзі другий бачить
	// уже оновлену позначку й робить майже нічого.
	refreshMu sync.Mutex
	build     func(ctx context.Context, now time.Time) (*state.Doc, error)
	// present — переклад документа у валюту звітності (api.Server.PresentDoc).
	// Кличеться ЛИШЕ в PublishState, і це не забудькуватість, а межа:
	// Snapshot читає сирий документ, бо знімок мусить лишатись у гривні —
	// перекладений документ записав би долари в гривневі колонки, і
	// побачити це можна було б лише за стрибком кривої в день перемикання.
	// nil = публікувати як є (тести, старі виклики).
	present    func(ctx context.Context, doc *state.Doc) error
	log        *slog.Logger
	loc        *time.Location
	backupPath string // куди щодня писати JSON-дамп (порожньо = вимкнено)
	// pause — витримка між запитами до НБУ при переборі дат. Поле, а не
	// константа, лише щоб тести не чекали хвилинами на те, що вони й не
	// перевіряють; у бою вона завжди така, як її ставить New.
	pause time.Duration
}

func New(st *store.Store, nc *nbu.Client, fc *finomo.Client, pub *mqtt.Publisher,
	build func(ctx context.Context, now time.Time) (*state.Doc, error), log *slog.Logger, backupPath string) *Runner {
	loc, err := time.LoadLocation("Europe/Kyiv")
	if err != nil {
		loc = time.FixedZone("EET", 2*3600)
	}
	return &Runner{st: st, nbu: nc, finomo: fc, pub: pub, build: build, log: log, loc: loc,
		backupPath: backupPath, pause: 250 * time.Millisecond}
}

// backupKeep — скільки денних поколінь бекапу тримаємо.
//
// Одного файла було мало, і не через диск. Доти дамп щодня перезаписував
// сам себе, тож тихий регрес в ExportAll (забута таблиця — а її перелік
// тут ведеться руками) знищував ЄДИНУ добру копію рівно за одну добу, і
// помітно ставало це вже при відновленні, коли рятувати нема чим.
// Тридцять поколінь коштують десятки мегабайт і дають місяць на те, щоб
// помітити.
const backupKeep = 30

// dumpBackup — щоденний JSON-дамп користувацьких даних поряд із БД.
// Пишемо атомарно (temp + rename), щоб бекап Proxmox не спіймав пів-файла.
// Помилка не фатальна: це страховка, а не основний шлях.
//
// Файлів два на кожен виклик: датований (oddinvest-backup-2026-08-29.json)
// — власне покоління, і незмінне ім'я oddinvest-backup.json поруч, бо на
// нього вже посилаються README й звичка. Друге — копія, а не симлінк:
// бекап Proxmox і scp мали б із симлінком різну поведінку, і з'ясовувати
// яку саме — не те, чим варто займатись у день відновлення.
func (r *Runner) dumpBackup(ctx context.Context) {
	if r.backupPath == "" {
		return
	}
	// Каталог сателіта (portfolios/<slug>/) зʼявляється разом із першим
	// дампом: створювати його при створенні портфеля означало б, що
	// файлова система знає про портфель раніше за його перший знімок.
	if err := os.MkdirAll(filepath.Dir(r.backupPath), 0o755); err != nil {
		r.log.Warn("бекап: каталог не створився", "dir", filepath.Dir(r.backupPath), "err", err)
		return
	}
	b, err := r.st.ExportAll(ctx)
	if err != nil {
		r.log.Warn("бекап: експорт не вдався", "err", err)
		return
	}
	b.ExportedAt = time.Now().UTC().Format(time.RFC3339)
	data, err := json.MarshalIndent(b, "", "  ")
	if err != nil {
		r.log.Warn("бекап: серіалізація", "err", err)
		return
	}
	dated := r.backupGenPath(time.Now().In(r.loc))
	if err := writeAtomic(dated, data); err != nil {
		r.log.Warn("бекап: запис покоління", "path", dated, "err", err)
		return
	}
	if err := writeAtomic(r.backupPath, data); err != nil {
		r.log.Warn("бекап: запис", "path", r.backupPath, "err", err)
		return
	}
	r.log.Info("бекап збережено", "path", dated,
		"лотів", len(b.Lots), "операцій фондів", len(b.FundOps))
	r.pruneBackups()
	// Дата дампу — міткою портфеля: задача backup-stale і /healthz
	// дізнаються про пропущений бекап не з журналу.
	if err := r.st.SetOwnState(ctx, store.BackupAtKey, string(domain.NewDate(time.Now().In(r.loc)))); err != nil {
		r.log.Warn("бекап: мітка дати не записалась", "err", err)
	}
}

// backupGenPath — шлях покоління за дату: <ім'я>-YYYY-MM-DD<розширення>.
func (r *Runner) backupGenPath(at time.Time) string {
	ext := filepath.Ext(r.backupPath)
	return strings.TrimSuffix(r.backupPath, ext) + "-" + at.Format("2006-01-02") + ext
}

// writeAtomic — temp + rename у тому самому каталозі. Rename атомарний
// лише в межах однієї файлової системи, тому temp кладемо поруч із ціллю,
// а не в os.TempDir.
func writeAtomic(path string, data []byte) error {
	tmp := path + ".tmp"
	// 0600: дамп — уся база портфеля, і читати його мусить лише демон.
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		os.Remove(tmp) //nolint:errcheck // прибирання за невдалим rename; звітує про це сам rename
		return err
	}
	return nil
}

// pruneBackups прибирає покоління, старші за backupKeep штук.
//
// Сортуємо за ІМЕНЕМ, а не за часом зміни: ім'я містить дату в форматі,
// де лексичний порядок збігається з хронологічним, і воно не змінюється
// від того, що файл хтось скопіював чи торкнувся.
func (r *Runner) pruneBackups() {
	ext := filepath.Ext(r.backupPath)
	prefix := filepath.Base(strings.TrimSuffix(r.backupPath, ext)) + "-"
	entries, err := os.ReadDir(filepath.Dir(r.backupPath))
	if err != nil {
		r.log.Warn("бекап: не прочитав каталог", "err", err)
		return
	}
	var gens []string
	for _, e := range entries {
		n := e.Name()
		if !e.IsDir() && strings.HasPrefix(n, prefix) && strings.HasSuffix(n, ext) {
			gens = append(gens, n)
			// Покоління, записані до переходу на 0600, лежали 0644. Правимо
			// їх тут, раз на добу: прибирання однаково переглядає кожне.
			os.Chmod(filepath.Join(filepath.Dir(r.backupPath), n), 0o600) //nolint:errcheck // права — не привід зривати прибирання
		}
	}
	if len(gens) <= backupKeep {
		return
	}
	sort.Strings(gens)
	for _, n := range gens[:len(gens)-backupKeep] {
		if err := os.Remove(filepath.Join(filepath.Dir(r.backupPath), n)); err != nil {
			r.log.Warn("бекап: не прибрав старе покоління", "file", n, "err", err)
		}
	}
}

// RefreshAll — оновити ПОХІДНІ дані: довідник НБУ, курси, аукціони.
//
// Знімка й бекапу тут БІЛЬШЕ НЕМАЄ, і це не перестановка заради охайності.
// Доти обидва стояли в хвості цієї ж функції, за трьома `return err`
// поспіль: варто було НБУ віддати 500 — і того дня не з'являлось ні
// знімка на кривій, ні дампа користувацьких даних, а сказано про це було
// лише рядком у журналі. Тобто наявність єдиної копії невідновного
// журналу залежала від чужого HTTP-сервера, який до цих даних не має
// стосунку взагалі.
//
// Межа тепер проходить по відновлюваності: довідник, курси й аукціони
// НБУ віддасть ще раз завтра, а лоти, вклади й план — ніхто. Перше може
// впасти й почекати, друге мусить статись у будь-якому разі; хто це
// зводить докупи — RunDaily.
//
// ДОВІДНИК НЕ ОБРИВАЄ РЕШТИ. Доти його помилка виходила з функції першою
// ж, і курси, аукціони й ІСЦ того дня не тягнулись зовсім, хоч їх
// віддавали: гривневі еквіваленти мовчки старіли разом із довідником.
// Тепер кожне джерело пробується своїм запитом, а помилка довідника
// повертається НАОСТАНОК — з неї Fleet.RunDaily вирішує про повтор.
//
// КОЖНА ФАЗА — ЗІ СВОЇМ КОНТЕКСТОМ (phaseTimeout). Доти всі чотири жили
// під одним трихвилинним: довідник, що відповідав по 30 секунд, зʼїдав час
// курсам, аукціонам і ІСЦ, і вони падали на контексті, хоч самі були
// живі. Так само запис курсу, що не вдався, більше не обриває аукціонів і
// ІСЦ — лише пишеться в журнал.
func (r *Runner) RefreshAll(ctx context.Context) error {
	r.refreshMu.Lock()
	defer r.refreshMu.Unlock()
	phase := func(fn func(context.Context) error) error {
		pctx, cancel := context.WithTimeout(ctx, phaseTimeout)
		defer cancel()
		return fn(pctx)
	}
	dirErr := phase(r.refreshDirectory)

	if err := phase(r.refreshRates); err != nil {
		r.log.Warn("курси не збережено", "err", err)
	}

	// Аукціони не фатальні, як і курс: без них не буде кривої первинного
	// ринку, але портфель рахується й публікується далі.
	if err := phase(r.RefreshAuctions); err != nil {
		r.log.Warn("аукціони недоступні", "err", err)
	}
	// ІСЦ — теж не фатальний і з тієї ж причини. Виходить він раз на
	// місяць, тож більшість прогонів тут не робить жодного запиту.
	if err := phase(r.RefreshCPI); err != nil {
		r.log.Warn("ІСЦ недоступний", "err", err)
	}
	return dirErr
}

// phaseTimeout — стеля однієї фази RefreshAll. Чотири фази разом
// вміщуються в добовий прогін із запасом; одна повільна не забирає часу
// в решти.
const phaseTimeout = 90 * time.Second

// refreshRates — сьогоднішні курси USD і EUR. Кожна валюта окремо:
// недоступний долар не скасовує євро.
func (r *Runner) refreshRates(ctx context.Context) error {
	rateDate := domain.NewDate(time.Now().In(r.loc))
	var firstErr error
	for _, code := range []string{"USD", "EUR"} {
		rate, quoted, err := r.nbu.RateOn(ctx, code, "")
		if err != nil {
			r.log.Warn("курс недоступний", "code", code, "err", err) // не фатально: працюємо на останньому
			continue
		}
		// Пишемо під датою КОТИРУВАННЯ, а не запуску: у вихідні НБУ віддає
		// п'ятничний курс, і під суботнім числом виходила б точка, якої не
		// існувало. Доки історія читалась лише останнім рядком, це нічого
		// не важило; для вимірювання темпу — важить.
		d := rateDate
		if quoted != "" {
			d = quoted
		}
		if err := r.st.SaveRate(ctx, code, rate, d); err != nil {
			if firstErr == nil {
				firstErr = fmt.Errorf("курс %s: %w", code, err)
			}
			continue
		}
		r.log.Info("курс збережено", "code", code, "rate_e4", rate, "дата", string(d))
	}
	return firstErr
}

// refreshDirectory — довідник НБУ й мітка його свіжості.
func (r *Runner) refreshDirectory(ctx context.Context) error {
	secs, skipped, err := r.nbu.Securities(ctx)
	if err != nil {
		return err
	}
	// Пропущені записи — у лог і в мітку, з якої їх читає задача: папір,
	// що випав із довідника, тихо «зникнути» не має.
	if len(skipped) > 0 {
		r.log.Warn("довідник НБУ: записи пропущено", "скільки", len(skipped), "перший", skipped[0])
	}
	if err := r.st.SetAppState(ctx, store.NBUSkippedKey, strings.Join(skipped, "; ")); err != nil {
		r.log.Warn("не зберіг перелік пропущених записів довідника", "err", err)
	}
	if err := r.st.ReplaceDirectory(ctx, secs, time.Now()); err != nil {
		return err
	}
	// Позначаємо час успішного оновлення: інакше несвіжість довідника
	// лишається тихою (порожній довідник ми свого часу помітили випадково).
	// Про курси ця мітка нічого не каже — їхній вік видно з дати самого
	// курсу (задача fx-stale).
	if err := r.st.SetAppState(ctx, "nbu_refreshed_at", time.Now().UTC().Format(time.RFC3339)); err != nil {
		r.log.Warn("не зберіг час оновлення довідника", "err", err)
	}
	r.log.Info("довідник НБУ оновлено", "паперів", len(secs))
	return nil
}

// persistDaily — те, що мусить статись у будь-якому разі: знімок портфеля
// й бекап його користувацьких даних.
//
// Помилки не повертаються навмисно. Це не «нам байдуже», а протилежне:
// жоден із кроків не має права скасувати інший. Доти вони жили ланцюжком у
// RefreshAll, де перший же `return` забирав із собою решту — саме так
// недоступний НБУ забирав бекап (див. шапку RefreshAll).
//
// Гігієна сховища (Maintain) тут БІЛЬШЕ НЕ живе: вона на всю базу, а
// прогін цей — на портфель (Fleet.dailyRun робить її один раз).
func (r *Runner) persistDaily(ctx context.Context) {
	if err := r.Snapshot(ctx); err != nil {
		r.log.Warn("знімок не збережено", "err", err)
	}
	r.dumpBackup(ctx)
}

// auctionWatermark — до якого дня аукціони вже переглянуто. Робочий стан
// джоби, а не політика портфеля, тому в реєстрі налаштувань його немає —
// так само, як nbu_refreshed_at поруч.
//
// Знак — останній ОПУБЛІКОВАНИЙ аукціонний день, до якого всі дні взяті
// без пропусків, а не «сьогодні». Доти прогін ставив сьогоднішню дату й
// тоді, коли догін пропустив недоступний день, і тоді, коли сьогоднішній
// аукціон іще не опублікували (джоба о 06:10, результати — вдень): обидва
// дні більше не перевірялись ніколи. Коли між двома прогонами було два
// аукціони, ранній губився саме так.
const auctionWatermark = "ovdp_auctions_polled_through"

// auctionCatchupCap — скільки днів максимум догоняти за один прогін.
// RefreshAll живе під п'ятихвилинним контекстом, а сервіс міг стояти
// вимкненим місяцями: без стелі перший запуск після довгої паузи з'їв би
// увесь контекст на перебір дат і не дійшов би ні до знімка, ні до
// публікації стану.
const auctionCatchupCap = 60

// RefreshAuctions — результати аукціонів за дні, яких ще немає.
//
// Усталений режим — ОДИН запит на добу, і тримається він на тому, що
// запит без дати віддає останній аукціонний день. Якщо цей день не
// новіший за той, до якого ми вже дійшли, то між ними й немає нічого:
// аукціону, свіжішого за найсвіжіший, не буває. Перебирати дати треба
// лише тоді, коли сервіс стояв і пропустив тижні.
//
// Аукціони бувають раз на тиждень, тож чотири дні з п'яти відповідь
// порожня — і це не привід ні для помилки, ні для запитів.
func (r *Runner) RefreshAuctions(ctx context.Context) error {
	latest, err := r.nbu.Auctions(ctx, "")
	if err != nil {
		return err
	}
	if err := r.st.SaveAuctions(ctx, latest); err != nil {
		return err
	}
	through, err := r.st.GetAppState(ctx, auctionWatermark)
	if err != nil {
		return err
	}
	var newest domain.Date
	for _, a := range latest {
		newest = max(newest, a.Date)
	}
	// Нічого новішого за знак не опубліковано — знак стоїть, де стояв.
	if newest == "" || string(newest) <= through {
		return nil
	}
	// Перший запуск історію не тягне — це справа бекфілу, який іде
	// власною горутиною й має власний, довгий таймаут. Добова джоба не
	// місце для сотні запитів.
	from, perr := time.Parse("2006-01-02", through)
	if through == "" || perr != nil {
		return r.st.SetAppState(ctx, auctionWatermark, string(newest))
	}
	// Догоняти треба лише дні МІЖ знаком і найсвіжішим: сам найсвіжіший уже
	// в latest, а новішого за нього не опубліковано.
	end, _ := time.Parse("2006-01-02", string(newest)) //nolint:errcheck // дата з відповіді НБУ вже розібрана
	end = end.AddDate(0, 0, -1)
	if d := time.Now().In(r.loc).AddDate(0, 0, -auctionCatchupCap); d.After(from) {
		r.log.Info("аукціони: догін обрізано стелею",
			"від", through, "беремо з", domain.NewDate(d), "стеля_днів", auctionCatchupCap)
		from = d
	}
	// done — останній день, до якого все взято без пропусків. Недоступний
	// день знак зупиняє: наступний прогін почне саме з нього.
	done, failed := domain.NewDate(from), false
	var got int
	for d := from.AddDate(0, 0, 1); !d.After(end); d = d.AddDate(0, 0, 1) {
		select {
		case <-ctx.Done():
			return ctx.Err()
		default:
		}
		as, err := r.nbu.Auctions(ctx, domain.NewDate(d))
		if err != nil {
			// Один недоступний день не привід кидати решту: наступний
			// прогін догоняє його з того самого знака.
			r.log.Debug("аукціони: день пропущено", "date", domain.NewDate(d), "err", err)
			failed = true
			sleepCtx(ctx, r.pause)
			continue
		}
		if err := r.st.SaveAuctions(ctx, as); err != nil {
			return err
		}
		if !failed {
			done = domain.NewDate(d)
		}
		got += len(as)
		sleepCtx(ctx, r.pause)
	}
	if !failed {
		done = newest
	}
	r.log.Info("аукціони догнано", "рядків", got, "від", through, "до", string(done))
	return r.st.SetAppState(ctx, auctionWatermark, string(done))
}

// BackfillAuctions — разово підтягує історію аукціонів за weeks тижнів.
//
// ЩОДНЯ, а не помісячно, як BackfillRates поруч, і це не недогляд.
// Курс — рівень, який існує кожного дня, тож місячної сітки для річного
// темпу досить. Аукціон — ПОДІЯ: він або був того дня, або ні, і
// місячна сітка пропустила б їх майже всі.
//
// 52 тижні, хоч НБУ віддає історію років на десять. Жодне питання в
// застосунку не питає про первинний ринок 2015 року, а 3650 запитів —
// це рівно те зловживання чужим сервісом, від якого відмовляється
// BackfillRates. Те саме число стоїть порогом «несвіжості» в помічнику
// реінвесту: застосунок не заявляє знання глибше, ніж тягне.
func (r *Runner) BackfillAuctions(ctx context.Context, weeks int) error {
	end := time.Now().In(r.loc)
	start := end.AddDate(0, 0, -weeks*7)
	var got, failed int
	for d := start; !d.After(end); d = d.AddDate(0, 0, 1) {
		select {
		case <-ctx.Done():
			return ctx.Err()
		default:
		}
		as, err := r.nbu.Auctions(ctx, domain.NewDate(d))
		if err != nil {
			failed++
			r.log.Debug("бекфіл аукціонів: день пропущено", "date", domain.NewDate(d), "err", err)
			sleepCtx(ctx, r.pause)
			continue
		}
		if err := r.st.SaveAuctions(ctx, as); err != nil {
			return err
		}
		got += len(as)
		sleepCtx(ctx, r.pause)
	}
	r.log.Info("історію аукціонів підтягнуто", "рядків", got, "днів_пропущено", failed)
	// Учорашнім днем, а не сьогоднішнім: сьогоднішній аукціон могли ще не
	// опублікувати (див. auctionWatermark).
	return r.st.SetAppState(ctx, auctionWatermark, string(domain.NewDate(end.AddDate(0, 0, -1))))
}

// BackfillAuctionsIfThin — бекфіл лише тоді, коли історії справді мало.
// Викликається при старті у власній горутині: мережа може лежати, і
// сервіс не має через це не піднятись.
func (r *Runner) BackfillAuctionsIfThin(ctx context.Context, weeks, minDays int) {
	defer guard(r.log, "бекфіл аукціонів", nil)
	have, err := r.st.CountAuctionDays(ctx)
	if err != nil {
		r.log.Warn("бекфіл аукціонів: не вдалось порахувати історію", "err", err)
		return
	}
	if have >= minDays {
		return
	}
	r.log.Info("історії аукціонів замало — тягнемо з НБУ", "днів", have, "треба", minDays)
	if err := r.BackfillAuctions(ctx, weeks); err != nil {
		r.log.Warn("бекфіл аукціонів не завершився", "err", err)
	}
}

// Snapshot зберігає добовий знімок агрегатів для майбутнього графіка
// «факт vs модель».
//
// Рядок збирає store.SnapshotOf — те саме відображення, яким жива точка
// кривої «Як росте» будує сьогоднішній день (engine.SnapshotSeries). Доти
// воно жило тут літералом, і друга копія розійшлася б на першій новій
// колонці.
//
// ГРОШІ ДНЯ ЗАПИСУЄ ЛИШЕ ПЕРШИЙ ПРОГІН, решта прогонів того ж дня — повтор
// після збою НБУ, перезапуск — оновлюють тільки відповіді про мету (WithGoal).
// Від знімка відлічують «за 30 днів» і «Що змінилось», і рухи його дня вони
// додають самі. Рядок, переписаний серед дня, уже містив би куплене зранку, і ті
// самі гроші рахувались би двічі: раз у «Своїх грошах», раз мінусом у «Решті».
// Ціна — курс: якщо о 06:10 НБУ мовчав, рядок лишається за вчорашнім.
func (r *Runner) Snapshot(ctx context.Context) error {
	// Зона тут та сама, що в даті рядка нижче, і це не косметика: доти
	// документ будувався за UTC, а датувався знімок за Києвом — з півночі
	// до 03:00 рядок за сьогодні містив учорашній стан, а першого числа ще
	// й чужий місяць (розбір — у setKyivLocal, cmd/oddinvestd/main.go).
	doc, err := r.build(ctx, time.Now().In(r.loc))
	if err != nil {
		return err
	}
	today := domain.NewDate(time.Now().In(r.loc))
	had, err := r.st.ListSnapshots(ctx, today, today)
	if err != nil {
		return err
	}
	sn := store.SnapshotOf(today, doc)
	if len(had) > 0 {
		sn = had[0].WithGoal(doc)
	}
	if err := r.st.SaveSnapshot(ctx, sn); err != nil {
		return err
	}
	return r.st.SaveMilestoneETAs(ctx, today, doc)
}

// SetPublisher — підʼєднати (або замінити) публікатор MQTT уже в роботі.
func (r *Runner) SetPublisher(pub *mqtt.Publisher) {
	r.pubMu.Lock()
	defer r.pubMu.Unlock()
	r.pub = pub
}

func (r *Runner) publisher() *mqtt.Publisher {
	r.pubMu.Lock()
	defer r.pubMu.Unlock()
	return r.pub
}

func (r *Runner) PublishState(ctx context.Context) (err error) {
	// Сюди сходяться всі публікації — після кожного запису, стартова й
	// добова, — і всі вони у фонових горутинах.
	defer guard(r.log, "публікація стану", &err)
	pub := r.publisher()
	if pub == nil {
		return nil
	}
	// Покоління — ДО збирання: документ, що почав збиратись раніше, не
	// ляже поверх новішого, хоч би й закінчив пізніше (mqtt.NextGen).
	gen := pub.NextGen()
	doc, err := r.build(ctx, time.Now().In(r.loc))
	if err != nil {
		return err
	}
	if r.present != nil {
		if err := r.present(ctx, doc); err != nil {
			return err
		}
	}
	b, err := json.Marshal(doc)
	if err != nil {
		return err
	}
	return pub.PublishState(gen, b)
}

// SetPresenter — підʼєднати переклад у валюту звітності. Окремим сетером, а
// не параметром New, з тієї ж причини, що й публікатор: сервер створюється
// без runner-а, а runner дістає збірку від сервера — цикл розривається тут.
func (r *Runner) SetPresenter(fn func(ctx context.Context, doc *state.Doc) error) {
	r.present = fn
}

// BackfillRates — разово підтягує історію курсу з НБУ, по одній точці на
// місяць за years років назад.
//
// Навіщо. Знецінення гривні тепер вимірюється, а не припускається, і
// міряти його треба довгим вікном: коротке ловить або стрибок, або
// затишшя між стрибками, і число стає лотереєю. Але fx_rates наповнюється
// добовою джобою з дня встановлення, тож на свіжій базі історії немає
// взагалі, а на працюючій — рівно стільки, скільки демон прожив.
//
// Помісячно, а не щодня: для річного темпу за десять років денна
// докладність нічого не додає, а 3650 запитів до НБУ замість 120 — це
// зловживання чужим сервісом. Пауза між запитами з тієї ж причини.
//
// Ідемпотентно: SaveRate пише через ON CONFLICT, тож повторний прогін
// нічого не зіпсує. Помилка окремої дати не зупиняє решту — НБУ може не
// мати котирування на конкретний день, і це нормально.
//
// ПОТОЧНИЙ МІСЯЦЬ ТЕЖ БЕРЕМО (i доходить до нуля). Доти сітка
// зупинялась на першому числі МИНУЛОГО місяця, і на свіжій базі
// дванадцятимісячне вікно набирало одинадцять точок — на одну менше за
// поріг domain.FXPlace. Наслідок був мовчазний і неочевидний: картка
// «Курс серед історії» показувала три роки й десять, а рядка «1 рік» не
// було взагалі, доки добова джоба не наскладала своїх точок за місяць
// роботи. Знеціненню зайва точка байдужа (воно міряє крайні), а вікну —
// ні.
func (r *Runner) BackfillRates(ctx context.Context, code string, years int) error {
	const pause = 250 * time.Millisecond
	now := time.Now().In(r.loc)
	var got, failed int
	for i := years * 12; i >= 0; i-- {
		select {
		case <-ctx.Done():
			return ctx.Err()
		default:
		}
		// Перше число кожного місяця; НБУ на вихідний віддасть курс
		// попереднього робочого дня і сам назве його дату.
		// Від ПЕРШОГО числа поточного місяця: now − i місяців з 31-го
		// перескакувало лютий і брало березень двічі.
		first := time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, r.loc)
		day := domain.NewDate(first.AddDate(0, -i, 0))
		rate, quoted, err := r.nbu.RateOn(ctx, code, day)
		if err != nil {
			failed++
			r.log.Debug("backfill: дата пропущена", "code", code, "date", string(day), "err", err)
			sleepCtx(ctx, pause)
			continue
		}
		quoted = cmp.Or(quoted, day)
		if err := r.st.SaveRate(ctx, code, rate, quoted); err != nil {
			return err
		}
		got++
		sleepCtx(ctx, pause)
	}
	r.log.Info("історію курсу підтягнуто", "code", code, "точок", got, "пропущено", failed)
	return nil
}

// BackfillIfThin запускає backfill лише тоді, коли історії справді мало.
// Викликається при старті у власній горутині: мережа може лежати, і
// сервіс не має через це не піднятись.
func (r *Runner) BackfillIfThin(ctx context.Context, code string, years, minMonths int) {
	defer guard(r.log, "бекфіл курсу "+code, nil)
	have, err := r.st.RateMonthCount(ctx, code)
	if err != nil {
		r.log.Warn("backfill: не вдалось порахувати історію", "err", err)
		return
	}
	if have >= minMonths {
		return
	}
	r.log.Info("історії курсу замало — тягнемо з НБУ", "code", code, "місяців", have, "треба", minMonths)
	if err := r.BackfillRates(ctx, code, years); err != nil {
		r.log.Warn("backfill не завершився", "err", err)
	}
}

// Добового циклу тут БІЛЬШЕ НЕМАЄ — він у Fleet (fleet.go): відколи
// портфелів кілька, прогін належить не одному Runner-у, а всім разом, і
// довідник у ньому оновлюється один раз на всіх.
