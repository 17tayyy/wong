// Package noteuse is what tasks and sessions did with each note of the brain, and the utility it makes of that: how
// often a note was given, read, helped, went unused, confused or was repeated by a reviewer's finding, the older the
// less. Where the marks and reads are kept, and how much they weigh, are for its caller to say.
package noteuse

import (
	"cmp"
	"encoding/json"
	"math"
	"path"
	"slices"
	"strings"
	"time"

	"github.com/17tayyy/wong/memory/note"
	"github.com/17tayyy/wong/memory/search"
	"github.com/17tayyy/wong/memory/shelfindex"
)

// The marks a task leaves on a note it was given: Shown when it was, the verdict its agent gave when it ended
// (Helped, Unused or Confused), and Repeated when a finding of its reviewer said again what the note says.
const (
	Shown    = "shown"
	Helped   = "helped"
	Unused   = "unused"
	Confused = "confused"
	Repeated = "repeated"
)

// Verdicts are what a task's agent may say of a note it was given.
var Verdicts = []string{Helped, Unused, Confused}

// Served is what a task's agent said of a note it was given, by path in the brain, and why.
type Served struct {
	Path    string `json:"path"`
	Verdict string `json:"verdict"`
	Why     string `json:"why,omitempty"`
}

// Mark is something a task said or showed of a note of the brain, by path: one of the kinds above, with why, when it
// was said.
type Mark struct {
	Task string
	At   time.Time
	Path string
	Kind string
	Why  string
}

// Read is a note of the brain a session read, by path, and when.
type Read struct {
	At   time.Time
	Path string
}

// Utility is what tasks and sessions did with a note, each mark weighing half every half-life: how many tasks were
// given it, how many sessions read it, how many tasks it helped, went unused in, confused, or whose reviewer repeated
// it; Score sums it up, from -1 to 1, and Why is what the latest task it confused said.
type Utility struct {
	Shown    float64 `json:"shown"`
	Read     float64 `json:"read"`
	Helped   float64 `json:"helped"`
	Unused   float64 `json:"unused"`
	Confused float64 `json:"confused"`
	Repeated float64 `json:"repeated"`
	Score    float64 `json:"score"`
	Why      string  `json:"confused_why,omitempty"`
	Task     string  `json:"confused_task,omitempty"`
}

// score is how a note serves, from -1 to 1: what helped counts for it, a confusion twice against it, a read and a
// repetition by a reviewer, which say it holds and has to do with the work, a little for it, and going unused a
// little against it. Two marks' worth of nothing keep a note with few marks near 0.
func (u Utility) score() float64 {
	pos := u.Helped + u.Read/4 + u.Repeated/2
	neg := 2*u.Confused + u.Unused/4
	return (pos - neg) / (pos + neg + 2)
}

// Confuses says whether a task said the note confused it lately: a confusion weighs half or more, so within a
// half-life.
func (u Utility) Confuses() bool { return u.Confused >= 0.5 }

// Ignored says whether the note was given at least after times and nobody used it: no session read it, no task said
// it helped or confused it and no reviewer repeated it.
func (u Utility) Ignored(after int) bool {
	return u.Shown >= float64(after)-0.5 && u.Read+u.Helped+u.Confused+u.Repeated < 0.5
}

// Of is the utility of every note with marks or reads, by path in the brain, as of now: each mark or read weighs
// half every halfLife weeks before now.
func Of(marks []Mark, reads []Read, now time.Time, halfLife int) map[string]*Utility {
	out := map[string]*Utility{}
	life := float64(max(halfLife, 1)) * 7 * 24
	weigh := func(at time.Time) float64 {
		return math.Pow(0.5, max(now.Sub(at).Hours(), 0)/life)
	}
	of := func(p string) *Utility {
		if out[p] == nil {
			out[p] = &Utility{}
		}
		return out[p]
	}
	confusedAt := map[string]time.Time{}
	for _, m := range marks {
		u, w := of(m.Path), weigh(m.At)
		switch m.Kind {
		case Shown:
			u.Shown += w
		case Helped:
			u.Helped += w
		case Unused:
			u.Unused += w
		case Confused:
			u.Confused += w
			if !m.At.Before(confusedAt[m.Path]) {
				confusedAt[m.Path], u.Why, u.Task = m.At, m.Why, m.Task
			}
		case Repeated:
			u.Repeated += w
		}
	}
	for _, r := range reads {
		of(r.Path).Read += weigh(r.At)
	}
	for _, u := range out {
		u.Score = u.score()
	}
	return out
}

