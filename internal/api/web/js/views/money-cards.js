// Картки «Грошей»: баланси, звірка, резерв, рухи, потік, податок, імпорт.
//
// Бібліотека, а не розділ. Складають її дві сторони, і саме через це вона
// й виділена: журнал живе в «Грошах» і «Активах», а форми — у «Записати»,
// тобто одна й та сама сутність тепер показується у двох різних місцях із
// різних причин. Доти все це лежало в одному файлі поруч зі своїм
// рендером, і кожна картка мовчки вважала, що поверхня в неї одна.
//
// Резерв через це розколотий на три частини (плитки, журнал, форма): він
// єдиний, чиї числа читають в «Активах», а рухи записують у «Записати».
// Розкол зроблено функціями, а не прапорцем-режимом: аргумент «покажи
// мені половину себе» читається гірше, ніж три імені.

import {
  esc, curSym, dayMonth, monthYear, plural, pct, signedUAH,
  uah2 as fmtUAH, cur2 as fmtCur, money as fmtMoney,
} from "../format.js";
import { eq } from "../currency.js";
import { infoBtn } from "../info.js";
import { empty } from "../components.js";
import { opsGrid, rowActions, actionsCol } from "../grid.js";
import {
  money as moneyField, text as textField, date as dateField,
  note as noteField, num as numField, textarea as textareaField,
  pct as pctField, check as checkField,
  selectOf, formHTML,
} from "../fields.js";
import { refSelect, refValue } from "../refs.js";
import { routeFor } from "../routes.js";
import { disclosure } from "../disclosure.js";
import { confirmDialog } from "../forms.js";
import { pref } from "../uistate.js";

// ---------- ГАМАНЕЦЬ ----------

/** Скільки лежить на рахунках, по валютах. «Дохід без діла» тут не
 *  прикраса, а єдине місце, де видно гроші, що надійшли й лежать. */
export function walletHTML(ctx) {
  const s = ctx.summary || {};
  const a = s.accounts || {};
  return `<div class="card">
    <h2>Рахунок (гаманець)</h2>
    <div class="tiles flush">
      <div class="tile"><div class="lbl">UAH</div><div class="val">${fmtCur(a.UAH || 0, "UAH")}</div></div>
      <div class="tile"><div class="lbl">USD</div><div class="val">${fmtCur(a.USD || 0, "USD")}</div></div>
      <div class="tile"><div class="lbl">EUR</div><div class="val">${fmtCur(a.EUR || 0, "EUR")}</div></div>
      <div class="tile"><div class="lbl">Разом (${eq()})</div><div class="val">${fmtUAH(s.account_uah || 0)}</div></div>
      <div class="tile"><div class="lbl">Дохід без діла ${infoBtn("idle")}</div>
        <div class="val">${fmtUAH(s.uninvested_uah || 0)}</div>
        <div class="sub">надійшло й ще не вкладено</div></div>
    </div>
  </div>`;
}

/** Історія рухів: поповнення, зняття, конвертації одним списком за датою.
 *  Купівлі паперів і купони сюди не пишуться — вони рухають рахунок самі. */
export function movesHTML(deposits, conversions) {
  const moves = [
    ...deposits.map((d) => ({ date: d.date, id: d.id, kind: "dep", amount: d.amount, note: d.note })),
    ...conversions.map((c) => ({ date: c.date, id: c.id, kind: "conv", from: c.from, to: c.to, note: c.note })),
  ].sort((x, y) => (x.date < y.date ? 1 : x.date > y.date ? -1 : y.id - x.id));

  // Два ресурси в одному гріді, і саме тому колонка дій описана тут, а не
  // взята готовою з actionsCol(): кнопка мусить назвати СВІЙ ресурс, бо
  // рядок поповнення й рядок конвертації видаляються різними шляхами.
  // Об'єднані вони не для краси — питання «що відбувалось з грошима» не
  // розрізняє, чим саме рух був записаний.
  const cols = [
    { key: "date", label: "Дата", cell: (m) => esc(m.date) },
    { key: "kind", label: "Тип", cell: (m) => (m.kind === "conv" ? "Конвертація"
      : Number(m.amount.amount) >= 0 ? "Поповнення" : "Зняття") },
    { key: "amount", label: "Сума", num: true, cell: (m) => (m.kind === "conv"
      ? `${fmtMoney(m.from)} → ${fmtMoney(m.to)}` : fmtMoney(m.amount)) },
    { key: "note", label: "Нотатка", cell: (m) => {
      if (m.kind !== "conv") return esc(m.note || "");
      // Курс не зберігається — він рахується із сум, тобто з того, що
      // реально сталося в банку. Показуємо його поруч із нотаткою, бо саме
      // за ним конвертацію впізнають, а не за нотаткою.
      const rate = Number(m.from.amount) / Number(m.to.amount);
      return esc(m.note || "") + (isFinite(rate) ? ` (${rate.toFixed(4)})` : "");
    } },
    { key: "acts", label: "", cls: "row-actions nowrap",
      cell: (m) => rowActions(m.kind === "dep" ? "deposits" : "conversions", m.id, {
        label: (m.kind === "conv" ? "конвертацію" : "рух") + " від " + m.date,
      }) },
  ];

  return `<div class="card">
    <h2>Історія рухів</h2>
    ${opsGrid({
    cols, rows: moves,
    caption: "Історія рухів: дата, тип, сума, нотатка",
    empty: "",
  }) || empty(
    "Рухів ще немає",
    "Сюди лягають поповнення, зняття й конвертації. Купівлі паперів і купони рухають рахунок самі.",
    { href: routeFor("deposit"), label: "Додати рух" })}
  </div>`;
}

// ---------- РЕЗЕРВ («МАТРАЦ») ----------
// Окрема сутність, а не рядок у гаманці: на рахунку брокера лежать гроші,
// що ЧЕКАЮТЬ на вкладення, а тут — ті, які вкладати не збираються.
// Змішати їх означало б запропонувати купити папір за аварійні гроші.
// «1.1 місяць» — двічі неправильно: дробові в українській вимагають
// родового («1,1 місяця»), якого в plural() немає, а крапка суперечить
// решті чисел на екрані. Скорочення «міс.» знімає обидва питання.
const monthsNum = (m) => m.toFixed(1).replace(".", ",");

