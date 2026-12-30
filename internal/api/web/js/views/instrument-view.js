// Панелі позиції: шість кроків у тому порядку, у якому з інструментом і
// працюють — стан, що маю, що далі, що зробити, записати, умови.
//
// ЩО ТУТ ЗМІНИЛОСЬ І ЧОМУ
//
// Спершу дані жили в «Активах», форми — в «Записати», умови — в
// «Політиці»: щоб попрацювати з ОВДП, доводилось стрибати між трьома
// розділами. Тоді це звели у ВОРОНКУ ВИДУ — одну сторінку «ОВДП» із
// шести кроків.
//
// Тепер воронка належить не виду, а САМІЙ ПОЗИЦІЇ, і це другий крок тієї
// самої думки. Вид був найдрібнішою сутністю, яку вміло дерево, але
// працюють не з «ОВДП» — працюють з папером, що гаситься в березні.
// Рядок майстер-списку і є цим папером; вибір паперу автоматично є
// вибором виду, а зріз по виду дають чипи над списком.
//
// ЩО ЛИШИЛОСЬ ВИДОВИМ, І ЦЕ НАВМИСНО
//
// Панель «Що зробити» показує зріз СВОГО ВИДУ, а не самої позиції, і так
// і підписана. Помічник ранжує ОВДП, фонд, вклад і НПФ однією реальною
// дохідністю — це головне, що він уміє, — і питання «що взяти» не має
// сенсу для одного паперу окремо: відповідь на нього завжди «а порівняно
// з чим». Повне порівняння лишилось у «Роботі → Що купити».
//
// Панель «Записати» теж видова: форма купівлі ОВДП однакова для всіх
// паперів, і стояти їй у позиції правильно — саме звідси докуповують той
// самий папір. Вхід для паперу, якого ще НЕМАЄ в списку, — окрема панель
// «Записати нове» у зведеному рядку.
//
// ЩО СЮДИ НЕ ПЕРЕЇХАЛО
//
// «Виписка» й «Звірка» лишились пакетними входами в «Грошах»: виписка
// Inzhur розкладається на сертифікати, лот ОВДП і рух грошей — три гілки в
// handleImportInzhur, — тож у панель «Фонду» вона влізла б лише збрехавши
// на дві третини.

import {
  esc, pct, money as fmtMoney, uah2 as fmtUAH, dayMonth, curSym, REAL_FX,
} from "../format.js";
import { tile, empty } from "../components.js";
import { infoBtn } from "../info.js";
import { PAYOUT_LABEL, bondLabel } from "../constants.js";
import { routeFor } from "../routes.js";
import { fundOpFormHTML, fundViaStatement, fundLastBroker } from "../fund-ops.js";
import { fundPriceCardHTML, wireFundPrices } from "../fund-prices.js";
import { wireCrud } from "../crud.js";
import { wireRefs } from "../refs.js";
import { wireDisclosures } from "../disclosure.js";
import {
  positionsTableHTML, loadPositionsData, wirePositionRows, valuedOnHTML,
} from "./positions.js";
import { bondBuyFormHTML, bondSaleFormHTML, wireBonds } from "./bonds.js";
import { depositFormHTML, depositPrefill, topupFormHTML, closeFormHTML } from "./deposits.js";
import { npfDetailHTML } from "../npf.js";
import {
  reserveTilesHTML, reserveBondsHTML, reserveOffersHTML, wireReserveOffers, reserveJournalHTML, reserveFormHTML, reserveFields, reserveBody, reserveDeleteQuestion,
  reserveLoanEditFields, reserveLoanBody,
} from "./money-cards.js";
import { reserveFillHTML, wireBought, loadReinvest } from "./now-view.js";
import { kindTasksHTML } from "./tasks.js";
import { switchHTML, loadSwitch, wireSwitch } from "./switch.js";
import { kindOfItem, spotId } from "../master.js";

