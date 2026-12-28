package recon

import (
	"fmt"
	"time"
)

// Credit is one money-in row of the merchant's own bank statement.
type Credit struct {
	Line   int    `json:"line"`
	Date   Date   `json:"date"`
	Amount int64  `json:"amount"`
	Text   string `json:"text"`
}

// Bank is a parsed bank statement: only its credits are kept.
type Bank struct {
	Credits []Credit    `json:"credits"`
	Columns []ColumnUse `json:"columns"`
	From    Date        `json:"from"`
	To      Date        `json:"to"`
	Notes   []string    `json:"notes"`
}

const (
	bDate   = "date"
	bCredit = "credit"
	bDebit  = "debit"
	bText   = "narration"
	bRef    = "reference"
)

var bankFields = []string{bDate, bCredit, bDebit, bText, bRef}

var bankAliases = map[string][]string{
	bDate:   {"date", "txndate", "transactiondate", "postingdate", "trandate", "postdate"},
	bCredit: {"credit", "deposit", "deposits", "depositamount", "depositamt", "creditamount", "cr", "amountin", "moneyin"},
	bDebit:  {"debit", "withdrawal", "withdrawals", "withdrawalamount", "withdrawalamt", "debitamount", "dr", "amountout", "moneyout"},
	bText:   {"narration", "description", "particulars", "remarks", "details", "transactiondetails", "transactiondescription"},
	bRef:    {"reference", "refno", "referenceno", "chequeno", "chqrefno", "utr", "transactionreference", "refnochequeno"},
}

var bankTitles = map[string]string{bDate: "Date", bCredit: "Credit", bDebit: "Debit", bText: "Narration", bRef: "Reference"}

// ParseBank reads a bank statement export with a separate credit column. A
// statement with one signed amount column is refused: which sign means money
// in differs from bank to bank, and guessing wrong would turn every payout
// into a missing one.
func ParseBank(text string, cur Currency, unit Unit, order DateOrder, zone *time.Location) (Bank, error) {
	t, err := readTable(text, bankFields, bankAliases, []string{bDate, bCredit}, bankTitles)
	if err != nil {
		return Bank{}, err
	}
	out := Bank{Columns: t.uses, Credits: []Credit{}, Notes: []string{}}
	if !t.present[bText] && !t.present[bRef] {
		out.Notes = append(out.Notes, "The bank statement has no narration or reference column: payouts can be matched by exact amount only, so a short payout cannot be found.")
	}
	var errs rowErrors
	for _, r := range t.rows {
		if isTotalRow(r) {
			continue
		}
		d, err := ParseDate(t.get(r, bDate), order, zone)
		if err != nil {
			if t.get(r, bDate) == "" {
				continue // opening and closing balance rows carry no date
			}
			errs.add(r.line, "%v", err)
			continue
		}
		if out.From == "" || d < out.From {
			out.From = d
		}
		if d > out.To {
			out.To = d
		}
		amt, err := ParseOptionalAmount(t.get(r, bCredit), cur, unit)
		if err != nil {
			errs.add(r.line, "credit: %v", err)
			continue
		}
		if amt <= 0 {
			continue
		}
		out.Credits = append(out.Credits, Credit{Line: r.line, Date: d, Amount: amt, Text: Key(t.get(r, bText) + " " + t.get(r, bRef))})
	}
	if err := errs.err("bank statement"); err != nil {
		return Bank{}, err
	}
	if out.From == "" {
		return Bank{}, fmt.Errorf("the bank statement has headings but no dated rows under them")
	}
	return out, nil
}
