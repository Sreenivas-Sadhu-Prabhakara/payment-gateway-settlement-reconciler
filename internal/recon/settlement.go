package recon

import (
	"fmt"
	"strings"
	"time"
)

// LineType is what a settlement line did to the merchant's money.
type LineType string

const (
	Payment    LineType = "payment"
	Refund     LineType = "refund"
	Chargeback LineType = "chargeback"
	// Reversal is a chargeback the merchant won back.
	Reversal LineType = "chargeback_reversal"
	// Adjustment is anything else: a batch fee, a manual credit, a type word
	// this tool did not recognise.
	Adjustment LineType = "adjustment"
)

// Line is one row of the gateway's settlement or payout report. Gross, Fee,
// Tax and Withholding are as printed; Net is signed, positive when money was
// credited to the merchant and negative when taken back.
type Line struct {
	Line         int      `json:"line"`
	Type         LineType `json:"type"`
	TypeText     string   `json:"typeText"`
	Recognised   bool     `json:"recognised"`
	LineID       string   `json:"lineId"`
	OrderID      string   `json:"orderId"`
	PaymentID    string   `json:"paymentId"`
	Gross        int64    `json:"gross"`
	Fee          int64    `json:"fee"`
	Tax          int64    `json:"tax"`
	Withholding  int64    `json:"withholding"`
	Net          int64    `json:"net"`
	Settled      bool     `json:"settled"`
	Held         bool     `json:"held"`
	SettlementID string   `json:"settlementId"`
	SettledOn    Date     `json:"settledOn"`
	UTR          string   `json:"utr"`
	Method       string   `json:"method"`
	Date         Date     `json:"date"`
}

// Settlement is a parsed settlement report.
type Settlement struct {
	Lines   []Line      `json:"lines"`
	Columns []ColumnUse `json:"columns"`
	Notes   []string    `json:"notes"`
	HasTax  bool        `json:"hasTax"`
	HasWHT  bool        `json:"hasWithholding"`
	HasID   bool        `json:"hasLineId"`
}

const (
	sType     = "type"
	sLineID   = "lineid"
	sOrder    = "orderid"
	sPayment  = "paymentid"
	sGross    = "gross"
	sFee      = "fee"
	sTax      = "tax"
	sWHT      = "wht"
	sNet      = "net"
	sCredit   = "credit"
	sDebit    = "debit"
	sBatch    = "settlementid"
	sSettled  = "settledon"
	sUTR      = "utr"
	sHold     = "onhold"
	sStatus   = "settled"
	sMethod   = "method"
	sDate     = "date"
	sCurrency = "currency"
)

var settlementFields = []string{sType, sLineID, sOrder, sPayment, sGross, sFee, sTax, sWHT, sNet, sCredit, sDebit, sBatch, sSettled, sUTR, sHold, sStatus, sMethod, sDate, sCurrency}

var settlementAliases = map[string][]string{
	sType:     {"type", "transactiontype", "entitytype", "txntype", "linetype", "category", "kind"},
	sLineID:   {"entityid", "lineid", "id", "transactionreference", "referenceid", "rowid", "transactionid"},
	sOrder:    {"orderid", "orderreceipt", "receipt", "merchantorderid", "merchantreference", "orderno", "ordernumber", "externalid"},
	sPayment:  {"paymentid", "pgpaymentid", "gatewaypaymentid", "paymentreference", "chargeid", "sourceid"},
	sGross:    {"amount", "grossamount", "gross", "transactionamount", "paymentamount", "orderamount", "txnamount"},
	sFee:      {"fee", "fees", "mdr", "mdrcharges", "charges", "pgcharges", "commission", "transactionfee", "processingfee", "feeamount", "gatewayfee"},
	sTax:      {"tax", "gst", "gstonfee", "taxonfee", "servicetax", "vat", "vatonfee", "feetax", "gstamount", "vatamount"},
	sWHT:      {"withholdingtax", "withholding", "wht", "cwt", "creditablewithholdingtax", "taxwithheld", "withheldtax"},
	sNet:      {"net", "netamount", "netpayable", "amountsettled", "settledamount", "netcredit", "netsettled"},
	sCredit:   {"credit", "creditamount", "cr"},
	sDebit:    {"debit", "debitamount", "dr"},
	sBatch:    {"settlementid", "payoutid", "batchid", "settlementbatchid", "settlementreference", "transferid", "payoutreference"},
	sSettled:  {"settledat", "settlementdate", "settledon", "payoutdate", "settledate", "transferdate", "payoutdatetime"},
	sUTR:      {"utr", "settlementutr", "bankreference", "bankutr", "payoututr", "banktransferreference"},
	sHold:     {"onhold", "hold", "held", "isonhold"},
	sStatus:   {"settled", "issettled", "settlementstatus", "status", "payoutstatus"},
	sMethod:   {"method", "paymentmethod", "paymentmode", "mode", "channel", "paymenttype", "paymentchannel"},
	sDate:     {"createdat", "transactiondate", "date", "txndate", "created", "paymentdate", "capturedat"},
	sCurrency: {"currency", "currencycode"},
}

