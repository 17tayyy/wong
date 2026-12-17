// Package dashboard serves the web view of the brain: the library, corrections, history and undo.
package dashboard

import (
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"fmt"
	"html/template"
	"io/fs"
	"log/slog"
	"net/http"
	"net/url"
	"path"
	"regexp"
	"strings"
	"time"

	"github.com/17tayyy/wong/internal/remote"
)

const cookieName = "wong_token"

//go:embed templates/*.html
var templateFS embed.FS

//go:embed static
var staticFS embed.FS

// Options are what the dashboard shares with the rest of the server: the webhook secrets it sets for a single brain,
// which the dashboard shows but cannot change, the machines waiting to be let in, the one-time sign-in links, the
// OAuth server that MCP clients ask to be approved, where people without a token sign in, such as wong cloud's
// sign-in with GitHub, the sign-up service that describes each account's plan on the Account page, the page that
// says whether the service works, and, for a dashboard that runs from a sealed brain's copy elsewhere, the server
// whose account, status page and machines its rail shows, and whether that dashboard runs where wong check and the
// webhooks' tasks do not reach, as in a browser, so its pages say so instead of that nothing is outdated.
type Options struct {
	Webhooks  remote.Webhooks
	Devices   *remote.Devices
	SignIns   *remote.SignIns
	OAuth     *remote.OAuth
	SignInURL string
	Account   *AccountService
	Keyring   Keyring
	StatusURL string
	Upstream  *Upstream
	NoChecks  bool
}

// Dashboard serves the brains a server keeps; each request sees the one its session opens, as store.
type Dashboard struct {
	brains   remote.Brains
	opts     Options
	guesses  *guesses
	connects *connects
	store    *remote.Store
	account  string
	log      *slog.Logger
	pages    map[string]*template.Template
	revoking string
}

