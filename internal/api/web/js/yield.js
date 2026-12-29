/** Ставка на екрані: номінальна головним числом, реальна поруч, розклад
 *  по кліку.
 *
 *  ЩО ЗМІНИЛОСЬ І ЧОМУ. Доти головним числом скрізь стояла РЕАЛЬНА
 *  дохідність. Вона похідна: валова ставка мінус податок мінус
 *  знецінення, — і жоден із цих кроків ніде не показувався. Людина
 *  бачила «4.2%» там, де в договорі написано 16%, і мусила вірити.
 *  Тепер головне число — те, що справді написано в договорі чи довіднику,
 *  а реальна стоїть поруч дрібним і пояснюється на клік.
 *
 *  ПОРЯДОК У СПИСКАХ ВІД ЦЬОГО НЕ ЗМІНИВСЯ: сортує далі бекенд і далі за
 *  реальною. Показ і порядок — різні питання, і плутати їх не можна:
 *  гривневий вклад під 16% номінальних стоїть нижче за валютний папір
 *  під 4.5% саме тому, що після знецінення все навпаки.
 *
 *  ОДИН КОМПОНЕНТ НА ВІСІМ ЕКРАНІВ. Спільного компонента дохідності доти
 *  не існувало взагалі: yieldTile був локальним замиканням в
 *  instrument-view.js, yieldTilesHTML — окремою функцією в risk.js, а
 *  решта екранів малювала число руками. Через це «реальна» на одному
 *  екрані означала не зовсім те, що на сусідньому, і сказати, чим саме
 *  вони різняться, було ніде.
 *
 *  Розклад малюється у ВЖЕ НАЯВНИЙ <dialog id="infoPop">, той самий, що
 *  й кнопки «i». Другий діалог довелося б навчити пастці фокуса, Escape
 *  і поверненню фокуса заново — усе це вже зроблено в bindInfo, разом із
 *  обходом того, що всередині shadow root подія `cancel` не настає. */

import { esc, pct, pp, REAL_FX } from "./format.js";
import { BOOK } from "./currency.js";

/** Дані розкладу їдуть в атрибуті самі, а не через модульну мапу з
 *  ключами: рядки перемальовуються від кожного оновлення, і мапа
 *  пережила б свої кнопки. Обсяг тут — десяток чисел. */
const packRate = (r) => encodeURIComponent(JSON.stringify(r));

/** Клітинка ставки. `parts` — обʼєкт rate_parts із бекенда; без нього
 *  малюється саме те, що прийшло, без вигаданих складників. */
export function yieldCell(parts, { real, nominal, bare = false } = {}) {
  const n = parts ? parts.net_pct : nominal;
  const r = parts ? parts.real_fx_pct : real;
  const num = `<b class="yld-n">${pct(n)}</b>`;
  if (!parts) return `<span class="yld">${num}</span>`;
  // bare — лише число, без другого рядка. Для тих місць, де реальна вже
  // стоїть СУСІДНЬОЮ КОЛОНКОЮ (черга погашення): повторити її під числом
  // означало б написати те саме двічі в одному рядку таблиці.
  //
  // І без другого рядка, коли лінійки збіглись: у валюті звітності ≠
  // гривні бекенд віддає одну лінійку (номінал = реальна), і підпис
  // «реальних» під тим самим числом був би повтором.
  const sub = bare || r === n ? "" : `<span class="yld-r">${pct(r)} ${REAL_FX}</span>`;
  return `<button type="button" class="yld" data-rate="${packRate(parts)}"
    title="З чого складається ця ставка">${num}${sub}</button>`;
}

const row = (k, v) => `<div class="kv"><span>${k}</span><span>${v}</span></div>`;

/** Крок між двома ставками — зі знаком: він або знімає, або додає. */
const step = (k, v) => row(k, `${v < 0 ? "−" : "+"}${pp(Math.abs(v), 2)}`);

/** Розклад однієї ставки. Порядок рядків — це порядок відрахувань, і
 *  саме він пояснює число: від того, що пообіцяно, до того, що лишається.
 *
 *  Крок, якого не було, не малюється, а намальовані складаються від першого
 *  числа до останнього — самі пункти рахує бекенд (rate_breakdown.go).
 *  Валютна ставка знецінення гривні не втрачає, тож під нею цього рядка
 *  немає; у другій лінійці, проти цін, воно є, але з плюсом. */
export function rateHTML(p) {
  const inBook = p.currency === BOOK;
  const out = [];
  if (p.tax_pct || p.compound_pp) {
    out.push(row("Ставка до податку", pct(p.gross_pct, 2)));
    if (p.tax_pct) out.push(step("Податок", -p.tax_pct));
    if (p.compound_pp) out.push(step("Перерахунок у річну — за датами виплат", p.compound_pp));
  }
  out.push(row("<b>Номінальна</b>", `<b>${pct(p.net_pct, 2)}</b>`));
  const deval = `Знецінення гривні, ${pct(p.devaluation_pct, 2)} на рік`;
  const byDollar = inBook && p.devaluation_pp;
  if (byDollar) {
    out.push(`<hr class="sep">`);
    out.push(step(deval, p.devaluation_pp));
    out.push(row("<b>Реальна проти долара</b>", `<b>${pct(p.real_fx_pct, 2)}</b>`));
  }
  if (p.inflation_pct != null) {
    out.push(`<hr class="sep">`);
    // Друга лінійка теж від номінальної, а не від «проти долара» над нею.
    if (byDollar) out.push(row("Номінальна", pct(p.net_pct, 2)));
    else if (p.devaluation_pp) out.push(step(deval, p.devaluation_pp));
    out.push(step(`Інфляція, ${pct(p.inflation_pct, 2)} на рік (ІСЦ НБУ)`, p.inflation_pp || 0));
    out.push(row("<b>Реальна проти цін</b>", `<b>${pct(p.real_cpi_pct, 2)}</b>`));
  }
  const notes = [];
  const note = (t) => notes.push(`<p class="sub-xs">${t}</p>`);
  if (p.basis) note(`Основа: ${esc(p.basis)}.`);
  if (inBook && -p.devaluation_pp > p.devaluation_pct) {
    note("Знецінення діє й на самі відсотки, тому знімає більше пунктів, ніж його річний темп.");
  }
  if (!inBook) {
    note(`Ставка вже у валюті, тож знецінення гривні її не зменшує: за нею й порядок у списках.${
      p.inflation_pct == null ? "" : ` Щоб порівняти її з цінами, вона спершу перерахована
      в гривню: гроші прийдуть у ${esc(p.currency)}, а витрачати їх тут.`}`);
  } else if (p.inflation_pct != null) {
    note(`Дві реальні <b>не складаються</b>: це дві лінійки, а не два відрахування. Перша каже,
      скільки доларів купить результат, друга — скільки товарів. Порядок у списках рахується
      за першою.`);
  }
  return out.join("") + notes.join("");
}

/** Делегований обробник, як bindInfo. Кличеться раз на оболонку. */
export function bindYield(root) {
  root.addEventListener("click", (e) => {
    const btn = e.target.closest && e.target.closest("[data-rate]");
    if (!btn) return;
    const pop = root.getElementById("infoPop");
    if (!pop) return;
    let parts;
    try {
      parts = JSON.parse(decodeURIComponent(btn.dataset.rate));
    } catch {
      return;
    }
    pop.querySelector(".box").innerHTML =
      `<button class="x" data-closeinfo aria-label="Закрити">×</button>` +
      `<h4 id="infoPopTitle">Звідки ця ставка</h4>${rateHTML(parts)}`;
    pop.showModal();
  });
}
