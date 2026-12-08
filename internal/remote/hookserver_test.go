package remote_test

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/17tayyy/wong/internal/linear"
	"github.com/17tayyy/wong/internal/remote"
	"github.com/17tayyy/wong/internal/seal"
	"github.com/17tayyy/wong/memory/hook"
	"github.com/17tayyy/wong/memory/repos"
)

func run(t *testing.T, dir string, args ...string) string {
	t.Helper()
	out, err := exec.Command("git", append([]string{"-C", dir}, args...)...).CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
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

func newEnv(t *testing.T) (hook.Env, string) {
	t.Helper()
	for k, v := range map[string]string{
		"GIT_CONFIG_GLOBAL": os.DevNull, "GIT_CONFIG_NOSYSTEM": "1",
		"GIT_AUTHOR_NAME": "t", "GIT_AUTHOR_EMAIL": "t@t", "GIT_COMMITTER_NAME": "t", "GIT_COMMITTER_EMAIL": "t@t",
	} {
		t.Setenv(k, v)
	}
	home := t.TempDir()
	repo := filepath.Join(home, "acme", "acme-api")
	run(t, home, "init", "-q", repo)
	brain := filepath.Join(home, ".wong")
	write(t, filepath.Join(brain, "me", "MEMORY.md"), "- [Use uv](use-uv.md) — uv run, never pip\n")
	write(t, filepath.Join(brain, "projects", "acme", "MEMORY.md"), "- [A](a.md) — a\n")
	write(t, filepath.Join(brain, "projects", "acme", "a.md"), "---\nname: a\ndescription: d\n---\nSee [[gone]].\n")
	return hook.Env{Brain: brain, Home: home, Repos: repos.Registry{"acme": {repo}}}, repo
}

func TestSessionEndRecordsTheGitHubRepos(t *testing.T) {
	env, repo := newEnv(t)
	run(t, repo, "remote", "add", "origin", "git@github.com:acme/acme-api.git")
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
	env.Server = remote.NewHookServer(remote.NewClient(srv.URL, token, 5*time.Second), env.Brain, env.Home, nil)

	if err := hook.SessionEnd(context.Background(), hook.Input{SessionID: "s", Cwd: repo}, env); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(env.Brain, repos.RemotesFile))
	if err != nil {
		t.Fatal(err)
	}
	if want := "acme/acme-api:\n  project: acme\n  dir: acme-api\n"; string(data) != want {
		t.Errorf("remotes.yaml = %q, want %q", data, want)
	}
	files, err := store.Files()
	if err != nil {
		t.Fatal(err)
	}
	if !slices.ContainsFunc(files, func(f remote.Change) bool { return f.Path == repos.RemotesFile }) {
		t.Errorf("%s did not reach the server: %+v", repos.RemotesFile, files)
	}
}

func TestNewHookServerWithoutAClient(t *testing.T) {
	if s := remote.NewHookServer(nil, t.TempDir(), t.TempDir(), nil); s != nil {
		t.Errorf("NewHookServer(nil) = %v, want no server", s)
	}
}

