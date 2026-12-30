// Форми ОВДП: купівля з підказкою по ISIN і продаж на вторинному ринку.

import { esc, money as fmtMoney, today } from "../format.js";
import {
  money as moneyField, num as numField, date as dateField,
  note as noteField, check as checkField, fxRate, formHTML,
} from "../fields.js";
import { refSelect, refSuggest, refValue, refAttr, wireRefs, wireSuggest } from "../refs.js";
import { wireCrud, inlineEdit } from "../crud.js";
import { CURRENCIES, isExternalBond } from "../constants.js";
import { seg } from "../routes.js";
import { reserveCashField, reserveCashBody, reserveCashGone, wireReserveCash } from "./money-cards.js";


/** Поля лота — один список і для купівлі, і для правки.
 *
 *  Правки в цього розділу доти НЕ БУЛО ЗОВСІМ, попри те, що
 *  PUT /api/lots/{id} існував від початку: помилку в ціні чи даті
 *  виправляли видаленням лота й повторним набором. Для лота це найдорожчий
 *  спосіб, бо разом із ним зникали прив'язані продажі (ON DELETE CASCADE),
 *  тобто одруківка в комісії коштувала всієї історії паперу. */
export const lotFields = (ctx, row = null) => [
  refSuggest({ name: "isin", ref: "bond", value: row ? row.isin : "", required: true }),
  numField("qty", "Кількість", { min: 1, required: true, value: row ? row.qty : "" }),
  moneyField("price_per_bond", "Ціна за папір (брудна)", {
    ph: "995.00", required: true, value: row ? row.price_per_bond.amount : "",
  }),
  moneyField("fee", "Комісія (сумарно)", { value: row ? row.fee.amount : "" }),
  refSelect(ctx, {
    name: "currency", ref: "currency", blank: "авто (з довідника)",
    value: row ? row.price_per_bond.currency : "",
  }),
  fxRate(),
  row && row.id ? "" : reserveCashField(),
  dateField("buy_date", "Дата купівлі", row ? { value: row.buy_date } : {}),
  refSelect(ctx, { name: "channel", ref: "broker", value: row ? row.channel || "" : "" }),
  // Властивість УГОДИ, а не паперу: той самий ISIN буває і в портфелі, і в
  // резерві. Позначений лот іде в резерв за ціною викупу й виходить із
  // часток, прогнозу й порад — так само, як резервний вклад.
  checkField("is_reserve", "Це резерв: брокер викупить без спреду",
    { checked: row ? !!row.is_reserve : false }),
  // Лише в правці наявного лота: куплений одразу в резерв є ним від купівлі.
  // Для ще не переведеного — сьогодні, інакше в резерв потрапили б і купони,
  // давно витрачені.
  ...(row && row.id ? [dateField("reserve_since", "У резерві з", {
    value: row.is_reserve ? row.reserve_since || "" : today(),
    title: "Діє разом із позначкою «Це резерв». Купони до цього дня лишаються в портфелі; порожньо — резерв від купівлі",
  })] : []),
  noteField("note", "Нотатка", row ? { value: row.note || "" } : {}),
];

/** Куди подивитись на щойно записаний лот: «Що маю» його паперу. */
export const lotOpen = (b) => (b && b.isin
  ? { href: `#/portfolio/${seg("bond:" + b.isin)}/have`, label: "відкрити папір" } : null);

export const lotBody = (f) => ({
  isin: f.isin.value.trim(),
  qty: parseInt(f.qty.value, 10),
  price_per_bond: f.price_per_bond.value.trim(),
  fee: f.fee.value.trim(),
  currency: refValue(f, "currency"),
  // Поки валюта гривня чи «авто», поле сховане (base.css, .fx-rate), а вписане в
  // ньому лишається: відмову сервера через нього не було б чим виправити.
  rate: ["", "UAH"].includes(refValue(f, "currency")) ? "" : f.rate.value.trim(),
  buy_date: f.buy_date.value,
  channel: refValue(f, "channel"),
  is_reserve: f.is_reserve.checked,
  reserve_since: f.reserve_since ? f.reserve_since.value : "",
  note: f.note.value.trim(),
  from_reserve: reserveCashBody(f),
});

/** Місця резерву — у валюті паперу. З курсом брокера платять гривнею, а лот
 *  лишається у валюті, тож таке зняття записують окремо. */
export const wireLotCash = (ctx, form) => wireReserveCash(ctx, form, (f) => {
  const cur = refValue(f, "currency");
  return {
    cur, bank: refValue(f, "channel"), to: f.is_reserve.checked ? "reserve" : "", date: f.buy_date.value,
    rated: !!cur && cur !== "UAH" && !!f.rate.value.trim(),
  };
});

