package check

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/17tayyy/wong/memory/reminder"
)

type issuesByRef map[string]Issue

func (i issuesByRef) TeamKeys(context.Context) ([]string, error) { return []string{"ENG"}, nil }

func (i issuesByRef) Issues(_ context.Context, refs []string) (map[string]Issue, error) {
	out := map[string]Issue{}
	for _, ref := range refs {
		if issue, ok := i[ref]; ok {
			out[ref] = issue
		}
	}
	return out, nil
}

func remind(t *testing.T, f fixture, when, created string) reminder.Reminder {
	t.Helper()
	r, err := reminder.New("Do what "+when+" leaves", "acme", "", when, reminder.ByUser, date(created))
	if err != nil {
		t.Fatal(err)
	}
	r.Seen = Seen(f.options(nil).Repos, when)
	if err := reminder.Save(f.brain, r); err != nil {
		t.Fatal(err)
	}
	return r
}

func stateOf(t *testing.T, opts Options, id string) (string, string) {
	t.Helper()
	left, err := Reminders(context.Background(), opts)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	for _, r := range left {
		if r.ID == id {
			return r.State(now), r.Note(now)
		}
	}
	t.Fatalf("no reminder %s in %+v", id, left)
	return "", ""
}

func TestAnIssueThatClosesMakesItsReminderDue(t *testing.T) {
	f := newFixture(t)
	closed := date("2026-12-10")
	opts := f.options(issuesByRef{
		"ENG-15": {"ENG-15", "Done", "completed", closed}, "ENG-16": {"ENG-16", "Canceled", "canceled", closed}, "ENG-17": {"ENG-17", "In Progress", "started", time.Time{}},
	})
	opts.GitHub = issuesByRef{
		"acme/acme-api#15": {"acme/acme-api#15", "closed as completed", "completed", closed},
		"acme/acme-api#16": {"acme/acme-api#16", "open", "started", time.Time{}},
	}
	for when, want := range map[string]string{
		"issue:ENG-15":           "ENG-15 was completed on 2026-12-10 (Done)",
		"issue:ENG-16":           "ENG-16 was canceled, not completed, on 2026-12-10 (Canceled)",
		"issue:acme/acme-api#15": "acme/acme-api#15 was completed on 2026-12-10 (closed as completed)",
	} {
		r := remind(t, f, when, "2026-12-01")
		if state, why := stateOf(t, opts, r.ID); state != reminder.Due || why != want {
			t.Errorf("%s: %s, %q", when, state, why)
		}
		if state, _ := stateOf(t, f.options(nil), r.ID); state != reminder.Due {
			t.Errorf("%s: the brain did not keep that it came due", when)
		}
	}
	for _, when := range []string{"issue:ENG-17", "issue:acme/acme-api#16"} {
		if state, _ := stateOf(t, opts, remind(t, f, when, "2026-12-01").ID); state != reminder.Open {
			t.Errorf("%s: %s while the issue is open", when, state)
		}
	}
}

func TestTheNextReleaseMakesItsReminderDue(t *testing.T) {
	f := newFixture(t)
	run(t, f.repo, "tag", "v1.0.0", f.initial)
	r := remind(t, f, "release:acme-api", "2026-12-01")
	if state, _ := stateOf(t, f.options(nil), r.ID); r.Seen != "v1.0.0" || state != reminder.Open {
		t.Fatalf("before the release: %s, seen %q", state, r.Seen)
	}

	run(t, f.repo, "tag", "v1.1.0", f.deleted)

	if state, why := stateOf(t, f.options(nil), r.ID); state != reminder.Due || why != "acme-api released v1.1.0, seen on "+day(time.Now()) {
		t.Errorf("a lightweight tag on an older commit: %s, %q", state, why)
	}
}

func TestAnAnnotatedReleaseCountsByItsDate(t *testing.T) {
	f := newFixture(t)
	r := remind(t, f, "release:acme-api", "2026-12-01")
	t.Setenv("GIT_COMMITTER_DATE", "2026-11-20T12:00:00Z")
	run(t, f.repo, "tag", "-a", "-m", "x", "v1.0.0")
	if state, why := stateOf(t, f.options(nil), r.ID); state != reminder.Open {
		t.Errorf("a release from before the reminder, fetched later, made it due: %q", why)
	}
	t.Setenv("GIT_COMMITTER_DATE", "2026-12-05T12:00:00Z")
	run(t, f.repo, "tag", "-a", "-m", "x", "v1.1.0")
	if state, why := stateOf(t, f.options(nil), r.ID); state != reminder.Due || why != "acme-api released v1.1.0 on 2026-12-05" {
		t.Errorf("after the release: %s, %q", state, why)
	}
}

func TestAPushToMainMakesItsReminderDue(t *testing.T) {
	f := newFixture(t)
	r := remind(t, f, "main:acme-api", "2026-09-20")
	if state, why := stateOf(t, f.options(nil), r.ID); state != reminder.Open {
		t.Fatalf("before the push: %s, %q", state, why)
	}

	run(t, f.repo, "push", "-q", "origin", "main")

	if state, why := stateOf(t, f.options(nil), r.ID); state != reminder.Due || !strings.Contains(why, "acme-api got new commits on main up to "+f.unpushed) {
		t.Errorf("after the push: %s, %q", state, why)
	}
}

