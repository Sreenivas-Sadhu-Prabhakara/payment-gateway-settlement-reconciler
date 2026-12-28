package recon

import (
	"fmt"
	"strings"
)

// Money in this package is always an int64 count of the currency's minor unit:
// paise for INR, centavos for PHP. 100 minor units make one rupee or one peso.
// Nothing is ever held as a binary float.

// Currency is the ISO code of the money a gateway settles in.
type Currency string

const (
	INR Currency = "INR"
	PHP Currency = "PHP"
)

// Unit says how an imported file writes its amounts.
type Unit string

const (
	// Major is rupees or pesos with up to two decimals: "1,250.50".
	Major Unit = "major"
	// Minor is whole paise or centavos with no decimal point: "125050".
	Minor Unit = "minor"
)

// maxMinor caps any single amount at 10 billion rupees or pesos, far beyond a
// small business's payout and far below int64 overflow when rates are applied.
const maxMinor = 1_000_000_000_000

// ParseAmount reads one money cell as it appears in a gateway, shop or bank
// export and returns minor units.
//
// It accepts a sign, accounting brackets for a negative "(500.00)", the
// currency's own marker (₹, Rs, Rs., INR for rupees; ₱, PHP, Php or P for
// pesos), and commas ONLY as a well-formed thousands separator — Indian
// grouping (1,00,000) or international grouping (100,000). Any other comma is
// refused, because "1,5" or "80,50" read with the commas dropped is a tenfold or
// hundredfold error that looks perfectly ordinary in a table. A blank cell is an
// error here; callers that allow blank use ParseOptionalAmount.
func ParseAmount(raw string, cur Currency, unit Unit) (int64, error) {
	t := strings.Map(func(r rune) rune {
		switch r {
		case ' ', '\t', '\u00a0', '\u202f', '\u2009':
			return -1
		}
		return r
	}, raw)
	if t == "" {
		return 0, fmt.Errorf("amount is blank")
	}
	neg := false
	if len(t) >= 2 && t[0] == '(' && t[len(t)-1] == ')' {
		neg = true
		t = t[1 : len(t)-1]
	}
	t, neg = stripSign(t, neg)
	rest, err := stripCurrency(t, cur, raw)
	if err != nil {
		return 0, err
	}
	t, neg = stripSign(rest, neg)
	if t == "" {
		return 0, fmt.Errorf("amount %q has no digits", raw)
	}

	intPart, frac, hasPoint := t, "", false
	if i := strings.IndexByte(t, '.'); i >= 0 {
		intPart, frac, hasPoint = t[:i], t[i+1:], true
	}
	if strings.ContainsAny(frac, ".,") {
		return 0, fmt.Errorf("amount %q has a comma or second point after the decimal point; write it like 1,234.50", raw)
	}
	if strings.Contains(intPart, ",") {
		if !wellGrouped(intPart) {
			return 0, fmt.Errorf("amount %q has a comma that is not a thousands separator; write 1,00,000 or 100,000 for thousands and a point for decimals", raw)
		}
		intPart = strings.ReplaceAll(intPart, ",", "")
	}
	if intPart == "" {
		intPart = "0"
	}
	if !allDigits(intPart) || !allDigits(frac) || (hasPoint && frac == "" && intPart == "0") {
		return 0, fmt.Errorf("amount %q is not a number", raw)
	}

	var whole int64
	for _, c := range intPart {
		whole = whole*10 + int64(c-'0')
		if whole > maxMinor {
			return 0, fmt.Errorf("amount %q is too large", raw)
		}
	}

	var v int64
	switch unit {
	case Minor:
		if hasPoint {
			return 0, fmt.Errorf("amount %q has a decimal point, but this file was imported as whole %s; import it as %s instead", raw, minorName(cur), majorName(cur))
		}
		v = whole
	default:
		// More than two decimals is accepted only when the extra digits are
		// zeros: a fee is never finer than one paisa or centavo, and rounding a
		// figure the gateway printed would hide a difference.
		if len(frac) > 2 {
			if strings.Trim(frac[2:], "0") != "" {
				return 0, fmt.Errorf("amount %q has more than two decimal places; this tool will not round a figure the report printed", raw)
			}
			frac = frac[:2]
		}
		for len(frac) < 2 {
			frac += "0"
		}
		v = whole*100 + int64(frac[0]-'0')*10 + int64(frac[1]-'0')
	}
	if v > maxMinor {
		return 0, fmt.Errorf("amount %q is too large", raw)
	}
	if neg {
		v = -v
	}
	return v, nil
}

