// Маршрут грошей — куди піде те, що ще тільки прийде.
//
// Сторінка відповідає на питання, яке доти ставилось головою й лише заднім
// числом: «прийшов купон — куди його». Застосунок знав відповідь ще до
// того, як гроші прийшли (розклад виплат + політика + рейтинг), і мовчав
// рівно тому, що ніхто не спитав.
//
// ЖОДНОГО ЧИСЛА ТУТ НЕ РАХУЄТЬСЯ. Усе приходить із GET /api/route — навіть
// суми в колонці «Куди піде» беруться готовими рядками розкладки, а не
// складаються тут. Перша нога маршруту при цьому байт у байт дорівнює
// POST /api/allocate на ту саму суму, і це закріплено тестом на бекенді.
//
// КОЛОНКА «КУДИ ПІДЕ» — НЕ ДРУГА КОПІЯ ТАБЛИЦІ КРОКІВ (linesHTML в
// allocate.js). Та відповідає на «що саме купити»: кількість, ціна кроку,
// реальна дохідність, кнопка в план. Ця — на «куди пішли гроші цієї
// події»: назва й сума, стовпчиком усередині комірки. Повна таблиця
// всередині комірки таблиці нечитабельна, а урізати linesHTML до двох
// колонок означало б зробити з неї щось третє. Там, де питання таки те
// саме — у модалці «Прийшло», — кроки показує саме linesHTML: кнопка
// відкриває звичайну розкладку, а не свою копію.
//
// КНОПКА «ОТРИМАНО» — ЛИШЕ В НОГИ, ЧИЙ ДЕНЬ БЛИЗЬКО. Учорашню виплату
// domain.Arrived уже вважає отриманою, тож у маршруті її немає; далі ніж за
// тиждень наперед гроші прийти ще не могли. Хто саме її має — markable нижче.
//
// ЧОМУ ЦЕ ОКРЕМА СТОРІНКА, А НЕ КОЛОНКА В «КАЛЕНДАРІ ВИПЛАТ». Зернистість
// рядка різна: у календарі рядок — одна виплата, тут — один ГОРЩИК, що
// може зібратись із трьох виплат і двох місяців. Час різний: календар має
// архів і відмітки «отримано», маршрут дивиться лише вперед. Джерело
// різне. Звести їх в одну таблицю означало б поставити в один список два
// різні знаменники — рівно та помилка, проти якої написана шапка
// buildSchedule.
//
// РІК — ДВАНАДЦЯТЬМА РЯДКАМИ. Ніг буває під сімдесят, і таблиця з них була
// сторінкою на вісім екранів, де половина рядків — менша за десять доларів.
// Місяць стоїть одним рядком: скільки надійде, смуга «куди» й два найбільші
// призначення; самі ноги — в розкритті, жодної не викинуто. Відкриті зразу
// перший місяць і ті, де є що натиснути.
//
// ЩО СТОЇТЬ ПІД МІСЯЦЯМИ І ЧОМУ ЦЕ НЕ ДРІБНИЦЯ. Порядок і ціна тут
// СЬОГОДНІШНІ: майбутнього НКД, майбутніх аукціонних рівнів і майбутнього
// довідника НБУ ми не знаємо. Сказати це зобов'язана саме сторінка —
// перелік із датами 2027 року інакше читався б як прогноз цін, яким він
// не є й бути не може. Решта пояснень — за «i».

import { esc, uah0 as fmtUAH, dayMonth, monthShort, monthYear, dayShift } from "../format.js";
import { opsGrid } from "../grid.js";
import { kindPill, empty, legend } from "../components.js";
import { infoBtn } from "../info.js";
import { routeFor } from "../routes.js";
import { PAY_NEAR_DAYS, KIND_GROUP } from "../constants.js";
import { disclosure, wireDisclosures } from "../disclosure.js";
import { splitStrip, groupColor, GOALS } from "./balancer.js";
import { refSuggest, wireSuggest } from "../refs.js";
import { openEdit, failed } from "../forms.js";
import { openAllocate } from "./allocate.js";

