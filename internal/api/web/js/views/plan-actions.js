// Дії: точкові рішення на дату — перевести майбутні внески в іншу валюту
// або замкнути суму під ставку на строк.
//
// Разом із ними тут capitalAt: підказка «капітал на цю дату ≈ …»
// потрібна саме формі замка й більше нікому. Своє означення росту капіталу
// вона НЕ вигадує — читає криву, що приїхала зі стрічкою; четверте
// означення в браузері розійшлося б із трьома наявними в двигуні.

import { esc, today, money as fmtMoney, uah0 as fmtUAH, pct, dayMonth, humanMonths } from "../format.js";
import { onSubmit, onDelete, openEdit } from "../forms.js";
import { currency } from "../currency.js";
import {
  money as moneyField, num as numField, text as textField, date as dateField,
  note as noteField, formHTML,
} from "../fields.js";
import { refSelect } from "../refs.js";
import { opsGrid } from "../grid.js";
import { disclosure } from "../disclosure.js";
import { contribTriad, needLine } from "../contrib.js";

// ---------- дії: список ----------

// Деталь рядка — те, що різнить дію: частки для set_shares, сума й строк
// для lock. Спільної форми в них немає, тож і колонка не вдає, що є.
function planActionDetail(a) {
  if (a.type === "set_shares") {
    const bits = [
      a.usd_share_pct != null ? `USD ${pct(a.usd_share_pct, 0)}` : null,
      a.eur_share_pct != null ? `EUR ${pct(a.eur_share_pct, 0)}` : null,
    ].filter(Boolean);
    return bits.join(", ") || "—";
  }
  const term = a.months > 0 ? humanMonths(a.months) : "безстроково";
  return `${fmtMoney(a.amount)} під ${pct(a.rate_pct)} · ${esc(term)}`;
}

export function planActionsListHTML(actions) {
  const rows = actions.slice()
    .sort((a, b) => (a.date < b.date ? -1 : a.date > b.date ? 1 : 0));
  return opsGrid({
    cols: [
      { key: "date", label: "Дата", cell: (a) => esc(dayMonth(a.date)) },
      { key: "type", label: "Тип", cell: (a) => `<span class="pill ${
        a.type === "lock" ? "coupon" : "early"}">${a.type === "lock" ? "замок" : "частки"}</span>` },
      { key: "name", label: "Назва", cell: (a) => esc(a.name || "—") },
      { key: "detail", label: "Деталі", cell: (a) => planActionDetail(a) },
      // Кнопки правки й видалення тут СВОЇ, а не з actionsCol: проводка
      // дій живе в цьому файлі й слухає data-editaction / data-delaction,
      // бо правка дії відкриває одну з ДВОХ різних форм залежно від типу
      // (частки або замок), а wireCrud знає рівно один список полів.
      { key: "acts", label: "", cls: "row-actions nowrap", cell: (a) => `
        <button class="sm" data-editaction="${a.id}"
          aria-label="Змінити дію від ${esc(a.date)}">✎</button>
        <button class="sm warn" data-delaction="${a.id}"
          aria-label="Видалити дію від ${esc(a.date)}">✕</button>` },
    ],
    rows,
    caption: "Заплановані дії: дата, тип, назва, деталі",
    empty: "Дій ще немає — дві форми нижче: зміна валютних часток і замок під ставку.",
  });
}

// ---------- дії: форми ----------
//
// Дві форми, а не одна з перемикачем: set_shares і lock не мають
// спільного поля, крім дати, і об'єднана форма лише ховала б, які поля
// стосуються якого типу.
//
// Обидві згорнуті: рішень на дату буває кілька на рік, а одинадцять порожніх
// полів унизу «Що заходить» стояли щоразу, коли сюди приходять відмітити
// зарплату.

// Підказка під полем частки: скільки її В КАПІТАЛІ зараз і яка ціль.
// Доти частка заводилась наосліп — сторінка знала обидва числа й мовчала.
function shareHint(ctx, cur) {
  const s = ctx.summary || {};
  const now = cur === "USD" ? s.usd_share_pct : s.eur_share_pct;
  const set = s.settings || {};
  const target = cur === "USD" ? set.usd_target_share_pct : set.eur_target_share_pct;
  const bits = [];
  if (now != null) bits.push(`зараз ${pct(now)}`);
  if (target != null) bits.push(`ціль ${pct(target)}`);
  return bits.length ? `<div class="sub-xs">${bits.join(" · ")}</div>` : "";
}

