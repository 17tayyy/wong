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
// for has happened; it keeps in the brain the ones it did for. The error says what could not be looked at, and comes
// with the reminders all the same.
func Reminders(ctx context.Context, opts Options) ([]reminder.Reminder, error) {
	left, err := reminder.Load(opts.Brain, opts.Project)
	errs := []error{err}
	issues := map[string]Issue{}
	for _, from := range []struct {
		name   string
		reader IssueReader
		github bool
	}{{"Linear", opts.Tracker, false}, {"GitHub", opts.GitHub, true}} {
		var refs []string
		for _, r := range left {
			if ref := r.Trigger().Ref; r.Waits(reminder.Issue) && reminder.GitHubIssue(ref) == from.github && !slices.Contains(refs, ref) {
				refs = append(refs, ref)
			}
		}
		if len(refs) == 0 {
			continue
		}
		if from.reader == nil {
			errs = append(errs, fmt.Errorf("the %s issues the reminders wait for: there is no %[1]s key to read them with", from.name))
			continue
		}
		found, err := from.reader.Issues(ctx, refs)
		if err != nil {
			errs = append(errs, fmt.Errorf("the %s issues the reminders wait for: %w", from.name, err))
		}
		maps.Copy(issues, found)
	}
	var checkouts []checkout
	if slices.ContainsFunc(left, func(r reminder.Reminder) bool { return r.Waits(reminder.Release) || r.Waits(reminder.Main) }) {
		checkouts = openCheckouts(opts.Repos)
	}
	for i, r := range left {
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
		if happened {
			left[i] = now
			errs = append(errs, reminder.Save(opts.Brain, now))
		}
	}
	return left, errors.Join(errs...)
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

// Seen is how the repo a reminder waits for stands now on this computer, for the reminder to know what comes after it:
// the newest v* tag for a release: trigger, NoRelease when it has none yet, and the last commit of its main branch for
// a main: one, as the clone that is furthest ahead has it; "" for any other trigger, or when no repo of this computer is
// that one.
func Seen(all map[string][]string, when string) string {
	t, err := reminder.ParseTrigger(when)
	if err != nil || t.Kind != reminder.Release && t.Kind != reminder.Main {
		return ""
	}
	seen, latest := "", time.Time{}
	for _, c := range openCheckouts(all) {
		switch {
		case !t.Of(c.name(), c.full):
		case t.Kind == reminder.Main:
			if c.head.when.After(latest) {
				seen, latest = c.head.full, c.head.when
			}
		case len(c.releases) == 0:
			seen = cmp.Or(seen, NoRelease)
		case c.releases[0].when.After(latest):
			seen, latest = c.releases[0].name, c.releases[0].when
		}
	}
	return seen
}

// NoRelease is the latest release of a repo that has none.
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
// date, which may be from before the reminder: it is new when it comes after the one the reminder was made with, which
// a clone that is behind does not have.
func (c checkout) released(r reminder.Reminder) (reminder.Reminder, bool) {
	if len(c.releases) == 0 {
		return r, false
	}
	last := c.releases[0]
	if last.annotated || last.when.After(r.Created) {
		return ReleaseReminder(r, c.name(), c.full, last.name, "", last.when)
	}
	if r.Seen != NoRelease && slices.IndexFunc(c.releases, func(o release) bool { return o.name == r.Seen }) <= 0 {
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
	if now, ok := MainReminder(r, c.name(), c.full, c.head.branch, c.head.sha, "", c.head.when); ok || r.Seen == "" || r.Seen == c.head.full {
		return now, ok
	}
	if commitRE.FindString(r.Seen) != r.Seen {
		return r, false
	}
	if _, err := git(c.dir, "", "merge-base", "--is-ancestor", r.Seen, c.head.full); err != nil {
		return r, false
	}
	now := time.Now()
	return happened(r, fmt.Sprintf("%s got new commits on %s up to %s, seen on %s", r.Trigger().Ref, c.head.branch, c.head.sha, day(now)), now), true
}
