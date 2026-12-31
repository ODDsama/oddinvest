// Під кривою «Як росте» (growth.js): внесене проти нестачі й архів добових знімків.
// Ряд у них спільний, день за днем.

import { esc, curSym, plural, pct, uah2 as fmtUAH, cur2 as fmtCur } from "../format.js";
import { infoBtn } from "../info.js";
import { empty } from "../components.js";
import { seriesChart, wireChartTips, fluid, seriesLegend } from "../charts.js";
import { disclosure } from "../disclosure.js";
import { opsGrid } from "../grid.js";
import { pref, wirePrefs } from "../uistate.js";
import { routeFor } from "../routes.js";


// Записані знімки з того самого ряду: лише їх показує таблиця-архів.
let snapsCache = [];

/** Чи є за цей день записаний знімок: день без нього колонок знімка не має. */
const recorded = (s) => s.invested_uah != null;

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
  // «порожні до появи портфеля».
  return (s.invested_uah || 0) > 0 || (s.nominal_uah_eq || 0) > 0 ||
    (s.funds_uah || 0) > 0 || (s.deposits_uah || 0) > 0 || (s.reserve_uah || 0) > 0 ||
    (s.goals_uah || 0) > 0 || (s.npf_uah || 0) > 0;
}

const RANGE_KEY = "oddinvest.planRange";
const planRange = () => pref(RANGE_KEY, ["month", "all"], "month");

// Вікна кривих «Як росте» й «Як росло» позиції (rangeCut).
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
 *  вибір такого вікна читається як «усе». key — де лежить вибір: «Як росте»
 *  і «Як росло» позиції — різні питання, і перемикання одного не має
 *  тягнути за собою друге. def — вікно, доки не вибирали: позиція показує все
 *  своє життя, а портфель — рік. */
export function rangeCut(all, key, def = 0) {
  const last = all[all.length - 1].date;
  const cutoff = (n) => (n ? monthsBack(last, n) : "");
  const dead = (n) => n > 0 && all[0].date >= cutoff(n);
  const chosen = pref(key, CAP_RANGES.map((r) => r.v), def);
  const range = dead(chosen) ? 0 : chosen;
  const seg = `<span class="seg">${CAP_RANGES.map((r) =>
    `<button data-pref="${key}" value="${r.v}" aria-pressed="${range === r.v}"
    ${dead(r.v) ? "disabled title=\"історія ще коротша за це вікно\"" : ""}>${r.t}</button>`).join("")}</span>`;
  return { points: range ? all.filter((s) => s.date >= cutoff(range)) : all, seg };
}

const daysInMonth = (ds) => { const p = ds.split("-"); return new Date(+p[0], +p[1], 0).getDate(); };

// Дані для підказок: будуються разом із графіками, читаються проводкою.
let planTip = null;

// Порожніх знімків до появи портфеля (зроблених автоматично о 06:10 ще без
// даних) в архіві не показуємо: записаного в них нічого немає.
function usableSnaps(all) {
  let i = 0;
  while (i < (all || []).length && !snapNonZero(all[i])) i++;
  return (all || []).slice(i);
}

// ---------- картка 2: внесено і скільки бракувало ----------

