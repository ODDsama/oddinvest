// <odd-invest-app> — застосунок цілком: оболонка, навігація, контекст.
//
// Поверхня одна: index.html монтує компонент і ставить йому transport —
// чим ходити в бекенд. Більше поверхня нічого не налаштовує.
//
// Історія тут варта одного абзацу, бо вона пояснює форму. Спершу було дві
// НЕЗАЛЕЖНІ реалізації того самого UI на ~3500 рядків разом — веб-UI й
// бічна панель Home Assistant, — і правило «дзеркалити кожну зміну в
// обох» брало податок з кожної фічі. Тоді їх звели в один компонент із
// двома властивостями (transport + theme). Тепер панелі немає зовсім, і
// властивість лишилась одна — але шов під transport цінний і без другої
// поверхні: він тримає компонент незалежним від того, звідки беруться
// дані.
//
// РОЗКЛАДКА — МАЙСТЕР-ДЕТАЛЬ. Три яруси: вкладка (шапка) → рядок
// (лівий список) → панель (рейка над вмістом). Адреса несе всі три, тож
// закладку можна поставити не на сторінку, а на конкретну позицію в
// конкретному розрізі. Дерево живе в nav.js, розбір адреси — в routes.js,
// рядки списку — в master.js; тут лишається саме РОЗКЛАДАННЯ.

import { esc, uah0, signedUAH, capitalUAH, curSym } from "./format.js";
import { setCurrency, currency, BOOK, ALT } from "./currency.js";
import { TABS, PATHS, HOME, panesFor, kindOf } from "./nav.js";
import { bindInfo } from "./info.js";
import { bindYield } from "./yield.js";
import { openPalette } from "./palette.js";
import { bindDialogBackdrop } from "./forms.js";
import { field, formHTML } from "./fields.js";
import { adoptStyles } from "./styles.js";
import { createStore } from "./store.js";
import { current as currentPortfolio, set as setPortfolio } from "./portfolio.js";
import { skeleton } from "./skeleton.js";
import { bondLabel } from "./constants.js";
import { fitCharts } from "./charts.js";
import { parseRoute, ANCHORS, markerKind, seg } from "./routes.js";
import {
  portfolioRows, staticRows, chipsOf, orderRowHTML, footValue,
  kindOfItem, KIND_ONE, KIND_COLOR, overLimit,
  visibleRows, groupsOf, groupHTML, visRowHTML,
} from "./master.js";
import { isOpen, remember } from "./uistate.js";
import { applyOrder, moveInOrder } from "./navorder.js";
import { loadPositionsData } from "./views/positions.js";

import { overview } from "./views/overview.js";
import * as instr from "./views/instrument-view.js";
import * as portfolio from "./views/portfolio-view.js";
import * as policy from "./views/policy-view.js";
import * as settings from "./views/settings-view.js";
import * as remote from "./views/remote.js";
import * as portfolios from "./views/portfolios.js";
import * as family from "./views/family.js";
import * as plan from "./views/plan-view.js";
import * as goals from "./views/goals.js";
import { positionHistoryPane } from "./views/position-history.js";

// Рядки, чий id — номер, а не назва: «4 більше немає в портфелі» не каже нічого.
const NAMELESS = { deposit: "Цього вкладу", goal: "Цієї цілі" };

// Знак: три квадрати, складені сходами. Один квадрат — один папір, і
// саме так портфель і росте: по одному, коли назбиралось на наступний.
// Три, а не чотири — це найменша кількість, яка вже показує напрямок.
//
// currentColor навмисно: знак бере колір від посилання, у якому стоїть,
// і не має власної константи, яку довелось би правити разом із палітрою.
const MARK = `<svg class="mark" viewBox="0 0 24 24" fill="currentColor" aria-hidden="true">
  <rect x="2.5" y="14" width="7.5" height="7.5" rx="2"/>
  <rect x="8.25" y="8.25" width="7.5" height="7.5" rx="2"/>
  <rect x="14" y="2.5" width="7.5" height="7.5" rx="2"/>
</svg>`;

const TAB_BY_KEY = new Map(TABS.map((t) => [t.key, t]));

// Простір імен для згорнутих груп у uistate.js. Ключ у ньому — ВИД
// ("bond", "fund"), а не рядок: згортають вид цілком, і запамʼятати
// «розкрито ОВДП» на позиції означало б стільки записів, скільки паперів.
//
// Groups у localStorage, на відміну від самих позначок «не показувати»
// (ті на бекенді): згорнута група — погляд із цього екрана, і те, що на
// телефоні згорнуто інакше, ніж на ноутбуці, є нормою, а не розходженням.
const MASTER_FOLD = "master";

// Вкладки, які малюються НАВІТЬ коли /api/summary не віддається.
//
// Це не поблажка, а факт про них: жодна панель у цих двох не ЗАЛЕЖИТЬ
// від зведення. «Політика» живе на GET /api/settings, «Налаштування» — на
// довідниках (м'які читання) і на власних кнопках. А /api/summary —
// найскладніший шлях у бекенді, і його поломка нічого не каже про решту
// API, тож гасити разом із ним те, що працює, було б втратою даремно.
//
// Одне уточнення, відколи «Стратегія й мета капіталу» ставить виміряні числа поруч
// із питаннями: вона зведення ЧИТАЄ, але через `(ctx.summary || {})`. Без
// нього зі сторінки зникають рівно рядки фактів, а питання, набори,
// таблиця різниці й запис лишаються. Межа проходить не «не читає», а
// «не порожніє без нього».
//
// Практичний бік: саме тут живе відновлення з резервної копії, тобто
// сторінка, потрібна рівно тоді, коли все інше зламалось.
const SUMMARY_FREE = new Set(["policy", "settings"]);

// Скільки кеш вважається свіжим, коли на вкладку повертаються. П'ять
// хвилин: коротша перерва — це перемикання між вікнами, і перемальовувати
// тоді означало б смикати екран щоразу; довша вже встигає пережити запис
// із телефона чи Home Assistant.
const STALE_AFTER_MS = 5 * 60 * 1000;

// Панель на СТАТИЧНИЙ рядок: ключ — повна трійка «вкладка/рядок/панель».
//
// Таблиця пласка, а не дерево, навмисно: маршрут приходить рядком, і
// шукати по ньому одним звертанням дешевше й читабельніше, ніж спускатись
// трьома рівнями. Порядок вкладок — той самий, що в nav.js; розійтись
// вони не можуть, бо шлях, якого тут немає, впаде на очах при першому ж
// переході.
const VIEWS = {
  "overview/main/main": overview,


  "portfolio/all/positions": portfolio.positions,
  "portfolio/all/time": portfolio.time,
  "portfolio/all/growth": portfolio.growth,
  "portfolio/all/salary": portfolio.salary,
  "portfolio/all/period": portfolio.period,
  "portfolio/all/month": portfolio.month,
  "portfolio/all/year": portfolio.year,
  "portfolio/all/structure": portfolio.structure,
  "portfolio/all/limits": portfolio.limits,
  "portfolio/all/shock": portfolio.shock,
  "portfolio/all/runway": portfolio.runway,
  "portfolio/all/compare": portfolio.compare,
  "portfolio/all/household": portfolio.household,
  "portfolio/all/journal": portfolio.journal,
  "portfolio/all/statement": portfolio.statement,
  "portfolio/all/record": portfolio.record,

  // Одна вʼюшка на пʼять панелей: debts() малює ту, що в ctx.pane.
  "plan/debts/state": plan.debts,
  "plan/debts/plan": plan.debts,
  "plan/debts/reconcile": plan.debts,
  "plan/debts/journal": plan.debts,
  "plan/debts/list": plan.debts,
  "plan/inflow/main": plan.inflow,
  "plan/expenses/main": plan.planExpenses,
  "plan/route/main": plan.route,
  "plan/goal/main": plan.goal,
  "plan/payouts/main": plan.payouts,


  "policy/strategy/main": policy.strategy,
  "policy/money/main": policy.money,
  "policy/reinvest/main": policy.reinvest,
  "policy/assumptions/main": policy.assumptions,

  "settings/refs/main": settings.refs,
  "settings/backup/main": settings.backup,
  "settings/family/main": family.family,
  "settings/remote/main": remote.remote,
  "settings/portfolios/main": portfolios.portfolios,
};

// Панель на рядок ІЗ ДАНИХ: ключ — «вкладка/вид/панель». Рядків тут
// скільки завгодно, а видів п'ять, тож таблиця лишається кінцевою.
const KIND_VIEWS = {
  "portfolio/position": instr.positionPane,
  "portfolio/reserve": instr.reservePane,
  "portfolio/spot": instr.reserveSpotPane,
  "portfolio/goal": goals.goalPane,
  // Історія — одна панель на всі види рядка, тож ключ тут повний.
  "portfolio/position/growth": positionHistoryPane,
  "portfolio/reserve/growth": positionHistoryPane,
  "portfolio/goal/growth": positionHistoryPane,
};

export class OddInvestApp extends HTMLElement {
  constructor() {
    super();
    this.attachShadow({ mode: "open" });
    const [tab, item, pane] = HOME.split("/");
    this._tab = tab;
    this._item = item;
    this._pane = pane;
    this._started = false;
    // Порожній рядок означає «зріз не вибрано». Живе в пам'яті, а не в
    // адресі, навмисно: чип — це погляд на список, а не місце в
    // застосунку, і закладка на «Портфель, показані лише вклади» обіцяла
    // б стан, якого після покупки паперу вже не буде.
    this._chip = "";
    this._filter = "";
    // Режим перестановки рядків. Теж у памʼяті й теж не в адресі, і з тієї
    // ж причини, що чип: це дія над списком, а не місце в застосунку.
    // Сам ПОРЯДОК, на відміну від режиму, живе на бекенді (navorder.js).
    this._ordering = false;
    this._navOrder = {};
    // Режим видимості — сусід режиму порядку, і живе так само в памʼяті.
    // Самі ж ПОЗНАЧКИ лежать на бекенді (/api/hidden-rows), а не в
    // localStorage поруч зі згорнутими групами: згорнута група — це погляд
    // із цього екрана, а «цей фонд закритий» — рішення про портфель, і
    // повторювати його на телефоні після ноутбука означало б робити ту
    // саму роботу двічі.
    this._hiding = false;
    this._hidden = [];
    // Де лишили кожну сторінку історії: ключ запису → скрол (_route).
    this._places = new Map();
  }

  /** Транспорт до бекенда. Ставиться ззовні; поки його немає —
   *  малювати нема з чого, тож старт відкладається до цього моменту. */
  set transport(t) {
    this._transport = t;
    this._store = this._newStore();
    this._start();
  }

  _newStore() {
    return createStore(this._transport, (path, err) => this._reportSoft(path, err));
  }

