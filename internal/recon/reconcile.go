package recon

import (
	"fmt"
	"sort"
	"strings"
)

// Flag levels, worst first.
const (
	Bad  = "bad"
	Warn = "warn"
	Info = "info"
	OK   = "ok"
)

var levelRank = map[string]int{Bad: 0, Warn: 1, Info: 2, OK: 3}

// Flag is one finding, always in words that say what the number is and what
// rule it came from.
type Flag struct {
	Code  string `json:"code"`
	Level string `json:"level"`
	Text  string `json:"text"`
}

// OrderResult is one order of the shop's export, reconciled.
type OrderResult struct {
	Line        int      `json:"line"`
	ID          string   `json:"id"`
	Date        Date     `json:"date"`
	Amount      int64    `json:"amount"`
	Method      string   `json:"method"`
	StatusText  string   `json:"statusText"`
	Level       string   `json:"level"`
	Status      string   `json:"status"`
	Flags       []Flag   `json:"flags"`
	MatchedBy   string   `json:"matchedBy"`
	DueBy       Date     `json:"dueBy"`
	Captured    int64    `json:"captured"`
	Fees        int64    `json:"fees"`
	Tax         int64    `json:"tax"`
	Withholding int64    `json:"withholding"`
	Refunded    int64    `json:"refunded"`
	Chargebacks int64    `json:"chargebacks"`
	NetReceived int64    `json:"netReceived"`
	Shortfall   int64    `json:"shortfall"`
	Lines       []int    `json:"lines"`
	Batches     []string `json:"batches"`
}

// LineResult is a settlement line that is not tied to an order, or is held.
type LineResult struct {
	Line      int      `json:"line"`
	Type      LineType `json:"type"`
	TypeText  string   `json:"typeText"`
	OrderID   string   `json:"orderId"`
	PaymentID string   `json:"paymentId"`
	Gross     int64    `json:"gross"`
	Net       int64    `json:"net"`
	Level     string   `json:"level"`
	Flags     []Flag   `json:"flags"`
}

// Batch is one payout: the settled lines that share a settlement ID (or, when
// the report has none, a settlement date and UTR).
type Batch struct {
	ID          string   `json:"id"`
	Date        Date     `json:"date"`
	UTR         string   `json:"utr"`
	Lines       int      `json:"lines"`
	Payments    int64    `json:"payments"`
	Refunds     int64    `json:"refunds"`
	Chargebacks int64    `json:"chargebacks"`
	Reversals   int64    `json:"reversals"`
	Adjustments int64    `json:"adjustments"`
	Fees        int64    `json:"fees"`
	Tax         int64    `json:"tax"`
	Withholding int64    `json:"withholding"`
	Net         int64    `json:"net"`
	Unexplained int64    `json:"unexplained"`
	BankLevel   string   `json:"bankLevel"`
	BankText    string   `json:"bankText"`
	BankAmount  int64    `json:"bankAmount"`
	BankLine    int      `json:"bankLine"`
	Notes       []string `json:"notes"`
}

// Result is a whole reconciliation.
type Result struct {
	Profile      string         `json:"profile"`
	Country      string         `json:"country"`
	Currency     Currency       `json:"currency"`
	Draft        bool           `json:"draft"`
	DraftReasons []string       `json:"draftReasons"`
	From         Date           `json:"from"`
	To           Date           `json:"to"`
	Warnings     []string       `json:"warnings"`
	Orders       []OrderResult  `json:"orders"`
	Unmatched    []LineResult   `json:"unmatched"`
	Held         []LineResult   `json:"held"`
	Batches      []Batch        `json:"batches"`
	Journal      []Entry        `json:"journal"`
	Counts       map[string]int `json:"counts"`
	BankChecked  bool           `json:"bankChecked"`
	Withheld     int64          `json:"withheld"`
	Form2307     *int64         `json:"form2307"`
	Form2307Diff int64          `json:"form2307Diff"`
	TotalNet     int64          `json:"totalNet"`
	TotalFees    int64          `json:"totalFees"`
	TotalTax     int64          `json:"totalTax"`
	Shortfall    int64          `json:"shortfall"`
}

