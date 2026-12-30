// «Балансир»: скільки вношу → куди це піде → коли частки вирівняються.
//
// Замінив три картки «Структури» («Валютне ребалансування», «Структура за
// видом», «Скільки чого за стратегією»): кожна показувала ту саму ціль зі
// свого боку, і скласти їх у голові не виходило (власник, 2026-12-23).
//
// УСІ ЧИСЛА — З СЕРВЕРА (GET /api/balancer, engine/balancer.go). Повзунок
// щоразу питає знову: цілі квитки й шлях на роки вперед — не те, що можна
// домалювати в браузері.
//
// Повзунки лише міряють. Правило для всього застосунку міняє одна кнопка —
// «Так і ділити».

import { esc, uah0, uah2, pct, pp, monthYear, monthShort, humanMonths } from "../format.js";
import { empty, legend } from "../components.js";
import { range } from "../fields.js";
import { infoBtn } from "../info.js";
import { fluid, fitCharts, svgLine } from "../charts.js";
import { KIND_COLOR } from "../master.js";
import { KIND_GROUP, KIND_SUM_KEY, kindOrd } from "../constants.js";
import { routeFor } from "../routes.js";
import { currency } from "../currency.js";
import { current } from "../portfolio.js";
import { pref, setPref } from "../uistate.js";

const TITLE = `Балансир ${infoBtn("balancer")}`;
const AXIS_KEY = "oddinvest.balancerAxis";
const AXES = { kinds: "За видом", currencies: "За валютою" };
const CUR = {
  USD: { name: "Долар", color: "var(--oi-cat-1)" },
  EUR: { name: "Євро", color: "var(--oi-cat-2)" },
};
const STRATEGY = () => routeFor("policy/strategy/main");

/** Колір виду за ключем групи: «bonds» → колір ОВДП. */
export const groupColor = (key) =>
  KIND_COLOR[Object.keys(KIND_SUM_KEY).find((k) => KIND_SUM_KEY[k] === key)] || "var(--oi-muted)";

/** Смуга «куди йдуть гроші»: та сама на «Балансирі» й під надходженнями,
 *  тож кольори й порядок скрізь одні. parts: [{label, color, uah}]. */
export function splitStrip(parts, label) {
  const on = parts.filter((p) => p.uah > 0);
  const sum = on.reduce((s, p) => s + p.uah, 0);
  return `<div class="split-strip" role="img" aria-label="${esc(`${label}: ${
    on.map((p) => `${p.label} ${uah0(p.uah)}`).join(", ")}`)}">${on.map((p) =>
    `<i style="--oi-fill:${p.uah / sum * 100}%;--oi-c:${p.color}" title="${esc(`${p.label} · ${uah0(p.uah)}`)}"></i>`).join("")}</div>`;
}

export const SPENT = { label: "Витрати й борги", color: "var(--oi-series-networth)" };
export const RESERVE = { label: "Резерв", color: KIND_COLOR.reserve };
export const FREE = { label: "Не розписано", color: "var(--oi-border-strong)" };
export const GOALS = { label: "Цілі", color: KIND_COLOR.goal };

let data = null;
let root = null;
let ctx = null;
let amount = null; // null — «скільки лишається цього місяця»
let level = null;  // null — збережений
let scope = "";
let timer = 0;
let asked = 0;

const axis = () => pref(AXIS_KEY, Object.keys(AXES), "kinds");
const step = (v) => 10 ** Math.max(0, Math.floor(Math.log10(Math.max(1, v))) - 1);

function query() {
  const q = new URLSearchParams({ currency: currency() });
  if (amount != null) q.set("amount", String(amount));
  if (level != null) q.set("level", String(level));
  return `balancer?${q}`;
}

/** Що прийде цього місяця й що з того дійде до паперів. */
function monthHTML() {
  const m = data.month;
  if (!m) {
    return `<div class="note">Плану доходу немає, тож сума — твій середній темп.
      <a class="lnk" href="${routeFor("plan/inflow/main")}">Записати, що заходить</a></div>`;
  }
  const goals = m.goals.reduce((s, g) => s + g.uah, 0);
  const parts = [
    { ...SPENT, uah: m.spent_uah || 0 }, { ...RESERVE, uah: m.reserve_uah || 0 },
    { ...GOALS, uah: goals }, { label: "На папери", color: "var(--oi-text)", uah: m.avail_uah },
  ];
  return `<h3>${esc(monthYear(m.month))}: прийде ${uah0(m.income_uah)}</h3>
    ${splitStrip(parts, "Гроші місяця")}
    <div class="lg">${parts.filter((p) => p.uah > 0).map((p) =>
    `<span><i style="--oi-c:${p.color}"></i>${p.label} <b>${uah0(p.uah)}</b></span>`).join("")}</div>`;
}

