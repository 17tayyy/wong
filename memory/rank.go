package memory

import (
	"path"
	"path/filepath"
	"slices"

	"github.com/17tayyy/wong/memory/note"
	"github.com/17tayyy/wong/memory/search"
)

// Ranked is a note of a project's shelves with how much it has to do with a text.
type Ranked struct {
	Note  *note.Note
	Score float64
	// Path is the note's file, when it was read from one.
	Path string
}

// relevantScore is the score from which a note has to do with the text.
const relevantScore = 2

// Relevant says whether the note has to do with the text it was ranked for.
func (r Ranked) Relevant() bool { return r.Score >= relevantScore }

// RankNotes ranks any notes, such as those of a shelf on disk, for a text on the repository named repo, by the search
// alone.
func RankNotes(text, repo string, notes []*note.Note) []Ranked {
	return Order(notes, search.Notes(notes).Scores(search.Query{Text: text, Repo: repo}))
}

// RankFolder is RankNotes over the notes of a folder of the brain on disk, such as projects/<id>, read as search.Folder
// keeps them, each with its path, and moved by the utilities kept in the brain's own state.
func RankFolder(brainDir, folder string, q search.Query) ([]Ranked, error) {
	entries, err := search.Folder(brainDir, folder)
	if err != nil {
		return nil, err
	}
	notes := make([]*note.Note, len(entries))
	docs := make([]search.Doc, len(entries))
	where := map[*note.Note]string{}
	for i, e := range entries {
		notes[i], docs[i] = e.Note(), e.Doc
		where[notes[i]] = filepath.Join(brainDir, folder, e.File)
	}
	scores := search.New(docs).Scores(q)
	if u := search.LoadUtilities(brainDir); u.Weight > 0 {
		of := make([]string, len(entries))
		for i, e := range entries {
			of[i] = path.Join(filepath.ToSlash(folder), e.File)
		}
		search.Nudge(scores, u.For(of), u.Weight)
	}
	out := Order(notes, scores)
	for i := range out {
		out[i].Path = where[out[i].Note]
	}
	return out, nil
}

// Order puts the notes that have to do with the text first, by their scores, and leaves the rest as they came.
func Order(notes []*note.Note, scores []float64) []Ranked {
	out := make([]Ranked, len(notes))
	for i, n := range notes {
		out[i] = Ranked{Note: n, Score: scores[i]}
	}
	slices.SortStableFunc(out, func(a, b Ranked) int {
		switch {
		case a.Relevant() != b.Relevant():
			if a.Relevant() {
				return -1
			}
			return 1
		case !a.Relevant() || a.Score == b.Score:
			return 0
		case a.Score > b.Score:
			return -1
		}
		return 1
	})
	return out
}
