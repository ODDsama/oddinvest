// Чи каже форма людині те, що справді станеться. Тільки для CI й `make ui`.
//
// Питання перед видаленням, підпис кнопки, вибір у випадайці — теж код, але
// жодна інша перевірка їх не читає: сервер відповідає правильно, а людина
// погоджується не на те. Браузера тут немає, тож замість розмітки — двійники
// рівно з тим, до чого торкається проводка.
//
// Дані вигадані. Файл лежить у корені репозиторію, а не поруч із модулями, з
// тієї ж причини, що й css-tokens-check.mjs: internal/api/web цілком
// вшивається в бінарник директивою `//go:embed web`.

import { inlineEdit } from "./internal/api/web/js/crud.js";
import { dayShift, today } from "./internal/api/web/js/format.js";
import { onSubmit, openEdit } from "./internal/api/web/js/forms.js";
import { setFundOps, fundTable, wireFundOps } from "./internal/api/web/js/fund-ops.js";
import { wireQuotes } from "./internal/api/web/js/quotes.js";
import { fundPricePanelHTML } from "./internal/api/web/js/fund-prices.js";
import { setNPF } from "./internal/api/web/js/npf.js";
import { refSelect } from "./internal/api/web/js/refs.js";
import { httpTransport } from "./internal/api/web/js/transport.js";
import { lotBody, wireLotCash } from "./internal/api/web/js/views/bonds.js";
import { depositFormHTML, depositPrefill, topupFormHTML, wireDeposits } from "./internal/api/web/js/views/deposits.js";
import { goalOpFormHTML, goalsEmptyHTML } from "./internal/api/web/js/views/goals.js";
import { renderCalendar } from "./internal/api/web/js/views/future.js";
import { positionPane, reservePane } from "./internal/api/web/js/views/instrument-view.js";
import { reserveCashBody, reserveDeleteQuestion, wireReserveCash } from "./internal/api/web/js/views/money-cards.js";
import { planExpenses } from "./internal/api/web/js/views/plan-expenses.js";
import { monthKeyOffset, openReceiptMonth, receiptsHTML, wirePlanReceipts } from "./internal/api/web/js/views/plan-receipts.js";
import { record, showRecord } from "./internal/api/web/js/views/portfolio-view.js";
import { positionsTableHTML } from "./internal/api/web/js/views/positions.js";
import { tasksHTML } from "./internal/api/web/js/views/tasks.js";
import { bindBackup, bindCatalog, refs } from "./internal/api/web/js/views/settings-view.js";
import { openAllocate } from "./internal/api/web/js/views/allocate.js";
import { remote } from "./internal/api/web/js/views/remote.js";
import { renderRoute } from "./internal/api/web/js/views/route.js";

const YEAR = new Date().getFullYear();
const uah = (amount) => ({ amount, currency: "UAH" });
const usd = (amount) => ({ amount, currency: "USD" });

const bad = [];
// Між тисячами стоїть нерозривний пробіл.
const same = (what, got, want) => { if (String(got).replace(/\s/g, " ") !== want) bad.push(`${what}: «${got}», чекали «${want}»`); };

// --- двійники ---
// Вікно питання (#confirmPop): запамʼятовує, що спитали й що написано на «так».
const pop = Object.assign(new EventTarget(), {
  open: false,
  parts: { "#confirmPopText": {}, "[data-confirm-yes]": new EventTarget(), "[data-confirm-no]": new EventTarget() },
  querySelector(q) { return this.parts[q]; },
  showModal() { this.open = true; },
  close() { this.open = false; this.dispatchEvent(new Event("close")); },
});
// Модалка правки (#editPop) з формою, яку підставляє перевірка.
const edit = Object.assign(new EventTarget(), {
  querySelector() { return this.box; }, showModal() {}, close() {},
});
const root = { getElementById: (id) => ({ confirmPop: pop, editPop: edit })[id] || null };