function sharesFields(ctx, values = null) {
  const v = values || {};
  const val = (k, d = "") => (v[k] != null ? String(v[k]) : d);
  const share = (cur, key) => numField(key, `Частка ${cur}, %`, {
    step: "0.01", min: "0", max: "100", ph: "залишити як є",
    value: val(key), after: shareHint(ctx, cur),
  });
  return [
    dateField("date", "З дати", { required: true, value: val("date", today()) }),
    share("USD", "usd_share_pct"),
    share("EUR", "eur_share_pct"),
    noteField("note", "Нотатка", { value: val("note") }),
  ].join("");
}

export function planSetSharesFormHTML(ctx) {
  return disclosure("planShares", "Змінити валютні частки з дати", formHTML({
    id: "planSetSharesForm", submit: "Змінити частки",
    fields: [sharesFields(ctx)],
  }));
}

function lockFields(values = null) {
  const v = values || {};
  const val = (k, d = "") => (v[k] != null ? String(v[k]) : d);
  return [
    textField("name", "Назва", { ph: "MilTech", required: true, value: val("name") }),
    dateField("date", "Дата", { required: true, value: val("date", today()) }),
    moneyField("amount", "Сума", { ph: "50000.00", required: true, value: val("amount") }),
    refSelect(null, { name: "currency", ref: "currency", value: val("currency", "UAH") }),
    numField("rate_pct", "Ставка, %", {
      step: "0.01", min: "0", max: "100", ph: "20", required: true, value: val("rate_pct"),
    }),
    numField("months", "Строк, міс. (0 = безстроково)", {
      min: "0", ph: "24", value: val("months"),
    }),
    noteField("note", "Нотатка", { value: val("note") }),
  ].join("");
}

// Підказку про капітал на дату несе лише форма ДОДАВАННЯ: у модалці
// правки їй нема з чого рахуватись (стрічка туди не передається), а
// порожній рядок під полями читався б як «даних немає».
export function planLockFormHTML() {
  return disclosure("planLock", "Замкнути суму під ставку", formHTML({
    id: "planLockForm", submit: "Замкнути", fields: [lockFields()],
    extra: `<div class="sub-xs" data-lockhint></div>`,
  }));
}

// ---------- капітал на дату ----------

/** Капітал на дату iso за лінією key (actual чи plan), у сьогоднішніх грошах.
 *  Лінійна інтерполяція між сусідніми точками кривої; null — кривої немає або
 *  дата поза її межами.
 *
 *  Інтерполяція, а не найближча точка: крок кривої — дедлайн/12, тобто на
 *  десятирічному горизонті точка раз на десять місяців, і «найближча»
 *  помилялась би на пів року внесків. */
export function capitalAt(curve, iso, key) {
  // Нуля в точці документ не везе (omitzero): відсутнє число — це нуль.
  const pts = (curve || []).filter((p) => p && p.date).map((p) => ({ date: p.date, v: p[key] || 0 }));
  if (pts.length < 2 || !iso) return null;
  if (iso < pts[0].date || iso > pts[pts.length - 1].date) return null;
  for (let i = 1; i < pts.length; i++) {
    if (iso > pts[i].date) continue;
    const a = pts[i - 1], b = pts[i];
    const span = Date.parse(b.date) - Date.parse(a.date);
    if (!span) return b.v;
    const t = (Date.parse(iso) - Date.parse(a.date)) / span;
    return a.v + (b.v - a.v) * t;
  }
  return null;
}


