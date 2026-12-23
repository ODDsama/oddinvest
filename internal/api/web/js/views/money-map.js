// «Карта грошей»: весь капітал одним прямокутником, де площа — це гроші.
//
// СУМ І ЧАСТОК ТУТ НЕ РАХУЮТЬ: GET /api/money-map віддає три готові поділи
// (engine/money_map.go). Сторінка рахує лише геометрію — де якій плитці
// стояти.
//
// Колір скрізь означає ВИД, хоч би за чим поділено карту: інакше синій був
// би то облігаціями, то доларом, то банком — на одному й тому самому місці.
//
// Під картою — той самий поділ списком. На плитку в півтора відсотка назва не
// влазить, а пальцем у неї не влучити.

import { esc, uah0, pct, dayMonth } from "../format.js";
import { empty, legend } from "../components.js";
import { infoBtn } from "../info.js";
import { fluid, fitCharts } from "../charts.js";
import { KIND_ONE, KIND_MANY, KIND_COLOR } from "../master.js";
import { seg } from "../routes.js";
import { pref, setPref } from "../uistate.js";

const TITLE = `Карта грошей ${infoBtn("moneymap")}`;
const AXIS_KEY = "oddinvest.mapAxis";
const PLACE = { "": "Готівка", "—": "Установу не вказано" };
const CURRENCY = { UAH: "Гривня", USD: "Долар", EUR: "Євро" };
const AXES = {
  kind: { label: "За видом", name: (k) => KIND_MANY[k] },
  currency: { label: "За валютою", name: (k) => CURRENCY[k] || k },
  place: { label: "Де лежить", name: (k) => PLACE[k] ?? k },
};
const GAP = 2;    // проміжок між плитками, px
const HEAD = 22;  // смужка з назвою частини

let data = null;
let root = null;
let inside = null; // ключ відкритої частини, null — уся карта

const axis = () => pref(AXIS_KEY, Object.keys(AXES), "kind");
const group = () => data[axis()].find((g) => g.key === inside);
const href = (it) => `#/portfolio/${seg(it.item)}/state`;

function leafName(it) {
  if (it.kind === "npf") return `НПФ «${it.name}»`;
  return it.name || KIND_ONE[it.kind];
}

/** Другий рядок: де лежить і до якого дня. */
function leafSub(it) {
  return [PLACE[it.place] ?? it.place, it.spot, it.until && `до ${dayMonth(it.until)}`]
    .filter(Boolean).join(" · ");
}

/** Розкласти items по прямокутнику так, щоб плитки були ближчі до
 *  квадратів, ніж до смужок (squarified treemap). Items — від більшого. */
function layout(items, x, y, w, h) {
  const out = [];
  const rest = items.filter((it) => it.amount > 0);
  let left = rest.reduce((s, it) => s + it.amount, 0);
  let i = 0;
  while (i < rest.length && w > 0 && h > 0) {
    const side = Math.min(w, h);
    const scale = w * h / left;
    // Ряд росте, доки найгірша плитка в ньому не стає ще витягнутішою.
    let sum = 0, worst = Infinity, n = i;
    for (; n < rest.length; n++) {
      const next = sum + rest[n].amount;
      const thick = next * scale / side;
      const ratio = Math.max(thick * thick / (rest[n].amount * scale), rest[i].amount * scale / (thick * thick));
      if (ratio > worst) break;
      worst = ratio;
      sum = next;
    }
    const thick = sum * scale / side;
    let at = 0;
    for (; i < n; i++) {
      const len = rest[i].amount * scale / thick;
      out.push(w >= h ? { it: rest[i], x, y: y + at, w: thick, h: len }
        : { it: rest[i], x: x + at, y, w: len, h: thick });
      at += len;
    }
    if (w >= h) { x += thick; w -= thick; } else { y += thick; h -= thick; }
    left -= sum;
  }
  return out;
}

/** Місце плитки й колір виду — змінними, які читає .map-tile у base.css. */
const spot = (r, kind = "") => `style="--oi-x:${r.x.toFixed(1)}px;--oi-y:${r.y.toFixed(1)}px;--oi-w:${
  Math.max(1, r.w - GAP).toFixed(1)}px;--oi-h:${Math.max(1, r.h - GAP).toFixed(1)}px;--oi-c:${
  KIND_COLOR[kind] || "transparent"}"`;
const share = (it) => pct(it.share_pct, 1);

/** Підпис на плитці — скільки влізе: назва, під нею сума. ISIN на вузькій
 *  плитці стоїть хвостом: початок у всіх паперів однаковий, і обрізаний
 *  «UA40002…» не відрізняв би їх одне від одного. */
function tileText(r, name, sum) {
  if (r.w < 56 || r.h < 24) return "";
  const text = r.it.kind === "bond" && r.w < 116 ? `…${name.slice(-4)}` : name;
  return `<span class="map-name">${esc(text)}</span>${
    r.w >= 76 && r.h >= 44 ? `<span>${sum}</span>` : ""}`;
}

/** Назва речі на загальній карті. Безіменний резерв під заголовком «Резерв»
 *  зветься місцем, де лежить, — інакше плитка повторювала б заголовок. */
const bitName = (it) => (axis() === "kind" && !it.name ? leafSub(it) : leafName(it));

