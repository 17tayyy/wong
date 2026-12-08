package local

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/17tayyy/wong/internal/remote"
	"github.com/17tayyy/wong/internal/seal"
	brainfs "github.com/17tayyy/wong/memory/brain"
	"github.com/17tayyy/wong/memory/hook"
	"github.com/17tayyy/wong/memory/note"
)

func TestTheReadsOfASealedBrainOrderItsCopysIndex(t *testing.T) {
	ctx := context.Background()
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	store, err := remote.Open(filepath.Join(t.TempDir(), "wong.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	srv := httptest.NewServer(remote.Handler(store, log, remote.Webhooks{}))
	t.Cleanup(srv.Close)
	token, _ := store.NewToken("desktop")
	cloud := remote.NewClient(srv.URL, token, 5*time.Second)
	if cloud.Device, err = seal.NewDevice(); err != nil {
		t.Fatal(err)
	}
	key, _ := seal.NewKey()
	cloud.Key = key
	recovery, _ := seal.RecoveryDevice(seal.NewRecovery())
	if err := cloud.StartSeal(ctx, cloud.Device, recovery, key, 0); err != nil {
		t.Fatal(err)
	}
	brain := t.TempDir()
	for _, n := range []*note.Note{
		note.New("deploy", "How acme ships", note.Project, "project:acme", "Tag, then deploy.\n"),
		note.New("retries", "Charges are not retried", note.Pitfall, "project:acme", "Never retry a charge.\n"),
	} {
		if _, err := brainfs.Write(brain, "projects/acme", n); err != nil {
			t.Fatal(err)
		}
	}

	now := time.Now()
	reads := Reads{Brain: brain}
	if err := reads.NoteReads(ctx, []hook.Read{
		{Path: "projects/acme/retries.md", At: now, Via: hook.ViaSearch},
		{Path: "projects/acme/retries.md", At: now, Via: hook.ViaPrompt, Prompted: true},
		{Path: "projects/acme/deploy.md", At: now, Via: hook.ViaIndex},
	}); err != nil {
		t.Fatal(err)
	}
	u, err := reads.NoteUtility(ctx)
	if err != nil || u.Notes["projects/acme/retries.md"] <= u.Notes["projects/acme/deploy.md"] || u.Notes["projects/acme/deploy.md"] <= 0 {
		t.Errorf("the utilities on this machine = %+v, %v", u, err)
	}

	m, err := Start(brain, cloud, "test", log)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { m.Close() })
	if err := m.Sync(ctx); err != nil {
		t.Fatal(err)
	}
	index := read(t, filepath.Join(brain, "projects/acme/MEMORY.md"))
	if !strings.Contains(index, "## Most read\n- retries — Charges are not retried\n- deploy — How acme ships\n") {
		t.Errorf("the folder's index =\n%s", index)
	}
	if got, _ := store.Reads(time.Time{}); len(got) != 0 {
		t.Errorf("the sealed brain's server keeps %+v", got)
	}

	link, err := remote.NewClient(m.URL, m.Token, 5*time.Second).SignIn(ctx)
	if err != nil {
		t.Fatal(err)
	}
	jar, _ := cookiejar.New(nil)
	browser := &http.Client{Jar: jar}
	if resp, err := browser.Get(link.URL); err == nil {
		resp.Body.Close()
	}
	resp, err := browser.Get(m.URL + "/?show=read")
	if err != nil {
		t.Fatal(err)
	}
	page, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	body := string(page)
	table := body[max(strings.Index(body, "<tbody>"), 0):]
	r, d := strings.Index(table, "data-label>retries<"), strings.Index(table, "data-label>deploy<")
	if !strings.Contains(body, "Most read") || r < 0 || d < 0 || r > d || !strings.Contains(table[r:d], `<td class="c-date">2</td>`) {
		t.Errorf("the copy's dashboard does not list the most read notes, retries first with 2 reads:\n%s", table)
	}
}
