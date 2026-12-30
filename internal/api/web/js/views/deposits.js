// Строкові вклади: форма, поповнення, закриття, архів.
//
// «Установа», а не «Банк»: сюди ж лягає роздрібна корпоративна облігація
// (NovaPay), і емітент у неї не банк. Довід — у шапці domain/deposit.go.

import { esc, dayMonth, money as fmtMoney } from "../format.js";
import { onSubmit, failed } from "../forms.js";
import {
  money as moneyField, pct as pctField, date as dateField,
  note as noteField, check as checkField, selectOf, formHTML,
} from "../fields.js";
import { refSelect, refValue, wireRefs } from "../refs.js";
import { wireCrud } from "../crud.js";
import { opsGrid, actionsCol } from "../grid.js";
import { PAYOUT_LABEL } from "../constants.js";
import { currency } from "../currency.js";
import { reserveCashField, reserveCashBody, reserveCashGone, wireReserveCash } from "./money-cards.js";


// Виплата відсотків — скінченний список, і підписи до нього вже живуть у
// constants.js: та сама мапа підписує вклад у єдиній таблиці позицій.
// Доти цей список був вписаний у форму окремо, і два джерела одних і тих
// самих трьох слів розійшлись би на першій же зміні формулювання.
const PAYOUTS = Object.entries(PAYOUT_LABEL);

/** Поля вкладу — один список і для відкриття, і для правки. Правку від
 *  заповненої форми нового (depositPrefill) відрізняє id.
 *
 *  Правки вкладу доти не було: PUT існував, але кликали його рівно двома
 *  вузькими латками — перемикачем «поповнюваний» і закриттям. Одруківку в
 *  ставці чи даті погашення виправити було нічим, а вклад — саме той
 *  запис, де одруківка тиха: 16.5 замість 15.6 не виглядає помилкою ніде,
 *  крім самої виписки банку. */
export const depositFields = (ctx, row = null) => [
  refSelect(ctx, { name: "bank", ref: "broker", label: "Установа", value: row ? row.bank : "" }),
  refSelect(ctx, {
    name: "currency", ref: "currency",
    value: row ? row.principal.currency : "UAH",
  }),
  moneyField("principal", "Тіло", {
    ph: "100000.00", required: true, value: row ? row.principal.amount : "",
  }),
  row && row.id ? "" : reserveCashField(),
  pctField("rate_pct", "Ставка, %", {
    ph: "16.5", required: true, value: row ? row.rate_pct : "",
  }),
  dateField("open_date", "Відкрито", row && row.id ? { value: row.open_date } : {}),
  dateField("maturity_date", "Погашення", {
    required: true, value: row ? row.maturity_date : "",
  }),
  selectOf("payout", "Виплата відсотків", PAYOUTS, row ? row.payout : "end"),
  checkField("capitalized", "Капіталізація", { checked: row ? !!row.capitalized : false }),
  checkField("replenishable", "Поповнюваний", { checked: row ? !!row.replenishable : false }),
  // Дві властивості ДОГОВОРУ, а не строку, і саме тому вони тут, а не
  // виводяться з дат. «Резервний» переносить тіло з вкладів у подушку —
  // тобто зі знаменника видів і зі списку «Що купити». «Відкличний» каже,
  // що гроші можна забрати достроково: за ЦКУ строковий вклад фізособи
  // безвідкличний, доки в договорі не написано інакше, тож типове
  // значення — не поставлено.
  checkField("is_reserve", "Це резерв", { checked: row ? !!row.is_reserve : false }),
  checkField("revocable", "Відкличний (можна забрати достроково)",
    { checked: row ? !!row.revocable : false }),
  // Третя властивість того самого роду: чиї це гроші. Не прапорець, а
  // посилання, бо цілей багато — «на авто» і «на ремонт» лежать різними
  // вкладами. З подушкою взаємовиключне: перевіряє бекенд і каже словами.
  //
  // Заради чого воно взагалі: доти гроші цілей лежали під нуль, а ціна
  // самої цілі росла на інфляцію. Вклад — єдине, що це зупиняє.
  refSelect(ctx, {
    name: "goal_id", ref: "goal", value: row ? (row.goal_id || "") : "",
    title: "Тіло такого вкладу йде в ціль, а не в портфель: у поради він не потрапляє",
  }),
  // Порожнє — «за законом»: ставка на дату кожної виплати (19,5% до
  // грудня 2024, далі 23%). Число — лише для договору зі своєю ставкою.
  pctField("tax_pct", "Податок, %", {
    ph: "за законом", value: row && !row.tax_by_law ? row.tax_pct : "",
  }),
  noteField("note", "Нотатка", row ? { value: row.note || "" } : {}),
];

