package check

import (
	"path/filepath"
	"slices"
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
	got := Mark(c.Changes(n, dirs, "", Since(n, time.Time{})))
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
	if got := Mark(again.Changes(n, dirs, "", Since(n, time.Time{}))); got != "to review: acme-api/docs was deleted on 2026-10-05" {
		t.Errorf("after a new commit the cache did not look again: %q", got)
	}
	if len(again.repos) != 1 || len(again.repos[f.repo+"\x00"].Files) != 2 {
		t.Errorf("the cache keeps %+v", again.repos)
	}
	if got := Mark(again.Changes(n, dirs, "", time.Time{})); got != "" {
		t.Errorf("a note with no date is marked: %q", got)
	}
}

const membershipAt = "2026-10-12T12:00:00Z"

const membership = `class Membership:
    def renew(self): ...
    def cancel(self): ...
    def freeze_until(self): ...

class Plan: ...

def audit_log(ctx, name): ...

RATE = 5  # FastAPI and PostgreSQL read it
`

// changedMembership is a repository whose app/models.py renames renew, freeze_until and Plan and drops
// cancel after 2026-10-15.
func changedMembership(t *testing.T) fixture {
	t.Helper()
	f := newFixture(t)
	path := filepath.Join(f.repo, "app/models.py")
	write(t, path, membership)
	run(t, f.repo, "add", ".")
	commitAt(t, f.repo, membershipAt, "memberships")
	write(t, path, strings.NewReplacer("renew", "extend", "    def cancel(self): ...\n", "", "freeze_until", "pause_until", "Plan", "Tier").Replace(membership))
	run(t, f.repo, "add", ".")
	commitAt(t, f.repo, "2026-10-20T12:00:00Z", "extend, and no cancel")
	return f
}

