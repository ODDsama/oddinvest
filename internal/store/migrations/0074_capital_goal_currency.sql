-- Мета капіталу дістає валюту, а поруч із нею — проміжні цілі.
--
-- ВАЛЮТА. Довід дослівно той самий, що в місячних витрат (0038): «сто
-- тисяч доларів» — це сама мета, а не оцінка в чужих грошах. Вписана
-- гривнею, вона щороку тихо меншала б рівно на девальвацію, і прогрес до
-- неї ріс би без жодної відкладеної копійки. Ключ `goal_amount_uah` із
-- доларами всередині брехав би назвою, тож сума їде в ключ без суфікса, а
-- валюта лягає поруч.
--
-- Старий рядок ВИТИРАЄТЬСЯ, на відміну від 0038, де він лишився запасним:
-- 0065 потім усе одно довелося його прибирати, а до того він їздив у
-- бекапах поруч із чинним. Старі бекапи й Home Assistant, які знають лише
-- `goal_amount_uah`, перекладає settings.Canonical.
INSERT OR REPLACE INTO settings (portfolio_id, key, value)
SELECT portfolio_id, 'goal_amount', value
FROM settings
WHERE key = 'goal_amount_uah' AND TRIM(value) <> '';

INSERT OR REPLACE INTO settings (portfolio_id, key, value)
SELECT portfolio_id, 'goal_currency', 'UAH'
FROM settings
WHERE key = 'goal_amount_uah' AND TRIM(value) <> '';

DELETE FROM settings WHERE key = 'goal_amount_uah';

-- ПРОМІЖНІ ЦІЛІ — рубежі КАПІТАЛУ дорогою до мети: «мільйон до кінця року».
--
-- Не `goals` (0039), попри схожу форму рядка. Там — гроші, які відкладають,
-- щоб ВИТРАТИТИ, із журналом рухів під кожною. Під рубежем рухів не буває:
-- його міряють капіталом портфеля, і гроші до нього не «відкладають».
-- Спільна таблиця дала б рубежу журнал, який завжди порожній, і змусила б
-- кожного читача goals (стеля наповнення, капітал, черга задач) памʼятати,
-- що частину рядків треба пропустити.
--
-- Не JSON у settings: рубежів кілька, і кожен правлять окремо.
CREATE TABLE capital_milestones (
    id           INTEGER PRIMARY KEY AUTOINCREMENT,
    portfolio_id INTEGER NOT NULL DEFAULT 1 REFERENCES portfolios(id) ON DELETE CASCADE,
    name         TEXT    NOT NULL DEFAULT '',    -- необовʼязкова: рубіж називає сама сума
    amount       INTEGER NOT NULL,               -- мінорні, > 0, у валюті рубежу
    currency     TEXT    NOT NULL DEFAULT 'UAH', -- своя: мета в гривні не забороняє рубежу в доларах
    due_date     TEXT    NOT NULL DEFAULT ''     -- '' = без дати: питання «чи встигаю» не ставиться
) STRICT;

CREATE INDEX idx_capital_milestones_portfolio ON capital_milestones(portfolio_id);