function rowsHTML() {
  const kinds = axis() === "kinds";
  const rows = data[axis()].filter((r) => r.target_pct > 0 || r.now_pct > 0);
  if (!rows.some((r) => r.target_pct > 0)) {
    return `${empty("", kinds ? "Частки видів не задані — вирівнювати нема до чого."
      : "Частки долара і євро не задані — вирівнювати нема до чого.",
    { href: STRATEGY(), label: "Задати частки" })}`;
  }
  // Спершу те, куди гроші йдуть; решта — у сталому порядку видів.
  const sorted = [...rows].sort((a, b) => (b.uah || 0) - (a.uah || 0) || kindOrd(a.key) - kindOrd(b.key));
  // Шкала спільна для всіх рядків, інакше 10% і 60% були б однакові на око.
  const top = Math.max(...rows.flatMap((r) => [r.now_pct, r.after_pct, r.target_pct])) * 1.05;
  const at = (v) => `${Math.max(0, v) / top * 100}%`;
  return `${sorted.map((r) => {
    const name = kinds ? KIND_GROUP[r.key] || r.key : (CUR[r.key] || {}).name || r.key;
    const color = kinds ? groupColor(r.key) : (CUR[r.key] || {}).color;
    const facts = [
      r.gap_uah > 0 && `бракує ${uah0(r.gap_uah)}`,
      r.target_pct > 0 && r.now_pct > r.target_pct + 1 && !(r.uah > 0) && "забагато — чекає, доки решта дожене",
      r.infeasible && `<span class="t-warn">найдешевший вхід ${uah0(r.unit_uah)} більший за всю ціль</span>`,
      // Черга до валютного паперу — причина самого вкладу, тож і стоїть при
      // ньому; transit_uah — скільки їй треба, а не скільки там лежить.
      r.key === "deposits" && r.transit_uah > 0 && r.now_pct > 0 && "тут збирається на валютний папір",
      !(r.target_pct > 0) && "цілі немає",
    ].filter(Boolean).join(" · ");
    return `<div class="bal-row" style="--oi-c:${color}">
      <div class="bal-head"><b>${esc(name)}</b><span class="nowrap">${r.uah > 0 ? `<b>+${uah0(r.uah)}</b>` : `<span class="muted">0</span>`}</span></div>
      <div class="bal-bar"><i class="after" style="--oi-fill:${at(r.after_pct)}"></i><i class="now" style="--oi-fill:${
  at(Math.min(r.now_pct, r.after_pct))}"></i>${r.target_pct > 0 ? `<i class="goal" style="--oi-x:${at(r.target_pct)}"></i>` : ""}</div>
      <div class="sub-xs">${pct(r.now_pct)} → <b>${pct(r.after_pct)}</b>${
  r.target_pct > 0 ? ` · ціль ${pct(r.target_pct, 0)}` : ""}${facts ? ` · ${facts}` : ""}</div>
    </div>`;
  }).join("")}
  ${kinds ? "" : `<div class="sub-xs">Валюта — від усього капіталу разом із резервом. Її гроші не ділять
    окремо: вона виходить із паперів нижче.</div>`}`;
}

/** Чому куплене не збігається з рядками видів: решту, якої мало на цілий
 *  папір, узяли інші. Без перетоку мовчить — тоді досить «Лишиться». Коли
 *  часток видів не задано, решти від паперів немає, а взяти гроші цілі й
 *  резерв можуть і тоді. */
function spillHTML() {
  const list = (rows) => rows.map(([name, v]) => `${name} <b>${uah2(v)}</b>`).join(", ");
  const kinds = data.kinds.map((r) => [KIND_GROUP[r.key] || r.key, r.spill_uah || 0]);
  const took = [...kinds, [KIND_GROUP.goals, data.goals_uah || 0], [KIND_GROUP.reserve, data.reserve_uah || 0]]
    .filter(([, v]) => v > 0);
  if (!took.length) return "";
  const short = list(kinds.filter(([, v]) => v < 0).map(([name, v]) => [name, -v]));
  return `<div class="sub">${short ? `Решта, якої мало на цілий папір: ${short}. Її` : "Гроші"} взяли ті, кому ще бракує: ${list(took)}.</div>`;
}