/** Плитки резерву: скільки відкладено, на скільки місяців вистачить, яку
 *  частку капіталу з'їло. Смужка йде до ЦІЛІ, а не до 100% капіталу:
 *  питання «чи вистачить прожити», а не «яку частку портфеля з'їв
 *  матрац» — на друге відповідає окрема плитка поруч. */
export function reserveTilesHTML(ctx) {
  const r = (ctx.summary || {}).reserve;
  if (!r || !r.uah) return "";
  const months = r.months || 0;
  const target = r.target_months || 0;
  const set = (ctx.summary || {}).settings || {};
  const fill = target > 0 ? Math.min(100, (months / target) * 100) : 0;
  const enough = target > 0 && months >= target;
  const places = r.places ? Object.entries(r.places).sort((a, b) => b[1] - a[1]) : [];
  const byCur = r.by_currency ? Object.entries(r.by_currency).sort() : [];
  return `<div class="card">
    <h2 class="h-row">Резерв ${infoBtn("reserve")}</h2>
    <div class="note">Гроші на чорний день. Не інвестиція — але саме тому вони й доступні миттєво, без продажу паперу й розірвання вкладу. У купівельну спроможність не входять.</div>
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
    </div>
    ${target > 0 && !months ? `<div class="note">Ціль резерву задана — ${target} ${
    plural(target, "місяць", "місяці", "місяців")} витрат, — але самі «місячні витрати» порожні,
      тож ні цілі в гривнях, ні розриву тут не буде: ділити нема на що. Це не «цілі немає»:
      число стоїть і чекає на друге. Задай витрати в
      <a class="lnk" href="${routeFor("policy/reserve/main")}">Політиці → Резерв</a> — і смужка
      з розривом стануть на місце самі.</div>` : ""}
    ${expensesFXHTML(set, r)}
    ${target > 0 && months ? `<div class="progress mb-sm">
      <span style="--oi-fill:${fill}%;--oi-c:${enough ? "var(--oi-ok)" : "var(--oi-info)"}"></span></div>
      <div class="note">${enough
    ? `запас зібраний${r.uah > r.target_uah ? ` — з перевищенням на ${fmtUAH(r.uah - r.target_uah)}` : ""}`
    : `до цілі ще ${fmtUAH(r.gap_uah || 0)} · ціль ${fmtUAH(r.target_uah || 0)}`}</div>` : ""}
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
  const base = r.base_target_uah || 0;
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
        { label: "позику від " + l.date })}</span></div>`;
  }).join("");
  return `<div class="note">
    <b${overdue ? ' class="t-danger"' : ""}>Винен подушці ${fmtUAH(owed)}</b> —
    ${loans.length === 1 ? "одна позика" : `${loans.length} ${
    plural(loans.length, "позика", "позики", "позик")}`} в самого себе,
    з них ${fmtUAH(interest)} відсотка. Саме на нього піднята ціль:
    ${fmtUAH(base)} базової + ${fmtUAH(interest)} = ${fmtUAH(r.target_uah || 0)}.
    Тіло ціль не піднімає — подушка вже впала на нього, коли ти його брав,
    і розрив його вже вимагає. Повернеш усе — ціль стане такою, якою була.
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
    ? `<div class="note"><b class="t-danger">Подушка не перекриває борг.</b>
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
    Ціль подушки — ${months} × ${fmtCur(native, sym)} = <b>${fmtCur(native * months, sym)}</b>,
    тобто ${fmtUAH(r.target_uah || 0)} за сьогоднішнім курсом. Гривнева ціль їде за курсом сама:
    девальвація піднімає її, і подушка, яка вчора була зібрана, сьогодні може мати розрив.</div>`;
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

/** Журнал рухів резерву. */
/** Поля руху резерву — один список і для запису, і для правки.
 *
 *  Місце — вільний текст навмисно, і це єдине поле-не-посилання серед усіх
 *  мігрованих форм. Резерв лежить не в установі, а «в готівці», «у сейфі»,
 *  «на картці іншої людини»: заводити для цього довідник означало б вигадати
 *  сутність, якої в житті немає, — так само вирішено й у самій схемі
 *  (міграція 0020 лишає place рядком).
 *
 *  Правки резерву доти не було, хоча PUT /api/reserve/{id} існував. */
export const reserveFields = (ctx, row = null) => [
  moneyField("amount", "Сума (+ відклав / − узяв)", {
    ph: "5000.00", required: true, value: row ? row.amount.amount : "",
  }),
  refSelect(ctx, { name: "currency", ref: "currency", value: row ? row.amount.currency : "UAH" }),
  textField("place", "Місце", {
    ph: "готівка / сейф / картка", value: row ? row.place || "" : "",
  }),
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
 *  Ставка порожня НЕ означає нуль: порожнє поле бере reserve_loan_rate_pct,
 *  а явний 0 лишається нулем («поверну ту саму суму» — теж обіцянка).
 *  Різницю тримає бекенд, тут вона лише не затирається значенням.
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
      ph: rate != null ? String(rate) : "12",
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
    place: f.place.value.trim(),
    date: f.date.value,
    note: f.note.value.trim(),
    loan_id: row ? row.repays_loan_id || 0 : 0,
  };
  // Позика — лише на ЗНЯТТІ. «Позичити, кладучи гроші в подушку» не
  // означає нічого, і бекенд це теж відкидає; тут воно ще й не долітає,
  // щоб форма не обіцяла того, чого не станеться.
  if (f.loan && f.loan.checked && Number(body.amount) < 0) {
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
      { key: "place", label: "Місце", cell: (o) => esc(o.place || "")
        + (o.note ? ` <span class="muted">${esc(o.note)}</span>` : "") },
      actionsCol("reserve", { label: (o) => "рух резерву від " + o.date }),
    ],
    rows: list,
    caption: "Рухи резерву: дата, напрям, сума, місце",
    empty: "Рухів резерву ще немає — перший запис заведе матрац і покаже, на скільки місяців його вистачає.",
  })}
  </div>`;
}

