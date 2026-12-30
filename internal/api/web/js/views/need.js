// «Потрібні гроші»: сума й дата → звідки їх найдешевше дістати.
//
// Усі числа й порядок — з сервера (GET /api/need, engine/need.go): там же
// записано, що таке ціна і чому резерв іде першим. Повзунок щоразу питає
// знову: папери неподільні, вклади рвуться цілком, і домалювати це в браузері
// не вийде.
//
// Стоїть над «Якщо зникне дохід», а не окремою панеллю: черга виходу там та
// сама, лише питання інше — не «на скільки вистачить», а «звідки взяти».
//
// Нічого не зберігається. Введена ціна викупу живе, доки відкрита сторінка:
// котирування діє годину.

import { esc, uah0, uah2, money as moneyText, pct, dayMonth, today } from "../format.js";
import { tile, empty } from "../components.js";
import { opsGrid } from "../grid.js";
import { disclosure, wireDisclosures } from "../disclosure.js";
import { range, money, date } from "../fields.js";
import { infoBtn } from "../info.js";
import { currency } from "../currency.js";
import { current } from "../portfolio.js";

let data = null;
let root = null;
let ctx = null;
let amount = null; // null — типова сума з сервера
let by = "";
let bids = new Map(); // «ISIN|брокер» → ціна
let scope = "";
let timer = 0;
let asked = 0;

const parse = (v) => Number(String(v).replace(/\s/g, "").replace(",", "."));
const bidKey = (r) => `${r.name}|${r.broker || ""}`;

function query() {
  const q = new URLSearchParams({ currency: currency() });
  if (amount != null) q.set("amount", String(amount));
  if (by) q.set("by", by);
  bids.forEach((v, k) => q.append("bid", `${k}=${v}`));
  return `need?${q}`;
}

const INFLOW = { coupon: "Купони", redemption: "Погашення ОВДП", deposit: "Вклади", dividend: "Дивіденди фондів" };

const NAME = {
  inflow: (r) => `${INFLOW[r.name]} до дати`,
  reserve: () => "Резерв: готівка",
  reserve_bond: (r) => `Резерв · ${esc(r.name)}`,
  goal: (r) => `Ціль «${esc(r.name)}»`,
  deposit: (r) => `Вклад${r.name ? " · " + esc(r.name) : ""}`,
  bond: (r) => esc(r.name),
  fund: (r) => `Фонд · ${esc(r.name)}`,
};

const SPREAD = {
  sales: (r) => `спред ${pct(r.spread_pct)} — з твоїх продажів`,
  default: (r) => `спред ${pct(r.spread_pct)} — припущення`,
  none: () => "без спреду",
  bid: () => "твоя ціна",
};

/** Фонд, що закриється до обраної дати, віддасть гроші сам. */
const closing = (r) => r.until && r.until <= data.by;

/** Чи зачеплено портфель: нуль у ціні ще не означає, що ні. Вклад, чий дохід
 *  зʼїдає знецінення, нічого не коштує, але розірвати його доведеться. */
const fromPortfolio = (r) => r.take_uah && (r.kind === "bond" || (r.kind === "deposit" && !r.reserve && !r.goal)
  || (r.kind === "fund" && !closing(r)));

function facts(r) {
  const out = {
    inflow: ["прийде само"],
    reserve_bond: [r.broker, "без спреду"],
    goal: ["ціль доведеться відсунути"],
    deposit: [r.reserve && "резервний", r.goal && `ціль «${r.goal}»`, "розірвуть цілком, відсотки згорять"],
    bond: [r.broker, `дадуть ${r.spread_from === "bid" ? "" : "≈ "}${r.bid ? moneyText(r.bid) : "—"} за шт`,
      r.spread_from && SPREAD[r.spread_from](r),
      r.spread_from !== "bid" && (r.quoted ? `ціна ${r.quoted_by ? r.quoted_by + " " : ""}від ${dayMonth(r.quoted)}` : "ціни брокера немає, рахую від купівлі")],
    fund: [closing(r) ? `закриється ${dayMonth(r.until)}, гроші прийдуть самі`
      : "за останньою ціною, мінус податок"],
  }[r.kind] || [];
  return out.filter(Boolean).map(esc).join(" · ");
}