// Аргумента lots тут більше немає: брокер приходить полем-посиланням, а
// воно бере список саме там, де він і живе, — об'єднання довідника з тим,
// що вже зустрічалось у лотах (app.js:_brokerList). Доти список лотів
// передавали сюди рівно заради випадайки брокера.
// prefill — ISIN, валюта й брокер, коли форма стоїть на рядку конкретного
// паперу: там вони вже відомі, і набирати їх удруге — найчастіша одруківка
// (ISIN із дванадцяти символів). is_reserve — форма стоїть на сторінці
// резерву.
export function bondBuyFormHTML(ctx, prefill = null) {
  const row = prefill ? {
    isin: prefill.isin || "", qty: "", fee: { amount: "" }, note: "",
    price_per_bond: { amount: "", currency: prefill.currency || "" },
    buy_date: today(), channel: prefill.channel || "", is_reserve: !!prefill.is_reserve,
  } : null;
  return formHTML({ id: "lotForm", fields: lotFields(ctx, row), submit: "Додати" })
    + `<div class="muted mt-sm" id="bondInfo"></div>
      <div class="note" id="lotReserveHint"${row && row.is_reserve ? "" : " hidden"}>Папір ляже в резерв за
        ціною викупу — тією, за якою цей брокер продає його сьогодні. Купони, погашення й виручка
        попередніх таких паперів і гроші погашених вкладів резерву в цього брокера підуть у покупку самі,
        хіба що вибереш гроші з резерву.</div>`;
}

/** Поля продажу. lots потрібні для випадайки лота — це та сама
 *  підстановка сутності, що й брокер, лише список приходить сторінкою, а
 *  не з ctx: лоти вантажить той, кому вони потрібні.
 *
 *  У правці — лише лот і нотатка: числа правляться в самому рядку (довід при
 *  wireSales), і вдруге вони тут були б старими щойно по тому, як їх там
 *  виправили. І лоти — лише того самого паперу: ціна й купон записані про
 *  нього. */
export const saleFields = (ctx, row = null, lots = []) => {
  const lot = refSelect(ctx, {
    name: "lot_id", ref: "lot", required: true, value: row ? String(row.lot_id) : "",
    items: lots.filter((l) => (row ? l.isin === row.isin && (l.remaining > 0 || l.id === row.lot_id) : l.remaining > 0)),
  });
  const note = noteField("note", "Нотатка", row ? { value: row.note || "" } : {});
  return row ? [lot, note] : [
    lot,
    dateField("sale_date", "Дата продажу"),
    numField("qty", "Кількість", { min: 1, required: true }),
    moneyField("clean_per_bond", "Чиста ціна/папір", { ph: "1001.50", required: true }),
    fxRate(),
    moneyField("accrued", "Накопичений купон (сумарно)"),
    note,
  ];
};

/** numbers — числа рядка, коли правлять лот чи нотатку: PUT замінює продаж
 *  цілком. */
export const saleBody = (f, numbers = null) => ({
  ...(numbers || {
    sale_date: f.sale_date.value,
    qty: parseInt(f.qty.value, 10),
    clean_per_bond: f.clean_per_bond.value.trim(),
    accrued: f.accrued.value.trim(),
    rate: f.rate.value.trim(),
  }),
  lot_id: parseInt(refValue(f, "lot_id"), 10),
  // Валюта продажу — з ЛОТА, а не з форми: продати можна лише те, що є, і
  // окреме поле валюти тут дозволяло б відповісти неправильно.
  currency: refAttr(f, "lot_id", "data-cur") || CURRENCIES[0],
  note: f.note.value.trim(),
});

export function bondSaleFormHTML(ctx, lots) {
  return formHTML({ id: "saleForm", fields: saleFields(ctx, null, lots), submit: "Записати" })
    + `<div class="sub mt">Записані продажі — у «Що маю» самого паперу, а проданого
        цілком — у «Проданих і погашених» під «Позиціями».</div>`;
}


