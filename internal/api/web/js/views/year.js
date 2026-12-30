// Рік у цифрах — підсумок місяця, розтягнутий на рік і доповнений тим,
// чого місяць не має.
//
// НІЧОГО НЕ РАХУЄТЬСЯ ТУТ, і сторінка складена з ДВОХ готових
// відповідей: /api/year (гроші, дні, місяці, «було → стало», рішення) і
// /api/tax (річний податок із курсом на дату події). Складати їх на
// клієнті — законно: це композиція, а не арифметика (CLAUDE.md §5).
// Рахувати податок удруге в бекенді заради однієї сторінки означало б
// другий примірник тих самих чисел. Картки «Віхи року» більше немає —
// віхи пішли разом зі «Шляхом» (ревізія 2026-10-03).
//
// Картки «було → стало» й «рішення» — ті самі функції, що на «Підсумку
// місяця»: обидві сторінки показують ті самі рядки за різні вікна, і
// друга розмітка розійшлась би підписами.

import { esc, cur2, uah2 as fmtUAH, uah0, signedUAH, pct, monthYear, plural } from "../format.js";
import { infoBtn } from "../info.js";
import { tile, empty } from "../components.js";
import { opsGrid } from "../grid.js";
import { structureHTML, decisionsHTML } from "./period.js";
import { taxRowAttrs } from "./money-cards.js";
import { pref, setPref, wirePrefs } from "../uistate.js";

const YEAR_KEY = "oi.year";

/** Гроші зі знаком; рівний нуль — прочерк (довід у period.js). */
const signed = (v) => (!v ? "—" : signedUAH(v));

function headHTML(y) {
  const btn = (v) =>
    `<button data-pref="${YEAR_KEY}" value="${v}" aria-pressed="${y.year === v}">${v}</button>`;
  return `<h2 class="card-head">
    <span>${y.year}${y.partial ? " · поки що" : ""} ${infoBtn("year")}</span>
    <span class="seg">${(y.years || [y.year]).map(btn).join("")}</span></h2>`;
}

function tilesHTML(y) {
  const cap = (y.structure && y.structure.rows || []).find((r) => r.key === "capital");
  const best = y.best_month;
  return `<div class="tiles flush">
    ${cap
    ? tile("Капітал на кінець", fmtUAH(cap.after),
      `<div class="sub">${signed(cap.delta)} за рік</div>`)
    : tile("Капітал на кінець", "—",
      `<div class="sub">${esc(y.structure_note || "знімків за цей рік немає")}</div>`)}
    ${tile("Отримано виплат", fmtUAH(y.money.income_uah),
    y.money.principal_uah > 0
      ? `<div class="sub">і ${fmtUAH(y.money.principal_uah)} повернуто тіла</div>`
      : `<div class="sub">купони, дивіденди, відсотки</div>`)}
    ${tile("Внесено своїх", fmtUAH(y.money.own_uah != null ? y.money.own_uah : y.money.contributed_uah),
    (y.money.outside_uah
      ? `<div class="sub">з них ${signed(y.money.outside_uah)} у резерв і цілі</div>` : "")
    + (y.idle_uah > 0
      ? `<div class="sub">${fmtUAH(y.idle_uah)} із того, що надійшло, не пішло в діло</div>` : ""))}
    ${best
    ? tile("Найкращий місяць", esc(monthYear(best.month + "-01")),
      `<div class="sub">внесено ${fmtUAH(best.own_uah)}</div>`)
    : tile("Найкращий місяць", "—", `<div class="sub">закритих місяців ще немає</div>`)}
  </div>`;
}

/** Хітмап днів: тиждень — колонка, понеділок зверху. Порожні клітинки до
 *  першого дня року невидимі, але місце тримають. */
function heatmapHTML(y) {
  const byDay = new Map((y.days || []).map((d) => [d.date, d]));
  const iso = (d) => `${d.getFullYear()}-${String(d.getMonth() + 1).padStart(2, "0")}-${
    String(d.getDate()).padStart(2, "0")}`;
  const start = new Date(y.from + "T00:00:00");
  const end = new Date(y.to + "T00:00:00");
  const cells = [];
  for (let i = (start.getDay() + 6) % 7; i > 0; i--) cells.push(`<span class="heat-c pad"></span>`);
  for (const d = new Date(start); d <= end; d.setDate(d.getDate() + 1)) {
    const k = iso(d);
    const v = byDay.get(k);
    const what = v ? [
      v.outside_uah ? `у резерв і цілі ${signedUAH(v.outside_uah)}` : "",
      v.received_uah ? `надійшло ${uah0(v.received_uah)}` : "",
      v.purchased_uah ? `${v.purchased_uah > 0 ? "куплено" : "продано"} ${uah0(Math.abs(v.purchased_uah))}` : "",
      v.moved_uah ? `переведено з портфеля в резерв ${uah0(v.moved_uah)}` : "",
    ].filter(Boolean).join(", ") : "без руху";
    cells.push(`<span class="heat-c" data-lvl="${v ? v.lvl : 0}" title="${esc(`${k} · ${what}`)}"></span>`);
  }
  const n = (y.days || []).length;
  return `<div class="heat" role="presentation">${cells.join("")}</div>
    <div class="strip-x"><span>${esc(y.from)}</span><span>${esc(y.to)}</span></div>
    <div class="sub-xs">${n} ${plural(n, "день", "дні", "днів")} з рухом грошей; насиченість — за квартилями серед них</div>`;
}

/** «Вистачило на мету» словом. «Ні» — лише там, де це певно. */
const verdict = (m) => (m.known ? (m.hit ? "так" : "ні") : m.plan_enough ? "план виводив" : "невідомо") + star(m);

