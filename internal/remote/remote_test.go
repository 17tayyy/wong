package remote

import (
	"bytes"
	"context"
	"io"
	"log/slog"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/17tayyy/wong/memory"
	"github.com/17tayyy/wong/memory/search"
)

type machine struct {
	brain  string
	client *Client
}

func setup(t *testing.T) (*Store, string, machine, machine) {
	t.Helper()
	store, err := Open(filepath.Join(t.TempDir(), "wong.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	srv := httptest.NewServer(Handler(store, slog.New(slog.NewTextHandler(io.Discard, nil)), Webhooks{}))
	t.Cleanup(srv.Close)
	newMachine := func(name string) machine {
		token, err := store.NewToken(name)
		if err != nil {
			t.Fatal(err)
		}
		return machine{brain: t.TempDir(), client: NewClient(srv.URL, token, 5*time.Second)}
	}
	return store, srv.URL, newMachine("desktop"), newMachine("laptop")
}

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

func pull(t *testing.T, m machine) Result {
	t.Helper()
	res, err := Pull(context.Background(), m.client, m.brain)
	if err != nil {
		t.Fatalf("Pull: %v", err)
	}
	return res
}

func push(t *testing.T, m machine) Result {
	t.Helper()
	res, err := Push(context.Background(), m.client, m.brain)
	if err != nil {
		t.Fatalf("Push: %v", err)
	}
	return res
}

func TestSyncBetweenTwoMachines(t *testing.T) {
	_, _, desktop, laptop := setup(t)
	written := time.Date(2026, 7, 29, 22, 3, 47, 0, time.UTC)
	write(t, filepath.Join(desktop.brain, "me/use-uv.md"), "uv\n")
	write(t, filepath.Join(desktop.brain, "projects/acme/a.md"), "a\n")
	write(t, filepath.Join(desktop.brain, ".git/HEAD"), "local only\n")
	write(t, filepath.Join(desktop.brain, ".wong/imported.json"), "{}\n")
	if err := os.Chtimes(filepath.Join(desktop.brain, "projects/acme/a.md"), written, written); err != nil {
		t.Fatal(err)
	}

	if got := push(t, desktop).Pushed; !slices.Equal(got, []string{"me/use-uv.md", "projects/acme/a.md"}) {
		t.Errorf("pushed = %v", got)
	}
	if got := push(t, desktop).Pushed; len(got) != 0 {
		t.Errorf("a second push sent %v", got)
	}

	if got := pull(t, laptop).Updated; len(got) != 2 {
		t.Errorf("laptop updated = %v", got)
	}
	if got := read(t, filepath.Join(laptop.brain, "projects/acme/a.md")); got != "a\n" {
		t.Errorf("laptop a.md = %q", got)
	}
	if info, _ := os.Stat(filepath.Join(laptop.brain, "projects/acme/a.md")); !info.ModTime().Equal(written) {
		t.Errorf("mtime = %v, want %v", info.ModTime(), written)
	}
	if _, err := os.Stat(filepath.Join(laptop.brain, ".git/HEAD")); !os.IsNotExist(err) {
		t.Error(".git was synced")
	}

	write(t, filepath.Join(laptop.brain, "projects/acme/a.md"), "a, edited on the laptop\n")
	write(t, filepath.Join(laptop.brain, "projects/acme/b.md"), "b\n")
	if err := os.Remove(filepath.Join(laptop.brain, "me/use-uv.md")); err != nil {
		t.Fatal(err)
	}
	if got := push(t, laptop).Pushed; !slices.Equal(got, []string{"me/use-uv.md", "projects/acme/a.md", "projects/acme/b.md"}) {
		t.Errorf("laptop pushed = %v", got)
	}

	res := pull(t, desktop)
	if !slices.Equal(res.Updated, []string{"projects/acme/a.md", "projects/acme/b.md"}) || !slices.Equal(res.Deleted, []string{"me/use-uv.md"}) {
		t.Errorf("desktop pull = %+v", res)
	}
	if got := read(t, filepath.Join(desktop.brain, "projects/acme/a.md")); got != "a, edited on the laptop\n" {
		t.Errorf("desktop a.md = %q", got)
	}
	if _, err := os.Stat(filepath.Join(desktop.brain, "me/use-uv.md")); !os.IsNotExist(err) {
		t.Error("the deletion did not reach the desktop")
	}
	if _, err := os.Stat(filepath.Join(desktop.brain, "me")); !os.IsNotExist(err) {
		t.Error("the deletion left an empty folder")
	}
	if _, err := os.Stat(desktop.brain); err != nil {
		t.Errorf("the brain itself went: %v", err)
	}
}

func TestPullAfterOwnPushKeepsLocalEdits(t *testing.T) {
	_, _, desktop, _ := setup(t)
	note := filepath.Join(desktop.brain, "me/a.md")
	write(t, note, "a\n")
	push(t, desktop)
	write(t, note, "edited after the push\n")

	if res := pull(t, desktop); len(res.Conflicts) != 0 || len(res.Updated) != 0 {
		t.Errorf("pull after its own push = %+v", res)
	}
	if got := read(t, note); got != "edited after the push\n" {
		t.Errorf("note = %q", got)
	}
	if got := push(t, desktop).Pushed; !slices.Equal(got, []string{"me/a.md"}) {
		t.Errorf("pushed = %v", got)
	}
}

func TestConflictsAreKeptAndResolved(t *testing.T) {
	for _, keepLocal := range []bool{true, false} {
		_, _, desktop, laptop := setup(t)
		note := "projects/acme/a.md"
		write(t, filepath.Join(desktop.brain, note), "a\n")
		push(t, desktop)
		pull(t, laptop)

		write(t, filepath.Join(desktop.brain, note), "desktop version\n")
		write(t, filepath.Join(laptop.brain, note), "laptop version\n")
		dates := map[string]time.Time{desktop.brain: time.Date(2026, 3, 1, 10, 0, 0, 0, time.UTC), laptop.brain: time.Date(2026, 4, 1, 10, 0, 0, 0, time.UTC)}
		for brain, when := range dates {
			if err := os.Chtimes(filepath.Join(brain, note), when, when); err != nil {
				t.Fatal(err)
			}
		}
		push(t, desktop)

		if got := push(t, laptop).Conflicts; !slices.Equal(got, []string{note}) {
			t.Fatalf("laptop push conflicts = %v", got)
		}
		if got := read(t, filepath.Join(laptop.brain, note)); got != "laptop version\n" {
			t.Errorf("the conflict overwrote the laptop's file: %q", got)
		}
		if got := read(t, filepath.Join(laptop.brain, ".wong/conflicts", note)); got != "desktop version\n" {
			t.Errorf("server copy = %q", got)
		}
		if got := pull(t, laptop).Conflicts; !slices.Equal(got, []string{note}) {
			t.Errorf("laptop pull conflicts = %v", got)
		}
		if got := push(t, laptop).Pushed; len(got) != 0 {
			t.Errorf("a file in conflict was pushed: %v", got)
		}

		if err := Resolve(laptop.brain, note, keepLocal); err != nil {
			t.Fatal(err)
		}
		push(t, laptop)
		pull(t, desktop)
		want, when := "laptop version\n", dates[laptop.brain]
		if !keepLocal {
			want, when = "desktop version\n", dates[desktop.brain]
		}
		for _, m := range []machine{laptop, desktop} {
			if got := read(t, filepath.Join(m.brain, note)); got != want {
				t.Errorf("keepLocal=%v: %s has %q, want %q", keepLocal, m.brain, got, want)
			}
			if info, err := os.Stat(filepath.Join(m.brain, note)); err != nil || !info.ModTime().Equal(when) {
				t.Errorf("keepLocal=%v: in %s the note is dated %v, not %s", keepLocal, m.brain, info.ModTime(), when)
			}
		}
		if _, err := os.Stat(filepath.Join(laptop.brain, ".wong/conflicts", note)); !os.IsNotExist(err) {
			t.Error("the conflict copy was left behind")
		}
		if err := Resolve(laptop.brain, note, true); err == nil {
			t.Error("Resolve() of a note with no conflict succeeded")
		}
	}
}

func TestAVersionOfTheSameSizeAndDateReachesTheSearch(t *testing.T) {
	_, _, desktop, laptop := setup(t)
	const rel = "projects/acme/invoices.md"
	keyed := func(m machine, key string) {
		t.Helper()
		path := filepath.Join(m.brain, rel)
		write(t, path, "---\nname: invoices\ndescription: Where they come from\nkind: reference\nscope: project:acme\nkeys: ["+key+"]\n---\nText.\n")
		when := time.Date(2026, 3, 1, 10, 0, 0, 0, time.UTC)
		if err := os.Chtimes(path, when, when); err != nil {
			t.Fatal(err)
		}
	}
	finds := func(key string) bool {
		t.Helper()
		ranked, err := memory.RankFolder(laptop.brain, "projects/acme", search.Query{Text: key})
		if err != nil || len(ranked) != 1 {
			t.Fatalf("RankFolder: %v, %v", ranked, err)
		}
		return ranked[0].Score > 0
	}
	keyed(desktop, "paid")
	push(t, desktop)
	pull(t, laptop)
	if !finds("paid") {
		t.Fatal("the search does not find the note by its key")
	}

	keyed(desktop, "bill")
	push(t, desktop)
	pull(t, laptop)
	if !finds("bill") || finds("paid") {
		t.Error("after a pull the search goes by the keys the note had")
	}

	keyed(desktop, "debt")
	push(t, desktop)
	keyed(laptop, "fact")
	if err := os.RemoveAll(search.CacheDir(laptop.brain)); err != nil {
		t.Fatal(err)
	}
	if !finds("fact") {
		t.Fatal("the search does not find the note by the laptop's key")
	}
	if got := push(t, laptop).Conflicts; !slices.Equal(got, []string{rel}) {
		t.Fatalf("conflicts = %v", got)
	}
	if err := Resolve(laptop.brain, rel, false); err != nil {
		t.Fatal(err)
	}
	if !finds("debt") || finds("fact") {
		t.Error("once the conflict ends with the server's version the search goes by the keys of the other")
	}
}

func TestTheServerRefusesBadRequests(t *testing.T) {
	_, url, desktop, _ := setup(t)

	resp, err := http.Get(url + "/api/health")
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Errorf("health: %v, %v", resp, err)
	}
	for _, token := range []string{"", "wong_unknown"} {
		c := NewClient(url, token, time.Second)
		if _, _, err := c.Changes(context.Background(), 0); err == nil || !strings.Contains(err.Error(), "401") {
			t.Errorf("token %q: %v", token, err)
		}
	}
	for _, bad := range []Upload{
		{Path: "../etc/passwd", Sha: Sha([]byte("x")), Content: []byte("x")},
		{Path: ".git/config", Sha: Sha([]byte("x")), Content: []byte("x")},
		{Path: "me/a.md", Sha: "not-the-sha", Content: []byte("x")},
	} {
		if _, _, err := desktop.client.Push(context.Background(), []Upload{bad}); err == nil || !strings.Contains(err.Error(), "400") {
			t.Errorf("push %q: %v", bad.Path, err)
		}
	}
}

func TestStoreKeepsEveryVersion(t *testing.T) {
	store, _, _, _ := setup(t)
	for i, content := range []string{"one", "two"} {
		base := ""
		if i > 0 {
			base = Sha([]byte("one"))
		}
		if _, conflicts, err := store.Apply("desktop", []Upload{{Path: "me/a.md", Base: base, Sha: Sha([]byte(content)), Content: []byte(content)}}); err != nil || len(conflicts) != 0 {
			t.Fatalf("Apply %q: %v, %v", content, conflicts, err)
		}
	}
	var versions int
	if err := store.db.QueryRow(`SELECT COUNT(*) FROM history WHERE path = 'me/a.md'`).Scan(&versions); err != nil || versions != 2 {
		t.Errorf("versions = %d, %v", versions, err)
	}
	changes, cursor, err := store.Changes(0)
	if err != nil || len(changes) != 1 || !bytes.Equal(changes[0].Content, []byte("two")) || cursor != 2 {
		t.Errorf("Changes(0) = %+v, %d, %v", changes, cursor, err)
	}
	if changes, cursor, _ := store.Changes(2); len(changes) != 0 || cursor != 2 {
		t.Errorf("Changes(2) = %+v, %d", changes, cursor)
	}
}

func TestObsidianFoldersStayOnTheMachine(t *testing.T) {
	store, _, desktop, _ := setup(t)
	write(t, filepath.Join(desktop.brain, "me/use-uv.md"), "uv\n")
	write(t, filepath.Join(desktop.brain, ".obsidian/workspace.json"), "{}")
	write(t, filepath.Join(desktop.brain, ".trash/old.md"), "old\n")
	push(t, desktop)
	files, err := store.Files()
	if err != nil {
		t.Fatal(err)
	}
	if len(files) != 1 || files[0].Path != "me/use-uv.md" {
		t.Errorf("server files = %v", files)
	}
}

const awsKey = "AKIA" + "Q7XK2M5ZP3NW6RJT"

func serverFiles(t *testing.T, store *Store) map[string]string {
	t.Helper()
	files, err := store.Files()
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]string{}
	for _, f := range files {
		out[f.Path] = string(f.Content)
	}
	return out
}

