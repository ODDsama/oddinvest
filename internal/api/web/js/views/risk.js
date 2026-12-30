// Чим ризикую: концентрація,
// ліквідність, процентний ризик, бенчмарк і драбина.

import {
  esc, curSym, dayMonth, pct, pp, uah2 as fmtUAH, signedUAH2, cur2 as fmtCur,
  fundsCost, marketCostUAH, plural,
} from "../format.js";
import { BOOK, currency, eq } from "../currency.js";
import { infoBtn } from "../info.js";
import { opsGrid } from "../grid.js";
import { svgBars, svgGrouped, fluid } from "../charts.js";
import { tile, yieldNote, yieldPair, needsSetting, empty, legend, kindPill } from "../components.js";
import { routeFor } from "../routes.js";
import { disclosure } from "../disclosure.js";
import { CURRENCIES, KIND_GROUP, kindMoneyUAH } from "../constants.js";


// Стовпчики драбини — форма повернень у часі. Живуть усередині картки
// драбини, а не окремою: два блоки з однаковим заголовком «Драбина
// погашень» читались як помилка, хоч і показували різне.
function ladderBarsHTML(ctx) {
  const lad = (ctx.summary || {}).ladder_uah || [];
  if (!lad.length) return "";
  return fluid((w, h) => svgBars(
    lad.map((r) => ({ label: String(r.year), value: r.uah })), { showVals: true, W: w, H: h }));
}

/** Скільки вкладено, скільки це приносить і що вже вийшло — над таблицею.
 *
 *  ТРИ ПЛИТКИ, А НЕ ДВАНАДЦЯТЬ (рішення власника Р10). Сюди заходять по
 *  список, а він починався на другому екрані компʼютера й на третьому —
 *  телефона. Решта чисел ціла: «Докладніше про дохідність» під таблицею.
 *
 *  Плитка мовчить, коли їй нема чого сказати, а не показує нуль: у портфелі
 *  без жодного запису ряд нулів стояв над «Тут ще порожньо». */
export function yieldTilesHTML(ctx) {
  const s = ctx.summary || {};
  const cost = marketCostUAH(s), funds = fundsCost(s);
  const tiles = [
    cost > 0 && tile("Вкладено в ОВДП і фонди", fmtUAH(cost),
      `${funds > 0 ? `<div class="sub">з них ${fmtUAH(funds)} у фондах</div>` : ""}
       <div class="sub-xs">без вкладів, НПФ і резерву</div>`),
    s.blended_yield_pct > 0 && tile(`Дохідність портфеля ${infoBtn("yields")}`, pct(s.blended_yield_pct),
      // Скільки саме грошей число покриває, каже рядок під ним: без нього
      // складу не видно, і вклад без ставки чи ціль читались би як забуті. Хто
      // саме поза числом — у таблиці «З чого складається дохідність».
      `${yieldNote(s.blended_yield_real_pct, s.blended_yield_pct, afterDeval(s.blended_yield_basis))}
       ${s.blended_yield_base_uah > 0
    ? `<div class="sub-xs">по ${fmtUAH(s.blended_yield_base_uah)} з ${fmtUAH(s.capital_uah)} капіталу</div>` : ""}`),
    totalTile(s.total_return),
  ].filter(Boolean);
  return tiles.length ? `<div class="tiles flush pairs">${tiles.join("")}</div>` : "";
}

/** Дохідність за фактом одним числом.
 *
 *  XIRR — те, що справді сталося з грошима, а не оцінка наперед. Реального
 *  двійника в нього немає, тож слово «за фактом» ставимо явно.
 *
 *  Коли ставки ще немає, плитка НЕ порожніє: результат у грошах чесний з
 *  першого дня, бо не ануалізований, а підпис називає, чого саме бракує
 *  річному числу й скільки лишилось. Слово «Результат», а не «Зароблено»: на
 *  молодому портфелі число законно відʼємне (папір куплений із премією, а
 *  купон ще не прийшов), і «зароблено −62 ₴» було б дрібною неправдою там, де
 *  все інше чесне. Поріг міряє вік ГРОШЕЙ, і береться він із документа
 *  (min_days): друга копія числа розійшлася б із бекендом.
 *
 *  НЕ «НАРОСЛО», хоч сума поруч і схожа. Наросло — одне на застосунок: увесь
 *  капітал мінус усе внесене («Як росте», «Машина часу»). Тут без готівки
 *  резерву й цілей, бо питання інше — як працюють вкладені гроші, — тож і
 *  число інше. Доти плитка звалась «Заробило», і на питання «скільки я
 *  заробив» дві сторінки відповідали по-різному.
 *
 *  Плитки немає зовсім, коли немає обʼєкта: це не «нуль», а «сказати
 *  нічого» — курсу на дату якогось руху не знайшлось, і вигадувати його
 *  дорожче, ніж промовчати. */
function totalTile(tot) {
  if (!tot) return "";
  const scope = `<div class="sub">без готівки резерву й цілей; весь портфель —
    <a class="lnk" href="${routeFor("portfolio/all/time")}">Машина часу</a></div>`;
  return tot.xirr_pct != null
    ? tile(`Дохідність за фактом ${infoBtn("xirr")}`, pct(tot.xirr_pct, 2),
      `<div class="sub">річних · ${signedUAH2(tot.gain_uah)}, ${pct(tot.gain_pct, 2)} від вкладеного</div>${scope}`)
    : tile(`Результат за фактом ${infoBtn("xirr")}`, signedUAH2(tot.gain_uah),
      `<div class="sub">${pct(tot.gain_pct, 2)} від вкладеного, НЕ в річних</div>${scope}
       <div class="sub-xs">річна ставка зʼявиться, коли гроші попрацюють
         ${tot.min_days} днів у середньому — зараз ${tot.money_days}</div>`);
}

