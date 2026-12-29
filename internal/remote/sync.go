package remote

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/17tayyy/wong/internal/linear"
	"github.com/17tayyy/wong/memory"
	"github.com/17tayyy/wong/memory/note"
	"github.com/17tayyy/wong/memory/reminder"
	"github.com/17tayyy/wong/memory/search"
	"github.com/17tayyy/wong/memory/secrets"
)

const (
	statePath    = ".wong/sync.json"
	conflictsDir = ".wong/conflicts"
)

var ownFolders = []string{".git", ".wong", ".obsidian", ".trash"}

// State is what this machine last synced: the server's cursor, each file's sha, the conflicts left to resolve, the notes it keeps to itself, and whether the brain was sealed then.
type State struct {
	Cursor    int64             `json:"cursor"`
	Files     map[string]string `json:"files"`
	Conflicts map[string]string `json:"conflicts,omitempty"`
	Local     []string          `json:"local,omitempty"`
	Sealed    bool              `json:"sealed,omitempty"`
	Server    string            `json:"server,omitempty"`
}

type Result struct {
	Updated   []string
	Deleted   []string
	Pushed    []string
	Conflicts []string
	Refused   []Refusal
}

// Refusal is a file a push held back, and why, never with the secret it may hold.
type Refusal struct {
	Path   string `json:"path"`
	Reason string `json:"reason"`
}

// Synced reports whether a file of the brain, by its slash path, syncs: all but each machine's own folders, git's, wong's and Obsidian's.
func Synced(rel string) bool {
	top, _, _ := strings.Cut(rel, "/")
	return rel != "" && rel != "." && top != ".." && !slices.Contains(ownFolders, top)
}

// Kept reports whether a file of the brain is a note with visibility: local, which stays on this machine.
func Kept(path string, data []byte) (bool, error) {
	if !strings.HasSuffix(path, ".md") {
		return false, nil
	}
	return note.KeptLocal(data)
}

// Leaks says what looks like a secret in a file of the brain, by line and kind, or "" when it has none. Linear's
// token, which Connect Linear gave the machines to share, is the one secret the brain keeps on purpose.
func Leaks(path string, data []byte) string {
	if bytes.IndexByte(data, 0) >= 0 || (path == linear.TokenFile && linear.IsToken(data)) {
		return ""
	}
	found := secrets.Scan(data)
	if len(found) == 0 {
		return ""
	}
	advice := "take it out"
	if strings.HasSuffix(path, ".md") {
		advice += ", or set visibility: local to keep the note on this machine"
	}
	return fmt.Sprintf("it holds what looks like a secret, at %s: %s", secrets.List(found), advice)
}

// Pull applies the server's changes to the files this machine has not changed since its last sync, and to none of the notes it keeps to itself.
func Pull(ctx context.Context, c *Client, brain string) (Result, error) {
	var res Result
	if err := c.Unlock(ctx); err != nil {
		return res, err
	}
	st, err := c.load(ctx, brain)
	if err != nil {
		return res, err
	}
	changes, cursor, err := c.Changes(ctx, st.Cursor)
	if err != nil {
		return res, err
	}
	known, err := c.known(brain, st)
	if err != nil {
		return res, err
	}
	for _, ch := range changes {
		ch, ok, err := c.unseal(ch, known)
		if err != nil {
			return res, err
		}
		if !ok {
			continue
		}
		if err := ValidPath(ch.Path); err != nil {
			return res, err
		}
		data, err := os.ReadFile(filepath.Join(brain, ch.Path))
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return res, err
		}
		localSha := ""
		if err == nil {
			localSha = c.sum(data)
		}
		if kept, _ := Kept(ch.Path, data); kept {
			if !slices.Contains(st.Local, ch.Path) {
				st.Local = append(st.Local, ch.Path)
				slices.Sort(st.Local)
			}
			continue
		}
		_, waiting := st.Conflicts[ch.Path]
		switch {
		case localSha == ch.Sha:
			st.synced(ch.Path, ch.Sha)
		case ch.Sha == st.Files[ch.Path] && !waiting:
		case localSha == st.Files[ch.Path]:
			if err := apply(brain, ch); err != nil {
				return res, err
			}
			st.synced(ch.Path, ch.Sha)
			if ch.Deleted {
				res.Deleted = append(res.Deleted, ch.Path)
			} else {
				res.Updated = append(res.Updated, ch.Path)
			}
		default:
			if merged, err := st.mergeReminder(brain, ch); err != nil {
				return res, err
			} else if merged {
				res.Updated = append(res.Updated, ch.Path)
				continue
			}
			if err := st.conflict(brain, ch); err != nil {
				return res, err
			}
			res.Conflicts = append(res.Conflicts, ch.Path)
		}
	}
	st.Cursor = cursor
	return res, st.saveAt(brain, c.statePath())
}