class Button extends EventTarget {
  constructor(tag) {
    super();
    this.attrs = Object.fromEntries([...tag.matchAll(/([\w-]+)(?:="([^"]*)")?/g)].map((m) => [m[1], m[2] ?? ""]));
    this.dataset = Object.fromEntries(Object.entries(this.attrs)
      .filter(([k]) => k.startsWith("data-")).map(([k, v]) => [k.slice(5), v]));
  }
  getAttribute(k) { return this.attrs[k]; }
}
/** Сторінка: із розмітки живі лише кнопки, форм на ній немає. */
class Page {
  set innerHTML(html) { this.buttons = [...html.matchAll(/<button\b[^>]*>/g)].map((m) => new Button(m[0])); }
  querySelector() { return null; }
  querySelectorAll(sel) {
    const want = [...sel.matchAll(/\[([\w-]+)(?:="([^"]*)")?\]/g)];
    return want.length ? this.buttons.filter((b) => want.every(([, k, v]) => k in b.attrs && (v === undefined || b.attrs[k] === v))) : [];
  }
  /** Натиснути кнопку й прочитати, що спитали (або що написано на «так»). */
  ask(sel, part = "#confirmPopText", answer = "[data-confirm-no]") {
    const [b] = this.querySelectorAll(sel);
    if (!b) return `немає кнопки ${sel}`;
    b.dispatchEvent(new Event("click"));
    if (!pop.open) return "питання немає";
    const said = pop.parts[part].textContent;
    pop.parts[answer].dispatchEvent(new Event("click"));
    return said;
  }
}
/** Сторінка, де кнопку ще й натискають: памʼятає розмітку й те, чого в неї питали. */
class Live extends Page {
  asked = new Set();
  set innerHTML(html) { super.innerHTML = html; this.html = html; }
  insertAdjacentHTML(_, html) { this.innerHTML = html; }
  querySelectorAll(sel) { this.asked.add(sel); return super.querySelectorAll(sel); }
  querySelector(sel) { return (sel[0] === "#" ? this.buttons.filter((b) => b.attrs.id === sel.slice(1)) : this.querySelectorAll(sel))[0] || null; }
  async press(sel) {
    const b = this.querySelector(sel);
    if (!b) { bad.push(`немає кнопки ${sel}`); return; }
    b.dispatchEvent(new Event("click"));
    await tick();
  }
}
const tick = () => new Promise((r) => { setTimeout(r); });
const ctxOf = (data = {}, more = {}) => ({
  root, summary: {}, brokers: [], brokerList: () => ["nord"], npfAccounts: [], fundCatalog: [],
  soft: async (path, def) => data[path] ?? def, toast() {}, reload() {}, ...more,
});

// --- питання перед видаленням ---
// Рухів одного дня буває кілька, тож питання називає запис так само, як кнопка:
// день словами й сума.
{
  const main = new Page();
  await reservePane(ctxOf({ reserve: [
    { id: 1, date: `${YEAR}-03-05`, amount: uah("1200.00"), place: "сейф" },
    { id: 2, date: `${YEAR}-03-05`, amount: uah("300.00"), place: "сейф" },
  ] }, { pane: "have" }), main);
  same("рух резерву", main.ask('[data-res="reserve"][data-del="2"]'), "Видалити рух резерву від 5 березня, 300,00 ₴?");
}
{
  const main = new Page(), ctx = ctxOf();
  const deposits = [{ id: 3, bank: "nord", principal: uah("5000.00"), balance: uah("5500.00"), rate_pct: 12, replenishable: true,
    open_date: `${YEAR}-01-10`, maturity_date: `${YEAR + 1}-01-10`, payout: "end",
    topups: [{ id: 9, date: `${YEAR}-02-01`, amount: uah("500.00"), from_reserve: "сейф" }] }];
  main.innerHTML = positionsTableHTML(ctx, [], [], [], deposits);
  wireDeposits(ctx, main, deposits);
  same("поповнення вкладу", main.ask('[data-res="topups:3"][data-del="9"]'),
    "Видалити поповнення від 1 лютого, 500,00 ₴? Зняття з резерву зникне теж: гроші повернуться в нього.");
}
{
  const main = new Page(), ctx = ctxOf();
  setFundOps([
    { id: 5, fund: "Фонд А", kind: "buy", date: `${YEAR}-04-09`, qty: 6, amount: uah("69.30"), pair_id: 6 },
    { id: 6, fund: "Фонд Б", kind: "sell", date: `${YEAR}-04-09`, qty: 2, amount: uah("69.30"), pair_id: 5 },
  ]);
  main.innerHTML = fundTable(ctx, "buy") + fundTable(ctx, "sell");
  wireFundOps(ctx, main);
  same("купівля фонду", main.ask('[data-res="funds"][data-del="5"]'), "Видалити купівлю Фонд А від 9 квітня, 69,30 ₴?"
    + " Це конвертація — разом зникне й продаж Фонд Б. Позиція й ціна перерахуються.");
  same("продаж фонду", main.ask('[data-res="funds"][data-del="6"]'), "Видалити продаж Фонд Б від 9 квітня, 69,30 ₴?"
    + " Це конвертація — разом зникне й купівля Фонд А. Позиція й ціна перерахуються.");
}

// Кнопка повторює дію, а не каже «Видалити» там, де знімають лише відмітку.
{
  const yes = (main, sel) => main.ask(sel, "[data-confirm-yes]");
  let main = new Page();
  await reservePane(ctxOf({ "reserve/offers": [{ id: 4, isin: "UA4000000001", broker: "nord" }] }, { pane: "record" }), main);
  same("папір без спреду, «так»", yes(main, '[data-res="reserve-offers"][data-del]'), "Зняти");
  main = new Page();
  const loan = { id: 7, op_id: 1, date: `${YEAR}-03-05`, taken_uah: 100, rate_pct: 5, days: 3, owed_uah: 100, interest_uah: 0 };
  await reservePane(ctxOf({}, { pane: "state", summary: { settings: {}, reserve: { uah: 1000, loans: [loan] } } }), main);
  same("позика резерву, «так»", yes(main, '[data-res="reserve-loans"][data-del]'), "Зняти");
  main = new Page();
  main.innerHTML = '<button data-delrec="1">✕</button><button data-delrec="2">✕</button><button data-qdel="1">✕</button>';
  const toasts = [];
  wirePlanReceipts(ctxOf({}, { api: async () => null, toast: (t) => toasts.push(t) }), main, { receipts: [
    { id: 1, flow_id: 4, name: "Зарплата", amount: uah("9000.00") }, { id: 2, flow_id: 0, name: "Премія", amount: uah("3000.00") }] });
  wireQuotes(ctxOf(), main);
  same("відмітка надходження, «так»", yes(main, '[data-delrec="1"]'), "Зняти");
  same("ручна ціна, «так»", yes(main, "[data-qdel]"), "Прибрати");
  // Позапланове — окремий запис: разом із відміткою зникають і назва, і сума.
  same("позапланове надходження", main.ask('[data-delrec="2"]'), "Видалити «Премія», 3 000,00 ₴?");
  await tick();
  same("позапланове надходження, «так»", main.ask('[data-delrec="2"]', "[data-confirm-yes]", "[data-confirm-yes]"), "Видалити");
  await tick();
  same("позапланове надходження, тост", toasts.splice(0).join(), "Надходження видалено");

  main = new Page();
  await planExpenses(ctxOf({ "plan/expenses": [{ id: 8, name: "Шини", amount: uah("5000.00"), due_date: `${YEAR}-03-05`, paid_from: "plan" }] },
    { api: async () => null, toast: (t) => toasts.push(t) }), main);
  same("планова витрата, «так»", main.ask('[data-res="plan-expenses"][data-del]', "[data-confirm-yes]", "[data-confirm-yes]"), "Видалити");
  await tick();
  same("планова витрата, тост", toasts.join(), "Планову витрату видалено");
  const wired = [];
  await planExpenses(ctxOf(), { querySelector: () => null, querySelectorAll: (q) => { wired.push(q); return []; } });
  if (!wired.includes("[data-fold]")) bad.push("планові витрати: розкриття не памʼятають, що їх відкрили");
}

// --- місяць «Що заходить» ---
// Після запису — той, на якому стояли, а сторінка, відкрита заново, — поточний:
// у січні вона лишалась на грудні, і надходження лягало в минулий рік.
{
  const open = (anchor, painted) => {
    openReceiptMonth(anchor, { querySelector: () => (painted ? {} : null) });
    return (receiptsHTML({ receipts: [{}] }).match(/id="otherReceiptForm"[^>]*data-month="([^"]*)"|data-month="([^"]*)"[^>]*id="otherReceiptForm"/) || []).slice(1).join("");
  };
  const now = monthKeyOffset(0), past = monthKeyOffset(-1);
  same("надходження, відкрито", open("", false), now);
  same("надходження, з задачі про минулий місяць", open(past, false), past);
  same("надходження, після запису", open("", true), past);
  same("надходження, відкрито заново", open("", false), now);
}

// --- «Отримано» ---
// Позначка рухає гроші, тож кнопка стоїть рівно там, де виплата могла прийти, і
// називає серверу ту саму виплату. Далі — розкладка саме цих грошей.
const paid = (GET, more = {}) => {
  const log = { sent: [], asked: [], got: [], toasts: [], ...more };
  log.ctx = ctxOf({}, { toast: (t) => log.toasts.push(t),
    api: async (m, path, body) => {
      if (m === "GET") { log.got.push(path); return GET; }
      log.sent.push(`${body.isin} ${body.pay_date} ${body.status}`);
      return null;
    },
    store: { ask: async (_, q) => { log.asked.push(`${q.amount} ${q.currency} ${q.source}, тіло ${q.principal || 0}`); throw new Error("далі не йдемо"); } } });
  log.take = () => [log.sent.splice(0).join("; ") || "нічого", log.asked.splice(0).join("; ") || "без вікна"].join(" → ");
  return log;
};
{
  const now = today(), day = (n) => dayShift(now, n);
  const row = (isin, n, more) => ({ isin, date: day(n), type: 1, amount: uah("10.00"), ...more });
  const cal = paid([row("давня", -40), row("учора", -1), row("сьогодні", 0, { type: 2, amount: usd("10.00"), principal: usd("9.00") }), row("за 7 днів", 7), row("за 8 днів", 8),
    row("fund:Фонд А", 0, { label: "Фонд А" }), row("deposit:3", 2, { label: "Банк А" }), row("у резерв", 1, { kept_in: "reserve" }), row("відмічена", 5, { status: "received" }), row("далека", 400)]);
  const main = new Live();
  await renderCalendar(cal.ctx, main);
  const names = (st) => main.querySelectorAll(`[data-st="${st}"]`).map((b) => b.dataset.isin).join(", ");
  same("календар, «Отримано»", names("received"), "давня, учора, сьогодні, у резерв, deposit:3, за 7 днів");
  same("календар, «Скасувати»", names("none"), "відмічена");
  same("календар, звідки дивиться", cal.got.join(), `calendar?from=${day(-90)}`);
  if (!main.html.includes("Усі 2 прийшли")) bad.push("календар: двох виплат без відмітки разом не відмітити");
  // Назвою, а не внутрішнім ключем, і купона у вкладу чи фонду не буває.
  const text = main.html.replace(/<[^>]*>/g, " ").replace(/\s+/g, " ");
  for (const want of ["Фонд А дивіденд оцінка", "Банк А відсотки", "сьогодні погашення", "отримано Скасувати"]) {
    if (!text.includes(want)) bad.push(`календар: немає «${want}»`);
  }
  if (!main.asked.has("[data-fold]")) bad.push("календар: «Ще N виплат» не памʼятає, що його відкрили");
  for (const [sel, want] of [
    ["[data-missed]", `давня ${day(-40)} received; учора ${day(-1)} received → без вікна`],
    // Двомісячної давнини гроші вже розкладено, а резервні в розкладку не йдуть зовсім.
    ['[data-isin="давня"]', `давня ${day(-40)} received → без вікна`],
    ['[data-isin="у резерв"]', `у резерв ${day(1)} received → без вікна`],
    ['[data-isin="сьогодні"]', `сьогодні ${day(0)} received → 10.00 USD portfolio, тіло 9.00`],
    ['[data-isin="відмічена"]', `відмічена ${day(5)} none → без вікна`],
  ]) { await main.press(sel); same(`календар, ${sel}`, cal.take(), want); }
  if (!cal.toasts.includes("Позначено отриманим: гроші лишились у резерві")) bad.push("календар: не каже, що гроші лишились у резерві");
}
{
  // Ноги двох місяців: номер кнопки — наскрізний, бо за ним шукають ногу в цілому
  // році, і номер усередині квітня відмітив би березневу виплату.
  const leg = (date, more) => ({ date, broker: "nord", currency: "UAH", label: "купон", amount: uah("10.00"), amount_uah: 10, inflow_uah: 10, lines: [], ...more });
  const route = paid({ from: "2026-03-28", to: "2027-03-28", totals: ["2026-03", "2026-04"].map((month) => ({ month, inflow_uah: 20, parts: [{ key: "bonds", uah: 20 }] })),
    legs: [leg("2026-03-28", { ref: "UA1" }), leg("2026-03-30", { ref: "UA2" }), leg("2026-04-02", { ref: "UA3", amount: uah("30.00"), payout: { amount: uah("20.00"), principal: uah("5.00") } }),
      leg("2026-04-20", { broker: "—", label: "Зарплата", basis: "plan", lines: [{ kind: "bond", label: "UA9", total_uah: 10 }] })] });
  const main = new Live();
  await renderRoute(route.ctx, main);
  same("маршрут, кнопки", main.buttons.map((b) => Object.keys(b.dataset).filter((k) => k !== "info").map((k) => `${k} ${b.dataset[k]}`).join()).filter(Boolean).join(", "),
    "arrived 0, arrived 1, arrived 2, pick 3");
  const april = main.html.split('data-fold="route-2026-04')[1] || "";
  const id = (april.match(/data-arrived="(\d+)"/) || [])[1];
  await main.press(`[data-arrived="${id}"]`);
  // Нога тут більша за виплату: у ній ще й решта попередньої, вже розкладена.
  same("маршрут, перша квітнева виплата", route.take(), "UA3 2026-04-02 received → 20.00 UAH portfolio, тіло 5.00");
  if (!main.asked.has("[data-fold]")) bad.push("маршрут: місяць не памʼятає, що його відкрили");
  // «Інший папір»: сервер читає перше слово як ISIN, решту — як ногу.
  const form = Object.assign(new EventTarget(), { elements: { isin: {} }, querySelector: () => null, querySelectorAll: () => [] });
  Object.assign(edit, { box: { querySelector: (sel) => (sel === "#editForm" ? form : new EventTarget()) } });
  for (const [isin, want] of [["ua4000000009 ", "route?pick=UA4000000009|2026-04-20|—|UAH|Зарплата"], ["", "route"]]) {
    form.elements.isin.value = isin;
    await main.press("[data-pick]");
    form.dispatchEvent(new Event("submit"));
    await tick();
    await renderRoute(route.ctx, main);
    same(`маршрут, «Інший папір» ${isin || "порожньо"}`, decodeURIComponent(route.got.at(-1)), want);
  }
}

// --- кнопки службових сторінок ---
// Обидві переїхали сюди з шапки, і на телефоні іншого «Вийти» й «Оновити» немає.
{
  const sent = [], main = new Live();
  await refs(ctxOf({}, { api: async (m, path) => { sent.push(`${m} ${path}`); } }), main);
  await main.press("#btnNBU");
  same("«Оновити довідник і курс»", sent.splice(0).join(), "POST refresh");
  globalThis.window = { location: { reload() { sent.push("перезавантаження"); } } };
  await remote(ctxOf({ auth: { enabled: true } }, { store: { raw: async (path, { method }) => { sent.push(`${method} ${path}`); } } }), main);
  await main.press("#btnLogout");
  same("«Вийти»", sent.join(), "POST logout,перезавантаження");
}

// --- правка просто в рядку ---
// Кнопки «Зберегти» там немає, тож число, що лишилось у полі, читається як
// записане.
class Field extends EventTarget {
  constructor(field, value) { super(); Object.assign(this, { value, dataset: { field }, validity: {} }); }
  /** Набрати й натиснути Enter: браузер на blur дає спершу change. */
  async enter(value) {
    this.value = value;
    this.blur = () => { for (const e of ["change", "blur"]) this.dispatchEvent(new Event(e)); };
    this.dispatchEvent(Object.assign(new Event("keydown"), { key: "Enter" }));
    await tick();
  }
}
const rowOf = (...fields) => ({ dataset: { cat: "1" }, querySelectorAll: (sel) => (sel.startsWith("[data-catdel") ? [] : fields),
  querySelector: () => fields[0] });
{
  const price = new Field("price", "1000.00"), qty = new Field("qty", "1"), sent = [], toasts = [];
  let reply = { confirm: true };
  const ctx = ctxOf({}, { toast: (t) => toasts.push(t), api: async (method, path, body) => {
    sent.push(body.price);
    if (reply) throw Object.assign(new Error("Ціна 100 ₴ далека від номіналу"), reply);
  } });
  inlineEdit(ctx, { querySelectorAll: () => [rowOf(price, qty)] }, { rows: "r", fields: "f", path: () => "sales/1" });
  await price.enter("100");
  pop.parts["[data-confirm-no]"].dispatchEvent(new Event("click"));
  await tick();
  same("рядок після «Скасувати»", price.value, "1000.00");
  await qty.enter("1");
  same("після «Скасувати» сусіднє поле шле", sent.join(), "100");
  // А відмова (400) введене лишає: виправляють саме його.
  reply = { status: 400 };
  await price.enter("90");
  same("рядок після відмови", `${price.value}, запитів ${sent.length}, тостів ${toasts.length}`, "90, запитів 2, тостів 1");
}
{
  const name = new Field("name", "nord"), sent = [], toasts = [];
  bindCatalog(ctxOf({}, { api: async (m, path) => sent.push(path), toast: (t, ok) => toasts.push(`${ok}: ${t}`) }),
    { querySelectorAll: () => [rowOf(name)] }, "brokers");
  await name.enter(" ");
  same("стерта назва: запити", sent.join(), "");
  same("стерта назва: тост", toasts[0], "false: Не збережено: назва не може бути порожньою");
}

// --- фокус після «Скасувати» ---
// На вимкнену кнопку браузер його не вертає: він лишається на кнопці вікна, якої
// вже не видно. А в поле, з якого відправили Enter-ом, — вертає сам.
{
  let focus = null;
  const button = () => Object.assign(new EventTarget(), { disabled: false, focus() { if (!this.disabled) focus = this; } });
  const field = {};
  const formOf = (btn) => Object.assign(new EventTarget(), {
    querySelector: (sel) => (sel.includes("submit") ? btn : null), closest: () => null, appendChild() {},
    getRootNode: () => ({ get activeElement() { return focus; } }), contains: (el) => el === btn || el === field });
  const ctx = ctxOf({}, { api: async () => { throw Object.assign(new Error("Перевір ціну"), { confirm: true }); } });
  const refuse = async (form, from) => {
    focus = from;
    form.dispatchEvent(new Event("submit"));
    await tick();
    focus = from === field ? field : pop.parts["[data-confirm-no]"];
    pop.parts["[data-confirm-no]"].dispatchEvent(new Event("click"));
    await tick();
  };
  const add = button();
  const form = formOf(add);
  onSubmit(ctx, form, () => ({ path: "lots", body: {} }));
  await refuse(form, add);
  if (focus !== add) bad.push("форма: після «Скасувати» фокуса немає на кнопці");
  await refuse(form, field);
  if (focus !== field) bad.push("форма: після «Скасувати» фокус забрано з поля");

  const save = button(), editForm = formOf(save);
  Object.assign(edit, { box: { querySelector: (sel) => (sel === "#editForm" ? editForm : new EventTarget()) } });
  openEdit(ctx, { title: "Лот", fields: "" }, () => ({ path: "lots/1", body: {} }));
  await refuse(editForm, save);
  if (focus !== save) bad.push("модалка: після «Скасувати» фокуса немає на кнопці");
}

// --- назва в заголовку вікна ---
// «Розкласти: …» називає банк чи джерело так, як їх назвала людина: розмітка в назві
// лишається текстом.
{
  const form = Object.assign(new EventTarget(), { elements: {}, querySelector: () => null });
  const box = { querySelector: (sel) => (sel === "#editForm" ? form : new EventTarget()) };
  Object.assign(edit, { box });
  openAllocate(ctxOf({}, { store: { ask: async () => ({ amount: uah("5.00"), amount_uah: 5 }) } }), { amount: "5", title: 'Банк <b>"А"' });
  await tick();
  if (!String(box.innerHTML).includes("Розкласти: Банк &lt;b&gt;&quot;А&quot;")) bad.push(`вікно «Розкласти»: назва стала розміткою — ${String(box.innerHTML).slice(0, 80)}`);
}

// --- посилання на наявне ---
// Джерело цін і довідник пишуть ту саму назву різним регістром; двох брокерів із
// цього не виходить. А двоє тезок, які вже є в довіднику, — різні рядки.
{
  const ctx = ctxOf({}, { brokerList: () => ["Альфа", "альфа", "inzhur"] });
  const list = (value) => [...refSelect(ctx, { name: "channel", ref: "broker", value })
    .matchAll(/<option value="([^"]*)"( selected)?/g)].map((m) => m[1] + (m[2] ? "*" : "")).join(" ");
  for (const [value, want] of [["Inzhur", " Альфа альфа inzhur* __new__"], ["альфа", " Альфа альфа* inzhur __new__"],
    ["Старий", " Старий* Альфа альфа inzhur __new__"], ["", " Альфа альфа inzhur __new__"]]) {
    same(`брокер «${value}» у списку`, list(value), want);
  }
}

// --- немає звʼязку ---
// Речення, а не «Failed to fetch», і після запису — без поради просто повторити:
// він міг і лягти.
{
  const t = httpTransport();
  const said = (p) => p.then(() => "вдалось", (err) => err.message);
  const reads = "Немає звʼязку із застосунком";
  const writes = "Звʼязок обірвався, і невідомо, чи дійшло до застосунку. Онови сторінку й перевір, перш ніж повторити";
  const calls = { get: ["summary"], ask: ["allocate", {}], post: ["lots", {}], put: ["lots/1", {}], del: ["lots/1"] };
  for (const [when, reply] of [
    ["немає мережі", () => Promise.reject(new TypeError("Failed to fetch"))],
    ["обрив посеред відповіді", async () => ({ ok: true, status: 200, headers: new Headers({ "content-type": "application/json" }),
      json: () => Promise.reject(new TypeError("network error")) })],
  ]) {
    globalThis.fetch = reply;
    for (const [m, args] of Object.entries(calls)) {
      same(`${when}, ${m}`, await said(t[m](...args)), m === "get" || m === "ask" ? reads : writes);
    }
  }
  globalThis.fetch = () => Promise.reject(new TypeError("Failed to fetch"));
  same("файл копії без мережі", await said(t.raw("backup")), reads);
  same("виписка без мережі", await said(t.raw("import", { method: "POST" })), writes);
}
for (const text of ["{не json", "null", "[]", "5", '{"lots":[]}']) {
  const input = new EventTarget(), msg = { textContent: "" }, page = { "#importFile": input, "#restoreMsg": msg };
  bindBackup(ctxOf(), { querySelector: (sel) => page[sel] || null });
  input.files = [{ text: async () => text }];
  input.dispatchEvent(new Event("change"));
  await tick();
  same(`відновлення з «${text}»`, msg.textContent, "Помилка: це не файл резервної копії");
  if (pop.open) { bad.push(`відновлення з «${text}»: питає, чи замінити всі дані`); pop.close(); }
}

// --- «Гроші» ---
// Погашене запис резерву чи цілі бере першим сам, і назвати його «нові» означало б
// сховати, що резерв не побільшає. Готівка журналу такою не є: її беруть лише
// вибором.
globalThis.document = { createElement: () => ({}) };
/** Випадайка: розмітку розбирає сама, як браузер. */
class Select {
  parentElement = {};
  set innerHTML(html) {
    this.options = [...html.matchAll(/<option value="([^"]*)">([^<]*)</g)]
      .map((m) => ({ value: m[1].replace(/&quot;/g, '"'), text: m[2] }));
    this.selectedIndex = 0;
  }
  get value() { return this.options[this.selectedIndex].value; }
  set value(v) { this.selectedIndex = this.options.findIndex((o) => o.value === v); }
  get text() { return this.parentElement.hidden ? "поля немає" : this.options[this.selectedIndex].text; }
}
{
  const repaid = (amount) => [{ bank: "Банк А", currency: "UAH", amount, since: `${YEAR}-03-10` }];
  const ctx = ctxOf({}, { brokers: [{ id: 2, name: "банк а" }, { id: 1, name: "Банк А" }], summary: {
    reserve: { repaid: repaid(1234), holdings: [{ bank: "Банк А", currency: "UAH", amount: 2000 },
      { bank: "Банк Б", currency: "UAH", amount: 500 }, { place: "готівка", currency: "USD", amount: 700 }] },
    goals: [{ id: 7, repaid: repaid(300) }],
  } });
  const sel = new Select(), fields = { from_reserve: sel };
  sel.innerHTML = '<option value="">нові</option>';
  for (const name of ["currency", "channel", "rate", "is_reserve", "buy_date"]) fields[name] = { value: "", checked: false };
  let hint;
  const form = Object.assign(new EventTarget(), fields, { elements: fields, after(el) { hint = el; } });
  /** Змінити поля й прочитати, що стоїть у «Гроші». */
  const now = (values) => {
    for (const [k, v] of Object.entries(values)) Object.assign(fields[k], typeof v === "boolean" ? { checked: v } : { value: v });
    form.dispatchEvent(new Event("input"));
    return sel.text;
  };
  const pick = (part) => {
    sel.value = sel.options.find((o) => o.text.includes(part)).value;
    const e = new Event("input");
    Object.defineProperty(e, "target", { value: sel });
    form.dispatchEvent(e);
  };
  wireLotCash(ctx, form);
  same("гроші, валюти ще немає", sel.text, "поля немає");
  same("гроші, лот портфеля", now({ currency: "UAH", channel: "Банк А" }), "нові");
  same("гроші, підказка лота портфеля", hint.textContent, "");
  same("гроші, лот резерву", now({ is_reserve: true }), "спершу 1 234,00 ₴ погашеного тут, решта нові");
  if (!hint.textContent.includes("спершу поповни резерв") || hint.hidden) bad.push("гроші: як записати справді нові, не сказано");
  // Запис, датований раніше за погашення, його не бере.
  same("гроші, лот до погашення", now({ buy_date: `${YEAR}-03-09` }), "нові, крім погашеного, що вже лежало тут того дня");
  same("гроші, підказка до погашення", hint.textContent,
    "Усе погашене лежить тут лише з 10 березня, а запис датовано раніше: пізніших грошей він не візьме.");
  same("гроші, лот у день погашення", now({ buy_date: `${YEAR}-03-10` }), "спершу 1 234,00 ₴ погашеного тут, решта нові");
  same("гроші, лот резерву деінде", now({ channel: "Банк Б" }), "нові");
  if (!hint.hidden) bad.push("гроші: підказка про погашене стоїть там, де його немає");
  now({ channel: "Банк А" });
  pick("Банк А");
  same("гроші, вибраний резерв", sel.text, "з резерву: Банк А · 2 000,00 ₴");
  if (!hint.hidden) bad.push("гроші: резерв уже вибрано, а підказка ще радить його вибрати");

  // З курсом брокера платять гривнею: місця у валюті зникають, а вибір — ні.
  now({ currency: "USD", is_reserve: false });
  pick("готівка");
  same("гроші, курс брокера", now({ rate: "44" }), "поля немає");
  if (!hint.textContent.includes("окремим рухом") || hint.hidden) bad.push("гроші: про курс брокера не сказано");
  same("гроші, курс стерто", now({ rate: "" }), "з резерву: готівка · 700,00 $");
  // Погашену валюту запис візьме й тоді, коли платять гривнею.
  ctx.summary.reserve.repaid.push({ bank: "Банк А", currency: "USD", amount: 300, since: `${YEAR}-03-10` });
  now({ rate: "44", is_reserve: true });
  if (!hint.textContent.includes("поповни резерв у цій установі на стільки, скільки запис узяв")) {
    bad.push("гроші: курс брокера разом із погашеним у валюті — як його повернути, не сказано");
  }
  now({ rate: "", is_reserve: false });
  same("гроші, місце в запиті", JSON.stringify(reserveCashBody(form)), '{"place":"готівка"}');

  // Вклад цілі бере погашене своєї цілі, а не резерву.
  const to = (goal, bank = "Банк А") => {
    sel.innerHTML = '<option value="">нові</option>';
    wireReserveCash(ctx, form, () => ({ cur: "UAH", bank, to: goal }));
    return sel.text;
  };
  same("гроші, вклад цілі", to("7"), "спершу 300,00 ₴ погашеного тут, решта нові");
  same("гроші, вклад іншої цілі", to("8"), "нові");
  // Установу шукаємо, як сервер: тезка — інша, а третє написання веде до першої.
  same("гроші, тезка установи", to("7", "банк а"), "нові");
  same("гроші, установа інакшим регістром", to("7", "БАНК А"), "спершу 300,00 ₴ погашеного тут, решта нові");
}
{
  // Поля форми вкладу: куди йде запис, каже вона сама.
  const ctx = ctxOf({}, { summary: { goals: [{ id: 7, repaid: [{ bank: "Банк А", currency: "UAH", amount: 300, since: `${YEAR}-03-10` }] }] } });
  const formOf = (values) => {
    const sel = new Select();
    sel.innerHTML = '<option value="">нові</option>';
    const fields = { from_reserve: sel, ...values };
    return Object.assign(new EventTarget(), fields, { elements: fields, sel, after(el) { this.hint = el; }, querySelector: () => null });
  };
  const add = formOf({ currency: { value: "UAH" }, bank: { value: "Банк А" }, is_reserve: { checked: false }, goal_id: { value: "7" }, open_date: { value: "" },
    maturity_date: { value: "" } });
  const topup = formOf({ date: { value: "" } }), late = formOf({ date: { value: "" } });
  const page = { "#termDepForm": add, '[data-topup-form="3"]': topup, '[data-topup-form="4"]': late };
  const deposits = [{ id: 3, bank: "Банк А", goal_id: 7, principal: uah("5000.00") },
    { id: 4, bank: "Банк В", is_reserve: true, principal: uah("5000.00"), maturity_date: `${YEAR - 1}-06-01` }];
  wireDeposits(ctx, { querySelector: (sel) => page[sel] || null, querySelectorAll: () => [] }, deposits);
  for (const [what, form] of [["новий вклад цілі", add], ["поповнення вкладу цілі", topup]]) {
    same(`гроші, ${what}`, form.sel.text, "спершу 300,00 ₴ погашеного тут, решта нові");
    (form.open_date || form.date).value = `${YEAR}-03-09`;
    form.dispatchEvent(new Event("input"));
    same(`гроші, ${what} до погашення`, form.sel.text, "нові, крім погашеного, що вже лежало тут того дня");
    if (form.hint.textContent.includes("додай потім")) bad.push(`гроші, ${what} до погашення: радить повернути те, чого запис не взяв`);
  }
  // Готівки в резерві зараз немає, а забутий вклад її брав і вже повернув.
  same("гроші, забуте поповнення вкладу резерву", late.sel.options.map((o) => o.text).join(" | "), "нові | з резерву: Банк В · вклад їх уже повернув");
  const forgotten = (when, reserve = true) => {
    Object.assign(add.is_reserve, { checked: reserve });
    Object.assign(add.maturity_date, { value: when });
    Object.assign(add.bank, { value: "Банк В" });
    add.dispatchEvent(new Event("input"));
    return add.sel.options.map((o) => o.text).join(" | ");
  };
  same("гроші, забутий вклад резерву", forgotten(`${YEAR - 1}-06-01`), "нові | з резерву: Банк В · вклад їх уже повернув");
  if (!add.hint.textContent.startsWith("Вклад уже погашено") || add.hint.hidden) bad.push("гроші, забутий вклад: не каже, що інакше гроші порахуються новими");
  same("гроші, забутий вклад, місце в запиті", add.sel.options[1].value, '{"bank":"Банк В"}');
  same("гроші, живий вклад резерву", forgotten(`${YEAR + 1}-06-01`), "нові");
  same("гроші, забутий вклад портфеля", forgotten(`${YEAR - 1}-06-01`, false), "нові");
  if (!add.hint.hidden) bad.push("гроші, забутий вклад портфеля: підказка про резерв зайва");
}
{
  // Форму відкрили з погашеного резерву й змінили саму установу: гроші ті самі.
  const ctx = ctxOf({}, { summary: { reserve: { repaid: [{ bank: "Банк А", currency: "UAH", amount: 1234, since: `${YEAR}-03-10` }],
    holdings: [{ bank: "Банк А", place: "сейф", currency: "UAH", amount: 5000 }, { bank: "Банк А", currency: "UAH", amount: 1234 }] } } });
  const sel = new Select(), at = { cur: "UAH", bank: "Банк А", to: "reserve" };
  sel.innerHTML = '<option value="">нові</option>';
  const form = Object.assign(new EventTarget(), { elements: { from_reserve: sel }, after() {} });
  const now = (values) => { Object.assign(at, values); form.dispatchEvent(new Event("input")); return sel.text; };
  wireReserveCash(ctx, form, () => at);
  same("гроші, форма з погашеного", sel.text, "спершу 1 234,00 ₴ погашеного тут, решта нові");
  same("гроші, форма з погашеного, інша установа", now({ bank: "Банк Б" }), "з резерву: Банк А · 1 234,00 ₴");
  same("гроші, форма з погашеного, установу повернули", now({ bank: "Банк А" }), "спершу 1 234,00 ₴ погашеного тут, решта нові");
  same("гроші, форма з погашеного, вклад уже не резерву", now({ bank: "Банк Б", to: "" }), "нові");
  now({ to: "reserve" });
  sel.value = "";
  form.dispatchEvent(Object.defineProperty(new Event("input"), "target", { value: sel }));
  same("гроші, форма з погашеного, а вибрано нові", now({ bank: "Банк В" }), "нові");
}
if (!reserveDeleteQuestion({ spent_on: "на вклад" }, "").includes("спершу візьме гроші погашеного")) {
  bad.push("зняття: питання обіцяє «нові гроші» й запису резерву, який спершу візьме погашене");
}

// --- курс брокера ---
// Для гривні й «авто» поле сховане: вписане в ньому раніше не мусить їхати в запит.
for (const [cur, want] of [["USD", "44.5"], ["", ""], ["UAH", ""]]) {
  const elements = { rate: { value: "44.5" }, currency: { value: cur } };
  const form = new Proxy({ elements }, { get: (t, k) => t[k] || elements[k] || { value: "" } });
  same(`курс лота, валюта «${cur}»`, lotBody(form).rate, want);
}

// --- сторінка вкладу ---
// «Записати» — про цей вклад: поповнити, розірвати, і лише тоді новий. «Що маю»
// показує записане, другої пари тих самих форм там немає.
{
  const deposits = [{ id: 3, bank: "nord", principal: uah("5000.00"), balance: uah("5000.00"), rate_pct: 12,
    replenishable: true, open_date: `${YEAR}-01-10`, maturity_date: `${YEAR + 1}-01-10`, payout: "end" }];
  const open = async (pane) => {
    const main = { querySelector: () => null, querySelectorAll: () => [] };
    await positionPane(ctxOf({}, { item: "deposit:3", key: "3", pane, positions: { positions: [], lots: [], sales: [], deposits } }), main);
    if (pane === "record" && !main.innerHTML.split('id="termDepForm"')[1].includes('value="5000.00"')) {
      bad.push("вклад, «Записати»: форма нового не знає, чиї це гроші");
    }
    return ['data-topup-form="3"', 'data-close-form="3"', 'id="termDepForm"'].map((f) => main.innerHTML.indexOf(f));
  };
  const [topup, close, fresh] = await open("record");
  if (topup < 0 || close < topup || fresh < close) bad.push(`вклад, «Записати»: поповнити ${topup}, розірвати ${close}, новий ${fresh}`);
  same("вклад, форми у «Що маю»", (await open("have")).join(), "-1,-1,-1");
}

// --- поповнення ---
// Тіло вкладу — підказка, а не сума: зайве натискання подвоювало б вклад. Вписана
// вона лише тоді, коли задача каже, скільки доходу чекає саме на нього.
{
  const d = { id: 3, principal: uah("12000.00") };
  const amount = (tasks, dep = d) => (topupFormHTML(ctxOf({}, { summary: { tasks } }), dep).match(/<input[^>]*name="amount"[^>]*>/) || [""])[0];
  const waits = [{ action: "top-up-deposit", ref: "deposit:3", amount_uah: 14820.5 }];
  for (const [what, html, want] of [["задачі немає", amount([]), ""], ["із задачі", amount(waits), "14820.50"],
    ["задача про інший вклад", amount(waits, { ...d, id: 4 }), ""],
    ["інша задача про цей", amount([{ ...waits[0], action: "review-deposit" }]), ""],
    ["вклад у доларах", amount(waits, { ...d, principal: { amount: "500.00", currency: "USD" } }), ""]]) {
    same(`поповнення, ${what}`, (html.match(/ value="([^"]*)"/) || ["", ""])[1], want);
    if (!html.includes(`placeholder="${what.includes("доларах") ? "500.00" : "12000.00"}"`)) bad.push(`поповнення, ${what}: тіла в підказці немає`);
  }
}

// --- задача → форма ---
// Кнопка веде туди, де справді роблять те, що радить задача, і до того самого
// запису, про який мова.
{
  const href = (action, ref) => (tasksHTML(ctxOf(), [{ id: "t", sev: "now", title: "", why: "", action, ref }])
    .match(/href="([^"]*)"/) || [])[1];
  for (const [action, ref, want] of [
    ["open-deposit", "", "#/portfolio/all/record/deposit"],
    ["open-deposit", "deposit:12", "#/portfolio/all/record/deposit:12"],
    ["open-deposit", "reserve:UAH:Банк А", "#/portfolio/all/record/deposit:reserve:UAH:Банк А"],
    ["open-deposit", "reserve", "#/portfolio/all/record/deposit:reserve"],
    ["mark-fund-price", "fund:Фонд А", "#/portfolio/fund:Фонд А/record/price"],
    ["top-up-deposit", "deposit:12", "#/portfolio/deposit:12/record"],
  ]) same(`задача ${action} ${ref}`, decodeURIComponent(href(action, ref)), want);
}

// Сторінка фонду — про цей фонд: задача сусіда з кнопкою вела звідси на його
// сторінку. Без ref — про вид загалом, і вона тут своя.
{
  const main = { querySelector: () => null, querySelectorAll: () => [] };
  const task = (title, ref) => ({ id: title, kind: "fund", sev: "now", title, why: "", action: "mark-fund-price", ref });
  await positionPane(ctxOf({}, { item: "fund:Фонд А", key: "Фонд А", pane: "state", positions: {}, summary: {
    funds: [{ fund: "Фонд А", qty: 5 }, { fund: "Фонд Б", qty: 5 }],
    tasks: [task("ціна А", "fund:Фонд А"), task("ціна Б", "fund:Фонд Б"), task("про фонди загалом"), { ...task("вклад"), kind: "deposit" }] } }), main);
  same("задачі на сторінці фонду", [...main.innerHTML.matchAll(/<div class="task-t"><b>([^<]*)/g)].map((m) => m[1]).join(", "), "ціна А, про фонди загалом");
}

// «i» на «Що маю» відкриває довідку свого виду: у НПФ і вкладу загальна «Позиції»
// мовчить про головне.
for (const [item, want] of [["fund:Фонд А", "positions"], ["npf:Зоря", "npf"], ["deposit:3", "deposit"]]) {
  const main = { querySelector: () => null, querySelectorAll: () => [] };
  await positionPane(ctxOf({}, { item, key: item.split(":")[1], pane: "have",
    positions: { positions: [], lots: [], sales: [], deposits: [{ id: 3, bank: "Банк А", principal: uah("5000.00"), rate_pct: 12, open_date: "2026-01-01", maturity_date: "2027-01-01" }] },
    summary: { funds: [{ fund: "Фонд А", qty: 5 }], npf: [{ name: "Зоря", currency: "UAH" }] } }), main);
  same(`довідка на «Що маю», ${item}`, (main.innerHTML.match(/<h2[^>]*>[^<]*<button class="info" data-info="([^"]*)"/) || [])[1], want);
}

// --- порожньо ---
// Кнопка порожньої сторінки каже, що саме записати, тож і форма за нею — та сама, а
// не остання вибрана.
for (const [kind, label] of [["bond", "Записати покупку"], ["fund", "Записати операцію"], ["deposit", "Відкрити вклад"], ["goal", "Завести ціль"]]) {
  const main = { querySelector: () => null, querySelectorAll: () => [] };
  if (kind === "goal") main.innerHTML = goalsEmptyHTML();
  else await positionPane(ctxOf({}, { item: `${kind}:1`, key: "1", pane: "have", positions: { positions: [], lots: [], sales: [], deposits: [] } }), main);
  same(`порожньо, «${label}»`, (main.innerHTML.match(new RegExp(`href="([^"]*)"[^>]*>${label}`)) || [])[1], `#/portfolio/all/record/${kind}`);
}

// --- пенсійний рахунок ---
// Рахунків буває два, і на сторінці кожного — лише його форма: внесок, записаний у
// форму сусіда, ліг би не туди.
{
  const npf = [{ name: "НПФ А", currency: "UAH" }, { name: "НПФ Б", currency: "UAH" }];
  setNPF({ accounts: npf.map((n, i) => ({ id: i + 1, name: n.name })) });
  const main = { querySelector: () => null, querySelectorAll: () => [] };
  await positionPane(ctxOf({}, { item: "npf:НПФ Б", key: "НПФ Б", pane: "record", positions: {}, summary: { npf } }), main);
  same("НПФ, чиї форми внеску на сторінці", [...main.innerHTML.matchAll(/data-npfop-form="(\d+)"/g)].map((m) => m[1]).join(), "2");
}

// --- ціна сертифіката ---
// Форма — на сторінці фонду, хоч би хто вів його журнал: виписка приносить ціну
// лише в день купівлі. І не в згорнутому: задача кличе саме до неї.
for (const [who, entry] of [["виписка", "statement"], ["руки", ""]]) {
  const wired = [];
  const main = { querySelector: () => null, querySelectorAll: (q) => { wired.push(q); return []; } };
  setFundOps([{ id: 1, fund: "Фонд А", kind: "buy", date: `${YEAR}-01-05`, qty: 5, amount: uah("50.00"), broker: "Брокер А" }]);
  await positionPane(ctxOf({ "fund-prices": [{ id: 9, fund_id: 4, date: `${YEAR}-02-05`, price: 11 }] }, { item: "fund:Фонд А", key: "Фонд А", pane: "record", positions: {},
    brokers: [{ id: 1, name: "Брокер А", entry }], fundCatalog: [{ id: 4, name: "Фонд А", currency: "UAH" }],
    summary: { funds: [{ fund: "Фонд А", qty: 5, last_price: 10, last_price_date: `${YEAR}-01-05` }] } }), main);
  const [seen] = main.innerHTML.split("<details");
  if (!seen.includes('data-fundprice-form="4"')) bad.push(`фонд, журнал веде ${who}: форми ціни на «Записати» немає`);
  if (seen.includes('id="fundOpForm"') === (entry === "statement")) bad.push(`фонд, журнал веде ${who}: форма операції не та`);
  if (!main.innerHTML.includes("1 позначка · остання")) bad.push(`фонд, журнал веде ${who}: записаних позначок не видно`);
  if (!wired.some((q) => q.includes("data-fundprice-form"))) bad.push(`фонд, журнал веде ${who}: форма ціни нічого не записує`);
  if (main.innerHTML.split('data-fundprice-form="4"').length !== 2) bad.push(`фонд, журнал веде ${who}: форм ціни дві`);
}

// --- новий вклад із задачі ---
{
  const ctx = ctxOf({}, { summary: { reserve: { repaid: [{ bank: "Банк А", currency: "USD", amount: 512.5 }] },
    goals: [{ id: 7, repaid: [{ bank: "Банк Б", currency: "UAH", amount: 900 }] }] } });
  const deposits = [
    { id: 3, bank: "Банк Б", principal: uah("5000.00"), balance: uah("5500.00"), goal_id: 7, maturity_date: `${YEAR + 1}-02-01` },
    { id: 4, bank: "Банк А", principal: { amount: "500.00", currency: "USD" }, balance: { amount: "500.00", currency: "USD" },
      is_reserve: true, matured: true, maturity_date: `${YEAR}-01-05` }];
  const said = (key) => {
    const p = depositPrefill(ctx, deposits, key);
    return p ? [p.bank, p.principal.amount, p.principal.currency, p.is_reserve ? "резерв" : `ціль ${p.goal_id}`, p.until].join(" ") : "порожня";
  };
  // Погашене сусіднім вкладом у тій самій установі — не його гроші.
  same("вклад, що гаситься", said("3"), `Банк Б 5500.00 UAH ціль 7 ${YEAR + 1}-02-01`);
  // Сума — та, що чекає в установі, разом із відсотками, а не тіло старого вкладу.
  same("вклад уже погашено", said("4"), "Банк А 512.50 USD резерв ");
  same("місце резерву", said("reserve:USD:Банк А"), "Банк А 512.50 USD резерв ");
  same("погашене цілі", said("goal:7:UAH:Банк Б"), "Банк Б 900.00 UAH ціль 7 ");
  same("нова сходинка резерву", said("reserve"), "  UAH резерв ");
  same("погашене вже забрали", said("reserve:UAH:Банк А"), "порожня");
  const html = depositFormHTML(ctx, depositPrefill(ctx, deposits, "3"));
  if (!html.includes("гаситься 1 лютого") || !html.includes("коли відмітиш виплату «Отримано», або наступного дня")) {
    bad.push("новий вклад замість живого: не каже, відколи його записувати");
  }
  if (!html.includes('name="from_reserve"')) bad.push("новий вклад із задачі: зникло поле «Гроші»");
  if (depositFormHTML(ctx, depositPrefill(ctx, deposits, "4")).includes("гаситься")) bad.push("новий вклад замість погашеного: каже, що ще рано");
}

// --- куплена ціль ---
// Серед вибору її немає, але вклад, що вже під нею, називає її, а не номер.
{
  const ctx = ctxOf({}, { summary: { goals: [{ id: 7, name: "Мандрівка", done_date: `${YEAR}-01-05` }, { id: 8, name: "Ремонт" }] } });
  const goals = (value) => [...refSelect(ctx, { name: "goal_id", ref: "goal", value }).matchAll(/<option[^>]*>([^<]*)/g)].map((m) => m[1]).join(" | ");
  same("цілі для нового вкладу", goals(""), "— не належить цілі — | Ремонт");
  same("цілі для вкладу під купленою", goals("7"), "— не належить цілі — | Мандрівка | Ремонт");
}

// --- валюта руху цілі ---
// Відкладене на доларову ціль — долари, доки людина не сказала інше.
for (const currency of ["USD", "UAH"]) {
  const [move] = goalOpFormHTML(ctxOf(), { id: 1, name: "Мандрівка", currency }, []).split("goalEditForm");
  same(`рух цілі у ${currency}`, (move.match(/<option value="(\w+)" selected>/) || [])[1], currency);
}

// --- підписи ---
// Прибуток від продажів — не виторг, а таблиця «Продажі» з виторгом стоїть просто
// під ним.
{
  const sold = { fund: "Фонд Б", currency: "UAH", qty: 0, market_value: 0, cost_basis: 0, dividends_net: 0, realized: 100 };
  const html = positionsTableHTML(ctxOf({}, { summary: { funds: [sold] } }), [], [], [], [], { only: "fund:Фонд Б" });
  if (!html.includes("результат продажів")) bad.push("фонд: прибуток від продажів підписано самим словом «продажі»");
}
for (const [n, want] of [[1, "1 позначка"], [3, "3 позначки"], [5, "5 позначок"]]) {
  const marks = Array.from({ length: n }, (_, i) => ({ id: i + 1, fund_id: 1, date: `${YEAR}-01-0${i + 1}`, price: 10 }));
  const html = fundPricePanelHTML(ctxOf(), { id: 1, name: "Фонд А", currency: "UAH" }, marks, [], null);
  if (!html.includes(`${want} · остання`)) bad.push(`ціна сертифіката: немає «${want}»`);
}

// --- «Записати нове» ---
// Форм шість, видно одну: ту, яку назвала адреса, після запису — ту саму, а без
// назви — останню, вибрану руками. Решта лишається в сторінці з усім набраним.
{
  const box = new Map();
  globalThis.localStorage = { getItem: (k) => box.get(k) ?? null, setItem: (k, v) => box.set(k, v), removeItem: (k) => box.delete(k) };
  class Tag extends EventTarget {
    constructor(dataset) { super(); this.dataset = dataset; this.hidden = false; this.attrs = {}; }
    setAttribute(k, v) { this.attrs[k] = v; }
    removeAttribute(k) { delete this.attrs[k]; }
  }
  class RecordPage {
    forms = []; picks = [];
    set innerHTML(html) {
      this.html = html;
      this.forms = [...html.matchAll(/data-form="(\w+)"(?: data-from="([^"]*)")?/g)].map((m) => new Tag({ form: m[1], from: m[2] }));
      this.picks = [...html.matchAll(/data-pick="(\w+)"/g)].map((m) => new Tag({ pick: m[1] }));
    }
    querySelector(q) { return q === "[data-form]:not([hidden])" ? this.forms.find((f) => !f.hidden) || null : null; }
    querySelectorAll(q) { return { "[data-form]": this.forms, "[data-pick]": this.picks }[q] || []; }
    get seen() {
      return `${this.forms.filter((f) => !f.hidden).map((f) => f.dataset.form)}|${
        this.picks.filter((a) => a.attrs["aria-current"]).map((a) => a.dataset.pick)}`;
    }
  }
  const summary = { goals: [{ id: 7, name: "Ремонт" }], reserve: {
    repaid: [{ bank: "nord", currency: "USD", amount: 512.5 }] } };
  const open = async (main, anchor = "") => {
    await record(ctxOf({}, { anchor, positions: {}, api: async () => [], summary }), main);
    return main.seen;
  };
  const main = new RecordPage();
  setNPF({ accounts: [{ id: 5, name: "НПФ А" }] });
  let said = "";
  globalThis.window = { location: { hash: "#/portfolio/all/record" }, history: { state: null, replaceState: (_, __, to) => { said = to; } } };
  same("записати нове, уперше", await open(main), "bond|bond");
  main.picks.find((a) => a.dataset.pick === "reserve").dispatchEvent(new Event("click"));
  same("записати нове, «назад» веде до форми, яку показували", said, "#/portfolio/all/record/bond");
  same("записати нове, вибір памʼятається", await open(new RecordPage()), "reserve|reserve");
  same("записати нове, посилання сильніше за вибір", await open(main, "goal"), "goal|goal");
  same("записати нове, після запису форма та сама", await open(main), "goal|goal");
  same("записати нове, а посилання вибором не стало", await open(new RecordPage()), "reserve|reserve");
  same("записати нове, невідома форма", await open(new RecordPage(), "нема-такої"), "reserve|reserve");
  const fund = main.forms.find((f) => f.dataset.form === "fund");
  showRecord(main, "fund");
  same("записати нове, перемикання", `${main.seen}, форма ${main.forms.includes(fund) ? "та сама" : "нова"}`, "fund|fund, форма та сама");
  // Сторінку перечитує й повернення на вкладку, і підставлене не мусить зникнути.
  const from = new RecordPage();
  for (const [when, anchor] of [["відкрили", "deposit:reserve:USD:nord"], ["перечитали", ""]]) {
    same(`новий вклад із задачі, ${when}`, `${await open(from, anchor)} ${(from.html.match(/value="512.50"/) || ["порожня сума"])[0]}`,
      'deposit|deposit value="512.50"');
  }
  if (!main.html.includes('data-npfop-form="5"')) bad.push("записати нове: форми пенсійного внеску немає");
  if (main.html.split("Рух резерву").length !== 2) bad.push("записати нове: «Рух резерву» стоїть двічі");
  if (!main.html.includes('href="#/portfolio/goal:7/record">Ремонт')) bad.push("записати нове: до сторінки заведеної цілі посилання немає");
}

// Після запису сторінка не малюється наново, а назва й кількість у шапці — теж дані.
{
  Object.assign(globalThis, { HTMLElement: class {}, customElements: { get: () => true }, window: {}, requestAnimationFrame() {} });
  const { OddInvestApp } = await import("./internal/api/web/js/app.js");
  const head = { ".insp-t": { textContent: "Стара назва" }, ".insp-s": { textContent: "ОВДП · 1 шт" } };
  const body = { querySelector: () => new EventTarget(), querySelectorAll: () => [] };
  const main = { dataset: {}, setAttribute() {}, querySelector: (sel) => head[sel] || body };
  const app = Object.assign(Object.create(OddInvestApp.prototype), {
    _tab: "portfolio", _item: "bond:A", _pane: "have", shadowRoot: { getElementById: () => main },
    _rows: () => [{ id: "bond:A", name: "Нова назва", sub: "ОВДП · 7 шт" }],
  });
  for (const k of ["_alert", "_focusKey", "_loadRefs", "_loadSummaryData", "_reportSoft", "_paintHeader", "_paintMaster",
    "_announce", "_settle"]) app[k] = () => {};
  await app._loadPage({ warm: true });
  same("шапка після запису", `${head[".insp-t"].textContent}, ${head[".insp-s"].textContent}`, "Нова назва, ОВДП · 7 шт");
  // Порожній резерв підзаголовка ще не має, а після першого руху його є куди вписати.
  if (!app._inspectorHTML({ name: "Резерв" }, "").includes('class="insp-s"')) bad.push("шапка: підзаголовку нема де зʼявитись");
}

if (bad.length) console.log(`ФОРМА КАЖЕ НЕ ТЕ:\n  ${bad.join("\n  ")}`);
process.exit(bad.length ? 1 : 0);
