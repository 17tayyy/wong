package remote_test

import (
	"bytes"
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/17tayyy/wong/internal/remote"
	"github.com/17tayyy/wong/internal/seal"
	brainfs "github.com/17tayyy/wong/memory/brain"
	"github.com/17tayyy/wong/memory/hook"
	"github.com/17tayyy/wong/memory/note"
	"github.com/17tayyy/wong/memory/search"
)

// readsBrain writes three notes on the shelf acme, and its index from them.
func readsBrain(t *testing.T, env hook.Env) {
	t.Helper()
	os.Remove(filepath.Join(env.Brain, "projects", "acme", "a.md"))
	for _, n := range []*note.Note{
		note.New("deploy", "How acme ships", note.Project, "project:acme", "Tag, then deploy.\n"),
		note.New("retries", "Charges are not retried", note.Pitfall, "project:acme", "Never retry a charge.\n"),
		note.New("billing", "Why billing moved to Stripe", note.Decision, "project:acme", "Stripe.\n"),
	} {
		if _, err := brainfs.Write(env.Brain, "projects/acme", n); err != nil {
			t.Fatal(err)
		}
	}
}

// read is a session reading a note of the brain with the Read tool.
func read(env hook.Env, repo, session, rel string) {
	in := hook.Input{SessionID: session, Cwd: repo, ToolName: "Read"}
	in.ToolInput.FilePath = filepath.Join(env.Brain, filepath.FromSlash(rel))
	hook.NoteRead(in, env)
}

func TestTheReadsOfTwoSessionsReachTheServerAndOrderTheIndex(t *testing.T) {
	env, repo := newEnv(t)
	readsBrain(t, env)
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
	ctx := context.Background()
	hook.SessionStart(ctx, hook.Input{SessionID: "s0", Cwd: repo}, env)

	read(env, repo, "s1", "projects/acme/retries.md")
	read(env, repo, "s1", "projects/acme/deploy.md")
	read(env, repo, "s1", "projects/acme/retries.md")
	read(env, repo, "s2", "projects/acme/retries.md")
	for _, s := range []string{"s1", "s2"} {
		if err := hook.SessionEnd(ctx, hook.Input{SessionID: s, Cwd: repo}, env); err != nil {
			t.Fatalf("session %s: %v", s, err)
		}
	}

	reads, err := store.Reads(time.Time{})
	if err != nil {
		t.Fatal(err)
	}
	count := map[string]int{}
	for _, r := range reads {
		count[r.Path]++
	}
	if len(reads) != 3 || count["projects/acme/retries.md"] != 2 || count["projects/acme/deploy.md"] != 1 {
		t.Errorf("the server keeps %+v", reads)
	}
	b, err := store.Brain()
	if err != nil {
		t.Fatal(err)
	}
	index := string(b.Files["projects/acme/MEMORY.md"].Content)
	if !strings.Contains(index, "## Most read\n- retries — Charges are not retried\n- deploy — How acme ships\n") || strings.Contains(index, "- billing") {
		t.Errorf("the server's index of acme =\n%s", index)
	}

	hook.SessionStart(ctx, hook.Input{SessionID: "s3", Cwd: repo}, env)
	if data, _ := os.ReadFile(filepath.Join(env.Brain, "projects", "acme", "MEMORY.md")); string(data) != index {
		t.Errorf("this machine's index of acme =\n%s\nwant the server's", data)
	}
	u := search.LoadUtilities(env.Brain)
	if u.Weight != remote.SearchWeight || u.Notes["projects/acme/retries.md"] <= u.Notes["projects/acme/deploy.md"] || u.Notes["projects/acme/deploy.md"] <= 0 {
		t.Errorf("the utilities this machine keeps = %+v", u)
	}
	if hits := search.LoadUtilities(env.Brain).For([]string{"projects/acme/billing.md"}); hits[0] != 0 {
		t.Errorf("a note nobody read has utility %v", hits[0])
	}
}

