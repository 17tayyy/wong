package librarian

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/17tayyy/wong/memory/brain"
	"github.com/17tayyy/wong/memory/check"
	"github.com/17tayyy/wong/memory/graph"
	"github.com/17tayyy/wong/memory/note"
	"github.com/17tayyy/wong/memory/secrets"
)

// The kinds of proposal: Merge writes two notes as one and archives the other, Fix corrects a note whose sources moved
// on, and Archive puts away a note nobody reads.
const (
	Merge   = "merge"
	Fix     = "fix"
	Archive = "archive"
)

// Proposal is a change of what the brain says that waits for the user.
type Proposal struct {
	ID   string `json:"id"`
	Kind string `json:"kind"`
	// Note is the note it changes, and Other, for a merge, the one that goes to the archive.
	Note  string `json:"note"`
	Other string `json:"other,omitempty"`
	Why   string `json:"why"`
	// Description and Body are what the note would say.
	Description string `json:"description,omitempty"`
	Body        string `json:"body,omitempty"`
	// Settles says a fix answers all wong check found in the note, so that it counts as written on the day it is accepted.
	Settles bool `json:"settles,omitempty"`
	// Says is the hash of what each note said when it was proposed.
	Says map[string]string `json:"says"`
}

func (p *pass) propose(pr Proposal, items ...item) {
	pr.Says = map[string]string{}
	parts := []string{pr.Kind}
	for _, it := range items {
		pr.Says[it.path] = says(it.note)
		parts = append(parts, it.path, says(it.note))
	}
	slices.Sort(parts[1:])
	pr.ID = hash(append(parts, pr.Description, pr.Body)...)[:6]
	pr.Why = oneLine(pr.Why, 300)
	if slices.Contains(p.st.Discarded, pr.ID) || slices.ContainsFunc(p.st.Proposals, func(o Proposal) bool { return o.ID == pr.ID }) {
		return
	}
	p.st.Proposals = append(p.st.Proposals, pr)
	p.res.Proposed = append(p.res.Proposed, pr)
}

// holds says whether a proposal still stands: its notes are there and say what they said, and one to archive is still
// a note nobody touched or read.
func (l *Librarian) holds(pr Proposal) bool {
	for rel, said := range pr.Says {
		it, ok := l.load(rel)
		if !ok || says(it.note) != said || pr.Kind == Archive && !(untouched(it) && l.unread()(rel)) {
			return false
		}
	}
	return true
}

// fits says whether a text Claude wrote for a note can go in it: it is a note wong would take, of a size with what it
// replaces, whose links reach a note.
func (p *pass) fits(g *graph.Graph, it item, before, description, body string) bool {
	n := *it.note
	n.Description, n.Body = description, body
	data, err := n.Marshal()
	if err != nil || strings.TrimSpace(body) == "" || len(body) > 2*wholeBody {
		return false
	}
	if _, err := note.Parse(data); err != nil {
		return false
	}
	return p.Rules.Refuse(data) == "" && len(secrets.Scan(data)) == 0 && len(g.Missing(description+"\n"+body, before)) == 0
}

func asBody(s string) string { return "\n" + strings.TrimSpace(s) + "\n" }

func (p *pass) proposeFix(ctx context.Context, it item, found []check.Finding, whole bool) error {
	if len(it.note.Body) > wholeBody {
		return nil
	}
	p.say("looking at what %s has outdated", it.path)
	type finding struct {
		About string `json:"about"`
		Says  string `json:"says"`
	}
	in := struct {
		Note     noteIn    `json:"note"`
		Findings []finding `json:"findings"`
	}{Note: asInput(1, it.note, wholeBody)}
	for _, f := range found {
		in.Findings = append(in.Findings, finding{f.Ref, f.Message})
	}
	var out struct {
		Fixed                  *bool
		Why, Description, Body string
	}
	if err := p.ask(ctx, fixPrompt, in, &out); err != nil {
		return p.skip(it.path, err)
	}
	if out.Fixed == nil {
		return p.skip(it.path, fmt.Errorf("%w: it does not say whether it fixes the note", ErrAnswer))
	}
	out.Description, out.Body = oneLine(out.Description, 1000), asBody(out.Body)
	out.Description = cmp.Or(out.Description, it.note.Description)
	g, err := graph.Load(p.Brain)
	if err != nil {
		return err
	}
	said := out.Description == it.note.Description && strings.TrimSpace(out.Body) == strings.TrimSpace(it.note.Body)
	if *out.Fixed && !said && p.fits(g, it, it.note.Description+"\n"+it.note.Body, out.Description, out.Body) {
		p.drop(it.path, Fix)
		p.propose(Proposal{Kind: Fix, Note: it.path, Why: out.Why, Description: out.Description, Body: out.Body, Settles: whole}, it)
	}
	return nil
}