  /** Перемкнути портфель (portfolio.js) і перемалювати все з нуля.
   *
   *  Store — НОВИЙ, а не invalidate(): запит, що вже летить зі старим
   *  slug-ом, дописав би кеш після скидання, і перша сторінка нового
   *  портфеля показала б чужий рядок. У новому store чужої відповіді
   *  просто нема куди лягти. */
  // Перемикання портфеля — ПЕРЕЗАВАНТАЖЕННЯ сторінки, а не перемальовування.
  //
  // Доти оболонка міняла store й малювала заново, а вісім модулів тримали
  // свій стан на рівні модуля: поради помічника (now-view), операції фондів,
  // рахунки НПФ, вибір паперу в маршруті, «чим добрати», пороги перекладання,
  // кеш знімків «Як росте», питання «а якщо докласти» в боргах. Жоден не
  // знав про зміну портфеля, і вибране в одному протікало в інший — рівно
  // до наступного F5. Реєстр скидань довелось би доповнювати кожним новим
  // модулем, і забутий модуль знову мовчки брехав би; перезавантаження
  // скидає все за побудовою. Портфель міняють рідко, а маршрут у хеші й
  // вибір у localStorage переживають його самі.
  _setPortfolio(slug) {
    setPortfolio(slug);
    window.location.reload();
  }

  // Поломка, проковтнута soft(). У консоль іде кожна — саме там її
  // шукатимуть; тостом показуємо ЛИШЕ ПЕРШУ за завантаження панелі:
  // коли бекенд ліг цілком, кожен м'який маршрут дасть свою помилку, і
  // чотири тости підряд кажуть менше, ніж один.
  _reportSoft(path, err) {
    const msg = (err && err.message) || String(err);
    console.warn(`[oddinvest] ${path}: ${msg}`);
    // 401 — не поломка маршруту, а відсутність сесії; про неї вже каже
    // діалог входу, і тост поруч із ним лише дублював би питання.
    if (err && err.status === 401) return;
    if (!this._started || this._softShown) return;
    this._softShown = true;
    this._toast(`${path} не завантажився: ${msg}`, false);
  }

  connectedCallback() { this._start(); }

  _start() {
    if (this._started || !this._store || !this.isConnected) return;
    this._started = true;
    this._renderShell();
    // Слухач ставиться ДО першого маршруту: перехід, що стався поки
    // вантажився транспорт, інакше загубився б.
    this._onHash = () => this._route();
    window.addEventListener("hashchange", this._onHash);
    // Скрол по історії веде застосунок (довід у _route), а не браузер. Той
    // повертає його ДО малювання, тобто міряє висотою сторінки, з якої
    // йдуть: «назад» із короткої на довгу спинялось на півдорозі.
    window.history.scrollRestoration = "manual";
    // Клік по вже відкритій вкладці hashchange не будить, але підміняє
    // запис історії новим, без ключа. Повертаємо ключ на місце, інакше
    // «назад» сюди виглядало б як перше відкриття.
    this._onPop = () => { if (window.location.hash === this._hash) this._markEntry(); };
    window.addEventListener("popstate", this._onPop);
    // Зміна ширини вікна міняє ширину карток, а з нею — правильний
    // розмір полотна графіка. Із затримкою, бо під час перетягування
    // рамки вікна подія летить десятками за секунду.
    this._onResize = () => {
      // Стан шухляди перераховується ТУТ ТЕЖ, а не лише в слухачі
      // matchMedia. Це не дублювання заради надійності взагалі, а
      // страховка під конкретну ціну помилки: поки список відкритий,
      // шапка й <main> лежать під inert, і якщо перетин 900px пройде повз
      // застосунок, він лишиться нерухомим ЦІЛКОМ — не «трохи криво», а
      // без жодної клікабельної точки. Перерахунок ідемпотентний:
      // _setMaster сам зводить стан до нуля на широкому екрані.
      this._setMaster(this.hasAttribute("data-master-open"));
      clearTimeout(this._resizeTimer);
      this._resizeTimer = setTimeout(
        () => fitCharts(this.shadowRoot.getElementById("pbody")), 150);
    };
    window.addEventListener("resize", this._onResize);
    // Повернення на вкладку після перерви — свіжі дані. Кеш store не
    // протухає за часом і знає лише про записи з ЦІЄЇ вкладки, а ранковий
    // прогін, Home Assistant чи телефон міняють дані повз неї: PWA, яку
    // відкрили ввечері, показувала ранкові числа. Перемальовування — тепле
    // (скрол і фокус лишаються), і лише коли нема чого втратити: відкритий
    // діалог чи недописана форма важать більше за свіжість.
    this._onVisible = () => {
      if (document.visibilityState !== "visible") return;
      if (this._store.age() < STALE_AFTER_MS || this._hasDraft()) return;
      this._store.invalidate();
      this._loadPage({ warm: true });
    };
    document.addEventListener("visibilitychange", this._onVisible);
    this._route();
  }

  /** Чи є на екрані щось, що перемальовування стерло б: відкритий діалог
   *  або поле форми, змінене відносно того, з чим його намалювали. */
  _hasDraft() {
    const root = this.shadowRoot;
    if (root.querySelector("dialog[open]")) return true;
    return [...root.querySelectorAll("#main input, #main textarea, #main select")].some((el) => {
      if (el.type === "checkbox" || el.type === "radio") return el.checked !== el.defaultChecked;
      if (el.tagName !== "SELECT") return el.value !== el.defaultValue;
      // Випадайка без жодного selected у розмітці показує першу опцію, і
      // defaultSelected тоді хибне всюди — «змінена» була б кожна.
      const def = [...el.options].findIndex((o) => o.defaultSelected);
      return el.selectedIndex !== Math.max(def, 0);
    });
  }

  disconnectedCallback() {
    if (this._onVisible) document.removeEventListener("visibilitychange", this._onVisible);
    if (this._onHash) window.removeEventListener("hashchange", this._onHash);
    if (this._onPop) window.removeEventListener("popstate", this._onPop);
    if (this._onResize) window.removeEventListener("resize", this._onResize);
    if (this._onWide) this._wide.removeEventListener("change", this._onWide);
  }

  async _route() {
    const r = parseRoute(window.location.hash);
    // Адресу міняємо, але рендер НЕ відкладаємо до наступного hashchange:
    // подія прийде й застане стан уже тим самим, тобто зробить нічого.
    // Якби ми тут виходили, перше завантаження з порожнім хешем залежало
    // б від того, чи браузер вважає replace() зміною фрагмента, — а це
    // рівно та залежність, через яку екран лишається білим.
    //
    // Маркер «@first:<вид>» замінити зараз не можна: який саме папір
    // перший, стане відомо аж після завантаження позицій. Адресу для
    // нього перепише _loadPage.
    if (r.redirect && !markerKind(r.item)) window.location.replace(`#/${r.redirect}`);
    // Вікно — про сторінку, з якої його відкрили: «назад» міняв її під ним, і правка
    // лота лишалась висіти над «Сьогодні». Вхід і перший пароль — не про сторінку.
    if (window.location.hash !== this._hash) {
      this.shadowRoot.querySelectorAll("dialog[open]:not(#loginPop, [data-sticky])").forEach((d) => d.close());
    }
    // Нова сторінка відкривається згори, а «назад» і «вперед» — там, де її
    // лишили. Розрізняє їх ключ у history.state: новий запис історії
    // приходить без нього. (navigation.currentEntry.key — той самий ключ від
    // браузера, але старіші Safari й Firefox його не мають, і «назад» там
    // відкривалось би згори.) Місце покинутої сторінки знімаємо тут, доки
    // скрол ще її; поки вона лише малюється, він нічого не каже, і друге
    // «назад» підряд затерло б ним справжнє.
    const main = this.shadowRoot.getElementById("main");
    if (main.getAttribute("aria-busy") === "false") this._places.set(this._entry, window.scrollY);
    this._entry = (window.history.state || {}).entry || Date.now();
    this._markEntry();
    this._place = this._places.get(this._entry);
    this._hash = window.location.hash;
    // Якір-форма лише доводить до місця на вже намальованій сторінці, а
    // будь-який інший (місяць чеклиста) — це інший її зміст. Вклад із
    // підставленим («deposit:12») — теж форма, доки вона стоїть на сторінці:
    // «назад» до неї не мусить стирати вже вписані ставку й строк.
    const changed = r.tab !== this._tab || r.item !== this._item || r.pane !== this._pane
      || (r.anchor && !ANCHORS[r.anchor] && !this._formFrom(r.anchor));
    this._tab = r.tab;
    this._item = r.item;
    this._pane = r.pane;
    // Якір — теж частина адреси, і панель має право його знати ще ДО
    // першого малювання: посилання на форму мусить одразу довести саме до
    // неї, а на місяць — показати саме його.
    this._anchor = r.anchor;
    // Шухляда закривається ПЕРШОЮ, до рендеру. Порядок тут не смаковий:
    // поки вона відкрита, <main> лежить під inert, а фокус на inert-елемент
    // не сідає взагалі — тобто закриття після рендеру мовчки з'їдало б
    // переведення фокуса нижче, і читач екрана лишався б на посиланні.
    this._setMaster(false);
    // Перехід закінчує перестановку. Рядки в режимі порядку не посилання,
    // тож піти з нього можна лише вкладкою, палітрою чи «назад» — і
    // жоден із цих жестів не означає «продовжуй переставляти вже інший
    // список». Незаписане дописується тут само.
    if (this._ordering) {
      this._ordering = false;
      this._saveOrder(true);
    }
    if (changed || !this._painted) {
      const loading = this._loading = this._loadPage();
      try { await loading; } finally { if (this._loading === loading) this._loading = null; }
      this._painted = true;
      // Якір спрацьовує раз, на вході: інакше кожне перемальовування після
      // запису повертало б до нього з місця, куди людина вже перейшла.
      this._anchor = "";
      // Фокус їде в панель: без цього читач екрана лишається на
      // посиланні списку й не дізнається, що вміст замінився цілком.
      if (changed) main.focus({ preventScroll: true });
    } else if (this._place !== undefined) {
      // Та сама сторінка з іншим якорем: перемальовувати нема чого.
      window.scrollTo({ top: this._place, behavior: "instant" });
    }
    if (r.anchor) this._reveal(r.anchor, changed);
  }

  _markEntry() { window.history.replaceState({ entry: this._entry }, ""); }

  /** Форма, заповнена з джерела, яке назвала адреса (record у portfolio-view.js). */
  _formFrom(anchor) {
    return [...this.shadowRoot.querySelectorAll("[data-from]")].find((f) => f.dataset.from === anchor);
  }

