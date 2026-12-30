// Картка прогнозу: скільки треба вносити щомісяця, щоб дійти до цілі.
//
// Заголовок нарешті означає те, що каже. Доти головним числом тут була
// НЕСТАЧА понад план, і саме воно ж стояло у вердикті «Плану» під написом
// «До цілі бракує ще» — одне значення, дві назви, один екран. Тепер
// картка показує ТРЕБА (усю суму з нуля), а нестача лишається вердикту.
//
// Живе окремим модулем, бо потрібна двом розділам одразу — «Огляду»
// (коротко, як орієнтир) і «Плану» (у повному оточенні проєкцій).
// Доки вона була методом, обидва розділи малювали її НЕЗАЛЕЖНО, і будь-яка
// правка формулювання мала шанс поїхати лише в одному з них.

import {
  esc, curSym, dayMonth, humanMonths, monthYear, monthYearGen, pct, uah0, uah2 as fmtUAH,
  TODAY_FX,
} from "../format.js";
import { infoBtn } from "../info.js";
import { routeFor } from "../routes.js";
import { empty, progressBar } from "../components.js";
import { contribTriad, planLine, shareOfNeed } from "../contrib.js";
import { goalNativeNote } from "./capital-milestones.js";

// Віяло розкидає ПОТРІБНИЙ ВНЕСОК, а не суму на дедлайн: щойно внесок
// підбирається під ціль, сума на дедлайн у всіх сценаріях однакова —
// це і є ціль. Корисне натомість те, скільки ціль КОШТУЄ щомісяця за
// різного ринку.
//
// Верстка: спершу вилка «від і до» одним великим числом, бо саме вона
// відповідає на «наскільки це реально». Далі рядки з допущеннями, з
// яких прибрано все, що в них однакове: сьогоднішні ставки в усіх
// рядках ті самі, тож вони винесені в шапку один раз, а в рядках
// лишились тільки довгострокові. Смужки в ринкових рядках прибрано —
// 72/85/100% візуально майже не відрізнялись і лише додавали шуму.
//
// Старий бекенд required_monthly у рядках не надсилає — тоді лишаємо
// попередній вигляд (сума на дедлайн), щоб картка не показувала порожньо.
/** Звідки сьогоднішня ставка рукава — словами (SleeveRow.rate_source).
 *  Ставку бере бекенд (sleeveFactory.startRate): свіже розміщення Мінфіну,
 *  а без нього — дохідність куплених паперів чи купон довідника. Без
 *  підпису «15,65 %» читалось би як обіцянка портфеля, а це ринок. */
export function rateSourceLabel(c) {
  switch ((c || {}).rate_source) {
  case "auction": return `аукціон${c.rate_date ? ` ${dayMonth(c.rate_date)}` : ""}`;
  case "portfolio": return "за купленими паперами";
  case "directory": return "середній купон довідника";
  default: return "";
  }
}

const goalEta = (r) => (r.goal_months === -1 ? "вже досягнуто"
  : r.goal_months > 0 ? monthYear(r.goal_date)
    : "не досягається за 60 років");