/** Уся карта: частина — кнопка, речі в ній — кольорові клаптики. */
function groupsHTML(w, h) {
  return layout(data[axis()], 0, 0, w, h).map((r) => {
    const name = AXES[axis()].name(r.it.key);
    const label = r.w > 70 && r.h > HEAD + 12;
    const top = label ? HEAD : 0;
    const bits = layout(r.it.items, 0, top, r.w - GAP, r.h - GAP - top).map((b) =>
      `<i class="map-bit${b.it.over ? " over" : ""}" ${spot(b, b.it.kind)}
      title="${esc(`${leafName(b.it)} · ${leafSub(b.it)} · ${uah0(b.it.amount)}`)}">${
  tileText(b, bitName(b.it), uah0(b.it.amount))}</i>`).join("");
    return `<button type="button" class="map-tile${r.it.over ? " over" : ""}" data-map-in="${esc(r.it.key)}"
      ${spot(r)} aria-label="${esc(`${name}: ${uah0(r.it.amount)}, ${share(r.it)}`)}"
      title="${esc(`${name} · ${uah0(r.it.amount)} · ${share(r.it)}`)}">${
  label ? `<span class="map-name">${esc(name)} <b>${share(r.it)}</b></span>` : ""}${bits}</button>`;
  }).join("");
}

/** Одна частина: плитка — річ, і веде вона на її сторінку. */
function leavesHTML(w, h) {
  return layout(group().items, 0, 0, w, h).map((r) => `<a class="map-tile leaf${r.it.over ? " over" : ""}"
    href="${href(r.it)}" ${spot(r, r.it.kind)}
    title="${esc(`${leafName(r.it)} · ${leafSub(r.it)} · ${uah0(r.it.amount)}`)}"
    aria-label="${esc(`${leafName(r.it)}: ${uah0(r.it.amount)}, ${share(r.it)}`)}">${
  tileText(r, leafName(r.it), `${uah0(r.it.amount)} · ${share(r.it)}`)}</a>`).join("");
}

const overHTML = (it) => (it.over
  ? `<div class="sub-xs t-warn">понад ліміт на <span class="nowrap">${uah0(it.over)}</span></div>` : "");
const swatch = (kind) => `<i class="swatch" style="--oi-c:${KIND_COLOR[kind]}"></i>`;

function listHTML() {
  const row = (name, it) => `<li><span>${name}${overHTML(it)}</span>
    <span class="nowrap"><b>${uah0(it.amount)}</b> <span class="muted">${share(it)}</span></span></li>`;
  const rows = inside === null
    ? data[axis()].map((g) => row(`<button type="button" class="map-open" data-map-in="${esc(g.key)}">${
      axis() === "kind" ? swatch(g.key) : ""}${esc(AXES[axis()].name(g.key))}</button>`, g))
    : group().items.map((it) => row(`${swatch(it.kind)}<a class="lnk" href="${href(it)}">${
      esc(leafName(it))}</a><div class="sub-xs">${esc(leafSub(it))}</div>`, it));
  return `<ul class="sum-list">${rows.join("")}</ul>`;
}

function headHTML() {
  if (inside === null) {
    return `<div class="seg" role="group" aria-label="Поділити карту">${Object.keys(AXES).map((k) =>
      `<button type="button" data-map-axis="${k}" aria-pressed="${k === axis()}">${AXES[k].label}</button>`).join("")}</div>`;
  }
  const g = group();
  return `<div class="map-crumb"><button type="button" class="quiet sm" data-map-out>← Уся карта</button>
    <span><b>${esc(AXES[axis()].name(g.key))}</b> · ${uah0(g.amount)} · ${share(g)}</span></div>`;
}

function paint() {
  const shown = inside === null ? data[axis()].flatMap((g) => g.items) : group().items;
  const kinds = new Set(shown.map((it) => it.kind));
  root.innerHTML = `${headHTML()}
    <div class="map">${fluid(inside === null ? groupsHTML : leavesHTML, { cls: "map-frame" })}</div>
    ${inside === null && axis() === "kind" ? "" : legend(Object.keys(KIND_MANY).filter((k) => kinds.has(k))
    .map((k) => ({ color: KIND_COLOR[k], label: KIND_MANY[k] })))}
    ${listHTML()}`;
  fitCharts(root);
}

/** key — частина, яку відкрити; null — назад до всієї карти. Фокус іде
 *  слідом: кнопка, яку натиснули, з екрана зникає. */
function open(key) {
  const from = inside;
  inside = key;
  paint();
  const next = key === null
    ? [...root.querySelectorAll(".map-open")].find((b) => b.dataset.mapIn === from)
    : root.querySelector("[data-map-out]");
  if (next) next.focus({ preventScroll: true });
}

/** Місце під карту; малює її drawMoneyMap після вставки сторінки. */
export const moneyMapCard = () => `<div class="card"><h2 class="h-row">${TITLE}</h2><div data-money-map></div></div>`;

export function drawMoneyMap(main, d) {
  root = main.querySelector("[data-money-map]");
  data = d;
  if (!d || !d.kind.length) {
    root.innerHTML = empty("", d ? "Карта зʼявиться з першою покупкою." : "Бекенд не віддав розрахунок.");
    return;
  }
  if (!group()) inside = null;
  paint();
  root.addEventListener("click", (e) => {
    const b = e.target.closest("button");
    if (!b) return;
    if (b.dataset.mapAxis) {
      setPref(AXIS_KEY, b.dataset.mapAxis);
      paint();
      root.querySelector(`[data-map-axis="${axis()}"]`).focus({ preventScroll: true });
    } else if (b.dataset.mapIn !== undefined) open(b.dataset.mapIn);
    else if (b.dataset.mapOut !== undefined) open(null);
  });
}
