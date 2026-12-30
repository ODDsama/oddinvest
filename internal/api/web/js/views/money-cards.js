// Грошові картки: резерв, рух грошей за період, податок, імпорт виписки,
// курс серед історії.
//
// Бібліотека, а не розділ. Вкладки «Гроші» більше немає (ревізія
// 2026-10-03: рахунків застосунок не веде), а її картки, що лишились
// потрібними, живуть у «Портфелі» — «Записати нове», «Місяць», «Рік»,
// «Виписка», «Якщо гривня впаде» — і на сторінці резерву.
//
// Резерв через це розколотий на три частини (плитки, журнал, форма): він
// єдиний, чиї числа читають в «Активах», а рухи записують у «Записати».
// Розкол зроблено функціями, а не прапорцем-режимом: аргумент «покажи
// мені половину себе» читається гірше, ніж три імені.

import {
  esc, curSym, dayMonth, monthYear, plural, pct, signedUAH, today, REAL_FX,
  uah2 as fmtUAH, cur2 as fmtCur, money as fmtMoney,
} from "../format.js";
import { tile } from "../components.js";
import { infoBtn } from "../info.js";
import { opsGrid, rowActions, actionsCol } from "../grid.js";
import {
  money as moneyField, text as textField, date as dateField,
  note as noteField,
  pct as pctField, check as checkField, selectOf,
  formHTML,
} from "../fields.js";
import { refSelect, refSuggest, refValue, findRef } from "../refs.js";
import { wireCrud } from "../crud.js";
import { routeFor, seg } from "../routes.js";
import { spotName } from "../master.js";

// ---------- РЕЗЕРВ («МАТРАЦ») ----------
// Гроші, які вкладати не збираються: запропонувати купити за них папір
// означало б порадити витратити аварійні гроші.
// «1.1 місяць» — двічі неправильно: дробові в українській вимагають
// родового («1,1 місяця»), якого в plural() немає, а крапка суперечить
// решті чисел на екрані. Скорочення «міс.» знімає обидва питання.
const monthsNum = (m) => m.toFixed(1).replace(".", ",");

/** Дохідність резерву наперед — по всьому, що лежить зараз, — і скільки вже
 *  наросло: те саме число, що на його «Як росло». Наросле — ГРОШИМА, а річна
 *  лише підписом: на резерві, що то наповнюється, то порожніє, вона рахується
 *  від середнього залишку, а читалась як частка від сьогоднішньої суми. */