export function goalsHTML(ctx) {
  const s = ctx.summary || {};
  const f = s.forecast;
  if (!f || !(f.rows || []).length) {
    return `<div class="card" id="fcCard"><h2>Скільки треба вносити</h2>${empty(
      "",
      `Задай мету капіталу й дедлайн — і тут зʼявиться, скільки треба відкладати щомісяця за
       песимістичного, реалістичного й оптимістичного сценаріїв.`,
      { href: routeFor("policy/strategy/main"), label: "Задати мету капіталу" })}</div>`;
  }
  // Доларового вигляду тут немає навмисно. Внески ти платиш гривнею —
  // про це каже й підказка картки, — а суми вже приведені до
  // сьогоднішньої купівельної спроможності. Друге перетворення поверх
  // першого давало число, з яким нічого не зробиш. Питання «скільки це
  // в доларах» лишилось, але воно про НАЯВНИЙ капітал, і на нього
  // відповідає плитка на «Огляді».
  const money = (v) => fmtUAH(v);
  const goal = f.goal_amount || 0;
  const hist = Number(s.actual_months || 0);
  const t = contribTriad(ctx);
  const asPayment = t.hasGoal;
  // Внески лишаються в гривні навіть у доларовому вигляді: відкладаєш
  // ти гривні, і рішення про суму приймаєш теж у гривнях.
  //
  // Ринкові рядки показують ТРЕБА — усю суму з нуля, — а не нестачу понад
  // план. Доти заголовок «Скільки треба вносити» стояв над другим, і те
  // саме число водночас звалось «До цілі бракує ще» у вердикті двома
  // екранами вище. required_total_monthly з'явилось саме щоб це розвести;
  // старий бекенд його не надсилає, і тоді contribTriad чесно віддає
  // null, а не підставляє нестачу під чужим написом.
  const payOf = (r) => (r.key === "actual"
    ? r.contrib_monthly
    : r.required_total_monthly) || 0;
  const market = f.rows.filter((r) => r.key !== "actual");
  const actual = f.rows.find((r) => r.key === "actual");
  const real = market.find((r) => r.key === "realistic") || {};
  const need = payOf(real);
  const COLOR = { optimistic: "var(--oi-optimistic)", realistic: "var(--oi-realistic)",
    pessimistic: "var(--oi-pessimistic)" };
  // Планові суми — без копійок: у числі «134 218,50 ₴/міс» дробова
  // частина не несе рішення, а заважає порівнювати рядки поглядом.
  // Символ — із валюти звітності (uah0), як і скрізь.
  const pay = (v) => uah0(v);
  const goalFmt = (v) => pay(v);

  // Вилка — головне число блока.
  let range = "";
  if (asPayment && market.length) {
    const vals = market.map(payOf).filter((v) => v > 0).sort((a, b) => a - b);
    if (vals.length) {
      range = `<div class="mb">
        <div class="val">${Math.round(vals[0]).toLocaleString("uk")} — ${pay(vals[vals.length - 1])}<span class="unit">/міс</span></div>
        ${need > 0 ? `<div class="muted fine mt-xs">найімовірніше ${pay(need)}/міс</div>` : ""}
      </div>`;
    }
  }

  // Довгострокові ставки — єдине, чим рядки відрізняються. Вони
  // НОМІНАЛЬНІ, а знецінення поруч — окремий множник сценарію: саме
  // тому обидва й показано в одному рядку.
  const termRates = (r) => (r.by_currency || []).map((c) =>
    c.rate_terminal_pct && Math.abs(c.rate_terminal_pct - c.rate_pct) > 0.05
      ? `${curSym(c.currency)} →${pct(c.rate_terminal_pct)}`
      : `${curSym(c.currency)} ${pct(c.rate_pct)}`).join(" · ");

  const marketRows = market.map((r) => {
    const val = asPayment ? payOf(r) : (r.amount || 0);
    // Позначки «найімовірніше» тут немає: її вже сказано у вилці вище,
    // а реалістичний рядок і так виділений кольором.
    return `<div class="mb-sm">
      <div class="kv">
        <span class="tone" style="--oi-c:${COLOR[r.key] || "inherit"}">${esc(r.label)}</span>
        <span><b>${asPayment ? pay(val) + "/міс" : money(val)}</b></span>
      </div>
      <div class="muted fine-xs mt-xs">${termRates(r)} номінальних · гривня слабшає ${pct(r.devaluation_pct)}/рік</div>
    </div>`;
  }).join("");

  // Два рядки покриття — ПЛАН і ФАКТ — на ОДНОМУ знаменнику: скільки з
  // потрібного дає кожен. У цьому й сенс усієї перебудови: доти план і
  // факт міряли різними лінійками (та й та, що була, показувала нестачу,
  // а не потребу), тож порівняти їх поглядом не виходило.
  //
  // Наслідок, який варто розуміти: надрукований відсоток ФАКТУ ВПАВ
  // проти попередніх версій — не тому, що ти став вносити менше, а тому,
  // що знаменник виріс із нестачі до всієї потрібної суми.
  const coverRow = (label, value, color, extra = "") => {
    const share = shareOfNeed(value, need);
    return `<div class="rule-top">
      <div class="kv">
        <span>${label}</span>
        <span><b>${pay(value)}/міс</b>${share != null
    ? ` <span class="t-info">— ${share.toFixed(0)}% від потрібного</span>` : ""}</span>
      </div>
      ${share != null ? progressBar(share, { color, cls: "mt-sm" }) : ""}
      ${extra}
    </div>`;
  };

  const planBlock = t.hasPlan
    ? coverRow(`За планом <span class="muted fine">джерела доходу</span>`,
      t.plan, "var(--oi-series-invested)")
    : "";

  // Міряється лише те, що йде в папери: відкладене в резерв і цілі до мети
  // капіталу не наближає, і відсоток від усього темпу обіцяв би зайве.
  let actualBlock = "";
  if (actual) {
    const rest = t.actual - t.invest >= 1
      ? `<div class="muted fine-xs mt-xs">усього відкладаєш ${pay(t.actual)}/міс, решта йде в резерв і цілі</div>` : "";
    actualBlock = coverRow(
      `За фактом у папери ${hist > 0 ? `<span class="muted fine">за ${humanMonths(hist)} історії</span>` : ""}`,
      payOf(actual), "var(--oi-info)",
      `${rest}<div class="muted fine-xs mt-xs">на дедлайн ${goalFmt(actual.amount)}${
        goal > 0 ? ` — ${(actual.goal_pct || 0).toFixed(1)}% мети` : ""} · за цим темпом мета ${goalEta(actual)}</div>`);
  } else {
    actualBlock = `<div class="muted fine rule-top">За пів року нових грошей не додалось, тож
      прогнозу за фактом немає.</div>`;
  }

  // «Якщо дохідність збережеться» — не четвертий ринок, а інше припущення,
  // тому стоїть під рискою й у вилку не входить. Ставки тут свої, тож
  // повторюються в рядку цілком: шапка каже про аукціон.
  const h = f.hold;
  const holdBlock = h ? `<div class="rule-top">
      <div class="kv">
        <span>${esc(h.label)}</span>
        <span><b>${asPayment ? `${pay(payOf(h))}/міс` : money(h.amount || 0)}</b></span>
      </div>
      <div class="muted fine-xs mt-xs">${(h.by_currency || []).map((c) =>
    `${curSym(c.currency)} ${pct(c.rate_pct)} (${rateSourceLabel(c)})`).join(" · ")} — без сповзання · гривня слабшає ${pct(h.devaluation_pct)}/рік</div>
      ${asPayment && actual ? `<div class="muted fine-xs mt-xs">за фактичним темпом на дедлайн ${goalFmt(h.amount)} — ${
    (h.goal_pct || 0).toFixed(1)}% мети · мета ${goalEta(h)}</div>` : ""}
      ${!asPayment && actual ? `<div class="muted fine-xs mt-xs">за фактичним темпом, а рядки вгорі — ${
    planLine(t)}</div>` : ""}
    </div>` : "";

  // Сьогоднішні ставки однакові в усіх рядках — кажемо їх один раз тут.
  const nowRates = (real.by_currency || []).map((c) => {
    const src = rateSourceLabel(c);
    return `${curSym(c.currency)} ${pct(c.rate_pct)}${src ? ` (${src})` : ""}`;
  }).join(" · ");
  const head = `<div class="sub">${
    asPayment && goal > 0 ? `щоб дійти до ${goalFmt(goal)}${goalNativeNote(ctx)} до ${monthYearGen(f.date)}` : `на ${monthYear(f.date)}`
    } · через ${humanMonths(f.months)}</div>
    ${nowRates ? `<div class="sub-xs">сьогодні номінальні ставки: ${nowRates}${
      f.glide_years > 0 ? ` → сповзають до довгострокових за ${humanMonths(Math.round(f.glide_years * 12))}` : ""}</div>` : ""}
    <div class="sub-xs">Суми — ${TODAY_FX}: знецінення гривні вже враховане всередині
      моделі, тож із сьогоднішніми витратами їх можна порівнювати прямо.</div>`;
  // Самі важелі стоять у «Політиці», поруч із припущеннями, які вони крутять;
  // питання ж виникає тут.
  const levers = ((s.sensitivity || {}).rows || []).length
    ? `<div class="sub-xs mt-sm"><a class="lnk" href="${routeFor("policy/assumptions/main/levers")}">Що
      зрушить мету</a> — внесок, ставка, курс і дедлайн по одному.</div>` : "";
  return `<div class="card" id="fcCard"><h2 class="h-row">
    <span>${asPayment ? "Скільки треба вносити" : "Скільки буде на дедлайн"} ${infoBtn("forecast")}</span></h2>
    ${head}${range}${marketRows}${holdBlock}${planBlock}${actualBlock}${levers}</div>`;
}

