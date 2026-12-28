package main

import (
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"strings"
	"time"

	"github.com/sreenivas-sadhu-prabhakara/payment-gateway-settlement-reconciler/internal/recon"
)

const maxJSONBytes = 1 << 20

// Server is the local web interface and its JSON API over one Store. All of
// it is same-origin on the loopback address; nothing is fetched from anywhere.
type Server struct {
	store *Store
	ui    fs.FS
	mux   *http.ServeMux
}

// NewServer builds the router.
func NewServer(store *Store, ui fs.FS) *Server {
	s := &Server{store: store, ui: ui, mux: http.NewServeMux()}
	s.mux.Handle("GET /", http.FileServerFS(ui))
	s.mux.HandleFunc("GET /api/state", s.handleState)
	s.mux.HandleFunc("GET /api/result", s.handleResult)
	s.mux.HandleFunc("GET /api/journal.csv", s.handleJournalCSV)
	s.mux.HandleFunc("GET /api/orders.csv", s.handleOrdersCSV)
	s.mux.HandleFunc("PUT /api/profile", s.handlePutProfile)
	s.mux.HandleFunc("DELETE /api/profile", s.handleDeleteProfile)
	s.mux.HandleFunc("PUT /api/current", s.handlePutCurrent)
	s.mux.HandleFunc("POST /api/import", s.handleImport)
	s.mux.HandleFunc("DELETE /api/import", s.handleClearImport)
	s.mux.HandleFunc("PUT /api/form2307", s.handleForm2307)
	return s
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("Cache-Control", "no-store")
	// A page in another tab of the same browser must not be able to post a
	// file into this tool: writes need the JSON or text type a form cannot send
	// without a preflight, and a foreign Origin is refused outright.
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		if o := r.Header.Get("Origin"); o != "" && o != "http://"+r.Host {
			writeError(w, http.StatusForbidden, fmt.Errorf("requests from another site are refused"))
			return
		}
	}
	s.mux.ServeHTTP(w, r)
}

// ---------- profiles, as the form edits them ----------

// methodForm is one method rate as typed: strings, so the exact decimal is
// parsed here and never passes through a binary float.
type methodForm struct {
	Method    string `json:"method"`
	Percent   string `json:"percent"`
	Fixed     string `json:"fixed"`
	Confirmed bool   `json:"confirmed"`
}

type profileForm struct {
	Original       string       `json:"original"`
	Name           string       `json:"name"`
	Country        string       `json:"country"`
	CycleDays      int          `json:"cycleDays"`
	BusinessDays   bool         `json:"businessDays"`
	CycleConfirmed bool         `json:"cycleConfirmed"`
	Methods        []methodForm `json:"methods"`
	Tax            string       `json:"tax"`
	TaxConfirmed   bool         `json:"taxConfirmed"`
	GSTSplit       string       `json:"gstSplit"`
	WHT            string       `json:"wht"`
	WHTConfirmed   bool         `json:"whtConfirmed"`
	WHTExempt      bool         `json:"whtExempt"`
	SmallMerchant  bool         `json:"smallMerchant"`
	Unconfirmed    []string     `json:"unconfirmed"`
}

func percentText(ppm int64) string { return strings.TrimSuffix(recon.FormatPercent(ppm), "%") }

func toForm(p recon.Profile) profileForm {
	f := profileForm{Name: p.Name, Country: p.Country, CycleDays: p.CycleDays, BusinessDays: p.BusinessDays, CycleConfirmed: p.CycleConfirmed,
		Methods: []methodForm{}, Tax: percentText(p.TaxPPM), TaxConfirmed: p.TaxConfirmed, GSTSplit: p.GSTSplit, WHT: percentText(p.WHTPPM),
		WHTConfirmed: p.WHTConfirmed, WHTExempt: p.WHTExempt, SmallMerchant: p.SmallMerchant, Unconfirmed: p.Unconfirmed()}
	if f.Unconfirmed == nil {
		f.Unconfirmed = []string{}
	}
	for _, m := range p.Methods {
		f.Methods = append(f.Methods, methodForm{Method: m.Method, Percent: percentText(m.PercentPPM), Fixed: recon.Decimal(m.FixedMinor), Confirmed: m.Confirmed})
	}
	return f
}

