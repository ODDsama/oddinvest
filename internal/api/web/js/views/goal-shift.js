// Картка «Чи зсувається дата мети»: що прогноз за фактом казав раніше і
// через що тепер каже інше.
//
// Арифметики тут немає: зсув і його розклад рахує engine/goal_shift.go, і
// доданки там сходяться зі зсувом за побудовою. Картка лише підписує знак:
// мінус місяців — мета ближче.

import { dayMonth, humanMonths, monthYear } from "../format.js";
import { infoBtn } from "../info.js";
import { opsGrid } from "../grid.js";

const WINDOW = {
  month: "Місяць тому", quarter: "Три місяці тому", year: "Рік тому", start: "Від початку запису",
};

// Порядок — від того, що людина рухає сама, до того, що від неї не залежить.
const CAUSES = [
  ["pace", "Внески"], ["capital", "Капітал"], ["goal", "Сума мети"],
  ["rate", "Ставка"], ["deval", "Знецінення"], ["fx", "Курс"],
];

/** Прогнозна дата словами: місяць, «вже» або «не досягається». */
export function etaText(e) {
  if (e.state === "date") return monthYear(e.month);
  return e.state === "reached" ? "вже" : "не досягається";
}

const toneOf = (n) => (n < 0 ? "t-ok" : "t-warn");

function shiftText(n) {
  if (n == null) return "—";
  if (!n) return `<span class="muted">без змін</span>`;
  return `<b class="${toneOf(n)}">на ${humanMonths(Math.abs(n))} ${n < 0 ? "раніше" : "пізніше"}</b>`;
}

const stepText = (n) => (n
  ? `<span class="${toneOf(n)}">${n < 0 ? "−" : "+"}${Math.abs(n)}</span>` : `<span class="muted">0</span>`);

export function goalShiftHTML(d) {
  // Без прогнозу за фактом картки немає: чого бракує (мети, дедлайну,
  // поповнень), уже сказано в «Скільки треба вносити» над нею.
  if (!d || !d.now) return "";
  const rows = d.rows || [];
  // Причина, яка не зрушила дату в жодному вікні, колонки не варта.
  const causes = CAUSES.filter(([k]) => rows.some((r) => (r.steps || {})[k]));
  const cols = [
    { key: "window", label: "Проти", cell: (r) =>
      `${WINDOW[r.key] || ""}<div class="sub-xs nowrap">${dayMonth(r.from)}</div>` },
    { key: "was", label: "Було", cls: "nowrap", cell: (r) => etaText(r.was) },
    { key: "shift", label: "Зсув", cls: "nowrap", cell: (r) => shiftText(r.months) },
    ...causes.map(([k, label]) => ({ key: k, label, num: true,
      cell: (r) => (r.steps ? stepText(r.steps[k]) : "—") })),
  ];
  const body = rows.length
    ? `${opsGrid({ cols, rows,
      caption: "Зсув прогнозної дати мети: проти якого дня, що було, зсув і причини в місяцях" })}
      ${causes.length ? `<div class="sub-xs">Причини — у місяцях: мінус наближає мету, плюс віддаляє.</div>` : ""}`
    : `<div class="note">${d.since
      ? `Дата записується щодня з ${dayMonth(d.since)}. Перше порівняння зʼявиться за тиждень від того дня.`
      : "Дата записуватиметься щоранку. Перше порівняння зʼявиться за тиждень після першого запису."}</div>`;
  return `<div class="card"><h2 class="h-row"><span>Чи зсувається дата мети ${infoBtn("goalShift")}</span></h2>
    <div class="sub">За фактичним темпом мета зараз: <b>${etaText(d.now)}</b></div>
    ${body}</div>`;
}
