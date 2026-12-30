// Операції з сертифікатами фондів: журнал, виписка, видалення.
//
// Модуль спільний, а не частина розділу: його читають і «Портфель», і
// «Гроші». Доти журнал лежав у views/portfolio.js, і «Гроші» імпортували
// його звідти — тобто розділ був сховищем даних для сусіднього розділу, і
// те, який відрендериться першим, вирішувало, що побачить інший.

import { esc, curSym, cur2 as fmtCur, money as fmtMoney, dayMonth, today } from "./format.js";
import { FUND_KIND } from "./constants.js";
import {
  money as moneyField, num as numField, date as dateField,
  note as noteField, selectOf, formHTML,
} from "./fields.js";
import { refSelect, refValue } from "./refs.js";
import { routeFor } from "./routes.js";
import { wireCrud } from "./crud.js";
import { opsGrid, actionsCol } from "./grid.js";


// Журнал операцій із фондами на час одного рендеру: таблиці позицій,
// лотів, продажів і дивідендів усі читають той самий список, і тягнути
// його чотири рази заради цього не варто.
//
// Розділ «Гроші» теж будує з нього таблиці виписки, тому список і
// живе тут, а не всередині сторінки: заповнює його той, хто
// першим прийшов, а читають обидва.
let fundOps = [];
export function setFundOps(ops) { fundOps = ops || []; }


// --- сертифікати фондів ---
// Розкладено так само, як облігації: позиції, під ними лоти (купівлі),
// далі продажі й дивіденди — кожне своєю таблицею з власною формою.
// Спільного хронологічного журналу свідомо немає: у портфелі питання не
// «що відбувалось», а «що в мене є і з чого воно склалось».
//
// Форма кожного розділу працює і на «додати», і на «виправити»:
// прихований id перемикає POST на PUT, і другого набору полів не треба.
// Спільний будівельник таблиць операцій фонду: «Портфель» показує все про
// ОДИН фонд (filter), «Імпорт» — продажі й дивіденди всіх. Одна реалізація
// на двох, бо дві копії однієї таблиці рано чи пізно розходяться.
//
// COLS — СЕРЕДНІ колонки, ті, що різняться від виду до виду: у купівлі це
// кількість, ціна й сплачено, у дивіденда — нараховано, податок і чистими.
// Обрамлення (номер, фонд, дата, брокер, нотатка, дії) однакове в усіх
// трьох, тож і описане в самій таблиці один раз.
const QTY_COLS = [
  { key: "qty", label: "К-сть", num: true, cell: (o) => String(o.qty) },
  { key: "price", label: "Ціна", num: true, cell: (o, c) => c.price(o) },
];
const TAX_COL = { key: "tax", label: "Податок", num: true, cell: (o, c) => c.tax(o) };
const COLS = {
  buy: [...QTY_COLS,
    { key: "amount", label: "Сплачено", num: true, cell: (o, c) => c.money(o.amount) }],
  sell: [...QTY_COLS,
    { key: "amount", label: "Отримано", num: true, cell: (o, c) => c.money(o.amount) }, TAX_COL],
  dividend: [
    { key: "amount", label: "Нараховано", num: true, cell: (o, c) => c.money(o.amount) }, TAX_COL,
    { key: "net", label: "Чистими", num: true,
      cell: (o) => fmtCur(Number(o.amount.amount) - Number((o.tax || {}).amount || 0),
        curSym(o.amount.currency)) },
  ],
};

/** Операція в підписі кнопки й у питанні. Вид — у знахідному відмінку, і
 *  іншим за називний він буває лише в купівлі. */
const opName = (o) => `${o.kind === "buy" ? "купівлю" : FUND_KIND[o.kind] || o.kind} ${o.fund} від ${
  dayMonth(o.date)}, ${fmtMoney(o.amount)}`;

export function fundTable(ctx, kind, empty, filter) {
  const ops = fundOps || [];
  const money = (m) => (m ? fmtCur(m.amount, m.currency) : "—");
  // Найновіші зверху: дивишся майже завжди на щойно імпортоване.
  const rows = ops.filter((o) => o.kind === kind && (!filter || filter(o)))
    .sort((a, b) => (a.date < b.date ? 1 : a.date > b.date ? -1 : b.id - a.id));
  // Набір форматерів для клітинок, які в кожної таблиці свої.
  const cellFmt = {
    money,
    price: (o) => (o.qty > 0 && o.amount ? (Number(o.amount.amount) / o.qty).toFixed(4) : ""),
    tax: (o) => (o.tax && Number(o.tax.amount) > 0 ? money(o.tax) : ""),
  };
  return opsGrid({
    cols: [
      { key: "id", label: "ID", num: true, prio: 3, cell: (o) => String(o.id) },
      // На сторінці одного фонду назва вже стоїть над таблицею, а на
      // телефоні саме вона виштовхувала ✎ і ✕ за край.
      ...(filter ? [] : [{ key: "fund", label: "Фонд", cell: (o) => esc(o.fund) }]),
      ...COLS[kind].map((c) => ({ ...c, cell: (o) => c.cell(o, cellFmt) })),
      { key: "date", label: "Дата", cell: (o) => esc(o.date) },
      { key: "broker", label: "Брокер", prio: 3, cell: (o) => esc(o.broker || "") },
      { key: "note", label: "Нотатка", cls: "muted", prio: 3, cell: (o) => esc(o.note || "") },
      actionsCol("funds", { label: opName }),
    ],
    rows,
    caption: `Операції з сертифікатами (${FUND_KIND[kind] || kind}): дата, суми`,
    empty,
  });
}

