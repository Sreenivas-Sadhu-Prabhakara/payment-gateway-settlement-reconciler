package recon

import (
	"strings"
	"testing"
)

func TestParseAmountGrouping(t *testing.T) {
	good := map[string]int64{
		"1,00,000":       10_000_000,
		"100,000":        10_000_000,
		"12,34,567.89":   123_456_789,
		"1,234,567.89":   123_456_789,
		"1,000":          100_000,
		"₹ 1,250.50":     125_050,
		"Rs.976.4":       97_640,
		"(500.00)":       -50_000,
		"-₹20":           -2_000,
		"0.10":           10,
		"1250.500":       125_050, // trailing zero beyond paise is harmless
		"  976.40\u00a0": 97_640,
	}
	for in, want := range good {
		got, err := ParseAmount(in, INR, Major)
		if err != nil || got != want {
			t.Errorf("ParseAmount(%q) = %d, %v; want %d", in, got, err, want)
		}
	}
	// Trap 25: a comma that is not a thousands separator is refused, never dropped.
	for _, in := range []string{"1,5", "80,50", "1,00,00", "10,0000", "1.234,50", "12,345,67", "1,2,3"} {
		if v, err := ParseAmount(in, INR, Major); err == nil {
			t.Errorf("ParseAmount(%q) = %d, want refusal", in, v)
		} else if !strings.Contains(err.Error(), in) {
			t.Errorf("error for %q does not say what was typed: %v", in, err)
		}
	}
}

func TestParseAmountRefusesWhatWouldMislead(t *testing.T) {
	if _, err := ParseAmount("12.345", INR, Major); err == nil {
		t.Error("three decimal places were rounded instead of refused")
	}
	if _, err := ParseAmount("₱500", INR, Major); err == nil {
		t.Error("a peso amount was read into a rupee gateway")
	}
	if _, err := ParseAmount("₹500", PHP, Major); err == nil {
		t.Error("a rupee amount was read into a peso gateway")
	}
	if v, err := ParseAmount("P8,050.00", PHP, Major); err != nil || v != 805_000 {
		t.Errorf("P8,050.00 = %d, %v", v, err)
	}
	if _, err := ParseAmount("", INR, Major); err == nil {
		t.Error("a blank required amount read as zero")
	}
	if v, err := ParseOptionalAmount("-", INR, Major); err != nil || v != 0 {
		t.Errorf("a dash fee = %d, %v; want 0", v, err)
	}
	if v, err := ParseAmount("97640", INR, Minor); err != nil || v != 97_640 {
		t.Errorf("paise import = %d, %v", v, err)
	}
	if _, err := ParseAmount("976.40", INR, Minor); err == nil {
		t.Error("a decimal amount was accepted in a file imported as whole paise")
	}
}

func TestFormat(t *testing.T) {
	cases := map[int64]string{123_456_789: "₹12,34,567.89", 5: "₹0.05", -97_640: "-₹976.40", 100_000: "₹1,000.00"}
	for in, want := range cases {
		if got := Format(in, INR); got != want {
			t.Errorf("Format(%d) = %q, want %q", in, got, want)
		}
	}
	if got := Format(123_456_789, PHP); got != "₱1,234,567.89" {
		t.Errorf("peso format = %q", got)
	}
}

func TestRates(t *testing.T) {
	for in, want := range map[string]int64{"1.95": 19_500, "18%": 180_000, "0.5": 5_000, "2": 20_000, "0.0001": 1} {
		if got, err := ParsePercent(in, 30); err != nil || got != want {
			t.Errorf("ParsePercent(%q) = %d, %v; want %d", in, got, err, want)
		}
	}
	if _, err := ParsePercent("195", 20); err == nil {
		t.Error("a 195% fee was accepted")
	}
	// Half away from zero, at the paisa: 2% of ₹0.25 is 0.5 paise, which rounds to 1.
	if got := ApplyRate(25, 20_000); got != 1 {
		t.Errorf("ApplyRate(25, 2%%) = %d, want 1", got)
	}
	if got := ApplyRate(24, 20_000); got != 0 {
		t.Errorf("ApplyRate(24, 2%%) = %d, want 0", got)
	}
	if got := ApplyRate(-25, 20_000); got != -1 {
		t.Errorf("ApplyRate(-25, 2%%) = %d, want -1", got)
	}
	if got := ApplyRate(2_000, 180_000); got != 360 {
		t.Errorf("18%% of ₹20 = %d paise, want 360", got)
	}
	if FormatPercent(19_500) != "1.95%" || FormatPercent(180_000) != "18%" {
		t.Error("FormatPercent")
	}
}

func TestDates(t *testing.T) {
	ist := NewProfile("x", "IN").Zone()
	good := []struct {
		in    string
		order DateOrder
		want  Date
	}{
		{"2026-12-03", DMY, "2026-12-03"},
		{"03/12/2026", DMY, "2026-12-03"},
		{"12/03/2026", MDY, "2026-12-03"},
		{"03-12-2026 14:05:00", DMY, "2026-12-03"},
		{"2026-12-03T20:00:00Z", DMY, "2026-12-04"}, // 20:00 UTC is 01:30 next day in India
		{"2026-12-03 10:00:00", DMY, "2026-12-03"},
		{"3 Dec 2026", DMY, "2026-12-03"},
	}
	for _, c := range good {
		if got, err := ParseDate(c.in, c.order, ist); err != nil || got != c.want {
			t.Errorf("ParseDate(%q, %s) = %q, %v; want %q", c.in, c.order, got, err, c.want)
		}
	}
	for _, bad := range []string{"12/14/2026", "31/02/2026", "03/12/26", "yesterday"} {
		if got, err := ParseDate(bad, DMY, ist); err == nil {
			t.Errorf("ParseDate(%q) = %q, want refusal", bad, got)
		}
	}
	// Friday + 1 working day is Monday.
	if got := AddDays("2026-12-04", 1, true); got != "2026-12-07" {
		t.Errorf("Friday + 1 working day = %s", got)
	}
	if got := AddDays("2026-12-04", 1, false); got != "2026-12-05" {
		t.Errorf("Friday + 1 day = %s", got)
	}
}
