package brain

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/17tayyy/wong/memory/note"
	"github.com/17tayyy/wong/memory/product"
)

func write(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func read(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

// noteText is a preference, which the index of its shelf lists in its core.
func noteText(name, scope string) string {
	return "---\nname: " + name + "\ndescription: about " + name + "\nmetadata:\n  type: feedback\nkind: preference\nscope: " + scope + "\n---\nBody.\n"
}

func newBrain(t *testing.T) string {
	t.Helper()
	brain := t.TempDir()
	write(t, filepath.Join(brain, "me", "use-uv.md"), noteText("use-uv", "global"))
	write(t, filepath.Join(brain, "me", "MEMORY.md"), "- [Use uv](use-uv.md) — uv run\n")
	write(t, filepath.Join(brain, "projects", "acme", "a.md"), noteText("billing-migration", "project:acme"))
	write(t, filepath.Join(brain, "projects", "acme", "orca.md"), noteText("orca", "project:acme"))
	write(t, filepath.Join(brain, "projects", "acme", "MEMORY.md"),
		"# Memory Index\n\n## Work\n- [A](a.md) · [Orca](orca.md) — two notes\n- [Orca alone](orca.md) — again\n")
	write(t, filepath.Join(brain, "projects", "other", "a.md"), noteText("other-a", "project:other"))
	return brain
}

func TestResolve(t *testing.T) {
	brain := newBrain(t)
	tests := map[string]string{
		"projects/acme/a.md": "projects/acme/a.md",
		filepath.Join(brain, "projects", "acme", "orca.md"): "projects/acme/orca.md",
		"billing-migration": "projects/acme/a.md",
		"use-uv":            "me/use-uv.md",
	}
	for ref, want := range tests {
		if got, err := Resolve(brain, ref); err != nil || got != want {
			t.Errorf("Resolve(%q) = %q, %v; want %q", ref, got, err, want)
		}
	}
	for ref, wantErr := range map[string]string{
		"a":                  "matches several notes",
		"nothing":            "no note named",
		"projects/acme/z.md": "no note projects/acme/z.md",
		"/elsewhere/x.md":    "is not in the brain",
	} {
		if _, err := Resolve(brain, ref); err == nil || !strings.Contains(err.Error(), wantErr) {
			t.Errorf("Resolve(%q) error = %v, want %q", ref, err, wantErr)
		}
	}
}

func TestMoveUpdatesScopeAndBothIndexes(t *testing.T) {
	brain := newBrain(t)

	dest, err := Move(brain, "projects/acme/orca.md", "me")
	if err != nil {
		t.Fatal(err)
	}

	if dest != "me/orca.md" {
		t.Errorf("dest = %q", dest)
	}
	if _, err := os.Stat(filepath.Join(brain, "projects", "acme", "orca.md")); !os.IsNotExist(err) {
		t.Errorf("source still there: %v", err)
	}
	if got := read(t, filepath.Join(brain, "me", "orca.md")); !strings.Contains(got, "scope: global\n") {
		t.Errorf("moved note = %s", got)
	}
	if got, want := read(t, filepath.Join(brain, "projects", "acme", "MEMORY.md")), "-->\n## Core\n- billing-migration (a.md) — about billing-migration\n"; !strings.Contains(got, want) || strings.Contains(got, "orca") {
		t.Errorf("acme index = %q, want it to hold %q", got, want)
	}
	if got, want := read(t, filepath.Join(brain, "me", "MEMORY.md")), "-->\n## Core\n- orca — about orca\n- use-uv — about use-uv\n"; !strings.Contains(got, want) {
		t.Errorf("me index = %q, want it to hold %q", got, want)
	}
}

func TestMoveRefusesCollisionsAndBadTargets(t *testing.T) {
	brain := newBrain(t)

	if _, err := Move(brain, "projects/acme/a.md", "other"); err == nil || !strings.Contains(err.Error(), "already exists") {
		t.Errorf("collision: %v", err)
	}
	if _, err := Move(brain, "projects/acme/a.md", "acme"); err == nil || !strings.Contains(err.Error(), "already in") {
		t.Errorf("same folder: %v", err)
	}
	if _, err := Move(brain, "projects/acme/a.md", "Not Valid"); err == nil {
		t.Error("an invalid project id was accepted")
	}
}

func TestWrite(t *testing.T) {
	brain := newBrain(t)
	n := note.New("move-billing", "Decided to move billing to Stripe", note.Decision, "project:acme", "\nBody.\n")

	rel, err := Write(brain, "projects/acme", n)
	if err != nil {
		t.Fatal(err)
	}

	if rel != "projects/acme/move-billing.md" {
		t.Errorf("rel = %q", rel)
	}
	if got := read(t, filepath.Join(brain, rel)); !strings.Contains(got, "kind: decision\n") || !strings.Contains(got, "  type: project\n") {
		t.Errorf("note = %s", got)
	}
	if got := read(t, filepath.Join(brain, "projects", "acme", "MEMORY.md")); !strings.Contains(got, "## Search\n1 more note:") || strings.Contains(got, "move-billing") {
		t.Errorf("index = %q", got)
	}
	if _, err := Write(brain, "projects/acme", n); err == nil || !strings.Contains(err.Error(), "already exists") {
		t.Errorf("second write: %v", err)
	}

	spaced := note.New("Billing: why Stripe", "d", note.Decision, "project:acme", "\nBody.\n")
	if rel, err := Write(brain, "projects/acme", spaced); err != nil || rel != "projects/acme/billing-why-stripe.md" {
		t.Errorf("Write() with a free-form name = %q, %v", rel, err)
	}
}

func TestRemove(t *testing.T) {
	brain := newBrain(t)
	write(t, filepath.Join(brain, "projects", "other", "b.md"), noteText("b", "project:other")+"See [[orca]].\n")

	linkers, err := Remove(brain, "projects/acme/orca.md")
	if err != nil {
		t.Fatal(err)
	}

	if _, err := os.Stat(filepath.Join(brain, "projects", "acme", "orca.md")); !os.IsNotExist(err) {
		t.Errorf("note still there: %v", err)
	}
	if got := read(t, filepath.Join(brain, "projects", "acme", "MEMORY.md")); strings.Contains(got, "orca") {
		t.Errorf("index = %q", got)
	}
	if len(linkers) != 1 || linkers[0] != "projects/other/b.md" {
		t.Errorf("linkers = %v", linkers)
	}
}

func TestWithIndexLine(t *testing.T) {
	n := note.New("deploy-flow", "How Acme ships", note.Project, "project:acme", "")
	index := "# Acme\n- [Deploy](deploy.md) — old words\n- [Api](api.md) · [Deploy](deploy.md)\n"
	want := "# Acme\n- [deploy-flow](deploy-flow.md) — How Acme ships\n- [Api](api.md) · [deploy-flow](deploy-flow.md)\n"
	if got := WithIndexLine(index, "deploy.md", "deploy-flow.md", n); got != want {
		t.Errorf("WithIndexLine = %q", got)
	}
	if got := WithIndexLine("", "deploy.md", "deploy-flow.md", n); got != "- [deploy-flow](deploy-flow.md) — How Acme ships\n" {
		t.Errorf("WithIndexLine on an empty index = %q", got)
	}
	if got := WithoutIndexEntry(want, "deploy-flow.md"); got != "# Acme\n- [Api](api.md)\n" {
		t.Errorf("WithoutIndexEntry = %q", got)
	}
}

func TestArchiveAndBack(t *testing.T) {
	brain := newBrain(t)
	old := filepath.Join(brain, "projects", "acme", "orca.md")
	when := mustStat(t, old).ModTime()

	dest, err := Archive(brain, filepath.Join("projects", "acme", "orca.md"))
	if err != nil || dest != filepath.Join("projects", "acme", "archive", "orca.md") {
		t.Fatalf("Archive = %s, %v", dest, err)
	}
	if !mustStat(t, filepath.Join(brain, dest)).ModTime().Equal(when) {
		t.Error("archiving changed the note's time")
	}
	if index := read(t, filepath.Join(brain, "projects", "acme", "MEMORY.md")); strings.Contains(index, "orca") {
		t.Errorf("the shelf's index still lists the archived note:\n%s", index)
	}
	if index := read(t, filepath.Join(brain, "projects", "acme", "archive", "MEMORY.md")); !strings.Contains(index, "(orca.md)") {
		t.Errorf("the archive's index does not list it:\n%s", index)
	}
	if n := ArchivedIn(brain, filepath.Join("projects", "acme")); n != 1 {
		t.Errorf("ArchivedIn = %d", n)
	}
	if rel, err := Resolve(brain, "orca"); err != nil || rel != dest {
		t.Errorf("Resolve of an archived note = %s, %v", rel, err)
	}
	if _, err := Archive(brain, dest); err == nil {
		t.Error("an archived note was archived again")
	}
	if _, err := Unarchive(brain, filepath.Join("projects", "acme", "a.md")); err == nil {
		t.Error("a live note was brought back from the archive")
	}

	back, err := Unarchive(brain, dest)
	if err != nil || back != filepath.Join("projects", "acme", "orca.md") {
		t.Fatalf("Unarchive = %s, %v", back, err)
	}
	if index := read(t, filepath.Join(brain, "projects", "acme", "MEMORY.md")); !strings.Contains(index, "\n- orca — about orca\n") {
		t.Errorf("the note is not back in its shelf's index:\n%s", index)
	}
	if index := read(t, filepath.Join(brain, "projects", "acme", "archive", "MEMORY.md")); strings.Contains(index, "orca.md") {
		t.Errorf("the archive's index still lists it:\n%s", index)
	}
}

func TestIsArchived(t *testing.T) {
	for rel, want := range map[string]bool{
		"me/archive/a.md":                 true,
		"projects/acme/archive/a.md":      true,
		"projects/archive/a.md":           false,
		"projects/archive/archive/a.md":   true,
		"projects/acme/archive/MEMORY.md": false,
		"projects/acme/a.md":              false,
	} {
		if got := IsArchived(rel); got != want {
			t.Errorf("IsArchived(%q) = %v", rel, got)
		}
	}
}

func mustStat(t *testing.T, path string) os.FileInfo {
	t.Helper()
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	return info
}

func TestIgnoreStateAddsAPatternOnce(t *testing.T) {
	dir := t.TempDir()
	for range 2 {
		if err := IgnoreState(dir, "shown/"); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(dir, product.StateDir, ".gitignore"), []byte("shown/\nlocal*"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := IgnoreState(dir, "local*"); err != nil {
		t.Fatal(err)
	}
	if err := IgnoreState(dir, "other"); err != nil {
		t.Fatal(err)
	}
	if data, _ := os.ReadFile(filepath.Join(dir, product.StateDir, ".gitignore")); string(data) != "shown/\nlocal*\nother\n" {
		t.Errorf(".gitignore = %q", data)
	}
}

func TestTheShelfsIndexIsWrittenFromItsNotesWithoutTheArchivedOnes(t *testing.T) {
	brain := t.TempDir()
	acme := filepath.Join(brain, "projects", "acme")
	write(t, filepath.Join(acme, "retries.md"), "---\nname: retries\ndescription: Charges are not retried\nkind: pitfall\nscope: project:acme\n---\nBody.\n")
	write(t, filepath.Join(acme, "use-uv.md"), "---\nname: use-uv\ndescription: Run Python with uv\nkind: preference\nscope: project:acme\n---\nBody.\n")
	write(t, filepath.Join(acme, "archive", "old.md"), "---\nname: old\ndescription: No longer true\nkind: pitfall\nscope: project:acme\n---\nBody.\n")
	write(t, filepath.Join(acme, "MEMORY.md"), "# Acme\n\nAsk Ana about billing.\n\n## Notes\n- [Retries](retries.md) · [Old](archive/old.md) — by hand\n")
	n := note.New("move-billing", "Decided to move billing to Stripe", note.Decision, "project:acme", "\nBody.\n")
	if _, err := Write(brain, filepath.Join("projects", "acme"), n); err != nil {
		t.Fatal(err)
	}
	want := "# Acme\n\nAsk Ana about billing.\n\n" +
		"<!-- " + product.Name + " writes the rest of this file from the notes, up to 6144 bytes; your own lines go above -->\n" +
		"## Core\n- use-uv — Run Python with uv\n" +
		"## Search\n2 more notes:"
	if got := read(t, filepath.Join(acme, "MEMORY.md")); !strings.HasPrefix(got, want) {
		t.Errorf("index =\n%s\nwant it to start with\n%s", got, want)
	}

	if _, err := Archive(brain, filepath.Join("projects", "acme", "retries.md")); err != nil {
		t.Fatal(err)
	}
	if got, want := read(t, filepath.Join(acme, "MEMORY.md")), strings.Replace(want, "2 more notes:", "1 more note:", 1); !strings.HasPrefix(got, want) {
		t.Errorf("index once retries is archived =\n%s\nwant\n%s", got, want)
	}
}

func TestAShelfOfManyNotesKeepsItsIndexSmallWithItsCoreAndTheRestByTag(t *testing.T) {
	brain := t.TempDir()
	acme := filepath.Join(brain, "projects", "acme")
	long := strings.Repeat("a description far longer than an index line should take, ", 3)
	index := ""
	for i := range 300 {
		kind, tag := "project", fmt.Sprintf("topic-%d", i%5)
		if i < 40 {
			kind, tag = []string{"pitfall", "decision", "preference", "reference"}[i%4], "kept"
		}
		name := fmt.Sprintf("note-%03d", i)
		write(t, filepath.Join(acme, name+".md"), "---\nname: "+name+"\ndescription: "+long+"\nkind: "+kind+"\nscope: project:acme\ntags: ["+tag+"]\n---\nBody.\n")
		index += "- [" + name + "](" + name + ".md) — " + long + "\n"
	}
	write(t, filepath.Join(acme, "MEMORY.md"), index)
	n := note.New("note-300", "The last one", note.Project, "project:acme", "\nBody.\n")
	n.Tags = []string{"topic-0"}
	if _, err := Write(brain, filepath.Join("projects", "acme"), n); err != nil {
		t.Fatal(err)
	}
	got := read(t, filepath.Join(acme, "MEMORY.md"))
	if len(got) > 6<<10 || strings.Count(got, "\n") > 200 {
		t.Fatalf("the index takes %d bytes and %d lines:\n%s", len(got), strings.Count(got, "\n"), got)
	}
	for i := range 40 {
		if listed := strings.Contains(got, fmt.Sprintf("\n- note-%03d", i)); listed != (i%4 == 2) {
			t.Errorf("note-%03d, a %s, listed: %v", i, []string{"pitfall", "decision", "preference", "reference"}[i%4], listed)
		}
	}
	if !strings.Contains(got, "The other notes, by tag: topic-0 (53), topic-1 (52)") || !strings.Contains(got, "## Search\n291 more notes:") {
		t.Errorf("the notes that do not fit are not summed up by tag:\n%s", got)
	}
}

func TestWriteRefusesCharactersNobodySees(t *testing.T) {
	dir := t.TempDir()
	n := note.New("ports", "d", note.Reference, "project:acme", "\none\n80\u200b80\n")
	if _, err := Write(dir, "projects/acme", n); err == nil || !strings.Contains(err.Error(), "line 2 of its body holds U+200B") {
		t.Errorf("Write = %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "projects/acme")); !os.IsNotExist(err) {
		t.Errorf("a refused note left something: %v", err)
	}
}

func TestMovingRefusesCharactersNobodySees(t *testing.T) {
	brain := newBrain(t)
	for _, rel := range []string{"projects/acme/ports.md", "projects/acme/archive/hosts.md"} {
		path := filepath.Join(brain, rel)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte("---\nname: n\ndescription: d\n---\nOn 80\u200b80.\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	for what, move := range map[string]func() (string, error){
		"move":      func() (string, error) { return Move(brain, "projects/acme/ports.md", "me") },
		"archive":   func() (string, error) { return Archive(brain, "projects/acme/ports.md") },
		"unarchive": func() (string, error) { return Unarchive(brain, "projects/acme/archive/hosts.md") },
	} {
		if _, err := move(); err == nil || !strings.Contains(err.Error(), "was not moved: line 5 holds U+200B") {
			t.Errorf("%s: %v", what, err)
		}
	}
	for _, rel := range []string{"projects/acme/ports.md", "projects/acme/archive/hosts.md"} {
		if _, err := os.Stat(filepath.Join(brain, rel)); err != nil {
			t.Errorf("a note that was not moved is gone: %v", err)
		}
	}
}
