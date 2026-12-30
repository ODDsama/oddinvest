// «Налаштування → Аркуш для близьких»: сторінка, яку роздруковують і кладуть
// у теку з документами.
//
// Читає її людина, що застосунку не бачила. Тому тут повні дати з роком,
// слова замість скорочень і жодної дохідності. Суми приходять у валюті
// договору, підсумок — у гривні (engine/family_sheet.go): перемикач валюти
// в шапці цієї сторінки не стосується.
//
// Друк робить сам браузер (window.print і @media print у base.css), окремого
// PDF немає навмисно: «Зберегти як PDF» є в тому самому вікні друку, а
// генератор на сервері був би залежністю заради одного аркуша.
//
// Нагадувань «онови аркуш» і юридичних порад тут немає теж: що робити
// спадкоємцям, залежить від закону на той день і від заповіту, і застарілий
// абзац у теці гірший за відсутній. Місце для цього — примітка власника.

import { esc, money, dayMonth, today } from "../format.js";
import { onSubmit } from "../forms.js";
import { textarea, formHTML } from "../fields.js";
import { opsGrid } from "../grid.js";
import { infoBtn } from "../info.js";
import { isExternalBond } from "../constants.js";

const placeName = (n) => ({ "": "Готівка", "—": "Установу не вказано" })[n] || n;

/** Дата для паперу — завжди з роком: аркуш читатимуть не цього місяця. */
const onPaper = (iso) => {
  const d = dayMonth(iso);
  const y = iso.slice(0, 4);
  return d.endsWith(y) ? d : `${d} ${y}`;
};

function itemHTML(it) {
  const sub = (s) => (s ? `<div class="sub-xs">${s}</div>` : "");
  const name = esc(it.name || "");
  switch (it.kind) {
  case "bond":
    return `Облігації ${isExternalBond(it.name) ? "зовнішньої" : "внутрішньої"} державної позики${sub(`${name} · ${it.qty} шт.${
      it.reserve ? " · запас на чорний день, брокер викупить будь-коли" : ""}`)}`;
  case "fund":
    return `Сертифікати фонду «${name}»${sub(it.qty ? `${it.qty} шт.` : "")}`;
  case "npf":
    return `Пенсійний фонд «${name}»`;
  case "deposit":
    return `Вклад${sub([it.reserve ? "запас на чорний день" : "",
      it.goal ? `відкладено на «${esc(it.goal)}»` : "",
      it.revocable ? "можна забрати достроково" : ""].filter(Boolean).join(" · "))}`;
  case "goal":
    return `Відкладено на «${name}»${sub(esc(it.place || ""))}`;
  default:
    return `Запас на чорний день${sub(esc(it.place || ""))}`;
  }
}

function untilHTML(it) {
  if (!it.until) return "—";
  if (it.kind === "npf") return `виплати з ${onPaper(it.until)}`;
  return it.kind === "fund" ? `закриття фонду ${onPaper(it.until)}` : onPaper(it.until);
}

const noteHTML = (t) => (t ? `<div class="sheet-note">${esc(t)}</div>` : "");

function placeHTML(p, note) {
  return `<section class="sheet-part">
    <h3 class="sheet-h"><span>${esc(placeName(p.name))}</span><span>${money(p.total_uah)}</span></h3>
    ${noteHTML(note)}
    ${opsGrid({
    cls: "sheet-t",
    caption: `${placeName(p.name)}: що лежить, до якого дня й скільки`,
    rows: p.items,
    cols: [
      { key: "what", label: "Що", cell: itemHTML },
      { key: "until", label: "До якого дня", cell: untilHTML },
      { key: "sum", label: "Сума", num: true, cls: "nowrap",
        cell: (it) => (it.amount ? money(it.amount) : "невідомо") },
    ],
  })}
  </section>`;
}

function debtsHTML(d) {
  if (!d.debts.length) return `<div class="note">Боргів не записано.</div>`;
  return opsGrid({
    cls: "sheet-t",
    caption: "Борги: кому, найближчий платіж і скільки лишилось",
    rows: d.debts,
    cols: [
      { key: "what", label: "Борг", cell: (x) => `${esc(x.name)}<div class="sub-xs">${
        [x.kind === "card" ? "кредитна картка" : "розстрочка", esc(x.place || ""), esc(x.note || "")]
          .filter(Boolean).join(" · ")}</div>` },
      { key: "next", label: "Найближчий платіж", cell: (x) => (x.next_date
        ? `${money(x.next_amount)}<div class="sub-xs">${
          x.next_date < d.date ? "строк минув" : "до"} ${onPaper(x.next_date)}</div>${
          x.last_date ? `<div class="sub-xs">останній — ${onPaper(x.last_date)}</div>` : ""}` : "—") },
      { key: "owed", label: "Лишилось", num: true, cls: "nowrap", cell: (x) => (x.owed
        ? `${money(x.owed)}${x.as_of ? `<div class="sub-xs">звірено ${onPaper(x.as_of)}</div>` : ""}`
        : "невідомо") },
    ],
  });
}

