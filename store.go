package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sync"

	"github.com/sreenivas-sadhu-prabhakara/payment-gateway-settlement-reconciler/internal/recon"
)

// Import is one file the user brought in, kept as the text they gave so the
// reconciliation can be rerun from it after any settings change.
type Import struct {
	FileName   string          `json:"fileName"`
	Text       string          `json:"text"`
	Unit       recon.Unit      `json:"unit"`
	DateOrder  recon.DateOrder `json:"dateOrder"`
	ImportedAt string          `json:"importedAt"`
	Rows       int             `json:"rows"`
}

// Workspace is everything in the data file: the gateway profiles, which one
// the imported files belong to, the files themselves, and the Form 2307 total.
type Workspace struct {
	Version    int             `json:"version"`
	Profiles   []recon.Profile `json:"profiles"`
	Current    string          `json:"current"`
	Orders     *Import         `json:"orders,omitempty"`
	Settlement *Import         `json:"settlement,omitempty"`
	Bank       *Import         `json:"bank,omitempty"`
	Form2307   *int64          `json:"form2307,omitempty"`
}

func newWorkspace() *Workspace { return &Workspace{Version: 1, Profiles: []recon.Profile{}} }

// HasImports says whether any file has been imported.
func (w *Workspace) HasImports() bool { return w.Orders != nil || w.Settlement != nil || w.Bank != nil }

// Profile finds a profile by name.
func (w *Workspace) Profile(name string) (*recon.Profile, bool) {
	for i := range w.Profiles {
		if recon.Key(w.Profiles[i].Name) == recon.Key(name) {
			return &w.Profiles[i], true
		}
	}
	return nil, false
}

// Store keeps the workspace in memory and on disk in one plain JSON file,
// written atomically: a temporary file in the same folder, flushed, then
// renamed over the old one, so a crash leaves the previous good file intact.
type Store struct {
	mu   sync.RWMutex
	path string
	ws   *Workspace
}

// OpenStore loads the data file, or starts empty if there is none. It refuses
// an empty or unreadable file rather than opening it as a fresh workspace,
// which would hide the loss.
func OpenStore(path string) (*Store, error) {
	absolute, err := filepath.Abs(path)
	if err != nil {
		return nil, fmt.Errorf("data file %s: %w", path, err)
	}
	s := &Store{path: absolute, ws: newWorkspace()}
	raw, err := os.ReadFile(absolute)
	if errors.Is(err, fs.ErrNotExist) {
		return s, nil
	}
	if err != nil {
		return nil, fmt.Errorf("could not read the data file %s: %w", absolute, err)
	}
	if len(raw) == 0 {
		return nil, fmt.Errorf("the data file %s is empty: put your backup copy in its place, or delete the file to start again", absolute)
	}
	loaded := newWorkspace()
	if err := json.Unmarshal(raw, loaded); err != nil {
		return nil, fmt.Errorf("the data file %s is damaged or cut off (%v): put your backup copy in its place, or delete the file to start again", absolute, err)
	}
	if loaded.Version != 1 {
		return nil, fmt.Errorf("the data file %s is version %d, which this build cannot read", absolute, loaded.Version)
	}
	if loaded.Profiles == nil {
		loaded.Profiles = []recon.Profile{}
	}
	for i := range loaded.Profiles {
		if err := loaded.Profiles[i].Validate(); err != nil {
			return nil, fmt.Errorf("the data file %s holds a gateway that cannot be used (%v): put your backup copy in its place, or delete the file to start again", absolute, err)
		}
	}
	s.ws = loaded
	return s, nil
}

// Path is where the data file lives.
func (s *Store) Path() string { return s.path }

// Read runs fn under a read lock. fn must not keep or change the workspace.
func (s *Store) Read(fn func(w *Workspace)) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	fn(s.ws)
}

// Write runs fn on a copy, saves the copy, and only then makes it current. If
// fn or the save fails, memory and disk both keep what they had.
func (s *Store) Write(fn func(w *Workspace) error) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	raw, err := json.Marshal(s.ws)
	if err != nil {
		return fmt.Errorf("could not copy the workspace: %w", err)
	}
	next := newWorkspace()
	if err := json.Unmarshal(raw, next); err != nil {
		return fmt.Errorf("could not copy the workspace: %w", err)
	}
	if err := fn(next); err != nil {
		return err
	}
	if err := s.save(next); err != nil {
		return err
	}
	s.ws = next
	return nil
}

func (s *Store) save(w *Workspace) error {
	raw, err := json.MarshalIndent(w, "", "  ")
	if err != nil {
		return fmt.Errorf("could not encode the workspace: %w", err)
	}
	raw = append(raw, '\n')
	dir := filepath.Dir(s.path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("could not create %s: %w", dir, err)
	}
	tmp, err := os.CreateTemp(dir, filepath.Base(s.path)+".tmp-*")
	if err != nil {
		return fmt.Errorf("could not write beside %s: %w", s.path, err)
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName) // harmless once the rename has happened

	// The file holds the business's orders and payouts: owner-only.
	if err := tmp.Chmod(0o600); err != nil {
		tmp.Close()
		return fmt.Errorf("could not set permissions on %s: %w", tmpName, err)
	}
	if _, err := tmp.Write(raw); err != nil {
		tmp.Close()
		return fmt.Errorf("could not write %s: %w", tmpName, err)
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return fmt.Errorf("could not flush %s: %w", tmpName, err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("could not close %s: %w", tmpName, err)
	}
	if err := os.Rename(tmpName, s.path); err != nil {
		return fmt.Errorf("could not replace %s: %w", s.path, err)
	}
	return nil
}
