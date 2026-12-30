// Борги: картка з пільговим циклом, розстрочки й коли це скінчиться.
//
// ЧОМУ ЦЕ ОКРЕМА СТОРІНКА, А НЕ РЯДОК «ПОРТФЕЛЯ». Портфель — це капітал, а
// борг має протилежний знак. Поставити його рядком поруч із ОВДП означало б
// або порахувати зобовʼязання майном, або завести всередині списку виняток,
// який кожен наступний читач мусив би памʼятати.
//
// ГОЛОВНЕ ЧИСЛО СТОРІНКИ — «ВІЛЬНО», а не борг і не ліміт. Питання, з яким
// сюди приходять, звучить так: «на картці плюс — скільки з нього можна
// витратити, не потрапивши на відсотки». Відповідь = баланс − сума до
// сплати − найближчі частини розстрочок, і вона буває відʼємною тоді, коли
// картка ще виглядає повною.
//
// ДВА ПОРОГИ ПОРУЧ, І ЖОДЕН НЕ ГОЛОВНІШИЙ. Мінімалка рятує від штрафу й
// підвищеної ставки; повна сума — від відсотків узагалі. Показати один
// означало б або лякати там, де можна заплатити менше, або мовчати про те,
// що менше коштує грошей.
//
// ЖОДНОГО ЧИСЛА ТУТ НЕ РАХУЄТЬСЯ. Ефективна ставка, пороги, «вільно», дата
// свободи й порівняння стратегій приходять готовими з /api/payoff.
// Друга копія в браузері вже двічі закінчувалась різними числами на одному
// екрані (CLAUDE.md §5).
//
// ЧИСЛА — ВИПИСКОЮ, ПОЯСНЕННЯ — ЗА КНОПКОЮ «i». Доти під плитками стояли
// рядки «підпис — число» на всю ширину екрана, а між ними — абзаци про те,
// чому воно так, того самого кольору й кеглю, що й підписи. На моніторі
// число відʼїжджало від підпису на пів екрана, а око не відрізняло рядок
// розкладу від пояснення до нього; власник назвав це «кашею». Тепер
// розклад стелі — виписка з підсумком (гроші на картку − портфель −
// розстрочки − планові = лишається; − звільняти = можна витрачати), тобто
// головне число зверху виводиться з чисел під ним, а довгі «чому»
// переїхали в INFO.cardExit / INFO.card — туди, де решта застосунку тримає
// своє «як це читати».

import { esc, uah2 as fmtUAH, money as fmtMoney, pct, plural, dayMonth, monthYear, REAL_FX } from "../format.js";
import { infoBtn } from "../info.js";
import { empty, tile } from "../components.js";
import { yieldCell } from "../yield.js";
import { opsGrid, actionsCol } from "../grid.js";
import {
  money as moneyField, text as textField, date as dateField, note as noteField,
  num as numField, pct as pctField, selectOf, formHTML, whenKind, wireKind,
} from "../fields.js";
import { refSelect, refValue, wireRefs, debtName } from "../refs.js";
import { routeFor } from "../routes.js";
import { wireCrud } from "../crud.js";
import { wireDisclosures, disclosure } from "../disclosure.js";

const KIND_LABEL = { card: "Картка", installment: "Розстрочка" };

/** Питання до плану погашення: скільки кидаю понад обовʼязкове й у якому
 *  порядку. Живе в модулі, а не в адресі, і це свідомо: це не місце, куди
 *  ставлять закладку, а ручка, якою крутять тут і зараз. Порожній extra
 *  означає «візьми число застосунку» — стелю дострокового погашення. */
let ask = { extra: "", strategy: "avalanche" };

/** Керування планом: одна форма на два питання. */
function askHTML(p) {
  const from = p && p.extra_from ? p.extra_from : "";
  return `<div class="card"><h2 class="h-row">Скільки кидаю на борг ${infoBtn("payoff")}</h2>
    ${formHTML({
    id: "payoffAskForm",
    fields: [
      moneyField("extra", "Понад обовʼязкове, ₴/міс", {
        ph: p && p.extra ? p.extra.amount : "5000.00", value: ask.extra,
      }),
      selectOf("strategy", "Порядок", [
        ["avalanche", "Лавина — спершу найдорожчий"],
        ["snowball", "Сніжок — спершу найменший"],
        ["minimum", "Лише мінімалки"],
      ], ask.strategy),
    ],
    submit: "Порахувати",
  })}
    <div class="note">Порожньо = ${esc(from || "число застосунку")}${p && p.extra
    ? `, зараз ${fmtMoney(p.extra)}` : ""}. Обовʼязкові платежі сюди не входять —
      вони не вибір, і застосунок відняв їх від грошей місяця сам.</div>
  </div>`;
}

/** Основа ставки словами. Рядок пише бекенд лише для машини («graph»),
 *  бо підпис для людини мусить помістити ще й ЦІНУ довіри до числа. */
const BASIS_TEXT = {
  graph: "виведено з графіка платежів",
  compound: "заявлена банком, з місячною капіталізацією",
  none: "рахувати нема з чого",
};

/** Що дає дострокове погашення цього боргу — словами.
 *
 *  Чотири «ні» замість одного навмисно: «банк бере за всі місяці» вимагає
 *  лишити борг у спокої, а «не з'ясовано» — сходити в банк, і одне
 *  спільне «нічого не дасть» сховало б другу дію. */
const PREPAY_TEXT = {
  card: "так — відсоток на залишок",
  cancel: "так — скасує комісії",
  keep: "ні — банк бере за всі місяці",
  free: "ні — комісії немає",
  unknown: "не з'ясовано — спитай банк",
};

// ---------- КАРТКА ----------

