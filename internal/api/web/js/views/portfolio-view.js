// Розділ «Портфель» — що я маю і як воно розкладене.
//
// Злиття колишніх «Активів» і «Ризику», і причина проста: обидва питали про
// ОДНЕ ЦІЛЕ. «Що я маю», «як воно виросло», «як розкладене», «де ліміти»,
// «з чим порівняти» — це п'ять кутів одного погляду на портфель, а не два
// різні розділи. Розводило їх те, що в «Активах» лежали ще й посутнісні
// сторінки — ОВДП, фонди, вклади; вони пішли у воронки, і те, що лишилось,
// злиплося саме собою.
//
// «Позиції» першими й нефільтрованими: об'єднана таблиця всіх видів — те,
// заради чого сюди заходять, і причина, чому її колись звели з трьох
// (views/portfolio.js). Числа в її колонках означають те саме для кожного
// виду, тож ОВДП і фонд порівнюються поглядом. Три таблиці з трьома
// наборами колонок сюди НЕ повертаються — і сторінки виду тепер теж не
// таблиці, а воронки.
//
// «Скільки платить ринок» лишається в «Порівнянні», а не в складі: вона
// відповідає рівно на «з чим порівняти», і в таблиці позицій була б блоком
// не про її питання.

import { esc } from "../format.js";
import { empty } from "../components.js";
import { routeFor, seg } from "../routes.js";
import { wireCrud } from "../crud.js";
import { wireRefs } from "../refs.js";
import { wireDisclosures } from "../disclosure.js";
import { bondBuyFormHTML } from "./bonds.js";
import { depositFormHTML, depositPrefill } from "./deposits.js";
import {
  reserveFormHTML, reserveFields, reserveBody, taxHTML, taxYears, TAX_KEY, importHTML, wireImport,
  fxWindowHTML,
} from "./money-cards.js";
import { setFundOps, wireFundOps, fundStatementHTML, fundOpFormHTML } from "../fund-ops.js";
import { npfAccounts, npfOpFormHTML } from "../npf.js";
import { pref, setPref } from "../uistate.js";
import { goalCreateFormHTML, goalFields, goalBody } from "./goals.js";
import {
  positionsTableHTML, goneHTML, loadPositionsData, wirePositionRows,
} from "./positions.js";
import {
  yieldTilesHTML, yieldDetailsHTML,
  concentrationCard, ladderTableHTML,
  liquidityCard, rateRiskCard, decisionsCard, marketCurveCard,
} from "./risk.js";
import { rivalsCard, wireRivals, rivalsPath } from "./rivals.js";
import { balancerCard, drawBalancer } from "./balancer.js";
import { loadSnaps, chartBlockHTML, snapshotsTableHTML, wireHistory } from "./history.js";
import { drawGrowth } from "./growth.js";
import { fxShockCard, wireFXShock, shockPath } from "./fx-shock.js";
import { runwayCard, wireRunway, loadRunway } from "./runway.js";
import { needCard, drawNeed } from "./need.js";
import { householdHTML } from "./household.js";
import { drawJournal } from "./journal.js";
import { drawSalary } from "./salary.js";
import { drawTimeline } from "./timeline.js";
import { moneyMapCard, drawMoneyMap } from "./money-map.js";

import { period as monthView } from "./period.js";
import { digest as changedView } from "./digest.js";
import { year as yearView } from "./year.js";

/** Що було за період: три вікна різної довжини. Вибирає їх другий рядок
 *  рейки (nav.js), а не перемикач усередині. */
export const period = changedView;
export const month = monthView;
export const year = yearView;

