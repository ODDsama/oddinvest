package store

import (
	"context"
	"testing"

	money "github.com/Rhymond/go-money"

	"github.com/ODDsama/oddinvest/internal/domain"
)

// Відмова видалити рахує записи людською мовою: «1 рух — спершу видали його», а
// не «1 рухів — видали їх».
func TestDeleteRefusalCountsInWords(t *testing.T) {
	ctx := context.Background()
	s := openTest(t)
	goal, err := s.AddGoal(ctx, Goal{Name: "Авто", TargetAmount: 100, Currency: "UAH"})
	if err != nil {
		t.Fatal(err)
	}
	for n, want := range []string{
		"під ціллю 1 рух — спершу видали його або постав цілі дату в полі «Куплено»",
		"під ціллю 2 рухи — спершу видали їх або постав цілі дату в полі «Куплено»",
		"під ціллю 3 рухи — спершу видали їх або постав цілі дату в полі «Куплено»",
		"під ціллю 4 рухи — спершу видали їх або постав цілі дату в полі «Куплено»",
		"під ціллю 5 рухів — спершу видали їх або постав цілі дату в полі «Куплено»",
	} {
		if _, err := s.AddGoalOp(ctx, GoalOp{GoalID: goal, Date: "2026-01-02", Amount: 1, Currency: "UAH"}); err != nil {
			t.Fatal(err)
		}
		if err := s.DeleteGoal(ctx, goal); err == nil || err.Error() != want {
			t.Errorf("рухів %d: %v, чекали %q", n+1, err, want)
		}
	}

	card, err := s.AddDebt(ctx, domain.Debt{Name: "Картка", Kind: domain.DebtCard, Currency: "UAH"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.AddDebtMark(ctx, domain.DebtMark{DebtID: card, Date: "2026-01-02"}); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteDebt(ctx, card); err == nil || err.Error() != "під боргом 1 звірка — спершу видали її або познач борг погашеним" {
		t.Errorf("борг: %v", err)
	}
	if _, err := s.AddLot(ctx, domain.Lot{ISIN: "UA1", Qty: 1, PricePerBond: money.New(100, "UAH"), BuyDate: "2026-01-02", Channel: "nord"}); err != nil {
		t.Fatal(err)
	}
	brokers, err := s.ListBrokers(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteBroker(ctx, brokers[0].ID); err == nil || err.Error() != "брокера використано в 1 записі — спершу перенеси все на іншого" {
		t.Errorf("брокер: %v", err)
	}
}
