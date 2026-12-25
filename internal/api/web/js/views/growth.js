// «Як росте»: чим портфель був кожного дня і ЩО змінилось відтоді.
//
// Крива капіталу по днях стояла тут і раніше, але лише показувала смуги:
// «виросло» видно, а скільки з того вніс сам і куди воно пішло — рахуй
// оком. Тепер головне — порівняння: день вибирають дотиком до графіка чи
// повзунком, і під ним стоїть відповідь.
//
// АРИФМЕТИКА ТУТ Є, І ВОНА РІВНО ОДНА: різниця двох днів того самого ряду й
// частка від суми. Самі суми — зі знімків (GET /api/snapshots); запит на
// кожен рух повзунка дав би те саме число із запізненням.

import {
  esc, uah0, signedUAH, pct, pp, dayMonth, monthShort,
} from "../format.js";
import { tile, empty } from "../components.js";
import { range } from "../fields.js";
import { infoBtn } from "../info.js";
import {
  seriesChart, seriesLegend, fluid, fitCharts, wireChartTips,
} from "../charts.js";
import { pref, setPref } from "../uistate.js";
import { rangeCut } from "./history.js";

const RANGE_KEY = "oi.capital.range";
const VIEW_KEY = "oi.capital.view";
const VIEWS = { money: "Гроші", share: "Частки", flow: "Звідки взялось" };
const TITLE = `Як росте ${infoBtn("growth")}`;

// Порядок стосу: що працює — знизу, що лежить — зверху. key — рядок
// ребалансу з ціллю; у резерву й цілей частки немає, у «Частки» вони не
// входять.
const PARTS = [
  // У знімках, старших за колонку купона (0063), він −1 — це «не писали».
  { key: "bonds", name: "ОВДП", color: "var(--oi-series-nominal)",
    of: (s) => (s.nominal_uah_eq || 0) + Math.max(0, s.accrued_uah || 0) },
  { key: "funds", name: "Фонди", color: "var(--oi-series-funds)", of: (s) => s.funds_uah || 0 },
  { key: "npf", name: "НПФ", color: "var(--oi-series-npf)", of: (s) => s.npf_uah || 0 },
  { key: "deposits", name: "Вклади", color: "var(--oi-series-deposits)", of: (s) => s.deposits_uah || 0 },
  { key: "", name: "Резерв", color: "var(--oi-series-reserve)", of: (s) => s.reserve_uah || 0 },
  { key: "", name: "Цілі", color: "var(--oi-series-goals)", of: (s) => s.goals_uah || 0 },
];
const PUT = { name: "Внесено", color: "var(--oi-series-invested)" };
const GREW = { name: "Наросло", color: "var(--oi-series-plan)" };

let all = [];
let snaps = []; // видиме вікно
let from = 0; // з яким днем порівнюємо, індекс у snaps
let targets = new Map();
let root = null;

const total = (s) => PARTS.reduce((sum, p) => sum + p.of(s), 0);
const working = (s) => PARTS.reduce((sum, p) => sum + (p.key ? p.of(s) : 0), 0);
const shareOf = (p, s) => (working(s) > 0 ? p.of(s) / working(s) * 100 : 0);
const last = () => snaps[snaps.length - 1];
const view = () => pref(VIEW_KEY, Object.keys(VIEWS), "money");
/** Що додалось між двома днями: внесене нето й решта — купони, відсотки,
 *  ціни, курс. */
const change = (a, b) => {
  const put = b.put - a.put;
  return { all: total(b) - total(a), put, grew: total(b) - total(a) - put };
};
const parts = (keyed) => PARTS.filter((p) => (!keyed || p.key) && snaps.some((s) => p.of(s) > 0));