/** Пільговий цикл однієї картки: «вільно», два пороги й ціна помилки. */
function graceHTML(g) {
  if (!g.known) {
    return `<div class="card"><h2 class="h-row">${esc(g.name)} ${infoBtn("card")}</h2>
      ${empty("Звірки ще немає",
    "Забий два числа з додатка банку — баланс і суму до сплати. Доти застосунок "
    + "не може сказати ні скільки внести, ні скільки ще можна витратити.")}
    </div>`;
  }
  const free = Number(g.free.amount);
  const short = free < 0;
  const bring = Number(g.bring_by_due.amount) > 0;
  const late = g.days_to_due < 0;
  // Готівка й перекази під відсотком із першого дня, тож «відсотків не
  // буде» — лише про суму без них; коли з них уся виписка, обіцяти нічого.
  const bringNote = !bring ? "виписка вже покрита тим, що на картці"
    : g.due_stale ? "минула вже й наступна дата, тож сума, мабуть, інша — звір картку"
      : late ? "а платежу не записано: внеси сьогодні, а якщо сплачено — запиши або звір картку"
        : g.no_grace ? "це готівка або переказ: відсоток уже йде, тож що раніше, то менше"
          : Number(g.non_grace.amount) > 0 ? "стільки — і нових відсотків за випискою не буде"
            : "стільки — і відсотків не буде взагалі";
  const missMin = Number(g.miss_min_cost.amount) > 0;
  return `<div class="card">
    <h2 class="h-row">${esc(g.name)} ${infoBtn("card")}</h2>
    <div class="note">Пільговий оборот — побут, а не борг: доки виписку закривають
      вчасно, він нічого не коштує й у чергу погашення не входить.</div>
    <div class="tiles flush">
      ${tile(late ? `Строк минув ${esc(g.due_date)}` : `Принести до ${esc(g.due_date || "дати")}`,
    fmtMoney(g.bring_by_due), `<div class="sub">${bringNote}</div>`,
    { hero: true, tone: late ? "t-danger" : bring ? "t-warn" : "t-ok" })}
      ${tile("Вільно", fmtMoney(g.free),
    `<div class="sub">${short
      ? "бракує на виписку й частини розстрочок — строки в них різні, див. нижче"
      : "своїх грошей після виписки й найближчих частин розстрочок"}</div>`,
    { tone: short ? "t-danger" : "t-ok" })}
      ${tile("Мінімум", fmtMoney(g.min_due),
    `<div class="sub">менше — штраф і підвищена ставка</div>`)}
    </div>
    <div class="ledger">
      ${g.days_to_due ? `<div class="kv"><span class="muted">${late
    ? "Минуло від розрахункової дати" : "До розрахункової дати"}</span>
        <b>${Math.abs(g.days_to_due)} ${plural(Math.abs(g.days_to_due), "день", "дні", "днів")}</b></div>` : ""}
      ${installmentsHTML(g)}
      <div class="kv"><span class="muted">Не закрити виписку — за місяць</span>
        <b class="nowrap">${fmtMoney(g.miss_full_cost)}</b></div>
      <div class="kv"><span class="muted">Пропустити мінімалку</span>
        ${missMin
    ? `<b class="t-danger nowrap">${fmtMoney(g.miss_min_cost)}</b>`
    : `<span class="muted fine">не рахується: штраф і підвищена ставка не задані</span>`}</div>
      <div class="kv"><span class="muted">Звірка</span>
        <span><b>${esc(g.mark_date || "—")}</b>${g.mark_age_days > 14
    ? ` <span class="t-warn fine">— ${g.mark_age_days} ${plural(g.mark_age_days,
      "день", "дні", "днів")} тому, а баланс рухається щодня</span>`
    : ""}</span></div>
    </div>
  </div>`;
}

/** Вихід із кредитного ліміту: скільки можна витрачати на місяць.
 *
 *  ГОЛОВНЕ ЧИСЛО — стеля витрат, а не борг і не дата. Питання, з яким сюди
 *  приходять, звучить так: «скільки я можу піти в мінус на місяць, щоб за
 *  два місяці вибратись». Борг і дата — це вхід, стеля — відповідь.
 *
 *  РОЗБІЖНІСТЬ ЗАЯВЛЕНИХ І ВИМІРЯНИХ ВИТРАТ НАЗИВАЄТЬСЯ ВГОЛОС (рішення
 *  власника). Заявлені — намір, виміряні — те, що сталося; сховати
 *  різницю означало б рахувати стелю від наміру й називати це фактом. */
function exitHTML(g) {
  const e = g.exit;
  if (!e) return "";
  const many = (e.cards || []).length > 1;
  const months = Math.round(e.months);
  return `<div class="card">
    <h2 class="h-row">Вихід із ${esc(cardsWord(e))} до ${esc(e.exit_by)} ${infoBtn("cardExit")}</h2>
    ${many ? `<div class="note">Спільний план на ${esc((e.cards || []).join(" і "))} —
      гроші в них одні; дата — найпізніша з двох.</div>` : ""}
    <div class="tiles flush">
      ${tile("Можна витрачати", e.feasible ? fmtMoney(e.spend_cap) : "не встигнути",
    `<div class="sub">${e.feasible
      ? `на місяць — і до ${esc(e.exit_by)} ${many ? "картки вийдуть у нуль" : "картка вийде в нуль"}`
      : `навіть при нульових витратах: за ${e.months.toFixed(1)} міс треба звільняти
         ${fmtMoney(e.need_per_month)}, а на картці лишається менше`}</div>`,
    { hero: true, tone: e.feasible ? "t-ok" : "t-danger" })}
      ${tile("Треба звільняти", fmtMoney(e.need_per_month),
    `<div class="sub">на місяць, щоб устигнути</div>`)}
      ${tile("За твоїм темпом", e.eta_date ? esc(e.eta_date) : "—",
    `<div class="sub">${e.eta_date
      ? "якщо витрачати стільки ж, скільки зараз"
      : "борг не меншає: витрати зʼїдають усе, що приходить"}</div>`)}
      ${headroomTile(e)}
    </div>
    ${exitLedgerHTML(e)}
    <div class="sub">Середні за ${months} ${esc(plural(months, "місяць", "місяці", "місяців"))}
      вікна від ${esc(monthYear(e.start_month + "-01"))} (місяць звірки — цілим); розстрочки й
      планові — теж середнє, а по місяцях — у «Помісячно до нуля» нижче. Планові
      заводяться в <a class="lnk" href="${routeFor("plan/expenses/main")}">Плані → Планові витрати</a>.</div>
    <div class="ledger rule-top">
      <div class="kv"><span class="muted">Витрачається зараз (${esc(e.spend_basis)})</span>
        <b class="nowrap">${fmtMoney(e.spend_used)}/міс</b></div>
      ${spendGapHTML(e)}
      ${Number(e.short_per_month.amount) > 0 ? `<div class="kv">
        <span class="muted">Щоб устигнути, врізати на</span>
        <b class="t-warn nowrap">${fmtMoney(e.short_per_month)}/міс</b></div>` : ""}
    </div>
    <div class="ledger rule-top">
      <div class="kv"><span class="muted">Якщо докинути й інвестиційну частку</span>
        <b class="nowrap">${fmtMoney(e.with_invest_spend_cap)}/міс</b></div>
      <div class="sub-xs">${e.with_invest_eta_date
    ? `вихід за нинішніми витратами — ${esc(e.with_invest_eta_date)}; ` : ""}${
    Number(e.with_invest_headroom.amount) > 0
      ? `залізти можна було б ще на ${fmtMoney(e.with_invest_headroom)}. ` : ""}Ціна —
        купівель за цей час не буде; вирішувати щомісяця.</div>
    </div>
    ${exitWalkHTML(e)}
  </div>`;
}

