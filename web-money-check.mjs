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
// ТОЙ САМИЙ МІСЯЦЬ. Стовпчик на «Як росте» і «Внесено цього місяця» під ним мусять
// казати те саме, що «Місяць»: цілий місяць, від вечора напередодні, — і коли знімків
// за місяць бракує. Там же — з якого вікна вона відкривається.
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
import { drawGrowth } from "./internal/api/web/js/views/growth.js";
import { chartBlockHTML, rangeCut } from "./internal/api/web/js/views/history.js";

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
const csv = Object.assign(new EventTarget(), { dataset: { taxCsv: "2025" } });
const page = { innerHTML: "", querySelectorAll: () => [], querySelector: (q) => (q === "[data-tax-csv]" ? csv : null) };
globalThis.localStorage = { getItem: (k) => (k === "oi.year" ? "2025" : null), setItem() {}, removeItem() {} };
await year({ toast() {}, store: { raw: async (path) => { asked.push(path); return { ok: false, text: async () => "" }; } }, soft: async (path) => {
  asked.push(path);
  return path.startsWith("tax")
    ? { year: 2025, currency: "UAH", gross_uah: 500, tax_uah: 115, net_uah: 385, rate_pct: 23, fx_basis: "курс НБУ",
      by_kind: [{ kind: "deposit", label: "Відсотки вкладів", gross_uah: 500, tax_uah: 115, net_uah: 385, rate_pct: 23 }] }
    : { year: 2025, years: [2026, 2025], default_year: 2026, from: "2025-01-01", to: "2025-12-31", money: {}, decisions: {} };
} }, page);
const said = page.innerHTML.replace(/<[^>]*>/g, " ").replace(/\s+/g, " ");
csv.dispatchEvent(new Event("click"));
if (asked.at(-1) !== "export/csv?year=2025") bad.push("податок: «Завантажити CSV» нічого не завантажує");
if (!asked.includes("tax?year=2025") || !page.innerHTML.includes('data-tax-csv="2025"')) {
  bad.push(`податок: вибрано 2025, а сторінка питала ${asked.join(", ")}`);
}
// Сюди веде «…/year/tax» (routes.js): без заголовка пошук лишав би на початку «Року».
if (!page.innerHTML.includes('id="tax"')) bad.push("податок: немає місця, куди веде адреса «…/year/tax»");
if (!said.includes("Разом 500,00 ₴ −115,00 ₴ 385,00 ₴ 23,0%")) bad.push(`податок: немає гривневого «Разом» — ${said}`);