// drop takes out the proposal of a kind a note has, for a newer one to take its place.
func (p *pass) drop(rel, kind string) {
	p.st.Proposals = slices.DeleteFunc(p.st.Proposals, func(o Proposal) bool { return o.Kind == kind && o.Note == rel })
}

func (p *pass) taken(rel string) bool {
	return slices.ContainsFunc(p.st.Proposals, func(o Proposal) bool { return o.Kind != Archive && (o.Note == rel || o.Other == rel) })
}

// proposeMerges asks about the notes that look like one of these, on its shelf, whether they repeat it.
func (p *pass) proposeMerges(ctx context.Context, items []item) error {
	if len(items) == 0 {
		return nil
	}
	g, err := graph.Load(p.Brain)
	if err != nil {
		return err
	}
	for _, it := range items {
		pairs := 0
		self := graph.Note{Path: it.path, Note: it.note}
		for _, o := range g.Similar(self) {
			other, ok := p.load(o.Path)
			pair := min(it.path, o.Path) + "\n" + max(it.path, o.Path)
			if !ok || p.inConflict(o.Path) || p.compared[pair] || o.Shelf() != self.Shelf() || pairs == maxPairs || p.taken(it.path) || p.taken(o.Path) ||
				len(it.note.Body)+len(o.Body) > wholeBody {
				continue
			}
			pairs++
			p.compared[pair] = true
			if err := p.proposeMerge(ctx, g, it, other); err != nil {
				return err
			}
		}
	}
	return nil
}

func (p *pass) proposeMerge(ctx context.Context, g *graph.Graph, a, b item) error {
	p.say("comparing %s with %s", a.path, b.path)
	var out struct {
		Same                   *bool
		Keep                   int
		Why, Description, Body string
	}
	if err := p.ask(ctx, mergePrompt, notesIn{[]noteIn{asInput(1, a.note, wholeBody), asInput(2, b.note, wholeBody)}}, &out); err != nil {
		return p.skip(a.path+" and "+b.path, err)
	}
	if out.Same == nil {
		return p.skip(a.path+" and "+b.path, fmt.Errorf("%w: it does not say whether they repeat each other", ErrAnswer))
	}
	keep, other := a, b
	if out.Keep == 2 {
		keep, other = b, a
	}
	out.Description, out.Body = oneLine(out.Description, 1000), asBody(out.Body)
	before := strings.Join([]string{a.note.Description, a.note.Body, b.note.Description, b.note.Body}, "\n")
	if *out.Same && out.Description != "" && p.fits(g, keep, before, out.Description, out.Body) {
		p.propose(Proposal{Kind: Merge, Note: keep.path, Other: other.path, Why: out.Why, Description: out.Description, Body: out.Body}, keep, other)
	}
	return nil
}

// untouched says whether nobody wrote or verified a note for long. A preference holds for years untouched.
func untouched(it item) bool {
	kind := it.note.Kind
	if kind == "" {
		kind = note.KindOf(it.note.ClaudeType())
	}
	return kind != note.Preference && it.note.Pending == "" && check.Since(it.note, it.when).Before(time.Now().AddDate(0, 0, -idleDays))
}

