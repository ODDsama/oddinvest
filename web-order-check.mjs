// Чи стоїть на сторінці першим те, заради чого її відкрили. Тільки для CI й
// `make ui`.
//
// «Позиції» починались із дванадцяти плиток, а «Стратегія» — з анкети: таблиця
// й частки були на третьому екрані телефона. Порядок карток — це порядок рядків
// у шаблоні, жодна інша перевірка його не бачить, і повернутись назад він може
// однією правкою. Поруч — друге, що псується так само тихо: те саме число двічі
// на одній сторінці.
//
// Дані вигадані, і всі суми різні навмисно: повтор тоді — справді повтор. Файл
// лежить у корені репозиторію, а не поруч із модулями, з тієї ж причини, що й
// css-tokens-check.mjs: internal/api/web цілком вшивається в бінарник
// директивою `//go:embed web`.

import { strategy } from "./internal/api/web/js/views/policy-view.js";
import { positions } from "./internal/api/web/js/views/portfolio-view.js";
import { balancerCard } from "./internal/api/web/js/views/balancer.js";
import { concentrationCard, marketCurveCard } from "./internal/api/web/js/views/risk.js";
import { ANCHORS } from "./internal/api/web/js/routes.js";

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
const not = (what, text, no) => { if (text.includes(no)) bad.push(`${what}: є «${no}»`); };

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

// Портфель у мінусі: плитка мовчала, а подробиці під таблицею на неї посилались.
has("дохідність у мінусі", textOf(await positionsPage({ ...summary, blended_yield_pct: -0.4, blended_yield_real_pct: -0.6 })),
  "Дохідність портфеля i -0,4%");

// Порожній портфель: над «Тут ще порожньо» стояв ряд нулів.
const none = await positionsPage({ capital_uah: 0, invested_uah: 0, nominal_uah_eq: 0, accrued_uah: 0 }, { positions: [], lots: [], sales: [], deposits: [] });
if (tiles(none) || none.includes("yield-more")) bad.push("«Позиції» без жодного запису показують нулі");

// --- «Стратегія» ---

async function strategyPage(settings, s = {}) {
  const main = fakeMain();
  await strategy({ summary: s, api: async (_, path) => (path === "settings" ? settings : []) }, main);
  return main.innerHTML;
}
// Рівно набір «Спершу резерв» із невеликою часткою НПФ.
const CUSHION = {
  usd_target_share_pct: "20", eur_target_share_pct: "", target_bonds_pct: "85", target_funds_pct: "10",
  target_deposits_pct: "", target_npf_pct: "5", limit_isin_pct: "25", limit_broker_pct: "50", limit_year_pct: "40",
  reserve_target_months: "6", reserve_fill_share_pct: "40", reserve_liquid_months: "", reserve_max_term_months: "",
  reserve_fill_from: "any", reinvest_rank: "plan",
};
const state = {
  usd_share_pct: 38.6, eur_share_pct: 5.8, npf: [],
  funds: [{ fund: "Фонд А", qty: 5, market_value: 100 }, { fund: "Фонд Б", qty: 0, close_date: "2029-07-26" }],
  concentration: [
    { dimension: "year", key: "2027", share_pct: 48.02, limit_pct: 40, over_uah: 339 },
    { dimension: "isin", key: "UA4000000001", label: "Середньострокові", share_pct: 31.4, limit_pct: 25, over_uah: 90 },
    { dimension: "isin", key: "fund:Фонд А", label: "Фонд А", share_pct: 27.5, limit_pct: 25, over_uah: 20 },
    { dimension: "broker", key: "nord", share_pct: 44.4, limit_pct: 50 }],
};
const full = await strategyPage(CUSHION, state);
inOrder("«Стратегія»", full, ["Зараз стоїть", 'id="goalForm"', 'id="milestoneForm"', 'id="sharesForm"', 'id="limitsForm"',
  "Підібрати готовий набір", "data-answer=", "data-compare", "data-preset="]);
if (!/<details class="disclosure" data-fold="strategy-sets">/.test(full)) bad.push("«Стратегія»: анкета розгорнута, хоч частки задано");
const said = textOf(full);
has("рядок стану", said, "Зараз стоїть «Спершу резерв» з невеликою часткою НПФ");
has("рядок стану", said, "Питання про замок до 50 років лишилось без відповіді");
has("ліміти", said, "Зараз понад ліміт: погашення 2027 року — 48,0% , UA4000000001 — 31,4% , Фонд А — 27,5% ·");
if (!/Зараз понад ліміт[\s\S]*?href="#\/portfolio\/all\/limits"/.test(full)) bad.push("ліміти: посилання веде не до «Меж і строків»");
has("анкета", said, "1 різний папір ОВДП, 1 фонд");
not("анкета", said, "Фонд Б");
if (said.split("38,6%").length !== 2) bad.push(`анкета: «38,6%» ${said.split("38,6%").length - 1} рази`);