/** Тіло вкладу. PUT шле вклад ЦІЛКОМ, тож поля закриття мусять їхати
 *  разом із рештою — інакше правка ставки мовчки «відкрила» б назад
 *  розірваний вклад.
 *
 *  closed — те, чого у формі немає: при відкритті його ще не існує, а при
 *  правці воно лежить у самому записі. Доти цю перекладку робили двічі
 *  (окремо перемикач «поповнюваний», окремо закриття), і забутий у другій
 *  копії replenishable свого часу мовчки скидав прапорець. */
export const depositBody = (f, closed = {}) => ({
  bank: refValue(f, "bank"),
  currency: refValue(f, "currency"),
  principal: f.principal.value.trim(),
  rate_pct: f.rate_pct.value.trim(),
  open_date: f.open_date.value,
  maturity_date: f.maturity_date.value,
  payout: f.payout.value,
  capitalized: f.capitalized.checked,
  replenishable: f.replenishable.checked,
  is_reserve: f.is_reserve.checked,
  revocable: f.revocable.checked,
  goal_id: refValue(f, "goal_id"),
  tax_pct: f.tax_pct.value.trim(),
  note: f.note.value.trim(),
  closed_date: closed.date || "",
  closed_amount: closed.amount || "",
  from_reserve: reserveCashBody(f),
});

// Те саме тіло, зібране не з форми, а з уже завантаженого запису: ним
// користуються вузькі латки, які міняють ОДНЕ поле, — перемикач у рядку й
// форма розірвання.
function bodyFromRow(d, patch) {
  return {
    bank: d.bank, currency: d.principal.currency,
    principal: d.principal.amount, rate_pct: String(d.rate_pct),
    open_date: d.open_date, maturity_date: d.maturity_date,
    payout: d.payout, capitalized: !!d.capitalized,
    replenishable: !!d.replenishable,
    is_reserve: !!d.is_reserve, revocable: !!d.revocable,
    goal_id: d.goal_id ? String(d.goal_id) : "",
    tax_pct: d.tax_by_law ? "" : String(d.tax_pct), note: d.note || "",
    closed_date: d.closed_date || "", closed_amount: (d.closed_amount || {}).amount || "",
    ...patch,
  };
}


// Питання перед видаленням вкладу називає, що зникне разом із ним:
// сервер стирає й поповнення (DeleteTermDeposit), а типове «Видалити
// вклад?» про це мовчало.
function depositDeleteQuestion(row, question) {
  const n = (row.topups || []).length;
  return question + (n ? ` Разом із ним зникне поповнень: ${n}.` : "")
    + reserveCashGone(row, ...(row.topups || []));
}

/** Чим вклад названий у підписах кнопок і питаннях. Самої установи мало: в
 *  одному банку вкладів буває кілька. */
export const depositName = (d) => `вклад${d.bank ? ` «${d.bank}»` : ""} від ${
  dayMonth(d.open_date)}, ${fmtMoney(d.principal)}`;

/** Чим заповнити новий вклад, коли відомо, звідки гроші: установа, валюта, сума
 *  й чиї вони. key — номер вкладу, що гаситься, або погашене, яке вже лежить
 *  готівкою («reserve:UAH:nord», «goal:7:UAH:nord»; так само його називає задача,
 *  state_tasks.go); саме «reserve» — нова сходинка резерву, і про неї відомо лише
 *  це. Такого вже немає — null, тобто порожня форма.
 *
 *  Сума — та, що справді чекає в установі; доки вклад іще живий, це його тіло.
 *  Ставки й строку не підставляємо: у нового вкладу вони свої, а скопійовані
 *  старі лягли б у базу непоміченими. */
export function depositPrefill(ctx, deposits, key) {
  const { reserve, goals } = ctx.summary || {};
  const lying = [["reserve", reserve], ...(goals || []).map((g) => [`goal:${g.id}`, g])]
    .flatMap(([whose, x]) => ((x || {}).repaid || []).map((r) => ({ ...r, whose })));
  const d = (deposits || []).find((x) => String(x.id) === key);
  const alive = !!d && !d.matured;
  const from = d && { whose: d.is_reserve ? "reserve" : `goal:${d.goal_id || ""}`, bank: d.bank, currency: d.principal.currency };
  const id = (r) => `${r.whose}:${r.currency}:${r.bank || ""}`;
  const cash = alive ? null : lying.find((r) => id(r) === (from ? id(from) : key));
  const src = from || cash || (key === "reserve" ? { whose: key, currency: "UAH" } : null);
  if (!src) return null;
  return {
    bank: src.bank || "", is_reserve: src.whose === "reserve", payout: "end",
    goal_id: src.whose === "reserve" ? "" : src.whose.slice("goal:".length),
    principal: { currency: src.currency, amount: cash ? cash.amount.toFixed(2) : alive ? d.balance.amount : "" },
    rate_pct: "", maturity_date: "", tax_by_law: true, until: alive ? d.maturity_date : "",
  };
}