function takeCell(r) {
  if (!r.take_uah) return `<span class="muted need-sum">є ${uah0(r.have_uah)}</span>`;
  const qty = r.take_qty && r.kind !== "deposit"
    ? `<div class="muted fine-xs">${r.take_qty.toLocaleString("uk")} із ${r.have_qty.toLocaleString("uk")} шт</div>` : "";
  return `<b class="need-sum">${uah0(r.take_uah)}</b>${qty}`;
}

/** Дві частини ціни; нульову не пишемо. */
const halves = (d, sum, year) => [d.loss_uah && `зараз ${sum(d.loss_uah)}`, d.later_uah && `${year} ${sum(d.later_uah)}`]
  .filter(Boolean).map((t) => `<span class="need-sum">${t}</span>`).join(", ");

function costCell(r) {
  if (!r.take_uah) return "";
  if (!r.cost_uah) return "нічого";
  return `<span class="need-sum">${uah2(r.cost_uah)}</span><div class="muted fine-xs">${halves(r, uah2, "за рік")}</div>`;
}

const table = (rows, caption) => opsGrid({
  caption,
  cols: [
    { key: "what", label: "Звідки", cell: (r) => `${NAME[r.kind](r)}<div class="muted fine-xs">${facts(r)}</div>${
      r.kind === "bond" ? `<div data-need-bid="${esc(bidKey(r))}">${money("need_bid", "Брокер дає за шт", {
        value: bids.get(bidKey(r)) || "", ph: "своя ціна", labelCls: "need-bid" })}</div>` : ""}` },
    { key: "take", label: "Взяти", num: true, cell: takeCell },
    { key: "cost", label: "Ціна", num: true, cell: costCell },
  ],
  rows,
});

function tilesHTML() {
  const d = data;
  const sub = (t) => `<div class="sub">${t}</div>`;
  const cost = d.short_uah
    ? tile("Не вистачить", uah0(d.short_uah), sub(`усього можна дістати ${uah0(d.max_uah)}`), { hero: true, tone: "t-danger" })
    : tile("Коштуватиме", d.cost_uah ? uah0(d.cost_uah) : "нічого", sub(d.cost_uah
      ? halves(d, uah0, "втрачений дохід за рік")
      : d.rows.some(fromPortfolio) ? "втрат немає, хоч береться з портфеля" : "портфель лишається цілим"), { hero: true });
  const months = d.reserve_left_months;
  const reserve = !d.reserve_was_uah ? "" : tile("Резерву лишиться", uah0(d.reserve_left_uah), sub(months == null
    ? `було ${uah0(d.reserve_was_uah)}`
    : `${months.toLocaleString("uk", { maximumFractionDigits: 1 })} міс. витрат, було ${
      d.reserve_was_months.toLocaleString("uk", { maximumFractionDigits: 1 })}`),
  { tone: d.reserve_left_uah < d.reserve_was_uah ? "t-warn" : "" });
  // Чекати є сенс, лише коли зараз щось коштує або не вистачає.
  const wait = !d.wait_by || !(d.cost_uah || d.short_uah) ? "" : tile(`Якщо почекати до ${dayMonth(d.wait_by)}`,
    d.wait_short_uah ? "не вистачить" : d.wait_cost_uah ? uah0(d.wait_cost_uah) : "нічого",
    sub("ціна тієї самої суми, коли частина прийде сама"));
  return cost + reserve + wait;
}

