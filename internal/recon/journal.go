package recon

import (
	"encoding/csv"
	"fmt"
	"io"
	"strings"
)

// The journal layout below is THIS TOOL'S OWN working layout: one row per
// account line with a date, a voucher reference, the account, a debit and a
// credit. It is not the import format of Tally, Zoho Books, QuickBooks or any
// other package, and not a prescribed statutory format. Map its columns to
// your accounting package before importing. Every account name is in this one
// file.

// JournalLine is one account line of an entry. Exactly one of Debit and Credit
// is non-zero.
type JournalLine struct {
	Account string `json:"account"`
	Debit   int64  `json:"debit"`
	Credit  int64  `json:"credit"`
}

// Entry books one payout.
type Entry struct {
	Date      Date          `json:"date"`
	Voucher   string        `json:"voucher"`
	Narration string        `json:"narration"`
	Lines     []JournalLine `json:"lines"`
	Debits    int64         `json:"debits"`
	Credits   int64         `json:"credits"`
}

// Account names.
const (
	AccBank        = "Bank: gateway payouts"
	AccCharges     = "Payment gateway charges (MDR)"
	AccRefunds     = "Refunds to customers"
	AccChargebacks = "Chargebacks"
	AccClearing    = "Gateway clearing: customer payments"
	AccAdjust      = "Gateway adjustments: investigate"
	AccUnexplained = "Unexplained settlement difference: investigate"
	AccNotReceived = "Payout not received in the bank: claim from the gateway"
	AccIGST        = "Input IGST on gateway charges"
	AccCGST        = "Input CGST on gateway charges"
	AccSGST        = "Input SGST on gateway charges"
	AccVAT         = "Input VAT on gateway charges"
	AccCWT         = "Creditable withholding tax (claim with BIR Form 2307)"
	AccTaxWithheld = "Tax withheld by the gateway (claim against its certificate)"
)

// journalEntry books a payout: the bank gets the net; the fee and the tax on
// it are split out so the tax can be claimed as input credit against the
// gateway's own tax invoice; refunds and chargebacks are shown gross; the
// customer payments clear the gateway clearing account, which the sale itself
// debited when it was booked. Any amount the lines do not explain is booked to
// a named suspense account, never spread over the others, so the entry always
// balances and the gap is always visible.
func journalEntry(b Batch, p Profile, cur Currency) Entry {
	e := Entry{Date: b.Date, Voucher: b.ID, Lines: []JournalLine{}}
	post := func(account string, debit int64) {
		switch {
		case debit > 0:
			e.Lines = append(e.Lines, JournalLine{Account: account, Debit: debit})
			e.Debits += debit
		case debit < 0:
			e.Lines = append(e.Lines, JournalLine{Account: account, Credit: -debit})
			e.Credits += -debit
		}
	}
	if b.BankLevel == Bad && b.Net > 0 {
		// The bank statement shows this payout short or missing: the bank is
		// debited only with what reached it, the rest is a claim on the gateway.
		post(AccBank, b.BankAmount)
		post(AccNotReceived, b.Net-b.BankAmount)
	} else {
		post(AccBank, b.Net)
	}
	post(AccCharges, b.Fees)
	switch {
	case p.Country == "PH":
		post(AccVAT, b.Tax)
	case p.GSTSplit == "cgst_sgst":
		// Split from the payout total; the gateway's invoice is final. An odd
		// paisa goes to SGST.
		half := b.Tax / 2
		post(AccCGST, half)
		post(AccSGST, b.Tax-half)
	default:
		post(AccIGST, b.Tax)
	}
	if p.Country == "PH" {
		post(AccCWT, b.Withholding)
	} else {
		post(AccTaxWithheld, b.Withholding)
	}
	post(AccRefunds, b.Refunds)
	post(AccChargebacks, b.Chargebacks-b.Reversals)
	post(AccClearing, -b.Payments)
	post(AccAdjust, -b.Adjustments)
	post(AccUnexplained, -b.Unexplained)
	parts := []string{fmt.Sprintf("%s payout %s", p.Name, b.ID)}
	if b.UTR != "" {
		parts = append(parts, "UTR "+b.UTR)
	}
	parts = append(parts, fmt.Sprintf("%d lines", b.Lines))
	e.Narration = strings.Join(parts, ", ")
	return e
}

// WriteJournalCSV writes the journal in this tool's own layout. While any
// figure in the profile is unconfirmed, every row says DRAFT.
func WriteJournalCSV(w io.Writer, r Result) error {
	c := csv.NewWriter(w)
	status := "checked settings"
	if r.Draft {
		status = "DRAFT: settings not confirmed"
	}
	if err := c.Write([]string{"status", "date", "voucher", "account", "debit", "credit", "currency", "narration"}); err != nil {
		return err
	}
	for _, e := range r.Journal {
		for _, l := range e.Lines {
			debit, credit := "", ""
			if l.Debit != 0 {
				debit = Decimal(l.Debit)
			}
			if l.Credit != 0 {
				credit = Decimal(l.Credit)
			}
			if err := c.Write([]string{status, string(e.Date), safeCell(e.Voucher), l.Account, debit, credit, string(r.Currency), safeCell(e.Narration)}); err != nil {
				return err
			}
		}
	}
	c.Flush()
	return c.Error()
}

// WriteOrdersCSV writes the per-order reconciliation.
func WriteOrdersCSV(w io.Writer, r Result) error {
	c := csv.NewWriter(w)
	if err := c.Write([]string{"order", "date", "amount", "status", "level", "captured", "fees", "tax_on_fees", "withholding", "refunded", "chargebacks", "net_received", "shortfall", "due_by", "payouts", "currency", "findings"}); err != nil {
		return err
	}
	for _, o := range r.Orders {
		texts := make([]string, len(o.Flags))
		for i, f := range o.Flags {
			texts[i] = f.Text
		}
		if err := c.Write([]string{safeCell(o.ID), string(o.Date), Decimal(o.Amount), o.Status, o.Level, Decimal(o.Captured), Decimal(o.Fees), Decimal(o.Tax),
			Decimal(o.Withholding), Decimal(o.Refunded), Decimal(o.Chargebacks), Decimal(o.NetReceived), Decimal(o.Shortfall), string(o.DueBy),
			safeCell(strings.Join(o.Batches, " ")), string(r.Currency), safeCell(strings.Join(texts, " | "))}); err != nil {
			return err
		}
	}
	c.Flush()
	return c.Error()
}

// safeCell stops a spreadsheet from running an imported ID as a formula.
func safeCell(s string) string {
	if s != "" && strings.ContainsRune("=+-@\t\r", rune(s[0])) {
		return "'" + s
	}
	return s
}
