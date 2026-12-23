// Добові знімки: факт проти плану й таблиця-архів. Стоять під кривою
// «Як росте» (growth.js), і знімки в них спільні.

import { esc, curSym, plural, pct, uah2 as fmtUAH, cur2 as fmtCur } from "../format.js";
import { infoBtn } from "../info.js";
import { empty } from "../components.js";
import { seriesChart, wireChartTips, fluid, seriesLegend } from "../charts.js";
import { disclosure } from "../disclosure.js";
import { opsGrid } from "../grid.js";
import { pref, wirePrefs } from "../uistate.js";
import { routeFor } from "../routes.js";


// Знімки для кривої «Як росте»: тягнуться раз, читаються графіком і
// таблицею під ним.
let snapsCache = [];

// Розмітка підказки під курсором. На рівні модуля, а не в проводці:
// кличе її onMount рамки графіка, тобто момент, до якого локальні
// змінні wireHistory уже не існують.
const tipMoney = (v) => (v == null ? "—" : fmtUAH(v));

function tipRows(tip, i, extra) {
  if (!tip) return "";
  const list = tip.series.map((s) =>
    `<div class="r"><span><i style="--oi-c:${s.color}"></i>${esc(s.name)}</span>
      <b>${tipMoney(s.values[i])}</b></div>`).join("");
  // Жива точка — не знімок дня, а стан на цю хвилину: підпис каже це
  // прямо, інакше сьогоднішня дата читалась би як «записано о 06:10».
  const when = tip.live && tip.live[i] ? `${tip.dates[i]} · зараз` : tip.dates[i];
  return `<div><b>${esc(when)}</b></div>${list}${extra || ""}`;
}

const planTipHTML = (i) => tipRows(planTip, i);

// ---------- склад і структура ----------



export function snapNonZero(s) {
  // Той самий бонд-центризм, що доти був у банері «Огляду»: знімок
  // портфеля із самих фондів, вкладів чи резерву (без жодного лоту) тут
  // не бачився взагалі, тож usableSnaps() відрізав би ВСІ такі дні як
  // «порожні до появи портфеля» — і крива «Як росте» показувала б
  // «недостатньо знімків», хоч історія за місяці є.
  return (s.invested_uah || 0) > 0 || (s.nominal_uah_eq || 0) > 0 ||
    (s.funds_uah || 0) > 0 || (s.deposits_uah || 0) > 0 || (s.reserve_uah || 0) > 0 ||
    (s.goals_uah || 0) > 0 || (s.npf_uah || 0) > 0;
}

const RANGE_KEY = "oddinvest.planRange";
const planRange = () => pref(RANGE_KEY, ["month", "all"], "month");

// Вікна кривої «Як росло» позиції (rangeCut). За замовчуванням — уся історія.
const CAP_RANGES = [
  { v: 1, t: "місяць" },
  { v: 3, t: "квартал" },
  { v: 12, t: "рік" },
  { v: 0, t: "усе" },
];

// Дата на n календарних місяців раніше. День притискається до довжини
// місяця: 31 березня мінус місяць — 28/29 лютого, а не 3 березня, як
// зробив би голий Date.UTC із переповненням.
function monthsBack(ds, n) {
  const [y, m, d] = ds.split("-").map(Number);
  const t = new Date(Date.UTC(y, m - 1 - n, 1));
  const dim = new Date(Date.UTC(t.getUTCFullYear(), t.getUTCMonth() + 1, 0)).getUTCDate();
  t.setUTCDate(Math.min(d, dim));
  return t.toISOString().slice(0, 10);
}

/** Ряд точок {date}, обрізаний вибраним вікном, і саме вікно.
 *
 *  Ріже на клієнті: увесь ряд і так приїхав. Вікно, довше за наявну
 *  історію, показало б рівно «усе» — його кнопка неактивна, а збережений
 *  вибір такого вікна читається як «усе». key — де лежить вибір: «Капітал»
 *  і «Як росло» позиції — різні питання, і перемикання одного не має
 *  тягнути за собою друге. */
export function rangeCut(all, key) {
  const last = all[all.length - 1].date;
  const cutoff = (n) => (n ? monthsBack(last, n) : "");
  const dead = (n) => n > 0 && all[0].date >= cutoff(n);
  const chosen = pref(key, CAP_RANGES.map((r) => r.v), 0);
  const range = dead(chosen) ? 0 : chosen;
  const seg = `<span class="seg">${CAP_RANGES.map((r) =>
    `<button data-pref="${key}" value="${r.v}" aria-pressed="${range === r.v}"
    ${dead(r.v) ? "disabled title=\"історія ще коротша за це вікно\"" : ""}>${r.t}</button>`).join("")}</span>`;
  return { points: range ? all.filter((s) => s.date >= cutoff(range)) : all, seg };
}

