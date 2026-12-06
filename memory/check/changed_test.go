package check

import (
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/17tayyy/wong/memory/note"
)

func TestCheckFindsASourceThatChangedAfterTheNoteWasVerified(t *testing.T) {
	f := newFixture(t)
	write(t, filepath.Join(f.repo, "app/models.py"), "class Membership:\n    plan: str\n")
	run(t, f.repo, "add", ".")
	commitAt(t, f.repo, "2026-10-20T12:00:00Z", "add plan")
	sourced := func(rel, verified string) {
		t.Helper()
		v := ""
		if verified != "" {
			v = "verified: " + verified + "\n"
		}
		write(t, filepath.Join(f.brain, rel), "---\nname: "+strings.TrimSuffix(filepath.Base(rel), ".md")+"\ndescription: d\nkind: pitfall\n"+
			"scope: project:acme\nsources:\n  - file:acme-api/app/models.py\n  - file:acme-api/docs/guide.md\n"+v+"---\nBody.\n")
	}
	sourced("projects/acme/before.md", "2026-10-10")
	sourced("projects/acme/after.md", "2026-10-25")

	rep, err := Run(t.Context(), f.options(nil))
	if err != nil {
		t.Fatal(err)
	}
	var changed []Finding
	for _, x := range rep.Findings {
		if x.Changed() {
			changed = append(changed, x)
		}
	}
	want := Finding{"projects/acme/before.md", Review, "acme-api/app/models.py", "changed on 2026-10-20, after the note was last verified on 2026-10-10"}
	if len(changed) != 1 || changed[0] != want {
		t.Errorf("findings on changed sources: %+v, want only %+v", changed, want)
	}
}

func TestCacheMarksANoteWhoseSourceChanged(t *testing.T) {
	f := newFixture(t)
	path := filepath.Join(t.TempDir(), "changed.json")
	n := &note.Note{Sources: []string{"file:acme-api/app/models.py", "file:acme-api/docs/", "file:other/app/x.py", "linear:ENG-1"},
		Verified: date("2026-07-20")}
	dirs := map[string]string{"acme-api": f.repo}

	c := OpenCache(path)
	got := Mark(c.Changes(n.Sources, dirs, "", Since(n, time.Time{})))
	if want := "to review: acme-api/app/models.py changed on 2026-08-01, acme-api/docs changed on 2026-08-01"; got != want {
		t.Errorf("mark = %q, want %q", got, want)
	}
	if err := c.Save(); err != nil {
		t.Fatal(err)
	}

	run(t, f.repo, "rm", "-q", "docs/guide.md")
	commitAt(t, f.repo, "2026-10-05T12:00:00Z", "drop the guide")
	n.Verified = date("2026-09-01")
	again := OpenCache(path)
	if got := Mark(again.Changes(n.Sources, dirs, "", Since(n, time.Time{}))); got != "to review: acme-api/docs was deleted on 2026-10-05" {
		t.Errorf("after a new commit the cache did not look again: %q", got)
	}
	if len(again.repos) != 1 || len(again.repos[f.repo+"\x00"].Files) != 2 {
		t.Errorf("the cache keeps %+v", again.repos)
	}
	if got := Mark(again.Changes(n.Sources, dirs, "", time.Time{})); got != "" {
		t.Errorf("a note with no date is marked: %q", got)
	}
}
