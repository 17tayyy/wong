package memory

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/17tayyy/wong/memory/note"
	"github.com/17tayyy/wong/memory/search"
)

func TestRankNotesPutsWhatHasToDoWithTheTextFirstAndLeavesTheRestAsTheyCame(t *testing.T) {
	notes := []*note.Note{
		{Name: "logging-levels", Description: "Logs go at info in production"},
		{Name: "metrics-names", Description: "Metrics are named after their service"},
		{Name: "coupon-rounding", Description: "Discounts round down to the cent", Body: "A coupon never takes a cent too many."},
		{Name: "queue-names", Description: "Queues are named after their consumer"},
	}
	got := RankNotes("a coupon takes one cent too many", "shop", notes)
	if len(got) != 4 || got[0].Note.Name != "coupon-rounding" || !got[0].Relevant() {
		t.Fatalf("ranked %v", got)
	}
	for i, want := range []string{"logging-levels", "metrics-names", "queue-names"} {
		if got[i+1].Note.Name != want || got[i+1].Relevant() {
			t.Errorf("the rest are not as they came: %d is %s (%.1f)", i+1, got[i+1].Note.Name, got[i+1].Score)
		}
	}
	if got := RankNotes("translate the footer into Portuguese", "shop", notes); got[0].Note.Name != "logging-levels" || got[0].Relevant() {
		t.Errorf("with nothing in common, the first is %s (%.1f)", got[0].Note.Name, got[0].Score)
	}
}

func TestRankFolderMovesNotesByTheUtilitiesTheServerLastGave(t *testing.T) {
	dir := t.TempDir()
	folder := filepath.Join(dir, "projects", "demo")
	if err := os.MkdirAll(folder, 0o755); err != nil {
		t.Fatal(err)
	}
	for name, desc := range map[string]string{"retry-budget": "Retries share one budget across the workers",
		"retry-backoff": "Retries of the workers share one budget, then back off"} {
		if err := os.WriteFile(filepath.Join(folder, name+".md"), []byte("---\nname: "+name+"\ndescription: "+desc+"\nkind: pitfall\n---\n\nBody.\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	first := func() string {
		r, err := RankFolder(dir, filepath.Join("projects", "demo"), search.Query{Text: "the retries of the workers share one budget"})
		if err != nil || len(r) == 0 {
			t.Fatal(r, err)
		}
		return r[0].Note.Name
	}
	if got := first(); got != "retry-budget" {
		t.Fatalf("first with no utilities: %s", got)
	}
	if err := search.SaveUtilities(dir, search.Utilities{Weight: 0.3, Notes: map[string]float64{
		"projects/demo/retry-backoff.md": 0.8, "projects/demo/retry-budget.md": -0.6}}); err != nil {
		t.Fatal(err)
	}
	if got := first(); got != "retry-backoff" {
		t.Errorf("first with the utilities the server gave: %s", got)
	}
}
