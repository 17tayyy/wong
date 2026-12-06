package search

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/17tayyy/wong/memory/note"
	"github.com/17tayyy/wong/memory/product"
)

func TestWords(t *testing.T) {
	for text, want := range map[string][]string{
		"git, CI y la API del MCP":            {"git", "ci", "api", "mcp"},
		"La migración y las migraciones":      {"migr", "migr"},
		"migration migrations migracion":      {"migr", "migr", "migr"},
		"RankNotes reads the notes":           {"rank", "not", "ranknot", "read", "not"},
		"Búsqueda, busqueda":                  {"busqued", "busqued"},
		"the db of the pr is in the 401 page": {"db", "pr", "401", "pag"},
	} {
		if got := Words(text); !slices.Equal(got, want) {
			t.Errorf("Words(%q) = %v, want %v", text, got, want)
		}
	}
}

func TestMentioned(t *testing.T) {
	if got := mentioned("See https://example.com/a/b.go, `internal/x/y.go:12`, acme.yaml and docs/."); fmt.Sprint(got) !=
		"[{internal/x/y.go false} {acme.yaml false} {docs true}]" {
		t.Errorf("mentioned %v", got)
	}
}

func TestPathsOfAQueryScoreAsTheTextsDo(t *testing.T) {
	ix := Notes([]*note.Note{
		{Name: "a", Description: "x", AppliesTo: []string{"backend/search/**"}},
		{Name: "b", Description: "y", Sources: []string{"file:shop/web/app.ts"}},
	})
	if s := ix.Scores(Query{Text: "slow", Paths: []string{"backend/search/query.py"}}); s[0] < 10 || s[1] != 0 {
		t.Errorf("scores %v", s)
	}
	if s := ix.Scores(Query{Text: "web/app.ts breaks"}); s[1] < 10 {
		t.Errorf("a source of another repository's folder did not reach a search with no repository: %v", s)
	}
}

func writeNote(t *testing.T, dir, name, description string) {
	t.Helper()
	content := "---\nname: " + name + "\ndescription: " + description + "\nkind: pitfall\nscope: project:shop\n---\n\nBody.\n"
	if err := os.WriteFile(filepath.Join(dir, name+".md"), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func names(entries []Entry) []string {
	var out []string
	for _, e := range entries {
		out = append(out, e.Name+": "+e.Description)
	}
	return out
}

func TestTheCacheOfAFolderFollowsItsNotes(t *testing.T) {
	brain := t.TempDir()
	dir := filepath.Join(brain, "projects", "shop")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	writeNote(t, dir, "alpha", "first")
	writeNote(t, dir, "beta", "second")
	os.WriteFile(filepath.Join(dir, "MEMORY.md"), []byte("- index\n"), 0o644)
	os.WriteFile(filepath.Join(dir, "broken.md"), []byte("no frontmatter"), 0o644)

	got, err := Folder(brain, "projects/shop")
	if err != nil || strings.Join(names(got), ", ") != "alpha: first, beta: second" {
		t.Fatalf("Folder = %v, %v", names(got), err)
	}
	if ignore, _ := os.ReadFile(filepath.Join(brain, product.StateDir, ".gitignore")); !strings.Contains(string(ignore), "search/") {
		t.Errorf("the cache is not kept out of the brain's git: %q", ignore)
	}

	// A note rewritten with the same size and date is not read again: the cache answers.
	path := filepath.Join(dir, "alpha.md")
	info, _ := os.Stat(path)
	writeNote(t, dir, "alpha", "FIRST")
	os.Chtimes(path, info.ModTime(), info.ModTime())
	if got, _ := Folder(brain, "projects/shop"); strings.Join(names(got), ", ") != "alpha: first, beta: second" {
		t.Errorf("an unchanged note was read again: %v", names(got))
	}

	writeNote(t, dir, "alpha", "changed")
	os.Chtimes(path, time.Now().Add(time.Minute), time.Now().Add(time.Minute))
	os.Remove(filepath.Join(dir, "beta.md"))
	writeNote(t, dir, "gamma", "third")
	if got, _ := Folder(brain, "projects/shop"); strings.Join(names(got), ", ") != "alpha: changed, gamma: third" {
		t.Errorf("the cache did not follow the folder: %v", names(got))
	}
}

func TestAWordBeingTypedFindsTheWordsItBegins(t *testing.T) {
	ix := Notes([]*note.Note{{Name: "servidor-de-acme", Description: "La VM"}, {Name: "otra", Description: "Nada"}})
	if hits := ix.Search(Query{Text: "servi"}); len(hits) != 1 || hits[0].I != 0 {
		t.Errorf("hits %v", hits)
	}
	if hits := ix.Search(Query{Text: "ser"}); len(hits) != 0 {
		t.Errorf("three letters stood for the words they begin: %v", hits)
	}
}
