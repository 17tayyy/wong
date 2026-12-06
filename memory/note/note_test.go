package note

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

const claudeNote = `---
name: project-billing-migration
description: "Billing migration"
metadata:
  node_type: memory
  type: project
  originSessionId: 0b5c7e2a-3f41-4d8e-9a6b-1c2d3e4f5a6b
---

Billing migration implemented in acme-api.
`

const legacyNote = `---
name: Project overview
description: FastAPI shop app
type: project
originSessionId: 7d1e9f20-6a3b-4c5d-8e7f-90a1b2c3d4e5
---
FastAPI app for an online shop.
`

const wongNote = `---
name: eng-76-paused
description: ENG-76 is paused until the app review passes
metadata:
  type: project # kept by wong
kind: decision
scope: project:acme
visibility: local
sources:
  - linear:ENG-76
  - file:acme-api/app/payments/client.py
verified: 2026-10-27
---
Body.
`

func mustParse(t *testing.T, text string) *Note {
	t.Helper()
	n, err := Parse([]byte(text))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	return n
}

func mustMarshal(t *testing.T, n *Note) string {
	t.Helper()
	data, err := n.Marshal()
	if err != nil {
		t.Fatalf("Marshal: %v", err)
	}
	return string(data)
}

func extraKeys(n *Note) []string {
	var keys []string
	for i := 0; i < len(n.Extra); i += 2 {
		keys = append(keys, n.Extra[i].Value)
	}
	return keys
}

func TestParseClaudeCodeNoteWithoutWongFields(t *testing.T) {
	n := mustParse(t, claudeNote)

	if n.Name != "project-billing-migration" || n.Description != "Billing migration" {
		t.Errorf("name, description = %q, %q", n.Name, n.Description)
	}
	if got := n.ClaudeType(); got != "project" {
		t.Errorf("ClaudeType() = %q", got)
	}
	if want := "\nBilling migration implemented in acme-api.\n"; n.Body != want {
		t.Errorf("Body = %q", n.Body)
	}
	if n.Kind != "" || n.Scope != "" || n.Sources != nil || !n.Verified.IsZero() {
		t.Errorf("wong fields set: %+v", n)
	}
}

func TestModified(t *testing.T) {
	n := mustParse(t, strings.Replace(claudeNote, "  type: project\n", "  type: project\n  modified: 2026-07-29T22:03:47.507Z\n", 1))

	if want := time.Date(2026, 7, 29, 22, 3, 47, 507e6, time.UTC); !n.Modified().Equal(want) {
		t.Errorf("Modified() = %v", n.Modified())
	}
	if got := mustParse(t, claudeNote).Modified(); !got.IsZero() {
		t.Errorf("Modified() without the field = %v", got)
	}
}

func TestNew(t *testing.T) {
	n := New("move-billing", "Decided to move billing to Stripe", Decision, "project:acme", "\nBody.\n")
	got := mustMarshal(t, n)

	want := "---\nname: move-billing\ndescription: Decided to move billing to Stripe\nmetadata:\n  type: project\n" +
		"kind: decision\nscope: project:acme\n---\n\nBody.\n"
	if got != want {
		t.Errorf("Marshal() =\n%s\nwant\n%s", got, want)
	}
	if again := mustParse(t, got); again.ClaudeType() != "project" || again.Kind != Decision {
		t.Errorf("round trip = %+v", again)
	}
	if _, err := ParseKind("feedback"); err == nil {
		t.Error("ParseKind accepted Claude Code's type instead of a kind")
	}
}

func TestParseLegacyTopLevelType(t *testing.T) {
	n := mustParse(t, legacyNote)

	if got := extraKeys(n); !slices.Equal(got, []string{"type", "originSessionId"}) {
		t.Errorf("extra keys = %v", got)
	}
	if got := n.ClaudeType(); got != "project" {
		t.Errorf("ClaudeType() = %q", got)
	}
}

func TestParseWongFields(t *testing.T) {
	n := mustParse(t, wongNote)

	if n.Kind != Decision || n.Scope != "project:acme" || n.Visibility != Local {
		t.Errorf("kind, scope, visibility = %q, %q, %q", n.Kind, n.Scope, n.Visibility)
	}
	wantSources := []string{"linear:ENG-76", "file:acme-api/app/payments/client.py"}
	if !slices.Equal(n.Sources, wantSources) {
		t.Errorf("Sources = %v", n.Sources)
	}
	if want := time.Date(2026, 10, 27, 0, 0, 0, 0, time.UTC); !n.Verified.Equal(want) {
		t.Errorf("Verified = %v", n.Verified)
	}
}

func TestMarshalWongNoteUnchanged(t *testing.T) {
	if got := mustMarshal(t, mustParse(t, wongNote)); got != wongNote {
		t.Errorf("Marshal() =\n%s\nwant\n%s", got, wongNote)
	}
}