// Push sends every file changed since the last sync but those waiting on a conflict, the notes kept on this machine, and
// the files it refuses: those with what looks like a secret, and the notes with characters nobody sees or orders to the agent.
func Push(ctx context.Context, c *Client, brain string) (Result, error) {
	res, merged, err := pushOnce(ctx, c, brain)
	if err != nil || !merged {
		return res, err
	}
	again, _, err := pushOnce(ctx, c, brain)
	again.Pushed = append(res.Pushed, again.Pushed...)
	return again, err
}

// pushOnce is a Push that says whether it merged a reminder that changed on both sides, which is left to push again.
func pushOnce(ctx context.Context, c *Client, brain string) (res Result, merged bool, err error) {
	if err := c.Unlock(ctx); err != nil {
		return res, merged, err
	}
	st, err := c.load(ctx, brain)
	if err != nil {
		return res, merged, err
	}
	local, kept, err := walk(brain, c.sum)
	if err != nil {
		return res, merged, err
	}
	var pushes, left []Upload
	hold := func(path, sha, why string) {
		res.Refused = append(res.Refused, Refusal{path, why})
		left = append(left, Upload{Path: path, Base: st.Files[path], Sha: sha})
	}
	for path, sha := range local {
		if _, waiting := st.Conflicts[path]; waiting || sha == st.Files[path] || kept[path] {
			continue
		}
		data, err := os.ReadFile(filepath.Join(brain, path))
		if err != nil {
			return res, merged, err
		}
		if _, err := Kept(path, data); err != nil {
			hold(path, sha, err.Error())
			continue
		}
		if leak := Leaks(path, data); leak != "" {
			hold(path, sha, leak)
			continue
		}
		if why := memory.Unfit(path, data, c.Rules); why != "" && !c.Mirror {
			hold(path, sha, why)
			continue
		}
		info, err := os.Stat(filepath.Join(brain, path))
		if err != nil {
			return res, merged, err
		}
		pushes = append(pushes, Upload{Path: path, Base: st.Files[path], Sha: sha, Content: data, Modified: info.ModTime().UTC().Format(time.RFC3339Nano)})
	}
	slices.SortFunc(res.Refused, func(a, b Refusal) int { return strings.Compare(a.Path, b.Path) })
	changed := false
	for path, synced := range st.Files {
		if _, ok := local[path]; ok {
			continue
		}
		if slices.Contains(st.Local, path) {
			delete(st.Files, path)
			changed = true
			continue
		}
		if _, waiting := st.Conflicts[path]; !waiting {
			pushes = append(pushes, Upload{Path: path, Base: synced})
		}
	}
	pushes = withoutMoved(pushes, left)
	keptNow := slices.Sorted(maps.Keys(kept))
	changed = changed || !slices.Equal(keptNow, st.Local)
	st.Local = keptNow
	if len(pushes) == 0 {
		if changed {
			return res, merged, st.saveAt(brain, c.statePath())
		}
		return res, merged, nil
	}
	slices.SortFunc(pushes, func(a, b Upload) int { return strings.Compare(a.Path, b.Path) })
	sealed, known, err := c.seal(pushes)
	if err != nil {
		return res, merged, err
	}
	answer, err := c.push(ctx, sealed)
	if err != nil {
		return res, merged, err
	}
	res.Refused = append(res.Refused, answer.Refused...)
	slices.SortFunc(res.Refused, func(a, b Refusal) int { return strings.Compare(a.Path, b.Path) })
	sent := map[string]string{}
	for _, p := range pushes {
		sent[p.Path] = p.Sha
	}
	for _, name := range answer.Accepted {
		path, ok := known[name]
		if !ok {
			continue
		}
		st.synced(path, sent[path])
		res.Pushed = append(res.Pushed, path)
	}
	for _, ch := range answer.Conflicts {
		ch, ok, err := c.unseal(ch, known)
		if err != nil {
			return res, merged, err
		}
		if !ok {
			continue
		}
		if ok, err := st.mergeReminder(brain, ch); err != nil {
			return res, merged, err
		} else if ok {
			merged = true
			continue
		}
		if err := st.conflict(brain, ch); err != nil {
			return res, merged, err
		}
		res.Conflicts = append(res.Conflicts, ch.Path)
	}
	return res, merged, st.saveAt(brain, c.statePath())
}

