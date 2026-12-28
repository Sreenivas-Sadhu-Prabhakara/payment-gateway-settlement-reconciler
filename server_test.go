package main

import (
	"encoding/json"
	"errors"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func newTestServer(t *testing.T) (*Server, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "data.json")
	store, err := OpenStore(path)
	if err != nil {
		t.Fatal(err)
	}
	ui, err := fs.Sub(webFiles, "web")
	if err != nil {
		t.Fatal(err)
	}
	return NewServer(store, ui), path
}

func call(t *testing.T, s *Server, method, url, body string) (int, string) {
	t.Helper()
	req := httptest.NewRequest(method, url, strings.NewReader(body))
	rec := httptest.NewRecorder()
	s.ServeHTTP(rec, req)
	return rec.Code, rec.Body.String()
}

const gatewayForm = `{"name":"Razorpay","country":"IN","cycleDays":2,"methods":[{"method":"card","percent":"2","fixed":"","confirmed":false},{"method":"UPI","percent":"0","fixed":"0","confirmed":false}],"tax":"18","gstSplit":"igst","wht":"0"}`

func TestFullFlowAndRestart(t *testing.T) {
	s, path := newTestServer(t)
	if code, body := call(t, s, "PUT", "/api/profile", gatewayForm); code != 200 {
		t.Fatalf("profile %d %s", code, body)
	}
	orders := "Order ID,Date,Amount,Method\nA1,01/12/2026,\"1,000.00\",card\n"
	settle := "type,order_id,amount,fee,tax,net,settlement_id,settled_at\npayment,A1,1000,20,3.60,976.40,S1,03/12/2026\n"
	if code, body := call(t, s, "POST", "/api/import?kind=orders&unit=major&dates=dmy&name=orders.csv", orders); code != 200 {
		t.Fatalf("orders %d %s", code, body)
	}
	if code, body := call(t, s, "POST", "/api/import?kind=settlement&unit=major&dates=dmy&name=s.csv", settle); code != 200 {
		t.Fatalf("settlement %d %s", code, body)
	}
	code, body := call(t, s, "GET", "/api/result", "")
	var res resultResponse
	if err := json.Unmarshal([]byte(body), &res); err != nil || code != 200 || !res.Ready {
		t.Fatalf("result %d %s", code, body)
	}
	if res.Result.Orders[0].Status != "Settled" || res.Result.Batches[0].Net != 97_640 {
		t.Errorf("result %+v", res.Result.Orders[0])
	}
	req := httptest.NewRequest("GET", "/api/journal.csv", nil)
	rec := httptest.NewRecorder()
	s.ServeHTTP(rec, req)
	if cd := rec.Header().Get("Content-Disposition"); !strings.Contains(cd, "settlement-journal-DRAFT.csv") {
		t.Errorf("draft journal filename %q", cd)
	}
	if !strings.Contains(rec.Body.String(), "976.40") {
		t.Errorf("journal %s", rec.Body.String())
	}

	// Restart: everything is still there.
	store, err := OpenStore(path)
	if err != nil {
		t.Fatal(err)
	}
	ui, _ := fs.Sub(webFiles, "web")
	again := NewServer(store, ui)
	_, body = call(t, again, "GET", "/api/result", "")
	if !strings.Contains(body, `"ready":true`) {
		t.Errorf("after restart: %s", body)
	}
	info, _ := os.Stat(path)
	if info.Mode().Perm() != 0o600 {
		t.Errorf("data file mode %v, want 0600", info.Mode().Perm())
	}
}

func TestRefusedImportChangesNothing(t *testing.T) {
	s, _ := newTestServer(t)
	call(t, s, "PUT", "/api/profile", gatewayForm)
	good := "Order ID,Date,Amount\nA1,01/12/2026,100\n"
	call(t, s, "POST", "/api/import?kind=orders&unit=major&dates=dmy&name=good.csv", good)
	code, body := call(t, s, "POST", "/api/import?kind=orders&unit=major&dates=dmy&name=bad.csv", "Order ID,Date,Amount\nA2,01/12/2026,\"80,50\"\n")
	if code != 400 || !strings.Contains(body, "80,50") {
		t.Errorf("bad import %d %s", code, body)
	}
	_, state := call(t, s, "GET", "/api/state", "")
	if !strings.Contains(state, "good.csv") || strings.Contains(state, "bad.csv") {
		t.Errorf("a refused import replaced the good one: %s", state)
	}
}