// Input is what one reconciliation runs on. Bank and Form2307 are optional.
type Input struct {
	Profile    Profile
	Orders     Orders
	Settlement Settlement
	Bank       *Bank
	Form2307   *int64
}

// Reconcile matches every settlement line to an order, checks each one against
// the agreement in the profile, groups settled lines into payouts, checks the
// payouts against the bank, and books each payout as a journal entry.
//
// Every order in the export gets exactly one status and every settlement line
// lands somewhere visible: on an order, in the unmatched list, or as a
// payout-level adjustment. Nothing is dropped.
func Reconcile(in Input) Result {
	p, cur := in.Profile, in.Profile.Currency()
	res := Result{Profile: p.Name, Country: p.Country, Currency: cur, Warnings: []string{}, Orders: []OrderResult{},
		Unmatched: []LineResult{}, Held: []LineResult{}, Batches: []Batch{}, Journal: []Entry{}, Counts: map[string]int{}}
	res.DraftReasons = p.Unconfirmed()
	res.Draft = len(res.DraftReasons) > 0
	if res.DraftReasons == nil {
		res.DraftReasons = []string{}
	}
	money := func(v int64) string { return Format(v, cur) }

	// 1. Duplicate lines from an overlapping export are counted once, loudly.
	lines := make([]Line, 0, len(in.Settlement.Lines))
	firstAt := map[string]int{}
	for _, l := range in.Settlement.Lines {
		if in.Settlement.HasID && l.LineID != "" {
			k := string(l.Type) + "|" + l.LineID
			if at, dup := firstAt[k]; dup {
				res.Unmatched = append(res.Unmatched, lineResult(l, Warn, Flag{"DUPLICATE_LINE", Warn,
					fmt.Sprintf("Line %d repeats line ID %s from line %d. It was counted once; check whether two exports overlap.", l.Line, l.LineID, at)}))
				continue
			}
			firstAt[k] = l.Line
		}
		lines = append(lines, l)
	}

	// 2. Coverage of the report: the span of its settlement dates.
	for _, l := range lines {
		d := l.SettledOn
		if d == "" {
			continue
		}
		if res.From == "" || d < res.From {
			res.From = d
		}
		if d > res.To {
			res.To = d
		}
	}
	if res.To == "" {
		for _, l := range lines {
			if l.Date != "" && (res.From == "" || l.Date < res.From) {
				res.From = l.Date
			}
			if l.Date > res.To {
				res.To = l.Date
			}
		}
	}

	// 3. Match lines to orders.
	orders := in.Orders.Rows
	byID, byIDKey, byPay, byPayKey := map[string]int{}, map[string][]int{}, map[string]int{}, map[string][]int{}
	for i, o := range orders {
		byID[o.ID] = i
		byIDKey[Key(o.ID)] = append(byIDKey[Key(o.ID)], i)
		if o.PaymentID != "" {
			byPay[o.PaymentID] = i
			byPayKey[Key(o.PaymentID)] = append(byPayKey[Key(o.PaymentID)], i)
		}
	}
	owned := make([][]int, len(orders)) // indexes into lines
	matchedBy := make([]string, len(orders))
	var batchLevel []int
	for li, l := range lines {
		idx, how, why := -1, "", ""
		try := func(value string, exact map[string]int, loose map[string][]int, what string) bool {
			if value == "" {
				return false
			}
			if i, ok := exact[value]; ok {
				idx, how = i, what
				return true
			}
			switch c := loose[Key(value)]; {
			case len(c) == 1 && Key(value) != "":
				idx, how = c[0], what+", ignoring case, spaces and punctuation ("+value+" in the report)"
				return true
			case len(c) > 1:
				ids := []string{}
				for _, i := range c {
					ids = append(ids, orders[i].ID)
				}
				why = fmt.Sprintf("%s %q could be any of these orders: %s. Not matched; make the IDs distinct.", what, value, strings.Join(ids, ", "))
			}
			return false
		}
		if !try(l.PaymentID, byPay, byPayKey, "payment ID") {
			try(l.OrderID, byID, byIDKey, "order ID")
		}
		switch {
		case idx >= 0:
			owned[idx] = append(owned[idx], li)
			if matchedBy[idx] == "" || strings.Contains(how, "ignoring") {
				matchedBy[idx] = how
			}
		case l.Type == Adjustment && l.OrderID == "" && l.PaymentID == "":
			batchLevel = append(batchLevel, li)
		default:
			level, text := Warn, fmt.Sprintf("A %s of %s for an order that is not in your order export. Check that the export covers the same dates; if it does, ask the gateway whose payment this is.", l.Type, money(l.Gross))
			if l.Type == Refund || l.Type == Chargeback {
				level, text = Bad, fmt.Sprintf("A %s of %s taken from you for an order that is not in your order export.", l.Type, money(l.Gross))
			}
			if why != "" {
				level, text = Warn, why
			}
			flags := append([]Flag{{"UNMATCHED", level, text}}, lineChecks(p, l, l.Method, in.Settlement, cur)...)
			res.Unmatched = append(res.Unmatched, lineResult(l, worst(flags), flags...))
		}
		if l.Held {
			res.Held = append(res.Held, lineResult(l, Bad, Flag{"HELD", Bad, fmt.Sprintf("Line %d is on hold at the gateway: not paid out.", l.Line)}))
		}
	}

	// 4. Each order.
	matchedPayments, hundredfold := 0, 0
	for i, o := range orders {
		r := OrderResult{Line: o.Line, ID: o.ID, Date: o.Date, Amount: o.Amount, Method: o.Method, StatusText: o.Status,
			MatchedBy: matchedBy[i], Flags: []Flag{}, Lines: []int{}, Batches: []string{}}
		add := func(code, level, format string, args ...any) {
			r.Flags = append(r.Flags, Flag{code, level, fmt.Sprintf(format, args...)})
		}
		if strings.Contains(r.MatchedBy, "ignoring") {
			add("LOOKALIKE", Info, "Matched by %s. Check it is the same order.", r.MatchedBy)
		}
		var payLines, refundAmounts []int64
		var refundGross, reversals int64
		seenBatch := map[string]bool{}
		for _, li := range owned[i] {
			l := lines[li]
			r.Lines = append(r.Lines, l.Line)
			method := l.Method
			if method == "" {
				method = o.Method
			}
			if r.Method == "" {
				r.Method = method
			}
			for _, f := range lineChecks(p, l, method, in.Settlement, cur) {
				r.Flags = append(r.Flags, f)
				if f.Code == "FEE_HIGH" || f.Code == "ARITH_SHORT" {
					r.Shortfall += shortOf(f, p, l, method)
				}
			}
			switch {
			case l.Held:
				add("HELD", Bad, "Line %d (%s of %s) is on hold at the gateway: it has not been paid out. Ask the gateway why and when it will be released.", l.Line, l.Type, money(l.Gross))
			case !l.Settled:
				add("PENDING", Warn, "Line %d (%s of %s) is in the report but not settled yet.", l.Line, l.Type, money(l.Gross))
			default:
				r.NetReceived += l.Net
				b := batchName(l)
				if !seenBatch[b] {
					seenBatch[b] = true
					r.Batches = append(r.Batches, b)
				}
			}
			r.Fees += l.Fee
			r.Tax += l.Tax
			r.Withholding += l.Withholding
			switch l.Type {
			case Payment:
				r.Captured += l.Gross
				payLines = append(payLines, int64(l.Line))
				if o.Amount > 0 {
					matchedPayments++
					if l.Gross == o.Amount*100 || l.Gross*100 == o.Amount {
						hundredfold++
					}
				}
			case Refund:
				refundGross += l.Gross
				refundAmounts = append(refundAmounts, l.Gross)
			case Chargeback:
				r.Chargebacks += l.Gross
			case Reversal:
				reversals += l.Gross
			}
		}
		r.Chargebacks -= reversals
		r.Refunded = refundGross

		switch o.Kind {
		case UnknownStatus:
			add("UNKNOWN_STATUS", Warn, "Your shop's status %q is not one this tool knows, so it cannot say whether the gateway owed you for this order.", o.Status)
		case Skip:
			if len(payLines) > 0 && refundGross < r.Captured-Tolerance {
				add("SKIP_PAID", Warn, "Your shop marks this order %q, but the gateway took a payment of %s for it.", nonBlank(o.Status, o.Method), money(r.Captured))
			} else if len(payLines) > 0 {
				add("SKIP_REFUNDED", Info, "Your shop marks this order %q; the gateway's payment of %s was refunded in full.", nonBlank(o.Status, o.Method), money(r.Captured))
			} else if len(owned[i]) == 0 {
				add("SKIP", Info, "Marked %q in your shop: no gateway payout expected.", nonBlank(o.Status, o.Method))
			}
		case Expect:
			if len(payLines) == 0 {
				r.DueBy = missingPayment(p, o, &res, add)
			} else {
				if r.Captured < o.Amount-Tolerance {
					add("CAPTURED_SHORT", Bad, "The gateway captured %s against an order of %s: %s short.", money(r.Captured), money(o.Amount), money(o.Amount-r.Captured))
					r.Shortfall += o.Amount - r.Captured
				} else if r.Captured > o.Amount+Tolerance {
					add("CAPTURED_OVER", Warn, "The gateway captured %s against an order of %s. Check whether the customer was overcharged.", money(r.Captured), money(o.Amount))
				}
			}
		}
		if len(payLines) > 1 {
			add("MULTI_PAY", Warn, "%d payment lines for one order: the customer may have been charged twice.", len(payLines))
		}
		// A refund often lands in a later report than its payment; then the
		// order amount, not the zero captured here, is what it may not exceed.
		base, baseText := r.Captured, "the "+money(r.Captured)+" the gateway captured"
		if len(payLines) == 0 && refundGross > 0 {
			base, baseText = o.Amount, "the order's "+money(o.Amount)+" (its payment is not in this report)"
		}
		if refundGross > base+Tolerance {
			add("REFUND_OVER", Bad, "Refunded %s in total, more than %s: a double refund?", money(refundGross), baseText)
			r.Shortfall += refundGross - base
		}
		if dupAmount(refundAmounts) {
			add("REFUND_DUP", Warn, "Two or more refunds of the same amount on this order. Check it was not refunded twice.")
		}
		if o.HasRefunds {
			if refundGross > o.Refunded+Tolerance {
				add("REFUND_VS_SHOP", Bad, "The gateway refunded %s; your shop recorded %s.", money(refundGross), money(o.Refunded))
			} else if refundGross < o.Refunded-Tolerance {
				add("REFUND_MISSING", Warn, "Your shop recorded a refund of %s; this report shows %s. It may be in a later report, or not made.", money(o.Refunded), money(refundGross))
			}
		}
		if r.Chargebacks > 0 {
			add("CHARGEBACK", Warn, "Chargeback of %s taken back by the gateway. Contest it with the gateway if you have proof of delivery.", money(r.Chargebacks))
		}
		r.Level, r.Status = summarise(r.Flags)
		res.Counts[r.Status]++
		res.Shortfall += r.Shortfall
		res.Orders = append(res.Orders, r)
	}
	if matchedPayments > 0 && hundredfold*2 >= matchedPayments {
		res.Warnings = append(res.Warnings, fmt.Sprintf("%d of %d matched payments are exactly 100 times larger or smaller than the order: one file is probably in %s and the other in %s. Import them again with the right unit before trusting anything here.",
			hundredfold, matchedPayments, minorName(cur), majorName(cur)))
	}
	if len(orders) > 0 && len(lines) > 0 && matchedPayments == 0 {
		res.Warnings = append(res.Warnings, "No payment in the settlement report matched any order. Check that both files use the same order or payment IDs, and cover the same dates.")
	}
	for _, f := range in.Settlement.Notes {
		res.Warnings = append(res.Warnings, f)
	}
	for _, f := range in.Orders.Notes {
		res.Warnings = append(res.Warnings, f)
	}
	sort.SliceStable(res.Orders, func(a, b int) bool {
		x, y := res.Orders[a], res.Orders[b]
		if levelRank[x.Level] != levelRank[y.Level] {
			return levelRank[x.Level] < levelRank[y.Level]
		}
		return x.Date < y.Date
	})

	// 5. Payouts.
	res.Batches = buildBatches(lines, in.Settlement, batchLevel, p, cur, &res)
	if in.Bank != nil {
		res.BankChecked = true
		matchBank(res.Batches, *in.Bank, cur)
		for _, n := range in.Bank.Notes {
			res.Warnings = append(res.Warnings, n)
		}
	}
	for _, b := range res.Batches {
		res.TotalNet += b.Net
		res.TotalFees += b.Fees
		res.TotalTax += b.Tax
		res.Withheld += b.Withholding
		res.Journal = append(res.Journal, journalEntry(b, p, cur))
	}
	if in.Form2307 != nil {
		v := *in.Form2307
		res.Form2307 = &v
		res.Form2307Diff = v - res.Withheld
	}
	return res
}

