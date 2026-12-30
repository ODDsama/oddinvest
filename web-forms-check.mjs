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

import { setFundOps, fundTable, wireFundOps } from "./internal/api/web/js/fund-ops.js";
import { wireDeposits } from "./internal/api/web/js/views/deposits.js";
import { reservePane } from "./internal/api/web/js/views/instrument-view.js";
import { positionsTableHTML } from "./internal/api/web/js/views/positions.js";

const YEAR = new Date().getFullYear();
const uah = (amount) => ({ amount, currency: "UAH" });

const bad = [];
const same = (what, got, want) => { if (got !== want) bad.push(`${what}: «${got}», чекали «${want}»`); };

// --- двійники ---
// Вікно питання (#confirmPop): запамʼятовує, що спитали й що написано на «так».
const pop = Object.assign(new EventTarget(), {
  open: false,
  parts: { "#confirmPopText": {}, "[data-confirm-yes]": new EventTarget(), "[data-confirm-no]": new EventTarget() },
  querySelector(q) { return this.parts[q]; },
  showModal() { this.open = true; },
  close() { this.open = false; this.dispatchEvent(new Event("close")); },
});
const root = { getElementById: (id) => (id === "confirmPop" ? pop : null) };

class Button extends EventTarget {
  constructor(tag) {
    super();
    this.attrs = Object.fromEntries([...tag.matchAll(/([\w-]+)="([^"]*)"/g)].map((m) => [m[1], m[2]]));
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
  /** Натиснути кнопку, прочитати питання й відповісти «ні». */
  ask(sel) {
    const [b] = this.querySelectorAll(sel);
    if (!b) return `немає кнопки ${sel}`;
    b.dispatchEvent(new Event("click"));
    const said = pop.open ? pop.parts["#confirmPopText"].textContent : "питання немає";
    pop.close();
    return said;
  }
}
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

// --- підписи ---
// Прибуток від продажів — не виторг, а таблиця «Продажі» з виторгом стоїть просто
// під ним.
{
  const sold = { fund: "Фонд Б", currency: "UAH", qty: 0, market_value: 0, cost_basis: 0, dividends_net: 0, realized: 100 };
  const html = positionsTableHTML(ctxOf({}, { summary: { funds: [sold] } }), [], [], [], [], { only: "fund:Фонд Б" });
  if (!html.includes("результат продажів")) bad.push("фонд: прибуток від продажів підписано самим словом «продажі»");
}

if (bad.length) console.log(`ФОРМА КАЖЕ НЕ ТЕ:\n  ${bad.join("\n  ")}`);
process.exit(bad.length ? 1 : 0);
