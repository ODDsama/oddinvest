// Транспорт до REST-бекенда.
//
// Реалізація лишилась одна: UI віддається тим самим сервісом, у який
// ходить. Друга була для бічної панелі HA — вона ходила через проксі
// /api/oddinvest/* заради HA-авторизації; панелі більше немає.
//
// Сам шов лишається: store.js будується поверх переданого транспорту, і
// саме тому мокнути бекенд у тесті чи стенді — це передати інший об'єкт,
// а не перехопити глобальний fetch.
//
// Шляхи скрізь БЕЗ префікса: "summary", "lots/7", "calendar?from=…".

/** 401 — не помилка запиту, а стан застосунку: сесії немає. Про це
 *  кажемо оболонці подією, а не поверненням: raw() віддає відповідь як є
 *  (шість викликачів самі дивляться resp.ok), і без події кожен із них
 *  мусив би знати про вхід. Оболонка (app.js) відкриває діалог входу;
 *  сам запит при цьому все одно падає — повторити його після входу
 *  дешевше перезавантаженням, ніж чергою відкладених промісів. */
function noteUnauthorized(resp) {
  if (resp.status === 401) window.dispatchEvent(new Event("oi:unauth"));
  return resp;
}

/** Спільний розбір відповіді: помилку піднімаємо з текстом тіла, бо
 *  голий 400 не каже, що саме бекенд не прийняв.
 *
 *  Відмова (4xx) — речення для людини, і код перед ним нічого їй не додає.
 *  Код лишається там, де він і є звісткою: зламалось на сервері (5xx) або
 *  відповів не він (проксі зі своєю сторінкою замість JSON). */
async function unwrap(resp) {
  noteUnauthorized(resp);
  if (!resp.ok) {
    const txt = await resp.text().catch(() => "");
    let msg = `${resp.status}: ${txt.slice(0, 300)}`;
    let confirm = false;
    try {
      const j = JSON.parse(txt);
      if (j && j.error) msg = resp.status < 500 ? j.error : `${resp.status}: ${j.error}`;
      confirm = !!(j && j.confirm);
    } catch (_) { /* не JSON — лишаємо як є */ }
    const err = new Error(msg);
    // Питання, а не відмова: запис можливий, але схожий на одруку
    // (api/guard.go). Перепитує forms.js.
    err.confirm = confirm;
    // Статус ще й окремим полем. soft() мусить відрізнити «маршруту ще
    // немає» (404 на старшому бекенді — очікувано) від поломки, а
    // виколупувати число регуляркою з тексту означало б прив'язати цю
    // відмінність до формату повідомлення.
    err.status = resp.status;
    throw err;
  }
  const ct = resp.headers.get("content-type") || "";
  if (resp.status === 204 || !ct.includes("application/json")) return null;
  return resp.json();
}

// Скільки чекати на ЧИТАННЯ. Доти запит, що завис (тунель упав на
// півдорозі, сервер застряг), лишав скелет на екрані назавжди — без
// помилки й без підказки, що варто оновити. 30 с — із запасом на
// найважчу відповідь (зведення з чергою задач через тунель).
//
// Лише GET, і це не недогляд. Запис, що триває довше (оновлення
// довідника НБУ, імпорт виписки), на сервері не скасовується тим, що
// браузер перестав чекати: обірвати його тут означало б сказати
// «не вдалось» про те, що насправді вдалось, — і людина повторила б.
const READ_TIMEOUT_MS = 30_000;

// Браузер не дочекався відповіді: мережі немає або звʼязок обірвався. Сам він каже
// про це «Failed to fetch», тож речення тут своє — і різне. Прочитати можна просто
// ще раз, а запис міг і лягти, лише відповідь загубилась: повтор наосліп дав би
// двійника.
const LOST_READ = "Немає звʼязку із застосунком";
const LOST_WRITE = "Звʼязок обірвався, і невідомо, чи дійшло до застосунку. Онови сторінку й перевір, перш ніж повторити";
const lost = (reads) => (err) => {
  if (!(err instanceof TypeError)) throw err;
  throw Object.assign(new Error(reads ? LOST_READ : LOST_WRITE), { status: 0 });
};

function make(doFetch) {
  const send = async (method, path, body, reads = method === "GET") => {
    const run = (o) => doFetch(path, o).then(unwrap).catch(lost(reads));
    const opts = { method, headers: {} };
    if (body !== undefined) {
      opts.headers["Content-Type"] = "application/json";
      opts.body = JSON.stringify(body);
    }
    if (method !== "GET") return run(opts);
    const ctl = new AbortController();
    const timer = setTimeout(() => ctl.abort(), READ_TIMEOUT_MS);
    try {
      return await run({ ...opts, signal: ctl.signal });
    } catch (err) {
      if (!ctl.signal.aborted) throw err;
      const e = new Error(`сервер не відповів за ${READ_TIMEOUT_MS / 1000} с`);
      e.status = 0;
      throw e;
    } finally {
      clearTimeout(timer);
    }
  };
  return {
    get: (path) => send("GET", path),
    post: (path, body) => send("POST", path, body),
    put: (path, body) => send("PUT", path, body),
    del: (path) => send("DELETE", path),
    /** POST, який лише питає (store.js, ask). */
    ask: (path, body) => send("POST", path, body, true),
    /** Сирий запит — для того, що не є JSON в обидва боки: вивантаження
     *  бекапу (blob) і завантаження виписки (FormData). */
    raw: (path, opts = {}) => doFetch(path, opts).then(noteUnauthorized).catch(lost(!opts.method)),
  };
}

/** Той самий origin, що й сторінка.
 *
 *  portfolio() — slug портфеля цієї вкладки (portfolio.js), іде заголовком
 *  X-Portfolio; порожній означає головний, і заголовок тоді не ставиться
 *  зовсім — бекенд без нього поводиться як доти. Функцією, а не значенням:
 *  стертий портфель оболонка скидає на головний без перезавантаження
 *  (app.js, _loadRefs). Саме тут, а не в store: raw() (бекап, виписка) іде
 *  повз store, а портфель мусить бути один на всі шляхи. */
export const httpTransport = (base = "/api/", portfolio = () => "") =>
  make((path, opts) => {
    const slug = portfolio();
    if (!slug) return fetch(base + path, opts);
    const headers = new Headers(opts.headers || {});
    headers.set("X-Portfolio", slug);
    return fetch(base + path, { ...opts, headers });
  });