// missingPayment decides what an order with no payment line means, from the
// agreement's settlement cycle and the dates the report covers.
func missingPayment(p Profile, o Order, res *Result, add func(code, level, format string, args ...any)) Date {
	if p.CycleDays == 0 {
		add("NO_CYCLE", Warn, "Not in this settlement report. Enter the settlement cycle from your gateway agreement to tell a late payout from one not yet due.")
		return ""
	}
	cycle := fmt.Sprintf("T+%d", p.CycleDays)
	if p.BusinessDays {
		cycle += " working days"
	} else {
		cycle += " days"
	}
	due := AddDays(o.Date, p.CycleDays, p.BusinessDays)
	switch {
	case res.To == "":
		add("NO_CYCLE", Warn, "Not in this settlement report, and the report has no dates to judge it by.")
	case due < res.From:
		add("BEFORE", Warn, "Due by %s under your %s agreement, before this report starts on %s. Look for it in the earlier report; if it is not there, it was never paid.", due, cycle, res.From)
	case due <= res.To:
		why := ""
		if p.Country == "IN" {
			why = " (RBI leaves the timeline to the agreement)"
		}
		add("UNSETTLED", Bad, "Not paid out. Due by %s under your %s agreement, and this report runs to %s. A late payout breaches your agreement with the gateway%s. Bank holidays are not counted by this tool.", due, cycle, res.To, why)
	default:
		add("NOT_DUE", Info, "Not due yet: due by %s under your %s agreement, after this report ends on %s.", due, cycle, res.To)
	}
	return due
}