func TestSwitchingGatewayWithImportsIsRefused(t *testing.T) {
	s, _ := newTestServer(t)
	call(t, s, "PUT", "/api/profile", gatewayForm)
	call(t, s, "PUT", "/api/profile", strings.Replace(gatewayForm, "Razorpay", "PayU", 1))
	call(t, s, "POST", "/api/import?kind=orders&unit=major&dates=dmy&name=o.csv", "Order ID,Date,Amount\nA1,01/12/2026,100\n")
	if code, _ := call(t, s, "PUT", "/api/current", `{"name":"PayU"}`); code != http.StatusConflict {
		t.Errorf("switch with imports answered %d", code)
	}
	call(t, s, "DELETE", "/api/import?kind=all", "")
	if code, body := call(t, s, "PUT", "/api/current", `{"name":"PayU"}`); code != 200 || !strings.Contains(body, `"current":"PayU"`) {
		t.Errorf("switch after clearing %d %s", code, body)
	}
}

func TestProfileFormRejectsTypingSlips(t *testing.T) {
	s, _ := newTestServer(t)
	for _, bad := range []string{
		strings.Replace(gatewayForm, `"percent":"2"`, `"percent":"195"`, 1),
		strings.Replace(gatewayForm, `"fixed":""`, `"fixed":"1,5"`, 1),
		strings.Replace(gatewayForm, `"tax":"18"`, `"tax":"180"`, 1),
	} {
		if code, _ := call(t, s, "PUT", "/api/profile", bad); code != 400 {
			t.Errorf("accepted %s", bad)
		}
	}
}

func TestForeignOriginRefused(t *testing.T) {
	s, _ := newTestServer(t)
	req := httptest.NewRequest("PUT", "/api/profile", strings.NewReader(gatewayForm))
	req.Header.Set("Origin", "https://evil.example")
	rec := httptest.NewRecorder()
	s.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Errorf("foreign origin answered %d", rec.Code)
	}
}

func TestDamagedDataFileRefused(t *testing.T) {
	dir := t.TempDir()
	for name, content := range map[string]string{"empty.json": "", "cut.json": `{"version":1,"profiles":[{"na`,
		// valid JSON, but a gateway no form could have saved: it must not be used to judge payouts
		"edited.json": `{"version":1,"profiles":[{"name":"X","country":"XX","taxPpm":5000000,"methods":[]}],"current":"X"}`} {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := OpenStore(path); err == nil {
			t.Errorf("%s opened as a fresh workspace", name)
		}
	}
}

func TestFailedSaveChangesNothing(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "data")
	s, err := OpenStore(filepath.Join(dir, "ws.json"))
	if err != nil {
		t.Fatal(err)
	}
	set := func(v string, fail error) error {
		return s.Write(func(w *Workspace) error { w.Current = v; return fail })
	}
	current := func() (c string) { s.Read(func(w *Workspace) { c = w.Current }); return }
	if err := set("A", nil); err != nil {
		t.Fatal(err)
	}
	if err := set("B", errors.New("no")); err == nil || current() != "A" {
		t.Errorf("a rejected edit left %q", current())
	}
	os.RemoveAll(dir)
	os.WriteFile(dir, nil, 0o600) // the folder is now a file, so the save fails
	if err := set("C", nil); err == nil || current() != "A" {
		t.Errorf("a failed save left %q", current())
	}
}

// The page formats amounts itself; it must take the currency from the
// reconciliation (result.result.currency), or every peso shows as rupees.
func TestPageTakesCurrencyFromTheResult(t *testing.T) {
	js, err := os.ReadFile("web/assets/app.js")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(js), "result.result.currency") || strings.Contains(string(js), "(result && result.currency)") {
		t.Error("app.js money() does not read the currency from the reconciliation result")
	}
}