// Resolve ends a conflict keeping this machine's version (pushed next time) or the server's, each with the date it was
// written on: choosing one says nothing of whether it still holds.
func Resolve(brain, path string, keepLocal bool) error {
	st, err := LoadState(brain)
	if err != nil {
		return err
	}
	serverSha, ok := st.Conflicts[path]
	if !ok {
		return fmt.Errorf("%s has no conflict", path)
	}
	copyPath := filepath.Join(brain, conflictsDir, path)
	if !keepLocal {
		target := filepath.Join(brain, path)
		if serverSha == "" {
			if err := os.Remove(target); err != nil && !errors.Is(err, fs.ErrNotExist) {
				return err
			}
		} else {
			data, err := os.ReadFile(copyPath)
			if err != nil {
				return err
			}
			info, err := os.Stat(copyPath)
			if err != nil {
				return err
			}
			if err := replace(brain, path, data, info.ModTime().UTC().Format(time.RFC3339Nano)); err != nil {
				return err
			}
		}
	}
	st.Files[path] = serverSha
	if serverSha == "" {
		delete(st.Files, path)
	}
	delete(st.Conflicts, path)
	if err := os.Remove(copyPath); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return st.save(brain)
}

// LoadState reads what this machine last synced with its server.
func LoadState(brain string) (State, error) {
	return loadState(brain, statePath)
}

func loadState(brain, path string) (State, error) {
	st := State{Files: map[string]string{}, Conflicts: map[string]string{}}
	data, err := os.ReadFile(filepath.Join(brain, path))
	if errors.Is(err, fs.ErrNotExist) {
		return st, nil
	}
	if err != nil {
		return st, err
	}
	if err := json.Unmarshal(data, &st); err != nil {
		return st, fmt.Errorf("%s: %w", path, err)
	}
	if st.Files == nil {
		st.Files = map[string]string{}
	}
	if st.Conflicts == nil {
		st.Conflicts = map[string]string{}
	}
	return st, nil
}

// load reads what this machine last synced. A state from before another machine sealed the brain names files by their
// sha256 and counts from a cursor whose changes are gone: it starts over from the sealed files, taking as the last
// synced version of each the server's when the server did not change it since, so this machine's edits push, or this
// machine's when it did not, so the server's apply. A file changed on both sides conflicts, and one the server no
// longer has stays here to push again.
func (c *Client) load(ctx context.Context, brain string) (State, error) {
	st, err := loadState(brain, c.statePath())
	if err != nil {
		return st, err
	}
	if st.Server != c.URL {
		st.Cursor, st.Server = 0, c.URL
	}
	if c.Key == nil || st.Sealed {
		return st, nil
	}
	st.Sealed = true
	if st.Cursor == 0 && len(st.Files) == 0 && len(st.Conflicts) == 0 {
		return st, nil
	}
	changes, _, err := c.Changes(ctx, 0)
	if err != nil {
		return st, err
	}
	server := map[string][]byte{}
	for _, ch := range changes {
		if ch, ok, err := c.unseal(ch, map[string]string{}); err != nil {
			return st, err
		} else if ok && !ch.Deleted {
			server[ch.Path] = ch.Content
		}
	}
	files := map[string]string{}
	for path, sha := range st.Files {
		content, ok := server[path]
		if !ok {
			continue
		}
		if Sha(content) == sha {
			files[path] = c.sum(content)
		} else if data, err := os.ReadFile(filepath.Join(brain, path)); err == nil && Sha(data) == sha {
			files[path] = c.sum(data)
		}
	}
	conflicts := map[string]string{}
	for path, sha := range st.Conflicts {
		if data, err := os.ReadFile(filepath.Join(brain, conflictsDir, path)); err == nil && sha != "" {
			conflicts[path] = c.sum(data)
		} else {
			conflicts[path] = ""
		}
	}
	st.Cursor, st.Files, st.Conflicts = 0, files, conflicts
	return st, nil
}

func (st *State) synced(path, sha string) {
	if sha == "" {
		delete(st.Files, path)
	} else {
		st.Files[path] = sha
	}
	delete(st.Conflicts, path)
}

// mergeReminder joins the server's version of a reminder with this machine's, when both changed it, so that nobody has
// to settle a conflict to know that one was done; it is false for any other file.
func (st *State) mergeReminder(brain string, ch Change) (bool, error) {
	if _, ok := reminder.IDOf(ch.Path); !ok || ch.Deleted || ch.Sha == "" {
		return false, nil
	}
	target := filepath.Join(brain, ch.Path)
	data, err := os.ReadFile(target)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	merged, err := reminder.Merge(ch.Path, data, ch.Content)
	if err != nil {
		return false, nil
	}
	st.synced(ch.Path, ch.Sha)
	return true, writeFile(target, merged, "")
}

// conflict keeps the server's version of a file under .wong/conflicts, leaving this machine's untouched.
func (st *State) conflict(brain string, ch Change) error {
	st.Conflicts[ch.Path] = ch.Sha
	copyPath := filepath.Join(brain, conflictsDir, ch.Path)
	if ch.Deleted || ch.Sha == "" {
		if err := os.Remove(copyPath); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		return nil
	}
	return writeFile(copyPath, ch.Content, ch.Modified)
}

