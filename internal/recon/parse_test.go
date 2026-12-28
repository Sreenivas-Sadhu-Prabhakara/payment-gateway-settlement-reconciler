package recon

import (
	"strings"
	"testing"
)

var ist = NewProfile("x", "IN").Zone()

func TestOrdersRefuseItemRows(t *testing.T) {
	csv := "Order ID,Date,Amount\nA1,2026-12-01,100\nA1,2026-12-01,50\n"
	if _, err := ParseOrders(csv, INR, Major, DMY, ist); err == nil || !strings.Contains(err.Error(), "one row per order") {
		t.Errorf("an item-per-row export was accepted: %v", err)
	}
}

func TestOrdersWholeFileRefusedOnOneBadRow(t *testing.T) {
	csv := "Order ID,Date,Amount\nA1,2026-12-01,100\nA2,2026-12-01,\"1,5\"\nA3,2026-13-01,100\n"
	_, err := ParseOrders(csv, INR, Major, DMY, ist)
	if err == nil || !strings.Contains(err.Error(), "line 3") || !strings.Contains(err.Error(), "line 4") || !strings.Contains(err.Error(), "nothing was changed") {
		t.Errorf("bad rows not all listed: %v", err)
	}
}

func TestOrdersSkipsTotalRowAndBlankStatusIsNotPaid(t *testing.T) {
	csv := "Order ID,Date,Amount,Status\nA1,2026-12-01,100,paid\nA2,2026-12-01,100,\nTotal,,200,\n"
	o, err := ParseOrders(csv, INR, Major, DMY, ist)
	if err != nil {
		t.Fatal(err)
	}
	if len(o.Rows) != 2 || o.Rows[1].Kind != UnknownStatus {
		t.Errorf("rows %+v", o.Rows)
	}
}

func TestOrdersSemicolonAndCOD(t *testing.T) {
	csv := "order_id;created_at;amount;payment_method\nA1;2026-12-01;100;COD\n"
	o, err := ParseOrders(csv, INR, Major, DMY, ist)
	if err != nil {
		t.Fatal(err)
	}
	if o.Rows[0].Kind != Skip {
		t.Error("cash on delivery was expected from the gateway")
	}
}

func TestAmbiguousColumnsRefused(t *testing.T) {
	csv := "Order ID,Order Number,Date,Amount\nA1,1,2026-12-01,100\n"
	if _, err := ParseOrders(csv, INR, Major, DMY, ist); err == nil || !strings.Contains(err.Error(), "two columns") {
		t.Errorf("two order-ID columns were silently resolved: %v", err)
	}
}

func TestSettlementNeedsNetFeeAndIDs(t *testing.T) {
	cases := map[string]string{
		"type,order_id,amount,fee\npayment,A1,100,2\n":                     "net amount",
		"type,amount,fee,net\npayment,100,2,98\n":                          "order ID",
		"type,order_id,amount,net\npayment,A1,100,98\n":                    "fee",
		"type,order_id,amount,fee,net\npayment,,100,2,98\n":                "neither",
		"type,order_id,amount,fee,net,status\npayment,A1,100,2,98,maybe\n": "settlement status",
		"": "empty",
	}
	for in, want := range cases {
		if _, err := ParseSettlement(in, INR, Major, DMY, ist); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%q: error %v, want one mentioning %q", in, err, want)
		}
	}
}

func TestSettlementStatusAndHold(t *testing.T) {
	csv := "type,order_id,amount,fee,net,status\npayment,A1,100,2,98,settled\npayment,A2,100,2,98,pending\npayment,A3,100,2,98,on_hold\n"
	s, err := ParseSettlement(csv, INR, Major, DMY, ist)
	if err != nil {
		t.Fatal(err)
	}
	if !s.Lines[0].Settled || s.Lines[1].Settled || s.Lines[1].Held || !s.Lines[2].Held || s.Lines[2].Settled {
		t.Errorf("%+v", s.Lines)
	}
}

func TestSettlementCreditDebitAndUnsignedRefund(t *testing.T) {
	csv := "type,payment_id,amount,fee,credit,debit\npayment,p1,100,2,98,\nrefund,p1,40,0,,40\n"
	s, err := ParseSettlement(csv, INR, Major, DMY, ist)
	if err != nil {
		t.Fatal(err)
	}
	if s.Lines[0].Net != 9_800 || s.Lines[1].Net != -4_000 {
		t.Errorf("%+v", s.Lines)
	}
	unsigned := "type,payment_id,amount,fee,net\nrefund,p1,40,0,40\n"
	s, err = ParseSettlement(unsigned, INR, Major, DMY, ist)
	if err != nil {
		t.Fatal(err)
	}
	if s.Lines[0].Net != -4_000 || len(s.Notes) == 0 {
		t.Errorf("an unsigned refund was read as money in: %+v %v", s.Lines, s.Notes)
	}
}

func TestUnknownTypeIsLoud(t *testing.T) {
	p := scenarioProfile()
	o, _ := ParseOrders("Order ID,Date,Amount\nA1,2026-12-01,100\n", INR, Major, DMY, p.Zone())
	s, err := ParseSettlement("type,order_id,amount,fee,net,settlement_id\nmystery,,0,0,-25,S1\npayment,A1,100,2,97.64,S1\n", INR, Major, DMY, p.Zone())
	if err != nil {
		t.Fatal(err)
	}
	r := Reconcile(Input{Profile: p, Orders: o, Settlement: s})
	loud := false
	for _, w := range r.Warnings {
		loud = loud || strings.Contains(w, "mystery")
	}
	if !loud || r.Batches[0].Adjustments != -2_500 || r.Journal[0].Debits != r.Journal[0].Credits {
		t.Errorf("warnings %v batch %+v", r.Warnings, r.Batches[0])
	}
}

func TestBankRefusesSignedSingleColumn(t *testing.T) {
	if _, err := ParseBank("Date,Narration,Amount\n01/12/2026,x,100\n", INR, Major, DMY, ist); err == nil {
		t.Error("a statement without a credit column was guessed")
	}
}

func TestProfileValidation(t *testing.T) {
	p := NewProfile("  Razorpay  ", "IN")
	p.Methods = append(p.Methods, MethodRate{Method: "upi "})
	if err := p.Validate(); err == nil {
		t.Error("UPI listed twice was accepted")
	}
	p = NewProfile("Razorpay", "IN")
	if err := p.Validate(); err != nil || p.Name != "Razorpay" {
		t.Errorf("%v %q", err, p.Name)
	}
	p.Methods[0].PercentPPM = 25 * ppmPerPercent
	if err := p.Validate(); err == nil {
		t.Error("a 25% rate was accepted")
	}
	q := NewProfile("PayMongo", "XX")
	if err := q.Validate(); err == nil {
		t.Error("unknown country accepted")
	}
}