  // Розкрити ланцюг згорнутих секцій, довести до форми й поставити курсор
  // у перше поле. Якір без форми — ключ самої секції: «Журнал» веде так до
  // проданого паперу. Наслідок маршруту, а не окремий шлях виконання.
  // arrived — сторінку щойно відкрито, а не змінено якір на вже відкритій.
  _reveal(anchor, arrived = false) {
    const el = ANCHORS[anchor] ? this.shadowRoot.querySelector(ANCHORS[anchor])
      : this._formFrom(anchor) || [...this.shadowRoot.querySelectorAll("[data-fold]")].find((d) => d.dataset.fold === anchor);
    if (!el) return;
    // Форма з вибору «Записати нове»: вона й так угорі сторінки, гортати нема
    // куди. Курсор у поле — лише тому, кого привело сюди посилання: хто
    // перемикає форми, той ще вибирає, і телефон не мусить відкривати клавіатуру.
    if (el.dataset.form) {
      portfolio.showRecord(this.shadowRoot, el.dataset.form);
      if (arrived) el.querySelector("input, select")?.focus({ preventScroll: true });
      return;
    }
    // Циклом, а не одним closest: секція може лежати в секції, і
    // відкрити треба весь ланцюг, інакше зовнішня лишить внутрішню
    // невидимою. Слухач toggle від wireDisclosures на цьому спрацює й
    // запам'ятає секцію відкритою — так і треба: її щойно відкрили.
    for (let d = el.closest("details"); d; d = d.parentElement && d.parentElement.closest("details")) {
      d.open = true;
    }
    const smooth = !window.matchMedia("(prefers-reduced-motion: reduce)").matches;
    // Розкрита секція буває вища за екран, і її середина сховала б заголовок.
    (el.matches("details") ? el.firstElementChild : el)
      .scrollIntoView({ behavior: smooth ? "smooth" : "auto", block: "center" });
    // Курсор у поле — ЛИШЕ коли ціль і є формою: тоді якір вів саме до
    // запису, і людина продовжує з першого поля.
    const form = el.matches("form") ? el : el.closest("form");
    if (form) form.querySelector("input, select")?.focus();
    else el.focus({ preventScroll: true });
  }

  // ---------- контекст, який отримують панелі ----------

  get _ctx() {
    return {
      store: this._store,
      api: (method, path, body) => this._api(method, path, body),
      // Читання, яке не валить панель: маршрут може бути новішим за
      // бекенд, а картка без бенчмарку краща за порожню вкладку.
      soft: (path, fallback = []) => this._store.soft(path, fallback),
      // Де ми зараз. `section`/`sub` тут більше немає: їх не читала
      // ЖОДНА в'юшка вже до цього переїзду — порожній шов, який
      // читається як натяк, що ним варто користуватись.
      tab: this._tab,
      item: this._item,
      pane: this._pane,
      // Вид сутності й та її частина id, яка є ключем у даних: для
      // "bond:UA4000227656" це "bond" і "UA4000227656". Розбирати рядок
      // у кожній панелі означало б п'ять копій одного розбору.
      kind: kindOfItem(this._item),
      key: String(this._item).slice(String(this._item).indexOf(":") + 1),
      anchor: this._anchor || "",
      summary: this._summary,
      brokers: this._brokers,
      fundCatalog: this._fundCatalog,
      npfAccounts: this._npfAccounts,
      // Портфелі (0054): перелік, відкритий зараз і перемикання. Панелі
      // не читають localStorage самі — це справа оболонки.
      portfolios: this._portfolios || [],
      // Порядок рядків, поставлений власником: його читає staticRows —
      // і для списку, і для палітри Ctrl+K.
      navOrder: this._navOrder || {},
      // Приховані рядки. У ctx вони потрібні підвалу (footValue рахує, що
      // саме прибрано з очей) — і на цьому все: палітра Ctrl+K про них
      // навмисно не знає, бо «сховати зі списку» не означає «зробити
      // недосяжним», а іншого шляху на сторінку закритого фонду немає.
      hidden: this._hidden || [],
      portfolio: currentPortfolio() || "main",
      setPortfolio: (slug) => this._setPortfolio(slug),
      // Валюта звітності — для тих карток, чия розмітка від неї залежить
      // (перемикач лінійки дохідності є лише в гривні). Суми ж уже в ній.
      currency: currency(),
      // Дані позицій, уже завантажені оболонкою для майстер-списку.
      // Панель бере їх звідси, а не тягне вдруге: store дедуплікує GET-и,
      // але зайвий обхід восьми маршрутів усе одно коштує кадр.
      positions: this._posData,
      root: this.shadowRoot,
      toast: (msg, ok, link) => this._toast(msg, ok, link),
      // Теплий перерендер: панель уже на екрані, змінилось одне число. Сторінку,
      // яка ще малюється, чекає: удвох вони писали б в одне місце, і «Маршрут», що
      // картки дописує, показував їх двічі — «назад» закрив вікно, і воно попросило
      // перемалювати вже нову сторінку. Циклом, бо за цей час могли піти ще далі.
      reload: async () => {
        while (this._loading) await this._loading.catch(() => {});
        return this._loadPage({ warm: true });
      },
      brokerList: (lots) => this._brokerList(lots),
      brokerOptions: (sel) => this._brokerOptions(sel),
      channelOptions: (lots) => this._channelOptions(lots),
    };
  }

  // Тонка обгортка над store — GET іде через кеш із дедуплікацією, будь-який
  // запис сам скидає кеш: забути invalidate після мутації тут нема де.
  _api(method, path, body) {
    if (method === "GET") return this._store.get(path);
    const m = { POST: "post", PUT: "put", DELETE: "del" }[method];
    if (!m) throw new Error("невідомий метод " + method);
    return this._store[m](path, body);
  }

  // Помилка — role="alert" і довше на екрані: у ввічливій (polite) черзі
  // зчитувач екрана доти оголошував відмову сервера після всього іншого,
  // а чотири секунди — замало, щоб дочитати текст валідатора.
  //
  // link — { href, label }: куди подивитись на щойно збережене. Доти запис
  // із «Записати нове» зникав у нікуди: форма очищалась, тост казав
  // «додано», а де тепер той лот — треба було шукати в списку.
  _toast(msg, ok = true, link = null) {
    const t = this.shadowRoot.getElementById("toast");
    t.textContent = msg;
    if (link && link.href) {
      const a = document.createElement("a");
      a.href = link.href;
      a.className = "toast-a";
      a.textContent = link.label || "відкрити";
      t.append(" ", a);
    }
    t.className = ok ? "toast ok show" : "toast err show";
    t.setAttribute("role", ok ? "status" : "alert");
    t.setAttribute("aria-live", ok ? "polite" : "assertive");
    clearTimeout(this._toastTimer);
    this._toastTimer = setTimeout(() => t.classList.remove("show"), ok && !link ? 4000 : 8000);
  }

  // Брокери: з довідника ∪ ті, що вже зустрічались у лотах. Довідник міг
  // відстати, а випадайка без брокера власного лота гірша за зайвий рядок
  // у списку.
  _brokerList(lots) {
    const set = new Set((this._brokers || []).map((b) => b.name));
    (lots || []).forEach((l) => { if (l.channel) set.add(String(l.channel).trim()); });
    return [...set].sort((a, b) => a.localeCompare(b, "uk"));
  }

  // Для форм грошей: без «інший…», бо рахунок має існувати заздалегідь.
  _brokerOptions(sel = "") {
    return `<option value="">—</option>` + this._brokerList().map((c) =>
      `<option value="${esc(c)}"${c === sel ? " selected" : ""}>${esc(c)}</option>`).join("");
  }

  // Для форми покупки: плюс «інший…» на разовий випадок.
  _channelOptions(lots) {
    return `<option value="">—</option>` +
      this._brokerList(lots).map((c) => `<option value="${esc(c)}">${esc(c)}</option>`).join("") +
      `<option value="__other__">інший…</option>`;
  }

  // ---------- оболонка ----------

