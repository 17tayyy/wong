// Package librarian goes over the notes of the brain on this machine with the user's own Claude: it fills the keys the
// search reads and draws the map of each shelf by itself, and proposes, for the user to decide, the notes to merge, to
// fix and to archive. What it went over syncs with the notes, for the librarians of the user's other machines; the
// proposals and what it takes to undo a pass stay in the brain's own state folder, which never does.
package librarian

import (
	"bytes"
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"
	"unicode"

	_ "github.com/17tayyy/wong/internal/identity"
	"github.com/17tayyy/wong/internal/remote"
	"github.com/17tayyy/wong/memory/brain"
	"github.com/17tayyy/wong/memory/check"
	"github.com/17tayyy/wong/memory/note"
	"github.com/17tayyy/wong/memory/search"
	"github.com/17tayyy/wong/memory/secrets"
	"github.com/17tayyy/wong/memory/shelfindex"
)

// DefaultMax is how many notes a pass looks at.
const DefaultMax = 20

const (
	batchNotes = 10
	// keysBody is how many characters of a note's body the keys are drawn from.
	keysBody = 4000
	maxKeys  = 12
	maxKey   = 60
	// wholeBody is the longest body a proposal rewrites.
	wholeBody = 20000
	// maxPairs is how many notes that look like it a note is compared with.
	maxPairs    = 2
	mapNotes    = 5
	mapsPerPass = 5
	mapBytes    = 1500
	// splits is how many times a pass asks again for the keys of notes: by halves when they got no answer of use together,
	// and for those an answer left out. It is more than it takes to come to one note of a batch, so that every pass gets
	// past one at least.
	splits      = 6
	idleDays    = 120
	archiveMost = 10
)

// Librarian goes over the brain in a folder.
type Librarian struct {
	Brain string
	Ask   Ask
	Rules note.Rules
	// Check is what wong check finds in the brain; without it, no note is proposed to fix.
	Check func(ctx context.Context) ([]check.Finding, error)
	// Max is how many new or changed notes a pass looks at, DefaultMax when 0.
	Max int
	// Say hears what the pass is about to do.
	Say func(string)
}

// Result is what a pass did.
type Result struct {
	// Looked counts the notes it looked at, and Left those it leaves for the next pass, with the maps left to draw.
	Looked, Left, MapsLeft int
	// Keys are the notes whose keys it filled, and Maps the shelves whose map it drew.
	Keys, Maps []string
	Proposed   []Proposal
	// Skipped is what Claude gave no answer of use for, which is left until it changes.
	Skipped []Skip
	// Waiting counts every proposal that waits for the user.
	Waiting int
}

// Skip is a note, two to compare or a map, and why it was left.
type Skip struct{ What, Why string }

// item is a note of a shelf as the pass reads it.
type item struct {
	path string
	data []byte
	note *note.Note
	when time.Time
}

func (it item) folder() string { return path.Dir(it.path) }

func (l *Librarian) file(rel string) string { return filepath.Join(l.Brain, filepath.FromSlash(rel)) }

func (l *Librarian) say(format string, args ...any) {
	if l.Say != nil {
		l.Say(fmt.Sprintf(format, args...))
	}
}

func hash(parts ...string) string {
	sum := sha256.Sum256([]byte(strings.Join(parts, "\x00")))
	return hex.EncodeToString(sum[:12])
}

// says is a hash of what a note says, which its keys, sources and dates are not part of.
func says(n *note.Note) string {
	return hash(n.Name, n.Description, string(n.Kind), strings.Join(n.Tags, ","), strings.TrimSpace(n.Body))
}

func oneLine(s string, most int) string {
	s = strings.Join(strings.Fields(strings.Map(func(r rune) rune {
		if unicode.IsControl(r) && r != '\n' && r != '\t' || unicode.Is(unicode.Cf, r) {
			return -1
		}
		return r
	}, s)), " ")
	if r := []rune(s); len(r) > most {
		return string(r[:most-1]) + "…"
	}
	return s
}

// load reads a note, and is false for one the librarian leaves alone: one kept on this machine, one that does not parse,
// and one that holds what looks like a secret, characters nobody sees or orders to the agent.
func (l *Librarian) load(rel string) (item, bool) {
	data, err := os.ReadFile(l.file(rel))
	if err != nil {
		return item{}, false
	}
	info, err := os.Stat(l.file(rel))
	if err != nil {
		return item{}, false
	}
	kept, err := note.KeptLocal(data)
	if err != nil || kept {
		return item{}, false
	}
	n, err := note.Parse(data)
	if err != nil || len(secrets.Scan(data)) > 0 || l.Rules.Refuse(data) != "" {
		return item{}, false
	}
	return item{path: rel, data: data, note: n, when: info.ModTime()}, true
}

