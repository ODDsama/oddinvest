// «Зарплата з портфеля»: дохід по місяцях і папери, якими його вирівняти.
//
// Місяці, ціни й порядок паперів — з сервера (GET /api/salary,
// engine/salary.go); там само сказано, що вважається доходом.
//
// АРИФМЕТИКА ТУТ Є, І ВОНА РІВНО ОДНА: суму партії помножити на позицію
// повзунка й додати до місяця. Ставок, курсів і дохідностей сторінка не
// рахує (CLAUDE.md §5). Запит на кожен рух повзунка дав би те саме число із
// запізненням, і тягнути його стало б нічим.
//
// НІЧОГО НЕ ЗБЕРІГАЄТЬСЯ — довід у шапці salary.go. Вибір живе в памʼяті
// сторінки лише тому, що store.js перемальовує розділ, коли на вкладку
// повертаються: набране зникало б від погляду в інше вікно.

import {
  esc, uah0, uah2, pct, monthYear, monthYearGen, monthShort, plural,
} from "../format.js";
import { tile, empty, legend } from "../components.js";
import { range } from "../fields.js";
import { infoBtn } from "../info.js";
import { routeFor } from "../routes.js";
import { currency } from "../currency.js";
import { current } from "../portfolio.js";
import { quotesBarHTML, wireQuotes } from "../quotes.js";

const TITLE = `Зарплата з портфеля ${infoBtn("salary")}`;
const C_HAVE = "var(--oi-series-nominal)";
const C_ADD = "var(--oi-series-plan)";
const SHOWN = 6;

let data = null;
let root = null;
let picks = new Map(); // назва паперу → штук
let goal = 0;
let month = 0;
let all = false;
let scope = ""; // чиї goal і picks: портфель і валюта звітності

const added = (m) => data.papers.reduce((s, p) =>
  s + (picks.get(p.label) || 0) / data.batch * p.pays_uah[m], 0);
const total = (m) => data.months[m].income_uah + added(m);
const cost = (p, qty) => qty / data.batch * p.cost_uah;
const weakest = () => data.months.reduce((w, _, m) => (total(m) < total(w) ? m : w), 0);

/** Крок цілі — «кругле» число порядку самої суми: 500 ₴ для гривень і 10 $
 *  для доларів, без окремого правила на валюту. */
const goalStep = (v) => 10 ** Math.max(0, Math.floor(Math.log10(Math.max(1, v))) - 1);

function setGoal(v) {
  const step = goalStep(v);
  goal = Math.max(step, Math.round(v / step) * step);
}

/** Старт — найкращий місяць портфеля, а не місячні витрати: доки портфель
 *  платить лише малу їх частку, лінія витрат притискала б стовпчики до дна.
 *  До витрат веде кнопка під повзунком. */
function initGoal() {
  if (goal <= 0) setGoal(Math.max(...data.months.map((m) => m.income_uah)));
}

function readoutHTML() {
  const n = data.months.length;
  const covered = data.months.reduce((s, _, m) => s + Math.min(total(m), goal), 0) / (n * goal) * 100;
  const full = data.months.filter((_, m) => total(m) >= goal).length;
  const w = weakest();
  const spend = data.papers.reduce((s, p) => s + cost(p, picks.get(p.label) || 0), 0);
  const sub = (t) => `<div class="sub">${t}</div>`;
  return tile("Закрито потреби за рік", pct(covered, 0),
    sub(`${full} ${plural(full, "місяць", "місяці", "місяців")} із ${n} — повністю`), { hero: true })
    + tile("Найслабший місяць", uah0(total(w)), sub(monthYear(data.months[w].month)))
    + tile("Докласти", spend ? uah0(spend) : "—",
      spend ? `<div class="sub"><button type="button" class="link" data-salary-reset>Скинути</button></div>`
        : sub("потягни повзунок паперу нижче"));
}

const chartTop = () => Math.max(goal, ...data.months.map((_, m) => total(m))) * 1.08;

function chartHTML() {
  return `<div class="salary-chart" role="group" aria-label="Дохід по місяцях">
    ${data.months.map((m, i) => `<button type="button" class="salary-m" data-m="${i}">
      <span class="salary-plot"><i class="add"></i><i class="have"></i></span>
      <span class="salary-l">${esc(monthShort(m.month))}</span></button>`).join("")}
    <span class="salary-goal"></span></div>`;
}

const ITEM_KIND = { bonds: "", deposits: "", funds: "оцінка" };

