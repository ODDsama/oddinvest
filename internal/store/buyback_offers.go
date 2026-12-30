package store

import (
	"context"
	"fmt"
	"strings"
)

// BuybackOffer — папір, який брокер продає без спреду (0079).
type BuybackOffer struct {
	ID     int64
	Broker string
	ISIN   string
}

// offerRef — id брокера й ISIN пропозиції; брокера заводить за потреби, як
// решта записів.
func (s *Store) offerRef(ctx context.Context, o BuybackOffer) (broker any, isin string, err error) {
	if broker, err = s.brokerRef(ctx, o.Broker); err != nil {
		return nil, "", err
	}
	if broker == nil {
		return nil, "", fmt.Errorf("вкажіть брокера")
	}
	return broker, strings.ToUpper(strings.TrimSpace(o.ISIN)), nil
}

const offerTaken = "цей папір у цього брокера вже відмічено"

func (s *Store) AddBuybackOffer(ctx context.Context, o BuybackOffer) (int64, error) {
	broker, isin, err := s.offerRef(ctx, o)
	if err != nil {
		return 0, err
	}
	res, err := s.db.ExecContext(ctx, `INSERT INTO buyback_offers (portfolio_id, broker_id, isin)
		VALUES (?,?,?)`, s.pid, broker, isin)
	if err != nil {
		return 0, taken(err, offerTaken)
	}
	return res.LastInsertId()
}

func (s *Store) UpdateBuybackOffer(ctx context.Context, o BuybackOffer) error {
	// До довідника, як і в UpdateFundOp.
	if err := s.ownsRow(ctx, "buyback_offers", o.ID); err != nil {
		return err
	}
	broker, isin, err := s.offerRef(ctx, o)
	if err != nil {
		return err
	}
	res, err := s.db.ExecContext(ctx, `UPDATE buyback_offers SET broker_id=?, isin=?
		WHERE id=? AND portfolio_id=?`, broker, isin, o.ID, s.pid)
	if err != nil {
		return taken(err, offerTaken)
	}
	return affectedOne(res, "папір без спреду")
}

func (s *Store) DeleteBuybackOffer(ctx context.Context, id int64) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM buyback_offers WHERE id=? AND portfolio_id=?`, id, s.pid)
	if err != nil {
		return err
	}
	return affectedOne(res, "папір без спреду")
}

func (s *Store) ListBuybackOffers(ctx context.Context) ([]BuybackOffer, error) {
	var out []BuybackOffer
	err := s.scan(ctx, `SELECT o.id, b.name, o.isin FROM buyback_offers o JOIN brokers b ON b.id=o.broker_id
		WHERE o.portfolio_id=? ORDER BY b.name COLLATE NOCASE, o.isin`,
		func(scan func(...any) error) error {
			var o BuybackOffer
			if err := scan(&o.ID, &o.Broker, &o.ISIN); err != nil {
				return err
			}
			out = append(out, o)
			return nil
		}, s.pid)
	return out, err
}
