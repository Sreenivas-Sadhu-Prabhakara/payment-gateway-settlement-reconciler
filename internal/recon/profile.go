package recon

import (
	"fmt"
	"strings"
	"time"
)

// Every figure this tool starts a gateway profile with lives in this file,
// with where it came from. None of them is a figure the tool vouches for: each
// one must be confirmed by the operator against their own gateway agreement or
// the current rule before the journal stops saying DRAFT.

// Param is one starting figure and its source, shown in the interface beside
// the setting it fills.
type Param struct {
	Key     string `json:"key"`
	Label   string `json:"label"`
	Value   string `json:"value"`
	Source  string `json:"source"`
	URL     string `json:"url"`
	Checked string `json:"checked"`
	Status  string `json:"status"`
}

// Starting values, in ppm and minor units.
const (
	DefaultINTaxOnFee  = 180_000 // 18% GST on the gateway's fee
	DefaultPHTaxOnFee  = 120_000 // 12% VAT on the gateway's fee
	DefaultPHWithhold  = 5_000   // 0.5% of gross remittance, RR 16-2023 as amended by RR 5-2025
	PHWithholdExemptTo = 50_000_000
	PHSmallMerchantTo  = 25_000_000 // PHP 250,000 monthly gross receipts, BSP Circular 1238
)

// PHSmallMerchantFrom is the day BSP Circular 1238's zero fee for small
// merchants took effect.
const PHSmallMerchantFrom Date = "2026-07-04"

// Params lists every starting figure with its source.
func Params() []Param {
	return []Param{
		{Key: "cycle", Label: "Settlement cycle (T+N)", Value: "none — from your agreement",
			Source: "RBI Master Direction on Regulation of Payment Aggregators, 15 Sep 2025 (updated 11 Nov 2026): the aggregator credits the merchant as per the agreement, which must state the settlement timeline. RBI does not fix T+1 or T+2 for the merchant.",
			URL:    "https://www.rbi.org.in/Scripts/NotificationUser.aspx?Id=12896&Mode=0", Checked: "2026-12-22", Status: "your contract"},
		{Key: "upi", Label: "UPI MDR (India)", Value: "0%",
			Source: "A 0.4% UPI charge above INR 2,000 at large merchants was announced for 15 Oct 2026 and deferred on 13 Oct 2026 with no new date (secondary news reports; no NPCI or gazette text read).",
			URL:    "https://theprint.in/economy/npci-defers-levy-of-mdr-on-upi-transactions-no-new-date-announced-for-implementation/3070301/", Checked: "2026-12-22", Status: "secondary source"},
		{Key: "gst", Label: "GST on the gateway's fee (India)", Value: "18%",
			Source: "GST at 18% of the MDR amount (secondary source, a retail-software blog).",
			URL:    "https://www.ginesys.in/blog/upi-mdr-card-payment-charges-retail-stores", Checked: "2026-12-22", Status: "secondary source"},
		{Key: "vat", Label: "VAT on the gateway's fee (Philippines)", Value: "12%",
			Source: "VAT at 12% on gross receipts from services, NIRC Section 108 (PwC Worldwide Tax Summaries).",
			URL:    "https://taxsummaries.pwc.com/philippines/corporate/other-taxes", Checked: "2026-12-29", Status: "secondary source"},
		{Key: "wht", Label: "Withholding by the gateway (Philippines)", Value: "0.5% of gross remittance",
			Source: "RR 16-2023 as amended by RR 5-2025: e-marketplaces and digital financial service providers withhold 0.5% of gross remittances to sellers, creditable via BIR Form 2307; nothing is withheld while the seller's yearly receipts from all platforms are PHP 500,000 or less (law-firm notes).",
			URL:    "https://www.aureadalaw.com/post/bir-rmc-no-55-2026-alphalist-deadlines-for-e-marketplace-operators-and-dfsps", Checked: "2026-12-22", Status: "secondary source"},
		{Key: "bsp", Label: "Zero fee for small merchants (Philippines)", Value: "monthly gross receipts up to PHP 250,000, from 4 Jul 2026",
			Source: "BSP Circular 1238 (2026): micro and small merchants pay no fee on e-payments they receive. Which payment types it covers was not confirmed; the central bank site could not be read (news and law-firm notes).",
			URL:    "https://www.geronimo.law/newsletter/instapay-pesonet-transfer-fee-waivers-bsp-circular-1238", Checked: "2026-12-22", Status: "secondary source"},
	}
}

// MethodRate is the fee a gateway agreement sets for one payment method:
// a percentage of the gross plus a fixed amount per transaction.
type MethodRate struct {
	Method     string `json:"method"`
	PercentPPM int64  `json:"percentPpm"`
	FixedMinor int64  `json:"fixedMinor"`
	Confirmed  bool   `json:"confirmed"`
}