// Handler serves the dashboard; every page but the sign-in asks for a session, opened with a token or a sign-in link
// and kept in a cookie.
func Handler(brains remote.Brains, log *slog.Logger, opts Options) (http.Handler, error) {
	d := &Dashboard{brains: brains, opts: opts, guesses: &guesses{wrong: map[string][]time.Time{}}, connects: &connects{m: map[string]connect{}}, log: log, pages: map[string]*template.Template{}}
	layout, err := template.New("layout.html").Funcs(funcs).ParseFS(templateFS, "templates/layout.html")
	if err != nil {
		return nil, err
	}
	for _, page := range []string{"library", "note", "edit", "new", "graph", "corrections", "history", "week", "change", "skills", "webhooks", "device", "authorize", "login", "account", "sealed", "encryption", "suspended"} {
		t, err := template.Must(layout.Clone()).ParseFS(templateFS, "templates/"+page+".html")
		if err != nil {
			return nil, err
		}
		d.pages[page] = t
	}
	static, _ := fs.Sub(staticFS, "static")

	mux := http.NewServeMux()
	mux.Handle("GET /static/", http.StripPrefix("/static/", cacheFor(http.FileServerFS(static))))
	mux.HandleFunc("POST /blocks/{path...}", d.session((*Dashboard).saveBlock))
	mux.HandleFunc("POST /description/{path...}", d.session((*Dashboard).saveDescription))
	mux.HandleFunc("POST /rename/{path...}", d.session((*Dashboard).rename))
	mux.HandleFunc("POST /move/{path...}", d.session((*Dashboard).move))
	mux.HandleFunc("POST /delete/{path...}", d.session((*Dashboard).deleteNote))
	mux.HandleFunc("POST /archive/{path...}", d.session(func(d *Dashboard, w http.ResponseWriter, r *http.Request, machine string) {
		d.archive(w, r, machine, false)
	}))
	mux.HandleFunc("POST /unarchive/{path...}", d.session(func(d *Dashboard, w http.ResponseWriter, r *http.Request, machine string) {
		d.archive(w, r, machine, true)
	}))
	mux.HandleFunc("POST /ops/{op}/undo", d.session((*Dashboard).undoOp))
	mux.HandleFunc("GET /login", d.login)
	mux.HandleFunc("POST /login", d.loginSubmit)
	mux.HandleFunc("POST /logout", d.logout)
	mux.HandleFunc("GET /signin/{code}", d.signIn)
	mux.HandleFunc("GET /{$}", d.session((*Dashboard).library))
	mux.HandleFunc("GET /notes/{path...}", d.session((*Dashboard).note))
	mux.HandleFunc("POST /notes/{path...}", d.session((*Dashboard).save))
	mux.HandleFunc("GET /edit/{path...}", d.session((*Dashboard).edit))
	mux.HandleFunc("GET /new", d.session((*Dashboard).newForm))
	mux.HandleFunc("POST /new", d.session((*Dashboard).create))
	mux.HandleFunc("GET /graph", d.session((*Dashboard).graph))
	mux.HandleFunc("GET /corrections", d.session((*Dashboard).corrections))
	mux.HandleFunc("GET /history", d.session((*Dashboard).history))
	mux.HandleFunc("GET /week", d.session((*Dashboard).week))
	mux.HandleFunc("GET /changes/{seq}", d.session((*Dashboard).change))
	mux.HandleFunc("POST /changes/{seq}/undo", d.session((*Dashboard).undo))
	mux.HandleFunc("POST /changes/{seq}/restore", d.session((*Dashboard).restore))
	mux.HandleFunc("GET /skills", d.session((*Dashboard).skills))
	mux.HandleFunc("GET /webhooks", d.session((*Dashboard).webhooks))
	mux.HandleFunc("GET /browser/rail", d.railJSON)
	mux.HandleFunc("GET /encryption", d.session((*Dashboard).encryption))
	d.browserRoutes(mux)
	mux.HandleFunc("POST /encryption", d.session((*Dashboard).changeEncryption))
	mux.HandleFunc("POST /webhooks/{hook}", d.session((*Dashboard).setWebhook))
	mux.HandleFunc("GET /webhooks/github/setup", d.session((*Dashboard).githubSetup))
	mux.HandleFunc("GET /webhooks/github/link", d.session((*Dashboard).githubLink))
	mux.HandleFunc("GET /webhooks/github/callback", d.session((*Dashboard).githubCallback))
	mux.HandleFunc("POST /webhooks/github/unlink", d.session((*Dashboard).githubUnlink))
	mux.HandleFunc("GET /webhooks/linear/connect", d.session((*Dashboard).linearConnect))
	mux.HandleFunc("GET /webhooks/linear/callback", d.session((*Dashboard).linearCallback))
	mux.HandleFunc("POST /webhooks/linear/unlink", d.session((*Dashboard).linearUnlink))
	if opts.OAuth != nil {
		mux.HandleFunc("GET /oauth/authorize", d.session((*Dashboard).authorize))
		mux.HandleFunc("POST /oauth/authorize", d.session((*Dashboard).authorize))
	}
	if opts.Account != nil {
		mux.HandleFunc("GET /account", d.session((*Dashboard).accountPage))
		mux.HandleFunc("POST /account/delete", d.session((*Dashboard).deleteAccount))
		mux.HandleFunc("POST /account/digest", d.session((*Dashboard).changeDigest))
	}
	mux.HandleFunc("GET /export", d.session((*Dashboard).export))
	mux.HandleFunc("GET /device", d.session((*Dashboard).device))
	mux.HandleFunc("POST /device", d.session((*Dashboard).approveDevice))
	mux.HandleFunc("POST /device/revoke", d.session((*Dashboard).revokeMachine))
	return securityHeaders(mux), nil
}

type handler func(d *Dashboard, w http.ResponseWriter, r *http.Request, machine string)

// session lets a request through to the brain its cookie's token opens, and refuses cross-site form posts.
func (d *Dashboard) session(next handler) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var s remote.Session
		if c, err := r.Cookie(cookieName); err == nil {
			if s, err = d.brains.Visit(c.Value); err != nil {
				d.fail(w, err)
				return
			}
		}
		if s.Store == nil {
			http.Redirect(w, r, "/login?next="+url.QueryEscape(r.URL.RequestURI()), http.StatusSeeOther)
			return
		}
		if r.Method == http.MethodPost && !sameOrigin(r) {
			http.Error(w, "cross-site request refused", http.StatusForbidden)
			return
		}
		if readsNotes(r.URL.Path) {
			sealed, err := s.Store.Sealed()
			if err != nil {
				d.fail(w, err)
				return
			}
			if sealed {
				next = (*Dashboard).sealedPage
			}
		}
		if err := s.Store.Usable(); err != nil {
			next = func(d *Dashboard, w http.ResponseWriter, r *http.Request, machine string) {
				d.suspendedPage(w, r, machine, err)
			}
		}
		next(&Dashboard{brains: d.brains, opts: d.opts, guesses: d.guesses, connects: d.connects, store: s.Store, account: s.Account, log: d.log, pages: d.pages}, w, r, s.Machine)
	}
}

