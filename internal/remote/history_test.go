package remote

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/17tayyy/wong/memory/check"
)

func applyAs(t *testing.T, s *Store, machine, path, base, content string) {
	t.Helper()
	up := Upload{Path: path, Base: base}
	if content != "" {
		up.Sha, up.Content = Sha([]byte(content)), []byte(content)
	}
	if _, conflicts, err := s.Apply(machine, []Upload{up}); err != nil || len(conflicts) > 0 {
		t.Fatalf("Apply %s %q: %v, %v", path, content, conflicts, err)
	}
}

func current(t *testing.T, s *Store, path string) string {
	t.Helper()
	files, err := s.Files()
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range files {
		if f.Path == path {
			return string(f.Content)
		}
	}
	return ""
}

func TestUndoAndRestore(t *testing.T) {
	store, _, _, _ := setup(t)
	applyAs(t, store, "desktop", "me/a.md", "", "one")
	applyAs(t, store, "laptop", "me/a.md", Sha([]byte("one")), "two")
	applyAs(t, store, "laptop", "me/b.md", "", "b")

	log, err := store.Log(10, 0)
	if err != nil || len(log) != 3 || log[0].Path != "me/b.md" || log[1].Machine != "laptop" || log[2].Machine != "desktop" {
		t.Fatalf("Log = %+v, %v", log, err)
	}
	if older, _ := store.Log(10, log[0].Seq); len(older) != 2 {
		t.Errorf("Log before %d = %+v", log[0].Seq, older)
	}

	if err := store.Undo(log[2].Seq, "dashboard"); !errors.Is(err, ErrNotLatest) {
		t.Errorf("undoing a replaced change: %v", err)
	}
	if err := store.Undo(log[1].Seq, "dashboard"); err != nil {
		t.Fatal(err)
	}
	if got := current(t, store, "me/a.md"); got != "one" {
		t.Errorf("after undoing the edit a.md = %q", got)
	}
	if err := store.Undo(log[0].Seq, "dashboard"); err != nil {
		t.Fatal(err)
	}
	if got := current(t, store, "me/b.md"); got != "" {
		t.Errorf("undoing the creation left b.md = %q", got)
	}
	history, err := store.History("me/b.md")
	if err != nil || len(history) != 2 || !history[0].Deleted || history[0].Machine != "dashboard" {
		t.Fatalf("History(b) = %+v, %v", history, err)
	}
	if err := store.Undo(history[0].Seq, "dashboard"); err != nil {
		t.Fatal(err)
	}
	if got := current(t, store, "me/b.md"); got != "b" {
		t.Errorf("undoing the deletion gave b.md = %q", got)
	}

	if err := store.Restore(log[1].Seq, Sha([]byte("one")), "dashboard"); err != nil {
		t.Fatal(err)
	}
	if got := current(t, store, "me/a.md"); got != "two" {
		t.Errorf("restored a.md = %q", got)
	}
	if err := store.Restore(log[2].Seq, Sha([]byte("stale base")), "dashboard"); !errors.Is(err, ErrNotLatest) {
		t.Errorf("restoring over a newer version: %v", err)
	}
}

