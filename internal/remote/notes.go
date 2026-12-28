package remote

import (
	"errors"
	"fmt"
	"maps"
	"path"
	"slices"
	"strings"
	"time"

	"github.com/17tayyy/wong/memory/brain"
	"github.com/17tayyy/wong/memory/check"
	"github.com/17tayyy/wong/memory/graph"
	"github.com/17tayyy/wong/memory/note"
	"github.com/17tayyy/wong/memory/product"
	"github.com/17tayyy/wong/memory/secrets"
	"github.com/17tayyy/wong/memory/shelfindex"
)

// Reasons a note operation is refused; NoteError carries one with a message to show as it is.
var (
	ErrNoNote  = errors.New("no such note")
	ErrInvalid = errors.New("invalid note")
	ErrTaken   = errors.New("path taken")
	ErrChanged = errors.New("changed meanwhile")
	ErrSimilar = errors.New("similar note exists")
	ErrSecret  = errors.New("holds a secret")
	ErrUnfit   = errors.New("holds hidden characters or orders to the agent")
)

const keepSecretsOut = "Take it out: secrets do not belong in the brain, which the server and every machine keep."

// NoteError is a note operation refused for a reason the user or agent can act on.
type NoteError struct {
	Kind error
	Msg  string
}

func (e *NoteError) Error() string { return e.Msg }
func (e *NoteError) Unwrap() error { return e.Kind }

func refuse(kind error, format string, args ...any) error {
	return &NoteError{kind, fmt.Sprintf(format, args...)}
}

// Brain is the brain as the server holds it at one moment, to find notes and change them.
type Brain struct {
	Files map[string]Change
	names map[string]string
	graph *graph.Graph
}

// Checks are what a write must pass besides a frontmatter that parses: agents get them, people in the dashboard do not.
type Checks struct {
	Tags, Links, Duplicates, Secrets bool
}

// Agent is every check, for writes made by agents.
var Agent = Checks{Tags: true, Links: true, Duplicates: true, Secrets: true}

// Graph sees the brain's notes as a graph of links and tags.
func (b *Brain) Graph() *graph.Graph {
	if b.graph == nil {
		var notes, archived []graph.Note
		for p, f := range b.Files {
			_, isNote := NoteProject(p)
			_, isArchived := ArchivedProject(p)
			if !isNote && !isArchived {
				continue
			}
			if n, err := note.Parse(f.Content); err == nil {
				if isArchived {
					archived = append(archived, graph.Note{Path: p, Note: n})
				} else {
					notes = append(notes, graph.Note{Path: p, Note: n})
				}
			}
		}
		b.graph = graph.New(notes).WithArchive(archived)
	}
	return b.graph
}

// guard applies the checks to a note about to be written over before, which is nil for a new note.
func (b *Brain) guard(checks Checks, n *note.Note, target string, before *note.Note) error {
	g := b.Graph()
	if before == nil || n.Pending != before.Pending {
		if err := note.CheckPending(n.Pending); err != nil {
			return refuse(ErrInvalid, "%v.", err)
		}
	}
	if before == nil || n.Visibility != before.Visibility {
		if err := note.CheckVisibility(n.Visibility); err != nil {
			return refuse(ErrInvalid, "%v.", err)
		}
		if n.Visibility == note.Local {
			return refuse(ErrInvalid, "visibility: local keeps a note on the machine that saves it, and this one is saved on the server, "+
				"where every machine gets it. Leave visibility out here; a note that must stay on one machine is written on that machine.")
		}
	}
	if checks.Tags {
		var fresh, kept []string
		for _, t := range n.Tags {
			if before != nil && slices.Contains(before.Tags, t) {
				kept = append(kept, t)
				continue
			}
			norm, err := note.NormalizeTag(t)
			if err != nil {
				return refuse(ErrInvalid, "%v.", err)
			}
			if norm != t && before != nil {
				return refuse(ErrInvalid, "Write the tag %q as %q.", t, norm)
			}
			if !slices.Contains(kept, norm) {
				kept = append(kept, norm)
				fresh = append(fresh, norm)
			}
		}
		if _, err := g.CheckTags(fresh); err != nil {
			return refuse(ErrInvalid, "%v. Tags in use: %s.", err, strings.Join(g.TagList(30), ", "))
		}
		n.Tags = kept
	}
	if checks.Links {
		old := ""
		if before != nil {
			old = before.Description + "\n" + before.Body
		}
		added := *n
		if before != nil {
			added.Supersedes = slices.DeleteFunc(slices.Clone(n.Supersedes), func(s string) bool { return slices.Contains(before.Supersedes, s) })
		}
		if missing := append(g.Missing(n.Description+"\n"+n.Body, old), g.UnknownSupersedes(&added)...); len(missing) > 0 {
			return refuse(ErrInvalid, "%s. Link only to notes that exist, by their name or file name; write the missing note first if it is needed.", strings.Join(missing, "; "))
		}
	}
	if checks.Duplicates {
		var same []string
		for _, o := range g.Similar(graph.Note{Path: target, Note: n}) {
			same = append(same, fmt.Sprintf("%s (%q: %s)", o.Path, o.Name, o.Description))
		}
		if len(same) > 0 {
			return refuse(ErrSimilar, "This looks like the same subject as %s. Update that note instead, or set distinct if this one is a different subject.", strings.Join(same, "; "))
		}
	}
	return nil
}