/** Форма руху резерву. */
export function reserveFormHTML(ctx) {
  return `<div class="card"><h2 class="h-row">Рух резерву ${infoBtn("reserve")}</h2>
    ${formHTML({ id: "resForm", fields: reserveFields(ctx), submit: "Записати", cls: "mb" })}
    <div class="note">Переклав із рахунку? Запиши ще й зняття в «Гроші → Баланси й валюта» —
      інакше відкладене виглядатиме як втрата капіталу.</div>
    <div class="note">Зняття-позика піднімає ціль подушки на відсоток, доки її не
      повернуто. Поповнення гасить найстарішу відкриту позику саме собою — окремо
      його відмічати не треба, і ноги «Маршруту грошей» так само її гасять.</div>
  </div>`;
}

// ---------- РАХУНОК ----------
// Баланси по брокерах: гроші в одного не купують папір в іншого, тож
// «вистачає / не вистачає» має сенс лише в розрізі рахунку.
export function brokerBalancesHTML(ctx) {
  const s = ctx.summary || {};
  const brokers = s.brokers || {};
  const names = Object.keys(brokers).sort((a, b) => a.localeCompare(b, "uk"));
  if (!names.length) return "";
  const rmin = s.reinvest_min || {};
  // Простій по парах — готовим зі зведення (idle.by_pair): з якого дня
  // гроші лежать понад квиток і що це коштує на місяць. Рахувати тут вік
  // нема з чого, та й не треба: одне означення живе в бекенді.
  const pairKey = (p) => `${p.broker}|${p.currency}`;
  const idleBy = new Map(((s.idle || {}).by_pair || []).map((p) => [pairKey(p), p]));
  const costBy = new Map(((s.idle_cost || {}).by_pair || []).map((p) => [pairKey(p), p]));
  const rows = names.map((b) => {
    const cur = brokers[b] || {};
    const parts = Object.keys(cur).sort().map((c) => {
      const v = cur[c], min = rmin[c] || 0;
      const enough = min > 0 && v >= min;
      const hint = min > 0
        ? (enough ? `вистачає на ${Math.floor(v / min)}` : `до паперу ще ${fmtCur(min - v, c)}`)
        : "";
      const p = idleBy.get(`${b}|${c}`);
      const pc = costBy.get(`${b}|${c}`);
      const idle = p && p.since
        ? `<div class="sub-xs muted">лежать з ${esc(dayMonth(p.since))}${
          pc && pc.cost_month_uah > 0 ? ` · ≈ ${esc(signedUAH(-pc.cost_month_uah))}/міс за сьогоднішньою порадою` : ""}</div>`
        : "";
      return `<div class="pv-row"><span>${esc(c)} · <b>${fmtCur(v, c)}</b></span>
        <span class="${enough ? "t-ok" : "muted"}">${hint}</span></div>${idle}`;
    }).join("");
    return `<div class="mb-lg"><div class="mb-xs"><b>${esc(b)}</b></div>${parts}</div>`;
  }).join("");
  return `<div class="card"><h2 class="h-row">Рахунки по брокерах ${infoBtn("idle")}</h2>
    <div class="note">Гроші в одного брокера не купують папір в іншого — тому баланси роздільні.
      Де сума вже понад квиток — це простій: видно, відколи лежить і що коштує.</div>
    ${rows}</div>`;
}

// ---------- ВАЛЮТНЕ ВІКНО ----------

/** Де стоїть сьогоднішній курс серед власної історії — три вікна на валюту.
 *
 *  Стоїть біля форми конвертації, і це єдине її призначення: питання
 *  «конвертувати зараз чи почекати» ставлять саме тут, а десять років
 *  курсів НБУ лежали в базі, не відповідаючи на нього жодного разу.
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

// Звірка: рахунок за записами проти того, що показує брокер.
// Коригування — звичайне поповнення з поміткою, а не окрема сутність:
// так розбіжність лишається видимою в історії, а не ховається.
/** Звірка. only — звузити до одного брокера; порожнє означає всі.
 *
 *  Параметр, а не друга функція: таблиця, підпис, проводка й механізм
 *  коригування в них однакові до знака, і друга копія розійшлася б із
 *  першою при найпершій правці колонок. */
export function reconcileHTML(ctx, only = "") {
  const brokers = (ctx.summary || {}).brokers || {};
  const rows = Object.entries(brokers)
    .filter(([b]) => !only || b === only)
    .flatMap(([b, byCur]) => Object.entries(byCur).map(([c, v]) => ({ b, c, v })));
  if (!rows.length) return "";
  return `<div class="card"><h2 class="card-head">
    <span>Звірка рахунку ${infoBtn("reconcile")}</span></h2>
    ${opsGrid({
    cols: [
      { key: "broker", label: "Брокер", cell: (r) => `${esc(r.b)} ${curSym(r.c)}` },
      { key: "book", label: "За записами", num: true,
        cell: (r) => fmtCur(r.v, r.c) },
      { key: "actual", label: "Фактично", num: true,
        cell: (r) => `<input class="recAct num-in" inputmode="decimal"
          aria-label="Фактично на ${esc(r.b)}, ${esc(r.c)}"
          data-expected="${r.v}" placeholder="—">` },
      { key: "diff", label: "Розбіжність", num: true, cls: "recDiff muted", cell: () => "—" },
      { key: "fix", label: "", num: true,
        cell: () => `<button class="recFix" disabled>виправити</button>` },
    ],
    rows,
    caption: "Звірка рахунку: брокер, сума за записами, фактична сума, розбіжність",
    rowAttrs: (r) => ({ "data-rec": `${r.b}|${r.c}` }),
  })}</div>`;
}