// У гривні поруч стоїть і номінальна, тож реальна мусить назвати себе.
const realPct = (v) => `${pct(v)}${currency() === BOOK ? " реальних" : ""}`;

// У доларовій звітності головне число — вже реальне, а в таблиці позицій
// великим стоїть номінал самого паперу: без підпису ті самі ОВДП показували б
// 10,8 % і 16,8 % без жодного пояснення.
const afterDeval = (basis) => [basis, currency() === BOOK ? "" : "після знецінення гривні"]
  .filter(Boolean).join(" · ");

/** Подробиці під таблицею позицій: склад дохідності по видах, розріз по
 *  валютах і два числа про самі папери. Порожньо, коли розкладати нема чого.
 */
export function yieldDetailsHTML(ctx) {
  const s = ctx.summary || {};
  const body = yieldMixHTML(s) + currencyTilesHTML(s);
  if (!body) return "";
  const lag = (s.total_return || {}).fx_max_lag_days || 0;
  return `<div class="card">${disclosure("yield-more", "Докладніше про дохідність", `${body}
    ${s.total_return ? `<div class="sub-xs">«За фактом» вгорі рахується за курсом на дату кожного руху${
      lag > 0 ? `; найстаріший курс відстав на ${lag} ${plural(lag, "день", "дні", "днів")}` : ""}.</div>` : ""}`,
  "за видами й валютами")}</div>`;
}

/** Таблиця «з чого складається дохідність портфеля».
 *
 *  Навіщо вона є. Плитка вгорі показує ОДНЕ число й каже, по скількох
 *  грошах воно пораховане, — але не каже, чиї це гроші й чому решта поза
 *  ним. Доти відповіді не було ніде: чотири дохідності по видах показували
 *  ПО ОДНІЙ на сторінку, і поставити їх поруч не давав жоден екран.
 *
 *  Рядки покривають УВЕСЬ капітал, а не лише те, що заробляє. Саме в цьому
 *  сенс: сума стовпця «грн-екв.» дорівнює capital_uah за побудовою
 *  (state/capital.go), тож видно кожну гривню — і ту, що працює, і ту, що
 *  ні. Твердження «зважено по інвестованому» з обіцянки підпису стає
 *  рядком, який можна перевірити очима.
 *
 *  Резерв і цілі стоять із прочерком, а не з нулем. Нуль читався б як
 *  «заробляє нічого», тобто як вимір; прочерк каже «дохідності немає за
 *  природою» — та сама межа, що в kind_yield_real_pct, де резерву немає й
 *  бути не може.
 *
 *  Нічого не рахується тут: усі числа приходять готовими зі стану. Друга
 *  копія зважування в JS — рівно та помилка, проти якої існує
 *  state/capital.go. */
function yieldMixHTML(s) {
  const real = s.kind_yield_real_pct || {}, nom = s.kind_yield_pct || {};
  const rows = [];
  for (const k of ["bonds", "funds", "deposits", "npf"]) {
    const money = kindMoneyUAH(s, k) || 0;
    if (!money) continue;
    rows.push({ id: k, name: KIND_GROUP[k], money, real: real[k], nominal: nom[k] });
  }
  // Те, що поза числом, — окремими рядками й останніми: спершу те, що
  // працює, потім ціна спокою.
  if (s.reserve_uah > 0) {
    // Папери резерву — окремо: вони в зведеній дохідності, решта резерву — ні.
    const r = s.reserve || {}, papers = r.bonds_uah || 0;
    if (papers) {
      rows.push({ id: "reserve-bonds", name: "Резерв: папери", money: papers,
        real: r.bonds_yield_real_pct, nominal: r.bonds_yield_pct });
    }
    rows.push({ id: "reserve", name: papers ? "Резерв: решта" : KIND_GROUP.reserve,
      money: s.reserve_uah - papers, idle: true });
  }
  // Цілі накопичення — тієї ж природи, що й подушка: гроші в капіталі є,
  // дохідності в них немає. Без цього рядка обіцянка таблиці («сума стовпця
  // з грішми дорівнює капіталу») не сходилась рівно на цілі.
  if (s.goals_uah > 0) {
    rows.push({ id: "goals", name: KIND_GROUP.goals, money: s.goals_uah, idle: true });
  }
  if (!rows.length) return "";
  const total = rows.reduce((a, r) => a + r.money, 0);
  const sp = s.blended_yield_split;
  return `<h3 class="h-row">З чого складається дохідність ${infoBtn("yields")}</h3>
    <div class="note">Кожен рядок — гроші й те, що вони приносять. Сума стовпця
      з грішми дорівнює капіталу, тож видно й ту частину, яка не заробляє.</div>
    ${opsGrid({
    cols: [
      { key: "name", label: "Вид", cell: (r) => esc(r.name) },
      { key: "money", label: eq(), num: true, cls: "nowrap", cell: (r) => fmtUAH(r.money) },
      { key: "share", label: "Частка", num: true, prio: 3,
        cell: (r) => pct(total > 0 ? (r.money / total) * 100 : 0) },
      { key: "yield", label: "Дохідність", num: true,
        cell: (r) => (r.idle || r.real == null
          ? `<span class="muted">—</span>`
          : yieldPair(r.real, r.nominal)) },
    ],
    rows,
    caption: "Склад дохідності: вид, гроші, частка капіталу, дохідність",
  })}
    <div class="mb-lg">${s.blended_yield_base_uah > 0 ? `<div class="sub-xs">У «Дохідність портфеля» вгорі входять рядки з
      дохідністю. Решта або не заробляє за природою (готівка резерву, цілі), або її ставка
      застосунку невідома (вклад без заданої ставки).</div>` : ""}
    ${sp ? `<div class="sub-xs">З цих грошей <b>${fmtUAH(sp.measured_uah)}</b> уже заробили
      ${realPct(sp.measured_real_pct)} — це факт. Решта, <b>${fmtUAH(sp.promised_uah)}</b>, обіцяє
      ${realPct(sp.promised_real_pct)}: дохідність паперу до погашення й ставка вкладу відомі наперед.</div>` : ""}</div>`;
}

