package check

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/17tayyy/wong/memory/reminder"
	"github.com/17tayyy/wong/memory/repos"
)

// Reminders returns the reminders left to do of opts.Project, or of every one, after looking at whether what they wait
// for has happened; it keeps in the brain the ones it did for. One made without a clone of its repo at hand, as over
// MCP, takes what the repo has the first time it is looked at with one, so that what comes next counts. What the brain
// learned meanwhile, such as that someone did one, stays. The error says what could not be looked at, and comes with the
// reminders all the same.
func Reminders(ctx context.Context, opts Options) ([]reminder.Reminder, error) {
	left, err := reminder.Load(opts.Brain, opts.Project)
	errs := []error{err}
	issues := map[string]Issue{}
	for _, from := range issueSources(opts) {
		var refs []string
		for _, r := range left {
			if ref := r.Trigger().Ref; r.Waits(reminder.Issue) && reminder.GitHubIssue(ref) == from.github && !slices.Contains(refs, ref) {
				refs = append(refs, ref)
			}
		}
		if len(refs) == 0 {
			continue
		}
		found, err := from.read(ctx, refs)
		if err != nil {
			errs = append(errs, fmt.Errorf("the %s issues the reminders wait for: %w", from.name, err))
		}
		maps.Copy(issues, found)
	}
	var checkouts []checkout
	if slices.ContainsFunc(left, func(r reminder.Reminder) bool { return r.Waits(reminder.Release) || r.Waits(reminder.Main) }) {
		checkouts = openCheckouts(opts.Repos)
	}
	kept := left[:0]
	for _, r := range left {
		now, happened := r, false
		if issue, ok := issues[r.Trigger().Ref]; ok {
			now, happened = IssueReminder(r, issue)
		}
		for _, c := range checkouts {
			if happened || !r.Trigger().Of(c.name(), c.full) {
				continue
			}
			if r.Waits(reminder.Release) {
				now, happened = c.released(r)
			} else {
				now, happened = c.pushed(r)
			}
		}
		changed := happened
		if !happened && len(r.Seen) == 0 && (r.Waits(reminder.Release) || r.Waits(reminder.Main)) {
			has, err := seen(ctx, checkouts, r.Trigger())
			if err == nil {
				now.Seen, changed = has, len(has) > 0
			} else if !slices.ContainsFunc(errs, func(e error) bool { return e != nil && e.Error() == err.Error() }) {
				errs = append(errs, err)
			}
		}
		if changed {
			now, err = reminder.Update(opts.Brain, now)
			if errors.Is(err, reminder.ErrNotFound) {
				continue
			}
			errs = append(errs, err)
		}
		if now.Finished == nil {
			kept = append(kept, now)
		}
	}
	return kept, errors.Join(errs...)
}

// issueSource is where the issues of one kind are read, with a nil reader when there is no way to.
type issueSource struct {
	name   string
	reader IssueReader
	github bool
}

func issueSources(opts Options) []issueSource {
	return []issueSource{{"Linear", opts.Tracker, false}, {"GitHub", opts.GitHub, true}}
}

// read returns the issues it finds among refs; the error says which it did not, or why.
func (s issueSource) read(ctx context.Context, refs []string) (map[string]Issue, error) {
	if s.reader == nil {
		return nil, fmt.Errorf("there is no %s key to ask with", s.name)
	}
	found, err := s.reader.Issues(ctx, refs)
	if err != nil {
		return found, err
	}
	if gone := slices.DeleteFunc(slices.Clone(refs), func(ref string) bool { _, ok := found[ref]; return ok }); len(gone) > 0 {
		return found, fmt.Errorf("%s not found", strings.Join(gone, ", "))
	}
	return found, nil
}

// CanRead asks once for the issue a trigger waits for, and fails with why it could not be read; nil for any other trigger.
func CanRead(ctx context.Context, opts Options, when string) error {
	t, err := reminder.ParseTrigger(when)
	if err != nil || t.Kind != reminder.Issue {
		return nil
	}
	for _, from := range issueSources(opts) {
		if from.github == reminder.GitHubIssue(t.Ref) {
			_, err = from.read(ctx, []string{t.Ref})
		}
	}
	return err
}

