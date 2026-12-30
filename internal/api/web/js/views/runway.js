// «Якщо зникне дохід»: на скільки вистачить грошей і що діставати першим.
//
// Усі числа й сам порядок — з сервера (GET /api/runway, engine/runway.go):
// там же записано, чому черга саме така й чому головний строк — без продажу
// облігацій.
//
// Поруч із «Якщо гривня впаде», а не в «Плані» біля «На скільки вистачить»:
// та картка питає про життя з портфеля на пенсії, ця — про аварію завтра.

import { esc, uah0, humanMonths, monthYear, dayMonth } from "../format.js";
import { tile, empty, needsSetting } from "../components.js";
import { opsGrid } from "../grid.js";
import { disclosure } from "../disclosure.js";
import { infoBtn } from "../info.js";
import { routeFor } from "../routes.js";
import { pref, setPref } from "../uistate.js";

const LOST_KEY = "oi.runway.lost";
const TITLE = `Якщо зникне дохід ${infoBtn("runway")}`;

/** Відповідь сервера для обраного джерела. Джерело могли видалити або
 *  перемкнути портфель — тоді вибір скидається на «весь дохід». */
export async function loadRunway(ctx) {
  const lost = pref(LOST_KEY, null, "");
  const d = await ctx.soft("runway" + (lost ? `?lost=${encodeURIComponent(lost)}` : ""), null);
  if (d || !lost) return d;
  setPref(LOST_KEY, "");
  return ctx.soft("runway", null);
}

const span = (d) => (d.capped ? `понад ${humanMonths(d.months)}`
  : d.months ? humanMonths(d.months) : "менше місяця");

// Одне джерело вибирати нема з чого: «зник весь дохід» і «зникло воно» —
// те саме.
function picker(d) {
  if (d.incomes.length < 2) return "";
  const cur = pref(LOST_KEY, null, "");
  const opt = (v, t) => `<option value="${v}"${String(v) === cur ? " selected" : ""}>${esc(t)}</option>`;
  return `<select data-runway-lost aria-label="Який дохід зникне">${opt("", "Зникне весь дохід")}${
    d.incomes.map((i) => opt(i.id, `Зникне лише «${i.name}»`)).join("")}</select>`;
}

const STEP_NAME = {
  reserve: () => "Резерв: готівка й папери",
  goals: () => "Відкладене під цілі",
  deposit: (s) => `Вклад${s.name ? " · " + esc(s.name) : ""}`,
  fund: (s) => `Фонд · ${esc(s.name)}`,
};

function price(s) {
  if (s.matured && !s.from) return "нічого";
  if (s.kind === "reserve") return "нічого: для цього він і є";
  if (s.kind === "goals") return "ціль доведеться відсунути";
  if (s.kind === "deposit") {
    return (s.goal ? `ціль «${esc(s.goal)}» і ` : "") + "відсотки: розірвуть цілком";
  }
  return s.tax_uah ? `податок ${uah0(s.tax_uah)}` : "податку немає";
}

function when(s) {
  if (s.matured) {
    // Фонд продають частинами, тож черга могла почати його раніше, ніж він закрився.
    const own = `<span class="muted">${s.from ? "решта прийде сама"
      : s.kind === "fund" ? "закриється сам" : "погаситься сам"} · ${monthYear(s.to)}</span>`;
    return s.from ? `${monthYear(s.from)}<br>${own}` : own;
  }
  if (!s.from) return `<span class="muted">не дійде</span>`;
  return s.from === s.to ? monthYear(s.from) : `${monthYear(s.from)} — ${monthYear(s.to)}`;
}

function queue(d) {
  return `<h3>Що діставати й коли</h3>${opsGrid({
    caption: "Звідки брати гроші, за чергою",
    cols: [
      { key: "n", label: "№", cell: (_, i) => i + 1 },
      { key: "what", label: "Звідки", cell: (s) => STEP_NAME[s.kind](s)
        + (s.until ? `<div class="muted fine-xs">${s.reserve ? "резервний, " : ""}до ${dayMonth(s.until)}</div>` : "") },
      { key: "sum", label: "На руки", num: true, cell: (s) => uah0(s.amount_uah) },
      { key: "when", label: "Коли", cell: when },
      { key: "price", label: "Чого коштує", prio: 3, cell: price },
    ],
    rows: d.steps,
    empty: "Діставати нема звідки: ні резерву, ні цілей, ні відкличних вкладів, ні фондів.",
  })}
  <div class="muted fine">Купони, погашення й дивіденди приходять самі та витрачаються раніше
    за все це.</div>`;
}