export function depositFormHTML(ctx, prefill = null) {
  // Вклад іще живий — попереджаємо до форми, а не після: записаний зараз новий
  // порахував би ті самі гроші вдруге. У сам день погашення теж: доки виплату не
  // відмічено, старий вклад рахується до півночі (domain.Arrived).
  const early = prefill && prefill.until
    ? `<div class="note">${prefill.bank ? `Вклад у ${esc(prefill.bank)}` : "Вклад"} гаситься ${
      dayMonth(prefill.until)}. Новий на ці самі гроші записуй, коли відмітиш виплату «Отримано», або наступного дня. Раніше вони порахуються двічі.</div>`
    : "";
  return early + formHTML({ id: "termDepForm", fields: depositFields(ctx, prefill), submit: "Додати" });
}

/** Дохід, що чекає на цей вклад: сума задачі «можна поповнити» (state_tasks.go).
 *  Лише коли вона у валюті самого вкладу — перераховану вписувати не можна. */
function waitingFor(ctx, dep) {
  const t = (((ctx || {}).summary || {}).tasks || [])
    .find((x) => x.action === "top-up-deposit" && x.ref === `deposit:${dep.id}`);
  return t && dep.principal.currency === currency() ? Number(t.amount_uah).toFixed(2) : "";
}

/** Поля поповнення. Валюти серед них немає навмисно: її задає вклад, і
 *  питати означало б дозволити відповісти неправильно.
 *
 *  Тіло вкладу — лише підказка. Доти воно стояло в самому полі, і після запису
 *  теж: зайве натискання «Поповнити» подвоювало вклад. */
export const topupFields = (ctx, row = null, dep = null) => [
  dateField("date", "Дата поповнення", row ? { value: row.date } : {}),
  moneyField("amount", "Сума", {
    required: true, ph: dep ? dep.principal.amount : "",
    value: row ? row.amount.amount : dep ? waitingFor(ctx, dep) : "",
  }),
  row ? "" : reserveCashField(),
];

export const topupBody = (f) => ({
  date: f.date.value,
  amount: f.amount.value.trim(),
  from_reserve: reserveCashBody(f),
});

/** Форма поповнення одного вкладу. Атрибут із номером вкладу — на самій
 *  формі: форм на сторінці стільки ж, скільки поповнюваних вкладів, і
 *  розрізняти їх треба до того, як хоч одну буде підв'язано. */
export function topupFormHTML(ctx, d) {
  return formHTML({
    fields: topupFields(ctx, null, d), submit: "Поповнити",
    attrs: { "data-topup-form": d.id },
  });
}

/** Поля дострокового розірвання. Банк перерахує відсотки сам за штрафною
 *  ставкою — ми лише вводимо те, що реально прийшло на рахунок.
 *
 *  У правці обидва поля необовʼязкові: порожня дата скасовує розірвання, і
 *  вклад, закритий помилково, не доводиться видаляти й заводити заново. */
export const closeFields = (ctx, d, row = null) => [
  dateField("closed_date", "Дата розірвання",
    row ? { value: row.closed_date } : { required: true }),
  moneyField("closed_amount", "Отримано (тіло + відсотки)", {
    ph: (d.balance || {}).amount || "", required: !row,
    value: row ? (row.closed_amount || {}).amount || "" : "",
  }),
  row ? `<div class="note">Порожня дата — вклад знову відкритий.</div>` : "",
];

export function closeFormHTML(ctx, d) {
  return formHTML({
    fields: closeFields(ctx, d), submit: "Підтвердити розірвання",
    attrs: { "data-close-form": d.id },
  });
}

/** Сам запис вкладу, якого вже немає, — розірваного або погашеного. */
export function goneDepositHTML(dep) {
  return opsGrid({
    cols: [
      { key: "principal", label: "Тіло", num: true, cell: (d) => fmtMoney(d.principal) },
      { key: "open_date", label: "Відкрито", cell: (d) => esc(d.open_date) },
      ...(dep.closed_date ? [
        { key: "closed_date", label: "Розірвано", cell: (d) => esc(d.closed_date) },
        { key: "closed_amount", label: "Отримано", num: true, cell: (d) => fmtMoney(d.closed_amount) },
        // Власний ресурс, а не "term-deposits": правка тут — САМЕ розірвання
        // (дата й отримана сума), а не повна форма вкладу. Доти правки не
        // було зовсім, і одруківку в отриманій сумі виправляли лише
        // видаленням вкладу разом з усією його історією.
        actionsCol("closed-deposits", { label: (d) => "закритий " + depositName(d) }),
      ] : [
        { key: "maturity_date", label: "Погашено", cell: (d) => esc(d.maturity_date) },
        actionsCol("term-deposits", { label: depositName }),
      ]),
    ],
    rows: [dep],
    caption: `Вклад ${esc(dep.bank || "")}, якого вже немає: тіло й дати`,
  });
}