/** Усе разом: три числа, під ними таблиця — єдине місце, де види стоять поруч
 *  і порівнюються, — а подробиці про дохідність згорнуто в самому низу.
 *
 *  ТАБЛИЦЯ — ПЕРШЕ, ЗАРАДИ ЧОГО СЮДИ ЗАХОДЯТЬ, тож над нею стоїть лише те, що
 *  читають щоразу (рішення власника Р10). Доти над нею було дванадцять плиток
 *  і таблиця складу дохідності: на телефоні список починався на третьому
 *  екрані.
 *
 *  ТЕ, ЧОГО ВЖЕ НЕМАЄ, СТОЇТЬ САМЕ ТУТ: рядка в майстер-списку проданий
 *  папір чи погашений вклад не має за визначенням — він уже не позиція, —
 *  а записи під ним лишились, і описка в них досі міняє податки, рік і
 *  дохідність. Сюди приходять із питанням «а де той папір, що я продав»:
 *  тут усе, що в портфелі є, і згорнутою секцією внизу — чого вже немає. */
export async function positions(ctx, main) {
  const d = ctx.positions || await loadPositionsData(ctx);
  main.innerHTML = `
    ${yieldTilesHTML(ctx)}
    ${positionsTableHTML(ctx, d.positions, d.lots, d.sales, d.deposits)}
    ${goneHTML(ctx, d.positions, d.lots, d.sales, d.deposits)}
    ${yieldDetailsHTML(ctx)}`;
  wirePositionRows(ctx, main, d); // розкриття — теж там
}

/** Де лежать гроші — карта, і куди вести наступні — «Балансир». */
export async function structure(ctx, main) {
  const map = await ctx.soft("money-map", null);
  main.innerHTML = `
    ${moneyMapCard()}
    ${balancerCard()}`;
  drawMoneyMap(main, map);
  await drawBalancer(ctx, main);
  wireDisclosures(main);
}

/** Чим ризикую: концентрація, строки, ліквідність, ставки. */
export async function limits(ctx, main) {
  main.innerHTML = `
    ${concentrationCard(ctx)}
    ${ladderTableHTML(ctx)}
    ${liquidityCard(ctx)}
    ${rateRiskCard(ctx)}`;
  wireDisclosures(main);
}

/** Валютний шок: рух курсу, який УЖЕ був, на сьогоднішньому портфелі.
 *
 *  СТОЇТЬ ТУТ, А НЕ У «ВАЖЕЛЯХ», і різниця не в темі, а в природі
 *  твердження. Важелі крутять ПРИПУЩЕННЯ по одному («а якщо вносити
 *  вдвічі більше»), і про майбутнє; шок нічого не припускає — він бере
 *  виміряний відрізок історії й питає, що той зробив би з портфелем,
 *  який є ЗАРАЗ. Предмет тут — сьогоднішній портфель цілком, тобто той
 *  самий рядок, що в «Структури» й «Ризиків».
 *
 *  М'яко (ctx.soft): маршрут може бути новішим за бекенд, а сторінка з
 *  названою причиною краща за порожню. */
export async function shock(ctx, main) {
  const d = await ctx.soft(shockPath(), null);
  // «Курс серед історії» — тут само: те саме питання про курс, і доти воно
  // стояло біля форми конвертації в «Грошах», яких більше немає.
  main.innerHTML = fxShockCard(ctx, d) + fxWindowHTML(ctx);
  wireFXShock(ctx, main);
}

/** Дістати гроші: звідки взяти одну суму й на скільки місяців вистачить без
 *  доходу. */
export async function runway(ctx, main) {
  main.innerHTML = needCard() + runwayCard(await loadRunway(ctx));
  wireRunway(ctx, main);
  wireDisclosures(main);
  await drawNeed(ctx, main);
}

/** Одна стрічка від першої покупки до мети. */
export const time = (ctx, main) => drawTimeline(ctx, main);

/** Як росте: крива капіталу по днях, факт проти плану й таблиця знімків. */
export async function growth(ctx, main) {
  const snaps = await loadSnaps(ctx);
  main.innerHTML = `<div></div><div></div>`;
  const [curve, rest] = main.children;
  drawGrowth(ctx, curve, snaps);
  rest.innerHTML = `${chartBlockHTML(ctx, snaps)}${snapshotsTableHTML(ctx)}`;
  wireHistory(ctx, rest);
  wireDisclosures(rest);
}

