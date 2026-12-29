package librarian

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"time"

	"github.com/17tayyy/wong/memory/brain"
	"github.com/17tayyy/wong/memory/product"
)

const (
	stateFile = "librarian.json"
	lockFile  = "librarian.lock"
	// lockLife is how old a lock is when the pass that left it must have died.
	lockLife = 2 * time.Hour
)

// state is what the librarian keeps on this machine, in the brain's own state folder, which never syncs.
type state struct {
	// Tried is when the last pass began, whether or not it ended well.
	Tried time.Time `json:"tried"`
	// Notes are the notes already looked at, by path in the brain.
	Notes map[string]looked `json:"notes"`
	// Maps is the hash of the notes each shelf's map was drawn from.
	Maps      map[string]string `json:"maps"`
	Proposals []Proposal        `json:"proposals,omitempty"`
	Discarded []string          `json:"discarded,omitempty"`
	// Undo is what the last pass that changed something changed, and the proposals accepted since, in order.
	Undo []change `json:"undo,omitempty"`
}

// looked is a note as the librarian last saw it: what it said, the findings it had, and the keys that are the librarian's.
type looked struct {
	Says     string   `json:"says"`
	Findings string   `json:"findings,omitempty"`
	Keys     []string `json:"keys,omitempty"`
}

func statePath(dir, file string) string { return filepath.Join(dir, product.StateDir, file) }

func loadState(dir string) (*state, error) {
	st := &state{}
	data, err := os.ReadFile(statePath(dir, stateFile))
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	if err == nil {
		if err := json.Unmarshal(data, st); err != nil {
			return nil, fmt.Errorf("%s: %w", statePath(dir, stateFile), err)
		}
	}
	if st.Notes == nil {
		st.Notes = map[string]looked{}
	}
	if st.Maps == nil {
		st.Maps = map[string]string{}
	}
	return st, nil
}

func (st *state) save(dir string) error {
	data, err := json.MarshalIndent(st, "", " ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Join(dir, product.StateDir), 0o755); err != nil {
		return err
	}
	if err := brain.IgnoreState(dir, "librarian*"); err != nil {
		return err
	}
	path := statePath(dir, stateFile)
	if err := os.WriteFile(path+".tmp", data, 0o600); err != nil {
		return err
	}
	return os.Rename(path+".tmp", path)
}

// ErrBusy is what the librarian answers while another of its passes runs on the brain.
var ErrBusy = errors.New("the librarian is already at work on this brain")

// lock keeps two passes from working on the brain at once; the function it returns ends it.
func lock(dir string) (func(), error) {
	if err := os.MkdirAll(filepath.Join(dir, product.StateDir), 0o755); err != nil {
		return nil, err
	}
	path := statePath(dir, lockFile)
	if info, err := os.Stat(path); err == nil && time.Since(info.ModTime()) > lockLife {
		os.Remove(path)
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if errors.Is(err, fs.ErrExist) {
		return nil, fmt.Errorf("%w; if no pass is running, delete %s", ErrBusy, path)
	}
	if err != nil {
		return nil, err
	}
	f.Close()
	return func() { os.Remove(path) }, nil
}

// Due says whether a day went by since the last pass on the brain began.
func Due(dir string, now time.Time) bool {
	st, err := loadState(dir)
	return err == nil && now.Sub(st.Tried) >= 24*time.Hour
}
