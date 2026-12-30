// Рядки майстер-списку: що показує ліва колонка на кожній вкладці.
//
// Окремим модулем, а не всередині app.js, з тієї ж причини, з якої
// окремі nav.js і routes.js: оболонка має РОЗКЛАДАТИ, а не знати домен.
// Тут єдине місце, де застосунок вирішує, що «рядок Портфеля» — це папір,
// фонд, пенсійний рахунок, вклад або резерв, і як він зветься.
//
// ЖОДНОЇ АРИФМЕТИКИ. Кожне число рядка приходить готовим: номінал
// позиції, ринкова вартість фонду, тіло вкладу, вартість НПФ. Скласти
// їх «на місці» було б на кілька рядків коротше й завело б чергову копію
// зведення — рівно ту помилку, проти якої стоїть state/capital.go.
// Підсумок у підвалі теж не сума рядків: він береться з того самого
// зведення, з якого й число в шапці.
//
// Порожнє число показується прочерком, а не нулем. Вид, у якого немає
// дохідності (резерв), і папір, якого немає в довіднику НБУ, — це
// «нема чого міряти», а не «нуль»; нуль тут невідрізнимий від справжнього.

import { esc, cur2, curSym, uah0, pct, plural, capitalUAH, REAL_FX } from "./format.js";
import { seg } from "./routes.js";
import { panesFor } from "./nav.js";
import { applyOrder } from "./navorder.js";
import { KIND_GROUP, KIND_SUM_KEY, kindMoneyUAH, bondLabel } from "./constants.js";
import { contribTriad } from "./contrib.js";

/** Підпис виду в пігулці інспектора й у чипах. Множина й однина
 *  розходяться не випадково — так само, як у KINDS старої воронки:
 *  чип називає ГРУПУ, пігулка — одну сутність. */
export const KIND_ONE = {
  bond: "ОВДП", fund: "Фонд", npf: "НПФ", deposit: "Вклад", reserve: "Резерв",
  goal: "Ціль",
};
export const KIND_MANY = {
  bond: "ОВДП", fund: "Фонди", npf: "НПФ", deposit: "Вклади", reserve: "Резерв",
  goal: "Цілі",
};
// Цілі ОСТАННІМИ, після резерву: список іде від того, що працює, до того,
// що чекає свого дня. Подушка чекає аварії, ціль — названої дати.
const KIND_ORDER = ["bond", "fund", "npf", "deposit", "reserve", "goal"];

/** Число з відмінюваним словом: nOf(3, …) → «3 рахунки».
 *
 *  plural() віддає саме СЛОВО, без числа, — і саме тому потрібна ця
 *  обгортка: `plural(n, …)` у шаблоні мовчки давав «рахунки» без трійки
 *  перед ними, тобто підпис без числа там, де питали про кількість. */
const nOf = (n, one, few, many) => `${n} ${plural(n, one, few, many)}`;

/** Вид сутності з id рядка: "bond:UA4000227656" → "bond". */
export const kindOfItem = (id) =>
  id === "reserve" ? "reserve" : String(id).split(":")[0];

/** Колір виду. Токеном, а не значенням: літералів кольору в JS немає.
 *
 *  Мапа з ПОВНИМИ іменами, а не `var(--oi-kind-${k})` підстановкою, і це
 *  не багатослівність. css-tokens-check.mjs звіряє кожен ужитий токен із
 *  оголошеними, а зібране підстановкою ім'я приїжджає до нього як
 *  «--oi-kind-» і не звіряється ні з чим — тобто описка у ВИДІ пройшла б
 *  повз перевірку й дала б рядок без кольору, який ні на що не
 *  скаржиться. Саме такий випадок цей скрипт і ловить. */
export const KIND_COLOR = {
  bond: "var(--oi-kind-bond)",
  fund: "var(--oi-kind-fund)",
  npf: "var(--oi-kind-npf)",
  deposit: "var(--oi-kind-deposit)",
  reserve: "var(--oi-kind-reserve)",
  goal: "var(--oi-kind-goal)",
  all: "var(--oi-accent)",
};

