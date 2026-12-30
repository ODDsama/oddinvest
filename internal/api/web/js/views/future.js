// Картки «куди це йде»: календар майбутніх виплат зі статусами, пасивний
// дохід і декумуляція. Спільне в них те, що жодне число тут ще не сталось.
//
// Окремої вкладки «Майбутнє» більше НЕМАЄ — розділ злився з «Планом»
// (див. пояснення нижче, при calendarPlaceholderHTML). Файл лишається
// бібліотекою карток; складає їх views/plan-view.js.

import {
  esc, today, dayShift, dayMonth, humanMonths, monthYear, monthYearGen, plural,
  uah0, money as fmtMoney, TODAY_FX,
} from "../format.js";
import { infoBtn } from "../info.js";
import { needsSetting } from "../components.js";
import { routeFor } from "../routes.js";
import { PAY_TYPES, PAY_CLASS, PAY_NEAR_DAYS } from "../constants.js";
import { opsGrid } from "../grid.js";
import { apply, failed, applyAll } from "../forms.js";
import { disclosure, wireDisclosures } from "../disclosure.js";
import { pref, setPref, wirePrefs } from "../uistate.js";
import { contribTriad, needOnLine, planLine } from "../contrib.js";
import { openAllocate } from "./allocate.js";

// ---------- ДВА ГРАФІКИ, ЯКИХ ТУТ БІЛЬШЕ НЕМАЄ ----------
//
// «Крива капіталу» — до дедлайну ті самі лінії, що на «Прогнозі капіталу»
// (views/outlook.js), лише рідшими точками; мета й проміжні цілі тепер стоять
// там. «Дохід по місяцях» — виплати на рік наперед, які показують «Зарплата з
// портфеля» й «Календар виплат»; тут вони ще й рахували поверненням для
// реінвесту тіло вкладу резерву. Поля forecast.curve та income_12m у документі
// стану лишились: перше читають важелі під метою, обидва — контракт.

// ---------- ПРОЄКЦІЇ ----------
//
// Таблиці «Проєкції капіталу» (1 / 3 / 5 / 10 років: внесено, за планом, за
// фактом, приріст) тут більше НЕМАЄ. Вона відповідала на чотири горизонти
// з нескінченних, а модель уміє будь-який місяць; тепер це картка
// «Прогноз капіталу» з повзунком (views/outlook.js, GET /api/outlook) —
// ті самі серії, та сама модель, і на роках старої таблиці ті самі числа
// (engine/outlook_test.go це тримає).
//
// Поле projection у документі стану лишилось: його читає картка доходу нижче.

// ---------- КАЛЕНДАР ----------

// Два НЕПЕРЕСІЧНІ види замість одного столу на всю історію.
//
// Доти картка завжди просила `from=1970-01-01` і малювала весь архів
// разом із майбутнім — сотні рядків без фільтра, сортування й пагінації,
// хоч вкладка називається «Майбутнє». Помічник реінвесту відмовляється
// обмежувати свій перелік саме тому, що в його таблиці все це є; тут
// нічого з того не було, тож правильна відповідь — не курсор в API, а
// поділ на два питання.
//
// Межі підібрані так, щоб види не накладались: «Попереду» починається
// сьогодні, «Архів» закінчується вчора. Кожен бере рівно ту межу, якої
// потребує, — саме заради архіву в /api/calendar і зʼявився `to`.
//
// ОДИН ВИНЯТОК З НЕПЕРЕСІЧНОСТІ: минула виплата БЕЗ ВІДМІТКИ показується
// і в «Попереду», нагорі. Задача «N виплат без відмітки» веде саме сюди,
// а «Попереду» доти починалось сьогоднішнім днем — тобто ховало рівно ті
// рядки, по які людину привели, і щоб їх знайти, треба було знати, що
// вони в архіві. Вікно те саме, що в задачі (taskPastDays у
// engine/state_tasks.go, 90 днів): старша прогалина — не задача, а
// архів.
const CAL_KEY = "oddinvest.calRange";
const UNCONFIRMED_DAYS = 90;
// Чим є виплата не паперу. Вид — у префіксі ключа (domain: deposit:, fund:, npf:):
// купона в них не буває, а слово «купон» під вкладом читалось як помилка.
const PAY_WORD = {
  deposit: { 1: "відсотки" }, fund: { 1: "дивіденд" }, npf: { 1: "виплата", 2: "виплата" },
};
const payKind = (c) => (/^(deposit|fund|npf):/.exec(c.isin) || [])[1];
// Фонд і пенсійний стоять тут оцінкою, і «Отримано» в неї немає: справжній запис —
// операція з виписки, а позначка лише відкривала б розкладку вигаданої суми.
const estimated = (c) => ["fund", "npf"].includes(payKind(c));
const payHTML = (c) => `<span class="pill ${PAY_CLASS[c.type] || ""}">${
  (PAY_WORD[payKind(c)] || {})[c.type] || PAY_TYPES[c.type] || c.type}</span>${
  estimated(c) ? ` <span class="fine-xs muted">оцінка</span>` : ""}`;