// Brain reads the current files of the brain.
func (s *Store) Brain() (*Brain, error) {
	files, err := s.Files()
	if err != nil {
		return nil, err
	}
	b := &Brain{Files: map[string]Change{}, names: map[string]string{}}
	var archived []Change
	for _, f := range files {
		b.Files[f.Path] = f
		if _, ok := ArchivedProject(f.Path); ok {
			archived = append(archived, f)
			continue
		}
		if _, ok := NoteProject(f.Path); !ok {
			continue
		}
		if n, err := note.Parse(f.Content); err == nil {
			b.names[n.Name] = f.Path
		}
		b.names[strings.TrimSuffix(path.Base(f.Path), ".md")] = f.Path
	}
	for _, f := range archived {
		names := []string{strings.TrimSuffix(path.Base(f.Path), ".md")}
		if n, err := note.Parse(f.Content); err == nil {
			names = append(names, n.Name)
		}
		for _, name := range names {
			if _, taken := b.names[name]; !taken {
				b.names[name] = f.Path
			}
		}
	}
	return b, nil
}

// Resolve finds a note by its path, its name or its file name.
func (b *Brain) Resolve(ref string) (string, bool) {
	ref = strings.TrimSpace(ref)
	for _, p := range []string{ref, ref + ".md"} {
		_, isNote := NoteProject(p)
		if _, isArchived := ArchivedProject(p); isNote || isArchived {
			if _, ok := b.Files[p]; ok {
				return p, true
			}
		}
	}
	p, ok := b.names[ref]
	return p, ok
}

// Note returns a note's file and parsed form, refusing a missing note or one whose frontmatter does not parse.
func (b *Brain) Note(ref string) (Change, *note.Note, error) {
	p, ok := b.Resolve(ref)
	if !ok {
		return Change{}, nil, refuse(ErrNoNote, "There is no note %q in the brain.", ref)
	}
	f := b.Files[p]
	n, err := note.Parse(f.Content)
	if err != nil {
		return f, nil, refuse(ErrInvalid, "The frontmatter of %s does not parse (%v). Fix it first.", p, err)
	}
	return f, n, nil
}

func upload(path, base string, data []byte) Upload {
	up := Upload{Path: path, Base: base, Modified: time.Now().UTC().Format(time.RFC3339Nano)}
	if data != nil {
		up.Sha, up.Content = Sha(data), data
	}
	return up
}

// index returns the change to a folder's MEMORY.md once ups are applied, or false when there is none: one written from
// its notes is written again from them, as a machine does when it writes a note, and any other takes edit.
func (b *Brain) index(folder string, ups []Upload, edit func(string) string) (Upload, bool) {
	cur := b.Files[folder+"/MEMORY.md"]
	text := string(cur.Content)
	if fromNotes(text) && (path.Base(folder) != brain.ArchiveDir || path.Base(path.Dir(folder)) == "projects") {
		text = shelfindex.Build(text, b.shelfEntries(folder, ups), 0)
	} else {
		text = edit(text)
	}
	if text == string(cur.Content) {
		return Upload{}, false
	}
	return upload(folder+"/MEMORY.md", cur.Sha, []byte(text)), true
}