export function wireDeposits(ctx, main, deposits = []) {
  const byId = new Map((deposits || []).map((d) => [String(d.id), d]));

  wireCrud(ctx, main, {
    resource: "term-deposits", form: "#termDepForm", title: "Вклад", rows: deposits,
    fields: depositFields,
    // Поля закриття беруться з САМОГО запису, бо у формі їх немає: при
    // відкритті вкладу їх ще не існує, а при правці вони вже лежать у
    // рядку. Без цього збереження ставки надіслало б порожні closed_* —
    // тобто мовчки «відкрило» б назад розірваний вклад.
    body: (f, row) => depositBody(f, row
      ? { date: row.closed_date, amount: (row.closed_amount || {}).amount }
      : {}),
    confirm: depositDeleteQuestion,
    msg: { add: "Вклад додано", edit: "Вклад виправлено", del: "Вклад видалено" },
  });
  wireReserveCash(ctx, main.querySelector("#termDepForm"), (f) => ({
    cur: refValue(f, "currency"), bank: refValue(f, "bank"), date: f.open_date.value,
    to: f.is_reserve.checked ? "reserve" : refValue(f, "goal_id"), until: f.maturity_date.value,
  }));

  // Перемикач «поповнюваний» просто на рядку: це властивість вкладу, яку
  // дізнаєшся вже після відкриття, і відкривати заради неї модалку було б
  // надміру.
  main.querySelectorAll("[data-repl]").forEach((cb) =>
    cb.addEventListener("change", async () => {
      const d = byId.get(cb.dataset.repl);
      if (!d) return;
      try {
        await ctx.api("PUT", "term-deposits/" + d.id,
          bodyFromRow(d, { replenishable: cb.checked }));
        ctx.toast(cb.checked ? "Вклад поповнюваний" : "Вклад не поповнюваний");
        ctx.reload();
      } catch (err) {
        // Галочку повертаємо назад: інакше на екрані лишився б стан, якого
        // на сервері немає.
        failed(ctx, err);
        cb.checked = !cb.checked;
      }
    }));

  // Поповнення — вкладений ресурс, тож ім'я в розмітці несе ще й номер
  // вкладу: інакше проводка першого вкладу підв'язала б кнопки всіх.
  (deposits || []).forEach((d) => {
    const form = `[data-topup-form="${d.id}"]`;
    wireReserveCash(ctx, main.querySelector(form), (f) => ({
      cur: d.principal.currency, bank: d.bank || "", date: f.date.value,
      to: d.is_reserve ? "reserve" : String(d.goal_id || ""), until: d.maturity_date,
    }));
    wireCrud(ctx, main, {
      resource: "topups:" + d.id, title: "Поповнення", rows: d.topups || [],
      path: (id) => "term-deposits/" + d.id + "/topups/" + id,
      createPath: "term-deposits/" + d.id + "/topups",
      form,
      fields: (c, row) => topupFields(c, row, d),
      body: topupBody,
      confirm: (row, question) => question + reserveCashGone(row),
      msg: {
        add: "Поповнення додано", edit: "Поповнення виправлено",
        del: "Поповнення видалено",
      },
    });
  });

  // Правка розірвання — тим самим PUT, що й саме розірвання (нижче).
  wireCrud(ctx, main, {
    resource: "closed-deposits", title: "Закритий вклад",
    rows: (deposits || []).filter((d) => d.closed_date),
    path: (id) => "term-deposits/" + id,
    fields: (c, row) => closeFields(c, row, row),
    body: (f, row) => bodyFromRow(row, {
      closed_date: f.closed_date.value,
      closed_amount: f.closed_amount.value.trim(),
    }),
    confirm: depositDeleteQuestion,
    msg: { edit: "Розірвання виправлено", del: "Вклад видалено" },
  });

  // Розірвання = PUT усього вкладу з проставленими closed_*: банк
  // перерахує відсотки сам за штрафною ставкою, ми лише вводимо отриману
  // суму.
  main.querySelectorAll("[data-close-form]").forEach((f) =>
    onSubmit(ctx, f, () => {
      const d = byId.get(f.dataset.closeForm);
      if (!d) return null;
      return {
        method: "PUT", path: "term-deposits/" + d.id,
        body: bodyFromRow(d, {
          closed_date: f.closed_date.value,
          closed_amount: f.closed_amount.value.trim(),
        }),
        msg: "Вклад закрито",
      };
    }));

  wireRefs(main);
}
