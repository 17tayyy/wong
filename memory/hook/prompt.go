package hook

import (
	"fmt"
	"path/filepath"
	"strings"

	"github.com/17tayyy/wong/memory"
	"github.com/17tayyy/wong/memory/link"
	"github.com/17tayyy/wong/memory/note"
	"github.com/17tayyy/wong/memory/product"
	"github.com/17tayyy/wong/memory/repos"
	"github.com/17tayyy/wong/memory/search"
)

// Pick is how many notes a message of the user brings at most, the score from which one has to do with it, and how
// close to the best note of the message, given before or not, another has to score, as a share of its score: a note
// that shares only one of the words the best ones share is noise, though it passes MinScore.
type Pick struct {
	Max       int
	MinScore  float64
	BestShare float64
}

// PromptNotes is what a message of the user in a session brings from the brain: the notes of the project of the
// session's repository that have to do with its text, as the brain's search scores them, those the session has not
// been shown yet and at most pick.Max of them, scoring pick.MinScore and pick.BestShare of the best. Empty when none
// does.
// A note to review, as FileNotes marks them, says why. The text is read and dropped: only the paths of the notes shown
// are kept, as FileNotes keeps them.
func PromptNotes(in Input, env Env, pick Pick) string {
	if pick.Max <= 0 || strings.TrimSpace(in.Prompt) == "" {
		return ""
	}
	dir, isRepo := toplevel(in.Cwd)
	if !isRepo {
		return ""
	}
	main := repos.InMain(dir)
	project := env.Repos.ProjectOf(main)
	if project == "" {
		return ""
	}
	ranked, _ := memory.RankFolder(env.Brain, filepath.Join("projects", project), search.Query{Text: in.Prompt, Repo: filepath.Base(main)})
	superseded := map[string]bool{}
	for _, r := range ranked {
		for _, old := range r.Note.Supersedes {
			superseded[old] = true
		}
	}
	shown := seen(env.Brain, in.SessionID)
	m := newMarker(env, project, dir)
	defer m.save()
	var b strings.Builder
	var given []string
	floor := pick.MinScore
	if len(ranked) > 0 {
		floor = max(floor, ranked[0].Score*pick.BestShare)
	}
	for _, r := range ranked {
		if len(given) == pick.Max || r.Score < floor {
			break
		}
		p := r.Path
		if shown[p] || superseded[r.Note.Name] || superseded[strings.TrimSuffix(filepath.Base(p), ".md")] {
			continue
		}
		rel, _ := filepath.Rel(env.Brain, p)
		fmt.Fprintf(&b, "- %s (%s)", r.Note.Name, link.MemoryDir(env.Brain, env.Home, filepath.ToSlash(rel)))
		if r.Note.Kind == note.Pitfall {
			b.WriteString(", a pitfall")
		}
		if d := r.Note.Description; d != "" && d != r.Note.Name {
			b.WriteString(": " + d)
		}
		b.WriteString("\n")
		// The search keeps no verified date: the note's own file says it.
		whole, err := note.Load(p)
		if err != nil {
			whole = r.Note
		}
		for _, d := range m.doubts(p, whole) {
			b.WriteString("  - " + d + "\n")
		}
		given = append(given, p)
	}
	if len(given) == 0 {
		return ""
	}
	remember(env.Brain, in.SessionID, given)
	keep(env.Brain, promptedDir, in.SessionID, given)
	return fmt.Sprintf("%s: notes of the brain's project %q that may bear on this message; read the ones that do before you answer:\n", product.Name, project) +
		strings.TrimRight(b.String(), "\n")
}
