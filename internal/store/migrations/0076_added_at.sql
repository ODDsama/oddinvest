-- Коли запис ВНЕСЛИ в застосунок — окремо від дати самої операції.
--
-- Виписку за березень заносять у червні, і питання «що я щойно додав» за
-- датою операції не має відповіді: свіжі рядки розсипані по всьому журналу.
--
-- NULL — внесено до цієї міграції, тобто дня ніхто не знає. Заднім числом
-- його не відновити, і сьогоднішня дата на всій історії була б вигадкою.
-- '' — те саме, але після відновлення з копії (store/added_at.go).
--
-- ТРИГЕРАМИ, а не аргументом у кожному INSERT: вставок у ці таблиці більше
-- десятка (форми, виписка, відновлення, ноги конвертації), і забута одна
-- мовчки лишала б запис без дня. ADD COLUMN із DEFAULT на поточний час
-- SQLite не дозволяє.
--
-- УВАГА наступній перебудові цих таблиць: DROP TABLE забирає тригер із
-- собою, його треба створити знову (TestAddedAtStampsEveryTable упаде).
ALTER TABLE lots           ADD COLUMN added_at TEXT;
ALTER TABLE sales          ADD COLUMN added_at TEXT;
ALTER TABLE fund_ops       ADD COLUMN added_at TEXT;
ALTER TABLE term_deposits  ADD COLUMN added_at TEXT;
ALTER TABLE deposit_topups ADD COLUMN added_at TEXT;
ALTER TABLE reserve_ops    ADD COLUMN added_at TEXT;
ALTER TABLE goal_ops       ADD COLUMN added_at TEXT;
ALTER TABLE debt_ops       ADD COLUMN added_at TEXT;
ALTER TABLE npf_ops        ADD COLUMN added_at TEXT;

CREATE TRIGGER lots_added_at AFTER INSERT ON lots WHEN NEW.added_at IS NULL
BEGIN UPDATE lots SET added_at=strftime('%Y-%m-%dT%H:%M:%SZ','now') WHERE id=NEW.id; END;
CREATE TRIGGER sales_added_at AFTER INSERT ON sales WHEN NEW.added_at IS NULL
BEGIN UPDATE sales SET added_at=strftime('%Y-%m-%dT%H:%M:%SZ','now') WHERE id=NEW.id; END;
CREATE TRIGGER fund_ops_added_at AFTER INSERT ON fund_ops WHEN NEW.added_at IS NULL
BEGIN UPDATE fund_ops SET added_at=strftime('%Y-%m-%dT%H:%M:%SZ','now') WHERE id=NEW.id; END;
CREATE TRIGGER term_deposits_added_at AFTER INSERT ON term_deposits WHEN NEW.added_at IS NULL
BEGIN UPDATE term_deposits SET added_at=strftime('%Y-%m-%dT%H:%M:%SZ','now') WHERE id=NEW.id; END;
CREATE TRIGGER deposit_topups_added_at AFTER INSERT ON deposit_topups WHEN NEW.added_at IS NULL
BEGIN UPDATE deposit_topups SET added_at=strftime('%Y-%m-%dT%H:%M:%SZ','now') WHERE id=NEW.id; END;
CREATE TRIGGER reserve_ops_added_at AFTER INSERT ON reserve_ops WHEN NEW.added_at IS NULL
BEGIN UPDATE reserve_ops SET added_at=strftime('%Y-%m-%dT%H:%M:%SZ','now') WHERE id=NEW.id; END;
CREATE TRIGGER goal_ops_added_at AFTER INSERT ON goal_ops WHEN NEW.added_at IS NULL
BEGIN UPDATE goal_ops SET added_at=strftime('%Y-%m-%dT%H:%M:%SZ','now') WHERE id=NEW.id; END;
CREATE TRIGGER debt_ops_added_at AFTER INSERT ON debt_ops WHEN NEW.added_at IS NULL
BEGIN UPDATE debt_ops SET added_at=strftime('%Y-%m-%dT%H:%M:%SZ','now') WHERE id=NEW.id; END;
CREATE TRIGGER npf_ops_added_at AFTER INSERT ON npf_ops WHEN NEW.added_at IS NULL
BEGIN UPDATE npf_ops SET added_at=strftime('%Y-%m-%dT%H:%M:%SZ','now') WHERE id=NEW.id; END;