func sameOrigin(r *http.Request) bool {
	origin := r.Header.Get("Origin")
	if origin == "" {
		origin = r.Header.Get("Referer")
	}
	u, err := url.Parse(origin)
	return err == nil && u.Host == r.Host
}

func (d *Dashboard) login(w http.ResponseWriter, r *http.Request) {
	next := safeNext(r.URL.Query().Get("next"))
	d.render(w, "login", page{Title: "Sign in", Next: next, SignInURL: d.signInURL(next)})
}

// signInURL is where people without a token sign in, told to come back to next.
func (d *Dashboard) signInURL(next string) string {
	if d.opts.SignInURL == "" || next == "/" {
		return d.opts.SignInURL
	}
	u, err := url.Parse(d.opts.SignInURL)
	if err != nil {
		return d.opts.SignInURL
	}
	q := u.Query()
	q.Set("next", next)
	u.RawQuery = q.Encode()
	return u.String()
}

func (d *Dashboard) loginSubmit(w http.ResponseWriter, r *http.Request) {
	if !sameOrigin(r) {
		http.Error(w, "cross-site request refused", http.StatusForbidden)
		return
	}
	token := strings.TrimSpace(r.FormValue("token"))
	next := safeNext(r.FormValue("next"))
	s, err := d.brains.Auth(token)
	if err != nil {
		d.fail(w, err)
		return
	}
	if token == "" || s.Store == nil {
		w.WriteHeader(http.StatusUnauthorized)
		d.render(w, "login", page{Title: "Sign in", Next: next, SignInURL: d.signInURL(next), Error: d.unknownToken()})
		return
	}
	d.openSession(w, r, s.Store, s.Machine, next)
}

// signIn spends a one-time link, made by wong open or a sign-up service, and opens a session on its brain.
func (d *Dashboard) signIn(w http.ResponseWriter, r *http.Request) {
	link, ok := d.opts.SignIns.Redeem(r.PathValue("code"))
	if !ok {
		w.WriteHeader(http.StatusGone)
		d.render(w, "login", page{Title: "Sign in", Next: "/", SignInURL: d.opts.SignInURL, Error: "That sign-in link was used or expired. Links work once, for two minutes."})
		return
	}
	d.openSession(w, r, link.Store, link.Via, safeNext(link.Next))
}

func (d *Dashboard) openSession(w http.ResponseWriter, r *http.Request, store *remote.Store, via, next string) {
	session, err := store.NewSession(via)
	if err != nil {
		d.fail(w, err)
		return
	}
	http.SetCookie(w, &http.Cookie{Name: cookieName, Value: session, Path: "/", HttpOnly: true, Secure: secure(r),
		SameSite: http.SameSiteLaxMode, MaxAge: int(remote.SessionTTL.Seconds())})
	http.Redirect(w, r, next, http.StatusSeeOther)
}

func (d *Dashboard) logout(w http.ResponseWriter, r *http.Request) {
	if !sameOrigin(r) {
		http.Error(w, "cross-site request refused", http.StatusForbidden)
		return
	}
	if c, err := r.Cookie(cookieName); err == nil {
		if s, err := d.brains.Visit(c.Value); err == nil && s.Store != nil {
			if err := s.Store.EndSession(c.Value); err != nil {
				d.fail(w, err)
				return
			}
		}
	}
	http.SetCookie(w, &http.Cookie{Name: cookieName, Value: "", Path: "/", HttpOnly: true, Secure: secure(r),
		SameSite: http.SameSiteLaxMode, MaxAge: -1})
	http.Redirect(w, r, "/login", http.StatusSeeOther)
}

func secure(r *http.Request) bool {
	return r.TLS != nil || r.Header.Get("X-Forwarded-Proto") == "https"
}

// safeNext keeps a redirect target inside the dashboard.
func safeNext(next string) string {
	if !strings.HasPrefix(next, "/") || strings.HasPrefix(next, "//") || strings.HasPrefix(next, "/\\") {
		return "/"
	}
	return next
}

func (d *Dashboard) render(w http.ResponseWriter, name string, p page) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	if err := d.pages[name].ExecuteTemplate(w, "layout.html", p); err != nil {
		d.log.Error("dashboard render", "page", name, "err", err)
	}
}

func (d *Dashboard) fail(w http.ResponseWriter, err error) {
	d.log.Error("dashboard", "err", err)
	http.Error(w, "internal error", http.StatusInternalServerError)
}

// csp is the dashboard's content security policy; forms may also go to formTarget, an origin, when one is given.
func csp(formTarget string) string {
	return "default-src 'self'; img-src 'self' data:; style-src 'self'; style-src-attr 'unsafe-inline'; script-src 'self'; " +
		"frame-ancestors 'none'; form-action 'self'" + strings.TrimRight(" "+formTarget, " ") + "; base-uri 'none'"
}

func securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Content-Security-Policy", csp(""))
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "same-origin")
		next.ServeHTTP(w, r)
	})
}

func cacheFor(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("v") == assetVersion {
			w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
		} else {
			w.Header().Set("Cache-Control", "public, max-age=86400")
		}
		next.ServeHTTP(w, r)
	})
}

// assetVersion changes whenever a static file does, so browsers fetch the new one.
var assetVersion = func() string {
	h := sha256.New()
	fs.WalkDir(staticFS, ".", func(p string, e fs.DirEntry, err error) error {
		if err == nil && !e.IsDir() {
			data, _ := staticFS.ReadFile(p)
			h.Write([]byte(p))
			h.Write(data)
		}
		return nil
	})
	return hex.EncodeToString(h.Sum(nil))[:12]
}()

// quotedRE is a name a finding quotes between backquotes, such as what changed of the file it is about.
var quotedRE = regexp.MustCompile("`([^`]+)`")

var funcs = template.FuncMap{
	"day": func(t time.Time) string {
		if t.IsZero() {
			return "never"
		}
		if t.Year() != time.Now().Year() {
			return t.Local().Format("2 Jan 2006")
		}
		return t.Local().Format("2 Jan")
	},
	"stamp": func(t time.Time) string { return t.Local().Format("2 Jan 15:04") },
	"join":  strings.Join,
	"when": func(t time.Time) string {
		if y, m, d := t.Local().Date(); time.Now().Format("2006-01-02") == time.Date(y, m, d, 0, 0, 0, 0, time.Local).Format("2006-01-02") {
			return t.Local().Format("15:04")
		}
		return t.Local().Format("2 Jan")
	},
	"ago":  ago,
	"code": remote.ShowCode,
	"message": func(s string) template.HTML {
		return template.HTML(quotedRE.ReplaceAllString(template.HTMLEscapeString(s), `<code class="chip">$1</code>`))
	},
	"days": func(t time.Time) int {
		if t.IsZero() {
			return 0
		}
		return max(0, int(time.Since(t).Hours()/24))
	},
	"notePath": notePath,
	"asset":    func(name string) string { return "/static/" + name + "?v=" + assetVersion },
	"folder":   folderOf,
	"title":    func(p string) string { return strings.TrimSuffix(path.Base(p), ".md") },
	"signer":   signer,
	"who":      who,
	"icon": func(name string) template.HTML {
		return template.HTML(`<svg class="i" aria-hidden="true"><use href="/static/icons.svg?v=` + assetVersion + `#` + template.HTMLEscapeString(name) + `"></use></svg>`)
	},
	"lineOp": func(op lineOp) string { return [...]string{"same", "added", "removed"}[op] },
	"viewIcon": func(id string) string {
		return map[string]string{"": "list-filter", "pending": "triangle-alert", "old": "clock", "week": "calendar", "read": "eye"}[id]
	},
}

func ago(t time.Time) string {
	d := time.Since(t)
	switch {
	case t.IsZero():
		return "never"
	case d < time.Minute:
		return "just now"
	case d < time.Hour:
		return fmt.Sprintf("%d min ago", int(d.Minutes()))
	case d < 24*time.Hour:
		return fmt.Sprintf("%d h ago", int(d.Hours()))
	default:
		return fmt.Sprintf("%d days ago", int(d.Hours()/24))
	}
}

// folderOf names the shelf of a path, archived or not: "me", a project id, or the path's own folder.
func folderOf(p string) string {
	if id, ok := remote.NoteProject(p); ok {
		return id
	}
	if id, ok := remote.ArchivedProject(p); ok {
		return id
	}
	return path.Dir(p)
}

// signer says who made a change: a machine, or you in this dashboard.
func signer(machine string) string {
	if strings.HasPrefix(machine, dashboardPrefix) {
		return "you, in the dashboard"
	}
	return machine
}

// who is signer in a few words, for tight places.
func who(machine string) string {
	if strings.HasPrefix(machine, dashboardPrefix) {
		return "you"
	}
	return machine
}

const dashboardPrefix = "dashboard:"

// unknownToken is what the sign-in page says of a token the server does not know, with how to make one only on a
// server whose people sign in with tokens.
func (d *Dashboard) unknownToken() string {
	if d.opts.SignInURL != "" {
		return "That token is not one this server knows."
	}
	return "That token is not one this server knows. Create one with wong serve --new-token <name>."
}
