// Єдина таблиця позицій: ОВДП, фонди, НПФ, вклади й резерв в одному
// списку.
//
// Один рядок на інструмент, розкриття показує деталі саме його виду —
// лоти в облігації, операції у фонді, внески й ЧВОПА в пенсійному,
// поповнення у вкладі. Резерв стоїть тут теж, хоч інструментом і не є: він
// частина капіталу, і питання «що я маю» без нього неповне.

import {
  esc, curSym, dayMonth, pct, daysUntil, plural,
  uah2 as fmtUAH, money as fmtMoney,
} from "../format.js";
import { PAYOUT_LABEL, bondLabel } from "../constants.js";
import { infoBtn } from "../info.js";
import { yieldPair, empty, kindPill } from "../components.js";
import { opsGrid, actionsCol, rowActions } from "../grid.js";
import { check as checkField } from "../fields.js";
import { routeFor } from "../routes.js";
import { fundTable, fundSoldOn, setFundOps, wireFundOps } from "../fund-ops.js";
import { npfDetailHTML, setNPF, wireNPF } from "../npf.js";
import { isOpen, remember } from "../uistate.js";
import { disclosure, wireDisclosures } from "../disclosure.js";
import { wireBonds } from "./bonds.js";
import { hasReserve } from "./money-cards.js";
import { setQuotes, quotesBarHTML, quotesTableHTML, wireQuotes } from "../quotes.js";
import { wireDeposits, topupFormHTML, closeFormHTML, depositName, goneDepositHTML } from "./deposits.js";


const POS_COLS = 7;

// Які рядки розкриті. Живе поза рендером навмисно: ctx.reload() стирає
// main.innerHTML цілком, і без цього кожне поповнення згортало б той
// вклад, у якому ти його щойно записав.
//
// Було Set на рівні модуля: він переживав перемальовування, але вмирав
// разом зі вкладкою — перехід у «Гроші» й назад згортав усе. Тепер це
// спільне сховище (js/uistate.js), і розкрите живе далі навіть після
// перезавантаження сторінки.
const OPEN_SCOPE = "positions";

// Дохідність — колонка, заради якої таблиця й спільна. Головним числом
// іде номінальна (те, що в договорі), під нею реальна й основа: з чого
// число взялося — обіцянка (купон, ставка) чи факт (дивіденди зі зміною
// ціни). Ховати цю різницю нечесно. Довід про порядок чисел — при
// yieldPair у components.js.
//
// parts — розклад ставки з бекенда, є він поки не в усіх рядків: ОВДП і
// вклади його мають, фонди й НПФ рахуються в документі стану. Немає —
// клітинка лишається просто числом, без вигаданих складників.
function realCell(real, nominal, basis, parts = null) {
  if (!real && nominal == null) {
    return `<td class="num muted col-yield" data-col="yield" data-label="Дохідність">—</td>`;
  }
  return `<td class="num col-yield" data-col="yield" data-label="Дохідність">${
    yieldPair(real, nominal, basis, parts)}</td>`;
}

/** Звідки вартість ОЗДП: в ОВДП це номінал, а тут — відома ціна з датою. */
export const valuedOnHTML = (p) => (p.valued_on
  ? `<div class="sub-xs">${p.valued_by_lot ? "за ціною купівлі" : "за ціною"} від ${
    dayMonth(p.valued_on)}</div>` : "");

/** Скільки паперів позиції куплено в резерв — їхні гроші вже в рядку «Резерв». */
const reserveQtyText = (p) => (!p.reserve_qty ? ""
  : p.reserve_qty === p.qty ? " · у резерві" : ` · з них ${p.reserve_qty} у резерві`);

/** Лоти й продажі паперу. gone — папера вже немає: непродане в лоті тоді не
 *  залишок, а те, що погасили; у проданого цілком такого немає. */
