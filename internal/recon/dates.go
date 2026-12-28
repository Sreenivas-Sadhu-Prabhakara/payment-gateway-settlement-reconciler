package recon

import (
	"fmt"
	"strconv"
	"strings"
	"time"
)

// DateOrder says how a file writes a numeric date with the year last.
type DateOrder string

const (
	// DMY is 31/12/2026, the usual Indian order.
	DMY DateOrder = "dmy"
	// MDY is 12/31/2026, common in Philippine and US-made exports.
	MDY DateOrder = "mdy"
)

// Date is a calendar day, written YYYY-MM-DD in JSON and in exports.
type Date string

// ParseDate reads a date cell. A timestamp that carries a UTC offset ("Z" or
// "+00:00") is moved into the gateway's own time zone before the day is taken,
// because a payment at 20:00 UTC is already the next day in India and the
// Philippines. Any other time of day is dropped. A numeric date with the year
// last is read in the file's stated order and refused if it cannot be a date in
// that order, so 03/14/2026 in a day-first file is an error, never 3 February.
func ParseDate(raw string, order DateOrder, zone *time.Location) (Date, error) {
	t := strings.TrimSpace(raw)
	if t == "" {
		return "", fmt.Errorf("date is blank")
	}
	for _, layout := range []string{time.RFC3339, "2006-01-02 15:04:05Z07:00", "2006-01-02T15:04:05.999999999Z07:00", "2006-01-02 15:04:05.999999999Z07:00"} {
		if ts, err := time.Parse(layout, t); err == nil {
			return Date(ts.In(zone).Format("2006-01-02")), nil
		}
	}
	for _, layout := range []string{"2 Jan 2006", "02-Jan-2006", "2-Jan-2006", "Jan 2, 2006", "January 2, 2006", "2 January 2006"} {
		if ts, err := time.Parse(layout, t); err == nil {
			return Date(ts.Format("2006-01-02")), nil
		}
	}
	day := t
	if i := strings.IndexAny(t, " T"); i >= 0 {
		day = t[:i]
	}
	parts := strings.FieldsFunc(day, func(r rune) bool { return r == '/' || r == '-' || r == '.' })
	if len(parts) != 3 {
		return "", fmt.Errorf("%q is not a date this tool can read (use 2026-12-31 or 31/12/2026)", raw)
	}
	nums := make([]int, 3)
	for i, p := range parts {
		n, err := strconv.Atoi(p)
		if err != nil {
			return "", fmt.Errorf("%q is not a date this tool can read", raw)
		}
		nums[i] = n
	}
	var y, m, d int
	switch {
	case len(parts[0]) == 4:
		y, m, d = nums[0], nums[1], nums[2]
	case len(parts[2]) == 4 && order == MDY:
		m, d, y = nums[0], nums[1], nums[2]
	case len(parts[2]) == 4:
		d, m, y = nums[0], nums[1], nums[2]
	default:
		return "", fmt.Errorf("%q has no four-digit year; this tool will not guess the century or the order", raw)
	}
	if m < 1 || m > 12 {
		return "", fmt.Errorf("%q has month %d; if this file writes the month first, import it as month-first (or day-first if it is the other way)", raw, m)
	}
	ts := time.Date(y, time.Month(m), d, 0, 0, 0, 0, time.UTC)
	if ts.Day() != d || y < 2000 || y > 2100 {
		return "", fmt.Errorf("%q is not a real date", raw)
	}
	return Date(ts.Format("2006-01-02")), nil
}

func (d Date) time() time.Time {
	ts, _ := time.Parse("2006-01-02", string(d))
	return ts
}

// AddDays moves a date forward. With businessDays, Saturdays and Sundays are
// not counted. Bank holidays are not known to this tool, so a payout due after
// a holiday can show as one day late; that limit is printed beside the result.
func AddDays(d Date, days int, businessDays bool) Date {
	ts := d.time()
	for days > 0 {
		ts = ts.AddDate(0, 0, 1)
		if businessDays && (ts.Weekday() == time.Saturday || ts.Weekday() == time.Sunday) {
			continue
		}
		days--
	}
	return Date(ts.Format("2006-01-02"))
}