func TestANoteIsToReviewWhenWhatItNamesOfItsSourceChanged(t *testing.T) {
	f := changedMembership(t)
	for name, c := range map[string]struct {
		body, keys string
		want       string
	}{
		"renamed":                 {body: "Call `Membership.renew()` once a year.", want: "changed on 2026-10-20 in lines with `renew`"},
		"deleted":                 {body: "`cancel` keeps the row.", want: "changed on 2026-10-20 in lines with `cancel`"},
		"both":                    {body: "`renew` and `cancel` in `app/models.py`.", want: "changed on 2026-10-20 in lines with `renew` and `cancel`"},
		"by-key":                  {body: "Once a year.", keys: "[yearly, renew]", want: "changed on 2026-10-20 in lines with `renew`"},
		"with-arguments":          {body: "`renew(days=30)` after `audit_log`.", want: "changed on 2026-10-20 in lines with `renew`"},
		"with-a-string":           {body: "`await m.renew(\"a b\", 1)` after `audit_log`.", want: "changed on 2026-10-20 in lines with `renew`"},
		"as-an-argument":          {body: "`Depends(freeze_until)` after `audit_log`.", want: "changed on 2026-10-20 in lines with `freeze_until`"},
		"a-plain-argument":        {body: "`partial(m.cancel, 1)` after `audit_log`.", want: "changed on 2026-10-20 in lines with `cancel`"},
		"after-its-file":          {body: "`app/models.py:cancel` after `audit_log`.", want: "changed on 2026-10-20 in lines with `cancel`"},
		"after-its-file-twice":    {body: "`app/models.py::Membership::renew` after `audit_log`.", want: "changed on 2026-10-20 in lines with `renew`"},
		"after-its-file-a-hash":   {body: "`models.py#freeze_until` after `audit_log`.", want: "changed on 2026-10-20 in lines with `freeze_until`"},
		"in-a-command":            {body: "`grep freeze_until app/models.py` after `audit_log`.", want: "changed on 2026-10-20 in lines with `freeze_until`"},
		"imported":                {body: "`from app.models import Plan` before `audit_log`.", want: "changed on 2026-10-20 in lines with `Plan`"},
		"imported-with-others":    {body: "`from app.models import Membership, Plan` before `audit_log`.", want: "changed on 2026-10-20 in lines with `Plan`"},
		"a-type-between-brackets": {body: "`dict[str, Plan]` in `audit_log`.", want: "changed on 2026-10-20 in lines with `Plan`"},
		"a-type-of-an-argument":   {body: "`audit_log(ctx, p: Plan)` never fails.", want: "changed on 2026-10-20 in lines with `Plan`"},
		"a-type-in-words":         {body: "`raise Plan` in `audit_log`.", want: "changed on 2026-10-20 in lines with `Plan`"},
		"only-its-arguments":      {body: "`Save(ctx, name)` is elsewhere.", want: "changed on 2026-10-20"},
		"only-their-types":        {body: "`Save(ctx context.Context, m Membership)` and `dict[str, Membership]` are elsewhere.", want: "changed on 2026-10-20"},
		"declared":                {body: "`def cancel` after `audit_log`.", want: "changed on 2026-10-20 in lines with `cancel`"},
		"by-key-an-argument":      {body: "`audit_log` first.", keys: "['Depends(freeze_until, 1)']", want: "changed on 2026-10-20 in lines with `freeze_until`"},
		"elsewhere":               {body: "`audit_log()` never fails."},
		"elsewhere-by-key":        {body: "It never fails.", keys: "[RATE]"},
		"part-of-a-word":          {body: "`audit_log` and `new` and `can`."},
		"code-in-prose":           {body: "It runs on FastAPI and calls audit_log.", want: "changed on 2026-10-20"},
		"nothing":                 {body: "Think twice before touching it.", want: "changed on 2026-10-20"},
		"only-the-file":           {body: "See `app/models.py`.", want: "changed on 2026-10-20"},
		"nothing-the-file-has":    {body: "`Invoice` is elsewhere.", want: "changed on 2026-10-20"},
		"nothing-but-any-file's":  {body: "It is on `main`, `true`.", want: "changed on 2026-10-20"},
	} {
		t.Run(name, func(t *testing.T) {
			keys := ""
			if c.keys != "" {
				keys = "keys: " + c.keys + "\n"
			}
			write(t, filepath.Join(f.brain, "projects/acme/n.md"), "---\nname: n\ndescription: d\nkind: pitfall\nscope: project:acme\n"+keys+
				"sources:\n  - file:acme-api/app/models.py\nverified: 2026-10-15\n---\n"+c.body+"\n")
			n, err := note.Load(filepath.Join(f.brain, "projects/acme/n.md"))
			if err != nil {
				t.Fatal(err)
			}

			mark := Mark(OpenCache("").Changes(n, map[string]string{"acme-api": f.repo}, "", Since(n, time.Time{})))
			want := ""
			if c.want != "" {
				want = "to review: acme-api/app/models.py " + c.want
			}
			if mark != want {
				t.Errorf("mark = %q, want %q", mark, want)
			}

			rep, err := Run(t.Context(), f.options(nil))
			if err != nil {
				t.Fatal(err)
			}
			got := ""
			for _, x := range rep.Findings {
				if x.Changed() {
					got += x.Message
				}
			}
			if want = c.want; want != "" {
				want += ", after the note was last verified on 2026-10-15"
			}
			if got != want {
				t.Errorf("finding = %q, want %q", got, want)
			}
		})
	}
}

func TestASourceThatMovedIsToReviewWhateverTheNoteNames(t *testing.T) {
	f := changedMembership(t)
	run(t, f.repo, "mv", "app/models.py", "app/members.py")
	commitAt(t, f.repo, "2026-10-25T12:00:00Z", "move the models")
	for _, body := range []string{"`audit_log` never fails.", "Think twice."} {
		n := &note.Note{Body: body, Sources: []string{"file:acme-api/app/models.py"}, Verified: date("2026-10-21")}
		got := Mark(OpenCache("").Changes(n, map[string]string{"acme-api": f.repo}, "", Since(n, time.Time{})))
		if want := "to review: acme-api/app/models.py was deleted on 2026-10-25"; got != want {
			t.Errorf("%s mark = %q, want %q", body, got, want)
		}
	}
}

