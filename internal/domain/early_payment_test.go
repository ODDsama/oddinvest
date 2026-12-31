package domain

import (
	"reflect"
	"slices"
	"testing"

	money "github.com/Rhymond/go-money"
)

// earlyPays — купон 6 січня, що прийшов 31 грудня, далі липневий із погашенням.
func earlyPays(early Date) []Payment {
	return []Payment{
		{ISIN: "UA1", PayDate: "2026-07-08", Type: PayCoupon, PerBond: uah(92_50)},
		{ISIN: "UA1", PayDate: "2027-01-06", Type: PayCoupon, PerBond: uah(92_50), Early: early},
		{ISIN: "UA1", PayDate: "2027-07-07", Type: PayCoupon, PerBond: uah(92_50)},
		{ISIN: "UA1", PayDate: "2027-07-07", Type: PayRedemption, PerBond: uah(1000_00)},
	}
}

func earlyLot(id, qty int64, on Date) Lot {
	return Lot{ID: id, ISIN: "UA1", Qty: qty, PricePerBond: uah(1000_00), BuyDate: on}
}

// Раніше — лише те, що відмічено до дати графіка: право на купон, відмічений
// згодом, лишається за датою графіка.
func TestMarkDaysEarly(t *testing.T) {
	marks := MarkDays{"UA1|2027-01-06": "2026-12-31", "UA1|2026-07-08": "2026-07-10", "UA1|2026-01-07": "2026-01-07"}
	for due, want := range map[Date]Date{"2027-01-06": "2026-12-31", "2026-07-08": "", "2026-01-07": "", "2027-07-07": ""} {
		if got := marks.Early("UA1", due); got != want {
			t.Errorf("виплата %s: раніше %q, чекали %q", due, got, want)
		}
	}
}

// Купон прийшов 31 грудня на десять паперів. Два, докуплені того ж дня на ці самі
// гроші, і чотири, продані після нього, його суми не міняють; а докуплене до
// приходу — міняє.
func TestEarlyPaymentCountsHoldersOfItsDay(t *testing.T) {
	ten := earlyLot(1, 10, "2026-11-21")
	sold := func(on Date) []Sale {
		return []Sale{{ID: 1, LotID: 1, SaleDate: on, Qty: 4, CleanPerBond: uah(1000_00)}}
	}
	for _, c := range []struct {
		name  string
		early Date
		lots  []Lot
		sales []Sale
		want  int64
	}{
		{"докуплено того ж дня", "2026-12-31", []Lot{ten, earlyLot(2, 2, "2026-12-31")}, nil, 925_00},
		{"докуплено до графіка", "2026-12-31", []Lot{ten, earlyLot(2, 2, "2027-01-04")}, nil, 925_00},
		{"докуплено до приходу", "2026-12-31", []Lot{ten, earlyLot(2, 2, "2026-12-30")}, nil, 1110_00},
		{"продано того ж дня", "2026-12-31", []Lot{ten}, sold("2026-12-31"), 925_00},
		{"продано до приходу", "2026-12-31", []Lot{ten}, sold("2026-12-30"), 555_00},
		{"за графіком, докуплено", "", []Lot{ten, earlyLot(2, 2, "2026-12-31")}, nil, 1110_00},
		{"за графіком, продано", "", []Lot{ten}, sold("2026-12-31"), 555_00},
	} {
		cf, err := FuturePayments(earlyPays(c.early), c.lots, c.sales, "2027-01-01")
		if err != nil {
			t.Fatal(err)
		}
		if got := cf[0]; got.Date != "2027-01-06" || got.Amount.Amount() != c.want || got.Early != c.early {
			t.Errorf("%s: %+v %d, чекали %d", c.name, got, got.Amount.Amount(), c.want)
		}
	}
}

