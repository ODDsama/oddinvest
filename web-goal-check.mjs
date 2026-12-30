// Чи каже сторінка мети те, що є, у кожному стані. Тільки для CI й `make ui`.
//
// Та сама лінія прогнозу стоїть то на темпі, то на плані доходу, то на внеску,
// підібраному під саму мету, — і зветься щоразу інакше. Підписи, легенди й
// посилання тут — звичайні рядки: синтаксису вони не ламають, а «План: 292 тис.»
// при плані на девʼять відсотків потрібного прожив пів року.
//
// Дані вигадані. Файл лежить у корені репозиторію, а не поруч із модулями, з
// тієї ж причини, що й css-tokens-check.mjs: internal/api/web цілком вшивається
// в бінарник директивою `//go:embed web`.

import { fitCharts } from "./internal/api/web/js/charts.js";
import { sensitivityHTML } from "./internal/api/web/js/views/forecast.js";
import { goal } from "./internal/api/web/js/views/plan-view.js";

const row = (key, more) => ({ key, label: key, by_currency: [], amount: 300000, goal_pct: 30,
  goal_months: 80, goal_date: "2033-08-15", required_total_monthly: 20000, ...more });

// Мета мільйон за три роки: план дає 2 000 із потрібних 20 000, у папери йде 5 000.
const summary = (more = {}) => ({
  plan_provides_uah: 2000, actual_monthly_uah: 6000, actual_invest_monthly_uah: 5000, actual_months: 6,
  forecast: { date: "2029-12-31", months: 36, goal_amount: 1000000, contrib_plan: 18000,
    rows: [row("realistic"), row("actual", { contrib_monthly: 5000 })],
    curve: { step_months: 3, points: [{ month: 0, plan: 100000, actual: 100000 }, { month: 36, plan: 1000000, actual: 300000 }] } },
  capital_milestones: [{ id: 1, name: "Перша сходинка", amount_uah: 200000, amount_native: 200000, currency: "UAH",
    due_date: "2027-12-31", months_left: 12, done_pct: 50, plan_months: 60, plan_date: "2031-12-31", actual_months: 20, actual_date: "2028-08-31" }],
  income_12m: [{ month: "2027-02", amount: 900 }],
  ...more,
});

const outlook = (more = {}) => ({
  scope: "portfolio", start: 100000, sleeves: [], pace: { monthly: 6000, invest: 5000, aside: 1000, months: 6, bars: [] },
  points: Array.from({ length: 361 }, (_, m) => ({ month: m, date: `${2026 + Math.floor((m + 11) / 12)}-${String((m + 11) % 12 + 1).padStart(2, "0")}-28`,
    amount: 100000 + m * 5500, contributed: 100000 + m * 5000, gain: m * 500, low: 1, high: 2, plan: 100000 + m * 25000, income: m, income_plan: m * 4 })),
  ...more,
});

/** Сторінка так, як її збирає goal(): HTML і видимий текст. */
async function page(s, o) {
  const main = { innerHTML: "", querySelectorAll: () => [] };
  await goal({ summary: s, soft: async (path) => (path.startsWith("outlook") ? o
    : path === "goal-shift" ? { now: { state: "date", month: "2033-08-01" }, rows: [] } : null) }, main);
  return { html: main.innerHTML, text: main.innerHTML.replace(/<[^>]*>/g, " ").replace(/\s+/g, " ") };
}

/** Графік прогнозу, намальований: рамка лишається порожньою, доки fitCharts не
 *  дізнається її ширину. */