/** Дохід по місяцях і папери, якими його вирівняти. */
export const salary = (ctx, main) => drawSalary(ctx, main);

/** Усі записи стрічкою. */
export const journal = (ctx, main) => drawJournal(ctx, main);

/** Усі портфелі разом. */
export async function household(ctx, main) {
  main.innerHTML = householdHTML(ctx, await ctx.soft("household", null));
  wireDisclosures(main);
}

/** Скільки з доходу забрала держава — грошима, а не ставкою.
 *
 *  Переїхала з «Грошей» (вкладку прибрано разом із рахунками, ревізія
 *  2026-10-03): власна сторінка серед «Записів», а не картка в хвості
 *  місяця, бо сюди приходять раз на рік і
 *  цілеспрямовано, з декларацією перед очима. */
export async function tax(ctx, main) {
  const chosen = pref(TAX_KEY, taxYears(), "");
  const x = await ctx.soft("tax" + (chosen ? `?year=${chosen}` : ""), null);
  // Типовий рік вибором не є (довід — у chosenMonth в period.js).
  if (x && x.year === x.default_year) setPref(TAX_KEY, "");
  main.innerHTML = taxHTML(x);

  main.querySelector("[data-tax-year]")?.addEventListener("change", (e) => {
    setPref(TAX_KEY, e.target.value);
    ctx.reload();
  });
  // Вивантаження — тим самим шляхом, що й бекап у «Налаштуваннях»:
  // сирий запит через транспорт, далі blob у файл.
  main.querySelector("[data-tax-csv]")?.addEventListener("click", async (e) => {
    const y = e.currentTarget.dataset.taxCsv;
    try {
      const resp = await ctx.store.raw("export/csv?year=" + y);
      if (!resp.ok) {
        // Бекенд відповідає {"error": "…"} — показуємо речення, а не JSON.
        const txt = await resp.text();
        let msg = txt.slice(0, 300);
        try { msg = JSON.parse(txt).error || msg; } catch (_) { /* не JSON */ }
        throw new Error(msg);
      }
      const url = URL.createObjectURL(await resp.blob());
      const a = document.createElement("a");
      a.href = url;
      a.download = `oddinvest-${y}.csv`;
      a.click();
      URL.revokeObjectURL(url);
      ctx.toast(`Звіт за ${y} завантажено`);
    } catch (err) { ctx.toast(String(err.message || err), false); }
  });
  wireDisclosures(main);
}

/** Виписка Inzhur: пакетний вхід. Два кроки навмисно — спершу показати,
 *  що буде зроблено, і лише потім писати. Продажі й дивіденди фондів
 *  показані тут-таки: це єдине місце, де вони взагалі заводяться.
 *  Переїхала з «Грошей» разом із податками. */
export async function statement(ctx, main) {
  setFundOps(await ctx.soft("funds", []));
  main.innerHTML = `
    ${importHTML()}
    ${fundStatementHTML(ctx)}`;
  wireImport(ctx, main);
  wireFundOps(ctx, main);
  wireDisclosures(main);
}

/** З чим порівняти: механічні альтернативи, власні поради й ринок.
 *
 *  Три різні «а якби інакше», і саме тому вони стоять разом. «Ціна моїх
 *  рішень» порівнює з тим, хто не вирішував нічого; журнал рішень — із
 *  тим, що радив сам застосунок; крива аукціонів — із ринком сьогодні.
 *
 *  Усі три тягнуть власні дані, і всі — м'яко: маршрут може бути новішим
 *  за бекенд, а сторінка з двома картками краща за порожню. */
export async function compare(ctx, main) {
  const [riv, curve, dec] = await Promise.all([
    ctx.soft(rivalsPath(), null),
    ctx.soft("auctions/curve", []),
    ctx.soft("decisions", null),
  ]);
  main.innerHTML = `
    ${rivalsCard(ctx, riv)}
    ${decisionsCard(ctx, dec)}
    ${marketCurveCard(ctx, curve)}`;
  wireRivals(ctx, main);
  wireDisclosures(main);
}