  _renderShell() {
    // Позначка «стилі на місці» — вмикач переходів, а не косметика.
    // Пояснення, чому без неї шухляда їде на завантаженні й може лишитись
    // поверх вмісту назавжди, лежить у base.css при :host([data-ready]).
    // Два кадри, а не один: після першого стилі ще в тому ж перерахунку,
    // і браузер устигає побачити зміну transform як анімовану.
    adoptStyles(this.shadowRoot).then(() => requestAnimationFrame(
      () => requestAnimationFrame(() => this.setAttribute("data-ready", ""))));
    this.shadowRoot.innerHTML = `
      <!-- Кнопка, а не посилання з href="#main": усередині shadow root
           фрагмент документа не знаходить нічого, а хеш у адресному
           рядку ще й посварився б із маршрутом. Читач екрана оголосить
           це кнопкою — жест той самий. -->
      <button class="skip" id="skip">До вмісту</button>
      <header>
        <!-- Гамбургер лише на вузькому екрані: від 900px майстер-список
             стоїть прикріпленою колонкою, і кнопка «показати список» до
             видимого списку — це кнопка, яка нічого не робить. -->
        <button class="hdr-btn master-toggle" id="masterToggle" aria-expanded="false"
          aria-controls="master" aria-label="Список">☰</button>
        <!-- Знак веде на головну. Доти він був картинкою без href, тобто
             найочевидніший жест застосунку — «поверни мене на початок» —
             не працював зовсім. -->
        <a class="mark-l" id="markLink" href="#/${HOME}" aria-label="ODD Invest — на початок">${MARK}</a>
        <nav class="tabs" id="tabs" aria-label="Розділи застосунку"></nav>
        <span class="sp"></span>
        <!-- Перемикач портфеля (0054). Схований, доки портфель один:
             контрол з одним варіантом нічого не перемикає. -->
        <select id="pf" class="hdr-sel" hidden aria-label="Портфель"></select>
        <span id="avail" class="hdr-stamp"></span>
        <!-- Валюта звітності (currency.js): кнопка показує символ ІНШОЇ
             валюти як дію — «$» у гривневому документі, «₴» у доларовому.
             Це не погляд браузера, а налаштування портфеля
             (settings.report_currency): бекенд перекладає весь документ
             сам, тут лише перемикач. Схована, доки курсу НБУ немає —
             перемикати нема на що. -->
        <button class="hdr-btn" id="cur" aria-label="Валюта звітності"
          aria-pressed="false" hidden>$</button>
        <!-- Капітал і дельта в шапці: єдине число, яке має бути видно з
             будь-якої панелі. Дельту віддає зведення (capital_delta_30):
             обидва кінці тридцяти днів — із журналів операцій, а не зі
             знімків (engine/state_delta.go). Тут вона лише малюється, і
             порожня, доки записів у портфелі немає. -->
        <span id="cap" class="hdr-cap"></span>
        <span id="delta" class="hdr-delta"></span>
        <!-- «+» — лише там, де майстер-список із його «+ Записати» схований
             за ☰ (нижче 900px): записують найчастіше саме з телефона. -->
        <a class="hdr-btn hdr-add" href="#/portfolio/all/record"
          title="Записати" aria-label="Записати">+</a>
        <!-- Палітра (palette.js): Ctrl+K або ця кнопка — на телефоні
             клавіш немає. -->
        <button class="hdr-btn" id="palette" title="Пошук по застосунку (Ctrl+K)"
          aria-label="Пошук по застосунку">⌕</button>
        <a class="hdr-btn" id="gear" href="#/settings/refs/main"
          title="Налаштування" aria-label="Налаштування">⚙</a>
        <!-- Вихід зʼявляється лише коли бекенд має замок (GET /api/auth):
             без замка кнопка обіцяла б дію, якої немає. Нижче 900px її не
             видно зовсім: там вихід — у «Доступі ззовні» (remote.js). -->
        <button class="hdr-btn" id="logout" title="Вийти" aria-label="Вийти" hidden>⎋</button>
      </header>
      <div class="layout">
        <aside id="master" aria-label="Список"></aside>
        <div class="col">
          <!-- role="alert", бо сюди пише рівно одна річ: «бекенд не віддає
               зведення». Це той єдиний випадок у застосунку, який має право
               перебити читача екрана посеред речення. Живе ПОЗА <main>:
               панелі перемальовують main цілком і стерли б смугу першим
               же рендером. -->
          <div id="alert" role="alert" hidden></div>
          <main id="main" tabindex="-1"></main>
        </div>
      </div>
      <!-- Підкладка під шухлядою. Окремим елементом, а не ::backdrop, бо
           шухляда навмисно не <dialog> — причина при _setMaster. -->
      <div class="scrim" id="scrim" hidden></div>
      <div id="live" class="sr-only" role="status" aria-live="polite"></div>
      <div id="toast" class="toast" role="status" aria-live="polite" aria-atomic="true"></div>
      <dialog class="infopop" id="infoPop" aria-labelledby="infoPopTitle"><div class="box"></div></dialog>
      <!-- Палітра. У shell, як і решта діалогів, і з тієї ж причини:
           панелі переписують main цілком. Escape й клік по тлу дістає
           задарма від bindInfo/bindDialogBackdrop. -->
      <dialog class="infopop palpop" id="palettePop" aria-label="Пошук по застосунку"><div class="box"></div></dialog>
      <!-- Підтвердження видалення. Нативний window.confirm() тут НЕ
           годиться: у застосунках, вбудованих у чужу сторінку чи
           автоматизований браузер (той самий клас середовищ, де вже
           довелось патчити Escape для #infoPop — shadow root), він
           мовчки повертає false, і кнопка «видалити» лише виглядає
           зламаною — запит просто ніколи не йде. -->
      <dialog class="infopop" id="confirmPop" aria-labelledby="confirmPopText">
        <div class="box">
          <p id="confirmPopText"></p>
          <div class="form-actions">
            <button type="button" class="warn" data-confirm-yes></button>
            <button type="button" class="quiet" data-confirm-no>Скасувати</button>
          </div>
        </div>
      </dialog>
      <!-- Правка рядка (forms.js:openEdit). Тіло малює той, хто відкриває.
           Стоїть ТУТ, а не в панелі, з конкретної причини: після
           успішного запису apply() кличе ctx.reload(), а той переписує
           main.innerHTML цілком — діалог усередині main знищився б у мить,
           коли він ще відкритий і тримає top layer. -->
      <dialog class="infopop editpop" id="editPop" aria-labelledby="editPopTitle">
        <div class="box"></div>
      </dialog>
      <!-- Вхід. Бекенд відповів 401 (transport.js кидає подію oi:unauth) —
           отже, на /api/* стоїть пароль, а сесії немає. Статика при цьому
           відкрита навмисно (internal/api/auth.go), тож застосунок
           вантажиться, а замок стоїть на даних. Після входу сторінка
           перезавантажується: усе, що впало з 401, піде заново. -->
      <dialog class="infopop editpop" id="loginPop" aria-labelledby="loginPopTitle">
        <div class="box">
          <h4 id="loginPopTitle">Вхід</h4>
          <p class="note">Цей сервіс закритий паролем. Сесія живе 30 днів на цьому пристрої.</p>
          ${formHTML({
            id: "loginForm", submit: "Увійти",
            fields: [field("password", "Пароль", { type: "password", required: true, autocomplete: "current-password" })],
          })}
        </div>
      </dialog>
      <!-- Перший запуск: пароля ще немає, тобто /api/* відкритий усім, хто
           бачить порт. Це не «режим без замка», а незакінчене встановлення,
           і саме тому діалог ЛИПКИЙ (data-sticky): Escape і клік по тлу його
           не закривають. Закрити його — означало б лишити двері навстіж і
           не побачити цього більше ніколи. -->
      <dialog class="infopop editpop" id="setupPop" data-sticky aria-labelledby="setupPopTitle">
        <div class="box">
          <h4 id="setupPopTitle">Задай пароль</h4>
          <p class="note">Поки пароля немає, застосунок відкритий кожному, хто бачить його
            адресу в мережі. Пароль зберігається хешем у базі; забув — скидається командою
            <code>oddinvestd -reset-auth</code> у контейнері.</p>
          ${formHTML({
            id: "setupForm", submit: "Закрити застосунок паролем",
            fields: [
              field("password", "Пароль (від 8 символів)",
                { type: "password", required: true, autocomplete: "new-password" }),
              field("confirm", "Ще раз",
                { type: "password", required: true, autocomplete: "new-password" }),
            ],
          })}
          <p class="note">Далі — «Налаштування → Доступ ззовні»: там видається токен для
            Home Assistant і вмикається доступ із телефона.</p>
        </div>
      </dialog>
    `;
    // Обробників кліку на ПОСИЛАННЯХ вкладок і рядків тут немає:
    // посилання веде в хеш, hashchange будить _route(), і той малює
    // панель. Один шлях виконання замість двох, і «назад» працює задарма.
    //
    // А от чипи й фільтр — не адреса (довід у конструкторі), і їм обробник
    // потрібен. Делеговані на сам список, бо він перемальовується на
    // кожному переході.
    const master = this.shadowRoot.getElementById("master");
    master.addEventListener("click", (e) => {
      // Порядок рядків: вхід у режим, вихід, скидання й самі стрілки.
      // Тут само, що й чипи, і з тієї ж причини — список перемальовується
      // на кожному переході, тож слухач мусить сидіти на ньому самому.
      const ord = e.target.closest("[data-ord]");
      if (ord) { this._orderAction(ord.dataset.ord); return; }
      const mv = e.target.closest("[data-mv]");
      if (mv) { this._moveRow(mv.dataset.id, mv.dataset.mv === "up" ? -1 : 1); return; }
      // Видимість: вхід у режим, вихід і сам перемикач.
      if (e.target.closest("[data-vis-on]")) { this._visMode(true); return; }
      if (e.target.closest("[data-vis-done]")) { this._visMode(false); return; }
      const eye = e.target.closest("[data-vis]");
      if (eye) { this._toggleHidden(eye.dataset.vis); return; }
      // Згортання групи. Перемальовується весь список, тож стан групи
      // читається зі сховища, а не з класу на кнопці: клас живе до
      // наступного рендеру, сховище — до наступного власника.
      const grp = e.target.closest("[data-grp]");
      if (grp) {
        remember(MASTER_FOLD, grp.dataset.grp,
          grp.getAttribute("aria-expanded") !== "true");
        this._paintMaster();
        return;
      }
      const chip = e.target.closest(".chip");
      if (!chip) return;
      this._chip = chip.dataset.chip === this._chip ? "" : chip.dataset.chip;
      this._paintMaster();
    });
    master.addEventListener("input", (e) => {
      if (!e.target.classList.contains("master-f")) return;
      this._filter = e.target.value;
      this._paintMaster({ keepFocus: true });
    });

    // Ширина — не подія розкладки, а подія стану: перетнувши 900px із
    // відкритою шухлядою, ми лишили б inert на шапці й <main>, тобто
    // застосунок на десктопі став би нерухомим цілком.
    this._wide = window.matchMedia("(min-width: 900px)");
    this._onWide = () => this._setMaster(false);
    this._wide.addEventListener("change", this._onWide);
    this.shadowRoot.getElementById("masterToggle")?.addEventListener("click", () => {
      this._setMaster(!this.hasAttribute("data-master-open"));
    });
    // Закриття БЕЗ переходу — підкладкою або Escape — вертає фокус на
    // гамбургер: інакше він лишився б на посиланні, якого вже не видно.
    // У випадку переходу цього робити не можна, і саме тому повернення
    // живе тут, а не всередині _setMaster: там воно перебивало б фокус,
    // який _route щойно поставив на панель.
    const closeMaster = () => {
      this._setMaster(false);
      this.shadowRoot.getElementById("masterToggle")?.focus();
    };
    this.shadowRoot.getElementById("scrim")?.addEventListener("click", closeMaster);
    // Escape закриває шухляду — але лише коли зверху немає діалогу.
    // info.js:bindInfo слухає ту саму клавішу на тому самому корені й
    // закриває dialog[open]; без цієї сторожі одне натискання закривало б
    // і попап «як це читати», і шухляду під ним.
    this.shadowRoot.addEventListener("keydown", (e) => {
      if (e.key !== "Escape" || this.shadowRoot.querySelector("dialog[open]")) return;
      if (this.hasAttribute("data-master-open")) closeMaster();
    });
    this.shadowRoot.getElementById("skip")?.addEventListener("click", () => {
      const main = this.shadowRoot.getElementById("main");
      main.focus();
      main.scrollIntoView({ block: "start" });
    });
    // попапи «як це читати» — делеговано на весь shadow root
    bindInfo(this.shadowRoot);
    // Той самий корінь і той самий діалог: розклад ставки — це така сама
    // довідка, лише зібрана з чисел рядка, а не з тексту (yield.js).
    bindYield(this.shadowRoot);
    bindDialogBackdrop(this.shadowRoot);
    // Палітра: кнопка в шапці й Ctrl/Cmd+K на вікні. На вікні, а не на
    // shadowRoot: фокус може стояти поза застосунком (адресний рядок,
    // порожнє тіло сторінки), а комбінація мусить працювати звідусіль.
    const openPal = () => {
      const pop = this.shadowRoot.getElementById("palettePop");
      if (pop.open) return;
      openPalette(this._ctx, pop, () => this._posData);
    };
    this.shadowRoot.getElementById("palette")?.addEventListener("click", openPal);
    this.shadowRoot.getElementById("pf")?.addEventListener("change", (e) => {
      this._setPortfolio(e.target.value);
    });
    // Перемикач валюти звітності: запис у налаштування портфеля й теплий
    // перерендер — зведення приїде вже в новій валюті, і setCurrency у
    // _loadSummaryData перемкне символ до першого малювання.
    this.shadowRoot.getElementById("cur")?.addEventListener("click", async (e) => {
      const next = currency() === BOOK ? ALT : BOOK;
      // Кнопка — змінною: після await подія показує вже на застосунок (shadow
      // DOM), і кнопка лишалась би вимкненою. Так само в решті таких місць.
      const btn = e.currentTarget;
      btn.disabled = true;
      try {
        await this._api("PUT", "settings", { report_currency: next });
        await this._loadPage({ warm: true });
      }
      catch (err) { this._toast(String(err.message || err), false); }
      finally { btn.disabled = false; }
    });
    window.addEventListener("keydown", (e) => {
      if ((e.ctrlKey || e.metaKey) && !e.altKey && e.key.toLowerCase() === "k") {
        e.preventDefault();
        openPal();
      }
    });
    this._wireLogin();
  }