// lineChecks checks one settlement line against the agreement and against its
// own arithmetic.
func lineChecks(p Profile, l Line, method string, s Settlement, cur Currency) []Flag {
	var out []Flag
	money := func(v int64) string { return Format(v, cur) }
	add := func(code, level, format string, args ...any) {
		out = append(out, Flag{code, level, fmt.Sprintf("Line %d: ", l.Line) + fmt.Sprintf(format, args...)})
	}
	if l.Type == Adjustment {
		if !l.Recognised {
			add("UNKNOWN_TYPE", Warn, "type %q is not one this tool knows; its %s was booked as an unclassified adjustment. Find out what it is.", l.TypeText, money(l.Net))
		}
		return out
	}
	want := l.Gross - l.Fee - l.Tax - l.Withholding
	if l.Type == Refund || l.Type == Chargeback {
		want = -l.Gross - l.Fee - l.Tax - l.Withholding
	}
	if diff := l.Net - want; diff < -Tolerance {
		add("ARITH_SHORT", Bad, "the gateway's net %s is %s less than gross − fee − tax − withholding (%s).", money(l.Net), money(-diff), money(want))
	} else if diff > Tolerance {
		add("ARITH_OVER", Warn, "the gateway's net %s is %s more than gross − fee − tax − withholding (%s).", money(l.Net), money(diff), money(want))
	}
	if l.Type == Payment {
		switch rate, ok := p.Rate(method); {
		case method == "":
			add("FEE_UNCHECKED", Warn, "no payment method on the line or the order, so the fee of %s was not checked against your agreement.", money(l.Fee))
		case !ok:
			add("FEE_UNCHECKED", Warn, "no contracted rate entered for %q, so the fee of %s was not checked. Add the method under Gateway settings.", method, money(l.Fee))
		default:
			exp := ApplyRate(l.Gross, rate.PercentPPM) + rate.FixedMinor
			basis := FormatPercent(rate.PercentPPM)
			if rate.FixedMinor > 0 {
				basis += " + " + money(rate.FixedMinor)
			}
			if !rate.Confirmed {
				basis += ", not yet confirmed"
			}
			if l.Fee > exp+Tolerance {
				add("FEE_HIGH", Bad, "fee %s is %s above your agreed %s for %s (%s on %s), plus tax on the excess.", money(l.Fee), money(l.Fee-exp), basis, rate.Method, money(exp), money(l.Gross))
			} else if l.Fee < exp-Tolerance {
				add("FEE_LOW", Info, "fee %s is below your agreed %s (%s).", money(l.Fee), basis, money(exp))
			}
		}
		if p.Country == "IN" && Key(method) == "upi" && l.Fee > 0 {
			add("UPI_MDR", Warn, "a fee of %s was taken on a UPI payment. The announced 0.4%% UPI charge for large merchants was put on hold with no new date (as checked on 22 Dec 2026); ask the gateway what this fee is.", money(l.Fee))
		}
		day := l.Date
		if day == "" {
			day = l.SettledOn
		}
		if p.Country == "PH" && p.SmallMerchant && day != "" && day >= PHSmallMerchantFrom && l.Fee > 0 {
			add("BSP_FEE", Warn, "a fee of %s was charged, and you marked monthly gross receipts of PHP 250,000 or less. BSP Circular 1238 says small merchants pay no fee on e-payments they receive from 4 Jul 2026: ask the gateway whether it covers this payment.", money(l.Fee))
		}
		if s.HasWHT {
			exp := ApplyRate(l.Gross, p.WHTPPM)
			switch {
			case p.Country == "PH" && p.WHTExempt && l.Withholding > 0:
				add("WHT_EXEMPT", Warn, "%s was withheld, but you marked yearly receipts from all platforms of PHP 500,000 or less. Check that the gateway has your declaration.", money(l.Withholding))
			case p.Country == "PH" && l.Withholding > 0 && (l.Withholding > exp+Tolerance || l.Withholding < exp-Tolerance):
				add("WHT_MISMATCH", Warn, "%s was withheld; %s of %s is %s.", money(l.Withholding), FormatPercent(p.WHTPPM), money(l.Gross), money(exp))
			case p.Country == "IN" && l.Withholding > 0:
				add("WHT_IN", Info, "%s was withheld by the gateway. It is booked as tax withheld; claim it against the gateway's certificate.", money(l.Withholding))
			}
		}
	}
	if s.HasTax && p.TaxPPM > 0 {
		exp := ApplyRate(l.Fee, p.TaxPPM)
		if l.Tax > exp+Tolerance || l.Tax < exp-Tolerance {
			add("TAX_MISMATCH", Warn, "tax on the fee is %s; %s of the fee %s is %s.", money(l.Tax), FormatPercent(p.TaxPPM), money(l.Fee), money(exp))
		}
	}
	return out
}