func TestTheServerDropsTheReadsOfNotesKeptOnTheMachine(t *testing.T) {
	env, repo := newEnv(t)
	readsBrain(t, env)
	write(t, filepath.Join(env.Brain, "projects", "acme", "home.md"), "---\nname: home\ndescription: Only here\nvisibility: local\n---\nMine.\n")
	store, err := remote.Open(filepath.Join(t.TempDir(), "wong.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	srv := httptest.NewServer(remote.Handler(store, slog.New(slog.NewTextHandler(io.Discard, nil)), remote.Webhooks{}))
	defer srv.Close()
	token, _ := store.NewToken("desktop")
	env.Server = remote.NewHookServer(remote.NewClient(srv.URL, token, 5*time.Second), env.Brain, env.Home, nil)

	read(env, repo, "s1", "projects/acme/home.md")
	read(env, repo, "s1", "projects/acme/deploy.md")
	if err := hook.SessionEnd(context.Background(), hook.Input{SessionID: "s1", Cwd: repo}, env); err != nil {
		t.Fatal(err)
	}
	reads, _ := store.Reads(time.Time{})
	if len(reads) != 1 || reads[0].Path != "projects/acme/deploy.md" {
		t.Errorf("the server keeps %+v", reads)
	}

	device, _ := seal.NewDevice()
	key, _ := seal.NewKey()
	recovery, _ := seal.RecoveryDevice(seal.NewRecovery())
	if err := remote.NewClient(srv.URL, token, 5*time.Second).StartSeal(context.Background(), device, recovery, key, 1<<40); err != nil {
		t.Fatal(err)
	}
	if reads, _ := store.Reads(time.Time{}); len(reads) != 0 {
		t.Errorf("once sealed, the server still keeps the reads it had in the clear: %+v", reads)
	}
}

// keeper keeps the reads a HookServer gives it, as this machine's store of a sealed brain does.
type keeper struct {
	mu    sync.Mutex
	reads []hook.Read
}

func (k *keeper) NoteReads(_ context.Context, reads []hook.Read) error {
	k.mu.Lock()
	defer k.mu.Unlock()
	k.reads = append(k.reads, reads...)
	return nil
}

func (k *keeper) NoteUtility(context.Context) (search.Utilities, error) {
	return search.Utilities{Weight: 0.5, Notes: map[string]float64{"projects/acme/retries.md": 0.1}}, nil
}

func TestTheReadsOfASealedBrainNeverReachItsServer(t *testing.T) {
	env, repo := newEnv(t)
	readsBrain(t, env)
	store, err := remote.Open(filepath.Join(t.TempDir(), "wong.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	var mu sync.Mutex
	var heard bytes.Buffer
	api := remote.Handler(store, slog.New(slog.NewTextHandler(io.Discard, nil)), remote.Webhooks{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		mu.Lock()
		heard.WriteString(r.Method + " " + r.URL.String() + "\n" + string(body) + "\n")
		mu.Unlock()
		r.Body = io.NopCloser(bytes.NewReader(body))
		api.ServeHTTP(w, r)
	}))
	defer srv.Close()
	token, _ := store.NewToken("desktop")
	client := remote.NewClient(srv.URL, token, 5*time.Second)
	if client.Device, err = seal.NewDevice(); err != nil {
		t.Fatal(err)
	}
	key, _ := seal.NewKey()
	recovery, _ := seal.RecoveryDevice(seal.NewRecovery())
	if err := client.StartSeal(context.Background(), client.Device, recovery, key, 0); err != nil {
		t.Fatal(err)
	}
	k := &keeper{}
	env.Server = remote.NewHookServer(client, env.Brain, env.Home, k)
	ctx := context.Background()

	read(env, repo, "s1", "projects/acme/retries.md")
	read(env, repo, "s2", "projects/acme/deploy.md")
	for _, s := range []string{"s1", "s2"} {
		if err := hook.SessionEnd(ctx, hook.Input{SessionID: s, Cwd: repo}, env); err != nil {
			t.Fatalf("session %s: %v", s, err)
		}
	}
	if len(k.reads) != 2 {
		t.Errorf("this machine keeps %+v", k.reads)
	}
	if u := search.LoadUtilities(env.Brain); u.Weight != 0.5 {
		t.Errorf("the utilities come from %+v, not from this machine's store", u)
	}
	if reads, _ := store.Reads(time.Time{}); len(reads) != 0 {
		t.Errorf("the sealed brain's server keeps %+v", reads)
	}
	mu.Lock()
	sent := heard.String()
	mu.Unlock()
	if !strings.Contains(sent, "POST /api/push") {
		t.Fatalf("the brain was not pushed:\n%s", sent)
	}
	for _, leak := range []string{"retries", "deploy", "projects/", "acme", "/api/reads", "/api/utility"} {
		if strings.Contains(sent, leak) {
			t.Errorf("the sealed brain's server heard %q", leak)
		}
	}

	if _, err := store.AddReads("desktop", []hook.Read{{Path: "projects/acme/retries.md", At: time.Now(), Via: hook.ViaOther}}); err == nil {
		t.Error("a sealed brain's store kept a read")
	}
	req, _ := http.NewRequest(http.MethodPost, srv.URL+"/api/reads", strings.NewReader(`{"reads":[{"path":"me/x.md","via":"other"}]}`))
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set(remote.SealHeader, "1")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusConflict {
		t.Errorf("a read sent to a sealed brain's server: %s", resp.Status)
	}
}

func TestASealedBrainWithoutKeyOrStoreHereGivesNoUtilityAndNoError(t *testing.T) {
	store, err := remote.Open(filepath.Join(t.TempDir(), "wong.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	srv := httptest.NewServer(remote.Handler(store, slog.New(slog.NewTextHandler(io.Discard, nil)), remote.Webhooks{}))
	defer srv.Close()
	client := func(name string) *remote.Client {
		token, _ := store.NewToken(name)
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
	for name, c := range map[string]*remote.Client{"with the key and no store here": desktop, "waiting for the key": client("laptop")} {
		s := remote.NewHookServer(c, t.TempDir(), t.TempDir(), nil).(*remote.HookServer)
		if u, err := s.NoteUtility(context.Background()); err != nil || u.Weight != 0 || len(u.Notes) != 0 {
			t.Errorf("a machine %s: utility %+v, %v", name, u, err)
		}
	}
}