/** Рядок «зароблено X з N ₴ · обіцяно Y з M ₴» у плитці фондів.
 *
 *  Слова навмисно прості. Підпис «різні основи» поруч правильний і
 *  незрозумілий саме тому, що написаний мовою моделі: власник питав «чому
 *  тут так мало», дивлячись на 5.1%, і відповіді на екрані не було. Тепер
 *  видно, що 1.7% з тих грошей зароблено, а 14.2% лише обіцяно.
 *
 *  Відсотки тут РЕАЛЬНІ — ті самі, що дрібне число плитки, а не
 *  номінальне головне. Порожньо, коли розкладати нема чого: бекенд віддає
 *  split лише за наявності обох половин. */
function splitNote(sp) {
  if (!sp) return "";
  return `<div class="sub-xs muted">зароблено ${realPct(sp.measured_real_pct)} з
    ${fmtUAH(sp.measured_uah)} · обіцяно ${realPct(sp.promised_real_pct)} з
    ${fmtUAH(sp.promised_uah)}</div>`;
}

/** Розріз по валютах і два числа про самі папери.
 *
 *  ВАЛЮТНІ ПЛИТКИ ХОВАЮТЬСЯ, КОЛИ ВАЛЮТА ОДНА: тоді зведене число й валютне —
 *  ОДНЕ Й ТЕ САМЕ, бо згортати нема чого. Спіймано вживу на гривневому
 *  портфелі, де «Результат 63,28 ₴» і «Результат ₴ 63,28 ₴» стояли поруч двома
 *  плитками. Коли
 *  зведеного немає (курсу на дату якогось руху не знайшлось), валютний
 *  результат лишається: краще розріз, ніж порожньо. */
function currencyTilesHTML(s) {
  const py = s.portfolio_yield || {}, pyReal = s.portfolio_yield_real || {};
  const xr = s.xirr || {}, rz = s.realized || {};
  const curs = Object.keys(py), done = Object.keys(rz);
  const tiles = [
    ...curs.map((c) => tile(`ОВДП ${curSym(c)}`, pct(py[c]),
      yieldNote(pyReal[c], py[c], c === BOOK
        ? afterDeval("до погашення, від сплаченої ціни") : "до погашення, від сплаченої ціни"))),
    s.funds_yield_pct > 0 && tile("Фонди", pct(s.funds_yield_pct),
      `${yieldNote(s.funds_yield_real_pct, s.funds_yield_pct, afterDeval(s.funds_yield_basis))}
       ${splitNote(s.funds_yield_split)}`),
    ...(!s.total_return || done.length > 1 ? done : []).map((c) => {
      const r = rz[c];
      return xr[c] != null
        ? tile(`XIRR ${curSym(c)} ${infoBtn("xirr")}`, pct(xr[c], 2),
          `<div class="sub">${fmtCur(r.gain, c)} · ${pct(r.gain_pct, 2)} від вкладеного</div>
           <div class="sub-xs">номінальних, за фактом</div>`)
        : tile(`Результат ${curSym(c)} ${infoBtn("xirr")}`, fmtCur(r.gain, c),
          `<div class="sub">${pct(r.gain_pct, 2)} від вкладеного, НЕ в річних</div>
           <div class="sub-xs">річна ставка (XIRR) зʼявиться, коли гроші попрацюють
             ${r.min_days} днів у середньому — зараз ${r.money_days}</div>`);
    }),
    s.nominal_uah_eq > 0 && tile("Номінал паперів", fmtUAH(s.nominal_uah_eq)),
    s.deposits_uah > 0 && tile("Вклади", fmtUAH(s.deposits_uah),
      `<div class="sub">тіло діючих вкладів разом із нарахованими відсотками</div>`),
    s.reserve_uah > 0 && tile(`Резерв ${infoBtn("reserve")}`, fmtUAH(s.reserve_uah),
      `<div class="sub">не працює навмисно — саме тому доступний миттєво</div>`),
    s.accrued_uah > 0 && tile("Накопичений купон", fmtUAH(s.accrued_uah),
      `<div class="sub-xs">зароблено, ще не виплачено</div>`),
  ].filter(Boolean);
  return tiles.length ? `<div class="tiles flush pairs">${tiles.join("")}</div>` : "";
}

// ---------- структура й ризик ----------
// Відхилення від цілей за валютою й видом — у «Балансирі» (balancer.js).

// Де портфель зібраний надто щільно.
//
// Три виміри — три різні питання, і саме тому вони в одній картці, але
// окремими блоками: «що буде, якщо цей емітент не заплатить», «що буде,
// якщо ця установа зникне», «що буде, якщо саме того року ставки
// впадуть». Об'єднати їх в один список означало б поставити поруч числа
// з різними знаменниками.
const CONC_BLOCK = {
  isin: ["В одному папері", "% капіталу", "емітент не заплатить — скільки це коштує"],
  broker: ["В одній установі", "% капіталу", "брокер або банк зникне — скільки там лежить"],
  year: ["В одному році погашень", "% усіх погашень", "усе повернеться разом і піде за гіршою ставкою"],
};