// Папери, які людина обрала сама, по ногах: ключ — дата|рахунок|валюта|надходження
// (той самий routeKey, за яким бекенд упізнає ногу), значення — ISIN.
//
// У ПАМʼЯТІ СТОРІНКИ, а не в базі, і це не тимчасове рішення. Маршрут —
// вигляд, а не стан: вибір живе, доки людина дивиться й вирішує. Модуль
// переживає ctx.reload() так само, як список reinvest у now-view.js;
// перезавантаження вкладки його стирає — і це правильно: вибір, який
// пережив би день, читався б як рішення, якого ніхто не записував.
const picks = new Map();

function legKey(leg) {
  return `${leg.date}|${leg.broker}|${leg.currency}|${leg.ref || leg.label}`;
}

// Шлях запиту з вибором. Кожна нога — свій параметр pick: бекенд читає їх
// усі й перераховує ноги В ПРОХОДІ, бо інший папір — інший залишок, і він
// їде далі в наступні ноги того самого рахунку.
function routePath() {
  if (!picks.size) return "route";
  const q = [...picks].map(([k, isin]) =>
    "pick=" + encodeURIComponent(isin + "|" + k));
  return "route?" + q.join("&");
}

// Чи є в нозі рядок ОВДП, який можна замінити, — і чи нога досить близько.
// На нозі через пів року вибір був би вибором сьогоднішньої ціни на липень:
// ціна кроку тут сьогоднішня, і лише найближчі тридцять днів (те саме
// «скоро», що в черги задач) вона ще щось означає. Межа — порівнянням
// рядків дат ISO; арифметики грошей тут немає.
const PICK_DAYS = 30;
function pickable(leg, today) {
  if (!(leg.lines || []).some((l) => l.kind === "bond")) return false;
  const d = new Date(today);
  d.setDate(d.getDate() + PICK_DAYS);
  return leg.date <= d.toISOString().slice(0, 10);
}

// Основа надходження — підписом, і ТІЛЬКИ коли вона не «портфель це винен».
//
// Позначати кожен рядок означало б написати «зобовʼязання» двадцять разів
// поспіль і сховати за цим три рядки, які справді інші. Тому підпис несе
// виняток, а правило назване за «i» — інакше відсутність позначки читалась
// би як «невідомо».
//
// «Різні основи» замість колишнього «оцінка + зобовʼязання»: відколи в
// маршруті є й плановий дохід, у горщику можуть зійтися будь-які дві з
// трьох, і стара пара називала б одну з комбінацій неправдиво. Яка саме
// пара зійшлась, видно з ніг, що в цей горщик привели.
const BASIS = {
  estimate: "оцінка",
  plan: "план",
  mixed: "різні основи",
};