export function wireReconcile(ctx, main) {
  main.querySelectorAll("tr[data-rec]").forEach((tr) => {
    const inp = tr.querySelector(".recAct");
    const out = tr.querySelector(".recDiff");
    const btn = tr.querySelector(".recFix");
    const [broker, currency] = tr.dataset.rec.split("|");
    const recalc = () => {
      const raw = inp.value.trim().replace(/\s/g, "").replace(",", ".");
      const actual = Number(raw);
      if (!raw || Number.isNaN(actual)) {
        out.textContent = "—"; out.className = "num recDiff muted"; btn.disabled = true;
        return null;
      }
      const diff = Math.round((actual - Number(inp.dataset.expected)) * 100) / 100;
      out.textContent = diff === 0 ? "сходиться" : (diff > 0 ? "+" : "") + fmtCur(diff, currency);
      // t-ok, а не ok: класу .ok у CSS не існує й ніколи не існувало,
      // тож «сходиться» два роки виходило звичайним текстом — рівно тим
      // самим, що й розбіжність.
      out.className = "num recDiff" + (diff === 0 ? " t-ok" : "");
      btn.disabled = diff === 0;
      return diff;
    };
    inp.addEventListener("input", recalc);
    // Різниця вище — лише підказка під полем. ЗАПИСУЄ поправку сервер:
    // браузер шле факт, а «за записами» бекенд бере з книжкового
    // документа (handleReconcile). Доти тут у базу йшло diff, пораховане
    // від числа зі summary, — і в доларовому вигляді воно було доларами.
    btn.addEventListener("click", async () => {
      if (!recalc()) return;
      btn.disabled = true;
      try {
        const res = await ctx.api("POST", "cash/reconcile", {
          // Сире: кому й пробіли тисяч розуміє сам парсер бекенда.
          broker, currency, actual: inp.value.trim(),
        });
        const d = (res || {}).diff || {};
        ctx.toast(Number(d.amount) === 0 ? "Уже сходиться"
          : `Коригування ${Number(d.amount) > 0 ? "+" : ""}${fmtCur(Number(d.amount), d.currency)} додано`);
        await ctx.reload();
      } catch (err) {
        ctx.toast(String(err.message || err), false);
        btn.disabled = false;
      }
    });
  });
}

// Імпорт виписки. Два кроки навмисно: спершу показати, що буде
// зроблено, і лише потім писати. Ціна помилки тут — подвоєний баланс,
// а він знаходиться не одразу.
export function importHTML(ctx, profiles = []) {
  // Вбудований розбір Inzhur стоїть у списку першим і не є профілем: його
  // не можна ні виправити, ні видалити (аргумент — у internal/imports/
  // profile.go). Показуємо його разом із рештою, бо для людини це просто
  // «звідки виписка», а не два різні механізми.
  const opts = [["inzhur", "Inzhur (.xlsx)"]]
    .concat(profiles.map((p) => [p.name, `${p.name} (.${p.format})`]));
  return `<div class="card"><h2 class="card-head">
    <span>Імпорт виписки ${infoBtn("import")}</span></h2>
    <div class="muted fine mb-sm">Спершу перегляд — нічого не записується.</div>
    <div class="row-h">${selectOf("profile", "Звідки виписка", opts, "inzhur")}</div>
    <div class="row-h">
      <input type="file" id="impFile" accept=".xlsx,.csv" aria-label="Файл виписки">
      <button id="impPreview">Переглянути</button>
    </div>
    <div class="muted fine mt-sm row-h">
      Враховувати зміни від <input type="date" id="impSince" class="w-md" aria-label="Враховувати зміни від">
      <span>рухається сама після кожного імпорту</span>
    </div>
    <div id="impOut" class="mt"></div></div>`;
}