// Що можна записати: ключ і підпис. Ключ — хвіст адреси (ANCHORS у routes.js) і
// водночас вид рядка «Портфеля».
const RECORDS = [["bond", "Папір"], ["fund", "Фонд"], ["deposit", "Вклад"],
  ["npf", "НПФ"], ["reserve", "Резерв"], ["goal", "Ціль"]];
const RECORD_KEY = "oddinvest.recordKind";

/** Показати одну форму з шести. Решта лишається в сторінці схованою, тож
 *  набране в ній чекає, доки до неї повернуться. */
export function showRecord(root, kind) {
  root.querySelectorAll("[data-form]").forEach((el) => { el.hidden = el.dataset.form !== kind; });
  root.querySelectorAll("[data-pick]").forEach((a) => {
    if (a.dataset.pick === kind) a.setAttribute("aria-current", "true");
    else a.removeAttribute("aria-current");
  });
}

/** «deposit:reserve:UAH:nord» → ключ форми й те, що названо після нього. */
function split(at) {
  const i = at.indexOf(":");
  return i < 0 ? [at, ""] : [at.slice(0, i), at.slice(i + 1)];
}

/** Внесок — у конкретний рахунок, тож форма на кожен. Майже завжди він один. */
function npfRecordHTML(ctx) {
  if (!npfAccounts().length) {
    return `<div class="card">${empty("Пенсійного рахунку ще немає",
      "Спершу заведи його в довідниках: там задаються ставка, податок і дата доступу.",
      { href: routeFor("settings/refs/main"), label: "Довідники" })}</div>`;
  }
  return npfAccounts().map((acc) => `<div class="card"><h2>Внесок у ${esc(acc.name)}</h2>
    ${npfOpFormHTML(ctx, acc)}
    <div class="sub">Журнал внесків і ЧВОПА —
      <a class="lnk" href="#/portfolio/${seg("npf:" + acc.name)}/record">на сторінці рахунку</a>.</div></div>`).join("");
}

/** «Записати нове» — вхід для позиції, якої в списку ще НЕМАЄ.
 *
 *  Без цієї панелі майстер-список замикав би застосунок на вже купленому:
 *  щоб записати перший папір нового виду, довелось би спершу мати рядок
 *  цього виду. Класична курка з яйцем, і саме вона й з'явилась би, якби
 *  всі форми жили тільки в позиціях.
 *
 *  ОДНА ФОРМА З ВИБОРОМ (рішення власника 2026-12-29). Доти п'ять форм стояли
 *  підряд, і на телефоні до резерву доводилось гортати чотири екрани. Яку
 *  показати: ту, яку назвала адреса; після запису — ту саму; без назви —
 *  останню, яку вибрали руками. Прихід за посиланням вибором не є: інакше
 *  «+ Записати» завтра відкривав би ціль лише тому, що вчора її завели.
 *
 *  Після ключа вкладу адреса може назвати, звідки гроші («deposit:12» —
 *  depositPrefill): так задача «перевклади» відкриває форму вже заповненою.
 *
 *  ЖОДНОЇ НОВОЇ ФОРМИ ТУТ НЕ ЗАВОДИТЬСЯ. Це ті самі bondBuyFormHTML,
 *  depositFormHTML, fundOpFormHTML, npfOpFormHTML і reserveFormHTML, які
 *  записують ті самі сутності з панелей позицій; різниця лише в тому, що сюди
 *  приходять, коли позиції ще немає. Друга форма на ту саму сутність розійшлася
 *  б із першою при найпершій правці полів.
 *
 *  Фонд тут Є — для брокера, чиї операції вносять руками. Доти його не було:
 *  журнал вела виписка єдиного брокера з фондами, і два джерела правди
 *  розійшлися б тихо. Довід чинний, але тепер він про брокера, а не про всі
 *  фонди (brokers.entry, 0072): брокера «виписка» у формі немає в списку, і
 *  сервер такий запис відхиляє. */