const daysInMonth = (ds) => { const p = ds.split("-"); return new Date(+p[0], +p[1], 0).getDate(); };

// Дані для підказок: будуються разом із графіками, читаються проводкою.
let planTip = null;

// Порожні знімки до появи портфеля (зроблені автоматично о 06:10 ще без
// даних) не малюємо — інакше вони «якорять» графік у нулі й лінія
// виглядає як фейковий стрибок 0 → капітал за один день.
function usableSnaps(all) {
  let i = 0;
  while (i < (all || []).length && !snapNonZero(all[i])) i++;
  return (all || []).slice(i);
}

function tooShortHTML(title, key, n) {
  return `<div class="card"><h2 class="h-row">${title} ${infoBtn(key)}</h2>
    ${empty("", `Крива будується з добових знімків (пишуться щодня о 06:10), а остання точка —
      стан на зараз. Потрібно ≥2 точки з даними — наразі ${n}. Порожні знімки до появи
      портфеля не рахуються.`)}</div>`;
}

// ---------- картка 2: чи встигаю за планом ----------

// Обидві лінії рахуються ВІД ПОЧАТКУ ВІКНА, а не від нуля історії. Доти
// план накопичувався від першого знімка, а факт показував увесь портфель —
// величини різної природи в одних осях, тож пунктир неминуче відривався й
// тиснув масштаб. Тепер обидві відповідають на одне питання: скільки
// додано з початку періоду.
function planCardHTML(ctx, allSnaps) {
  const mode = planRange();
  const month = (allSnaps[allSnaps.length - 1].date || "").slice(0, 7);
  const snaps = mode === "month" ? allSnaps.filter((s) => s.date.slice(0, 7) === month) : allSnaps;
  // aria-pressed, а не клас .quiet на НЕактивній: доти активний стан
  // читався із заперечення — і в розмітці, і читачем екрана.
  const btn = (v, t) => `<button data-pref="${RANGE_KEY}" value="${v}" aria-pressed="${mode === v}">${t}</button>`;
  const head = `<h2 class="card-head">
    <span>Факт vs план ${infoBtn("plan")}</span>
    <span class="seg">${btn("month", "місяць")}${btn("all", "уся історія")}</span></h2>`;

  if (snaps.length < 2) {
    return `<div class="card">${head}${empty("",
      `Для цього періоду ще замало знімків — наразі ${snaps.length}. Зʼявляться протягом місяця.`)}</div>`;
  }
  const dates = snaps.map((s) => s.date);
  // План: кожен день додає ціль ТОГО дня ÷ днів у місяці. Зміна цілі
  // впливає лише вперед — минула частина лінії лишається такою, якою план
  // був тоді, тож стрибок нахилу означає, що ціль змінили.
  let acc = 0, anyTarget = false;
  const plan = snaps.map((s) => {
    const t = s.month_target_uah || 0;
    if (t > 0) anyTarget = true;
    acc += t / daysInMonth(s.date);
    return acc;
  });
  // Факт — зовнішні гроші (external_uah: накопичено на кінець дня, нето),
  // відлічені від кінця дня ПЕРЕД вікном. Саме перед, а не від першого
  // дня вікна: інакше поповнення 1-го числа зникало б із місяця, у якому
  // його зроблено. Рядка перед вікном немає лише на самому початку
  // історії — тоді відлік від першого дня, як і в пунктира.
  //
  // Лінія законно йде в мінус: зняття з резерву, отриманий купон чи
  // погашення — це гроші, що вийшли з портфеля назовні. Межа — інструмент
  // (engine/state_flows.go): рахунків застосунок не веде, тож гроші, що
  // повернулись із паперу, уже не «лежать усередині», доки їх не вкладуть
  // знову, — і нова покупка піднімає лінію назад.
  const ext = (s) => (typeof s.external_uah === "number" ? s.external_uah : null);
  const start = allSnaps.indexOf(snaps[0]);
  const prev = start > 0 ? ext(allSnaps[start - 1]) : null;
  const base = prev != null ? prev : ext(snaps[0]);
  const fact = snaps.map((s) => (ext(s) == null || base == null ? null : ext(s) - base));

  const series = [{ name: "Внесено", color: "var(--oi-series-invested)", values: fact }];
  // Підпис навмисно не «План»: у знімках лежить month_target_uah — те, що
  // застосунок вважав місячною ціллю ТОГО дня, тобто нестача понад план
  // за тодішніми даними. Перерахувати минуле не можна (знімок несе десять
  // колонок і не знає ні плану, ні цілі), тож чесніше назвати рядок так,
  // як він рахувався, ніж підписати його одним із трьох нових слів.
  if (anyTarget) {
    series.push({
      name: "Місячна ціль (як була тоді)",
      color: "var(--oi-series-plan)", values: plan, dash: true,
    });
  }
  planTip = { dates, series, live: snaps.map((s) => !!s.live) };
  const frame = fluid(
    (w, h) => seriesChart(dates, series, { width: w, height: h, label: "Внесено проти плану" }).svg,
    { cls: "tall", onMount: (box) => wireChartTips(box.closest(".chart-wrap"), planTipHTML) });
  const legend = seriesLegend(series);

  const last = fact[fact.length - 1], target = plan[plan.length - 1];
  const verdict = !anyTarget ? `Мета капіталу не задана — пунктира немає. Задається в
      <a class="lnk" href="${routeFor("policy/strategy/main")}">Політика → Стратегія</a>.`
    : last == null ? `Внесене за період порахувати нема з чого.`
    : last >= target
      ? `Випереджаєш план на <b>${fmtUAH(last - target)}</b>.`
      : `Відстаєш від плану на <b>${fmtUAH(target - last)}</b>.`;
  const scope = mode === "month" ? "цього місяця" : "за всю історію знімків";
  return `<div class="card">${head}
    <div class="chart-wrap">${frame}<div class="chart-tip" data-tip="plan"></div></div>
    <div class="lg">${legend}</div>
    <div class="sub">Обидві лінії рахуються від початку періоду, тож порівнюються напряму.
      Внесено ${scope}: <b>${last == null ? "—" : fmtUAH(last)}</b>. ${verdict}</div>
    <div class="sub-xs">Внесено — гроші, що зайшли в інструменти, резерв і цілі, нето: покупка — плюс,
      отримана виплата чи погашення — мінус, зняття з резерву — мінус.</div>
    ${anyTarget ? `<div class="sub-xs">Пунктир — місячна ціль у тому сенсі, який застосунок
      мав на той день; знімок несе саме її й не знає ні плану, ні потрібної суми, тож
      перерахувати старі точки під теперішні «треба / план / факт» нема з чого.</div>` : ""}</div>`;
}