// Вид інструмента живе ТУТ, а не в nav.js: дерево навігації не має знати
// домену. Ключ ліворуч — підрозділ адреси, праворуч — те, чим цей вид
// зветься в даних.
//
// Множина й однина розходяться не випадково: позиції й поради оперують
// одниною (kind: "bond"), а частки й дохідності по видах — множиною
// ("bonds"), бо там це ІМʼЯ ГРУПИ, а не одного паперу. Мапа тримає обидва,
// щоб жодна сторінка не вгадувала.
const KINDS = {
  bond: { kind: "bond", group: "bonds", title: "ОВДП", sumKey: "nominal_uah_eq" },
  fund: { kind: "fund", group: "funds", title: "Фонди", sumKey: "funds_uah" },
  // Своя довідка — там, де загальна «Позиції» мовчить про головне: замок до пенсії,
  // ЧВОПА, податок і поповнення вкладу.
  npf: { kind: "npf", group: "npf", title: "НПФ", sumKey: "npf_uah", info: infoBtn("npf") },
  deposit: { kind: "deposit", group: "deposits", title: "Вклади", sumKey: "deposits_uah", info: infoBtn("deposit") },
};

// Панелі «Умови» тут більше немає (ревізія 2026-10-03): вона лише
// посилалась на сторінки «Політики» й не тримала жодного поля, а в рейці
// читалась як ще одне місце налаштувань. Довід — у пункті 3 шапки nav.js.

/** Сирий рядок цієї позиції — той самий об'єкт, з якого малюється
 *  таблиця й рахувався майстер-список.
 *
 *  Шукається за ключем адреси, а не за індексом: індекс міняється від
 *  кожної покупки, а «bond:UA4000231625» лишається собою, доки папір
 *  існує. Порожнеча тут законна: закладку могли поставити на папір, який
 *  уже погашений, — і панель мусить сказати це словами, а не показати
 *  нулі. */
function sourceOf(ctx, d, kind, key) {
  const s = ctx.summary || {};
  if (kind === "bond") return (d.positions || []).find((p) => p.isin === key);
  if (kind === "fund") return (s.funds || []).find((f) => f.fund === key);
  if (kind === "npf") return (s.npf || []).find((n) => n.name === key);
  if (kind === "deposit") return (d.deposits || []).find((t) => String(t.id) === key);
  return null;
}

/** Панель «Стан» ОДНІЄЇ позиції: чотири числа, усі готові.
 *
 *  Жодне з них тут не рахується — ні вартість, ні дохідність, ні строк.
 *  Кожне приходить із того самого документа, з якого його бере таблиця
 *  нижче й рядок майстер-списку ліворуч; порахувати їх «на місці» було б
 *  третьою копією тих самих величин на одному екрані.
 *
 *  Порожнє число дає прочерк, а не нуль. Найгостріше це на папері, якого
 *  немає в довіднику НБУ: номінал і строк у нього справді невідомі, і
 *  нуль там читався б як «нічого не повернеться».
 *
 *  ЧЕТВЕРТА ПЛИТКА В КОЖНОГО ВИДУ СВОЯ, і це не непослідовність: в ОВДП
 *  головне питання «коли повернеться тіло», у фонді — «скільки їх і
 *  почім», у НПФ — «коли можна забрати», у вкладі — «коли платять».
 *  Однакова плитка на всіх чотирьох означала б показати найважливіше
 *  лише одному з них. */
// Номінальний двійник реальної йде за ОСНОВОЮ: коли real_pct
// порахований з обіцянки, поруч мусить стояти обіцянка, а не виміряне
// число. Те саме правило й той самий довід — у таблиці позицій
// (views/positions.js), і живуть вони окремо навмисно: там рядок
// таблиці, тут плитка, і спільною тут є сама ця пара, а не розмітка.
const nominalByBasis = (row, measured) =>
  row.yield_basis === "обіцяно фондом" ? row.expected_pct : measured;