func fromForm(f profileForm) (recon.Profile, error) {
	p := recon.Profile{Name: f.Name, Country: f.Country, CycleDays: f.CycleDays, BusinessDays: f.BusinessDays, CycleConfirmed: f.CycleConfirmed,
		TaxConfirmed: f.TaxConfirmed, GSTSplit: f.GSTSplit, WHTConfirmed: f.WHTConfirmed, WHTExempt: f.WHTExempt, SmallMerchant: f.SmallMerchant,
		Methods: []recon.MethodRate{}}
	var err error
	if p.TaxPPM, err = recon.ParsePercent(f.Tax, 30); err != nil {
		return p, fmt.Errorf("tax on fee: %w", err)
	}
	if f.Country == "PH" {
		if p.WHTPPM, err = recon.ParsePercent(f.WHT, 5); err != nil {
			return p, fmt.Errorf("withholding: %w", err)
		}
	}
	for _, m := range f.Methods {
		if strings.TrimSpace(m.Method) == "" && strings.TrimSpace(m.Percent) == "" && strings.TrimSpace(m.Fixed) == "" {
			continue // an empty row the form left behind
		}
		mr := recon.MethodRate{Method: m.Method, Confirmed: m.Confirmed}
		if mr.PercentPPM, err = recon.ParsePercent(m.Percent, 20); err != nil {
			return p, fmt.Errorf("%s rate: %w", m.Method, err)
		}
		cur := recon.INR
		if f.Country == "PH" {
			cur = recon.PHP
		}
		if mr.FixedMinor, err = recon.ParseOptionalAmount(m.Fixed, cur, recon.Major); err != nil {
			return p, fmt.Errorf("%s fixed fee: %w", m.Method, err)
		}
		p.Methods = append(p.Methods, mr)
	}
	return p, p.Validate()
}

// ---------- reads ----------

type importInfo struct {
	FileName   string            `json:"fileName"`
	Unit       recon.Unit        `json:"unit"`
	DateOrder  recon.DateOrder   `json:"dateOrder"`
	ImportedAt string            `json:"importedAt"`
	Rows       int               `json:"rows"`
	Columns    []recon.ColumnUse `json:"columns"`
}

type stateResponse struct {
	DataFile string                 `json:"dataFile"`
	Profiles []profileForm          `json:"profiles"`
	Current  string                 `json:"current"`
	Imports  map[string]*importInfo `json:"imports"`
	Params   []recon.Param          `json:"params"`
	Form2307 string                 `json:"form2307"`
	Starters map[string]profileForm `json:"starters"`
}

func (s *Server) handleState(w http.ResponseWriter, r *http.Request) {
	out := stateResponse{DataFile: s.store.Path(), Profiles: []profileForm{}, Imports: map[string]*importInfo{}, Params: recon.Params(),
		Starters: map[string]profileForm{"IN": toForm(recon.NewProfile("", "IN")), "PH": toForm(recon.NewProfile("", "PH"))}}
	s.store.Read(func(ws *Workspace) {
		for _, p := range ws.Profiles {
			out.Profiles = append(out.Profiles, toForm(p))
		}
		out.Current = ws.Current
		p, _ := ws.Profile(ws.Current)
		for kind, imp := range map[string]*Import{"orders": ws.Orders, "settlement": ws.Settlement, "bank": ws.Bank} {
			if imp == nil {
				continue
			}
			info := &importInfo{FileName: imp.FileName, Unit: imp.Unit, DateOrder: imp.DateOrder, ImportedAt: imp.ImportedAt, Rows: imp.Rows, Columns: []recon.ColumnUse{}}
			if p != nil {
				if cols, _, err := parseImport(kind, *imp, *p); err == nil {
					info.Columns = cols
				}
			}
			out.Imports[kind] = info
		}
		if ws.Form2307 != nil {
			out.Form2307 = recon.Decimal(*ws.Form2307)
		}
	})
	writeJSON(w, http.StatusOK, out)
}

// parseImport parses one stored import under a profile, returning the column
// mapping, the row count and any refusal.
func parseImport(kind string, imp Import, p recon.Profile) ([]recon.ColumnUse, int, error) {
	switch kind {
	case "orders":
		o, err := recon.ParseOrders(imp.Text, p.Currency(), imp.Unit, imp.DateOrder, p.Zone())
		return o.Columns, len(o.Rows), err
	case "settlement":
		st, err := recon.ParseSettlement(imp.Text, p.Currency(), imp.Unit, imp.DateOrder, p.Zone())
		return st.Columns, len(st.Lines), err
	case "bank":
		b, err := recon.ParseBank(imp.Text, p.Currency(), imp.Unit, imp.DateOrder, p.Zone())
		return b.Columns, len(b.Credits), err
	}
	return nil, 0, fmt.Errorf("%q is not orders, settlement or bank", kind)
}

