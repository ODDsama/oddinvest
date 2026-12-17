// Проміжні цілі капіталу (0074): рубежі дорогою до мети.
//
// Чому це не goals — у шапці міграції. Досягнутого стану в рядку немає
// навмисно: «досягнуто» виводиться з капіталу, і збережена позначка
// розійшлася б із ним на першій же просадці.

package store

import (
	"context"

	"github.com/ODDsama/oddinvest/internal/domain"
)

// CapitalMilestone — один рубіж. Amount мінорні, у валюті рубежу.
type CapitalMilestone struct {
	ID       int64
	Name     string
	Amount   int64
	Currency string
	// DueDate порожня = рубіж без дати.
	DueDate domain.Date
}

func (s *Store) AddCapitalMilestone(ctx context.Context, m CapitalMilestone) (int64, error) {
	res, err := s.db.ExecContext(ctx, `INSERT INTO capital_milestones
		(portfolio_id, name, amount, currency, due_date) VALUES (?,?,?,?,?)`,
		s.pid, m.Name, m.Amount, m.Currency, string(m.DueDate))
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

// UpdateCapitalMilestone — повна заміна рядка, як у решти сутностей.
func (s *Store) UpdateCapitalMilestone(ctx context.Context, m CapitalMilestone) error {
	res, err := s.db.ExecContext(ctx, `UPDATE capital_milestones SET
		name=?, amount=?, currency=?, due_date=? WHERE id=? AND portfolio_id=?`,
		m.Name, m.Amount, m.Currency, string(m.DueDate), m.ID, s.pid)
	if err != nil {
		return err
	}
	return affectedOne(res, "проміжна ціль")
}

func (s *Store) DeleteCapitalMilestone(ctx context.Context, id int64) error {
	res, err := s.db.ExecContext(ctx,
		`DELETE FROM capital_milestones WHERE id=? AND portfolio_id=?`, id, s.pid)
	if err != nil {
		return err
	}
	return affectedOne(res, "проміжна ціль")
}

// ListCapitalMilestones — за датою, бездатні в кінці.
func (s *Store) ListCapitalMilestones(ctx context.Context) ([]CapitalMilestone, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, name, amount, currency, due_date
		FROM capital_milestones WHERE portfolio_id=?
		ORDER BY due_date = '', due_date, id`, s.pid)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []CapitalMilestone
	for rows.Next() {
		var m CapitalMilestone
		var due string
		if err := rows.Scan(&m.ID, &m.Name, &m.Amount, &m.Currency, &due); err != nil {
			return nil, err
		}
		m.DueDate = domain.Date(due)
		out = append(out, m)
	}
	return out, rows.Err()
}
