// Запис на бекенд: одна послідовність замість двох десятків копій.
//
// Кожна мутація в застосунку робила те саме вручну: preventDefault, зібрати
// поля, api(), toast про успіх, reload, catch і toast про помилку. Двадцять
// шість копій рядка `ctx.toast(String(err.message || err), false)` і двадцять
// чотири `ctx.reload()` — і кожна нова форма починалася з копіювання сусідньої
// разом із її помилками.
//
// Збирач тіла лишається за викликачем: одна форма кладе parseInt, інша тягне
// валюту з dataset вибраної опції, третя підставляє id у шлях. Уніфікувати це
// означало б завести конфіг на кожне поле — довше за сам код. Спільне тут
// інше: що робиться ПІСЛЯ, і саме воно й дублювалось.

/** Один запис. false — людина передумала.
 *
 *  Сервер відхиляє те, чого не буває, а про схоже на одруку перепитує
 *  (api/guard.go): усі питання — одним вікном, і «Записати» (чи «Видалити») шле
 *  той самий запит із confirm=1. */
async function send(ctx, { method = "POST", path, body }) {
  try {
    await ctx.api(method, path, body);
  } catch (err) {
    if (!err.confirm) throw err;
    const yes = method === "DELETE" ? {} : { yes: "Записати", danger: false };
    if (!await confirmDialog(ctx, err.message, yes)) return false;
    await ctx.api(method, path + (path.includes("?") ? "&" : "?") + "confirm=1", body);
  }
  return true;
}

/** Виконати запит і показати результат. Спільне ядро для форм і кнопок.
 *
 *  Повертає true/false — вийшло чи ні. Двом десяткам наявних викликачів
 *  це байдуже (значення просто ігнорується), а модальній правці — ні:
 *  без нього вона не відрізнить «збережено» від «400 від валідатора» і
 *  або закриється, зʼївши введене, або не закриється ніколи.
 *
 *  «Скасувати» на питанні сервера — null, мовчки: людина щойно сама це
 *  вирішила. У формі введене лишається, а правка в рядку повертає старе
 *  (crud.js, inlineEdit). */
export async function apply(ctx, { open = null, ...req }, msg, form = null) {
  try {
    if (!await send(ctx, req)) return null;
    if (msg) ctx.toast(msg, true, open);
    ctx.reload();
    return true;
  } catch (err) {
    failed(ctx, err, form);
    return false;
  }
}

/** Показати відмову.
 *
 *  404 каже, що запису на екрані вже немає: його видалили в іншій вкладці чи на
 *  телефоні. Лишити рядок — отримати ту саму відмову на кожне натискання, тож
 *  список перечитуємо. Крім форми просто на сторінці: перемальовування стерло б
 *  набране (модалка правки живе в оболонці й лишається). */
export function failed(ctx, err, form = null) {
  const text = String(err.message || err);
  const gone = err.status === 404 && (!form || form.closest("dialog"));
  ctx.toast(gone ? text + " — список оновлено" : text, false);
  formError(form, text);
  if (gone) ctx.reload();
}

/** Помилка сервера ПІД САМОЮ ФОРМОЮ, а не лише тостом.
 *
 *  Тост живе кілька секунд у кутку екрана, і на довгій формі (вклад, лот
 *  із комісією) людина, що дивилась на поля, його просто не бачила:
 *  натискала ще раз і отримувала той самий 400. Рядок під формою лишається,
 *  доки форму не відправлять знову, і каже рівно те саме, що бекенд.
 *  role="alert" — щоб зчитувач екрана оголосив його одразу. */
export function formError(form, text) {
  if (!form) return;
  let el = form.querySelector(":scope > .form-err");
  if (!text) {
    if (el) el.remove();
    return;
  }
  if (!el) {
    el = document.createElement("div");
    el.className = "form-err";
    el.setAttribute("role", "alert");
    form.appendChild(el);
  }
  el.textContent = text;
}

/** Кілька записів поспіль як ОДНА правка: усі запити по черзі, тост і
 *  перемальовування — раз наприкінці.
 *
 *  Потрібне там, де одна дія користувача — це дві операції над моделлю.
 *  Підвищення зарплати, наприклад: старий потік закривається датою, новий
 *  відкривається з наступного дня. Через два окремі apply() це дало б два
 *  тости й два перемальовування, а на помилці другого запиту — половину
 *  зробленої зміни без жодного натяку, що сталось.
 *
 *  Зупиняється на першій помилці: решта не виконується, тост каже, що
 *  саме не вийшло. */