/** Розклад стелі — випискою, з підсумком.
 *
 *  Головне число блока мусить виводитись із чисел під ним: гроші на
 *  картку мінус портфель, розстрочки й планові — це «лишається», мінус
 *  «звільняти» — це стеля. Пʼять окремих рядків «підпис — число» цієї
 *  тотожності не показували, і стеля читалась як число нізвідки.
 *  Віднімання — підрядками (tr.sub-row), проміжний підсумок — вагою
 *  (tr.tot); колонка нулів не малюється: рядок розстрочок чи планових є
 *  лише тоді, коли є що віднімати. */
function exitLedgerHTML(e) {
  const has = (m) => m && Number(m.amount) > 0;
  const rows = [
    { label: "Приходить на картку, у середньому", v: e.gross },
    { label: "− у портфель", v: e.invest, cls: "sub-row" },
    has(e.installments) ? { label: "− розстрочки з картки", v: e.installments, cls: "sub-row" } : null,
    has(e.planned) ? { label: "− планові разові витрати", v: e.planned, cls: "sub-row" } : null,
    { label: "Лишається на картці", v: e.on_card, cls: "tot" },
    { label: `− звільняти, щоб вийти до ${esc(e.exit_by)}`, v: e.need_per_month, cls: "sub-row" },
  ].filter(Boolean);
  return opsGrid({
    head: false,
    cls: "ledger",
    rowAttrs: (r) => ({ class: r.cls }),
    cols: [
      { key: "label", label: "Стаття", cell: (r) => r.label },
      { key: "v", label: "На місяць", num: true, cls: "nowrap", cell: (r) => fmtMoney(r.v) + "/міс" },
    ],
    rows,
    caption: "Розклад стелі витрат: що приходить на картку, що з цього відняте й скільки лишається",
    foot: [
      { cell: "Можна витрачати" },
      { cell: e.feasible
        ? `<span class="t-ok">${fmtMoney(e.spend_cap)}/міс</span>`
        : `<span class="t-danger">не встигнути</span>`, num: true },
    ],
  });
}

/** Обернене питання до стелі: НА СКІЛЬКИ ще можна залізти в ліміт, щоб усе
 *  одно вийти до дати. Бекенд рахує стелю мінус витрати за всі місяці разом
 *  (правило «арифметика в одному місці»); тут лише два стани — запас є або
 *  перебір, — і межа самого ліміту банку, коли вона задана і тісніша. */
function headroomTile(e) {
  const room = Number(e.headroom.amount);
  const limitLeft = e.limit_left ? Number(e.limit_left.amount) : null;
  if (room < 0) {
    // Payoff не проходить презентер (MoneyJSON, гривня), тож і знак —
    // його власний, а не валюти звітності.
    return tile("Перебір боргу", fmtMoney({ amount: -room, currency: e.headroom.currency }),
      `<div class="sub">гранична глибина — ${fmtMoney(e.max_debt)}; далі — врізати
        витрати або зсувати дату</div>`, { tone: "t-warn" });
  }
  const tight = limitLeft != null && limitLeft < room;
  return tile("Ще можна залізти", fmtMoney(e.headroom),
    `<div class="sub">до граничного боргу ${fmtMoney(e.max_debt)} при нинішніх витратах${tight
      ? `; ліміти карток дозволяють лише ${fmtMoney(e.limit_left)}` : ""}</div>`, { tone: "t-ok" });
}

/** Слово «картка» в потрібному числі: план буває спільним на кілька. */
function cardsWord(e) {
  return (e.cards || []).length > 1 ? "лімітів" : "ліміту";
}

/** Прохід балансу картки вперед.
 *
 *  Місяці НЕ однакові, і саме тому це таблиця, а не одне число: у власника
 *  одна зарплата скінчилась у серпні, а дві починаються у вересні, тож
 *  перший крок помітно менший за решту. Середнє цього не показує. */
function exitWalkHTML(e) {
  if (!(e.schedule || []).length) return "";
  // Колонка розстрочок зʼявляється, лише коли вони є: колонка нулів
  // читається як «щось не порахували».
  const hasInst = e.schedule.some((r) => Number(r.installments.amount) > 0);
  // Те саме правило для планових витрат: разова подія стоїть в одному
  // місяці, тож у решті колонка була б нулями, а колонка нулів читається
  // як «щось не порахували».
  const hasPlanned = e.schedule.some((r) => r.planned && Number(r.planned.amount) > 0);
  // Відлік — від боргу на початок першого місяця, а не від звірки. Коли
  // місяць звірки в таблиці, борг на його початок ВІДНОВЛЕНО, і з чого —
  // сказано тут же: інакше «лишиться» у першому рядку не звести з мінусом,
  // який людина бачить у додатку банку сьогодні.
  const anchor = `<div class="sub">Відлік — ${esc(monthYear(e.start_month + "-01"))} з першого
    числа: борг тоді ${fmtMoney(e.start_debt)}${e.mark_date
    ? `. Це відновлено зі звірки ${esc(e.mark_date)}, яка показує ${fmtMoney(e.debt_now)}:
      до неї вже прийшло ${fmtMoney(e.paid_before_mark)}${Number(e.installments_before_mark.amount) > 0
      ? `, списалось розстрочок ${fmtMoney(e.installments_before_mark)}` : ""}, а витрати
      за прожиті дні (${esc(e.spend_basis)}) — ${fmtMoney(e.spend_before_mark)}`
    : ""}.</div>`;
  return disclosure("card-exit-walk", "Помісячно до нуля", anchor + opsGrid({
    cols: [
      { key: "m", label: "Місяць", cell: (r) => esc(monthYear(r.month + "-01")) },
      { key: "gross", label: "Приходить", num: true, cell: (r) => fmtMoney(r.gross) },
      { key: "invest", label: "У портфель", num: true, cell: (r) => fmtMoney(r.invest) },
      ...(hasInst ? [{ key: "inst", label: "Розстрочки", num: true,
        cell: (r) => fmtMoney(r.installments) }] : []),
      ...(hasPlanned ? [{ key: "planned", label: "Планові", num: true,
        cell: (r) => (r.planned && Number(r.planned.amount) > 0
          ? fmtMoney(r.planned) : "—") }] : []),
      { key: "spend", label: "Витрати", num: true, cell: (r) => fmtMoney(r.spend) },
      { key: "left", label: "Лишиться боргу", num: true, cell: (r) => fmtMoney(r.left) },
    ],
    rows: e.schedule,
    caption: "Баланс картки місяць за місяцем до нуля",
    empty: "",
  }));
}

