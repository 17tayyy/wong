package check

import (
	"cmp"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/17tayyy/wong/memory/note"
)

// changedLead is how the message of a finding on a cited file that changed since the note starts.
const changedLead = "changed on "

// Change is a file a note cites in its sources, as it cites it, that changed in git after the note was last
// confirmed, and when; Gone when it is no longer there.
type Change struct {
	File string
	When time.Time
	Gone bool
}

// Mark is how a note whose sources changed is marked where it reaches an agent: to review, and why.
func Mark(changes []Change) string {
	if len(changes) == 0 {
		return ""
	}
	parts := make([]string, len(changes))
	for i, c := range changes {
		did := "changed"
		if c.Gone {
			did = "was deleted"
		}
		parts[i] = fmt.Sprintf("%s %s on %s", c.File, did, day(c.When))
	}
	return "to review: " + strings.Join(parts, ", ")
}

// Changed says whether a finding is about a cited file that changed after the note was last confirmed: what the
// hooks and the tasks' notes mark as the note is used.
func (f Finding) Changed() bool {
	return f.Severity == Review && strings.HasPrefix(f.Message, changedLead)
}

// Since is when what a note says was last confirmed: the end of the day of its verified date, or else when it was
// last written, its file's date or metadata.modified.
func Since(n *note.Note, written time.Time) time.Time {
	if !n.Verified.IsZero() {
		return n.Verified.AddDate(0, 0, 1)
	}
	last, _ := n.LastWrite(written)
	return last
}

// Cache keeps when each file of a repository last changed in git, by the commit the repository is at, so that a note
// is checked as an agent uses it without running the whole check. Its file is rewritten by Save.
type Cache struct {
	path  string
	repos map[string]*cachedRepo
	heads map[string]string
	dirty bool
}

type cachedRepo struct {
	Head string `json:"head"`
	// Files are when each path last changed, in Unix seconds, 0 when git has no commit of it.
	Files map[string]int64 `json:"files"`
}

// maxCachedRepos is how many repositories and refs a cache keeps; it forgets the rest.
const maxCachedRepos = 32

// OpenCache reads the cache kept at path; an empty path keeps it in memory only.
func OpenCache(path string) *Cache {
	c := &Cache{path: path, repos: map[string]*cachedRepo{}, heads: map[string]string{}}
	if path == "" {
		return c
	}
	if data, err := os.ReadFile(path); err == nil {
		_ = json.Unmarshal(data, &c.repos)
		if c.repos == nil {
			c.repos = map[string]*cachedRepo{}
		}
	}
	return c
}

// Save writes what the cache learned since it was opened, when it learned anything.
func (c *Cache) Save() error {
	if c.path == "" || !c.dirty {
		return nil
	}
	if len(c.repos) > maxCachedRepos {
		for _, k := range slices.Sorted(func(yield func(string) bool) {
			for k := range c.repos {
				if _, used := c.heads[k]; !used && !yield(k) {
					return
				}
			}
		}) {
			if len(c.repos) <= maxCachedRepos {
				break
			}
			delete(c.repos, k)
		}
	}
	data, err := json.Marshal(c.repos)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(c.path), 0o755); err != nil {
		return err
	}
	tmp := c.path + ".new"
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, c.path)
}

// LastChange is when the file or folder rel of the repository at dir last changed in a commit of ref, HEAD when
// empty; zero when git has none, or cannot tell.
func (c *Cache) LastChange(dir, ref, rel string) time.Time {
	key := dir + "\x00" + ref
	head, ok := c.heads[key]
	if !ok {
		out, err := git(dir, "", "rev-parse", "--verify", "-q", cmp.Or(ref, "HEAD")+"^{commit}")
		head = strings.TrimSpace(out)
		if err != nil {
			head = ""
		}
		c.heads[key] = head
	}
	if head == "" {
		return time.Time{}
	}
	r := c.repos[key]
	if r == nil || r.Head != head {
		r = &cachedRepo{Head: head, Files: map[string]int64{}}
		c.repos[key] = r
	}
	rel = strings.TrimSuffix(filepath.ToSlash(rel), "/")
	unix, ok := r.Files[rel]
	if !ok {
		out, err := git(dir, "", "log", "-1", "--format=%ct", head, "--", rel)
		if err != nil {
			return time.Time{}
		}
		unix, _ = strconv.ParseInt(strings.TrimSpace(out), 10, 64)
		r.Files[rel], c.dirty = unix, true
	}
	if unix == 0 {
		return time.Time{}
	}
	return time.Unix(unix, 0)
}

// gone says whether rel is no longer in the repository at dir: in its working tree, or in ref when it is set.
func (c *Cache) gone(dir, ref, rel string) bool {
	if ref == "" {
		_, err := os.Stat(filepath.Join(dir, filepath.FromSlash(rel)))
		return os.IsNotExist(err)
	}
	_, err := git(dir, "", "cat-file", "-e", c.heads[dir+"\x00"+ref]+":"+strings.TrimSuffix(rel, "/"))
	return err != nil
}

// Changes are the files a note cites in its sources, as file:<repo>/<path>, of the repositories in dirs by the name
// the notes cite them by, that changed in git after since, ref's commits counting when it is set and each
// repository's own otherwise.
func (c *Cache) Changes(sources []string, dirs map[string]string, ref string, since time.Time) []Change {
	if since.IsZero() {
		return nil
	}
	var out []Change
	for _, s := range sources {
		path, ok := strings.CutPrefix(s, "file:")
		if !ok {
			continue
		}
		name, rel, ok := strings.Cut(fileAnchorRE.ReplaceAllString(strings.TrimSpace(path), ""), "/")
		if !ok || rel == "" {
			continue
		}
		dir, ok := dirs[name]
		if !ok {
			for n, d := range dirs {
				if strings.EqualFold(n, name) {
					dir, ok = d, true
				}
			}
		}
		if !ok {
			continue
		}
		when := c.LastChange(dir, ref, rel)
		if !when.After(since) {
			continue
		}
		out = append(out, Change{File: strings.TrimSuffix(path, "/"), When: when, Gone: c.gone(dir, ref, rel)})
	}
	return out
}

// Links are the notes a note links to, in its text, its sources and what it supersedes, by name.
func Links(n *note.Note) []string {
	r := extract(n.Description + "\n" + n.Body)
	r.addSources(n.Sources)
	for _, s := range n.Supersedes {
		if !slices.Contains(r.links, s) {
			r.links = append(r.links, s)
		}
	}
	return r.links
}

// BrokenLink is what the check says of a link to a note that does not exist.
const BrokenLink = "links to a note that does not exist"