func TestMarshalDoesNotAddWongFields(t *testing.T) {
	for _, text := range []string{claudeNote, legacyNote} {
		got := mustMarshal(t, mustParse(t, text))

		for _, key := range []string{"kind:", "scope:", "visibility:", "sources:", "verified:"} {
			if strings.Contains(got, key) {
				t.Errorf("Marshal() added %s\n%s", key, got)
			}
		}
		if again := mustMarshal(t, mustParse(t, got)); again != got {
			t.Errorf("Marshal() is not stable:\n%s\n%s", got, again)
		}
	}
}

func TestMarshalKeepsLongValuesOnOneLine(t *testing.T) {
	long := strings.Repeat("palabra ", 40) + "acción"
	got := mustMarshal(t, &Note{Name: "n", Description: long})

	if !strings.Contains(got, "description: "+long+"\n") {
		t.Errorf("Marshal() =\n%s", got)
	}
}

func TestMarshalQuotesStringsThatLookLikeOtherTypes(t *testing.T) {
	n := &Note{Name: "2026", Description: "true", Sources: []string{"null"}}

	if got := mustParse(t, mustMarshal(t, n)); got.Name != "2026" || got.Description != "true" {
		t.Errorf("round trip = %+v", got)
	}
}

func TestParseQuotedVerifiedDate(t *testing.T) {
	n := mustParse(t, strings.Replace(wongNote, "verified: 2026-10-27", "verified: '2026-10-27'", 1))

	if n.Verified.Format(time.DateOnly) != "2026-10-27" {
		t.Errorf("Verified = %v", n.Verified)
	}
}

func TestParseUnquotedColonInTopLevelValue(t *testing.T) {
	n := mustParse(t, "---\nname: commit-style\n"+
		`description: No trailers: no "Co-Authored-By" \o/`+"\n"+
		"metadata:\n  type: feedback\n---\n")

	if want := `No trailers: no "Co-Authored-By" \o/`; n.Description != want {
		t.Errorf("Description = %q", n.Description)
	}
	if got := n.ClaudeType(); got != "feedback" {
		t.Errorf("ClaudeType() = %q", got)
	}
	if again := mustParse(t, mustMarshal(t, n)); again.Description != n.Description {
		t.Errorf("round trip Description = %q", again.Description)
	}
}

func TestParseRejectsInvalidNotes(t *testing.T) {
	const head = "---\nname: n\ndescription: d\n"
	tests := []struct{ text, err string }{
		{"no frontmatter", "missing frontmatter"},
		{"---\n- a\n---\n", "not a mapping"},
		{"---\nname: [\n---\n", "invalid frontmatter"},
		{"---\ndescription: d\n---\n", "name must be"},
		{"---\nname: n\n---\n", "description must be"},
		{"---\nname: 12\ndescription: d\n---\n", "name must be"},
		{head + "kind: feedback\n---\n", "unknown kind"},
		{head + "scope: acme\n---\n", "scope must be"},
		{head + "scope: project:Acme\n---\n", "scope must be"},
		{head + "sources: linear:ENG-1\n---\n", "sources must be"},
		{head + "sources: [linear:ENG-1, 3]\n---\n", "sources must be"},
		{head + "verified: yesterday\n---\n", "verified must be"},
		{head + "verified: 2026-10-27 10:00:00\n---\n", "verified must be"},
	}
	for _, tt := range tests {
		_, err := Parse([]byte(tt.text))
		if err == nil || !strings.Contains(err.Error(), tt.err) {
			t.Errorf("Parse(%q) error = %v, want %q", tt.text, err, tt.err)
		}
	}
}

func TestLoadReportsPath(t *testing.T) {
	path := filepath.Join(t.TempDir(), "broken.md")
	if err := os.WriteFile(path, []byte("no frontmatter"), 0o644); err != nil {
		t.Fatal(err)
	}

	_, err := Load(path)
	if err == nil || err.Error() != path+": missing frontmatter" {
		t.Errorf("Load() error = %v", err)
	}
}

func TestKeptLocal(t *testing.T) {
	tests := []struct {
		why, text string
		kept      bool
		err       string
	}{
		{"a note in wong's format", wongNote, true, ""},
		{"a note without it", claudeNote, false, ""},
		{"no frontmatter", "Just text.\n", false, ""},
		{"quoted", "---\nname: n\ndescription: d\nvisibility: \"local\"\n---\n", true, ""},
		{"saved on Windows", "\ufeff---\r\nname: n\r\nvisibility: local\r\n---\r\nBody.\r\n", true, ""},
		{"a frontmatter missing its description", "---\nname: n\nvisibility: local\n---\n", true, ""},
		{"a frontmatter that is not YAML", "---\nname: [n\nvisibility: local\n---\n", true, ""},
		{"under metadata, where agents put fields by mistake", "---\nname: n\nmetadata:\n  visibility: local\n---\n", true, ""},
		{"a visibility in the body", "---\nname: n\n---\nvisibility: local\n", false, ""},
		{"a visibility wong does not know", "---\nname: n\nvisibility: private\n---\n", false, `unknown visibility "private"`},
		{"a list", "---\nname: n\nvisibility: [local]\n---\n", false, "visibility must be a string"},
	}
	for _, tt := range tests {
		kept, err := KeptLocal([]byte(tt.text))
		if kept != tt.kept || (err == nil) != (tt.err == "") || (err != nil && !strings.Contains(err.Error(), tt.err)) {
			t.Errorf("%s: KeptLocal = %v, %v; want %v, %q", tt.why, kept, err, tt.kept, tt.err)
		}
	}
}