function yieldTiles(r) {
  const t = r.return;
  return (r.yield_real_pct == null ? "" : tile("Дохідність", pct(r.yield_real_pct, 2),
    `<div class="sub">${REAL_FX}, по всій сумі</div>
     ${r.yield_pct !== r.yield_real_pct ? `<div class="sub-xs">номінальна ${pct(r.yield_pct, 2)}</div>` : ""}`))
    + (!t ? "" : tile("Наросло", signedUAH(t.gain_uah),
      `<div class="sub">${pct(t.gain_pct, 2)} від вкладеного за весь час</div>
       <div class="sub-xs">${r.return_real_pct != null
    ? `проти $ — ${pct(r.return_real_pct, 2)} річних від середнього залишку`
    : `річна ставка з'явиться, коли гроші попрацюють ${t.min_days} днів у середньому — зараз ${t.money_days}`}</div>`));
}

/** Чи лежить щось у резерві. Не «сума не нуль»: вклад і мінус готівки разом
 *  дають нуль, а сторінка казала б «Резерву ще немає». */
export const hasReserve = (r) => !!(r && (r.uah || r.places || r.holdings));

/** Плитки резерву: скільки відкладено, на скільки місяців вистачить, яку
 *  частку капіталу з'їло. Смужка йде до ЦІЛІ, а не до 100% капіталу:
 *  питання «чи вистачить прожити», а не «яку частку портфеля з'їв
 *  матрац» — на друге відповідає окрема плитка поруч. */
export function reserveTilesHTML(ctx) {
  const r = (ctx.summary || {}).reserve;
  if (!hasReserve(r)) return "";
  const months = r.months || 0;
  const target = r.target_months || 0;
  const set = (ctx.summary || {}).settings || {};
  const fill = target > 0 ? Math.min(100, (months / target) * 100) : 0;
  const enough = target > 0 && months >= target;
  const places = r.places ? Object.entries(r.places).sort((a, b) => b[1] - a[1]) : [];
  const byCur = r.by_currency ? Object.entries(r.by_currency).sort() : [];
  return `<div class="card">
    <h2 class="h-row">Резерв ${infoBtn("reserve")}</h2>
    <div class="note">Гроші на чорний день. Не інвестиція — готівка, вклади й папери, які брокер викупить без спреду. У купівельну спроможність не входять.</div>
    <div class="tiles flush">
      <div class="tile"><div class="lbl">Відкладено</div>
        <div class="val">${fmtUAH(r.uah || 0)}</div>
        ${byCur.length > 1 ? `<div class="sub">${byCur.map(([c, v]) =>
    fmtCur(v, c)).join(" · ")}</div>` : ""}</div>
      <div class="tile"><div class="lbl">Вистачить на</div>
        <div class="val">${months ? `${monthsNum(months)} міс.` : "—"}</div>
        <div class="sub">${months
    ? (target ? `ціль — ${target} ${plural(target, "місяць", "місяці", "місяців")}` : "ціль не задана")
    : (target
      // Ціль СТОЇТЬ, але порахувати її нема з чого. Доти цей стан
      // склеювався з «цілі теж немає» — обидва писали «постав місячні
      // витрати», і людина, яка щойно застосувала набір із ціллю в 12
      // місяців, не мала звідки дізнатись, що число вже записане й мовчить.
      ? "ціль стоїть, але порахувати нема з чого"
      : "постав місячні витрати в «Політиці»")}</div></div>
      <div class="tile"><div class="lbl">Частка капіталу</div>
        <div class="val">${r.share_pct ? pct(r.share_pct) : "—"}</div>
        <div class="sub">не інвестиція, але капітал</div></div>
      ${yieldTiles(r)}
    </div>
    ${target > 0 && !months ? `<div class="note">Ціль резерву задана — ${target} ${
    plural(target, "місяць", "місяці", "місяців")} витрат, — але самі «місячні витрати» порожні,
      тож ні цілі в гривнях, ні розриву тут не буде: ділити нема на що. Це не «цілі немає»:
      число стоїть і чекає на друге. Задай витрати в
      <a class="lnk" href="${routeFor("policy/money/main")}">Політиці → Гроші місяця</a> — і смужка
      з розривом стануть на місце самі.</div>` : ""}
    ${expensesFXHTML(set, r)}
    ${target > 0 && months ? `<div class="progress mb-sm">
      <span style="--oi-fill:${fill}%;--oi-c:${enough ? "var(--oi-ok)" : "var(--oi-info)"}"></span></div>
      <div class="note">${enough
    ? `резерв зібраний${r.uah > r.target_uah ? ` — з перевищенням на ${fmtUAH(r.uah - r.target_uah)}` : ""}`
    : `до цілі ще ${fmtUAH(r.gap_uah || 0)} · ціль ${fmtUAH(r.target_uah || 0)}`}</div>` : ""}
    ${r.gap_uah > 0 && set.reserve_fill_share_pct > 0 && !r.fill_month_uah
    // Розрив є, стеля стоїть, а поради «поповнити» немає — без цього рядка
    // мовчання читається як поломка. Причину не вгадуємо: це буває і частка
    // чи дозвіл джерела (законне рішення), і витрата, що зʼїла місяць.
    ? `<div class="note">План цього місяця грошей у резерв не дає. Скільки з доходу йде в портфель
      і чи можна з нього в резерв — у <a class="lnk" href="${routeFor("plan/inflow/main")}">джерелах доходу</a>;
      могли забрати місяць і <a class="lnk" href="${routeFor("plan/expenses/main")}">планові витрати</a>.</div>` : ""}
    ${debtCoverHTML(r)}
    ${reserveLoansHTML(r)}
    ${places.length ? `<div class="note">Де лежить: ${places.map(([p, v]) =>
    `${esc(p)} — ${fmtUAH(v)}`).join(" · ")}</div>` : ""}
    ${accessHTML(r)}
  </div>`;
}

/** Борг перед подушкою: узяв із неї — повертаєш із відсотком (0057).
 *
 *  ЧОМУ ЦІЛЬ РОЗКЛАДАЄТЬСЯ ВГОЛОС. Ціль, яка сама собою підросла на 186 ₴,
 *  читається як помилка застосунку — рівно те, чого уникає пара
 *  debt_capped/full_target_uah поруч. Тому тут завжди видно обидва числа:
 *  базову ціль і надбавку, і що саме її породило.
 *
 *  ТІЛО В НАДБАВКУ НЕ ВХОДИТЬ, і це сказано словами, бо інакше перше
 *  питання читача буде «а чому ціль виросла лише на 186, я ж узяв 12 000».
 *  Відповідь: подушка вже впала на 12 000 самим зняттям, і розрив їх уже
 *  вимагає. */
function reserveLoansHTML(r) {
  const loans = r.loans || [];
  if (!loans.length) return "";
  const owed = r.owed_uah || 0;
  const interest = r.owed_interest_uah || 0;
  const overdue = loans.filter((l) => l.overdue).length;
  const rows = loans.map((l) => {
    const taken = l.currency
      ? `${fmtCur(l.taken_native, l.currency)} (${fmtUAH(l.taken_uah)})`
      : fmtUAH(l.taken_uah);
    const due = l.due_date
      ? (l.overdue
        ? ` · <b class="t-danger">мав повернути до ${dayMonth(l.due_date)}</b>`
        : ` · повернути до ${dayMonth(l.due_date)}`)
      : "";
    return `<div class="kv"><span>${taken} узято ${dayMonth(l.date)}${
      l.note ? ` — ${esc(l.note)}` : ""}${due}</span>`
      + `<span>${fmtUAH(l.owed_uah)} · ${l.days} ${
        plural(l.days, "день", "дні", "днів")} під ${pct(l.rate_pct)} → ${
        fmtUAH(l.interest_uah)} ${rowActions("reserve-loans", l.id,
        { label: `позику від ${dayMonth(l.date)}, ${taken}` })}</span></div>`;
  }).join("");
  return `<div class="note">
    <b${overdue ? ' class="t-danger"' : ""}>Винен резерву ${fmtUAH(owed)}</b> —
    ${loans.length === 1 ? "одна позика" : `${loans.length} ${
    plural(loans.length, "позика", "позики", "позик")}`} в самого себе${
    // Базова ціль приходить лише тоді, коли відсоток її справді підняв.
    r.base_target_uah ? `, з них ${fmtUAH(interest)} відсотка. Саме на нього піднята ціль:
    ${fmtUAH(r.base_target_uah)} базової + ${fmtUAH(interest)} = ${fmtUAH(r.target_uah || 0)}` : ""}.
    Тіло ціль не піднімає — резерв уже впав на нього, коли ти його брав,
    і розрив його вже вимагає.${r.base_target_uah ? " Повернеш усе — ціль стане такою, якою була." : ""}
    </div>
    ${rows}`;
}

/** Перший рубіж подушки: чи є чим закрити кредити.
 *
 *  ОКРЕМИЙ РЯДОК, А НЕ ЧАСТИНА ЦІЛІ, і це не оформлення. Ціль у місяцях
 *  витрат відповідає на питання «скільки протримаюсь без доходу»; цей
 *  рубіж — на інше: «чи є чим закрити кредити». Він майже завжди ближчий
 *  за ціль, і саме тому його видно окремо: на живих даних власника ціль
 *  стояла на 240 570 ₴, борг — на 52 480 ₴, а подушка на 24 575 ₴, тобто
 *  найближчий рубіж не був названий узагалі.
 *
 *  Рахуються МАЙБУТНІ ПЛАТЕЖІ, а не залишок тіла: візьмуть тіло разом із
 *  комісіями (state_debts.go). І показується він у ОБОХ станах — «взято»
 *  теж відповідь, а рядок, що зникає при успіху, читається як поломка. */
function debtCoverHTML(r) {
  const cover = r.debt_cover_uah || 0;
  if (!cover) return "";
  const gap = r.debt_cover_gap_uah || 0;
  return gap > 0
    ? `<div class="note"><b class="t-danger">Резерв не перекриває борг.</b>
      Закрити його коштувало б ${fmtUAH(cover)} — це майбутні платежі разом із
      комісіями, — а бракує ${fmtUAH(gap)}. Рубіж ближчий за ціль у місяцях витрат
      і важливіший за неї: доки він не взятий, будь-яка пауза в доході робить борг
      простроченим.</div>`
    : `<div class="note">Борг перекрито: закрити його коштувало б ${fmtUAH(cover)},
      і ці гроші в подушці вже є.</div>`;
}

/** Ціль подушки, коли витрати мисляться не в гривні.
 *
 *  Мовчить на гривневих витратах, і це не економія рядка: там обидва
 *  числа збігаються до копійки, і показати їх поруч означало б написати
 *  «6 × 20 000 ₴ = 120 000 ₴ ≈ 120 000 ₴».
 *
 *  А от у доларах сказати треба обовʼязково, бо інакше гривнева ціль
 *  виглядає числом, яке хтось вписав, — і незрозуміло, чому вона їде сама.
 *  Їде вона за курсом, і саме це тут і названо. */
function expensesFXHTML(set, r) {
  const cur = set.monthly_expenses_currency || "";
  const native = set.monthly_expenses || 0;
  const months = r.target_months || 0;
  if (!cur || cur === "UAH" || !native || !months) return "";
  const sym = curSym(cur);
  return `<div class="note">Витрати задані у ${esc(cur)}: ${fmtCur(native, sym)} на місяць.
    Ціль резерву — ${months} × ${fmtCur(native, sym)} = <b>${fmtCur(native * months, sym)}</b>,
    тобто ${fmtUAH(r.target_uah || 0)} за сьогоднішнім курсом. Гривнева ціль їде за курсом сама:
    девальвація піднімає її, і резерв, який учора був зібраний, сьогодні може мати розрив.</div>`;
}

/** Доступ до подушки: коли я до цього дістануся.
 *
 *  ОКРЕМЕ ПИТАННЯ ВІД «НА СКІЛЬКИ ВИСТАЧИТЬ», і плитки вище на нього не
 *  відповідають. Подушка на 600 000 ₴ при витратах 50 000 ₴ дає рівно
 *  12 місяців і готівкою, і одним річним вкладом; у другому випадку на
 *  третій місяць у руках не буде нічого.
 *
 *  ТРИ СТАНИ, І ЧЕРВОНИЙ ЛИШЕ ОДИН. Недобрана голова — справжня вада:
 *  аварія не витрачається помісячно, і драбина її не покриває в принципі.
 *  Хвіст, який сам себе не тягне, вадою НЕ є: якщо договір дозволяє
 *  забрати достроково, це розмін — гроші будуть, ціна відсотки. Діра
 *  лишається дірою тільки тоді, коли не дотягує навіть із розірванням. */
function accessHTML(r) {
  if (!r.ladder || !r.ladder.length) return "";
  const target = r.target_months || 0;
  const covers = r.ladder_covers_months || 0;
  const reach = r.ladder_reach_months || 0;
  const headShort = r.liquid_target_uah > 0 && (r.liquid_uah || 0) < r.liquid_target_uah;
  // Розгортання проти діри — саме та пара станів, яку найлегше злити в
  // один «не гаразд». Драбина, що ще набирається, показує рівно те саме
  // неповне покриття, що й недосяжний хвіст, і без цієї гілки обидва
  // читались би як помилка.
  //
  // При СПРАВЖНІЙ дірі цей рядок мовчить, і це не дрібниця: «неповне
  // покриття тут очікуване» під червоним «грошей не буде ніяк» пом'якшувало
  // б рівно те твердження, заради якого червоний і лишили одному стану.
  // Спіймано живцем на екрані, а не тестом: обидві гілки поодинці правильні.
  const building = !r.ladder_gap_month
    && r.ladder_rungs_target > 0 && r.ladder_rungs < r.ladder_rungs_target;
  const line = r.ladder_gap_month
    ? `<span class="t-warn">⚠ на ${r.ladder_gap_month}-й місяць бракує
       ${fmtUAH(r.ladder_gap_uah || 0)} навіть із розірванням</span>`
    : reach > covers
      ? `далі — розірвання вкладу: тіло повернуть, відсотки згорять.
         Скільки саме коштує, знає банк`
      : `<span class="t-ok">покриття повне ✅</span>`;
  return `<div class="mt-sm">
    <div class="kv"><span class="muted">Доступно сьогодні</span>
      <b class="${headShort ? "t-warn" : ""}">${fmtUAH(r.liquid_uah || 0)}</b></div>
    ${r.liquid_target_uah > 0 ? `<div class="sub">${headShort
    ? `<span class="t-warn">⚠ голова не добрана: треба ${fmtUAH(r.liquid_target_uah)}</span>
       — аварія не витрачається помісячно, і драбина її не покриває`
    : `голова добрана (треба ${fmtUAH(r.liquid_target_uah)})`}</div>` : ""}
    <div class="kv mt-xs"><span class="muted">Драбина тягне сама</span>
      <b>${monthsNum(covers)} із ${target} міс.</b></div>
    ${reach > covers ? `<div class="kv"><span class="muted">з розірванням</span>
      <b>${monthsNum(reach)} із ${target} міс.</b></div>` : ""}
    <div class="sub">${line}</div>
    ${building ? `<div class="sub">драбина набирається: ${r.ladder_rungs} ${
    plural(r.ladder_rungs, "сходинка", "сходинки", "сходинок")} з ${r.ladder_rungs_target}
      — неповне покриття тут очікуване, а не помилка</div>` : ""}
    ${r.next_rung_months ? `<div class="sub">наступна сходинка — на ${r.next_rung_months}
      ${plural(r.next_rung_months, "місяць", "місяці", "місяців")}; якщо банк такого строку
      не дає, бери довший</div>` : ""}
    ${r.ladder_earns_uah ? `<div class="sub">сходинки приносять
      ${fmtUAH(r.ladder_earns_uah)} за рік після податку — стільки коштує тримати це готівкою</div>` : ""}
  </div>`;
}

/** Де лежать гроші руху резерву чи цілі: установа й підпис поруч.
 *
 *  ДВА ПОЛЯ, А НЕ ОДНЕ (0069). Доти місце було єдиним вільним текстом із
 *  доводом «за ним нічого не рахується». Тепер рахується: картка «В одній
 *  установі» питає, скільки я втрачу, якщо банк зникне, і євро подушки на
 *  картці банку стоїть за ним так само, як строковий вклад. Тому установа —
 *  посилання на той самий довідник, що й у вкладі, а «інший…» заводить нову.
 *
 *  Готівка й сейф — не установа: за ними немає контрагента, тож порожня
 *  установа означає саме їх, а «Де саме» лишається вільним підписом
 *  («готівка», «сейф», «картка іншої людини»). Заводити для них брокера означало
 *  б вигадати сутність, якої в житті немає.
 *
 *  Спільне для резерву й цілей (goals.js): поля в них однакові дослівно. */
export const placeFields = (ctx, row = null) => [
  refSelect(ctx, {
    name: "bank", ref: "broker", label: "Установа", blank: "— без установи (готівка, сейф) —",
    value: row ? row.bank || "" : "",
  }),
  textField("place", "Де саме", {
    ph: "готівка / сейф / картка", value: row ? row.place || "" : "",
  }),
];

/** Клітинка «Місце» журналу: установа, а підпис — сірим поруч. */
export const placeCell = (o) => (o.bank
  ? esc(o.bank) + (o.place ? ` <span class="muted">${esc(o.place)}</span>` : "")
  : esc(o.place || ""));

/** «Гроші» нового лота, вкладу чи поповнення: нові або готівка резерву. З нею
 *  зняття з резерву сервер пише сам, разом із купівлею, і веде за нею далі.
 *
 *  На правці поля немає: звідки гроші, кажуть раз, а передумати можна, видаливши
 *  зняття в журналі резерву. */
export const reserveCashField = () => selectOf("from_reserve", "Гроші", [["", "нові"]]);

/** Місця з готівкою у валюті запису; вибирати нема з чого — поля не видно.
 *
 *  at(form) каже, куди йде запис: cur — валюта (порожньо, коли ще не відома),
 *  bank — установа, to — "reserve", id цілі або порожньо, коли це портфель,
 *  date — дата запису, rated — папір у валюті, а платять гривнею за курсом брокера,
 *  until — коли гаситься вклад.
 *
 *  Вклад резерву, про який згадали вже після погашення, забирав гроші звідси й сюди
 *  ж повернув. Готівки тут зараз може не бути зовсім, але місце у виборі мусить
 *  стояти: інакше давні гроші резерву записались би новими. Сервер такий запис
 *  приймає (spendReserve), бо рахує обидва боки разом.
 *
 *  Погашене, що лежить у цій установі, запис резерву чи цілі бере першим і без
 *  вибору (engine/earmark_pool.go). Назвати його «нові» означало б сховати, що
 *  резерв від такого запису не побільшає.
 *
 *  Форма, відкрита вже з такого місця (задача «перевклади»), — про ті самі гроші, і
 *  коли змінити саму установу, теж: резерв подвоювався мовчки, бо поле ставало на
 *  «нові». Тепер воно саме стає на те місце, доки людина не вибрала інакше. */
export function wireReserveCash(ctx, form, at) {
  const sel = form && form.elements.from_reserve;
  if (!sel) return;
  const hint = document.createElement("div");
  hint.className = "note mt-sm";
  form.after(hint);
  // Вибір людини. Місце, що зникло разом із валютою чи через курс, повернеться —
  // і вибір разом із ним.
  let picked = null;
  let opened = null; // установа, з грошима якої форму відкрили
  const sync = (e) => {
    if (e && e.target === sel) picked = sel.value;
    const { cur, bank, to, date, rated, until } = at(form);
    const { reserve = {}, goals = [] } = ctx.summary || {};
    const cash = (reserve.holdings || []).filter((h) => h.amount > 0);
    const spots = rated ? [] : cash.filter((h) => h.currency === cur);
    const { repaid = [] } = (to === "reserve" ? reserve : goals.find((g) => String(g.id) === to)) || {};
    // Запис ляже установі, яку знайде сервер, а «ПРУТ» і «прут» із давньої бази — різні.
    const names = [...(ctx.brokers || [])].sort((a, b) => a.id - b.id).map((b) => b.name);
    const where = findRef(names, bank) || bank;
    const here = repaid.find((r) => r.currency === cur && (r.bank || "") === where);
    // Скільки з цього лежало на дату запису, сервер не каже, тож і суми немає.
    const early = here && date && date < here.since;
    if (!e && here && to === "reserve") opened = where;
    const back = to === "reserve" && where && until && until < today() && !spots.some((h) => h.bank === where && !h.place);
    if (back) spots.push({ bank: where, back });
    sel.innerHTML = [["", early ? "нові, крім погашеного, що вже лежало тут того дня"
      : here ? `спершу ${fmtCur(here.amount, cur)} погашеного тут, решта нові` : "нові"],
      ...spots.map((h) => [JSON.stringify({ bank: h.bank, place: h.place }),
        `з резерву: ${spotName(h)} · ${h.back ? "вклад їх уже повернув" : fmtCur(h.amount, cur)}`])]
      .map(([v, t]) => `<option value="${esc(v)}">${esc(t)}</option>`).join("");
    // Перед місцями в списку стоїть «нові», тож місце — на одиницю далі.
    const from = to === "reserve" && opened !== null && opened !== where
      && spots.findIndex((h) => (h.bank || "") === opened && !h.place) + 1;
    if (picked === null && from) sel.selectedIndex = from;
    else sel.value = picked || "";
    if (sel.selectedIndex < 0) sel.value = "";
    sel.parentElement.hidden = !spots.length && !here;
    const say = [];
    if (early && !sel.value) {
      say.push(`Усе погашене лежить тут лише з ${dayMonth(here.since)}, а запис датовано раніше: пізніших грошей він не візьме.`);
    }
    if (rated && here && !early) {
      // Валюта резерву піде в папір, хоч насправді лежить далі, тож її вертають.
      say.push(`Тут лежить ${fmtCur(here.amount, cur)} погашеного: запис візьме їх першими, хоч платиш гривнею. `
        + "Тож потім поповни резерв у цій установі на стільки, скільки запис узяв, а гривню, якщо вона з резерву, зніми окремим рухом.");
    } else if (rated && cash.length) {
      say.push("Платиш гривнею за курсом брокера: якщо це гроші резерву, зніми їх окремим рухом у журналі резерву.");
    } else if (back && !sel.value) {
      say.push("Вклад уже погашено. Якщо відкривав його за гроші резерву, вибери їх у полі «Гроші», інакше вони порахуються новими.");
    } else if (here && !early && !sel.value) {
      say.push(`Тут лежить ${fmtCur(here.amount, cur)} погашеного: запис візьме їх першими. Якщо гроші справді нові, `
        + (to === "reserve" ? "спершу поповни резерв у цій установі, а потім вибери «з резерву»."
          : "а погашене лишається лежати, додай потім до цілі в цій установі стільки, скільки запис узяв."));
    }
    hint.textContent = say.join(" ");
    hint.hidden = !say.length;
  };
  form.addEventListener("input", sync);
  sync();
}

export const reserveCashBody = (f) => (f.from_reserve && f.from_reserve.value
  ? JSON.parse(f.from_reserve.value) : undefined);

/** Чим закінчується питання перед видаленням запису, купленого за резерв. */
export const reserveCashGone = (...rows) => (rows.some((r) => r.from_reserve)
  ? " Зняття з резерву зникне теж: гроші повернуться в нього." : "");

/** Поля руху резерву — один список і для запису, і для правки. at — місце
 *  (state.ReserveHolding), на яке новий рух стає одразу.
 *
 *  Правки резерву доти не було, хоча PUT /api/reserve/{id} існував. */
export const reserveFields = (ctx, row = null, at = null) => [
  moneyField("amount", "Сума (+ відклав / − узяв)", {
    ph: "5000.00", required: true, value: row ? row.amount.amount : "",
  }),
  refSelect(ctx, { name: "currency", ref: "currency", value: row ? row.amount.currency : at ? at.currency : "UAH" }),
  ...placeFields(ctx, row || at),
  dateField("date", "Дата", row ? { value: row.date } : {}),
  noteField("note", "Нотатка", row ? { value: row.note || "" } : {}),
  ...reserveLoanFields(ctx, row),
];

/** Поля позики в самого себе (0057).
 *
 *  ТИПОВО УВІМКНЕНО на новому русі, і це не самовпевненість форми, а
 *  прямо названий намір власника: «якщо я беру щось із резерву, то хочу
 *  повертати цю суму з відсотком». Виняток тут — витрата подушки за
 *  призначенням, і зняти галочку дешевше, ніж щоразу її ставити.
 *
 *  Порожня ставка бере reserve_loan_rate_pct, а явний 0 лишається нулем
 *  («поверну ту саму суму» — теж обіцянка). Різницю тримає бекенд, тут вона
 *  лише не затирається значенням. Без налаштування порожнє поле — це 0, і
 *  підказка каже саме так: число-приклад тут читалось би як типова ставка.
 *
 *  На ПРАВЦІ полів немає: умови позики міняє власний ресурс
 *  /api/reserve/loans, і другий шлях до них розійшовся б із першим —
 *  форма руху не знає ні id позики, ні того, чи вона взагалі є. */
function reserveLoanFields(ctx, row) {
  if (row) return [];
  const rate = ((ctx.summary || {}).settings || {}).reserve_loan_rate_pct;
  return [
    checkField("loan", "Зняття — це позика: поверну з відсотком", { checked: true }),
    pctField("loan_rate_pct", "Ставка позики, % річних", {
      ph: rate != null ? String(rate) : "0 — без відсотка",
    }),
    // Порожньо, а не «сьогодні»: позика, яку треба повернути в день
    // зняття, — не позика, а помилка в типовому значенні.
    dateField("loan_due", "Повернути до", { value: "" }),
  ];
}

/** Правка позики: ставка, строк і нотатка — усе, що в неї можна змінити.
 *
 *  Суми й дати тут немає, і це не пропуск: вони належать РУХУ, з якого
 *  позика виросла, і правляться в журналі рухів. Позика лише каже, під
 *  який відсоток і до коли цей рух треба повернути (reserveLoanReq).
 *
 *  Видалення знімає статус позики, а не рух: «це була витрата за
 *  призначенням» — законне виправлення, і журнал подушки від нього не
 *  страждає (handleDeleteReserveLoan). */
export const reserveLoanEditFields = (ctx, row) => [
  pctField("rate_pct", "Ставка позики, % річних", { value: String(row.rate_pct ?? "") }),
  dateField("due_date", "Повернути до", { value: row.due_date || "" }),
  noteField("note", "Нотатка", { value: row.note || "" }),
];

export const reserveLoanBody = (f) => ({
  rate_pct: f.rate_pct.value.trim(),
  due_date: f.due_date.value,
  note: f.note.value.trim(),
});

// row — рух на правці. Позику, яку гасить поповнення (repays_loan_id),
// форма не показує, а PUT замінює рух цілком: без неї виправлена сума
// відв'язувала б повернення від позики, і та знову «висіла» б.
export const reserveBody = (f, row = null) => {
  const body = {
    amount: f.amount.value.trim(),
    currency: refValue(f, "currency"),
    bank: refValue(f, "bank"),
    place: f.place.value.trim(),
    date: f.date.value,
    note: f.note.value.trim(),
    loan_id: row ? row.repays_loan_id || 0 : 0,
  };
  // Позика — лише на ЗНЯТТІ, і знак дивиться бекенд: на поповненні прапорець
  // для нього нічого не означає. Перевіряти знак тут означало б розбирати
  // суму вдруге, іншими правилами: «-5000,50» для Number() — не число, і
  // зняття записувалось без позики, нікому про це не кажучи.
  if (f.loan && f.loan.checked) {
    body.loan = true;
    body.loan_rate_pct = f.loan_rate_pct.value.trim();
    body.loan_due = f.loan_due.value;
  }
  return body;
};

export function reserveJournalHTML(ops) {
  const list = (ops || []).slice()
    .sort((a, b) => (a.date < b.date ? 1 : a.date > b.date ? -1 : b.id - a.id));
  return `<div class="card"><h2>Рухи резерву</h2>
    ${opsGrid({
    cols: [
      { key: "date", label: "Дата", cell: (o) => esc(o.date) },
      { key: "kind", label: "Рух",
        cell: (o) => (Number(o.amount.amount) >= 0
          ? (o.repays_loan_id ? "Повернув" : "Відклав")
          : (o.loan_id ? `Позичив (${pct(o.loan_rate_pct || 0)})` : "Узяв")) },
      { key: "amount", label: "Сума", num: true, cell: (o) => fmtMoney(o.amount) },
      { key: "place", label: "Місце", cell: (o) => placeCell(o)
        + (o.spent_on || o.note ? ` <span class="muted">${esc(o.spent_on || o.note)}</span>` : "") },
      // Зняття на купівлю правиться разом із нею, тож ✎ у нього немає.
      { ...actionsCol("reserve"), cell: (o) => rowActions("reserve", o.id,
        { edit: !o.spent_on, label: `рух резерву від ${dayMonth(o.date)}, ${fmtMoney(o.amount)}` }) },
    ],
    rows: list,
    caption: "Рухи резерву: дата, напрям, сума, місце",
    empty: "Рухів резерву ще немає — перший запис заведе резерв і покаже, на скільки місяців його вистачає.",
  })}
  </div>`;
}

export const reserveDeleteQuestion = (o, question) => (o.spent_on
  ? `Видалити зняття ${o.spent_on}? Сам запис лишиться, але вже як за нові гроші. Якщо він у резерві чи цілі,`
    + " то спершу візьме гроші погашеного вкладу в цій самій установі."
  : question);

/** Папери резерву (0078): що лежить у брокера й за скільки він їх викупить.
 *  Дій тут немає: лот правиться й продається на сторінці свого паперу, і
 *  другий вхід у ту саму правку розійшовся б із першим. */
export function reserveBondsHTML(rows) {
  if (!rows.length) return "";
  return `<div class="card"><h2>Папери резерву</h2>
    ${opsGrid({
    cols: [
      { key: "isin", label: "Папір", cell: (b) =>
        `<a class="lnk" href="#/portfolio/${seg("bond:" + b.isin)}/have">${esc(b.isin)}</a>
        <div class="sub-xs">${esc(b.channel || "")}${b.since ? " · з " + dayMonth(b.since) : ""}</div>` },
      { key: "qty", label: "Шт", num: true, cell: (b) => String(b.qty) },
      { key: "bought", label: "Куплено по", num: true, cls: "nowrap", prio: 3, cell: (b) => fmtMoney(b.bought_per_bond) },
      { key: "price", label: "Викуп сьогодні", num: true, cls: "nowrap", cell: (b) => fmtMoney(b.price_per_bond)
        + `<div class="sub-xs">${b.quoted_on ? "від " + dayMonth(b.quoted_on) : "від купівлі"}</div>` },
      { key: "worth", label: "Разом", num: true, cls: "nowrap", cell: (b) => fmtMoney(b.worth) },
      { key: "maturity", label: "Погашення", prio: 3, cls: "nowrap", cell: (b) => esc(b.maturity || "") },
    ],
    rows,
    caption: "Папери резерву: папір і брокер, кількість, ціна викупу, сума, погашення",
  })}
  </div>`;
}

/** Поля й тіло відмітки «без спреду» (0079): умову дає брокер, тож це пара. */
export const offerFields = (ctx, row = null) => [
  refSelect(ctx, { name: "broker", ref: "broker", value: row ? row.broker : "", required: true }),
  refSuggest({ name: "isin", ref: "bond", value: row ? row.isin : "", required: true }),
];
export const offerBody = (f) => ({ broker: refValue(f, "broker"), isin: f.isin.value.trim() });

/** Що можна купити в резерв: папери, які брокер продає без спреду. */
export function reserveOffersHTML(ctx, rows) {
  return `<div class="card"><h2>Папери без спреду</h2>
    <div class="note">Брокер викуповує їх за тією ж ціною, що й продає, — такі годяться в резерв.
      Відмічаєш сам: у джерелі цін цієї умови немає. Скільки штук і чи будь-якого дня візьмуть назад, звір у брокера.</div>
    ${rows.length ? opsGrid({
    cols: [
      { key: "isin", label: "Папір", cell: (o) => esc(o.isin) + `<div class="sub-xs">${esc(o.broker)}</div>` },
      { key: "price", label: "Ціна", num: true, cls: "nowrap", cell: (o) => (o.price
        ? fmtMoney(o.price) + `<div class="sub-xs">від ${dayMonth(o.price_on)}</div>` : "—") },
      { key: "ytm", label: "Дохідність", num: true, cell: (o) => (o.ytm_pct ? pct(o.ytm_pct) : "—") },
      { key: "maturity", label: "Погашення", prio: 3, cls: "nowrap", cell: (o) => esc(o.maturity || "") },
      { key: "buy", label: "", cell: (o) =>
        `<button type="button" class="sm" data-offer-buy="${esc(o.id)}" aria-label="Купити ${esc(o.isin)}">Купити</button>` },
      actionsCol("reserve-offers", { label: (o) => o.isin + " у " + o.broker }),
    ],
    rows,
    caption: "Папери без спреду: папір і брокер, ціна, дохідність, погашення",
  }) : ""}
    ${formHTML({ id: "offerForm", fields: offerFields(ctx), submit: "Відмітити" })}
  </div>`;
}

/** «Купити» переносить папір у форму купівлі нижче — лишається кількість. */
export function wireReserveOffers(ctx, main, rows) {
  wireCrud(ctx, main, {
    resource: "reserve-offers", path: (id) => "reserve/offers/" + id, createPath: "reserve/offers",
    form: "#offerForm", title: "Папір без спреду", rows, fields: offerFields, body: offerBody,
    confirm: (o) => `Зняти відмітку «без спреду» з ${o.isin} у ${o.broker}? Куплені папери лишаться як є.`,
    yes: "Зняти",
    msg: { add: "Папір відмічено", edit: "Відмітку виправлено", del: "Відмітку знято" },
  });
  main.querySelectorAll("[data-offer-buy]").forEach((btn) => btn.addEventListener("click", () => {
    const o = rows.find((r) => String(r.id) === btn.dataset.offerBuy);
    const f = main.querySelector("#lotForm");
    f.channel.value = o.broker;
    f.price_per_bond.value = o.price ? o.price.amount : "";
    f.isin.value = o.isin;
    f.isin.dispatchEvent(new Event("change"));
    f.qty.focus();
  }));
}

/** Форма руху резерву. */
export function reserveFormHTML(ctx, at = null) {
  return `<div class="card"><h2 class="h-row">Рух резерву ${infoBtn("reserve")}</h2>
    ${at ? `<div class="note">Зараз тут <b>${fmtCur(at.amount, at.currency)}</b></div>` : ""}
    ${formHTML({ id: "resForm", fields: reserveFields(ctx, null, at), submit: "Записати", cls: "mb" })}
    <div class="note">Зняття-позика піднімає ціль резерву на відсоток, доки її не
      повернуто. Поповнення гасить найстарішу відкриту позику саме собою — окремо
      його відмічати не треба, і ноги «Маршруту грошей» так само її гасять.</div>
  </div>`;
}

// ---------- ВАЛЮТНЕ ВІКНО ----------

/** Де стоїть сьогоднішній курс серед власної історії — три вікна на валюту.
 *
 *  Стоїть на «Портфель → Валютний шок»: питання «купувати валюту зараз чи
 *  почекати» — той самий курс, що й «що зробив би з портфелем рух, який уже
 *  був». Доти картка жила біля форми конвертації в «Грошах»; конвертацій
 *  більше немає, а питання лишилось.
 *
 *  ПОРАДИ ТУТ НЕМАЄ Й НЕ БУДЕ. Ані підсвітки «дорого», ані порога, за яким
 *  щось червоніє: гривня падає стрибками, і найвищий за десять років курс
 *  був найвищим рівно до наступного тижня. Довгий аргумент — у шапці
 *  internal/domain/fxwindow.go; тут він повторений коротко, бо саме на
 *  екрані спокуса дописати колір найбільша.
 *
 *  Жодної арифметики (CLAUDE.md §5): перцентиль, медіану й різницю до неї
 *  рахує buildFXWindow, картка їх лише малює. */
export function fxWindowHTML(ctx) {
  const rows = (ctx.summary || {}).fx_window || [];
  if (!rows.length) return "";
  const byCur = new Map();
  for (const r of rows) {
    if (!byCur.has(r.currency)) byCur.set(r.currency, []);
    byCur.get(r.currency).push(r);
  }
  const blocks = [...byCur.entries()].map(([c, list]) => {
    const sym = curSym(c);
    return `<div class="mb-lg">
      <div class="mb-xs"><b>${esc(c)}</b> · зараз ${fmtRate(list[0].now_rate)} ₴</div>
      ${opsGrid({
    cols: [
      { key: "years", label: "Вікно",
        cell: (r) => `${r.years} ${plural(r.years, "рік", "роки", "років")}` },
      { key: "pct", label: "Перцентиль", num: true,
        cell: (r) => pct(r.percentile, 0) },
      { key: "median", label: "Медіана", num: true,
        cell: (r) => fmtRate(r.median_rate) },
      { key: "range", label: "Розмах", num: true,
        cell: (r) => `${fmtRate(r.min_rate)} – ${fmtRate(r.max_rate)}` },
      { key: "vs", label: "Дефіцит дає", num: true, cls: "muted",
        cell: (r) => (r.vs_median_native
          ? `${r.vs_median_native > 0 ? "+" : "−"}${fmtCur(Math.abs(r.vs_median_native), sym)}`
          : "—") },
      { key: "points", label: "Точок", num: true, cls: "muted", prio: 2,
        cell: (r) => String(r.points) },
    ],
    rows: list,
    caption: `Курс ${c}: вікно, перцентиль, медіана, розмах, різниця до медіани, точок історії`,
  })}
    </div>`;
  }).join("");
  return `<div class="card"><h2 class="card-head">
    <span>Курс серед історії ${infoBtn("fxwindow")}</span></h2>
    ${blocks}</div>`;
}

// Курс має чотири знаки за визначенням НБУ, і жоден із наявних
// форматувальників його не показує: uah2/cur2 округлюють до копійки, а
// різниця в третьому знаку — це вже сотні гривень на конвертації.
const fmtRate = (v) => (Number(v) || 0).toLocaleString("uk",
  { minimumFractionDigits: 4, maximumFractionDigits: 4 });

// Імпорт виписки Inzhur. Два кроки навмисно: спершу показати, що буде
// зроблено, і лише потім писати. Ціна помилки тут — подвоєний баланс,
// а він знаходиться не одразу.
//
// Вибору «звідки виписка» більше немає: профілі інших виписок (і разом
// із ними виписка картки для боргів) прибрані в ревізії 2026-10-03 — за
// весь час не завели жодного.
export function importHTML() {
  return `<div class="card"><h2 class="card-head">
    <span>Імпорт виписки Inzhur ${infoBtn("import")}</span></h2>
    <div class="muted fine mb-sm">Спершу перегляд — нічого не записується.</div>
    <div class="row-h">
      <input type="file" id="impFile" accept=".xlsx" aria-label="Файл виписки">
      <button id="impPreview">Переглянути</button>
    </div>
    <div class="muted fine mt-sm row-h">
      Враховувати зміни від <input type="date" id="impSince" class="w-md" aria-label="Враховувати зміни від">
      <span>рухається сама після кожного імпорту</span>
    </div>
    <div id="impOut" class="mt"></div></div>`;
}

// Результат справжнього імпорту — до наступного малювання панелі.
//
// Після запису сторінка перемальовується (ctx.reload: змінились лоти,
// фонди, зведення), і разом із нею зникав блок «Записано N» — лишався
// тільки тост, який гасне за кілька секунд. Тепер відповідь переживає
// перемальовку рівно один раз: wireImport показує її й забуває.
let lastImport = null;

const KIND = { fund_buy: "купівля", fund_sell: "продаж", dividend: "дивіденд",
  deposit: "поповнення", withdrawal: "виведення", bond_buy: "купівля ОВДП", coupon: "купон ОВДП" };

export function wireImport(ctx, main) {
  const file = main.querySelector("#impFile");
  const out = main.querySelector("#impOut");
  if (!file || !out) return;

  // Водяний знак: показуємо поточний і даємо посунути руками — інакше
  // «перезавантажити позаминулий місяць» стало б неможливим узагалі.
  const since = main.querySelector("#impSince");
  if (since) {
    ctx.api("GET", "import/since")
      .then((s) => { since.value = (s && s.since) || ""; })
      .catch(() => {});
    since.addEventListener("change", async () => {
      try { await ctx.api("PUT", "import/since", { since: since.value }); ctx.toast("Дату змінено"); }
      catch (err) { ctx.toast(String(err.message || err), false); }
    });
  }

  const send = async (dry) => {
    if (!file.files || !file.files[0]) { ctx.toast("Обери файл", false); return null; }
    const fd = new FormData();
    fd.append("file", file.files[0]);
    const resp = await ctx.store.raw("import" + (dry ? "?dry=1" : ""), { method: "POST", body: fd });
    if (!resp.ok) {
      // Повз transport.js: файл іде як FormData. Правило те саме — відмова
      // каже причину, а код потрібен лише там, де зламався сервер.
      const why = (await resp.json().catch(() => ({}))).error;
      throw new Error(why && resp.status < 500 ? why : `${resp.status}: ${why || "файл не прийнято"}`);
    }
    // Справжній імпорт міняє геть усе — лоти, рухи, фонди, зведення.
    // Перегляд (dry) не міняє нічого, тож і кеш чіпати нема за що.
    if (!dry) ctx.store.invalidate();
    return resp.json();
  };

  const render = (res, dry) => {
    const rows = (res.rows || []).map((r) => {
      const tag = r.conflict
        ? `<div class="t-danger fine-xs">⚠ ${esc(r.conflict)}</div>`
        : "";
      return `<div class="mb-sm">
        <div class="kv">
          <span>${dayMonth(r.date)} · ${KIND[r.kind] || r.kind}${
            r.fund ? ` <span class="muted">${esc(r.fund)}</span>` : ""}${
            r.qty ? ` <span class="muted">${r.qty} ${r.kind === "bond_buy" ? "шт." : "серт."}</span>` : ""}</span>
          <span><b>${fmtMoney(r.amount)}</b>${r.tax ? ` <span class="muted fine-xs">податок ${fmtMoney(r.tax)}</span>` : ""}${r.exists ? ` <span class="muted fine-xs">вже є</span>` : ""}</span>
        </div>${tag}</div>`;
    }).join("");
    const skipped = (res.skipped || []).map((s) =>
      `<div class="sub-xs">${dayMonth(s.Date || s.date)} · ${esc(s.Op || s.op)} — ${esc(s.Reason || s.reason)}</div>`).join("");
    const conflicts = (res.rows || []).filter((r) => r.conflict).length;
    if (!dry && res.since && since) since.value = res.since;
    // Відсіяне, яке вже записане, — норма: повну історію виписка приносить
    // щоразу. Бурштин — лише коли за датою лишилось те, чого в базі немає.
    const older = `${res.before} ${plural(res.before, "рядок", "рядки", "рядків")}`;
    out.innerHTML = `
      <div class="mb-sm">Операцій: ${(res.rows || []).length} · нових: <b>${res.new}</b>${
        conflicts ? ` · <span class="t-danger">перевір: ${conflicts}</span>` : ""}</div>
      ${res.before ? (res.before_new
    ? `<div class="sub-xs t-warn mb-sm">Старіше за дату не розглядалось: ${older} за ${
      dayMonth(res.before_from)} → ${dayMonth(res.before_to)}, у базі немає ${res.before_new}.
        Щоб додати їх, постав дату раніше.</div>`
    : `<div class="sub-xs mb-sm">Старіше за дату не розглядалось: ${older}, усе вже в базі.</div>`) : ""}
      ${(res.new_funds || []).map((f) =>
    `<div class="sub-xs t-warn mb-sm">Фонду «${esc(f)}» у довіднику ${dry ? "немає — буде створено" : "не було — створено"}</div>`).join("")}
      ${rows}
      ${skipped ? `<div class="rule-top tight">
        <div class="muted fine mb-xs">пропущено:</div>${skipped}</div>` : ""}
      ${dry && res.new > 0 ? `<button id="impGo" class="mt">Імпортувати ${res.new}</button>` : ""}
      ${!dry ? `<div class="mt-sm t-ok">Записано ${res.imported}</div>` : ""}`;
    const go = out.querySelector("#impGo");
    if (go) {
      go.addEventListener("click", async () => {
        go.disabled = true;
        try {
          lastImport = await send(false);
          ctx.toast("Імпортовано");
          await ctx.reload();
        } catch (err) { ctx.toast(String(err.message || err), false); go.disabled = false; }
      });
    }
  };

  if (lastImport) {
    render(lastImport, false);
    lastImport = null;
  }

  // Кнопка — змінною, а не з події: після await e.target показує вже на сам
  // застосунок (shadow DOM), і вимкнена кнопка такою й лишалась — другий
  // перегляд, після зсуву дати чи нового файла, не починався.
  const preview = main.querySelector("#impPreview");
  preview?.addEventListener("click", async () => {
    preview.disabled = true;
    try { const res = await send(true); if (res) render(res, true); }
    catch (err) { ctx.toast(String(err.message || err), false); }
    finally { preview.disabled = false; }
  });
}

// Рух грошей за період — що зайшло в інструменти й що з них вийшло.
//
// Питання «по операціях не видно, як і куди я перевклав» — це запит на
// звіт про рух, а не на прив'язку купона до покупки. Рахунків застосунок
// не веде (ревізія 2026-10-03), тож тотожність тепер на межі інструмента:
// куплено − виплати − переведене в резерв = внесено в інструменти; плюс
// подушка й цілі — своїх разом. Те саме означення, що в плитки «Цей місяць».
//
// Таблиця — виписка (.ledger): дві колонки, підпис і сума; на всю ширину
// main сума відʼїжджала б від статті на пів монітора.
//
// Кожної покупки окремо тут немає: сервер шле самі підсумки, а записи по одному
// показує «Журнал».
export function flowHTML(f) {
  if (!f) return "";
  // Рядки виписки — дані, а не розмітка: підпис і число з тим знаком, з яким
  // воно входить у підсумок. Знак друкується З ЧИСЛА, а не літералом біля
  // модуля: місяць, у якому продано більше, ніж куплено, інакше показує
  // «Куплено» додатним, і виписка не сходиться.
  const signed = (v, plus = "") => (v < 0 ? "−" : v > 0 ? plus : "") + fmtUAH(Math.abs(v || 0));
  const lines = [
    { label: "Куплено (мінус продажі)", uah: signed(f.purchased_uah) },
    { label: "− отримано виплат", uah: signed(-f.income_uah) },
    f.principal_uah ? { label: "− повернуто тіла", uah: signed(-f.principal_uah) } : null,
    f.moved_uah ? { label: "− переведено в резерв", uah: signed(-f.moved_uah) } : null,
    { label: "= внесено в інструменти", uah: signed(f.contributed_uah) },
    f.outside_uah ? { label: "± у резерв і цілі", uah: signed(f.outside_uah, "+") } : null,
  ].filter(Boolean);
  return `<div class="card">
    <h2 class="h-row">Рух грошей ${infoBtn("cashflow")}</h2>
    <div class="note">${esc(f.from)} → ${esc(f.to)}</div>
    ${opsGrid({
    head: false,
    cls: "ledger",
    cols: [
      { key: "label", label: "Стаття", cell: (r) => r.label },
      { key: "uah", label: "Сума", num: true, cell: (r) => r.uah },
    ],
    rows: lines,
    caption: `Рух грошей ${esc(f.from)} — ${esc(f.to)}: стаття й сума`,
    foot: [{ cell: "= своїх разом" }, { cell: signed(f.own_uah), num: true }],
  })}
  </div>`;
}

// Скільки з доходу року забрала держава — грошима, а не ставкою.
//
// Асиметрія між інструментами вже зашита в реальну дохідність, але
// відсотком її не відчуваєш. Вклад під 16% і папір під 16% — це різні
// гроші, і рядок «податок з'їв стільки-то» каже це пряміше.
//
// КАРТКА «РОКУ», А НЕ СТОРІНКА (Р9, 2026-12-29). Власна сторінка «Податки»
// була одним згорнутим рядком на весь екран зі своїм вибором року, а «Рік»
// поруч малював ту саму таблицю вдруге й без «Разом». Тепер таблиця одна, і
// рік у неї той, що вибраний угорі: розійтись їм нема на чому.

// gapsHTML — місяці, за які виплата фонду мала бути, а запису немає.
//
// Це НЕ оцінка доходу й не рядок таблиці: сума наверху лишається тим, що
// справді заведено. Це зізнання картки в межах власного знання — купони
// приходять із довідника НБУ самі, а дивіденди лише з виписки, тож
// мовчання тут читалось би як «доходу не було».
function gapsHTML(gaps) {
  if (!(gaps || []).length) return "";
  return `<div class="sub-xs t-warn">Дивіденд мав бути, а запису немає: ${
    gaps.map((g) => `${esc(g.fund)} — ${g.months.map((m) => monthYear(m + "-01")).join(", ")}`).join("; ")
  }. Завантаж виписку за ці місяці, інакше дохід тут занижений.</div>`;
}

export function taxHTML(x) {
  if (!x) return "";
  // Податок — ЗАВЖДИ в гривні, хоч би в чому звітував документ: платиться
  // він у гривні за курсом на дату події, і звіт для декларації бекенд у
  // валюту звітності не перекладає (єдиний такий маршрут). Символ тому не
  // з currency.js, а з власного поля відповіді.
  const tax = (v) => fmtCur(v, x.currency);
  const body = opsGrid({
    cols: [
      { key: "label", label: "Джерело", cell: (l) => esc(l.label) },
      { key: "gross", label: "Нараховано", num: true, cell: (l) => tax(l.gross_uah) },
      { key: "tax", label: "Податок", num: true,
        cell: (l) => (l.tax_uah ? "−" + tax(l.tax_uah) : "—") },
      { key: "net", label: "Чистими", num: true, prio: 3, cell: (l) => tax(l.net_uah) },
      // Ставку показуємо лише на ДОДАТНОМУ нарахованому. Рядок НКД
      // відʼємний, тобто істинний, і без цієї умови в колонці стояло б
      // «0,0%» — ставка на поверненні власних грошей, тобто не мале
      // число, а помилка категорії.
      { key: "rate", label: "Ставка", num: true,
        cell: (l) => (l.gross_uah > 0 ? pct(l.rate_pct) : "—") },
    ],
    rows: x.by_kind || [],
    // Рядок НКД належить купонам НАД ним, а не сусідить із ними. Ключ
    // bond_accrued приходить із бекенда саме для цього.
    rowAttrs: (l) => ({ class: l.kind === "bond_accrued" ? "sub-row" : "" }),
    caption: `Податок за ${x.year}: джерело, нараховано, податок, чистими, ставка`,
    foot: [
      { cell: "Разом" },
      { cell: tax(x.gross_uah), num: true },
      { cell: x.tax_uah ? "−" + tax(x.tax_uah) : "—", num: true },
      { cell: tax(x.net_uah), num: true, prio: 3 },
      { cell: x.gross_uah > 0 ? pct(x.rate_pct) : "—", num: true },
    ],
    // Порожній рік — не привід ховати картку: «за 2023-й податків не було»
    // це відповідь, а зникла картка читається як поломка.
    empty: "За цей рік оподатковуваного доходу не було.",
  });
  return `<div class="card">
    <h2 class="card-head" id="tax"><span>Податок за рік ${infoBtn("tax")}</span>
      <button class="sm" data-tax-csv="${x.year}">Завантажити CSV</button></h2>
    <div class="note">Купони ОВДП податком не обкладаються. У фондів стоїть те, що справді
      утримали, у вкладів — ставка самого вкладу.</div>
    ${body}
    ${gapsHTML(x.fund_gaps)}
    <div class="sub-xs">Валютні суми: ${esc(x.fx_basis)}${
  x.fx_max_lag_days > 1 ? `; найбільше відставання ${x.fx_max_lag_days} ${
    plural(x.fx_max_lag_days, "день", "дні", "днів")}` : ""}.${x.note ? ` ${esc(x.note)}.` : ""}</div>
  </div>`;
}

/** Файл для декларації — за той самий рік, що й таблиця. Тим самим шляхом, що
 *  й бекап у «Налаштуваннях»: сирий запит через транспорт, далі blob у файл. */
export function wireTax(ctx, main) {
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
}