// Since is how far back the marks that still weigh go: after ten half-lives a mark weighs less than a thousandth.
func Since(now time.Time, halfLife int) time.Time {
	return now.AddDate(0, 0, -70*max(halfLife, 1))
}

// Utilities is what a computer keeps of the utilities, for its own search and check: the search moves a note by its
// utility at most weight of its score, or not at all for weight 0.
func Utilities(of map[string]*Utility, weight float64) search.Utilities {
	out := search.Utilities{Weight: weight, Notes: map[string]float64{}, Confused: map[string]string{}}
	for p, u := range of {
		if u.Score != 0 {
			out.Notes[p] = math.Round(u.Score*1000) / 1000
		}
		if u.Confuses() {
			out.Confused[p] = u.Why
		}
	}
	return out
}

// report is what Marks reads of a task's report.
type report struct {
	Received *struct {
		Block []string `json:"block"`
		Files []string `json:"files"`
	}
	Served []Served
	Rounds []struct {
		Review *struct {
			Findings []Finding `json:"findings"`
		}
	}
}

// Finding is what Marks reads of a finding of a task's reviewer: where, what and what would fix it, and the note it
// said the finding repeats, by name or path, when it said one.
type Finding struct {
	File    string `json:"file"`
	Problem string `json:"problem"`
	Fix     string `json:"fix"`
	Note    string `json:"note"`
}

// Marks are the marks the task id, on the repository at source, leaves on the notes its report says it was given, as of
// at, when it ended: each was shown, what its agent said of each, and the notes its reviewer's findings repeated, each
// once: those the reviewer named, and for a finding that named none, the note brain finds it repeats from score on.
func Marks(id, source string, rawReport []byte, at time.Time, brain *Brain, score float64) []Mark {
	var r report
	if len(rawReport) == 0 || json.Unmarshal(rawReport, &r) != nil || r.Received == nil {
		return nil
	}
	received := slices.Concat(r.Received.Block, r.Received.Files)
	slices.Sort(received)
	received = slices.Compact(received)
	var out []Mark
	for _, p := range received {
		out = append(out, Mark{Task: id, At: at, Path: p, Kind: Shown})
	}
	said := map[string]bool{}
	for _, s := range r.Served {
		if !slices.Contains(received, s.Path) || !slices.Contains(Verdicts, s.Verdict) || said[s.Path] {
			continue
		}
		said[s.Path] = true
		out = append(out, Mark{Task: id, At: at, Path: s.Path, Kind: s.Verdict, Why: clip(s.Why)})
	}
	repo := path.Base(source)
	repeated := map[string]bool{}
	for _, rd := range r.Rounds {
		if rd.Review == nil {
			continue
		}
		for _, f := range rd.Review.Findings {
			p := Named(f.Note, received, brain)
			if p == "" && f.Note == "" && brain != nil {
				p, _ = brain.Repeats(f, repo, received, score)
			}
			if p == "" || repeated[p] {
				continue
			}
			repeated[p] = true
			out = append(out, Mark{Task: id, At: at, Path: p, Kind: Repeated, Why: clip(firstLine(f.Problem))})
		}
	}
	return out
}

// Named is the note of received a reviewer named, by its path, its file's name or its own; empty for none.
func Named(ref string, received []string, brain *Brain) string {
	ref = strings.TrimSpace(ref)
	if ref == "" {
		return ""
	}
	for _, p := range received {
		if p == ref || strings.TrimSuffix(path.Base(p), ".md") == strings.TrimSuffix(path.Base(ref), ".md") {
			return p
		}
		if brain != nil && brain.notes[p] != nil && strings.EqualFold(brain.notes[p].Name, ref) {
			return p
		}
	}
	return ""
}

// File is a file of the brain, by path in it.
type File struct {
	Path    string
	Content []byte
}

// Brain is the notes of the brain a finding is compared with, by path, and the paths of each shelf.
type Brain struct {
	notes   map[string]*note.Note
	byShelf map[string][]string
}