export function concentrationCard(ctx) {
  const rows = (ctx.summary || {}).concentration || [];
  if (!rows.length) {
    return needsSetting(`Концентрація ${infoBtn("concentration")}`,
      "Ліміти концентрації не задані, а дефолтів у них немає навмисно: "
      + "«не більше 20% в один папір» — це порада, а застосунок їх не дає. "
      + "Задай свої в «Частках і межах» — і тут буде видно, де портфель до них підійшов.",
    routeFor("policy/strategy/main"));
  }
  // Підказка під рядком «—» (установу не вказано). Їх ДВІ, бо установа
  // живе у двох різних місцях. У лота, вкладу й операції фонду вона — поле
  // самого запису, і «впиши в цих записах» веде куди треба. У НПФ вона —
  // адміністратор, поле ДОВІДНИКА пенсійних фондів: «З рахунку» у формі
  // внеску в концентрації участі не бере, і з однією спільною підказкою
  // людина шукала поле у внесках, де його немає.
  //
  // Ознака «тут НПФ» береться з підпису рядка, який складає бекенд
  // (engine/state_builder.go: «НПФ «назва» (адміністратор)», складники через
  // кому). Окремого поля в документі стану під це немає навмисно: воно
  // потрібне одному рядку однієї картки, а документ читає ще й HA. Зміниш
  // той текст — зміни й цей розбір.
  const unnamedHintHTML = (label) => {
    const parts = String(label || "").replace(/^[^:]*:\s*/, "").split(", ").filter(Boolean);
    const npf = parts.filter((p) => p.startsWith("НПФ «")).length;
    const other = npf < parts.length || !parts.length;
    return `<div class="sub-xs">${
      other ? "впиши установу в цих записах — і гроші стануть під неї" : ""}${
      other && npf ? ". " : ""}${
      npf ? `${other ? "Для НПФ установа" : "установа НПФ"} — адміністратор: він задається в <a class="lnk"
        href="${routeFor("settings/refs/main")}">довіднику пенсійних фондів</a>` : ""}</div>`;
  };
  const blocks = Object.keys(CONC_BLOCK).map((dim) => {
    const list = rows.filter((r) => r.dimension === dim);
    if (!list.length) return "";
    const [title, unit, why] = CONC_BLOCK[dim];
    // Ліміт — з рядка з ключем: у готівки (порожній ключ) його немає.
    const limit = (list.find((r) => r.key) || list[0]).limit_pct;
    const items = list.map((r) => {
      // Готівка, сейф — гроші без установи. Рядок є, щоб частки давали
      // 100% і було видно, куди ділась решта; смуги немає, бо немає
      // ліміту, до якого вона росла б (контракт: порожній ключ).
      if (!r.key) {
        return `<div class="mb-sm"><div class="kv muted">
          <span>${esc(r.label)}</span>
          <span><b>${r.share_pct}%</b> ${fmtUAH(r.amount_uah)}</span>
        </div><div class="sub-xs">за ними немає установи, яка могла б зникнути, — ліміт не застосовний</div></div>`;
      }
      const over = r.over_uah > 0;
      // Нуль на нуль давав NaN у ширині смуги.
      const den = Math.max(limit, r.share_pct);
      const bar = den > 0 ? Math.min(100, (r.share_pct / den) * 100) : 0;
      // Ключ поруч із назвою корисний для облігації (ISIN — те, що шукають
      // у брокера), але для фонду він лише повторює назву: ключ там —
      // службовий «fund:Назва».
      // Рядок «—» (установу не вказано) підписаний тим, ЩО в ньому лежить, —
      // ключ-прочерк поруч із таким підписом нічого не додає.
      const showKey = r.label && r.key !== "—" && !r.key.endsWith(r.label);
      return `<div class="mb-sm">
        <div class="kv">
          <span>${esc(r.label || r.key)}${showKey ? ` <span class="muted">${esc(r.key)}</span>` : ""}</span>
          <span${over ? ` class="t-warn"` : ""}><b>${r.share_pct}%</b>
            <span class="muted">${fmtUAH(r.amount_uah)}</span></span>
        </div>
        <div class="progress mt-xs"><span style="--oi-fill:${bar}%;--oi-c:${
          over ? "var(--oi-warn)" : "var(--oi-info)"}"></span></div>
        ${over ? `<div class="sub-xs t-warn">понад ліміт на ${fmtUAH(r.over_uah)}</div>` : ""}
        ${r.key === "—" ? unnamedHintHTML(r.label) : ""}
      </div>`;
    }).join("");
    // Підпису «Резерв сюди не входить» тут більше немає (0069): резерв і
    // цілі з установою стоять за нею, а готівка — рядком вище. Підпис ще й
    // завищував суму — брав увесь резерв, хоча резервні вклади вже були
    // пораховані під своїм банком.
    return `<div class="mb-lg">
      <div class="mb-sm"><b>${title}</b> — ліміт ${limit}${
        unit === "% капіталу" ? "% капіталу" : "% усіх погашень"}
        <span class="muted">· ${why}</span></div>
      ${items}</div>`;
  }).join("");
  const broken = rows.filter((r) => r.over_uah > 0).length;
  return `<div class="card"><h2 class="h-row">Концентрація ${infoBtn("concentration")}</h2>
    <div class="note">${broken
      ? `Перевищено лімітів: <b>${broken}</b>.`
      : "Усі задані ліміти витримані."}
      Це спостереження, а не заборона: поради від нього не зникають і нічого
      не ховається. Ліміт міг бути порушений із причин, яких застосунок не знає.</div>
    ${blocks}</div>`;
}

// Картки «А якби просто долари» тут більше немає, і ось чому.
//
// Вона ставила правильне питання й відповідала на нього одним суперником
// і без кривої. Тепер це рядок «Ціни моїх рішень» (views/rivals.js), де
// поруч стоять гривня, євро й ринкова ОВДП, а гроші міряються двома
// рівнями. Число не змінилось джерелом: віха «Обіграв просто долари»
// бере його з того самого рушія, тож двох рахунків одного числа немає.

