// Package check verifies each note in the brain against the files, commits, issues and notes it cites.
package check

import (
	"cmp"
	"context"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/17tayyy/wong/memory/note"
	"github.com/17tayyy/wong/memory/product"
	"github.com/17tayyy/wong/memory/search"
)

type Severity string

const (
	Stale  Severity = "stale"
	Review Severity = "review"
)

type Finding struct {
	Note     string   `json:"note"`
	Severity Severity `json:"severity"`
	Ref      string   `json:"ref"`
	Message  string   `json:"message"`
}

type Tracker interface {
	TeamKeys(ctx context.Context) ([]string, error)
	Issues(ctx context.Context, ids []string) (map[string]Issue, error)
}

// IssueReader reads where issues stand, by their refs.
type IssueReader interface {
	Issues(ctx context.Context, refs []string) (map[string]Issue, error)
}

type Options struct {
	Brain   string
	Repos   map[string][]string
	Tracker Tracker
	// GitHub reads the GitHub issues, as owner/repo#15, that the reminders wait for.
	GitHub  IssueReader
	Project string
	// Note limits the check to one note, given by its path in the brain.
	Note string
	// Ref, when set, is the ref whose files count as each repo's, such as origin/HEAD for a clone whose working tree
	// nobody keeps up to date; empty, the working tree's.
	Ref string
	// Confused are the notes a task said lately confused it, by path in the brain, with why; nil reads
	// them from what this computer last had from the server, in the brain's own state.
	Confused map[string]string
	// Cache, when set, keeps when each cited file last changed in git, from one check to the next.
	Cache *Cache
	// Rules are how the notes are checked for orders to the agent that reads them.
	Rules note.Rules
}

type Report struct {
	// Notes counts the notes looked at, and the archived ones and each MEMORY.md with something to tell.
	Notes    int
	Findings []Finding
	Skipped  []string
}

type loaded struct {
	rel      string
	dir      string
	tags     []string
	pending  string
	doubts   []Finding
	kind     note.Kind
	verified time.Time
	asOf     time.Time
	refs     refs
	// sources are the files the note declares in its sources, as file:<repo>/<path> cites them.
	sources []string
}

type checker struct {
	home    string
	brain   string
	names   map[string]bool
	tags    map[string]int
	own     map[string][]*repo
	all     []*repo
	commits map[*repo]map[string]string
	teams   map[string]bool
	issues  map[string]Issue
	cache   *Cache
	ref     string
	// broken is what is wrong with the files the rest of the check leaves out: the notes that do not parse, the archived
	// ones and each MEMORY.md.
	broken []Finding
	rules  note.Rules
}

func Run(ctx context.Context, opts Options) (Report, error) {
	var rep Report
	c := &checker{names: map[string]bool{}, tags: map[string]int{}, own: map[string][]*repo{}, commits: map[*repo]map[string]string{}}
	c.home, _ = os.UserHomeDir()
	c.brain, c.cache, c.ref, c.rules = opts.Brain, opts.Cache, opts.Ref, opts.Rules
	if c.cache == nil {
		c.cache = OpenCache("")
	}
	defer c.cache.Save()
	notes, err := c.load(opts.Brain, opts.Project, opts.Note)
	if err != nil {
		return rep, err
	}
	apart := map[string]bool{}
	for _, f := range c.broken {
		apart[f.Note] = true
	}
	rep.Notes = len(notes) + len(apart)

	for _, id := range slices.Sorted(maps.Keys(opts.Repos)) {
		for _, dir := range opts.Repos[id] {
			if _, err := os.Stat(dir); err != nil {
				rep.Skipped = append(rep.Skipped, fmt.Sprintf("repo %s: %v", dir, err))
				continue
			}
			if _, err := os.Stat(filepath.Join(dir, ".git")); err != nil {
				continue
			}
			r, err := openRepo(dir, opts.Ref)
			if err != nil {
				rep.Skipped = append(rep.Skipped, fmt.Sprintf("repo %s: %v", dir, err))
				continue
			}
			c.own["projects/"+id] = append(c.own["projects/"+id], r)
			c.all = append(c.all, r)
		}
	}
	for _, dir := range uniqueDirs(notes) {
		if strings.HasPrefix(dir, "projects/") && len(c.own[dir]) == 0 {
			rep.Skipped = append(rep.Skipped, dir+": no repository of this project to check its files and commits in")
		}
	}

	var shas []string
	for _, l := range notes {
		if len(c.own[l.dir]) > 0 {
			shas = append(shas, l.refs.commits...)
		}
	}
	slices.Sort(shas)
	shas = slices.Compact(shas)
	for _, r := range c.all {
		if c.commits[r], err = r.commits(shas); err != nil {
			return rep, err
		}
	}

	if opts.Tracker == nil {
		rep.Skipped = append(rep.Skipped, "Linear issues: there is no Linear key to check them with")
	} else if err := c.fetchIssues(ctx, opts.Tracker, notes); err != nil {
		c.teams = nil
		rep.Skipped = append(rep.Skipped, "Linear issues: "+err.Error())
	}

	confused := opts.Confused
	if confused == nil {
		confused = search.LoadUtilities(opts.Brain).Confused
	}
	rep.Findings = append(rep.Findings, c.broken...)
	for _, l := range notes {
		rep.Findings = append(rep.Findings, c.check(l)...)
		if why, ok := confused[filepath.ToSlash(l.rel)]; ok {
			rep.Findings = append(rep.Findings, confusedFinding(l.rel, why))
		}
	}
	stale := map[string]bool{}
	for _, f := range rep.Findings {
		stale[f.Note] = stale[f.Note] || f.Severity == Stale
	}
	slices.SortStableFunc(rep.Findings, func(a, b Finding) int {
		if stale[a.Note] != stale[b.Note] {
			if stale[a.Note] {
				return -1
			}
			return 1
		}
		return cmp.Or(cmp.Compare(a.Note, b.Note), cmp.Compare(rank(a.Severity), rank(b.Severity)))
	})
	return rep, nil
}