export function wireImport(ctx, main) {
  const file = main.querySelector("#impFile");
  const out = main.querySelector("#impOut");
  if (!file || !out) return;

  // Водяний знак: показуємо поточний і даємо посунути руками — інакше
  // «перезавантажити позаминулий місяць» стало б неможливим узагалі.
  //
  // Знак — СВІЙ у кожного профілю (handlers_import.go, importSinceKey): доти
  // він був один на всі виписки, і картка 25-го ховала рядки брокера,
  // старші за 25-те. Тож поле перечитується, щойно міняють профіль.
  const since = main.querySelector("#impSince");
  const profSel = main.querySelector('[name="profile"]');
  const profOf = () => (profSel || {}).value || "inzhur";
  const sinceURL = () => "import/since?profile=" + encodeURIComponent(profOf());
  if (since) {
    const load = () => ctx.api("GET", sinceURL())
      .then((s) => { since.value = (s && s.since) || ""; })
      .catch(() => {});
    load();
    if (profSel) profSel.addEventListener("change", load);
    since.addEventListener("change", async () => {
      try { await ctx.api("PUT", sinceURL(), { since: since.value }); ctx.toast("Дату змінено"); }
      catch (err) { ctx.toast(String(err.message || err), false); }
    });
  }

  // Звірка картки: сума виписки й (за потреби) залишок — з полів превʼю,
  // параметрами запиту, як і профіль. Порожньо — звірка не пишеться, і
  // бекенд каже про це в card.mark_note.
  const markQuery = () => {
    const due = (out.querySelector('[name="mark_due"]') || {}).value || "";
    const bal = (out.querySelector('[name="mark_balance"]') || {}).value || "";
    return (due ? "&mark_due=" + encodeURIComponent(due) : "")
      + (bal ? "&mark_balance=" + encodeURIComponent(bal) : "");
  };
  const send = async (dry) => {
    if (!file.files || !file.files[0]) { ctx.toast("Обери файл", false); return null; }
    const fd = new FormData();
    fd.append("file", file.files[0]);
    // Профіль їде параметром запиту, а не в тілі: тіло тут зайняте самим
    // файлом (multipart), і домішувати туди конфіг означало б розбирати
    // форму двічі — раз заради одного поля.
    const profile = (main.querySelector('[name="profile"]') || {}).value || "inzhur";
    const q = "?profile=" + encodeURIComponent(profile) + (dry ? "&dry=1" : "") + markQuery();
    const resp = await ctx.store.raw("import" + q, { method: "POST", body: fd });
    if (!resp.ok) throw new Error(`${resp.status}: ${(await resp.text()).slice(0, 300)}`);
    // Справжній імпорт міняє геть усе — лоти, рухи, фонди, зведення.
    // Перегляд (dry) не міняє нічого, тож і кеш чіпати нема за що.
    if (!dry) ctx.store.invalidate();
    return resp.json();
  };

  const KIND = { fund_buy: "купівля", fund_sell: "продаж", dividend: "дивіденд",
    deposit: "поповнення", withdrawal: "виведення", bond_buy: "купівля ОВДП", coupon: "купон ОВДП",
    card_in: "надійшло на картку", card_cash: "готівка з картки", card_out: "покупка" };
  // Виписка картки: витрати по місяцях, залишок і поля звірки. Покупки
  // не пишуться (довід у handlers_import_card.go), тож у рядку вони
  // «у витрати», а не «вже є».
  const cardHTML = (c, dry) => {
    if (!c) return "";
    const months = (c.spend || []).map((m) => `<div class="kv">
      <span>${esc(monthYear(m.month + "-01"))}</span>
      <span>витрати <b>${fmtUAH(m.out_uah)}</b>${m.in_uah ? ` · надійшло ${fmtUAH(m.in_uah)}` : ""}${
        m.cash_uah ? ` · готівка ${fmtUAH(m.cash_uah)}` : ""}</span></div>`).join("");
    const balNum = c.balance_minor != null ? (c.balance_minor / 100).toFixed(2) : "";
    return `<div class="rule-top tight mt">
      <div class="mb-xs"><b>«${esc(c.name)}»</b> — виписка картки</div>
      ${months}
      ${c.balance_date ? `<div class="sub">Залишок після останньої операції (${esc(c.balance_date)}): ${
        esc(c.balance_raw)} — знак як у файлі; для кредитки мінус означає використаний ліміт</div>` : ""}
      ${dry ? `<div class="row-h mt-sm">
          ${moneyField("mark_balance", "Залишок для звірки", { value: balNum })}
          ${moneyField("mark_due", "Сума виписки (з додатку банку)", { value: "" })}
        </div>
        <div class="sub-xs">Звірка пишеться лише з сумою виписки: без неї «внести до розрахункової дати» не мало б від чого рахуватись. Готівка після попередньої звірки${
          c.prev_mark_date ? ` (${esc(c.prev_mark_date)})` : ""}: ${fmtUAH(c.cash_since_prev_mark)} — піде в non_grace.</div>`
    : `<div class="sub-xs">${c.mark_written ? "Звірку записано." : esc(c.mark_note || "")}</div>`}
    </div>`;
  };
  const render = (res, dry) => {
    const rows = (res.rows || []).map((r) => {
      const tag = r.conflict
        ? `<div class="t-danger fine-xs">⚠ ${esc(r.conflict)}</div>`
        : r.exists ? `<span class="muted fine-xs">вже є</span>` : "";
      return `<div class="mb-sm">
        <div class="kv">
          <span>${dayMonth(r.date)} · ${KIND[r.kind] || r.kind}${
            r.fund ? ` <span class="muted">${esc(r.fund)}</span>` : ""}${
            r.qty ? ` <span class="muted">${r.qty} серт.</span>` : ""}</span>
          <span><b>${esc(r.amount)}</b>${r.tax && r.tax !== "0.00" ? ` <span class="muted fine-xs">податок ${esc(r.tax)}</span>` : ""} ${r.exists && !r.conflict ? `<span class="muted fine-xs">${r.kind === "card_out" ? "у витрати" : "вже є"}</span>` : ""}</span>
        </div>${r.conflict ? tag : ""}</div>`;
    }).join("");
    const skipped = (res.skipped || []).map((s) =>
      `<div class="sub-xs">${dayMonth(s.Date || s.date)} · ${esc(s.Op || s.op)} — ${esc(s.Reason || s.reason)}</div>`).join("");
    const conflicts = (res.rows || []).filter((r) => r.conflict).length;
    if (!dry && res.since && since) since.value = res.since;
    out.innerHTML = `
      <div class="mb-sm">Знайдено ${(res.rows || []).length} операцій · <b>${res.new}</b> нових${
        conflicts ? ` · <span class="t-danger">${conflicts} з конфліктом</span>` : ""}</div>
      ${res.before ? `<div class="sub-xs t-warn mb-sm">${res.before} ${
        plural(res.before, "рядок", "рядки", "рядків")}${
        res.before_from ? ` за ${dayMonth(res.before_from)} → ${dayMonth(res.before_to)}` : ""
      } не розглядались: водяний знак стоїть на ${dayMonth(res.since)}.
        Посунь дату нижче, якщо потрібна давніша історія.</div>` : ""}
      ${rows}
      ${cardHTML(res.card, dry)}
      ${skipped ? `<div class="rule-top tight">
        <div class="muted fine mb-xs">пропущено:</div>${skipped}</div>` : ""}
      ${dry && (res.new > 0 || res.card) ? `<button id="impGo" class="mt">Імпортувати${res.new > 0 ? ` ${res.new}` : ""}${
        res.card ? " і записати звірку" : ""}</button>` : ""}
      ${!dry ? `<div class="mt-sm t-ok">Записано ${res.imported}</div>` : ""}`;
    const go = out.querySelector("#impGo");
    if (go) {
      go.addEventListener("click", async () => {
        go.disabled = true;
        try { render(await send(false), false); ctx.toast("Імпортовано"); await ctx.reload(); }
        catch (err) { ctx.toast(String(err.message || err), false); go.disabled = false; }
      });
    }
  };

  main.querySelector("#impPreview")?.addEventListener("click", async (e) => {
    e.target.disabled = true;
    try { const res = await send(true); if (res) render(res, true); }
    catch (err) { ctx.toast(String(err.message || err), false); }
    finally { e.target.disabled = false; }
  });
}

