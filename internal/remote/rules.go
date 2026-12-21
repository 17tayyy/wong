package remote

import (
	"errors"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"

	"github.com/17tayyy/wong/memory"
	"github.com/17tayyy/wong/memory/note"
)

// SetRules sets how the notes the brain takes are checked for orders to the agent that reads them.
func (s *Store) SetRules(r note.Rules) { s.rules = r }

// SetMirror makes the store a copy of a brain its own machine already holds, which takes every file pushed as it is.
func (s *Store) SetMirror() { s.mirror = true }

// SetRules sets how the notes each account's brain takes are checked for orders to the agent that reads them.
func (f *Folder) SetRules(r note.Rules) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.rules = r
	for _, s := range f.open {
		s.rules = r
	}
}

// fit takes from a push the notes with characters nobody sees or orders to the agent that reads them, each with why. A
// sealed brain's are checked on the machine that seals them, since the server cannot read them.
func (s *Store) fit(pushes []Upload) ([]Upload, []Refusal, error) {
	sealed, err := s.Sealed()
	if err != nil || sealed || s.mirror {
		return pushes, nil, err
	}
	var kept []Upload
	var refused []Refusal
	for _, p := range pushes {
		if why := memory.Unfit(p.Path, p.Content, s.rules); p.Sha != "" && why != "" {
			refused = append(refused, Refusal{p.Path, why})
			continue
		}
		kept = append(kept, p)
	}
	return kept, refused, nil
}

// Held are the files the server has that a push of all of them from this machine would refuse as they are here, each with why.
func Held(brain string, st State, rules note.Rules) ([]Refusal, error) {
	var held []Refusal
	for _, path := range slices.Sorted(maps.Keys(st.Files)) {
		data, err := os.ReadFile(filepath.Join(brain, path))
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, err
		}
		if why := memory.Unfit(path, data, rules); why != "" {
			held = append(held, Refusal{path, why})
		}
	}
	return held, nil
}

// unfit refuses to save a note that why says is not to be kept as it is, unless why is "".
func unfit(why string) error {
	if why == "" {
		return nil
	}
	return refuse(ErrUnfit, "The note did not save: %s.", why)
}