func TestAPushOfACommitOlderThanTheReminderMakesItDue(t *testing.T) {
	f := newFixture(t)
	r := remind(t, f, "main:acme-api", "2026-12-01")
	if state, why := stateOf(t, f.options(nil), r.ID); state != reminder.Open || r.Seen != run(t, f.repo, "rev-parse", "origin/main") {
		t.Fatalf("before the push: %s, %q, seen %q", state, why, r.Seen)
	}

	run(t, f.repo, "push", "-q", "origin", "main")

	if state, why := stateOf(t, f.options(nil), r.ID); state != reminder.Due || why != "acme-api got new commits on main up to "+f.unpushed+", seen on "+day(time.Now()) {
		t.Errorf("after the push: %s, %q", state, why)
	}
}

func TestACloneThatIsBehindMakesNoReminderDue(t *testing.T) {
	f := newFixture(t)
	run(t, f.repo, "tag", "v1.1.0", f.initial)
	run(t, f.repo, "push", "-q", "origin", "v1.1.0")
	behind := filepath.Join(t.TempDir(), "acme-api")
	run(t, f.brain[:len(f.brain)-len("brain")], "clone", "-q", "-b", "main", "origin.git", behind)
	run(t, f.repo, "tag", "v1.2.0", f.deleted)
	run(t, f.repo, "push", "-q", "origin", "main", "v1.2.0")
	release, main := remind(t, f, "release:acme-api", "2026-12-01"), remind(t, f, "main:acme-api", "2026-12-01")
	if release.Seen != "v1.2.0" {
		t.Fatalf("made with %q", release.Seen)
	}
	there := f.options(nil)
	there.Repos = map[string][]string{"acme": {behind}}

	for _, r := range []reminder.Reminder{release, main} {
		if state, why := stateOf(t, there, r.ID); state != reminder.Open {
			t.Errorf("%s in a clone that is behind: %s, %q", r.When, state, why)
		}
	}
	both := map[string][]string{"acme": {behind, f.repo}}
	if tag, sha := Seen(both, "release:acme-api"), Seen(both, "main:acme-api"); tag != "v1.2.0" || sha != main.Seen {
		t.Errorf("of two clones, a reminder is made with the one that is behind: %s, %s", tag, sha)
	}
	run(t, behind, "fetch", "-q", "--tags", "origin")
	for _, r := range []reminder.Reminder{release, main} {
		if state, why := stateOf(t, there, r.ID); state != reminder.Open {
			t.Errorf("%s once the clone catches up: %s, %q", r.When, state, why)
		}
	}
	run(t, f.repo, "tag", "v1.3.0", f.unpushed)
	run(t, f.repo, "push", "-q", "origin", "v1.3.0")
	run(t, behind, "fetch", "-q", "--tags", "origin")
	if state, why := stateOf(t, there, release.ID); state != reminder.Due || why != "acme-api released v1.3.0, seen on "+day(time.Now()) {
		t.Errorf("the next release, on a commit older than the reminder: %s, %q", state, why)
	}
}

func TestOfTwoReleasesOnOneCommitTheHigherIsTheNewer(t *testing.T) {
	f := newFixture(t)
	run(t, f.repo, "tag", "v1.9.0-rc1", f.initial)
	r := remind(t, f, "release:acme-api", "2026-12-01")
	run(t, f.repo, "tag", "v1.9.0", f.initial)
	if state, why := stateOf(t, f.options(nil), r.ID); r.Seen != "v1.9.0-rc1" || state != reminder.Due || !strings.Contains(why, "released v1.9.0,") {
		t.Errorf("made with %q: %s, %q", r.Seen, state, why)
	}
	r = remind(t, f, "release:acme-api", "2026-12-01")
	run(t, f.repo, "tag", "v1.10.0", f.initial)
	if state, why := stateOf(t, f.options(nil), r.ID); r.Seen != "v1.9.0" || state != reminder.Due || !strings.Contains(why, "released v1.10.0,") {
		t.Errorf("made with %q: %s, %q", r.Seen, state, why)
	}
}

type brokenReader struct{}

func (brokenReader) Issues(context.Context, []string) (map[string]Issue, error) {
	return nil, errors.New("offline")
}

func TestRemindersComeWithoutWhatCouldNotBeRead(t *testing.T) {
	f := newFixture(t)
	remind(t, f, "", "2026-12-01")
	remind(t, f, "issue:acme/acme-api#15", "2026-12-02")
	remind(t, f, "issue:ENG-15", "2026-12-03")
	opts := f.options(nil)
	opts.GitHub = brokenReader{}

	left, err := Reminders(context.Background(), opts)

	if err == nil || !strings.Contains(err.Error(), "offline") || !strings.Contains(err.Error(), "no Linear key") || len(left) != 3 || left[0].State(time.Now()) != reminder.Due {
		t.Errorf("left = %+v, %v", left, err)
	}
}
