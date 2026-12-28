package recon

import (
	"encoding/csv"
	"fmt"
	"sort"
	"strings"
)

// MaxFileBytes caps an imported file.
const MaxFileBytes = 8 << 20

// maxRows caps an imported file's rows.
const maxRows = 200_000

// ColumnUse tells the user which of their headings was read as which field, so
// a wrong guess is visible before a single number is trusted.
type ColumnUse struct {
	Field   string `json:"field"`
	Heading string `json:"heading"`
}

type table struct {
	col     map[string]int
	uses    []ColumnUse
	rows    []row
	headAt  int
	present map[string]bool
}

type row struct {
	line  int
	cells []string
}

func (t *table) get(r row, field string) string {
	i, ok := t.col[field]
	if !ok || i >= len(r.cells) {
		return ""
	}
	return strings.TrimSpace(r.cells[i])
}

// Key normalises an identifier or heading for matching: lower case, letters
// and digits only. "Order #1001", "order-1001" and "ORDER 1001" all become
// "order1001".
func Key(s string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(s) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
		}
	}
	return b.String()
}

// headingKey normalises a heading, dropping a trailing bracketed unit such as
// "Amount (₹)" or "Fee [INR]".
func headingKey(h string) string {
	if i := strings.IndexAny(h, "(["); i > 0 {
		h = h[:i]
	}
	return Key(h)
}

// readTable finds the heading row (title rows above it are skipped), works out
// whether the file is comma, semicolon or tab separated, and maps headings to
// fields. Two headings that both mean one field are an error, not a guess.
func readTable(text string, fields []string, aliases map[string][]string, required []string, titles map[string]string) (*table, error) {
	text = strings.TrimPrefix(text, "\ufeff")
	if strings.TrimSpace(text) == "" {
		return nil, fmt.Errorf("the file is empty")
	}
	if len(text) > MaxFileBytes {
		return nil, fmt.Errorf("the file is larger than %d MB", MaxFileBytes>>20)
	}
	lookup := map[string]string{}
	for _, f := range fields {
		for _, a := range aliases[f] {
			lookup[a] = f
		}
	}
	var best error = fmt.Errorf("no heading row found: the first rows must include columns for %s", titleList(required, titles))
	for _, sep := range []rune{',', ';', '\t'} {
		r := csv.NewReader(strings.NewReader(text))
		r.Comma = sep
		r.FieldsPerRecord = -1
		r.LazyQuotes = true
		records, err := r.ReadAll()
		if err != nil {
			continue
		}
		if len(records) > maxRows {
			return nil, fmt.Errorf("the file has more than %d rows", maxRows)
		}
		for h := 0; h < len(records) && h < 15; h++ {
			col := map[string]int{}
			var uses []ColumnUse
			var clash error
			for i, cell := range records[h] {
				f, ok := lookup[headingKey(cell)]
				if !ok {
					continue
				}
				if j, dup := col[f]; dup {
					clash = fmt.Errorf("two columns could be %s: %q and %q; rename one of them", titles[f], strings.TrimSpace(records[h][j]), strings.TrimSpace(cell))
					break
				}
				col[f] = i
				uses = append(uses, ColumnUse{Field: titles[f], Heading: strings.TrimSpace(cell)})
			}
			missing := []string{}
			for _, f := range required {
				if _, ok := col[f]; !ok {
					missing = append(missing, f)
				}
			}
			if len(col) == 0 {
				continue
			}
			if clash != nil {
				return nil, clash
			}
			if len(missing) > 0 {
				if len(col) >= 2 {
					best = fmt.Errorf("line %d looks like the headings but has no column for %s (found: %s)", h+1, titleList(missing, titles), strings.Join(records[h], ", "))
				}
				continue
			}
			t := &table{col: col, uses: uses, headAt: h + 1, present: map[string]bool{}}
			for f := range col {
				t.present[f] = true
			}
			for i := h + 1; i < len(records); i++ {
				blank := true
				for _, c := range records[i] {
					if strings.TrimSpace(c) != "" {
						blank = false
						break
					}
				}
				if !blank {
					t.rows = append(t.rows, row{line: i + 1, cells: records[i]})
				}
			}
			sort.SliceStable(t.uses, func(a, b int) bool {
				return t.col[fieldOf(t.uses[a].Field, titles)] < t.col[fieldOf(t.uses[b].Field, titles)]
			})
			return t, nil
		}
	}
	return nil, best
}

func fieldOf(title string, titles map[string]string) string {
	for f, t := range titles {
		if t == title {
			return f
		}
	}
	return ""
}

func titleList(fields []string, titles map[string]string) string {
	out := make([]string, len(fields))
	for i, f := range fields {
		out[i] = titles[f]
	}
	return strings.Join(out, ", ")
}

// isTotalRow spots the "Total" line spreadsheets add at the bottom, which has
// no identifier and would otherwise be read as one enormous transaction.
func isTotalRow(r row) bool {
	for _, c := range r.cells {
		k := Key(c)
		if k == "" {
			continue
		}
		return k == "total" || k == "grandtotal" || k == "totals"
	}
	return false
}

// rowErrors gathers line errors so a whole file is refused with every problem
// listed at once, instead of one at a time.
type rowErrors []string

func (e *rowErrors) add(line int, format string, args ...any) {
	if len(*e) < 25 {
		*e = append(*e, fmt.Sprintf("line %d: ", line)+fmt.Sprintf(format, args...))
	}
}

func (e rowErrors) err(what string) error {
	if len(e) == 0 {
		return nil
	}
	return fmt.Errorf("the %s was not imported, nothing was changed. Fix these and import it again:\n%s", what, strings.Join(e, "\n"))
}