// Числа продажу правляться НА МІСЦІ, без модалки, і це не непослідовність.
// Помилку в лоті видно одразу — він з'явився не з тим ISIN; у продажі не
// видно, бо на екрані стоїть уже ЗВЕДЕНИЙ результат, і розходження з
// випискою брокера на шість гривень не каже, котре з чотирьох полів набрано
// не так. Правити доводиться навпомацки, звіряючи результат, — а модалка
// ховає саме те число, за яким звіряються.
//
// Тіло збирається з усіх полів плюс lot_id і валюта з data-атрибутів:
// часткового оновлення бекенд не знає, і надіслати саму кількість означало б
// обнулити ціну.
//
// Модалка (✎) — для лота й нотатки, яких у рядку немає. Числа вона бере з
// полів рядка в мить збереження: щойно виправлена там ціна інакше тихо
// повернулась би до старої.
function wireSales(ctx, main, lots, sales) {
  const numbersOf = (row) => Object.fromEntries(
    [...main.querySelectorAll(`[data-sale="${row.id}"] .sale-f`)].map((el) =>
      [el.dataset.field, el.dataset.num ? Number(el.value) : el.value.trim()]));
  wireCrud(ctx, main, {
    resource: "sales", form: "#saleForm", title: "Продаж", rows: sales,
    // lots їдуть ЗАМИКАННЯМ, а не полем на ctx. Приліплене збоку поле тут
    // уже пробували (ctx._deposits свого часу) і відмовились: працює доти,
    // доки список вантажить рівно один розділ, а щойно їх двоє — котрийсь
    // мусить пам'ятати чуже правило.
    fields: (c, row) => saleFields(c, row, lots),
    body: (f, row) => saleBody(f, row && numbersOf(row)),
    confirm: (row, question) => question
      + " Реалізований результат і залишок лота повернуться до стану до нього.",
    msg: { add: "Продаж записано", edit: "Продаж виправлено", del: "Продаж скасовано" },
  });
  inlineEdit(ctx, main, {
    rows: "[data-sale]", fields: ".sale-f",
    path: (row) => "sales/" + row.dataset.sale,
    extra: (row) => ({
      lot_id: Number(row.dataset.lot), currency: row.dataset.cur, note: row.dataset.note || "",
    }),
    msg: "Продаж виправлено",
  });
}


export function wireBonds(ctx, main, lots = [], sales = []) {
  wireCrud(ctx, main, {
    resource: "lots", form: "#lotForm", title: "Лот", rows: lots,
    fields: lotFields, body: lotBody,
    confirm: (row, question) => question
      + (row.qty !== row.remaining ? " Продажі з нього теж зникнуть." : "") + reserveCashGone(row),
    msg: { add: "Лот додано", edit: "Лот виправлено", del: "Лот видалено" },
    open: lotOpen,
  });

  wireSales(ctx, main, lots, sales);

  // Проводка полів: «інший…» біля брокера й підказка ISIN. Обидві терплять
  // відсутність своїх цілей, тож один виклик покриває і сторінку з формою,
  // і сторінку з самою лише таблицею.
  wireRefs(main);
  wireSuggest(ctx, main);

  // Автозаповнення з довідника при виборі ISIN — далі лише коригуєш.
  // Живе тут, а не в refs.js: підказка вміє ВИБРАТИ сутність, а що робити
  // з рештою форми — питання цієї конкретної форми.
  const buyForm = main.querySelector("#lotForm");
  if (!buyForm) return;
  buyForm.elements.is_reserve.addEventListener("change", (e) => {
    main.querySelector("#lotReserveHint").hidden = !e.target.checked;
  });
  wireLotCash(ctx, buyForm);
  const isinInput = buyForm.elements.isin;
  isinInput.addEventListener("change", async () => {
    const isin = isinInput.value.trim();
    const info = main.querySelector("#bondInfo");
    if (!isin) { if (info) info.textContent = ""; return; }
    try {
      const b = await ctx.api("GET", "bonds/" + encodeURIComponent(isin));
      if (!b || !b.nominal) return;
      if (CURRENCIES.includes(b.nominal.currency)) {
        buyForm.currency.value = b.nominal.currency;
        buyForm.currency.dispatchEvent(new Event("input", { bubbles: true })); // «Гроші» — у цій валюті
      }
      // ОЗДП торгуються далеко від номіналу: 1 $ у полі ціни був би вигадкою.
      const ext = isExternalBond(b.isin);
      buyForm.price_per_bond.placeholder = ext ? "0.70345" : "995.00";
      if (!ext && !buyForm.price_per_bond.value.trim()) buyForm.price_per_bond.value = b.nominal.amount;
      if (info) {
        info.textContent = `${esc(b.descr || "")} · ${b.rate_pct}% · погашення ${esc(b.maturity)}`
          + ` · номінал ${fmtMoney(b.nominal)}`;
      }
    } catch (_) { if (info) info.textContent = ""; }
  });
}