/** Ретроспектива помічника: чи слухаюсь і чи справдилось.
 *
 *  Стоїть у «Порівнянні» поруч із «а якби просто долари» не випадково: там
 *  уже живе питання «а якби інакше», і це його продовження. Тільки
 *  бенчмарк порівнює з нічогонеробленням, а це — з тим, що радив сам
 *  застосунок.
 *
 *  ЗВЕДЕННЯ МОВЧИТЬ, ДОКИ РІШЕНЬ МАЛО, і поріг приходить із бекенда
 *  (min_rows), а не вписаний тут: різниця в кілька десятих п.п. на трьох
 *  рішеннях — шум, за яким міняють режим рейтингу. Друга копія порога в
 *  браузері розійшлася б із першою мовчки.
 *
 *  Жодної арифметики (CLAUDE.md §5): і втрачені п.п., і середні по
 *  режимах приходять готовими з /api/decisions. */
export function decisionsCard(ctx, d) {
  const rows = (d && d.rows) || [];
  if (!rows.length) return "";
  const sum = d.summary;
  const hint = sum ? `${sum.followed}/${sum.count}` : "";
  return `<div class="card">${disclosure("decisions", "Чи працює те, що радить помічник", `
    ${sum ? decisionsSummaryHTML(sum) : `<div class="note">Зведення з'явиться,
      коли рішень набереться ${d.min_rows}: на кількох рядках різниця в
      десяті відсоткового пункта — це шум, а не висновок.</div>`}
    ${opsGrid({
    cols: [
      { key: "date", label: "Коли", cell: (r) => esc(r.made_on) },
      { key: "what", label: "Що взяв",
        cell: (r) => `${kindPill(r.kind)} ${esc(r.ref)}` },
      // «Чому» — нотатка операції, переписана в журнал у момент рішення.
      // Через рік це єдине, що каже, ЩО ти тоді думав, а не лише що зробив.
      { key: "note", label: "Чому", prio: 3,
        cell: (r) => (r.note ? `<span class="muted">${esc(r.note)}</span>` : "—") },
      { key: "amount", label: "Сума", num: true, prio: 2,
        cell: (r) => (r.amount && r.amount.amount
          ? fmtCur(Number(r.amount.amount), curSym(r.amount.currency)) : "—") },
      { key: "promised", label: "Обіцяли", num: true,
        cell: (r) => (r.rank_pos ? pct(r.promised_pct) : "—") },
      { key: "actual", label: "За фактом", num: true,
        cell: (r) => (r.basis === "за фактом виплат"
          ? pct(r.actual_pct)
          : `<span class="muted">${esc(r.basis || "—")}</span>`) },
      { key: "drift", label: "Розхід", num: true, prio: 2,
        cell: (r) => (r.basis === "за фактом виплат"
          ? `<span class="${r.drift_pp >= 0 ? "t-ok" : "t-danger"}">${pp(r.drift_pp)}</span>`
          : "—") },
      { key: "rank", label: "Рядок", num: true, prio: 3,
        cell: (r) => (r.rank_pos ? String(r.rank_pos) : "—") },
      { key: "vstop", label: "Замість", prio: 3,
        cell: (r) => (r.top_label
          ? `<span class="muted">${esc(r.top_label)} · ${pp(r.vs_top_pp)}</span>`
          : "—") },
    ],
    rows,
    caption: "Журнал рішень: дата, що взяв, сума, обіцяна дохідність, за фактом, розходження, рядок рейтингу, чим знехтував",
  })}
    <div class="muted fine">«За фактом» рахується лише для облігацій: рішення про папір
      стає одним лотом, чиї потоки відокремлені від решти портфеля. Операція фонду не
      відокремлюється (позиція — сальдо журналу), а вклад і НПФ факту не потребують —
      там обіцянка і є фактом за побудовою. Ставка зʼявляється не одразу: доки гроші не
      пролежали достатньо, річна дохідність нічого не означає.
      <br>«Замість» показує, що стояло верхнім рядком і наскільки твій вибір дохідніший
      за нього. Відʼємне число — не помилка: у режимі «план» рейтинг зважує дохідність
      разом із дефіцитом до цілі, тож верхнім цілком законно стоїть менш дохідний рядок,
      який зрушує портфель до політики.</div>`, hint)}</div>`;
}

// Зведення трьома реченнями, а не плитками: тут кожне число має сенс лише
// разом зі своїм знаменником («9 з 12»), а плитка показує чисельник
// великим і знаменник дрібним — тобто наголошує рівно не те.
function decisionsSummaryHTML(s) {
  const modes = (s.by_mode || []).filter((m) => m.mode).map((m) =>
    `<div class="pv-row"><span class="muted">режим «${esc(m.mode)}»</span>
      <span>${m.followed}/${m.count} за верхнім рядком${m.measured
  ? ` · розхід ${pp(m.drift_pp_avg)}` : ""}</span></div>`).join("");
  return `<div class="mb-lg">
    <div class="pv-row"><span class="muted">Узяв верхній рядок</span>
      <span><b>${s.followed}</b> із ${s.count}</span></div>
    ${s.vs_top_pp_avg
    ? `<div class="pv-row"><span class="muted">Коли брав не верхній — різниця дохідності</span>
        <span>${pp(s.vs_top_pp_avg)}</span></div>` : ""}
    ${s.measured
    ? `<div class="pv-row"><span class="muted">Обіцянка проти факту (${s.measured})</span>
        <span class="${s.drift_pp_avg >= 0 ? "t-ok" : "t-danger"}">${pp(s.drift_pp_avg)}</span></div>`
    : ""}
    ${s.reserve_count
    ? `<div class="pv-row"><span class="muted">Рухів у резерв (${s.reserve_count}) — доступне тоді давало</span>
        <span>${pct(s.reserve_forgone_pct_avg, 2)}</span></div>
      <div class="sub-xs">Це НЕ втрачене. Резерв тримають, щоб не продавати папір у
        поганий місяць, і в рядки вище він не входить: верхнім рядком рейтингу він
        не стоїть ніколи, тож у частці «взяв верхній» кожен його рух читався б як
        порушення дисципліни.</div>` : ""}
    ${s.goal_count
    ? `<div class="pv-row"><span class="muted">Рухів у цілі (${s.goal_count}) — доступне тоді давало</span>
        <span>${pct(s.goal_forgone_pct_avg, 2)}</span></div>
      <div class="sub-xs">Так само НЕ втрачене й так само поза рядками вище — але
        окремо від резерву: на авто збирають, ЩОБ його купити, а резерв тримають, щоб
        не чіпати. Одне число на двох сховало б, скільки з відкладеного піде назад
        у життя, а скільки лишиться лежати.</div>` : ""}
    ${modes}
  </div>`;
}