// IssueReminder is the reminder once the issue it waits for closes, done or cancelled, and says which.
func IssueReminder(r reminder.Reminder, issue Issue) (reminder.Reminder, bool) {
	if !r.Waits(reminder.Issue) || !strings.EqualFold(r.Trigger().Ref, issue.Identifier) || !issue.Closed() {
		return r, false
	}
	how := "was completed"
	if issue.Type == "canceled" {
		how = "was canceled, not completed,"
	}
	return happened(r, fmt.Sprintf("%s %s on %s (%s)", issue.Identifier, how, day(issue.ClosedAt), issue.State), issue.ClosedAt), true
}

// ReleaseReminder is the reminder once the repo it waits for, in a folder called dir and with full as its GitHub name,
// gets a v* tag after it was made.
func ReleaseReminder(r reminder.Reminder, dir, full, tag, by string, when time.Time) (reminder.Reminder, bool) {
	if !r.Waits(reminder.Release) || !r.Trigger().Of(dir, full) || !when.After(r.Created) {
		return r, false
	}
	return happened(r, fmt.Sprintf("%s released %s on %s%s", r.Trigger().Ref, tag, day(when), pushedBy(by)), when), true
}

// MainReminder is the reminder once the main branch of the repo it waits for, in a folder called dir and with full as
// its GitHub name, gets new commits after it was made.
func MainReminder(r reminder.Reminder, dir, full, branch, sha, by string, when time.Time) (reminder.Reminder, bool) {
	if !r.Waits(reminder.Main) || !r.Trigger().Of(dir, full) || !when.After(r.Created) {
		return r, false
	}
	return happened(r, fmt.Sprintf("%s got new commits on %s up to %s on %s%s", r.Trigger().Ref, branch, sha, day(when), pushedBy(by)), when), true
}

func happened(r reminder.Reminder, what string, when time.Time) reminder.Reminder {
	r.Happened = &reminder.Event{What: what, At: when.UTC().Truncate(time.Second)}
	return r
}

// Seen is what the repo a reminder waits for has now, for the reminder to know what comes after it, as Reminder.Seen
// keeps it: this computer's clone that is furthest ahead says it, and its remote, which may be ahead of the clone. The
// error says why the remote was not heard, and comes with what the clone has. It is nothing for any other trigger, or
// when no repo of this computer is that one.
func Seen(ctx context.Context, all map[string][]string, when string) ([]string, error) {
	t, err := reminder.ParseTrigger(when)
	if err != nil || t.Kind != reminder.Release && t.Kind != reminder.Main {
		return nil, nil
	}
	return seen(ctx, openCheckouts(all), t)
}

func seen(ctx context.Context, checkouts []checkout, t reminder.Trigger) ([]string, error) {
	var ahead *checkout
	for _, c := range checkouts {
		if t.Of(c.name(), c.full) && (ahead == nil || c.last(t.Kind).After(ahead.last(t.Kind))) {
			ahead = &c
		}
	}
	if ahead == nil {
		return nil, nil
	}
	return ahead.seen(ctx, t.Kind)
}

// NoRelease is the latest release of a clone that has none.
const NoRelease = "none"

// checkout is a repo of this computer with its GitHub name, if it has one, its last push and its releases, the newest
// first.
type checkout struct {
	*repo
	full     string
	releases []release
}

type release struct {
	name string
	when time.Time
	// annotated says the tag has a date of its own; a lightweight one has its commit's, which may be much older.
	annotated bool
}

func (c checkout) name() string { return filepath.Base(c.dir) }

// last is when the clone's last release or push was, by the kind of the trigger that waits for the next one.
func (c checkout) last(kind string) time.Time {
	switch {
	case kind == reminder.Main:
		return c.head.when
	case len(c.releases) > 0:
		return c.releases[0].when
	}
	return time.Time{}
}

