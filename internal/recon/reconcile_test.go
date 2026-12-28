package recon

import (
	"bytes"
	"math/rand"
	"strings"
	"testing"
)

// The scenario below is worked by hand in the comments. Card is agreed at 2%,
// UPI at 0%, GST on the fee at 18%, settlement T+2 calendar days.

const ordersCSV = `Shop order export
Order ID,Order date,Total,Payment status,Payment method,Refunded amount
A1001,01/12/2026,"1,000.00",paid,card,0
A1002,01/12/2026,500.00,paid,UPI,0
A1003,01/12/2026,"2,000.00",paid,card,0
A1011,20/11/2026,700.00,paid,card,0
A1004,02/12/2026,300.00,paid,card,0
A1005,01/12/2026,450.00,cancelled,card,0
A1006,01/12/2026,800.00,paid,card,0
A1007,01/12/2026,"1,200.00",refunded,card,"1,200.00"
#1008,01/12/2026,600.00,paid,card,0
A1009,01/12/2026,"1,500.00",paid,card,0
A1010,01/12/2026,100.00,on its way,card,0
`

// Payout S1 on 3 Dec 2026, UTR UTR987654321:
//
//	A1001 pay 1000.00  fee 20.00 tax 3.60  net  976.40
//	A1002 pay  500.00  fee  0    tax 0     net  500.00
//	A1007 pay 1200.00  fee 24.00 tax 4.32  net 1171.68
//	A1007 refund 1200.00                   net -1200.00
//	A1007 refund 1200.00                   net -1200.00   (refunded twice)
//	A1009 pay 1500.00  fee 37.50 tax 6.75  net 1455.75   (2.5%, not 2%: ₹7.50 over)
//	1008  pay  600.00  fee 12.00 tax 2.16  net  585.84   (ID written without the #)
//	payments 4800.00, refunds 2400.00, fees 93.50, tax 16.83 (3.60+4.32+6.75+2.16), net 2289.67
//
// A1006 is on hold. A1003 (1 Dec, due 3 Dec) is missing: unsettled.
// A1011 (20 Nov, due 22 Nov) falls before the report starts: look in the earlier one.
// A1004 (2 Dec, due 4 Dec) is after the report ends: not yet due.
// Z9999 is a refund for an order the shop does not have.
const settlementCSV = `entity_id,type,order_id,amount,fee,tax,on_hold,settled_at,settlement_id,settlement_utr,method,net
L1,payment,A1001,1000.00,20.00,3.60,0,03/12/2026,S1,UTR987654321,card,976.40
L2,payment,A1002,500.00,0,0,0,03/12/2026,S1,UTR987654321,upi,500.00
L3,payment,A1007,1200.00,24.00,4.32,0,03/12/2026,S1,UTR987654321,card,1171.68
L4,refund,A1007,1200.00,0,0,0,03/12/2026,S1,UTR987654321,card,-1200.00
L5,refund,A1007,1200.00,0,0,0,03/12/2026,S1,UTR987654321,card,-1200.00
L6,payment,A1009,1500.00,37.50,6.75,0,03/12/2026,S1,UTR987654321,card,1455.75
L7,payment,1008,600.00,12.00,2.16,0,03/12/2026,S1,UTR987654321,card,585.84
L8,payment,A1006,800.00,16.00,2.88,1,,,,card,781.12
L9,refund,Z9999,250.00,0,0,0,03/12/2026,S1,UTR987654321,card,-250.00
`

// Line L9 also sits in payout S1, so the payout net is 2289.67 − 250.00 = 2039.67.
// The bank received 2030.00: short by 9.67.
const bankCSV = `Date,Narration,Withdrawal Amt.,Deposit Amt.,Closing Balance
03/12/2026,NEFT CR RAZORPAY UTR987654321,,"2,030.00","12,030.00"
03/12/2026,UPI from customer,,500.00,"12,530.00"
`

func scenarioProfile() Profile {
	p := NewProfile("Test gateway", "IN")
	p.CycleDays = 2
	p.Methods = []MethodRate{{Method: "card", PercentPPM: 20_000}, {Method: "UPI"}}
	return p
}