function positionTilesHTML(ctx, kind, row) {
  if (!row) {
    return `<div class="card">${empty("Цієї позиції більше немає",
      "Папір погашено, фонд закрито або запис видалено. Список ліворуч показує те, "
      + "що є зараз.")}</div>`;
  }
  // Номінальна головним числом, реальна під нею — те саме правило, що
  // в таблиці позицій і в порадах; довід при yieldPair у components.js.
  // Тут воно живе окремим замиканням, бо плитка — не рядок таблиці:
  // у неї свій підпис і своя ширина.
  // Другий рядок — лише коли лінійки дві (довід при yieldPair).
  const yieldTile = (nominal, real, basis) => tile("Дохідність",
    nominal != null ? pct(nominal) : (real ? pct(real) : "—"),
    real && real !== nominal ? `<div class="sub">${pct(real)} ${REAL_FX} — після податку й знецінення${
      basis ? ` · ${esc(basis)}` : ""}</div>` : (basis ? `<div class="sub">${esc(basis)}</div>` : ""));

  if (kind === "bond") {
    return `<div class="tiles flush">
      ${tile(row.valued_on ? "Вартість" : "Номінал", row.unknown ? "—" : fmtMoney(row.nominal),
    valuedOnHTML(row), { hero: true })}
      ${tile("Вкладено", fmtMoney(row.invested),
    `<div class="sub-xs">${row.qty} шт.</div>`)}
      ${yieldTile(row.ytm_pct, row.real_pct, row.yield_basis)}
      ${tile("Погашення", row.unknown ? "—" : esc(row.maturity),
    row.unknown
      ? `<div class="sub-xs t-warn">немає в довіднику НБУ</div>`
      : `<div class="sub">через ${row.days_to_maturity} дн.</div>`)}
    </div>`;
  }
  if (kind === "fund") {
    return `<div class="tiles flush">
      ${tile("Вартість", fmtUAH(row.market_value), "", { hero: true })}
      ${tile("Собівартість", fmtUAH(row.cost_basis))}
      ${yieldTile(nominalByBasis(row, row.total_pct), row.real_pct, row.yield_basis)}
      ${tile("Сертифікатів", String(row.qty),
    `<div class="sub-xs">по ${(row.last_price || 0).toFixed(4)} ${curSym(row.currency)}${
      row.last_price_date ? ` від ${dayMonth(row.last_price_date)}` : ""}</div>`)}
    </div>`;
  }
  if (kind === "npf") {
    return `<div class="tiles flush">
      ${tile("Вартість", fmtUAH(row.value_uah), "", { hero: true })}
      ${tile("Внесено", fmtUAH(row.cost_uah))}
      ${yieldTile(nominalByBasis(row, row.nav_return_pct), row.real_pct, row.yield_basis)}
      ${tile("Доступ", row.access_date ? esc(row.access_date) : "—",
    row.access_date ? "" : `<div class="sub-xs">дата не задана в довіднику</div>`)}
    </div>`;
  }
  return `<div class="tiles flush">
    ${tile("Залишок", fmtMoney(row.balance || row.principal), "", { hero: true })}
    ${tile("Ставка", pct(row.rate_pct),
    `<div class="sub-xs">податок ${pct(row.tax_pct)}</div>`)}
    ${tile("Виплата", esc(PAYOUT_LABEL[row.payout] || row.payout || "—"))}
    ${tile("Погашення", esc(row.maturity_date || "—"))}
  </div>`;
}

/** Панель «Що далі» ОДНІЄЇ позиції: найближча подія саме її.
 *
 *  Сигнали, що вимагають РІШЕННЯ (внесок прострочено, вклад гаситься),
 *  тут не повторюються: вони вже стоять смугою задач на панелі «Стан», і
 *  другий раз тим самим текстом — це не наголос, а шум. */
function nextForPositionHTML(ctx, kind, row) {
  if (!row) return "";
  const line = (when, what) =>
    `<div class="pv-row"><span class="muted">${esc(when)}</span><span>${what}</span></div>`;

  if (kind === "bond" && row.next_pay_date) {
    return `<div class="card"><h2>Найближча виплата</h2>
      ${line(row.next_pay_date, fmtMoney(row.next_pay_amount))}
      <div class="sub">Тіло повертається ${esc(row.maturity)}. Повний календар —
        у «Плані».</div></div>`;
  }
  if (kind === "deposit" && row.maturity_date) {
    return `<div class="card"><h2>Коли закінчується</h2>
      ${line(row.maturity_date, esc(PAYOUT_LABEL[row.payout] || ""))}
      <div class="sub">Поповнення й дострокове закриття — на панелі «Записати».</div></div>`;
  }
  if (kind === "fund" && row.next_payout) {
    // Фонд платить того дня в обох випадках — різниця в тому, КУДИ. Мовчати
    // про це не можна: маршрут показує лише решту, і без підпису тут картка
    // й маршрут виглядали б як два різні числа про одну виплату.
    return `<div class="card"><h2>Найближча виплата</h2>
      ${line(row.next_payout, "дивіденд")}
      ${row.kind === "drip"
    ? `<div class="sub">Фонд утримує виплату й докуповує на неї свої ж
        сертифікати цілими штуками. На рахунок падає лише решта — саме її
        веде «Маршрут грошей».</div>` : ""}</div>`;
  }
  if (kind === "npf" && row.access_date) {
    return `<div class="card"><h2>Коли можна забрати</h2>
      ${line(row.access_date, "")}
      <div class="sub">До цієї дати гроші не виводяться — це умова рахунку,
        а не порада.</div></div>`;
  }
  return `<div class="card">${empty("Попереду поки нічого",
    "Тут з'являться найближчі виплати й строки цієї позиції, щойно вони будуть.")}</div>`;
}