// «Як росте»: з 20 листопада по 10 лютого щодня росте на 2 і на 1 внесено; першого дня
// куплено на 1 000, а 1 лютого внесено ще 500. Знімки — лише за два останні дні.
const days = [];
for (let t = Date.UTC(2025, 10, 20), i = 0; t <= Date.UTC(2026, 1, 10); t += 864e5, i++) {
  const date = new Date(t).toISOString().slice(0, 10), more = date >= "2026-02-01" ? 500 : 0;
  days.push({ date, put: 1000 + i + more, stand: { capital: 1000 + 2 * i + more, bonds: 1000 + 2 * i + more,
    funds: 0, npf: 0, deposits: 0, reserve: 0, goals: 0 },
  ...(date >= "2026-02-09" ? { invested_uah: 1, nominal_uah_eq: 1, month_target_uah: 28 } : {}) });
}
const plain = (html) => html.replace(/<[^>]*>/g, " ").replace(/\s+/g, " ").trim();
const grow = (range, list = days) => {
  globalThis.localStorage = { getItem: (k) => ({ "oi.capital.view": "flow", "oi.capital.range": range })[k] ?? null };
  const box = { innerHTML: "", querySelector: () => null, querySelectorAll: () => [], addEventListener() {} };
  drawGrowth({}, box, list);
  return [plain(box.innerHTML), [...box.innerHTML.matchAll(/<li>.*?<\/li>/gs)].map((m) => plain(m[0])), box.innerHTML];
};
for (const [range, want, sum] of [
  // Перший місяць росте з нуля: купівля першого дня — теж внесок.
  ["0", ["лют +510 $ +10 $", "січ 26 +31 $ +31 $", "гру +31 $ +31 $", "лис +1 010 $ +10 $"], "Капітал +1 664 $ листопад 2025 — лютий 2026"],
  // Вікно — з 10 січня, і січень у ньому неповний: лишається лютий.
  ["1", ["лют +510 $ +10 $"], "Капітал +520 $ лютий 2026"],
]) {
  const [text, bars] = grow(range);
  if (bars.join("; ") !== want.join("; ") || !text.includes(sum)) {
    bad.push(`«Звідки взялось», вікно ${range}: ${bars.join("; ")} | ${text.slice(0, 160)}`);
  }
}
// Першого лютого вікно «місяць» — від першого січня: січень у ньому цілий.
const [, first] = grow("1", days.filter((s) => s.date <= "2026-02-01"));
if (first.join("; ") !== "лют +501 $ +1,00 $; січ 26 +31 $ +31 $") bad.push(`«Звідки взялось» першого числа: ${first.join("; ")}`);
// Доки вікна не вибирали, «Як росте» відкривається на році, а з історією, коротшою за
// рік, — на всьому. Вибране лишається вибраним, і «усе» теж. «Як росло» позиції має свій
// вибір і без нього показує все.
const two = [];
for (let t = Date.UTC(2024, 3, 1); t <= Date.UTC(2026, 1, 10); t += 864e5) {
  two.push({ ...days[0], date: new Date(t).toISOString().slice(0, 10) });
}
const pressed = (html) => [...html.matchAll(/value="(\d+)" aria-pressed="true"/g)].map((m) => m[1]).join();
for (const [name, saved, list, want, months] of [
  ["два роки, не вибирали", null, two, "12", "березень 2025 — лютий 2026"],
  ["два роки, вибрано усе", "0", two, "0", "квітень 2024 — лютий 2026"],
  ["три місяці, не вибирали", null, days, "0", "листопад 2025 — лютий 2026"],
]) {
  const [text, , html] = grow(saved, list);
  if (pressed(html) !== want || !text.includes(months)) {
    bad.push(`«Як росте», ${name}: вікно ${pressed(html)}, чекали ${want} (${months}) | ${text.slice(0, 160)}`);
  }
  const own = rangeCut(list, "oi.position.range");
  if (pressed(own.seg) !== "0" || own.points.length !== list.length) bad.push(`«Як росло» позиції, ${name}: не вся історія`);
}
const below = plain(chartBlockHTML({ summary: { xirr: { UAH: 12.19, USD: 3.95 } } }, days));
if (!below.includes("Внесено цього місяця: 510,00 $")) bad.push(`внесене місяця: ${below.slice(0, 400)}`);
// «Дохідність за фактом» на «Позиціях» — усі валюти разом, і назви мусять різнитись.
if (!below.includes("XIRR по валютах: ₴ 12,19% · $ 3,95%")) bad.push(`дохідність по валютах: ${below.slice(-200)}`);
// Доки річної ставки немає — результат, теж по валютах. А «уся історія» — від першого
// знімка: купівлі першого дня й першого лютого в ній немає.
globalThis.localStorage = { getItem: (k) => (k === "oddinvest.planRange" ? "all" : null) };
const early = plain(chartBlockHTML({ summary: { realized: { UAH: { gain: 8, gain_pct: 1, money_days: 5, min_days: 30 } } } }, days));
if (!early.includes("Результат по валютах: 8,00 ₴ · 1,00%")) bad.push(`результат по валютах: ${early.slice(-200)}`);
if (!early.includes("Внесено за всю історію знімків: 2,00 $")) bad.push(`внесене від першого знімка: ${early.slice(0, 400)}`);

if (bad.length) console.log(`ЗНАК ЗАГУБЛЕНО:\n  ${bad.join("\n  ")}`);
process.exit(bad.length ? 1 : 0);