func TestANoteIsNotToReviewWhenItsSourceIsBackAsItWas(t *testing.T) {
	f := changedMembership(t)
	write(t, filepath.Join(f.repo, "app/models.py"), membership)
	run(t, f.repo, "add", ".")
	commitAt(t, f.repo, "2026-10-25T12:00:00Z", "bring renew back")
	n := &note.Note{Body: "`renew` once a year.", Sources: []string{"file:acme-api/app/models.py"}, Verified: date("2026-10-15")}
	if got := Mark(OpenCache("").Changes(n, map[string]string{"acme-api": f.repo}, "", Since(n, time.Time{}))); got != "" {
		t.Errorf("mark = %q", got)
	}
}

func TestCheckKeepsWhatTheChangesTouchedUntilTheNextCommit(t *testing.T) {
	f := changedMembership(t)
	write(t, filepath.Join(f.brain, "projects/acme/n.md"), "---\nname: n\ndescription: d\nkind: pitfall\nscope: project:acme\n"+
		"sources:\n  - file:acme-api/app/models.py\nverified: 2026-10-15\n---\n`audit_log` never fails.\n")
	kept := func() *cachedRepo {
		t.Helper()
		if _, err := Run(t.Context(), f.options(nil)); err != nil {
			t.Fatal(err)
		}
		r := BrainCache(f.brain).repos[f.repo+"\x00"]
		if r == nil || len(r.Touched) != 1 {
			t.Fatalf("the brain keeps %+v", r)
		}
		return r
	}
	for key, touched := range kept().Touched {
		if touched.Review {
			t.Errorf("%s is to review: %+v", key, touched)
		}
	}

	write(t, filepath.Join(f.repo, "app/models.py"), "class Membership: ...\n")
	run(t, f.repo, "add", ".")
	commitAt(t, f.repo, "2026-10-25T12:00:00Z", "no audit")
	for key, touched := range kept().Touched {
		if !touched.Review || len(touched.Names) != 1 || touched.Names[0] != "audit_log" {
			t.Errorf("after a new commit, %s = %+v", key, touched)
		}
	}
}

func TestANoteIsToReviewWhenAValueItSaysChanged(t *testing.T) {
	f := changedMembership(t)
	write(t, filepath.Join(f.repo, "app/models.py"), strings.ReplaceAll(membership, "RATE = 5", "RATE = 7"))
	run(t, f.repo, "add", ".")
	commitAt(t, f.repo, "2026-10-25T12:00:00Z", "raise the rate")
	for _, span := range []string{"RATE=5", "RATE = 5", "models.RATE"} {
		n := &note.Note{Body: "`" + span + "`, as `audit_log` says.", Sources: []string{"file:acme-api/app/models.py"}, Verified: date("2026-10-15")}
		got := Mark(OpenCache("").Changes(n, map[string]string{"acme-api": f.repo}, "", Since(n, time.Time{})))
		if want := "to review: acme-api/app/models.py changed on 2026-10-25 in lines with `RATE`"; got != want {
			t.Errorf("%s: mark = %q, want %q", span, got, want)
		}
	}
}

func TestANoteIsToReviewWhenAFlagItNamesChanged(t *testing.T) {
	f := newFixture(t)
	path := filepath.Join(f.repo, "app/cli.py")
	write(t, path, "add(\"--timeout\")\nadd(\"--retries\")\n")
	run(t, f.repo, "add", ".")
	commitAt(t, f.repo, "2026-10-12T12:00:00Z", "flags")
	write(t, path, "add(\"--deadline\")\nadd(\"--retries\")\n")
	run(t, f.repo, "add", ".")
	commitAt(t, f.repo, "2026-10-20T12:00:00Z", "deadline")
	for _, span := range []string{"--timeout", "--timeout=30", "acme run --timeout 30"} {
		n := &note.Note{Body: "`" + span + "`, with `--retries`.", Sources: []string{"file:acme-api/app/cli.py"}, Verified: date("2026-10-15")}
		got := Mark(OpenCache("").Changes(n, map[string]string{"acme-api": f.repo}, "", Since(n, time.Time{})))
		if want := "to review: acme-api/app/cli.py changed on 2026-10-20 in lines with `--timeout`"; got != want {
			t.Errorf("%s: mark = %q, want %q", span, got, want)
		}
	}
}