// Куди підуть гроші однієї ноги — стовпчиком, а не вкладеною таблицею.
//
// Подушка першим рядком, і це не оформлення: вона й у розкладці забирає
// своє першою, тож інший порядок тут суперечив би самому обчисленню.
function destHTML(leg) {
  const rows = [];
  if (leg.reserve && leg.reserve.amount_uah > 0) {
    rows.push(`<div class="fine">${kindPill("reserve")}
      <b>${fmtUAH(leg.reserve.amount_uah)}</b></div>`);
  }
  // Борг — ДРУГИМ, між подушкою й цілями: рівно там, де він стоїть у
  // розкладці. Довго цього рядка не було взагалі, хоч вирізка рахувалась і
  // приїжджала в нозі: гроші йшли в борг, а колонка показувала подушку,
  // цілі, папери й «Лишиться» менше за суму — без пояснення.
  // Цілі — ДРУГИМИ, за подушкою й перед паперами: так само, як у самому
  // обчисленні. Вирізки боргу між ними більше немає — маршрут не веде
  // гроші в дострокове погашення (довід — у engine/allocate.go).
  for (const g of leg.goals || []) {
    rows.push(`<div class="fine">${kindPill("goal")} ${esc(g.name)}
      — <b>${fmtUAH(g.amount_uah)}</b></div>`);
  }
  for (const l of leg.lines || []) {
    // Обраний папір підписаний: без позначки вибір і порада виглядали б
    // однаково, і людина не знала б, що тут є що скидати.
    rows.push(`<div class="fine">${kindPill(l.kind)} ${esc(l.label)}
      — <b>${fmtUAH(l.total_uah)}</b>${l.picked
  ? ` <span class="fine-xs muted">твій вибір</span>` : ""}</div>`);
  }
  // Поза цільовими частками — не призначення, а гроші, які людина лишила
  // собі (частки видів у сумі менші за сотню). Рядком, бо доти вони просто
  // зникали: «Разом» показувало більше, ніж колонки поруч у сумі.
  if (leg.free_uah > 0) {
    rows.push(`<div class="fine muted">поза частками — <b>${fmtUAH(leg.free_uah)}</b></div>`);
  }
  // Скільки СПРАВЖНІХ призначень набралось — рахується тут, до причин: далі
  // rows росте й від них теж, а питання «чи взяв хтось хоч щось» стосується
  // лише грошей. «Поза частками» до них не належить.
  const took = rows.length - (leg.free_uah > 0 ? 1 : 0);
  // Чому подушки в цьому рядку немає, хоч стеля місяця ще не добрана.
  // Причина одна — політика «Резерв наповнювати», — і без неї зникла
  // вирізка читалась би як поломка. Стоїть ПІСЛЯ призначень: спершу куди
  // гроші пішли, потім куди не пішли й чому.
  if (leg.reserve_skip_why) {
    rows.push(`<div class="fine-xs t-warn">${esc(leg.reserve_skip_why)}</div>`);
  }
  if (leg.goals_skip_why) {
    rows.push(`<div class="fine-xs t-warn">${esc(leg.goals_skip_why)}</div>`);
  }
  // Причина порожнечі потрібна й тоді, коли комірка НЕ порожня.
  //
  // «Цілі тут свого не беруть» пояснює цілі — і тільки їх, — а чому не
  // сталося решти, каже розкладка (note або rest_why). Доки внесок у
  // пенсійний брав будь-яку копійку, таких ніг не бувало взагалі: рядок
  // був завжди. Відколи в нього є поріг (allocMinCutUAH), нога без жодного
  // призначення, але з живою причиною про ЩОСЬ ІНШЕ, стала звичайною — і
  // без цього рядка вона мовчала б саме про те, чого людина шукає.
  if (!took) {
    rows.push(`<span class="muted fine-xs">${esc(leg.note || leg.rest_why
      || "нічого цілого не склалось — гроші чекають наступного надходження")}</span>`);
  }
  return rows.join("");
}

// Чи пора відмічати саме цю ногу: кнопка — у ноги, датованої сьогодні або
// найближчим тижнем, доки виплата не позначена. Учорашню виплату застосунок уже
// вважає отриманою (domain.Arrived) — у маршруті її й немає. Але брокер буває
// платить раніше за графік, і доти кнопка стояла рівно в один день — раніше
// гроші вже прийшли, а позначити їх було ніде (ревізія 2026-10-03). Позначене
// наперед датується днем позначки (domain.MarkDays.Arrival).
//
// Оцінка кнопки не має: дивіденд фонду позначати нема чого, його справжній запис
// приходить випискою (тому ref порожній). Планова нога теж: її відмічають у
// чеклисті плану (plan/receipts), а не статусом виплати, — «Отримано» писало б не
// в ту таблицю, тож замість кнопки дорога туди, де відмітка справді живе.
const markable = (leg, from) => (leg.ref
  ? leg.date <= dayShift(from, PAY_NEAR_DAYS)
  : leg.basis === "plan" && leg.date === from);

