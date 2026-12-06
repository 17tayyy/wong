package memory

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// sampleBrain is a copy of the invented brain in testdata, which the search's cache must not write into.
func sampleBrain(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.CopyFS(dir, os.DirFS(filepath.Join("testdata", "eval", "brain"))); err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestEvalOnTheSampleBrain(t *testing.T) {
	cases, err := ReadEvalCases(filepath.Join("testdata", "eval", "cases.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	results, err := Eval(sampleBrain(t), cases)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range results {
		if r.First != 1 {
			t.Errorf("for %q the first wanted came at %d; the first were %v", r.Case.Text, r.First, r.Top)
		}
	}
	if total := Total(results); total.Found != total.Wanted || total.Cases != 11 || total.MRR != 1 {
		t.Errorf("total %+v", total)
	}
}

func TestEvalScoresWhatItMisses(t *testing.T) {
	dir := t.TempDir()
	cases := filepath.Join(dir, "cases.yaml")
	os.WriteFile(cases, []byte("shelf: demo\ncases:\n  - text: the database migration\n    want: [migraciones-a-mano, deploy-viernes]\n"+
		"  - text: nothing like it at all\n    want: [api-paginacion]\n"), 0o644)
	c, err := ReadEvalCases(cases)
	if err != nil {
		t.Fatal(err)
	}
	results, err := Eval(sampleBrain(t), c)
	if err != nil {
		t.Fatal(err)
	}
	if r := results[0]; r.Found != 1 || r.First != 1 || r.Case.Repo != "demo" {
		t.Errorf("first case %+v", r)
	}
	if r := results[1]; r.Found != 0 || r.First != 0 {
		t.Errorf("second case %+v", r)
	}
	if total := Total(results); total.Found != 1 || total.Wanted != 3 || total.AnyFound != 1 || total.MRR != 0.5 {
		t.Errorf("total %+v", total)
	}

	for content, want := range map[string]string{
		"cases: []\n":                                             "has no cases",
		"cases:\n  - text: x\n    want: [a]\n":                    "not a shelf",
		"shelf: demo\ncases:\n  - text: x\n":                      "add want",
		"shelf: demo\ncases:\n  - want: [a]\n":                    "no text nor paths",
		"shelf: Demo Shelf\ncases:\n  - text: x\n    want: [a]\n": "not a shelf",
	} {
		os.WriteFile(cases, []byte(content), 0o644)
		if _, err := ReadEvalCases(cases); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("for %q the error is %v, not one that says %q", content, err, want)
		}
	}
}