  // ---------- вхід ----------

  // Діалог входу й кнопка виходу. Замок живе на бекенді (auth.go); тут
  // лише дві речі: показати поле, коли прийшов 401, і показати «Вийти»,
  // коли замок узагалі є.
  _wireLogin() {
    const pop = this.shadowRoot.getElementById("loginPop");
    const form = this.shadowRoot.getElementById("loginForm");
    const setupPop = this.shadowRoot.getElementById("setupPop");
    const setupForm = this.shadowRoot.getElementById("setupForm");
    const logout = this.shadowRoot.getElementById("logout");

    // Липкий діалог не закривається сам: cancel — це і Escape, і кнопка
    // «назад» деяких рушіїв. Клік по тлу й Escape від наших обробників
    // (info.js, forms.js) його теж не чіпають — вони питають data-sticky.
    setupPop.addEventListener("cancel", (e) => e.preventDefault());

    window.addEventListener("oi:unauth", () => {
      // Один 401 тягне за собою десяток інших (кожен маршрут сторінки), а
      // діалог один: showModal() на відкритому <dialog> кидає.
      if (pop.open || setupPop.open) return;
      pop.showModal();
      form.querySelector("input")?.focus();
    });

    // Спільна проводка на обидві форми: різняться лише шлях, тіло й те, що
    // робити далі. Третьої копії розбору помилки заводити нема потреби —
    // raw() віддає відповідь як є, а текст помилки бекенд шле в {"error"}.
    const post = (f, path, body) => {
      f.addEventListener("submit", async (e) => {
        e.preventDefault();
        const btn = f.querySelector("button[type=submit]");
        btn.disabled = true;
        try {
          const resp = await this._store.raw(path, {
            method: "POST",
            headers: { "Content-Type": "application/json" },
            body: JSON.stringify(body(f)),
          });
          if (!resp.ok) {
            const txt = await resp.text().catch(() => "");
            let msg = txt;
            try { msg = JSON.parse(txt).error || txt; } catch (_) { /* не JSON */ }
            throw new Error(msg || `${resp.status}`);
          }
          // Перезавантаження, а не теплий рендер: усе, що впало з 401 до
          // входу, — довідники, зведення, позиції — має піти заново, і
          // одна сторінка робить це надійніше за перелік маршрутів.
          window.location.reload();
        } catch (err) {
          this._toast(String(err.message || err), false);
          btn.disabled = false;
          f.querySelector("input")?.select();
        }
      });
    };
    post(form, "login", (f) => ({ password: f.password.value }));
    post(setupForm, "auth/setup", (f) => ({
      password: f.password.value, confirm: f.confirm.value,
    }));

    logout?.addEventListener("click", () => remote.logout(this._store));

    // Одне питання на два стани. «Вийти» — лише коли є звідки; форма
    // першого пароля — щойно бекенд каже, що його ще немає, і не чекаючи
    // 401: без пароля жоден запит 401 і не дасть, тобто інакше цей стан
    // не показався б ніколи. Питання відкрите (auth.go), тож іде й до
    // входу; відповідь не кешується store — raw повз кеш.
    this._store.raw("auth").then((r) => (r.ok ? r.json() : null)).then((a) => {
      if (!a) return;
      if (a.enabled) logout.hidden = false;
      if (a.setup && !setupPop.open) {
        setupPop.showModal();
        setupForm.querySelector("input")?.focus();
      }
    }).catch(() => { /* без відповіді кнопка лишається схованою */ });
  }

  // ---------- шапка ----------

  _paintHeader() {
    const s = this._summary || {};
    // ⚙ окремо від вкладок: службовий кут застосунку не стоїть в одному
    // ряду з питаннями про гроші.
    this.shadowRoot.getElementById("tabs").innerHTML = TABS
      .filter((t) => !t.gear)
      .map((t) => {
        // Клік по вкладці веде в перший рядок У ПОРЯДКУ ВЛАСНИКА, а не в
        // перший рядок дерева. Це живий контрол, намальований із тих
        // самих рядків, що й список, і вести його кудись інше, ніж у
        // видимий перший рядок, означало б зробити перестановку
        // наполовину.
        //
        // Голий «#/plan» і старі закладки при цьому НЕ рухаються (FIRST у
        // nav.js, таблиця в web-routes-check.mjs): то ремонт напівнабраної
        // адреси, а не вибір людини, і він мусить означати те саме на
        // кожній машині.
        const first = t.dynamic ? "all" : applyOrder(t.items, this._navOrder[t.key])[0].id;
        const href = `#/${t.key}/${first}/${panesFor(t.key, first)[0].key}`;
        const n = this._tabBadge(t.key);
        return `<a class="tab" href="${href}"${
          t.key === this._tab ? ` aria-current="page"` : ""}>${esc(t.label)}${
          n ? `<span class="tab-n">${esc(n)}</span>` : ""}</a>`;
      }).join("");

    const gear = this.shadowRoot.getElementById("gear");
    if (this._tab === "settings") gear.setAttribute("aria-current", "page");
    else gear.removeAttribute("aria-current");

    const mark = this.shadowRoot.getElementById("markLink");
    const [homeTab, homeItem, homePane] = HOME.split("/");
    const atHome = this._tab === homeTab && this._item === homeItem
      && this._pane === homePane;
    if (atHome) mark.setAttribute("aria-current", "page");
    else mark.removeAttribute("aria-current");
    // Лічильника рішень на знаку більше немає: він переїхав на вкладку
    // «Сьогодні» (малюється вище, як і лічильники решти вкладок).

    const cap = this.shadowRoot.getElementById("cap");
    cap.textContent = this._summary ? uah0(capitalUAH(s)) : "";
    // Дельта — зі знаком і з внесеним у підказці: «+12 000» без другого
    // числа читається як заробіток, коли 11 000 із них — власний внесок.
    const delta = this.shadowRoot.getElementById("delta");
    const d = this._summary && s.capital_delta_30;
    delta.textContent = d ? `${signedUAH(d.delta_uah)} за 30 дн.` : "";
    delta.title = d
      ? `з ${d.from_date}: капітал ${uah0(d.from_uah)}, внесено ${signedUAH(d.contributed_uah)}`
      : "";
    // Перемикач валюти: символ ІНШОЇ валюти як дія; у підказці — курс і,
    // якщо бекенд не зміг показати те, що просили, його примітка.
    const curBtn = this.shadowRoot.getElementById("cur");
    const rate = ((s.rates || {})[ALT]) || 0;
    const other = currency() === BOOK ? ALT : BOOK;
    curBtn.hidden = !this._summary || !(rate > 0);
    curBtn.textContent = curSym(other);
    curBtn.setAttribute("aria-pressed", String(currency() !== BOOK));
    curBtn.title = (currency() === BOOK
      ? `Показувати в ${other === ALT ? "доларах" : other}: курс НБУ ${rate.toLocaleString("uk", { maximumFractionDigits: 4 })} ₴/$, минуле — за курсом на свою дату`
      : "Показувати в гривні")
      // Підказка мусить сказати, що це НЕ погляд браузера: перемикач пише
      // налаштування портфеля, і в тій самій валюті документ їде в Home
      // Assistant. Без цього клік «подивитись у доларах» мовчки міняв
      // одиницю сенсорів на всіх екранах дому.
      + " · зберігається в портфелі й іде в Home Assistant"
      + (s.currency_note ? ` · ${s.currency_note}` : "");
    delta.classList.toggle("up", !!d && d.delta_uah > 0);
    delta.classList.toggle("down", !!d && d.delta_uah < 0);

    // Перемикач портфеля: перемальовується на кожен перехід, як і решта
    // шапки, бо перелік міг змінитись на «Налаштуваннях → Портфелі».
    const pf = this.shadowRoot.getElementById("pf");
    const list = this._portfolios || [];
    const cur = currentPortfolio() || "main";
    pf.innerHTML = list.map((p) =>
      `<option value="${esc(p.slug)}"${p.slug === cur ? " selected" : ""}>${esc(p.name)}</option>`).join("");
    pf.hidden = list.length < 2;
  }

  // Лічильник на вкладці. Лише те, що ВИМІРЯНЕ: скільки задач чекає
  // рішення й скільки вимірів вийшло за ліміт. На «Портфелі» лічильника
  // немає навмисно — кількість позицій ні про що не попереджає, а
  // цифра поруч із підписом читається як «тут щось не так».
  _tabBadge(key) {
    const s = this._summary || {};
    // Черга задач живе на «Сьогодні», тож і лічильник «зараз» стоїть на
    // цій вкладці.
    if (key === "overview") {
      const n = (s.tasks || []).filter((t) => t.sev === "now").length;
      return n ? String(n) : "";
    }
    if (key === "policy") {
      const n = overLimit(s).length;
      return n ? String(n) : "";
    }
    return "";
  }

  // ---------- майстер-список ----------

  /** Рядки цієї вкладки. Одне місце, звідки їх беруть і список, і
   *  розкриття маркера «@first», і перевірка «а чи існує такий рядок». */
  _rows() {
    const tab = TAB_BY_KEY.get(this._tab);
    if (!tab) return [];
    if (tab.dynamic === "positions") return portfolioRows(this._ctx, this._posData || {});
    return staticRows(tab, this._ctx);
  }