// shelves are the notes of each shelf the librarian works on, and every note's path, those it leaves alone included.
func (l *Librarian) shelves() (folders []string, byFolder map[string][]item, all map[string]bool, err error) {
	dirs, err := brain.Folders(l.Brain)
	if err != nil {
		return nil, nil, nil, err
	}
	byFolder, all = map[string][]item{}, map[string]bool{}
	for _, dir := range dirs {
		folder := filepath.ToSlash(dir)
		folders = append(folders, folder)
		files, err := os.ReadDir(l.file(folder))
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, nil, nil, err
		}
		for _, f := range files {
			if f.IsDir() || !strings.HasSuffix(f.Name(), ".md") || f.Name() == "MEMORY.md" {
				continue
			}
			rel := folder + "/" + f.Name()
			all[rel] = true
			if it, ok := l.load(rel); ok {
				byFolder[folder] = append(byFolder[folder], it)
			}
		}
	}
	return folders, byFolder, all, nil
}

// pass is the state of a pass under way.
type pass struct {
	*Librarian
	st  *state
	res Result
	// changed says whether the pass changed something yet: its first change takes the place of the last pass's.
	changed bool
	// compared are the pairs of notes the pass asked about.
	compared map[string]bool
	// split and drawn count the times keys were asked for again and the maps asked for.
	split, drawn int
	// waits are the notes left for the next pass, with no answer of use to them and no more times to ask for each alone.
	waits map[string]bool
	// conflicts are the files changed both here and on the server, which the pass leaves alone until the user says
	// which version stays: what it did to this one could be lost, and would tell the other machines of a note they lack.
	conflicts map[string]string
}

func (p *pass) inConflict(rel string) bool {
	_, ok := p.conflicts[rel]
	return ok
}

// skip leaves what Claude gave no answer of use for, and returns any other error.
func (p *pass) skip(what string, err error) error {
	if !errors.Is(err, ErrAnswer) {
		return err
	}
	p.res.Skipped = append(p.res.Skipped, Skip{what, err.Error()})
	return nil
}

// Pass looks at the notes that are new or changed since the last one, up to Max. It asks nothing of Claude when there
// are none. A pass that fails keeps what it had done.
func (l *Librarian) Pass(ctx context.Context) (Result, error) {
	unlock, err := lock(l.Brain)
	if err != nil {
		return Result{}, err
	}
	defer unlock()
	st, err := loadState(l.Brain)
	if err != nil {
		return Result{}, err
	}
	synced, err := remote.LoadState(l.Brain)
	if err != nil {
		return Result{}, err
	}
	st.Tried = time.Now().UTC()
	if err := st.save(l.Brain); err != nil {
		return Result{}, err
	}
	p := &pass{Librarian: l, st: st, compared: map[string]bool{}, waits: map[string]bool{}, conflicts: synced.Conflicts}
	err = p.run(ctx)
	st.Proposals = slices.DeleteFunc(st.Proposals, func(pr Proposal) bool { return !l.holds(pr) })
	p.res.Waiting = len(st.Proposals)
	return p.res, errors.Join(err, st.save(l.Brain))
}

func (p *pass) run(ctx context.Context) error {
	folders, byFolder, all, err := p.shelves()
	if err != nil {
		return err
	}
	for rel := range p.st.Notes {
		data, err := os.ReadFile(p.file(rel))
		if kept, _ := note.KeptLocal(data); !all[rel] || err == nil && kept {
			delete(p.st.Notes, rel)
		}
	}
	findings, whole, err := p.findings(ctx)
	if err != nil {
		return err
	}
	var due []item
	for _, folder := range folders {
		for _, it := range byFolder[folder] {
			if p.inConflict(it.path) {
				continue
			}
			p.st.settle(it)
			if !p.st.read(it) || !p.st.answered(it.path, says(it.note), sumOf(findings[it.path])) {
				due = append(due, it)
			}
		}
	}
	last := func(it item) int {
		if slices.Contains(p.st.Failed, it.path) {
			return 1
		}
		return 0
	}
	slices.SortStableFunc(due, func(a, b item) int { return cmp.Or(last(a)-last(b), b.when.Compare(a.when)) })
	p.st.Failed = nil
	if most := cmp.Or(p.Max, DefaultMax); len(due) > most {
		p.res.Left = len(due) - most
		due = due[:most]
	}
	for batch := range slices.Chunk(due, batchNotes) {
		if err := p.look(ctx, batch, findings, whole); err != nil {
			for _, it := range batch {
				p.st.Failed = append(p.st.Failed, it.path)
			}
			return err
		}
	}
	p.idle(folders, byFolder)
	for _, folder := range folders {
		if err := p.drawMap(ctx, folder, byFolder[folder]); err != nil {
			return err
		}
	}
	return nil
}

