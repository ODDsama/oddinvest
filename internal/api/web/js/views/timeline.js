// «Машина часу»: одна стрічка від першої покупки до мети, по якій можна
// їздити — пальцем по графіку, повзунком, кнопкою або стрибком до події.
//
// АРИФМЕТИКИ ТУТ НЕМАЄ. GET /api/timeline віддає кожен місяць готовим —
// вартість, внесене, наросле, склад і події (engine/timeline.go); сторінка
// лише вибирає, який показати.
//
// «Як росте» й «Прогноз капіталу» лишаються: там докладний розбір минулого і
// припущень майбутнього, тут — рух між ними.

import {
  esc, uah0, signedUAH, pct, compact, humanMonths, monthYear, dayMonth, TODAY_FX,
} from "../format.js";
import { tile, empty, legend } from "../components.js";
import { range } from "../fields.js";
import { infoBtn } from "../info.js";
import { KIND_GROUP } from "../constants.js";
import { pref, setPref } from "../uistate.js";
import { fluid, fitCharts, svgBandLine, moveBandMark } from "../charts.js";
import { sym, currency } from "../currency.js";
import { current } from "../portfolio.js";

const TITLE = `Машина часу ${infoBtn("time")}`;
// Уся стрічка — за стільки мілісекунд, хоч скільки в ній місяців.
const PLAY_MS = 12000;

// Кольори — ті самі, що в цих сутностей на «Як росте» й у прогнозі.
const BAND = {
  bonds: { label: KIND_GROUP.bonds, color: "var(--oi-series-nominal)" },
  funds: { label: KIND_GROUP.funds, color: "var(--oi-series-funds)" },
  npf: { label: KIND_GROUP.npf, color: "var(--oi-series-npf)" },
  deposits: { label: KIND_GROUP.deposits, color: "var(--oi-series-deposits)" },
  new: { label: "Реінвест і внески", color: "var(--oi-series-invested)" },
  outside: { label: "Резерв і цілі", color: "var(--oi-series-reserve)" },
};

// Кольори — ті самі, що у «Звідки взялось» на «Як росте».
const ORIGIN = {
  put: { label: "Внесено", color: "var(--oi-series-invested)" },
  grown: { label: "Наросло", color: "var(--oi-series-plan)" },
};

// Чим зафарбовано графік. Числа під ним показують обидва розрізи завжди.
const AREA_KEY = "oi.time.areas";
const AREAS = { origin: "Внесено й наросло", kinds: "За видами" };
// Що далі з місячним внеском: рахує сервер, тож перемикання — новий запит.
const CONTRIB_KEY = "oi.time.contrib";
const CONTRIBS = { flat: "Внесок сталий", indexed: "Росте разом із курсом" };

// Порядок подій — із сервера: спершу рубежі, далі рухи за сумою.
const EVENT = {
  added: (e) => ["Внесено", e.label],
  removed: (e) => ["Повернулось", e.label],
  payout: (e) => ["Виплата", e.label],
  moved: (e) => ["Переведено в резерв", e.label],
  drawn: (e) => ["З резерву", e.label],
  matures: (e) => ["Погашення", e.label],
  debt: (e) => ["Останній платіж", e.label],
  milestone: (e) => ["Проміжна ціль", e.label],
  goal: () => ["Мета капіталу", ""],
  freedom: () => ["Дохід покриває життя", ""],
};
const LANDMARK = ["milestone", "goal", "freedom"];
const EVENTS_SHOWN = 8;

let data = null;
let root = null;
let at = 0;
let date = "";  // вибраний день: сторінка перемальовується, а вибір лишається
let scope = ""; // чий це вибір: портфель і валюта звітності
let playing = 0;
let near = false;

/** Смуги графіка. Без темпу внесків наперед немає, лишаються види. */
const areas = () => (data.origin.length && pref(AREA_KEY, Object.keys(AREAS), "origin") === "origin"
  ? data.origin.map((b) => ({ ...ORIGIN[b.key], values: b.values }))
  : data.bands.map((b) => ({ ...BAND[b.key], values: b.values })));
const contrib = () => pref(CONTRIB_KEY, Object.keys(CONTRIBS), "flat");

