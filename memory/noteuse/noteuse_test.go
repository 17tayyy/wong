package noteuse

import (
	"encoding/json"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/17tayyy/wong/memory/note"
	"github.com/17tayyy/wong/memory/shelfindex"
)

func near(a, b float64) bool { return math.Abs(a-b) < 1e-6 }

func TestOlderMarksWeighLess(t *testing.T) {
	now := time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)
	p := "projects/demo/a.md"
	marks := []Mark{
		{Task: "t1", At: now, Path: p, Kind: Helped},
		{Task: "t2", At: now.AddDate(0, 0, -7*8), Path: p, Kind: Helped},
		{Task: "t3", At: now.AddDate(0, 0, -7*16), Path: p, Kind: Confused, Why: "old"},
		{Task: "t4", At: now.AddDate(0, 0, -7*4), Path: p, Kind: Confused, Why: "newer"},
	}
	reads := []Read{{At: now, Path: p}}
	u := Of(marks, reads, now, 8)[p]
	if !near(u.Helped, 1.5) || !near(u.Confused, 0.25+math.Pow(0.5, 0.5)) || !near(u.Read, 1) {
		t.Errorf("utility = %+v", u)
	}
	if u.Why != "newer" || u.Task != "t4" {
		t.Errorf("why = %q from %s, want the latest confusion's", u.Why, u.Task)
	}
	if !u.Confuses() {
		t.Error("a confusion four weeks ago, with a half-life of eight, no longer counts")
	}
	if Of(marks[2:3], nil, now, 8)[p].Confuses() {
		t.Error("a confusion two half-lives old still counts")
	}
	if Of(marks[:1], nil, now, 8)[p].Score <= 0 || Of(marks[3:], nil, now, 8)[p].Score >= 0 {
		t.Error("a note that helped does not score above 0, or one that confused below")
	}
}

func TestReadsAloneMakeANoteServe(t *testing.T) {
	now := time.Now().UTC()
	of := Of(nil, []Read{{At: now, Path: "a.md"}, {At: now, Path: "a.md"}, {At: now.AddDate(0, 0, -7*8), Path: "b.md"}}, now, 8)
	if !near(of["a.md"].Read, 2) || !near(of["b.md"].Read, 0.5) || of["a.md"].Score <= of["b.md"].Score || of["b.md"].Score <= 0 {
		t.Errorf("a = %+v, b = %+v", of["a.md"], of["b.md"])
	}
	if got := Ranked(of, func(u *Utility) float64 { return u.Read }); strings.Join(got, " ") != "a.md b.md" {
		t.Errorf("ranked by reads = %v", got)
	}
}

func TestAShownNoteNobodyUsesIsIgnored(t *testing.T) {
	now := time.Now()
	var marks []Mark
	for _, task := range []string{"a", "b", "c"} {
		marks = append(marks, Mark{Task: task, At: now, Path: "x.md", Kind: Shown}, Mark{Task: task, At: now, Path: "y.md", Kind: Shown})
	}
	marks = append(marks, Mark{Task: "c", At: now, Path: "y.md", Kind: Helped})
	of := Of(marks, nil, now, 8)
	if !of["x.md"].Ignored(3) || of["x.md"].Ignored(4) || of["y.md"].Ignored(3) {
		t.Errorf("ignored: x %+v, y %+v", of["x.md"], of["y.md"])
	}
}

func TestUtilitiesNameTheNotesThatConfuse(t *testing.T) {
	now := time.Now()
	of := Of([]Mark{{At: now, Path: "a.md", Kind: Confused, Why: "wrong"}, {At: now, Path: "b.md", Kind: Helped}}, nil, now, 8)
	u := Utilities(of, 0.3)
	if u.Weight != 0.3 || u.Confused["a.md"] != "wrong" || len(u.Confused) != 1 || u.Notes["b.md"] <= 0 || u.Notes["a.md"] >= 0 {
		t.Errorf("utilities = %+v", u)
	}
	if Utilities(of, 0).Weight != 0 {
		t.Error("the search moves notes though its weight is 0")
	}
}

