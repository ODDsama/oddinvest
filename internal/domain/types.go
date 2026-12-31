package domain

import (
	"cmp"
	"slices"

	money "github.com/Rhymond/go-money"
)

// PayType — тип виплати за папером (кодування НБУ).
type PayType int

const (
	PayCoupon     PayType = 1 // відсотки (купон)
	PayRedemption PayType = 2 // погашення номіналу
	PayEarly      PayType = 3 // дострокове погашення
)

// Bond — папір з довідника НБУ (кеш).
type Bond struct {
	ISIN     string
	Nominal  *money.Money // номінал одного паперу у валюті випуску
	RateBP   int64        // ставка купона в базисних пунктах (16.55% -> 1655)
	Maturity Date
	Descr    string
	// Marks — відомі ціни ОЗДП, чисті, за датою (external.go). В ОВДП порожньо.
	Marks []PriceMark
}

// Payment — одна виплата за одним папером (з графіка НБУ).
// NominalOn — номінал одного паперу на дату: повний мінус дострокові
// погашення (pay_type 3), що вже відбулись. Такі виплати гаманець і потоки
// XIRR отримують як гроші, а номінал доти лишався повним — погашена
// частина рахувалась двічі, у грошах і в капіталі.
func (b Bond) NominalOn(pays []Payment, asOf Date) int64 {
	if len(b.Marks) > 0 {
		return b.Worth(asOf)
	}
	n := b.Nominal.Amount()
	for _, p := range pays {
		if p.ISIN == b.ISIN && p.Type == PayEarly && !p.Came().After(asOf) && p.PerBond != nil {
			n -= p.PerBond.Amount()
		}
	}
	return max(0, n)
}

type Payment struct {
	ISIN    string
	PayDate Date
	Type    PayType
	PerBond *money.Money // сума на один папір
	// Early — якого дня виплата прийшла, коли прийшла РАНІШЕ за графік
	// (MarkDays.Early). Порожньо — за графіком. Ставить сховище.
	Early Date
}

// Came — день, на який питають, чия це виплата.
//
// ДЛЯ ТОГО, ЩО ПРИЙШЛО РАНІШЕ, ЦЕ ДЕНЬ ПРИХОДУ, А НЕ ГРАФІКА: гроші вже в руках,
// і докуплене чи продане згодом їх не міняє. Рахована на дату графіка, виплата за
// десять паперів ставала виплатою за дванадцять, щойно на неї докуповували ще два.
// Відмічене ПІЗНІШЕ за графік лишається за графіком: право на купон — того дня.
func (p Payment) Came() Date { return cmp.Or(p.Early, p.PayDate) }

// AsScheduled — той самий графік без моїх позначок: для всього, що про ціну брокера.
//
// Брокер продає папір разом із купоном до самої дати виплати, коли б той не прийшов
// мені. Ціна з купоном проти виплат без нього давала в пораді купити мінус замість
// 14 %, а в резерві той самий купон стояв двічі — грошима й у ціні.
func AsScheduled(pays []Payment) []Payment {
	out := slices.Clone(pays)
	for i := range out {
		out[i].Early = ""
	}
	return out
}

// Lot — покупка: N паперів одного ISIN за ціною за папір.
// PricePerBond — фактично сплачене за один папір («брудна» ціна,
// включно з НКД, якщо він був).
// Fee — сумарна комісія брокера за лот (у валюті лота); nil або нуль =
// без комісії. Входить у собівартість (Вкладено), XIRR і результат
// продажу, але НЕ впливає на номінал/купони (вони з довідника НБУ).
type Lot struct {
	ID           int64
	ISIN         string
	Qty          int64
	PricePerBond *money.Money
	Fee          *money.Money
	BuyDate      Date
	Channel      string
	Note         string
	// IsReserve — лот є резервом (0078): брокер викуповує його без спреду,
	// тож вартує він ціну викупу (BuybackPrice), а не номінал.
	IsReserve bool
	// ReserveSince — від якого дня лот є резервом (0080); порожньо — від
	// купівлі. До цього дня його купони й продажі — портфельні.
	ReserveSince Date
	// Quotes — ціни СВОГО брокера після купівлі, за датою; лише в лотів
	// резерву. Не зі стовпця: їх дописує engine.markReserve.
	Quotes []PriceMark
}

// Sale — продаж частини або всього лота на вторинному ринку.
// CleanPerBond — «чиста» ціна за папір; Accrued — отриманий НКД
// сумарно за угоду (може бути нульовим, якщо ціна вже «брудна»).
type Sale struct {
	ID           int64
	LotID        int64
	SaleDate     Date
	Qty          int64
	CleanPerBond *money.Money
	Accrued      *money.Money
	Note         string
}

// CashflowItem — агрегована майбутня виплата по портфелю.
type CashflowItem struct {
	Date   Date
	ISIN   string
	Type   PayType
	Amount *money.Money // perBond × кількість у власності на дату
	// Cash — скільки з Amount ляже на рахунок; nil — усе. Менше буває у фонду,
	// що сам докуповує сертифікати: заробив він Amount, а в банк іде решта.
	Cash *money.Money
	// Early — як у Payment: день, коли гроші прийшли раніше за Date.
	Early Date
}

// Came — день, яким ця виплата стала грошима (Payment.Came).
func (c CashflowItem) Came() Date { return cmp.Or(c.Early, c.Date) }

// OnAccount — те, що людина побачить у виписці.
func (c CashflowItem) OnAccount() *money.Money {
	if c.Cash != nil {
		return c.Cash
	}
	return c.Amount
}

// Position — агрегований стан по одному ISIN.
type Position struct {
	ISIN        string
	Currency    string
	Qty         int64        // залишок у власності зараз
	Invested    *money.Money // вартість входу залишку (Σ ціна купівлі × залишок лота)
	Nominal     *money.Money // номінал × залишок; в ОЗДП — вартість за відомою ціною (Bond.Worth)
	Maturity    Date
	DaysToMat   int
	NextPayDate Date
	NextPayAmt  *money.Money
	// Unknown — паперу немає в кеші довідника НБУ. Кількість і вкладені
	// гроші відомі з самого лота, а номінал, дата погашення й графік
	// виплат — ні, тож вони лишаються порожні. Прапорець потрібен, щоб
	// UI не видавав ці нулі за справжні.
	Unknown bool
}