// ЧОГО ТУТ БІЛЬШЕ НЕМАЄ, І ЧОМУ
//
// kindTilesHTML, nextForKindHTML і itemsOfKind малювали стан ВИДУ:
// сума по всіх ОВДП, частка виду в портфелі, кількість позицій, драбина
// виду. Вони пішли разом зі сторінкою виду, а не разом із їхніми
// доводами — доводи чинні й переїхали в positionTilesHTML вище:
//
//   — жодне число не рахується тут; сума, частка й дохідність приходять
//     готовими зі стану. Саме заради цього в документі свого часу
//     з'явився kind_yield_real_pct: порахувати середню по виду «на
//     місці» було б на кілька рядків коротше й завело б п'яту копію
//     дохідностей у JS (state/capital.go);
//   — відсутнє число означає «нема чого міряти», а не нуль. Вид, якого в
//     портфелі немає, показував прочерк — тепер прочерк показує позиція,
//     у якої немає дохідності.
//
// Зведення по видах не зникло як питання: на нього відповідає
// «Портфель цілком → Структура», де види стоять поруч і порівнюються.
// Показувати його ще й у кожній позиції означало б відповідати на
// питання про вид у місці, яке питає про папір.

/** Крок 5 — форми запису. Усі до одної — наявні функції, викликані з того
 *  самого контексту, з якого їх кликав розділ «Записати». Жодної нової
 *  форми ця воронка не заводить. */