const segHTML = (label, attr, items, on) => `<div class="seg" role="group" aria-label="${label}">${
  Object.keys(items).map((k) =>
    `<button type="button" ${attr}="${k}" aria-pressed="${k === on}">${items[k]}</button>`).join("")}</div>`;

const last = () => data.points.length - 1;
/** Край видимої частини. «Ближче» — минуле й стільки ж уперед: за далекої
 *  мети кілька років історії на всій стрічці — вузька смужка. */
const nearEnd = () => Math.min(last(), data.today + Math.max(24, data.today));
const end = () => (near ? nearEnd() : last());

/** Рубежі, до яких є сенс стрибати: {i, label}. */
function jumps() {
  const out = [{ i: 0, label: "Початок" }, { i: data.today, label: "Сьогодні" }];
  data.points.forEach((p, i) => p.events.filter((e) => LANDMARK.includes(e.kind)).forEach((e) => {
    const [what, name] = EVENT[e.kind](e);
    out.push({ i, label: name || (e.kind === "milestone" ? uah0(e.amount) : what) });
  }));
  return data.today ? out : out.slice(1);
}

function whenText(p) {
  if (at === data.today) return `Сьогодні · ${dayMonth(p.date)}`;
  return at < data.today ? `Було · кінець місяця, ${monthYear(p.date)}`
    : `Буде через ${humanMonths(at - data.today)} · ${monthYear(p.date)}`;
}

const sub = (t) => `<div class="sub-xs">${t}</div>`;

/** Головне число — над графіком, і завжди тієї самої висоти: інакше графік
 *  стрибав би під пальцем, щойно перетнеш сьогодні чи місяць, з якого почався
 *  резерв. Другий рядок — число, яким міряють мету: без нього під великими
 *  94 тисячами стояла б «Мета капіталу 61» і читалась би як помилка. */
function heroHTML() {
  const p = data.points[at];
  const rest = !hasOutside() ? ""
    : sub(p.portfolio === p.value ? "&nbsp;" : `без резерву й цілей — ${uah0(p.portfolio)}`);
  return tile(whenText(p), uah0(p.value), sub(at > data.today ? TODAY_FX
    : at < data.today ? "у грошах того дня" : "увесь капітал, разом із резервом і цілями") + rest, { hero: true });
}

function readHTML() {
  const p = data.points[at];
  const future = at > data.today;
  return (future && !data.pace ? "" : tile("Внесено", uah0(p.put), sub("куплене мінус усе, що повернулось"))
      + tile("Наросло", signedUAH(p.grown),
        sub(p.grown_pct == null ? "від самого початку" : `${pct(p.grown_pct, 0)} усієї вартості`), { tone: p.grown < 0 ? "t-warn" : "" }))
    + (future
      ? tile("Приноситиме", `${uah0(p.income)}<span class="muted fine">/міс</span>`, sub("не проїдаючи тіла"))
      : tile("Отримано виплат", p.income ? uah0(p.income) : "—", sub("за місяць: купони, відсотки, дивіденди")))
    + (p.high > 0 ? tile("Гірший … кращий ринок", `${compact(p.low)} … ${compact(p.high)} ${sym()}`,
      sub("той самий темп")) : "");
}

const row = (name, sum) => `<li><span>${name}</span><b>${sum}</b></li>`;

function mixHTML() {
  const rows = data.bands.filter((b) => b.values[at]).map((b) =>
    row(`<i class="swatch" style="--oi-c:${BAND[b.key].color}"></i>${esc(BAND[b.key].label)}`, uah0(b.values[at])));
  return `<h3>З чого складається</h3>${rows.length ? `<ul class="sum-list">${rows.join("")}</ul>`
    : `<div class="note">Ще нічого.</div>`}`;
}

function eventsHTML() {
  const list = data.points[at].events;
  const rows = list.slice(0, EVENTS_SHOWN).map((e) => {
    const [what, name] = EVENT[e.kind](e);
    return row(`${what}${name ? ` <span class="muted">· ${esc(name)}</span>` : ""}`, e.amount ? uah0(e.amount) : "");
  });
  if (list.length > EVENTS_SHOWN) rows.push(row(`<span class="muted">і ще ${list.length - EVENTS_SHOWN}</span>`, ""));
  return `<h3>Що ${at < data.today ? "сталося" : at > data.today ? "станеться" : "цього місяця"}</h3>
    ${rows.length ? `<ul class="sum-list">${rows.join("")}</ul>`
    : `<div class="note">${at > data.today ? "Нічого з відомого наперед." : "Жодного руху."}</div>`}`;
}

