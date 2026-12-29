package dashboard

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/17tayyy/wong/internal/linear"
	"github.com/17tayyy/wong/internal/remote"
	"github.com/17tayyy/wong/memory/check"
	"github.com/17tayyy/wong/memory/reminder"
)

type browser struct {
	t      *testing.T
	srv    *httptest.Server
	client *http.Client
}

func (b browser) get(path string) (int, string) {
	b.t.Helper()
	resp, err := b.client.Get(b.srv.URL + path)
	if err != nil {
		b.t.Fatal(err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(body)
}

func (b browser) post(path string, form url.Values, origin string) (int, string) {
	b.t.Helper()
	req, _ := http.NewRequest(http.MethodPost, b.srv.URL+path, strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Origin", origin)
	resp, err := b.client.Do(req)
	if err != nil {
		b.t.Fatal(err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(body)
}

const runbook = "---\nname: deploy-runbook\ndescription: How a release goes out\nkind: reference\nscope: project:acme\n---\nMerge to `main`, then promote.\n"

func setup(t *testing.T) (*remote.Store, browser, string) {
	t.Helper()
	store, err := remote.Open(filepath.Join(t.TempDir(), "wong.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	for path, content := range map[string]string{
		"projects/acme/deploy-runbook.md": runbook,
		"projects/acme/search.md":         "---\nname: search\ndescription: Search rewrite\nkind: project\nscope: project:acme\n---\nTracked in ENG-15, in progress. See [[deploy-runbook]].\n",
		"me/use-uv.md":                    "---\nname: use-uv\ndescription: uv, never pip\nkind: preference\nscope: global\n---\nUse uv.\n",
	} {
		if _, _, err := store.Apply("desktop", []remote.Upload{{Path: path, Sha: remote.Sha([]byte(content)), Content: []byte(content)}}); err != nil {
			t.Fatal(err)
		}
	}
	if err := store.ReportFindings("desktop", "acme", []check.Finding{{Note: "projects/acme/search.md", Severity: check.Stale, Ref: "ENG-15", Message: `Done since 2026-10-20, but the note says "in progress"`}}); err != nil {
		t.Fatal(err)
	}
	token, err := store.NewToken("browser")
	if err != nil {
		t.Fatal(err)
	}
	h, err := Handler(store, slog.New(slog.NewTextHandler(io.Discard, nil)), Options{Devices: remote.NewDevices(), SignIns: remote.NewSignIns()})
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	jar, _ := cookiejar.New(nil)
	return store, browser{t, srv, &http.Client{Jar: jar}}, token
}

func TestSignIn(t *testing.T) {
	_, b, token := setup(t)

	if _, body := b.get("/"); !strings.Contains(body, "Sign in to wong") {
		t.Fatalf("an anonymous visit was not sent to sign in:\n%s", body)
	}
	if code, body := b.post("/login", url.Values{"token": {"wong_wrong"}}, b.srv.URL); code != http.StatusUnauthorized || !strings.Contains(body, "not one this server knows") {
		t.Errorf("wrong token: %d", code)
	}
	if code, _ := b.post("/login", url.Values{"token": {token}}, "https://evil.example"); code != http.StatusForbidden {
		t.Errorf("cross-site sign in: %d", code)
	}
	if code, body := b.post("/login", url.Values{"token": {token}, "next": {"//evil.example"}}, b.srv.URL); code != http.StatusOK || !strings.Contains(body, "<h1>Library</h1>") {
		t.Errorf("sign in did not land on the library: %d", code)
	}
}

func signedIn(t *testing.T) (*remote.Store, browser) {
	store, b, token := setup(t)
	if code, _ := b.post("/login", url.Values{"token": {token}}, b.srv.URL); code != http.StatusOK {
		t.Fatalf("sign in: %d", code)
	}
	return store, b
}

func TestLibraryAndNote(t *testing.T) {
	_, b := signedIn(t)

	_, body := b.get("/")
	for _, want := range []string{`id="acme"`, `id="me"`, "deploy-runbook", `<span class="pill red">Stale</span>`, "1 note needs a correction", `title="Done since 2026-10-20, but the note says &#34;in progress&#34; "`} {
		if !strings.Contains(body, want) {
			t.Errorf("library lacks %q", want)
		}
	}
	if _, body := b.get("/?show=pending"); strings.Contains(index(body), "deploy-runbook") || !strings.Contains(index(body), ">search<") {
		t.Error("the pending filter kept a note with no correction")
	}
	if _, body := b.get("/?q=uv"); !strings.Contains(index(body), "use-uv") || strings.Contains(index(body), ">search<") {
		t.Error("the search did not narrow the library")
	}

	_, body = b.get("/notes/projects/acme/search.md")
	for _, want := range []string{`<a href="/notes/projects/acme/deploy-runbook.md">deploy-runbook</a>`, "This note contradicts its source.", `History<span class="count">1</span>`, `Linked mentions<span class="count">0</span>`} {
		if !strings.Contains(body, want) {
			t.Errorf("note page lacks %q", want)
		}
	}
	if code, _ := b.get("/notes/projects/acme/nothing.md"); code != http.StatusNotFound {
		t.Errorf("missing note: %d", code)
	}
}

func TestEditAndUndo(t *testing.T) {
	store, b := signedIn(t)
	edited := strings.Replace(runbook, "then promote", "then promote from the release workflow", 1)

	code, _ := b.post("/notes/projects/acme/deploy-runbook.md", url.Values{"content": {edited}, "base": {remote.Sha([]byte(runbook))}}, "https://evil.example")
	if code != http.StatusForbidden {
		t.Errorf("cross-site save: %d", code)
	}
	code, body := b.post("/notes/projects/acme/deploy-runbook.md", url.Values{"content": {edited}, "base": {remote.Sha([]byte(runbook))}}, b.srv.URL)
	if code != http.StatusOK || !strings.Contains(body, "Saved.") {
		t.Fatalf("save: %d", code)
	}
	log, _ := store.Log(1, 0)
	if log[0].Machine != "dashboard:browser" || log[0].Path != "projects/acme/deploy-runbook.md" {
		t.Errorf("latest change = %+v", log[0])
	}
	if code, body := b.post("/notes/projects/acme/deploy-runbook.md", url.Values{"content": {runbook}, "base": {remote.Sha([]byte(runbook))}}, b.srv.URL); code != http.StatusConflict || !strings.Contains(body, "changed since you opened it") {
		t.Errorf("save over a newer version: %d", code)
	}
	if code, body := b.post("/notes/projects/acme/deploy-runbook.md", url.Values{"content": {"no frontmatter"}, "base": {remote.Sha([]byte(edited))}}, b.srv.URL); code != http.StatusConflict || !strings.Contains(body, "did not save") {
		t.Errorf("save of a broken note: %d", code)
	}

	_, body = b.get("/changes/" + itoa(log[0].Seq))
	if !strings.Contains(body, `<ins><span class="sign">+</span>Merge to `+"`main`"+`, then promote from the release workflow.</ins>`) || !strings.Contains(body, "you, in the dashboard") {
		t.Errorf("change page:\n%s", body)
	}
	if code, body := b.post("/changes/"+itoa(log[0].Seq)+"/undo", nil, b.srv.URL); code != http.StatusOK || !strings.Contains(body, "Undone.") {
		t.Fatalf("undo: %d", code)
	}
	files, _ := store.Files()
	for _, f := range files {
		if f.Path == "projects/acme/deploy-runbook.md" && string(f.Content) != runbook {
			t.Errorf("after undo = %q", f.Content)
		}
	}
	if code, body := b.post("/changes/"+itoa(log[0].Seq)+"/undo", nil, b.srv.URL); code != http.StatusOK || !strings.Contains(body, "A later change to this file exists") {
		t.Errorf("undoing a replaced change: %d", code)
	}
}

// index cuts a library page down to its columns of notes.
func index(page string) string {
	_, cols, _ := strings.Cut(page, `<nav class="tabs"`)
	cols, _, _ = strings.Cut(cols, "</main>")
	return cols
}

func itoa(n int64) string {
	return strconv.FormatInt(n, 10)
}

func TestNewNote(t *testing.T) {
	store, b := signedIn(t)
	form := url.Values{"folder": {"acme"}, "kind": {"decision"}, "name": {"Rate limits per tenant"},
		"description": {"Per API key, not per IP"}, "body": {"Tracked in ENG-40."}}

	code, body := b.post("/new", form, b.srv.URL)
	if code != http.StatusOK || !strings.Contains(body, "Created, and added to its folder") {
		t.Fatalf("create: %d", code)
	}
	files, _ := store.Files()
	var index, created string
	for _, f := range files {
		switch f.Path {
		case "projects/acme/MEMORY.md":
			index = string(f.Content)
		case "projects/acme/rate-limits-per-tenant.md":
			created = string(f.Content)
		}
	}
	if !strings.Contains(created, "kind: decision") || !strings.Contains(created, "scope: project:acme") || !strings.Contains(created, "Tracked in ENG-40.") {
		t.Errorf("created note:\n%s", created)
	}
	if index != "- [Rate limits per tenant](rate-limits-per-tenant.md) — Per API key, not per IP\n" {
		t.Errorf("MEMORY.md = %q", index)
	}
	if code, body := b.post("/new", form, b.srv.URL); code != http.StatusUnprocessableEntity || !strings.Contains(body, "There is already a note") {
		t.Errorf("creating it twice: %d", code)
	}
	form.Set("folder", "../etc")
	if code, _ := b.post("/new", form, b.srv.URL); code != http.StatusUnprocessableEntity {
		t.Errorf("a folder outside the brain: %d", code)
	}
}

func TestGraph(t *testing.T) {
	_, b := signedIn(t)
	_, page := b.get("/graph")
	if !strings.Contains(page, `data-graph="{&#34;nodes&#34;:[`) || !strings.Contains(page, "3 notes · 1 links") {
		t.Fatalf("graph page:\n%s", page)
	}
	start := strings.Index(page, `data-graph="`) + len(`data-graph="`)
	raw := strings.NewReplacer("&#34;", `"`).Replace(page[start : start+strings.Index(page[start:], `"`)])
	var data graphData
	if err := json.Unmarshal([]byte(raw), &data); err != nil || len(data.Nodes) != 3 || len(data.Edges) != 1 {
		t.Fatalf("graph data %s: %v", raw, err)
	}
	a, z := data.Nodes[data.Edges[0][0]].Path, data.Nodes[data.Edges[0][1]].Path
	if a+" "+z != "projects/acme/deploy-runbook.md projects/acme/search.md" || data.Nodes[data.Edges[0][1]].State != "stale" {
		t.Errorf("edge %s - %s, nodes %+v", a, z, data.Nodes)
	}
	if _, note := b.get("/notes/projects/acme/search.md"); !strings.Contains(note, `class="graph local"`) || !strings.Contains(note, "graph.js") {
		t.Error("the note page has no local graph")
	}
	if _, note := b.get("/notes/me/use-uv.md"); strings.Contains(note, `class="graph local"`) {
		t.Error("a note without links got a local graph")
	}
}

func TestEachTokenSignsInToItsBrain(t *testing.T) {
	folder, err := remote.OpenFolder(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { folder.Close() })
	tokens := map[string]string{}
	for brain, name := range map[string]string{"alice": "deploy-runbook", "bob": "use-uv"} {
		store, _, err := folder.Create(brain)
		if err != nil {
			t.Fatal(err)
		}
		content := "---\nname: " + name + "\ndescription: A note of " + brain + "\nkind: reference\nscope: global\n---\nBody.\n"
		if _, _, err := store.Apply("desktop", []remote.Upload{{Path: "me/" + name + ".md", Sha: remote.Sha([]byte(content)), Content: []byte(content)}}); err != nil {
			t.Fatal(err)
		}
		if tokens[brain], err = store.NewToken("browser"); err != nil {
			t.Fatal(err)
		}
	}
	h, err := Handler(folder, slog.New(slog.NewTextHandler(io.Discard, nil)), Options{Devices: remote.NewDevices(), SignIns: remote.NewSignIns()})
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	jar, _ := cookiejar.New(nil)
	b := browser{t, srv, &http.Client{Jar: jar}}

	code, body := b.post("/login", url.Values{"token": {tokens["bob"]}}, srv.URL)
	if code != http.StatusOK || !strings.Contains(body, "use-uv") || strings.Contains(body, "deploy-runbook") {
		t.Fatalf("bob's library shows another brain or none: %d", code)
	}
	if !strings.Contains(body, `<span class="ws-host">bob</span>`) {
		t.Error("the sidebar does not name the brain")
	}
	if _, body := b.get("/notes/me/deploy-runbook.md"); strings.Contains(body, "A note of alice") {
		t.Error("bob's session opened a note of alice's brain")
	}
}

func TestAccountPage(t *testing.T) {
	folder, err := remote.OpenFolder(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { folder.Close() })
	store, _, err := folder.Create("bob")
	if err != nil {
		t.Fatal(err)
	}
	token, err := store.NewToken("browser")
	if err != nil {
		t.Fatal(err)
	}
	var asked *http.Request
	up := true
	service := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked = r
		if !up {
			http.Error(w, "down", http.StatusBadGateway)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"tone":"ok","headline":"You're in the beta.","detail":"Free while it lasts.",
			"notice":{"name":"Payment received.","detail":"The receipt is on its way."},
			"plan":{"name":"Beta"},
			"offers":[{"name":"€6 a month","detail":"Cancel any time.","action":"Subscribe monthly","url":"https://pay.example/month"},
			          {"name":"Sneaky","action":"Click","url":"javascript:alert(1)"}],
			"note":"Prices include taxes."}`)
	}))
	t.Cleanup(service.Close)
	h, err := Handler(folder, slog.New(slog.NewTextHandler(io.Discard, nil)), Options{
		Devices: remote.NewDevices(),
		SignIns: remote.NewSignIns(),
		Account: &AccountService{URL: service.URL + "/api/account/{account}/", Token: "admin-secret"},
	})
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	jar, _ := cookiejar.New(nil)
	b := browser{t, srv, &http.Client{Jar: jar}}
	if code, body := b.post("/login", url.Values{"token": {token}}, srv.URL); code != http.StatusOK || !strings.Contains(body, `href="/account"`) {
		t.Fatalf("the sidebar does not link to the Account page: %d", code)
	}

	req, _ := http.NewRequest(http.MethodGet, srv.URL+"/account?paid=1", nil)
	req.Header.Set("Cf-Ipcountry", "ES")
	res, err := b.client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := io.ReadAll(res.Body)
	res.Body.Close()
	body := string(raw)
	if asked == nil || asked.URL.Path != "/api/account/bob/" || asked.Header.Get("Authorization") != "Bearer admin-secret" {
		t.Fatalf("the service was not asked about bob with the admin token: %+v", asked)
	}
	if q := asked.URL.Query(); q.Get("country") != "ES" || q.Get("paid") != "1" {
		t.Errorf("the service was not told the country and the page's query: %s", asked.URL.RawQuery)
	}
	for _, want := range []string{"<h1>Account</h1>", "You&#39;re in the beta.", "Payment received.", `href="https://pay.example/month"`, "Subscribe monthly", "Prices include taxes.", `<code class="chip">bob</code>`, srv.URL[len("http://"):] + "/mcp"} {
		if !strings.Contains(body, want) {
			t.Errorf("the Account page lacks %q", want)
		}
	}
	if strings.Contains(body, "javascript:alert") {
		t.Error("a script link from the service reached the page")
	}

	up = false
	if code, body := b.get("/account"); code != http.StatusOK || !strings.Contains(body, "did not answer") || !strings.Contains(body, `<code class="chip">bob</code>`) || !strings.Contains(body, `role="alert"`) {
		t.Errorf("with the service down the page should still show the brain: %d", code)
	}
}

func TestWebhooksPage(t *testing.T) {
	folder, err := remote.OpenFolder(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { folder.Close() })
	store, _, err := folder.Create("bob")
	if err != nil {
		t.Fatal(err)
	}
	token, err := store.NewToken("browser")
	if err != nil {
		t.Fatal(err)
	}
	h, err := Handler(folder, slog.New(slog.NewTextHandler(io.Discard, nil)), Options{Webhooks: remote.Webhooks{GitHubSecret: "the server's"}, Devices: remote.NewDevices(), SignIns: remote.NewSignIns()})
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	jar, _ := cookiejar.New(nil)
	b := browser{t, srv, &http.Client{Jar: jar}}
	if code, _ := b.post("/login", url.Values{"token": {token}}, srv.URL); code != http.StatusOK {
		t.Fatalf("sign in: %d", code)
	}

	_, body := b.get("/webhooks")
	if !strings.Contains(body, srv.URL+"/hooks/bob/github") || !strings.Contains(body, srv.URL+"/hooks/bob/linear") || strings.Contains(body, "WONG_GITHUB_SECRET") || strings.Count(body, `<span class="pill gray">Off</span>`) != 2 {
		t.Fatalf("an account's webhooks page:\n%s", body)
	}
	if !strings.Contains(body, "Let me select individual events: Pushes and Issues") {
		t.Error("the page does not say to pick the issues events, which the reminders wait for")
	}
	if code, body := b.post("/webhooks/github", url.Values{"do": {"generate"}}, srv.URL); code != http.StatusOK || !strings.Contains(body, "A new secret is ready") {
		t.Errorf("make a secret: %d", code)
	}
	_, body = b.get("/webhooks")
	if secret, _ := store.HookSecret("github"); len(secret) != 64 || !strings.Contains(body, "<code>"+secret+"</code>") {
		t.Errorf("the secret made is not kept and shown: %q", secret)
	}
	if code, _ := b.post("/webhooks/linear", url.Values{"do": {"save"}, "secret": {" lin_wh_abc \n"}}, srv.URL); code != http.StatusOK {
		t.Errorf("save Linear's secret: %d", code)
	}
	if secret, _ := store.HookSecret("linear"); secret != "lin_wh_abc" {
		t.Errorf("Linear's secret = %q", secret)
	}
	if code, _ := b.post("/webhooks/linear", url.Values{"do": {"off"}}, srv.URL); code != http.StatusOK {
		t.Errorf("turn off: %d", code)
	}
	if secret, _ := store.HookSecret("linear"); secret != "" {
		t.Errorf("Linear's webhook is still on: %q", secret)
	}
	if code, _ := b.post("/webhooks/gitlab", url.Values{"do": {"generate"}}, srv.URL); code != http.StatusNotFound {
		t.Errorf("a webhook wong does not take: %d", code)
	}
	if code, _ := b.post("/webhooks/github", url.Values{"do": {"off"}}, "https://evil.example"); code != http.StatusForbidden {
		t.Errorf("a cross-site post: %d", code)
	}
}

func TestWebhooksPageOfASingleBrain(t *testing.T) {
	store, err := remote.Open(filepath.Join(t.TempDir(), "wong.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	token, err := store.NewToken("browser")
	if err != nil {
		t.Fatal(err)
	}
	h, err := Handler(store, slog.New(slog.NewTextHandler(io.Discard, nil)), Options{Webhooks: remote.Webhooks{GitHubSecret: "the server's"}, Devices: remote.NewDevices(), SignIns: remote.NewSignIns()})
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	jar, _ := cookiejar.New(nil)
	b := browser{t, srv, &http.Client{Jar: jar}}
	if code, _ := b.post("/login", url.Values{"token": {token}}, srv.URL); code != http.StatusOK {
		t.Fatalf("sign in: %d", code)
	}

	_, body := b.get("/webhooks")
	if !strings.Contains(body, srv.URL+"/hooks/github") || !strings.Contains(body, "<code>WONG_GITHUB_SECRET</code>") || strings.Contains(body, `action="/webhooks/github"`) || !strings.Contains(body, `action="/webhooks/linear"`) {
		t.Errorf("a single brain's webhooks page:\n%s", body)
	}
}

func TestConnectAMachine(t *testing.T) {
	store, err := remote.Open(filepath.Join(t.TempDir(), "wong.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	token, err := store.NewToken("browser")
	if err != nil {
		t.Fatal(err)
	}
	devices := remote.NewDevices()
	h, err := Handler(store, slog.New(slog.NewTextHandler(io.Discard, nil)), Options{Devices: devices, SignIns: remote.NewSignIns()})
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	jar, _ := cookiejar.New(nil)
	b := browser{t, srv, &http.Client{Jar: jar}}
	if code, _ := b.post("/login", url.Values{"token": {token}}, srv.URL); code != http.StatusOK {
		t.Fatalf("sign in: %d", code)
	}

	if _, body := b.get("/device"); !strings.Contains(body, "wong setup "+srv.URL+"</code>") || !strings.Contains(body, "install.sh | sh -s -- "+srv.URL) {
		t.Errorf("the page does not say what to run on the machine:\n%s", body)
	}
	if _, body := b.get("/"); !strings.Contains(body, "Connect a machine with <code>wong setup "+srv.URL+"</code>") {
		t.Errorf("an empty brain's library does not say how to fill it:\n%s", body)
	}
	if code, body := b.post("/device", url.Values{"code": {"BCDF-GHJK"}, "do": {"find"}}, srv.URL); code != http.StatusNotFound || !strings.Contains(body, "No machine is waiting") {
		t.Errorf("an unknown code: %d", code)
	}
	if _, err := store.NewToken("old-laptop"); err != nil {
		t.Fatal(err)
	}
	if _, body := b.get("/device"); !strings.Contains(body, "old-laptop") || !strings.Contains(body, "this session") {
		t.Errorf("the page does not list who has access:\n%s", body)
	}
	if _, body := b.post("/device/revoke", url.Values{"name": {"old-laptop"}}, srv.URL); !strings.Contains(body, "Revoke <b>old-laptop</b>?") {
		t.Errorf("revoking asks nothing first:\n%s", body)
	}
	if tokens, _ := store.Tokens(); len(tokens) != 2 {
		t.Fatalf("a token went before it was confirmed: %+v", tokens)
	}
	if _, body := b.post("/device/revoke", url.Values{"name": {"old-laptop"}, "confirm": {"1"}}, srv.URL); !strings.Contains(body, "Revoked. old-laptop") {
		t.Errorf("revoke:\n%s", body)
	}
	if tokens, _ := store.Tokens(); len(tokens) != 1 || tokens[0].Name != "browser" {
		t.Errorf("tokens after revoking = %+v", tokens)
	}
	secret, code, err := devices.Ask("browser", "192.0.2.7")
	if err != nil {
		t.Fatal(err)
	}
	typed := strings.ToLower(remote.ShowCode(code))
	_, body := b.post("/device", url.Values{"code": {typed}, "do": {"find"}}, srv.URL)
	if !strings.Contains(body, "192.0.2.7") || !strings.Contains(body, "already has a token") || !strings.Contains(body, "Connect and replace") {
		t.Fatalf("a machine asking for a name in use:\n%s", body)
	}
	_, body = b.post("/device", url.Values{"code": {typed}, "do": {"approve"}, "name": {"browser"}}, srv.URL)
	if !strings.Contains(body, "Connect and replace") {
		t.Error("a name in use was replaced without saying so")
	}
	if status, _, _, _ := devices.Poll(secret); status != remote.DeviceWaiting {
		t.Errorf("the machine was let in before replacing was confirmed: %v", status)
	}
	if _, body := b.post("/device", url.Values{"code": {typed}, "do": {"approve"}, "name": {"Work Laptop"}}, srv.URL); !strings.Contains(body, "Connected. work-laptop carries on") {
		t.Errorf("approve:\n%s", body)
	}
	if status, _, token, _ := devices.Poll(secret); status != remote.DeviceApproved || token == "" {
		t.Errorf("the machine got no token: %v", status)
	}

	_, other, _ := devices.Ask("phone", "192.0.2.8")
	if _, body := b.post("/device", url.Values{"code": {other}, "do": {"deny"}}, srv.URL); !strings.Contains(body, "Turned away") {
		t.Error("deny")
	}
	if code, _ := b.post("/device", url.Values{"code": {other}, "do": {"approve"}, "name": {"phone"}}, "https://evil.example"); code != http.StatusForbidden {
		t.Errorf("a cross-site approval: %d", code)
	}

	_, last, _ := devices.Ask("tablet", "192.0.2.9")
	for range maxWrongCodes - 1 {
		b.post("/device", url.Values{"code": {"BCDF-BCDF"}, "do": {"find"}}, srv.URL)
	}
	if code, body := b.post("/device", url.Values{"code": {last}, "do": {"find"}}, srv.URL); code != http.StatusTooManyRequests || strings.Contains(body, "192.0.2.9") {
		t.Errorf("a code after too many wrong ones: %d", code)
	}
}

func TestSignInLinksAndSigningOut(t *testing.T) {
	store, err := remote.Open(filepath.Join(t.TempDir(), "wong.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	links := remote.NewSignIns()
	h, err := Handler(store, slog.New(slog.NewTextHandler(io.Discard, nil)), Options{Devices: remote.NewDevices(), SignIns: links, SignInURL: "https://signup.example/login"})
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	jar, _ := cookiejar.New(nil)
	b := browser{t, srv, &http.Client{Jar: jar}}

	if _, body := b.get("/login"); !strings.Contains(body, `href="https://signup.example/login"`) || !strings.Contains(body, "Sign in with a token") {
		t.Errorf("the sign-in page does not send people to the sign-up service:\n%s", body)
	}
	if _, body := b.get("/login?next=%2Fgraph"); !strings.Contains(body, `href="https://signup.example/login?next=%2Fgraph"`) {
		t.Errorf("the sign-up service is not told where to come back:\n%s", body)
	}
	code, _ := links.Issue(store, "desktop", "/")
	if status, body := b.get("/signin/" + code); status != http.StatusOK || !strings.Contains(body, "<h1>Library</h1>") {
		t.Fatalf("a sign-in link did not land on the library: %d", status)
	}
	if status, body := b.get("/signin/" + code); status != http.StatusGone || !strings.Contains(body, "used or expired") {
		t.Errorf("a link used twice: %d", status)
	}
	session := jar.Cookies(mustURL(t, srv.URL))[0].Value
	if s, _ := store.Visit(session); s.Store == nil {
		t.Fatal("the cookie holds no session")
	}
	if code, _ := b.post("/logout", url.Values{}, srv.URL); code != http.StatusOK {
		t.Errorf("sign out: %d", code)
	}
	if s, _ := store.Visit(session); s.Store != nil {
		t.Error("signing out left the session open")
	}
}

func mustURL(t *testing.T, raw string) *url.URL {
	t.Helper()
	u, err := url.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	return u
}

func TestStorageShowsAgainstItsLimit(t *testing.T) {
	store, b := signedIn(t)
	if _, body := b.get("/"); strings.Contains(body, `class="storage"`) {
		t.Error("a brain without a size limit shows its storage")
	}
	store.SetLimits(remote.Limits{Size: 100 << 20})
	if _, body := b.get("/"); !strings.Contains(body, " of 100.0 MB</p>") {
		t.Errorf("the sidebar does not say how much of its room the brain takes:\n%s", body)
	}
}

func TestArchiveInTheDashboard(t *testing.T) {
	_, b := signedIn(t)
	req, _ := http.NewRequest(http.MethodPost, b.srv.URL+"/archive/projects/acme/deploy-runbook.md", nil)
	req.Header.Set("Origin", b.srv.URL)
	req.Header.Set("Accept", "application/json")
	resp, err := b.client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	var out map[string]string
	json.NewDecoder(resp.Body).Decode(&out)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || out["path"] != "projects/acme/archive/deploy-runbook.md" || !strings.HasPrefix(out["op"], "archive:") {
		t.Fatalf("archive: %d %v", resp.StatusCode, out)
	}

	_, body := b.get("/")
	if !strings.Contains(body, `<details class="archived">`) || !strings.Contains(body, `<li data-note="projects/acme/archive/deploy-runbook.md"`) || strings.Contains(body, `<tr data-note="projects/acme/archive/deploy-runbook.md"`) {
		t.Errorf("the library does not keep the archived note apart:\n%s", body)
	}
	_, body = b.get("/notes/projects/acme/archive/deploy-runbook.md")
	if !strings.Contains(body, "This note is archived.") || !strings.Contains(body, "data-archived") {
		t.Errorf("the note page does not say it is archived:\n%s", body)
	}
	if code, body := b.post("/unarchive/projects/acme/archive/deploy-runbook.md", url.Values{}, b.srv.URL); code != http.StatusOK || !strings.Contains(body, "Brought “deploy-runbook” back to acme.") {
		t.Errorf("bring it back: %d", code)
	}
}

func TestConnectAnApp(t *testing.T) {
	store, err := remote.Open(filepath.Join(t.TempDir(), "wong.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	token, _ := store.NewToken("browser")
	o, err := remote.NewOAuth(filepath.Join(t.TempDir(), "key"))
	if err != nil {
		t.Fatal(err)
	}
	h, err := Handler(store, slog.New(slog.NewTextHandler(io.Discard, nil)), Options{Devices: remote.NewDevices(), SignIns: remote.NewSignIns(), OAuth: o})
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(remote.OAuthHandler(o, slog.New(slog.NewTextHandler(io.Discard, nil))))
	t.Cleanup(srv.Close)
	resp, _ := http.Post(srv.URL+"/oauth/register", "application/json", strings.NewReader(`{"client_name":"Claude","redirect_uris":["https://claude.example/cb"]}`))
	var reg map[string]string
	json.NewDecoder(resp.Body).Decode(&reg)
	resp.Body.Close()

	web := httptest.NewServer(h)
	t.Cleanup(web.Close)
	jar, _ := cookiejar.New(nil)
	b := browser{t, web, &http.Client{Jar: jar, CheckRedirect: func(req *http.Request, via []*http.Request) error {
		if req.URL.Host == "claude.example" {
			return http.ErrUseLastResponse
		}
		return nil
	}}}
	params := url.Values{"response_type": {"code"}, "client_id": {reg["client_id"]}, "redirect_uri": {"https://claude.example/cb"},
		"state": {"s1"}, "code_challenge": {"abc"}, "code_challenge_method": {"S256"}}

	if _, body := b.get("/oauth/authorize?" + params.Encode()); !strings.Contains(body, "Sign in to wong") {
		t.Fatal("an anonymous visit was not sent to sign in first")
	}
	if code, body := b.post("/login", url.Values{"token": {token}, "next": {"/oauth/authorize?" + params.Encode()}}, web.URL); code != http.StatusOK || !strings.Contains(body, "<h1>Connect Claude</h1>") || !strings.Contains(body, "<code>claude.example</code>") {
		t.Fatalf("signing in did not come back to the approval: %d", code)
	}
	resp, err = b.client.Get(web.URL + "/oauth/authorize?" + params.Encode())
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if policy := resp.Header.Get("Content-Security-Policy"); !strings.Contains(policy, "form-action 'self' https://claude.example;") {
		t.Errorf("the approval's form cannot send the browser back to the app: %s", policy)
	}

	approve := func(do string) *url.URL {
		t.Helper()
		form := url.Values{"do": {do}}
		for k, v := range params {
			form[k] = v
		}
		req, _ := http.NewRequest(http.MethodPost, web.URL+"/oauth/authorize", strings.NewReader(form.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req.Header.Set("Origin", web.URL)
		resp, err := b.client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		u, _ := url.Parse(resp.Header.Get("Location"))
		return u
	}
	if u := approve("deny"); u.Host != "claude.example" || u.Query().Get("error") != "access_denied" || u.Query().Get("state") != "s1" {
		t.Errorf("deny went to %v", u)
	}
	if u := approve("approve"); u.Host != "claude.example" || u.Query().Get("code") == "" || u.Query().Get("state") != "s1" {
		t.Errorf("approve went to %v", u)
	}
	bad := url.Values{"response_type": {"code"}, "client_id": {reg["client_id"]}, "redirect_uri": {"https://evil.example/cb"}, "code_challenge": {"abc"}, "code_challenge_method": {"S256"}}
	if code, body := b.get("/oauth/authorize?" + bad.Encode()); code != http.StatusBadRequest || !strings.Contains(body, "not valid") {
		t.Errorf("a redirect the client did not register: %d", code)
	}
}

func TestASealedBrainShowsNoNotes(t *testing.T) {
	store, err := remote.Open(filepath.Join(t.TempDir(), "wong.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	if err := store.StartSeal("desktop", []byte("public"), []byte("wrapped"), []byte("public"), []byte("wrapped"), 0); err != nil {
		t.Fatal(err)
	}
	id := strings.Repeat("ab", 32)
	if _, _, err := store.Apply("desktop", []remote.Upload{{Path: id, Sha: "sum", Content: []byte("\x01sealed bytes")}}); err != nil {
		t.Fatal(err)
	}
	token, err := store.NewToken("browser")
	if err != nil {
		t.Fatal(err)
	}
	o, err := remote.NewOAuth(filepath.Join(t.TempDir(), "key"))
	if err != nil {
		t.Fatal(err)
	}
	h, err := Handler(store, slog.New(slog.NewTextHandler(io.Discard, nil)), Options{Devices: remote.NewDevices(), SignIns: remote.NewSignIns(), OAuth: o})
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	jar, _ := cookiejar.New(nil)
	b := browser{t, srv, &http.Client{Jar: jar}}
	if code, _ := b.post("/login", url.Values{"token": {token}}, srv.URL); code != http.StatusOK {
		t.Fatalf("sign in: %d", code)
	}
	reg := httptest.NewServer(remote.OAuthHandler(o, slog.New(slog.NewTextHandler(io.Discard, nil))))
	t.Cleanup(reg.Close)
	resp, err := http.Post(reg.URL+"/oauth/register", "application/json", strings.NewReader(`{"client_name":"Claude","redirect_uris":["https://claude.example/cb"]}`))
	if err != nil {
		t.Fatal(err)
	}
	var client map[string]string
	json.NewDecoder(resp.Body).Decode(&client)
	resp.Body.Close()
	params := url.Values{"response_type": {"code"}, "client_id": {client["client_id"]}, "redirect_uri": {"https://claude.example/cb"},
		"code_challenge": {"abc"}, "code_challenge_method": {"S256"}}
	if code, body := b.get("/oauth/authorize?" + params.Encode()); code != http.StatusOK || !strings.Contains(body, "<h1>Connect Claude</h1>") ||
		!strings.Contains(body, "wong keys cloud-ai on") || strings.Contains(body, strings.Repeat("ab", 32)) {
		t.Errorf("connecting an app to a sealed brain should ask, warn that it reads nothing yet, and list no file: %d", code)
	}
	for _, path := range []string{"/", "/graph", "/history", "/notes/me/use-uv.md"} {
		if code, body := b.get(path); code != http.StatusOK || !strings.Contains(body, "Your notes are encrypted") || strings.Contains(body, "sealed bytes") {
			t.Errorf("%s on a sealed brain: %d", path, code)
		}
	}
	if code, body := b.get("/device"); code != http.StatusOK || strings.Contains(body, "Your notes are encrypted") || strings.Contains(body, strings.Repeat("ab", 32)) {
		t.Errorf("Connect a machine should still work on a sealed brain: %d", code)
	}
}

func TestTheRailLinksTheStatusPageWhenTheServiceHasOne(t *testing.T) {
	_, b := signedIn(t)
	if _, body := b.get("/"); strings.Contains(body, "Service status") {
		t.Error("a server without a status page links one")
	}

	store, err := remote.Open(filepath.Join(t.TempDir(), "wong.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	token, err := store.NewToken("browser")
	if err != nil {
		t.Fatal(err)
	}
	h, err := Handler(store, slog.New(slog.NewTextHandler(io.Discard, nil)), Options{Devices: remote.NewDevices(), SignIns: remote.NewSignIns(), StatusURL: "https://status.example/"})
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	jar, _ := cookiejar.New(nil)
	cloud := browser{t, srv, &http.Client{Jar: jar}}
	if code, body := cloud.post("/login", url.Values{"token": {token}}, srv.URL); code != http.StatusOK || !strings.Contains(body, `href="https://status.example/" rel="noopener">`) {
		t.Errorf("the rail of a service with a status page:\n%s", body)
	}
}

func TestThisWeek(t *testing.T) {
	_, b := signedIn(t)
	code, body := b.get("/week")
	if code != http.StatusOK {
		t.Fatalf("GET /week: %d", code)
	}
	for _, want := range []string{
		"<h1>This week</h1>",
		`<p class="tally">3 changes to 3 notes from desktop: 3 new.</p>`,
		"<span>search</span>",
		"No correction from the GitHub or Linear webhooks closed this week.",
		`<a class="callout red" href="/corrections">`,
		"<b>1 correction is open.</b> 1 note contradicts its sources.",
		`href="/week" aria-current="page"`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("the week lacks %q", want)
		}
	}
}

func TestThisWeekLeavesTheRemindersOut(t *testing.T) {
	store, b := signedIn(t)
	r, err := reminder.New("Delete the old note", "acme", "", "", reminder.ByUser, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if err := store.SaveReminder("codex", r); err != nil {
		t.Fatal(err)
	}
	if _, body := b.get("/week"); !strings.Contains(body, `<p class="tally">3 changes to 3 notes from desktop: 3 new.</p>`) || strings.Contains(body, r.ID) {
		t.Errorf("the week takes a reminder for a note:\n%s", body)
	}
}

func TestThisWeekLeavesTheLibrariansFilesOut(t *testing.T) {
	store, b := signedIn(t)
	if _, _, err := store.Apply("laptop", []remote.Upload{{Path: remote.LibrarianDir + "/ab12.json", Sha: remote.Sha([]byte("{}")), Content: []byte("{}")}}); err != nil {
		t.Fatal(err)
	}
	if _, body := b.get("/week"); !strings.Contains(body, `<p class="tally">3 changes to 3 notes from desktop: 3 new.</p>`) || strings.Contains(body, "ab12") {
		t.Errorf("the week takes a file of the librarian for a note:\n%s", body)
	}
}

func TestWeeklyEmailOnTheAccountPage(t *testing.T) {
	folder, err := remote.OpenFolder(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { folder.Close() })
	store, _, err := folder.Create("bob")
	if err != nil {
		t.Fatal(err)
	}
	token, err := store.NewToken("browser")
	if err != nil {
		t.Fatal(err)
	}
	var email string
	var confirmed bool
	service := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer admin-secret" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		switch r.Method + " " + r.URL.Path {
		case "GET /api/account/bob/":
			json.NewEncoder(w).Encode(map[string]any{"plan": map[string]string{"name": "Beta"}, "digest": map[string]any{"email": email, "confirmed": confirmed}})
		case "POST /api/account/bob/digest/":
			var in struct{ Email string }
			json.NewDecoder(r.Body).Decode(&in)
			if strings.HasPrefix(in.Email, "no@") {
				w.WriteHeader(http.StatusUnprocessableEntity)
				io.WriteString(w, `{"error":"That address bounced before; write another one."}`)
				return
			}
			email, confirmed = in.Email, false
			io.WriteString(w, `{}`)
		case "DELETE /api/account/bob/digest/":
			email, confirmed = "", false
			w.WriteHeader(http.StatusNoContent)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(service.Close)
	h, err := Handler(folder, slog.New(slog.NewTextHandler(io.Discard, nil)), Options{
		Devices: remote.NewDevices(), SignIns: remote.NewSignIns(),
		Account: &AccountService{URL: service.URL + "/api/account/{account}/", Token: "admin-secret"},
	})
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	jar, _ := cookiejar.New(nil)
	b := browser{t, srv, &http.Client{Jar: jar}}
	if code, _ := b.post("/login", url.Values{"token": {token}}, srv.URL); code != http.StatusOK {
		t.Fatalf("sign in: %d", code)
	}

	if _, body := b.get("/account"); !strings.Contains(body, `<h2 id="weekly-h">Weekly email</h2>`) || !strings.Contains(body, `name="email" type="email"`) {
		t.Fatalf("the Account page offers no weekly email:\n%s", body)
	}
	if code, body := b.post("/account/digest", url.Values{"email": {"not an address"}}, srv.URL); code != http.StatusUnprocessableEntity || !strings.Contains(body, "Write an email address") {
		t.Errorf("a bad address: %d", code)
	}
	if code, body := b.post("/account/digest", url.Values{"email": {"no@example.com"}}, srv.URL); code != http.StatusUnprocessableEntity || !strings.Contains(body, "That address bounced before") {
		t.Errorf("an address the service refuses: %d", code)
	}
	if code, body := b.post("/account/digest", url.Values{"email": {"bob@example.com"}}, srv.URL); code != http.StatusOK ||
		!strings.Contains(body, "We sent a link to <strong>bob@example.com</strong>") || !strings.Contains(body, "waiting for you to open the link") || strings.Contains(body, `name="email" type="email"`) {
		t.Errorf("starting the weekly email: %d\n%s", code, body)
	}
	confirmed = true
	if _, body := b.get("/account"); !strings.Contains(body, "Stop the weekly email") || strings.Contains(body, "waiting for you") {
		t.Errorf("a confirmed weekly email:\n%s", body)
	}
	if code, body := b.post("/account/digest", url.Values{"stop": {"1"}}, srv.URL); code != http.StatusOK || email != "" || !strings.Contains(body, `name="email" type="email"`) {
		t.Errorf("stopping the weekly email: %d, email %q", code, email)
	}
}

func TestConnectGitHub(t *testing.T) {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	reach := map[string]string{"ghu_mine": `[{"id": 7, "account": {"login": "acme", "type": "Organization"}}]`, "ghu_other": `[]`}
	gh := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/login/oauth/access_token":
			r.ParseForm()
			fmt.Fprintf(w, `{"access_token": "ghu_%s"}`, r.Form.Get("code"))
		case "/user/installations":
			fmt.Fprintf(w, `{"installations": %s}`, reach[strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")])
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(gh.Close)
	data, _ := json.Marshal(map[string]any{"id": 42, "slug": "wong-test", "client_id": "Iv1.test", "client_secret": "s", "webhook_secret": "w",
		"pem": string(pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(key)}))})
	app, err := remote.SaveGitHubApp(filepath.Join(t.TempDir(), "app.json"), data)
	if err != nil {
		t.Fatal(err)
	}
	app.API, app.Web = gh.URL, gh.URL
	links, err := remote.OpenLinks(filepath.Join(t.TempDir(), "links.json"))
	if err != nil {
		t.Fatal(err)
	}
	store, err := remote.Open(filepath.Join(t.TempDir(), "wong.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	token, _ := store.NewToken("browser")
	h, err := Handler(store, slog.New(slog.NewTextHandler(io.Discard, nil)), Options{Webhooks: remote.Webhooks{App: app, Links: links}, Devices: remote.NewDevices(), SignIns: remote.NewSignIns()})
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	jar, _ := cookiejar.New(nil)
	b := browser{t, srv, &http.Client{Jar: jar, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}
	if code, _ := b.post("/login", url.Values{"token": {token}}, srv.URL); code != http.StatusSeeOther {
		t.Fatalf("sign in: %d", code)
	}
	if _, body := b.get("/webhooks"); !strings.Contains(body, gh.URL+"/apps/wong-test/installations/new") || !strings.Contains(body, "Connect GitHub") {
		t.Fatalf("the page offers no app:\n%s", body)
	}

	state := func(installation string) string {
		t.Helper()
		resp, err := b.client.Get(srv.URL + "/webhooks/github/setup?installation_id=" + installation)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		to := mustURL(t, resp.Header.Get("Location"))
		if to.Path != "/login/oauth/authorize" || to.Query().Get("redirect_uri") != srv.URL+"/webhooks/github/callback" {
			t.Fatalf("setup sent the browser to %s", to)
		}
		return to.Query().Get("state")
	}
	if _, body := b.get("/webhooks/github/callback?error=access_denied&error_description=The+user+has+denied+your+application+access.&state=" + state("7")); !strings.Contains(body, "did not let wong in, so nothing changed: The user has denied your application access.") {
		t.Errorf("a refusal on GitHub:\n%s", body)
	}
	s := state("7")
	if code, body := b.get("/webhooks/github/callback?code=other&state=" + s); code != http.StatusOK || !strings.Contains(body, "cannot reach that installation") {
		t.Errorf("an installation the user cannot reach: %d\n%s", code, body)
	}
	if got := links.Of("github", ""); len(got) != 0 {
		t.Fatalf("linked %+v", got)
	}
	s = state("7")
	if code, _ := b.get("/webhooks/github/callback?code=mine&state=" + s); code != http.StatusSeeOther {
		t.Fatalf("callback: %d", code)
	}
	if got := links.Of("github", ""); len(got) != 1 || got[0].ID != "7" || got[0].Name != "acme" || !strings.HasSuffix(got[0].URL, "/organizations/acme/settings/installations/7") {
		t.Fatalf("links = %+v", got)
	}
	if _, body := b.get("/webhooks/github/callback?code=mine&state=" + s); !strings.Contains(body, "expired or was used") {
		t.Errorf("a used state worked again:\n%s", body)
	}
	if code, _ := b.post("/webhooks/github/unlink", url.Values{"id": {"7"}}, srv.URL); code != http.StatusSeeOther || len(links.Of("github", "")) != 0 {
		t.Errorf("unlink: %d, links %+v", code, links.Of("github", ""))
	}
}

func TestConnectLinear(t *testing.T) {
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/oauth/token":
			r.ParseForm()
			if r.Form.Get("code_verifier") == "" || r.Form.Get("code") != "good" {
				http.Error(w, `{"error": "invalid_grant"}`, http.StatusBadRequest)
				return
			}
			w.Write([]byte(`{"access_token": "lin_oauth_x", "refresh_token": "r", "expires_in": 86399}`))
		case "/graphql":
			w.Write([]byte(`{"data": {"organization": {"id": "org-acme", "name": "Acme"}}}`))
		}
	}))
	t.Cleanup(api.Close)
	links, err := remote.OpenLinks(filepath.Join(t.TempDir(), "links.json"))
	if err != nil {
		t.Fatal(err)
	}
	store, err := remote.Open(filepath.Join(t.TempDir(), "wong.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	token, _ := store.NewToken("browser")
	app := &remote.LinearApp{OAuth: linear.OAuth{ClientID: "client", Web: "https://linear.test", API: api.URL}, WebhookSecret: "s"}
	h, err := Handler(store, slog.New(slog.NewTextHandler(io.Discard, nil)), Options{Webhooks: remote.Webhooks{Linear: app, Links: links}, Devices: remote.NewDevices(), SignIns: remote.NewSignIns()})
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	jar, _ := cookiejar.New(nil)
	b := browser{t, srv, &http.Client{Jar: jar, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}
	if code, _ := b.post("/login", url.Values{"token": {token}}, srv.URL); code != http.StatusSeeOther {
		t.Fatalf("sign in: %d", code)
	}
	if _, body := b.get("/webhooks"); !strings.Contains(body, `href="/webhooks/linear/connect"`) {
		t.Fatalf("the page offers no Connect Linear:\n%s", body)
	}
	state := func() string {
		t.Helper()
		resp, err := b.client.Get(srv.URL + "/webhooks/linear/connect")
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		to := mustURL(t, resp.Header.Get("Location"))
		if to.Host != "linear.test" || to.Query().Get("code_challenge") == "" || to.Query().Get("redirect_uri") != srv.URL+"/webhooks/linear/callback" {
			t.Fatalf("connect sent the browser to %s", to)
		}
		return to.Query().Get("state")
	}
	if _, body := b.get("/webhooks/linear/callback?error=access_denied&state=" + state()); !strings.Contains(body, "did not let wong in") {
		t.Errorf("a refusal:\n%s", body)
	}
	if code, _ := b.get("/webhooks/linear/callback?code=good&state=" + state()); code != http.StatusSeeOther {
		t.Fatalf("callback: %d", code)
	}
	if got := links.Of("linear", ""); len(got) != 1 || got[0].ID != "org-acme" {
		t.Fatalf("links = %+v", got)
	}
	if h, err := store.Handoff("desktop"); err != nil || h.Kind != "token" || !strings.Contains(string(h.Blob), "lin_oauth_x") {
		t.Fatalf("handoff = %+v %v", h, err)
	}
	if _, body := b.get("/webhooks"); !strings.Contains(body, "Acme") || !strings.Contains(body, "Disconnect") {
		t.Errorf("the page does not show the workspace:\n%s", body)
	}
	if code, _ := b.post("/webhooks/linear/unlink", url.Values{"id": {"org-acme"}}, srv.URL); code != http.StatusSeeOther || len(links.Of("linear", "")) != 0 {
		t.Fatalf("disconnect: %d %+v", code, links.Of("linear", ""))
	}
	if h, _ := store.Handoff("desktop"); h.Kind != "forget" {
		t.Errorf("after disconnecting, the machines are told %+v", h)
	}
}

func TestADashboardElsewhereShowsTheServersRail(t *testing.T) {
	server, err := remote.Open(filepath.Join(t.TempDir(), "wong.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { server.Close() })
	token, _ := server.NewToken("desktop")
	h, err := Handler(server, slog.New(slog.NewTextHandler(io.Discard, nil)), Options{Devices: remote.NewDevices(), SignIns: remote.NewSignIns(), StatusURL: "https://status.example.com/"})
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)

	resp, err := http.Get(srv.URL + "/browser/rail")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Errorf("an anonymous rail: %d", resp.StatusCode)
	}

	copyStore, err := remote.Open(filepath.Join(t.TempDir(), "copy.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { copyStore.Close() })
	local, _ := copyStore.NewToken("you")
	ch, err := Handler(copyStore, slog.New(slog.NewTextHandler(io.Discard, nil)), Options{Devices: remote.NewDevices(), SignIns: remote.NewSignIns(), Upstream: &Upstream{URL: srv.URL, Token: token}})
	if err != nil {
		t.Fatal(err)
	}
	copySrv := httptest.NewServer(ch)
	t.Cleanup(copySrv.Close)
	jar, _ := cookiejar.New(nil)
	b := browser{t, copySrv, &http.Client{Jar: jar}}
	if code, _ := b.post("/login", url.Values{"token": {local}}, copySrv.URL); code != http.StatusOK {
		t.Fatalf("sign in: %d", code)
	}
	_, body := b.get("/")
	if !strings.Contains(body, "<span>desktop</span>") || strings.Contains(body, "<span>you</span>") {
		t.Errorf("the copy's rail lists its own machines, not the server's:\n%s", body)
	}
	if !strings.Contains(body, `href="https://status.example.com/"`) {
		t.Errorf("the copy's rail lacks the server's status page:\n%s", body)
	}
	if !strings.Contains(body, `href="`+srv.URL+`/device"`) || !strings.Contains(body, `href="`+srv.URL+`/webhooks"`) {
		t.Errorf("the copy sends Connect a machine or Webhooks to its own pages, not the server's:\n%s", body)
	}
}