// look goes over some notes, and keeps that it did once it is through with them, but for those that wait.
func (p *pass) look(ctx context.Context, batch []item, findings map[string][]check.Finding, whole map[string]bool) error {
	unread := slices.DeleteFunc(slices.Clone(batch), func(it item) bool { return p.st.read(it) })
	if err := p.fillKeys(ctx, unread); err != nil {
		return err
	}
	waits := func(it item) bool { return p.waits[it.path] }
	unread, batch = slices.DeleteFunc(unread, waits), slices.DeleteFunc(slices.Clone(batch), waits)
	for _, it := range batch {
		if found := findings[it.path]; len(found) > 0 {
			if err := p.proposeFix(ctx, it, found, whole[it.path]); err != nil {
				return err
			}
		}
	}
	if err := p.proposeMerges(ctx, unread); err != nil {
		return err
	}
	for _, it := range batch {
		now, ok := p.load(it.path)
		if !ok {
			now = it
		}
		p.st.take(it.path, now.data, func(n *looked) {
			n.Says, n.Findings = says(it.note), sumOf(findings[it.path])
			if says(now.note) == n.Says {
				n.File = hash(string(now.data))
			}
			n.Keys = slices.DeleteFunc(n.Keys, func(k string) bool { return !slices.Contains(now.note.Keys, k) })
		})
		p.res.Looked++
	}
	return p.st.save(p.Brain)
}

// findings are, by note, those of wong check that say it is wrong and that a rewrite can answer, and whether they are
// all it found in the note.
func (p *pass) findings(ctx context.Context) (map[string][]check.Finding, map[string]bool, error) {
	found, whole := map[string][]check.Finding{}, map[string]bool{}
	if p.Check == nil {
		return found, whole, nil
	}
	all, err := p.Check(ctx)
	if err != nil {
		return nil, nil, err
	}
	count := map[string]int{}
	for _, f := range all {
		rel := filepath.ToSlash(f.Note)
		count[rel]++
		if f.Severity == check.Stale && !f.Deploy() && !f.Unfit() && f.Ref != "format" {
			found[rel] = append(found[rel], f)
		}
	}
	for rel := range found {
		whole[rel] = len(found[rel]) == count[rel]
	}
	return found, whole, nil
}

func sumOf(findings []check.Finding) string {
	if len(findings) == 0 {
		return ""
	}
	var parts []string
	for _, f := range findings {
		parts = append(parts, f.Ref, f.Message)
	}
	return hash(parts...)
}

type noteIn struct {
	ID          int      `json:"id"`
	Name        string   `json:"name"`
	Kind        string   `json:"kind,omitempty"`
	Description string   `json:"description"`
	Tags        []string `json:"tags,omitempty"`
	Keys        []string `json:"keys,omitempty"`
	Body        string   `json:"body,omitempty"`
}

func asInput(id int, n *note.Note, body int) noteIn {
	in := noteIn{ID: id, Name: n.Name, Kind: string(n.Kind), Description: n.Description, Tags: n.Tags}
	if text := []rune(strings.TrimSpace(n.Body)); body > 0 {
		in.Body = string(text[:min(len(text), body)])
	}
	return in
}

type notesIn struct {
	Notes []noteIn `json:"notes"`
}

// fillKeys gives each note the words Claude says it should also be found by, beside those a person wrote. It keeps the
// file's date and the note's verified date: keys say nothing of whether the note still holds.
func (p *pass) fillKeys(ctx context.Context, items []item) error {
	if len(items) == 0 {
		return nil
	}
	p.say("reading %s for their keys", count(len(items), "note"))
	return p.askKeys(ctx, items)
}