// Обидві лінії рахуються ВІД ПОЧАТКУ ВІКНА, а не від нуля історії. Доти
// нестача накопичувалась від першого знімка, а факт показував увесь портфель —
// величини різної природи в одних осях, тож пунктир неминуче відривався й
// тиснув масштаб.
//
// ВИРОКУ «БІЛЬШЕ ЧИ МЕНШЕ, НІЖ БРАКУВАЛО» ТУТ НЕМАЄ. У внесеному сидять і
// гроші плану, і відкладене в резерв та цілі, а нестача — лише те, чого бракує
// до мети понад план. Поповнення резерву робило з «менше» «більше», хоч до
// мети не додало нічого. Внесене з потрібним порівнюють «Місяць» і «Рік».
//
// «УСЯ ІСТОРІЯ» — ВІД ПЕРШОГО ЗНІМКА: давніша нестача ніде не записана, і внесене до
// нього порівнювати не було б із чим.
function planCardHTML(ctx, days) {
  const mode = planRange();
  const month = days[days.length - 1].date.slice(0, 7);
  const snaps = mode === "month" ? days.filter((s) => s.date.slice(0, 7) === month)
    : days.slice(days.findIndex(recorded));
  // aria-pressed, а не клас .quiet на НЕактивній: доти активний стан
  // читався із заперечення — і в розмітці, і читачем екрана.
  const btn = (v, t) => `<button data-pref="${RANGE_KEY}" value="${v}" aria-pressed="${mode === v}">${t}</button>`;
  const head = `<h2 class="card-head">
    <span>Внесено і скільки бракувало ${infoBtn("plan")}</span>
    <span class="seg">${btn("month", "місяць")}${btn("all", "уся історія")}</span></h2>`;

  if (snaps.length < 2) {
    return `<div class="card">${head}${empty("", "Для цього періоду ще замало днів. Крива зʼявиться завтра.")}</div>`;
  }
  const dates = snaps.map((s) => s.date);
  // Нестача: кожен день додає суму ТОГО дня ÷ днів у місяці. Зміна мети чи
  // плану впливає лише вперед — минула частина лінії лишається тодішньою, тож
  // злам нахилу означає, що їх змінили. День без знімка — невідомо скільки, а не нуль.
  let acc = 0, anyGap = false;
  const gap = snaps.map((s) => {
    if (!recorded(s)) return null;
    const t = s.month_target_uah || 0;
    if (t > 0) anyGap = true;
    acc += t / daysInMonth(s.date);
    return acc;
  });
  // Факт — зовнішні гроші (put: накопичено на кінець дня, нето),
  // відлічені від кінця дня ПЕРЕД вікном. Саме перед, а не від першого
  // дня вікна: інакше поповнення 1-го числа зникало б із місяця, у якому
  // його зроблено. Дня перед вікном немає лише на самому початку історії, а до
  // неї не вносили нічого. Дні йдуть без пропусків, тож за місяць тут рівно
  // стільки, скільки в «Місяці» й на «Сьогодні».
  //
  // Лінія законно йде в мінус: зняття з резерву, отриманий купон чи
  // погашення — це гроші, що вийшли з портфеля назовні. Межа — інструмент
  // (engine/state_flows.go): рахунків застосунок не веде, тож гроші, що
  // повернулись із паперу, уже не «лежать усередині», доки їх не вкладуть
  // знову, — і нова покупка піднімає лінію назад.
  const eve = days[days.indexOf(snaps[0]) - 1];
  const fact = snaps.map((s) => s.put - (eve ? eve.put : 0));

  const series = [{ name: "Внесено", color: "var(--oi-series-invested)", values: fact }];
  // Підпис — «Бракує», а не «План» і не «Треба»: month_target_uah — це нестача
  // понад план за даними ТОГО дня. «Треба» знімки несуть лише з 0081, і лінія,
  // що посередині міняла б величину, показала б стрибок, якого не було.
  if (anyGap) {
    series.push({
      name: "Бракує до мети, на місяць (як було тоді)",
      color: "var(--oi-series-plan)", values: gap, dash: true,
    });
  }
  planTip = { dates, series, live: snaps.map((s) => !!s.live) };
  const frame = fluid(
    (w, h) => seriesChart(dates, series, { width: w, height: h, label: "Внесено і скільки бракувало" }).svg,
    { cls: "tall", onMount: (box) => wireChartTips(box.closest(".chart-wrap"), planTipHTML) });
  const legend = seriesLegend(series);

  const last = fact[fact.length - 1];
  const verdict = !anyGap ? `Пунктира немає: план сам виводив на мету, або її не задано
      (<a class="lnk" href="${routeFor("policy/strategy/main")}">Політика → Стратегія</a>).` : "";
  const scope = mode === "month" ? "цього місяця" : "за всю історію знімків";
  return `<div class="card">${head}
    <div class="chart-wrap">${frame}<div class="chart-tip" data-tip="plan"></div></div>
    <div class="lg">${legend}</div>
    <div class="sub">Обидві лінії рахуються від початку періоду. Внесено ${scope}: <b>${fmtUAH(last)}</b>. ${verdict}</div>
    <div class="sub-xs">Внесено — гроші, що зайшли в інструменти, резерв і цілі, нето: покупка — плюс,
      отримана виплата чи погашення — мінус, зняття з резерву — мінус.</div>
    ${anyGap ? `<div class="sub-xs">Пунктир — скільки щомісяця бракувало до мети, коли план
      доходу вже враховано, за даними кожного дня. Скільки з потрібного внесено, кажуть «Місяць» і «Рік».</div>` : ""}</div>`;
}

// Блок історії — угорі «Портфеля», одразу під плитками дохідностей:
// дивишся часто, окрема вкладка була б зайвою.
/** Дні від першого запису до сьогодні; порожньо — записів у портфелі ще немає. */
export async function loadSnaps(ctx) {
  const days = await ctx.soft("snapshots?live=1", []);
  snapsCache = usableSnaps(days.filter((s) => recorded(s) && !s.live));
  const first = days.findIndex((s) => s.stand.capital || s.put);
  return first < 0 ? [] : days.slice(first);
}

export function chartBlockHTML(ctx, days) {
  // Остання точка — стан на зараз, а не ранковий знімок: інакше внесене вдень
  // лягало на криву аж завтра. Кеш сторінки скидається будь-яким записом, тож
  // після нової операції крива перечитується сама.
  planTip = null;
  // Чому кривих ще немає, уже сказала картка вище (growth.js).
  if (days.length < 2) return "";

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
  // «По валютах» — бо «Дохідність за фактом» на «Позиціях» — інше число: усі валюти
  // разом. Слова ті самі, що в плиток «XIRR ₴» і «Результат ₴» там же, під «Докладніше».
  const xirrLine = xp.length
    ? `XIRR по валютах: <b>${xp.join(" · ")}</b>`
    : gp.length
      ? `Результат по валютах: <b>${gp.join(" · ")}</b>. Річна ставка (XIRR) зʼявиться, коли
         вкладені гроші попрацюють досить довго: ${age.join(" · ")} днів`
      : `XIRR по валютах зʼявиться, коли буде що міряти`;
  return `${planCardHTML(ctx, days)}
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
  // читався б як запис, якого немає (loadSnaps).
  const snaps = snapsCache;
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