func TestPushRefusesOnlyTheFilesWithASecret(t *testing.T) {
	store, _, desktop, _ := setup(t)
	write(t, filepath.Join(desktop.brain, "me/use-uv.md"), "uv\n")
	aws := filepath.Join(desktop.brain, "projects/acme/aws.md")
	write(t, aws, "---\nname: aws\ndescription: d\n---\nDeploys run as the ci user:\naws_access_key_id = "+awsKey+"\n")
	write(t, filepath.Join(desktop.brain, "skills/deploy/run.sh"), "#!/bin/sh\nexport AWS_ACCESS_KEY_ID="+awsKey+"\n")
	write(t, filepath.Join(desktop.brain, "me/home.md"), "---\nname: home\ndescription: d\nvisibility: private\n---\nHome.\n")

	res := push(t, desktop)
	if !slices.Equal(res.Pushed, []string{"me/use-uv.md"}) {
		t.Errorf("pushed = %v", res.Pushed)
	}
	want := []Refusal{
		{"me/home.md", `unknown visibility "private": use local to keep the note on this machine, or leave it out`},
		{"projects/acme/aws.md", "it holds what looks like a secret, at line 6 (AWS access key ID): take it out, or set visibility: local to keep the note on this machine"},
		{"skills/deploy/run.sh", "it holds what looks like a secret, at line 2 (AWS access key ID): take it out"},
	}
	if !slices.Equal(res.Refused, want) {
		t.Errorf("refused = %q, want %q", res.Refused, want)
	}
	for _, r := range res.Refused {
		if strings.Contains(r.Reason, awsKey) {
			t.Errorf("the reason for %s holds the secret: %s", r.Path, r.Reason)
		}
	}
	if files := serverFiles(t, store); len(files) != 1 {
		t.Errorf("server files = %v", files)
	}

	write(t, aws, "---\nname: aws\ndescription: d\n---\nDeploys run as the ci user, whose keys are in the vault.\n")
	if res := push(t, desktop); !slices.Equal(res.Pushed, []string{"projects/acme/aws.md"}) || len(res.Refused) != 2 {
		t.Errorf("push once the key is out = %+v", res)
	}
}