function bondDetailHTML(p, lots, sales, gone = false) {
  const myLots = lots.filter((l) => l.isin === p.isin);
  const mySales = sales.filter((s) => s.isin === p.isin);
  const next = p.next_pay_date
    ? `<div class="sub">Наступна виплата: ${esc(p.next_pay_date)} · ${fmtMoney(p.next_pay_amount)}</div>` : "";

  // «Вкладено» й «Комісія» другорядні: на телефоні рядок деталей і так
  // тісний, а обидва числа зводяться в позиції вище.
  const lotsTbl = myLots.length ? `<h4>Лоти</h4>` + opsGrid({
    cols: [
      { key: "id", label: "ID", cell: (l) => String(l.id) },
      { key: "qty", label: "К-сть", num: true, cell: (l) => String(l.qty) },
      ...(gone && !myLots.some((l) => l.remaining > 0) ? [] : [
        { key: "remaining", label: gone ? "Погашено" : "Залишок", num: true, cell: (l) => String(l.remaining) }]),
      { key: "price", label: "Ціна", num: true, cell: (l) => fmtMoney(l.price_per_bond) },
      { key: "fee", label: "Комісія", num: true, prio: 3, cell: (l) => fmtMoney(l.fee) },
      { key: "buy_date", label: "Куплено", cell: (l) => esc(l.buy_date) },
      { key: "channel", label: "Брокер", prio: 3, cell: (l) => esc(l.channel || "") },
      // Нотатка «чому купив» — вона в лота була завжди (форма пише її
      // з першого дня), але тут не показувалась ніде.
      { key: "note", label: "Нотатка", cls: "muted", prio: 3, cell: (l) => [
        l.is_reserve ? "резерв" + (l.reserve_since ? " з " + esc(l.reserve_since) : "") : "",
        l.from_reserve ? "за гроші резерву: " + esc(l.from_reserve) : "",
        esc(l.note || ""),
      ].filter(Boolean).join(" · ") },
      actionsCol("lots", { label: (l) => `лот ${l.isin} від ${dayMonth(l.buy_date)}, ${l.qty} шт. по ${
        fmtMoney(l.price_per_bond)}` }),
    ],
    rows: myLots,
    caption: `Лоти ${esc(p.isin)}: кількість, ціна, комісія, дата, брокер`,
  }) : "";

  // Числа продажу правляться НА МІСЦІ — чому саме так, написано у bonds.js
  // біля wireSales. ✎ поруч — заради лота й нотатки: у рядку їх немає, і
  // продаж, записаний не з того лота, доводилось видаляти.
  //
  // lot_id і валюта їдуть у data-атрибутах рядка: PUT замінює продаж
  // цілком, а в самому рядку їх не видно.
  const saleF = (field, label, attrs) =>
    `<input class="sale-f" data-field="${field}" aria-label="${label}" ${attrs}>`;
  const salesTbl = mySales.length ? `<h4 class="mt">Продажі</h4>` + opsGrid({
    cols: [
      { key: "sale_date", label: "Дата",
        cell: (v) => saleF("sale_date", "Дата продажу", `type="date" value="${esc(v.sale_date)}"`) },
      { key: "qty", label: "К-сть", num: true,
        cell: (v) => saleF("qty", "Кількість", `data-num="1" type="number" min="1" step="1" value="${v.qty}"`) },
      { key: "clean", label: "Чиста", num: true,
        cell: (v) => saleF("clean_per_bond", "Чиста ціна за папір", `inputmode="decimal" value="${esc(v.clean_per_bond.amount)}"`) },
      { key: "accrued", label: "Накопичений купон", num: true,
        cell: (v) => saleF("accrued", "Накопичений купон", `inputmode="decimal" value="${esc(v.accrued.amount)}"`) },
      { key: "result", label: "Результат", num: true, cell: (v) => fmtMoney(v.realized_result) },
      actionsCol("sales", { label: (v) => `продаж від ${dayMonth(v.sale_date)}, ${v.qty} шт. по ${
        fmtMoney(v.clean_per_bond)}` }),
    ],
    rows: mySales,
    caption: `Продажі ${esc(p.isin)}: дата, кількість, чиста ціна, накопичений купон, результат`,
    rowAttrs: (v) => ({
      "data-sale": v.id, "data-lot": v.lot_id, "data-cur": v.clean_per_bond.currency,
      // Нотатка — теж у рядку: PUT замінює продаж цілком (bonds.js, extra).
      "data-note": v.note || "",
    }),
  }) : "";
  // Ціни продавців — під лотами: спершу «що я маю», далі «почім це
  // зараз». Зворотний порядок ставив би чуже число поперед власного
  // факту. У папера, якого вже немає, питання «почім зараз» не стоїть.
  return next + lotsTbl + salesTbl + (gone ? "" : quotesTableHTML(p.isin, p.currency));
}