export async function record(ctx, main) {
  const d = ctx.positions || await loadPositionsData(ctx);
  const shown = main.querySelector("[data-form]:not([hidden])");
  // Джерело вкладу живе на самій формі: якір спрацьовує раз, а сторінку
  // перечитує й повернення на вкладку, і підставлене не мусить від цього зникати.
  const [at, from] = split(ctx.anchor || (shown ? shown.dataset.from || shown.dataset.form : ""));
  const keys = RECORDS.map(([k]) => k);
  const kind = keys.includes(at) ? at : pref(RECORD_KEY, keys, "bond");
  const forms = {
    bond: `<div class="card"><h2>Купівля паперу</h2>${bondBuyFormHTML(ctx)}</div>`,
    fund: `<div class="card"><h2>Операція з фондом</h2>${fundOpFormHTML(ctx)}</div>`,
    deposit: `<div class="card"><h2>Відкрити вклад</h2>${
      depositFormHTML(ctx, at === "deposit" ? depositPrefill(ctx, d.deposits, from) : null)}
      <div class="sub">Поповнення й дострокове закриття — на сторінці самого вкладу.</div></div>`,
    npf: npfRecordHTML(ctx),
    reserve: reserveFormHTML(ctx),
    goal: goalCreateFormHTML(ctx),
  };
  main.innerHTML = `<nav class="pick" aria-label="Що записати">${RECORDS.map(([k, label]) =>
    `<a href="${routeFor("portfolio/all/record/" + k)}" data-pick="${k}">${label}</a>`).join("")}</nav>
    <div class="sub mb">Продаж — на сторінці паперу · картка —
      <a class="lnk" href="${routeFor("plan/debts/reconcile")}">Борги → Звірка</a></div>
    ${RECORDS.map(([k]) => `<div data-form="${k}"${
    k === at && from ? ` data-from="${esc(`${k}:${from}`)}"` : ""}>${forms[k]}</div>`).join("")}`;
  showRecord(main, kind);
  main.querySelectorAll("[data-pick]").forEach((a) =>
    a.addEventListener("click", () => {
      // Адреса без назви форми не каже, що було на екрані, і «назад» до неї
      // нічого б не змінило. Тож, ідучи, дописуємо в неї форму, яку показували.
      if (window.location.hash === routeFor("portfolio/all/record")) {
        const { form } = main.querySelector("[data-form]:not([hidden])").dataset;
        window.history.replaceState(window.history.state, "", routeFor("portfolio/all/record/" + form));
      }
      setPref(RECORD_KEY, a.dataset.pick);
    }));

  // Ті самі проводки, що й у панелях позицій: форми ті самі, тож і
  // слухачі ті самі. Усі вони терплять відсутність своєї цілі, тож
  // зайвий виклик нічого не коштує.
  wirePositionRows(ctx, main, d);
  wireCrud(ctx, main, {
    resource: "reserve", form: "#resForm", title: "Рух резерву",
    fields: reserveFields, body: reserveBody,
    msg: { add: "Рух резерву записано", edit: "Рух резерву виправлено", del: "Рух видалено" },
  });
  // Ціль ЗАВОДИТЬСЯ порожньою — на відміну від решти форм цієї сторінки,
  // які записують операцію. Це не непослідовність: ціль і є наміром, а не
  // фактом, і поставити її наперед — головне, чого від неї хочуть. Рухи під
  // нею записують уже в її власному рядку.
  wireCrud(ctx, main, {
    resource: "goals", form: "#goalForm2", title: "Ціль",
    fields: goalFields, body: goalBody,
    msg: { add: "Ціль заведено", edit: "Ціль виправлено", del: "Ціль видалено" },
  });
  wireRefs(main);
  wireDisclosures(main);
}
