package librarian

import (
	"errors"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"time"

	"github.com/17tayyy/wong/memory/brain"
	"github.com/17tayyy/wong/memory/note"
	"github.com/17tayyy/wong/memory/shelfindex"
)

// change is something the librarian changed in the brain, with what it takes to put it back.
type change struct {
	Path string `json:"path"`
	// Before is the file as it was, dated Modified, and After the hash of it as the librarian left it.
	Before   []byte    `json:"before,omitempty"`
	Modified time.Time `json:"modified,omitzero"`
	After    string    `json:"after"`
	// To is where a note that was archived went.
	To string `json:"to,omitempty"`
	// Map is what a shelf's map was and is, for an index written again since.
	Map *mapChange `json:"map,omitempty"`
	// KeysBefore are the keys of the note that were the librarian's.
	KeysBefore []string `json:"keys_before,omitempty"`
	// Accepted is the proposal the change was part of, which goes back or stays whole.
	Accepted *Proposal `json:"accepted,omitempty"`
}

type mapChange struct {
	Before string `json:"before"`
	After  string `json:"after"`
}

// Undone is what an undo put back, and what it left as it is because it changed since.
type Undone struct {
	Back, Left []string
}

// ErrNothing is what Undo answers when no pass is left to undo.
var ErrNothing = errors.New("there is nothing of the librarian's to undo")

// Undo puts back what the last pass changed and the proposals accepted since, but the notes that changed after. The
// proposals it takes back wait for the user again.
func (l *Librarian) Undo() (Undone, error) {
	unlock, err := lock(l.Brain)
	if err != nil {
		return Undone{}, err
	}
	defer unlock()
	st, err := loadState(l.Brain)
	if err != nil {
		return Undone{}, err
	}
	if len(st.Undo) == 0 {
		return Undone{}, ErrNothing
	}
	var out Undone
	seen := map[string]bool{}
	tell := func(list *[]string, rel string) {
		if !seen[rel] {
			seen[rel] = true
			*list = append(*list, rel)
		}
	}
	for len(st.Undo) > 0 {
		from := len(st.Undo) - 1
		for from > 0 && st.Undo[from].Accepted != nil && st.Undo[from-1].Accepted != nil && st.Undo[from-1].Accepted.ID == st.Undo[from].Accepted.ID {
			from--
		}
		group := st.Undo[from:]
		can := true
		for _, c := range group {
			can = can && l.canUndo(c)
		}
		for i := len(group) - 1; i >= 0; i-- {
			c := group[i]
			if !can {
				tell(&out.Left, c.Path)
				continue
			}
			if err := l.back(st, c); err != nil {
				return out, errors.Join(err, st.save(l.Brain))
			}
			tell(&out.Back, c.Path)
		}
		if a := group[0].Accepted; can && a != nil {
			st.Proposals = append(st.Proposals, *a)
		}
		st.Undo = st.Undo[:from]
		if err := st.save(l.Brain); err != nil {
			return out, err
		}
	}
	return out, nil
}

func (l *Librarian) canUndo(c change) bool {
	if c.To != "" {
		data, err := os.ReadFile(l.file(c.To))
		_, taken := os.Stat(l.file(c.Path))
		return err == nil && hash(string(data)) == c.After && errors.Is(taken, fs.ErrNotExist)
	}
	data, err := os.ReadFile(l.file(c.Path))
	if err != nil {
		return false
	}
	return hash(string(data)) == c.After || c.Map != nil && shelfindex.Map(string(data)) == c.Map.After
}

func (l *Librarian) back(st *state, c change) error {
	folder := path.Dir(c.Path)
	switch {
	case c.To != "":
		_, err := brain.Unarchive(l.Brain, filepath.FromSlash(c.To))
		return err
	case c.Map != nil:
		data, err := os.ReadFile(l.file(c.Path))
		if err != nil {
			return err
		}
		if hash(string(data)) != c.After {
			return l.putMap(folder, string(data), c.Map.Before)
		}
		if len(c.Before) == 0 {
			return os.Remove(l.file(c.Path))
		}
		return os.WriteFile(l.file(c.Path), c.Before, 0o644)
	}
	if err := l.put(c.Path, c.Before, c.Modified); err != nil {
		return err
	}
	was, err := note.Parse(c.Before)
	if err != nil {
		return err
	}
	st.take(c.Path, c.Before, func(n *looked) { n.Says, n.Keys, n.File = says(was), c.KeysBefore, hash(string(c.Before)) })
	if c.Accepted != nil {
		return brain.Reindex(l.file(folder))
	}
	return nil
}