function chart(p) {
  const id = (p.html.match(/class="chart-frame tall" data-chart="([^"]+)"/) || [])[1];
  const box = { dataset: { chart: id }, innerHTML: "", getBoundingClientRect: () => ({ width: 800, height: 300 }),
    closest: () => null, querySelectorAll: () => [] };
  fitCharts({ querySelectorAll: () => [box] });
  return {
    dots: [...box.innerHTML.matchAll(/<circle cx="([^"]+)" cy="([^"]+)" r="4" fill="var\(--oi-text\)"/g)].map((m) => `${m[1]},${m[2]}`),
    need: ((box.innerHTML.match(/<polyline points="([^"]+)"[^>]*stroke-dasharray="5 3"/) || [])[1] || "").split(" "),
    goalLine: box.innerHTML.includes('stroke-dasharray="2 4"'),
  };
}

const bad = [];
const has = (what, p, want) => { if (!p.text.includes(want)) bad.push(`${what}: немає «${want}»`); };
const not = (what, p, no) => { if (p.text.includes(no)) bad.push(`${what}: є «${no}»`); };

const full = await page(summary(), outlook());
// Мета й проміжна ціль стоять на самому графіку, а «скільки треба» приходить
// рівно в мету й далі не йде: за десять років вона притиснула б темп до осі.
const { dots, need, goalLine } = chart(full);
if (!goalLine || dots.length !== 2 || need.length !== 37 || need.at(-1) !== dots[0]) {
  bad.push(`графік прогнозу: лінія мети ${goalLine}, точки ${dots.join(" ")}, «треба» — ${need.length} точок до ${need.at(-1)}`);
}
const order = ["План", "Чи зсувається дата мети", "Скільки треба вносити", "Проміжні цілі", "Прогноз капіталу", "Пасивний дохід"];
const at = order.map((t) => full.html.search(new RegExp(`<h2[^>]*>\\s*(<span>)?${t}`)));
if (at.some((x, i) => x < 0 || i && x < at[i - 1])) bad.push(`порядок карток: ${order.map((t, i) => `${t} ${at[i]}`).join(", ")}`);
for (const gone of ["Крива капіталу", "Дохід по місяцях"]) not("сторінка мети", full, gone);
has("прогноз", full, "мета й проміжні цілі");
const all = await page(summary(), outlook({ scope: "all" }));
not("«Усі гроші»", all, "мета й проміжні цілі");
if (chart(all).dots.length) bad.push("«Усі гроші»: на графіку точки сум, яких так не міряють");

// Лінія points[].plan: у мету вона приходить лише разом із «Бракує», і планом
// тоді не є. Планом доходу зветься там, де на ньому справді стоїть.
const NEED = "якщо вносити скільки треба", PLAN = "за планом доходу";
const noPace = { actual_monthly_uah: 0, actual_invest_monthly_uah: 0 };
const indep = { independence: { target_uah: 9000, plan_months: 90, plan_date: "2034-06-15", actual_months: 200, actual_date: "2043-08-15" } };
const lineName = async (what, s, o, want, never) => {
  const p = await page({ ...s, ...indep }, o);
  // Легенда прогнозу, легенда доходу й рядок «коли дохід покриє».
  const n = p.text.split(want).length - 1;
  if (n < 3) bad.push(`${what}: «${want}» ${n} рази, а місць щонайменше три`);
  not(what, p, never);
  if (never === NEED) not(what, p, "не спинятись після мети");
  if (/за планом (?!доходу)|якби за планом/.test(p.text)) bad.push(`${what}: лінія зветься просто «за планом»`);
};
await lineName("мета й темп", summary(), outlook(), NEED, PLAN);
// На капіталі ця лінія на меті закінчується, а дохід рахують із внесків, що йдуть і
// далі: одна назва на двох сусідніх картках означала б два різні числа.
{
  const text = (await page({ ...summary(), ...indep }, outlook())).text;
  const [capital, income] = text.split(/Пасивний дохід i /);
  const ON = `${NEED} і не спинятись після мети`;
  const count = (t, what) => t.toLowerCase().split(what).length - 1;
  // Плитка, легенда й рядок «коли дохід покриє»; лапками названо лінію капіталу.
  if (count(income, ON) !== 3 || count(income, NEED) !== 4) bad.push(`дохід: «${ON}» ${count(income, ON)} рази, «${NEED}» ${count(income, NEED)}`);
  if (count(capital, "не спинятись")) bad.push("прогноз капіталу: лінія там на меті й закінчується, а назва каже інше");
  if (!income.includes(`лінія «${NEED}» там спиняється на меті`)) bad.push("дохід: «На чому засновано» не каже, що внески йдуть і далі");
}
await lineName("мета без темпу", summary(noPace), outlook({ why: "Нових грошей не додалось." }), PLAN, NEED);
await lineName("темп без мети", { ...summary(), forecast: undefined, capital_milestones: [] }, outlook(), PLAN, NEED);
await lineName("ні мети, ні плану", { ...summary(), forecast: undefined, plan_provides_uah: 0, capital_milestones: [] },
  outlook(), "без нових внесків", NEED);

// Усе відкладене йде в резерв, у папери — нічого. «Знизити мету» до того, що
// назбирає саме вже куплене, — не порада; порада — з чого почати.
const lever = (share, months, date) => ({ lever: "contrib", value: 20000 * share, value_uah: 20000 * share, delta_uah: 20000 * share,
  goal_months: months, goal_date: date, amount_uah: 1000000 * share, goal_pct: 100 * share });
const idle = { ...summary({ actual_monthly_uah: 1000, actual_invest_monthly_uah: 0 }),
  sensitivity: { base_from: "actual", base_contrib_uah: 0, base_goal_months: 0, base_goal_pct: 1, goal_uah: 1000000,
    rows: [lever(0.25, 130, "2037-10-15"), lever(0.5, 70, "2032-10-15"), lever(1, 36, "2029-12-15")] } };
const verdict = await page(idle, outlook());
has("вердикт без внесків", verdict, "Якщо вкладати туди 5 000 ₴/міс, мета збереться до жовтня 2037");
not("вердикт без внесків", verdict, "знизити мету");
// А куплене, що збирає майже всю мету, відповідає саме: чверть внеску дати не
// зрушує, тож радити її нема чого.
const near = await page({ ...idle, sensitivity: { ...idle.sensitivity, base_goal_pct: 94, base_goal_months: 47,
  base_goal_date: "2030-11-15", rows: [lever(0.25, 47, "2030-11-15"), lever(1, 36, "2029-12-15")] } }, outlook());
has("майже зібрана мета", near, "посунути дедлайн на 11 місяців (до 15 листопада 2030) · знизити мету до 300 000 ₴");
not("майже зібрана мета", near, "Якщо вкладати туди");
const card = { text: sensitivityHTML({ summary: idle }).replace(/<[^>]*>/g, " ").replace(/\s+/g, " ") };
has("«Що зрушить мету» без внесків", card, "+5 000 ₴/міс жовтень 2037");
not("«Що зрушить мету» без внесків", card, "0 ₴/міс.");

// Поле «Достатній дохід» стоїть у «Стратегії» разом із метою, а посилання вело в
// «Припущення»: сторінка жива, поля на ній немає, і скарги теж.
if (!full.html.includes('href="#/policy/strategy/main">достатній дохід')) bad.push("«достатній дохід» веде не до свого поля");

// Порожній портфель: форма, до якої кличе картка, — на іншій сторінці.
const blank = await page({}, null);
has("порожній план", blank, "Заведи перше джерело доходу — і побачиш");
if (!/href="#\/plan\/inflow\/main\/planflow">Додати джерело доходу/.test(blank.html)) bad.push("порожній план: до форми джерела доходу посилання немає");

if (bad.length) console.log(`СТОРІНКА МЕТИ:\n  ${bad.join("\n  ")}`);
process.exit(bad.length ? 1 : 0);