func (st *State) save(brain string) error {
	return st.saveAt(brain, statePath)
}

func (st *State) saveAt(brain, path string) error {
	data, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return err
	}
	return writeFile(filepath.Join(brain, path), append(data, '\n'), "")
}

// statePath is where the client keeps what it last synced: State when set, for a brain that syncs with more than one
// server, or the brain's own sync state.
func (c *Client) statePath() string {
	if c.State != "" {
		return c.State
	}
	return statePath
}

func apply(brain string, ch Change) error {
	target := filepath.Join(brain, ch.Path)
	if ch.Deleted || ch.Sha == "" {
		if err := os.Remove(target); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		dir := filepath.Dir(target)
		for dir != filepath.Clean(brain) && os.Remove(dir) == nil {
			dir = filepath.Dir(dir)
		}
		return nil
	}
	return replace(brain, ch.Path, ch.Content, ch.Modified)
}

// replace writes a version of a file of the brain with its date. The search tells a file that changed by its size and
// date, which two versions can share, so its cache goes.
func replace(brain, path string, data []byte, modified string) error {
	if err := writeFile(filepath.Join(brain, path), data, modified); err != nil {
		return err
	}
	return os.RemoveAll(search.CacheDir(brain))
}

func writeFile(path string, data []byte, modified string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	if err := os.WriteFile(path, data, 0o644); err != nil {
		return err
	}
	if t, err := time.Parse(time.RFC3339Nano, modified); err == nil {
		return os.Chtimes(path, t, t)
	}
	return nil
}

// sum is the sha a file syncs with: the sha256 of its content, or for a sealed brain the brain key's HMAC of it.
func (c *Client) sum(data []byte) string {
	if c.Key != nil {
		return c.Key.Sum(data)
	}
	return Sha(data)
}

// seal turns the uploads of a sealed brain into blobs under their ids, and returns the path each name stands for; a
// brain in the clear goes as it is.
func (c *Client) seal(pushes []Upload) ([]Upload, map[string]string, error) {
	known := map[string]string{}
	if c.Key == nil {
		for _, p := range pushes {
			known[p.Path] = p.Path
		}
		return pushes, known, nil
	}
	sealed := make([]Upload, 0, len(pushes))
	for _, p := range pushes {
		u := Upload{Path: c.Key.ID(p.Path), Base: p.Base, Sha: p.Sha, Modified: p.Modified}
		if p.Sha != "" {
			var err error
			if _, u.Content, err = c.Key.Seal(p.Path, p.Content); err != nil {
				return nil, nil, err
			}
		}
		known[u.Path] = p.Path
		sealed = append(sealed, u)
	}
	return sealed, known, nil
}

// known maps the ids of a sealed brain to the paths this machine has or last synced, for the deletions the server
// reports without content to decrypt.
func (c *Client) known(brain string, st State) (map[string]string, error) {
	known := map[string]string{}
	if c.Key == nil {
		return known, nil
	}
	local, _, err := walk(brain, c.sum)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	for path := range local {
		known[c.Key.ID(path)] = path
	}
	for path := range st.Files {
		known[c.Key.ID(path)] = path
	}
	for path := range st.Conflicts {
		known[c.Key.ID(path)] = path
	}
	return known, nil
}

// unseal turns a change of a sealed brain back into its path and content; a deletion of a file this machine never had
// is skipped. A blob that does not open, because it was changed or does not belong to this brain, is an error.
func (c *Client) unseal(ch Change, known map[string]string) (Change, bool, error) {
	if c.Key == nil {
		return ch, true, nil
	}
	if ch.Deleted || ch.Sha == "" {
		path, ok := known[ch.Path]
		ch.Path = path
		return ch, ok, nil
	}
	path, content, err := c.Key.Open(ch.Path, ch.Content)
	if err != nil {
		return ch, false, fmt.Errorf("a file from the server does not decrypt with this brain's key: %w", err)
	}
	known[ch.Path] = path
	ch.Path, ch.Content = path, content
	return ch, true, nil
}

// walk returns the sum of every file in the brain that syncs, and which of them are notes kept on this machine.
func walk(brain string, sum func([]byte) string) (map[string]string, map[string]bool, error) {
	files, kept := map[string]string{}, map[string]bool{}
	err := filepath.WalkDir(brain, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(brain, path)
		rel = filepath.ToSlash(rel)
		if d.IsDir() {
			if rel != "." && !Synced(rel) {
				return filepath.SkipDir
			}
			return nil
		}
		if !d.Type().IsRegular() {
			return nil
		}
		data, err := os.ReadFile(path)
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		if err != nil {
			return err
		}
		files[rel] = sum(data)
		if ok, _ := Kept(rel, data); ok {
			kept[rel] = true
		}
		return nil
	})
	return files, kept, err
}