func runScenario(t *testing.T, settlement string, bank string) Result {
	t.Helper()
	p := scenarioProfile()
	o, err := ParseOrders(ordersCSV, INR, Major, DMY, p.Zone())
	if err != nil {
		t.Fatal(err)
	}
	s, err := ParseSettlement(settlement, INR, Major, DMY, p.Zone())
	if err != nil {
		t.Fatal(err)
	}
	in := Input{Profile: p, Orders: o, Settlement: s}
	if bank != "" {
		b, err := ParseBank(bank, INR, Major, DMY, p.Zone())
		if err != nil {
			t.Fatal(err)
		}
		in.Bank = &b
	}
	return Reconcile(in)
}

func order(t *testing.T, r Result, id string) OrderResult {
	t.Helper()
	for _, o := range r.Orders {
		if o.ID == id {
			return o
		}
	}
	t.Fatalf("order %s missing from the result", id)
	return OrderResult{}
}

func TestScenarioOrders(t *testing.T) {
	r := runScenario(t, settlementCSV, bankCSV)
	want := map[string]string{
		"A1001": "Settled",
		"A1002": "Settled",
		"A1003": "Unsettled",
		"A1004": "Not yet due",
		"A1005": "Not via gateway",
		"A1006": "Held",
		"A1007": "Refund problem",
		"#1008": "Settled",
		"A1009": "Short-settled",
		"A1010": "Status not understood",
		"A1011": "Before this report",
	}
	for id, status := range want {
		if got := order(t, r, id).Status; got != status {
			t.Errorf("%s: status %q, want %q (flags %+v)", id, got, status, order(t, r, id).Flags)
		}
	}
	if len(r.Orders) != len(want) {
		t.Errorf("%d orders in the result, want %d: every order gets exactly one row", len(r.Orders), len(want))
	}
	if o := order(t, r, "A1009"); o.Shortfall != 750 {
		t.Errorf("A1009 shortfall %d paise, want 750 (2.5%% charged against an agreed 2%%)", o.Shortfall)
	}
	if o := order(t, r, "A1001"); o.NetReceived != 97_640 || o.Fees != 2_000 || o.Tax != 360 {
		t.Errorf("A1001 reconstructed %+v", o)
	}
	if o := order(t, r, "A1003"); o.DueBy != "2026-12-03" || o.Level != Bad {
		t.Errorf("A1003 due %s level %s", o.DueBy, o.Level)
	}
	if o := order(t, r, "#1008"); !hasCode(o.Flags, "LOOKALIKE") {
		t.Error("an order matched only after ignoring the # was not shown as a look-alike match")
	}
	a7 := order(t, r, "A1007")
	if a7.Shortfall != 120_000 {
		t.Errorf("A1007 refunded ₹2,400 against ₹1,200 captured, shortfall %d, want 120000", a7.Shortfall)
	}
	if !hasCode(a7.Flags, "REFUND_OVER") || !hasCode(a7.Flags, "REFUND_DUP") || !hasCode(a7.Flags, "REFUND_VS_SHOP") {
		t.Errorf("double refund not caught: %+v", a7.Flags)
	}
	if r.Orders[0].Level != Bad {
		t.Error("orders are not sorted worst first")
	}
	if len(r.Unmatched) != 1 || r.Unmatched[0].OrderID != "Z9999" || r.Unmatched[0].Level != Bad {
		t.Errorf("refund for an unknown order not surfaced: %+v", r.Unmatched)
	}
	if len(r.Held) != 1 || r.Held[0].Line != 9 {
		t.Errorf("held list %+v", r.Held)
	}
}