func TestNamesOfASpan(t *testing.T) {
	for span, want := range map[string]struct{ subjects, others string }{
		"renew":                             {"renew", ""},
		"Membership.renew":                  {"renew", "Membership"},
		"renew()":                           {"renew", ""},
		"renew(days=30)":                    {"renew", "days"},
		`renew("a day", force=True)`:        {"renew", "force"},
		`os.getenv("ACME_TOKEN")`:           {"getenv", "ACME_TOKEN"},
		"Depends(get_session)":              {"Depends", "get_session"},
		"Depends(db.session)":               {"Depends", "session"},
		"await m.renew(1)":                  {"renew", ""},
		"useState<string>(\"\")":            {"useState", ""},
		"Mark(c.Changes(n))":                {"Mark", "Changes"},
		"func (c *Cache) Changes(n Note)":   {"Changes", "Cache Note"},
		"Save(ctx context.Context, n Name)": {"Save", "ctx context Context Name"},
		"type Cache struct":                 {"Cache", ""},
		"*Cache":                            {"Cache", ""},
		"[]Change":                          {"Change", ""},
		"Cache{Path: path}":                 {"Cache", "Path path"},
		"<ChatBox>":                         {"ChatBox", ""},
		"dict[str, Membership]":             {"dict", "Membership"},
		"from app.models import Membership": {"Membership", ""},
		"RATE=5":                            {"RATE", ""},
		"RATE = 5":                          {"RATE", ""},
		"RATE: int = 5":                     {"RATE", ""},
		"--timeout=30":                      {"--timeout", ""},
		"a == b":                            {"a == b", ""},
		"verify-acme":                       {"verify-acme", ""},
		"/tasks/{id}/answer":                {"/tasks/{id}/answer", "tasks answer"},
		"api.example.com":                   {"api.example.com", ""},
		"app/models.py":                     {"app/models.py", ""},
		"app/models.py:12-20":               {"app/models.py", ""},
		"app/models.py:renew(days)":         {"app/models.py renew", "days"},
		"app/models.py::Membership::renew":  {"app/models.py renew", "Membership"},
		"app/models.py#renew":               {"app/models.py renew", ""},
		"acme.yaml: brain.max_notes":        {"acme.yaml max_notes", ""},
		"pytest app/models.py -k renew_it":  {"app/models.py renew_it", ""},
		"connection refused by the server":  {"connection refused by the server", ""},
	} {
		got := namesOf(&note.Note{Body: "`" + span + "`"})
		if s := strings.Join(got.subjects, " "); s != want.subjects {
			t.Errorf("%s is about %q, want %q", span, s, want.subjects)
		}
		others := strings.Fields(want.others)
		slices.Sort(others)
		slices.Sort(got.others)
		if !slices.Equal(got.others, others) {
			t.Errorf("%s has %q too, want %q", span, got.others, others)
		}
	}
}

func TestNamesOfANote(t *testing.T) {
	n := &note.Note{Description: "How `Cache.Changes` works", Keys: []string{"slow OpenAPI check, again", "--local", "Run(opts)"},
		Body: "`changed.go:42` has `Mark(changes)`, `nil` and `ok`. Run `git log --first-parent`, not on `main`.\n" +
			"factory.Spent adds sessionCost and head_sha, on FastAPI. The rest is prose."}
	got := namesOf(n)
	if want := []string{"Changes", "changed.go", "Mark", "ok", "--first-parent", "main", "slow OpenAPI check, again", "--local", "Run"}; !slices.Equal(got.subjects, want) {
		t.Errorf("subjects = %q\nwant       %q", got.subjects, want)
	}
	if want := []string{"Cache", "changes", "opts"}; !slices.Equal(got.others, want) {
		t.Errorf("others = %q, want %q", got.others, want)
	}
}

func TestMarkSaysAFewOfTheNamesTouched(t *testing.T) {
	when := date("2026-10-20")
	got := Mark([]Change{{File: "acme-api/a.go", When: when, Names: []string{"A", "B", "C", "D", "E", "F"}}, {File: "acme-api/b.go", When: when, Names: []string{"G"}}})
	want := "to review: acme-api/a.go changed on 2026-10-20 in lines with `A`, `B`, `C`, `D` and 2 more, acme-api/b.go changed on 2026-10-20 in lines with `G`"
	if got != want {
		t.Errorf("mark = %q, want %q", got, want)
	}
}