// «Закріпити» (рядок у план купівель) пішло разом із планом (ревізія
// 2026-10-03); «Інший папір» лишився — це вигляд.
function actHTML(leg, from) {
  if (markable(leg, from)) {
    return leg.ref
      ? `<button class="sm" data-arrived="${esc(String(leg.id))}">Отримано</button>`
      : `<a class="lnk fine-xs" href="${routeFor("plan/inflow/main")}">відмітити в плані</a>`;
  }
  return pickable(leg, from)
    ? `<button class="sm quiet" data-pick="${esc(String(leg.id))}">Інший папір</button>` : "";
}

// legs — ноги місяця з НАСКРІЗНИМ номером (id): за ним кнопки шукають ногу в
// doc.legs, і номер усередині місяця позначив би отриманою чужу виплату.
function legsHTML(doc, legs) {
  return opsGrid({
    cols: [
      {
        key: "when", label: "Коли",
        cell: (leg) => `${esc(dayMonth(leg.date))}
          <div class="fine-xs muted">${esc(leg.label)}${leg.broker === "—" || leg.label.includes(leg.broker)
  ? "" : " · " + esc(leg.broker)}</div>`,
      },
      {
        key: "inflow", label: "Надійде", num: true,
        // Саме надійде, а не весь горщик: сказати «надійде 2 405 ₴», коли
        // банк переказує 1 010 ₴, а решта чекала з минулого разу, було б
        // неправдою про виписку. Обидва числа стоять поруч і підписані.
        cell: (leg) => fmtUAH(leg.inflow_uah)
          + (BASIS[leg.basis]
            ? `<div class="fine-xs t-warn">${esc(BASIS[leg.basis])}</div>` : "")
          + (leg.principal_uah > 0
            ? `<div class="fine-xs muted">з них тіло ${fmtUAH(leg.principal_uah)}</div>` : "")
          // Чому число менше за нараховане. Приходить готовим рядком: різниця
          // між рентою й решткою рахується на бекенді, як і все інше тут.
          + (leg.inflow_why
            ? `<div class="fine-xs muted">${esc(leg.inflow_why)}</div>` : "")
          + (leg.carry_in_uah > 0
            ? `<div class="fine-xs muted">+ ${fmtUAH(leg.carry_in_uah)} з попереднього</div>`
            : ""),
      },
      { key: "pot", label: "Разом", num: true, cell: (leg) => fmtUAH(leg.amount_uah) },
      { key: "dest", label: "Куди піде", cell: destHTML },
      {
        key: "rest", label: "Лишиться", num: true,
        cell: (leg) => (leg.rest_uah > 0
          ? fmtUAH(leg.rest_uah)
            + `<div class="fine-xs muted">чекає наступного надходження</div>`
          : ""),
      },
      {
        key: "acts", label: "", cls: "row-actions nowrap",
        cell: (leg) => actHTML(leg, doc.from),
      },
    ],
    rows: legs,
    cls: "leg-table",
    caption: "Маршрут грошей: коли надійде, скільки, куди піде і що лишиться",
  });
}

// Кольори й назви призначень — ті самі, що в «Балансирі». «Чекає» — не
// призначення, а гроші, яким до цілого паперу ще бракує.
const FREE = { label: "Поза частками", color: "var(--oi-border-strong)" };
const REST = { label: "Чекає наступного", color: "var(--oi-muted)" };
const shareLook = (key) => ({ goals: GOALS, free: FREE })[key]
  || { label: KIND_GROUP[key], color: groupColor(key) };

/** Рік по місяцях: рядок зі смугою, ноги — в розкритті. Суми рядка складає
 *  сервер (totals), тут лише вигляд. */