/** Заявлені витрати проти виміряних. Мовчазне «взяли заявлені» перетворило
 *  б намір на факт — а на живих даних вони розходяться в рази. */
function spendGapHTML(e) {
  if (!e.spend_measured) {
    return `<div class="sub-xs">виміряти ще не вийшло (${esc((e.burn_why || "").replace(/\.\s*$/, ""))});
      стеля стоїть на заявлених — це намір, а не факт</div>`;
  }
  const diff = Number(e.spend_measured.amount) - Number(e.spend_declared.amount);
  return `<div class="sub-xs">заявлено ${fmtMoney(e.spend_declared)}/міс, виміряно
    ${fmtMoney(e.spend_measured)}/міс за ${esc(e.burn_from)} — ${esc(e.burn_to)}${
    Math.abs(diff) < 1 ? "; сходиться"
    : diff > 0
      ? `; <span class="t-warn">на ${fmtMoney({ amount: diff, currency: e.spend_measured.currency })} більше, ніж заявлено — саме ця
         різниця тримає ліміт на дні</span>`
      : "; менше, ніж заявлено — стеля рахується з виміряного"}</div>`;
}

/** Частини розстрочок, що спишуться до найближчої розрахункової дати.
 *
 *  ОКРЕМИМ РЯДКОМ, А НЕ ВСЕРЕДИНІ «принести до дати», і це головна правка
 *  фази. Вони справді підуть із картки до розрахункової дати, але
 *  потраплять у НАСТУПНУ виписку, зі своїм строком; склавши їх із сумою
 *  цієї, застосунок вимагав би грошей на місяць раніше. Спіймано вживу:
 *  «вільно −9 877,30» стояло з підписом «принести до 30.09», хоча до
 *  30.09 треба було 3 690. */
function installmentsHTML(g) {
  const v = Number((g.installment_due || {}).amount || 0);
  if (!v) return "";
  // «У наступну виписку» — і все: чому їх не треба вносити до найближчої
  // дати, пояснює INFO.card. Абзац під рядком був тут третім поспіль.
  return `<div class="kv"><span class="muted">Спишеться розстрочок до ${
    g.days_to_due < 0 ? "наступної" : "тієї ж"} дати
      <span class="fine">— у наступну виписку</span></span>
      <b class="nowrap">${fmtMoney(g.installment_due)}</b></div>`;
}

// ---------- ЧЕРГА ПОГАШЕННЯ ----------

/** Борги, упорядковані чергою погашення обраної стратегії.
 *
 *  Порожня черга мусить сказати ЧОМУ вона порожня, і причин три: боргів
 *  немає взагалі, вони позначені погашеними, або в картки немає ставки.
 *  Мовчазна порожнеча читається як «застосунок не взяв дані» — саме так
 *  вона й прочиталась на живих даних, коли дата в полі «Погашено»
 *  прибрала борг з усіх чисел одразу. */
function queueHTML(p, list) {
  if (!p || !(p.debts || []).length) {
    const closed = (list || []).filter((d) => d.closed_date);
    const noRate = (list || []).filter((d) => d.kind === "card" && !d.closed_date && !d.apr_pct);
    let why = "У черзі стоїть лише те, на що нараховують: розстрочки й готівка з ліміту. "
      + "Пільговий оборот картки сюди не входить — він нічого не коштує, доки його "
      + "закривають вчасно.";
    if (closed.length) {
      why = `Позначено погашеними: ${closed.map((d) => esc(d.name) + " (" + esc(d.closed_date) + ")")
        .join(", ")}. Закритий борг не рахується НІДЕ — ні в черзі, ні в обовʼязкових `
        + "платежах місяця. Якщо борг ще живий, прибери дату в полі «Погашено»: вона про те, "
        + "коли борг ЗАКРИТО, а не про те, коли платити.";
    } else if (noRate.length) {
      why = `Без ставки: ${noRate.map((d) => esc(d.name)).join(", ")}. `
        + "Постав річну ставку після пільгового періоду — без неї немає ні мінімального "
        + "платежу, ні ціни помилки, ні місця в черзі.";
    }
    return `<div class="card"><h2 class="h-row">Черга погашення ${infoBtn("payoff")}</h2>
      ${empty(closed.length || noRate.length
    ? "Черга порожня, і це не тому, що боргів немає" : "Боргів під ставкою немає", why)}</div>`;
  }
  return `<div class="card"><h2 class="h-row">Черга погашення ${infoBtn("payoff")}</h2>
    <div class="note">${esc(p.note || "")}</div>
    ${opsGrid({
    cols: [
      { key: "name", label: "Борг", cell: (d) => esc(d.name) },
      { key: "kind", label: "Вид", cell: (d) => KIND_LABEL[d.kind] || d.kind },
      { key: "left", label: "Лишилось", num: true, cell: (d) => fmtMoney(d.left) },
      // Ставка тут і є головним числом — борг ніколи й не показувався
      // реальною, — але розклад той самий, що на дохідності: по кліку
      // видно, скільки з неї зʼїдає знецінення й скільки інфляція
      // (yield.js). Податку в боргу немає: погашення нічого не заробляє.
      { key: "rate", label: "Ставка", num: true,
        cell: (d) => (d.rate_parts
          ? `<b class="t-danger">${yieldCell(d.rate_parts, { bare: true })}</b>`
          : `<b class="t-danger">${pct(d.rate_pct)}</b>`) },
      { key: "real", label: "Реальна, проти $", num: true, cell: (d) => pct(d.real_pct) },
      { key: "basis", label: "Звідки", cell: (d) => esc(BASIS_TEXT[d.rate_basis] || "") },
      // Достроково — не довідка, а межа: саме вона вирішує, чи доходять до
      // цього рядка гроші понад обовʼязкове. Без неї порядок черги
      // виглядав би довільним у тих рядках, які її не приймають.
      { key: "prepay", label: "Достроково",
        cell: (d) => (d.prepay_helps
          ? esc(PREPAY_TEXT[d.prepay_basis] || "так")
          : `<span class="muted">${esc(PREPAY_TEXT[d.prepay_basis] || "ні")}</span>`) },
      { key: "close", label: "Закриється", cell: (d) => esc(d.close_date || "—") },
    ],
    rows: p.debts,
    caption: "Черга погашення: борг, залишок, ставка й дата закриття",
    empty: "",
  })}
    ${p.invest_instead_pct ? `<div class="sub">Портфель заробляє
      ${pct(p.invest_instead_pct)} ${REAL_FX}. Рядки вище — гарантовані: погашення не
      має ні податку, ні ризику ціни. Порівняння робиш ти, застосунок лише ставить
      числа в одну колонку.</div>` : ""}
  </div>`;
}