var settlementTitles = map[string]string{
	sType: "Type", sLineID: "Line ID", sOrder: "Order ID", sPayment: "Payment ID", sGross: "Gross amount", sFee: "Fee (MDR)",
	sTax: "Tax on fee", sWHT: "Withholding tax", sNet: "Net amount", sCredit: "Credit", sDebit: "Debit", sBatch: "Settlement ID",
	sSettled: "Settled on", sUTR: "Bank UTR", sHold: "On hold", sStatus: "Settled?", sMethod: "Payment method", sDate: "Transaction date",
	sCurrency: "Currency",
}

var typeWords = map[string]LineType{
	"payment": Payment, "payments": Payment, "capture": Payment, "captured": Payment, "sale": Payment, "charge": Payment, "collection": Payment,
	"refund": Refund, "refunds": Refund, "refunded": Refund,
	"chargeback": Chargeback, "dispute": Chargeback, "disputelost": Chargeback, "chargebacklost": Chargeback,
	"chargebackreversal": Reversal, "disputewon": Reversal, "disputereversal": Reversal, "chargebackwon": Reversal,
	"adjustment": Adjustment, "adjustments": Adjustment, "settlementadjustment": Adjustment, "fee": Adjustment, "fees": Adjustment,
}

// ParseSettlement reads the gateway's settlement or payout report.
func ParseSettlement(text string, cur Currency, unit Unit, order DateOrder, zone *time.Location) (Settlement, error) {
	t, err := readTable(text, settlementFields, settlementAliases, []string{sType, sGross}, settlementTitles)
	if err != nil {
		return Settlement{}, err
	}
	out := Settlement{Columns: t.uses, Lines: []Line{}, Notes: []string{}, HasTax: t.present[sTax], HasWHT: t.present[sWHT], HasID: t.present[sLineID]}
	credDeb := t.present[sCredit] && t.present[sDebit]
	if !t.present[sNet] && !credDeb {
		return Settlement{}, fmt.Errorf("the settlement report has no net amount column (or a credit and a debit column): without what the gateway actually paid, nothing can be reconciled")
	}
	if !t.present[sOrder] && !t.present[sPayment] {
		return Settlement{}, fmt.Errorf("the settlement report has neither an order ID nor a payment ID column, so no line can be tied to an order")
	}
	if !t.present[sFee] {
		return Settlement{}, fmt.Errorf("the settlement report has no fee (MDR) column: the fee cannot be checked or booked")
	}
	if !out.HasTax {
		out.Notes = append(out.Notes, "The settlement report has no separate tax-on-fee column. The whole fee is booked as charges and no GST or VAT is split out: take the input tax from the gateway's own tax invoice.")
	}
	if !out.HasID {
		out.Notes = append(out.Notes, "The settlement report has no line ID column, so a line repeated by an overlapping export cannot be told apart from a genuine second line.")
	}
	if !t.present[sHold] && !t.present[sStatus] && !t.present[sBatch] && !t.present[sSettled] {
		out.Notes = append(out.Notes, "The settlement report has no on-hold, status, settlement ID or settlement date column: every line is read as settled, and no held payment can be found.")
	}
	var errs rowErrors
	flipped := 0
	for _, r := range t.rows {
		if isTotalRow(r) {
			out.Notes = append(out.Notes, fmt.Sprintf("Line %d reads as a total row and was skipped.", r.line))
			continue
		}
		l := Line{Line: r.line, TypeText: t.get(r, sType), LineID: t.get(r, sLineID), OrderID: t.get(r, sOrder), PaymentID: t.get(r, sPayment),
			SettlementID: t.get(r, sBatch), UTR: t.get(r, sUTR), Method: t.get(r, sMethod)}
		l.Type, l.Recognised = typeWords[Key(l.TypeText)]
		if !l.Recognised {
			l.Type = Adjustment
		}
		amount := func(field string, optional bool) int64 {
			parse := ParseAmount
			if optional {
				parse = ParseOptionalAmount
			}
			v, err := parse(t.get(r, field), cur, unit)
			if err != nil {
				errs.add(r.line, "%s: %v", settlementTitles[field], err)
			}
			return v
		}
		l.Gross = amount(sGross, l.Type == Adjustment)
		if l.Gross < 0 {
			l.Gross = -l.Gross // the type says which way the money went
		}
		l.Fee = amount(sFee, true)
		l.Tax = amount(sTax, true)
		l.Withholding = amount(sWHT, true)
		if credDeb && !t.present[sNet] {
			l.Net = amount(sCredit, true) - amount(sDebit, true)
		} else {
			l.Net = amount(sNet, false)
			if (l.Type == Refund || l.Type == Chargeback) && l.Net > 0 {
				l.Net = -l.Net
				flipped++
			}
		}
		if l.Type == Refund || l.Type == Chargeback || l.Type == Payment || l.Type == Reversal {
			// Reports print fees on refunds either as positive charges or with a
			// minus sign; both mean a charge. A real fee reversal arrives as its
			// own adjustment line.
			if l.Fee < 0 {
				l.Fee = -l.Fee
			}
			if l.Tax < 0 {
				l.Tax = -l.Tax
			}
			if l.Withholding < 0 {
				l.Withholding = -l.Withholding
			}
		}
		if l.Type != Adjustment && l.OrderID == "" && l.PaymentID == "" {
			errs.add(r.line, "a %s line with neither an order ID nor a payment ID cannot be tied to an order", l.Type)
		}
		if c := strings.ToUpper(t.get(r, sCurrency)); c != "" && c != string(cur) {
			errs.add(r.line, "currency is %s but this gateway settles in %s", c, cur)
		}
		if raw := t.get(r, sDate); raw != "" {
			if l.Date, err = ParseDate(raw, order, zone); err != nil {
				errs.add(r.line, "%s: %v", settlementTitles[sDate], err)
			}
		}
		if raw := t.get(r, sSettled); raw != "" {
			if l.SettledOn, err = ParseDate(raw, order, zone); err != nil {
				errs.add(r.line, "%s: %v", settlementTitles[sSettled], err)
			}
		}
		held, hErr := truthy(t.get(r, sHold), t.present[sHold])
		if hErr != nil {
			errs.add(r.line, "on hold: %v", hErr)
		}
		settled, sErr := settledWord(t.get(r, sStatus))
		switch {
		case held:
			l.Held = true
		case sErr == errHold:
			l.Held = true
		case sErr != nil:
			errs.add(r.line, "settled?: %v", sErr)
		case t.present[sStatus] && t.get(r, sStatus) != "":
			l.Settled = settled
		case t.present[sBatch] || t.present[sSettled]:
			l.Settled = l.SettlementID != "" || l.SettledOn != ""
		default:
			l.Settled = true
		}
		if l.Held {
			l.Settled = false
		}
		out.Lines = append(out.Lines, l)
	}
	if err := errs.err("settlement report"); err != nil {
		return Settlement{}, err
	}
	if len(out.Lines) == 0 {
		return Settlement{}, fmt.Errorf("the settlement report has headings but no lines under them")
	}
	if flipped > 0 {
		out.Notes = append(out.Notes, fmt.Sprintf("%d refund or chargeback lines printed a positive net; they were read as money taken back from you.", flipped))
	}
	return out, nil
}

var errHold = fmt.Errorf("on hold")

func truthy(s string, present bool) (bool, error) {
	if !present {
		return false, nil
	}
	switch Key(s) {
	case "", "0", "false", "no", "n", "f":
		return false, nil
	case "1", "true", "yes", "y", "t", "onhold", "hold", "held":
		return true, nil
	}
	return false, fmt.Errorf("%q is not yes or no", s)
}

func settledWord(s string) (bool, error) {
	switch Key(s) {
	case "1", "true", "yes", "y", "settled", "processed", "paid", "completed", "success", "transferred", "credited":
		return true, nil
	case "", "0", "false", "no", "n", "pending", "unsettled", "notsettled", "created", "scheduled", "queued", "processing", "inprogress":
		return false, nil
	case "onhold", "hold", "held", "blocked", "frozen":
		return false, errHold
	}
	return false, fmt.Errorf("%q is not a settlement status this tool knows (settled, pending or on hold)", s)
}