function monthsOfRouteHTML(doc) {
  const legs = doc.legs.map((leg, i) => ({ ...leg, id: i }));
  const totals = doc.totals || [];
  const keys = [...new Set(totals.flatMap((t) => t.parts.map((p) => p.key)))];
  return legend([...keys.map(shareLook), totals.some((t) => t.rest_uah > 0) && REST])
    + totals.map((t, i) => {
      const own = legs.filter((leg) => leg.date.startsWith(t.month));
      const parts = t.parts.map((p) => ({ ...shareLook(p.key), uah: p.uah }));
      const top = [...parts].sort((a, b) => b.uah - a.uah).slice(0, 2)
        .map((p) => `${p.label} ${fmtUAH(p.uah)}`).join(" · ");
      // Місяць, де вже є що відмітити, памʼятається окремо: згорнутий колись
      // рядок інакше сховав би «Отримано» рівно в той день, коли по нього прийшли.
      const due = own.some((leg) => markable(leg, doc.from));
      return disclosure(`route-${t.month}${due ? "-due" : ""}`, `<div class="route-month">
        <span class="route-when">${esc(monthYear(t.month))}</span>
        <span class="route-sum"><span class="muted fine">надійде</span> <b>${fmtUAH(t.inflow_uah)}</b>${
  t.principal_uah > 0 ? `<span class="muted fine-xs">з них тіло ${fmtUAH(t.principal_uah)}</span>` : ""}</span>
        ${splitStrip([...parts, { ...REST, uah: t.rest_uah || 0 }], "Куди піде")}
        <span class="route-top muted fine">${top || "усе чекає наступного надходження"}</span>
      </div>`, legsHTML(doc, own), "", i === 0 || own.some((leg) => actHTML(leg, doc.from)));
    }).join("");
}

/** Борг на горизонті — місяцями. Не ноги: обовʼязкові платежі вибором не є
 *  і платяться насамперед із доходу, який до портфеля не доходить (довід — у
 *  шапці route.go, «Борг»). Тут видно інше: скільки щомісяця йде повз
 *  портфель, чого тим грошам забракло і де платежів стає менше.
 *
 *  Скільки боргу лишиться, таблиця не каже: це залежить від того, скільки
 *  платити понад обовʼязкове, а маршрут цього не знає. Рахують це «Борги». */
function monthsHTML(doc) {
  const rows = doc.months || [];
  if (!rows.length) return "";
  const any = rows.some((r) => r.debt_due_uah > 0 || r.card_inst_uah > 0 || r.planned_uah > 0);
  if (!any) return "";
  // Колонка планових зʼявляється, лише коли вони є: разова подія стоїть в
  // одному місяці, тож у порожньому портфелі це були б тринадцять нулів.
  const hasPlanned = rows.some((r) => r.planned_uah > 0);
  const hasFromPlan = rows.some((r) => r.debt_from_plan_uah > 0);
  const grid = opsGrid({
    cols: [
      {
        key: "month", label: "Місяць",
        cell: (r) => esc(monthShort(r.month + "-01"))
          + (r.drop_uah > 0
            ? `<div class="fine-xs t-ok">платежів менше на ${fmtUAH(r.drop_uah)}</div>` : ""),
      },
      {
        key: "due", label: "Обовʼязкове", num: true,
        cell: (r) => (r.debt_due_uah + (r.card_inst_uah || 0) > 0
          ? fmtUAH(r.debt_due_uah + (r.card_inst_uah || 0))
            + (r.card_inst_uah > 0
              ? `<div class="fine-xs muted">з картки ${fmtUAH(r.card_inst_uah)}</div>` : "")
            + (r.debt_from_plan_uah > 0
              ? `<div class="fine-xs muted">з портфельних ${fmtUAH(r.debt_from_plan_uah)}</div>` : "")
          : `<span class="muted">—</span>`),
      },
      ...(hasPlanned ? [{
        key: "planned", label: "Планові витрати", num: true, prio: 2,
        cell: (r) => (r.planned_uah > 0
          ? `<span title="разова витрата з картки: у ноги не входить, бо гроші не
              портфельні, але цього місяця по картці вдарить">${fmtUAH(r.planned_uah)}</span>`
          : `<span class="muted">—</span>`),
      }] : []),
      { key: "plan", label: "План місяця", num: true, prio: 3, cell: (r) => fmtUAH(r.plan_uah) },
    ],
    rows,
    caption: "Борг на горизонті: обовʼязкові платежі, планові витрати, план місяця",
  });
  return `<div class="card"><h2 class="h-row">Борг на горизонті ${infoBtn("route")}</h2>
    <div class="note">Обовʼязкові платежі${hasPlanned ? " й планові витрати з картки" : ""} за
      місяцями. ${hasFromPlan
    ? `Спершу їх платять із грошей, що до портфеля не доходять. «З портфельних» — скільки
      тих грошей забракло: на стільки менший план місяця, а з ним і ноги вище.`
    : "Їх платять із грошей, що до портфеля не доходять, тож у маршруті вище їх немає."}${
  hasPlanned ? ` «Платежів менше» — лише про борги: разова витрата нічого не закриває, вона
      просто минає.` : ""}
      Скільки боргу лишиться й коли він скінчиться —
      <a class="lnk" href="${routeFor("plan/debts/plan")}">План → Борги</a>.</div>
    ${grid}</div>`;
}