function fundDetailHTML(ctx, f) {
  const bits = [`Дивіденди ${fmtUAH(f.dividends_net)}`];
  if (f.dividends_tax > 0) bits.push(`податок ${fmtUAH(f.dividends_tax)}`);
  if (f.realized) bits.push(`результат продажів ${fmtUAH(f.realized)}`);
  // Джерело ціни називається вголос: без нього дата мовчки міняє сенс —
  // то день виписки, то день, коли ціну вписали руками. Для
  // накопичувального фонду це найважливіший рядок картки: «ціна з виписки»
  // на ньому означає, що дохід просто НЕ ВИМІРЯНИЙ, а не що його немає.
  if (f.last_price_date) {
    // Застаріла ціна називається вголос і саме тут, поруч із датою: без
    // цього рядок читається однаково і тоді, коли ціна вчорашня, і тоді,
    // коли їй пів року, — а дохідність у другому випадку рахується за
    // числом, якого вже немає. Поріг знає бекенд (price_stale), тут лише
    // тон: друга копія порогу розійшлася б із завданням у списку.
    const src = f.price_marked ? "позначка ціни" : "ціна з виписки";
    bits.push(f.price_stale
      ? `<span class="t-warn">${src} від ${dayMonth(f.last_price_date)} — застаріла</span>`
      : `${src} від ${dayMonth(f.last_price_date)}`);
  }
  if (f.price_return_pct) bits.push(`ціна росте на ${pct(f.price_return_pct)}`);
  if (f.next_payout) bits.push(`наступна виплата ${dayMonth(f.next_payout)}`);
  // Обіцянку показуємо лише тоді, коли вона й пішла в число: інакше поруч
  // із виміряною дохідністю вона читалась би як друга думка про те саме.
  if (f.expected_pct && f.yield_basis === "обіцяно фондом") {
    // Обіцянку, задану ПРОСТОЮ, показуємо обома числами. Інакше в картці
    // стоїть 20.5% там, де людина вписала 25, і зрозуміти різницю нізвідки:
    // проста 25% за три роки це ×1.75, а не ×1.95.
    bits.push(f.expected_simple_years
      ? `фонд обіцяє ${pct(f.expected_simple_pct)} простих за ${f.expected_simple_years} р.
         = ${pct(f.expected_pct)} складних`
      : `фонд обіцяє ${pct(f.expected_pct)}`);
  }
  const ops = (kind, title, none = "") => {
    const table = fundTable(ctx, kind, none, (o) => o.fund === f.fund);
    return table && `<h4 class="mt">${title}</h4>${table}`;
  };
  return `<div class="sub">${bits.join(" · ")}</div>
    ${ops("buy", "Лоти", "Купівель ще немає.")}${ops("sell", "Продажі")}${ops("dividend", "Дивіденди")}`;
}

// Ім'я ресурсу з номером вкладу: поповнення — вкладений ресурс, і на
// сторінці таких таблиць стільки ж, скільки вкладів.
function topupsHTML(d) {
  const topups = d.topups || [];
  return topups.length ? `<h4 class="mt">Поповнення</h4>` + opsGrid({
    cols: [
      { key: "date", label: "Дата", cls: "muted", cell: (t) => esc(t.date) },
      { key: "amount", label: "Сума", num: true, cell: (t) => fmtMoney(t.amount) },
      actionsCol("topups:" + d.id, { label: (t) => `поповнення від ${dayMonth(t.date)}, ${fmtMoney(t.amount)}` }),
    ],
    rows: topups,
    caption: `Поповнення вкладу #${d.id}: дата, сума`,
  }) : "";
}

function depositDetailHTML(d) {
  // Поповнення дозволяємо лише позначеному вкладу, а розірвання — будь-
  // якому: закрити достроково можна який завгодно. І погашеному теж:
  // записують його часто вже після того, як минув строк.
  const topupForm = d.replenishable
    ? `<h4>Поповнити</h4>` + topupFormHTML(null, d) : "";
  return `${topupForm}${topupsHTML(d)}
    <h4 class="mt">Розірвати достроково</h4>
    ${closeFormHTML(null, d)}`;
}

const depositGone = (d) => !!(d.closed_date || d.matured);
// Фонд із дірою в журналі розпроданим не є: він лишається на видноті саме
// тому, що його числа неправильні.
const fundGone = (f) => !(f.qty > 0 || f.short > 0);

/** Продане, погашене й розірване — згорнутим блоком під позиціями; немає
 *  такого — немає й блока.
 *
 *  Усередині ті самі деталі, що стояли в живій позиції, тож лот, продаж і
 *  поповнення правляться тими самими кнопками. Правка може й повернути її:
 *  скасований продаж — і папір знову в таблиці вище. */