/** Примітки з налаштування family_notes. Зіпсований JSON — порожні
 *  примітки, а не впала сторінка: решта аркуша від них не залежить. */
function readNotes(settings) {
  try {
    const n = JSON.parse((settings || {}).family_notes || "{}") || {};
    return { general: n.general || "", places: n.places || {} };
  } catch (_) {
    return { general: "", places: {} };
  }
}

export async function family(ctx, main) {
  const [d, settings] = await Promise.all([
    ctx.api("GET", "family-sheet"), ctx.api("GET", "settings"),
  ]);
  const notes = readNotes(settings);
  const owner = (ctx.portfolios || []).length > 1
    ? (ctx.portfolios.find((p) => p.slug === ctx.portfolio) || {}).name : "";
  // Установи, у яких уже нічого не лежить або які перейменували, лишаються
  // у формі: інакше їхня примітка зникла б мовчки разом із назвою.
  const here = d.places.map((p) => p.name);
  const gone = Object.keys(notes.places).filter((k) => !here.includes(k));
  const names = [...here, ...gone];

  main.innerHTML = `<div class="card no-print">
    <h2 class="h-row">Аркуш для близьких ${infoBtn("familySheet")}</h2>
    <div class="note">Сторінка для друку: де лежать гроші, коли їх можна забрати, що винен і з
      чого почати. Роздрукуй і поклади до документів. Числа на папері старіють, тож
      передруковуй, коли щось суттєво зміниться.</div>
    <button type="button" id="fsPrint">Надрукувати або зберегти PDF</button>
  </div>
  <div class="card">
    <h2>Де лежать гроші${owner ? ` · ${esc(owner)}` : ""}</h2>
    <div class="note">Станом на ${onPaper(d.date || today())}. Разом ${money(d.total_uah)}${
  d.debts.length ? `, боргів ${money(d.debt_uah)}` : ""}.</div>
    ${notes.general ? `<section class="sheet-part"><h3 class="sheet-h">З чого почати</h3>
      ${noteHTML(notes.general)}</section>` : ""}
    ${d.places.map((p) => placeHTML(p, notes.places[p.name])).join("")
      || `<div class="note">Портфель порожній: записувати на аркуш ще нічого.</div>`}
    <section class="sheet-part"><h3 class="sheet-h">Борги</h3>${debtsHTML(d)}</section>
    <div class="note">Тут немає залишків на звичайних рахунках і картках: застосунок їх не веде.
      Облігації вказано за номіналом, а зовнішні й ті, що в запасі на чорний день, — за останньою
      відомою ціною. Вклади — без нарахованих відсотків, тож точна сума в установі може відрізнятись. Валюту перераховано в гривню за курсом НБУ.</div>
  </div>
  <div class="card no-print">
    <h2>Примітки на аркуш</h2>
    <div class="note"><b>Паролів, PIN-кодів і кодових слів сюди не пиши</b>: аркуш друкується, а
      примітки потрапляють у резервну копію відкритим текстом. Напиши, де їх знайти.</div>
    ${formHTML({
    id: "fsNotes", submit: "Зберегти примітки",
    fields: [
      textarea("general", "З чого почати", {
        value: notes.general, rows: 6,
        ph: "Кому подзвонити, де лежать документи й телефон, що оплатити першим",
      }),
      ...names.map((n, i) => textarea(`place${i}`,
        placeName(n) + (gone.includes(n) ? " — зараз тут нічого немає" : ""), {
          value: notes.places[n] || "", rows: 2,
          ph: "Номер договору, телефон підтримки, як зайти",
        })),
    ],
  })}
  </div>`;

  main.querySelector("#fsPrint").addEventListener("click", () => window.print());
  onSubmit(ctx, main.querySelector("#fsNotes"), (f) => {
    const places = {};
    names.forEach((n, i) => {
      const v = f[`place${i}`].value.trim();
      if (v) places[n] = v;
    });
    return {
      method: "PUT", path: "settings", msg: "Примітки збережено",
      body: { family_notes: JSON.stringify({ general: f.general.value.trim(), places }) },
    };
  });
}