func TestScenarioPayoutAndJournal(t *testing.T) {
	r := runScenario(t, settlementCSV, bankCSV)
	if len(r.Batches) != 1 {
		t.Fatalf("%d payouts, want 1 (held lines are in no payout)", len(r.Batches))
	}
	b := r.Batches[0]
	if b.Payments != 480_000 || b.Refunds != 265_000 || b.Fees != 9_350 || b.Tax != 1_683 || b.Net != 203_967 || b.Unexplained != 0 {
		t.Errorf("payout %+v", b)
	}
	if b.BankLevel != Bad || b.BankAmount != 203_000 || !strings.Contains(b.BankText, "₹9.67 less") {
		t.Errorf("short payout not caught: %s %s", b.BankLevel, b.BankText)
	}
	e := r.Journal[0]
	if e.Debits != e.Credits {
		t.Fatalf("journal does not balance: %d vs %d", e.Debits, e.Credits)
	}
	got := map[string][2]int64{}
	for _, l := range e.Lines {
		got[l.Account] = [2]int64{l.Debit, l.Credit}
	}
	want := map[string][2]int64{
		// The bank got 2030.00 of the 2039.67: only that is debited to the
		// bank, the 9.67 is a claim on the gateway.
		AccBank:        {203_000, 0},
		AccNotReceived: {967, 0},
		AccCharges:     {9_350, 0},
		AccIGST:        {1_683, 0},
		AccRefunds:     {265_000, 0},
		AccClearing:    {0, 480_000},
	}
	for acc, w := range want {
		if got[acc] != w {
			t.Errorf("%s = %v, want %v", acc, got[acc], w)
		}
	}
	if len(e.Lines) != len(want) {
		t.Errorf("journal has extra lines: %+v", e.Lines)
	}
	if !r.Draft {
		t.Error("journal not marked DRAFT although no rate was confirmed")
	}
	var csvOut bytes.Buffer
	if err := WriteJournalCSV(&csvOut, r); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(csvOut.String(), "DRAFT") || !strings.Contains(csvOut.String(), "2030.00") || !strings.Contains(csvOut.String(), "9.67") {
		t.Errorf("journal CSV:\n%s", csvOut.String())
	}
}

func TestDraftClearsOnlyWhenEveryFigureIsConfirmed(t *testing.T) {
	p := scenarioProfile()
	p.CycleConfirmed, p.TaxConfirmed = true, true
	p.Methods[0].Confirmed = true
	if len(p.Unconfirmed()) != 1 {
		t.Fatalf("unconfirmed %v, want only the UPI rate", p.Unconfirmed())
	}
	p.Methods[1].Confirmed = true
	if len(p.Unconfirmed()) != 0 {
		t.Fatalf("unconfirmed %v", p.Unconfirmed())
	}
	p.CycleDays = 0
	if len(p.Unconfirmed()) != 1 {
		t.Fatal("a missing settlement cycle did not keep the journal a draft")
	}
}

func TestLineOrderDoesNotChangeTheAnswer(t *testing.T) {
	base := runScenario(t, settlementCSV, bankCSV)
	rows := strings.Split(strings.TrimSpace(settlementCSV), "\n")
	head, body := rows[0], rows[1:]
	rng := rand.New(rand.NewSource(7))
	for i := 0; i < 5; i++ {
		rng.Shuffle(len(body), func(a, b int) { body[a], body[b] = body[b], body[a] })
		r := runScenario(t, head+"\n"+strings.Join(body, "\n")+"\n", bankCSV)
		for _, o := range base.Orders {
			got := order(t, r, o.ID)
			if got.Status != o.Status || got.NetReceived != o.NetReceived || got.Shortfall != o.Shortfall {
				t.Errorf("shuffle %d: %s became %s / %d / %d", i, o.ID, got.Status, got.NetReceived, got.Shortfall)
			}
		}
		if r.Batches[0].Net != base.Batches[0].Net || r.Journal[0].Debits != base.Journal[0].Debits {
			t.Errorf("shuffle %d changed the payout", i)
		}
	}
}

func TestNoContractRateIsNeverAClean(t *testing.T) {
	p := scenarioProfile()
	p.Methods = []MethodRate{{Method: "UPI"}}
	o, _ := ParseOrders(ordersCSV, INR, Major, DMY, p.Zone())
	s, _ := ParseSettlement(settlementCSV, INR, Major, DMY, p.Zone())
	r := Reconcile(Input{Profile: p, Orders: o, Settlement: s})
	a := order(t, r, "A1001")
	if a.Status == "Settled" || !hasCode(a.Flags, "FEE_UNCHECKED") {
		t.Errorf("a card fee with no agreed card rate read as settled: %s %+v", a.Status, a.Flags)
	}
}

func TestUPIFeeIsQueried(t *testing.T) {
	s := strings.Replace(settlementCSV, "L2,payment,A1002,500.00,0,0,0,03/12/2026,S1,UTR987654321,upi,500.00",
		"L2,payment,A1002,500.00,2.00,0.36,0,03/12/2026,S1,UTR987654321,upi,497.64", 1)
	r := runScenario(t, s, "")
	a := order(t, r, "A1002")
	if !hasCode(a.Flags, "UPI_MDR") || !hasCode(a.Flags, "FEE_HIGH") {
		t.Errorf("a UPI fee was not queried: %+v", a.Flags)
	}
}

