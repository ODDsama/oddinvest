// Чи лишився кожен запис там, де його виправляють. Тільки для CI й `make ui`.
//
// Продане й погашене зникає з позицій, а записи під ним — ні: описка в ціні
// давно погашеного лота й далі міняє податки, рік і дохідність. Доти такі
// записи не були видні ніде: сервер правку приймав, а кнопки ✎ не малював
// жоден екран — і жодна інша перевірка цього не бачила, бо нічого не ламалось.
// Друга половина того самого питання — куди веде «Журнал»: посилання, за яким
// запису не видно, так само ні на що не скаржиться.
//
// Дані вигадані. Файл лежить у корені репозиторію, а не поруч із модулями, з
// тієї ж причини, що й css-tokens-check.mjs: internal/api/web цілком
// вшивається в бінарник директивою `//go:embed web`.

import { readFileSync } from "node:fs";
import { today } from "./internal/api/web/js/format.js";
import { setFundOps } from "./internal/api/web/js/fund-ops.js";
import { portfolioRows } from "./internal/api/web/js/master.js";
import { npfDetailHTML, setNPF } from "./internal/api/web/js/npf.js";
import { parseRoute } from "./internal/api/web/js/routes.js";
import { saleBody, saleFields } from "./internal/api/web/js/views/bonds.js";
import { closeFields } from "./internal/api/web/js/views/deposits.js";
import { goalJournalHTML, goalOpFormHTML } from "./internal/api/web/js/views/goals.js";
import { hrefOf } from "./internal/api/web/js/views/journal.js";
import { reserveJournalHTML } from "./internal/api/web/js/views/money-cards.js";
import { positionsTableHTML, goneHTML, wirePositions } from "./internal/api/web/js/views/positions.js";

const uah = (amount) => ({ amount, currency: "UAH" });
const lot = (id, isin, remaining) => ({ id, isin, qty: 10, remaining, price_per_bond: uah("1000.00"),
  fee: uah("0.00"), buy_date: "2026-01-10", channel: "nord", maturity: "2026-06-01" });
const dep = (id, more = {}) => ({ id, bank: `Банк ${id}`, principal: uah("5000.00"), balance: uah("5000.00"),
  rate_pct: 12, open_date: "2026-01-10", maturity_date: "2026-06-01", payout: "end", ...more });

const HELD = "UA4000000001", SOLD = "UA4000000002", REDEEMED = "UA4000000003";
const positions = [{ isin: HELD, currency: "UAH", qty: 10, invested: uah("10000.00"), nominal: uah("10000.00"),
  maturity: "2027-06-01", days_to_maturity: 300 }];
const lots = [lot(1, HELD, 10), lot(2, SOLD, 0), lot(3, REDEEMED, 4)];
const sales = [{ id: 7, lot_id: 2, isin: SOLD, sale_date: "2026-03-02", qty: 10, clean_per_bond: uah("990.00"),
  accrued: uah("0.00"), realized_result: uah("-100.00") }];
const deposits = [dep(1), dep(2, { matured: true }),
  dep(3, { closed_date: "2026-04-05", closed_amount: uah("5010.00"), topups: [{ id: 9, date: "2026-02-01", amount: uah("500.00") }] })];
const LIVE_FUND = "Фонд А", SOLD_FUND = "Фонд Б", SHORT_FUND = "Фонд В";
const op = (id, fund, kind, date) => ({ id, fund, kind, date, qty: kind === "dividend" ? 0 : 5,
  amount: uah("500.00"), tax: uah("0.00"), broker: "inzhur" });
setFundOps([op(11, LIVE_FUND, "buy", "2026-01-05"), op(12, LIVE_FUND, "dividend", "2026-02-05"),
  op(13, SOLD_FUND, "buy", "2026-01-05"), op(14, SOLD_FUND, "dividend", "2026-02-05"),
  op(15, SOLD_FUND, "sell", "2026-05-06"), op(16, SHORT_FUND, "sell", "2026-02-05")]);
const fund = (name, more) => ({ fund: name, currency: "UAH", market_value: 0, cost_basis: 0, dividends_net: 0, ...more });
const npf = { name: "НПФ А", currency: "UAH" };
setNPF({ accounts: [{ id: 1, name: npf.name }], ops: [{ id: 21, npf_id: 1, date: "2026-02-06", amount: uah("100.00") }] });
const move = (id, more) => ({ id, date: "2026-02-07", amount: uah("100.00"), ...more });
const ctx = { summary: { funds: [fund(LIVE_FUND, { qty: 5 }), fund(SOLD_FUND, { qty: 0 }),
  fund(SHORT_FUND, { qty: 0, short: 5 })], npf: [npf], goals: [{ id: 1, name: "Ціль" }] },
brokerList: () => [], npfAccounts: [] };