  _paintMaster({ keepFocus = false, focusMv = null } = {}) {
    const tab = TAB_BY_KEY.get(this._tab);
    const host = this.shadowRoot.getElementById("master");
    // «Огляд» списку не має ЗОВСІМ — не порожній список, а жодного.
    // Порожня колонка на 376 пікселів поруч зі сторінкою, яка про
    // портфель цілком, читалась би як список, що не завантажився.
    this.toggleAttribute("data-solo", tab ? tab.master === false : false);
    if (!tab || tab.master === false) { host.innerHTML = ""; return; }
    const all = this._allRows || [];

    // Режим перестановки: інша шапка, інші рядки й ЖОДНОГО фільтра.
    // Фільтр тут не забутий, а знятий (_orderAction): «вище» у
    // відфільтрованому списку переставляло б рядок повз той, якого не
    // видно, — тобто робило б не те, що показує екран.
    if (this._ordering) {
      host.innerHTML = `
        <div class="master-h">
          <span class="master-t">Порядок</span>
          <button type="button" class="master-a" data-ord="done">Готово</button>
          <button type="button" class="master-o" data-ord="reset">Скинути</button>
        </div>
        <ul class="m-list">${all.map((r, i) => orderRowHTML(r, i, all.length)).join("")}</ul>
        <div class="master-foot"><span>Стрілками — вище й нижче</span></div>`;
      // Фокус назад на ту саму стрілку того самого рядка: без цього
      // другого натискання поспіль зробити не можна — після
      // перемальовування фокус лежить на корені, і рядок доводиться
      // ловити заново. Коли рядок доїхав до краю і кнопка згасла, фокус
      // переходить на сусідню — не на порожнє місце.
      if (focusMv) {
        const want = focusMv.dir < 0 ? "up" : "down";
        const btns = [...host.querySelectorAll(`[data-id="${CSS.escape(focusMv.id)}"]`)];
        (btns.find((b) => b.dataset.mv === want && !b.disabled)
          || btns.find((b) => !b.disabled))?.focus();
      }
      return;
    }

    // Режим видимості: так само інша шапка й так само без фільтра — довід
    // той самий, що вище. Рядки тут УСІ, зокрема приховані: цей екран і є
    // єдине місце, де позначку знімають, і сховати в ньому сховане означало
    // б зробити її незворотною.
    if (this._hiding) {
      const off = new Set(this._hidden);
      host.innerHTML = `
        <div class="master-h">
          <span class="master-t">Що показувати</span>
          <button type="button" class="master-a" data-vis-done="1">Готово</button>
        </div>
        <ul class="m-list">${all.filter((r) => r.kind !== "all")
          .map((r) => visRowHTML(r, !off.has(r.id))).join("")}</ul>
        <div class="master-foot"><span>Зведення сховати не можна</span></div>`;
      return;
    }

    const q = this._filter.trim().toLowerCase();
    // Приховані відпадають ПЕРШИМИ, до чипів і пошуку: інакше лічильник у
    // чипі рахував би те, чого в списку немає, а «нічого не знайшлось» на
    // прихованому рядку читалося б як зламаний пошук.
    const live = visibleRows(all, this._hidden);
    const shown = live.filter((r) =>
      (!this._chip || r.kind === this._chip || r.kind === "all")
      && (!q || `${r.name} ${r.sub}`.toLowerCase().includes(q)));

    const chips = tab.chips
      ? `<div class="chips">${chipsOf(live).map((c) =>
        `<button type="button" class="chip" data-chip="${esc(c.key)}"
          aria-pressed="${c.key === this._chip}">${esc(c.label)}</button>`).join("")}</div>`
      : "";
    // ⇅ — лише там, де рядки СТАЛІ. У «Портфелі» й «Грошах» рядок — це
    // папір або рахунок, вони приходять і зникають, і ручний порядок над
    // ними означав би вподобання про річ, якої завтра може не бути; там
    // порядок видів сталий навмисно (довід — у master.js).
    const order = tab.items
      ? `<button type="button" class="master-o" data-ord="on"
          title="Змінити порядок рядків" aria-label="Змінити порядок рядків">⇅</button>` : "";
    // ◉ стоїть там, де ⇅ на інших вкладках, і жодна вкладка не має обох:
    // «Портфель» і «Гроші» без сталих рядків, решта — без прихованих.
    const vis = tab.hideable
      ? `<button type="button" class="master-o" data-vis-on="1"
          title="Що показувати в списку" aria-label="Що показувати в списку">◉</button>` : "";
    const a = tab.action;
    const action = a
      ? `<a class="master-a" href="#/${tab.key}/${a.item}/${a.pane}${
        a.anchor ? `/${a.anchor}` : ""}">${esc(a.label)}</a>` : "";

    // Два різні порожні стани, бо сказати треба різне: у списку немає
    // нічого — це факт про портфель; фільтр нічого не знайшов — це факт
    // про набраний рядок, і виправляється він інакше.
    // Групи розкриті ЗАВЖДИ, доки набраний пошук або вибраний зріз: згорнута
    // група ховала б знайдене, тобто пошук мовчки не працював би. Група з
    // поточним рядком розкрита теж — інакше дип-лінк на папір відкривав би
    // список, у якому цього паперу не видно.
    // Розкривається група, яка СПРАВДІ тримає поточний рядок, а не просто
    // група його виду: на прихований рядок можна прийти з палітри Ctrl+K, і
    // тоді «розкрити вид» показало б розгорнутий список, у якому того, за
    // чим прийшли, все одно немає.
    const forceOpen = Boolean(q || this._chip);
    const body = shown.length
      ? `<ul class="m-list">${groupsOf(shown).map((g) => groupHTML(tab.key, g, {
        current: this._item,
        summary: this._summary,
        // «Резерв» — заголовок своєї групи: стоячи на ньому, її можна згорнути.
        open: forceOpen || g.rows.some((r) => r.id === this._item && r.id !== "reserve")
          || isOpen(MASTER_FOLD, g.kind),
      })).join("")}</ul>`
      : `<div class="m-none">${q || this._chip
        ? "Нічого не знайшлось. Спробуй інакший запит або зніми зріз."
        : "Тут поки порожньо."}</div>`;

    host.innerHTML = `
      <div class="master-h">
        <input class="master-f" type="search" placeholder="${esc(tab.search)}"
          aria-label="${esc(tab.search)}" value="${esc(this._filter)}">
        ${order}
        ${vis}
        ${action}
      </div>
      ${chips}
      ${body}
      <div class="master-foot">
        <span>${esc(tab.footLabel)}</span>
        <b>${esc(footValue(tab.key, this._ctx, all))}</b>
      </div>`;

    // Курсор назад у поле фільтра: перемальовування списку інакше
    // викидало б із нього після кожного набраного символа.
    if (keepFocus) {
      const f = host.querySelector(".master-f");
      f?.focus();
      f?.setSelectionRange(f.value.length, f.value.length);
    }
  }

  // ---------- порядок рядків ----------

  /** Вхід у режим, вихід і скидання. */
  _orderAction(kind) {
    const tab = TAB_BY_KEY.get(this._tab);
    if (!tab) return;
    if (kind === "on") {
      // Фільтр і зріз знімаються ВХОДОМ, а не ховаються: інакше вийти з
      // режиму означало б повернутись до набраного рядка, про який людина
      // вже забула. Довід, чому переставляти у відфільтрованому списку не
      // можна, — у _paintMaster.
      this._filter = "";
      this._chip = "";
      this._ordering = true;
    } else if (kind === "done") {
      this._ordering = false;
      // Запис не чекає на «Готово» (він летить із кожним ходом), але й не
      // лишається висіти: піти зі сторінки можна й не натиснувши сюди.
      this._saveOrder(true);
    } else if (kind === "reset") {
      const next = { ...this._navOrder };
      delete next[tab.key];
      this._navOrder = next;
      this._allRows = this._rows();
      // Шапку теж: посилання вкладки веде в перший рядок у порядку
      // власника, а перший рядок щойно змінився. Без цього вкладка вела б
      // у старий перший рядок до наступного переходу — тобто рівно доти,
      // доки людина не перевірить, чи спрацювало.
      this._paintHeader();
      this._saveOrder();
      this._announce(`${tab.label}: природний порядок`);
    }
    this._paintMaster();
  }

  /** Пересунути рядок на крок. */
  _moveRow(id, dir) {
    const tab = TAB_BY_KEY.get(this._tab);
    if (!tab) return;
    // Порядок береться з РЯДКІВ, а не з того, що лежить у _navOrder: у
    // збереженому може не бути рядка, який зʼявився в цій версії, і
    // переставляти довелось би в неповному списку. Рядки ж — це те саме,
    // що на екрані.
    const ids = (this._allRows || []).map((r) => r.id);
    const next = moveInOrder(ids, id, dir);
    if (next === ids) return; // край списку
    this._navOrder = { ...this._navOrder, [tab.key]: next };
    this._allRows = this._rows();
    this._paintHeader();
    this._paintMaster({ focusMv: { id, dir } });
    const row = this._allRows.find((r) => r.id === id);
    // Читачу екрана місце називається словами: без цього стрілка робить
    // щось невидиме, і порахувати, куди доїхав рядок, нема як.
    this._announce(`${row ? row.name : id} — ${next.indexOf(id) + 1} з ${next.length}`);
    this._saveOrder();
  }

  /** Запис порядку на бекенд із затримкою.
   *
   *  Із затримкою, бо ходів підряд буває п'ять, а порядок цікавий лише
   *  останній. Не на «Готово», бо піти з вкладки можна й без нього — і
   *  тоді перестановка загубилась би мовчки.
   *
   *  Іде через this._api, тобто скидає кеш store цілком (store.js). Тут
   *  це зайва робота: жодна відповідь бекенда від порядку рядків не
   *  міняється. Але виняток із правила «запис завжди скидає кеш» коштував
   *  би дорожче за один перезапит зведення на перестановку, яку роблять
   *  раз на місяць. */
  _saveOrder(now = false) {
    this._putLater("nav-order", this._navOrder, "Порядок не зберігся", now);
  }

  /** PUT вподобання із затримкою: останній набір за пів секунди, або
   *  одразу (now). Екран лишається як є й на помилці: він уже
   *  застосований, і відкотити його на очах означало б покарати за
   *  поломку мережі. */
  _putLater(path, body, fail, now) {
    this._putTimers ||= {};
    clearTimeout(this._putTimers[path]);
    const send = () => this._api("PUT", path, body)
      .catch((err) => this._toast(`${fail}: ${err.message || err}`, false));
    if (now) send();
    else this._putTimers[path] = setTimeout(send, 500);
  }

  // ---------- видимість рядків ----------

  /** Вхід у режим і вихід.
   *
   *  Фільтр і зріз знімаються входом — той самий довід, що в режимі
   *  порядку: інакше вийти з режиму означало б повернутись до набраного
   *  рядка, про який людина вже забула. Тут він навіть сильніший, бо в
   *  режимі видно й приховані, тобто набір рядків усе одно інший. */
  _visMode(on) {
    if (on) {
      this._filter = "";
      this._chip = "";
    }
    this._hiding = on;
    // Вихід дописує те, що ще не полетіло: піти зі сторінки можна й не
    // натиснувши «Готово».
    if (!on) this._saveHidden(true);
    this._paintMaster();
  }