export async function applyAll(ctx, reqs, msg, form = null) {
  try {
    for (const req of reqs) {
      if (!await send(ctx, req)) return false;
    }
    if (msg) ctx.toast(msg);
    ctx.reload();
    return true;
  } catch (err) {
    failed(ctx, err, form);
    return false;
  }
}

/** Вимкнути кнопку відправки, доки запит у дорозі; повертає те, що вмикає її
 *  назад.
 *
 *  Вимкнена кнопка губить фокус, і після «Скасувати» чи Esc на питанні сервера
 *  браузерові нікуди його вернути: Tab починав би сторінку спочатку. Тому
 *  вертаємо самі. У поле, з якого відправили Enter-ом, він вертається й так. */
function hold(form) {
  const btn = form.querySelector("[type=submit], button:not([type])");
  if (!btn) return () => {};
  btn.disabled = true;
  return (saved) => {
    btn.disabled = false;
    if (!saved && !form.contains(form.getRootNode().activeElement)) btn.focus();
  };
}

/** Сабміт форми. build(form) повертає {method?, path, body, msg}
 *  або null/undefined, щоб тихо скасувати відправку.
 *
 *  form може бути null: проводка шукає елементи через querySelector, і доти,
 *  доки перевірки не було, умовний рендер однієї картки обривав реєстрацію
 *  всіх наступних обробників розділу. */
//
// Другий сабміт, доки перший у дорозі, ІГНОРУЄТЬСЯ, а кнопка на цей час
// вимкнена. Доти так поводилась лише onSubmitFunded; звичайна форма на
// повільному зʼєднанні (тунель, телефон) від подвійного кліку записувала
// дві однакові операції — і «видалити й набрати заново» тут гірше за
// обидві, бо з першою зникає те, що на неї посилається.
export function onSubmit(ctx, form, build) {
  if (!form) return;
  let busy = false;
  form.addEventListener("submit", async (e) => {
    e.preventDefault();
    if (busy) return;
    const req = build(e.target);
    if (!req) return;
    busy = true;
    const release = hold(form);
    formError(form, "");
    let ok = false;
    try {
      ok = await apply(ctx, req, req.msg, form);
    } finally {
      busy = false;
      release(ok);
    }
  });
}

// onSubmitFunded/runFunded (перевірка залишку рахунку перед покупкою й
// пропозиція «поповнити на нестачу») прибрані разом із рахунками —
// ревізія 2026-10-03: власник їх у застосунку не веде. Покупка пишеться
// одразу; зовнішніми грошима вона стає сама (engine/state_flows.go).

/** Кнопки видалення за селектором. build(btn) повертає
 *  {path, msg?, confirm?, yes?} або null, щоб нічого не робити.
 *
 *  confirm — текст питання; порожній означає «без питання». Питаємо ДО
 *  запиту й лише коли є що видаляти. yes — підпис «так», коли запис не
 *  видаляють, а знімають із нього відмітку. */
export function onDelete(ctx, root, sel, build) {
  if (!root) return;
  root.querySelectorAll(sel).forEach((btn) => {
    btn.addEventListener("click", async () => {
      const req = build(btn);
      if (!req) return;
      if (req.confirm && !(await confirmDialog(ctx, req.confirm, { yes: req.yes }))) return;
      await apply(ctx, { method: "DELETE", path: req.path }, req.msg || "Видалено");
    });
  });
}

/** Своє підтвердження замість window.confirm().
 *
 *  Нативний confirm() тут не годиться: у застосунку, вбудованому в чужу
 *  сторінку чи автоматизований браузер, він мовчки повертає false —
 *  запит на видалення просто ніколи не йде, а кнопка виглядає
 *  зламаною. Той самий клас середовищ, де вже довелось патчити Escape
 *  для попапу «i» (info.js) — shadow root заважає нативному діалогу
 *  так само, і власний <dialog> від цих квирків не залежить, бо
 *  показує й закриває його сам застосунок.
 *
 *  ctx.root — shadowRoot компонента. Немає розмітки (старий шаблон
 *  шапки) — падаємо назад на window.confirm(), щоб видалення хоч якось
 *  працювало, а не мовчало.
 *
 *  Підпис кнопки «так» задає ВИКЛИКАЧ. Доти він був зашитий у розмітці
 *  словом «Видалити», бо єдиним питанням у застосунку було видалення, —
 *  і перше ж інше питання («додати поповнення?») отримало кнопку
 *  «Видалити», тобто діалог пропонував протилежне тому, що робив.
 *  danger малює її червоним: колір тут не оздоба, а обіцянка
 *  незворотності, і на додаванні грошей вона була б неправдою. */
