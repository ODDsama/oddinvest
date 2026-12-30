// Ринкові ціни ОВДП: у кого й почім.
//
// Модуль спільний, як fund-ops.js і npf.js, бо читачів двоє: розкриття
// паперу в позиціях (таблиця продавців і форма ручної ціни) і сторінка
// налаштувань брокерів (зіставлення). Дані завантажує сторінка, кладе їх
// сюди через setQuotes, а рендер бере вже готове — щоб розкриття рядка не
// било в мережу.
//
// # ЧОМУ ЦІНА ВЗАГАЛІ ВИДНА ЛЮДИНІ
//
// Її оновлює лише натискання кнопки: фонової джоби немає навмисно
// (jobs/quotes.go). Тому вік ціни показується ЗАВЖДИ — і поруч із кожним
// продавцем, і одним штампом угорі. Ціна без дати виглядала б однаково
// свіжою і сьогодні, і через три тижні.

import { esc, money as fmtMoney, dayMonth } from "./format.js";
import { opsGrid } from "./grid.js";
import { formHTML, money as moneyField, date as dateField, fxRate } from "./fields.js";
import { refSelect, refValue } from "./refs.js";
import { onSubmit, onDelete } from "./forms.js";
import { isExternalBond } from "./constants.js";

let DOC = { rows: [], sources: [], fetched_at: "" };
// Довідник брокерів — для вибору продавця у формі ручної ціни.
let BROKERS = [];

export function setQuotes(doc, brokers = []) {
  BROKERS = brokers;
  DOC = doc && Array.isArray(doc.rows) ? doc : { rows: [], sources: [], fetched_at: "" };
}

export function quotesDoc() { return DOC; }

function rowsFor(isin) {
  return (DOC.rows || []).filter((q) => q.isin === String(isin || "").toUpperCase());
}

/** Штамп свіжості плюс кнопка обходу.
 *
 *  Кнопка руками, а не через кит: кит покриває поля, форми й таблиці, а
 *  <button> у views/ дозволений (Makefile: ui-kit-boundary). Заводити
 *  функцію кита заради однієї кнопки означало б абстракцію з одним
 *  користувачем. */
export function quotesBarHTML(at = DOC.fetched_at) {
  const when = at
    ? `оновлено ${esc(dayMonth(at.slice(0, 10)))}`
    : "ще жодного разу не оновлювались";
  return `<div class="row-h mb-sm">
    <span class="fine-xs muted">Ціни брокерів: ${when}</span>
    <button type="button" id="quotesRefresh" class="sm">Оновити ціни</button>
  </div>`;
}

/** Ціни одного паперу — усі відомі продавці.
 *
 *  Показуємо й тих, у кого рахунку немає: як орієнтир «де взагалі дешевше»
 *  це чесно, доки поруч написано, що рахунку там немає. У квиток така ціна
 *  не потрапляє — відбір іде лише по зіставлених (quotes_pick.go). */
export function quotesTableHTML(isin, currency) {
  const rows = rowsFor(isin);
  if (!rows.length) {
    return `<h4 class="mt">Ціни брокерів</h4>
      <p class="fine-xs muted">Цін для цього паперу ще немає.
      ${isExternalBond(isin) ? "ОЗДП джерело не веде — впиши ціну руками нижче."
    : "Натисни «Оновити ціни» вгорі списку або впиши ціну руками нижче."}</p>`
      + manualFormHTML(isin, currency);
  }
  return `<h4 class="mt">Ціни брокерів</h4>` + opsGrid({
    cols: [
      {
        key: "source", label: "Продавець",
        cell: (q) => esc(q.source)
          + ` <span class="fine-xs muted">${q.mine ? `твій — ${esc(q.mine)}`
            : BROKERS.some((b) => !b.quote_source && b.name === q.source) ? "твій, у довідниках не зіставлений"
              : "рахунку немає"}</span>`,
      },
      { key: "price", label: "Ціна за 1 шт", num: true, cell: (q) => fmtMoney(q.price) },
      { key: "date", label: "На дату", cell: (q) => esc(dayMonth(q.date)) },
      {
        // Ручну ціну видно окремо: вона така сама з вигляду, а оновити її
        // може лише людина — і саме тому старіє непомітно.
        key: "origin", label: "Звідки", cls: "muted", prio: 3,
        cell: (q) => (q.origin === "manual" ? "вписана руками" : "джерело"),
      },
      {
        key: "act", label: "",
        cell: (q) => (q.origin === "manual"
          ? `<button type="button" class="sm warn" data-qdel="1"
               data-isin="${esc(q.isin)}" data-source="${esc(q.source)}" data-date="${esc(q.date)}"
               title="Прибрати" aria-label="Прибрати ручну ціну ${esc(q.source)}">✕</button>`
          : ""),
      },
    ],
    rows: rows.map((q, i) => ({ ...q, id: i })),
    caption: `Ціни ${esc(isin)}: продавець, ціна за штуку, дата, походження`,
  }) + manualFormHTML(isin, currency);
}