func TestOperationsApplyAndUndoAsAWhole(t *testing.T) {
	store, _, _, _ := setup(t)
	applyAs(t, store, "desktop", "me/old.md", "", "note")
	applyAs(t, store, "desktop", "me/MEMORY.md", "", "- [old](old.md)\n")
	up := func(path, base, content string) Upload {
		u := Upload{Path: path, Base: base}
		if content != "" {
			u.Sha, u.Content = Sha([]byte(content)), []byte(content)
		}
		return u
	}

	conflicts, err := store.ApplyOp("dashboard", NewOp("rename"), []Upload{
		up("me/new.md", "", "note"),
		up("me/old.md", Sha([]byte("note")), ""),
		up("me/MEMORY.md", Sha([]byte("stale")), "- [new](new.md)\n"),
	})
	if err != nil || len(conflicts) != 1 {
		t.Fatalf("ApplyOp with a stale base = %v, %v", conflicts, err)
	}
	if current(t, store, "me/new.md") != "" || current(t, store, "me/old.md") != "note" {
		t.Fatal("a conflicting operation applied part of its changes")
	}

	op := NewOp("rename")
	conflicts, err = store.ApplyOp("dashboard", op, []Upload{
		up("me/new.md", "", "note"),
		up("me/old.md", Sha([]byte("note")), ""),
		up("me/MEMORY.md", Sha([]byte("- [old](old.md)\n")), "- [new](new.md)\n"),
	})
	if err != nil || len(conflicts) > 0 {
		t.Fatalf("ApplyOp = %v, %v", conflicts, err)
	}
	if vs, err := store.Op(op); err != nil || len(vs) != 3 || vs[0].Op != op {
		t.Fatalf("Op = %+v, %v", vs, err)
	}

	undo, err := store.UndoOp(op, "dashboard")
	if err != nil {
		t.Fatal(err)
	}
	if current(t, store, "me/new.md") != "" || current(t, store, "me/old.md") != "note" || current(t, store, "me/MEMORY.md") != "- [old](old.md)\n" {
		t.Error("undoing the operation did not bring every file back")
	}
	if _, err := store.UndoOp(op, "dashboard"); !errors.Is(err, ErrNotLatest) {
		t.Errorf("undoing an operation twice: %v", err)
	}
	if _, err := store.UndoOp(undo, "dashboard"); err != nil || current(t, store, "me/new.md") != "note" {
		t.Errorf("undoing the undo: %v", err)
	}
}

func TestFindingsAreReportedPerMachine(t *testing.T) {
	store, _, desktop, laptop := setup(t)
	stale := check.Finding{Note: "projects/acme/a.md", Severity: check.Stale, Ref: "ENG-15", Message: "Done since 2026-10-20"}
	review := check.Finding{Note: "projects/acme/b.md", Severity: check.Review, Ref: "acme-api/x.go", Message: "not found"}
	ctx := context.Background()

	if err := desktop.client.ReportFindings(ctx, "acme", []check.Finding{stale, review}); err != nil {
		t.Fatal(err)
	}
	if err := laptop.client.ReportFindings(ctx, "acme", []check.Finding{stale}); err != nil {
		t.Fatal(err)
	}
	if got, err := store.Findings("acme"); err != nil || len(got) != 2 || got[0] != stale || got[1] != review {
		t.Fatalf("Findings = %+v, %v", got, err)
	}
	if err := desktop.client.ReportFindings(ctx, "acme", nil); err != nil {
		t.Fatal(err)
	}
	if got, _ := store.Findings("acme"); len(got) != 1 || got[0] != stale {
		t.Errorf("after the desktop's empty report = %+v", got)
	}
	applyAs(t, store, "laptop", "projects/acme/a.md", "", "fixed")
	if got, _ := store.Findings(""); len(got) != 0 {
		t.Errorf("a push of the note kept its findings: %+v", got)
	}
}

func TestWeekCountsWhatChangedWithoutReadingIt(t *testing.T) {
	store, _, _, _ := setup(t)
	applyAs(t, store, "desktop", "me/old.md", "", "old")
	applyAs(t, store, "desktop", "me/gone.md", "", "gone")
	if _, err := store.db.Exec(`UPDATE history SET created_at = ?`, time.Now().AddDate(0, 0, -10).UTC().Format(time.RFC3339)); err != nil {
		t.Fatal(err)
	}
	applyAs(t, store, "laptop", "me/old.md", Sha([]byte("old")), "old, edited")
	applyAs(t, store, "laptop", "me/old.md", Sha([]byte("old, edited")), "old, edited twice")
	applyAs(t, store, "desktop", "me/new.md", "", "new")
	applyAs(t, store, "desktop", "me/gone.md", Sha([]byte("gone")), "")
	applyAs(t, store, "server room", LibrarianDir+"/ab12.json", "", "{}")

	w, err := store.Week(time.Now().AddDate(0, 0, -7))
	if err != nil {
		t.Fatal(err)
	}
	if w.Changes != 4 || w.Files != 3 || w.Added != 1 || w.Removed != 1 || !slices.Equal(w.Machines, []string{"desktop", "laptop"}) || w.Fixed != 0 {
		t.Errorf("Week = %+v", w)
	}
	if w, err := store.Week(time.Now().Add(time.Hour)); err != nil || w.Changes != 0 || len(w.Machines) != 0 {
		t.Errorf("a week with nothing: %+v, %v", w, err)
	}
}