// Коли гроші стають доступні. Питання не про дохідність, а про те, що
// робити, коли вони раптом знадобились, — і воно в Україні не
// теоретичне.
//
// ГОЛОВНЕ ЧИСЛО ТУТ — «ПІД РУКОЮ»: резерв і відкладене під цілі.
// Рахунку брокера в ньому немає з ревізії 2026-10-03 — залишків рахунків
// застосунок більше не веде.
//
// Це саме про доступність, а не про дозвіл: картка не каже, що подушку
// МОЖНА витратити, — вона каже, що діставати її нізвідки не треба.
export function liquidityCard(ctx) {
  const l = (ctx.summary || {}).liquidity;
  if (!l) return "";
  const reserve = l.reserve_uah || 0, goals = l.goals_uah || 0;
  const avail = l.available_now_uah || 0;
  const sub = (t) => `<div class="sub">${t}</div>`;
  const hint = fmtUAH(avail);
  return `<div class="card">${disclosure("liquidity", "Ліквідність", `
    <div class="tiles flush">
      ${tile("Під рукою", fmtUAH(avail),
        // Розкладка під числом обов'язкова: сума, яку нема з чого
        // зібрати, читається як помилка застосунку.
        `${reserve > 0 ? sub(`резерв ${fmtUAH(reserve)}`) : ""}
         ${goals > 0 ? sub(`під цілі ${fmtUAH(goals)}`) : ""}`, { hero: true })}
      ${tile("За 30 днів", fmtUAH(l.in_30_uah), sub("разом із виплатами"))}
      ${tile("За 90 днів", fmtUAH(l.in_90_uah), sub("разом із виплатами"))}
      ${l.locked_uah > 0 ? tile("Замкнено", fmtUAH(l.locked_uah),
        // Пенсійна частина — ОКРЕМИМ рядком, і без неї плитка вводила б в
        // оману найгучніше саме там, де замкненого найбільше:
        // unlock_date бере НАЙБЛИЖЧУ дату, тобто вклад, а гроші в НПФ
        // недоступні до пенсійного віку. «Замкнено 1.4 млн, найближче
        // відкриється 2027-03» — формально правда й повна неправда по суті.
        //
        // Подушка — таким самим підрядком і з того ж міркування: рунга
        // лишається в спільному числі (для «коли звільниться» вклад є
        // вклад), але без підпису картка мовчала б про те, що частина
        // замкненого — власні аварійні гроші, які просто ще не дозріли.
        `${l.locked_npf_uah > 0
          ? sub(`з них у НПФ ${fmtUAH(l.locked_npf_uah)} — до пенсійного віку`) : ""}
         ${l.locked_reserve_uah > 0
          ? sub(`з них резерв ${fmtUAH(l.locked_reserve_uah)} — резервні вклади`) : ""}
         ${l.unlock_date ? sub(`найближче відкриється ${esc(l.unlock_date)}`) : ""}`) : ""}
      ${l.breakable_uah > 0 ? tile("Можна забрати достроково", fmtUAH(l.breakable_uah),
        // ОКРЕМА плитка, а не рядок під «Замкнено», бо це інше твердження,
        // а не відтінок того самого. Строковий вклад в Україні
        // безвідкличний за замовчуванням — дострокове повернення можливе
        // лише там, де це прямо в договорі, — і доти застосунок вважав
        // таким КОЖЕН вклад. Тепер він розрізняє, і зсипати обидва в одне
        // число означало б казати «цього не дістати» про гроші, які
        // дістати можна.
        `${sub("відкличні вклади: тіло повернуть, відсотки згорять")}
         ${l.breakable_reserve_uah > 0
          ? sub(`з них резерв ${fmtUAH(l.breakable_reserve_uah)}`) : ""}`) : ""}
    </div>
    <div class="muted fine">«Під рукою» — резерв і відкладене під цілі разом: усе, що
      не треба нізвідки діставати. Це про ДОСТУПНІСТЬ, а не про дозвіл витрачати — резерв
      тут не стає купівельною спроможністю й у поради «що купити» не входить. Залишків
      рахунків брокерів застосунок не веде, тож їх тут немає.<br><br>
      Вікна накопичувальні: «за 90 днів» уже містить «за 30». До «під рукою» вони додають
      купони, погашення й тіла вкладів, що гасяться у вікні.
      «Замкнено» — тіла БЕЗВІДКЛИЧНИХ вкладів зі строком далі й пенсійні активи: ні того, ні
      того не дістати ніяк. «Можна забрати достроково» — вклади, чий договір це дозволяє: тіло
      повернуть, відсотки згорять. Скільки саме коштує розірвання, тут не сказано навмисно —
      штрафну ставку знає банк, і вигадане число поруч зі справжнім знецінило б обидва.
      За замовчуванням строковий вклад в Україні безвідкличний, тож позначку «відкличний»
      ставлять на самому вкладі за договором. Резервні вклади проходять ці дві плитки
      звичайними строковими й позначені підрядком — коли саме дозріє наступна рунга,
      каже сходинка доступу в картці резерву. Вклади, відкриті під ціль, теж тут, а не
      «під рукою».<br><br>
      <b>Облігації сюди не входять.</b> Продати їх на вторинному ринку можна, але застосунок не
      моделює ринкової ціни — вигадане число тут було б гірше за чесну відсутність.</div>`,
    hint)}</div>`;
}