func (c *checker) load(brain, project, only string) ([]loaded, error) {
	dirs, err := filepath.Glob(filepath.Join(brain, "projects", "*"))
	if err != nil {
		return nil, err
	}
	dirs = append([]string{filepath.Join(brain, "me")}, dirs...)
	if project != "" && !slices.Contains(dirs, filepath.Join(brain, "projects", project)) {
		return nil, fmt.Errorf("no project %q in %s", project, brain)
	}
	var notes []loaded
	for _, abs := range dirs {
		dir, _ := filepath.Rel(brain, abs)
		wanted := func(rel string) bool {
			return (project == "" || dir == filepath.Join("projects", project)) && (only == "" || rel == only)
		}
		archived, err := filepath.Glob(filepath.Join(abs, "archive", "*.md"))
		if err != nil {
			return nil, err
		}
		for _, path := range archived {
			data, err := os.ReadFile(path)
			if err != nil {
				continue
			}
			if rel := filepath.Join(dir, "archive", filepath.Base(path)); wanted(rel) {
				c.broken = append(c.broken, unfit(rel, data, c.rules)...)
			}
			if n, err := note.Parse(data); err == nil && filepath.Base(path) != "MEMORY.md" {
				c.names[n.Name] = true
				c.names[strings.TrimSuffix(filepath.Base(path), ".md")] = true
			}
		}
		paths, err := filepath.Glob(filepath.Join(abs, "*.md"))
		if err != nil {
			return nil, err
		}
		for _, path := range paths {
			rel := filepath.Join(dir, filepath.Base(path))
			data, err := os.ReadFile(path)
			if filepath.Base(path) == "MEMORY.md" {
				if err == nil && wanted(rel) {
					c.broken = append(c.broken, unfit(rel, data, c.rules)...)
				}
				continue
			}
			if err != nil {
				c.broken = append(c.broken, Finding{rel, Stale, "format", "the note does not parse: " + err.Error()})
				continue
			}
			n, err := note.Parse(data)
			if err != nil {
				c.broken = append(c.broken, Finding{rel, Stale, "format", fmt.Sprintf("the note does not parse: %s: %v", path, err)})
				if wanted(rel) {
					c.broken = append(c.broken, unfit(rel, data, c.rules)...)
				}
				continue
			}
			info, err := os.Stat(path)
			if err != nil {
				return nil, err
			}
			c.names[n.Name] = true
			c.names[strings.TrimSuffix(filepath.Base(path), ".md")] = true
			for _, t := range n.Tags {
				c.tags[t]++
			}
			if !wanted(rel) {
				continue
			}
			l := newLoaded(rel, n, info.ModTime())
			l.doubts = append(l.doubts, unfit(rel, data, c.rules)...)
			notes = append(notes, l)
		}
	}
	if only != "" && len(notes) == 0 {
		return nil, fmt.Errorf("no note %s in %s", only, brain)
	}
	return notes, nil
}