function writeHTML(ctx, spec, d, prices) {
  if (spec.kind === "bond") {
    // На рядку паперу форма знає, ПРО ЩО вона: ISIN, валюта й брокер
    // останнього лота підставлені, а в продажі — лише лоти цього паперу.
    // Доти тут стояли порожня форма й випадайка з УСІМА лотами портфеля,
    // тобто продати можна було не той папір, на сторінці якого стоїш.
    const mine = (d.lots || []).filter((l) => l.isin === ctx.key);
    const last = mine.length ? mine[mine.length - 1] : null;
    const prefill = { isin: ctx.key, channel: last ? last.channel : "",
      currency: last ? last.price_per_bond.currency : "" };
    return `<div class="card"><h3>Нова покупка</h3>${bondBuyFormHTML(ctx, prefill)}</div>
      <div class="card"><h3>Продаж на вторинному ринку</h3>${bondSaleFormHTML(ctx, mine)}</div>`;
  }
  if (spec.kind === "deposit") {
    // Спершу — про вклад, на сторінці якого стоїш. Доти тут була лише форма
    // нового, а поповнення й закриття лежали в «Що маю», де їх не шукали.
    const t = sourceOf(ctx, d, "deposit", ctx.key);
    return `${t ? `<div class="card"><h3>Поповнити</h3>${t.replenishable ? topupFormHTML(ctx, t)
      : `<div class="sub">Поповнень цей вклад не приймає. Якщо банк їх бере, постав
        галочку «попов.» у «Що маю».</div>`}</div>
      <div class="card"><h3>Розірвати достроково</h3>${closeFormHTML(ctx, t)}</div>` : ""}
      <div class="card"><h3>Відкрити новий вклад</h3>${
  depositFormHTML(ctx, depositPrefill(ctx, d.deposits, ctx.key))}</div>`;
  }
  if (spec.kind === "npf") {
    // Форма НПФ не своя: внесок мусить цілитись у конкретний рахунок, тож
    // це той самий npfDetailHTML, що й у рядку деталей. Саме тому на цій
    // сторінці таблиця малюється БЕЗ розкриття — інакше форма стояла б на
    // екрані двічі й обидві підв'язав би wireNPF.
    //
    // Рахунок — лише той, чия це сторінка. Доти тут стояли всі, і на сторінці
    // другого першою була форма першого: внесок лягав не туди.
    const n = sourceOf(ctx, d, "npf", ctx.key);
    if (!n) {
      return `<div class="card">${empty("Рахунків ще немає",
        "Пенсійний рахунок заводиться в довідниках — там задаються ставка, податок і дата доступу.",
        { href: routeFor("settings/refs/main"), label: "Довідники" })}</div>`;
    }
    return `<div class="card"><h3>${esc(n.name)}</h3>
      ${npfDetailHTML(ctx, n)}</div>`;
  }
  // Фонди. Форма залежить від того, ХТО веде журнал цього фонду
  // (brokers.entry, 0072). Доти її не було за побудовою — брокер із фондами
  // був один, і в нього виписка. Тепер: фонд, усі операції якого лежать у
  // брокера «виписка», форми так і не має, і крок лишається на місці саме
  // щоб це сказати — питання «а де додати» виникає рівно тут. Решта дістає
  // ту саму форму, що й «Записати нове», з підставленими фондом і брокером.
  //
  // Ціна сертифіката — під нею в обох випадках: виписка приносить ціну лише
  // в день купівлі, а далі її вписують руками, хто б не вів журнал.
  const row = sourceOf(ctx, d, "fund", ctx.key);
  const fund = (ctx.fundCatalog || []).find((f) => f.name === ctx.key);
  const price = fund && row && row.qty > 0 ? fundPriceCardHTML(ctx, fund, prices.marks, prices.ops, row) : "";
  if (fundViaStatement(ctx, ctx.key)) {
    return `<div class="card">${empty("Операції цього фонду приносить виписка",
      "Купівлі, продажі й дивіденди приходять файлом, а виправити операцію можна в журналі "
      + "фонду. Два джерела правди — виписка й рука — розійшлися б, і розійшлися б тихо.",
      { href: routeFor("portfolio/all/statement"), label: "Завантажити виписку" })}</div>${price}`;
  }
  return `<div class="card"><h3>Операція з фондом</h3>
    ${fundOpFormHTML(ctx, { fund: ctx.key, broker: fundLastBroker(ctx.key) })}</div>${price}`;
}

/** Панель позиції. Вид береться з id рядка (master.js), тож чотири види
 *  відрізняються рівно тим, що лежить у KINDS, — решта спільна.
 *
 *  Дані позицій приходять із оболонки (ctx.positions): вона вже
 *  завантажила їх, щоб намалювати майстер-список, і другий обхід тих
 *  самих восьми маршрутів коштував би кадр на кожному перемиканні
 *  панелі. */
export async function positionPane(ctx, main) {
  const spec = KINDS[kindOfItem(ctx.item)];
  if (!spec) {
    main.innerHTML = `<div class="card">${empty("Невідомий вид позиції",
      "Адреса називає вид, якого застосунок не знає.")}</div>`;
    return;
  }
  // Пороги перекладання — лише ОВДП: у сертифіката немає ані чистої
  // ціни, ані НКД, а вклад розривається за договором, не за ринком
  // (аргумент цілком — у шапці domain/switch.go).
  const priced = spec.kind === "fund" && ctx.pane === "record";
  const [d, marks, ops] = await Promise.all([
    ctx.positions || loadPositionsData(ctx),
    priced ? ctx.soft("fund-prices", []) : [], priced ? ctx.soft("funds", []) : [],
    loadReinvest(ctx), spec.kind === "bond" ? loadSwitch(ctx) : null,
  ]);

  main.innerHTML = panePaneHTML(ctx, spec, d, { marks, ops });

  wirePositionRows(ctx, main, d);
  if (priced) wireFundPrices(ctx, main, marks);
  // «Купив» у смузі задач виду: кнопку малює tasks.js, форму відкриває
  // now-view.js — із порадами, завантаженими вище.
  wireBought(ctx, main);
  if (spec.kind === "bond") wireSwitch(ctx, main);
}

