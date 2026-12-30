// «Журнал»: усі записи портфеля однією стрічкою — знайти, порахувати,
// перевірити, чи не внесено двічі.
//
// Шукає, рахує й упорядковує сервер (GET /api/journal, engine/journal.go):
// підсумок мусить бути про все знайдене, а не про показане.
//
// ТУТ НЕ ПРАВЛЯТЬ. Клік веде на сторінку самого запису, де форма вже є:
// друга форма на ту саму сутність розійшлася б із першою (той самий довід,
// що при record() у portfolio-view.js).

import { esc, money, dayMonth, plural, today } from "../format.js";
import { text, date, check, selectOf, formHTML } from "../fields.js";
import { empty, kindPill } from "../components.js";
import { opsGrid } from "../grid.js";
import { infoBtn } from "../info.js";
import { portfolioRows } from "../master.js";
import { seg, routeFor } from "../routes.js";
import { KIND_LABEL, bondLabel } from "../constants.js";

const TITLE = `Журнал ${infoBtn("journal")}`;
const KINDS = ["bond", "fund", "deposit", "reserve", "goal", "npf", "debt"];
const PAGE = 200;

// Фільтр живе, доки відкрита вкладка браузера: сходити на сторінку запису й
// повернутись до того самого пошуку. У localStorage він не лягає навмисно —
// журнал, який завтра відкрився б із забутим фільтром, виглядав би так, ніби
// записи зникли. Портфель у парі з ним: установи в кожного свої.
const fresh = () => ({ q: "", kind: "", place: "", from: "", to: "", sort: "", schedule: false, repeats: false });
let saved = { portfolio: "", f: fresh(), limit: PAGE };

function path({ f, limit }) {
  const p = new URLSearchParams();
  for (const [k, v] of Object.entries(f)) if (v) p.set(k, v === true ? "1" : v);
  p.set("limit", String(limit));
  return "journal?" + p;
}

function filterHTML(f, d) {
  return formHTML({
    id: "journalForm", cls: "filters", submit: "Шукати", fields: [
      text("q", "Знайти", { value: f.q, ph: "слово, сума, ISIN, банк" }),
      selectOf("kind", "Вид", [["", "усі"], ...KINDS.map((k) => [k, KIND_LABEL[k]])], f.kind),
      selectOf("place", "Де", [["", "будь-де"], ...d.places.map((p) => [p, p])], f.place),
      date("from", "Від", { value: f.from }),
      date("to", "До", { value: f.to }),
      selectOf("sort", "Спершу", [["", "останні за датою"], ["added", "щойно додані"]], f.sort),
      check("schedule", "Купони, погашення й відсотки", { checked: f.schedule }),
      // Галочки немає, доки збігів немає: вона обіцяла б знахідку.
      d.repeats || f.repeats ? check("repeats", `Лише схожі на повтор (${d.repeats})`, { checked: f.repeats }) : "",
    ],
  });
}

/** Куди веде запис: туди, де його ВИДНО, а не просто до його позиції.
 *
 *  Останній сегмент — згорнута секція, яку треба розкрити (app.js, _reveal):
 *  продане й погашене рядка в «Портфелі» вже не має і лежить під «Позиціями».
 *  Внески НПФ стоять біля своєї форми, а не в «Що маю». Виплати за графіком
 *  ніхто не записував — вони в календарі, і ті, що вже минули, в архіві. */
export function hrefOf(r, known) {
  if (r.scheduled) return `${routeFor("plan/payouts/main")}/${r.date < today() ? "past" : "ahead"}`;
  if (r.item === "debts") return `${routeFor("plan/debts/journal")}/debt-journal`;
  if (r.item === "reserve") return routeFor("portfolio/reserve/have");
  if (!known.has(r.item)) return `${routeFor("portfolio/all/positions")}/${seg(r.item)}`;
  return `#/portfolio/${seg(r.item)}/${r.kind === "npf" ? "record" : "have"}`;
}

function what(r, known) {
  const name = `${esc(r.what)}${r.name ? ` · ${esc(r.name)}` : ""}`;

  const sub = [
    r.qty ? `${r.qty} шт` : "",
    r.note ? esc(r.note) : "",
    r.tax ? `утримано податку ${money(r.tax)}` : "",
    r.scheduled ? "пораховано за графіком" : "",
    r.repeat ? `<span class="t-warn">є такий самий запис</span>` : "",
  ].filter(Boolean).join(" · ");
  return `${r.kind === "bond" ? kindPill("bond", bondLabel(r.name)) : kindPill(r.kind)} <a class="lnk" href="${hrefOf(r, known)}">${name}</a>
    ${sub ? `<div class="sub-xs">${sub}</div>` : ""}`;
}