/** Залишок вкладу: balance там, де він порахований, інакше тіло.
 *  Обидва вже пораховані бекендом — вибирається джерело, а не
 *  складається число. */
const bal = (t) => t.balance || t.principal;

// Тон правої примітки. Три стани, а не довільний колір: добре, тривожно,
// погано. Класом це зробити не можна — колір їде в --oi-c, який читає
// правило в base.css.
const TONE = {
  ok: "var(--oi-ok)",
  warn: "var(--oi-warn)",
  danger: "var(--oi-danger)",
};

/** Рядок списку. value/meta — те, що вже пораховане бекендом. */
const row = (id, name, sub, value, meta, kind, metaTone = "") => ({
  id, name, sub, value, meta, kind, metaTone,
});

/** У кого лежить папір — окремо портфельні лоти, окремо резервні. */
const heldAt = (d, isin, reserve) => [...new Set((d.lots || [])
  .filter((l) => l.isin === isin && !!l.is_reserve === reserve)
  .map((l) => l.channel).filter(Boolean))].join(", ");

/** Id місця резерву — валюта, установа, підпис: рівно те, чим рух журналу
 *  відрізняється від сусіднього. Адреса сторінки його поповнення. */
export const spotId = (h) => `reserve:${h.currency}:${h.bank || ""}:${h.place || ""}`;
export const spotName = (h) => [h.bank, h.place].filter(Boolean).join(" · ") || "без місця";

/** Рядки «Портфеля»: зведення плюс по рядку на кожну живу позицію.
 *
 *  Порядок видів сталий (KIND_ORDER), а не за вартістю: список, який
 *  перетасовується після кожної покупки, перестає бути списком — у ньому
 *  не можна запам'ятати, де що лежить. */
