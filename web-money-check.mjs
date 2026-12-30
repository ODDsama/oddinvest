// Чи не губить веб знак суми. Тільки для CI й `make ui`.
//
// ЗНАК ВАЛЮТИ. Майже всі суми бекенд віддає у валюті звітності, і знак до них ставить
// format.js сам. Поля money:"native" — виняток: вони лишаються у своїй
// валюті, і надрукувати таке поле загальним uah2() означає підписати гривні
// доларом. У гривневій звітності помилки не видно взагалі, тому перевірка
// вмикає долар.
//
// ЗНАК ЧИСЛА у формах, де він міняє суть запису. Сервер тут захистити не
// може — він чесно пише те, що форма надіслала.
//
// ЗНАК НА ГРАФІКУ. Відʼємний стовпчик без висоти читається як «нічого не було».
//
// РІК ПОДАТКУ. Таблиця «Року» й файл для декларації — про ту саму суму, тож і рік
// у них мусить бути той, що вибраний на сторінці.
//
// Файл лежить у корені репозиторію, а не поруч із модулями, з тієї ж
// причини, що й css-tokens-check.mjs: internal/api/web цілком вшивається в
// бінарник директивою `//go:embed web`.

import { svgGrouped } from "./internal/api/web/js/charts.js";
import { setCurrency } from "./internal/api/web/js/currency.js";
import { ladderTableHTML } from "./internal/api/web/js/views/risk.js";
import { reserveBody } from "./internal/api/web/js/views/money-cards.js";
import { markBody } from "./internal/api/web/js/views/debts.js";
import { year } from "./internal/api/web/js/views/year.js";

setCurrency("USD");
const text = ladderTableHTML({ summary: { ladder: [
  { year: 2027, uah: 69000, usd: 500, eur: 0 },
  { year: 2028, uah: 35000, usd: 0, eur: 0 },
] } }).replace(/<[^>]*>/g, " ").replace(/\s+/g, " ");

const bad = [];
for (const want of ["69 000,00 ₴", "35 000,00 ₴", "500,00 $"]) {
  if (!text.includes(want)) bad.push(`драбина: немає «${want}»`);
}
// Валюта, якої немає в жодному році, — колонка самих прочерків.
if (/\bEUR\b/.test(text)) bad.push("драбина: колонка EUR, хоч євро немає в жодному році");

if (bad.length) bad.push(`на екрані: ${text}`);

// Форма — обʼєкт полів: більшого від неї збирач тіла не читає.
const form = (o) => new Proxy({}, { get: (_, k) => ({ checked: false, value: "", ...o[k] }) });
const loan = reserveBody(form({ amount: { value: "-5000,50" }, loan: { checked: true } }));
if (loan.loan !== true) bad.push("резерв: зняття «-5000,50» із галочкою пішло без позики");
for (const [side, typed, want] of [
  ["used", "18 400", "-18 400"], ["used", "-17000", "-17000"], ["used", "− 5,50", "-5,50"], ["own", "12000", "12000"],
]) {
  const got = markBody(form({ side: { value: side }, balance: { value: typed } })).balance;
  if (got !== want) bad.push(`звірка: «${typed}» (${side}) пішло як «${got}», чекали «${want}»`);
}

// «План проти факту»: витрата забрала з плану більше, ніж він дав.
const [down, up] = [...svgGrouped([{ label: "тра", values: [-5000, 3000] }])
  .matchAll(/<rect x="[^"]+" y="([\d.]+)" width="[^"]+" height="([\d.]+)"/g)].map((m) => ({ y: +m[1], h: +m[2] }));
if (!(down.h > 0) || Math.abs(up.y + up.h - down.y) > 0.2) {
  bad.push(`стовпчик −5000 висотою ${down.h} стоїть на ${down.y}, а +3000 — від ${up.y} до ${up.y + up.h}`);
}

// «Рік» із податком: вибрано торішній, звітність у доларах, а податок — у гривні.
const asked = [];
const page = { innerHTML: "", querySelectorAll: () => [], querySelector: () => null };
globalThis.localStorage = { getItem: (k) => (k === "oi.year" ? "2025" : null), setItem() {}, removeItem() {} };
await year({ soft: async (path) => {
  asked.push(path);
  return path.startsWith("tax")
    ? { year: 2025, currency: "UAH", gross_uah: 500, tax_uah: 115, net_uah: 385, rate_pct: 23, fx_basis: "курс НБУ",
      by_kind: [{ kind: "deposit", label: "Відсотки вкладів", gross_uah: 500, tax_uah: 115, net_uah: 385, rate_pct: 23 }] }
    : { year: 2025, years: [2026, 2025], default_year: 2026, from: "2025-01-01", to: "2025-12-31", money: {}, decisions: {} };
} }, page);
const said = page.innerHTML.replace(/<[^>]*>/g, " ").replace(/\s+/g, " ");
if (!asked.includes("tax?year=2025") || !page.innerHTML.includes('data-tax-csv="2025"')) {
  bad.push(`податок: вибрано 2025, а сторінка питала ${asked.join(", ")}`);
}
// Сюди веде «…/year/tax» (routes.js): без заголовка пошук лишав би на початку «Року».
if (!page.innerHTML.includes('id="tax"')) bad.push("податок: немає місця, куди веде адреса «…/year/tax»");
if (!said.includes("Разом 500,00 ₴ −115,00 ₴ 385,00 ₴ 23,0%")) bad.push(`податок: немає гривневого «Разом» — ${said}`);

if (bad.length) console.log(`ЗНАК ЗАГУБЛЕНО:\n  ${bad.join("\n  ")}`);
process.exit(bad.length ? 1 : 0);
