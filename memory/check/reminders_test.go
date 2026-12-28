package check

import (
	"cmp"
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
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

// clone is another clone of the fixture's repo, as its remote is now.
func (f fixture) clone(t *testing.T) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "acme-api")
	run(t, filepath.Dir(f.brain), "clone", "-q", "-b", "main", "origin.git", dir)
	return dir
}

func remind(t *testing.T, f fixture, when, created string) reminder.Reminder {
	t.Helper()
	return remindIn(t, f, f.repo, when, created)
}

// remindIn leaves a reminder on a computer whose clone of the repo is in dir.
func remindIn(t *testing.T, f fixture, dir, when, created string) reminder.Reminder {
	t.Helper()
	r, err := reminder.New("Do what "+when+" leaves", "acme", "", when, reminder.ByUser, date(created))
	if err != nil {
		t.Fatal(err)
	}
	if r.Seen, err = Seen(context.Background(), map[string][]string{"acme": {dir}}, when); err != nil {
		t.Fatal(err)
	}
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
	if state, _ := stateOf(t, f.options(nil), r.ID); !slices.Equal(r.Seen, []string{"v1.0.0"}) || state != reminder.Open {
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
	if state, why := stateOf(t, f.options(nil), r.ID); state != reminder.Open || !slices.Equal(r.Seen, []string{run(t, f.repo, "rev-parse", "origin/main")}) {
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
	behind := f.clone(t)
	run(t, f.repo, "tag", "v1.2.0", f.deleted)
	run(t, f.repo, "push", "-q", "origin", "main", "v1.2.0")
	release, main := remind(t, f, "release:acme-api", "2026-12-01"), remind(t, f, "main:acme-api", "2026-12-01")
	if !slices.Equal(release.Seen, []string{"v1.2.0"}) {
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
	for _, r := range []reminder.Reminder{release, main} {
		if seen, err := Seen(context.Background(), both, r.When); err != nil || !slices.Equal(seen, r.Seen) {
			t.Errorf("of two clones, %s is made with the one that is behind: %q, %v", r.When, seen, err)
		}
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

func TestWhatTheRemoteAlreadyHasMakesNoReminderDueOnceFetched(t *testing.T) {
	for _, first := range []string{"", "v1.0.0"} {
		t.Run("the clone's newest release is "+first, func(t *testing.T) {
			f := newFixture(t)
			if first != "" {
				run(t, f.repo, "tag", first, f.initial)
				run(t, f.repo, "push", "-q", "origin", first)
			}
			behind := f.clone(t)
			run(t, f.repo, "tag", "v1.1.0", f.deleted)
			run(t, f.repo, "tag", "v1.2.0", f.deleted)
			run(t, f.repo, "push", "-q", "origin", "main", "v1.1.0", "v1.2.0")
			release, main := remindIn(t, f, behind, "release:acme-api", "2026-12-01"), remindIn(t, f, behind, "main:acme-api", "2026-12-01")
			if want := []string{cmp.Or(first, NoRelease), "v1.1.0", "v1.2.0"}; !slices.Equal(release.Seen, want) {
				t.Errorf("made with %q, want %q", release.Seen, want)
			}
			there := f.options(nil)
			there.Repos = map[string][]string{"acme": {behind}}

			for _, now := range []string{"before", "after"} {
				for _, r := range []reminder.Reminder{release, main} {
					if state, why := stateOf(t, there, r.ID); state != reminder.Open {
						t.Errorf("%s %s its clone fetches what was there: %s, %q", r.When, now, state, why)
					}
				}
				run(t, behind, "fetch", "-q", "--tags", "origin")
			}

			write(t, filepath.Join(f.repo, "app/next.py"), "next\n")
			run(t, f.repo, "add", ".")
			commitAt(t, f.repo, "2026-11-01T12:00:00Z", "next")
			run(t, f.repo, "tag", "v1.3.0")
			run(t, f.repo, "push", "-q", "origin", "main", "v1.3.0")
			run(t, behind, "fetch", "-q", "--tags", "origin")
			if state, why := stateOf(t, there, release.ID); state != reminder.Due || !strings.Contains(why, "acme-api released v1.3.0, seen on ") {
				t.Errorf("after the next release: %s, %q", state, why)
			}
			if state, why := stateOf(t, there, main.ID); state != reminder.Due || !strings.Contains(why, "acme-api got new commits on main up to "+run(t, f.repo, "rev-parse", "--short=7", "HEAD")+", seen on ") {
				t.Errorf("after the next push: %s, %q", state, why)
			}
		})
	}
}

func TestAReminderMadeWithoutACloneCountsFromTheFirstLookAtOne(t *testing.T) {
	f := newFixture(t)
	run(t, f.repo, "tag", "v1.0.0", f.initial)
	run(t, f.repo, "push", "-q", "origin", "v1.0.0")
	clone := f.clone(t)
	run(t, f.repo, "tag", "v1.1.0", f.deleted)
	run(t, f.repo, "push", "-q", "origin", "main", "v1.1.0")
	opts := f.options(nil)
	opts.Repos = map[string][]string{"acme": {clone}}
	release, main := remindIn(t, f, t.TempDir(), "release:acme-api", "2026-12-01"), remindIn(t, f, t.TempDir(), "main:acme-api", "2026-12-01")
	kept := func() map[string][]string {
		left, err := reminder.Load(f.brain, "")
		if err != nil {
			t.Fatal(err)
		}
		seen := map[string][]string{}
		for _, r := range left {
			seen[r.When] = r.Seen
		}
		return seen
	}

	origin := run(t, clone, "remote", "get-url", "origin")
	run(t, clone, "remote", "set-url", "origin", filepath.Join(t.TempDir(), "gone"))
	if left, err := Reminders(context.Background(), opts); err == nil || strings.Count(err.Error(), "the remote of acme-api did not say") != 1 || len(left) != 2 {
		t.Errorf("without its remote: %+v, %v", left, err)
	}
	if seen := kept(); len(seen[release.When]) != 0 || len(seen[main.When]) != 0 {
		t.Errorf("without its remote, the brain keeps %q", seen)
	}

	run(t, clone, "remote", "set-url", "origin", origin)
	for range 2 {
		for _, r := range []reminder.Reminder{release, main} {
			if state, why := stateOf(t, opts, r.ID); state != reminder.Open {
				t.Errorf("%s, for what was there: %s, %q", r.When, state, why)
			}
		}
		if seen := kept(); !slices.Equal(seen[release.When], []string{"v1.0.0", "v1.1.0"}) || !slices.Equal(seen[main.When], []string{run(t, f.repo, "rev-parse", "HEAD")}) {
			t.Errorf("the brain keeps %q", seen)
		}
		run(t, clone, "fetch", "-q", "--tags", "origin")
	}

	write(t, filepath.Join(f.repo, "app/next.py"), "next\n")
	run(t, f.repo, "add", ".")
	commitAt(t, f.repo, "2026-11-01T12:00:00Z", "next")
	run(t, f.repo, "tag", "v1.2.0")
	run(t, f.repo, "push", "-q", "origin", "main", "v1.2.0")
	run(t, clone, "fetch", "-q", "--tags", "origin")
	for r, want := range map[string]string{release.ID: "acme-api released v1.2.0, seen on ", main.ID: "acme-api got new commits on main up to "} {
		if state, why := stateOf(t, opts, r); state != reminder.Due || !strings.Contains(why, want) {
			t.Errorf("after the next one: %s, %q, want %q", state, why, want)
		}
	}
}

func TestAReminderIsMadeWithTheCloneWhenItsRemoteDoesNotAnswer(t *testing.T) {
	f := newFixture(t)
	run(t, f.repo, "tag", "v1.0.0", f.initial)
	want := map[string][]string{"release:acme-api": {"v1.0.0"}, "main:acme-api": {run(t, f.repo, "rev-parse", "origin/main")}}
	t.Setenv("GIT_SSH_COMMAND", "sh -c 'sleep 20'")
	for _, tt := range []struct {
		origin, why string
		hangs       bool
	}{
		{filepath.Join(t.TempDir(), "gone"), "does not appear to be a git repository", false},
		{"ssh://git@acme.invalid/acme-api", "too long", true},
	} {
		run(t, f.repo, "remote", "set-url", "origin", tt.origin)
		for when, want := range want {
			ctx, stop := context.Background(), func() {}
			if tt.hangs {
				ctx, stop = context.WithTimeout(ctx, 200*time.Millisecond)
			}
			start := time.Now()
			seen, err := Seen(ctx, f.options(nil).Repos, when)
			stop()
			if err == nil || !strings.Contains(err.Error(), "the remote of acme-api did not say what it already has: ") || !strings.Contains(err.Error(), tt.why) || !slices.Equal(seen, want) {
				t.Errorf("%s with %s = %q, %v", when, tt.origin, seen, err)
			}
			if took := time.Since(start); took > 15*time.Second {
				t.Errorf("%s waited %s for %s", when, took, tt.origin)
			}
		}
	}
	run(t, f.repo, "remote", "remove", "origin")
	if seen, err := Seen(context.Background(), f.options(nil).Repos, "release:acme-api"); err != nil || !slices.Equal(seen, want["release:acme-api"]) {
		t.Errorf("without a remote = %q, %v", seen, err)
	}
}

func TestAskingARemoteOpensNoPasswordWindow(t *testing.T) {
	f := newFixture(t)
	var asked atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		asked.Add(1)
		w.Header().Set("WWW-Authenticate", `Basic realm="acme"`)
		w.WriteHeader(http.StatusUnauthorized)
	}))
	t.Cleanup(srv.Close)
	t.Setenv("no_proxy", "127.0.0.1")
	run(t, f.repo, "remote", "set-url", "origin", srv.URL+"/acme-api.git")
	dir := t.TempDir()
	window, opened := filepath.Join(dir, "askpass"), filepath.Join(dir, "opened")
	if err := os.WriteFile(window, []byte("#!/bin/sh\necho \"$1\" >>'"+opened+"'\necho x\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, by := range []string{"GIT_ASKPASS", "SSH_ASKPASS", "core.askPass"} {
		t.Run(by, func(t *testing.T) {
			for _, env := range []string{"GIT_ASKPASS", "SSH_ASKPASS"} {
				t.Setenv(env, window)
				if env != by {
					os.Unsetenv(env)
				}
			}
			if by == "core.askPass" {
				run(t, f.repo, "config", by, window)
			}
			asked.Store(0)
			seen, err := Seen(context.Background(), f.options(nil).Repos, "main:acme-api")
			if asked.Load() == 0 || err == nil || !slices.Equal(seen, []string{run(t, f.repo, "rev-parse", "origin/main")}) {
				t.Errorf("Seen = %q, %v, after %d requests", seen, err, asked.Load())
			}
			if what, err := os.ReadFile(opened); err == nil {
				t.Errorf("the user was asked for %s", what)
				os.Remove(opened)
			}
		})
	}

	told := filepath.Join(dir, "told")
	t.Setenv("GIT_SSH_COMMAND", "echo $SSH_ASKPASS_REQUIRE >'"+told+"'; false")
	run(t, f.repo, "remote", "set-url", "origin", "ssh://git@acme.invalid/acme-api")
	if _, err := Seen(context.Background(), f.options(nil).Repos, "main:acme-api"); err == nil {
		t.Error("ssh failed, and nothing says so")
	}
	if data, _ := os.ReadFile(told); string(data) != "never\n" {
		t.Errorf("an ssh command of the user's may open a window: SSH_ASKPASS_REQUIRE=%q", data)
	}
}

func TestOfTwoReleasesOnOneCommitTheHigherIsTheNewer(t *testing.T) {
	f := newFixture(t)
	run(t, f.repo, "tag", "v1.9.0-rc1", f.initial)
	r := remind(t, f, "release:acme-api", "2026-12-01")
	run(t, f.repo, "tag", "v1.9.0", f.initial)
	if state, why := stateOf(t, f.options(nil), r.ID); !slices.Equal(r.Seen, []string{"v1.9.0-rc1"}) || state != reminder.Due || !strings.Contains(why, "released v1.9.0,") {
		t.Errorf("made with %q: %s, %q", r.Seen, state, why)
	}
	r = remind(t, f, "release:acme-api", "2026-12-01")
	run(t, f.repo, "tag", "v1.10.0", f.initial)
	if state, why := stateOf(t, f.options(nil), r.ID); !slices.Equal(r.Seen, []string{"v1.9.0"}) || state != reminder.Due || !strings.Contains(why, "released v1.10.0,") {
		t.Errorf("made with %q: %s, %q", r.Seen, state, why)
	}
}

func TestAnIssueNobodyFindsIsSaid(t *testing.T) {
	f := newFixture(t)
	remind(t, f, "issue:ENG-15", "2026-12-01")
	remind(t, f, "issue:ENG-99", "2026-12-02")

	left, err := Reminders(context.Background(), f.options(issuesByRef{"ENG-15": {"ENG-15", "In Progress", "started", time.Time{}}}))

	if err == nil || err.Error() != "the Linear issues the reminders wait for: ENG-99 not found" || len(left) != 2 {
		t.Errorf("left = %+v, %v", left, err)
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

// meanwhile reads the issues while something else happens to the brain.
type meanwhile struct {
	issuesByRef
	happens func()
}

func (m meanwhile) Issues(ctx context.Context, refs []string) (map[string]Issue, error) {
	m.happens()
	return m.issuesByRef.Issues(ctx, refs)
}

func TestAReminderDoneWhileTheIssuesAreReadStaysDone(t *testing.T) {
	f := newFixture(t)
	closed := issuesByRef{}
	for _, ref := range []string{"ENG-15", "ENG-16", "ENG-17"} {
		closed[ref] = Issue{ref, "Done", "completed", date("2026-12-10")}
	}
	done, gone, still := remind(t, f, "issue:ENG-15", "2026-12-01"), remind(t, f, "issue:ENG-16", "2026-12-02"), remind(t, f, "issue:ENG-17", "2026-12-03")

	left, err := Reminders(context.Background(), f.options(meanwhile{closed, func() {
		if _, err := reminder.Finish(f.brain, done.ID, reminder.BySession("s2"), date("2026-12-11")); err != nil {
			t.Error(err)
		}
		if err := os.Remove(filepath.Join(f.brain, gone.Path())); err != nil {
			t.Error(err)
		}
	}}))

	if err != nil || len(left) != 1 || left[0].ID != still.ID || left[0].State(time.Now()) != reminder.Due {
		t.Errorf("left = %+v, %v", left, err)
	}
	if data, _ := os.ReadFile(filepath.Join(f.brain, done.Path())); !strings.Contains(string(data), "done:\n  by: session s2\n") || !strings.Contains(string(data), "ENG-15 was completed") {
		t.Errorf("the brain keeps %s", data)
	}
	if _, err := os.Stat(filepath.Join(f.brain, gone.Path())); err == nil {
		t.Error("a reminder that was deleted came back")
	}
}

func TestCanReadSaysWhyAnIssueCannotBeRead(t *testing.T) {
	f := newFixture(t)
	some := f.options(issuesByRef{"ENG-15": {"ENG-15", "In Progress", "started", time.Time{}}})
	some.GitHub = brokenReader{}
	for _, tt := range []struct {
		opts       Options
		when, want string
	}{
		{some, "issue:ENG-15", ""},
		{some, "issue:ENG-99", "ENG-99 not found"},
		{some, "issue:acme/acme-api#15", "offline"},
		{f.options(nil), "issue:ENG-15", "there is no Linear key"},
		{f.options(nil), "release:acme-api", ""},
		{f.options(nil), "", ""},
	} {
		if err := CanRead(context.Background(), tt.opts, tt.when); (err == nil) != (tt.want == "") || err != nil && !strings.Contains(err.Error(), tt.want) {
			t.Errorf("%q: %v, want %q", tt.when, err, tt.want)
		}
	}
}