// У день приходу все рахується так, ніби графік і стояв на цьому дні: накопичене вже
// в грошах, новий папір купона не принесе, продане встигло його отримати. Інакше
// той самий купон стояв би і в грошах, і в ціні чи дохідності.
func TestEarlyPaymentIsPaidOnItsDay(t *testing.T) {
	const day = Date("2026-12-31")
	early, onDay := earlyPays(day), earlyPays("")
	onDay[1].PayDate = day
	bonds := map[string]Bond{"UA1": {ISIN: "UA1", Nominal: uah(1000_00), Maturity: "2027-07-07"}}
	lots := []Lot{earlyLot(1, 10, "2026-11-21"), earlyLot(2, 2, day)}
	sale := Sale{ID: 1, LotID: 1, SaleDate: day, Qty: 4, CleanPerBond: uah(1000_00)}
	minor := func(m *money.Money, err error) any {
		if err != nil {
			t.Fatal(err)
		}
		return m.Amount()
	}
	for name, calc := range map[string]func(pays []Payment) any{
		"накопичений купон": func(p []Payment) any { return minor(EstimateAccrued(p, "UA1", day)) },
		"дохідність купівлі": func(p []Payment) any {
			y, err := YTM(uah(1000_00), day, p, "UA1")
			if err != nil {
				t.Fatal(err)
			}
			return y
		},
		"решта виплат": func(p []Payment) any {
			return minor(SwitchPV(SwitchInput{ISIN: "UA1", Payments: p, Today: day, AltRatePct: 15}))
		},
		"результат продажу": func(p []Payment) any { return minor(RealizedResult(lots[0], sale, p)) },
		"ціна викупу старого": func(p []Payment) any {
			return BuybackPrice(lots[0], p, Arrived(nil, day.AddDays(1)))(day)
		},
		"ціна викупу нового": func(p []Payment) any { return BuybackPrice(lots[1], p, Arrived(nil, day))(day) },
		"потоки дохідності": func(p []Payment) any {
			f, err := PortfolioFlows(bonds, p, lots, []Sale{sale}, money.UAH, day)
			if err != nil {
				t.Fatal(err)
			}
			return f
		},
		"сплачене накопичене": func(p []Payment) any {
			items, err := AccruedPaid(p, lots, nil)
			if err != nil || len(items) != 1 {
				t.Fatalf("%v %+v", err, items)
			}
			return items[0].Amount.Amount()
		},
	} {
		got, want := calc(early), calc(onDay)
		if name == "сплачене накопичене" || name == "ціна викупу старого" {
			// Період закінчується датою графіка, тож шість днів різниці лишаються.
			g, w := got.(int64), want.(int64)
			if g <= 0 || max(g-w, w-g) > w/20 {
				t.Errorf("%s: %d, чекали близько %d", name, g, w)
			}
			continue
		}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("%s: %v, чекали %v", name, got, want)
		}
	}
	// Куплене після приходу купона, хоч і до його дати, купона не отримало — і в
	// результаті пізнішого продажу його немає.
	after := Sale{ID: 2, LotID: 2, SaleDate: "2027-01-20", Qty: 2, CleanPerBond: uah(1000_00)}
	if got := minor(RealizedResult(lots[1], after, early)); got != int64(0) {
		t.Errorf("результат продажу %v, а купона лот не бачив", got)
	}
	// До приходу накопичене є, після нього й до дати графіка — ні, далі знову росте.
	for on, some := range map[Date]bool{"2026-12-30": true, day: false, "2027-01-06": false, "2027-01-20": true} {
		if acc, err := EstimateAccrued(early, "UA1", on); err != nil || acc.IsZero() == some {
			t.Errorf("на %s накопичено %v (%v)", on, acc, err)
		}
	}
	if got := BuybackPrice(lots[1], early, Arrived(nil, day))(day); got != 1000_00 {
		t.Errorf("папір, куплений у день приходу купона, одразу подешевшав: %d", got)
	}
}

// Купон уже в мене, а брокер продає папір разом із ним до самої дати графіка. Тож у
// ціні викупу його немає, хоч би якого дня цих кількох назвали ціну; і чиста ціна
// виходить та сама, що без позначки.
func TestBrokerPriceCarriesCouponTillItsDay(t *testing.T) {
	const came = Date("2026-12-31")
	early, plain := earlyPays(came), earlyPays("")
	for _, on := range []Date{came, "2027-01-04"} {
		l := earlyLot(1, 10, "2026-11-21")
		l.Quotes = []PriceMark{{Date: on, Minor: 1110_00}}
		if got := BuybackPrice(l, plain, Arrived(nil, on))(on); got != 1110_00 {
			t.Fatalf("%s: ціна викупу %d, а брокер назвав 1110,00", on, got)
		}
		if got := BuybackPrice(l, early, Arrived(nil, on))(on); got < 1017_00 || got > 1019_00 {
			t.Errorf("%s: ціна викупу %d, чекали 1110,00 без купона 92,50", on, got)
		}
		was, now := CleanMarks("UA1", l.Quotes, plain), CleanMarks("UA1", l.Quotes, early)
		if was[0].Minor >= 1110_00 || now[0] != was[0] {
			t.Errorf("%s: чиста ціна %d, без позначки %d", on, now[0].Minor, was[0].Minor)
		}
	}
}

// Погашене раніше за графік — уже гроші: у вартості паперу його більше немає, ні
// цілого, ні частини.
func TestEarlyRedemptionLeavesTheValue(t *testing.T) {
	const day = Date("2027-06-30")
	pays := earlyPays("")
	pays[2].Early, pays[3].Early = day, day
	b := Bond{ISIN: "UA1", Nominal: uah(1000_00), Maturity: "2027-07-07"}
	lots := []Lot{earlyLot(1, 10, "2026-11-21")}
	flows, err := PortfolioFlows(map[string]Bond{"UA1": b}, pays, lots, nil, money.UAH, day)
	if err != nil {
		t.Fatal(err)
	}
	var in int64
	for _, f := range flows {
		if f.Date == day {
			in += f.Amount
		}
	}
	if in != 10_925_00 {
		t.Errorf("у день погашення прийшло %d, чекали 10 925,00: %+v", in, flows)
	}
	part := append(slices.Clone(pays[:2]), Payment{ISIN: "UA1", PayDate: "2027-01-06", Type: PayEarly, PerBond: uah(400_00), Early: "2026-12-31"})
	if was, now := b.NominalOn(part, "2026-12-30"), b.NominalOn(part, "2026-12-31"); was != 1000_00 || now != 600_00 {
		t.Errorf("номінал %d, після частини %d; чекали 1000 і 600", was, now)
	}
}

