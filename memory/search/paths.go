package search

import (
	"path"
	"regexp"
	"slices"
	"strings"

	"github.com/17tayyy/wong/memory/note"
)

var (
	urlRE     = regexp.MustCompile(`\S+://\S+`)
	pathRE    = regexp.MustCompile(`[\p{L}\p{N}_.\-/*~]+`)
	fileExtRE = regexp.MustCompile(`^[^.]+.*\.[A-Za-z][A-Za-z0-9]{0,5}$`)
)

// mention is a file or folder a text names: a path from a repository's root, or a file's name alone.
type mention struct {
	path   string
	folder bool
}

func mentioned(text string) []mention {
	var out []mention
	for _, tok := range pathRE.FindAllString(urlRE.ReplaceAllString(text, " "), -1) {
		if m, ok := mentionOf(tok, false); ok && !slices.Contains(out, m) {
			out = append(out, m)
		}
	}
	return out
}

// mentionOf is the file or folder tok names, if it names one: a path, a file's name, or anything when named says
// it is one.
func mentionOf(tok string, named bool) (mention, bool) {
	tok = strings.TrimLeft(strings.TrimPrefix(tok, "./"), "/")
	tok = strings.TrimRight(tok, ".-")
	folder := strings.HasSuffix(tok, "/")
	tok = strings.TrimRight(tok, "/")
	if tok == "" || strings.ContainsAny(tok, "*~") {
		return mention{}, false
	}
	file := fileExtRE.MatchString(path.Base(tok))
	if !named && !strings.Contains(tok, "/") && !file && !folder {
		return mention{}, false
	}
	return mention{path: tok, folder: folder || !file}, true
}

// pathScore is how closely a note's sources and applies_to reach the files and folders a text names: 10 for the
// same file, 8 for a file of the same name, 6 for a folder holding it or held in it, 3 for a file of the same folder.
// With no repository, a source's first folder may be its repository's or not.
func pathScore(n Doc, repo string, mentions []mention) int {
	best := 0
	for _, src := range n.Sources {
		rest, ok := strings.CutPrefix(src, "file:")
		if !ok {
			continue
		}
		rest = strings.TrimSuffix(lineAnchor.ReplaceAllString(rest, ""), "/")
		refs := []string{rest}
		if first, inside, ok := strings.Cut(rest, "/"); ok && strings.EqualFold(first, repo) {
			refs = []string{inside}
		} else if ok && repo == "" {
			refs = append(refs, inside)
		}
		for _, ref := range refs {
			for _, m := range mentions {
				best = max(best, reachPath(ref, m))
			}
		}
	}
	for _, g := range n.AppliesTo {
		for _, m := range mentions {
			best = max(best, reachGlob(g, repo, m))
		}
	}
	return best
}

var lineAnchor = regexp.MustCompile(`(:\d+)+$|#.*$`)

func reachPath(ref string, m mention) int {
	switch {
	case !m.folder && !strings.Contains(m.path, "/"):
		if path.Base(ref) == m.path {
			return 8
		}
	case ref == m.path:
		return 10
	case strings.HasPrefix(m.path, ref+"/") || strings.HasPrefix(ref, m.path+"/"):
		return 6
	case !m.folder && path.Dir(ref) == path.Dir(m.path) && path.Dir(ref) != ".":
		return 3
	}
	return 0
}

func reachGlob(g, repo string, m mention) int {
	if !m.folder && !strings.Contains(m.path, "/") {
		if base := path.Base(g); strings.Trim(base, "*") != "" {
			if ok, _ := path.Match(base, m.path); ok {
				return 8
			}
		}
		return 0
	}
	if note.MatchGlob(g, m.path) || note.MatchGlob(g, repo+"/"+m.path) {
		return 10
	}
	literal := g
	if i := strings.IndexAny(g, "*?["); i >= 0 {
		literal = g[:strings.LastIndex(g[:i], "/")+1]
	}
	literal = strings.TrimSuffix(literal, "/")
	switch {
	case literal == "":
	case m.folder && (strings.HasPrefix(literal+"/", m.path+"/") || note.MatchGlob(g, m.path+"/x")):
		return 6
	case !m.folder && literal == path.Dir(m.path):
		return 3
	}
	return 0
}