// shortOf is the money a FEE_HIGH or ARITH_SHORT flag costs the merchant.
func shortOf(f Flag, p Profile, l Line, method string) int64 {
	if f.Code == "FEE_HIGH" {
		rate, _ := p.Rate(method)
		return l.Fee - (ApplyRate(l.Gross, rate.PercentPPM) + rate.FixedMinor)
	}
	want := l.Gross - l.Fee - l.Tax - l.Withholding
	if l.Type == Refund || l.Type == Chargeback {
		want = -l.Gross - l.Fee - l.Tax - l.Withholding
	}
	return want - l.Net
}

// statusOrder picks the one label an order shows, worst first.
var statusOrder = []struct{ codes, label string }{
	{"UNKNOWN_STATUS", "Status not understood"},
	{"HELD", "Held"},
	{"UNSETTLED", "Unsettled"},
	{"REFUND_OVER REFUND_VS_SHOP", "Refund problem"},
	{"CAPTURED_SHORT FEE_HIGH ARITH_SHORT", "Short-settled"},
	{"SKIP_PAID MULTI_PAY REFUND_DUP", "Refund problem"},
	{"CHARGEBACK", "Chargeback"},
	{"PENDING", "Pending at gateway"},
	{"BEFORE", "Before this report"},
	{"NO_CYCLE", "Not in report"},
}