// ParseOptionalAmount is ParseAmount for a cell where blank or a lone dash
// means nothing was charged, as spreadsheets write it.
func ParseOptionalAmount(raw string, cur Currency, unit Unit) (int64, error) {
	t := strings.TrimSpace(raw)
	if t == "" || strings.Trim(t, "-–—") == "" {
		return 0, nil
	}
	return ParseAmount(raw, cur, unit)
}

func stripSign(t string, neg bool) (string, bool) {
	if t != "" && (t[0] == '-' || t[0] == '+') {
		return t[1:], neg != (t[0] == '-')
	}
	if strings.HasPrefix(t, "−") { // U+2212 minus sign
		return t[len("−"):], !neg
	}
	return t, neg
}

func stripCurrency(t string, cur Currency, raw string) (string, error) {
	upper := strings.ToUpper(t)
	rupee := []string{"₹", "INR", "RS.", "RS"}
	peso := []string{"₱", "PHP"}
	has := func(list []string) (string, bool) {
		for _, p := range list {
			if strings.HasPrefix(upper, p) {
				return t[len(p):], true
			}
		}
		return t, false
	}
	if rest, ok := has(rupee); ok {
		if cur != INR {
			return "", fmt.Errorf("amount %q is in rupees, but this gateway settles in %s", raw, cur)
		}
		return rest, nil
	}
	if rest, ok := has(peso); ok {
		if cur != PHP {
			return "", fmt.Errorf("amount %q is in pesos, but this gateway settles in %s", raw, cur)
		}
		return rest, nil
	}
	// "P1,250.00" is how pesos are commonly typed in the Philippines.
	if len(t) > 1 && (t[0] == 'P' || t[0] == 'p') && t[1] >= '0' && t[1] <= '9' {
		if cur != PHP {
			return "", fmt.Errorf("amount %q is in pesos, but this gateway settles in %s", raw, cur)
		}
		return t[1:], nil
	}
	return t, nil
}

// wellGrouped accepts international grouping (1,234,567) and Indian grouping
// (12,34,567), nothing else.
func wellGrouped(s string) bool {
	groups := strings.Split(s, ",")
	for _, g := range groups {
		if g == "" || !allDigits(g) {
			return false
		}
	}
	last := groups[len(groups)-1]
	first := groups[0]
	if len(last) != 3 || len(first) > 3 {
		return false
	}
	if len(groups) == 2 {
		return true
	}
	international, indian := true, len(first) <= 2
	for _, g := range groups[1 : len(groups)-1] {
		international = international && len(g) == 3
		indian = indian && len(g) == 2
	}
	return international || indian
}

func allDigits(s string) bool {
	for _, c := range s {
		if c < '0' || c > '9' {
			return false
		}
	}
	return true
}

func minorName(cur Currency) string {
	if cur == PHP {
		return "centavos"
	}
	return "paise"
}

func majorName(cur Currency) string {
	if cur == PHP {
		return "pesos"
	}
	return "rupees"
}

// Format writes minor units for a person: Indian grouping with ₹ for rupees,
// international grouping with ₱ for pesos, always two decimals.
func Format(v int64, cur Currency) string {
	sign := ""
	if v < 0 {
		sign, v = "-", -v
	}
	digits := fmt.Sprintf("%d", v/100)
	var grouped string
	if cur == PHP {
		for len(digits) > 3 {
			grouped = "," + digits[len(digits)-3:] + grouped
			digits = digits[:len(digits)-3]
		}
		grouped = digits + grouped
	} else {
		if len(digits) > 3 {
			grouped = "," + digits[len(digits)-3:]
			digits = digits[:len(digits)-3]
			for len(digits) > 2 {
				grouped = "," + digits[len(digits)-2:] + grouped
				digits = digits[:len(digits)-2]
			}
		}
		grouped = digits + grouped
	}
	symbol := "₹"
	if cur == PHP {
		symbol = "₱"
	}
	return fmt.Sprintf("%s%s%s.%02d", sign, symbol, grouped, v%100)
}

// Decimal writes minor units as a plain decimal ("1250.50") for CSV cells that
// an accounting package reads back.
func Decimal(v int64) string {
	sign := ""
	if v < 0 {
		sign, v = "-", -v
	}
	return fmt.Sprintf("%s%d.%02d", sign, v/100, v%100)
}