type resultResponse struct {
	Ready  bool          `json:"ready"`
	Need   []string      `json:"need"`
	Error  string        `json:"error"`
	Result *recon.Result `json:"result"`
}

func (s *Server) result() resultResponse {
	out := resultResponse{Need: []string{}}
	s.store.Read(func(ws *Workspace) {
		p, ok := ws.Profile(ws.Current)
		if !ok {
			out.Need = append(out.Need, "a gateway profile (Gateway settings)")
		}
		if ws.Orders == nil {
			out.Need = append(out.Need, "your shop's order export")
		}
		if ws.Settlement == nil {
			out.Need = append(out.Need, "the gateway's settlement report")
		}
		if len(out.Need) > 0 {
			return
		}
		in := recon.Input{Profile: *p, Form2307: ws.Form2307}
		var err error
		if in.Orders, err = recon.ParseOrders(ws.Orders.Text, p.Currency(), ws.Orders.Unit, ws.Orders.DateOrder, p.Zone()); err != nil {
			out.Error = "Order export: " + err.Error()
			return
		}
		if in.Settlement, err = recon.ParseSettlement(ws.Settlement.Text, p.Currency(), ws.Settlement.Unit, ws.Settlement.DateOrder, p.Zone()); err != nil {
			out.Error = "Settlement report: " + err.Error()
			return
		}
		if ws.Bank != nil {
			b, err := recon.ParseBank(ws.Bank.Text, p.Currency(), ws.Bank.Unit, ws.Bank.DateOrder, p.Zone())
			if err != nil {
				out.Error = "Bank statement: " + err.Error()
				return
			}
			in.Bank = &b
		}
		r := recon.Reconcile(in)
		out.Ready, out.Result = true, &r
	})
	return out
}

func (s *Server) handleResult(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.result())
}

func (s *Server) csv(w http.ResponseWriter, name string, write func(io.Writer, recon.Result) error) {
	res := s.result()
	if !res.Ready {
		msg := res.Error
		if msg == "" {
			msg = "nothing to export yet: import " + strings.Join(res.Need, " and ")
		}
		writeError(w, http.StatusConflict, fmt.Errorf("%s", msg))
		return
	}
	if res.Result.Draft && name == "settlement-journal" {
		name += "-DRAFT"
	}
	// The filename carries no gateway, order or account identifier.
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s.csv"`, name))
	_ = write(w, *res.Result)
}

func (s *Server) handleJournalCSV(w http.ResponseWriter, r *http.Request) {
	s.csv(w, "settlement-journal", recon.WriteJournalCSV)
}

func (s *Server) handleOrdersCSV(w http.ResponseWriter, r *http.Request) {
	s.csv(w, "order-reconciliation", recon.WriteOrdersCSV)
}

// ---------- writes ----------

func (s *Server) handlePutProfile(w http.ResponseWriter, r *http.Request) {
	var f profileForm
	if err := decodeBody(r, &f); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	p, err := fromForm(f)
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	if err := s.store.Write(func(ws *Workspace) error {
		target := strings.TrimSpace(f.Original)
		if other, ok := ws.Profile(p.Name); ok && recon.Key(other.Name) != recon.Key(target) {
			return fmt.Errorf("a gateway called %q already exists", other.Name)
		}
		if target == "" {
			ws.Profiles = append(ws.Profiles, p)
			if ws.Current == "" {
				ws.Current = p.Name
			}
			return nil
		}
		old, ok := ws.Profile(target)
		if !ok {
			return fmt.Errorf("no gateway called %q", target)
		}
		if old.Country != p.Country && recon.Key(ws.Current) == recon.Key(old.Name) && ws.HasImports() {
			return fmt.Errorf("the imported files were read in %s; clear them before changing this gateway's country", old.Currency())
		}
		if recon.Key(ws.Current) == recon.Key(old.Name) {
			ws.Current = p.Name
		}
		*old = p
		return nil
	}); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	s.handleState(w, r)
}