/** Поля операції з сертифікатом — один список і для запису руками, і для
 *  правки.
 *
 *  ФОРМА ДОДАВАННЯ З'ЯВИЛАСЬ, і ось чому попереднє рішення («її немає й не
 *  планується: записи приносить виписка») більше не тримає цілком. Воно
 *  стояло на тому, що брокер із фондами один і в нього є виписка. З другим
 *  брокером, виписки якого ми не читаємо, руками — єдиний вхід. Сам довід
 *  при цьому чинний, лише звузився: другий вхід для тих самих даних
 *  розійшовся б із випискою, тому руками не пишуть ТУДИ, КУДИ ПИШЕ ВИПИСКА.
 *  Це властивість брокера (brokers.entry, міграція 0072): у формі додавання
 *  брокерів «виписка» немає в списку ("broker-manual" у refs.js), а сервер
 *  відхиляє такий POST і повз форму (manualFundOpAllowed).
 *
 *  Додавання від правки відрізняє id: prefill (фонд і брокер рядка, на якому
 *  стоїть форма) — теж row, але без id.
 *
 *  ПРАВКА лишилась для всіх рядків, і ось із чим її треба знати. Повторний
 *  імпорт розпізнає вже заведений рядок за четвіркою (дата, фонд, вид,
 *  кількість, сума) — fundKey в handlers_import.go. Виправив будь-що з цієї
 *  четвірки — і наступний імпорт тієї самої виписки принесе початковий рядок
 *  ще раз, уже як окремий запис. Податок, брокер і нотатка в розпізнавання
 *  не входять, тож правляться без наслідків, і саме вони найчастіше й
 *  бувають неправильні у виписці.
 *
 *  Тому попередження стоїть У САМІЙ модалці, а не лише тут: читає його
 *  той, хто править, а не той, хто читає код.
 *
 *  Валюти у формі немає навмисно: вона властивість фонду, а не операції
 *  (store.fundRef). Новий фонд заводиться гривневим; інша валюта — одна
 *  правка в довіднику фондів. */
export const fundOpFields = (ctx, row = null) => {
  const adding = !(row && row.id);
  return [
    refSelect(ctx, { name: "fund", ref: "fund", value: row ? row.fund : "", required: adding }),
    selectOf("kind", "Вид", Object.entries(FUND_KIND), row ? row.kind : "buy"),
    dateField("date", "Дата", row ? { value: row.date } : {}),
    numField("qty", "Кількість", { min: 0, value: row ? row.qty : "" }),
    moneyField("amount", "Сума", { required: true, value: row ? row.amount.amount : "" }),
    moneyField("tax", "Податок", { value: row && row.tax ? row.tax.amount : "" }),
    refSelect(ctx, {
      name: "broker", ref: adding ? "broker-manual" : "broker",
      value: row ? row.broker || "" : "", required: adding,
    }),
    noteField("note", "Нотатка", row ? { value: row.note || "" } : {}),
    // Попередження про повторний імпорт — лише правці: у формі додавання
    // брокера з випискою немає зовсім, тож і попереджати нема про що.
    adding ? "" : `<div class="note">Дата, фонд, вид, кількість і сума — те, за чим повторний
      імпорт упізнає вже заведений рядок. Виправиш щось із них — і та сама виписка
      наступного разу принесе початковий запис ще раз, окремим рядком. Податок,
      брокер і нотатка на це не впливають.</div>`,
  ];
};

/** Чи операції цього брокера приносить виписка. Без регістру — як сервер. */
const viaStatement = (ctx, broker) => !!broker && (ctx.brokers || []).some((b) =>
  b.entry === "statement" && b.name.toLowerCase() === String(broker).toLowerCase());

/** Форма ручного запису операції фонду — ті самі fundOpFields, що й у
 *  модалці правки.
 *
 *  prefill — фонд і брокер, коли форма стоїть на рядку конкретного фонду:
 *  набирати назву фонду вдруге — найчастіша одруківка, і вона завела б
 *  другий фонд із майже тією самою назвою. Брокер «виписка» не
 *  підставляється: refSelect дописав би його в список як обране значення, і
 *  форма запропонувала б рівно той запис, який сервер відхилить. */