export function portfolioRows(ctx, d) {
  const s = ctx.summary || {};
  const out = [row(
    "all", "Портфель цілком", "час · дохід · структура · ризики",
    uah0(capitalUAH(s)),
    s.blended_yield_real_pct ? pct(s.blended_yield_real_pct) : "—",
    "all", s.blended_yield_real_pct > 0 ? "ok" : "",
  )];

  for (const p of d.positions || []) {
    // Частина в резерві сюди не входить: вона стоїть під рядком «Резерв».
    const own = p.reserve_qty ? p.own : p;
    if (!own) continue;
    out.push(row(
      `bond:${p.isin}`, p.isin,
      [bondLabel(p.isin), `${own.qty} шт`, heldAt(d, p.isin, false)].filter(Boolean).join(" · "),
      cur2(own.nominal.amount, own.nominal.currency), pct(own.real_pct), "bond",
      own.real_pct > 0 ? "ok" : "",
    ));
  }

  for (const f of s.funds || []) {
    out.push(row(
      `fund:${f.fund}`, f.fund,
      [KIND_ONE.fund, `${f.qty} сертифікатів`].join(" · "),
      // market_value — уже в валюті звітності (state.FundPositionRow), а
      // f.currency — лише валюта ціни сертифіката: знак з неї ставив «$» до
      // гривень. Той самий форматер, що в рядку НПФ нижче.
      uah0(f.market_value),
      pct(f.real_pct), "fund", f.real_pct > 0 ? "ok" : "",
    ));
  }

  for (const n of s.npf || []) {
    out.push(row(
      `npf:${n.name}`, n.name,
      [KIND_ONE.npf, n.administrator].filter(Boolean).join(" · "),
      uah0(n.value_uah), pct(n.real_pct), "npf",
      n.real_pct > 0 ? "ok" : "",
    ));
  }

  const deposit = (t, kind) => row(
    `deposit:${t.id}`, t.bank,
    [KIND_ONE.deposit, t.maturity_date && `до ${t.maturity_date}`]
      .filter(Boolean).join(" · "),
    cur2(bal(t).amount, bal(t).currency), pct(t.rate_pct), kind,
  );
  // Резервні вклади — під рядком «Резерв», а не тут: у двох групах ті самі
  // гроші стояли б двічі.
  const open = (d.deposits || []).filter((t) => !t.closed_date && !t.matured);
  out.push(...open.filter((t) => !t.is_reserve).map((t) => deposit(t, "deposit")));

  const res = s.reserve;
  if (res || s.reserve_uah) {
    out.push(row(
      "reserve", "Резерв",
      res && res.months
        ? `${KIND_ONE.reserve} · ${res.months.toFixed(1).replace(".", ",")} міс. витрат`
        : KIND_ONE.reserve,
      uah0(s.reserve_uah || 0),
      // По всій сумі й наперед, як у сусідів; скільки заробив за фактом — на
      // сторінці резерву.
      pct(res && res.yield_real_pct), "reserve", res && res.yield_real_pct > 0 ? "ok" : "",
    ));
  }
  // Готівка — по рядку на кожне місце й валюту: «скільки й де» питають саме
  // так, і рядок веде одразу в поповнення цього місця.
  for (const h of (res && res.holdings) || []) {
    out.push(row(
      spotId(h), spotName(h), `${curSym(h.currency)} · поповнити`,
      cur2(h.amount, h.currency), h.currency === "UAH" ? "" : uah0(h.uah), "reserve",
    ));
  }
  // Папери резерву — під ним, за ціною викупу: вона вже в його сумі. Веде
  // такий рядок на сторінку паперу, де його правлять і продають.
  for (const p of (d.positions || []).filter((x) => x.reserve_qty)) {
    out.push(row(
      `bond:${p.isin}`, p.isin,
      [bondLabel(p.isin), `${p.reserve_qty} шт`, heldAt(d, p.isin, true)].filter(Boolean).join(" · "),
      cur2(p.reserve_worth.amount, p.reserve_worth.currency), pct(p.reserve_real_pct), "reserve",
      p.reserve_real_pct > 0 ? "ok" : "",
    ));
  }
  out.push(...open.filter((t) => t.is_reserve).map((t) => deposit(t, "reserve")));

  // Цілі накопичення — по рядку на ціль. Закриті теж: журнал під ними і є
  // історія того, як на них збирали, а ціна, яку за це заплатили,
  // лишається частиною картини. Помітка «куплено» відрізняє їх від живих.
  for (const g of s.goals || []) {
    const done = !!g.done_date;
    out.push(row(
      `goal:${g.id}`, g.name,
      [KIND_ONE.goal, done ? "куплено" : g.due_date && `до ${g.due_date}`]
        .filter(Boolean).join(" · "),
      uah0(g.collected_uah || 0),
      // Праворуч — ПРОГРЕС, а не дохідність: дохідності в цілі немає за
      // природою (довід у nav.js), а «скільки вже зібрано» і є те число,
      // заради якого на неї дивляться.
      done ? "—" : `${(g.done_pct || 0).toFixed(0)}%`, "goal",
      done ? "" : g.behind ? "warn" : "",
    ));
  }
  return out;
}

/** Статичні рядки вкладки — з дерева навігації плюс число, якщо воно
 *  вже пораховане.
 *
 *  ЧИСЛО Є НЕ В КОЖНОГО РЯДКА, і порожнє місце тут краще за прочерк.
 *  Прочерк каже «тут мало б бути число, і його немає»; у «Важелів» і
 *  «Резервної копії» числа немає ЗА ПРИРОДОЮ, і питати про нього нема
 *  сенсу. Прочерк лишається за тим, що виміряти можна, але поки нічим —
 *  так він і стоїть у дохідності резерву.
 *
 *  Береться виключно зі зведення, яке оболонка вже завантажила. Кожен
 *  рядок, що потребував би СВОГО запиту (скільки порад у помічника,
 *  скільки рядків у маршруті), лишається без числа: платити обходом
 *  маршрутів за підпис у списку — не та ціна, і саме так з'являються
 *  сторінки, які довго відкриваються ні за що. */