function panePaneHTML(ctx, spec, d, prices) {
  const rowDetail = spec.kind !== "npf";
  const row = sourceOf(ctx, d, spec.kind, ctx.key);
  switch (ctx.pane) {
  default:
  case "state":
    // Смуга задач стоїть саме на першій панелі: те, що чекає рішення,
    // мусить трапитись на очі до того, як почнеш читати числа. Вона
    // видова — задачі приходять із бекенда по виду, а не по позиції, — і
    // це чесніше, ніж мовчати про сусідній папір того ж виду.
    //
    // «Що далі» й «Що зробити» ЗЛИТІ СЮДИ (ревізія 2026-10-03): три
    // панелі відповідали на одне питання «що з цією позицією» і в рейці
    // читались як три різні місця. Тепер згори вниз: що чекає рішення →
    // числа → що попереду. Четвертим стояло «Що взяти з цього виду» —
    // зріз картки порад; її прибрано цілком (2026-11-18, now-view.js).
    return kindTasksHTML(ctx, spec.kind)
      + positionTilesHTML(ctx, spec.kind, row)
      + nextForPositionHTML(ctx, spec.kind, row)
      + (spec.kind === "bond" ? switchHTML() : "");
  case "have":
    // Одна позиція, а не весь вид: рядок ліворуч уже сказав, про кого
    // мова. Розкриття показує лоти, продажі, поповнення — те, з чого ця
    // позиція складається.
    return positionsTableHTML(ctx, d.positions, d.lots, d.sales, d.deposits, {
      only: ctx.item, title: spec.kind === "bond" ? bondLabel(ctx.key) : spec.title, info: spec.info,
      rowDetail, empty: EMPTY[spec.kind],
    });
  case "record":
    return writeHTML(ctx, spec, d, prices);
  }
}

// Порожні стани сторінок виду: кожна мусить пояснити свою порожнечу своїм
// голосом — «позиція з'явиться після покупки паперу» на сторінці вкладів
// було б порадою не в те місце.
const EMPTY = {
  bond: {
    text: "Папери з'являться тут після першої покупки.",
    action: { href: routeFor("buy"), label: "Записати покупку" },
  },
  fund: {
    text: "Сертифікати з'являться тут після першої операції: виписка — для брокера, "
      + "який її дає, запис руками — для решти.",
    action: { href: routeFor("portfolio/all/record/fund"), label: "Записати операцію" },
  },
  npf: {
    text: "Пенсійний рахунок з'явиться тут, коли буде заведений у довідниках.",
    action: { href: routeFor("settings/refs/main"), label: "Довідники" },
  },
  deposit: {
    text: "Вклади з'являться тут після першого відкритого.",
    action: { href: routeFor("portfolio/all/record/deposit"), label: "Відкрити вклад" },
  },
};

// itemsOfKind рахувала позиції виду для плитки «Позицій» — з тих самих
// даних, з яких будувалась таблиця, щоб число над таблицею й сама
// таблиця не розійшлись. Плитки виду більше немає (довід вище), а
// «скільки їх» тепер каже чип над майстер-списком — і рахує його
// chipsOf(master.js) з тих самих рядків, які показує список. Правило
// збереглось, місце змінилось.

// Експортів «на вид» — bonds/funds/npf/deposits — тут більше немає. Вони
// були сторінками, а сторінка виду перестала існувати: вид тепер зріз
// списку, а не адреса. Хто прийшов за ними зі старої закладки, потрапляє
// на перший рядок цього виду — таблиця переїздів у routes.js.

