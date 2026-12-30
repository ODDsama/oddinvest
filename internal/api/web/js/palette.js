// Палітра: Ctrl+K — і будь-яка сторінка, рядок або форма за два-три
// символи.
//
// Сторінок уже за тридцять, дерево — три рівні (вкладка → рядок →
// панель), і «де та картка з податком» коштувало трьох кліків і памʼяті
// про те, під якою вкладкою вона живе. Тому шукає вона не лише за назвою:
// «податок», «бекап» і «купон» стоять у `words` дерева (nav.js), бо назви
// карток і звичні слова сторінка у своїй назві не несе. Палітра не додає адрес: усе, що
// вона знає, вона бере з тих самих таблиць, що й навігація (nav.js
// TABS/panesFor, master.js рядки, routes.js форми), тож адреси в ній
// відомі ЗА ПОБУДОВОЮ. web-routes-check динамічні посилання не бачить —
// і не мусить: тут немає жодного літерала «#/…», якого не було б у
// дереві.
//
// ПАСТКА, названа в app.js при _posData: список позицій вантажиться лише
// на вкладці «Портфель». Палітра з іншої вкладки довантажує його сама,
// один раз на відкриття — інакше папери й вклади в пошуку були б лише
// тоді, коли ти й так дивишся на них.
//
// Останні пʼять переходів — у localStorage під власним ключем, а не в
// uistate.js: той про розкриті рядки, і змішувати два різні питання під
// одним ключем означало б стирати одне при чистці другого.

import { esc } from "./format.js";
import { TABS, panesFor } from "./nav.js";
import { routeFor, seg } from "./routes.js";
import { portfolioRows, staticRows } from "./master.js";
import { loadPositionsData } from "./views/positions.js";
import { loadJSON, saveJSON } from "./uistate.js";

const RECENT_KEY = "oddinvest.palette";
const LIMIT = 12;

// Форми й картки, по які приходять прямо: [адреса, підпис, слова, що праворуч].
// Адреса — те, що розуміє routeFor; підписи тут, бо там лише адреси: форма не
// знає, як її звуть.
const FORMS = [
  ["portfolio/all/record/bond", "Записати покупку паперу", "купити купівля покупка папір овдп облігація лот"],
  ["portfolio/all/record/fund", "Операція з фондом", "купити продати сертифікат дивіденд"],
  ["portfolio/all/record/deposit", "Відкрити вклад", "новий депозит банк"],
  ["topup", "Поповнити вклад", "депозит"],
  ["portfolio/@first:deposit/record", "Розірвати вклад", "депозит достроково закрити"],
  ["portfolio/all/record/npf", "Внесок у НПФ", "пенсійний поповнити"],
  ["portfolio/@first:npf/record", "ЧВОПА пенсійного рахунку", "нпф вартість одиниці обіцянка"],
  ["portfolio/all/record/reserve", "Рух резерву", "подушка поповнити відкласти зняти"],
  ["portfolio/all/record/goal", "Нова ціль накопичення", "завести збирати на"],
  ["planflow", "Додати джерело доходу", "зарплата аванс"],
  ["plan/debts/reconcile", "Картка: звірити з банком", "баланс"],
  ["plan/expenses/main", "Планова витрата", "заплатити"],
  ["portfolio/all/year/tax", "Податок і файл для декларації", "податки csv звіт", "Рік"],
  ["portfolio/all/structure/balancer", "Балансир", "прийшли гроші поділити розкласти вирівняти", "Структура"],
];

const recent = () => loadJSON(RECENT_KEY, []);

// Приватний режим — палітра працює й без памʼяті.
const remember = (entry) =>
  saveJSON(RECENT_KEY, [entry, ...recent().filter((e) => e.href !== entry.href)].slice(0, 5));

/** Усі місця, куди можна піти: {label, sub, words, href}. */
export function entries(ctx, posData) {
  const out = [];
  for (const t of TABS) {
    if (t.mark) continue;
    let rows;
    if (t.dynamic === "positions") {
      rows = portfolioRows(ctx, posData || {});
    } else {
      rows = staticRows(t, ctx);
    }
    const seen = new Set();
    for (const r of rows) {
      // Папір, що лежить і в портфелі, і в резерві, має два рядки й одну
      // сторінку.
      if (seen.has(r.id)) continue;
      seen.add(r.id);
      const panes = panesFor(t.key, r.id);
      const own = (t.items || []).find((it) => it.id === r.id) || {};
      for (const p of panes) {
        const name = r.id === "all" ? t.label : r.name;
        // Група — теж слово: «ризики» знаходять і ті сторінки, що стоять під
        // ними другим рядком. «Записати нове» — кнопка, а не група на рейці.
        const head = panes.find((h) => h.key === p.of && !h.off);
        out.push({
          label: panes.length > 1 ? `${name} · ${p.off || !p.view ? p.label : `${p.label}: ${p.view}`}` : name,
          sub: r.id === "all" ? "" : t.label,
          words: [own.sub, own.words, p.words, head && head.label].filter(Boolean).join(" "),
          href: `#/${t.key}/${seg(r.id)}/${p.key}`,
          // Перша панель стоїть серед решти, як сам рядок: за «боргами» чи назвою
          // вкладу йдуть подивитись стан, а не звіряти чи записувати.
          at: p === panes[0] ? name : "",
        });
      }
    }
  }
  // Поповнити — перший вклад, який поповнення приймає: маркер «перший вклад»
  // (routes.js) про це не знає й привів би на сторінку, де форми немає.
  const grows = new Set(((posData || {}).deposits || []).filter((d) => d.replenishable).map((d) => `deposit:${d.id}`));
  const topup = grows.size && portfolioRows(ctx, posData).find((r) => grows.has(r.id));
  for (const [what, label, words, sub = "форма"] of FORMS) {
    out.push({ label, sub, words, href: what === "topup" && topup ? `#/portfolio/${topup.id}/record` : routeFor(what) });
  }
  // Інші портфелі — дією, а не адресою: перемикання не веде нікуди, воно
  // міняє, ЧИЇ дані показує та сама сторінка (portfolio.js).
  for (const p of ctx.portfolios || []) {
    if (p.slug === ctx.portfolio) continue;
    out.push({ label: `Портфель: ${p.name}`, sub: "перемкнути", run: () => ctx.setPortfolio(p.slug) });
  }
  return out;
}

