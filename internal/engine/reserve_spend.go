// Куплене за готівку резерву: купівля й зняття на неї — одна пара (0082).
//
// ПЕРЕХОДІВ ДВА, і вони різні.
//
//   - Папір чи вклад САМОГО РЕЗЕРВУ. Гроші з резерву не вийшли, змінилась лише
//     форма, тож через межу портфеля не проходить жодна нога: купівлі немає в
//     журналі інструментів (state_flows.go), зняття — серед рухів резерву
//     (reserveMoves). Так само виглядає пролонгація з пулу.
//   - Папір чи вклад ПОРТФЕЛЯ або вклад під ціль. З резерву вийшло, в
//     інструмент зайшло, і видно обидві ноги. Новими грошима ця пара не є:
//     разом вона нуль, а в темп не йде зовсім (paceMoves).
//
// ПУЛ ТАКИХ ЗАПИСІВ НЕ ОПЛАЧУЄ (earmark_pool.go): людина сказала, звідки
// гроші, і зняття записане на повну вартість. Писати його лише на те, чого не
// покрив пул, означало б перераховувати збережений рух від кожної правки
// чужого вкладу, з якого той пул наповнився.
package engine

import (
	"slices"

	"github.com/ODDsama/oddinvest/internal/domain"
	"github.com/ODDsama/oddinvest/internal/store"
)

// reserveSpent — записи, оплачені готівкою резерву.
func reserveSpent(ops []store.ReserveOp) map[earmarkDraw]bool {
	out := map[earmarkDraw]bool{}
	for _, op := range ops {
		if op.Spends() {
			out[earmarkDraw{lot: op.LotID, dep: op.DepositID, topup: op.TopupID}] = true
		}
	}
	return out
}

// reserveMoves — рухи резерву, які перейшли його межу: журнал без знять на
// папери й вклади самого резерву. Скільки в резерві готівки, рахують за всім
// журналом (src.reserveOps).
func (src *sources) reserveMoves() []store.ReserveOp {
	return slices.DeleteFunc(slices.Clone(src.reserveOps), func(op store.ReserveOp) bool {
		return op.Spends() && (slices.ContainsFunc(src.reserveLots, func(l domain.Lot) bool {
			return l.ID == op.LotID && l.ReserveSince == ""
		}) || slices.ContainsFunc(src.termDeposits, func(d domain.Deposit) bool {
			return d.ID == op.DepositID && d.IsReserve
		}))
	})
}

// ReserveSpentOn — на що пішло зняття: «на UA…», «на вклад nord». Порожньо —
// звичайний рух.
func ReserveSpentOn(op store.ReserveOp, lots []domain.Lot, deposits []domain.Deposit) string {
	for _, l := range lots {
		if l.ID == op.LotID {
			return "на " + l.ISIN
		}
	}
	for _, d := range deposits {
		if d.ID != op.DepositID {
			continue
		}
		if op.TopupID != 0 {
			return "на поповнення: " + depositLabel(d)
		}
		return "на " + depositLabel(d)
	}
	return ""
}

func (src *sources) reserveSpentOn(op store.ReserveOp) string {
	return ReserveSpentOn(op, src.lotRecords, src.termDeposits)
}