func TestAFindingThatNamesNoNoteRepeatsTheOneItScoresFor(t *testing.T) {
	brain := NewBrain([]File{
		{"projects/demo/pager.md", []byte("---\nname: pager\ndescription: The pager pages once per incident\nkind: pitfall\nsources: [file:api/internal/pager/pager.go]\n---\n\nDeduplicate pages by incident id before sending.\n")},
		{"projects/demo/billing.md", []byte("---\nname: billing\ndescription: Invoices round to cents at the end\nkind: decision\n---\n\nRound once.\n")},
	})
	report, _ := json.Marshal(map[string]any{
		"Received": map[string]any{"block": []string{"projects/demo/pager.md", "projects/demo/billing.md"}},
		"Served":   []any{map[string]any{"path": "projects/demo/billing.md", "verdict": "helped"}, map[string]any{"path": "projects/demo/other.md", "verdict": "helped"}},
		"Rounds": []any{map[string]any{"Number": 1, "Review": map[string]any{"findings": []any{
			map[string]any{"file": "internal/pager/pager.go", "severity": "major", "problem": "The pager sends two pages for one incident", "fix": "deduplicate by incident id"},
			map[string]any{"file": "README.md", "severity": "minor", "problem": "A typo in the title"},
		}}}},
	})
	at := time.Now()
	of := Of(Marks("t1", "/work/api", report, at, brain, 10), nil, at, 8)
	if u := of["projects/demo/pager.md"]; u == nil || u.Repeated < 0.99 || u.Shown < 0.99 {
		t.Errorf("the finding on the pager did not repeat its note: %+v", u)
	}
	if u := of["projects/demo/billing.md"]; u == nil || u.Repeated != 0 || u.Helped < 0.99 {
		t.Errorf("billing: %+v", u)
	}
	if of["projects/demo/other.md"] != nil {
		t.Error("a verdict on a note the task was not given counted")
	}
	for _, m := range Marks("t1", "/work/api", report, at, brain, 500) {
		if m.Kind == Repeated {
			t.Errorf("a finding repeated %s, which it scores below the score asked for", m.Path)
		}
	}
	if Marks("t1", "", []byte(`{}`), at, brain, 10) != nil {
		t.Error("a report without what the task received left marks")
	}
}

func TestOrderIndexListsTheMostReadFirst(t *testing.T) {
	entry := func(name string, kind note.Kind) shelfindex.Entry {
		return shelfindex.Entry{File: name + ".md", Note: note.New(name, "About "+name, kind, "project:acme", "Body.\n")}
	}
	entries := []shelfindex.Entry{entry("ask-first", note.Preference), entry("deploy", note.Project), entry("retries", note.Pitfall), entry("unread", note.Pitfall)}
	index := shelfindex.Build("", entries, 0)
	reads := map[string]float64{"projects/acme/deploy.md": 1, "projects/acme/retries.md": 3, "projects/acme/ask-first.md": 9}
	read := func(p string) float64 { return reads[p] }
	text, core, listed := OrderIndex(index, "projects/acme", entries, read, read, 50, 0)
	if core != 1 || listed != 2 || !strings.Contains(text, "## Most read\n- retries — About retries\n- deploy — About deploy\n") {
		t.Errorf("core %d, listed %d, index =\n%s", core, listed, text)
	}
	if again, _, _ := OrderIndex(text, "projects/acme", entries, read, read, 50, 0); again != text {
		t.Errorf("the same reads ordered the index again =\n%s", again)
	}
	if one, _, listed := OrderIndex(text, "projects/acme", entries, read, read, 1, 0); listed != 1 || strings.Contains(one, "- deploy") {
		t.Errorf("most 1 listed %d =\n%s", listed, one)
	}
}