func TestArithmeticGapIsBookedVisibly(t *testing.T) {
	// The gateway prints net 970.00 for A1001 instead of 976.40.
	s := strings.Replace(settlementCSV, ",card,976.40", ",card,970.00", 1)
	r := runScenario(t, s, "")
	a := order(t, r, "A1001")
	if a.Status != "Short-settled" || a.Shortfall != 640 {
		t.Errorf("A1001 %s shortfall %d", a.Status, a.Shortfall)
	}
	b, e := r.Batches[0], r.Journal[0]
	if b.Unexplained != -640 || e.Debits != e.Credits {
		t.Errorf("unexplained %d, journal %d/%d", b.Unexplained, e.Debits, e.Credits)
	}
	found := false
	for _, l := range e.Lines {
		if l.Account == AccUnexplained && l.Debit == 640 {
			found = true
		}
	}
	if !found {
		t.Errorf("the gap was not booked to the unexplained account: %+v", e.Lines)
	}
}

func TestHundredfoldUnitWarning(t *testing.T) {
	p := scenarioProfile()
	o, _ := ParseOrders(ordersCSV, INR, Major, DMY, p.Zone())
	paise := "type,order_id,amount,fee,tax,net,method\npayment,A1001,100000,2000,360,97640,card\npayment,A1002,50000,0,0,50000,upi\n"
	s, err := ParseSettlement(paise, INR, Major, DMY, p.Zone()) // wrongly imported as rupees
	if err != nil {
		t.Fatal(err)
	}
	r := Reconcile(Input{Profile: p, Orders: o, Settlement: s})
	if len(r.Warnings) == 0 || !strings.Contains(r.Warnings[0], "100 times") {
		t.Errorf("no unit warning: %v", r.Warnings)
	}
}

func TestDuplicateLineCountedOnce(t *testing.T) {
	s := settlementCSV + "L1,payment,A1001,1000.00,20.00,3.60,0,03/12/2026,S1,UTR987654321,card,976.40\n"
	r := runScenario(t, s, "")
	if r.Batches[0].Net != 203_967 {
		t.Errorf("a repeated line changed the payout: %d", r.Batches[0].Net)
	}
	dup := false
	for _, u := range r.Unmatched {
		dup = dup || hasCode(u.Flags, "DUPLICATE_LINE")
	}
	if !dup {
		t.Error("a repeated line was not reported")
	}
}

func TestCGSTSGSTSplitKeepsTheOddPaisa(t *testing.T) {
	p := scenarioProfile()
	p.GSTSplit = "cgst_sgst"
	e := journalEntry(Batch{ID: "S", Payments: 10_000, Fees: 200, Tax: 37, Net: 9_763}, p, INR)
	var cgst, sgst int64
	for _, l := range e.Lines {
		switch l.Account {
		case AccCGST:
			cgst = l.Debit
		case AccSGST:
			sgst = l.Debit
		}
	}
	if cgst != 18 || sgst != 19 || e.Debits != e.Credits {
		t.Errorf("CGST %d SGST %d, journal %d/%d", cgst, sgst, e.Debits, e.Credits)
	}
}

func TestPhilippineWithholdingAndSmallMerchant(t *testing.T) {
	p := NewProfile("PH gateway", "PH")
	p.CycleDays = 1
	p.SmallMerchant = true
	p.Methods = []MethodRate{{Method: "card", PercentPPM: 35_000, FixedMinor: 1_500}}
	orders := "Order ID,Date,Amount,Method\nPH-1,12/01/2026,\"1,000.00\",card\n"
	// card 3.5% + ₱15 on ₱1,000 = ₱50.00; VAT 12% = ₱6.00; withholding 0.5% of ₱1,000 = ₱5.00
	// net = 1000 − 50 − 6 − 5 = 939.00
	settle := "type,order_id,amount,fee,vat,withholding_tax,net,payout_id,payout_date\npayment,PH-1,\"₱1,000.00\",50.00,6.00,5.00,939.00,PO1,12/02/2026\n"
	o, err := ParseOrders(orders, PHP, Major, MDY, p.Zone())
	if err != nil {
		t.Fatal(err)
	}
	s, err := ParseSettlement(settle, PHP, Major, MDY, p.Zone())
	if err != nil {
		t.Fatal(err)
	}
	f2307 := int64(400)
	r := Reconcile(Input{Profile: p, Orders: o, Settlement: s, Form2307: &f2307})
	a := order(t, r, "PH-1")
	if hasCode(a.Flags, "FEE_HIGH") || hasCode(a.Flags, "WHT_MISMATCH") || hasCode(a.Flags, "TAX_MISMATCH") || hasCode(a.Flags, "ARITH_SHORT") {
		t.Errorf("a correct PH line was flagged: %+v", a.Flags)
	}
	if !hasCode(a.Flags, "BSP_FEE") {
		t.Error("a fee charged to a declared small merchant after 4 Jul 2026 was not queried")
	}
	if r.Withheld != 500 || r.Form2307Diff != -100 {
		t.Errorf("withheld %d, 2307 difference %d", r.Withheld, r.Form2307Diff)
	}
	e := r.Journal[0]
	ok := false
	for _, l := range e.Lines {
		ok = ok || (l.Account == AccCWT && l.Debit == 500)
	}
	if !ok || e.Debits != e.Credits {
		t.Errorf("PH journal %+v", e)
	}
}