export function goneHTML(ctx, positions, lots, sales, deposits) {
  const held = new Set(positions.map((p) => p.isin));
  const items = [...new Set(lots.map((l) => l.isin))].filter((isin) => !held.has(isin)).map((isin) => {
    const redeemed = lots.find((l) => l.isin === isin && l.remaining > 0);
    return {
      key: "bond:" + isin, pill: kindPill("bond", bondLabel(isin)), name: isin,
      how: redeemed ? "погашено" : "продано",
      on: redeemed ? redeemed.maturity
        : sales.filter((s) => s.isin === isin).map((s) => s.sale_date).sort().pop(),
      detail: bondDetailHTML({ isin }, lots, sales, true),
    };
  }).concat(((ctx.summary || {}).funds || []).filter(fundGone).map((f) => ({
    key: "fund:" + f.fund, pill: kindPill("fund"), name: f.fund,
    how: "продано", on: fundSoldOn(f.fund), detail: fundDetailHTML(ctx, f),
  })), deposits.filter(depositGone).map((d) => ({
    key: "deposit:" + d.id, pill: kindPill("deposit"), name: d.bank || "—",
    how: d.closed_date ? "розірвано" : "погашено", on: d.closed_date || d.maturity_date,
    detail: goneDepositHTML(d) + (d.closed_date ? topupsHTML(d) : depositDetailHTML(d)),
  }))).sort((a, b) => (a.on < b.on ? 1 : a.on > b.on ? -1 : 0));
  if (!items.length) return "";
  return `<div class="card">${disclosure("gone", "Продані й погашені",
    items.map((it) => disclosure(esc(it.key), `${it.pill} ${esc(it.name)}`, it.detail,
      `${it.how} ${dayMonth(it.on)}`)).join(""),
    `${items.length} ${plural(items.length, "позиція", "позиції", "позицій")}`)}</div>`;
}