export function staticRows(tab, ctx) {
  const s = (ctx && ctx.summary) || {};
  const num = {
    inflow: () => (s.plan_provides_uah
      ? [`${uah0(s.plan_provides_uah)}`, "/міс", ""] : null),
    goal: () => {
      // Є темп — рік лише за фактом. План тут стоїть на внеску під мету, і
      // його рік був би відповіддю там, де сторінка каже «не досягається».
      const ind = s.independence || {};
      const d = contribTriad(ctx).hasActual ? ind.actual_date : ind.plan_date;
      return d ? [d.slice(0, 4), "незалежність", ""] : null;
    },
    mix: () => {
      const n = overLimit(s).length;
      return n ? [String(n), "понад ліміт", "danger"] : null;
    },
    reserve: () => {
      const r = s.reserve;
      return r && r.months
        ? [r.months.toFixed(1).replace(".", ","),
          r.target_months ? `з ${r.target_months} міс` : "міс",
          r.target_months && r.months < r.target_months ? "warn" : "ok"]
        : null;
    },
  };
  // Порядок — той, який поставив собі власник (navorder.js); без
  // збереженого порядку це рівно tab.items. Одне місце на весь застосунок:
  // цю ж функцію кличе палітра Ctrl+K, тож перекладений список і палітра
  // не можуть розійтись.
  const order = (ctx && ctx.navOrder && ctx.navOrder[tab.key]) || null;
  return applyOrder(tab.items || [], order).map((it) => {
    const [value, meta, tone] = (num[it.id] && num[it.id]()) || ["", "", ""];
    return row(it.id, it.name, it.sub, value, meta, "", tone);
  });
}

/** Назва групи паперів — за тим, що в ній лежить: ОЗДП серед ОВДП під
 *  самим «ОВДП» читався б як помилка запису. */
const bondsTitle = (rows) => {
  const kinds = new Set(rows.filter((r) => r.kind === "bond")
    .map((r) => bondLabel(r.id.slice("bond:".length))));
  return [...kinds].sort().join(" й ") || KIND_MANY.bond;
};

/** Виміри, що вийшли за свій ліміт.
 *
 *  Саме concentration, а не rebalance: ліміт — це стеля частки (ISIN,
 *  брокер, рік погашення), і перевищення в документі зветься over_uah.
 *  У rebalance ліміту немає взагалі — там ЦІЛЬ і відхилення від неї, а
 *  «нижче цілі» і «понад ліміт» це різні новини. */
export const overLimit = (s) =>
  (s.concentration || []).filter((c) => c.over_uah > 0);

/** Чипи-зрізи «Портфеля». Заміняють колишні сторінки виду: вибір паперу
 *  і є вибором виду, а зріз по виду лишається тут.
 *
 *  Лічильник у підписі — з тих самих рядків, з яких малюється список, а
 *  не з окремого підрахунку: два способи порахувати те саме розійшлися б.
 *  Саме тому приховані рядки сюди не доходять: викликач подає вже
 *  відфільтрований набір, і «Фонди 4» над списком із двох фондів був би
 *  тим самим розходженням, лише повільнішим на виявлення. */
export function chipsOf(rows) {
  const many = (k) => (k === "bond" ? bondsTitle(rows) : KIND_MANY[k]);
  const n = {};
  for (const r of rows) if (r.kind !== "all") n[r.kind] = (n[r.kind] || 0) + 1;
  const total = rows.filter((r) => r.kind !== "all").length;
  return [{ key: "", label: `Усі ${total}` }].concat(
    KIND_ORDER.filter((k) => n[k])
      .map((k) => ({ key: k, label: `${many(k)} ${n[k]}` })));
}

/** Розмітка одного рядка.
 *
 *  Веде на ПЕРШУ панель рядка, а не на ту, що зараз відкрита. Спокуса
 *  зберігати панель при переході між рядками є, і вона хибна: набори
 *  панелей у рядків різні (у зведення сім, у резерву п'ять), тож
 *  «лишись на тій самій» половину переходів усе одно доводилось би
 *  підміняти — і саме та половина виглядала б випадковою. */
export const rowHTML = (tabKey, r, current) => `<li>${linkHTML(tabKey, r, current)}</li>`;

