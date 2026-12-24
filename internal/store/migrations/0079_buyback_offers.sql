-- Папери, які брокер продає без спреду: викуповує за тією ж ціною, що й
-- продає. Саме такі годяться в резерв (0078), і знати це треба ДО купівлі.
--
-- Пара «брокер + папір», а не колонка в bonds: умову дає брокер («Спеціальна
-- пропозиція» Inzhur), і той самий випуск у сусіда йде зі спредом. До того ж
-- довідник НБУ щоранку перезаливається й колонку витер би.
--
-- Відмічає людина: джерело цін возить лише ціну продажу, спреду в ньому
-- немає. Ціни тут теж немає — її дає ovdp_quotes.
--
-- portfolio_id — разом із брокером, який належить портфелю.
CREATE TABLE buyback_offers (
    id           INTEGER PRIMARY KEY,
    portfolio_id INTEGER NOT NULL REFERENCES portfolios(id) ON DELETE CASCADE,
    broker_id    INTEGER NOT NULL REFERENCES brokers(id),
    isin         TEXT    NOT NULL,
    UNIQUE (portfolio_id, broker_id, isin)
) STRICT;