/** Резерв — п'ять панелей, а не шість, і це не непослідовність.
 *
 *  Панелі «Що зробити» в нього немає ЗА ПРИРОДОЮ: /api/reinvest виду
 *  «резерв» не віддає взагалі, бо реальної дохідності в резерву не
 *  існує — це гроші, і в сьогоднішніх гривнях вони дають мінус
 *  знецінення. Поставити його в один стовпчик із паперами можна було б
 *  лише вигадавши число, а вигадане число в головній колонці гірше за
 *  чесну відсутність (те саме сказано біля Locked у
 *  engine/reinvest.go).
 *
 *  Замість неї панель «Що далі» несе єдину пораду, яка тут доречна:
 *  скільки з вільних грошей варто відкласти перш ніж купувати.
 *
 *  І В РЕЗЕРВУ НЕМАЄ СМУГИ ЗАДАЧ, на відміну від решти позицій. У них
 *  смуга й панель дії відповідають на різне: смуга каже, що чекає
 *  рішення, а панель показує, що з цього виду варто взяти. Тут це одне й
 *  те саме речення. Задача виду «резерв» у черзі рівно одна —
 *  reserve-fill (state_tasks.go), — і панель «Що далі» вже несе її: той
 *  самий заголовок, та сама сума, лише повніша проза. Смуга дописувала б
 *  другий такий рядок за півекрана від першого.
 *
 *  Ціна названа вголос: проза резерву й далі існує у ДВОХ мовах — тут і в
 *  state_tasks.go, — і вони вже розійшлись; Home Assistant читає задачі,
 *  тобто бачить коротший варіант. Звести їх в одну можна лише перенісши
 *  текст у Go, і це окрема робота. А щойно з'явиться ДРУГА задача виду
 *  «резерв», рішення прибрати смугу треба переглянути: тоді вона
 *  перестане бути дублем. */
export async function reservePane(ctx, main) {
  const [ops, bonds, offers] = await Promise.all([
    ctx.soft("reserve", []), ctx.pane === "have" ? ctx.soft("reserve/bonds", []) : [],
    ctx.pane === "record" ? ctx.soft("reserve/offers", []) : []]);
  main.innerHTML = reservePaneHTML(ctx, ops, bonds, offers);
  wireReserveOffers(ctx, main, offers);
  wireReserveOps(ctx, main, ops);
  // Позики — у плитках «Стан». Форми додавання в них немає: позика
  // народжується галочкою на знятті у формі руху.
  wireCrud(ctx, main, {
    resource: "reserve-loans", path: (id) => "reserve/loans/" + id,
    title: "Позика", rows: ((ctx.summary || {}).reserve || {}).loans || [],
    fields: reserveLoanEditFields, body: reserveLoanBody,
    confirm: (l) => `Зняти з руху від ${dayMonth(l.date)} статус позики? Сам рух лишиться в журналі, `
      + "а ціль резерву перестане рости на її відсоток.",
    yes: "Зняти",
    msg: { edit: "Позику виправлено", del: "Позику знято" },
  });
  wireBonds(ctx, main); // разом із wireRefs
  wireDisclosures(main);
}

const wireReserveOps = (ctx, main, ops) => wireCrud(ctx, main, {
  resource: "reserve", form: "#resForm", title: "Рух резерву", rows: ops,
  fields: reserveFields, body: reserveBody, confirm: reserveDeleteQuestion,
  msg: {
    add: "Рух резерву записано", edit: "Рух резерву виправлено",
    del: "Рух видалено",
  },
});

/** Одне місце резерву: форма вже стоїть на ньому, під нею — його рухи. */
export async function reserveSpotPane(ctx, main) {
  const at = ctx.summary.reserve.holdings.find((h) => spotId(h) === ctx.item);
  const ops = (await ctx.soft("reserve", [])).filter((o) => spotId({
    currency: o.amount.currency, bank: o.bank, place: o.place }) === ctx.item);
  main.innerHTML = reserveFormHTML(ctx, at) + reserveJournalHTML(ops);
  wireReserveOps(ctx, main, ops);
  wireRefs(main);
}

function reservePaneHTML(ctx, ops, bonds, offers) {
  switch (ctx.pane) {
  default:
  case "state":
    // «Що далі» злите сюди, як і в позиції: поповнення — та сама відповідь
    // на «що з резервом», а не окреме місце.
    return (reserveTilesHTML(ctx) || `<div class="card">${empty(
      "Резерву ще немає",
      "Резерв — те, що доступне миттєво й без втрат, коли гроші раптом знадобились.",
      { href: routeFor("portfolio/reserve/record"), label: "Записати рух" })}</div>`)
      + reserveFillHTML(ctx);
  case "have":
    return reserveBondsHTML(bonds) + reserveJournalHTML(ops);
  case "record":
    return reserveFormHTML(ctx) + reserveOffersHTML(ctx, offers)
      + `<div class="card"><h2>Купити ОВДП у резерв</h2>${bondBuyFormHTML(ctx, { is_reserve: true })}</div>`;
  }
}