// ---------- «Що як»: який важіль наскільки зрушує ціль ----------
//
// Продовження картки прогнозу, а не її заміна. Та каже «за фактом
// покривається 9%» і зупиняється; ця відповідає на питання, з яким після
// цього лишається читач.
//
// Рядки НЕ сортуються «найкращий зверху» і не мають позначки
// «рекомендовано»: у коді записано «Це інструмент, не порада», і половина
// важелів (ставка, знецінення) від людини взагалі не залежить. Групи
// стоять у сталому порядку — спершу те, що людина рухає сама, потім
// погода, потім самі умови задачі.

// Підпис важеля будується ТУТ, а не в бекенді: документ несе числа й
// ключ, як RebalanceRow. Інакше форматування жило б у двох місцях.
const LEVER_GROUP = [
  // Перша група — ті самі два важелі в ОДНАКОВИХ кроках, і стоїть вона
  // першою навмисно. Решта картки рухає внесок множниками, а ставку
  // пунктами; з такої пари неможливо прочитати, що сильніше, — а це й є
  // питання, заради якого сюди приходять. Тут кроки співмірні, тож
  // порівняння читається прямо з двох сусідніх рядків.
  ["step", "Однаковий крок", "що сильніше — відкладати більше чи знайти дохідніше"],
  ["contrib", "Внесок", "єдине, що ти рухаєш сам"],
  ["rate", "Ставка", "куди прийде довгострокова"],
  ["deval", "Знецінення", "як швидко слабшає гривня"],
  ["deadline", "Дедлайн", "коли саме ти чекаєш на мету"],
  ["goal", "Мета", "скільки з неї вже покривається"],
];

