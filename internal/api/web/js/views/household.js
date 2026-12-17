// «Усі портфелі»: скільки в домі грошей разом, у чому вони й де лежать.
//
// Усі числа — з сервера (GET /api/household, engine/household.go): там же
// записано, чому банки зводяться за назвою й чому спільної мети, запасу й
// кривої тут немає.
//
// Панель не зникає, доки портфель один: довід при PANE_SETS у nav.js.

import { esc, uah0, signedUAH, pct, dayMonth } from "../format.js";
import { tile, empty } from "../components.js";
import { opsGrid } from "../grid.js";
import { disclosure } from "../disclosure.js";
import { infoBtn } from "../info.js";
import { routeFor } from "../routes.js";

const TITLE = `Усі портфелі ${infoBtn("household")}`;

const KIND = {
  bond: "Облігації", fund: "Фонди", deposit: "Вклади", reserve: "Резерв",
  goal: "Під цілі", npf: "Пенсійні фонди",
};
const placeName = (n) => ({ "": "Готівка", "—": "Установу не вказано" })[n] || esc(n);
const paperName = (r) => (r.kind === "npf" ? `НПФ «${esc(r.name)}»` : esc(r.name));
const delta = (d) => (d ? signedUAH(d.delta_uah) : "—");

function portfoliosTable(d) {
  const t = d.total;
  const num = (key, label, cell, prio) => ({ key, label, num: true, cls: "nowrap", cell, prio });
  const cols = [
    { key: "name", label: "Портфель", cell: (r) => (r.slug ? esc(r.name) : "<b>Разом</b>") },
    num("capital", "Капітал", (r) => uah0(r.capital_uah)),
    num("debt", "Борги", (r) => (r.debt_uah ? uah0(r.debt_uah) : "—")),
    num("net", "Чистими", (r) => uah0(r.net_worth_uah), 3),
    num("usd", "USD", (r) => pct(r.usd_share_pct), 3),
    num("eur", "EUR", (r) => pct(r.eur_share_pct), 3),
    num("delta", "За 30 днів", (r) => delta(r.delta), 3),
  ];
  return opsGrid({ caption: "Портфелі поруч", cols, rows: [...d.portfolios, t] });
}

/** Річ × портфель. Ліміт показують лише перевищенням: смуг тут немає, бо
 *  він чужий для решти портфелів і стояти шкалою не має права. */
function spreadTable(d, rows, { caption, label, name }) {
  return opsGrid({
    caption,
    cols: [
      { key: "name", label, cell: name },
      ...d.portfolios.map((p, i) => ({
        key: `p${i}`, label: p.name, num: true, prio: 3, cls: "nowrap",
        cell: (r) => (r.amounts_uah[i] ? uah0(r.amounts_uah[i]) : "—"),
      })),
      { key: "total", label: "Разом", num: true, cls: "nowrap", cell: (r) => uah0(r.total_uah) },
      { key: "share", label: "Частка", num: true, cell: (r) => (r.over_uah
        ? `<span class="t-warn">${pct(r.share_pct)}</span>
          <div class="sub-xs t-warn">понад ліміт на <span class="nowrap">${uah0(r.over_uah)}</span></div>`
        : pct(r.share_pct)) },
    ],
    rows,
  });
}

function limitNote(limit, owner) {
  return limit
    ? `Ліміт ${pct(limit, 0)} — з портфеля «${esc(owner)}», відкритого зараз.`
    : `У портфелі «${esc(owner)}» ліміту не задано, тож перевищень тут не позначено.`;
}

function card(ctx, d) {
  const t = d.total;
  const sub = (s) => `<div class="sub">${s}</div>`;
  const owner = (d.portfolios.find((p) => p.slug === ctx.portfolio) || d.portfolios[0]).name;
  const shared = d.papers.filter((r) => r.amounts_uah.filter(Boolean).length > 1).length;
  const over = d.papers.filter((r) => r.over_uah).length;
  const hint = [shared ? `спільних: ${shared}` : "", over ? `понад ліміт: ${over}` : ""]
    .filter(Boolean).join(" · ");
  return `<div class="card">
    <h2 class="h-row">${TITLE}</h2>
    <div class="tiles flush">
      ${tile("Разом", uah0(t.capital_uah), t.delta
    ? sub(`${delta(t.delta)} з ${dayMonth(t.delta.from_date)}, внесено ${signedUAH(t.delta.contributed_uah) || uah0(0)}`)
    : sub("за 30 днів порівняти ще нема з чим"), { hero: true })}
      ${t.debt_uah ? tile("Чистими", uah0(t.net_worth_uah), sub(`боргів ${uah0(t.debt_uah)}`)) : ""}
      ${tile("У валюті", pct(t.usd_share_pct + t.eur_share_pct),
    sub(`USD ${pct(t.usd_share_pct)} · EUR ${pct(t.eur_share_pct)}`))}
    </div>
    ${portfoliosTable(d)}
  </div>
  <div class="card">
    <h2>Де лежить</h2>
    <div class="note">Однакові назви в різних портфелях зведено в один рядок.
      ${limitNote(d.limit_broker_pct, owner)}</div>
    ${spreadTable(d, d.places, { caption: "Установи за портфелями", label: "Установа",
    name: (r) => placeName(r.name) })}
    ${disclosure("household-papers", "Папери й фонди", `<div class="note">${
    limitNote(d.limit_isin_pct, owner)}</div>${spreadTable(d, d.papers, {
    caption: "Папери й фонди за портфелями", label: "Що", name: paperName })
    || empty("", "Паперів і фондів ще немає.")}`, hint)}
  </div>
  <div class="card">
    <h2>З чого складається</h2>
    ${spreadTable(d, d.kinds, { caption: "Склад за видами", label: "Вид",
    name: (r) => KIND[r.kind] })}
  </div>`;
}

export function householdHTML(ctx, d) {
  if (!d) return `<div class="card"><h2>${TITLE}</h2>${empty("", "Бекенд не віддав зведення.")}</div>`;
  if (d.portfolios.length < 2) {
    return `<div class="card"><h2 class="h-row">${TITLE}</h2>${empty("Портфель поки один",
      "Зводити нема з чим. Заведи другий — і тут стане видно, скільки грошей разом і скільки з них в одному банку.",
      { href: routeFor("settings/portfolios/main"), label: "Портфелі" })}</div>`;
  }
  if (!d.total.capital_uah && !d.total.debt_uah) {
    return `<div class="card"><h2 class="h-row">${TITLE}</h2>${empty("", "В усіх портфелях поки порожньо.")}</div>`;
  }
  return card(ctx, d);
}