func newLoaded(rel string, n *note.Note, written time.Time) loaded {
	var doubts []Finding
	var verified time.Time
	if !n.Verified.IsZero() {
		if !written.IsZero() && n.Verified.After(written.Add(24*time.Hour)) {
			doubts = append(doubts, Finding{rel, Review, "verified", fmt.Sprintf("verified says %s, but the file was last written on %s: "+
				"the check ignores it: verified is set only once a note was checked against its sources", day(n.Verified), day(written))})
		} else {
			verified = n.Verified.AddDate(0, 0, 1)
		}
	}
	last, ok := n.LastWrite(written)
	if !ok {
		doubts = append(doubts, Finding{rel, Review, "modified", fmt.Sprintf("metadata.modified says %s, but the file was last written on %s: "+
			"the check goes by the file's date; leave modified to Claude Code and never write it by hand", n.Modified().UTC().Format("2006-01-02 15:04"), written.UTC().Format("2006-01-02 15:04"))})
	}
	r := extract(n.Description + "\n" + n.Body)
	r.addSources(n.Sources)
	for _, s := range n.Supersedes {
		if !slices.Contains(r.links, s) {
			r.links = append(r.links, s)
		}
	}
	var sources []string
	for _, s := range n.Sources {
		if f, ok := strings.CutPrefix(s, "file:"); ok && strings.Contains(f, "/") && !filepath.IsAbs(f) && !strings.HasPrefix(f, "~/") {
			sources = append(sources, f)
		}
	}
	return loaded{
		sources:  sources,
		rel:      rel,
		dir:      filepath.Dir(rel),
		tags:     n.Tags,
		pending:  n.Pending,
		doubts:   doubts,
		kind:     n.Kind,
		verified: verified,
		asOf:     asOf(verified, last),
		refs:     r,
	}
}

func (c *checker) fetchIssues(ctx context.Context, t Tracker, notes []loaded) error {
	keys, err := t.TeamKeys(ctx)
	if err != nil {
		return err
	}
	c.teams = map[string]bool{}
	for _, k := range keys {
		c.teams[k] = true
	}
	saveTeams(c.brain, keys)
	var ids []string
	for _, l := range notes {
		for _, id := range l.refs.issues {
			if c.isIssue(id) && !slices.Contains(ids, id) {
				ids = append(ids, id)
			}
		}
	}
	if len(ids) == 0 {
		return nil
	}
	c.issues, err = t.Issues(ctx, ids)
	return err
}

func (c *checker) isIssue(id string) bool {
	team, _, _ := strings.Cut(id, "-")
	return c.teams[team]
}

func (c *checker) check(l loaded) []Finding {
	out := slices.Clone(l.doubts)
	add := func(sev Severity, ref, msg string) {
		out = append(out, Finding{Note: l.rel, Severity: sev, Ref: ref, Message: msg})
	}
	for _, s := range l.refs.unknown {
		add(Review, s, "source not understood: use linear:<ID>, file:<repo>/<path>, commit:<repo>@<sha>, note:<name> or a URL")
	}
	for _, link := range l.refs.links {
		if !c.names[link] {
			add(Stale, "[["+link+"]]", BrokenLink)
		}
	}
	for _, t := range l.tags {
		if sev, msg, found := c.tag(t); found {
			add(sev, "#"+t, msg)
		}
	}
	switch l.pending {
	case "":
	case "release", "main":
		var latest Finding
		var latestWhen time.Time
		for _, r := range c.own[l.dir] {
			name := filepath.Base(r.dir)
			f, found, when := Finding{}, false, time.Time{}
			if l.pending == "release" && r.release.name != "" {
				f, found = l.released(name, r.release.name, "", r.release.when)
				when = r.release.when
			} else if l.pending == "main" && r.head.sha != "" {
				f, found = l.pushed(name, r.head.branch, r.head.sha, "", r.head.when)
				when = r.head.when
			}
			if found && when.After(latestWhen) {
				latest, latestWhen = f, when
			}
		}
		if !latestWhen.IsZero() {
			out = append(out, latest)
		}
	default:
		add(Review, "pending: "+l.pending, note.CheckPending(l.pending).Error())
	}
	if own := c.own[l.dir]; len(own) > 0 {
		for _, f := range l.refs.files {
			if sev, msg, found := c.file(f, own, l.asOf); found {
				add(sev, f, msg)
			}
		}
		for _, f := range l.sources {
			if when, ok := c.changed(f, own, l.asOf); ok {
				add(Review, f, l.changedMessage(when))
			}
		}
		for _, sha := range l.refs.commits {
			if c.unpushed(sha, own) {
				add(Review, sha, "commit is on no remote branch: squashed, rebased or never pushed")
			}
		}
	}
	for _, id := range l.refs.issues {
		if !c.isIssue(id) || l.kind == note.Preference {
			continue
		}
		issue, ok := c.issues[id]
		if !ok {
			add(Review, id, "not found in Linear")
			continue
		}
		if f, found := l.issueFinding(issue); found {
			out = append(out, f)
		}
	}
	return out
}