// fromNotes says whether an index was written from its shelf's notes, below the line that says so.
func fromNotes(index string) bool {
	return strings.Contains(index, "<!-- "+product.Name+" writes the rest of this file from the notes, up to ")
}

// shelfEntries are the notes right in folder once ups are applied, but those that hold what looks like a secret.
func (b *Brain) shelfEntries(folder string, ups []Upload) []shelfindex.Entry {
	files := map[string][]byte{}
	for p, f := range b.Files {
		files[p] = f.Content
	}
	for _, up := range ups {
		if up.Content == nil {
			delete(files, up.Path)
		} else {
			files[up.Path] = up.Content
		}
	}
	var entries []shelfindex.Entry
	for _, p := range slices.Sorted(maps.Keys(files)) {
		if path.Dir(p) != folder || path.Ext(p) != ".md" || path.Base(p) == "MEMORY.md" || len(secrets.Scan(files[p])) > 0 {
			continue
		}
		if n, err := note.Parse(files[p]); err == nil {
			entries = append(entries, shelfindex.Entry{File: path.Base(p), Note: n})
		}
	}
	return entries
}

// commit stores the uploads as one operation, or as a plain change when op is empty.
func (s *Store) commit(machine, op string, ups []Upload) error {
	conflicts, err := s.ApplyOp(machine, op, ups)
	if err != nil {
		return err
	}
	if len(conflicts) > 0 {
		return refuse(ErrChanged, "%s changed since it was read, so nothing was saved. Read it again and redo the change.", conflicts[0].Path)
	}
	return nil
}

// secretsIn refuses a new note with what looks like a secret in its fields, saying where without repeating it.
func secretsIn(n *note.Note) error {
	var where []string
	for _, f := range []struct{ field, text string }{
		{"name", n.Name}, {"description", n.Description}, {"tags", strings.Join(n.Tags, "\n")}, {"sources", strings.Join(n.Sources, "\n")},
	} {
		for _, s := range secrets.Scan([]byte(f.text)) {
			where = append(where, fmt.Sprintf("its %s (%s)", f.field, s.Kind))
		}
	}
	for _, s := range secrets.Scan([]byte(strings.TrimLeft(n.Body, "\n"))) {
		where = append(where, fmt.Sprintf("line %d of its body (%s)", s.Line, s.Kind))
	}
	if len(where) == 0 {
		return nil
	}
	return refuse(ErrSecret, "The note did not save: it holds what looks like a secret, in %s. %s", strings.Join(where, ", "), keepSecretsOut)
}

// shelf returns the folder and scope of me or a project id.
func shelf(target string) (string, string, error) {
	folder, scope, err := brain.Folder(target)
	if err != nil {
		return "", "", refuse(ErrInvalid, "%q is not a shelf: use me or a project id.", target)
	}
	return strings.ReplaceAll(folder, "\\", "/"), scope, nil
}