function monthHTML() {
  const m = data.months[month];
  const mine = data.papers.filter((p) => picks.get(p.label) && p.pays_uah[month]);
  const line = (name, sum, note = "") => `<li><span>${esc(name)}${note
    ? ` <span class="muted">· ${esc(note)}</span>` : ""}</span><b>${uah0(sum)}</b></li>`;
  const rows = m.items.filter((i) => i.income_uah > 0).map((i) => line(i.label, i.income_uah, ITEM_KIND[i.kind]))
    .concat(mine.map((p) => line(p.label, picks.get(p.label) / data.batch * p.pays_uah[month], "додаєш зараз")));
  const gap = goal - total(month);
  return `<h3>${esc(monthYear(m.month))}: ${uah0(total(month))}${
    gap > 0 ? ` <span class="muted">· бракує ${uah0(gap)}</span>` : ""}</h3>
    ${rows.length ? `<ul class="sum-list">${rows.join("")}</ul>`
    : `<div class="note">Цього місяця портфель не платить нічого.</div>`}
    ${m.principal_uah > 0 ? `<div class="sub">Ще повернеться ${uah0(m.principal_uah)} тіла — це твої
      гроші, а не дохід, тож у стовпчик вони не входять.</div>` : ""}`;
}

/** Скільки згори займають шапка й рейка панелей, коли сторінку прокручено.
 *  Рейка липне лише на широкому екрані (base.css .panes). */
function stickUnder() {
  const h = [...root.getRootNode().querySelectorAll("header, .panes")]
    .filter((el) => getComputedStyle(el).position === "sticky")
    .reduce((s, el) => s + el.offsetHeight, 0);
  root.querySelector(".salary-chart").style.setProperty("--oi-stick", `${h}px`);
}

const payMonths = (p) => {
  const on = data.months.filter((_, m) => p.pays_uah[m] > 0);
  return on.length === data.months.length ? "щомісяця" : on.map((m) => monthShort(m.month).split(" ")[0]).join(", ");
};

/** Межі повзунка потреби йдуть за нею самою: витрати бувають удесятеро
 *  більші за найкращий місяць, і на спільній шкалі він не мав би ходу. */
function goalRange() {
  const step = goalStep(goal);
  return { min: step, max: Math.max(step * 10, goal * 2), step, value: goal };
}

/** Стеля повзунка — стільки, щоб папір сам закрив увесь місяць. Далі тягнути
 *  нема куди: решта пішла б понад потребу. */
function maxQty(p) {
  const best = Math.max(...p.pays_uah) / data.batch;
  return Math.max(10, picks.get(p.label) || 0, Math.ceil(goal / best / 10) * 10);
}

const qtyText = (p) => {
  const q = picks.get(p.label) || 0;
  return q ? `${q.toLocaleString("uk")} шт · ${uah0(cost(p, q))}` : `${uah0(cost(p, 1))} за шт`;
};

/** Усі свої брокери з цим папером: купувати можна там, де вже є гроші, а не
 *  лише там, де найдешевше. */
function sellersHTML(p) {
  if (!p.sellers) return "";
  const list = p.sellers.map((s) => esc(s.name)
    + (s.cost_uah ? ` <b>${uah2(s.cost_uah / data.batch)}</b>` : "")).join(" · ");
  return `<div class="sub">${data.quotes_stale ? "Продавали" : "Продають"}: ${list}</div>`;
}

function paperHTML(p) {
  const i = data.papers.indexOf(p);
  const facts = [
    // У доларовій звітності лінійка одна (present, ruler) — двічі те саме
    // число читалось би як помилка.
    (p.nominal_pct !== p.real_pct ? `${pct(p.nominal_pct)} номінальних, ` : "") + `${pct(p.real_pct)} реальних`,
    `платить: ${payMonths(p)}`,
    p.maturity && `до ${monthYearGen(p.maturity)}`,
    p.kind === "bond" && !(p.sellers || []).some((s) => s.cost_uah) && "ціна наближена: номінал і НКД",
  ].filter(Boolean).map(esc).join(" · ");
  return `<div class="salary-paper" data-paper="${i}">
    <div class="salary-head"><b>${esc(p.label)}</b><span data-qty>${qtyText(p)}</span></div>
    <div class="sub">${facts}${p.over_limit
    ? ` · <span class="t-warn">понад твій ліміт</span>` : ""}</div>
    ${sellersHTML(p)}
    ${range("salary_qty", "Штук", { max: maxQty(p), value: picks.get(p.label) || 0 })}</div>`;
}

function papersHTML() {
  if (!data.papers.length) {
    return empty("", "Зараз немає жодного паперу з виплатами протягом року, який можна купити.");
  }
  // Уже вибране лишається на екрані, хоч би який місяць відкрили: інакше
  // гроші в плитці «Докласти» не мали б видимого джерела.
  const chosen = data.papers.filter((p) => picks.get(p.label));
  const fit = data.papers.filter((p) => !picks.get(p.label) && p.pays_uah[month] > 0);
  const shown = all ? fit : fit.slice(0, SHOWN);
  return `${chosen.length ? `<h3>Додаєш зараз</h3>${chosen.map(paperHTML).join("")}` : ""}
    <h3>Що платить у цей місяць</h3>
    ${shown.map(paperHTML).join("") || `<div class="note">${chosen.length
    ? "Інших паперів, що платять цього місяця, немає." : "Доступних паперів, що платять цього місяця, немає."}</div>`}
    ${fit.length > shown.length
    ? `<button type="button" data-salary-all>Показати ще ${fit.length - shown.length}</button>` : ""}`;
}