/** Три стратегії поруч: у місяцях і в гривнях. */
function strategiesHTML(p) {
  if (!p || !(p.compare || []).length) return "";
  const label = {
    avalanche: "Лавина — спершу найдорожчий",
    snowball: "Сніжок — спершу найменший",
    minimum: "Лише мінімалки",
  };
  // Коли дострокові гроші нема куди подіти, три рядки збігаються ЗА
  // ПОБУДОВОЮ, і показати їх мовчки означало б запропонувати вибір, якого
  // немає. Спіймано вживу: на боргах власника всі три казали 12 місяців і
  // 2 290 ₴, і сторінка виглядала зламаною замість того, щоб відповісти.
  const note = p.prepay_none
    ? `<div class="note">Вибору тут зараз немає: у жодному боргу дострокове погашення
      нічого не скасовує, тож гроші понад обовʼязкове нікуди не йдуть, і всі три
      рядки збігаються. Порядок почне важити, щойно зʼявиться борг, у якому
      дострокове щось скасовує, — картка або розстрочка з комісією, яку банк при
      достроковому знімає.</div>`
    : `<div class="note">Котрий порядок дешевший, каже таблиця, а не правило: вона
      порахована на ваших боргах. Лавина зазвичай платить менше, але в розстрочки комісія
      фіксована, доки борг живий, і швидко закритий дрібний борг інколи економить більше.
      Після закриття боргу його платіж іде на наступний у черзі.
      «Лише мінімалки» — не варіант, а лінійка, проти якої міряються обидва.</div>`;
  return `<div class="card"><h2 class="h-row">Що дає вибір ${infoBtn("payoff")}</h2>
    ${note}
    ${opsGrid({
    cols: [
      { key: "s", label: "Стратегія",
        cell: (r) => `${esc(label[r.strategy] || r.strategy)}${
          r.strategy === p.strategy ? " <b>· обрана</b>" : ""}` },
      { key: "months", label: "Місяців", num: true,
        cell: (r) => (r.unfunded ? "ніколи" : String(r.months)) },
      { key: "free", label: "Свобода", cell: (r) => esc(r.free_date ? monthYear(r.free_date + "-01") : "—") },
      // У стратегії, яка борг не гасить, «віддано банку» — не факт, а
      // артефакт стелі проходу в пʼятдесят років. Показати те число
      // означало б назвати сумою те, що насправді «нескінченно».
      { key: "cost", label: "Віддано банку", num: true,
        cell: (r) => (r.unfunded ? "нескінченно" : fmtMoney(r.cost)) },
    ],
    rows: p.compare,
    caption: "Порівняння стратегій погашення",
    empty: "",
  })}
    ${sensitivityHTML(p)}
  </div>`;
}

/** Що дасть іще тисяча.
 *
 *  Рядки без ефекту ВІДКИДАЮТЬСЯ: «на 0 місяців швидше й на 0,00 ₴
 *  дешевше» — не відповідь, а шум, і читається як поломка. Коли всі
 *  порожні, це змістовний стан: борг і так закривається за нинішнім
 *  темпом, і кидати більше нема куди. */
function sensitivityHTML(p) {
  const rows = (p.sensitivity || []).filter((s) => s.months_saved > 0
    || Number((s.cost_saved || {}).amount || 0) > 0);
  if (!rows.length) {
    // ДВІ РІЗНІ ПРИЧИНИ, і одна відповідь на обидві була б неправдою в
    // половині випадків. «Борг і так закривається» — про темп; «нема чого
    // скасовувати» — про договір, і робити з нього треба протилежне:
    // тримати гроші при собі, а не шукати, куди ще докинути.
    if (p.prepay_none) {
      return `<div class="sub">Додаткові гроші не пришвидшують нічого: банк візьме
        комісії за всі місяці, хоч гаси раніше, хоч ні. Заплатити тут раніше означає
        віддати ту саму суму раніше — гроші корисніші в подушці, доки вона не
        перекриє борг.</div>`;
    }
    return `<div class="sub">Кидати більше нема куди: за нинішнім темпом борг
      закривається, і додаткові гроші вже нічого не пришвидшують.</div>`;
  }
  return `<div class="sub">Якщо кидати більше:
    ${rows.map((s) => `<b>+${fmtMoney(s.extra)}/міс</b> — на ${s.months_saved}
    ${plural(s.months_saved, "місяць", "місяці", "місяців")} швидше й на
    ${fmtMoney(s.cost_saved)} дешевше`).join("; ")}.</div>`;
}

/** Помісячний графік — скільки віддано, скільки з того банку, скільки ще. */
function scheduleHTML(p) {
  if (!p || !(p.schedule || []).length) return "";
  return disclosure("payoff-schedule", "Помісячно", `
    ${opsGrid({
    cols: [
      { key: "m", label: "Місяць", cell: (r) => esc(monthYear(r.month + "-01")) },
      { key: "paid", label: "Платіж", num: true, cell: (r) => fmtMoney(r.paid) },
      { key: "cost", label: "З них банку", num: true, cell: (r) => fmtMoney(r.cost) },
      { key: "left", label: "Лишиться", num: true, cell: (r) => fmtMoney(r.left) },
    ],
    rows: p.schedule,
    caption: "Помісячний графік погашення",
    empty: "",
  })}`);
}

// ---------- ФОРМИ ----------

