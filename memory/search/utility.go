package search

import (
	"encoding/json"
	"os"
	"path/filepath"

	"github.com/17tayyy/wong/memory/brain"
	"github.com/17tayyy/wong/memory/product"
)

// Nudge moves each score above 0 by the utility of its note, from -1 to 1, by at most weight of the score: a note
// that serves climbs over one that scores a little more, never over one that scores more than that, and a note the
// search does not find stays out.
func Nudge(scores, utility []float64, weight float64) {
	if weight <= 0 {
		return
	}
	for i, s := range scores {
		if s <= 0 || i >= len(utility) {
			continue
		}
		scores[i] = s * (1 + weight*min(max(utility[i], -1), 1))
	}
}

// Utilities are what the server knows of how the notes of the brain serve, as a computer keeps it in the brain's own state:
// how much the search moves a note for its utility, each note's utility by path in the brain, from -1 to 1, and why
// the notes that confused a task did.
type Utilities struct {
	Weight   float64            `json:"weight"`
	Notes    map[string]float64 `json:"notes,omitempty"`
	Confused map[string]string  `json:"confused,omitempty"`
}

// For is the utility of each of these notes, by path in the brain, 0 for those it does not know.
func (u Utilities) For(paths []string) []float64 {
	out := make([]float64, len(paths))
	for i, p := range paths {
		out[i] = u.Notes[filepath.ToSlash(p)]
	}
	return out
}

func utilitiesPath(brainDir string) string {
	return filepath.Join(brainDir, product.StateDir, "utility.json")
}

// LoadUtilities are the utilities this computer last had from the server, none when it never had them.
func LoadUtilities(brainDir string) Utilities {
	var u Utilities
	if data, err := os.ReadFile(utilitiesPath(brainDir)); err == nil {
		_ = json.Unmarshal(data, &u)
	}
	return u
}

// SaveUtilities keeps the utilities the server gave, in the brain's own state, out of its git.
func SaveUtilities(brainDir string, u Utilities) error {
	data, err := json.Marshal(u)
	if err != nil {
		return err
	}
	path := utilitiesPath(brainDir)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	if err := brain.IgnoreState(brainDir, "utility.json*"); err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}