/** Те, чого в черзі немає, — словами. Інакше число читалось би як «далі
 *  нічого», хоч попереду може лежати більшість портфеля. */
function outside(d) {
  const bonds = !d.bonds_uah ? "" : `<div class="note">Облігації, якщо їх продати, дадуть ще ≈ <b>${uah0(d.bonds_uah)}</b>${
    d.capped ? "" : d.bonds_months > d.months
      ? ` — з ними вистачить на <b>${span({ capped: d.bonds_capped, months: d.bonds_months })}</b>`
      : " — на повний місяць цього не досить"}.</div>`;
  const parts = [
    d.locked_uah ? `безвідкличні вклади на <b>${uah0(d.locked_uah)}</b> — лише в строк` : "",
    d.npf_uah ? `НПФ на <b>${uah0(d.npf_uah)}</b> — до пенсійного віку` : "",
  ].filter(Boolean);
  if (!parts.length) return bonds;
  return `${bonds}<div class="note">${d.capped ? "Поза розрахунком" : "На той момент ще лишаться"}:
    ${parts.join("; ")}.</div>`;
}

function months(d) {
  const any = (k) => d.rows.some((r) => r[k]);
  const col = (key, label, prio) => (any(key)
    ? [{ key, label, prio, num: true, cell: (r) => (r[key] ? uah0(r[key]) : "") }] : []);
  return disclosure("runway-months", "По місяцях", opsGrid({
    caption: "Запас по місяцях",
    cols: [
      { key: "month", label: "Місяць", cell: (r) => monthYear(r.month) },
      ...col("spend_uah", "Витрати", 3),
      ...col("debt_uah", "Борги", 3),
      ...col("planned_uah", "Заплановане", 3),
      ...col("income_uah", "Дохід", 3),
      ...col("payouts_uah", "Виплати", 3),
      ...col("taken_uah", "Дістати"),
      { key: "left", label: "Лишиться", num: true, cell: (r) => (r.short_uah
        ? `<span class="t-danger">бракує ${uah0(r.short_uah)}</span>` : uah0(r.left_uah)) },
    ],
    rows: d.rows,
  }));
}

/** Перший місяць дорожчий за звичайний: на нього лягають борг картки й усе
 *  прострочене. Без цього рядка «менше місяця» стояло б поруч із сумою, якої
 *  на місяць начебто вистачає. */
function firstMonth(d) {
  const r = d.rows[0];
  const more = [r.debt_uah && `борги ${uah0(r.debt_uah)}`, r.planned_uah && `заплановане ${uah0(r.planned_uah)}`]
    .filter(Boolean).map((t) => `<span class="need-sum">${t}</span>`);
  return more.length && `${monthYear(r.month)} — ${uah0(r.need_uah)}, бо ще ${more.join(" і ")}`;
}

export function runwayCard(d) {
  if (!d) return `<div class="card"><h2>${TITLE}</h2>${empty("", "Бекенд не віддав розрахунок.")}</div>`;
  if (!d.known) {
    return needsSetting(TITLE, "Запас міряється місяцями життя, тож спершу задай «місячні витрати».",
      routeFor("policy/money/main"));
  }
  const sub = (t) => (t ? `<div class="sub">${t}</div>` : "");
  return `<div class="card">
    <h2 class="card-head"><span>${TITLE}</span>${picker(d)}</h2>
    <div class="tiles flush">
      ${tile("Вистачить на", span(d), sub(d.capped
    ? "далі не рахуємо" : `перший непокритий — ${monthYear(d.short_month)}`),
  { hero: true, tone: d.capped ? "t-ok" : d.months < 3 ? "t-danger" : "" })}
      ${tile("Треба на місяць", uah0(d.spend_uah), sub(firstMonth(d)))}
      ${tile("Можна дістати", uah0(d.reach_uah), sub(`з них під рукою ${uah0(d.cash_uah)}`))}
      ${d.tighter.map((t) => tile(`Якщо стиснути на ${t.cut_pct}%`, span(t),
    sub(`${uah0(t.spend_uah)} на місяць`))).join("")}
    </div>
    ${outside(d)}
    ${queue(d)}
    ${months(d)}
  </div>`;
}

export function wireRunway(ctx, main) {
  main.querySelector("[data-runway-lost]")?.addEventListener("change", (e) => {
    setPref(LOST_KEY, e.target.value);
    ctx.reload();
  });
}
