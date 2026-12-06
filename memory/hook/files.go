package hook

import (
	"bufio"
	"cmp"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	brainfs "github.com/17tayyy/wong/memory/brain"
	"github.com/17tayyy/wong/memory/check"
	"github.com/17tayyy/wong/memory/link"
	"github.com/17tayyy/wong/memory/note"
	"github.com/17tayyy/wong/memory/product"
	"github.com/17tayyy/wong/memory/repos"
)

const (
	maxFileNotes    = 5
	maxNoteFindings = 2
)

var sessionRE = regexp.MustCompile(`^[\w-]{1,128}$`)

// FileNotes answers PreToolUse on files with the notes of their project that cite them or their folder, each once per session.
// It keeps the notes of the brain the session reads, as NoteRead does.
func FileNotes(in Input, env Env) string {
	if NoteRead(in, env) {
		return answer(env.Agent, "PreToolUse", "")
	}
	files, _ := touched(in, env, true)
	var blocks []string
	for _, file := range files {
		if block := fileNotes(file, in.SessionID, env); block != "" {
			blocks = append(blocks, block)
		}
	}
	return answer(env.Agent, "PreToolUse", strings.Join(blocks, "\n"))
}

// taskSession is the key under which the hook of a task remembers the notes it showed, once in the task, whatever
// the session: each task has a brain folder of its own.
const taskSession = "task"

// TaskNotes answers PreToolUse for the agent of a task, working in the worktree dir, with the notes of shelves in
// brain, the task's own, that cite or apply to the files it is about to read or change, each once in the task. name,
// when set, is the name of the folder the notes cite the repository's files by, as the brain's remotes.yaml says it.
func TaskNotes(in Input, brain, dir, name string, shelves []string) string {
	home, _ := os.UserHomeDir()
	env := Env{Agent: Claude, Brain: brain, Home: home}
	main := repos.InMain(filepath.Clean(dir))
	if name != "" {
		env.RepoNames = map[string]string{main: name}
	}
	files, _ := touched(in, env, true)
	var blocks []string
	for _, shelf := range shelves {
		env.Repos = repos.Registry{shelf: {main}}
		for _, file := range files {
			if block := fileNotes(file, taskSession, env); block != "" {
				blocks = append(blocks, block)
			}
		}
	}
	return answer(Claude, "PreToolUse", strings.Join(blocks, "\n"))
}

// Hit is a note of the brain that cites a file or its folder.
type Hit struct {
	Path, Name, Description string
	Pitfall                 bool
	// SupersededBy names the notes of the project that replace this one.
	SupersededBy []string
	score        int
	note         *note.Note
}

// Citing returns the project of a file in a linked repo, the file's path in its repo, and the notes of that project that
// cite it or its folder or apply to it: pitfalls first, then the closest, and the ones another note supersedes last.
func Citing(file string, env Env) (project, rel string, hits []Hit) {
	file = filepath.Clean(file)
	if !filepath.IsAbs(file) || strings.HasPrefix(file, filepath.Clean(env.Brain)+string(filepath.Separator)) {
		return "", "", nil
	}
	file = repos.InMain(file)
	project, dir := env.Repos.Containing(file)
	if project == "" {
		return "", "", nil
	}
	rel, err := filepath.Rel(dir, file)
	if err != nil {
		return "", "", nil
	}
	rel, repo := filepath.ToSlash(rel), env.repoName(dir)
	supersededBy := map[string][]string{}
	notes, _ := filepath.Glob(filepath.Join(env.Brain, "projects", project, "*.md"))
	for _, p := range notes {
		if filepath.Base(p) == "MEMORY.md" {
			continue
		}
		data, err := os.ReadFile(p)
		if err != nil {
			continue
		}
		best := note.Reach(data, rel, repo, dir, env.Home)
		n, err := note.Parse(data)
		if err == nil {
			for _, old := range n.Supersedes {
				supersededBy[old] = append(supersededBy[old], n.Name)
			}
		}
		if best == 0 {
			continue
		}
		h := Hit{Path: p, Name: strings.TrimSuffix(filepath.Base(p), ".md"), score: best}
		if err == nil {
			h.Name, h.Description, h.Pitfall, h.note = n.Name, n.Description, n.Kind == note.Pitfall, n
		}
		hits = append(hits, h)
	}
	for i, h := range hits {
		hits[i].SupersededBy = append(slices.Clone(supersededBy[h.Name]), supersededBy[strings.TrimSuffix(filepath.Base(h.Path), ".md")]...)
		slices.Sort(hits[i].SupersededBy)
		hits[i].SupersededBy = slices.Compact(hits[i].SupersededBy)
	}
	slices.SortFunc(hits, func(a, b Hit) int {
		if old := len(a.SupersededBy) > 0; old != (len(b.SupersededBy) > 0) {
			if old {
				return 1
			}
			return -1
		}
		if a.Pitfall != b.Pitfall {
			if a.Pitfall {
				return -1
			}
			return 1
		}
		return cmp.Or(cmp.Compare(b.score, a.score), strings.Compare(a.Name, b.Name))
	})
	return project, rel, hits
}