/** Форма ручної ціни.
 *
 *  Потрібна там, де джерело не покриває брокера: nord ОВДП продає, а цін
 *  не публікує ніде. Підпис поля каже, ЯКУ ціну вписувати — брудну, разом
 *  із НКД, тобто те, що спишуть за штуку. Дві різні за складом ціни в
 *  одній таблиці зробили б дохідність несумісною між рядками. */
function manualFormHTML(isin, currency) {
  return `<details class="mt"><summary class="fine-xs">Вписати ціну руками</summary>`
    + formHTML({
      id: "",
      cls: "mt-sm",
      attrs: { "data-quote-form": isin },
      fields: [
        refSelect(null, { name: "source", ref: "seller", items: BROKERS, required: true }),
        moneyField("price", "Ціна за 1 шт, брудна (з накопиченим купоном)", { required: true }),
        currency && currency !== "UAH" ? fxRate() : "",
        dateField("date", "На дату"),
      ],
      submit: "Зберегти ціну",
    })
    + `<p class="fine-xs muted">Число з додатка брокера — те, що спишуть за одну штуку
       разом із накопиченим купоном. Старіє так само, як ціни джерела: через кілька
       днів застосунок перестане на неї спиратись.${isExternalBond(isin)
    ? " Для ОЗДП — ціна за 1 $ номіналу (0,70345); за останньою з них рахується вартість у капіталі." : ""}</p></details>`;
}

/** Проводка: кнопка обходу, форми ручної ціни, видалення.
 *
 *  Усі три частини терплять відсутність своїх цілей, як решта wire-функцій:
 *  сторінка без кнопки чи без розкриттів просто нічого не підв'яже. */
export function wireQuotes(ctx, main) {
  const btn = main.querySelector("#quotesRefresh");
  if (btn) {
    btn.addEventListener("click", async () => {
      // Прохід синхронний (jobs/quotes.go): кнопка мусить сказати, що вона
      // зайнята, інакше її натиснуть удруге й підуть по тих самих сторінках
      // ще раз.
      btn.disabled = true;
      btn.setAttribute("aria-busy", "true");
      const was = btn.textContent;
      // Обхід покриває ВЕСЬ довідник (близько двохсот сторінок по
      // півсекунди), тобто це хвилини, а не секунди. Підпис мусить це
      // сказати: мовчазна кнопка на другій хвилині читається як зависла.
      btn.textContent = "Питаю ціни в усіх продавців… це кілька хвилин";
      try {
        const res = await ctx.api("POST", "quotes/refresh", {});
        const bits = [`оновлено ${res.stored}`];
        if (res.noprice) bits.push(`${res.noprice} без пропозицій`);
        if (res.missing) bits.push(`${res.missing} немає в джерела`);
        if (res.failed) bits.push(`${res.failed} не вийшло`);
        // Без поради натиснути ще раз: порядок обходу сталий, і повтор
        // спитав би ті самі папери (jobs/quotes.go, quotesCap).
        if (res.skipped) bits.push(`${res.skipped} не влізли в обхід — їхні ціни не оновлено`);
        ctx.toast(`Ціни: ${bits.join(", ")}`);
        await ctx.reload();
      } catch (e) {
        ctx.toast(String(e.message || e), false);
        btn.disabled = false;
        btn.removeAttribute("aria-busy");
        btn.textContent = was;
      }
    });
  }
  main.querySelectorAll("[data-quote-form]").forEach((form) => {
    onSubmit(ctx, form, (f) => ({
      path: "quotes/manual",
      body: {
        isin: f.dataset.quoteForm,
        source: refValue(f, "source"),
        price: f.elements.price.value.trim(),
        rate: f.elements.rate ? f.elements.rate.value.trim() : "",
        date: f.elements.date.value,
      },
      msg: "Ціну збережено",
    }));
  });
  onDelete(ctx, main, "[data-qdel]", (el) => ({
    path: `quotes/manual/${encodeURIComponent(el.dataset.isin)}`
      + `?source=${encodeURIComponent(el.dataset.source)}`
      + `&date=${encodeURIComponent(el.dataset.date)}`,
    confirm: `Прибрати ручну ціну ${el.dataset.source} за ${el.dataset.date}?`,
    yes: "Прибрати",
    msg: "Ціну прибрано",
  }));
}