function linkHTML(tabKey, r, current) {
  // Порожній вид — порожня смуга, а не смуга «якогось» кольору. Місце
  // під неї лишається: без нього рядки зі смугою й без неї вишикувались
  // би по різних вертикалях в одному списку.
  const c = KIND_COLOR[r.kind] || "transparent";
  const tone = TONE[r.metaTone] || "var(--oi-muted)";
  const href = `#/${tabKey}/${seg(r.id)}/${panesFor(tabKey, r.id)[0].key}`;
  return `<a class="m-row" href="${href}" data-kind="${esc(r.kind)}"${
    r.id === current ? ` aria-current="true"` : ""}>
    <span class="m-bar" style="--oi-c:${c}"></span>
    <span class="m-t">
      <span class="m-n">${esc(r.name)}</span>
      <span class="m-s">${esc(r.sub)}</span>
    </span>
    <span class="m-v">
      ${r.value ? `<span class="m-val">${esc(r.value)}</span>` : ""}
      ${r.meta ? `<span class="m-meta" style="--oi-c:${tone}">${esc(r.meta)}</span>` : ""}
    </span>
  </a>`;
}

/** Рядки без прихованих.
 *
 *  ОДНЕ МІСЦЕ на весь застосунок, бо відповідей на «скільки їх» три:
 *  скільки малювати, скільки писати в чипи й скільки сказати в підвалі. Три
 *  окремі фільтри розійшлися б на першому ж рядку, який зник із портфеля,
 *  лишившись у позначках.
 *
 *  Саме тому лічильник у підвалі рахується ТУТ, а не довжиною самого
 *  списку позначок: проданий папір із позначки нікуди не дівається (знімати
 *  її нема кому й нема з чого), і «3 приховано» над двома схованими
 *  рядками було б числом про сміття в базі, а не про екран. */
export const visibleRows = (rows, hidden) => {
  const off = new Set(hidden || []);
  return off.size ? rows.filter((r) => !off.has(r.id)) : rows;
};

/** Рядки, згруповані за видом, у тому ж порядку, у якому прийшли.
 *
 *  Порядок не переставляється навмисно: portfolioRows уже викладає види в
 *  KIND_ORDER, і друге сортування тут означало б два місця, де вирішується
 *  те саме.
 *
 *  Рядок БЕЗ виду (зведення «Портфель цілком») стає
 *  групою з себе самого. Не окремою гілкою у викликача: гілка «а тут групи,
 *  а тут ні» довелося б повторити в кожному з трьох місць, де список
 *  малюється, і розійтись вона могла б у кожному. */
export function groupsOf(rows) {
  const out = [];
  const at = new Map();
  for (const r of rows) {
    if (!r.kind || r.kind === "all") { out.push({ kind: "", rows: [r] }); continue; }
    let g = at.get(r.kind);
    if (!g) { g = { kind: r.kind, rows: [] }; at.set(r.kind, g); out.push(g); }
    g.rows.push(r);
  }
  return out;
}

// Чим рахується група. Слово потрібне саме тут і саме в родовому: «9
// паперів», «2 фонди». KIND_MANY для цього не годиться — він називає вид
// («ОВДП»), а не одиниці в ньому, і «ОВДП 9» уже стоїть у чипі поруч.
const KIND_UNIT = {
  bond: ["папір", "папери", "паперів"],
  fund: ["фонд", "фонди", "фондів"],
  npf: ["рахунок", "рахунки", "рахунків"],
  deposit: ["вклад", "вклади", "вкладів"],
  goal: ["ціль", "цілі", "цілей"],
  reserve: ["рядок", "рядки", "рядків"],
};

/** Розмітка групи: заголовок зі стрілкою плюс вкладений список.
 *
 *  ЧИСЛО ЗАГОЛОВКА — ПІДСУМОК ВИДУ ЗІ ЗВЕДЕННЯ, А НЕ СУМА РЯДКІВ ПІД НИМ.
 *  Довід той самий, що в «Портфелі цілком» на початку файла, і тут у нього
 *  є друга половина: під заголовком видно не всі рядки виду — приховані з
 *  нього прибрані. Сума видимого була б числом, яке не збігається ні з
 *  капіталом, ні зі «Структурою за видом», і розходились би вони рівно на
 *  те, що власник сам вирішив не показувати.
 *
 *  ГРУПА З ОДНОГО РЯДКА заголовка не отримує. Він збігся б із самим рядком
 *  слово в слово й число в число — НПФ «437 ₴» над НПФ «437 ₴», — а стрілка
 *  над ним не згортала б нічого. У групи з одного вид і є той рядок.
 *
 *  Заголовок — кнопка, а не посилання, і рядки лежать у ВКЛАДЕНОМУ списку,
 *  а не сусідами. Кнопку не можна покласти всередину .m-row: це <a>, і
 *  натискання на стрілку відкривало б сторінку замість того, щоб згорнути
 *  групу. */