function results() {
  const d = data;
  const slider = root.querySelector('[name="need_range"]');
  slider.max = String(Math.max(1, Math.ceil(d.max_uah)));
  slider.value = String(d.amount_uah);
  const taken = d.rows.filter((r) => r.take_uah);
  const rest = d.rows.filter((r) => !r.take_uah);
  const out = root.querySelector("[data-need-out]");
  const aside = [
    d.over_uah >= 1 && `Візьметься на ${uah0(d.over_uah)} більше: папери й вклади не діляться.`,
    (d.locked_uah || d.npf_uah) && `Поза чергою: ${[
      d.locked_uah && `безвідкличні вклади на ${uah0(d.locked_uah)}`,
      d.npf_uah && `НПФ на ${uah0(d.npf_uah)}`].filter(Boolean).join(", ")}.`,
  ].filter(Boolean);
  out.innerHTML = `<div class="tiles flush">${tilesHTML()}</div>
    ${table(taken, "Звідки брати гроші, за чергою")}
    ${rest.length ? disclosure("need-rest", `До чого черга не дійде · ${rest.length}`, table(rest, "Що лишиться цілим")) : ""}
    ${aside.map((t) => `<div class="muted fine">${t}</div>`).join("")}`;
  wireDisclosures(out);
  out.querySelectorAll("[data-need-bid]").forEach((box) => box.querySelector("input").addEventListener("change", (e) => {
    const v = parse(e.target.value);
    if (v > 0) bids.set(box.dataset.needBid, String(v));
    else bids.delete(box.dataset.needBid);
    ask();
  }));
}

/** Чекаємо, доки палець спиниться, і викидаємо відповідь, яку вже перегнав
 *  новіший рух. */
function ask() {
  clearTimeout(timer);
  timer = setTimeout(async () => {
    const mine = ++asked;
    const next = await ctx.soft(query(), null);
    if (mine !== asked || !root.isConnected || !next) return;
    data = next;
    results();
  }, 120);
}

/** Місце під картку; малює її drawNeed після вставки сторінки. */
export const needCard = () => `<div class="card"><h2 class="h-row">Потрібні гроші ${infoBtn("need")}</h2><div data-need></div></div>`;

export async function drawNeed(c, main) {
  ctx = c;
  root = main.querySelector("[data-need]");
  const box = root;
  // Сума — у валюті звітності, ціни — паперів цього портфеля.
  const here = `${current()}/${currency()}`;
  if (here !== scope) {
    scope = here;
    amount = null;
    bids = new Map();
  }
  if (by && by < today()) by = "";
  const next = await c.soft(query(), null);
  if (!box.isConnected) return;
  data = next;
  if (!data) {
    box.innerHTML = empty("", "Бекенд не віддав розрахунок.");
    return;
  }
  if (!data.max_uah) {
    box.innerHTML = empty("", "Діставати нема звідки: ні резерву, ні цілей, ні паперів.");
    return;
  }
  box.innerHTML = `<div class="need-ask">
      ${money("need_amount", "Скільки", { value: String(Math.round(data.amount_uah)) })}
      ${date("need_by", "На коли (порожньо — зараз)", { value: by, min: data.today })}
    </div>
    ${range("need_range", "Сума", { value: Math.round(data.amount_uah), max: Math.ceil(data.max_uah) })}
    <div data-need-out aria-live="polite"></div>`;
  const field = box.querySelector('[name="need_amount"]');
  field.addEventListener("input", () => {
    const v = parse(field.value);
    if (!(v >= 0)) return;
    amount = v;
    ask();
  });
  box.querySelector('[name="need_range"]').addEventListener("input", (e) => {
    // Крок — «кругле» число: тягнути по гривні нема сенсу.
    const st = 10 ** Math.max(0, Math.floor(Math.log10(Math.max(1, data.max_uah))) - 2);
    amount = Math.min(Math.floor(data.max_uah), Math.round(+e.target.value / st) * st);
    field.value = String(amount);
    ask();
  });
  box.querySelector('[name="need_by"]').addEventListener("change", (e) => {
    by = e.target.value;
    ask();
  });
  results();
}