// Гроші резерву чи цілі й те, на що фонд докупив сертифікати сам (kept_in): куди
// йдуть і де лишились. У розкладку їм не можна — вони записались би туди вдруге.
const KEPT = {
  reserve: ["у резерв", "у резерві"], goal: ["у ціль", "у цілі"],
  fund: ["в сертифікати", "у сертифікатах"],
};
const calRange = () => pref(CAL_KEY, ["ahead", "past"], "ahead");
const calQuery = (mode) => {
  const now = today();
  if (mode !== "past") return "from=" + dayShift(now, -UNCONFIRMED_DAYS);
  return "from=1970-01-01&to=" + dayShift(now, -1);
};


// append=true дописує календар до вже намальованого розділу, а не
// затирає його: у «Майбутньому» він стоїть останнім блоком, після
// прогнозів.
// Куди лягає готовий календар: на місце заглушки, якщо вона є, інакше
// просто в кінець. Заглушка тримає висоту, поки триває запит, — інакше
// сторінка підстрибує на цілу картку рівно тоді, коли її вже читають.
function place(main, html) {
  const hold = main.querySelector("#calHold");
  if (hold) hold.outerHTML = html;
  else main.insertAdjacentHTML("beforeend", html);
}

export async function renderCalendar(ctx, main, { append = false } = {}) {
  // «…/main/past» з «Журналу» — те саме, що клік по «архів»: виплата, по яку
  // прийшли, стоїть лише там.
  if (ctx.anchor === "past" || ctx.anchor === "ahead") setPref(CAL_KEY, ctx.anchor);
  const mode = calRange();
  let cal;
  try {
    cal = await ctx.api("GET", "calendar?" + calQuery(mode));
  } catch (err) {
    // append означає, що вище вже намальовані прогнози. Кинути звідси
    // помилку — стерти їх усі заради однієї таблиці, якої не вистачило:
    // розділ ловить виняток і замінює main карткою з текстом помилки.
    // Тож своя помилка лишається своєю.
    const card = `<div class="card"><h2>Виплати</h2>
      <div class="muted">Календар не завантажився: ${esc(err.message || err)}</div></div>`;
    if (append) place(main, card);
    else main.innerHTML = card;
    return;
  }
  const now = today();
  // Архів читається від найновішого: у минулому цікавить те, що щойно
  // сталось, а не перша виплата за всю історію.
  // У «Попереду» з минулого лишаються тільки непідтверджені (довід — при
  // CAL_KEY); за датою вони й так стають першими.
  const rows = cal.filter((c) => mode === "past" || c.date >= now || !c.status)
    .sort((a, b) => (mode === "past"
      ? b.date.localeCompare(a.date) : a.date.localeCompare(b.date)));
  // Ті самі рядки, що їх рахує задача «N виплат без відмітки». Одна закривається
  // своєю кнопкою; коли їх дві й більше — усі разом, без вікон: виписку звіряють
  // одним заходом, і вісім натискань за нею нічого не додають.
  const missed = mode === "ahead" ? rows.filter((c) => c.date < now) : [];
  // Рік наперед — той самий обрій, що в маршруту; далі — розкриттям. Дальшого
  // лежить утричі більше, а приходять сюди по найближче.
  const year = dayShift(now, 365);
  const later = mode === "ahead" ? rows.filter((c) => c.date > year) : [];
  const grid = (list) => opsGrid({
    cols: [
      { key: "date", label: "Коли", cell: (c) => esc(dayMonth(c.date)) },
      // Ключ вкладу чи фонду («deposit:<id>») — внутрішній: на екран іде label.
      // Тип — поруч із назвою, а відмітка — там, де кнопка: дві окремі колонки
      // виштовхували суму й «Отримано» за край телефона.
      { key: "what", label: "Що", cell: (c) => `${esc(c.label || c.isin)} ${payHTML(c)}` },
      // Погашення приходить разом з останнім купоном одним рядком: скільки з
      // нього тіла, каже сервер. Коли прийшло саме тіло — повторювати нема що.
      { key: "amount", label: "Сума", num: true, cell: (c) => fmtMoney(c.amount)
        + (c.principal && c.principal.amount !== c.amount.amount
          ? `<div class="sub-xs">з них тіло ${fmtMoney(c.principal)}</div>` : "")
        + (c.kept_in ? `<div class="sub-xs">${c.own
          ? `${c.kept_in === "fund" ? "на рахунок" : "з них у портфель"} ${fmtMoney(c.own.amount)}, решта ` : ""}${
          KEPT[c.kept_in][0]}</div>` : "") },
      { key: "acts", label: "", cls: "row-actions nowrap", cell: (c) => {
        if (!c.status && (estimated(c) || c.date > dayShift(now, PAY_NEAR_DAYS))) return "";
        // Уже позначено — лишається одна дія: зняти позначку. Наперед вона
        // рухає гроші, тож помилковий клік має бути оборотним — і до самої
        // дати теж, інакше зняти позначене в маршруті було б ніде.
        // Розкладати — лише портфельне: own, коли частина рядка вже чиясь.
        const part = c.kept_in ? c.own || {} : c;
        const m = typeof part.amount === "object" && part.amount
          ? part.amount : { amount: part.amount, currency: part.currency };
        const attrs = `data-isin="${esc(c.isin)}" data-date="${esc(c.date)}" data-name="${esc(c.label || c.isin)}"
          data-amt="${esc(String(m.amount || ""))}" data-cur="${esc(m.currency || "UAH")}"
          data-principal="${esc(part.principal ? part.principal.amount : "")}"
          data-kept="${esc(c.kept_in || "")}"`;
        // Старі бази можуть іще нести «reinvested» (міграція 0017 зводить
        // його до «received», але дамп, зроблений до неї, — ні), тож читаємо
        // обидва як одне: гроші надійшли.
        return c.status
          ? `<span class="pill recv">отримано</span> <button class="sm quiet" ${attrs} data-st="none">Скасувати</button>`
          : `<button class="sm" ${attrs} data-st="received">Отримано</button>`;
      } },
    ],
    rows: list,
    caption: "Виплати: коли, що, сума, відмітка",
    cls: "pay-table",
    empty: mode === "past" ? "Виплат у минулому ще не було." : later.length ? "Найближчого року виплат немає." : "Попереду виплат немає.",
  });
  // aria-pressed, а не клас .quiet на НЕактивній: доти активний стан
  // читався із заперечення — і в розмітці, і читачем екрана, який про
  // нього не дізнавався взагалі.
  const btn = (v, t) => `<button data-pref="${CAL_KEY}" value="${v}" aria-pressed="${mode === v}">${t}</button>`;
  const html = `
    <div class="card">
      <h2 class="card-head">
        <span>Виплати</span>
        <span class="seg">${btn("ahead", "попереду")}${btn("past", "архів")}</span></h2>
      <div class="note">Минулу виплату застосунок рахує отриманою сам: відмітка — це звірка з
        випискою. Заплатили раніше за графік — кнопка є вже за тиждень до дати, і гроші
        порахуються одразу.</div>
      ${missed.length > 1 ? `<div class="row-h mb-sm"><span>${missed.length} ${
    plural(missed.length, "виплата", "виплати", "виплат")} без відмітки</span>
        <button class="sm" data-missed>Усі ${missed.length} прийшли</button></div>` : ""}
      ${grid(rows.filter((c) => !later.includes(c)))}
      ${later.length ? disclosure("pay-later", `Ще ${later.length} ${
    plural(later.length, "виплата", "виплати", "виплат")}`, grid(later),
  `до ${monthYearGen(later[later.length - 1].date)}`) : ""}
      <div class="sub-xs">Куди піде кожне надходження —
        <a class="lnk" href="${routeFor("plan/route/main")}">Маршрут грошей</a>.</div>
    </div>`;
  if (append) place(main, html);
  else main.innerHTML = html;
  wirePrefs(main, ctx, CAL_KEY);
  wireDisclosures(main);
  // Кнопка — змінною: після await у тіньовому DOM e.target показує вже на весь
  // застосунок, і після відмови вона лишилась би вимкненою до перезавантаження.
  const all = main.querySelector("[data-missed]");
  all?.addEventListener("click", async () => {
    all.disabled = true;
    const ok = await applyAll(ctx, missed.map((c) => ({ path: "payments/status",
      body: { isin: c.isin, pay_date: c.date, status: "received" } })),
    `Позначено отриманими: ${missed.length}`);
    if (!ok) all.disabled = false;
  });
  // «Отримано» — ОДНА поведінка всюди (ревізія 2026-10-03): позначка, а
  // за нею — пропозиція розкласти суму, так само як у маршруті. Доти
  // календар лише ставив позначку, маршрут ще й відкривав розкладку, а
  // чеклист плану мав свою кнопку поруч — три різні наслідки одного слова.
  //
  // Старій виплаті вікна немає: два місяці тому її вже розкладено, і порада
  // внести ті самі гроші ще раз — просто неправда. Лишається сама звірка.
  main.querySelectorAll("[data-st]").forEach((b) =>
    b.addEventListener("click", async () => {
      const d = b.dataset;
      const body = { isin: d.isin, pay_date: d.date, status: d.st };
      // Погашене могли вже зняти з резерву чи цілі — тоді сервер перепитає.
      if (d.st === "none") { apply(ctx, { path: "payments/status", body }, "Позначку знято"); return; }
      try {
        await ctx.api("POST", "payments/status", body);
      } catch (err) { failed(ctx, err); return; }
      if (!d.amt || d.date < dayShift(now, -PAY_NEAR_DAYS)) {
        ctx.toast("Позначено отриманим" + (d.kept ? `: гроші лишились ${KEPT[d.kept][1]}` : ""));
        ctx.reload();
        return;
      }
      // Тіло погашення — окремо: розкладка не віддає подушці курс і знає,
      // що це повернення власних грошей, а не дохід.
      await openAllocate(ctx, {
        amount: d.amt, currency: d.cur, title: d.name, source: "portfolio",
        principal: d.principal,
      });
      ctx.reload();
    }));
}

