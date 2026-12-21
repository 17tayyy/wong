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
			if when, ok := c.releasedFor(r); ok {
				now, happened = ReleaseReminder(r, c.name(), c.full, c.release.name, "", when)
			} else if c.head.sha != "" {
				now, happened = MainReminder(r, c.name(), c.full, c.head.branch, c.head.sha, "", c.head.when)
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

// LatestRelease is the newest v* tag of the repo a release: trigger names, for the reminder to know the next one from
// it: NoRelease when it has none yet, and "" for any other trigger or when no repo of this computer is that one.
func LatestRelease(all map[string][]string, when string) string {
	t, err := reminder.ParseTrigger(when)
	if err != nil || t.Kind != reminder.Release {
		return ""
	}
	for _, c := range openCheckouts(all) {
		if t.Of(c.name(), c.full) {
			return cmp.Or(c.release.name, NoRelease)
		}
	}
	return ""
}

// NoRelease is the latest release of a repo that has none.
const NoRelease = "none"

// checkout is a repo of this computer with its GitHub name, if it has one, and its last release and push.
type checkout struct {
	*repo
	full string
}

func (c checkout) name() string { return filepath.Base(c.dir) }

func openCheckouts(all map[string][]string) []checkout {
	var out []checkout
	for _, id := range slices.Sorted(maps.Keys(all)) {
		for _, dir := range all[id] {
			if _, err := os.Stat(filepath.Join(dir, ".git")); err != nil {
				continue
			}
			c := checkout{repo: &repo{dir: dir}}
			c.readDeploys()
			if url, err := git(dir, "", "remote", "get-url", "origin"); err == nil {
				c.full, _ = repos.GitHubRepo(url)
			}
			out = append(out, c)
		}
	}
	return out
}

// releasedFor is when the repo's newest release came out for a reminder that waits for one. A lightweight tag carries
// its commit's date, which may be from before the reminder, so another tag than the one it was made with is a new one.
func (c checkout) releasedFor(r reminder.Reminder) (time.Time, bool) {
	if !r.Waits(reminder.Release) || c.release.name == "" {
		return time.Time{}, false
	}
	if when := c.release.when; c.release.annotated || r.Seen == "" || r.Seen == c.release.name || when.After(r.Created) {
		return when, true
	}
	return time.Now(), true
}