function papersHTML() {
  const items = data.papers.map((p) => `<li><span><i class="swatch" style="--oi-c:${KIND_COLOR[p.kind]}"></i>${esc(p.label)}${
    p.qty ? ` <span class="muted">× ${p.qty}</span>` : ""}${p.convert ? ` <span class="muted">· спершу поміняти на ${esc(p.currency)}</span>` : ""}</span>
    <b class="nowrap">${uah0(p.total_uah)}</b></li>`).join("");
  // Залишок і нерозписане мають готові пояснення з сервера.
  const rest = [[data.rest_uah, data.rest_why], [data.free_uah, data.free_why]]
    .filter(([v]) => v > 0).map(([v, why]) => `<div class="sub">Лишиться ${uah2(v)}${why ? `: ${esc(why)}` : ""}.</div>`).join("");
  return `<h3>Що купити на ${uah0(data.amount_uah)}</h3>
    ${items ? `<ul class="sum-list">${items}</ul>` : ""}${spillHTML()}${rest}
    ${data.note && !items ? `<div class="note">${esc(data.note)}</div>` : ""}`;
}

function pathHTML() {
  if (!data.path.length) return "";
  const h = data.hit;
  const per = `по ${uah0(data.amount_uah)} щомісяця`;
  const verdict = !h ? `Якщо вносити ${per}, за 20 років частки самі не вирівняються.`
    : h.months === 0 ? "Частки вже там, де треба: жодна не далі ніж за 1 п.п. від цілі."
      : `Якщо вносити ${per}, частки вирівняються за <b>${humanMonths(h.months)}</b> — ${esc(monthYear(h.month))}.
         Нічого не продаючи.`;
  const n = data.path[0].values.length;
  const start = new Date();
  const label = (i) => monthShort(`${new Date(Date.UTC(start.getFullYear(), start.getMonth() + i, 1)).toISOString().slice(0, 7)}`);
  const series = data.path.map((p) => ({ color: groupColor(p.key), values: p.values }));
  return `<h3>Коли вирівняється</h3><div class="bal-verdict">${verdict}</div>
    ${fluid((w, ht) => svgLine(Array.from({ length: n }, (_, i) => label(i)), series,
    { W: w, H: ht, zero: true, fmt: (v) => pp(v, 0), label: "Відхилення часток від цілей по місяцях" }))}
    ${legend(data.path.map((p) => ({ color: groupColor(p.key), label: KIND_GROUP[p.key] })))}
    <div class="sub-xs">Наскільки кожна частка далеко від цілі: 0 — рівно за стратегією. Купони й погашення
      теж працюють.</div>`;
}

/** Резерв і цілі: своє вони беруть раніше за папери й у частки не входять. */
function asideHTML() {
  const s = ctx.summary || {};
  const r = s.reserve || {};
  const short = new Map(((data.month || {}).goals || []).map((g) => [g.name, g.short_uah]));
  const rows = [];
  if (r.target_uah > 0) {
    rows.push([RESERVE, "Резерв", r.uah, r.target_uah, ""]);
  }
  for (const g of (s.goals || []).filter((x) => !x.done_date)) {
    const gap = short.get(g.name);
    rows.push([GOALS, g.name, g.collected_uah, g.target_uah,
      gap > 0 ? ` <span class="t-warn">· щоб устигнути, бракує ${uah0(gap)}/міс</span>` : ""]);
  }
  if (!rows.length) return "";
  return `<h3>Окремо від часток</h3><ul class="sum-list">${rows.map(([c, name, now, goal, note]) =>
    `<li><span><i class="swatch" style="--oi-c:${c.color}"></i>${esc(name)}${note}</span>
      <span class="nowrap">${uah0(now || 0)} <span class="muted">з ${uah0(goal)}</span></span></li>`).join("")}</ul>`;
}

const levelText = (v) => (v <= 0 ? "рівно за частками" : v >= 100 ? "туди, де бракує" : `на ${v}% туди, де бракує`);

/** Те саме словами для «Часток» у «Стратегії»: правило задають тут, а частки, які
 *  воно ділить, — там. saved — налаштування split_level_pct як є; порожнє
 *  означає 100, як у splitLevel (engine/state_rebalance.go). */
export const splitWords = (saved) => levelText(saved === "" || saved == null ? 100 : Math.round(Number(saved)));