// Усі сутності зводяться до одного вигляду рядка. sortBy — вкладене
// в НАТИВНІЙ валюті: сортуємо лише всередині групи одного інструмента,
// тож валюти між собою тут не зустрічаються.
//
// kinds — необов'язковий фільтр за видом, і саме він дозволив «Активам»
// стати сімома сторінками, не розпавшись назад на три таблиці з трьома
// наборами колонок. Розріз іде ПО РЯДКАХ, а не по колонках: сторінка виду
// показує ту саму таблицю, лише звужену, тож «вкладено», «вартість» і
// «реальна дохідність» усюди означають те саме й порівнюються між
// сторінками поглядом. Заперечення проти спільної таблиці колись було
// справедливе саме до колонок — специфіка виду живе в рядку деталей, і
// там вона й лишилась.
function positionItems(ctx, positions, lots, sales, deposits, kinds = null, only = "") {
  const bonds = positions.map((p) => ({
    key: "bond:" + p.isin, kind: "bond", kindLabel: bondLabel(p.isin),
    // Паперу немає в довіднику НБУ — номінал, строк і виплати приходять
    // нулями. Кажемо це вголос: інакше нуль читається як «нічого не
    // повернеться», а насправді це «ми не знаємо». Так буває, коли папір
    // щойно розміщений або лот прийшов із виписки раніше за оновлення.
    name: `<b>${esc(p.isin)}</b>${p.unknown
      ? `<div class="sub-xs t-warn">⚠ немає в довіднику НБУ —
         номінал і строк невідомі. <a class="lnk" href="${routeFor("settings/refs/main")}">Оновити довідник</a></div>` : ""}
      <div class="sub-xs">${p.qty} шт.${reserveQtyText(p)}</div>${p.no_redemption
        ? `<div class="sub-xs t-warn">⚠ НБУ не подає погашення — прогноз неповний</div>` : ""}`,
    invested: fmtMoney(p.invested),
    value: p.unknown ? `<span class="muted">невідомо</span>` : fmtMoney(p.nominal) + valuedOnHTML(p),
    pct: p.real_pct, nominal: p.ytm_pct, basis: p.yield_basis, rateParts: p.rate_parts,
    term: p.unknown
      ? `<span class="muted">невідомо</span>`
      : `${esc(p.maturity)}<div class="sub-xs">${p.days_to_maturity} дн.</div>`,
    actions: "", sortBy: Number((p.invested || {}).amount || 0),
    detail: bondDetailHTML(p, lots, sales),
  }));

  // Закритий фонд — не позиція: показувати «0 серт.» означає питати про
  // те, чого вже немає. Але власна сторінка в нього є (рядок зліва), і на
  // ній питають саме про нього — порожнеча там ховала б його операції.
  const funds = ((ctx.summary || {}).funds || [])
    .filter((f) => only || !fundGone(f))
    .map((f) => {
      const pnl = f.market_value - f.cost_basis;
      // Клас, а не колір: знак прибутку — це СТАН, і називати його
      // «зелений» означає домовлятись про колір у чотирнадцяти місцях
      // замість одного.
      const pnlTone = pnl >= 0 ? "t-ok" : "t-danger";
      const short = f.short > 0
        ? `<div class="sub-xs t-warn">⚠ продано на ${f.short} серт. більше,
           ніж куплено — у журналі бракує надходження, числа занижені</div>` : "";
      return {
        key: "fund:" + f.fund, kind: "fund",
        name: `<b>${esc(f.fund)}</b>${short}`,
        invested: fmtUAH(f.cost_basis),
        value: `${fmtUAH(f.market_value)}<div class="sub-xs ${pnlTone}">${pnl >= 0 ? "+" : ""}${fmtUAH(pnl)}</div>`,
        // Номінальна мусить бути двійником реальної, тобто тим самим
        // числом до поправки на знецінення. Тому вона йде за ОСНОВОЮ:
        // коли real_pct порахований з обіцянки, поруч має стояти
        // обіцянка, а не виміряні дивіденди. Доти тут завжди бралась
        // виміряна, і в рядку опинялась пара з різних джерел — той самий
        // ґандж, що колись давав реальну вищу за номінальну в плитці.
        pct: f.real_pct, basis: f.yield_basis,
        nominal: f.yield_basis === "обіцяно фондом"
          ? f.expected_pct
          : f.total_pct || f.yield_net_pct,
        // У БЕЗСТРОКОВОГО сертифіката строку немає — на його місці те, що
        // для фонду важить натомість: скільки їх і почім останній раз.
        // У строкового строк є, і писати «безстроково» означало б
        // сховати найважливіше про інструмент: дату, коли він
        // закривається й повертає гроші.
        term: `<span class="muted">${f.close_date
          ? "до " + dayMonth(f.close_date)
          : "безстроково"}</span><div class="sub-xs">${f.qty} серт. · ${(f.last_price || 0).toFixed(4)} ${curSym(f.currency)}</div>`,
        actions: "", sortBy: f.cost_basis,
        detail: fundDetailHTML(ctx, f),
      };
    });

  const deps = deposits.filter((d) => !depositGone(d)).map((d) => {
    const topups = (d.topups || []).length;
    return {
      key: "deposit:" + d.id, kind: "deposit",
      name: `<b>${esc(d.bank || "—")}</b><div class="sub-xs">${PAYOUT_LABEL[d.payout] || d.payout}${d.capitalized ? " · кап." : ""}</div>`,
      invested: `${fmtMoney(d.principal)}${topups ? `<div class="sub-xs">+${topups} поповн.</div>` : ""}`,
      value: fmtMoney(d.balance),
      // Номінальна вкладу — ПІСЛЯ податку (net_pct), а не договірна
      // ставка поруч: між нею й реальною було б дві поправки одразу.
      pct: d.real_pct, nominal: d.net_pct, basis: d.yield_basis, rateParts: d.rate_parts,
      // «Ставка» тут — договірна, до податку: це умова вкладу, а не
      // дохідність, і слово поруч рятує від читання її як третього
      // числа в тому самому рядку.
      term: `${esc(d.maturity_date)}<div class="sub-xs">${daysUntil(d.maturity_date)} дн. · ставка ${pct(d.rate_pct)}</div>`,
      actions: checkField("", "попов.", {
        checked: !!d.replenishable, labelCls: "sub-xs row-h inline",
        title: "Чи приймає цей вклад поповнення — від цього залежить, чи радить його помічник",
        attrs: { "data-repl": d.id },
      }) + rowActions("term-deposits", d.id, { label: depositName(d) }),
      sortBy: Number(d.principal.amount),
      // На сторінці самого вкладу форми стоять у «Записати» (instrument-view.js),
      // а «Що маю» показує записане.
      detail: only ? topupsHTML(d) || `<div class="sub">Поповнень ще не було.</div>` : depositDetailHTML(d),
    };
  });

  // НПФ. Стоїть серед інструментів, а не поруч із резервом: він
  // компаундиться, він просто неліквідний.
  const npf = ((ctx.summary || {}).npf || []).map((n) => {
    const gain = n.gain_uah || 0;
    const gainTone = gain >= 0 ? "t-ok" : "t-danger";
    const due = n.contrib_due
      ? `<div class="sub-xs t-warn">⚠ внеску за цей місяць ще немає</div>` : "";
    return {
      key: "npf:" + n.name, kind: "npf",
      name: `<b>${esc(n.name)}</b>${due}<div class="sub-xs">${esc(n.administrator || "пенсійний фонд")}</div>`,
      invested: fmtUAH(n.cost_uah || 0),
      value: `${fmtUAH(n.value_uah || 0)}<div class="sub-xs ${gainTone}">${gain >= 0 ? "+" : ""}${fmtUAH(gain)}</div>`,
      // Номінальна йде за ОСНОВОЮ, як у фонда: коли real_pct порахований з
      // обіцянки, поруч мусить стояти обіцянка, а не виміряне зростання
      // ЧВОПА, — інакше в рядку стояла б пара з різних джерел.
      pct: n.real_pct, basis: n.yield_basis,
      nominal: n.yield_basis === "обіцяно фондом" ? n.expected_pct : n.nav_return_pct,
      // Ніколи «безстроково»: строк у НПФ є, він просто довший за все інше,
      // і саме він — найважливіше, що варто знати про цей інструмент.
      term: n.access_date
        ? `${esc(n.access_date)}<div class="sub-xs">замкнено · ${daysUntil(n.access_date)} дн.</div>`
        : `<span class="muted">дату доступу не задано</span>`,
      actions: "", sortBy: n.value_uah || 0,
      detail: npfDetailHTML(ctx, n),
    };
  });

  // Резерв — один рядок, не список: журнал рухів — на його сторінці, а тут
  // питання «що я маю». Останнім навмисно: тримають його не заради
  // заробітку, але й ховати його не можна — він частина капіталу й валютної
  // експозиції.
  const r = (ctx.summary || {}).reserve;
  const earned = ((r || {}).return || {}).gain_uah || 0;
  const res = hasReserve(r) ? [{
    key: "reserve", kind: "reserve",
    name: `<b>Резерв</b><div class="sub-xs">${r.places
      ? Object.keys(r.places).map(esc).join(" · ") : "на чорний день"}</div>`,
    invested: fmtUAH(r.uah - earned), value: fmtUAH(r.uah),
    pct: r.yield_real_pct || 0, nominal: r.yield_pct || 0, basis: "по всій сумі",
    term: `<span class="muted">без строку</span><div class="sub-xs">${r.months
      ? `${r.months.toFixed(1).replace(".", ",")} міс. витрат`
      : "доступний миттєво"}</div>`,
    actions: "", sortBy: r.uah,
    detail: `<div class="sub">Не інвестиція, а страховка: єдине, що доступне миттєво й без втрат,
      коли гроші раптом знадобились. Входить у капітал і валютні частки, у дохідність портфеля — лише паперами, а в
      купівельну спроможність — ніяк: помічник реінвесту його не бачить. Рухи — на сторінці «Резерв».</div>`,
  }] : [];

  const bySize = (a, b) => b.sortBy - a.sortBy;
  // Фільтр стоїть НАПРИКІНЦІ, після склеювання, а не всередині кожної
  // гілки: інакше порядок довелось би відтворювати в кожній сторінці
  // окремо, а він тут змістовний — резерв останній навмисно, бо він
  // єдиний нічого не заробляє.
  const all = [...bonds.sort(bySize), ...funds.sort(bySize), ...npf.sort(bySize),
    ...deps.sort(bySize), ...res];
  if (only) return all.filter((it) => it.key === only);
  return kinds ? all.filter((it) => kinds.includes(it.kind)) : all;
}