// askKeys fills the keys of some notes, asking for each half when the answer for all is of no use, and again for those an
// answer leaves out, so that one note does not leave the others without theirs: only a note asked for alone is given up,
// and with no more times to ask the others wait.
func (p *pass) askKeys(ctx context.Context, items []item) error {
	var in notesIn
	for i, it := range items {
		n := asInput(i+1, it.note, keysBody)
		n.Keys = without(it.note.Keys, p.st.seen(it.path, it.data).Keys)
		in.Notes = append(in.Notes, n)
	}
	var out struct {
		Notes []struct {
			ID   int      `json:"id"`
			Keys []string `json:"keys"`
		} `json:"notes"`
	}
	err := p.ask(ctx, keysPrompt, in, &out)
	given := map[int][]string{}
	for _, answer := range out.Notes {
		if i := answer.ID - 1; i >= 0 && i < len(items) {
			given[i] = answer.Keys
		}
	}
	if err == nil && len(given) == 0 {
		err = fmt.Errorf("%w: it has none of the notes asked for", ErrAnswer)
	}
	if half := len(items) / 2; errors.Is(err, ErrAnswer) && half > 0 && p.split < splits {
		p.split++
		if err := p.askKeys(ctx, items[:half]); err != nil {
			return err
		}
		return p.askKeys(ctx, items[half:])
	}
	if errors.Is(err, ErrAnswer) && len(items) > 1 {
		p.wait(items)
		return nil
	}
	if err != nil {
		return p.skip(items[0].path, err)
	}
	var rest []item
	for i := range items {
		keys, ok := given[i]
		if !ok {
			rest = append(rest, items[i])
			continue
		}
		if err := p.setKeys(&items[i], keys); err != nil {
			return err
		}
	}
	if len(rest) > 0 && p.split < splits {
		p.split++
		return p.askKeys(ctx, rest)
	}
	p.wait(rest)
	return nil
}

// wait leaves some notes for the next pass.
func (p *pass) wait(items []item) {
	for _, it := range items {
		p.waits[it.path] = true
	}
	p.res.Left += len(items)
}

func (p *pass) setKeys(it *item, given []string) error {
	n, err := note.Parse(it.data)
	if err != nil {
		return err
	}
	before := p.st.seen(it.path, it.data).Keys
	theirs := without(n.Keys, before)
	mine := pickKeys(given, theirs)
	if len(mine) == 0 || slices.Equal(append(slices.Clone(theirs), mine...), n.Keys) {
		return nil
	}
	n.Keys = append(theirs, mine...)
	data, err := n.Marshal()
	if err != nil {
		return err
	}
	again, err := note.Parse(data)
	if err != nil || says(again) != says(it.note) || p.Rules.Refuse(data) != "" || len(secrets.Scan(data)) > 0 {
		return nil
	}
	if now, err := os.ReadFile(p.file(it.path)); err != nil || !bytes.Equal(now, it.data) {
		return nil
	}
	if err := p.write(change{Path: it.path, Before: it.data, Modified: it.when, KeysBefore: before}, data, it.when); err != nil {
		return err
	}
	p.st.take(it.path, it.data, func(l *looked) { l.Keys = mine })
	p.res.Keys = append(p.res.Keys, it.path)
	it.data, it.note = data, again
	return nil
}

// pickKeys are the keys worth keeping of those Claude gave, beside the ones the note has from a person.
func pickKeys(given, theirs []string) []string {
	have := map[string]bool{}
	for _, k := range theirs {
		have[strings.ToLower(k)] = true
	}
	var out []string
	for _, k := range given {
		k = oneLine(k, 1000)
		if len(theirs)+len(out) >= maxKeys || len([]rune(k)) > maxKey || len(search.Words(k)) == 0 || have[strings.ToLower(k)] {
			continue
		}
		have[strings.ToLower(k)] = true
		out = append(out, k)
	}
	return out
}

// write puts data in the note at c.Path, dated when, keeping first what it takes to undo it.
func (p *pass) write(c change, data []byte, when time.Time) error {
	c.After = hash(string(data))
	if err := p.record(c); err != nil {
		return err
	}
	return p.put(c.Path, data, when)
}