/** Профілі імпорту: як читати виписку НЕ від Inzhur.
 *
 *  Стоїть під самим імпортом, а не в «Довідниках»: профіль заводять рівно
 *  тоді, коли вперше приносять чужу виписку й бачать, що вона не заходить.
 *  У довідниках його шукали б лише ті, хто вже знає, що він існує.
 *
 *  Розбір Inzhur сюди не потрапляє й не може: у нього кількість
 *  сертифікатів сидить усередині тексту операції, а податок прилипає до
 *  своєї події — це не зіставлення колонок (аргумент цілком лежить у
 *  internal/imports/profile.go).
 *
 *  КРУД тут не через wireCrud, і це названий виняток. Кит будує форму
 *  навколо ресурсу з id і трійкою POST/PUT/DELETE, а профіль
 *  ідентифікується НАЗВОЮ, і створення з правкою в нього — один PUT
 *  (аргумент — у handlers_import_profiles.go). Підганяти під кит зайвий
 *  POST заради форми означало б завести ендпойнт, потрібний лише формі.
 *  Поля при цьому — китові, тож ui-kit-boundary лишається чинним. */
export function importProfilesHTML(ctx, profiles = [], debts = []) {
  const rows = profiles.length
    ? opsGrid({
      cols: [
        { key: "name", label: "Назва", cell: (p) => esc(p.name) },
        { key: "format", label: "Формат", cell: (p) => esc(p.format) },
        { key: "cols", label: "Колонки", cls: "muted", prio: 2,
          cell: (p) => `дата ${p.col_date} · оп. ${p.col_op}`
            + (p.col_ref >= 0 ? ` · папір ${p.col_ref}` : "")
            + (p.col_qty >= 0 ? ` · к-сть ${p.col_qty}` : "") },
        { key: "act", label: "", num: true,
          cell: (p) => `<button class="profEdit" data-name="${esc(p.name)}">змінити</button>
            <button class="profDel" data-name="${esc(p.name)}">видалити</button>` },
      ],
      rows: profiles,
      caption: "Профілі імпорту: назва, формат, колонки, дії",
    })
    : `<div class="sub">Профілів ще немає — виписки читаються лише від Inzhur.</div>`;
  return `<div class="card"><h2 class="card-head">
    <span>Профілі імпорту ${infoBtn("importprofile")}</span></h2>
    ${rows}
    <div class="rule-top tight mt">
      ${formHTML({ id: "profForm", fields: profileFields(ctx, null, debts), submit: "Зберегти профіль" })}
    </div></div>`;
}

// Номери колонок 0-based, як їх бачить розбирач. Показувати людині
// 1-based і віднімати одиницю на межі — це другий спосіб назвати ту саму
// колонку, і одного разу хтось відніме двічі.
//
// Три поля виписки КАРТКИ (залишок, MCC, картка) стоять у тій самій
// формі, а не в окремому «картковому» профілі: розкладка колонок та
// сама, різниться лише те, куди лягають рядки, — і це вирішує картка
// (довід у міграції 0051). Суми виписки серед колонок немає: CSV банку
// її не несе, вона вводиться в превʼю.
function profileFields(ctx, p = null, debts = []) {
  const v = p || {};
  const col = (name, label, dflt) =>
    numField(name, label, { value: v[name] === undefined ? dflt : v[name] });
  return [
    textField("name", "Назва (вона ж брокер)", { value: v.name || "", required: true }),
    selectOf("format", "Формат файлу", [["xlsx", "xlsx"], ["csv", "csv"]], v.format || "xlsx"),
    numField("header", "Рядків шапки", { value: v.header === undefined ? 1 : v.header }),
    col("col_date", "Колонка дати", 0),
    col("col_op", "Колонка операції", 1),
    col("col_ref", "Колонка паперу / фонду (-1 = немає)", -1),
    col("col_qty", "Колонка кількості (-1 = немає)", -1),
    col("col_debit", "Колонка «надійшло» (-1 = немає)", -1),
    col("col_credit", "Колонка «списано» (-1 = немає)", -1),
    col("col_balance", "Колонка залишку після операції (виписка картки; -1 = немає)", -1),
    col("col_mcc", "Колонка MCC (виписка картки; -1 = немає)", -1),
    refSelect(ctx, { name: "debt_id", ref: "debt-card", items: debts,
      label: "Картка (лише для виписки картки)", value: v.debt_id ? String(v.debt_id) : "" }),
    textareaField("ops", "Операції — рядки «фраза = вид»", {
      value: v.ops || "",
      ph: "Поповнення = deposit\nКупівля облігацій = bond_buy\nДивіденди = dividend\n"
        + "# виписка картки:\nЗарплата = card_in\nЗняття готівки = card_cash\nПокупка = card_out",
      rows: 6,
    }),
    noteField(),
  ];
}

export function wireImportProfiles(ctx, main, debts = []) {
  const form = main.querySelector("#profForm");
  if (!form) return;
  const save = async (e) => {
    e.preventDefault();
    const fd = new FormData(form);
    const name = String(fd.get("name") || "").trim();
    if (!name) { ctx.toast("Профіль без назви", false); return; }
    const num = (k) => Number(fd.get(k));
    try {
      await ctx.api("PUT", "import/profiles/" + encodeURIComponent(name), {
        format: String(fd.get("format") || "xlsx"),
        header: num("header"),
        col_date: num("col_date"), col_op: num("col_op"), col_ref: num("col_ref"),
        col_qty: num("col_qty"), col_debit: num("col_debit"), col_credit: num("col_credit"),
        col_balance: num("col_balance"), col_mcc: num("col_mcc"),
        debt_id: Number(fd.get("debt_id") || 0),
        ops: String(fd.get("ops") || ""), note: String(fd.get("note") || ""),
      });
      // Перейменування. PUT за назвою — це upsert, тож нова назва
      // створювала ДРУГИЙ профіль, а старий лишався поруч зі старими
      // колонками. Стару назву форма пам'ятає з «Змінити» й прибирає її
      // ПІСЛЯ збереження нової: на збої першого кроку профіль не зникає.
      const was = form.dataset.editing || "";
      if (was && was !== name) {
        await ctx.api("DELETE", "import/profiles/" + encodeURIComponent(was));
      }
      delete form.dataset.editing;
      ctx.toast("Профіль збережено");
      await ctx.reload();
    } catch (err) { ctx.toast(String(err.message || err), false); }
  };
  form.addEventListener("submit", save);

  // «Змінити» заповнює ту саму форму, а не відкриває другу: профіль —
  // велика форма на одинадцять полів, і другий її екземпляр у попапі
  // означав би два місця, де її поля мусять збігатися.
  main.querySelectorAll(".profEdit").forEach((b) => {
    b.addEventListener("click", async () => {
      try {
        const list = await ctx.api("GET", "import/profiles");
        const p = (list || []).find((x) => x.name === b.dataset.name);
        if (!p) { ctx.toast("Профіль не знайдено", false); return; }
        form.innerHTML = profileFields(ctx, p, debts).join("")
          + `<div class="form-actions"><button type="submit">Зберегти профіль</button></div>`;
        form.dataset.editing = p.name;
        form.scrollIntoView({ block: "nearest" });
      } catch (err) { ctx.toast(String(err.message || err), false); }
    });
  });
  main.querySelectorAll(".profDel").forEach((b) => {
    b.addEventListener("click", async () => {
      // Діалог застосунку, а не window.confirm: у вбудованому вигляді
      // (PWA, панель) той мовчки повертає false, і кнопка не робила нічого.
      if (!await confirmDialog(ctx, `Видалити профіль «${b.dataset.name}»?`)) return;
      try {
        await ctx.api("DELETE", "import/profiles/" + encodeURIComponent(b.dataset.name));
        ctx.toast("Профіль видалено");
        await ctx.reload();
      } catch (err) { ctx.toast(String(err.message || err), false); }
    });
  });
}