function listHTML(d, f, known) {
  const filtered = Object.entries(f).some(([k, v]) => v && k !== "sort");
  if (!d.recorded && !d.count) {
    return empty("Записів ще немає", "Тут зберуться всі купівлі, вклади, рухи резерву, цілей і боргів.",
      { href: routeFor("portfolio/all/record"), label: "Записати" });
  }
  const reset = filtered ? `<button type="button" class="sm" data-journal-reset>Прибрати фільтри</button>` : "";
  if (!d.count) return `${empty("", "Нічого не знайдено.")}${reset}`;
  const sum = d.totals.map((t) => [
    Number(t.out.amount) ? `пішло <b class="nowrap">${money(t.out)}</b>` : "",
    Number(t.in.amount) ? `прийшло <b class="nowrap">${money(t.in)}</b>` : "",
  ].filter(Boolean).join(", ")).filter(Boolean).join(" · ");
  const more = d.count - d.rows.length;
  return `<div class="note">${d.count} ${plural(d.count, "запис", "записи", "записів")}${sum ? ": " + sum : ""}. ${reset}</div>
    ${opsGrid({
    caption: "Записи портфеля: дата, що, де, сума",
    cols: [
      { key: "date", label: "Дата", cell: (r) => dayMonth(r.date) },
      { key: "what", label: "Що", cell: (r) => what(r, known) },
      { key: "place", label: "Де", prio: 3, cell: (r) => esc(r.place || "—") },
      ...(f.sort === "added" ? [{ key: "added", label: "Додано", cls: "nowrap", prio: 3,
        cell: (r) => (r.added ? dayMonth(r.added) : "—") }] : []),
      { key: "sum", label: "Сума", num: true, cls: "nowrap",
        cell: (r) => `${r.in ? "+" : "−"}${money(r.amount)}` },
    ],
    rows: d.rows,
  })}
    ${more > 0 ? `<button type="button" class="sm" data-journal-more>Показати ще ${Math.min(more, PAGE)} з ${more}</button>` : ""}`;
}

export async function drawJournal(ctx, main) {
  if (saved.portfolio !== ctx.portfolio) saved = { portfolio: ctx.portfolio, f: fresh(), limit: PAGE };
  const known = new Set(portfolioRows(ctx, ctx.positions || {}).map((r) => r.id));
  const first = await ctx.soft(path(saved), null);
  if (!first) {
    main.innerHTML = `<div class="card"><h2 class="h-row">${TITLE}</h2>${empty("", "Бекенд не віддав журналу.")}</div>`;
    return;
  }
  main.innerHTML = `<div class="card"><h2 class="h-row">${TITLE}</h2>
    ${first.recorded ? filterHTML(saved.f, first) : ""}<div data-journal-list aria-live="polite"></div></div>`;
  const form = main.querySelector("#journalForm");
  const list = main.querySelector("[data-journal-list]");

  const paint = (d) => {
    list.innerHTML = listHTML(d, saved.f, known);
    list.querySelector("[data-journal-more]")?.addEventListener("click", () => {
      saved.limit += PAGE;
      load();
    });
    list.querySelector("[data-journal-reset]")?.addEventListener("click", () => {
      saved.f = { ...fresh(), sort: saved.f.sort };
      saved.limit = PAGE;
      drawJournal(ctx, main);
    });
  };
  // Відповіді можуть прийти не в тому порядку, в якому набирали; малює лише
  // остання, інакше під словом «прут» лишився б список за «пу».
  let turn = 0;
  const load = async () => {
    const mine = ++turn;
    const d = await ctx.soft(path(saved), null);
    if (mine === turn && d) paint(d);
  };
  const read = () => {
    for (const k of Object.keys(saved.f)) {
      const el = form[k];
      if (el) saved.f[k] = el.type === "checkbox" ? el.checked : el.value.trim();
    }
    saved.limit = PAGE;
    load();
  };
  let timer;
  form?.addEventListener("input", () => {
    clearTimeout(timer);
    timer = setTimeout(read, 250);
  });
  form?.addEventListener("submit", (e) => {
    e.preventDefault();
    clearTimeout(timer);
    read();
  });
  paint(first);
}