func (c checkout) seen(ctx context.Context, kind string) ([]string, error) {
	there, err := c.originRefs(ctx)
	if err != nil {
		err = fmt.Errorf("the remote of %s did not say what it already has: %w", c.name(), err)
	}
	if kind == reminder.Main {
		tip := there["refs/heads/"+c.head.branch]
		if c.head.branch == "" {
			tip = there["HEAD"]
		}
		if tip = cmp.Or(tip, c.head.full); tip == "" {
			return nil, err
		}
		return []string{tip}, err
	}
	seen := []string{NoRelease}
	if len(c.releases) > 0 {
		seen[0] = c.releases[0].name
	}
	for _, ref := range slices.Sorted(maps.Keys(there)) {
		if tag, ok := strings.CutPrefix(ref, "refs/tags/"); ok && !strings.HasSuffix(tag, "^{}") && !c.has(tag) {
			seen = append(seen, tag)
		}
	}
	return seen, err
}

func (c checkout) has(tag string) bool {
	return slices.ContainsFunc(c.releases, func(r release) bool { return r.name == tag })
}

func openCheckouts(all map[string][]string) []checkout {
	var out []checkout
	for _, id := range slices.Sorted(maps.Keys(all)) {
		for _, dir := range all[id] {
			if _, err := os.Stat(filepath.Join(dir, ".git")); err != nil {
				continue
			}
			c := checkout{repo: &repo{dir: dir}, releases: releases(dir)}
			c.readDeploys()
			if url, err := git(dir, "", "remote", "get-url", "origin"); err == nil {
				c.full, _ = repos.GitHubRepo(url)
			}
			out = append(out, c)
		}
	}
	return out
}

// releases lists the v* tags of a repo, the newest first; of those of one date, the highest version.
func releases(dir string) []release {
	out, err := git(dir, "", "-c", "versionsort.suffix=-", "for-each-ref", "--sort=-v:refname", "--sort=-creatordate",
		"--format=%(refname:short) %(creatordate:unix) %(objecttype)", "refs/tags/v*")
	if err != nil {
		return nil
	}
	var all []release
	for _, line := range strings.Split(out, "\n") {
		f := strings.Fields(line)
		if len(f) != 3 {
			continue
		}
		if seconds, err := strconv.ParseInt(f[1], 10, 64); err == nil {
			all = append(all, release{f[0], time.Unix(seconds, 0), f[2] == "tag"})
		}
	}
	return all
}

// released is the reminder once this clone has a release from after it was made. A lightweight tag carries its commit's
// date, which may be from before the reminder: it is new when it is none of those the repo had then, in a clone that is
// not behind the one the reminder was made in.
func (c checkout) released(r reminder.Reminder) (reminder.Reminder, bool) {
	if len(c.releases) == 0 {
		return r, false
	}
	last := c.releases[0]
	if last.annotated || last.when.After(r.Created) {
		return ReleaseReminder(r, c.name(), c.full, last.name, "", last.when)
	}
	if len(r.Seen) == 0 || slices.Contains(r.Seen, last.name) || r.Seen[0] != NoRelease && !c.has(r.Seen[0]) {
		return r, false
	}
	now := time.Now()
	return happened(r, fmt.Sprintf("%s released %s, seen on %s", r.Trigger().Ref, last.name, day(now)), now), true
}

// pushed is the reminder once the main branch of this clone's remote moves on from where it was when the reminder was
// made, even to commits older than it, or has a commit from after it when that is not known.
func (c checkout) pushed(r reminder.Reminder) (reminder.Reminder, bool) {
	if c.head.full == "" {
		return r, false
	}
	if now, ok := MainReminder(r, c.name(), c.full, c.head.branch, c.head.sha, "", c.head.when); ok || len(r.Seen) != 1 || r.Seen[0] == c.head.full {
		return now, ok
	}
	if commitRE.FindString(r.Seen[0]) != r.Seen[0] {
		return r, false
	}
	if _, err := git(c.dir, "", "merge-base", "--is-ancestor", r.Seen[0], c.head.full); err != nil {
		return r, false
	}
	now := time.Now()
	return happened(r, fmt.Sprintf("%s got new commits on %s up to %s, seen on %s", r.Trigger().Ref, c.head.branch, c.head.sha, day(now)), now), true
}