// marker marks the notes of a project whose sources changed in git since they were last confirmed, with what it
// learned of the project's repositories kept in the brain from one hook to the next.
type marker struct {
	brain string
	cache *check.Cache
	dirs  map[string]string
	names map[string]bool
}

// changedState is the file in the brain's state folder where the hooks keep when each cited file last changed.
const changedState = "changed.json"

// newMarker marks the notes of project, the files of whose repositories are read where they are, or, for the
// repository of the path here, in the checkout here is in, such as a worktree of it.
func newMarker(env Env, project, here string) *marker {
	m := &marker{brain: env.Brain, dirs: map[string]string{}}
	top := ""
	if here != "" {
		dir := here
		if info, err := os.Stat(here); err != nil || !info.IsDir() {
			dir = filepath.Dir(here)
		}
		top, _ = toplevel(dir)
	}
	for _, d := range env.Repos[project] {
		where := d
		if top != "" && repos.InMain(top) == d {
			where = top
		}
		m.dirs[env.repoName(d)] = where
	}
	path := ""
	if brainfs.IgnoreState(env.Brain, changedState) == nil {
		path = filepath.Join(env.Brain, product.StateDir, changedState)
	}
	m.cache = check.OpenCache(path)
	return m
}

// doubts are what makes the note at path, n parsed, to review: the notes it links to that do not exist, and the
// sources that changed in git since it was last confirmed.
func (m *marker) doubts(path string, n *note.Note) []string {
	if n == nil {
		return nil
	}
	var out []string
	for _, l := range check.Links(n) {
		if !m.exists(l) {
			out = append(out, "it contradicts its sources: [["+l+"]] "+check.BrokenLink)
		}
	}
	if len(m.dirs) > 0 {
		var written time.Time
		if info, err := os.Stat(path); err == nil {
			written = info.ModTime()
		}
		if mark := check.Mark(m.cache.Changes(n.Sources, m.dirs, "", check.Since(n, written))); mark != "" {
			out = append(out, mark)
		}
	}
	return out
}

// exists says whether the brain has a note of that name or file name, archived or not.
func (m *marker) exists(name string) bool {
	if m.names == nil {
		m.names = map[string]bool{}
		for _, pattern := range []string{"me/*.md", "me/*/*.md", "projects/*/*.md", "projects/*/*/*.md"} {
			paths, _ := filepath.Glob(filepath.Join(m.brain, pattern))
			for _, p := range paths {
				m.names[strings.TrimSuffix(filepath.Base(p), ".md")] = true
				if n, err := note.Load(p); err == nil {
					m.names[n.Name] = true
				}
			}
		}
	}
	return m.names[name]
}

