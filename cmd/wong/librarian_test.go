package main

import (
	"bytes"
	"encoding/json"
	"io"
	"log/slog"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/17tayyy/wong/internal/remote"
	"github.com/17tayyy/wong/memory/note"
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
	store, err := remote.Open(filepath.Join(t.TempDir(), "wong.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	srv := httptest.NewServer(remote.Handler(store, slog.New(slog.NewTextHandler(io.Discard, nil)), remote.Webhooks{}))
	defer srv.Close()
	token, err := store.NewToken("desktop")
	if err != nil {
		t.Fatal(err)
	}
	if out, err := runWithInput(t, token+"\n", "remote", srv.URL); err != nil {
		t.Fatalf("remote: %v\n%s", err, out)
	}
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