// ---------- блоки «куди це йде» ----------
//
// Власного renderFuture тут більше НЕМАЄ, як і вкладки «Майбутнє»: розділ
// злився з «Планом». Причина не в зручності, а в тому, що обидва малювали
// ті самі числа. `summary.month_target_uah` (тутешнє «внесок = X/міс») і
// `forecast.contrib_plan` («До цілі бракує ще» в «Плані») — це одне
// out.ContribM зі state_projection.go, тобто одна відповідь у двох
// вкладках; а крива капіталу взагалі малювалась двічі — карткою тут і
// нижньою панеллю стрічки там.
//
// Файл лишається бібліотекою карток: складає їх тепер views/plan-view.js.
// Вливати шістсот рядків у нього не стали — від переїзду тексту в чужий
// файл нічого не покращується, а розділ, який і так зібрався з чотирьох
// джерел, став би нечитним.
//
// Порядок, у якому вони йдуть, задає plan-view.js; той, що був тут, зберігся:
// спершу «скільки треба вносити», потім потік із наявних паперів, далі
// модель на роки й аж наприкінці календар по датах.

/** Заглушка висоти під календар: він доїжджає окремим запитом, помітно
 *  пізніше за решту, і без неї сторінка підстрибувала рівно тоді, коли на
 *  ній уже почали читати. */