// Як прочитати зсув рядка. Множник для внеску й цілі, п.п. для ринку,
// місяці для дедлайну — заповнене рівно одне.
function leverShift(r) {
  if (r.delta_uah) return `+${uah0(r.delta_uah)}/міс`;
  if (r.factor) return `×${String(r.factor).replace(".", ",")}`;
  if (r.delta_pp) return `${r.delta_pp > 0 ? "+" : "−"}${Math.abs(r.delta_pp)} п.п.`;
  if (r.delta_months) return `${r.delta_months > 0 ? "+" : "−"}${Math.abs(r.delta_months)} міс`;
  return "";
}

// Величина після зсуву — у своїй одиниці. Одиницю знає лише важіль, тож
// вибір тут, а не у форматері. У ставки такої величини немає: рукавів кілька, і
// сервер шле там той самий зсув — рядок двічі казав «+3 п.п.».
//
// Гривневі важелі читають value_uah, а не value: value — float змішаних
// одиниць, і у валюту звітності бекенд перекладає лише грошове поле поруч
// (schema 3). Старіший бекенд value_uah не шле — тоді лишається value.
function leverValue(r) {
  const amt = r.value_uah != null ? r.value_uah : r.value;
  switch (r.lever) {
    // Від нуля зсув і є внеском: два однакові числа поруч — зайве.
    case "contrib": case "step_contrib": return amt === r.delta_uah ? "" : `${uah0(amt)}/міс`;
    case "step_rate": return "до дохідності";
    case "deval": return `${pct(r.value)}/рік`;
    case "deadline": return humanMonths(r.value);
    case "goal": return uah0(amt);
    default: return "";
  }
}