// Profile is everything the tool needs to know about one gateway agreement.
type Profile struct {
	Name    string `json:"name"`
	Country string `json:"country"` // IN or PH

	// CycleDays is the T+N in the agreement; 0 means not entered, and then no
	// order is ever called late.
	CycleDays      int  `json:"cycleDays"`
	BusinessDays   bool `json:"businessDays"`
	CycleConfirmed bool `json:"cycleConfirmed"`

	Methods []MethodRate `json:"methods"`

	TaxPPM       int64 `json:"taxPpm"`
	TaxConfirmed bool  `json:"taxConfirmed"`
	// GSTSplit is how the gateway's tax invoice charges GST: "igst", or
	// "cgst_sgst" when the gateway bills from the merchant's own state.
	GSTSplit string `json:"gstSplit"`

	WHTPPM       int64 `json:"whtPpm"`
	WHTConfirmed bool  `json:"whtConfirmed"`
	// WHTExempt records that the merchant has told the platforms its yearly
	// receipts are PHP 500,000 or less, so nothing should be withheld.
	WHTExempt bool `json:"whtExempt"`
	// SmallMerchant records that the merchant's monthly gross receipts are
	// PHP 250,000 or less (BSP Circular 1238).
	SmallMerchant bool `json:"smallMerchant"`
}

// NewProfile starts a profile for a country with the sourced starting figures
// and nothing else. No card, net-banking or wallet rate is filled in: those
// come from the merchant's own agreement, and a guessed one would make every
// over-charge look normal.
func NewProfile(name, country string) Profile {
	p := Profile{Name: name, Country: country, Methods: []MethodRate{}}
	if country == "PH" {
		p.TaxPPM = DefaultPHTaxOnFee
		p.WHTPPM = DefaultPHWithhold
	} else {
		p.TaxPPM = DefaultINTaxOnFee
		p.GSTSplit = "igst"
		p.Methods = append(p.Methods, MethodRate{Method: "UPI"})
	}
	return p
}

// Currency is the money this profile settles in.
func (p Profile) Currency() Currency {
	if p.Country == "PH" {
		return PHP
	}
	return INR
}

// Zone is the gateway's local time, used to read timestamps.
func (p Profile) Zone() *time.Location {
	if p.Country == "PH" {
		return time.FixedZone("PHT", 8*3600)
	}
	return time.FixedZone("IST", 5*3600+1800)
}

// Rate finds the contracted rate for a method by its normalised name.
func (p Profile) Rate(method string) (MethodRate, bool) {
	k := Key(method)
	for _, m := range p.Methods {
		if Key(m.Method) == k {
			return m, true
		}
	}
	return MethodRate{}, false
}

// Validate refuses a profile that would produce nonsense.
func (p *Profile) Validate() error {
	p.Name = strings.TrimSpace(p.Name)
	if p.Name == "" || len(p.Name) > 60 {
		return fmt.Errorf("a gateway needs a name of 1 to 60 characters")
	}
	if p.Country != "IN" && p.Country != "PH" {
		return fmt.Errorf("country must be IN or PH")
	}
	if p.CycleDays < 0 || p.CycleDays > 60 {
		return fmt.Errorf("settlement cycle must be 0 to 60 days")
	}
	if p.TaxPPM < 0 || p.TaxPPM > 30*ppmPerPercent {
		return fmt.Errorf("tax on fee must be 0%% to 30%%")
	}
	if p.WHTPPM < 0 || p.WHTPPM > 5*ppmPerPercent {
		return fmt.Errorf("withholding must be 0%% to 5%%")
	}
	if p.Country == "IN" {
		if p.GSTSplit != "igst" && p.GSTSplit != "cgst_sgst" {
			return fmt.Errorf("GST on the gateway's invoice must be IGST or CGST+SGST")
		}
		p.WHTPPM, p.WHTConfirmed, p.WHTExempt, p.SmallMerchant = 0, false, false, false
	} else {
		p.GSTSplit = ""
	}
	seen := map[string]bool{}
	for i := range p.Methods {
		m := &p.Methods[i]
		m.Method = strings.TrimSpace(m.Method)
		k := Key(m.Method)
		if k == "" {
			return fmt.Errorf("method %d has no name", i+1)
		}
		if seen[k] {
			return fmt.Errorf("method %q is listed twice", m.Method)
		}
		seen[k] = true
		if m.PercentPPM < 0 || m.PercentPPM > 20*ppmPerPercent {
			return fmt.Errorf("the %s rate must be 0%% to 20%%", m.Method)
		}
		if m.FixedMinor < 0 || m.FixedMinor > 100_000 {
			return fmt.Errorf("the %s fixed fee must be 0 to 1,000", m.Method)
		}
	}
	return nil
}

// Unconfirmed lists every figure the operator has not yet confirmed. While it
// is not empty the journal is a DRAFT.
func (p Profile) Unconfirmed() []string {
	var out []string
	if p.CycleDays == 0 {
		out = append(out, "settlement cycle not entered")
	} else if !p.CycleConfirmed {
		out = append(out, "settlement cycle not confirmed against your agreement")
	}
	if len(p.Methods) == 0 {
		out = append(out, "no contracted fee rate entered for any payment method")
	}
	for _, m := range p.Methods {
		if !m.Confirmed {
			out = append(out, m.Method+" fee rate not confirmed")
		}
	}
	if !p.TaxConfirmed {
		out = append(out, "tax-on-fee rate not confirmed")
	}
	if p.Country == "PH" && !p.WHTConfirmed {
		out = append(out, "withholding rate not confirmed")
	}
	return out
}