func (m *marker) save() { _ = m.cache.Save() }

// fileNotes lists the notes that cite a file or its folder and that the session has not seen yet, and remembers them as seen.
func fileNotes(file, session string, env Env) string {
	project, rel, hits := Citing(file, env)
	shown := seen(env.Brain, session)
	hits = slices.DeleteFunc(hits, func(h Hit) bool { return shown[h.Path] })
	if len(hits) == 0 {
		return ""
	}
	if len(hits) > maxFileNotes {
		hits = hits[:maxFileNotes]
	}
	m := newMarker(env, project, file)
	defer m.save()
	var b strings.Builder
	fmt.Fprintf(&b, "%s: notes of the brain's project %q cite %s or its folder, or apply to it. Read the ones that bear on what you are about to do:\n", product.Name, project, rel)
	var paths []string
	doubts := false
	for _, h := range hits {
		b.WriteString(Line(h, env))
		for i, d := range m.doubts(h.Path, h.note) {
			if i == maxNoteFindings {
				fmt.Fprintf(&b, "  - and more (`%s note show %s`)\n", product.Name, h.Name)
				break
			}
			fmt.Fprintf(&b, "  - %s\n", d)
			doubts = true
		}
		paths = append(paths, h.Path)
	}
	if slices.ContainsFunc(hits, func(h Hit) bool { return len(h.SupersededBy) > 0 }) {
		b.WriteString("A note superseded by another stays for its history: rely on the one that supersedes it.\n")
	}
	if doubts {
		fmt.Fprintf(&b, "Check a note marked so against its sources before relying on it, and fix it with the %s skill once you have finished what the user asked.\n", skill(env.Agent))
	}
	remember(env.Brain, session, paths)
	return b.String()
}

// Line is how a note on a file is listed: its name, where it is, whether it is a pitfall, and its description.
func Line(h Hit, env Env) string {
	rel, _ := filepath.Rel(env.Brain, h.Path)
	line := fmt.Sprintf("- %s (%s)", h.Name, link.MemoryDir(env.Brain, env.Home, filepath.ToSlash(rel)))
	if h.Pitfall {
		line += ", a pitfall"
	}
	if len(h.SupersededBy) > 0 {
		line += ", superseded by " + strings.Join(h.SupersededBy, ", ")
	}
	if h.Description != "" && h.Description != h.Name {
		line += ": " + h.Description
	}
	return line + "\n"
}

func shownPath(brain, session string) string {
	return filepath.Join(brain, product.StateDir, "shown", session)
}

// seen returns the notes already shown in a session, so each one comes up once.
func seen(brain, session string) map[string]bool {
	out := map[string]bool{}
	if !sessionRE.MatchString(session) {
		return out
	}
	f, err := os.Open(shownPath(brain, session))
	if err != nil {
		return out
	}
	defer f.Close()
	for s := bufio.NewScanner(f); s.Scan(); {
		out[s.Text()] = true
	}
	return out
}

func remember(brain, session string, paths []string) {
	if !sessionRE.MatchString(session) {
		return
	}
	dir := filepath.Dir(shownPath(brain, session))
	if err := os.MkdirAll(dir, 0o755); err != nil || brainfs.IgnoreState(brain, "shown/") != nil {
		return
	}
	if entries, err := os.ReadDir(dir); err == nil {
		for _, e := range entries {
			if info, err := e.Info(); err == nil && time.Since(info.ModTime()) > 48*time.Hour {
				os.Remove(filepath.Join(dir, e.Name()))
			}
		}
	}
	f, err := os.OpenFile(shownPath(brain, session), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return
	}
	defer f.Close()
	for _, p := range paths {
		fmt.Fprintln(f, p)
	}
}

// forget drops what a session was shown, when it ends.
func forget(brain, session string) {
	if sessionRE.MatchString(session) {
		os.Remove(shownPath(brain, session))
		os.Remove(statePath(brain, promptedDir, session))
	}
}