function series() {
  if (view() === "share") {
    return parts(true).map((p) => ({ ...p, area: true, values: snaps.map((s) => shareOf(p, s)) }));
  }
  const out = parts(false).map((p) => ({ ...p, area: true, values: snaps.map(p.of) }))
    .concat({ ...PUT, dash: true, values: snaps.map((s) => s.put) });
  // Чистий капітал — лише там, де був борг: інакше лінія лежала б рівно на
  // верху смуг. Нуль у старих рядках — «тоді не рахували».
  if (snaps.some((s) => s.net_worth_uah && total(s) - s.net_worth_uah > 1)) {
    out.push({ name: "Мінус борги", color: "var(--oi-series-networth)", values: snaps.map((s) => s.net_worth_uah || null) });
  }
  return out;
}

/** Останній знімок кожного місяця вікна проти останнього попереднього. */
function monthBars() {
  const ends = new Map(snaps.map((s) => [s.date.slice(0, 7), s]));
  const before = all[all.indexOf(snaps[0]) - 1] || snaps[0];
  let prev = before;
  return [...ends].map(([m, s]) => {
    const c = change(prev, s);
    prev = s;
    return { m, ...c };
  });
}

function tipHTML(i) {
  const s = snaps[i];
  const shares = view() === "share";
  const rows = parts(shares).map((p) => `<div class="r"><span><i style="--oi-c:${p.color}"></i>${esc(p.name)}</span>
    <b>${shares ? pct(shareOf(p, s)) : uah0(p.of(s))}</b></div>`).join("");
  return `<div><b>${esc(dayMonth(s.date))}${s.live ? " · зараз" : ""}</b></div>${rows}${shares ? ""
    : `<div class="r tot"><span>Разом</span><b>${uah0(total(s))}</b></div>`}`;
}

/** Риска вибраного дня — поверх полотна, а не в ньому: перемальовувати
 *  криву на кожен рух повзунка означало б губити підказку під пальцем. */
function placeCut() {
  const wrap = root.querySelector(".chart-wrap");
  const hit = wrap && wrap.querySelector(`.chart-hit[data-i="${from}"]`);
  const cut = wrap && wrap.querySelector(".chart-cut");
  if (!hit || !cut) return;
  const h = hit.getBoundingClientRect(), w = wrap.getBoundingClientRect();
  const x = from === 0 ? h.left : h.left + h.width / 2;
  cut.style.setProperty("--oi-x", `${(x - w.left + wrap.scrollLeft).toFixed(1)}px`);
}

function chartHTML() {
  if (view() === "flow") {
    const bars = monthBars();
    const sum = (k) => bars.reduce((a, b) => a + b[k], 0);
    return `<div class="tiles flush">
        ${tile("Капітал за вікно", signedUAH(sum("all")), "", { hero: true })}
        ${tile("З них вніс", signedUAH(sum("put")))}${tile("Наросло", signedUAH(sum("grew")))}</div>
      <div class="lg">${seriesLegend([PUT, GREW])}</div>
      <ul class="sum-list growth-flow">${[...bars].reverse().map((b) => {
    const top = Math.max(1, ...bars.flatMap((x) => [Math.abs(x.put), Math.abs(x.grew)]));
    const bar = (v, c) => `<i class="growth-bar${v < 0 ? " neg" : ""}" style="--oi-fill:${Math.abs(v) / top * 100}%;--oi-c:${c}"></i>`;
    return `<li><span>${esc(monthShort(b.m))}</span><span class="growth-bars">${bar(b.put, PUT.color)}${bar(b.grew, GREW.color)}</span>
        <span class="nowrap"><b>${signedUAH(b.put)}</b><br><b>${signedUAH(b.grew)}</b></span></li>`;
  }).join("")}</ul>`;
  }
  const list = series();
  const frame = fluid((w, h) => seriesChart(snaps.map((s) => s.date), list,
    { width: w, height: h, label: view() === "share" ? "Частки по днях" : "Капітал по днях" }).svg,
  { cls: "xtall", onMount: (box) => {
    wireChartTips(box.closest(".chart-wrap"), tipHTML);
    box.querySelectorAll(".chart-hit").forEach((h) => h.addEventListener("click", () => pick(+h.dataset.i)));
    placeCut();
  } });
  return `<div class="chart-wrap">${frame}<i class="chart-cut"></i><div class="chart-tip"></div></div>
    <div class="lg">${seriesLegend(list)}</div>
    ${range("growth_from", "Порівняти з днем", { max: snaps.length - 2, value: from })}
    <div data-growth-diff aria-live="polite"></div>`;
}

