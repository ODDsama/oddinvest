-- Позначки видалених вкладів: «Отримано» й «приховано».
--
-- Вони прив'язані до номера вкладу текстом («deposit:7»), і доти видалення вкладу
-- їх лишало. А номер видаленого SQLite видає наступному: новий вклад із тим самим
-- днем погашення народжувався б уже отриманим, і його гроші зникали б із капіталу,
-- а прихований — не показувався б у списку. Тепер позначки йдуть разом із вкладом
-- (Store.DeleteTermDeposit), а тут прибираються ті, що лишились від давніх.
DELETE FROM payment_status WHERE isin LIKE 'deposit:%' AND NOT EXISTS (
    SELECT 1 FROM term_deposits d
    WHERE d.portfolio_id = payment_status.portfolio_id AND 'deposit:' || d.id = payment_status.isin);
DELETE FROM hidden_rows WHERE row_id LIKE 'deposit:%' AND NOT EXISTS (
    SELECT 1 FROM term_deposits d
    WHERE d.portfolio_id = hidden_rows.portfolio_id AND 'deposit:' || d.id = hidden_rows.row_id);