/** Маршрут грошей: кожне майбутнє надходження й те, куди воно веде. */
export async function renderRoute(ctx, main) {
  let doc;
  try {
    doc = await ctx.api("GET", routePath());
  } catch (err) {
    // Вибір, який бекенд відкинув (папір погашений або без графіка), не
    // має права погасити всю таблицю: відмова показується дослівно, вибір
    // скидається, і маршрут малюється без нього. Скидаються всі, а не
    // винний: відповідь не каже, котрий саме, а вгадувати тут гірше, ніж
    // попросити обрати ще раз.
    if (picks.size) {
      picks.clear();
      ctx.toast(String(err.message || err), false);
      return renderRoute(ctx, main);
    }
    // Своя помилка лишається своєю: вище вже намальований вердикт плану, і
    // стерти його заради однієї таблиці означало б погасити сторінку цілком.
    // Той самий прийом, що в renderCalendar.
    main.insertAdjacentHTML("beforeend", `<div class="card"><h2>Маршрут грошей</h2>
      <div class="muted">Маршрут не завантажився: ${esc(err.message || err)}</div></div>`);
    return;
  }
  // Вибір на ногу, якої більше немає, — застарілий і зникає мовчки, інакше
  // параметр їхав би в кожному запиті, не міняючи нічого.
  const live = new Set((doc.legs || []).map(legKey));
  for (const k of [...picks.keys()]) if (!live.has(k)) picks.delete(k);

  const body = (doc.legs || []).length
    ? monthsOfRouteHTML(doc) + `
      <div class="sub-xs">Ціни й порядок порад — сьогоднішні: це не прогноз цін. Виплати по датах, без
        призначень —
        <a class="lnk" href="${routeFor("plan/payouts/main")}">Календар виплат</a>.</div>`
    : empty("Маршрут порожній", doc.note
      || "До горизонту портфель нічого не винен сам собі.");

  const card = `<div class="card">
    <h2 class="card-head"><span>Маршрут грошей ${infoBtn("route")}</span>
      <span class="muted fine-xs">до ${esc(dayMonth(doc.to))}</span></h2>
    <div class="note">Скільки надійде за місяць — від портфеля й за планом доходу — і куди це піде за
      <b>твоєю</b> політикою. Дрібне чекає, доки не набереться на цілий папір.</div>
    ${body}</div>${monthsHTML(doc)}`;
  main.insertAdjacentHTML("beforeend", card);
  wireDisclosures(main);

  // «Прийшло» — дві дії одним рухом, і порядок між ними значущий.
  //
  // Спершу відмітка: доки її немає, domain.Arrived не кладе ці гроші на
  // рахунок, а розкладка рахується від документа, який їх не бачить. Потім
  // модалка — уже на свіжому стані, з рядком про те, куди вів маршрут.
  //
  // Розкладка тут НЕ береться готовою з ноги, хоч вона в нозі й лежить:
  // маршрут будувався до відмітки, і між двома числами могла минути доба.
  // Нога передається як `routed` — щоб було видно, куди вело, — а рішення
  // ухвалюється за щойно порахованим. Показати старе замість нового
  // означало б запропонувати записати вчорашню відповідь.
  main.querySelectorAll("[data-arrived]").forEach((b) =>
    b.addEventListener("click", async () => {
      const leg = (doc.legs || [])[Number(b.dataset.arrived)];
      if (!leg) return;
      b.disabled = true;
      try {
        await ctx.api("POST", "payments/status",
          { isin: leg.ref, pay_date: leg.date, status: "received" });
      } catch (err) {
        b.disabled = false;
        failed(ctx, err);
        return;
      }
      // Розкладати треба те, що прийшло, а не суму ноги: папір у двох брокерів
      // дає дві ноги під одну відмітку, а «+ X з попереднього» — гроші інших
      // надходжень, у яких своя відмітка й своє вікно. Коли суми різні, сервер
      // каже виплату окремо (payout), і «Маршрут вів» тоді немає: нога вела
      // іншу суму.
      const paid = leg.payout || leg;
      await openAllocate(ctx, {
        amount: paid.amount.amount, currency: paid.amount.currency,
        title: leg.label, routed: leg.payout ? null : leg,
        // Кнопка є лише в ноги з ref, а ref мають самі виплати портфеля:
        // планове надходження відмічають у чеклисті плану. Тіло — звідси ж,
        // у нативній валюті, бо в гривні воно віддало б подушці курс.
        source: "portfolio",
        principal: paid.principal ? paid.principal.amount : 0,
        // Вибір їде в розкладку разом із ногою: інакше на одному екрані
        // «Маршрут вів: UA…2» стояло б поруч із розкладкою на UA…1.
        pick: picks.get(legKey(leg)) || "",
      });
      ctx.reload();
    }));

  // «Інший папір» — обрати ISIN для цієї ноги й перерахувати її.
  //
  // Модалка НІЧОГО НЕ ПИШЕ: build захоплює введене й повертає null, тобто
  // тихо закриває діалог — той самий прийом, що `again` у openAllocate.
  // openEdit розрахований на запис, а тут запису немає й бути не може —
  // вибір іде параметром у наступний GET, і рахує ногу бекенд.
  //
  // Порожнє поле — скинути вибір: окремої кнопки «повернути пораду» не
  // треба, коли те саме поле показує поточний вибір і приймає порожнечу.
  main.querySelectorAll("[data-pick]").forEach((b) =>
    b.addEventListener("click", async () => {
      const leg = (doc.legs || [])[Number(b.dataset.pick)];
      if (!leg) return;
      const key = legKey(leg);
      let chosen = null;
      await openEdit(ctx, {
        title: `Папір для: ${esc(leg.label)} · ${esc(dayMonth(leg.date))}`,
        fields: refSuggest({ name: "isin", ref: "bond", value: picks.get(key) || "" })
          + `<div class="sub-xs">Частка ОВДП цієї ноги піде в обраний папір і тільки в
            нього; якщо на цілий квиток не вистачить — гроші чекатимуть. Порожнє поле —
            повернути папір із рейтингу.</div>`,
        wire: (f) => wireSuggest(ctx, f),
        submit: "Перерахувати",
      }, (f) => {
        chosen = f.elements.isin.value.trim().toUpperCase();
        return null;
      });
      if (chosen === null) return;
      if (chosen) picks.set(key, chosen);
      else picks.delete(key);
      ctx.reload();
    }));
}
