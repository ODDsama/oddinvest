// Чи не губить веб знак суми. Тільки для CI й `make ui`.
//
// ЗНАК ВАЛЮТИ. Майже всі суми бекенд віддає у валюті звітності, і знак до них ставить
// format.js сам. Поля money:"native" — виняток: вони лишаються у своїй
// валюті, і надрукувати таке поле загальним uah2() означає підписати гривні
// доларом. У гривневій звітності помилки не видно взагалі, тому перевірка
// вмикає долар.
//
// ЗНАК ЧИСЛА у формах, де він міняє суть запису. Сервер тут захистити не
// може — він чесно пише те, що форма надіслала.
//
// Файл лежить у корені репозиторію, а не поруч із модулями, з тієї ж
// причини, що й css-tokens-check.mjs: internal/api/web цілком вшивається в
// бінарник директивою `//go:embed web`.

import { setCurrency } from "./internal/api/web/js/currency.js";
import { ladderTableHTML } from "./internal/api/web/js/views/risk.js";
import { reserveBody } from "./internal/api/web/js/views/money-cards.js";

setCurrency("USD");
const text = ladderTableHTML({ summary: { ladder: [
  { year: 2027, uah: 69000, usd: 500, eur: 0 },
  { year: 2028, uah: 35000, usd: 0, eur: 0 },
] } }).replace(/<[^>]*>/g, " ").replace(/\s+/g, " ");

const bad = [];
for (const want of ["69 000,00 ₴", "35 000,00 ₴", "500,00 $"]) {
  if (!text.includes(want)) bad.push(`драбина: немає «${want}»`);
}
// Валюта, якої немає в жодному році, — колонка самих прочерків.
if (/\bEUR\b/.test(text)) bad.push("драбина: колонка EUR, хоч євро немає в жодному році");

if (bad.length) bad.push(`на екрані: ${text}`);

// Форма — обʼєкт полів: більшого від неї збирач тіла не читає.
const form = (o) => new Proxy({}, { get: (_, k) => ({ checked: false, value: "", ...o[k] }) });
const loan = reserveBody(form({ amount: { value: "-5000,50" }, loan: { checked: true } }));
if (loan.loan !== true) bad.push("резерв: зняття «-5000,50» із галочкою пішло без позики");

if (bad.length) console.log(`ЗНАК ЗАГУБЛЕНО:\n  ${bad.join("\n  ")}`);
process.exit(bad.length ? 1 : 0);