export function calendarPlaceholderHTML() {
  return `<div class="card" id="calHold"><h2>Виплати</h2>
    <div class="skel" aria-hidden="true"><div class="skel-rows">${
  Array.from({ length: 5 }, () => `<div class="skel-row"></div>`).join("")}</div></div></div>`;
}


// ---------- пасивний дохід ----------

// Пасивний дохід: скільки ПОРТФЕЛЬ приноситиме щомісяця. Саме дохідний
// потік — погашення це повернення власного тіла, а не дохід, і плутати
// їх означало б завищувати відповідь удвічі на коротких горизонтах.
//
// Інструменти всі три, і підпис мусить це казати. Доти він казав
// «папери», хоч у числі вже сиділи й відсотки вкладів, і оцінені
// дивіденди фондів: на живих даних із 32 виплат календаря 12 були
// фондові. Різниця не косметична — купон і відсоток вкладу це
// зобовʼязання за графіком, а дивіденд фонду ОЦІНКА, і читач має право
// знати, що частина числа саме така.
//
// chart — крива доходу на кожен місяць із повзунком (views/outlook.js).
// Коли вона є, рядки «через 1 / 3 / 5 / 10 років» не малюються: це ті самі
// числа на чотирьох точках тієї самої кривої (engine/outlook_test.go тримає
// збіг). Рядки лишаються запасним виглядом — прогноз доїжджає окремим
// запитом, і без нього картка не мусить порожніти.
export function incomeHTML(ctx, chart = "") {
  const s = ctx.summary || {};
  const rows = (s.projection || []).filter((r) => r.income_monthly > 0);
  const now = Number(s.income_monthly_now || 0);
  if (!rows.length && now <= 0 && !chart) return "";
  // Без копійок, як і в решті планових чисел: дробова частина місячного
  // доходу на горизонті в роки — це точність, якої в оцінці немає.
  const inc = (v) => uah0(v);
  const line = (label, v, extra = "") => `<div class="kv mb-sm">
    <span class="muted fine">${label}</span>
    <span><b>${inc(v)}</b><span class="muted fine">/міс</span>${extra}</span></div>`;
  const body = rows.map((r) => line(`через ${humanMonths(r.years * 12)}`, r.income_monthly,
    r.income_monthly_actual > 0 && Math.abs(r.income_monthly_actual - r.income_monthly) > 1
      ? ` <span class="muted fine-xs">· за фактом ${inc(r.income_monthly_actual)}</span>` : "")).join("");
  return `<div class="card"><h2 class="card-head">
    <span>Пасивний дохід ${infoBtn("income")}</span></h2>
    <div class="muted fine mb-sm">скільки портфель приноситиме щомісяця, ${TODAY_FX}</div>
    <div class="sub-xs mb-sm">купони ОВДП і відсотки вкладів — за графіком; дивіденди фондів — оцінка.
      «Зараз» — усе, що прийде за графіком; далі — реальний дохід: гривнева частина за
      вирахуванням знецінення, тобто те, що можна забирати, не проїдаючи капітал</div>
    ${line("зараз", now)}
    <div class="rule-top tight">${chart || body}</div>
    ${independenceHTML(ctx)}
  </div>`;
}

