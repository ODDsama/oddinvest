// Чи веде КОЖНЕ посилання туди, куди написано. Тільки для CI й `make ui`.
//
// Це та сама перевірка мертвих посилань, яку js/nav.js обіцяв при PATHS:
// «літерал href="#/…", якого немає в дереві, — це поламане посилання, і
// знайти його має скрипт, а не читач».
//
// ЧОМУ ЦЬОГО НЕ ЛОВИТЬ НІЩО ІНШЕ. Адреса в цьому застосунку — звичайний
// рядок. Описка в ній синтаксично бездоганна, резолвиться, проходить
// eslint і не чіпає жодного токена; а routeFor на невідомий шлях віддає
// не помилку, а головну сторінку. Тобто кнопка каже «Подивитись ліміти»,
// відкриває чергу задач — і жодне місце про це не повідомляє. Саме так
// три дії черги прожили зламаними: routeFor не заглядав у таблицю
// переїздів, і risk/limits, assets/deposits та assets/funds тихо вели на
// головну.
//
// ПЕРЕВІРКИ ПРО РІЗНЕ.
//
//   1. ЖИВІ ПОСИЛАННЯ — знімаються з коду й не можуть відстати. Кожен
//      літерал, який код передає в routeFor, кожен href="#/…" і кожне
//      поле `to` в таблицях адрес мусить вести кудись справжнього. Нове
//      посилання перевіряється саме тим, що воно з'явилось.
//
//   2. НЕВІДОМІ АДРЕСИ — гола вкладка й сміття мусять вести туди, куди
//      обіцяє правило, а не в нікуди.
//
// Файл лежить у корені репозиторію, а не поруч із модулями, з тієї ж
// причини, що й css-tokens-check.mjs: internal/api/web цілком вшивається
// в бінарник директивою `//go:embed web`, і скрипт звідти поїхав би
// користувачам у браузер.

import { readdirSync, readFileSync } from "node:fs";

import { ANCHORS, parseRoute, routeFor, routeKnown, markerKind } from
  "./internal/api/web/js/routes.js";
import { PATHS, TABS, HOME, panesFor } from "./internal/api/web/js/nav.js";
import { applyOrder } from "./internal/api/web/js/navorder.js";
import { KIND_ONE, KIND_MANY } from "./internal/api/web/js/master.js";
import { entries, find } from "./internal/api/web/js/palette.js";
import { INFO } from "./internal/api/web/js/info-text.js";

const ROOT = "internal/api/web/js";

// Коментарі геть, але рядки на місці: звіт має вказувати на рядок у
// файлі, а не на рядок у якомусь очищеному тексті.
const blank = (m) => m.replace(/[^\n]/g, " ");
const stripComments = (src) => src
  .replace(/\/\*[\s\S]*?\*\//g, blank)
  .replace(/(^|[^:])(\/\/[^\n]*)/g, (_, p, c) => p + blank(c));

const walk = (d) => readdirSync(d, { recursive: true }).map((f) => `${d}/${f}`);

// ---------------------------------------------------------------------
// 1. Живі посилання
// ---------------------------------------------------------------------

// Чотири форми, якими код називає адресу. Більше їх бути не повинно: коли
// з'явиться п'ята, вона мусить потрапити сюди, інакше цілий шар
// посилань стане невидимим для перевірки. Четверта — поле href кнопки
// порожнього стану (components.js, empty): саме так «Задати ціль» вело в
// «Налаштування», де мети капіталу давно немає, а перевірка того не бачила.
//
// Підстановку (`${…}`) пропускаємо цілком: там адреса збирається в JS, і
// перевіряти нема чого — літерала немає. Такі місця беруть значення з
// таблиць, а таблиці перевіряються полем `to`.
//
// П'ята й шоста форми — запасний літерал `routeFor(X || "…")` і таблиця
// `WHERE = { вид: "…" }`. Саме ними «зробити вручну» в розкладці й у «Чим
// добрати» вело на `instr/deposits` і `now/buys` — адреси з дерева, якого
// давно немає, — і падало на головну, а перевірка мовчала, бо ні під одну
// з чотирьох форм вони не підпадали.
const SHAPES = [
  [/routeFor\(\s*"([^"$]+)"\s*\)/g, "routeFor"],
  [/href="#\/([^"$]+)"/g, "href"],
  [/\bto:\s*"([^"$]+)"/g, "таблиця"],
  [/\bhref:\s*"#\/([^"$]+)"/g, "href:"],
  [/routeFor\([^)"]*\|\|\s*"([^"$]+)"\s*\)/g, "routeFor ||"],
  [/\bWHERE\s*=\s*\{[^}]*?:\s*"([^"$]+)"/g, "WHERE"],
];

