// Чи лишився кожен запис там, де його виправляють. Тільки для CI й `make ui`.
//
// Продане й погашене зникає з позицій, а записи під ним — ні: описка в ціні
// давно погашеного лота й далі міняє податки, рік і дохідність. Доти такі
// записи не були видні ніде: сервер правку приймав, а кнопки ✎ не малював
// жоден екран — і жодна інша перевірка цього не бачила, бо нічого не ламалось.
//
// Дані вигадані. Файл лежить у корені репозиторію, а не поруч із модулями, з
// тієї ж причини, що й css-tokens-check.mjs: internal/api/web цілком
// вшивається в бінарник директивою `//go:embed web`.

import { portfolioRows } from "./internal/api/web/js/master.js";
import { positionsTableHTML, goneHTML } from "./internal/api/web/js/views/positions.js";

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
const ctx = { summary: {} };

const bad = [];
const shows = (html, res, id) => new RegExp(`data-res="${res}" data-(edit|del)="${id}"`).test(html);
const live = positionsTableHTML(ctx, positions, lots, sales, deposits);
const gone = goneHTML(positions, lots, sales, deposits);
for (const [what, res, id, where] of [
  ["лот живого паперу", "lots", 1, live], ["відкритий вклад", "term-deposits", 1, live],
  ["лот проданого паперу", "lots", 2, gone], ["повний продаж", "sales", 7, gone],
  ["лот погашеного паперу", "lots", 3, gone], ["погашений вклад", "term-deposits", 2, gone],
  ["розірваний вклад", "closed-deposits", 3, gone], ["поповнення розірваного вкладу", "topups:3", 9, gone],
]) {
  const [name, other] = where === live ? ["«Позиції»", gone] : ["«Продані й погашені»", live];
  if (!shows(where, res, id)) bad.push(`${what}: у ${name} немає кнопок правки`);
  if (shows(other, res, id)) bad.push(`${what}: стоїть не лише в ${name}`);
}
const text = gone.replace(/<[^>]*>/g, " ").replace(/\s+/g, " ");
for (const want of [`${REDEEMED} погашено 1 червня`, `${SOLD} продано 2 березня`, "Банк 3 розірвано 5 квітня"]) {
  if (!text.includes(want)) bad.push(`«Продані й погашені»: немає «${want}»`);
}
const rows = portfolioRows(ctx, { positions, lots, sales, deposits }).map((r) => r.id).join();
if (rows !== `all,bond:${HELD},deposit:1`) bad.push(`список зліва показує не лише те, що є: ${rows}`);
if (goneHTML(positions, [lots[0]], [], [deposits[0]])) bad.push("«Продані й погашені» є, хоч нічого не продано");

if (bad.length) console.log(`ЗАПИС ЗАГУБЛЕНО:\n  ${bad.join("\n  ")}`);
process.exit(bad.length ? 1 : 0);
