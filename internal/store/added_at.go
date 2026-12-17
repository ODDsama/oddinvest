package store

import (
	"context"
	"database/sql"
	"fmt"
)

// День внесення запису (0076). Ставить його тригер, а не код; тут — лише
// читання для журналу й дорога через резервну копію.
//
// Окремою мапою «таблиця → id → мить», а не полем у дев'ятьох типах домену:
// домену байдуже, коли запис набрали, питає про це один журнал.

// addedAtTables — журнали операцій, які мають added_at.
var addedAtTables = []string{"lots", "sales", "fund_ops", "term_deposits",
	"deposit_topups", "reserve_ops", "goal_ops", "debt_ops", "npf_ops"}

// AddedAt — коли внесено кожен запис, мить у UTC (RFC 3339). Записи, чийого
// дня ніхто не знає, у мапу не потрапляють.
func (s *Store) AddedAt(ctx context.Context) (map[string]map[int64]string, error) {
	out := map[string]map[int64]string{}
	for _, t := range addedAtTables {
		if err := s.scan(ctx, `SELECT id, added_at FROM `+t+` WHERE portfolio_id=? AND added_at<>''`,
			func(scan func(...any) error) error {
				var id int64
				var at string
				if err := scan(&id, &at); err != nil {
					return err
				}
				if out[t] == nil {
					out[t] = map[int64]string{}
				}
				out[t][id] = at
				return nil
			}, s.pid); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// restoreAddedAt — повернути дні внесення з копії. Тригер щойно проставив
// усім відновленим рядкам теперішню мить, і без цього вся історія стала б
// «щойно доданою»; тому спершу все стирається до «невідомо».
func (s *Store) restoreAddedAt(ctx context.Context, tx *sql.Tx, ids idMaps, at map[string]map[int64]string) error {
	for _, t := range addedAtTables {
		if _, err := tx.ExecContext(ctx, `UPDATE `+t+` SET added_at='' WHERE portfolio_id=?`, s.pid); err != nil {
			return fmt.Errorf("день внесення %s: %w", t, err)
		}
		for id, v := range at[t] {
			if _, err := tx.ExecContext(ctx, `UPDATE `+t+` SET added_at=? WHERE id=? AND portfolio_id=?`,
				v, ids.of(t, id), s.pid); err != nil {
				return fmt.Errorf("день внесення %s %d: %w", t, id, err)
			}
		}
	}
	return nil
}