func TestNotesKeptLocalStayOnTheMachine(t *testing.T) {
	store, _, desktop, laptop := setup(t)
	shared := func(body string) string { return "---\nname: n\ndescription: d\n---\n" + body + "\n" }
	kept := func(body string) string {
		return "---\nname: n\ndescription: d\nvisibility: local\n---\n" + body + "\n"
	}
	draft, old, plan := "projects/acme/draft.md", "projects/acme/old.md", "projects/acme/plan.md"
	write(t, filepath.Join(desktop.brain, "me/home.md"), kept("The alarm's code, and aws_access_key_id = "+awsKey))
	for _, p := range []string{draft, old, plan} {
		write(t, filepath.Join(desktop.brain, p), shared("Shared."))
	}

	if res := push(t, desktop); !slices.Equal(res.Pushed, []string{draft, old, plan}) || len(res.Refused) != 0 {
		t.Fatalf("first push = %+v", res)
	}
	pull(t, laptop)
	for _, p := range []string{draft, old, plan} {
		write(t, filepath.Join(desktop.brain, p), kept("Mine."))
	}
	if res := push(t, desktop); len(res.Pushed) != 0 || len(res.Refused) != 0 {
		t.Errorf("a push of notes made local = %+v", res)
	}

	write(t, filepath.Join(laptop.brain, plan), shared("The plan, edited on the laptop."))
	if err := os.Remove(filepath.Join(laptop.brain, old)); err != nil {
		t.Fatal(err)
	}
	push(t, laptop)
	if res := pull(t, desktop); len(res.Updated)+len(res.Deleted)+len(res.Conflicts) != 0 {
		t.Errorf("the pull touched notes kept here: %+v", res)
	}
	for _, p := range []string{old, plan} {
		if got := read(t, filepath.Join(desktop.brain, p)); got != kept("Mine.") {
			t.Errorf("%s = %q", p, got)
		}
	}

	if err := os.Remove(filepath.Join(desktop.brain, draft)); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if res := push(t, desktop); len(res.Pushed)+len(res.Conflicts) != 0 {
			t.Errorf("the deletion of a note kept here was pushed: %+v", res)
		}
	}
	want := map[string]string{draft: shared("Shared."), plan: shared("The plan, edited on the laptop.")}
	if files := serverFiles(t, store); !maps.Equal(files, want) {
		t.Errorf("server files = %q, want %q", files, want)
	}
}
