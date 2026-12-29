package main

import (
	"bytes"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/17tayyy/wong/internal/remote"
	"github.com/17tayyy/wong/memory/note"
	"github.com/17tayyy/wong/memory/repos"
	"github.com/17tayyy/wong/memory/shelfindex"
)

// TestMain lets the test binary stand for claude, from the script librarianClaude leaves on PATH, and for wong when a
// hook runs the librarian apart.
func TestMain(m *testing.M) {
	if dir := os.Getenv("FAKE_CLAUDE"); dir != "" {
		answerAsClaude(dir)
		os.Exit(0)
	}
	if len(os.Args) > 1 && os.Args[1] == "librarian" {
		main()
		os.Exit(0)
	}
	os.Exit(m.Run())
}

// librarianClaude puts on PATH a claude that answers with these keys, by the name of the note, and with a map of one
// subject; it returns the folder where it logs a line for each call.
func librarianClaude(t *testing.T, keys map[string][]string) string {
	t.Helper()
	dir := t.TempDir()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	data, _ := json.Marshal(keys)
	os.WriteFile(filepath.Join(dir, "keys.json"), data, 0o644)
	script := "#!/bin/sh\nFAKE_CLAUDE='" + dir + "' exec '" + self + "' \"$@\"\n"
	if err := os.WriteFile(filepath.Join(dir, "claude"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	return dir
}

func answerAsClaude(dir string) {
	log, _ := os.OpenFile(filepath.Join(dir, "calls.log"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	defer log.Close()
	line, _ := json.Marshal(map[string]any{"args": os.Args[1:], "librarian": os.Getenv("WONG_LIBRARIAN"), "session": os.Getenv("CLAUDECODE")})
	log.Write(append(line, '\n'))
	var in struct {
		Notes []struct {
			ID   int
			Name string
		}
	}
	json.NewDecoder(os.Stdin).Decode(&in)
	args := strings.Join(os.Args, " ")
	var answer string
	switch {
	case strings.Contains(args, "TASK keys"):
		var keys map[string][]string
		data, _ := os.ReadFile(filepath.Join(dir, "keys.json"))
		json.Unmarshal(data, &keys)
		var notes []map[string]any
		for _, n := range in.Notes {
			notes = append(notes, map[string]any{"id": n.ID, "keys": keys[n.Name]})
		}
		out, _ := json.Marshal(map[string]any{"notes": notes})
		answer = string(out)
	case strings.Contains(args, "TASK map"):
		answer = `{"topics":[{"name":"The service","summary":"How it runs","notes":[1,2,3]}]}`
	case strings.Contains(args, "TASK merge"):
		answer = `{"same":true,"keep":1,"why":"they say the same","description":"The orca CLI","body":"Use orca.exe."}`
	default:
		answer = `{"fixed":true,"why":"[[gone]] does not exist","description":"d","body":"See gone."}`
	}
	json.NewEncoder(os.Stdout).Encode(map[string]any{"type": "result", "is_error": false, "result": answer})
}

func claudeCalls(t *testing.T, dir string) []string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(dir, "calls.log"))
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		t.Fatal(err)
	}
	return strings.Split(strings.TrimSpace(string(data)), "\n")
}

func TestTheLibrarianMakesTheSearchFindMore(t *testing.T) {
	brain := noteEnv(t)
	if err := os.CopyFS(brain, os.DirFS("../../memory/testdata/eval/brain")); err != nil {
		t.Fatal(err)
	}
	claude := librarianClaude(t, map[string][]string{
		"api-paginacion":            {"infinite scroll", "duplicated items"},
		"busqueda-de-productos":     {"Elasticsearch", "full text search"},
		"ci-cache-de-pnpm":          {"GitHub Actions slow", "node_modules"},
		"db-pool-agotado":           {"remaining connection slots are reserved", "OperationalError"},
		"deploy-viernes":            {"hotfix", "weekend"},
		"emails-transaccionales":    {"receipt twice", "duplicate email"},
		"logs-sin-datos-personales": {"PII", "GDPR"},
		"migraciones-a-mano":        {"schema changes"},
	})
	cases := "testdata/librarian/cases.yaml"
	before := mustRun(t, "eval", cases)
	did := mustRun(t, "librarian")
	after := mustRun(t, "eval", cases)
	t.Logf("wong eval before:\n%s\nwong librarian:\n%s\nwong eval after:\n%s", before, did, after)
	if strings.Contains(before, "total: 8/8") || !strings.Contains(after, "total: 8/8 of the notes wanted among the first 5 (100%), at least one in 8/8 cases, mean 1/first 1.00") {
		t.Errorf("the search did not go from missing notes to finding them all")
	}
	if n, err := note.Load(filepath.Join(brain, "projects/demo/deploy-viernes.md")); err != nil || !slices.Equal(n.Keys, []string{"deploy", "friday", "hotfix", "weekend"}) {
		t.Errorf("the keys a person wrote did not stay first: %+v, %v", n, err)
	}

	calls := len(claudeCalls(t, claude))
	if out := mustRun(t, "librarian"); !strings.Contains(out, "no note is new or changed") || len(claudeCalls(t, claude)) != calls {
		t.Errorf("a second pass with nothing new ran claude:\n%s", out)
	}
	mustRun(t, "librarian", "--undo")
	if again := mustRun(t, "eval", cases); again != before {
		t.Errorf("after the undo wong eval says\n%s\nand not\n%s", again, before)
	}
}

func TestTheLibrarianRunsClaudeWithNoToolsNorHooks(t *testing.T) {
	noteEnv(t)
	t.Setenv("CLAUDECODE", "1")
	claude := librarianClaude(t, map[string][]string{"orca": {"killer whale"}})
	configure(t, "librarian:\n  model: haiku\n")
	mustRun(t, "librarian")
	calls := claudeCalls(t, claude)
	if len(calls) == 0 {
		t.Fatal("claude was not run")
	}
	for _, call := range calls {
		var c struct {
			Args               []string
			Librarian, Session string
		}
		if err := json.Unmarshal([]byte(call), &c); err != nil {
			t.Fatal(err)
		}
		after := func(flag string) string { return c.Args[slices.Index(c.Args, flag)+1] }
		if c.Args[0] != "-p" || !slices.Contains(c.Args, "--tools") || after("--tools") != "" || !slices.Contains(c.Args, "--strict-mcp-config") ||
			after("--settings") != `{"disableAllHooks":true}` || after("--model") != "haiku" || c.Librarian != "1" || c.Session != "" {
			t.Errorf("claude ran as %s", call)
		}
	}
	t.Setenv("WONG_LIBRARIAN", "1")
	if out, err := runWithInput(t, `{"session_id":"s1","cwd":"/"}`, "hook", "session-start"); err != nil || out != "" {
		t.Errorf("a hook of the librarian's claude answered %q, %v", out, err)
	}
}

func TestProposalsWaitAndTheSessionSaysSo(t *testing.T) {
	brain := noteEnv(t)
	librarianClaude(t, nil)
	start := func() string {
		out, err := runWithInput(t, `{"session_id":"s1","cwd":"`+t.TempDir()+`"}`, "hook", "session-start")
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	if out := start(); strings.Contains(out, "librarian") {
		t.Errorf("with no proposal the session says %q", out)
	}
	broken := filepath.Join(brain, "projects/acme/broken.md")
	was, _ := os.ReadFile(broken)
	if out := mustRun(t, "librarian"); !strings.Contains(out, "1 proposal waits for you, 1 of them new") {
		t.Errorf("the pass says\n%s", out)
	}
	if out := start(); strings.Count(out, "wong librarian: 1 proposal for the notes of the brain waits for the user's decision") != 1 {
		t.Errorf("the session says %q", out)
	}
	out := mustRun(t, "librarian", "--proposals")
	if !strings.Contains(out, "fix projects/acme/broken.md\n") || !strings.Contains(out, "- See [[gone]].\n") || !strings.Contains(out, "+ See gone.\n") {
		t.Errorf("the proposals are\n%s", out)
	}
	if now, _ := os.ReadFile(broken); !bytes.Equal(now, was) {
		t.Errorf("the note changed before the user said so:\n%s", now)
	}
	id := strings.Fields(out)[0]
	if out := mustRun(t, "librarian", "--accept", id); !strings.Contains(out, "accepted "+id+": fix projects/acme/broken.md") {
		t.Errorf("accepting says\n%s", out)
	}
	if now, _ := os.ReadFile(broken); !strings.Contains(string(now), "See gone.") {
		t.Errorf("the note says\n%s", now)
	}
	if out := start(); strings.Contains(out, "librarian") {
		t.Errorf("with none left the session says %q", out)
	}
	mustRun(t, "librarian", "--undo")
	if now, _ := os.ReadFile(broken); !bytes.Equal(now, was) {
		t.Errorf("the undo left\n%s", now)
	}
	if out := mustRun(t, "librarian", "--discard", id); !strings.Contains(out, "discarded "+id) || !strings.Contains(mustRun(t, "librarian", "--proposals"), "no proposal waits") {
		t.Errorf("discarding says\n%s", out)
	}
	if out, err := run(t, "librarian", "--accept", id); err == nil {
		t.Errorf("a discarded proposal was accepted:\n%s", out)
	}
}

func TestTheDailyPassIsOffUntilAsked(t *testing.T) {
	brain := noteEnv(t)
	claude := librarianClaude(t, map[string][]string{"orca": {"killer whale"}})
	start := func() {
		if out, err := runWithInput(t, `{"session_id":"s1","cwd":"`+t.TempDir()+`"}`, "hook", "session-start"); err != nil {
			t.Fatalf("%v\n%s", err, out)
		}
	}
	state, orca := filepath.Join(brain, ".wong/librarian.json"), filepath.Join(brain, "projects/acme/orca.md")
	start()
	time.Sleep(200 * time.Millisecond)
	if _, err := os.Stat(state); !os.IsNotExist(err) || len(claudeCalls(t, claude)) != 0 {
		t.Fatalf("a session ran the librarian without being asked: %v", err)
	}
	configure(t, "librarian:\n  daily: true\n")
	start()
	filled := func() bool {
		data, _ := os.ReadFile(orca)
		_, busy := os.Stat(filepath.Join(brain, ".wong/librarian.lock"))
		return strings.Contains(string(data), "keys: [killer whale]") && os.IsNotExist(busy)
	}
	for range 500 {
		if filled() {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if !filled() {
		t.Fatal("the daily pass filled nothing")
	}
	calls := len(claudeCalls(t, claude))
	os.WriteFile(orca, []byte("---\nname: orca\ndescription: the orca cli\n---\nChanged.\n"), 0o644)
	start()
	time.Sleep(200 * time.Millisecond)
	if n := len(claudeCalls(t, claude)); n != calls {
		t.Errorf("a second session on the same day ran claude %d times more", n-calls)
	}
}

// librarianServer starts a server, and returns with it what joins the machine of the current HOME to it by a name.
func librarianServer(t *testing.T) (srv *httptest.Server, join func(machine string)) {
	t.Helper()
	store, err := remote.Open(filepath.Join(t.TempDir(), "wong.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	srv = httptest.NewServer(remote.Handler(store, slog.New(slog.NewTextHandler(io.Discard, nil)), remote.Webhooks{}))
	t.Cleanup(srv.Close)
	return srv, func(machine string) {
		t.Helper()
		token, err := store.NewToken(machine)
		if err != nil {
			t.Fatal(err)
		}
		if out, err := runWithInput(t, token+"\n", "remote", srv.URL); err != nil {
			t.Fatalf("remote: %v\n%s", err, out)
		}
	}
}

func TestTwoMachinesRunTheLibrarianOnTheSameNotes(t *testing.T) {
	desktop := noteEnv(t)
	if err := os.CopyFS(desktop, os.DirFS("../../memory/testdata/eval/brain")); err != nil {
		t.Fatal(err)
	}
	claude := librarianClaude(t, map[string][]string{"orca": {"killer whale"}, "api-paginacion": {"infinite scroll"}})
	srv, join := librarianServer(t)
	join("desktop")
	mustRun(t, "push")
	desktopHome, laptopHome := os.Getenv("HOME"), t.TempDir()
	on := func(home string) {
		t.Setenv("HOME", home)
		t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	}
	laptop := filepath.Join(laptopHome, ".wong")
	keys := func(brain string) []string {
		n, err := note.Load(filepath.Join(brain, "projects/acme/orca.md"))
		if err != nil {
			t.Fatal(err)
		}
		return n.Keys
	}
	on(laptopHome)
	join("laptop")
	mustRun(t, "pull")

	on(desktopHome)
	mustRun(t, "librarian")
	calls := len(claudeCalls(t, claude))
	on(laptopHome)
	out := mustRun(t, "librarian")
	if n := len(claudeCalls(t, claude)); n != calls || !strings.Contains(out, "no note is new or changed") {
		t.Errorf("the second machine ran claude %d times for what the first had done:\n%s", n-calls, out)
	}
	if st, err := remote.LoadState(laptop); err != nil || len(st.Conflicts) != 0 || !slices.Equal(keys(laptop), []string{"killer whale"}) {
		t.Errorf("the second machine has the keys %q and the conflicts %v, %v", keys(laptop), st.Conflicts, err)
	}

	orca := filepath.Join(laptop, "projects/acme/orca.md")
	data, _ := os.ReadFile(orca)
	os.WriteFile(orca, bytes.Replace(data, []byte("Use orca.exe."), []byte("Use orca-cli.exe."), 1), 0o644)
	os.WriteFile(filepath.Join(claude, "keys.json"), []byte(`{"orca":["terminal"]}`), 0o644)
	mustRun(t, "librarian")
	if got := keys(laptop); !slices.Equal(got, []string{"terminal"}) {
		t.Errorf("the second machine left the keys %q: those of the first machine's librarian are not a person's", got)
	}
	on(desktopHome)
	calls = len(claudeCalls(t, claude))
	mustRun(t, "librarian")
	if st, err := remote.LoadState(desktop); err != nil || len(st.Conflicts) != 0 || !slices.Equal(keys(desktop), []string{"terminal"}) || len(claudeCalls(t, claude)) != calls {
		t.Errorf("back on the first machine: the keys %q, the conflicts %v, %v and %d calls more", keys(desktop), st.Conflicts, err, len(claudeCalls(t, claude))-calls)
	}

	apart := t.TempDir()
	os.MkdirAll(filepath.Join(apart, "projects/trial"), 0o755)
	os.WriteFile(filepath.Join(apart, "projects/trial/orca.md"), []byte("---\nname: orca\ndescription: a trial\n---\nTrial.\n"), 0o644)
	mustRun(t, "--brain", apart, "librarian")
	mustRun(t, "pull")
	_, brought := os.Stat(filepath.Join(apart, "projects/demo"))
	if _, sent := os.Stat(filepath.Join(desktop, "projects/trial")); !os.IsNotExist(brought) || !os.IsNotExist(sent) {
		t.Errorf("a pass on a folder apart synced it with the server: %v, %v", brought, sent)
	}

	srv.Close()
	orca = filepath.Join(desktop, "projects/acme/orca.md")
	data, _ = os.ReadFile(orca)
	os.WriteFile(orca, bytes.Replace(data, []byte("orca-cli.exe"), []byte("orca.exe"), 1), 0o644)
	os.WriteFile(filepath.Join(claude, "keys.json"), []byte(`{"orca":["shell"]}`), 0o644)
	if out := mustRun(t, "librarian"); !strings.Contains(out, "going on with the notes as they are here") || !slices.Equal(keys(desktop), []string{"shell"}) {
		t.Errorf("with the server away the pass left the keys %q and says\n%s", keys(desktop), out)
	}
}

// takeAway returns what makes the server answer nothing while it is set.
func takeAway(srv *httptest.Server) *atomic.Bool {
	var away atomic.Bool
	server := srv.Config.Handler
	srv.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if away.Load() {
			http.Error(w, "away", http.StatusBadGateway)
			return
		}
		server.ServeHTTP(w, r)
	})
	return &away
}

func TestThePassListsTheNotesTwoMachinesFilledAtOnce(t *testing.T) {
	desktop := noteEnv(t)
	claude := librarianClaude(t, map[string][]string{"orca": {"killer whale"}})
	srv, join := librarianServer(t)
	away := takeAway(srv)
	join("desktop")
	mustRun(t, "push")
	desktopHome, laptopHome := os.Getenv("HOME"), t.TempDir()
	on := func(home string) {
		t.Setenv("HOME", home)
		t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	}
	on(laptopHome)
	join("laptop")
	mustRun(t, "pull")

	on(desktopHome)
	if out := mustRun(t, "librarian"); strings.Contains(out, "wong resolve") {
		t.Errorf("with no conflict the pass says\n%s", out)
	}
	on(laptopHome)
	away.Store(true)
	os.WriteFile(filepath.Join(claude, "keys.json"), []byte(`{"orca":["terminal"]}`), 0o644)
	if out := mustRun(t, "librarian"); !strings.Contains(out, "keys  projects/acme/orca.md") {
		t.Fatalf("with the server away the second machine says\n%s", out)
	}
	away.Store(false)
	calls := len(claudeCalls(t, claude))
	out := mustRun(t, "librarian")
	if !strings.Contains(out, "1 file changed both here and on the server; compare with "+filepath.Join(laptopHome, ".wong/.wong/conflicts")+" and run wong resolve:\n   projects/acme/orca.md\n") {
		t.Errorf("the pass does not list the conflict:\n%s", out)
	}
	orca := filepath.Join(laptopHome, ".wong/projects/acme/orca.md")
	filled, err := os.ReadFile(orca)
	if err != nil {
		t.Fatal(err)
	}
	os.WriteFile(orca, append(slices.Clone(filled), "Unsure.\n"...), 0o644)
	if mustRun(t, "librarian"); len(claudeCalls(t, claude)) != calls {
		t.Error("the pass went over a note that waits for wong resolve")
	}
	os.WriteFile(orca, filled, 0o644)

	keys := func(brain string) []string {
		n, err := note.Load(filepath.Join(brain, "projects/acme/orca.md"))
		if err != nil {
			t.Fatal(err)
		}
		return n.Keys
	}
	// The first machine takes one more turn at the note, which the version the second one keeps knows nothing of.
	on(desktopHome)
	theirs := filepath.Join(desktop, "projects/acme/orca.md")
	data, _ := os.ReadFile(theirs)
	os.WriteFile(theirs, append(data, "Mine.\n"...), 0o644)
	os.WriteFile(filepath.Join(claude, "keys.json"), []byte(`{"orca":["whale"]}`), 0o644)
	mustRun(t, "librarian")
	calls = len(claudeCalls(t, claude))
	on(laptopHome)
	mustRun(t, "pull")
	mustRun(t, "resolve", "projects/acme/orca.md", "--keep", "local")
	if out := mustRun(t, "librarian"); strings.Contains(out, "wong resolve") || !strings.Contains(out, "no note is new or changed") {
		t.Errorf("once it is resolved the pass says\n%s", out)
	}
	on(desktopHome)
	mustRun(t, "librarian")
	if got := keys(desktop); !slices.Equal(got, []string{"terminal"}) || len(claudeCalls(t, claude)) != calls {
		t.Errorf("the version kept reached the first machine with the keys %q, and claude ran %d times more", got, len(claudeCalls(t, claude))-calls)
	}
	data, _ = os.ReadFile(theirs)
	os.WriteFile(theirs, append(data, "Changed.\n"...), 0o644)
	os.WriteFile(filepath.Join(claude, "keys.json"), []byte(`{"orca":["shell"]}`), 0o644)
	mustRun(t, "librarian")
	if got := keys(desktop); !slices.Equal(got, []string{"shell"}) {
		t.Errorf("the keys are %q: those of the version kept are its librarian's, not a person's", got)
	}
}

func TestEndingAConflictOfKeysHidesNothingFromTheCheck(t *testing.T) {
	desktop := noteEnv(t)
	claude := librarianClaude(t, map[string][]string{"invoices": {"receipt"}})
	repo := filepath.Join(t.TempDir(), "acme-api")
	os.MkdirAll(repo, 0o755)
	git := func(date string, args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", repo, "-c", "user.name=t", "-c", "user.email=t@example.com"}, args...)...)
		cmd.Env = append(os.Environ(), "GIT_COMMITTER_DATE="+date, "GIT_AUTHOR_DATE="+date)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	os.WriteFile(filepath.Join(repo, "README.md"), []byte("acme\n"), 0o644)
	os.WriteFile(filepath.Join(repo, "pdf.py"), []byte("x = 1\n"), 0o644)
	git("2026-09-01T10:00:00Z", "init", "-q")
	git("2026-09-01T10:00:00Z", "add", "-A")
	git("2026-09-01T10:00:00Z", "commit", "-q", "-m", "one")
	git("2026-10-05T10:00:00Z", "rm", "-q", "pdf.py")
	git("2026-10-05T10:00:00Z", "commit", "-q", "-m", "two")
	written := time.Date(2026, 9, 15, 12, 0, 0, 0, time.UTC)
	invoices := filepath.Join(desktop, "projects/acme/invoices.md")
	os.WriteFile(invoices, []byte("---\nname: invoices\ndescription: Where invoices come from\nkind: reference\nscope: project:acme\n---\nRendered in `pdf.py`.\n"), 0o644)
	if err := os.Chtimes(invoices, written, written); err != nil {
		t.Fatal(err)
	}

	srv, join := librarianServer(t)
	away := takeAway(srv)
	desktopHome, laptopHome := os.Getenv("HOME"), t.TempDir()
	on := func(home string) {
		t.Setenv("HOME", home)
		t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	}
	for _, home := range []string{desktopHome, laptopHome} {
		on(home)
		join(filepath.Base(home))
		path, err := repos.DefaultPath()
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte("acme:\n  - "+repo+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	on(desktopHome)
	mustRun(t, "push")
	on(laptopHome)
	mustRun(t, "pull")
	const found = "projects/acme/invoices.md\n  stale"
	if out := mustRun(t, "check"); !strings.Contains(out, found) {
		t.Fatalf("the check does not find the note outdated:\n%s", out)
	}

	on(desktopHome)
	mustRun(t, "librarian")
	on(laptopHome)
	away.Store(true)
	os.WriteFile(filepath.Join(claude, "keys.json"), []byte(`{"invoices":["bill"]}`), 0o644)
	mustRun(t, "librarian")
	away.Store(false)
	if out := mustRun(t, "librarian"); !strings.Contains(out, "run wong resolve:\n   projects/acme/invoices.md\n") {
		t.Fatalf("the pass lists no conflict:\n%s", out)
	}
	mustRun(t, "resolve", "projects/acme/invoices.md", "--keep", "server")
	kept := filepath.Join(laptopHome, ".wong/projects/acme/invoices.md")
	if n, err := note.Load(kept); err != nil || !slices.Equal(n.Keys, []string{"receipt"}) {
		t.Fatalf("the version kept is %+v, %v", n, err)
	}
	if out := mustRun(t, "check"); !strings.Contains(out, found) {
		info, _ := os.Stat(kept)
		t.Errorf("once the conflict ended the note counts as written on %s, and the check says\n%s", info.ModTime(), out)
	}
}

func TestAPassWithNothingNewSendsWhatWaited(t *testing.T) {
	desktop := noteEnv(t)
	librarianClaude(t, map[string][]string{"orca": {"killer whale"}})
	srv, join := librarianServer(t)
	join("desktop")
	mustRun(t, "push")
	away := takeAway(srv)
	away.Store(true)
	mustRun(t, "librarian")
	away.Store(false)
	if out := mustRun(t, "librarian"); !strings.Contains(out, "no note is new or changed") {
		t.Fatalf("the pass says\n%s", out)
	}
	client, err := remoteClient(5 * time.Second)
	if err != nil {
		t.Fatal(err)
	}
	other := t.TempDir()
	if _, err := remote.Pull(t.Context(), client, other); err != nil {
		t.Fatal(err)
	}
	mine, _ := os.ReadFile(filepath.Join(desktop, "projects/acme/orca.md"))
	if theirs, _ := os.ReadFile(filepath.Join(other, "projects/acme/orca.md")); !bytes.Contains(mine, []byte("killer whale")) || !bytes.Equal(theirs, mine) {
		t.Errorf("another machine has\n%s\nand not\n%s", theirs, mine)
	}
}

func TestWithNoServerANoteThatWasReadIsNotForTheArchive(t *testing.T) {
	brain := noteEnv(t)
	librarianClaude(t, nil)
	old := time.Now().AddDate(0, 0, -200)
	for _, name := range []string{"orca", "quiet"} {
		path := filepath.Join(brain, "projects/acme", name+".md")
		os.WriteFile(path, []byte("---\nname: "+name+"\ndescription: about "+name+"\nkind: reference\nscope: project:acme\n---\n"+name+".\n"), 0o644)
		if err := os.Chtimes(path, old, old); err != nil {
			t.Fatal(err)
		}
	}
	session := `{"session_id":"s1","cwd":"` + t.TempDir() + `","tool_name":"Read","tool_input":{"file_path":"` + filepath.Join(brain, "projects/acme/orca.md") + `"}}`
	for _, kind := range []string{"session-start", "pre-tool-use", "session-end"} {
		if out, err := runWithInput(t, session, "hook", kind); err != nil {
			t.Fatalf("%s: %v\n%s", kind, err, out)
		}
	}
	os.RemoveAll(filepath.Join(brain, ".wong/reads"))
	if out := mustRun(t, "librarian"); strings.Contains(mustRun(t, "librarian", "--proposals"), "archive ") {
		t.Errorf("a note is for the archive on the day the reads began to count:\n%s", out)
	}
	since := filepath.Join(brain, ".wong/librarian-reads.json")
	if _, err := os.Stat(since); err != nil {
		t.Fatalf("the session that ended did not start the count: %v", err)
	}
	os.WriteFile(since, []byte(`{"since":"`+time.Now().AddDate(0, 0, -130).Format(time.RFC3339)+`"}`), 0o600)
	if out := mustRun(t, "librarian"); !strings.Contains(out, "no note is new or changed") || !strings.Contains(out, " new: wong librarian --proposals shows them") {
		t.Errorf("a pass that only proposes says\n%s", out)
	}
	if out := mustRun(t, "librarian", "--proposals"); !strings.Contains(out, "archive projects/acme/quiet.md") || strings.Contains(out, "orca") ||
		!strings.Contains(out, "no session on this machine has read it since") {
		t.Errorf("the proposals are\n%s", out)
	}
}

func TestAProposalShowsTheHeaderItChanges(t *testing.T) {
	brain := noteEnv(t)
	librarianClaude(t, nil)
	// The fake keeps the first note it is given, which is the one written last.
	lately := time.Now().Add(-time.Hour)
	for _, n := range []struct {
		name, extra string
		when        time.Time
	}{
		{"release", "tags: [ci]\napplies_to: [app/**]\nverified: 2026-12-01\n", lately},
		{"ship", "tags: [ci]\nkeys: [launch]\n", lately.Add(-time.Hour)},
	} {
		path := filepath.Join(brain, "projects/acme", n.name+".md")
		os.WriteFile(path, []byte("---\nname: "+n.name+
			"\ndescription: How a release goes out to production\nkind: reference\nscope: project:acme\n"+n.extra+"---\n"+n.name+" it.\n"), 0o644)
		if err := os.Chtimes(path, n.when, n.when); err != nil {
			t.Fatal(err)
		}
	}
	mustRun(t, "librarian")
	out := mustRun(t, "librarian", "--proposals")
	for _, want := range []string{"merge projects/acme/ship.md into projects/acme/release.md\n",
		"applies_to: app/** -> none\n", "keys: none -> launch\n", "verified: 2026-12-01 -> none\n"} {
		if !strings.Contains(out, want) {
			t.Errorf("the proposal does not say %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "tags:") {
		t.Errorf("the proposal shows a field that stays the same:\n%s", out)
	}
}

func TestTheLibrarianOnASealedBrain(t *testing.T) {
	brain := noteEnv(t)
	librarianClaude(t, map[string][]string{"orca": {"killer whale"}})
	if err := os.CopyFS(brain, os.DirFS("../../memory/testdata/eval/brain")); err != nil {
		t.Fatal(err)
	}
	old := time.Date(2026, 11, 3, 10, 0, 0, 0, time.UTC)
	orca := filepath.Join(brain, "projects/acme/orca.md")
	if err := os.Chtimes(orca, old, old); err != nil {
		t.Fatal(err)
	}
	was, _ := os.ReadFile(orca)
	srv, join := librarianServer(t)
	join("desktop")
	mustRun(t, "push")
	mustRun(t, "keys", "seal", "--yes")

	mustRun(t, "librarian")
	mustRun(t, "push")
	client, err := remoteClient(5 * time.Second)
	if err != nil {
		t.Fatal(err)
	}
	sent, _, err := client.Changes(t.Context(), 0)
	if err != nil || len(sent) == 0 {
		t.Fatalf("the server has %d files, %v", len(sent), err)
	}
	for _, ch := range sent {
		if text := ch.Path + string(ch.Content); strings.Contains(text, "killer whale") || strings.Contains(text, "The service") || strings.Contains(text, "librarian") {
			t.Errorf("the server can read what the librarian wrote in %s", ch.Path)
		}
	}
	other := t.TempDir()
	if _, err := remote.Pull(t.Context(), client, other); err != nil {
		t.Fatal(err)
	}
	theirs := filepath.Join(other, "projects/acme/orca.md")
	if n, err := note.Load(theirs); err != nil || !slices.Equal(n.Keys, []string{"killer whale"}) {
		t.Errorf("another machine has %+v, %v", n, err)
	}
	if info, err := os.Stat(theirs); err != nil || !info.ModTime().Equal(old) {
		t.Errorf("on another machine the note counts as written on %v, not %s", info.ModTime(), old)
	}
	if index, _ := os.ReadFile(filepath.Join(other, "projects/demo/MEMORY.md")); !strings.Contains(shelfindex.Map(string(index)), "**The service** (3 notes)") {
		t.Errorf("another machine has no map:\n%s", index)
	}

	srv.Close()
	mustRun(t, "librarian", "--undo")
	if now, _ := os.ReadFile(orca); !bytes.Equal(now, was) {
		t.Errorf("with the server away the undo left\n%s", now)
	}
}