func TestMissingCycleNeverCallsAnOrderLateOrFine(t *testing.T) {
	p := scenarioProfile()
	p.CycleDays = 0
	o, _ := ParseOrders(ordersCSV, INR, Major, DMY, p.Zone())
	s, _ := ParseSettlement(settlementCSV, INR, Major, DMY, p.Zone())
	r := Reconcile(Input{Profile: p, Orders: o, Settlement: s})
	for _, id := range []string{"A1003", "A1004"} {
		if a := order(t, r, id); a.Status != "Not in report" || a.Level != Warn {
			t.Errorf("%s without a cycle: %s %s", id, a.Status, a.Level)
		}
	}
}

func TestBankMatchByAmountOnlyAndMissing(t *testing.T) {
	noRef := "Date,Description,Credit\n01/12/2026,opening,1.00\n04/12/2026,NEFT CR GATEWAY,2039.67\n10/12/2026,other,5.00\n"
	r := runScenario(t, settlementCSV, noRef)
	if b := r.Batches[0]; b.BankLevel != OK || !strings.Contains(b.BankText, "amount and date only") {
		t.Errorf("%s %s", b.BankLevel, b.BankText)
	}
	none := "Date,Description,Credit\n01/12/2026,x,1.00\n10/12/2026,y,5.00\n"
	r = runScenario(t, settlementCSV, none)
	if b := r.Batches[0]; b.BankLevel != Bad {
		t.Errorf("a payout absent from the bank statement read as %s: %s", b.BankLevel, b.BankText)
	}
	r = runScenario(t, settlementCSV, "")
	if b := r.Batches[0]; b.BankLevel != Info || !strings.Contains(b.BankText, "not checked") {
		t.Errorf("no bank file read as %s", b.BankLevel)
	}
}

func TestJournalDebitsTheBankOnlyWithWhatArrived(t *testing.T) {
	none := "Date,Description,Credit\n01/12/2026,x,1.00\n10/12/2026,y,5.00\n"
	r := runScenario(t, settlementCSV, none)
	e := r.Journal[0]
	for _, l := range e.Lines {
		if l.Account == AccBank {
			t.Errorf("a payout missing from the bank statement was debited to the bank: %+v", l)
		}
		if l.Account == AccNotReceived && l.Debit != 203_967 {
			t.Errorf("claim on the gateway %d, want 203967", l.Debit)
		}
	}
	if e.Debits != e.Credits {
		t.Errorf("journal does not balance: %d vs %d", e.Debits, e.Credits)
	}
	// Received in full: the whole net goes to the bank, no claim line.
	full := "Date,Narration,Credit\n03/12/2026,NEFT CR RAZORPAY UTR987654321,2039.67\n"
	r = runScenario(t, settlementCSV, full)
	for _, l := range r.Journal[0].Lines {
		if l.Account == AccNotReceived || (l.Account == AccBank && l.Debit != 203_967) {
			t.Errorf("a payout received in full booked %+v", l)
		}
	}
}

