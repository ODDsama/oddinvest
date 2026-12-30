// Чи стоїть на сторінці першим те, заради чого її відкрили. Тільки для CI й
// `make ui`.
//
// «Позиції» починались із дванадцяти плиток, і таблиця стояла на третьому екрані
// телефона. Порядок карток — це порядок рядків у шаблоні, жодна інша перевірка
// його не бачить, і повернутись назад він може однією правкою. Поруч — друге, що псується так само тихо: те саме число двічі
// на одній сторінці.
//
// Дані вигадані, і всі суми різні навмисно: повтор тоді — справді повтор. Файл
// лежить у корені репозиторію, а не поруч із модулями, з тієї ж причини, що й
// css-tokens-check.mjs: internal/api/web цілком вшивається в бінарник
// директивою `//go:embed web`.

import { positions } from "./internal/api/web/js/views/portfolio-view.js";

const bad = [];
const textOf = (html) => html.replace(/<[^>]*>/g, " ").replace(/\s+/g, " ");
const fakeMain = () => ({ innerHTML: "", querySelector: () => null, querySelectorAll: () => [] });

/** Чи йдуть позначки в такому порядку, і чи є вони всі. */
function inOrder(what, html, marks) {
  const at = marks.map((m) => html.indexOf(m));
  if (at.some((x, i) => x < 0 || (i && x < at[i - 1]))) {
    bad.push(`${what}: порядок ${marks.map((m, i) => `${m} ${at[i]}`).join(" · ")}`);
  }
}
/** Суми й відсотки, надруковані на сторінці двічі. */
function once(what, text) {
  const all = text.match(/\d[\d ]*(,\d+)?(?= ?[₴$€%])/g) || [];
  const twice = [...new Set(all.filter((x, i) => all.indexOf(x) !== i))];
  if (twice.length) bad.push(`${what}: те саме число двічі — ${twice.join("; ")}`);
}
const has = (what, text, want) => { if (!text.includes(want)) bad.push(`${what}: немає «${want}»`); };

// --- «Позиції» ---

const uah = (amount) => ({ amount, currency: "UAH" });
const data = {
  positions: [{ isin: "UA4000000001", currency: "UAH", qty: 10, invested: uah("9870.00"), nominal: uah("10000.00"),
    maturity: "2031-06-01", days_to_maturity: 900, ytm_pct: 15.9, real_pct: 9.3, yield_basis: "до погашення" }],
  lots: [{ id: 2, isin: "UA4000000002", qty: 3, remaining: 0, price_per_bond: uah("990.00"), fee: uah("0.00"),
    buy_date: "2026-01-10", channel: "nord", maturity: "2030-06-01" }],
  sales: [{ id: 7, lot_id: 2, isin: "UA4000000002", sale_date: "2026-03-02", qty: 3, clean_per_bond: uah("991.00"),
    accrued: uah("0.00"), realized_result: uah("3.00") }],
  deposits: [],
};
const summary = {
  capital_uah: 40100, invested_uah: 9875, funds_cost_uah: 4200, nominal_uah_eq: 10050, accrued_uah: 130,
  bonds_uah: 10180, funds_uah: 4310, deposits_uah: 5120, reserve_uah: 7230, goals_uah: 1340,
  kind_yield_pct: { bonds: 15.8, funds: 12.1, deposits: 11.6 }, kind_yield_real_pct: { bonds: 9.4, funds: 6.2, deposits: 5.7 },
  portfolio_yield: { UAH: 15.8 }, portfolio_yield_real: { UAH: 9.4 },
  funds_yield_pct: 12.1, funds_yield_real_pct: 6.2, funds_yield_basis: "дивіденди + зміна ціни",
  blended_yield_pct: 13.9, blended_yield_real_pct: 8.1, blended_yield_base_uah: 19610, blended_yield_basis: "різні основи",
  blended_yield_split: { measured_uah: 4305, measured_real_pct: 6.3, promised_uah: 15305, promised_real_pct: 8.7 },
  total_return: { xirr_pct: 10.45, gain_uah: 1210, gain_pct: 7.35, money_days: 200, min_days: 30, fx_max_lag_days: 21 },
  xirr: { UAH: 10.45 }, realized: { UAH: { gain: 1210, gain_pct: 7.35, money_days: 200, min_days: 30 } },
};
async function positionsPage(s, d = data) {
  const main = fakeMain();
  await positions({ summary: s, positions: d, brokers: [], brokerList: () => [], npfAccounts: [] }, main);
  return main.innerHTML;
}
const table = (html) => html.indexOf('class="pos-table"');
const tiles = (html) => (html.match(/class="tile"/g) || []).length;

const page = await positionsPage(summary);
inOrder("«Позиції»", page, ["Вкладено в ОВДП і фонди", "Дохідність портфеля", "Дохідність за фактом",
  'class="pos-table"', "Продані й погашені", "Докладніше про дохідність", "З чого складається дохідність",
  "зароблено, ще не виплачено"]);
if (tiles(page.slice(0, table(page))) !== 3) bad.push(`«Позиції»: над таблицею ${tiles(page.slice(0, table(page)))} плиток, а не три`);
if (!/<details class="disclosure" data-fold="yield-more">/.test(page)) bad.push("«Позиції»: подробиці про дохідність розгорнуті");
// Таблиця позицій — свої числа, тож лишаємо те, що довкола неї.
const around = textOf(page.slice(0, table(page)) + page.slice(page.indexOf('data-fold="yield-more"')));
once("«Позиції»", around);
has("«Позиції»", around, "з них 4 200,00 ₴ у фондах");
has("склад дохідності", around, "дивіденди + зміна ціни");

// Дві валюти — тоді розріз по них уже не повтор.
const two = textOf(await positionsPage({ ...summary, portfolio_yield: { UAH: 16.7, USD: 4.4 }, portfolio_yield_real: { UAH: 10.2, USD: 4.4 },
  xirr: { UAH: 12.35 }, realized: { ...summary.realized, USD: { gain: 7, gain_pct: 0.55, money_days: 20, min_days: 30 } } }));
for (const want of ["ОВДП ₴ 16,7%", "ОВДП $ 4,4%", "XIRR ₴ i 12,35%", "Результат $ i 7,00 $"]) has("дві валюти", two, want);

// Порожній портфель: над «Тут ще порожньо» стояв ряд нулів.
const none = await positionsPage({ capital_uah: 0, invested_uah: 0, nominal_uah_eq: 0, accrued_uah: 0 }, { positions: [], lots: [], sales: [], deposits: [] });
if (tiles(none) || none.includes("yield-more")) bad.push("«Позиції» без жодного запису показують нулі");

if (bad.length) console.log(`ПОРЯДОК НА СТОРІНКАХ:\n  ${bad.join("\n  ")}`);
process.exit(bad.length ? 1 : 0);