// Рух грошей за період — казан і те, що він купив.
//
// Питання «по операціях не видно, як і куди я перевклав» — це запит на
// звіт про рух, а не на прив'язку купона до покупки. Купон і власні
// внески змішуються на рахунку, звідти йде покупка; показати треба саме
// це, а не вигадану лінію від однієї виплати до одного паперу.
//
// Тотожність унизу — не оздоба: якщо вона не сходиться, розійшлись облік
// і дійсність, і це має бути видно.
//
// Обидві таблиці — виписки (.ledger): дві-три колонки, підпис і сума. На
// всю ширину main сума відʼїжджала від статті на пів монітора, і
// тотожність «було + надійшло − куплено = лишилось» читалась стовпчиком
// чисел без підписів. Міра рядка та сама, що в стелі витрат на «Боргах».
export function flowHTML(f) {
  if (!f) return "";
  // Рядки виписки — дані, а не розмітка: підпис, число і знак перед ним.
  // Знак тут не арифметика, а НАПРЯМ: «− куплено» показує додатну суму зі
  // словом «куплено», бо в виписці читають рух, а не сальдо.
  const lines = [
    { label: "Було на рахунках", uah: f.opening_uah, sign: "" },
    { label: "+ надійшло доходу", uah: f.income_uah, sign: "+" },
    { label: "+ внесено своїх", uah: f.contributed_uah, sign: "+" },
    { label: "− куплено", uah: f.purchased_uah, sign: "−" },
    f.conversions_uah
      ? { label: "± конвертації", uah: f.conversions_uah, sign: f.conversions_uah > 0 ? "+" : "−" }
      : null,
  ].filter(Boolean);
  const detail = (f.rows || []).filter((r) => r.kind === "purchase" && r.uah < 0);
  return `<div class="card">
    <h2 class="h-row">Рух грошей ${infoBtn("cashflow")}</h2>
    <div class="note">${esc(f.from)} → ${esc(f.to)}</div>
    ${opsGrid({
    head: false,
    cls: "ledger",
    cols: [
      { key: "label", label: "Стаття", cell: (r) => r.label },
      { key: "uah", label: "Сума", num: true,
        cell: (r) => r.sign + fmtUAH(Math.abs(r.uah || 0)) },
    ],
    rows: lines,
    caption: `Рух грошей ${esc(f.from)} — ${esc(f.to)}: стаття й сума`,
    foot: [{ cell: "= лишилось" }, { cell: fmtUAH(f.closing_uah || 0), num: true }],
  })}
    ${f.outside_uah ? `<div class="sub mt-sm">Поза рахунками брокерів: ${
    f.outside_uah > 0 ? "+" : "−"}${fmtUAH(Math.abs(f.outside_uah))} у подушку й цілі. У залишок не
      входить — матрац на рахунку не лежить; у «внесено своїх» підсумку й серії входить,
      разом ${fmtUAH(f.own_uah || 0)}.</div>` : ""}
    ${detail.length ? `<details class="disclosure" data-fold="flowbuys">
      <summary>Куди пішли<span class="hint">${detail.length} ${
  plural(detail.length, "операція", "операції", "операцій")}</span></summary>
      <div class="disclosure-body">${opsGrid({
    head: false,
    cls: "ledger",
    cols: [
      { key: "date", label: "Дата", cls: "muted", cell: (r) => esc(r.date) },
      { key: "label", label: "Що", cell: (r) => esc(r.label) },
      { key: "uah", label: "Сума", num: true, cell: (r) => fmtUAH(Math.abs(r.uah)) },
    ],
    rows: detail,
    caption: "Куди пішли гроші: дата, операція, сума",
  })}</div>
    </details>` : ""}
  </div>`;
}

// Скільки з доходу забрала держава — грошима, а не ставкою.
//
// Асиметрія між інструментами вже зашита в реальну дохідність, але
// відсотком її не відчуваєш. Вклад під 16% і папір під 16% — це різні
// гроші, і рядок «податок з'їв стільки-то» каже це пряміше.
// Рік звітності. Живе в localStorage, як і решта перемикачів періоду:
// декларацію заповнюють не в той самий день, коли дивляться картку, і
// повертатись до того самого року щоразу руками — зайва робота.
const TAX_KEY = "oddinvest.taxYear";
export function taxYear() {
  const now = new Date().getFullYear();
  const v = parseInt(pref(TAX_KEY, null, ""), 10);
  // Межа знизу та сама, що й у бекенді: сміття в сховищі не має
  // перетворюватись на запит, який упаде чотирисоткою.
  return v >= 1990 && v <= now ? v : now;
}