// A refund usually lands in a later report than its payment. The order
// export is ₹1,000, the shop recorded the refund, and the payment was settled
// in last month's report: that is a normal refund, not a double one.
func TestRefundOfAnEarlierPaymentIsNotADoubleRefund(t *testing.T) {
	p := scenarioProfile()
	o, err := ParseOrders("Order ID,Order date,Total,Payment status,Refunded amount\nB1,25/11/2026,1000.00,refunded,1000.00\nB2,25/11/2026,1000.00,refunded,2000.00\n", INR, Major, DMY, p.Zone())
	if err != nil {
		t.Fatal(err)
	}
	s, err := ParseSettlement("entity_id,type,order_id,amount,fee,tax,settled_at,settlement_id,method,net\n"+
		"R1,refund,B1,1000.00,0,0,04/12/2026,S2,card,-1000.00\n"+
		"R2,refund,B2,1000.00,0,0,04/12/2026,S2,card,-1000.00\nR3,refund,B2,1000.00,0,0,04/12/2026,S2,card,-1000.00\n", INR, Major, DMY, p.Zone())
	if err != nil {
		t.Fatal(err)
	}
	r := Reconcile(Input{Profile: p, Orders: o, Settlement: s})
	b1 := order(t, r, "B1")
	if hasCode(b1.Flags, "REFUND_OVER") || b1.Shortfall != 0 || b1.Status != "Before this report" {
		t.Errorf("a refund of an earlier payment read as %s, short %d: %+v", b1.Status, b1.Shortfall, b1.Flags)
	}
	b2 := order(t, r, "B2")
	if !hasCode(b2.Flags, "REFUND_OVER") || b2.Shortfall != 100_000 {
		t.Errorf("₹2,000 refunded on a ₹1,000 order not caught: short %d %+v", b2.Shortfall, b2.Flags)
	}
	if r.Shortfall != 100_000 {
		t.Errorf("money at risk %d, want 100000 (only B2's excess)", r.Shortfall)
	}
}

func TestCancelledAndFullyRefundedIsNotChargedTwice(t *testing.T) {
	p := scenarioProfile()
	o, err := ParseOrders("Order ID,Order date,Total,Payment status\nC1,01/12/2026,500.00,cancelled\nC2,01/12/2026,500.00,cancelled\n", INR, Major, DMY, p.Zone())
	if err != nil {
		t.Fatal(err)
	}
	s, err := ParseSettlement("entity_id,type,order_id,amount,fee,tax,settled_at,settlement_id,method,net\n"+
		"P1,payment,C1,500.00,10.00,1.80,03/12/2026,S1,card,488.20\nF1,refund,C1,500.00,0,0,03/12/2026,S1,card,-500.00\n"+
		"P2,payment,C2,500.00,10.00,1.80,03/12/2026,S1,card,488.20\n", INR, Major, DMY, p.Zone())
	if err != nil {
		t.Fatal(err)
	}
	r := Reconcile(Input{Profile: p, Orders: o, Settlement: s})
	if c1 := order(t, r, "C1"); c1.Status == "Charged twice?" || !hasCode(c1.Flags, "SKIP_REFUNDED") {
		t.Errorf("a cancelled order paid and refunded in full read as %s: %+v", c1.Status, c1.Flags)
	}
	if c2 := order(t, r, "C2"); c2.Status != "Charged twice?" {
		t.Errorf("a cancelled order the gateway kept the money for read as %s", c2.Status)
	}
}

func TestPhilippineLatePayoutDoesNotCiteRBI(t *testing.T) {
	p := NewProfile("PH gateway", "PH")
	p.CycleDays = 1
	o, err := ParseOrders("Order ID,Date,Amount\nPH-1,12/02/2026,500.00\nPH-2,12/01/2026,700.00\n", PHP, Major, MDY, p.Zone())
	if err != nil {
		t.Fatal(err)
	}
	s, err := ParseSettlement("type,order_id,amount,fee,net,payout_id,payout_date\npayment,PH-2,700.00,0,700.00,PO1,12/03/2026\n", PHP, Major, MDY, p.Zone())
	if err != nil {
		t.Fatal(err)
	}
	r := Reconcile(Input{Profile: p, Orders: o, Settlement: s})
	a := order(t, r, "PH-1")
	if a.Status != "Unsettled" {
		t.Fatalf("PH-1 %s", a.Status)
	}
	for _, f := range a.Flags {
		if strings.Contains(f.Text, "RBI") {
			t.Errorf("a Philippine payout judged by an Indian regulator: %s", f.Text)
		}
	}
}