/** Місяць, про який записано лише нестачу понад план (виноска під таблицею).
 *  І біля числа, і біля слова: на телефоні колонки «Треба» немає. */
const star = (m) => (m.gap_only ? "*" : "");

function monthsHTML(y) {
  if (!y.months || !y.months.length) {
    return `<div class="card"><h2>Місяць за місяцем</h2>
      ${empty("", "Закритих місяців, для яких відомо, скільки було треба на мету, цього року ще немає.")}</div>`;
  }
  const hit = y.months.filter((m) => m.known && m.hit).length;
  const known = y.months.filter((m) => m.known).length;
  return `<div class="card">
    <h2 class="card-head"><span>Місяць за місяцем</span>
      <span class="sub-xs">${known ? `вистачило ${hit} з ${known}` : "чи вистачало, невідомо"}</span></h2>
    ${opsGrid({
    cols: [
      { key: "month", label: "Місяць", cell: (m) => esc(monthYear(m.month + "-01")) },
      { key: "own", label: "Внесено", num: true, prio: 3, cell: (m) => fmtUAH(m.own_uah) },
      { key: "contrib", label: "В інструменти", num: true, cell: (m) => fmtUAH(m.contributed_uah) },
      // Нуль — теж відповідь: мета вже збиралась сама. Прочерк — не записано.
      { key: "need", label: "Треба", num: true, prio: 3,
        cell: (m) => (m.need_uah || m.known ? `${fmtUAH(m.need_uah || 0)}${star(m)}` : "—") },
      { key: "income", label: "Виплати", num: true, prio: 3, cell: (m) => fmtUAH(m.income_uah) },
      { key: "hit", label: "Вистачило на мету", cell: verdict },
    ],
    rows: y.months,
    caption: "Місяці року: внесено, з них в інструменти, скільки було треба на мету, отримано виплат, чи вистачило",
  })}
    ${y.months.some((m) => m.gap_only) ? `<div class="sub-xs">* Тоді записувалось лише, скільки
      бракувало до мети, коли план доходу вже враховано, а всього було треба більше. Якщо в інструменти
      зайшло менше навіть за це — «ні», якщо більше — «невідомо».</div>` : ""}</div>`;
}

/** Річний податок — із /api/tax, готовими рядками. */
function taxHTML(tax) {
  if (!tax) return "";
  const rows = tax.by_kind || [];
  if (!rows.length) {
    return `<div class="card"><h2>Податок за рік</h2>
      ${empty("", "Оподатковуваного доходу цього року не було.")}</div>`;
  }
  // Податок — ЗАВЖДИ в гривні (/api/tax не перекладається у валюту
  // звітності: платиться в гривні за курсом на дату події), тож знак — з
  // tax.currency, а не з валюти звітності. Вікно «Податки» в «Періоді»
  // робить так само (money-cards.js).
  const money = (v) => cur2(v, tax.currency || "UAH");
  return `<div class="card">
    <h2 class="card-head"><span>Податок за рік</span>
      <span class="sub-xs">${pct(tax.rate_pct)} з ${money(tax.gross_uah)}</span></h2>
    ${opsGrid({
    cols: [
      { key: "label", label: "Що", cell: (r) => esc(r.label) },
      { key: "gross", label: "Брутто", num: true, cell: (r) => money(r.gross_uah) },
      { key: "tax", label: "Податок", num: true, cell: (r) => money(r.tax_uah) },
      { key: "net", label: "Чистими", num: true, prio: 3, cell: (r) => money(r.net_uah) },
    ],
    rows,
    // Умова відступу — спільна з карткою «Податки»: рядок НКД належить
    // купонам над ним, і дві сторінки не мають розповідати про це різне.
    rowAttrs: taxRowAttrs,
    caption: "Податок за рік по видах доходу: брутто, податок, чистими",
  })}
    <div class="sub-xs">${esc(tax.fx_basis || "")}${tax.note ? ` · ${esc(tax.note)}` : ""}</div>
  </div>`;
}

export async function year(ctx, main) {
  const chosen = pref(YEAR_KEY, null, "");
  let y = chosen ? await ctx.soft(`year?year=${chosen}`, null) : null;
  // Сховище одне на всі портфелі, а роки в кожного свої: рік, якого серед
  // кнопок немає, — не вибір, а порожня сторінка без жодної натиснутої.
  if (!y || !y.years.includes(y.year)) y = await ctx.soft("year", null);
  if (!y) {
    main.innerHTML = `<div class="card"><h2>Рік у цифрах</h2>
      ${empty("", "Бекенд не віддав рік. Спробуй оновити сторінку.")}</div>`;
    return;
  }
  // Типовий рік вибором не є (довід — у chosenMonth в period.js). Стираємо
  // лише його: відповідь без року приходить і тоді, коли вибраний є в
  // іншого портфеля або запит зірвався, — а це не привід його забути.
  if (chosen === String(y.default_year)) setPref(YEAR_KEY, "");
  const tax = await ctx.soft(`tax?year=${y.year}`, null);
  main.innerHTML = `<div class="card">${headHTML(y)}${tilesHTML(y)}</div>
    <div class="card"><h2>Дні з рухом грошей</h2>${heatmapHTML(y)}</div>
    ${monthsHTML(y)}
    ${structureHTML({ structure: y.structure, structure_note: y.structure_note })}
    ${taxHTML(tax)}
    ${decisionsHTML({ decisions: y.decisions }, "Рішення року")}`;
  wirePrefs(main, ctx, YEAR_KEY);
}