func TestSessionsSyncThroughTheServer(t *testing.T) {
	env, repo := newEnv(t)
	store, err := remote.Open(filepath.Join(t.TempDir(), "wong.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	srv := httptest.NewServer(remote.Handler(store, slog.New(slog.NewTextHandler(io.Discard, nil)), remote.Webhooks{}))
	defer srv.Close()
	client := func(name string) *remote.Client {
		token, err := store.NewToken(name)
		if err != nil {
			t.Fatal(err)
		}
		return remote.NewClient(srv.URL, token, 5*time.Second)
	}
	env.Server = remote.NewHookServer(client("desktop"), env.Brain, env.Home, nil)
	if err := hook.SessionEnd(context.Background(), hook.Input{SessionID: "s1", Cwd: repo}, env); err != nil {
		t.Fatal(err)
	}

	laptop := env
	laptop.Brain = filepath.Join(t.TempDir(), "brain")
	laptop.Server = remote.NewHookServer(client("laptop"), laptop.Brain, laptop.Home, nil)
	got := hook.SessionStart(context.Background(), hook.Input{Cwd: repo}, laptop)

	if data, err := os.ReadFile(filepath.Join(laptop.Brain, "projects", "acme", "a.md")); err != nil || !strings.Contains(string(data), "See [[gone]].") {
		t.Errorf("the laptop did not get the note: %v", err)
	}
	if !strings.Contains(got, `the brain's project "acme"`) {
		t.Errorf("context = %q", got)
	}

	write(t, filepath.Join(env.Brain, "me", "MEMORY.md"), "- desktop\n")
	write(t, filepath.Join(laptop.Brain, "me", "MEMORY.md"), "- laptop\n")
	if err := hook.SessionEnd(context.Background(), hook.Input{SessionID: "s2", Cwd: repo}, env); err != nil {
		t.Fatal(err)
	}
	if err := hook.SessionEnd(context.Background(), hook.Input{SessionID: "s3", Cwd: repo}, laptop); err != nil {
		t.Fatal(err)
	}
	if got := hook.SessionStart(context.Background(), hook.Input{Cwd: repo}, laptop); !strings.Contains(got, "1 notes of the brain changed both here and on another machine") {
		t.Errorf("context = %q", got)
	}
}

type closedIssues map[string]linear.Issue

func (c closedIssues) TeamKeys(context.Context) ([]string, error) { return []string{"ENG"}, nil }

func (c closedIssues) Issues(context.Context, []string) (map[string]linear.Issue, error) {
	return c, nil
}

func TestSessionStartShowsTheServersTasks(t *testing.T) {
	env, repo := newEnv(t)
	write(t, filepath.Join(env.Brain, "projects", "acme", "b.md"), "---\nname: b\ndescription: d\n---\nENG-15 en pausa.\n")
	old := time.Date(2026, 10, 1, 0, 0, 0, 0, time.UTC)
	if err := os.Chtimes(filepath.Join(env.Brain, "projects", "acme", "b.md"), old, old); err != nil {
		t.Fatal(err)
	}
	store, err := remote.Open(filepath.Join(t.TempDir(), "wong.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	srv := httptest.NewServer(remote.Handler(store, slog.New(slog.NewTextHandler(io.Discard, nil)), remote.Webhooks{LinearSecret: "secret"}))
	defer srv.Close()
	token, err := store.NewToken("desktop")
	if err != nil {
		t.Fatal(err)
	}
	env.Server = remote.NewHookServer(remote.NewClient(srv.URL, token, 5*time.Second), env.Brain, env.Home, nil)
	if err := hook.SessionEnd(context.Background(), hook.Input{SessionID: "s", Cwd: repo}, env); err != nil {
		t.Fatal(err)
	}
	body := fmt.Sprintf(`{"action": "update", "type": "Issue", "createdAt": "2026-10-20T10:00:00Z", "webhookTimestamp": %d,
		"data": {"identifier": "ENG-15", "completedAt": "2026-10-20T10:00:00Z", "state": {"name": "Done", "type": "completed"}}}`, time.Now().UnixMilli())
	mac := hmac.New(sha256.New, []byte("secret"))
	mac.Write([]byte(body))
	req, _ := http.NewRequest(http.MethodPost, srv.URL+"/hooks/linear", bytes.NewReader([]byte(body)))
	req.Header.Set("Linear-Signature", hex.EncodeToString(mac.Sum(nil)))
	resp, err := http.DefaultClient.Do(req)
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("linear webhook: %v, %v", resp, err)
	}
	resp.Body.Close()
	task := `- projects/acme/b.md: ENG-15 Done since 2026-10-20, but the note says "en pausa"`

	got := hook.SessionStart(context.Background(), hook.Input{Cwd: repo}, env)
	for _, want := range []string{"2 findings say", task, "`wong tasks --project acme`"} {
		if !strings.Contains(got, want) {
			t.Errorf("context lacks %q:\n%s", want, got)
		}
	}

	env.Tracker = closedIssues{"ENG-15": {Identifier: "ENG-15", State: "Done", Type: "completed", ClosedAt: time.Date(2026, 10, 20, 10, 0, 0, 0, time.UTC)}}
	got = hook.SessionStart(context.Background(), hook.Input{Cwd: repo}, env)
	if !strings.Contains(got, "2 findings say") || strings.Count(got, task) != 1 {
		t.Errorf("a task that check also found is listed twice:\n%s", got)
	}
}

const awsKey = "AKIA" + "Q7XK2M5ZP3NW6RJT"

func TestSessionsKeepSecretsAndLocalNotesOffTheServer(t *testing.T) {
	env, repo := newEnv(t)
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
	env.Server = remote.NewHookServer(remote.NewClient(srv.URL, token, 5*time.Second), env.Brain, env.Home, nil)
	write(t, filepath.Join(env.Brain, "projects", "acme", "ci.md"), "---\nname: ci\ndescription: d\n---\naws_access_key_id = "+awsKey+"\n")
	write(t, filepath.Join(env.Brain, "projects", "acme", "home.md"), "---\nname: home\ndescription: d\nvisibility: local\n---\nSee [[nowhere]].\n")

	err = hook.SessionEnd(t.Context(), hook.Input{SessionID: "s", Cwd: repo}, env)
	if err == nil || !strings.Contains(err.Error(), "projects/acme/ci.md was not pushed: it holds what looks like a secret, at line 5 (AWS access key ID)") ||
		strings.Contains(err.Error(), awsKey) {
		t.Errorf("hook.SessionEnd() = %v", err)
	}
	files, err := store.Files()
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range files {
		if strings.HasSuffix(f.Path, "/ci.md") || strings.HasSuffix(f.Path, "/home.md") {
			t.Errorf("%s reached the server", f.Path)
		}
	}

	got := hook.SessionStart(t.Context(), hook.Input{Cwd: repo}, env)
	if !strings.Contains(got, "- projects/acme/home.md: [[nowhere]] links to a note that does not exist") {
		t.Errorf("the session start left out a note kept on this machine:\n%s", got)
	}
	findings, err := store.Findings("acme")
	if err != nil {
		t.Fatal(err)
	}
	if len(findings) != 1 || findings[0].Note != "projects/acme/a.md" {
		t.Errorf("the server heard of %+v", findings)
	}
}

func TestSessionStartOnASealedBrain(t *testing.T) {
	env, repo := newEnv(t)
	store, err := remote.Open(filepath.Join(t.TempDir(), "wong.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	srv := httptest.NewServer(remote.Handler(store, slog.New(slog.NewTextHandler(io.Discard, nil)), remote.Webhooks{}))
	defer srv.Close()
	client := func(name string) *remote.Client {
		token, err := store.NewToken(name)
		if err != nil {
			t.Fatal(err)
		}
		c := remote.NewClient(srv.URL, token, 5*time.Second)
		if c.Device, err = seal.NewDevice(); err != nil {
			t.Fatal(err)
		}
		return c
	}
	desktop := client("desktop")
	key, _ := seal.NewKey()
	recovery, _ := seal.RecoveryDevice(seal.NewRecovery())
	if err := desktop.StartSeal(context.Background(), desktop.Device, recovery, key, 0); err != nil {
		t.Fatal(err)
	}

	laptop := env
	laptop.Brain = filepath.Join(t.TempDir(), "brain")
	laptopClient := client("laptop")
	laptop.Server = remote.NewHookServer(laptopClient, laptop.Brain, laptop.Home, nil)
	if got := hook.SessionStart(context.Background(), hook.Input{Cwd: repo}, laptop); !strings.Contains(got, "this machine has no key yet") {
		t.Errorf("a locked machine's session does not say so: %q", got)
	}
	if err := laptopClient.RequestKey(context.Background(), laptopClient.Device); err != nil {
		t.Fatal(err)
	}
	env.Server = remote.NewHookServer(desktop, env.Brain, env.Home, nil)
	if got := hook.SessionStart(context.Background(), hook.Input{Cwd: repo}, env); !strings.Contains(got, "laptop waits for the key") {
		t.Errorf("the desktop's session does not say the laptop waits: %q", got)
	}
}