func TestAppliesTo(t *testing.T) {
	n, err := Parse([]byte("---\nname: a\ndescription: d\napplies_to: [./app/billing/**, \"*.sql\"]\n---\nBody.\n"))
	if err != nil || !slices.Equal(n.AppliesTo, []string{"app/billing/**", "*.sql"}) {
		t.Fatalf("Parse = %v, %v", n, err)
	}
	if out, _ := n.Marshal(); !strings.Contains(string(out), "applies_to: [app/billing/**, '*.sql']\n") {
		t.Errorf("Marshal:\n%s", out)
	}
	if n, err := Parse([]byte("---\nname: a\ndescription: d\napplies_to: docs/*.md\n---\n")); err != nil || !slices.Equal(n.AppliesTo, []string{"docs/*.md"}) {
		t.Errorf("one glob: %v, %v", n, err)
	}
	for _, bad := range []string{"/etc/**", "../other/**", "app/[", "{a: b}"} {
		if _, err := Parse([]byte("---\nname: a\ndescription: d\napplies_to: " + bad + "\n---\n")); err == nil {
			t.Errorf("applies_to %s was taken", bad)
		}
	}
	for _, c := range []struct {
		glob, name string
		want       bool
	}{
		{"app/billing/**", "app/billing/x.py", true},
		{"app/billing/**", "app/billing/a/b/x.py", true},
		{"app/billing/**", "app/billingx/x.py", false},
		{"app/**/*.py", "app/x.py", true},
		{"app/**/*.py", "app/a/b/x.py", true},
		{"app/**/*.py", "app/a/x.go", false},
		{"*.sql", "db/migrations/0001.sql", true},
		{"*.sql", "db/0001.sqlx", false},
		{"docs/*.md", "docs/a/b.md", false},
	} {
		if got := MatchGlob(c.glob, c.name); got != c.want {
			t.Errorf("MatchGlob(%q, %q) = %v", c.glob, c.name, got)
		}
	}
}

func TestSupersedes(t *testing.T) {
	for _, value := range []string{"[old-rate-limits, \"[[Older one]]\"]", "[[old-rate-limits]]", "old-rate-limits"} {
		n, err := Parse([]byte("---\nname: a\ndescription: d\nsupersedes: " + value + "\n---\n"))
		if err != nil || len(n.Supersedes) == 0 || n.Supersedes[0] != "old-rate-limits" {
			t.Errorf("supersedes: %s = %v, %v", value, n, err)
		}
	}
	n, _ := Parse([]byte("---\nname: a\ndescription: d\nkind: decision\nsupersedes: [old-rate-limits, \"[[Older one]]\"]\n---\nBody.\n"))
	if !slices.Equal(n.Supersedes, []string{"old-rate-limits", "Older one"}) {
		t.Errorf("Supersedes = %q", n.Supersedes)
	}
	if out, _ := n.Marshal(); !strings.Contains(string(out), "kind: decision\nsupersedes: [old-rate-limits, Older one]\n") {
		t.Errorf("Marshal:\n%s", out)
	}
	if _, err := Parse([]byte("---\nname: a\ndescription: d\nsupersedes: {a: b}\n---\n")); err == nil {
		t.Error("a map was taken for supersedes")
	}
}

func TestKeys(t *testing.T) {
	src := "---\nname: a\ndescription: d\nkeys: [migration, alembic, \"relation does not exist\"]\n---\n\nBody.\n"
	n, err := Parse([]byte(src))
	if err != nil || !slices.Equal(n.Keys, []string{"migration", "alembic", "relation does not exist"}) {
		t.Fatalf("Keys = %q, %v", n.Keys, err)
	}
	if out, err := n.Marshal(); err != nil || string(out) != strings.Replace(src, `"relation does not exist"`, "relation does not exist", 1) {
		t.Errorf("Marshal = %q, %v", out, err)
	}
	if n, err := Parse([]byte("---\nname: a\ndescription: d\nkeys: alembic\n---\n")); err != nil || !slices.Equal(n.Keys, []string{"alembic"}) {
		t.Errorf("one key alone = %q, %v", n.Keys, err)
	}
	if _, err := Parse([]byte("---\nname: a\ndescription: d\nkeys: [[a, b]]\n---\n")); err == nil {
		t.Error("a list inside keys parsed")
	}
}