const debtFields = (ctx, row = null) => [
  textField("name", "Назва", {
    ph: "Моя кредитка", required: true, value: row ? row.name || "" : "",
  }),
  selectOf("kind", "Вид", [
    ["card", "Картка з пільговим періодом"],
    ["installment", "Розстрочка"],
  ], row ? row.kind : "card"),
  refSelect(ctx, { name: "currency", ref: "currency", value: row ? row.currency : "UAH" }),

  whenKind(["card"], moneyField("limit", "Кредитний ліміт", {
    ph: "200000.00", value: row && row.limit ? row.limit.amount : "",
  })),
  whenKind(["card"], numField("statement_day", "Розрахункова дата (число місяця)", {
    ph: "30", value: row ? String(row.statement_day || "") : "",
  })),
  whenKind(["card"], pctField("apr_pct", "Ставка після пільгового, % річних", {
    ph: "47.88", value: row ? String(row.apr_pct || "") : "",
  })),
  whenKind(["card"], pctField("apr_overdue_pct", "Підвищена за прострочення, %", {
    ph: "62", value: row ? String(row.apr_overdue_pct || "") : "",
  })),
  whenKind(["card"], pctField("min_payment_pct", "Мінімальний платіж, % боргу", {
    ph: "3", value: row ? String(row.min_payment_pct || "") : "",
  })),
  whenKind(["card"], moneyField("min_payment_floor", "…але не менше ніж", {
    ph: "100.00", value: row && row.min_payment_floor ? row.min_payment_floor.amount : "",
  })),
  whenKind(["card"], moneyField("late_fee", "Штраф за прострочення", {
    ph: "100.00", value: row && row.late_fee ? row.late_fee.amount : "",
  })),
  // Ціль виходу — ДАТА, а не кількість місяців: «за два місяці» щомісяця
  // означає іншу дату, і відставання не зʼявилось би ніколи.
  whenKind(["card"], dateField("exit_by", "Вийти в нуль до (порожньо = без цілі)",
    { value: row ? row.exit_by || "" : "" })),

  whenKind(["installment"], refSelect(ctx, {
    name: "card_id", ref: "debt-card", label: "Списується з картки",
    items: ctx.debtList, value: row ? String(row.card_id || "") : "",
  })),
  whenKind(["installment"], moneyField("principal", "Сума, яку розтягнули", {
    ph: "30000.00", value: row && row.principal ? row.principal.amount : "",
  })),
  whenKind(["installment"], numField("payments_total", "Скільки платежів", {
    ph: "9", value: row ? String(row.payments_total || "") : "",
  })),
  whenKind(["installment"], dateField("first_payment_date", "Перший платіж",
    row ? { value: row.first_payment_date || "" } : {})),
  whenKind(["installment"], pctField("fee_month_pct", "Комісія за місяць, % від ПОЧАТКОВОЇ суми", {
    ph: "1.99", value: row ? String(row.fee_month_pct || "") : "",
  })),
  whenKind(["installment"], numField("fee_free_months", "Місяців без комісії", {
    ph: "3", value: row ? String(row.fee_free_months || "") : "",
  })),
  // Головне поле розстрочки після самої комісії: воно вирішує, чи має
  // сенс гасити її раніше. Порожнє — законний третій стан «не з'ясовано»,
  // а не замовчування (міграція 0049).
  whenKind(["installment"], selectOf("fee_on_prepay", "Комісія при достроковому", [
    ["", "не з'ясовано"],
    ["keep", "банк бере за всі місяці"],
    ["cancel", "скасовується за майбутні місяці"],
  ], row ? row.fee_on_prepay || "" : "")),

  dateField("opened_date", "Відкрито", row ? { value: row.opened_date || "" } : {}),
  // Підпис довгий навмисно. Коротке «Погашено (закрити борг)» власник
  // прочитав як «коли треба погасити» — і не міг прочитати інакше: іншого
  // поля з датою на картці немає, бо дату платежу застосунок виводить із
  // розрахункового числа. Борг миттєво зник з усіх чисел.
  //
  // Порожньо й для НОВОГО боргу: типове «сьогодні» з fields.js тут
  // означало б, що кожен щойно заведений борг народжується погашеним.
  dateField("closed_date", "Погашено — коли борг ЗАКРИТО (не дата платежу)",
    { value: row ? row.closed_date || "" : "" }),
  noteField("note", "Нотатка", row ? { value: row.note || "" } : {}),
];

/** Тіло запиту — ЛИШЕ поля обраного виду.
 *
 *  whenKind ховає чужі поля, але форма надсилає їх однаково, і на живих
 *  даних картка поїхала на бекенд із датою першого платежу розстрочки.
 *  Шкоди від мертвої колонки немає, але вона перестає бути мертвою, щойно
 *  вид перемкнуть: запис успадкував би числа, яких ніхто не вводив для
 *  цього виду. */
// row — запис на правці: PUT замінює борг цілком, а поля place у формі
// немає (його ставить імпорт виписки). Без нього правка ставки стирала б
// місце, звідки борг гаситься.
const debtBody = (f, row) => {
  const card = f.kind.value === "card";
  return {
    place: row ? row.place || "" : "",
    name: f.name.value.trim(),
    kind: f.kind.value,
    currency: refValue(f, "currency"),
    limit: card ? f.limit.value.trim() : "",
    statement_day: card ? f.statement_day.value.trim() : "",
    apr_pct: card ? f.apr_pct.value.trim() : "",
    apr_overdue_pct: card ? f.apr_overdue_pct.value.trim() : "",
    min_payment_pct: card ? f.min_payment_pct.value.trim() : "",
    min_payment_floor: card ? f.min_payment_floor.value.trim() : "",
    late_fee: card ? f.late_fee.value.trim() : "",
    exit_by: card ? f.exit_by.value : "",
    card_id: card ? "" : refValue(f, "card_id"),
    principal: card ? "" : f.principal.value.trim(),
    payments_total: card ? "" : f.payments_total.value.trim(),
    first_payment_date: card ? "" : f.first_payment_date.value,
    fee_month_pct: card ? "" : f.fee_month_pct.value.trim(),
    fee_free_months: card ? "" : f.fee_free_months.value.trim(),
    fee_on_prepay: card ? "" : f.fee_on_prepay.value,
    opened_date: f.opened_date.value,
    closed_date: f.closed_date.value,
    note: f.note.value.trim(),
  };
};

/** Поля звірки. ТРИ ЧИСЛА В ОДНІЙ ФОРМІ — так само, як вони стоять на
 *  одному екрані додатка банку: розведені по трьох формах, вони
 *  розійшлися б у часі.
 *
 *  Чиї гроші на картці, вибирають зі списку, а не знаком. Мінус легко
 *  забути, і тоді використаний ліміт ставав своїми грошима, тобто борг
 *  зникав якраз перед платежем. Перевірити це на сервері нічим: свої гроші
 *  разом із живою випискою — стан законний. */
const markFields = (ctx, row = null) => [
  refSelect(ctx, {
    name: "debt_id", ref: "debt-card", label: "Картка",
    items: ctx.debtList, required: true, value: row ? String(row.debt_id || "") : "",
  }),
  selectOf("side", "На картці", [
    ["used", "використано ліміту"],
    ["own", "свої гроші"],
  ], row && Number(row.balance.amount) > 0 ? "own" : "used"),
  moneyField("balance", "Скільки", {
    ph: "3000.00", required: true, value: row ? row.balance.amount.replace("-", "") : "",
  }),
  moneyField("statement_due", "До сплати за випискою", {
    ph: "18400.00", value: row && row.statement_due ? row.statement_due.amount : "",
  }),
  moneyField("non_grace", "З них поза пільговим (готівка, перекази)", {
    ph: "0.00", value: row && row.non_grace ? row.non_grace.amount : "",
  }),
  dateField("date", "Дата звірки", row ? { value: row.date } : {}),
  noteField("note", "Нотатка", row ? { value: row.note || "" } : {}),
];