export function groupHTML(tabKey, g, { current, summary, open }) {
  const rows = g.rows.map((r) => rowHTML(tabKey, r, current)).join("");
  if (!g.kind || g.rows.length < 2) return rows;
  // Резерв сам собі заголовок: у нього є сторінка й сума, а місця й папери
  // під ним — її частини. Тому згортає його окрема кнопка поруч із
  // посиланням, а не весь рядок. Пошук міг лишити самі частини — тоді
  // вкладати їх нема в що.
  if (g.kind === "reserve") {
    const [head, ...parts] = g.rows;
    if (head.id !== "reserve") return rows;
    return `<li class="m-grp"><div class="m-own">
      <button type="button" class="m-fold" data-grp="reserve" aria-expanded="${open}"
        aria-controls="m-g-reserve" aria-label="Місця й папери резерву"><span
        class="caret${open ? " open" : ""}" aria-hidden="true">▸</span></button>
      ${linkHTML(tabKey, head, current)}</div>
      <ul class="m-sub" id="m-g-reserve"${open ? "" : " hidden"}>${
  parts.map((r) => rowHTML(tabKey, r, current)).join("")}</ul></li>`;
  }

  const s = summary || {};
  const sum = KIND_SUM_KEY[g.kind];
  const money = kindMoneyUAH(s, sum);
  const y = (s.kind_yield_real_pct || {})[sum];
  const unit = KIND_UNIT[g.kind] || KIND_UNIT.reserve;
  const id = `m-g-${g.kind}`;
  return `<li class="m-grp">
    <button type="button" class="m-gh" data-grp="${esc(g.kind)}"
      aria-expanded="${open}" aria-controls="${id}">
      <span class="caret${open ? " open" : ""}" aria-hidden="true">▸</span>
      <span class="m-bar" style="--oi-c:${KIND_COLOR[g.kind] || "transparent"}"></span>
      <span class="m-t">
        <span class="m-n">${esc(g.kind === "bond" ? bondsTitle(g.rows) : KIND_GROUP[sum] || g.kind)}</span>
        <span class="m-s">${esc(nOf(g.rows.length, ...unit))}</span>
      </span>
      <span class="m-v">
        ${money ? `<span class="m-val">${esc(uah0(money))}</span>` : ""}
        <span class="m-meta" style="--oi-c:${y > 0 ? TONE.ok : "var(--oi-muted)"}">${
          esc(y ? pct(y) : "—")}</span>
      </span>
    </button>
    <ul class="m-sub" id="${id}"${open ? "" : " hidden"}>${rows}</ul>
  </li>`;
}

/** Рядок у режимі видимості: те саме, але не посилання, і з перемикачем.
 *
 *  НЕ ПОСИЛАННЯ — з того самого доводу, що в режимі порядку: доки список
 *  розмічають, рядок є річчю, яку вмикають, а не місцем, куди йдуть.
 *
 *  Показуються ВСІ рядки, зокрема приховані, і саме цей режим є єдиним
 *  місцем, де їх видно назад. Ховати приховане в екрані, який про приховане
 *  й існує, означало б зробити позначку незворотною.
 *
 *  Число тут те саме, що в списку, і це не зайве: вибираючи, що прибрати з
 *  очей, дивляться саме на нього — «нуль сертифікатів» і є та причина, з
 *  якої рядок ховають. */