  /** Перемкнути позначку одного рядка.
   *
   *  ЕКРАН МІНЯЄТЬСЯ ОДРАЗУ, запис летить услід. Чекати на відповідь
   *  бекенда, щоб перемалювати перемикач, означало б клацання, яке
   *  «залипає» на пів секунди, — і саме тут це найпомітніше, бо рядків
   *  відмічають кілька підряд. */
  _toggleHidden(id) {
    const off = new Set(this._hidden);
    if (off.has(id)) off.delete(id);
    else off.add(id);
    this._hidden = [...off];
    const row = (this._allRows || []).find((r) => r.id === id);
    // Читачу екрана — словами: перемикач сам по собі каже лише «увімкнено»,
    // а чого саме це стосується, зі списку не чути.
    this._announce(`${row ? row.name : id} — ${off.has(id) ? "приховано" : "показується"}`);
    this._paintMaster();
    this._saveHidden();
  }

  /** Запис позначок на бекенд із затримкою. Дослівно той самий механізм і
   *  той самий довід, що в _saveOrder: рядків відмічають кілька підряд, а
   *  цікавий лише останній набір. */
  _saveHidden(now = false) {
    this._putLater("hidden-rows", this._hidden, "Не збереглося", now);
  }

  // Шухляда — атрибут на хості, а не <dialog>. Три причини, і всі три з
  // цього застосунку.
  //
  // Перша: розмітка мусить лишатись однією на всіх ширинах, а showModal()
  // потрібен був би лише під 900px — тобто режими все одно було б два,
  // просто схованих усередині.
  //
  // Друга: цей застосунок ходить у вбудованих і автоматизованих
  // браузерах, де нативна модальність уже одного разу збрехала —
  // window.confirm() мовчки повертав false, і через це в forms.js живе
  // власний #confirmPop, а в info.js — рукописний Escape для dialog[open]
  // всередині shadow root. Четвертий <dialog> успадкував би ту саму латку.
  //
  // Третя: посилання списку міняють хеш, тобто закривати його довелось би
  // явно все одно.
  //
  // inert замість пастки фокуса: браузер сам не пускає Tab у приховане,
  // і циклити список посилань руками не треба. Вартовий this._wide тут
  // обов'язковий — на широкому екрані шухляди немає, і глушити під нею
  // половину застосунку не можна.
  _setMaster(open) {
    const on = !!open && !this._wide.matches;
    this.toggleAttribute("data-master-open", on);
    this.shadowRoot.getElementById("masterToggle")?.setAttribute("aria-expanded", String(on));
    const scrim = this.shadowRoot.getElementById("scrim");
    if (scrim) scrim.hidden = !on;
    for (const el of [this.shadowRoot.querySelector("header"), this.shadowRoot.getElementById("main")]) {
      if (el) el.inert = on;
    }
    if (!on) return;
    this.shadowRoot.querySelector("#master .master-f")?.focus();
  }

  // Смуга стану під шапкою. Це факт про застосунок цілком, а не про
  // якусь картку, і живе він ПОЗА <main> навмисно: панелі перемальовують
  // main цілком і стерли б її першим же рендером.
  _alert(html) {
    const el = this.shadowRoot.getElementById("alert");
    el.innerHTML = html || "";
    el.hidden = !html;
  }

  // Смуга оголошень. Панель змінюється БЕЗ переходу сторінки, тож читач
  // екрана про це не дізнається ніяк — крім як звідси.
  _announce(msg) {
    const el = this.shadowRoot.getElementById("live");
    if (el) el.textContent = msg;
  }

  // Що зараз під фокусом — так, щоб це пережило перемальовування. Ім'я
  // поля плюс форма, у якій воно лежить: після ctx.reload() елемента з
  // тим самим посиланням уже не існує, а поле з тим самим іменем у тій
  // самій формі — те саме поле для того, хто в ньому друкував.
  _focusKey() {
    const el = this.shadowRoot.activeElement;
    if (!el || !el.name) return null;
    // Поле всередині <dialog> не відновлюємо. Модалка правки живе в
    // оболонці й закривається одразу після запису, а її поля звуться так
    // само, як у формі додавання (name, amount, note) — тож пошук за
    // іменем після ре-рендеру знайшов би ЧУЖЕ поле й кинув би туди
    // курсор. Стан модалки транзитний: відновлювати там нема чого.
    if (el.closest("dialog")) return null;
    const form = el.closest("form");
    return { form: form && form.id, name: el.name, start: el.selectionStart, end: el.selectionEnd };
  }

  _restoreFocus(k) {
    if (!k) return;
    const scope = (k.form && this.shadowRoot.getElementById(k.form)) || this.shadowRoot;
    // Перебором за властивістю name, а не селектором [name="…"]: селектор
    // довелось би екранувати (CSS.escape), а це ще одна глобаль у списку
    // eslint заради випадку, якого в застосунку немає.
    const el = [...scope.querySelectorAll("input, select, textarea")].find((e) => e.name === k.name);
    if (!el) return;
    el.focus({ preventScroll: true });
    // Позиція курсора теж: без неї фокус повертається, але текст
    // виділяється цілком, і наступний символ стирає введене.
    try { el.setSelectionRange(k.start, k.end); } catch (_) { /* не текстове поле */ }
  }

  /** Розкрити «@first:<вид>» і виправити рядок, якого більше немає.
   *
   *  Обидві поправки живуть тут, а не в parseRoute, з однієї причини:
   *  щоб їх зробити, треба знати РЯДКИ, а рядки приходять із даних.
   *  Маршрутизатор про дані нічого не знає й знати не повинен. */
  _resolveItem(rows, warm) {
    const kind = markerKind(this._item);
    if (kind) {
      const hit = rows.find((r) => r.kind === kind);
      // Виду без жодної позиції не існує як рядка — тоді ведемо в
      // зведення. Стара сторінка виду в цьому місці показувала порожній
      // стан; «Портфель цілком» каже те саме чесніше. А хто йшов записати,
      // дістає форму саме цього виду, а не останню вибрану.
      this._item = hit ? hit.id : "all";
      if (!hit && this._pane === "record") this._anchor = kind;
      return true;
    }
    // Сторінка резерву є й без рядка: порожнього резерву в списку немає, а
    // журнал його рухів і форма першого — тут.
    if (this._item === "reserve") return false;
    // Місце резерву, з якого все забрали, з рядків зникає — часто саме
    // щойно записаним зняттям. Це не втрачена позиція, а нуль: далі — резерв.
    if (this._item.startsWith("reserve:") && !rows.some((r) => r.id === this._item)) {
      this._item = "reserve";
      return true;
    }
    if (rows.length && !rows.some((r) => r.id === this._item)) {
      // Закладка на папір, який продали, або на рахунок, який
      // перейменували. Мовчки підмінити його зведенням не можна: людина
      // прийшла за конкретною позицією і мусить дізнатись, що її немає.
      //
      // Після запису (warm) вона прибрала її сама, і про це вже каже тост:
      // червоне «немає» поверх зеленого «Продаж записано» читалось би як
      // відмова.
      if (!warm) {
        const kind = kindOfItem(this._item);
        this._toast(`${NAMELESS[kind] || this._ctx.key} більше немає в портфелі`, false);
      }
      this._item = "all";
      // Саме «Позиції», а не та сама панель зведення: «Записати» в нього —
      // порожня форма, і людина опинялась перед нею замість свого списку.
      this._pane = "positions";
      this._anchor = "";
      return true;
    }
    return false;
  }