// Відсотки вкладу, відмічені 31 грудня замість 4 січня, — уже гроші: ні розірвання
// того ж дня, ні поповнення їх не міняють, а накопиченого за той місяць більше
// немає.
func TestEarlyDepositInterestStays(t *testing.T) {
	d := baseDeposit()
	d.OpenDate, d.MaturityDate, d.Payout = "2026-10-04", "2027-10-04", PayoutMonthly
	plain := DepositSchedule(d, "2027-01-01")[0].Amount.Amount()
	d.Marks = MarkDays{"deposit:1|2027-01-04": "2026-12-31"}

	closed := d
	closed.ClosedDate, closed.ClosedAmount = "2026-12-31", d.Principal
	paid := closed.PaidBeforeClose()
	if n := len(paid); n != 3 || paid[2].Date != "2027-01-04" || paid[2].Early != "2026-12-31" || paid[2].Amount.Amount() != plain {
		t.Errorf("до розірвання прийшло %+v, чекали три виплати й %d останньою", paid, plain)
	}
	if ev := DepositInterestEvents(closed); len(ev) != 3 || ev[2].Net() != plain {
		t.Errorf("для податку %+v", ev)
	}
	closed.ClosedDate = "2026-12-30"
	if paid = closed.PaidBeforeClose(); len(paid) != 2 {
		t.Errorf("розірвано до приходу, а виплат %d: %+v", len(paid), paid)
	}
	closed.ClosedDate, closed.Marks = "2027-01-04", MarkDays{"deposit:1|2027-01-04": "2027-01-04"}
	if paid = closed.PaidBeforeClose(); len(paid) != 2 {
		t.Errorf("виплату дня розірвання несе сама сума розірвання, а їх %d", len(paid))
	}

	closed.ClosedDate, closed.Marks = "2027-02-01", MarkDays{"deposit:1|2027-10-04": "2027-01-31"}
	if paid = closed.PaidBeforeClose(); len(paid) != 3 {
		t.Errorf("останні відсотки приходять із тілом, а воно — в сумі розірвання: %+v", paid)
	}

	if before, on, after := d.AccruedNet("2026-12-30"), d.AccruedNet("2026-12-31"), d.AccruedNet("2027-01-14"); before <= 0 || on != 0 || after <= 0 {
		t.Errorf("накопичено до приходу %d, у день приходу %d, після графіка %d", before, on, after)
	}

	more := d
	more.Topups = []DepositTopup{{ID: 1, Date: "2026-12-31", Amount: 5_000_000}}
	cf := DepositSchedule(more, "2027-01-01")
	if got := cf[0].Amount.Amount(); got != plain {
		t.Errorf("поповнення після приходу змінило відсотки: %d, було %d", got, plain)
	}
	// Відсотки докладеного за ці чотири дні не губляться, а йдуть наступною.
	late := more
	late.Marks = nil
	all := func(cf []CashflowItem) int64 { return cf[0].Amount.Amount() + cf[1].Amount.Amount() }
	if got, want := all(cf), all(DepositSchedule(late, "2027-01-01")); got < want-1 || got > want+1 {
		t.Errorf("дві виплати разом %d, чекали %d", got, want)
	}

	// Відмічено наперед дві поспіль: друга теж уже в руках, і чекати їй нічого.
	more.Marks = MarkDays{"deposit:1|2027-01-04": "2026-12-31", "deposit:1|2027-02-04": "2026-12-31"}
	two := d
	two.Topups, two.Marks = nil, nil
	was, now := DepositSchedule(two, "2027-01-01"), DepositSchedule(more, "2027-01-01")
	for i := range 2 {
		if now[i].Amount.Amount() != was[i].Amount.Amount() {
			t.Errorf("виплата %s: %d, а до поповнення %d", now[i].Date, now[i].Amount.Amount(), was[i].Amount.Amount())
		}
	}

	// Дохідність за фактом бачить їх днем приходу й не лічить ще й накопиченими.
	flows := DepositFlows([]Deposit{d}, "UAH", "2026-12-31")
	got := map[int64]bool{}
	for _, f := range flows {
		if f.Date == "2026-12-31" {
			got[f.Amount] = true
		}
	}
	if len(got) != 2 || !got[plain] || !got[d.Principal] {
		t.Errorf("потоки на день приходу: %+v; чекали відсотки %d і тіло", flows, plain)
	}
	d.Marks["deposit:1|2027-10-04"] = "2027-09-30"
	if d.Returned() != "2027-09-30" {
		t.Errorf("тіло повернулось %s, чекали 2027-09-30", d.Returned())
	}
	flows = DepositFlows([]Deposit{d}, "UAH", "2027-10-01")
	if last := flows[len(flows)-1]; last.Date != "2027-09-30" {
		t.Errorf("останній рух %+v, чекали повернення 30 вересня", last)
	}
}