export function visRowHTML(r, on) {
  return `<li class="m-vis${on ? "" : " m-off"}">
    <span class="m-t">
      <span class="m-n">${esc(r.name)}</span>
      <span class="m-s">${esc(r.sub)}</span>
    </span>
    ${r.value ? `<span class="m-val">${esc(r.value)}</span>` : "<span></span>"}
    <button type="button" class="m-eye" data-vis="${esc(r.id)}"
      role="switch" aria-checked="${on}"
      aria-label="Показувати: ${esc(r.name)}">${on ? "◉" : "◎"}</button>
  </li>`;
}

/** Рядок у режимі перестановки: те саме, але не посилання, і з двома
 *  стрілками.
 *
 *  НЕ ПОСИЛАННЯ навмисно. Доки список переставляють, кожен рядок — це
 *  річ, яку рухають, а не місце, куди йдуть; посилання під пальцем поруч
 *  зі стрілкою означало б, що промах відкриває сторінку й губить режим.
 *
 *  Стрілки, а не перетягування: цим самим жестом переставляють і мишею,
 *  і пальцем, і з клавіатури (Tab плюс Enter працюють задарма, бо це
 *  справжні кнопки). Перетягування коштувало б pointer events,
 *  автоскролу — і все одно вимагало б стрілок як запасного шляху.
 *
 *  Числа немає: у режимі порядку питання не «скільки», а «де стоїть», і
 *  колонка чисел лише відтісняла б стрілки. */
export function orderRowHTML(r, i, n) {
  const mv = (dir, sign, label, off) =>
    `<button type="button" class="m-mv" data-mv="${dir}" data-id="${esc(r.id)}"
      aria-label="${label}: ${esc(r.name)}"${off ? " disabled" : ""}>${sign}</button>`;
  return `<li class="m-ord">
    <span class="m-t">
      <span class="m-n">${esc(r.name)}</span>
      <span class="m-s">${esc(r.sub)}</span>
    </span>
    <span class="m-mvs">
      ${mv("up", "↑", "Вище", i === 0)}
      ${mv("down", "↓", "Нижче", i === n - 1)}
    </span>
  </li>`;
}

/** Підсумок у підвалі списку. Береться зі зведення, а не складається з
 *  рядків: число, показане у двох місцях, мусить бути одним числом. */
export function footValue(tabKey, ctx, rows) {
  const s = ctx.summary || {};
  if (tabKey === "portfolio") {
    // Приховане називається ЧИСЛОМ, і це не косметика. Капітал у підвалі
    // береться зі зведення, тобто рахує й те, чого на екрані немає, — а без
    // цього хвоста розбіжність між сумою видимого й підсумком була б
    // мовчазною рівно доти, доки хтось не почне складати рядки руками.
    const off = rows.length - visibleRows(rows, ctx.hidden).length;
    // Дохідність підписана: на «Сьогодні» головне число — номінальна, і
    // голе «8,4%» тут читалось би як те саме, хоч це реальна.
    return `${uah0(capitalUAH(s))}${s.blended_yield_real_pct
      ? ` · ${pct(s.blended_yield_real_pct)} ${REAL_FX}` : ""}${off ? ` · ${off} приховано` : ""}`;
  }
  if (tabKey === "plan") {
    return s.plan_provides_uah ? `${uah0(s.plan_provides_uah)}/міс` : "—";
  }
  if (tabKey === "policy") {
    // Доти тут стояло rebalance[].over_limit — поля, якого в документі
    // стану НЕМАЄ. Фільтр мовчки давав порожній список, і підвал завжди
    // казав «у межах», хоч би скільки лімітів було перевищено. Рівно та
    // тиша, проти якої в цьому застосунку й написані всі перевірки.
    const over = overLimit(s).length;
    return over ? `${over} перевищено` : "усе в межах";
  }
  if (tabKey === "settings") {
    // Довідники, а не «база»: розміру бази застосунок не знає, і писати
    // під підписом «База» кількість рядків меню означало б відповідати
    // числом не на те питання. Обидва числа вже завантажені оболонкою.
    const b = (ctx.brokers || []).length;
    const f = (ctx.fundCatalog || []).length;
    return `${nOf(b, "брокер", "брокери", "брокерів")} · ${
      nOf(f, "фонд", "фонди", "фондів")}`;
  }
  return `${rows.length}`;
}