  /** @param {{warm?: boolean}} opts warm — перемальовування після запису:
   *  старий вміст лишається на екрані, скрол і фокус зберігаються. */
  async _loadPage({ warm = false } = {}) {
    const main = this.shadowRoot.getElementById("main");
    this._alert("");
    this._softShown = false;

    // Два різні очікування, і плутати їх не можна.
    //
    // ХОЛОДНЕ (зміна панелі) — показуємо скелет: вмісту ще немає, і
    // чекати доведеться помітно.
    //
    // ТЕПЛЕ (ctx.reload() після запису) — не витираємо НІЧОГО. Доти
    // кожне збереження стирало main і писало «Завантаження…», тобто
    // після додавання лота екран блимав порожнечею, скрол злітав угору,
    // а курсор із форми зникав.
    //
    // Сторінка, намальована щойно, ще не на своєму місці: стане туди з наступним
    // кадром (_landing). «Назад» із відкритим вікном перемальовує її раніше, і
    // скрол з екрана лишив би її на початку.
    const scrollY = this._landing ?? window.scrollY;
    this._landing = undefined;
    const focusKey = warm ? this._focusKey() : null;
    if (warm) main.dataset.busy = "1";
    else {
      main.innerHTML = `<div id="pbody">${skeleton(this._tab, this._pane)}</div>`;
      // Одразу, а не після даних: інакше скрол смикнувся б під пальцем у
      // того, хто вже почав гортати.
      window.scrollTo({ top: 0, behavior: "instant" });
    }
    main.setAttribute("aria-busy", "true");

    // Зведення вантажиться ОКРЕМО від панелі й ОКРЕМО від довідників.
    // Доти все стояло в одному try, і будь-яка його помилка ставала
    // помилкою всіх сторінок одразу — включно з бекапом, тобто відновлення
    // було недосяжне рівно тоді, коли воно й потрібне.
    await this._loadRefs();
    let broken = null;
    try {
      await this._loadSummaryData();
    } catch (err) {
      broken = err;
      // Порожнє, а не останнє відоме: вчорашні числа, показані як
      // сьогоднішні, гірші за їх відсутність.
      this._summary = {};
    }

    // Дані рядків — лише для вкладки, якій вони справді потрібні. Обхід
    // восьми маршрутів позицій коштує помітно, і платити за нього на
    // «Політиці» нема за що.
    const tab = TAB_BY_KEY.get(this._tab);
    if (tab && tab.dynamic === "positions" && !broken) {
      // Помилку — вголос, як у soft(). Доти catch ковтав її мовчки, і
      // «Портфель» без жодного рядка виглядав як порожній портфель.
      this._posData = await loadPositionsData(this._ctx).catch((err) => {
        this._reportSoft("позиції", err);
        return {};
      });
    }

    this._allRows = this._rows();
    // Розкриття маркера й підміна зниклого рядка міняють АДРЕСУ, тож
    // адресний рядок треба привести у відповідність — інакше «назад»
    // повернуло б на адресу, якої не існує.
    //
    // Без зведення рядків немає зовсім, і «немає в портфелі» було б
    // неправдою: про справжню причину скаже смуга нижче.
    const asked = this._item;
    if (!broken && this._resolveItem(this._allRows, warm)) {
      const panes = panesFor(this._tab, this._item) || [];
      if (!panes.some((p) => p.key === this._pane)) this._pane = panes[0].key;
      window.location.replace(`#/${[this._tab, seg(this._item), this._pane, this._anchor].filter(Boolean).join("/")}`);
      // Це вже інша сторінка: зі своєю шапкою і згори.
      warm = false;
      this._place = undefined;
      window.scrollTo({ top: 0, behavior: "instant" });
    }

    this._paintHeader();
    this._paintMaster();
    const page = PATHS.get(`${this._tab}/${this._item}/${this._pane}`);
    const rowOf = this._allRows.find((r) => r.id === this._item)
      || { name: KIND_ONE[kindOfItem(this._item)] || "" };
    this._announce(`${tab ? tab.label : ""} — ${rowOf.name}`);

    // 401 — не «бекенд не віддає зведення», а «сесії немає»: про це вже
    // питає діалог входу, і червона смуга під ним лякала б даремно.
    if (broken && broken.status !== 401) {
      this._alert(`<div class="banner danger"><div class="b-ic" aria-hidden="true">⚠</div><div class="b-tx">
        <div class="b-t">Бекенд не віддає зведення</div>
        <div class="b-s">${esc(broken.message || broken)}${SUMMARY_FREE.has(this._tab) ? ""
          : " · «Політика» й «Налаштування» зведення не читають — відновлення з копії доступне там"}</div>
      </div></div>`);
      // Панелі, що читають зведення, без нього показали б не «даних
      // немає», а нулі — і нуль тут невідрізнимий від справжнього нуля.
      if (!SUMMARY_FREE.has(this._tab)) {
        main.innerHTML = this._inspectorHTML(rowOf, "");
        this._settle(main);
        return;
      }
    }

    if (!warm) main.innerHTML = this._inspectorHTML(rowOf, `<div id="pbody"></div>`);
    else {
      // Запис міг змінити й назву чи кількість у шапці.
      for (const [sel, text] of [[".insp-t", rowOf.name], [".insp-s", rowOf.sub]]) {
        const el = main.querySelector(sel);
        if (el) el.textContent = text || "";
      }
    }
    const body = main.querySelector("#pbody");

    try {
      // Відкоту на «якийсь інший рендерер» тут немає навмисно: адреса
      // приходить уже звіреною (parseRoute не пропускає панель, якої
      // немає в дереві), тож відсутність панелі в цих таблицях — помилка
      // програміста, і хай вона буде видна одразу.
      const kind = kindOf(this._tab, this._item);
      const view = VIEWS[`${this._tab}/${this._item}/${this._pane}`]
        || KIND_VIEWS[`${kind}/${this._pane}`] || KIND_VIEWS[kind];
      await view(this._ctx, body);
    } catch (err) {
      // З кнопкою: помилка панелі найчастіше мережева, і єдиним способом
      // спробувати ще раз доти було перезавантажити всю сторінку.
      body.innerHTML = `<div class="card">Помилка: ${esc(err.message || err)}
        <p><button type="button" data-retry>Повторити</button></p></div>`;
      body.querySelector("[data-retry]").addEventListener("click", () => this._loadPage());
    }

    // Графіки малюються ПІСЛЯ вставки: рамка вже в розкладці, тож її
    // ширина відома, і полотно можна зробити рівно таким — інакше
    // viewBox розтягується разом із текстом усередині.
    fitCharts(body);
    // Рамка всередині ЗГОРНУТОЇ секції має нульову ширину, тобто малювати
    // її нема під що. Домальовуємо в мить розкриття. Слухач на кожному
    // <details>, а не делегований: подія toggle не спливає.
    body.querySelectorAll("details").forEach((d) =>
      d.addEventListener("toggle", () => { if (d.open) fitCharts(body); }));

    this._settle(main);
    if (warm || this._place) {
      // Після кадру, а не одразу: доти розкладка ще не порахована, і
      // scrollTo впирається у висоту, якої ще немає.
      this._landing = warm ? scrollY : this._place;
      requestAnimationFrame(() => {
        this._landing = undefined;
        window.scrollTo({ top: warm ? scrollY : this._place, behavior: "instant" });
        this._restoreFocus(focusKey);
      });
    }
    // Продане й погашене лежить на тих самих «Позиціях» згорнутим: одразу
    // показуємо, де воно тепер.
    if (asked !== this._item) this._reveal(asked);
    // page лишається для читача: він каже, що трійка статична. Панелі з
    // даних його не мають, і саме тому заголовок береться з рядка.
    void page;
  }

  /** Шапка інспектора плюс рейка панелей. Заголовок береться з РЯДКА, а
   *  не з дерева: рядок «Портфеля» приходить із даних, і дерево його
   *  назви не знає. */
  _inspectorHTML(row, body) {
    // «Огляд» малює себе сам: у нього немає ні сутності, ні панелей, а
    // заголовок «Огляд» над сторінкою, яка й так одна, був би підписом
    // до самого себе.
    if ((TAB_BY_KEY.get(this._tab) || {}).master === false) return body;
    const panes = panesFor(this._tab, this._item) || [];
    const kind = kindOfItem(this._item);
    // Ім'я токена береться з мапи, а не збирається підстановкою: довід
    // при KIND_COLOR у master.js — зібране ім'я не звіряється перевіркою
    // токенів, тобто описка у виді дала б пігулку без кольору мовчки.
    const pill = KIND_ONE[kind]
      ? `<span class="insp-k" style="--oi-c:${KIND_COLOR[kind]}">${
        esc(kind === "bond" ? bondLabel(String(this._item).slice("bond:".length)) : KIND_ONE[kind])}</span>`
      : "";
    // Рейка з одного елемента показувала б вибір там, де вибору немає, —
    // лишається сама лінійка.
    const solo = panes.length < 2;
    const link = (cls, p, label, on) =>
      `<a class="${cls}" href="#/${this._tab}/${seg(this._item)}/${p.key}"${
        on ? ` aria-current="true"` : ""}>${esc(label)}</a>`;
    // Сторінки однієї групи — другим рядком (довід при PANE_SETS у nav.js).
    const head = (panes.find((p) => p.key === this._pane) || {}).of || this._pane;
    const views = panes.filter((p) => p.key === head || p.of === head);
    const rail = `<nav class="panes${solo ? " solo" : ""}" aria-label="Панелі">${
      solo ? "" : panes.filter((p) => !p.of && !p.off)
        .map((p) => link("pane-l", p, p.label, p.key === head)).join("")
    }</nav>${views.length < 2 ? "" : `<nav class="views" aria-label="Види">${
      views.map((p) => link("view-l", p, p.view || p.label, p.key === this._pane)).join("")}</nav>`}`;
    return `<div class="insp-h">
      ${pill}
      <h1 class="insp-t">${esc(row.name)}</h1>
      <span class="insp-s">${esc(row.sub || "")}</span>
    </div>${rail}${body}`;
  }

  _settle(main) {
    delete main.dataset.busy;
    main.setAttribute("aria-busy", "false");
    this._wireRail(main);
  }

  // Рейка панелей буває ширша за вузький екран.
  // Прокрутка по горизонталі лишається (довід у base.css при .panes), але
  // доти ніщо не казало, що праворуч є ще: людина бачила пʼять панелей і
  // вважала, що це всі. Тепер активна панель прокручується у видиме, а край,
  // за яким щось сховано, мʼяко згасає (more-left / more-right) — лише
  // тоді, коли там справді щось є.
  _wireRail(main) {
    const rail = main.querySelector(".panes:not(.solo)");
    if (!rail) return;
    const cur = rail.querySelector("[aria-current]");
    if (cur && rail.scrollWidth > rail.clientWidth) {
      rail.scrollLeft = cur.offsetLeft - (rail.clientWidth - cur.offsetWidth) / 2;
    }
    const edges = () => {
      rail.classList.toggle("more-left", rail.scrollLeft > 1);
      rail.classList.toggle("more-right", rail.scrollLeft + rail.clientWidth < rail.scrollWidth - 1);
    };
    edges();
    rail.addEventListener("scroll", edges, { passive: true });
  }

  // Довідники: брокери, фонди, пенсійні рахунки. Випадайки з них
  // малюються майже на кожній панелі, тож на момент рендеру списки мають
  // уже бути.
  //
  // ОКРЕМО від зведення, і це не косметика. Доти всі чотири читання стояли
  // в одному Promise.all — а він відхиляється ПЕРШИМ відхиленням, тобто
  // падіння /api/summary забирало з собою й довідники, які самі по собі
  // віддавались чудово.
  async _loadRefs() {
    // Перелік портфелів — ПЕРШИМ і окремо: він каже, чи є ще той, чий
    // slug лежить у localStorage. Стертий (або чужого браузера) портфель
    // інакше дав би 404 на кожен запит, і банер сказав би «бекенд не
    // віддає зведення» там, де правда — «такого портфеля немає».
    this._portfolios = (await this._store.soft("portfolios", [])) || [];
    const cur = currentPortfolio();
    if (cur && this._portfolios.length && !this._portfolios.some((p) => p.slug === cur)) {
      setPortfolio("");
      this._store = this._newStore();
      this._toast(`Портфеля «${cur}» більше немає — відкрито головний`, false);
    }
    const [brokers, funds, npf, order, hidden] = await Promise.all([
      this._store.soft("brokers", []),
      this._store.soft("fund-catalog", []),
      this._store.soft("npf-accounts", []),
      // Порядок рядків — теж мʼяке читання, і саме тут: список малюється
      // раніше за будь-яку панель, а маршрут може бути новішим за бекенд.
      // Список у природному порядку кращий за порожню вкладку.
      this._store.soft("nav-order", {}),
      // Приховані рядки — так само мʼяко, і наслідок відмови тут навіть
      // безпечніший за порядок: без них список показує ВСЕ, тобто зайве, а
      // не втрачене.
      this._store.soft("hidden-rows", []),
    ]);
    this._brokers = brokers || [];
    this._fundCatalog = funds || [];
    this._npfAccounts = npf || [];
    this._navOrder = order || {};
    this._hidden = hidden || [];
  }

  // Саме зведення (без рендеру: плитки живуть у панелях). Кидає — і
  // має кидати: /api/summary найскладніший шлях у бекенді, і панель, що
  // читає з нього числа, без нього показала б не «даних немає», а нулі.
  async _loadSummaryData() {
    this._summary = await this._api("GET", "summary");
    // Валюта, у якій бекенд віддав зведення, — ДО першого малювання: усі
    // помічники format.js беруть символ звідси (currency.js).
    setCurrency(this._summary.currency);
    const avail = this.shadowRoot.getElementById("avail");
    avail.textContent = this._summary.generated_at
      ? "стан на " + new Date(this._summary.generated_at).toLocaleString("uk-UA") : "";
  }
}

if (!customElements.get("odd-invest-app")) {
  customElements.define("odd-invest-app", OddInvestApp);
}