// ---------- декумуляція: на скільки вистачить ----------
//
// Питання, зворотне до всієї решти вкладки: не «скільки накопичу», а «на
// скільки цього вистачить, якщо перестати вносити». Тому й стоїть
// останньою, після проєкцій.
//
// Головне тут — не саме число, а припущення за ним, і картка називає їх
// вголос. Найважливіше: замкнене (номінал ОВДП, тіло вкладів) достроково
// НЕ продається. Це найконсервативніша з розумних угод — продати ОВДП на
// вторинці можна, але за ціною, якої застосунок не знає, а вклад — із
// втратою відсотків. Сертифікатів фондів у цьому переліку більше немає:
// їх розрахунок продає (domain/drawdown.go), а картка ще довго казала
// протилежне.
//
// Борги названі окремим шматком підзаголовка, а не вшиті в суму зняття:
// зняття — стале, а платежі за боргами закінчуються, і одне число на двох
// читалось би як «місяць життя подорожчав».
export function drawdownHTML(ctx) {
  const d = (ctx.summary || {}).drawdown;
  if (!d || !d.withdraw_uah) {
    return needsSetting(`На скільки вистачить ${infoBtn("drawdown")}`,
      "Скільки знімати — застосунок сам не виводить: зняття грошей — це і покупка "
      + "холодильника, і переказ у резерв, тож міряти від них «місяць життя» означало б "
      + "рахувати від випадкового числа. Задай «Місячні витрати» в «Політика → Гроші місяця» "
      + "або «Знімати щомісяця» в «Політика → Стратегія».",
    routeFor("policy/money/main"));
  }
  const inc = (v) => uah0(v);
  const from = d.withdraw_from === "expenses"
    ? "стільки коштує місяць життя" : "задано в налаштуваннях";
  const debt = d.debt_total_uah
    ? ` · плюс борги: ${inc(d.debt_first_uah)} першого місяця, разом ${
      inc(d.debt_total_uah)} за ${humanMonths(d.debt_months)}`
    : "";
  // Три різні відповіді, і жодну не можна показати замість іншої.
  // −1 — портфель живе з потоку; 0 неможливий (перший непокритий місяць
  // це вже 1); 1 — не вистачає навіть на місяць.
  let head, note;
  if (d.months === -1) {
    head = `<span class="t-ok">не вичерпується</span>`;
    note = "потоки покривають зняття — тіло лишається на місці";
  } else if (d.months <= 1) {
    head = `<span class="t-warn">не вистачить і на місяць</span>`;
    note = (d.debt_total_uah
      ? "ліквідної частини менше за зняття разом із платежем за боргами"
      : "ліквідної частини менше за одне зняття")
      + "; замкнене не продається достроково";
  } else {
    head = `<b>${humanMonths(d.months)}</b>`;
    note = `до ${monthYear(d.until)}`;
  }
  return `<div class="card"><h2 class="h-row"><span>На скільки вистачить ${infoBtn("drawdown")}</span></h2>
    <div class="sub">Якщо перестати вносити й знімати ${inc(d.withdraw_uah)}/міс
      <span class="muted">· ${esc(from)}${esc(debt)}</span></div>
    <div class="kv mt-sm">
      <span class="muted fine">вистачить</span>
      <span>${head} <span class="muted fine">${esc(note)}</span></span>
    </div>
    <div class="progress mt-sm"><span style="--oi-fill:${
      Math.min(100, d.covered_pct || 0)}%;--oi-c:var(--oi-info)"></span></div>
    <div class="sub-xs mt-xs">Сьогоднішній дохід покриває
      ${(d.covered_pct || 0).toFixed(0)}% зняття. Решту доводиться брати з тіла — і саме
      тому число таке.</div>
    <div class="sub-xs">Замкнене (номінал ОВДП, тіло вкладів) достроково
      не продається: воно лише віддає купони й погашення за графіком.</div>
  </div>`;
}