// idle proposes to archive the notes nobody wrote, verified or read for long, the oldest first, once the reads are counted
// for as long. It asks nothing of Claude.
func (p *pass) idle(folders []string, byFolder map[string][]item) {
	unread, reads := p.unread(), p.counted()
	who := "no session"
	if reads.Where == "" {
		who += " on this machine"
	}
	var old []item
	for _, folder := range folders {
		for _, it := range byFolder[folder] {
			if untouched(it) && unread(it.path) && !p.inConflict(it.path) && !p.taken(it.path) {
				old = append(old, it)
			}
		}
	}
	slices.SortStableFunc(old, func(a, b item) int { return check.Since(a.note, a.when).Compare(check.Since(b.note, b.when)) })
	for _, it := range old {
		if n := len(slices.DeleteFunc(slices.Clone(p.st.Proposals), func(o Proposal) bool { return o.Kind != Archive })); n >= archiveMost {
			return
		}
		p.propose(Proposal{Kind: Archive, Note: it.path, Why: fmt.Sprintf("nobody wrote or verified it since %s, and %s has read it since %s, when wong began to count",
			check.Since(it.note, it.when).Format(time.DateOnly), who, reads.Since.Local().Format(time.DateOnly))}, it)
	}
}

// Proposals are those that wait for the user and still stand.
func (l *Librarian) Proposals() ([]Proposal, error) {
	st, err := loadState(l.Brain)
	if err != nil {
		return nil, err
	}
	return slices.DeleteFunc(st.Proposals, func(pr Proposal) bool { return !l.holds(pr) }), nil
}

// Preview is the note a proposal changes as it is and as accepting it leaves it, the same for one to archive.
func (l *Librarian) Preview(pr Proposal) (now, then *note.Note, err error) {
	st, err := loadState(l.Brain)
	if err != nil {
		return nil, nil, err
	}
	it, ok := l.load(pr.Note)
	if !ok {
		return nil, nil, fmt.Errorf("%s is no longer there to change", pr.Note)
	}
	now, then = it.note, it.note
	switch pr.Kind {
	case Fix:
		then, _ = fixed(pr, it)
	case Merge:
		other, ok := l.load(pr.Other)
		if !ok {
			return nil, nil, fmt.Errorf("%s is no longer there to merge", pr.Other)
		}
		then, _, _ = merged(st, pr, it, other)
	}
	return now, then, nil
}

func (st *state) find(id string) (Proposal, error) {
	for _, pr := range st.Proposals {
		if pr.ID == strings.ToLower(strings.TrimSpace(id)) {
			return pr, nil
		}
	}
	return Proposal{}, fmt.Errorf("no proposal %q waits; wong librarian --proposals lists them", id)
}

func (st *state) remove(id string) {
	st.Proposals = slices.DeleteFunc(st.Proposals, func(o Proposal) bool { return o.ID == id })
}

// Discard takes a proposal out; the same one does not come back while its notes say what they do.
func (l *Librarian) Discard(id string) (Proposal, error) {
	return l.settle(id, func(p *pass, pr Proposal) error {
		p.st.Discarded = append(p.st.Discarded, pr.ID)
		return nil
	})
}

// Accept does what a proposal says, which the undo of the last pass takes back too.
func (l *Librarian) Accept(id string) (Proposal, error) {
	return l.settle(id, func(p *pass, pr Proposal) error {
		if !l.holds(pr) {
			p.st.remove(pr.ID)
			return errors.Join(fmt.Errorf("%s changed since %s was proposed, so the proposal is gone", pr.Note, pr.ID), p.st.save(l.Brain))
		}
		switch pr.Kind {
		case Archive:
			return p.archive(pr, pr.Note)
		case Fix:
			return p.fix(pr)
		case Merge:
			return p.merge(pr)
		}
		return fmt.Errorf("unknown proposal %q", pr.Kind)
	})
}

func (l *Librarian) settle(id string, do func(*pass, Proposal) error) (Proposal, error) {
	unlock, err := lock(l.Brain)
	if err != nil {
		return Proposal{}, err
	}
	defer unlock()
	st, err := loadState(l.Brain)
	if err != nil {
		return Proposal{}, err
	}
	pr, err := st.find(id)
	if err != nil {
		return pr, err
	}
	if err := do(&pass{Librarian: l, st: st, changed: true}, pr); err != nil {
		return pr, err
	}
	st.remove(pr.ID)
	return pr, st.save(l.Brain)
}

// fixed is the note a fix leaves, and its date.
func fixed(pr Proposal, it item) (*note.Note, time.Time) {
	n, when := *it.note, it.when
	n.Description, n.Body = pr.Description, pr.Body
	// A fix that answers all the check found starts the note's date again; its verified date goes, since nobody checked
	// the rest of the note. Any other keeps both, so that the check goes on telling what is left.
	if pr.Settles {
		n.Verified, when = time.Time{}, time.Now()
	}
	return &n, when
}

