package memory

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"go.yaml.in/yaml/v3"

	"github.com/17tayyy/wong/memory/search"
)

// EvalCases are the cases that measure the brain's search: what a message or a task says, and the notes it should
// find. Shelf and Repo hold for the cases that do not give their own.
type EvalCases struct {
	Shelf string     `yaml:"shelf"`
	Repo  string     `yaml:"repo"`
	Cases []EvalCase `yaml:"cases"`
}

// EvalCase is a text, with the files it is about if any, on a shelf of the brain, and the names of the notes the
// search should find for it.
type EvalCase struct {
	Text  string   `yaml:"text"`
	Paths []string `yaml:"paths"`
	Shelf string   `yaml:"shelf"`
	Repo  string   `yaml:"repo"`
	Want  []string `yaml:"want"`
}

// ReadEvalCases reads a file of cases, checking each has a text, a shelf and the notes it should find.
func ReadEvalCases(path string) (EvalCases, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return EvalCases{}, err
	}
	var c EvalCases
	if err := yaml.Unmarshal(data, &c); err != nil {
		return EvalCases{}, fmt.Errorf("%s: %w", path, err)
	}
	if len(c.Cases) == 0 {
		return EvalCases{}, fmt.Errorf("%s has no cases", path)
	}
	for i := range c.Cases {
		k := &c.Cases[i]
		k.Shelf, k.Repo = cmpOr(k.Shelf, c.Shelf), cmpOr(k.Repo, c.Repo, k.Shelf, c.Shelf)
		switch {
		case strings.TrimSpace(k.Text) == "" && len(k.Paths) == 0:
			return EvalCases{}, fmt.Errorf("case %d has no text nor paths", i+1)
		case len(k.Want) == 0:
			return EvalCases{}, fmt.Errorf("case %d says no note it should find: add want", i+1)
		}
		if _, err := Folder(k.Shelf); err != nil {
			return EvalCases{}, fmt.Errorf("case %d: %w", i+1, err)
		}
	}
	return c, nil
}

func cmpOr(values ...string) string {
	for _, v := range values {
		if v != "" {
			return v
		}
	}
	return ""
}

// EvalTop is how many of the first notes a case is judged on.
const EvalTop = 5

// EvalResult is how the search did on a case: how many of the notes it should find came among the first EvalTop,
// at what place the first of them came, 0 when none came at all, and the first notes it found.
type EvalResult struct {
	Case  EvalCase
	Found int
	First int
	Top   []string
}

// Eval runs the cases against the brain's folder on disk, as the hook of each message searches it.
func Eval(brainDir string, cases EvalCases) ([]EvalResult, error) {
	var out []EvalResult
	for _, c := range cases.Cases {
		folder, _ := Folder(c.Shelf)
		ranked, err := RankFolder(brainDir, folder, search.Query{Text: c.Text, Paths: c.Paths, Repo: c.Repo})
		if errors.Is(err, os.ErrNotExist) {
			return nil, fmt.Errorf("the brain at %s has no shelf %s", brainDir, c.Shelf)
		} else if err != nil {
			return nil, err
		}
		r := EvalResult{Case: c}
		for i, n := range ranked {
			if n.Score <= 0 {
				break
			}
			stem := strings.TrimSuffix(filepath.Base(n.Path), ".md")
			hit := slices.ContainsFunc(c.Want, func(w string) bool { return w == n.Note.Name || w == stem })
			if i < EvalTop {
				r.Top = append(r.Top, n.Note.Name)
				if hit {
					r.Found++
				}
			}
			if hit && r.First == 0 {
				r.First = i + 1
			}
		}
		out = append(out, r)
	}
	return out, nil
}

// EvalTotal is how the search did on all the cases: how many of the notes they should find came among the first
// EvalTop of their case, of how many, in how many cases at least one did, and the mean of 1/First.
type EvalTotal struct {
	Found, Wanted, Cases, AnyFound int
	MRR                            float64
}

// Total adds up results.
func Total(results []EvalResult) EvalTotal {
	t := EvalTotal{Cases: len(results)}
	for _, r := range results {
		t.Found += r.Found
		t.Wanted += min(len(r.Case.Want), EvalTop)
		if r.Found > 0 {
			t.AnyFound++
		}
		if r.First > 0 {
			t.MRR += 1 / float64(r.First)
		}
	}
	if t.Cases > 0 {
		t.MRR /= float64(t.Cases)
	}
	return t
}
