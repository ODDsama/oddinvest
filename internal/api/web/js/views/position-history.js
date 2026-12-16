// «Як росло» однієї позиції: що додав, що забрав, що вона виплатила й
// скільки наросло само — від першого руху до сьогодні.
//
// Одна панель на всі види рядка (папір, фонд, НПФ, вклад, резерв, ціль):
// питання те саме, а різницю між видами знає бекенд
// (engine/position_history.go). Тут нічого не рахується — лише малюється
// те, що прийшло, у валюті звітності.

import { esc, monthYear, uah2, signedUAH2, cur2 } from "../format.js";
import { infoBtn } from "../info.js";
import { tile, empty } from "../components.js";
import { seriesChart, wireChartTips, fluid, seriesLegend } from "../charts.js";
import { opsGrid } from "../grid.js";
import { wirePrefs } from "../uistate.js";
import { rangeCut } from "./history.js";
import { KIND_COLOR, kindOfItem } from "../master.js";

const RANGE_KEY = "oi.position.range";

// Не акцент: поруч із «забрано» на осі він зливався.
const PAID = "var(--oi-cat-4)";

const MOVE = {
  added: { label: "Додано", color: "var(--oi-ok)" },
  removed: { label: "Забрано", color: "var(--oi-danger)", down: true },
  payout: { label: "Виплачено", color: PAID },
  earned: { label: "Нараховано", color: PAID },
};

// Рядок списку показує в ОВДП номінал, а у вкладу тіло; тут вартість — як у
// капіталі, з накопиченим. Без підпису два числа поруч читались би як помилка.
const VALUE_NOTE = { bond: "номінал і накопичений купон", deposit: "тіло й нараховані відсотки" };

function tilesHTML(h, kind) {
  const t = h.totals;
  // Курс — окремим рядком, і лише коли він є: у доларовому резерві все
  // «наросло» в гривні — це курс, і назвати його заробітком було б
  // неправдою.
  const fx = h.fx ? `<div class="sub">з них курс: ${signedUAH2(h.fx)}</div>` : "";
  return `<div class="tiles flush">
    ${tile("Зараз", uah2(t.value),
    VALUE_NOTE[kind] ? `<div class="sub-xs">${VALUE_NOTE[kind]}</div>` : "", { hero: true })}
    ${tile("Додано", uah2(t.added))}
    ${tile("Забрано", uah2(t.removed))}
    ${t.payouts ? tile("Виплачено мені", uah2(t.payouts)) : ""}
    ${tile("Наросло", signedUAH2(t.grown), fx, { tone: t.grown < 0 ? "t-danger" : t.grown > 0 ? "t-ok" : "" })}
  </div>`;
}

function chartHTML(h, color) {
  const { points, seg } = rangeCut(h.points, RANGE_KEY);
  const head = `<h2 class="card-head"><span>Вартість і внесене ${infoBtn("positionHistory")}</span>
    ${seg}</h2>`;
  if (points.length < 2) {
    return `<div class="card">${head}${empty("", "Перший рух був сьогодні — крива з'явиться завтра.")}</div>`;
  }
  const dates = points.map((p) => p.date);
  const series = [
    { name: "Вартість", color, area: true, values: points.map((p) => p.value) },
  ];
  // Третя лінія — лише коли позиція щось виплачувала: інакше вона лягла б
  // рівно на верх смуги.
  if (points.some((p) => p.total !== p.value)) {
    series.push({ name: "Разом із виплаченим", color: PAID, values: points.map((p) => p.total) });
  }
  series.push({ name: "Внесено мінус забране", color: "var(--oi-series-neutral)", dash: true,
    values: points.map((p) => p.invested) });

  const at = new Map(dates.map((d, i) => [d, i]));
  const byDay = new Map();
  for (const m of h.moves) {
    if (!byDay.has(m.date)) byDay.set(m.date, []);
    byDay.get(m.date).push(m);
  }
  const marks = h.moves.filter((m) => at.has(m.date))
    .map((m) => ({ i: at.get(m.date), color: MOVE[m.kind].color, down: MOVE[m.kind].down }));

  const tip = (i) => `<div><b>${esc(dates[i])}</b></div>${series.map((s) =>
    `<div class="r"><span><i style="--oi-c:${s.color}"></i>${esc(s.name)}</span>
      <b>${uah2(s.values[i])}</b></div>`).join("")}${(byDay.get(dates[i]) || []).map((m) =>
    `<div class="r tot"><span><i style="--oi-c:${MOVE[m.kind].color}"></i>${MOVE[m.kind].label}${
      m.label ? ` · ${esc(m.label)}` : ""}</span><b>${cur2(m.amount, m.currency)}</b></div>`).join("")}`;

  const frame = fluid(
    (w, hh) => seriesChart(dates, series, { width: w, height: hh, marks, label: "Вартість позиції по днях" }).svg,
    { cls: "tall", onMount: (box) => wireChartTips(box.closest(".chart-wrap"), tip) });
  const kinds = [...new Set(h.moves.map((m) => m.kind))];
  return `<div class="card">${head}
    <div class="chart-wrap">${frame}<div class="chart-tip"></div></div>
    <div class="lg">${seriesLegend(series)}${seriesLegend(kinds.map((k) => ({
    name: `${MOVE[k].down ? "▼" : "▲"} ${MOVE[k].label.toLowerCase()}`, color: MOVE[k].color })))}</div></div>`;
}

function monthsHTML(h) {
  const hasPay = h.totals.payouts !== 0;
  const dash = (v) => (v ? uah2(v) : "—");
  const cols = [
    { key: "month", label: "Місяць", cell: (r) => esc(monthYear(r.month + "-01")) },
    { key: "added", label: "Додано", num: true, cell: (r) => dash(r.added) },
    { key: "removed", label: "Забрано", num: true, cell: (r) => dash(r.removed) },
    hasPay ? { key: "payouts", label: "Виплачено", num: true, cell: (r) => dash(r.payouts) } : null,
    { key: "grown", label: "Наросло", num: true, cell: (r) => signedUAH2(r.grown) },
    { key: "value", label: "На кінець", num: true, cell: (r) => uah2(r.value) },
  ].filter(Boolean);
  return `<div class="card"><h2>По місяцях</h2>${opsGrid({
    cols, rows: h.months, caption: "Рух позиції по місяцях: додано, забрано, наросло, залишок",
  })}</div>`;
}

/** Панель «Як росло» — для будь-якого рядка «Портфеля». */
export async function positionHistoryPane(ctx, main) {
  const h = await ctx.soft("position-history?item=" + encodeURIComponent(ctx.item), null);
  if (!h || !h.points.length) {
    main.innerHTML = `<div class="card">${empty("Історії ще немає",
      (h && h.note) || "Крива з'явиться після першого руху цієї позиції.")}</div>`;
    return;
  }
  const kind = kindOfItem(ctx.item);
  main.innerHTML = tilesHTML(h, kind)
    + chartHTML(h, KIND_COLOR[kind])
    + monthsHTML(h);
  wirePrefs(main, ctx, RANGE_KEY);
}
