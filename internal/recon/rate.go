package recon

import (
	"fmt"
	"strings"
)

// A rate is held in parts per million: 1% = 10,000 ppm, so a card MDR of
// 1.95% is 19,500 and 18% GST is 180,000. Four decimal places of a percent are
// exact, which covers every rate a gateway contract prints.
const ppmPerPercent = 10_000

// ParsePercent reads a rate typed as a percent ("1.95", "1.95%", "18") and
// returns ppm. It refuses anything above limitPercent, because a fee typed as
// 195 instead of 1.95 must be caught at the form, not discovered in a journal.
func ParsePercent(raw string, limitPercent int64) (int64, error) {
	t := strings.TrimSuffix(strings.TrimSpace(raw), "%")
	t = strings.TrimSpace(t)
	if t == "" {
		return 0, fmt.Errorf("rate is blank")
	}
	intPart, frac := t, ""
	if i := strings.IndexByte(t, '.'); i >= 0 {
		intPart, frac = t[:i], t[i+1:]
	}
	if intPart == "" {
		intPart = "0"
	}
	if !allDigits(intPart) || !allDigits(frac) || len(intPart) > 3 {
		return 0, fmt.Errorf("rate %q is not a percent like 1.95", raw)
	}
	if len(frac) > 4 {
		if strings.Trim(frac[4:], "0") != "" {
			return 0, fmt.Errorf("rate %q has more than four decimal places", raw)
		}
		frac = frac[:4]
	}
	for len(frac) < 4 {
		frac += "0"
	}
	var whole, part int64
	for _, c := range intPart {
		whole = whole*10 + int64(c-'0')
	}
	for _, c := range frac {
		part = part*10 + int64(c-'0')
	}
	ppm := whole*ppmPerPercent + part
	if ppm > limitPercent*ppmPerPercent {
		return 0, fmt.Errorf("rate %q is above %d%%; check for a typing slip (1.95 is written 1.95, not 195)", raw, limitPercent)
	}
	return ppm, nil
}

// FormatPercent writes ppm back as a percent with no trailing zeros: 19500 is
// "1.95%".
func FormatPercent(ppm int64) string {
	s := fmt.Sprintf("%d.%04d", ppm/ppmPerPercent, ppm%ppmPerPercent)
	s = strings.TrimRight(strings.TrimRight(s, "0"), ".")
	return s + "%"
}

// ApplyRate returns amount × ppm / 1,000,000 rounded to the nearest minor unit,
// halves away from zero. That is the rounding this tool assumes a gateway uses;
// a gateway that truncates instead is one minor unit off, which is inside the
// one-unit tolerance every check here allows.
func ApplyRate(amount, ppm int64) int64 {
	neg := amount < 0
	if neg {
		amount = -amount
	}
	v := (amount*ppm + 500_000) / 1_000_000
	if neg {
		v = -v
	}
	return v
}

// Tolerance is the difference, in minor units, every comparison here forgives:
// one paisa or centavo per line, for the gateway's own rounding.
const Tolerance = 1