/** Звідки перелік паперів. Без цього рядка давній обхід виглядав би так
 *  само, як сьогоднішній. */
function quotesHTML() {
  const why = data.any_bond
    ? "Невідомо, що продають твої брокери: ціни ще не оновлювали або брокерів не зіставлено з продавцями. Тому нижче весь довідник НБУ."
    : "Ціни застаріли: нижче папери, які твої брокери продавали того дня, а ціна наближена.";
  return `${quotesBarHTML(data.quotes_on || "")}${data.quotes_stale ? `<div class="note">${why}</div>` : ""}`;
}

/** Усе, крім повзунків: перемальований повзунок випав би з-під пальця. */
function refresh() {
  const top = chartTop();
  root.querySelector("[data-salary-read]").innerHTML = readoutHTML();
  root.querySelector("[data-salary-goal]").textContent = uah0(goal);
  root.querySelector("[data-salary-month]").innerHTML = monthHTML();
  const chart = root.querySelector(".salary-chart");
  chart.style.setProperty("--oi-goal-share", String(goal / top));
  chart.querySelectorAll(".salary-m").forEach((b, m) => {
    b.setAttribute("aria-pressed", String(m === month));
    b.setAttribute("aria-label", `${monthYear(data.months[m].month)}: ${uah0(total(m))}`);
    b.title = b.getAttribute("aria-label");
    b.querySelector(".have").style.setProperty("--oi-fill", `${data.months[m].income_uah / top * 100}%`);
    b.querySelector(".add").style.setProperty("--oi-fill", `${added(m) / top * 100}%`);
  });
  root.querySelector("[data-salary-reset]")?.addEventListener("click", () => {
    picks = new Map();
    refresh();
    drawPapers();
  });
}

function drawPapers() {
  const box = root.querySelector("[data-salary-papers]");
  box.innerHTML = papersHTML();
  box.querySelectorAll("[data-paper]").forEach((row) => {
    const p = data.papers[+row.dataset.paper];
    row.querySelector("input").addEventListener("input", (e) => {
      picks.set(p.label, +e.target.value);
      row.querySelector("[data-qty]").textContent = qtyText(p);
      refresh();
    });
  });
  box.querySelector("[data-salary-all]")?.addEventListener("click", () => { all = true; drawPapers(); });
}

export async function drawSalary(ctx, main) {
  data = await ctx.soft("salary", null);
  root = main;
  if (!data) {
    main.innerHTML = `<div class="card"><h2>${TITLE}</h2>${empty("", "Бекенд не віддав розрахунок.")}</div>`;
    return;
  }
  // Сума потреби — у валюті звітності, а вибір — цього портфеля: в іншому
  // «30 000» означало б інше.
  const here = `${current()}/${currency()}`;
  if (here !== scope) {
    scope = here;
    goal = 0;
    picks = new Map();
  }
  // Папір міг зникнути з порад, відколи його вибрали.
  const known = new Set(data.papers.map((p) => p.label));
  picks = new Map([...picks].filter(([label, qty]) => qty && known.has(label)));
  initGoal();
  if (!picks.size) month = weakest();
  all = false;
  main.innerHTML = `<div class="card">
    <h2 class="h-row">${TITLE}</h2>
    <div class="tiles flush" data-salary-read></div>
    ${legend([{ color: C_HAVE, label: "платить портфель" }, { color: C_ADD, label: "додаєш зараз" },
    { color: "var(--oi-muted)", label: "потрібно на місяць" }])}
    ${chartHTML()}
    <div class="salary-need">${range("salary_goal", "Потрібно на місяць", goalRange())}<b data-salary-goal></b></div>
    <div class="sub">Спершу тут найкращий місяць портфеля. ${data.expenses_uah
    ? `<button type="button" class="sm quiet" data-salary-expenses>Порівняти з витратами: ${uah0(data.expenses_uah)}</button>`
    : `<a href="${routeFor("policy/money/main")}">Задати витрати</a>`}</div>
    <div data-salary-month></div>
    ${quotesHTML()}
    <div data-salary-papers></div>
  </div>`;
  const slider = main.querySelector('input[name="salary_goal"]');
  slider.addEventListener("input", () => {
    goal = +slider.value;
    refresh();
  });
  // Стелі повзунків паперів залежать від потреби — оновлюються, коли її
  // відпустили.
  slider.addEventListener("change", drawPapers);
  main.querySelector("[data-salary-expenses]")?.addEventListener("click", () => {
    setGoal(data.expenses_uah);
    Object.assign(slider, goalRange());
    refresh();
    drawPapers();
  });
  main.querySelectorAll(".salary-m").forEach((b) => b.addEventListener("click", () => {
    month = +b.dataset.m;
    all = false;
    refresh();
    drawPapers();
  }));
  wireQuotes(ctx, main);
  stickUnder();
  refresh();
  drawPapers();
}