/** Таблиця позицій.
 *
 *  opts.only звужує її до ОДНОГО рядка — тієї позиції, що зараз відкрита
 *  в інспекторі. Ключ рядка й id рядка майстер-списку — те саме («bond:»
 *  плюс ISIN), і це не збіг: обидва називають ту саму сутність, і два
 *  різні імені для неї розійшлися б при першому ж перейменуванні.
 *  Деталі тоді розкриті, і каретки немає: по них сюди й прийшли, а ховати
 *  за нею єдиний рядок сторінки нема від кого.
 *
 *  Та сама таблиця, а не окрема «картка позиції», навмисно: колонки
 *  означають те саме, розкриття показує ті самі лоти, а форми в ньому
 *  підв'язує та сама wirePositionRows. Друга розмітка на ті самі дані
 *  розійшлася б із першою — рівно те, від чого рятує кит.
 *
 *  opts.kinds звужує до одного виду, opts.title і opts.empty дають
 *  назвати порожнечу своїм ім'ям — «Позиція з'явиться після першої
 *  покупки паперу» на вкладах було б порадою не в те місце. opts.info — кнопка
 *  «i» зі своєю довідкою, коли загальної замало.
 *
 *  opts.rowDetail = false прибирає розкриття цілком — і рядок деталей, і
 *  каретку. Потрібно рівно там, де ті самі форми вже стоять на сторінці
 *  окремим блоком: у НПФ рядок деталей — це npfDetailHTML із формою внеску
 *  й формою ЧВОПА, і поруч із такою ж формою нижче вийшло б два входи до
 *  одного запису на одному екрані (обидва підв'яже wireNPF, бо він ходить
 *  querySelectorAll). Не падіння, але саме та плутанина, від якої розділи
 *  й розводили. За замовчуванням true: жодна наявна сторінка не міняється. */
