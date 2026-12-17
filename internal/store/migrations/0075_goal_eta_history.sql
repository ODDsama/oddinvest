-- Історія прогнозної дати мети: що застосунок обіцяв того дня й з чого.
--
-- «Мета — березень 2034-го» доти жило рівно до наступного запиту: чи вона
-- наближається, застосунок сказати не міг, бо вчорашньої відповіді ніхто не
-- записував. Заднім числом її не відновити — складу портфеля на минулий день
-- у базі немає.
--
-- Колонки знімка, а не своя таблиця: це той самий добовий запис, і upsert,
-- бекап та відновлення він уже має з реєстру (store/snapshot.go). Префікс
-- fc_ (forecast) відділяє їх від грошей і часток портфеля — /api/snapshots
-- їх не віддає, читає лише engine/goal_shift.go.
--
-- РАЗОМ ІЗ ДАТОЮ — ВХОДИ, з яких її пораховано. Без них зсув видно, а причини
-- ні: темп, ставки, знецінення й припущення міняються заднім числом. Курсу
-- тут немає навмисно: його історія лежить у fx_rates.
--
-- −1 усюди означає «тоді не рахували» (рядок старший за колонку, або не було
-- мети, дедлайну чи виміряного темпу). Нуль зайнятий: у fc_goal_ym він каже
-- «не досягається за 60 років», у ставці — справжні нуль відсотків.
--
-- fc_goal_ym: РРРРММ; 0 — не досягається; 1 — вже досягнуто.
ALTER TABLE snapshots ADD COLUMN fc_goal_ym      INTEGER NOT NULL DEFAULT -1;
ALTER TABLE snapshots ADD COLUMN fc_goal_uah     INTEGER NOT NULL DEFAULT -1; -- мета за курсом того дня, копійки
ALTER TABLE snapshots ADD COLUMN fc_pace_uah     INTEGER NOT NULL DEFAULT -1; -- виміряний темп, копійки на місяць
ALTER TABLE snapshots ADD COLUMN fc_deval_bp     INTEGER NOT NULL DEFAULT -1; -- знецінення гривні, б.п. на рік
ALTER TABLE snapshots ADD COLUMN fc_rate_uah_bp  INTEGER NOT NULL DEFAULT -1; -- стартові ставки рукавів, б.п.
ALTER TABLE snapshots ADD COLUMN fc_rate_usd_bp  INTEGER NOT NULL DEFAULT -1;
ALTER TABLE snapshots ADD COLUMN fc_rate_eur_bp  INTEGER NOT NULL DEFAULT -1;
ALTER TABLE snapshots ADD COLUMN fc_terminal_bp  INTEGER NOT NULL DEFAULT -1; -- довгострокова гривнева ставка
ALTER TABLE snapshots ADD COLUMN fc_glide_months INTEGER NOT NULL DEFAULT -1; -- за скільки місяців вона туди сповзає

-- Те саме для проміжних цілей, але лише дата: причини в них спільні з метою.
--
-- Своя таблиця, бо рубежів довільно багато. Сума й валюта лежать у рядку,
-- щоб дата, порахована до 1 000 000, не порівнювалась із датою до 1 500 000
-- після правки рубежу: це була б відповідь на інше питання.
CREATE TABLE milestone_etas (
    portfolio_id INTEGER NOT NULL DEFAULT 1 REFERENCES portfolios(id) ON DELETE CASCADE,
    milestone_id INTEGER NOT NULL REFERENCES capital_milestones(id) ON DELETE CASCADE,
    date         TEXT    NOT NULL,
    amount       INTEGER NOT NULL,
    currency     TEXT    NOT NULL,
    eta_ym       INTEGER NOT NULL, -- словник fc_goal_ym, без −1
    PRIMARY KEY (milestone_id, date)
) STRICT;

CREATE INDEX idx_milestone_etas_portfolio ON milestone_etas(portfolio_id, date);