const bad = [];
const shows = (html, res, id) => new RegExp(`data-res="${res}" data-(edit|del)="${id}"`).test(html);
const live = positionsTableHTML(ctx, positions, lots, sales, deposits);
const gone = goneHTML(ctx, positions, lots, sales, deposits);
for (const [what, res, id, where] of [
  ["лот живого паперу", "lots", 1, live], ["відкритий вклад", "term-deposits", 1, live],
  ["лот проданого паперу", "lots", 2, gone], ["повний продаж", "sales", 7, gone],
  ["лот погашеного паперу", "lots", 3, gone], ["погашений вклад", "term-deposits", 2, gone],
  ["розірваний вклад", "closed-deposits", 3, gone], ["поповнення розірваного вкладу", "topups:3", 9, gone],
  ["купівля живого фонду", "funds", 11, live], ["дивіденд живого фонду", "funds", 12, live],
  ["купівля розпроданого фонду", "funds", 13, gone], ["дивіденд розпроданого фонду", "funds", 14, gone],
  ["продаж розпроданого фонду", "funds", 15, gone], ["продаж фонду з дірою в журналі", "funds", 16, live],
]) {
  const [name, other] = where === live ? ["«Позиції»", gone] : ["«Продані й погашені»", live];
  if (!shows(where, res, id)) bad.push(`${what}: у ${name} немає кнопок правки`);
  if (shows(other, res, id)) bad.push(`${what}: стоїть не лише в ${name}`);
}
const text = gone.replace(/<[^>]*>/g, " ").replace(/\s+/g, " ");
for (const want of [`${REDEEMED} погашено 1 червня`, `${SOLD} продано 2 березня`, "Банк 3 розірвано 5 квітня",
  `${SOLD_FUND} продано 6 травня`]) {
  if (!text.includes(want)) bad.push(`«Продані й погашені»: немає «${want}»`);
}
// Сторінка розпроданого фонду є (рядок зліва), тож операції мусять бути й на ній.
const page = positionsTableHTML(ctx, positions, lots, sales, deposits, { only: `fund:${SOLD_FUND}` });
for (const id of [13, 14, 15]) if (!shows(page, "funds", id)) bad.push(`сторінка розпроданого фонду: немає операції ${id}`);
const known = new Set(portfolioRows(ctx, { positions, lots, sales, deposits }).map((r) => r.id));
for (const id of [SOLD, REDEEMED]) if (known.has("bond:" + id)) bad.push(`список зліва показує папір, якого вже немає: ${id}`);
for (const id of [2, 3]) if (known.has("deposit:" + id)) bad.push(`список зліва показує вклад, якого вже немає: ${id}`);