export function positionsTableHTML(ctx, positions, lots, sales, deposits, opts = {}) {
  const { kinds = null, title = "Позиції", info = infoBtn("positions"), empty: emptyOpts = null,
    rowDetail = true, only = "" } = opts;
  const items = positionItems(ctx, positions, lots, sales, deposits, kinds, only);
  if (!items.length) {
    const e = emptyOpts || {
      text: "Позиція з'явиться після першої покупки паперу або відкритого вкладу.",
      action: { href: routeFor("buy"), label: "Записати покупку" },
    };
    return `<div class="card"><h2>${esc(title)}</h2>${empty(
      "Тут ще порожньо", e.text, e.action || undefined)}</div>`;
  }
  // СМУЖКА ЦІН МАЛЮЄТЬСЯ ТУТ, А НЕ НА СТОРІНЦІ, і це виправлення.
  //
  // Доти кнопка «Оновити ціни» стояла в portfolio-view, тобто лише на
  // «Портфель цілком → Позиції». Але та сама таблиця живе ще й у воронці
  // одного інструмента (instrument-view, вкладка «Що маю»), і людина, яка
  // дивиться свій папір саме там, кнопки не бачила зовсім — при тому, що
  // ціни продавців показуються в розкритті ЦЬОГО Ж рядка.
  //
  // Умова «є хоч один папір» не косметична: та сама таблиця малює вклади,
  // фонди й пенсійні, а «Ціни брокерів» над списком вкладів — обіцянка, за
  // якою нічого немає.
  const bar = items.some((it) => it.kind === "bond") ? quotesBarHTML() : "";
  // data-label і data-prio — увесь механізм адаптивності цієї таблиці.
  // Ширина вирішує CSS, а розмітка лише каже, ЯК називається кожна
  // комірка (щоб на телефоні підпис можна було дописати перед числом)
  // і НАСКІЛЬКИ вона потрібна (щоб у тісноті прибрати найменш потрібну).
  // Пріоритет 1 — те, без чого рядок не має сенсу; 3 — те, що і так
  // повторюється в рядку деталей.
  const rows = items.map((it, i) => {
    const open = !!only || isOpen(OPEN_SCOPE, it.key);
    // Номером, а не назвою: кирилиця в id не лишається, і дві назви однієї
    // довжини давали той самий id.
    const detailId = `pos-d-${i}`;
    // Без розкриття каретки немає ВЗАГАЛІ, а не «є, але нічого не робить»:
    // кнопка, яка нікуди не веде, — гірше за її відсутність.
    const caret = rowDetail && !only
      ? `<button class="caret${open ? " open" : ""}" data-exp="${esc(it.key)}"
            aria-expanded="${open}" aria-controls="${detailId}"
            title="Показати, звідки взялася позиція">▸</button>`
      : "";
    return `<tr>
      <td class="col-kind" data-col="kind" data-label="Тип">${caret}${kindPill(it.kind, it.kindLabel)}</td>
      <td data-col="name" data-label="Назва">${it.name}</td>
      <td class="num" data-col="invested" data-label="Вкладено" data-prio="3">${it.invested}</td>
      <td class="num" data-col="value" data-label="Вартість" data-prio="2">${it.value}</td>
      ${realCell(it.pct, it.nominal, it.basis, it.rateParts)}
      <td data-col="term" data-label="Строк" data-prio="2">${it.term}</td>
      <td class="row-actions nowrap" data-col="acts">${it.actions}</td></tr>
    ${rowDetail ? `<tr class="detail-row" id="${detailId}" data-detail="${esc(it.key)}"${
  open ? "" : " hidden"}>
      <td colspan="${POS_COLS}">${it.detail}</td></tr>` : ""}`;
  }).join("");

  // Під таблицею — лише те, що можна натиснути. Що означають обидва числа
  // дохідності, каже «i» біля заголовка: одним місцем, а не абзацом під
  // кожною таблицею. Розклад по кліку мають не всі рядки (realCell вище),
  // тож у таблиці самих фондів обіцяти його не можна.
  const hints = [
    items.some((it) => it.rateParts)
      && "Натисни на дохідність паперу чи вкладу — побачиш, з чого вона складається.",
    rowDetail && !only && "Стрілка розкриває лоти, продажі й поповнення.",
  ].filter(Boolean).join(" ");
  return `<div class="card"><h2 class="h-row">${esc(title)} ${info}</h2>
    ${bar}
    <div class="table-scroll"><table class="pos-table">
      <caption class="sr-only">${esc(title)}: вкладено, вартість, дохідність, строк</caption>
      <thead><tr>
      <th class="col-kind" scope="col">Тип</th><th scope="col">Назва</th>
      <th class="num" scope="col" data-prio="3">Вкладено</th>
      <th class="num" scope="col" data-prio="2">Вартість</th>
      <th class="num col-yield" scope="col">Дохідність</th>
      <th scope="col" data-prio="2">Строк</th><th scope="col"><span class="sr-only">Дії</span></th>
      </tr></thead>
      <tbody>${rows}</tbody></table></div>
    ${hints ? `<div class="sub mt">${hints}</div>` : ""}
  </div>`;
}