// tag finds what is wrong with a tag: a spelling the brain does not keep, or a variant of a tag more notes use.
func (c *checker) tag(t string) (Severity, string, bool) {
	norm, err := note.NormalizeTag(t)
	if err != nil {
		return Review, "tag not valid: use letters and digits, words joined by -, nested with /", true
	}
	if norm != t {
		return Review, "write the tag as " + norm, true
	}
	for _, other := range slices.Sorted(maps.Keys(c.tags)) {
		if note.CloseTags(t, other) && (c.tags[other] > c.tags[t] || c.tags[other] == c.tags[t] && other < t) {
			return Review, fmt.Sprintf("a spelling of the tag %s, which %d notes use: use that one", other, c.tags[other]), true
		}
	}
	return "", "", false
}

// issueFinding applies the rules for a closed issue that the note cites.
func (l loaded) issueFinding(issue Issue) (Finding, bool) {
	id := issue.Identifier
	switch {
	case !issue.Closed(), issue.ClosedAt.Before(l.verified):
	case openWord(l.refs.clauses[id]) != "":
		return Finding{l.rel, Stale, id, fmt.Sprintf("%s since %s, but the note says %q", issue.State, day(issue.ClosedAt), openWord(l.refs.clauses[id]))}, true
	case issue.ClosedAt.After(l.asOf):
		return Finding{l.rel, Review, id, fmt.Sprintf("%s on %s, after the note was last updated on %s", issue.State, day(issue.ClosedAt), day(l.asOf))}, true
	}
	return Finding{}, false
}

func deletedMessage(commit string, when, asOf time.Time) string {
	return fmt.Sprintf("deleted or moved in %s on %s, after the note was last updated on %s", commit, day(when), day(asOf))
}

func (c *checker) file(path string, own []*repo, asOf time.Time) (Severity, string, bool) {
	if rest, ok := strings.CutPrefix(path, "~/"); ok {
		path = filepath.Join(c.home, rest)
	}
	if filepath.IsAbs(path) && !slices.ContainsFunc(c.all, func(r *repo) bool { _, ok := r.rel(path); return ok }) {
		return "", "", false
	}
	if slices.ContainsFunc(c.all, func(r *repo) bool { return r.has(path) }) {
		return "", "", false
	}
	if _, err := os.Stat(filepath.Join(c.brain, path)); err == nil && !filepath.IsAbs(path) {
		return "", "", false
	}
	for _, r := range own {
		if d, ok := r.deletedAt(path); ok {
			if !d.when.After(asOf) {
				return "", "", false
			}
			return Stale, deletedMessage(d.commit, d.when, asOf), true
		}
	}
	if !strings.Contains(path, "/") {
		return "", "", false
	}
	return Review, "not found in the project's repos", true
}

// changed is when a file a note cites in its sources, of one of its project's repositories, last changed in git, when
// that was after asOf; the deletion of one is not, the file check says it.
func (c *checker) changed(path string, own []*repo, asOf time.Time) (time.Time, bool) {
	for _, r := range own {
		rel, ok := strings.CutPrefix(path, filepath.Base(r.dir)+"/")
		if !ok || !r.has(path) {
			continue
		}
		when := c.cache.LastChange(r.dir, c.ref, rel)
		return when, when.After(asOf)
	}
	return time.Time{}, false
}

// changedMessage says a file the note cites changed on when, after the note was last verified or written.
func (l loaded) changedMessage(when time.Time) string {
	if !l.verified.IsZero() {
		return fmt.Sprintf("%s%s, after the note was last verified on %s", changedLead, day(when), day(l.verified.AddDate(0, 0, -1)))
	}
	return fmt.Sprintf("%s%s, after the note was last updated on %s", changedLead, day(when), day(l.asOf))
}

func (c *checker) unpushed(sha string, own []*repo) bool {
	for _, repos := range [][]*repo{own, c.all} {
		for _, r := range repos {
			if full, ok := c.commits[r][sha]; ok {
				return len(r.remote) > 0 && !r.remote[full]
			}
		}
	}
	return false
}

func uniqueDirs(notes []loaded) []string {
	var dirs []string
	for _, l := range notes {
		if !slices.Contains(dirs, l.dir) {
			dirs = append(dirs, l.dir)
		}
	}
	return dirs
}

// asOf is when a note's claims were last confirmed: its verified date if it has one, else its last write.
func asOf(verified, written time.Time) time.Time {
	if !verified.IsZero() {
		return verified
	}
	return written
}

func rank(s Severity) int {
	if s == Stale {
		return 0
	}
	return 1
}

func day(t time.Time) string {
	return t.Format(time.DateOnly)
}

// confusedFinding says a task said lately that the note confused it, and why, for someone to read it again.
func confusedFinding(rel, why string) Finding {
	msg := "a task of " + product.Name + "'s said this note confused it"
	if why != "" {
		msg += ": " + why
	}
	return Finding{rel, Review, "confused", msg}
}