/** Лінія без резерву й цілей: на ній стоять мета й проміжні цілі. Немає
 *  відкладеного — немає й другої лінії. Колір — світлий, як у самої вартості:
 *  сірий зливався зі смугою «Резерв і цілі», межею якої вона й іде. */
const PORTFOLIO = { label: "Без резерву й цілей", color: "var(--oi-text)", dash: "4 3" };
const hasOutside = () => data.points.some((p) => p.portfolio !== p.value);
const legendHTML = () => legend([...areas(), hasOutside() && PORTFOLIO]);

/** Підписи осі: роки на січнях із кроком під ширину й «сьогодні». */
function axis(w) {
  const pts = data.points.slice(0, end() + 1);
  const n = pts.length;
  const room = Math.ceil(n * 64 / w); // скільки точок займає підпис
  const step = [1, 2, 5, 10].find((s) => s * 12 >= room) || 10;
  return pts.map((p, i) => {
    if (i === data.today) return "сьогодні";
    const [y, m] = p.date.split("-");
    return m === "01" && +y % step === 0 && Math.abs(i - data.today) > room ? y : "";
  });
}

function drawChart(w, h) {
  const pts = data.points.slice(0, end() + 1);
  const value = pts.map((p) => p.value);
  const dots = pts.flatMap((p, i) =>
    (p.events.some((e) => LANDMARK.includes(e.kind)) ? [{ i, v: p.portfolio }] : []));
  const lines = [{ color: "var(--oi-text)", values: value }];
  if (hasOutside()) lines.push({ ...PORTFOLIO, values: pts.map((p) => p.portfolio) });
  return svgBandLine(axis(w), {}, lines, 0, {
    W: w, H: h, hits: true, mark: at, split: data.today, dots,
    areas: areas().map((b) => ({ color: b.color, values: b.values.slice(0, pts.length) })),
  });
}

function setNear(on) {
  near = on;
  root.querySelector("[data-time-near]").textContent = on ? "Уся стрічка" : "Ближче";
  root.querySelector('input[name="time_at"]').max = String(end());
  fitCharts(root);
}

function show(i) {
  at = Math.max(0, Math.min(last(), i));
  date = data.points[at].date;
  if (at > end()) setNear(false);
  root.querySelector("[data-time-hero]").innerHTML = heroHTML();
  root.querySelector("[data-time-read]").innerHTML = readHTML();
  root.querySelector("[data-time-mix]").innerHTML = mixHTML();
  root.querySelector("[data-time-events]").innerHTML = eventsHTML();
  const slider = root.querySelector('input[name="time_at"]');
  slider.value = String(at);
  slider.setAttribute("aria-valuetext", `${monthYear(date)}: ${uah0(data.points[at].value)}`);
  root.querySelectorAll("[data-jump]").forEach((b) =>
    b.setAttribute("aria-pressed", String(+b.dataset.jump === at)));
  moveBandMark(root.querySelector(".time-chart svg"), at);
}

function stop() {
  cancelAnimationFrame(playing);
  playing = 0;
  const b = root.querySelector("[data-time-play]");
  if (b) b.textContent = "▶ Програти";
}

function play() {
  if (playing) { stop(); return; }
  const from = at >= end() ? 0 : at, to = end();
  const btn = root.querySelector("[data-time-play]");
  btn.textContent = "❚❚ Пауза";
  let start = 0;
  const tick = (t) => {
    // Сторінку закрили чи перемалювали посеред руху — далі рухати нічого.
    if (!btn.isConnected) { playing = 0; return; }
    start = start || t;
    const i = Math.min(to, from + Math.floor((t - start) / PLAY_MS * to));
    if (i !== at) show(i);
    if (at >= to) { stop(); return; }
    playing = requestAnimationFrame(tick);
  };
  playing = requestAnimationFrame(tick);
}

/** Їздити по самому графіку: натиснути й тягнути. Смуга влучання під
 *  пальцем знає свою точку, тож рахувати координат не треба. */
