package check

import (
	"fmt"
	"hash/fnv"
	"path"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/17tayyy/wong/memory/note"
)

var (
	lineAnchorRE = regexp.MustCompile(`(:\d+)+$`)
	callRE       = regexp.MustCompile(`\([\w\s,.*&\[\]]*\)$`)
	qualifiedRE  = regexp.MustCompile(`^[A-Za-z_]\w*((\.|::|#)[A-Za-z_]\w*)+$`)
	hostNameRE   = regexp.MustCompile(`\.(com|org|net|io|dev|app)$`)
	// symbolRE finds the words that are code wherever they are written: camelCase, snake_case, pkg.Name and --flags.
	symbolRE = regexp.MustCompile(`--[a-z][\w-]+|\b[a-z]\w*\.[A-Z]\w*|\b[A-Za-z]\w*(_\w+|[a-z0-9][A-Z]\w*)`)
	letterRE = regexp.MustCompile(`\pL`)
)

// commonWords are the names that say nothing of a file, being in any or written like code without being it.
var commonWords = []string{"true", "false", "nil", "null", "none", "undefined", "main", "master", "head", "github", "gitlab", "javascript", "typescript", "macos"}

// maxTouched is how many of the names a change touched are said.
const maxTouched = 4

// touch is what the changes of a file say of a note that cites it: whether to review it, and the names they touched.
type touch struct {
	Review bool     `json:"review,omitempty"`
	Names  []string `json:"names,omitempty"`
}

// namesOf are what a note names: the identifiers and paths between backquotes in its text, its keys, and the words of
// its text that can only be code, which many notes write without backquotes.
func namesOf(n *note.Note) []string {
	text := n.Description + "\n" + n.Body
	var spans []string
	for _, m := range backtickRE.FindAllStringSubmatch(text, -1) {
		spans = append(spans, m[1])
	}
	var out []string
	for _, s := range slices.Concat(spans, n.Keys, symbolRE.FindAllString(text, -1)) {
		for _, name := range spanNames(s) {
			if len(name) > 2 && letterRE.MatchString(name) && !slices.Contains(commonWords, strings.ToLower(name)) && !slices.Contains(out, name) {
				out = append(out, name)
			}
		}
	}
	return out
}

// spanNames are the names in a backquoted span or a key, as the code has them: Cache.Changes() is Changes.
func spanNames(span string) []string {
	if f, ok := fileRef(span); ok {
		return []string{f}
	}
	s := callRE.ReplaceAllString(lineAnchorRE.ReplaceAllString(strings.TrimSpace(span), ""), "")
	if strings.ContainsAny(s, " \t") {
		names := []string{s}
		for _, symbol := range symbolRE.FindAllString(s, -1) {
			names = append(names, spanNames(symbol)...)
		}
		return names
	}
	if qualifiedRE.MatchString(s) && !hostNameRE.MatchString(s) {
		return []string{s[strings.LastIndexAny(s, ".:#")+1:]}
	}
	return []string{s}
}

// mentions says whether text has name as a whole word.
func mentions(text, name string) bool {
	for from := 0; ; {
		i := strings.Index(text[from:], name)
		if i < 0 {
			return false
		}
		start, end := from+i, from+i+len(name)
		if (start == 0 || !inWord(text[start-1]) || !inWord(name[0])) && (end == len(text) || !inWord(text[end]) || !inWord(name[len(name)-1])) {
			return true
		}
		from = start + 1
	}
}

func inWord(b byte) bool {
	return isAlnum(b) || b == '_' || b >= 0x80
}

// touched says what the changes of the file or folder rel after since touched of names, those of a note that cites it.
// The note is to review when they touched any, or its file's own name, and when nobody can tell: it names nothing the
// file has, or git has no version of the file to compare with.
func (c *Cache) touched(dir, ref, rel string, names []string, since time.Time) touch {
	r := c.at(dir, ref)
	if r == nil {
		return touch{Review: true}
	}
	rel = strings.TrimSuffix(rel, "/")
	sum := fnv.New64a()
	sum.Write([]byte(strings.Join(names, "\x00")))
	key := fmt.Sprintf("%s %d %x", rel, since.Unix(), sum.Sum64())
	if t, ok := r.Touched[key]; ok {
		return t
	}
	t := touch{Review: true}
	if base := c.base(dir, r.Head, since); base != "" {
		lines, err := c.changedLines(dir, base, r.Head, rel)
		if err != nil {
			return t
		}
		t = judge(dir, r.Head, rel, names, lines)
	}
	if r.Touched == nil {
		r.Touched = map[string]touch{}
	}
	r.Touched[key], c.dirty = t, true
	return t
}

// judge looks for names, and for the file's own name, in lines, the ones changed of rel up to the commit head.
func judge(dir, head, rel string, names []string, lines string) touch {
	own := path.Base(rel)
	names = slices.DeleteFunc(slices.Clone(names), func(n string) bool { return path.Base(n) == own })
	var t touch
	for _, n := range append(slices.Clone(names), own) {
		if mentions(lines, n) {
			t.Names = append(t.Names, n)
		}
	}
	t.Review = len(t.Names) > 0 || !hasAny(dir, head, rel, names)
	return t
}

// hasAny says whether the file or folder rel has any of names in the commit head.
func hasAny(dir, head, rel string, names []string) bool {
	if len(names) == 0 {
		return false
	}
	args := []string{"grep", "-q", "-I", "-w", "-F"}
	for _, n := range names {
		args = append(args, "-e", n)
	}
	_, err := git(dir, "", append(args, head, "--", rel)...)
	return err == nil
}

// base is the commit the branch of head was at when since came; empty when it had none.
func (c *Cache) base(dir, head string, since time.Time) string {
	key := fmt.Sprintf("%s\x00%s\x00%d", dir, head, since.Unix())
	base, ok := c.bases[key]
	if !ok {
		out, _ := git(dir, "", "rev-list", "-1", "--first-parent", "--before="+since.UTC().Format(time.RFC3339), head)
		base = strings.TrimSpace(out)
		c.bases[key] = base
	}
	return base
}

// changedLines are the lines of rel added and removed between the commits base and head.
func (c *Cache) changedLines(dir, base, head, rel string) (string, error) {
	key := strings.Join([]string{dir, base, head, rel}, "\x00")
	if lines, ok := c.lines[key]; ok {
		return lines, nil
	}
	out, err := git(dir, "", "diff", "--no-color", "--no-ext-diff", "--no-textconv", "--no-renames", "-U0", base, head, "--", rel)
	if err != nil {
		return "", err
	}
	var b strings.Builder
	inHunk := false
	for line := range strings.Lines(out) {
		switch {
		case strings.HasPrefix(line, "diff --git "):
			inHunk = false
		case strings.HasPrefix(line, "@@ "):
			inHunk = true
		case inHunk && (line[0] == '+' || line[0] == '-'):
			b.WriteString(line[1:])
		}
	}
	c.lines[key] = b.String()
	return b.String(), nil
}

// where says the names a change touched, to follow when it was: what to look at of the file.
func where(names []string) string {
	if len(names) == 0 {
		return ""
	}
	said := make([]string, min(len(names), maxTouched))
	for i := range said {
		said[i] = "`" + names[i] + "`"
	}
	last := ""
	if more := len(names) - len(said); more > 0 {
		last = fmt.Sprintf("%d more", more)
	} else if len(said) > 1 {
		said, last = said[:len(said)-1], said[len(said)-1]
	}
	list := strings.Join(said, ", ")
	if last != "" {
		list += " and " + last
	}
	return " in lines with " + list
}