// Ставки б'ють по портфелю двічі, і це різні удари. Ціною — лише по
// ОВДП, бо тільки вони переоцінюються на вторинному ринку. Строком — по
// ОВДП і вкладах разом: обидва гасяться, і повернуті гроші доведеться
// вкладати заново за ставкою, якої сьогодні ніхто не знає. Фонди не
// беруть участі в жодному: сертифікат не гаситься й ціни від ставки
// напряму не має.
export function rateRiskCard(ctx) {
  const rr = ctx.summary && ctx.summary.rate_risk;
  if (!rr || (!rr.duration_years && !rr.reinvest_years)) return "";

  // Знак і тон — поруч, бо обидва читають одне й те саме число: плюс
  // зелений, мінус червоний. Доти вони жили всередині map'а рядків.
  const sgn = (v) => (v > 0 ? "+" : "");
  const tone = (x) => (x.change_pct >= 0 ? "t-ok" : "t-danger");

  const priceBlock = rr.duration_years ? `
    <h4>Чутливість ціни · лише ОВДП</h4>
    <div class="tiles flush">
      <div class="tile"><div class="lbl">Дюрація (Маколея)</div><div class="val">${rr.duration_years} р.</div></div>
      <div class="tile"><div class="lbl">Модифікована</div><div class="val">${rr.modified_dur}</div></div>
      <div class="tile"><div class="lbl">Приведена вартість</div><div class="val">${fmtUAH(rr.pv_uah)}</div></div>
    </div>
    ${opsGrid({
    cols: [
      { key: "delta", label: "Зміна ставок",
        cell: (x) => `${sgn(x.delta_pp)}${x.delta_pp} п.п.` },
      { key: "change_pct", label: "Вартість", num: true,
        cell: (x) => `<span class="${tone(x)}">${sgn(x.change_pct)}${x.change_pct}%</span>` },
      { key: "change_uah", label: "У грошах", num: true,
        cell: (x) => `<span class="${tone(x)}">${sgn(x.change_uah)}${fmtUAH(x.change_uah)}</span>` },
    ],
    rows: rr.scenarios || [],
    caption: "Чутливість ціни ОВДП до зміни ставок: зсув, зміна вартості у відсотках і в грошах",
  })}
    <div class="muted mt-sm fine">Модифікована дюрація показує, на скільки %
      змінюється ціна паперів при зміні ставок на 1 п.п. <b>Тримаєш до погашення — просадка лише
      паперова</b>: ризик реалізується при продажі на вторинці. Вклади сюди не входять — переоцінити
      їх нікуди, сума погашення записана в договорі.
      <br>Оцінка ЛІНІЙНА: справжня крива ціни трохи вигнута, тож на великих зсувах падіння
      насправді менше за показане, а зростання більше. На ±1 п.п. різниця мала, на ±2 —
      кілька десятих відсотка.</div>` : "";

  const reinvestBlock = rr.reinvest_years ? `
    <h4${priceBlock ? ` class="mt-lg"` : ""}>Строк до перевкладення · ОВДП і вклади</h4>
    <div class="tiles flush">
      <div class="tile"><div class="lbl">Середній строк</div><div class="val">${rr.reinvest_years} р.</div>
        <div class="sub">поки гроші повернуться</div></div>
      <div class="tile"><div class="lbl">Повернеться всього</div><div class="val">${fmtUAH(rr.returning_uah)}</div>
        <div class="sub">тіло + відсотки, ${eq()}</div></div>
      <div class="tile"><div class="lbl">З них за 12 міс.</div><div class="val">${fmtUAH(rr.reinvest_soon_uah)}</div>
        <div class="sub">перевкладати за новою ставкою</div></div>
    </div>
    <div class="muted fine">Це ризик протилежного знаку: якщо ставки ПАДАЮТЬ, папери
      дорожчають, але повернуті гроші доведеться вкладати дешевше. Чим коротший середній строк, тим
      швидше портфель переїде на нові ставки — вгору чи вниз.</div>` : "";

  // Згорнутий: сюди звертаються раз на кілька місяців, а місця блок
  // займає більше за таблицю позицій.
  const hint = rr.duration_years
    ? `дюрація ${rr.duration_years} р.`
    : `перевкладення через ${rr.reinvest_years} р.`;
  return `<div class="card">${disclosure("risk", "Ризик ставок",
    priceBlock + reinvestBlock, hint)}</div>`;
}