func (p *pass) fix(pr Proposal) error {
	it, _ := p.load(pr.Note)
	n, when := fixed(pr, it)
	return p.rewrite(pr, it, n, when, p.st.seen(it.path, it.data).Keys)
}

// merged is the note a merge leaves, with what both had, its date, that of the oldest of them, and the keys in it that
// are the librarian's.
func merged(st *state, pr Proposal, it, other item) (*note.Note, time.Time, []string) {
	n, o, when := *it.note, other.note, it.when
	n.Description, n.Body = pr.Description, pr.Body
	n.Tags, n.Sources = union(n.Tags, o.Tags), union(n.Sources, o.Sources)
	n.Supersedes = union(n.Supersedes, o.Supersedes)
	// A note with no applies_to holds everywhere, and so does what it says once merged.
	if len(n.AppliesTo) == 0 || len(o.AppliesTo) == 0 {
		n.AppliesTo = nil
	} else {
		n.AppliesTo = union(n.AppliesTo, o.AppliesTo)
	}
	// The keys that were the librarian's in either note still are, unless a person wrote them in the other.
	mine, others := st.seen(it.path, it.data).Keys, st.seen(other.path, other.data).Keys
	written := union(without(n.Keys, mine), without(o.Keys, others))
	mine = without(union(mine, others), written)
	n.Keys = union(written, mine)
	n.Pending = cmp.Or(n.Pending, o.Pending)
	if other.when.Before(when) {
		when = other.when
	}
	if n.Verified.IsZero() || o.Verified.IsZero() {
		n.Verified = time.Time{}
	} else if o.Verified.Before(n.Verified) {
		n.Verified = o.Verified
	}
	return &n, when, mine
}

// merge writes the note to keep as merged leaves it and archives the other.
func (p *pass) merge(pr Proposal) error {
	it, _ := p.load(pr.Note)
	other, _ := p.load(pr.Other)
	if err := p.canArchive(pr.Other); err != nil {
		return err
	}
	n, when, mine := merged(p.st, pr, it, other)
	if err := p.rewrite(pr, it, n, when, mine); err != nil {
		return err
	}
	return p.archive(pr, pr.Other)
}

func union(a, b []string) []string {
	out := slices.Clone(a)
	for _, s := range b {
		if !slices.Contains(out, s) {
			out = append(out, s)
		}
	}
	return out
}

func without(a, b []string) []string {
	return slices.DeleteFunc(slices.Clone(a), func(s string) bool { return slices.Contains(b, s) })
}

// rewrite puts n in the place of a note, dated when, with the keys that are the librarian's in it.
func (p *pass) rewrite(pr Proposal, it item, n *note.Note, when time.Time, keys []string) error {
	data, err := n.Marshal()
	if err != nil {
		return err
	}
	if why := p.Rules.Refuse(data); why != "" {
		return fmt.Errorf("%s stays as it is: %s", pr.Note, why)
	}
	if err := p.write(change{Path: it.path, Before: it.data, Modified: it.when, KeysBefore: p.st.seen(it.path, it.data).Keys, Accepted: &pr}, data, when); err != nil {
		return err
	}
	p.st.take(it.path, it.data, func(l *looked) { l.Keys = keys })
	return brain.Reindex(p.file(it.folder()))
}

func archived(rel string) string { return path.Join(path.Dir(rel), brain.ArchiveDir, path.Base(rel)) }

func (p *pass) canArchive(rel string) error {
	if _, err := os.Stat(p.file(archived(rel))); err == nil {
		return fmt.Errorf("%s already exists: rename one of the two notes first", archived(rel))
	}
	return nil
}

func (p *pass) archive(pr Proposal, rel string) error {
	if err := p.canArchive(rel); err != nil {
		return err
	}
	it, _ := p.load(rel)
	to := archived(rel)
	if err := p.record(change{Path: rel, To: to, After: hash(string(it.data)), Accepted: &pr}); err != nil {
		return err
	}
	_, err := brain.Archive(p.Brain, filepath.FromSlash(rel))
	return err
}
