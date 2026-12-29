package librarian

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/17tayyy/wong/internal/remote"
	"github.com/17tayyy/wong/memory/brain"
	"github.com/17tayyy/wong/memory/product"
)

const (
	stateFile = "librarian.json"
	lockFile  = "librarian.lock"
	// lockLife is how old a lock is when the pass that left it must have died.
	lockLife = 2 * time.Hour
)

// shared is what the librarian of a machine went over: the notes, by path in the brain, and the maps, by shelf.
type shared struct {
	Notes map[string]looked `json:"notes"`
	Maps  map[string]drawn  `json:"maps"`
}

// drawn is the map of a shelf as the librarian last drew it, from the notes with the hash From.
type drawn struct {
	From string `json:"from"`
	Turn int    `json:"turn"`
}

// state is what the librarian keeps on this machine, in the brain's own state folder, which never syncs, but for shared.
type state struct {
	shared `json:"-"`
	others []shared
	// Machine names this machine's file in remote.LibrarianDir.
	Machine string `json:"machine"`
	// Tried is when the last pass began, whether or not it ended well.
	Tried     time.Time  `json:"tried"`
	Proposals []Proposal `json:"proposals,omitempty"`
	Discarded []string   `json:"discarded,omitempty"`
	// Failed are the notes a pass stopped at because claude did, which the next one leaves for last.
	Failed []string `json:"failed,omitempty"`
	// Undo is what the last pass that changed something changed, and the proposals accepted since, in order.
	Undo []change `json:"undo,omitempty"`
}

// looked is a note as the librarian last saw it: what it said, the findings it had, and every key in it that is a
// librarian's, whichever machine's gave it.
type looked struct {
	Says     string   `json:"says"`
	Findings string   `json:"findings,omitempty"`
	Keys     []string `json:"keys,omitempty"`
	// File is the hash of the note's file as the librarian left it.
	File string `json:"file,omitempty"`
	Turn int    `json:"turn"`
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
	if st.Machine == "" {
		id := make([]byte, 6)
		if _, err := rand.Read(id); err != nil {
			return nil, err
		}
		st.Machine = hex.EncodeToString(id)
	}
	files, err := filepath.Glob(filepath.Join(dir, remote.LibrarianDir, "*.json"))
	if err != nil {
		return nil, err
	}
	for _, f := range files {
		data, err := os.ReadFile(f)
		var s shared
		// A file that does not read costs going over its notes again, and nothing else.
		if err != nil || json.Unmarshal(data, &s) != nil {
			continue
		}
		if filepath.Base(f) == st.Machine+".json" {
			st.shared = s
		} else {
			st.others = append(st.others, s)
		}
	}
	if st.Notes == nil {
		st.Notes = map[string]looked{}
	}
	if st.Maps == nil {
		st.Maps = map[string]drawn{}
	}
	return st, nil
}

// all are the files of every machine, this one's first.
func (st *state) all() []shared { return append([]shared{st.shared}, st.others...) }

// last is what the librarian that took the last turn at a note left, on any machine, with the keys of both when two took
// it at once. Turns order what the machines did without their clocks: what was done before says nothing of the note now.
func (st *state) last(rel string) looked {
	var last looked
	for _, s := range st.all() {
		switch n, ok := s.Notes[rel]; {
		case !ok || n.Turn < last.Turn:
		case n.Turn > last.Turn:
			last = n
		default:
			last.Keys = union(last.Keys, n.Keys)
		}
	}
	last.Keys = slices.Clone(last.Keys)
	return last
}

// seen is what a librarian left of a note with this file: the last to leave it just so, whatever another machine did
// since to a version that did not reach this one, or else the last of all.
func (st *state) seen(rel string, data []byte) looked {
	file, last := hash(string(data)), looked{Turn: -1}
	for _, s := range st.all() {
		if n, ok := s.Notes[rel]; ok && n.File == file && n.Turn > last.Turn {
			last = n
		}
	}
	if last.Turn < 0 {
		return st.last(rel)
	}
	last.Keys = slices.Clone(last.Keys)
	return last
}

// take is this machine's turn at a note with this file, which changes what was left of it.
func (st *state) take(rel string, data []byte, change func(*looked)) {
	n := st.seen(rel, data)
	n.Turn, n.File = st.last(rel).Turn+1, ""
	change(&n)
	st.Notes[rel] = n
}

// draw is the last turn a librarian took at the map of a shelf.
func (st *state) draw(folder string) int {
	last := 0
	for _, s := range st.all() {
		last = max(last, s.Maps[folder].Turn)
	}
	return last
}

// settle makes the version of a note a conflict ended with the last one, when it is one a librarian left before another
// machine's took a later turn at the version that went, for what is written next to start from it.
func (st *state) settle(it item) {
	if n := st.seen(it.path, it.data); n.Turn < st.last(it.path).Turn {
		st.take(it.path, it.data, func(l *looked) { l.File = n.File })
	}
}

// read says whether a librarian left a note as it is, or what the last one read in it is what it says.
func (st *state) read(it item) bool {
	file, last := hash(string(it.data)), st.last(it.path).Turn
	return slices.ContainsFunc(st.all(), func(s shared) bool {
		n, ok := s.Notes[it.path]
		return ok && (n.File == file || n.Turn == last && n.Says == says(it.note))
	})
}

// answered says whether a librarian looked at these findings of a note that said this.
func (st *state) answered(rel, says, findings string) bool {
	return findings == "" || slices.ContainsFunc(st.all(), func(s shared) bool {
		return s.Notes[rel].Says == says && s.Notes[rel].Findings == findings
	})
}

// drew says whether a librarian last drew the map of a shelf from the notes with this hash.
func (st *state) drew(folder, sum string) bool {
	last := st.draw(folder)
	return slices.ContainsFunc(st.all(), func(s shared) bool {
		m, ok := s.Maps[folder]
		return ok && m.Turn == last && m.From == sum
	})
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
	if err := os.Rename(path+".tmp", path); err != nil {
		return err
	}
	return st.share(dir)
}

// share writes this machine's file of remote.LibrarianDir, when what it went over changed.
func (st *state) share(dir string) error {
	if len(st.Notes)+len(st.Maps) == 0 {
		return nil
	}
	data, err := json.MarshalIndent(st.shared, "", " ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	path := filepath.Join(dir, remote.LibrarianDir, st.Machine+".json")
	if old, err := os.ReadFile(path); err == nil && bytes.Equal(old, data) {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return os.WriteFile(path, data, 0o644)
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