// CreateNote writes a new note on a shelf, me or a project id, and adds it to that shelf's MEMORY.md.
func (s *Store) CreateNote(machine, to string, n *note.Note, checks Checks) (string, string, error) {
	folder, scope, err := shelf(to)
	if err != nil {
		return "", "", err
	}
	n.Scope = scope
	stem, err := brain.Stem(n.Name)
	if err != nil {
		return "", "", refuse(ErrInvalid, "The name needs at least one letter or digit to make a file name from.")
	}
	n.Alias(stem)
	if bad := slices.IndexFunc(n.Sources, func(s string) bool { return !check.ValidSource(s) }); bad >= 0 {
		return "", "", refuse(ErrInvalid, "Source %q not understood: use linear:<ID>, file:<repo>/<path>, commit:<repo>@<sha>, note:<name> or a URL.", n.Sources[bad])
	}
	if checks.Secrets {
		if err := secretsIn(n); err != nil {
			return "", "", err
		}
	}
	if err := unfit(s.rules.RefuseNote(n)); err != nil {
		return "", "", err
	}
	data, err := n.Marshal()
	if err != nil {
		return "", "", err
	}
	if _, err := note.Parse(data); err != nil {
		return "", "", refuse(ErrInvalid, "The note is not valid: %v.", err)
	}
	b, err := s.Brain()
	if err != nil {
		return "", "", err
	}
	target := folder + "/" + stem + ".md"
	if _, taken := b.Files[target]; taken {
		return "", "", refuse(ErrTaken, "There is already a note at %s: give this one another name, or edit that one.", target)
	}
	if err := b.guard(checks, n, target, nil); err != nil {
		return "", "", err
	}
	if data, err = n.Marshal(); err != nil {
		return "", "", err
	}
	ups := []Upload{upload(target, "", data)}
	if up, ok := b.index(folder, ups, func(s string) string { return brain.WithIndexEntry(s, stem+".md", n) }); ok {
		ups = append(ups, up)
	}
	op := NewOp("create")
	return target, op, s.commit(machine, op, ups)
}

// EditNote replaces a note's file with data, unless it changed since base or the new file does not parse.
func (s *Store) EditNote(machine, ref, base string, data []byte, checks Checks) (string, error) {
	b, err := s.Brain()
	if err != nil {
		return "", err
	}
	p, ok := b.Resolve(ref)
	if !ok {
		return "", refuse(ErrNoNote, "There is no note %q in the brain.", ref)
	}
	n, err := note.Parse(data)
	if err != nil {
		return "", refuse(ErrInvalid, "The note did not save: %v. Fix the frontmatter and save again.", err)
	}
	if found := secrets.Scan(data); checks.Secrets && len(found) > 0 {
		return "", refuse(ErrSecret, "%s did not save: it would hold what looks like a secret, at %s of the file. %s", p, secrets.List(found), keepSecretsOut)
	}
	if err := unfit(s.rules.Refuse(data)); err != nil {
		return "", err
	}
	before, err := note.Parse(b.Files[p].Content)
	if err != nil {
		before = &note.Note{Body: string(b.Files[p].Content)}
	}
	if err := b.guard(checks, n, p, before); err != nil {
		return "", err
	}
	return Sha(data), s.commit(machine, "", []Upload{upload(p, base, data)})
}

// SetDescription changes a note's description, and its line in MEMORY.md when it has one.
func (s *Store) SetDescription(machine, ref, base, description string) (string, error) {
	description = strings.Join(strings.Fields(description), " ")
	if description == "" {
		return "", refuse(ErrInvalid, "A note needs a one-line description.")
	}
	b, err := s.Brain()
	if err != nil {
		return "", err
	}
	f, n, err := b.Note(ref)
	if err != nil {
		return "", err
	}
	n.Description = description
	if err := unfit(s.rules.RefuseNote(n)); err != nil {
		return "", err
	}
	data, err := n.Marshal()
	if err != nil {
		return "", err
	}
	ups := []Upload{upload(f.Path, base, data)}
	file := path.Base(f.Path)
	if up, ok := b.index(path.Dir(f.Path), ups, func(s string) string {
		if !strings.Contains(s, "("+file+")") {
			return s
		}
		return brain.WithIndexLine(s, file, file, n)
	}); ok {
		ups = append(ups, up)
	}
	return Sha(data), s.commit(machine, NewOp("edit"), ups)
}