// Журнал: за посиланням запис видно — не за кареткою й не на сусідній панелі.
const PAGES = {
  "portfolio/all/positions": (r) => (gone.split(`data-fold="${r.anchor}"`)[1] || "").split("data-fold=")[0],
  "portfolio/reserve/have": () => reserveJournalHTML([move(31)]),
};
const PANES = {
  have: (r) => (r.item.startsWith("goal:") ? goalJournalHTML([move(41, { goal_id: 1 })], 1)
    // Без деталей в НПФ — як у instrument-view.js: внески там біля форми.
    : positionsTableHTML(ctx, positions, lots, sales, deposits, { only: r.item, rowDetail: !r.item.startsWith("npf:") })),
  record: (r) => (r.item.startsWith("npf:") ? npfDetailHTML(ctx, npf) : ""),
};
for (const [what, kind, item, res, id] of [
  ["лот", "bond", `bond:${HELD}`, "lots", 1], ["лот погашеного", "bond", `bond:${REDEEMED}`, "lots", 3],
  ["продаж усього паперу", "bond", `bond:${SOLD}`, "sales", 7],
  ["вклад", "deposit", "deposit:1", "term-deposits", 1], ["погашений вклад", "deposit", "deposit:2", "term-deposits", 2],
  ["поповнення розірваного вкладу", "deposit", "deposit:3", "topups:3", 9],
  ["дивіденд", "fund", `fund:${LIVE_FUND}`, "funds", 12], ["вихід із фонду", "fund", `fund:${SOLD_FUND}`, "funds", 15],
  ["внесок НПФ", "npf", `npf:${npf.name}`, "npf:1", 21], ["рух цілі", "goal", "goal:1", "goal-ops", 41],
  ["рух резерву", "reserve", "reserve", "reserve", 31],
]) {
  const href = hrefOf({ kind, item, date: "2026-02-07" }, known);
  const r = parseRoute(href);
  const html = (PAGES[`${r.tab}/${r.item}/${r.pane}`] || PANES[r.pane])(r);
  if (!shows(html, res, id)) bad.push(`журнал: ${what} — на ${href} цього запису немає`);
  if (/data-detail="[^"]*" hidden/.test(html)) bad.push(`журнал: ${what} — на ${href} запис сховано за кареткою`);
}
for (const [date, want] of [["2026-02-07", "past"], [today(), "ahead"]]) {
  const r = parseRoute(hrefOf({ kind: "bond", item: `bond:${SOLD}`, scheduled: true, date }, known));
  if (`${r.tab}/${r.item}/${r.anchor}` !== `plan/payouts/${want}`) bad.push(`журнал: виплата ${want} веде на ${r.tab}/${r.item}/${r.anchor}`);
}
const debt = parseRoute(hrefOf({ kind: "debt", item: "debts", date: "2026-02-07" }, known));
if (`${debt.item}/${debt.pane}` !== "debts/journal"
  || !readFileSync("internal/api/web/js/views/debts.js", "utf8").includes(`disclosure("${debt.anchor}"`)) {
  bad.push(`журнал: рух боргу веде на ${debt.item}/${debt.pane}/${debt.anchor}, а такої секції там немає`);
}
// НПФ відкривають, щоб записати внесок: він і його журнал — просто на сторінці, а
// обидві форми ЧВОПА — у розкритті під ними.
{
  const [page, fold = ""] = npfDetailHTML(ctx, npf).split("<details");
  const at = ["data-npfop-form", 'data-res="npf:1"'].map((s) => page.indexOf(s));
  if (at[0] < 0 || at[1] < at[0]) bad.push("НПФ: першим має стояти внесок, а за ним журнал");
  for (const form of ["data-npfnav-form", "data-npfnavbulk-form"]) {
    if (page.includes(form) || !fold.includes(form)) bad.push(`НПФ: ${form} мала бути в розкритті`);
  }
}
// Назви з лапками: ключ рядка обрізався на першій, і ▸ другого рахунку розкривав
// перший — з його формою внеску.
{
  const names = ['НПФ "Зоря"', 'НПФ "Мрія"'];
  setNPF({ accounts: names.map((name, i) => ({ id: i + 1, name })), ops: [] });
  const html = positionsTableHTML({ ...ctx, summary: { npf: names.map((name) => ({ name, currency: "UAH" })) } }, [], [], [], []);
  const unesc = (s) => s.replace(/&quot;/g, '"');
  const rows = [...html.matchAll(/<tr class="detail-row" id="([^"]*)" data-detail="([^"]*)"/g)].map((m) => ({ id: m[1], dataset: { detail: unesc(m[2]) }, hidden: true }));
  const carets = [...html.matchAll(/data-exp="([^"]*)"\s+aria-expanded="false" aria-controls="([^"]*)"/g)].map((m) => ({ dataset: { exp: unesc(m[1]) }, for: m[2],
    classList: { toggle() {} }, setAttribute() {}, addEventListener(_, fn) { this.press = fn; } }));
  wirePositions(ctx, { querySelector: () => rows[0], querySelectorAll: (q) => (q === "[data-exp]" ? carets : rows) });
  globalThis.localStorage = { getItem: () => null, setItem() {} };
  carets[1]?.press();
  if (carets.map((b) => b.dataset.exp).join() !== names.map((n) => `npf:${n}`).join() || rows[0].hidden === false || rows[1].hidden) {
    bad.push(`назва з лапками: ▸ другого рахунку розкрив ${rows.filter((r) => !r.hidden).map((r) => r.dataset.detail) || "нічого"}`);
  }
  if (rows[0].id === rows[1].id || carets.some((b, i) => b.for !== rows[i].id)) bad.push(`назва з лапками: у двох рядків один id ${rows[0].id}`);
}
if (goneHTML({}, positions, [lots[0]], [], [deposits[0]])) bad.push("«Продані й погашені» є, хоч нічого не продано");
if (!gone.includes('data-res="sales" data-edit="7"')) bad.push("продаж: лот і нотатку виправити нічим");
// Правка лота й нотатки шле продаж цілком, тож числа мусять бути ті, що стоять у рядку.
const edited = saleBody({ elements: { lot_id: { value: "2" } }, note: { value: "нова" } }, { qty: 10, clean_per_bond: "985.00" });
if (edited.clean_per_bond !== "985.00" || edited.qty !== 10 || edited.lot_id !== 2 || edited.note !== "нова") {
  bad.push(`продаж: правка нотатки загубила числа рядка — ${JSON.stringify(edited)}`);
}
if (/value="[13]"/.test(saleFields(ctx, sales[0], lots)[0])) bad.push("продаж: правка пропонує лот чужого паперу");
if (!shows(goalOpFormHTML(ctx, { id: 1, name: "Ціль" }, []), "goals", 1)) bad.push("ціль: на її сторінці немає кнопки видалення");
if (/\srequired/.test(closeFields(ctx, deposits[2], deposits[2]).join(""))) {
  bad.push("розірвання: форма не пропустить порожньої дати — вклад не відкрити назад");
}
if (closeFields(ctx, deposits[0]).filter((f) => /\srequired/.test(f)).length !== 2) {
  bad.push("розірвання: нове записалось би без дати чи без суми");
}

if (bad.length) console.log(`ЗАПИС ЗАГУБЛЕНО:\n  ${bad.join("\n  ")}`);
process.exit(bad.length ? 1 : 0);