// Останню літеру довгого слова не порівнюємо: «картку» й «картки» шукають те
// саме, що «картка», а перелічувати відмінки в словах сторінки ніхто не буде.
const stem = (w) => (w.length > 4 ? w.slice(0, -1) : w);

/** Збіг: кожне слово запиту мусить знайтись — у підписі або, дешевше, серед
 *  слів сторінки. Початок підпису важить більше за початок слова, той — за
 *  підрядок, а будь-який із них — за збіг лише в словах: інакше точна назва
 *  губилась би серед сторінок, де її просто згадано. Підпис праворуч — теж лише
 *  слово: за «структурою» йдуть на саму сторінку, а не на «Балансир» із неї.
 *  Інша форма слова — остання, але й у підписі: «виплати» мусять знайти
 *  «Календар виплат». */
function score(entry, words) {
  const name = entry.label.toLowerCase();
  const more = ` ${entry.sub} ${entry.words || ""}`.toLowerCase();
  let total = 0;
  for (const w of words) {
    if (name.startsWith(w)) total += 5;
    else if (name.includes(" " + w)) total += 4;
    else if (name.includes(w)) total += 3;
    else if (more.includes(" " + w)) total += 2;
    else if (` ${name}${more}`.includes(" " + stem(w))) total += 1;
    else return 0;
  }
  return total;
}

/** Знайдене за запитом, найкраще першим. Одна адреса — один рядок: форма й
 *  сторінка, на якій вона стоїть, ведуть туди ж. */
export function find(all, q) {
  const words = q.trim().toLowerCase().split(/\s+/).filter(Boolean);
  const seen = new Set();
  return all.map((e) => ({ e, s: score(e, words) })).filter((x) => x.s > 0)
    .sort((a, b) => b.s - a.s || (a.e.at || a.e.label).localeCompare(b.e.at || b.e.label, "uk"))
    .map((x) => x.e)
    .filter((e) => !e.href || (!seen.has(e.href) && seen.add(e.href)))
    .slice(0, LIMIT);
}

function listHTML(items, active) {
  if (!items.length) return `<div class="pal-none">Нічого не знайдено</div>`;
  return items.map((e, i) => `<a class="pal-row${i === active ? " on" : ""}" href="${e.href || "#"}"
      data-i="${i}"><span class="pal-l">${esc(e.label)}</span>${
  e.sub ? `<span class="pal-s">${esc(e.sub)}</span>` : ""}</a>`).join("");
}

/** Відкрити палітру. pop — <dialog id="palettePop"> з оболонки. */
export async function openPalette(ctx, pop, getPosData) {
  const box = pop.querySelector(".box");
  box.innerHTML = `<input class="pal-in" type="search" placeholder="Сторінка, папір, рахунок, форма…"
      aria-label="Пошук по застосунку" autocomplete="off">
    <div class="pal-list" role="listbox"></div>`;
  const input = box.querySelector(".pal-in");
  const list = box.querySelector(".pal-list");
  pop.showModal();
  input.focus();

  // Список позицій — довантажити, якщо оболонка його ще не має.
  let posData = getPosData();
  if (!posData) {
    try { posData = await loadPositionsData(ctx); } catch (_) { posData = {}; }
  }
  const all = entries(ctx, posData);
  let shown = [];
  let active = 0;

  const go = (e) => {
    pop.close();
    // Дія без адреси (перемикання портфеля) у «Нещодавно» не потрапляє:
    // той список тримає лише href, і портфель, якого вже немає, лишався
    // б там мертвим рядком.
    if (e.run) { e.run(); return; }
    remember({ label: e.label, sub: e.sub, href: e.href });
    window.location.hash = e.href;
  };
  const paint = () => {
    if (!input.value.trim()) {
      // Підпис — нинішній: сторінку могли перейменувати, відколи на неї ходили.
      shown = recent().map((r) => all.find((e) => e.href === r.href) || r);
      list.innerHTML = shown.length
        ? `<div class="pal-h">Нещодавно</div>` + listHTML(shown, active)
        : `<div class="pal-none">Набери, що шукаєш: «купити», «податок» чи назву папера</div>`;
      return;
    }
    shown = find(all, input.value);
    list.innerHTML = listHTML(shown, active);
  };
  input.addEventListener("input", () => { active = 0; paint(); });
  input.addEventListener("keydown", (ev) => {
    if (ev.key === "ArrowDown") { active = Math.min(active + 1, shown.length - 1); paint(); ev.preventDefault(); }
    else if (ev.key === "ArrowUp") { active = Math.max(active - 1, 0); paint(); ev.preventDefault(); }
    else if (ev.key === "Enter" && shown[active]) { go(shown[active]); ev.preventDefault(); }
  });
  list.addEventListener("click", (ev) => {
    const row = ev.target.closest(".pal-row");
    if (!row) return;
    ev.preventDefault();
    go(shown[Number(row.dataset.i)]);
  });
  paint();
}