// Картка без лімітів кличе їх задати, а «Скільки платить ринок» — порівняти зі своєю
// дохідністю: назване мусить стояти там, куди кличуть.
const ask = concentrationCard({ summary: {} });
if (!textOf(ask).includes("в «Стратегії», картка «Ліміти концентрації»") || !ask.includes('href="#/policy/strategy/main"')
  || !/<h2[^>]*>Ліміти концентрації/.test(full)) bad.push("«Концентрація» без лімітів: не каже, де їх задати");
const market = marketCurveCard({}, [{ currency: "UAH", bucket: "1y", pct: 16.4, date: "2026-12-01" }]);
if (!market.includes('href="#/portfolio/all/positions">«Позиціях»')) bad.push("«Скільки платить ринок»: не веде до власної дохідності");
has("«Позиції», те, з чим порівнюють", page, "Дохідність портфеля");

const calm = textOf(await strategyPage({ ...CUSHION, strategy_answers: "" }, { ...state, concentration: [] }));
not("усе в межах", calm, "понад ліміт:");

// Слова про поділ — ті самі, що в повзунка «Балансира»; порожнє там означає 100.
for (const [saved, want] of [["", "туди, де бракує ·"], ["100", "туди, де бракує ·"], ["60", "на 60% туди, де бракує ·"], ["0", "рівно за частками ·"]]) {
  has(`поділ «${saved}»`, textOf(await strategyPage({ ...CUSHION, split_level_pct: saved })), `Нові гроші діляться: ${want} змінити в Балансирі`);
}
if (!full.includes('href="#/portfolio/all/structure/balancer">змінити в Балансирі')) bad.push("поділ: посилання веде не в «Балансир»");

// Порожній портфель приходить саме по набір: секція відкрита, і памʼять про неї
// окрема — інакше застосований набір лишив би її розгорнутою.
const fresh = await strategyPage({ usd_target_share_pct: "", eur_target_share_pct: "0" });
if (!/<details class="disclosure" data-fold="strategy-first" open>/.test(fresh)) bad.push("«Стратегія» без часток: анкета згорнута");
has("без часток", textOf(fresh), "Часток ще не задано");
not("без часток", textOf(fresh), "Нові гроші діляться");
not("частка виду нуль", textOf(await strategyPage({ usd_target_share_pct: "20", target_npf_pct: "0" })), "Нові гроші діляться");
// Набір, узятий під збір резерву, сам каже, що своє зробив.
const over = { ...CUSHION, target_bonds_pct: "90", target_npf_pct: "" };
const spent = textOf(await strategyPage(over, { reserve: { uah: 9100, target_uah: 9000 } }));
has("резерв зібрано", spent, "Набір «Спершу резерв» своє відпрацював Резерв зібрано: 9 100,00 ₴ при цілі 9 000,00 ₴.");
not("резерв зібрано", spent, "Зараз стоїть");
has("набір стоїть", textOf(await strategyPage(over)), "Зараз стоїть «Спершу резерв» Усі пʼятнадцять налаштувань такі, як у наборі.");
has("свої числа", textOf(await strategyPage({ ...CUSHION, target_funds_pct: "11" })), "Налаштування свої — з готовим набором не збігаються");

// Кнопка в рядку стану мусить розкрити секцію й довести до питання: сама секція
// згорнута внизу, і без цього «Відповісти» виглядала б зламаною.
async function pressState(settings) {
  const went = [], asked = [], button = { dataset: {}, addEventListener: (_, fn) => { button.press = fn; } };
  const spot = (name) => ({ scrollIntoView: () => went.push(name), focus() {} });
  const box = { open: false, querySelector: spot, firstElementChild: spot("початок") };
  const main = {
    set innerHTML(html) { button.dataset.openSets = html.match(/data-open-sets="([^"]*)"/)[1]; },
    querySelector: (q) => (q.startsWith("[data-fold") ? box : null),
    querySelectorAll: (q) => { asked.push(q); return q === "[data-open-sets]" ? [button] : []; },
  };
  await strategy({ summary: {}, api: async (_, path) => (path === "settings" ? settings : []) }, main);
  button.press();
  return { open: box.open, went: went.join(), remembers: asked.includes("[data-fold]") };
}
const asks = await pressState(CUSHION);
if (!asks.open || !asks.went.includes("lock50")) bad.push(`«Відповісти» не веде до запитання про замок: ${JSON.stringify(asks)}`);
if (!asks.remembers) bad.push("«Стратегія» не памʼятає, що анкету розгорнули чи згорнули");
const shows = await pressState({ ...CUSHION, target_funds_pct: "11" });
if (!shows.open || shows.went !== "початок") bad.push(`«Готові набори» не веде до початку секції: ${JSON.stringify(shows)}`);

// Адреса «Балансира» веде до його заголовка — він мусить бути на сторінці.
if (!balancerCard().includes(`id="${ANCHORS.balancer.slice(1)}"`)) bad.push(`«Балансир»: немає місця ${ANCHORS.balancer}, куди веде посилання`);

if (bad.length) console.log(`ПОРЯДОК НА СТОРІНКАХ:\n  ${bad.join("\n  ")}`);
process.exit(bad.length ? 1 : 0);