const links = [];
for (const f of walk(ROOT).filter((x) => x.endsWith(".js"))) {
  const src = stripComments(readFileSync(f, "utf8"));
  src.split("\n").forEach((line, i) => {
    for (const [re, kind] of SHAPES) {
      for (const m of line.matchAll(re)) {
        links.push({ what: m[1], where: `${f}:${i + 1}`, kind });
      }
    }
  });
}

/** Куди насправді веде адреса й чи існує там панель. */
function land(addr) {
  const r = parseRoute(`#/${addr}`);
  // Маркер «@first:<вид>» розкриває оболонка, коли рядки вже
  // завантажені; для перевірки досить знати, що вид законний, а панель
  // існує в наборі панелей позиції.
  const item = markerKind(r.item) ? "reserve" : r.item;
  const panes = panesFor(r.tab, item);
  return {
    addr: [r.tab, r.item, r.pane, r.anchor].filter(Boolean).join("/"),
    live: !!panes && panes.some((p) => p.key === r.pane),
  };
}

const bad = [];
for (const l of links) {
  const to = routeFor(l.what).replace(/^#\//, "");
  // ДВА питання, і друге важливіше.
  //
  // «Чи веде кудись живого» ловить саму лише МЕРТВУ адресу. Описка
  // зазвичай не мертва: «risk/limitz» падає на голе «risk» і чесно
  // відкриває структуру портфеля — сторінка правдоподібна, скарги немає,
  // а кнопка при цьому каже «Подивитись ліміти».
  //
  // Тому головне питання — чи адресу ВПІЗНАЛИ: чи вона десь названа
  // (жива трійка, форма, запис переїзду, назва вкладки), чи її вгадало
  // правило голої вкладки. Правило потрібне живій людині, яка набрала
  // половину адреси руками; коду воно не потрібне ніколи.
  if (!routeKnown(l.what)) {
    bad.push(`${l.where}  ${l.kind}("${l.what}") → ${to}  — такої адреси ніде не названо`);
  } else if (!land(to).live) {
    bad.push(`${l.where}  ${l.kind}("${l.what}") → ${to}  — такої панелі немає`);
  }
}

// ---------------------------------------------------------------------
// 2. Невідомі адреси
// ---------------------------------------------------------------------
//
// Гола вкладка веде у свій перший рядок, сміття — на головну. Таблиці
// переїздів старих закладок більше немає, і виняток із неї один — «Податки»
// (довід — у routes.js).

const FALLBACK = {
  portfolio: "portfolio/all/positions",
  // «План» голим хешем веде в «Борги»: доки борг живий, він з'їдає гроші
  // місяця раніше за все інше.
  plan: "plan/debts/state",
  policy: "policy/strategy/main",
  settings: "settings/refs/main",
  nope: HOME,
  "assets/bonds": HOME,
  "portfolio/nope/x": "portfolio/all/positions",
  "portfolio/all/tax": "portfolio/all/year",
};
for (const [from, want] of Object.entries(FALLBACK)) {
  const got = land(from).addr;
  if (got !== want) bad.push(`невідома адреса  ${from} → ${got}  — мало бути ${want}`);
}

// Група, якої немає, ховає сторінку мовчки: її посилання не малює ні рейка, ні
// другий рядок, а сама вона за адресою відкривається далі.
const all = panesFor("portfolio", "all");
const heads = new Set(all.filter((p) => !p.of).map((p) => p.key));
for (const p of all) {
  if (p.of && !heads.has(p.of)) bad.push(`група  portfolio/all/${p.key} — у групі «${p.of}», якої немає`);
}
// Шість питань — рішення власника; «+ Записати» рейка не показує.
const rail = all.filter((p) => !p.of && !p.off);
if (rail.length !== 6) bad.push(`рейка «Портфеля цілком»: ${rail.map((p) => p.label).join(" · ")} — мало бути шість`);

// ---------------------------------------------------------------------
// 3. Кодування id
// ---------------------------------------------------------------------
//
// Рядок майстер-списку зветься власною назвою: фонд «Inzhur OFFICE» і
// брокер із пробілом їдуть в адресу закодованими. Обіг мусить вернути те
// саме — інакше закладка на позицію відкриває чужу.
const ROUND = [
  ["portfolio", "fund:Inzhur OFFICE", "state"],
  ["portfolio", "bond:UA4000231625", "have"],
];
for (const [tab, item, pane] of ROUND) {
  const enc = encodeURIComponent(item).replace(/%3A/g, ":");
  const r = parseRoute(`#/${tab}/${enc}/${pane}`);
  if (r.tab !== tab || r.item !== item || r.pane !== pane) {
    bad.push(`кодування  ${tab}/${item}/${pane} → ${r.tab}/${r.item}/${r.pane}`);
  }
}

// ---------------------------------------------------------------------
// 4. Ручний порядок рядків
// ---------------------------------------------------------------------
//
// Порядок, поставлений власником, живе на бекенді окремо від дерева
// (navorder.js), і зійтись вони можуть будь-як: збережене старше за
// застосунок, у ньому є прибраний рядок, немає нового. Жоден із цих
// випадків не має права з'їсти рядок списку — а помітно це було б аж
// тоді, коли з «Плану» мовчки зникне «Мета капіталу й прогноз».
//
// Перевіряється на справжній вкладці, а не на вигаданих даних: так
// твердження лишається правдою і після того, як рядки перейменують.
const ordTab = TABS.find((t) => t.key === "plan");
const ordIDs = (ordTab.items || []).map((it) => it.id);
const ordCases = [
  ["без порядку", null, ordIDs],
  ["зворотний", [...ordIDs].reverse(), [...ordIDs].reverse()],
  ["зниклий рядок", ["нема-такого", ...ordIDs], ordIDs],
  ["новий рядок у кінець", ordIDs.slice(1), [...ordIDs.slice(1), ordIDs[0]]],
  ["порожній", [], ordIDs],
];
for (const [name, ids, want] of ordCases) {
  const got = applyOrder(ordTab.items, ids).map((it) => it.id);
  if (got.join(",") !== want.join(",")) {
    bad.push(`порядок  ${name} → ${got.join(",")}  — мало бути ${want.join(",")}`);
  }
}

// ---------------------------------------------------------------------
// 5. Портфель вкладки
// ---------------------------------------------------------------------
//
// Сховище браузера спільне на всі вкладки, а портфель у кожної свій: запис
// мусить іти в той, який показує її шапка, хоч би що вибрали в сусідній.
// Вкладка тут — окремий екземпляр модуля (?tab=…), сховище на всіх одне.
const box = new Map();
globalThis.localStorage = {
  getItem: (k) => box.get(k) ?? null,
  setItem: (k, v) => box.set(k, v),
  removeItem: (k) => box.delete(k),
};
const openTab = (n) => import(`./internal/api/web/js/portfolio.js?tab=${n}`);
const tabA = await openTab("a");
const tabB = await openTab("b");
tabB.set("peer");
const tabC = await openTab("c");
for (const [name, tab, want] of [
  ["відкрита раніше лишається на своєму", tabA, ""],
  ["та, де перемкнули", tabB, "peer"],
  ["відкрита після — на вибраному", tabC, "peer"],
]) {
  const got = tab.current();
  if (got !== want) bad.push(`портфель вкладки  ${name}: «${got}»  — мало бути «${want}»`);
}

// ---------------------------------------------------------------------
// 6. Рядок, якого більше немає
// ---------------------------------------------------------------------
//
// Повний продаж, розірвання вкладу й видалення цілі прибирають рядок, на
// сторінці якого стоїть людина. Застосунок веде її в «Позиції», і червоний
// тост тут означав би відмову в тому, що щойно записалось. А стара закладка
// мусить сказати, чого немає, — назвою, а не внутрішнім кодом.
//
// Резерв — виняток: порожнього в списку немає, а журнал його рухів є.
globalThis.HTMLElement = class {};
globalThis.customElements = { get: () => undefined, define: () => {} };
const { OddInvestApp } = await import("./internal/api/web/js/app.js");
for (const [item, warm, to, want] of [
  ["bond:UA4000000001", true, "all/positions", ""],
  ["bond:UA4000000001", false, "all/positions", "UA4000000001 більше немає в портфелі"],
  ["fund:Inzhur OFFICE", false, "all/positions", "Inzhur OFFICE більше немає в портфелі"],
  ["deposit:4", false, "all/positions", "Цього вкладу більше немає в портфелі"],
  ["goal:2", false, "all/positions", "Цієї цілі більше немає в портфелі"],
  ["reserve", false, "reserve/record", ""],
  ["reserve:UAH::сейф", true, "reserve/record", ""],
]) {
  let said = "";
  const app = Object.assign(Object.create(OddInvestApp.prototype),
    { _tab: "portfolio", _item: item, _pane: "record", _anchor: "price", _toast: (m) => { said = m; } });
  app._resolveItem([{ id: "all", kind: "all" }], warm);
  // Форма, до якої вела закладка, — тієї позиції: у списку її немає.
  if (app._item === "all" && app._anchor) bad.push(`зниклий рядок  ${item}: адреса досі кличе до форми «${app._anchor}»`);
  const at = `${app._item}/${app._pane}`;
  if (at !== to || said !== want) {
    bad.push(`зниклий рядок  ${item}${warm ? " після запису" : ""} → ${at}, тост «${said}»`
      + `  — мало бути ${to}, «${want}»`);
  }
}

// ---------------------------------------------------------------------
// 7. Форми «Записати нове»
// ---------------------------------------------------------------------
//
// Шість форм під одним вибором, і посилання називає свою: «Завести ціль» мусить
// відкрити ціль, хоч би що там вибирали востаннє. Виду, якого в портфелі ще
// немає, рядка теж немає, тож «перший вклад → записати» веде до форми вкладу.
for (const kind of ["bond", "fund", "deposit", "npf", "reserve", "goal"]) {
  const addr = `portfolio/all/record/${kind}`;
  const r = parseRoute(routeFor(addr));
  if (!routeKnown(addr) || r.pane !== "record" || r.anchor !== kind || ANCHORS[kind] !== `[data-form="${kind}"]`) {
    bad.push(`форма  ${addr} → ${[r.tab, r.item, r.pane, r.anchor].join("/")}`);
  }
  const app = Object.assign(Object.create(OddInvestApp.prototype),
    { _tab: "portfolio", _item: `@first:${kind}`, _pane: "record", _anchor: "" });
  app._resolveItem([{ id: "all", kind: "all" }], false);
  if (`${app._item}/${app._pane}/${app._anchor}` !== `all/record/${kind}`) {
    bad.push(`перший рядок виду ${kind}, якого ще немає → ${app._item}/${app._pane}/${app._anchor}`);
  }
}
for (const [form, to] of [["buy", "portfolio/all/record/bond"], ["topup", "portfolio/@first:deposit/record"]]) {
  if (routeFor(form) !== `#/${to}`) bad.push(`форма  ${form} → ${routeFor(form)}  — мало бути ${to}`);
}

// Вклад, заповнений із задачі, — та сама форма: перемкнути її й вернутись «назад»
// мусить лишити вписане, тобто нічого не малювати наново. Інше джерело — інша форма.
{
  let drawn = 0, typing = 0;
  const forms = [["bond", ""], ["deposit", "deposit:12"]].map(([form, from]) =>
    ({ dataset: { form, from }, hidden: false, querySelector: () => ({ focus() { typing++; } }) }));
  const main = { getAttribute: () => "false", focus() {} };
  const app = Object.assign(Object.create(OddInvestApp.prototype), {
    _tab: "portfolio", _item: "all", _pane: "record", _painted: true, _places: new Map(),
    _setMaster() {}, _loadPage() { drawn++; },
    shadowRoot: { getElementById: () => main, querySelector: (q) => forms.find((f) => q === `[data-form="${f.dataset.form}"]`),
      querySelectorAll: (q) => ({ "[data-form]": forms, "[data-from]": forms.filter((f) => f.dataset.from) })[q] || [] },
  });
  for (const [anchor, seen, times] of [["bond", "bond", 0], ["deposit:12", "deposit", 0], ["deposit:reserve:UAH:nord", "", 1]]) {
    globalThis.window = { location: { hash: `#/portfolio/all/record/${anchor}` }, history: { state: { entry: anchor }, replaceState() {} }, scrollTo() {} };
    drawn = 0;
    await app._route();
    const got = forms.filter((f) => !f.hidden).map((f) => f.dataset.form).join();
    // Хто перемикає форми, той ще вибирає: курсор у полі відкрив би клавіатуру телефона.
    if (typing) bad.push(`перемикання на ${anchor}: курсор став у поле`);
    if (drawn !== times || (seen && got !== seen)) bad.push(`«назад» до ${anchor} → видно ${got}, намальовано наново ${drawn}  — мало бути ${seen}, ${times}`);
  }
}

// Вікно — про сторінку, з якої його відкрили: нова адреса його закриває, а та сама —
// ні. Вхід і перший пароль не про сторінку. А перемальовування, про яке вікно просить,
// закриваючись, чекає, доки домалюється сторінка, на якій людина врешті спинилась.
{
  const open = ["editPop", "loginPop", "setupPop"].map((id) => ({ id, close() { this.closed = true; } }));
  const main = { getAttribute: () => "true", focus() {} };
  const drawn = [], waiting = [];
  const finish = async () => { waiting.shift()(); await new Promise((r) => { setTimeout(r); }); };
  const app = Object.assign(Object.create(OddInvestApp.prototype), {
    _tab: "portfolio", _item: "all", _pane: "positions", _painted: true, _places: new Map(), _hash: "#/portfolio/all/positions",
    _setMaster() {}, _loadPage({ warm } = {}) { drawn.push(warm ? "запис" : "сторінка"); return new Promise((r) => { waiting.push(r); }); },
    shadowRoot: { getElementById: () => main, querySelector: () => null, querySelectorAll: (q) => (q.startsWith("dialog[open]")
      ? open.filter((d) => !d.closed && !(q.includes(`#${d.id}`) || d.id === "setupPop" && q.includes("[data-sticky]"))) : []) },
  });
  const shut = () => open.filter((d) => d.closed).map((d) => d.id).join();
  const at = (hash) => { globalThis.window = { location: { hash }, history: { state: { entry: hash }, replaceState() {} }, scrollTo() {} }; };
  at(app._hash);
  await app._route();
  if (shut()) bad.push(`та сама адреса закрила вікно: ${shut()}`);
  at("#/plan/route/main");
  const going = app._route();
  if (shut() !== "editPop") bad.push(`нова адреса закрила «${shut()}»  — мало бути лише вікно правки`);
  const redraw = app._ctx.reload();
  at("#/plan/payouts/main");
  const on = app._route();
  await finish(); await going;
  if (drawn.join() !== "сторінка,сторінка") bad.push(`перемальовування не дочекалось сторінки: ${drawn.join()}`);
  await finish(); await on;
  if (drawn.join() !== "сторінка,сторінка,запис") bad.push(`після сторінки мало піти перемальовування: ${drawn.join()}`);
  await finish(); await redraw;
}

// І лишає її там, де її покинули: на своє місце сторінка стає аж із наступним кадром,
// а перемальовують її раніше.
{
  let y = 0;
  const frames = [];
  globalThis.requestAnimationFrame = (f) => frames.push(f);
  globalThis.window = { get scrollY() { return y; }, scrollTo({ top }) { y = top; }, location: {} };
  const body = { querySelector: () => ({ addEventListener() {} }), querySelectorAll: () => [] };
  const main = { dataset: {}, setAttribute() {}, querySelector: (q) => (q === "#pbody" ? body : null) };
  const app = Object.assign(Object.create(OddInvestApp.prototype), { _tab: "plan", _item: "route", _pane: "main", _place: 700,
    shadowRoot: { getElementById: () => main }, _rows: () => [], async _loadRefs() {}, async _loadSummaryData() {} });
  for (const quiet of ["_alert", "_resolveItem", "_paintHeader", "_paintMaster", "_announce", "_inspectorHTML", "_settle", "_focusKey", "_restoreFocus", "_reveal"]) app[quiet] = () => "";
  await app._loadPage();
  await app._loadPage({ warm: true });
  frames.splice(0).forEach((f) => f());
  if (y !== 700) bad.push(`«назад» із відкритим вікном: сторінку лишили на 700, а вона на ${y}`);
}

// ---------------------------------------------------------------------
// 8. Назви сторінок у текстах
// ---------------------------------------------------------------------
//
// «Задай витрати в Політиці → Резерв» читається бездоганно, а сторінки такої
// вже немає: перейменування міняє дерево, а речення про нього лишаються.
// Перевіряється перше слово після стрілки — рядок або група вкладки; далі йде
// назва картки чи поля, а їх дерево не знає.
const named = { portfolio: [...all.flatMap((p) => [p.label, p.view]), ...Object.values(KIND_ONE), ...Object.values(KIND_MANY)].filter(Boolean) };
for (const t of TABS) if (t.key !== "portfolio") named[t.key] = t.items.map((it) => it.name);
const TAB_WORD = /(Портфел[а-яіїє]+(?: цілком)?|План[іу]?|Політи[кц][а-яі]|Налаштуванн[а-яі]+)»?\s+→\s+«?/g;
const tabOf = (w) => (w.startsWith("Портф") ? "portfolio" : w.startsWith("План") ? "plan" : w.startsWith("Пол") ? "policy" : "settings");
const texts = [...walk(ROOT).filter((f) => f.endsWith(".js")), "README.md",
  ...["internal/engine", "internal/api"].flatMap((d) => readdirSync(d).filter((f) => /(?<!_test)\.go$/.test(f)).map((f) => `${d}/${f}`))];
for (const f of texts) {
  const src = stripComments(readFileSync(f, "utf8"));
  for (const m of src.matchAll(TAB_WORD)) {
    const rest = src.slice(m.index + m[0].length, m.index + m[0].length + 60).replace(/\s+/g, " ");
    if (!named[tabOf(m[1])].some((n) => rest.startsWith(n) && !/^[а-яіїєґ]/i.test(rest.slice(n.length)))) {
      bad.push(`${f}:${src.slice(0, m.index).split("\n").length}  текст «${m[1]} → ${rest.slice(0, 24)}…»  — такої сторінки там немає`);
    }
  }
}

// Заголовок картки, до якого веде посилання, мусить стати вгорі екрана: читають
// те, що під ним. Без запасу знизу він ставав посередині, як «Податок за рік».
const lifted = (readFileSync("internal/api/web/css/base.css", "utf8").match(/([^{}]*)\{\s*scroll-margin-bottom/) || ["", ""])[1];
for (const [key, sel] of Object.entries(ANCHORS)) {
  if (/^#(?!.*Form$)/.test(sel) && !lifted.includes(sel)) bad.push(`якір  ${key} → ${sel}  — стане посеред екрана: додай до scroll-margin-bottom у base.css`);
}

// ---------------------------------------------------------------------
// 9. Довідки «i»
// ---------------------------------------------------------------------
//
// Кнопка називає текст ключем, і обидві описки мовчать: кнопка без тексту нічого не
// робить, а текст без кнопки ніхто не прочитає. Чотири довідки так і лежали: про
// вклади, НПФ, розкладку надходження й «Коли дохід покриє життя», — а їх тим часом
// правили разом з екраном.
const asked = new Set(texts.filter((f) => f.endsWith(".js"))
  .flatMap((f) => [...stripComments(readFileSync(f, "utf8")).matchAll(/infoBtn\("([^"]+)"\)/g)].map((m) => m[1])));
for (const k of Object.keys(INFO)) if (!asked.has(k)) bad.push(`довідка  «${INFO[k][0]}» (${k}) — кнопки «i» до неї немає`);
for (const k of asked) if (!INFO[k]) bad.push(`довідка  infoBtn("${k}") — тексту немає, кнопка нічого не відкриє`);

// ---------------------------------------------------------------------
// 10. Пошук
// ---------------------------------------------------------------------
//
// Сторінку шукають тим словом, яке памʼятають, а не тим, яким вона зветься:
// «бекап», а не «Резервна копія». Перше місце — бо Enter іде саме туди.
const places = entries({}, {});
for (const e of places) {
  const to = e.href.replace(/^#\//, "");
  if (!routeKnown(to) || !land(to).live) bad.push(`пошук  «${e.label}» → ${to}  — такої адреси немає`);
}
for (const [q, want] of Object.entries({
  "потрібні гроші": "portfolio/all/runway",
  "якщо зникне дохід": "portfolio/all/runway",
  "терміново": "portfolio/all/runway",
  "балансир": "portfolio/all/structure/balancer",
  "прийшли гроші": "portfolio/all/structure/balancer",
  "карта грошей": "portfolio/all/structure",
  "структура": "portfolio/all/structure",
  "ліміт": "portfolio/all/limits",
  "ліміти": "portfolio/all/limits",
  "драбина": "portfolio/all/limits",
  "порівняння": "portfolio/all/compare",
  "історія": "portfolio/all/journal",
  "записи": "portfolio/all/journal",
  "рік": "portfolio/all/year",
  "податок": "portfolio/all/year/tax",
  "декларація": "portfolio/all/year/tax",
  "csv": "portfolio/all/year/tax",
  "купити": "portfolio/all/record/bond",
  "фонд": "portfolio/all/record/fund",
  "відкрити вклад": "portfolio/all/record/deposit",
  "внесок": "portfolio/all/record/npf",
  "подушка": "portfolio/all/record/reserve",
  "ціль": "portfolio/all/record/goal",
  "поповнити вклад": "topup",
  "виписка": "portfolio/all/statement",
  "купон": "plan/payouts/main",
  "виплати": "plan/payouts/main",
  "вклади": "portfolio/all/record/deposit",
  "покупка": "portfolio/all/record/bond",
  "що купити": "overview/main/main",
  "картка": "plan/debts/reconcile",
  "планова витрата": "plan/expenses/main",
  "аванс": "planflow",
  "частки": "portfolio/all/structure",
  "набір": "policy/strategy/main",
  "інфляція": "policy/assumptions/main",
  "курс": "settings/refs/main",
  "купити папір": "portfolio/all/record/bond",
  "розірвати": "portfolio/@first:deposit/record",
  "чвопа": "portfolio/@first:npf/record",
  "борги": "plan/debts/state",
  "звірити картку": "plan/debts/reconcile",
  "оновити": "settings/refs/main",
  "номінал": "portfolio/all/positions",
  "накопичений купон": "portfolio/all/positions",
  "складається дохідність": "portfolio/all/positions",
  "анкета": "policy/strategy/main",
  "наступна виплата": "plan/payouts/main",
  "дохід по місяцях": "portfolio/all/salary",
  "бекап": "settings/backup/main",
  "пароль": "settings/remote/main",
  "вийти": "settings/remote/main",
})) {
  // Інакше обидва боки вгадали б ту саму сусідню сторінку: так «податок» без
  // якоря вів би на початок «Року», і перевірка мовчала б.
  if (!routeKnown(want)) bad.push(`пошук  «${q}» → ${want}  — такої адреси ніде не названо`);
  const got = find(places, q)[0];
  if (!got || got.href !== routeFor(want)) {
    bad.push(`пошук  «${q}» → ${got ? got.href : "нічого"}  — мало бути ${routeFor(want)}`);
  }
}

// Поповнення приймає не кожен вклад, а форми на сторінці решти немає.
{
  const dep = (id, more) => ({ id, bank: `Банк ${id}`, principal: { amount: "5000.00", currency: "UAH" }, rate_pct: 12, ...more });
  for (const [what, deposits, want] of [
    ["перший не поповнюється", [dep(1), dep(2, { replenishable: true }), dep(3, { replenishable: true })], "#/portfolio/deposit:2/record"],
    ["поповнюваний уже погашено", [dep(1), dep(2, { replenishable: true, matured: true })], routeFor("topup")],
  ]) {
    const got = find(entries({}, { deposits }), "поповнити вклад")[0].href;
    if (got !== want) bad.push(`пошук  «поповнити вклад», ${what} → ${got}  — мало бути ${want}`);
  }
  // Хто набрав саму назву, прийшов подивитись, а не записувати.
  const own = find(entries({}, { deposits: [dep(7)] }), "банк 7")[0].href;
  if (own !== "#/portfolio/deposit:7/state") bad.push(`пошук  назва вкладу → ${own}  — мало бути до його «Стану»`);
  // «Банк» у підписі картки переважив би вклад, у якого це слово в назві.
  const bank = find(entries({}, { deposits: [dep(8, { bank: "КаштанБанк" })] }), "банк")[0].href;
  if (bank !== "#/portfolio/deposit:8/state") bad.push(`пошук  «банк» → ${bank}  — мало бути до вкладу КаштанБанк`);
}

// ---------------------------------------------------------------------

console.log(`посилань у коді ${links.length}`
  + `, статичних адрес ${PATHS.size}, вкладок ${TABS.length}`);

if (bad.length) {
  console.log("\nВЕДЕ НЕ ТУДИ:");
  for (const b of bad) console.log(`  ${b}`);
  console.log("\nАдреса — звичайний рядок, і описка в ній нічого не ламає гучно:");
  console.log("невідомий шлях віддає не помилку, а найближчу правдоподібну");
  console.log("сторінку. Виправ посилання на живу адресу.");
}

process.exit(bad.length ? 1 : 0);
