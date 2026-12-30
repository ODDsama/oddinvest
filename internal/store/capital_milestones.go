// Проміжні цілі капіталу (0074): рубежі дорогою до мети.
//
// Чому це не goals — у шапці міграції. Досягнутого стану в рядку немає
// навмисно: «досягнуто» виводиться з капіталу, і збережена позначка
// розійшлася б із ним на першій же просадці.

package store

import (
	"context"

	"github.com/ODDsama/oddinvest/internal/domain"
	"github.com/ODDsama/oddinvest/internal/state"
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

// MilestoneETA — дата, яку прогноз обіцяв рубежу того дня (0075).
type MilestoneETA struct {
	MilestoneID int64       `json:"milestone_id"`
	Date        domain.Date `json:"date"`
	// Amount/Currency — рубіж, ДО ЯКОГО рахували: після правки суми стара
	// дата відповідає на інше питання.
	Amount   int64  `json:"amount"`
	Currency string `json:"currency"`
	// YM — РРРРММ або GoalNever / GoalReached.
	YM int64 `json:"eta_ym"`
}

// SaveMilestoneETAs — дати рубежів за фактичним темпом із документа дня. Без
// темпу не пишеться нічого: у документі тоді нуль, а він означає «не
// досягається», і записаний він був би вигадкою. Рядок без курсу
// (AmountUAH нуль) пропускається з того самого доводу.
func (s *Store) SaveMilestoneETAs(ctx context.Context, date domain.Date, doc *state.Doc) error {
	if doc.ActualMonthlyUAH.Minor() <= 0 && doc.ActualInvestMonthlyUAH.Minor() <= 0 {
		return nil
	}
	for _, m := range doc.CapitalMilestones {
		if m.AmountUAH.IsZero() {
			continue
		}
		if _, err := s.db.ExecContext(ctx, `INSERT INTO milestone_etas
			(portfolio_id, milestone_id, date, amount, currency, eta_ym) VALUES (?,?,?,?,?,?)
			ON CONFLICT(milestone_id, date) DO UPDATE SET
			amount=excluded.amount, currency=excluded.currency, eta_ym=excluded.eta_ym`,
			s.pid, m.ID, string(date), m.AmountNative.Minor(), m.Currency,
			GoalYM(date, m.ActualMonths)); err != nil {
			return err
		}
	}
	return nil
}

// ListMilestoneETAs — уся історія дат рубежів, за датою.
func (s *Store) ListMilestoneETAs(ctx context.Context) ([]MilestoneETA, error) {
	rows, err := s.reader().QueryContext(ctx, `SELECT milestone_id, date, amount, currency, eta_ym
		FROM milestone_etas WHERE portfolio_id=? ORDER BY date, milestone_id`, s.pid)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []MilestoneETA
	for rows.Next() {
		var m MilestoneETA
		var d string
		if err := rows.Scan(&m.MilestoneID, &d, &m.Amount, &m.Currency, &m.YM); err != nil {
			return nil, err
		}
		m.Date = domain.Date(d)
		out = append(out, m)
	}
	return out, rows.Err()
}