export function confirmDialog(ctx, message, { yes: label = "Видалити", danger = true } = {}) {
  const root = ctx && ctx.root;
  const pop = root && root.getElementById && root.getElementById("confirmPop");
  if (!pop) return Promise.resolve(window.confirm(message));
  // Діалог у оболонці один. Якщо на екрані вже стоїть питання, друге
  // не ставимо: showModal() на відкритому <dialog> кидає, а гірше — два
  // питання ділили б одну кнопку, і одне «так» відповіло б на обидва.
  // «Ні» тут означає «нічого не роблю», а не «людина відмовилась».
  if (pop.open) return Promise.resolve(false);
  return new Promise((resolve) => {
    pop.querySelector("#confirmPopText").textContent = message;
    const yes = pop.querySelector("[data-confirm-yes]");
    const no = pop.querySelector("[data-confirm-no]");
    // Діалог у оболонці один на всі питання, тож підпис і клас
    // виставляються на КОЖНЕ відкриття: інакше попереднє питання
    // лишало б свій вигляд наступному.
    yes.textContent = label;
    yes.className = danger ? "warn" : "";
    let decided = false;
    const finish = (val) => {
      if (decided) return;
      decided = true;
      yes.removeEventListener("click", onYes);
      no.removeEventListener("click", onNo);
      pop.removeEventListener("close", onClose);
      if (pop.open) pop.close();
      resolve(val);
    };
    const onYes = () => finish(true);
    const onNo = () => finish(false);
    // Escape (через bindDialogBackdrop/info.js) чи клік по підкладці
    // закривають <dialog> нативно — це та сама відповідь, що й
    // «Скасувати», тож саме подія close, а не власний слухач, дає
    // йому означати «ні».
    const onClose = () => finish(false);
    yes.addEventListener("click", onYes);
    no.addEventListener("click", onNo);
    pop.addEventListener("close", onClose);
    pop.showModal();
  });
}

/** Клік по підкладці будь-якого відкритого <dialog> скасовує його — той
 *  самий прийом, що й у попапу «i» (info.js:bindInfo), і з тієї самої
 *  причини: ::backdrop нативного <dialog> сам по собі клік не закриває.
 *
 *  Шукає dialog[open], а не жорсткий #confirmPop: діалогів у оболонці
 *  тепер три (довідка, підтвердження, правка), і третя копія того самого
 *  прийому не потрібна. Та сама форма, що вже має обробник Escape.
 *
 *  Натиснути й відпустити мають обидва повз вікно. Коли мишу натиснуто в
 *  полі, а відпущено за межею — так виділяють текст, — браузер теж віддає
 *  click самому діалогу, і вікно закривалось разом з усім введеним. */
export function bindDialogBackdrop(root) {
  // data-sticky — діалог, який закривати не можна: форма першого пароля
  // (app.js). Доки пароля немає, API відкритий усій мережі, і закриття
  // діалогу означало б «побачив і забув».
  const onBackdrop = (e) => {
    const pop = root.querySelector("dialog[open]");
    if (!pop || pop.hasAttribute("data-sticky") || e.target !== pop) return false;
    const r = pop.getBoundingClientRect();
    return e.clientX < r.left || e.clientX > r.right
      || e.clientY < r.top || e.clientY > r.bottom;
  };
  let pressed = false;
  root.addEventListener("mousedown", (e) => { pressed = onBackdrop(e); });
  root.addEventListener("click", (e) => {
    if (pressed && onBackdrop(e)) root.querySelector("dialog[open]").close();
  });
}

/** Заповнити форму значеннями за іменами полів.
 *
 *  Відсутні в формі ключі мовчки пропускаються, а відсутні у values поля
 *  лишаються як є — тож одна й та сама мапа годиться і формі додавання,
 *  і тілу модалки, і кнопці «копія». */