export const markBody = (f) => ({
  debt_id: refValue(f, "debt_id"),
  // Знак ставить вибір. Мінус, набраний за звичкою, відкидаємо: подвійний
  // сервер не розбере.
  balance: (f.side.value === "used" ? "-" : "") + f.balance.value.trim().replace(/^[-−]\s*/, ""),
  statement_due: f.statement_due.value.trim(),
  non_grace: f.non_grace.value.trim(),
  date: f.date.value,
  note: f.note.value.trim(),
});

const opFields = (ctx, row = null) => [
  refSelect(ctx, {
    name: "debt_id", ref: "debt", label: "Борг",
    items: ctx.debtList, required: true, value: row ? String(row.debt_id || "") : "",
  }),
  selectOf("kind", "Рух", [
    ["payment", "Унесено на картку / сплачено"],
    ["draw", "Покупка карткою"],
    ["cash", "Готівка або переказ із ліміту"],
  ], row ? row.kind : "payment"),
  moneyField("amount", "Сума", {
    ph: "5000.00", required: true, value: row ? row.amount.amount : "",
  }),
  dateField("date", "Дата", row ? { value: row.date } : {}),
  noteField("note", "Нотатка", row ? { value: row.note || "" } : {}),
];

const opBody = (f) => ({
  debt_id: refValue(f, "debt_id"),
  kind: f.kind.value,
  amount: f.amount.value.trim(),
  date: f.date.value,
  note: f.note.value.trim(),
});

function journalHTML(ops, debts) {
  const name = (id) => {
    const d = (debts || []).find((x) => String(x.id) === String(id));
    return d ? debtName(d) : "—";
  };
  const kind = { payment: "Унесено", draw: "Покупка", cash: "Готівка" };
  return disclosure("debt-journal", "Рухи між звірками", opsGrid({
    cols: [
      { key: "date", label: "Дата", cell: (o) => esc(o.date) },
      { key: "debt", label: "Борг", cell: (o) => esc(name(o.debt_id)) },
      { key: "kind", label: "Рух", cell: (o) => kind[o.kind] || o.kind },
      { key: "amount", label: "Сума", num: true, cell: (o) => fmtMoney(o.amount) },
      { key: "note", label: "Нотатка", cell: (o) => esc(o.note || "") },
      actionsCol("debt-ops", { label: (o) => `рух від ${dayMonth(o.date)}, ${fmtMoney(o.amount)}` }),
    ],
    rows: (ops || []).slice().sort((a, b) => (a.date < b.date ? 1 : -1)),
    caption: "Рухи під боргами між звірками",
    empty: "Рухів немає. Між звірками сюди пишуть лише велике — зарплату на картку, "
      + "покупку в розстрочку, зняття готівки.",
  }));
}

function marksHTML(marks, debts) {
  const name = (id) => {
    const d = (debts || []).find((x) => String(x.id) === String(id));
    return d ? d.name : "—";
  };
  return disclosure("debt-marks", "Звірки з банком", opsGrid({
    cols: [
      { key: "date", label: "Дата", cell: (m) => esc(m.date) },
      { key: "debt", label: "Картка", cell: (m) => esc(name(m.debt_id)) },
      { key: "balance", label: "Баланс", num: true, cell: (m) => fmtMoney(m.balance) },
      { key: "due", label: "До сплати", num: true, cell: (m) => fmtMoney(m.statement_due) },
      { key: "ng", label: "Поза пільговим", num: true, cell: (m) => fmtMoney(m.non_grace) },
      actionsCol("debt-marks", { label: (m) => `звірку від ${dayMonth(m.date)}, ${fmtMoney(m.balance)}` }),
    ],
    rows: (marks || []).slice().sort((a, b) => (a.date < b.date ? 1 : -1)),
    caption: "Звірки балансу картки з додатком банку",
    empty: "Звірок немає — без них пороги й «вільно» рахувати нема з чого.",
  }));
}

// ---------- СТОРІНКА ----------