// Блок історії — угорі «Портфеля», одразу під плитками дохідностей:
// дивишся часто, окрема вкладка була б зайвою.
/** Знімки з живою точкою, без порожніх днів на початку. */
export async function loadSnaps(ctx) {
  return usableSnaps(await ctx.soft("snapshots?live=1", []));
}

export function chartBlockHTML(ctx, snaps) {
  // live=1 — остання точка зі стану на зараз, а не ранковий знімок:
  // інакше внесене вдень лягало на криву аж завтра. Кеш сторінки
  // скидається будь-яким записом, тож після нової операції крива
  // перечитується сама.
  snapsCache = snaps;
  planTip = null;
  if (snaps.length < 2) return tooShortHTML("Факт vs план", "plan", snaps.length);

  const sum = ctx.summary || {};
  const x = sum.xirr || {}, rz = sum.realized || {};
  const xp = Object.entries(x).filter(([, v]) => v != null).map(([c, v]) => `${curSym(c)} ${pct(v, 2)}`);
  // Доки річної ставки немає, рядок каже, скільки зароблено НАСПРАВДІ, і
  // скільки лишилось чекати. Доти тут стояло «коли набереться 30 днів
  // історії» — неправда, яка коштувала довіри до всього показника: поріг
  // міряє вік ГРОШЕЙ, тож портфель із тримісячною історією його не
  // проходив, а свіжий внесок відкидав лічильник назад.
  const gp = Object.entries(rz).map(([c, r]) => `${fmtCur(r.gain, c)} · ${pct(r.gain_pct, 2)}`);
  const age = Object.entries(rz).map(([c, r]) => `${curSym(c)} ${r.money_days} з ${r.min_days}`);
  const xirrLine = xp.length
    ? `Фактична дохідність (XIRR): <b>${xp.join(" · ")}</b>`
    : gp.length
      ? `Результат за фактом: <b>${gp.join(" · ")}</b>. Річна ставка (XIRR) зʼявиться, коли
         вкладені гроші попрацюють досить довго: ${age.join(" · ")} днів`
      : `Фактична дохідність (XIRR) зʼявиться, коли буде що міряти`;
  return `${planCardHTML(ctx, snaps)}
    <div class="card"><div class="sub">${xirrLine}</div></div>`;
}

// Проводка обох графіків: перемикач періоду.
//
// Підказок тут більше немає, і це не втрата, а наслідок відкладеного
// малювання: на момент проводки розділу SVG ще не існує (його малює
// fitCharts, коли стає відома ширина картки), тож чіплятись було б нема
// до чого. Тепер їх ставить onMount самої рамки — тобто рівно тоді,
// коли смуги влучання з'явились.
export function wireHistory(ctx, main) {
  wirePrefs(main, ctx, RANGE_KEY);
}