// ---------- точка незалежності ----------
//
// Висновок картки вище, а не окреме питання: та каже, скільки портфель
// приноситиме, ця — коли цього стане ДОСИТЬ. Тому живе всередині тієї
// самої картки, під горизонтами, а не окремим блоком.
//
// Дві дати навмисно: якщо вносити скільки треба для мети й за фактичним темпом.
// Одна без другої або лестить, або лякає, а різниця між ними це ціна
// дисципліни, не ринку. Без темпу дата одна — на самому плані доходу.
function independenceHTML(ctx) {
  const ind = (ctx.summary || {}).independence;
  // Тут не needsSetting: блок живе ВСЕРЕДИНІ картки «Пасивний дохід», і
  // картка в картці виглядала б поломкою. Той самий зміст, та сама
  // адреса налаштування — тільки рядком, а не окремою плиткою.
  if (!ind || !ind.target_uah) {
    return `<div class="rule-top">
      <div class="sub-xs">Щоб побачити, коли дохід покриє життя, задай
        <a class="lnk" href="${routeFor("policy/strategy/main")}">достатній дохід</a> або
        <a class="lnk" href="${routeFor("policy/money/main")}">місячні витрати</a>
        у «Політиці».</div></div>`;
  }
  const inc = (v) => uah0(v);
  // Нуль означає «не досягається за 60 років», −1 — «уже». Різниця між
  // ними протилежна за змістом, тож жодного спільного «немає даних».
  const when = (m, d) => m === -1 ? "вже покриває"
    : m > 0 ? `${monthYear(d)} · через ${humanMonths(m)}`
    : "не досягається за 60 років";
  const from = ind.target_from === "expenses"
    ? "стільки коштує місяць життя" : "задано в налаштуваннях";
  // Рядок «за фактом» лише тоді, коли темп відомий і відрізняється:
  // дві однакові дати поруч читаються як помилка, а не як збіг.
  // Нуль місяців — «не досягається» — у документі не їде, тож про темп
  // питаємо зведення, а не наявність поля.
  const t = contribTriad(ctx), { hasActual } = t;
  const showActual = hasActual && (ind.actual_months || 0) !== ind.plan_months;
  return `<div class="rule-top">
    <div class="sub-xs mb-xs">Коли реальний дохід покриє ${inc(ind.target_uah)}/міс
      <span class="muted">· ${esc(from)}</span> ${infoBtn("independence")}</div>
    <div class="kv">
      <span class="muted fine">${hasActual ? needOnLine(t) : planLine(t)}</span>
      <span><b>${esc(when(ind.plan_months, ind.plan_date))}</b></span>
    </div>
    ${ind.capital_uah > 0 ? `<div class="sub-xs">на той момент за цим стоятиме ${uah0(ind.capital_uah)} капіталу</div>` : ""}
    ${showActual ? `<div class="kv mt-xs">
      <span class="muted fine">за фактичним темпом</span>
      <span>${esc(when(ind.actual_months || 0, ind.actual_date))}</span>
    </div>` : ""}
  </div>`;
}