function diffHTML() {
  const a = snaps[from], b = last();
  const c = change(a, b);
  const shares = view() === "share";
  const rows = parts(shares).map((p) => {
    const was = shares ? shareOf(p, a) : p.of(a), now = shares ? shareOf(p, b) : p.of(b);
    const goal = shares && targets.get(p.key);
    return `<li><span><i class="swatch" style="--oi-c:${p.color}"></i>${esc(p.name)}
      <span class="muted">${shares ? `${pct(was)} → ${pct(now)}${goal ? ` · ціль ${pct(goal, 0)}` : ""}`
    : `${uah0(was)} → ${uah0(now)}`}</span></span>
      <b class="nowrap">${shares ? pp(now - was) : signedUAH(now - was)}</b></li>`;
  });
  return `<h3>Від ${esc(dayMonth(a.date))} до сьогодні</h3>
    <div class="tiles flush">
      ${tile("Капітал", signedUAH(c.all), `<div class="sub">${uah0(total(a))} → ${uah0(total(b))}</div>`, { hero: true })}
      ${tile("З них вніс", signedUAH(c.put), `<div class="sub">нето, без отриманих виплат</div>`)}
      ${tile("Наросло", signedUAH(c.grew), `<div class="sub">купони, відсотки, ціни, курс</div>`)}
    </div>
    <ul class="sum-list">${rows.join("")}</ul>`;
}

function pick(i) {
  from = Math.max(0, Math.min(snaps.length - 2, i));
  const slider = root.querySelector('input[name="growth_from"]');
  slider.value = String(from);
  slider.setAttribute("aria-valuetext", dayMonth(snaps[from].date));
  root.querySelector("[data-growth-diff]").innerHTML = diffHTML();
  placeCut();
}

function paint() {
  const cut = rangeCut(all, RANGE_KEY);
  snaps = cut.points;
  from = 0;
  root.innerHTML = `<div class="card">
    <h2 class="card-head"><span>${TITLE}</span>${cut.seg}</h2>
    <div class="seg" role="group" aria-label="Що показати">${Object.keys(VIEWS).map((k) =>
    `<button type="button" data-growth-view="${k}" aria-pressed="${k === view()}">${VIEWS[k]}</button>`).join("")}</div>
    ${snaps.length < 2 ? empty("", "Для цього вікна замало днів. Візьми ширше.") : chartHTML()}</div>`;
  fitCharts(root);
  const slider = root.querySelector('input[name="growth_from"]');
  if (slider) {
    slider.addEventListener("input", (e) => pick(+e.target.value));
    pick(0);
  }
}

/** list — знімки з живою точкою (history.js), уже без порожніх днів. */
export function drawGrowth(ctx, box, list) {
  root = box;
  all = list;
  targets = new Map(((ctx.summary || {}).rebalance || [])
    .filter((r) => r.dimension === "kind" && r.target_pct > 0).map((r) => [r.key, r.target_pct]));
  if (all.length < 2) {
    root.innerHTML = `<div class="card"><h2>${TITLE}</h2>${empty("",
      "Крива зʼявиться, коли назбирається два дні з портфелем: знімок пишеться щоранку.")}</div>`;
    return;
  }
  paint();
  root.addEventListener("click", (e) => {
    const b = e.target.closest("button");
    if (!b) return;
    if (b.dataset.growthView) setPref(VIEW_KEY, b.dataset.growthView);
    else if (b.dataset.pref === RANGE_KEY) setPref(RANGE_KEY, b.value);
    else return;
    paint();
  });
}