export function fundOpFormHTML(ctx, prefill = null) {
  const row = prefill ? {
    fund: prefill.fund || "", kind: "buy", date: today(), qty: "",
    amount: { amount: "" }, tax: null, note: "",
    broker: viaStatement(ctx, prefill.broker) ? "" : prefill.broker || "",
  } : null;
  // Пояснення стоїть ПІД формою, а не полем у ній: сітка форми віддала б
  // йому клітинку поруч із податком, і абзац розсунув би рядок полів.
  return formHTML({ id: "fundOpForm", fields: fundOpFields(ctx, row), submit: "Додати" })
    + `<div class="sub">У списку брокерів лише ті, чиї операції вносять руками (це задається
      в довідниках, у рядку брокера). Для брокера з випискою —
      <a class="lnk" href="${routeFor("portfolio/all/statement")}">завантаж виписку</a>.</div>`;
}

/** Чи всі операції фонду лежать у брокерів «виписка». Тоді форма на його
 *  рядку не потрібна: фонд цілком веде виписка, і вхід для нього — файл. */
export function fundViaStatement(ctx, fund) {
  const ops = (fundOps || []).filter((o) => o.fund === fund);
  return ops.length > 0 && ops.every((o) => viaStatement(ctx, o.broker));
}

/** Брокер останньої операції фонду — для підстановки у форму на його рядку. */
export function fundLastBroker(fund) {
  const ops = (fundOps || []).filter((o) => o.fund === fund && o.broker)
    .sort((a, b) => (a.date < b.date ? -1 : a.date > b.date ? 1 : a.id - b.id));
  return ops.length ? ops[ops.length - 1].broker : "";
}

/** День останнього продажу фонду: у розпроданого це день, коли він скінчився. */
export const fundSoldOn = (fund) => (fundOps || [])
  .filter((o) => o.fund === fund && o.kind === "sell").map((o) => o.date).sort().pop() || "";

export const fundOpBody = (f) => ({
  fund: refValue(f, "fund"),
  kind: f.kind.value,
  date: f.date.value,
  qty: parseInt(f.qty.value, 10) || 0,
  amount: f.amount.value.trim(),
  tax: f.tax.value.trim(),
  broker: refValue(f, "broker"),
  note: f.note.value.trim(),
});

// Те, що принесла виписка: продажі й дивіденди. Живе на вкладці
// «Імпорт», бо саме туди йдеш перевіряти, чи все зайшло правильно.
export function fundStatementHTML(ctx) {
  if (!(fundOps || []).length) return "";
  return `<div class="card"><h2>Продажі сертифікатів</h2>
      <div class="note">Що принесла виписка. Тут же ✎ і ✕, якщо принесла не те.</div>
      ${fundTable(ctx, "sell", "Продажів ще не було.")}
    </div>
    <div class="card"><h2>Дивіденди фондів</h2>
      ${fundTable(ctx, "dividend", "Дивідендів ще не було.")}
    </div>`;
}

// Правка операції фонду З'ЯВИЛАСЬ, і ось чому попереднє рішення
// («тільки видалення, бо записи приходять з виписки») більше не тримає.
//
// Аргумент був про два джерела правди. Але ✕ у цій же таблиці вже його
// порушував: видалити рядок виписки — теж розійтися з нею, просто
// грубіше. І найчастіша помилка виписки — податок, якого вона або не
// показує, або показує не в тій колонці; лікувати це видаленням усього
// рядка означало втратити ще й купівлю.
//
// Наслідок повторного імпорту названий у самій модалці (fundOpFields), бо
// читати його має той, хто править.
//
// Форма додавання (#fundOpForm) стоїть не на кожній сторінці, де є журнал;
// wireCrud відсутність форми терпить, тож селектор передається завжди.
export function wireFundOps(ctx, main) {
  wireCrud(ctx, main, {
    resource: "funds", form: "#fundOpForm", title: "Запис", rows: fundOps || [],
    fields: fundOpFields, body: fundOpBody,
    confirm: (o, question) => {
      // Нога конвертації йде разом із парною (store.DeleteFundOp): питання
      // мусить це назвати, інакше зникла друга нога читалась би як поломка.
      const pair = o.pair_id ? (fundOps || []).find((x) => x.id === o.pair_id) : null;
      const both = pair
        ? ` Це конвертація — разом зникне й ${FUND_KIND[pair.kind] || pair.kind} ${pair.fund}.`
        : "";
      return question + both + " Позиція й ціна перерахуються.";
    },
    msg: { add: "Операцію записано", edit: "Запис виправлено", del: "Запис видалено" },
  });
}