func summarise(flags []Flag) (level, status string) {
	level = OK
	for _, f := range flags {
		if levelRank[f.Level] < levelRank[level] {
			level = f.Level
		}
	}
	for _, s := range statusOrder {
		for _, f := range flags {
			if strings.Contains(" "+s.codes+" ", " "+f.Code+" ") {
				if f.Code == "MULTI_PAY" || f.Code == "SKIP_PAID" {
					return level, "Charged twice?"
				}
				return level, s.label
			}
		}
	}
	switch {
	case level == Warn:
		return level, "Query"
	case hasCode(flags, "NOT_DUE"):
		return level, "Not yet due"
	case hasCode(flags, "SKIP"):
		return level, "Not via gateway"
	}
	if level == Info {
		level = OK
	}
	return level, "Settled"
}

func hasCode(flags []Flag, code string) bool {
	for _, f := range flags {
		if f.Code == code {
			return true
		}
	}
	return false
}

func worst(flags []Flag) string {
	level := OK
	for _, f := range flags {
		if levelRank[f.Level] < levelRank[level] {
			level = f.Level
		}
	}
	return level
}

func lineResult(l Line, level string, flags ...Flag) LineResult {
	return LineResult{Line: l.Line, Type: l.Type, TypeText: l.TypeText, OrderID: l.OrderID, PaymentID: l.PaymentID,
		Gross: l.Gross, Net: l.Net, Level: level, Flags: flags}
}