// taxRowAttrs — рядок НКД належить купонам НАД ним, а не сусідить із
// ними. Ключ bond_accrued приходить із бекенда саме для цього, тож умова
// одна на обидві сторінки, де картку малюють (year.js бере її звідси).
export const taxRowAttrs = (l) => ({ class: l.kind === "bond_accrued" ? "sub-row" : "" });

// gapsHTML — місяці, за які виплата фонду мала бути, а запису немає.
//
// Це НЕ оцінка доходу й не рядок таблиці: сума наверху лишається тим, що
// справді заведено. Це зізнання картки в межах власного знання — купони
// приходять із довідника НБУ самі, а дивіденди лише з виписки, тож
// мовчання тут читалось би як «доходу не було».
function gapsHTML(gaps) {
  if (!(gaps || []).length) return "";
  return `<div class="sub-xs t-warn">Дивіденд мав бути, запису немає: ${
    gaps.map((g) => `${esc(g.fund)} — ${g.months.map(esc).join(", ")}`).join("; ")
  }. Заведіть виписку за ці місяці, інакше картка занижує дохід.</div>`;
}

export function taxHTML(x) {
  if (!x) return "";
  const now = new Date().getFullYear();
  const sel = x.year || taxYear();
  const years = Array.from({ length: 5 }, (_, i) => now - i);
  const picker = `<select data-tax-year aria-label="Податковий рік">${years.map((y) =>
    `<option value="${y}"${y === sel ? " selected" : ""}>${y}</option>`).join("")}</select>`;
  // Податок — ЗАВЖДИ в гривні, хоч би в чому звітував документ: платиться
  // він у гривні за курсом на дату події, і звіт для декларації бекенд у
  // валюту звітності не перекладає (єдиний такий маршрут). Символ тому не
  // з currency.js, а з власного поля відповіді; старіший бекенд поля не
  // шле — тоді гривня.
  const taxCur = x.currency || "UAH";
  const tax = (v) => fmtCur(v, taxCur);
  // Порожній рік — не привід ховати картку: «за 2023-й податків не було»
  // це відповідь, а зникла картка читається як поломка.
  const body = opsGrid({
    cols: [
      { key: "label", label: "Джерело", cell: (l) => esc(l.label) },
      { key: "gross", label: "Нараховано", num: true, cell: (l) => tax(l.gross_uah) },
      { key: "tax", label: "Податок", num: true,
        cell: (l) => (l.tax_uah ? "−" + tax(l.tax_uah) : "—") },
      { key: "net", label: "Чистими", num: true, cell: (l) => tax(l.net_uah) },
      // Ставку показуємо лише на ДОДАТНОМУ нарахованому. Рядок НКД
      // відʼємний, тобто істинний, і без цієї умови в колонці стояло б
      // «0,0%» — ставка на поверненні власних грошей, тобто не мале
      // число, а помилка категорії.
      { key: "rate", label: "Ставка", num: true,
        cell: (l) => (l.gross_uah > 0 ? pct(l.rate_pct) : "—") },
    ],
    rows: x.by_kind || [],
    rowAttrs: taxRowAttrs,
    caption: `Податок на дохід за ${esc(String(sel))}: джерело, нараховано, податок, чистими, ставка`,
    foot: [
      { cell: "Разом" },
      { cell: tax(x.gross_uah), num: true },
      { cell: "−" + tax(x.tax_uah), num: true },
      { cell: tax(x.net_uah), num: true },
      { cell: pct(x.rate_pct), num: true },
    ],
    // Порожній рік — не привід ховати картку: «за 2023-й податків не було»
    // це відповідь, а зникла картка читається як поломка.
    empty: "За цей рік оподаткованого доходу не було.",
  });
  // Знижка — ОКРЕМОЮ таблицею під основною, а не рядком у ній: там
  // арифметика «нараховано − податок = чистими», і від'ємний рядок ламає
  // всі три числа разом зі ставкою. І в «Разом» вона не входить навмисно:
  // те число відповідає на «скільки з мене взяли».
  const credits = (x.credits || []).length
    ? `<h4 class="mt">Держава повертає</h4>
       ${opsGrid({
    cols: [
      { key: "label", label: "Підстава", cell: (l) => esc(l.label) },
      { key: "back", label: "Повернення", num: true, cls: "t-ok",
        cell: (l) => "+" + tax(l.net_uah) },
    ],
    rows: x.credits,
    caption: "Що держава повертає: підстава й сума",
  })}
       <div class="sub-xs t-warn">Це ОЦІНКА, а не факт, і в «Разом» вище вона не входить.
         Знижку треба отримати декларацією до 31 грудня наступного року; вона працює лише
         проти зарплати й не переноситься на інші роки.</div>`
    : "";
  return `<div class="card">${disclosure("tax", "Податок на дохід",
    `<div class="sub card-head">
       <span>${esc(x.from)} → ${esc(x.to)}</span><span>рік: ${picker}</span></div>
     ${body}
     ${credits}
     <div class="sub card-head mt-sm">
       <span>Купон ОВДП звільнений від податку, дивіденд фонду й відсотки вкладу — ні.
         Ставки не зашиті: у фонду береться фактично утримане з виписки, у вкладу —
         ставка самого вкладу. З нарахованого віднято накопичений купон, сплачений при купівлі:
         у брудній ціні вже сидів купон попереднього власника, і його повернення —
         не дохід. Віднімається на дату того купона, який його повернув.
         База продажу сертифікатів — прибуток за FIFO, а не виручка; конвертація
         між фондами продажем не вважається.</span>
       <button class="sm" data-tax-csv="${sel}">Завантажити CSV</button></div>
     ${gapsHTML(x.fund_gaps)}
     ${x.fx_basis ? `<div class="sub-xs">Валютні суми: ${esc(x.fx_basis)}${
        x.fx_max_lag_days > 1 ? `; найбільше відставання ${x.fx_max_lag_days} ${
          plural(x.fx_max_lag_days, "день", "дні", "днів")}` : ""}.${
        x.note ? ` ${esc(x.note)}.` : ""}</div>` : ""}`,
    pct(x.rate_pct))}</div>`;
}