// Драбина: спершу стовпчики, під ними числа з розбивкою по валютах.
// Разом, а не двома картками: графік показує ФОРМУ (де діри, де горб),
// таблиця — суми, і одне без одного відповідає лише на пів питання.
//
// Суми в таблиці РІДНІ: гривню тут бекенд навмисно не перекладає
// (state.LadderRow), тож знак ставить колонка, а не валюта звітності, — інакше
// 69 000 ₴ у доларовому вигляді читались як 69 000 $. Смужок при числах
// немає з тієї ж причини: в одному масштабі 500 $ поруч із 69 000 ₴ були
// ниткою, а форму в одній валюті вже показує графік.
export function ladderTableHTML(ctx) {
  const lad = (ctx.summary || {}).ladder || [];
  const sums = CURRENCIES.map((c) => [c, c.toLowerCase()])
    .filter(([, k]) => lad.some((r) => r[k]))
    .map(([c, k]) => ({ key: k, label: c, num: true, cell: (r) => (r[k] ? fmtCur(r[k], c) : "—") }));
  return `<div class="card">
    <h2 class="h-row">Коли повертаються гроші ${infoBtn("ladder")}</h2>
    <div class="sub">Скільки капіталу повертається за роками — номінал ОВДП і тіло вкладів разом;
      у таблиці кожна валюта окремо. Фонди не входять: сертифікат не гаситься.</div>
    ${ladderBarsHTML(ctx)}
    ${opsGrid({
    cols: [
      { key: "year", label: "Рік", cell: (r) => String(r.year) },
      ...sums,
    ],
    rows: lad,
    caption: "Драбина погашень по роках: скільки повертається в кожній валюті",
  }) || empty("Драбини ще немає",
    "Драбина показує, скільки повертається кожного року. Вона будується з погашень, тож з'явиться разом із першим папером.",
    { href: routeFor("buy"), label: "Записати покупку" })}
  </div>`;
}


// ---------- історія ----------



// ---------- крива первинного ринку ----------

// Під скільки Мінфін розміщує ОВДП на кожен строк — єдиний зовнішній
// орієнтир у застосунку. Доти дохідність портфеля не порівнювалась ні з
// чим, і питання «13.4% — це нормально?» не мало відповіді взагалі.
//
// Живе в «Портфелі», а не на «Огляді»: «Огляд» відповідає на «що робити
// зараз», а це контекст — із чим порівняти те, що вже маєш.
//
// Один графік НА ВАЛЮТУ. Гривня стоїть біля 16%, долар біля 3%: на
// спільній осі валютна крива лягла б пласкою смужкою по нулю, і саме та
// крива, заради якої дивишся, стала б нечитанною.
//
// Числа тут — дохідність РОЗМІЩЕННЯ: середньозважена ставка, прийнята
// первинними дилерами в дилерських обсягах того дня. Те, що заплатиш у
// брокера, буде іншим, і картка каже це вголос.
export function marketCurveCard(ctx, curve) {
  const rows = (curve || []).filter((r) => r.pct > 0);
  if (!rows.length) return "";
  const byCur = new Map();
  for (const r of rows) {
    if (!byCur.has(r.currency)) byCur.set(r.currency, []);
    byCur.get(r.currency).push(r);
  }
  // Обставини найсвіжішого аукціону цієї валюти: як його брали.
  //
  // Формулювання несуче. Це факти ПРО АУКЦІОН, а не про твій папір:
  // «попит» — скільки просили проти скільки взяли, «прийняті заявки» —
  // смуга, у якій зійшлись дилери. Жодне з них не є ціною, і слова
  // «коштує» тут бути не повинно.
  // Обсяги аукціону — це мільйони й мільярди, і копійки в них лише
  // заважають: «1 000 000 000,00 ₴» довше читати, ніж «1,0 млрд ₴», а
  // точність тут нічого не вирішує. Спільний compact() не підходить —
  // він знає лише «М» і на мільярді дав би «5000,0М».
  const volume = (v, cur) => {
    const s = v >= 1e9 ? `${(v / 1e9).toFixed(1)} млрд`
      : v >= 1e6 ? `${(v / 1e6).toFixed(1)} млн`
        : Math.round(v).toLocaleString("uk");
    return `${s.replace(".", ",")} ${curSym(cur)}`;
  };
  const context = (r) => {
    const bits = [];
    if (r.demand > 0) bits.push(`попит ${r.demand.toFixed(1)}×`);
    if (r.min_pct > 0 && r.max_pct > 0 && r.max_pct > r.min_pct) {
      bits.push(`прийняті заявки ${pct(r.min_pct)}–${pct(r.max_pct)}`);
    }
    if (r.sold > 0) bits.push(`розміщено ${volume(r.sold, r.currency)}`);
    return bits.join(" · ");
  };
  const blocks = [...byCur.entries()].map(([c, list]) => {
    const hasPrev = list.some((r) => r.prev_pct > 0);
    const groups = list.map((r) => ({ label: r.bucket, a: r.pct, b: r.prev_pct || 0 }));
    const fresh = list.reduce((a, b) => (a.date > b.date ? a : b));
    const ctxLine = context(fresh);
    return `<div class="card"><h4>${esc(curSym(c))} ${esc(c)}</h4>
      ${fluid((w, h) => svgGrouped(groups, { W: w, H: h }))}
      ${legend([
        { color: "var(--oi-series-invested)", label: "зараз" },
        hasPrev && { color: "var(--oi-series-neutral)", label: "рік тому" },
      ])}
      <div class="sub-xs">останнє розміщення ${esc(dayMonth(fresh.date))}${
        ctxLine ? ` · ${esc(ctxLine)}` : ""}</div></div>`;
  }).join("");
  return `<div class="card"><h2 class="h-row">Скільки платить ринок ${infoBtn("market")}</h2>
    <div class="sub">Дохідність, під яку Мінфін РОЗМІЩУЄ ОВДП на аукціоні, за строками.
      Це те, з чим можна порівняти власну дохідність портфеля вище — більше в застосунку
      порівнювати нема з чим. Але це ставка первинних дилерів у дилерських обсягах:
      у брокера ціна інша, і дохідність теж.</div>
    <div class="chart-grid">${blocks}</div></div>`;
}