// put writes a note's file with a date. The search tells a file that changed by its size and date, so its cache goes.
func (l *Librarian) put(rel string, data []byte, when time.Time) error {
	if err := os.WriteFile(l.file(rel), data, 0o644); err != nil {
		return err
	}
	if err := os.RemoveAll(search.CacheDir(l.Brain)); err != nil {
		return err
	}
	return os.Chtimes(l.file(rel), when, when)
}

func (p *pass) record(c change) error {
	if !p.changed {
		p.st.Undo, p.changed = nil, true
	}
	p.st.Undo = append(p.st.Undo, c)
	return p.st.save(p.Brain)
}

// drawMap draws the map of a shelf whose notes changed since its last one, from what each says it is about.
func (p *pass) drawMap(ctx context.Context, folder string, items []item) error {
	if p.inConflict(folder + "/MEMORY.md") {
		return nil
	}
	index, err := os.ReadFile(p.file(folder + "/MEMORY.md"))
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	had := shelfindex.Map(string(index))
	if len(items) < mapNotes {
		delete(p.st.Maps, folder)
		if had == "" {
			return nil
		}
		return p.setMap(folder, string(index), "")
	}
	var parts []string
	in := notesIn{}
	for i, it := range items {
		n := asInput(i+1, it.note, 0)
		in.Notes = append(in.Notes, n)
		parts = append(parts, it.path, n.Kind, n.Description, strings.Join(n.Tags, ","))
	}
	sum := hash(parts...)
	if p.st.drew(folder, sum) {
		return nil
	}
	if p.drawn >= mapsPerPass {
		p.res.MapsLeft++
		return nil
	}
	p.drawn++
	p.say("drawing the map of %s", folder)
	var out struct {
		Topics []struct {
			Name    string `json:"name"`
			Summary string `json:"summary"`
			Notes   []int  `json:"notes"`
		} `json:"topics"`
	}
	askErr := p.ask(ctx, mapPrompt, in, &out)
	if askErr != nil {
		out.Topics = nil
	}
	var topics []shelfindex.Topic
	taken := map[int]bool{}
	for _, t := range out.Topics {
		n := 0
		for _, id := range t.Notes {
			if id >= 1 && id <= len(items) && !taken[id] {
				taken[id] = true
				n++
			}
		}
		if n > 0 {
			topics = append(topics, shelfindex.Topic{Name: strings.Trim(oneLine(t.Name, 60), "*#` "), Summary: oneLine(t.Summary, 160), Notes: n})
		}
	}
	if askErr == nil && len(topics) == 0 {
		askErr = fmt.Errorf("%w: it puts no note in a subject", ErrAnswer)
	}
	if askErr != nil {
		if err := p.skip(folder+"/MEMORY.md", askErr); err != nil {
			return err
		}
	}
	// Someone may have written in the index while Claude answered.
	if index, err = os.ReadFile(p.file(folder + "/MEMORY.md")); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	had = shelfindex.Map(string(index))
	lines := shelfindex.MapOf(topics, mapBytes)
	if lines != "" && lines != had && p.Rules.RefuseIndex([]byte(lines)) == "" && len(secrets.Scan([]byte(lines))) == 0 {
		if err := p.setMap(folder, string(index), lines); err != nil {
			return err
		}
		p.res.Maps = append(p.res.Maps, folder)
	}
	p.st.Maps[folder] = drawn{sum, p.st.draw(folder) + 1}
	return p.st.save(p.Brain)
}

func (p *pass) setMap(folder, index, lines string) error {
	rel := folder + "/MEMORY.md"
	if err := p.record(change{Path: rel, Before: []byte(index), Map: &mapChange{Before: shelfindex.Map(index), After: lines}}); err != nil {
		return err
	}
	if err := p.putMap(folder, index, lines); err != nil {
		return err
	}
	data, err := os.ReadFile(p.file(rel))
	if err != nil {
		return err
	}
	last := &p.st.Undo[len(p.st.Undo)-1]
	last.After, last.Map.After = hash(string(data)), shelfindex.Map(string(data))
	return nil
}

// putMap writes a shelf's index with lines as its map; the index leaves it out when its core needs the room.
func (l *Librarian) putMap(folder, index, lines string) error {
	if err := os.WriteFile(l.file(folder+"/MEMORY.md"), []byte(shelfindex.WithMap(index, lines)), 0o644); err != nil {
		return err
	}
	return brain.Reindex(l.file(folder))
}

func count(n int, what string) string {
	if n == 1 {
		return "1 " + what
	}
	return fmt.Sprintf("%d %ss", n, what)
}