/** «План → Борги»: нагляд за карткою, черга погашення й дата свободи. */
export async function debts(ctx, main) {
  const q = "payoff?strategy=" + encodeURIComponent(ask.strategy)
    + (ask.extra ? "&extra=" + encodeURIComponent(ask.extra) : "");
  const [list, ops, marks, plan] = await Promise.all([
    ctx.soft("debts", []),
    ctx.soft("debt-ops", []),
    ctx.soft("debt-marks", []),
    ctx.soft(q, null),
  ]);

  // Списки полів читають борги з ctx: refSelect бачить лише те, що йому
  // передали, а форми малюються до того, як сторінка встигне щось знати
  // про свій же список.
  ctx.debtList = list || [];
  const cards = (list || []).filter((d) => d.kind === "card" && !d.closed_date);
  // Панелі (nav.js, "plan/debts") — за питанням. Блоки ті самі, що й
  // доти на одній сторінці, лише розкладені: «Стан» — що зараз і в якому
  // порядку гасити; «Скільки й коли» — «а якщо докласти», стратегії,
  // графік; «Звірка» й «Рухи» — форма разом із журналом, який вона
  // поповнює; «Перелік» — завести й переглянути самі борги.
  const intro = cards.length || (list || []).length ? "" : `<div class="card"><h2 class="h-row">Борги ${infoBtn("debts")}</h2>
      <div class="note">Заведи картку або розстрочку в <a class="lnk"
        href="${routeFor("plan/debts/list")}">«Переліку»</a> — і застосунок почне рахувати
        чесну ставку, чергу погашення й дату, коли це скінчиться.</div></div>`;
  const PANES = {
    state: () => `${intro}
    ${(plan && plan.grace || []).map((g) => graceHTML(g) + exitHTML(g)).join("")}
    ${queueHTML(plan, list)}`,
    plan: () => `${intro}
    ${askHTML(plan)}
    ${strategiesHTML(plan)}
    ${scheduleHTML(plan)}`,
    reconcile: () => `<div class="card"><h2 class="h-row">Звірити картку ${infoBtn("card")}</h2>
      ${formHTML({ id: "debtMarkForm", fields: markFields(ctx), submit: "Записати звірку" })}
      <div class="note">Два числа з додатка банку: скільки ліміту використано (або скільки
        на картці своїх) і скільки банк просить до розрахункової дати. Третє — лише якщо
        знімав готівку або робив переказ із ліміту: на них пільговий не діє ніколи.</div>
    </div>
    ${marksHTML(marks, list)}`,
    journal: () => `<div class="card"><h2 class="h-row">Записати рух ${infoBtn("debts")}</h2>
      ${formHTML({ id: "debtOpForm", fields: opFields(ctx), submit: "Записати" })}
      <div class="note">Між звірками — лише велике: зарплата на картку, покупка в
        розстрочку, зняття готівки. Кожну каву сюди писати не треба, для цього і є звірка.</div>
    </div>
    ${journalHTML(ops, list)}`,
    list: () => `<div class="card"><h2 class="h-row">Завести борг ${infoBtn("setDebt")}</h2>
      ${formHTML({ id: "debtForm", fields: debtFields(ctx), submit: "Зберегти" })}
      <div class="note">Комісія розстрочки береться від ПОЧАТКОВОЇ суми — так її беруть
        банки, і саме тому «1,99% на місяць» коштує близько 50% річних, а не 24%.
        Обовʼязкові платежі за боргами застосунок віднімає від грошей місяця сам, тож у
        <a class="lnk" href="${routeFor("policy/money/main")}">місячні витрати</a>
        їх вписувати НЕ треба — інакше віднімуться двічі.</div>
    </div>
    ${listHTML(list)}`,
  };
  main.innerHTML = (PANES[ctx.pane] || PANES.state)();

  wireDisclosures(main);
  const askForm = main.querySelector("#payoffAskForm");
  if (askForm) {
    askForm.addEventListener("submit", (e) => {
      e.preventDefault();
      ask = {
        extra: askForm.elements.extra.value.trim(),
        strategy: askForm.elements.strategy.value,
      };
      // Перемальовуємо саму сторінку, а не сховище: питання змінює лише
      // ПРОЄКЦІЮ, і скидати кеш даних заради нього означало б
      // перечитувати борги, які нікуди не поділись.
      debts(ctx, main);
    });
  }
  wireCrud(ctx, main, {
    resource: "debt-marks", form: "#debtMarkForm", title: "Звірка", rows: marks,
    fields: markFields, body: markBody,
    msg: { add: "Звірку записано", edit: "Звірку виправлено", del: "Звірку видалено" },
  });
  wireCrud(ctx, main, {
    resource: "debt-ops", form: "#debtOpForm", title: "Рух боргу", rows: ops,
    fields: opFields, body: opBody,
    msg: { add: "Рух записано", edit: "Рух виправлено", del: "Рух видалено" },
  });
  wireCrud(ctx, main, {
    resource: "debts", form: "#debtForm", title: "Борг", rows: list,
    fields: debtFields, body: debtBody,
    msg: { add: "Борг заведено", edit: "Борг збережено", del: "Борг видалено" },
  });
  wireKind(main.querySelector("#debtForm"));
  wireRefs(main);
}

/** Самі борги — довідник із умовами, для правки й видалення. */
function listHTML(list) {
  return disclosure("debt-list", "Заведені борги", opsGrid({
    cols: [
      { key: "name", label: "Назва", cell: (d) => esc(debtName(d)) },
      { key: "kind", label: "Вид", cell: (d) => KIND_LABEL[d.kind] || d.kind },
      { key: "terms", label: "Умови", cell: (d) => esc(termsOf(d)) },
      { key: "closed", label: "Погашено", cell: (d) => esc(d.closed_date || "—") },
      actionsCol("debts", { label: (d) => "борг «" + debtName(d) + "»" }),
    ],
    rows: list || [],
    caption: "Заведені борги та їхні умови",
    empty: "Боргів ще немає.",
  }));
}

/** Умови одним рядком — рівно ті, що визначають гроші. */
/** Умова договору в рядку списку. Порожнє значення КРИЧИТЬ, а не мовчить:
 *  доки воно не з'ясоване, застосунок не радить гасити цю розстрочку
 *  раніше, і людина мусить бачити, чому. */
const PREPAY_HINT = {
  "": "⚠ дострокове не з'ясовано",
  keep: "комісії при достроковому не зникають",
  cancel: "дострокове знімає майбутні комісії",
};

function termsOf(d) {
  if (d.kind === "card") {
    return [
      d.statement_day ? `розрахунок ${d.statement_day} числа` : "",
      // Відсутню ставку називаємо вголос: без неї рядок виглядає повним, а
      // застосунок за ним не рахує нічого.
      d.apr_pct ? `${d.apr_pct}% річних` : "⚠ ставки немає",
      d.min_payment_pct ? `мінімалка ${d.min_payment_pct}%` : "",
    ].filter(Boolean).join(" · ");
  }
  return [
    d.payments_total ? `${d.payments_total} платежів` : "",
    d.fee_month_pct ? `комісія ${d.fee_month_pct}%/міс` : "",
    d.fee_free_months ? `перші ${d.fee_free_months} без комісії` : "",
    // Лише коли комісія є: без неї питання «чи скасується» не стоїть.
    d.fee_month_pct ? PREPAY_HINT[d.fee_on_prepay || ""] : "",
  ].filter(Boolean).join(" · ");
}

/** Рядок «Сьогодні»: борг як перше, що з'їдає гроші місяця. */
export function debtOverviewHTML(s) {
  const d = (s || {}).debt;
  // Коли боргів немає, бекенд не шле блока зовсім. Нуль «під ставкою» ним не
  // є: з картки чи розстрочки без комісії однаково треба платити цього місяця.
  if (!d) return "";
  return `<div class="card"><h2 class="h-row">Борг ${infoBtn("debts")}</h2>
    <div class="tiles flush">
      ${tile("Під ставкою", fmtUAH(d.total_uah || 0),
    `<div class="sub">${d.top_name
      ? `найдорожчий — ${esc(d.top_name)} під ${pct(d.top_rate_pct)}`
      : "пільговий оборот і розстрочки без комісії не рахуються: вони нічого не коштують"}</div>`,
    { tone: d.total_uah ? "t-danger" : "t-ok" })}
      ${tile("Обовʼязкове цього місяця", fmtUAH(d.due_this_month_uah || 0),
    `<div class="sub">уже відняте від грошей місяця</div>`)}
      ${d.fill_now_uah ? tile("Достроково ще", fmtUAH(d.fill_now_uah),
    `<div class="sub">із ${fmtUAH(d.fill_month_uah || 0)} місячної частки</div>`) : ""}
    </div>
    <div class="sub"><a class="lnk" href="${routeFor("plan/debts/state")}">План → Борги</a>
      — чесна ставка кожного, черга погашення й дата, коли це скінчиться.</div>
  </div>`;
}
