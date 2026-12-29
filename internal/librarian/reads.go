package librarian

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/17tayyy/wong/memory/brain"
	"github.com/17tayyy/wong/memory/search"
)

const readsFile = "librarian-reads.json"

// counted is since when the notes the sessions read are counted without a break, and where: by the server at Where, for
// every machine, or when it is empty on this one, which knows only of its own.
type counted struct {
	Where string    `json:"where,omitempty"`
	Since time.Time `json:"since"`
}

// CountReads keeps since when the reads are counted at where, once a session that ended after began had its own
// counted. It starts again when they are counted somewhere else, which knows nothing of the ones before.
func CountReads(dir, where string, began time.Time) error {
	info, err := os.Stat(statePath(dir, "utility.json"))
	if err != nil || info.ModTime().Before(began.Add(-time.Second)) {
		return nil
	}
	if c := (&Librarian{Brain: dir}).counted(); !c.Since.IsZero() && c.Where == where {
		return nil
	}
	data, err := json.Marshal(counted{Where: where, Since: time.Now().UTC()})
	if err != nil {
		return err
	}
	if err := brain.IgnoreState(dir, "librarian*"); err != nil {
		return err
	}
	return os.WriteFile(statePath(dir, readsFile), data, 0o600)
}

func (l *Librarian) counted() counted {
	var c counted
	data, err := os.ReadFile(statePath(l.Brain, readsFile))
	if err != nil || json.Unmarshal(data, &c) != nil {
		return counted{}
	}
	return c
}

// unread tells the notes no session read in all the time the reads are counted; none before that is idleDays.
func (l *Librarian) unread() func(rel string) bool {
	c := l.counted()
	if c.Since.IsZero() || c.Since.After(time.Now().AddDate(0, 0, -idleDays)) {
		return func(string) bool { return false }
	}
	useful, read := search.LoadUtilities(l.Brain).Notes, l.readHere()
	return func(rel string) bool { return useful[rel] <= 0 && !read[rel] }
}

// readHere are the notes the sessions of this machine read, by path, that are not counted yet.
func (l *Librarian) readHere() map[string]bool {
	out := map[string]bool{}
	files, _ := filepath.Glob(statePath(l.Brain, filepath.Join("reads", "*")))
	for _, f := range files {
		data, _ := os.ReadFile(f)
		for line := range strings.Lines(string(data)) {
			var r struct{ Path string }
			if json.Unmarshal([]byte(line), &r) == nil && r.Path != "" {
				out[r.Path] = true
			}
		}
	}
	return out
}