function results() {
  root.querySelector("[data-bal-amount]").textContent = uah0(data.amount_uah);
  root.querySelector("[data-bal-level]").textContent = levelText(Math.round(data.level_pct));
  const save = root.querySelector("[data-bal-save]");
  const same = Math.round(data.level_pct) === Math.round(data.saved_level_pct);
  save.innerHTML = same ? `<span class="sub-xs">Так ділить увесь застосунок: розкладка, маршрут і прогноз.</span>`
    : `<button type="button" class="sm" data-bal-keep>Так і ділити</button>
       <span class="sub-xs">Зараз застосунок ділить інакше: ${levelText(Math.round(data.saved_level_pct))}.</span>`;
  const out = root.querySelector("[data-bal-out]");
  out.innerHTML = `<div class="seg" role="group" aria-label="Які частки показати">${Object.keys(AXES).map((k) =>
    `<button type="button" data-bal-axis="${k}" aria-pressed="${k === axis()}">${AXES[k]}</button>`).join("")}</div>
    ${rowsHTML()}${papersHTML()}${pathHTML()}${asideHTML()}`;
  fitCharts(out);
}

/** Запит на рух повзунка: чекаємо, доки палець спиниться, і викидаємо
 *  відповідь, яку вже перегнав новіший рух. */
function ask() {
  clearTimeout(timer);
  timer = setTimeout(async () => {
    const mine = ++asked;
    const next = await ctx.soft(query(), null);
    if (mine !== asked || !root.isConnected || !next) return;
    data = next;
    results();
  }, 120);
}

function paint() {
  const st = step(data.amount_uah);
  const max = Math.max(st * 20, Math.ceil(data.amount_uah * 3 / st) * st);
  const sum = data.kinds.reduce((s, r) => s + r.target_pct, 0);
  root.innerHTML = `${monthHTML()}
    <div class="salary-need">${range("bal_amount", "Скільки вношу", { max, step: st, value: Math.round(data.amount_uah / st) * st })}<b data-bal-amount></b></div>
    <div class="salary-need">${range("bal_level", "Пропорція ↔ вирівняти", { max: 100, step: 5, value: Math.round(data.level_pct) })}<b data-bal-level></b></div>
    <div class="row-h" data-bal-save></div>
    ${sum > 0 && Math.abs(sum - 100) > 0.5 ? `<div class="note t-warn">Цілі за видом у сумі дають ${pct(sum, 0)}, а не 100%.
      <a class="lnk" href="${STRATEGY()}">Поправити частки</a></div>` : ""}
    <div data-bal-out aria-live="polite"></div>`;
  root.querySelector('[name="bal_amount"]').addEventListener("input", (e) => {
    amount = +e.target.value;
    root.querySelector("[data-bal-amount]").textContent = uah0(amount);
    ask();
  });
  root.querySelector('[name="bal_level"]').addEventListener("input", (e) => {
    level = +e.target.value;
    root.querySelector("[data-bal-level]").textContent = levelText(level);
    ask();
  });
  results();
}

/** Місце під картку; малює її drawBalancer після вставки сторінки. */
export const balancerCard = () => `<div class="card"><h2 class="h-row" id="balancer">${TITLE}</h2><div data-balancer></div></div>`;

export async function drawBalancer(c, main) {
  ctx = c;
  root = main.querySelector("[data-balancer]");
  const box = root;
  // Сума — у валюті звітності: в іншій «30 000» означало б інше.
  const here = `${current()}/${currency()}`;
  if (here !== scope) {
    scope = here;
    amount = level = null;
  }
  const next = await c.soft(query(), null);
  if (!box.isConnected) return;
  data = next;
  if (!data) {
    box.innerHTML = empty("", "Бекенд не віддав розрахунок.");
    return;
  }
  paint();
  box.addEventListener("click", async (e) => {
    const b = e.target.closest("button");
    if (!b) return;
    if (b.dataset.balAxis) {
      setPref(AXIS_KEY, b.dataset.balAxis);
      results();
    } else if ("balKeep" in b.dataset) {
      b.disabled = true;
      try {
        await c.api("PUT", "settings", { split_level_pct: String(Math.round(data.level_pct)) });
        level = null;
        c.toast("Тепер так ділить увесь застосунок");
        ask();
      } catch (err) {
        c.toast(String(err.message || err), false);
        b.disabled = false;
      }
    }
  });
}
