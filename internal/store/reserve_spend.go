package store

import (
	"context"
	"database/sql"
	"fmt"
)

// Купівля за готівку резерву (0082): лот, вклад чи поповнення й зняття на
// нього — одна транзакція. Наполовину записана пара показувала б гроші двічі
// або не показувала зовсім, і саме заради цього вона й пишеться разом.
//
// Правка веде зняття за собою ЗАВЖДИ: у запису, купленого за нові гроші,
// такого руху немає, і другий UPDATE просто нічого не знаходить. Видаленням
// опікується каскад.

// addSpending — вставити запис і, коли from не порожній, зняття на нього.
// link — колонка reserve_ops, якою рух показує на щойно вставлений рядок.
func (s *Store) addSpending(ctx context.Context, from *ReserveOp, link, insert string, args ...any) (int64, error) {
	var bank any
	if from != nil {
		var err error
		if bank, err = s.brokerRef(ctx, from.Bank); err != nil {
			return 0, err
		}
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	res, err := tx.ExecContext(ctx, insert, args...)
	if err != nil {
		return 0, err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return 0, err
	}
	if from != nil {
		if _, err := tx.ExecContext(ctx, `INSERT INTO reserve_ops
			(portfolio_id, date, amount, currency, broker_id, place, `+link+`) VALUES (?,?,?,?,?,?,?)`,
			s.pid, string(from.Date), from.Amount, from.Currency, bank, from.Place, id); err != nil {
			return 0, fmt.Errorf("зняття з резерву: %w", err)
		}
	}
	return id, tx.Commit()
}

// updateSpending — переписати запис і зняття на нього (spend зі своїми
// spendArgs), якщо воно є. what — що саме, для «не знайдено».
func (s *Store) updateSpending(ctx context.Context, what, spend string, spendArgs []any, update string, args ...any) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var res sql.Result
	if res, err = tx.ExecContext(ctx, update, args...); err != nil {
		return err
	}
	if err := affectedOne(res, what); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, spend, spendArgs...); err != nil {
		return fmt.Errorf("зняття з резерву: %w", err)
	}
	return tx.Commit()
}