export function wirePlanActions(ctx, main, actions, timeline) {
  const byId = new Map(actions.map((a) => [String(a.id), a]));

  const sharesBody = (f) => ({
    date: f.date.value, type: "set_shares",
    usd_share_pct: f.usd_share_pct.value.trim(), eur_share_pct: f.eur_share_pct.value.trim(),
    note: f.note.value.trim(),
  });
  const lockBody = (f) => ({
    date: f.date.value, type: "lock", name: f.name.value.trim(),
    amount: f.amount.value.trim(), currency: f.currency.value,
    rate_pct: f.rate_pct.value.trim(), months: f.months.value ? parseInt(f.months.value, 10) : 0,
    note: f.note.value.trim(),
  });

  onSubmit(ctx, main.querySelector("#planSetSharesForm"),
    (f) => ({ path: "plan/actions", body: sharesBody(f), msg: "Дію додано" }));
  onSubmit(ctx, main.querySelector("#planLockForm"),
    (f) => ({ path: "plan/actions", body: lockBody(f), msg: "Замок додано" }));

  onDelete(ctx, main, "[data-delaction]", (b) => ({
    path: "plan/actions/" + b.dataset.delaction,
    confirm: "Видалити цю дію?",
    msg: "Дію видалено",
  }));

  main.querySelectorAll("[data-editaction]").forEach((b) => b.addEventListener("click", () => {
    const a = byId.get(b.dataset.editaction);
    if (!a) return;
    const shares = a.type === "set_shares";
    // usd_share_pct/eur_share_pct — покажчики на бекенді: відсутнє поле
    // означає «не задано», а 0 — задану частку «долара не лишається зовсім».
    // `|| ""` перетворив би нуль на «не чіпати», тобто мовчки змінив би
    // сенс дії, тож перевіряємо саме на null.
    const values = shares
      ? {
        date: a.date, note: a.note || "",
        usd_share_pct: a.usd_share_pct != null ? a.usd_share_pct : "",
        eur_share_pct: a.eur_share_pct != null ? a.eur_share_pct : "",
      }
      : {
        date: a.date, name: a.name || "", note: a.note || "",
        amount: (a.amount || {}).amount || "",
        currency: (a.amount || {}).currency || "UAH",
        rate_pct: a.rate_pct != null ? a.rate_pct : "",
        months: a.months != null ? a.months : 0,
      };
    openEdit(ctx, {
      title: shares ? "Правка зміни часток" : `Правка замка «${esc(a.name || "")}»`,
      fields: shares ? sharesFields(ctx, values) : lockFields(values),
    }, (form2) => ({
      method: "PUT", path: "plan/actions/" + a.id,
      body: shares ? sharesBody(form2) : lockBody(form2), msg: "Дію змінено",
    }));
  }));

  wireLockHint(ctx, main.querySelector("#planLockForm"), timeline);
}

// Скільки буде на рахунку до цієї дати — щоб «замкнути 50 000» не
// заводилось наосліп. Число вже приїхало разом зі стрічкою, тож
// додаткового запиту не треба.
//
// За темпом, а не за внеском під мету: замикати доведеться те, що справді
// набіжить. Без темпу лишається друга лінія — під власним іменем.
function wireLockHint(ctx, form, timeline) {
  if (!form) return;
  const hint = form.querySelector("[data-lockhint]");
  if (!hint) return;
  const curve = (timeline || {}).curve || [];
  const t = contribTriad(ctx);
  const update = () => {
    const v = capitalAt(curve, form.date.value, t.hasActual ? "actual" : "plan");
    if (v == null) {
      // Крива існує лише коли задано ціль і дедлайн, і обривається на
      // дедлайні. Свого числа замість неї не вигадуємо: «капітал сьогодні
      // + план × місяці» було б четвертим означенням росту капіталу,
      // порахованим у браузері.
      hint.textContent = curve.length
        ? "Поза межами прогнозу — він рахується до дедлайну мети."
        : "Скільки буде на цю дату, видно, коли задано мету капіталу й дедлайн.";
      hint.classList.remove("t-warn");
      return;
    }
    const amount = parseFloat(String(form.amount.value).replace(",", ".")) || 0;
    // Крива — у валюті звітності, тож і порівнюється лише замок у ній же.
    // Доти тут стояло "UAH": у доларовому вигляді гривневий замок
    // порівнювався з капіталом у доларах і «перевищував» його майже завжди.
    const over = form.currency.value === currency() && amount > v;
    hint.textContent = `Капітал на цю дату ≈ ${fmtUAH(v)} — ${t.hasActual ? "за нинішнім темпом" : needLine(t)}`
      + (over ? "; замок більший за нього." : ".");
    hint.classList.toggle("t-warn", over);
  };
  for (const el of [form.date, form.amount, form.currency]) {
    el.addEventListener("change", update);
    el.addEventListener("input", update);
  }
  update();
}