export function fillForm(form, values) {
  if (!form || !values) return;
  for (const [name, v] of Object.entries(values)) {
    const el = form.elements[name];
    if (!el || el.type === "submit") continue;
    if (el.type === "checkbox") el.checked = !!v;
    else el.value = v == null ? "" : String(v);
  }
}

/** Модальна правка рядка.
 *
 *  fields — HTML полів, той самий набір, що й у формі додавання (саме тому
 *  розмітку малює одна функція: два списки полів розійшлися б на першій же
 *  зміні). build(form) повертає {method, path, body, msg} як в onSubmit,
 *  {requests: [...], msg} для правки з кількох записів (див. applyAll),
 *  або null, щоб тихо скасувати.
 *
 *  Діалог живе в ОБОЛОНЦІ (#editPop), а не в розділі, і це не смак:
 *  apply() після успішного запису кличе ctx.reload(), а той переписує
 *  main.innerHTML цілком — діалог усередині main знищився б у мить, коли
 *  він ще відкритий і тримає top layer.
 *
 *  Escape сюди приходить задарма: спільний обробник (info.js:bindInfo)
 *  ловить dialog[open] загалом. Покладатись на нативний cancel не можна —
 *  усередині shadow root він не настає.
 *
 *  wire(form) — проводка самих ПОЛІВ, а не форми: «інший…» біля
 *  випадайки сутності, підказка ISIN. Без цього гачка модалка малювала б
 *  ті самі поля, що й форма додавання, і мовчки лишала половину з них
 *  мертвими: вибір «інший…» не відкривав би поля назви, бо слухач на
 *  нього вішається після рендера, а рендер тут відбувається на кілька
 *  екранів пізніше за проводку сторінки. Ловилось би це не помилкою, а
 *  тим, що поле просто не з'являється.
 *
 *  fields — рядок або масив рядків, як їх повертають списки полів
 *  (fields.js). Масив доти вставлявся як є, тобто через кому: між полями
 *  модалки стояли зайві «,», і ловилось це лише оком.
 *
 *  → Promise<boolean>: збережено чи ні. Помилка бекенда лишає діалог
 *  відкритим разом із уже введеним. */
export function openEdit(ctx, { title, fields, submit = "Зберегти", wire = null }, build) {
  const root = ctx && ctx.root;
  const pop = root && root.getElementById && root.getElementById("editPop");
  if (!pop) {
    ctx.toast("Правка недоступна", false);
    return Promise.resolve(false);
  }
  const box = pop.querySelector(".box");
  box.innerHTML = `<h4 id="editPopTitle">${title}</h4>
    <form id="editForm">${Array.isArray(fields) ? fields.join("") : fields}
      <div class="form-actions">
        <button type="submit">${submit}</button>
        <button type="button" class="quiet" data-editcancel>Скасувати</button>
      </div>
    </form>`;
  const form = box.querySelector("#editForm");
  if (wire) wire(form);
  return new Promise((resolve) => {
    let done = false;
    const finish = (val) => {
      if (done) return;
      done = true;
      pop.removeEventListener("close", onClose);
      if (pop.open) pop.close();
      box.innerHTML = "";
      resolve(val);
    };
    const onClose = () => finish(false);
    pop.addEventListener("close", onClose);
    box.querySelector("[data-editcancel]").addEventListener("click", () => finish(false));
    // Той самий захист від подвійного кліку, що в onSubmit. Доти його тут
    // не було, і «Виконано» в плані купівель (одна модалка — лот і
    // видалення рядка плану) на повільному зʼєднанні записувало лот двічі:
    // друге видалення падало, а зайвий лот лишався.
    let busy = false;
    form.addEventListener("submit", async (e) => {
      e.preventDefault();
      if (busy) return;
      const req = build(form);
      if (!req) return finish(false);
      busy = true;
      const release = hold(form);
      formError(form, "");
      // Дві форми відповіді build: кілька запитів одним рухом (requests)
      // або один запит.
      const ok = req.requests
        ? await applyAll(ctx, req.requests, req.msg, form)
        : await apply(ctx, req, req.msg, form);
      busy = false;
      release(ok);
      if (ok) finish(true);
      // Інакше нічого не робимо: помилка стоїть під формою, а введене
      // лишається в полях — саме заради цього apply і повертає результат.
    });
    pop.showModal();
    const first = form.querySelector("input, select, textarea");
    if (first) first.focus();
  });
}