// NewBrain reads the notes of the brain's files, those archived left out.
func NewBrain(files []File) *Brain {
	b := &Brain{notes: map[string]*note.Note{}, byShelf: map[string][]string{}}
	for _, f := range files {
		shelf, archived := shelfOf(f.Path)
		if shelf == "" || archived || !strings.HasSuffix(f.Path, ".md") || path.Base(f.Path) == "MEMORY.md" {
			continue
		}
		n, err := note.Parse(f.Content)
		if err != nil {
			continue
		}
		b.notes[f.Path] = n
		b.byShelf[shelf] = append(b.byShelf[shelf], f.Path)
	}
	return b
}

// Repeats is the note of received a finding repeats, with its score: ranked against the notes of its shelf, by the
// finding's file and words, it scores at least score, and some of it for the words alone, not only for the file. The
// best such note, or none.
func (b *Brain) Repeats(f Finding, repo string, received []string, score float64) (string, float64) {
	words := strings.TrimSpace(f.Problem + " " + f.Fix)
	if words == "" {
		return "", 0
	}
	var shelves []string
	for _, p := range received {
		if s, _ := shelfOf(p); b.notes[p] != nil && !slices.Contains(shelves, s) {
			shelves = append(shelves, s)
		}
	}
	slices.Sort(shelves)
	best, bestScore := "", 0.0
	for _, shelf := range shelves {
		paths := b.byShelf[shelf]
		set := make([]*note.Note, len(paths))
		for i, p := range paths {
			set[i] = b.notes[p]
		}
		ix := search.Notes(set)
		alone := ix.Scores(search.Query{Text: words, Repo: repo})
		with := ix.Scores(search.Query{Text: f.File + " " + words, Repo: repo})
		for i, p := range paths {
			if with[i] < score || alone[i] <= 0 || !slices.Contains(received, p) || with[i] <= bestScore {
				continue
			}
			best, bestScore = p, with[i]
		}
	}
	return best, bestScore
}

func shelfOf(p string) (shelf string, archived bool) {
	parts := strings.Split(p, "/")
	switch {
	case len(parts) >= 2 && parts[0] == "me":
		return "me", len(parts) == 3 && parts[1] == "archive"
	case len(parts) >= 3 && parts[0] == "projects":
		return parts[1], len(parts) == 4 && parts[2] == "archive"
	}
	return "", false
}

func firstLine(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		return s[:i]
	}
	return s
}

func clip(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	if r := []rune(s); len(r) > 300 {
		return string(r[:300]) + "…"
	}
	return s
}

// Ranked are the notes of of in order, by a key and then by path.
func Ranked(of map[string]*Utility, key func(*Utility) float64) []string {
	var out []string
	for p := range of {
		out = append(out, p)
	}
	slices.SortFunc(out, func(a, b string) int { return cmp.Or(cmp.Compare(key(of[b]), key(of[a])), strings.Compare(a, b)) })
	return out
}

// OrderIndex is the index of the shelf in folder, whose notes are entries, ordered by use: its core by score, the
// best first, and as its notes the sessions read most up to most of those read, the most read first, within
// maxBytes, 0 for the size index was written to; score and read take a note's path in the brain. A tie keeps the place
// the index gave. It says how many notes the core has and how many of the most read the index lists.
func OrderIndex(index, folder string, entries []shelfindex.Entry, score, read func(path string) float64, most, maxBytes int) (string, int, int) {
	core := shelfindex.Core(index, entries)
	figure := map[string]float64{}
	for _, e := range core {
		figure[e.File] = score(folder + "/" + e.File)
	}
	byFigure := func(x, y shelfindex.Entry) int { return cmp.Compare(figure[y.File], figure[x.File]) }
	slices.SortStableFunc(core, byFigure)
	picked := shelfindex.MostRead(index, entries)
	for _, e := range entries {
		if e.Note != nil && !shelfindex.InCore(e.Note) && e.Note.Visibility != note.Local && !slices.ContainsFunc(picked, func(m shelfindex.Entry) bool { return m.File == e.File }) {
			picked = append(picked, e)
		}
	}
	for _, e := range picked {
		figure[e.File] = read(folder + "/" + e.File)
	}
	picked = slices.DeleteFunc(picked, func(e shelfindex.Entry) bool { return figure[e.File] <= 0 })
	slices.SortStableFunc(picked, byFigure)
	text := shelfindex.Build(shelfindex.WithCore(index, core, picked[:min(len(picked), max(most, 0))]), entries, maxBytes)
	return text, len(core), len(shelfindex.MostRead(text, entries))
}