// RenameNote gives a note a new name and file name, rewriting its MEMORY.md line and the links to it in other notes.
func (s *Store) RenameNote(machine, ref, name string) (string, string, error) {
	name = strings.Join(strings.Fields(name), " ")
	if name == "" || strings.ContainsAny(name, "[]|#") {
		return "", "", refuse(ErrInvalid, "A note needs a name, without [ ] | or #, which links use.")
	}
	b, err := s.Brain()
	if err != nil {
		return "", "", err
	}
	f, n, err := b.Note(ref)
	if err != nil {
		return "", "", err
	}
	if name == n.Name {
		return f.Path, "", nil
	}
	stem, err := brain.Stem(name)
	if err != nil {
		return "", "", refuse(ErrInvalid, "The name needs at least one letter or digit to make a file name from.")
	}
	folder, file := path.Dir(f.Path), path.Base(f.Path)
	target := folder + "/" + stem + ".md"
	if _, taken := b.Files[target]; taken && target != f.Path {
		return "", "", refuse(ErrTaken, "There is already a note at %s. Pick another name.", target)
	}
	oldName, oldStem := n.Name, strings.TrimSuffix(file, ".md")
	rename := func(m string) string {
		at := note.WikiLinkRE.FindStringSubmatchIndex(m)
		linked := strings.TrimSpace(m[at[2]:at[3]])
		if p, ok := b.Resolve(linked); !ok || p != f.Path {
			return m
		}
		to := name
		if linked == oldStem && linked != oldName {
			to = stem
		}
		return m[:at[2]] + to + m[at[3]:]
	}
	relink := func(text string) string {
		return note.OutsideCode(text, func(text string) string { return note.WikiLinkRE.ReplaceAllStringFunc(text, rename) })
	}
	n.Name, n.Description, n.Body = name, relink(n.Description), relink(n.Body)
	n.Alias(stem)
	if err := unfit(s.rules.RefuseNote(n)); err != nil {
		return "", "", err
	}
	data, err := n.Marshal()
	if err != nil {
		return "", "", err
	}
	ups := []Upload{upload(target, "", data)}
	if target == f.Path {
		ups[0].Base = f.Sha
	} else {
		ups = append(ups, upload(f.Path, f.Sha, nil))
	}
	if up, ok := b.index(folder, ups, func(s string) string { return brain.WithIndexLine(s, file, stem+".md", n) }); ok {
		ups = append(ups, up)
	}
	for _, p := range slices.Sorted(maps.Keys(b.Files)) {
		o := b.Files[p]
		if _, isNote := NoteProject(p); !isNote || p == f.Path {
			continue
		}
		if text := relink(string(o.Content)); text != string(o.Content) {
			ups = append(ups, upload(p, o.Sha, []byte(text)))
		}
	}
	op := NewOp("rename")
	return target, op, s.commit(machine, op, ups)
}

// MoveNote puts a note on another shelf, with that shelf's scope, and moves its MEMORY.md line along.
func (s *Store) MoveNote(machine, ref, to string) (string, string, error) {
	folder, scope, err := shelf(to)
	if err != nil {
		return "", "", err
	}
	b, err := s.Brain()
	if err != nil {
		return "", "", err
	}
	f, n, err := b.Note(ref)
	if err != nil {
		return "", "", err
	}
	from, file := path.Dir(f.Path), path.Base(f.Path)
	target := folder + "/" + file
	if folder == from {
		return "", "", refuse(ErrInvalid, "%s is already on that shelf.", f.Path)
	}
	if _, taken := b.Files[target]; taken {
		return "", "", refuse(ErrTaken, "There is already a note at %s. Rename one of them first.", target)
	}
	n.Scope = scope
	data, err := n.Marshal()
	if err != nil {
		return "", "", err
	}
	ups := []Upload{upload(target, "", data), upload(f.Path, f.Sha, nil)}
	if err := s.allFit([]Upload{{Path: f.Path, Sha: f.Sha, Content: f.Content}}); err != nil {
		return "", "", err
	}
	if up, ok := b.index(from, ups, func(s string) string { return brain.WithoutIndexEntry(s, file) }); ok {
		ups = append(ups, up)
	}
	if up, ok := b.index(folder, ups, func(s string) string { return brain.WithIndexEntry(s, file, n) }); ok {
		ups = append(ups, up)
	}
	op := NewOp("move")
	return target, op, s.commit(machine, op, ups)
}