export function snapshotsTableHTML(ctx) {
  // Жива точка — не знімок: таблиця під кривою — архів записаного, і
  // рядок «сьогодні», що міняється від кожного перезавантаження, у ньому
  // читався б як запис, якого немає.
  const snaps = (snapsCache || []).filter((s) => !s.live);
  if (snaps.length < 2) return "";
  // Тепер справді згорнута — раніше про це казав лише коментар. Це архів:
  // крива вище відповідає на те саме питання, а числа потрібні зрідка.
  const shown = Math.min(snaps.length, 14);
  const rows = snaps.slice(-14).reverse();
  // Колонку показуємо лише тоді, коли в ній є хоч щось: інакше портфель
  // без вкладів отримав би стовпчик нулів, який читається як «нічого не
  // заробив», а не «такого інструмента в мене немає».
  const hasFunds = rows.some((s) => (s.funds_uah || 0) > 0);
  const hasDeps = rows.some((s) => (s.deposits_uah || 0) > 0);
  const hasRes = rows.some((s) => (s.reserve_uah || 0) > 0);
  const hasGoals = rows.some((s) => (s.goals_uah || 0) > 0);
  const hasNPF = rows.some((s) => (s.npf_uah || 0) > 0);
  // Євро — за тим самим правилом, що інструменти вище, але з ДВОМА
  // станами «нічого»: частка може бути невиміряна (сентинел −1 бп із
  // міграції 0061, сюди приїжджає −0.01: колонки тоді ще не було) або
  // виміряна нулем («євро немає»). Колонку показуємо лише коли євро
  // справді було, а невиміряні дні в ній малюємо прочерком — інакше
  // рівна лінія нуля за півроку назад читалась би як вимір.
  const hasEUR = rows.some((s) => (s.eur_share_pct || 0) > 0);
  const col = (on, key, label, cell) => (on ? { key, label, num: true, cell } : null);
  const cols = [
    { key: "date", label: "Дата", cell: (s) => esc(s.date) },
    { key: "invested", label: "Вкладено", num: true, cell: (s) => fmtUAH(s.invested_uah) },
    { key: "bonds", label: "ОВДП", num: true, cell: (s) => fmtUAH(s.nominal_uah_eq) },
    col(hasFunds, "funds", "Фонди", (s) => fmtUAH(s.funds_uah || 0)),
    col(hasNPF, "npf", "НПФ", (s) => fmtUAH(s.npf_uah || 0)),
    col(hasDeps, "deposits", "Вклади", (s) => fmtUAH(s.deposits_uah || 0)),
    col(hasRes, "reserve", "Резерв", (s) => fmtUAH(s.reserve_uah || 0)),
    col(hasGoals, "goals", "Цілі", (s) => fmtUAH(s.goals_uah || 0)),
    { key: "usd", label: "Частка USD", num: true,
      cell: (s) => `${(s.usd_share_pct || 0).toFixed(1)}%` },
    col(hasEUR, "eur", "Частка EUR",
      (s) => (s.eur_share_pct >= 0 ? `${s.eur_share_pct.toFixed(1)}%` : "—")),
    { key: "uninvested", label: "Не перевкл.", num: true,
      cell: (s) => fmtUAH(s.uninvested_uah) },
  ].filter(Boolean);
  // На кривій ведучі нулі просто не малюються, а в таблиці клітинку не
  // сховаєш — тож тут те саме доводиться сказати словами.
  const gap = (hasDeps && rows.some((s) => !(s.deposits_uah > 0)))
    || (hasFunds && rows.some((s) => !(s.funds_uah > 0)))
    || (hasNPF && rows.some((s) => !(s.npf_uah > 0)))
    ? `<div class="sub mt-sm">Нулі на ранніх днях означають «тоді ще не записували
       в історію», а не «тоді цього не було»: колонки фондів, вкладів і НПФ з'явились у знімку
       пізніше за самі інструменти.</div>` : "";
  return `<div class="card">${disclosure("snaps", "Останні знімки",
    opsGrid({
      cols, rows,
      caption: "Останні знімки портфеля по днях: вкладено й вартість за видами",
    }) + gap,
    `${shown} ${plural(shown, "день", "дні", "днів")}`)}</div>`;
}

// ---------- банківські вклади ----------
// Третій інструмент: розклад, як в облігації, але оподаткований, як фонд,
// і без вторинного ринку. Діючі вклади живуть у спільній таблиці позицій
// — тут лишились форма відкриття й архів розірваних.


