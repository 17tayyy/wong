package remote

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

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
	var kept, left []Upload
	var refused []Refusal
	for _, p := range pushes {
		if why := memory.Unfit(p.Path, p.Content, s.rules); p.Sha != "" && why != "" {
			refused = append(refused, Refusal{p.Path, why})
			left = append(left, p)
			continue
		}
		kept = append(kept, p)
	}
	return withoutMoved(kept, left), refused, nil
}

// withoutMoved takes from a push the deletions of the notes whose new copy, moved or archived, is among the refused: the
// server would be left with neither. They go once the copy does.
func withoutMoved(pushes, refused []Upload) []Upload {
	return slices.DeleteFunc(pushes, func(gone Upload) bool {
		return gone.Sha == "" && slices.ContainsFunc(refused, func(p Upload) bool { return movedTo(gone, p) })
	})
}

// movedTo reports whether a file the server does not have is the new copy of one that is gone from its place: it holds
// the same, or it has the same name.
func movedTo(gone, p Upload) bool {
	file := path.Base(p.Path)
	return p.Base == "" && (p.Sha == gone.Base || file == path.Base(gone.Path) && file != "MEMORY.md")
}

// allFit refuses changes that would put, or put back, a note with characters nobody sees or orders to the agent.
func (s *Store) allFit(ups []Upload) error {
	for _, p := range ups {
		if why := memory.Unfit(p.Path, p.Content, s.rules); p.Sha != "" && why != "" {
			return refuse(ErrUnfit, "Nothing changed: in %s, %s.", p.Path, why)
		}
	}
	return nil
}

// noteRules is how a server tells its rules to a browser that opens a sealed brain, whose notes the server cannot check.
type noteRules struct {
	Orders   bool     `json:"orders"`
	Patterns []string `json:"patterns"`
}

func (s *Store) noteRules() noteRules {
	out := noteRules{Orders: !s.rules.Off, Patterns: []string{}}
	for _, re := range s.rules.Own {
		out.Patterns = append(out.Patterns, re.String())
	}
	return out
}

// ServerRules asks the server for the rules in its settings; a server too old to tell them has the default ones.
func (c *Client) ServerRules(ctx context.Context) (note.Rules, error) {
	resp, err := c.send(ctx, http.MethodGet, "/api/rules", nil)
	if err != nil {
		return note.Rules{}, err
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusOK:
	case http.StatusNotFound, http.StatusMethodNotAllowed:
		return note.Rules{}, nil
	default:
		return note.Rules{}, failed(resp)
	}
	var said noteRules
	if err := json.NewDecoder(resp.Body).Decode(&said); err != nil {
		return note.Rules{}, err
	}
	return note.CompileRules(!said.Orders, said.Patterns)
}

// Held are the files the server has that a push of all of them from this machine would refuse as they are here, each with
// why, and the new copies of the ones moved or archived here that it would refuse too.
func Held(brain string, st State, rules note.Rules) ([]Refusal, error) {
	var held []Refusal
	var gone []Upload
	for file, sha := range st.Files {
		data, err := os.ReadFile(filepath.Join(brain, file))
		if errors.Is(err, fs.ErrNotExist) {
			gone = append(gone, Upload{Path: file, Base: sha})
			continue
		}
		if err != nil {
			return nil, err
		}
		if why := memory.Unfit(file, data, rules); why != "" {
			held = append(held, Refusal{file, why})
		}
	}
	if len(gone) > 0 {
		local, kept, err := walk(brain, Sha)
		if err != nil {
			return nil, err
		}
		for file, sha := range local {
			p := Upload{Path: file, Base: st.Files[file], Sha: sha}
			if kept[file] || !slices.ContainsFunc(gone, func(g Upload) bool { return movedTo(g, p) }) {
				continue
			}
			data, err := os.ReadFile(filepath.Join(brain, file))
			if err != nil {
				return nil, err
			}
			if why := memory.Unfit(file, data, rules); why != "" {
				held = append(held, Refusal{file, why})
			}
		}
	}
	slices.SortFunc(held, func(a, b Refusal) int { return strings.Compare(a.Path, b.Path) })
	return held, nil
}

// unfit refuses to save a note that why says is not to be kept as it is, unless why is "".
func unfit(why string) error {
	if why == "" {
		return nil
	}
	return refuse(ErrUnfit, "The note did not save: %s.", why)
}
