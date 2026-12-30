-- На що пішло зняття з резерву: купівля лота, відкриття вкладу чи його
-- поповнення, записані разом із ним.
--
-- Доти перекласти готівку резерву в папір чи вклад означало два записи, і
-- забутий другий подвоював гроші: резерв, капітал і темп росли на суму, якої
-- ніхто не вносив. Тепер зняття пишеться саме, а посилання тримає пару разом:
-- виправив кількість чи ціну — зняття перерахувалось, видалив купівлю —
-- зникло й воно. За ним же темп упізнає разовий перехід грошей, яким дату мети
-- не міряють (engine/reserve_spend.go).
--
-- ПОСИЛАЄТЬСЯ РУХ, А НЕ КУПІВЛЯ. Зворотне посилання (lots.reserve_op_id)
-- лишало б зняття жити після видаленої купівлі: каскад іде від батька до
-- дитини, а дитина тут — зняття. Навпаки ж усе сходиться саме: видалене
-- зняття просто робить купівлю звичайною, «за нові».
--
-- ТРИ КОЛОНКИ, А НЕ ПАРА «вид + id»: лише справжній ключ дає каскад і
-- foreign_key_check після відновлення. Не порожня з них щонайбільше одна —
-- стереже це запис (Store.addSpending), вставка там одна.
--
-- UNIQUE — одна купівля, одне зняття; він же індекс, якого вимагає 0042: без
-- нього видалення лота переглядало б увесь журнал резерву.
ALTER TABLE reserve_ops ADD COLUMN lot_id     INTEGER REFERENCES lots(id)           ON DELETE CASCADE;
ALTER TABLE reserve_ops ADD COLUMN deposit_id INTEGER REFERENCES term_deposits(id)  ON DELETE CASCADE;
ALTER TABLE reserve_ops ADD COLUMN topup_id   INTEGER REFERENCES deposit_topups(id) ON DELETE CASCADE;

CREATE UNIQUE INDEX idx_reserve_ops_lot     ON reserve_ops(lot_id);
CREATE UNIQUE INDEX idx_reserve_ops_deposit ON reserve_ops(deposit_id);
CREATE UNIQUE INDEX idx_reserve_ops_topup   ON reserve_ops(topup_id);