function wireDrag(box) {
  const pick = (e) => {
    const hit = box.getRootNode().elementFromPoint(e.clientX, e.clientY);
    const i = hit && hit.closest(".time-chart") && hit.dataset.i;
    if (i != null) show(+i);
  };
  box.addEventListener("pointerdown", (e) => { stop(); pick(e); });
  box.addEventListener("pointermove", (e) => { if (e.buttons) pick(e); });
}

export async function drawTimeline(ctx, main) {
  cancelAnimationFrame(playing);
  playing = 0;
  data = await ctx.soft(`timeline?contrib=${contrib()}`, null);
  root = main;
  if (!data || !data.points.length) {
    main.innerHTML = `<div class="card"><h2 class="h-row">${TITLE}</h2>${empty("", data
      ? "Стрічка починається з першої покупки. Щойно вона зʼявиться, тут буде і минуле, і прогноз."
      : "Бекенд не віддав розрахунок.")}</div>`;
    return;
  }
  const here = `${current()}/${currency()}`;
  // Перемикач внеску може вкоротити стрічку (мета ближча): вибраний за її
  // краєм місяць стає на край, а не скидається на сьогодні.
  const kept = here !== scope ? -1
    : date > data.points[last()].date ? last() : data.points.findIndex((p) => p.date === date);
  scope = here;
  at = kept >= 0 ? kept : data.today;
  near = near && nearEnd() < last() && at <= nearEnd();
  main.innerHTML = `<div class="card">
    <h2 class="h-row">${TITLE}</h2>
    <div class="tiles flush" data-time-hero></div>
    ${data.pace ? `<div class="time-segs">${
    segHTML("Чим зафарбувати графік", "data-time-area", AREAS, pref(AREA_KEY, Object.keys(AREAS), "origin"))}${
    segHTML("Місячний внесок далі", "data-time-contrib", CONTRIBS, contrib())}</div>` : ""}
    <div class="time-chart">${fluid(drawChart, { cls: "xtall" })}</div>
    <div class="time-ctl"><button type="button" data-time-play>▶ Програти</button>
      ${range("time_at", "Час", { max: last(), value: at })}
      <button type="button" class="quiet" data-time-near${
  nearEnd() < last() ? "" : " hidden"}>Ближче</button></div>
    <div data-time-legend>${legendHTML()}</div>
    <div class="seg time-jumps" role="group" aria-label="Перейти до">${jumps().map((j) =>
    `<button type="button" data-jump="${j.i}">${esc(j.label)}</button>`).join("")}</div>
    <div class="tiles flush" data-time-read></div>
    <div class="time-cols"><div data-time-mix></div><div data-time-events></div></div>
    ${data.pace ? "" : `<div class="sub">За пів року нових грошей не додалось, тож майбутнє стоїть на тому, що вже є, і на плані доходу.</div>`}
    ${data.missing.length ? `<div class="sub">Без ${esc(data.missing.join(", "))}: цих паперів немає в
      довіднику НБУ, і вартість по днях порахувати нема з чого.</div>` : ""}
  </div>`;
  setNear(near);
  show(at);
  main.querySelector('input[name="time_at"]').addEventListener("input", (e) => { stop(); show(+e.target.value); });
  main.querySelector("[data-time-play]").addEventListener("click", play);
  main.querySelector("[data-time-near]").addEventListener("click", () => {
    stop();
    const on = !near;
    if (on && at > nearEnd()) show(data.today);
    setNear(on);
  });
  main.querySelectorAll("[data-jump]").forEach((b) =>
    b.addEventListener("click", () => { stop(); show(+b.dataset.jump); }));
  main.querySelectorAll("[data-time-area]").forEach((b) => b.addEventListener("click", () => {
    setPref(AREA_KEY, b.dataset.timeArea);
    main.querySelectorAll("[data-time-area]").forEach((x) => x.setAttribute("aria-pressed", String(x === b)));
    main.querySelector("[data-time-legend]").innerHTML = legendHTML();
    fitCharts(main);
  }));
  main.querySelectorAll("[data-time-contrib]").forEach((b) => b.addEventListener("click", () => {
    setPref(CONTRIB_KEY, b.dataset.timeContrib);
    drawTimeline(ctx, main);
  }));
  wireDrag(main.querySelector(".time-chart"));
}