// Коли ціль буде досягнута. Нуль означає «не досягається за 60 років» —
// саме так, а не «0 місяців»: різниця між «нескоро» й «негайно»
// протилежна, і плутати їх не можна.
function goalWhen(months, date) {
  if (months === -1) return "вже";
  if (months > 0) return monthYear(date);
  return "не досягається";
}

/** Внески, міряні часткою потрібного (state_sensitivity.go): так сервер
 *  відповідає, коли в папери майже нічого не йде й «×2» нічого не каже. */
export const idleRows = (s) =>
  ((s || {}).rows || []).filter((r) => r.lever === "contrib" && !r.factor);

/** «У папери зараз не йде нічого» — початок і тут, і під метою (plan-cards.js). */
export const idleText = (s) => (s.base_contrib_uah > 0
  ? `У папери зараз іде лише ${uah0(s.base_contrib_uah)}/міс.` : "У папери зараз не йде нічого.");

export function sensitivityHTML(ctx) {
  const s = (ctx.summary || {}).sensitivity;
  if (!s || !(s.rows || []).length) return "";
  const baseWhen = goalWhen(s.base_goal_months, s.base_goal_date);
  const idle = idleRows(s).length > 0;
  const base = idle ? idleText(s) : `Один вхід за раз, ${s.base_from === "actual"
    ? "від фактичного темпу в папери" : "від планового внеску"} ${uah0(s.base_contrib_uah)}/міс.`;

  const groups = LEVER_GROUP.map(([key, title, why]) => {
    // «Однаковий крок» збирає ДВА ключі — це одна група з двох рядків,
    // які й треба читати поруч.
    const rows = key === "step"
      ? s.rows.filter((r) => r.lever === "step_contrib" || r.lever === "step_rate")
      : s.rows.filter((r) => r.lever === key);
    if (!rows.length) return "";
    const items = rows.map((r) => {
      const when = goalWhen(r.goal_months, r.goal_date);
      // Стрілка лише там, де є що порівнювати: для дедлайну місяць
      // досягнення навмисно базовий, тож рухається сама сума.
      const moved = r.goal_months !== s.base_goal_months;
      return `<div class="kv mb-xs">
        <span><b>${esc(leverShift(r))}</b> <span class="muted fine">${esc(leverValue(r))}</span></span>
        <span class="ta-r">
          ${moved ? `<b>${esc(when)}</b>` : `<span class="muted">${esc(when)}</span>`}
          <span class="muted fine-xs"> · ${(r.goal_pct || 0).toFixed(0)}% мети</span>
        </span>
      </div>`;
    }).join("");
    return `<div class="mb">
      <div class="sub-xs mb-xs"><b>${esc(title)}</b> · ${
      esc(key === "contrib" && idle ? "чверть, половина й усе, що треба для мети" : why)}</div>
      ${items}</div>`;
  }).join("");

  return `<div class="card"><h2 class="h-row" id="levers"><span>Що зрушить мету ${infoBtn("sensitivity")}</span></h2>
    <div class="sub">${base}
      Зараз мета ${esc(baseWhen)} — ${(s.base_goal_pct || 0).toFixed(0)}% на дедлайн.</div>
    <div class="sub-xs mb">Це наслідки припущень, а не поради: рядки не
      відсортовані «найкращий зверху», і половина з них — ставка й знецінення — від тебе не
      залежить узагалі.</div>
    ${groups}</div>`;
}

