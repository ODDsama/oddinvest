// Проміжні цілі: рубежі капіталу дорогою до мети.
//
// НЕ «цілі накопичення» (goals.js): там гроші відкладають, щоб витратити,
// а тут нічого не відкладають — рубіж міряють капіталом портфеля, тією
// самою моделлю, що й мету (engine/state_milestones.go). Арифметики тут
// немає: прогрес, темп і дати приходять зі зведення, а список для правки —
// окремим запитом, бо зведення може ще не доїхати.

import {
  esc, cur2, dayMonth, monthYear, uah0, money as fmtMoney,
} from "../format.js";
import { currency } from "../currency.js";
import { money as moneyField, text as textField, date as dateField, formHTML } from "../fields.js";
import { refSelect, refValue } from "../refs.js";
import { progressBar } from "../components.js";
import { opsGrid, actionsCol } from "../grid.js";
import { wireCrud } from "../crud.js";
import { infoBtn } from "../info.js";
import { routeFor } from "../routes.js";
import { contribTriad } from "../contrib.js";
import { etaText } from "./goal-shift.js";

const RES = "capital-milestones";

/** Мета у власній валюті — дужкою після числа у валюті звітності.
 *  Порожньо, коли валюта та сама: друге однакове число було б шумом. */
export function goalNativeNote(ctx) {
  const s = (ctx.summary || {}).settings || {};
  const cur = s.goal_currency || "UAH";
  return s.goal_amount > 0 && cur !== currency()
    ? ` (${cur2(s.goal_amount, cur)})` : "";
}

// Чим є рядок для читача екрана: назва необов'язкова, тоді це сама сума.
const label = (m) => "проміжну ціль «" + (m.name || fmtMoney(m.amount)) + "»";

function fields(_ctx, row = null) {
  const a = (row || {}).amount || {};
  return [
    moneyField("amount", "Скільки", { ph: "1000000", required: true, value: a.amount || "" }),
    refSelect(null, { name: "currency", ref: "currency", value: a.currency || "UAH" }),
    dateField("due_date", "До якої дати", {
      value: (row || {}).due_date || "",
      title: "Порожньо = без дати: застосунок скаже, коли вийде, і не питатиме, чи встигаєш",
    }),
    textField("name", "Назва", { ph: "необовʼязково", value: (row || {}).name || "" }),
  ].join("");
}

const body = (f) => ({
  amount: f.amount.value.trim(),
  currency: refValue(f, "currency"),
  due_date: f.due_date.value,
  name: f.name.value.trim(),
});

// Нуль місяців — «не досягається за 60 років», а не «зараз» (словник
// ForecastRow.GoalMonths).
function whenText(months, date) {
  if (months === -1) return "вже";
  return months > 0 ? monthYear(date) : "не досягається";
}

function stateText(m) {
  if (m.reached) return `<span class="t-ok">досягнуто</span>`;
  if (!m.due_date) return "";
  if (!m.months_left) return `<span class="t-warn">дата минула</span>`;
  return m.behind ? `<span class="t-warn">не встигаєш</span>` : `<span class="t-ok">встигаєш</span>`;
}