func (s *Server) handleDeleteProfile(w http.ResponseWriter, r *http.Request) {
	name := r.URL.Query().Get("name")
	if err := s.store.Write(func(ws *Workspace) error {
		for i, p := range ws.Profiles {
			if recon.Key(p.Name) != recon.Key(name) {
				continue
			}
			if recon.Key(ws.Current) == recon.Key(p.Name) {
				if ws.HasImports() {
					return fmt.Errorf("the imported files belong to %s; clear them first", p.Name)
				}
				ws.Current = ""
			}
			ws.Profiles = append(ws.Profiles[:i], ws.Profiles[i+1:]...)
			return nil
		}
		return fmt.Errorf("no gateway called %q", name)
	}); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	s.handleState(w, r)
}

func (s *Server) handlePutCurrent(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Name string `json:"name"`
	}
	if err := decodeBody(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	if err := s.store.Write(func(ws *Workspace) error {
		p, ok := ws.Profile(in.Name)
		if !ok {
			return fmt.Errorf("no gateway called %q", in.Name)
		}
		if recon.Key(ws.Current) == recon.Key(p.Name) {
			return nil
		}
		// Files imported for one gateway must never be judged against
		// another's agreement.
		if ws.HasImports() {
			return fmt.Errorf("the imported files belong to %s; clear them before switching to %s", ws.Current, p.Name)
		}
		ws.Current = p.Name
		return nil
	}); err != nil {
		writeError(w, http.StatusConflict, err)
		return
	}
	s.handleState(w, r)
}

func (s *Server) handleImport(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	kind := q.Get("kind")
	unit := recon.Unit(q.Get("unit"))
	order := recon.DateOrder(q.Get("dates"))
	if unit != recon.Major && unit != recon.Minor {
		writeError(w, http.StatusBadRequest, fmt.Errorf("unit must be major or minor"))
		return
	}
	if order != recon.DMY && order != recon.MDY {
		writeError(w, http.StatusBadRequest, fmt.Errorf("date order must be dmy or mdy"))
		return
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, recon.MaxFileBytes))
	if err != nil {
		writeError(w, http.StatusRequestEntityTooLarge, fmt.Errorf("that file is larger than %d MB", recon.MaxFileBytes>>20))
		return
	}
	name := strings.TrimSpace(q.Get("name"))
	if len(name) > 120 {
		name = name[:120]
	}
	imp := Import{FileName: name, Text: string(body), Unit: unit, DateOrder: order, ImportedAt: time.Now().Format("2006-01-02 15:04")}
	if err := s.store.Write(func(ws *Workspace) error {
		p, ok := ws.Profile(ws.Current)
		if !ok {
			return fmt.Errorf("choose or add a gateway under Gateway settings first: amounts are read in its currency")
		}
		_, rows, err := parseImport(kind, imp, *p)
		if err != nil {
			return err
		}
		imp.Rows = rows
		switch kind {
		case "orders":
			ws.Orders = &imp
		case "settlement":
			ws.Settlement = &imp
		case "bank":
			ws.Bank = &imp
		}
		return nil
	}); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	s.handleState(w, r)
}

func (s *Server) handleClearImport(w http.ResponseWriter, r *http.Request) {
	kind := r.URL.Query().Get("kind")
	if err := s.store.Write(func(ws *Workspace) error {
		switch kind {
		case "orders":
			ws.Orders = nil
		case "settlement":
			ws.Settlement = nil
		case "bank":
			ws.Bank = nil
		case "all":
			ws.Orders, ws.Settlement, ws.Bank, ws.Form2307 = nil, nil, nil, nil
		default:
			return fmt.Errorf("%q is not orders, settlement, bank or all", kind)
		}
		return nil
	}); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	s.handleState(w, r)
}

func (s *Server) handleForm2307(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Amount string `json:"amount"`
	}
	if err := decodeBody(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	if err := s.store.Write(func(ws *Workspace) error {
		if strings.TrimSpace(in.Amount) == "" {
			ws.Form2307 = nil
			return nil
		}
		v, err := recon.ParseAmount(in.Amount, recon.PHP, recon.Major)
		if err != nil {
			return err
		}
		if v < 0 {
			return fmt.Errorf("the Form 2307 total cannot be negative")
		}
		ws.Form2307 = &v
		return nil
	}); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	s.handleState(w, r)
}

// ---------- plumbing ----------

func decodeBody(r *http.Request, target any) error {
	d := json.NewDecoder(io.LimitReader(r.Body, maxJSONBytes))
	d.DisallowUnknownFields()
	if err := d.Decode(target); err != nil {
		return fmt.Errorf("could not read the request: %w", err)
	}
	return nil
}

func writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}

func writeError(w http.ResponseWriter, status int, err error) {
	writeJSON(w, status, map[string]string{"error": err.Error()})
}