// ArchiveNote moves a note into its shelf's archive, or with back out of it, moving its MEMORY.md line along.
func (s *Store) ArchiveNote(machine, ref string, back bool) (string, string, error) {
	b, err := s.Brain()
	if err != nil {
		return "", "", err
	}
	f, n, err := b.Note(ref)
	if err != nil {
		return "", "", err
	}
	from, file := path.Dir(f.Path), path.Base(f.Path)
	_, archived := ArchivedProject(f.Path)
	to, kind := from+"/"+brain.ArchiveDir, "archive"
	switch {
	case back && !archived:
		return "", "", refuse(ErrInvalid, "%s is not archived.", f.Path)
	case back:
		to, kind = path.Dir(from), "unarchive"
	case archived:
		return "", "", refuse(ErrInvalid, "%s is already archived.", f.Path)
	}
	target := to + "/" + file
	if _, taken := b.Files[target]; taken {
		return "", "", refuse(ErrTaken, "There is already a note at %s. Rename one of them first.", target)
	}
	ups := []Upload{{Path: target, Sha: f.Sha, Content: f.Content, Modified: f.Modified}, upload(f.Path, f.Sha, nil)}
	if err := s.allFit([]Upload{{Path: f.Path, Sha: f.Sha, Content: f.Content}}); err != nil {
		return "", "", err
	}
	if up, ok := b.index(from, ups, func(s string) string { return brain.WithoutIndexEntry(s, file) }); ok {
		ups = append(ups, up)
	}
	if up, ok := b.index(to, ups, func(s string) string { return brain.WithIndexEntry(s, file, n) }); ok {
		ups = append(ups, up)
	}
	op := NewOp(kind)
	return target, op, s.commit(machine, op, ups)
}

// DeleteNote removes a note and its MEMORY.md line; both stay in the history.
func (s *Store) DeleteNote(machine, ref string) (string, error) {
	b, err := s.Brain()
	if err != nil {
		return "", err
	}
	p, ok := b.Resolve(ref)
	if !ok {
		return "", refuse(ErrNoNote, "There is no note %q in the brain.", ref)
	}
	f := b.Files[p]
	ups := []Upload{upload(p, f.Sha, nil)}
	file := path.Base(p)
	if up, ok := b.index(path.Dir(p), ups, func(s string) string { return brain.WithoutIndexEntry(s, file) }); ok {
		ups = append(ups, up)
	}
	op := NewOp("delete")
	return op, s.commit(machine, op, ups)
}

// VerifyNote adds sources to a note and marks it verified today, unless webhooks left open tasks on it.
func (s *Store) VerifyNote(machine, ref string, sources []string) (string, error) {
	b, err := s.Brain()
	if err != nil {
		return "", err
	}
	f, n, err := b.Note(ref)
	if err != nil {
		return "", err
	}
	if bad := slices.IndexFunc(sources, func(s string) bool { return !check.ValidSource(s) }); bad >= 0 {
		return "", refuse(ErrInvalid, "Source %q not understood: use linear:<ID>, file:<repo>/<path>, commit:<repo>@<sha>, note:<name> or a URL.", sources[bad])
	}
	if found := secrets.Scan([]byte(strings.Join(sources, "\n"))); len(found) > 0 {
		return "", refuse(ErrSecret, "Source %d holds what looks like a secret (%s), so %s was not verified. Cite it without the secret.", found[0].Line, found[0].Kind, f.Path)
	}
	project, _ := NoteProject(f.Path)
	tasks, err := s.Tasks(project)
	if err != nil {
		return "", err
	}
	var open []string
	for _, t := range tasks {
		if t.Note == f.Path {
			open = append(open, t.Ref+": "+t.Message)
		}
	}
	if len(open) > 0 {
		return "", refuse(ErrInvalid, "%s still has open tasks, so it was not verified: %s. Fix them first.", f.Path, strings.Join(open, "; "))
	}
	for _, src := range sources {
		if !slices.Contains(n.Sources, src) {
			n.Sources = append(n.Sources, src)
		}
	}
	if err := unfit(s.rules.RefuseNote(n)); err != nil {
		return "", err
	}
	n.Verified, _ = time.Parse(time.DateOnly, time.Now().Format(time.DateOnly))
	data, err := n.Marshal()
	if err != nil {
		return "", err
	}
	return Sha(data), s.commit(machine, "", []Upload{upload(f.Path, f.Sha, data)})
}