// calc — рядок зведення; порожній, доки зведення не доїхало або курсу
// валюти немає. Тоді рядок показує лише введене, а не нулі.
function cols(calcOf, edit) {
  const calc = (fn, none = "—") => (r) => {
    const m = calcOf(r);
    return m && m.amount_uah > 0 ? fn(m) : none;
  };
  return [
    { key: "goal", label: "Ціль", cell: (r) => {
      const m = calcOf(r);
      const cur = (r.amount || {}).currency;
      return `<b class="nowrap">${fmtMoney(r.amount)}</b>${
        m && m.amount_uah > 0 && cur !== currency()
          ? `<div class="sub-xs nowrap" title="за сьогоднішнім курсом">≈ ${uah0(m.amount_uah)}</div>` : ""}${
        r.name ? `<div class="sub-xs">${esc(r.name)}</div>` : ""}`;
    } },
    // Стан — під датою, а не своєю колонкою: він відповідає саме про неї, а
    // восьма колонка ховалась за прокруткою на планшеті.
    { key: "due", label: "До", cls: "nowrap", cell: (r) =>
      `${r.due_date ? esc(dayMonth(r.due_date)) : `<span class="muted">без дати</span>`}${
        calc((m) => `<div class="fine-xs">${stateText(m)}</div>`, "")(r)}` },
    { key: "done", label: "Вже є", num: true, cell: calc((m) =>
      `${m.done_pct}%${progressBar(m.done_pct, { color: m.behind ? "var(--oi-warn)" : "var(--oi-info)" })}`) },
    { key: "need", label: "Треба вносити", num: true, cls: "nowrap", cell: calc((m) =>
      (m.required_monthly > 0 ? `${uah0(m.required_monthly)}/міс` : "—")) },
    { key: "plan", label: "За планом", cls: "nowrap",
      cell: calc((m) => esc(whenText(m.plan_months, m.plan_date))) },
    { key: "actual", label: "За фактом", cls: "nowrap", cell: calc((m) =>
      // Темпу немає — немає й відповіді; «не досягається» тут було б
      // вигадкою. Наявність темпу каже саме зведення.
      (m.hasActual ? esc(whenText(m.actual_months, m.actual_date)) : "—")
      // Було — лише коли дата справді зсунулась: повтор тієї самої нічого
      // не каже. Запис і порівняння — engine/goal_shift.go.
      + (m.shift && m.shift.months !== 0
        ? `<div class="sub-xs" title="${esc(`прогноз від ${dayMonth(m.shift.from)}`)}">було: ${etaText(m.shift.was)}</div>` : "")) },
    edit && actionsCol(RES, { label }),
  ].filter(Boolean);
}

function gridHTML(ctx, rows, edit, shift = null) {
  const s = ctx.summary || {};
  const shifts = new Map(((shift || {}).milestones || []).map((x) => [x.id, x]));
  const { hasActual } = contribTriad(ctx);
  const byId = new Map((s.capital_milestones || []).map((m) =>
    [m.id, { ...m, hasActual, shift: shifts.get(m.id) }]));
  return opsGrid({
    cols: cols((r) => byId.get(r.id), edit),
    rows,
    caption: "Проміжні цілі: сума, дата, прогрес, потрібний внесок, коли вийде",
    empty: "Розбий мету на рубежі — наприклад, перший мільйон до кінця року.",
  });
}

const head = `<h2 class="h-row">Проміжні цілі ${infoBtn("milestones")}</h2>`;

/** Картка з правкою — «Політика → Стратегія», одразу під метою. */
export function milestonesEditHTML(ctx, rows) {
  return `<div class="card">${head}
    ${gridHTML(ctx, rows, true)}
    ${formHTML({ id: "milestoneForm", submit: "Додати", fields: [fields(ctx)] })}
  </div>`;
}

export function wireMilestones(ctx, main, rows) {
  wireCrud(ctx, main, {
    resource: RES, form: "#milestoneForm", fields, body, rows,
    title: "Проміжна ціль", confirm: (r) => "Видалити " + label(r) + "?",
    msg: { add: "Проміжну ціль додано", del: "Проміжну ціль видалено" },
  });
}

/** Ті самі рядки без правки — «План → Мета капіталу й прогноз». Без
 *  рубежів картки немає: порожнє місце там нічого не пояснює.
 *  shift — відповідь /api/goal-shift або null: звідти «було». */
export function milestonesHTML(ctx, shift) {
  const list = (ctx.summary || {}).capital_milestones || [];
  if (!list.length) return "";
  const rows = list.map((m) => ({
    id: m.id, name: m.name, due_date: m.due_date,
    amount: { amount: String(m.amount_native), currency: m.currency },
  }));
  return `<div class="card">${head}
    ${gridHTML(ctx, rows, false, shift)}
    <div class="sub-xs">Змінити — у <a class="lnk"
      href="${routeFor("policy/strategy/main")}">Політика → Стратегія</a>.</div>
  </div>`;
}