export function wirePositions(ctx, main) {
  main.querySelectorAll("[data-exp]").forEach((b) =>
    b.addEventListener("click", () => {
      const key = b.dataset.exp;
      // Порівнянням, а не селектором: у назві рахунку чи фонду бувають лапки.
      const row = [...main.querySelectorAll("[data-detail]")].find((r) => r.dataset.detail === key);
      if (!row) return;
      // hidden, а не style.display. Тут це не лише охайність: рядок
      // деталей у .pos-table має ТРИ яруси розкладки (картка-рядок до
      // 640, шість колонок до 900, сім далі), і кожен задає display
      // явно. Інлайновий стиль їх перебивав, атрибут — ні, тому в
      // base.css поруч із ярусами стоїть правило `tr[hidden]`.
      const open = row.hidden;
      row.hidden = !open;
      b.classList.toggle("open", open);
      b.setAttribute("aria-expanded", String(open));
      remember(OPEN_SCOPE, key, open);
    }));
}



// ---------- спільний вхід у дані таблиці ----------

/** Один запит-набір на сторінку, скільки б сторінок його не потребувало.
 *
 *  Це не ліньки, а страховка під конкретний клас помилок. fund-ops.js і
 *  npf.js тримають журнал у МОДУЛЬНІЙ змінній, яку мусить виставити той,
 *  хто дані вантажив (setFundOps/setNPF); пропущений виклик не падає, а
 *  ТИХО малює порожні деталі. Один вхід замість багатьох знімає цей клас
 *  цілком.
 *
 *  Живе тут, а не в розділі, з якого приїхав: даних потребують уже двоє —
 *  сторінки портфеля й воронки інструментів, — і поки функція була
 *  приватною в одному розділі, другий мусив би або імпортувати чужий
 *  розділ, або завести другу копію. Друга копія — рівно те місце, де
 *  setNPF і забувають.
 *
 *  Платня — нуль: GET-и йдуть через кеш store.js, тож обхід усіх сторінок,
 *  які його кличуть, коштує один набір запитів. */
export async function loadPositionsData(ctx) {
  const [positions, lots, sales, ops, deposits, npfAcc, npfOps, npfNav, quotes] = await Promise.all([
    ctx.api("GET", "positions"),
    ctx.api("GET", "lots"),
    ctx.api("GET", "sales"),
    ctx.soft("funds", []),
    ctx.soft("term-deposits", []),
    // М'яко, як фонди й вклади: на старій БД НПФ немає, і валити через це
    // сторінку означало б показати порожній екран замість портфеля.
    ctx.soft("npf-accounts", []),
    ctx.soft("npf", []),
    ctx.soft("npf-nav", []),
    // М'яко: на старій БД таблиці цін ще немає, і валити через це сторінку
    // портфеля означало б сховати позиції заради відсутнього довідкового
    // числа.
    ctx.soft("quotes", { rows: [], sources: [] }),
  ]);
  setFundOps(ops);
  setNPF({ accounts: npfAcc, ops: npfOps, nav: npfNav });
  setQuotes(quotes, ctx.brokers);
  return { positions, lots, sales, deposits };
}

/** Проводка рядків деталей — і всього, що з ними приїхало.
 *
 *  У розкриттях живуть форми продажу, поповнення й закриття вкладу, тож
 *  підв'язувати треба на КОЖНІЙ сторінці, де таблиця взагалі є. Усі шість
 *  функцій терплять відсутність своїх цілей — forms.js вартує кожен
 *  querySelector, а querySelectorAll просто дає порожній список, — тож
 *  зайвий виклик тут нічого не коштує.
 *
 *  Саме через цю терплячість один виклик покриває і таблицю, і форми
 *  ЗАПИСУ, коли вони стоять на тій самій сторінці: wireBonds має ранній
 *  вихід без #lotForm, а з формою підв'яже й автокомпліт ISIN, і перевірку
 *  грошей; wireDeposits однаково бачить і #termDepForm, і поповнення в
 *  рядках. */
export function wirePositionRows(ctx, main, data = {}) {
  const { lots = [], sales = [], deposits = [] } = data;
  wirePositions(ctx, main);
  wireBonds(ctx, main, lots, sales);
  wireFundOps(ctx, main);
  wireNPF(ctx, main);
  wireDeposits(ctx, main, deposits);
  wireQuotes(ctx, main);
  wireDisclosures(main);
}
