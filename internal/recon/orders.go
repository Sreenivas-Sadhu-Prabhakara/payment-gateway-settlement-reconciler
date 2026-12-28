package recon

import (
	"fmt"
	"strings"
	"time"
)

// OrderKind says whether an order is one the gateway should have paid out.
type OrderKind string

const (
	// Expect is a paid order: money was collected through the gateway.
	Expect OrderKind = "expect"
	// Skip is cancelled, failed, unpaid or cash on delivery: nothing to settle.
	Skip OrderKind = "skip"
	// UnknownStatus is a status word this tool does not know. It is never
	// guessed into either of the others.
	UnknownStatus OrderKind = "unknown"
)

// Order is one row of the shop's own order export.
type Order struct {
	Line       int       `json:"line"`
	ID         string    `json:"id"`
	Date       Date      `json:"date"`
	Amount     int64     `json:"amount"`
	Status     string    `json:"status"`
	Kind       OrderKind `json:"kind"`
	Method     string    `json:"method"`
	PaymentID  string    `json:"paymentId"`
	Refunded   int64     `json:"refunded"`
	HasRefunds bool      `json:"hasRefunds"`
}

// Orders is a parsed order export.
type Orders struct {
	Rows    []Order     `json:"rows"`
	Columns []ColumnUse `json:"columns"`
	Notes   []string    `json:"notes"`
}

const (
	oID       = "orderid"
	oDate     = "date"
	oAmount   = "amount"
	oStatus   = "status"
	oMethod   = "method"
	oPayment  = "paymentid"
	oRefunded = "refunded"
	oCurrency = "currency"
)

var orderFields = []string{oID, oDate, oAmount, oStatus, oMethod, oPayment, oRefunded, oCurrency}

var orderAliases = map[string][]string{
	oID:       {"orderid", "orderno", "ordernumber", "order", "ordername", "orderreceipt", "receipt", "merchantorderid", "merchantreference", "orderref", "orderreference"},
	oDate:     {"orderdate", "date", "createdat", "created", "orderedat", "placedat", "datecreated", "orderdatetime", "paidat"},
	oAmount:   {"amount", "ordertotal", "total", "totalamount", "grandtotal", "orderamount", "amountpaid", "paidamount", "totalpaid", "ordervalue"},
	oStatus:   {"status", "paymentstatus", "financialstatus", "orderstatus"},
	oMethod:   {"method", "paymentmethod", "paymentmode", "mode", "paymenttype"},
	oPayment:  {"paymentid", "transactionid", "txnid", "gatewaypaymentid", "gatewaytransactionid", "pgtransactionid", "gatewayreference"},
	oRefunded: {"refunded", "refundedamount", "refundamount", "amountrefunded", "totalrefunded"},
	oCurrency: {"currency", "currencycode"},
}

var orderTitles = map[string]string{
	oID: "Order ID", oDate: "Order date", oAmount: "Order amount", oStatus: "Payment status", oMethod: "Payment method",
	oPayment: "Gateway payment ID", oRefunded: "Refunded amount", oCurrency: "Currency",
}

var (
	expectWords = map[string]bool{"paid": true, "captured": true, "success": true, "successful": true, "completed": true, "complete": true,
		"settled": true, "fulfilled": true, "delivered": true, "shipped": true, "refunded": true, "partiallyrefunded": true, "partialrefund": true}
	skipWords = map[string]bool{"cancelled": true, "canceled": true, "failed": true, "failure": true, "pending": true, "unpaid": true,
		"voided": true, "void": true, "abandoned": true, "authorized": true, "authorised": true, "expired": true, "cod": true, "cashondelivery": true}
)

// ParseOrders reads the shop's order export: one row per order. A file with
// one row per item (the same order ID on several rows) is refused, because
// adding up its rows would double the money expected.
func ParseOrders(text string, cur Currency, unit Unit, order DateOrder, zone *time.Location) (Orders, error) {
	t, err := readTable(text, orderFields, orderAliases, []string{oID, oDate, oAmount}, orderTitles)
	if err != nil {
		return Orders{}, err
	}
	out := Orders{Columns: t.uses, Rows: []Order{}, Notes: []string{}}
	if !t.present[oStatus] {
		out.Notes = append(out.Notes, "The order file has no payment status column: every order is read as paid through the gateway. Remove cash-on-delivery and cancelled orders first, or they will show as unsettled.")
	}
	if !t.present[oMethod] {
		out.Notes = append(out.Notes, "The order file has no payment method column: the method is taken from the settlement report where it has one.")
	}
	var errs rowErrors
	seen := map[string]int{}
	for _, r := range t.rows {
		if isTotalRow(r) {
			out.Notes = append(out.Notes, fmt.Sprintf("Line %d reads as a total row and was skipped.", r.line))
			continue
		}
		o := Order{Line: r.line, ID: t.get(r, oID), Status: t.get(r, oStatus), Method: t.get(r, oMethod), PaymentID: t.get(r, oPayment)}
		if o.ID == "" {
			errs.add(r.line, "no order ID")
			continue
		}
		if first, dup := seen[o.ID]; dup {
			errs.add(r.line, "order %q is also on line %d; export one row per order, not one row per item", o.ID, first)
			continue
		}
		seen[o.ID] = r.line
		if o.Date, err = ParseDate(t.get(r, oDate), order, zone); err != nil {
			errs.add(r.line, "%v", err)
		}
		if o.Amount, err = ParseAmount(t.get(r, oAmount), cur, unit); err != nil {
			errs.add(r.line, "%v", err)
		} else if o.Amount < 0 {
			errs.add(r.line, "order amount is negative")
		}
		if t.present[oRefunded] {
			o.HasRefunds = true
			if o.Refunded, err = ParseOptionalAmount(t.get(r, oRefunded), cur, unit); err != nil {
				errs.add(r.line, "refunded amount: %v", err)
			}
			if o.Refunded < 0 {
				o.Refunded = -o.Refunded
			}
		}
		if c := strings.ToUpper(strings.TrimSpace(t.get(r, oCurrency))); c != "" && c != string(cur) {
			errs.add(r.line, "currency is %s but this gateway settles in %s", c, cur)
		}
		o.Kind = classifyStatus(o.Status)
		if t.present[oStatus] && o.Status == "" {
			o.Kind = UnknownStatus // a blank status in a status column is not "paid"
		}
		if k := Key(o.Method); k == "cod" || k == "cashondelivery" || k == "cash" {
			o.Kind = Skip
		}
		out.Rows = append(out.Rows, o)
	}
	if err := errs.err("order file"); err != nil {
		return Orders{}, err
	}
	if len(out.Rows) == 0 {
		return Orders{}, fmt.Errorf("the order file has headings but no orders under them")
	}
	return out, nil
}

func classifyStatus(s string) OrderKind {
	k := Key(s)
	switch {
	case k == "":
		return Expect
	case expectWords[k]:
		return Expect
	case skipWords[k]:
		return Skip
	}
	return UnknownStatus
}