func dupAmount(v []int64) bool {
	seen := map[int64]bool{}
	for _, a := range v {
		if seen[a] {
			return true
		}
		seen[a] = true
	}
	return false
}

func nonBlank(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

func batchName(l Line) string {
	switch {
	case l.SettlementID != "":
		return l.SettlementID
	case l.SettledOn != "" || l.UTR != "":
		return strings.TrimSpace("settled " + string(l.SettledOn) + " " + l.UTR)
	}
	return "(no settlement ID or date)"
}

func buildBatches(lines []Line, s Settlement, batchLevel []int, p Profile, cur Currency, res *Result) []Batch {
	index := map[string]int{}
	var out []Batch
	for _, l := range lines {
		if !l.Settled {
			continue
		}
		name := batchName(l)
		i, ok := index[name]
		if !ok {
			i = len(out)
			index[name] = i
			out = append(out, Batch{ID: name, Notes: []string{}})
		}
		b := &out[i]
		b.Lines++
		d := l.SettledOn
		if d == "" {
			d = l.Date
		}
		if d > b.Date {
			if b.Date != "" {
				b.Notes = append(b.Notes, "Lines in this payout carry different settlement dates; the latest is used.")
			}
			b.Date = d
		}
		if l.UTR != "" && b.UTR != "" && l.UTR != b.UTR {
			b.Notes = append(b.Notes, fmt.Sprintf("Lines in this payout carry different UTRs (%s and %s).", b.UTR, l.UTR))
		} else if l.UTR != "" {
			b.UTR = l.UTR
		}
		switch l.Type {
		case Payment:
			b.Payments += l.Gross
		case Refund:
			b.Refunds += l.Gross
		case Chargeback:
			b.Chargebacks += l.Gross
		case Reversal:
			b.Reversals += l.Gross
		case Adjustment:
			// An adjustment's own deductions are part of what it is, so its
			// amount is its net plus them; it never leaves an unexplained gap.
			b.Adjustments += l.Net + l.Fee + l.Tax + l.Withholding
		}
		b.Fees += l.Fee
		b.Tax += l.Tax
		b.Withholding += l.Withholding
		b.Net += l.Net
	}
	for i := range out {
		b := &out[i]
		explained := b.Payments - b.Refunds - b.Chargebacks + b.Reversals + b.Adjustments - b.Fees - b.Tax - b.Withholding
		b.Unexplained = b.Net - explained
		if b.Unexplained != 0 {
			b.Notes = append(b.Notes, fmt.Sprintf("The lines' nets add up to %s more than gross − fees − tax − withholding; booked to an unexplained-difference account.", Format(b.Unexplained, cur)))
		}
		if b.ID == "(no settlement ID or date)" {
			b.Notes = append(b.Notes, "These lines are marked settled but carry no settlement ID or date.")
		}
		b.BankLevel, b.BankText = Info, "Bank statement not imported: payout not checked against the bank."
	}
	for _, li := range batchLevel {
		l := lines[li]
		if !l.Recognised {
			res.Warnings = append(res.Warnings, fmt.Sprintf("Settlement line %d has type %q, which this tool does not know. Its %s was booked as an unclassified adjustment.", l.Line, l.TypeText, Format(l.Net, cur)))
		}
	}
	sort.SliceStable(out, func(a, b int) bool { return out[a].Date < out[b].Date })
	return out
}

// payoutWindow is how many days after its settlement date a payout may reach
// the bank and still be matched by amount alone.
// shortcut: a fixed 7-day window, make it a setting if a gateway's bank credits lag longer.
const payoutWindow = 7

func matchBank(batches []Batch, bank Bank, cur Currency) {
	used := make([]bool, len(bank.Credits))
	for i := range batches {
		b := &batches[i]
		if b.Net <= 0 {
			b.BankLevel, b.BankText = Warn, fmt.Sprintf("This payout is a net debit of %s: the gateway takes money back, so no bank credit is expected.", Format(-b.Net, cur))
			continue
		}
		found := -1
		for _, ref := range []string{Key(b.UTR), Key(b.ID)} {
			if len(ref) < 6 || found >= 0 {
				continue
			}
			for j, c := range bank.Credits {
				if !used[j] && strings.Contains(c.Text, ref) {
					found = j
					break
				}
			}
		}
		if found >= 0 {
			c := bank.Credits[found]
			used[found] = true
			b.BankAmount, b.BankLine = c.Amount, c.Line
			switch diff := c.Amount - b.Net; {
			case diff < -Tolerance:
				b.BankLevel, b.BankText = Bad, fmt.Sprintf("Short paid: the bank received %s on %s (statement line %d), %s less than the report's net of %s.", Format(c.Amount, cur), c.Date, c.Line, Format(-diff, cur), Format(b.Net, cur))
			case diff > Tolerance:
				b.BankLevel, b.BankText = Warn, fmt.Sprintf("The bank received %s on %s (statement line %d), %s more than the report's net.", Format(c.Amount, cur), c.Date, c.Line, Format(diff, cur))
			default:
				b.BankLevel, b.BankText = OK, fmt.Sprintf("Received in full on %s (statement line %d), matched by reference.", c.Date, c.Line)
			}
			continue
		}
		start, end := AddDays(b.Date, 0, false), AddDays(b.Date, payoutWindow, false)
		for j, c := range bank.Credits {
			if !used[j] && c.Amount == b.Net && c.Date >= start && c.Date <= end {
				found = j
				break
			}
		}
		if found >= 0 {
			c := bank.Credits[found]
			used[found] = true
			b.BankAmount, b.BankLine = c.Amount, c.Line
			b.BankLevel, b.BankText = OK, fmt.Sprintf("Received on %s (statement line %d), matched by exact amount and date only: the narration carries no UTR or settlement ID, so check it is this payout.", c.Date, c.Line)
			continue
		}
		// A payout settled on the statement's last day may land after it ends.
		if b.Date >= bank.From && b.Date < bank.To {
			b.BankLevel, b.BankText = Bad, fmt.Sprintf("Not found in the bank statement (it runs %s to %s): no credit carrying the UTR or settlement ID, and none of exactly %s within %d days.", bank.From, bank.To, Format(b.Net, cur), payoutWindow)
		} else {
			b.BankLevel, b.BankText = Info, fmt.Sprintf("Outside the bank statement's dates (%s to %s): not checked.", bank.From, bank.To)
		}
	}
}
