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

const symbol = `[A-Za-z_]\w*`

var (
	// headRE finds the symbol a span is about: Cache in *Cache{}, Changes in c.Changes, RATE in RATE: int = 5.
	headRE = regexp.MustCompile(`^[*&<@\[\]]*(?:` + symbol + `(?:\.|::|#))*(` + symbol + `)(?:$|[({\[<>]|\s*(?::\s*[\w.\[\]]+\s*)?:?=(?:[^=]|$))`)
	// calledRE, argumentRE and declaredRE find the symbols a span calls, gives to what it calls, and declares.
	calledRE   = regexp.MustCompile(`(` + symbol + `)(?:<[^()]*>|\[[^()]*\])?\(`)
	argumentRE = regexp.MustCompile(`[(,]\s*[*&]*(?:` + symbol + `\.)*(` + symbol + `\w\w)`)
	declaredRE = regexp.MustCompile(`\b(?:class|const|def|enum|func|function|interface|let|type|var)\s+(` + symbol + `)`)
	// wordRE finds the words that are symbols wherever a span has them: camelCase, snake_case and --flags. typeRE finds
	// the types in a call or a span of one word, such as Cache in Cache.Changes.
	wordRE       = regexp.MustCompile(`(--[a-z][\w-]+|\b[A-Za-z]\w*(?:_\w+|[a-z0-9][A-Z]\w*))`)
	typeRE       = regexp.MustCompile(`\b([A-Z]\w*[a-z]\w*)`)
	lineAnchorRE = regexp.MustCompile(`(:\d+)+$`)
	hostNameRE   = regexp.MustCompile(`^[\w-]+(\.[\w-]+)*\.(com|org|net|io|dev|app)$`)
	letterRE     = regexp.MustCompile(`\pL`)
)

// notNames are the words of the languages themselves, which name nothing.
var notNames = []string{"true", "false", "nil", "null", "none", "undefined", "if", "for", "while", "switch", "return", "func", "function", "catch"}

// vagueNames are in any file: a change in their lines counts, but a file that has them is not one the note names
// something of.
var vagueNames = []string{"main", "master", "head"}

// maxTouched is how many of the names a change touched are said.
const maxTouched = 4

// touch is what the changes of a file say of a note that cites it: whether to review it, and the names they touched.
type touch struct {
	Review bool     `json:"review,omitempty"`
	Names  []string `json:"names,omitempty"`
}

// namesOf are what a note names: the identifiers and paths between backquotes in its text, and its keys.
func namesOf(n *note.Note) []string {
	var out []string
	add := func(names []string) {
		for _, name := range names {
			if letterRE.MatchString(name) && !slices.Contains(notNames, strings.ToLower(name)) && !slices.Contains(out, name) {
				out = append(out, name)
			}
		}
	}
	for _, m := range backtickRE.FindAllStringSubmatch(n.Description+"\n"+n.Body, -1) {
		add(spanNames(m[1], true))
	}
	for _, k := range n.Keys {
		add(spanNames(k, false))
	}
	return out
}

// spanNames are the names in a span, as the code has them: Changes and Cache of Cache.Changes(), RATE of RATE = 5. A
// span that has none is a name as it is. A span of several words that is not code, as a key may be, is not looked into
// for words that look like a symbol.
func spanNames(span string, code bool) []string {
	s := strings.TrimSpace(span)
	if names := fileNames(s, code); len(names) > 0 {
		return names
	}
	s = lineAnchorRE.ReplaceAllString(s, "")
	if hostNameRE.MatchString(s) {
		return []string{s}
	}
	var out []string
	add := func(name string) {
		if !slices.Contains(out, name) {
			out = append(out, name)
		}
	}
	words, call := strings.Fields(s), strings.Contains(s, "(")
	finders := []*regexp.Regexp{headRE, declaredRE}
	if call {
		finders = append(finders, calledRE, argumentRE)
	}
	if code || len(words) == 1 {
		finders = append(finders, wordRE)
		for _, w := range words {
			for _, name := range fileNames(w, code) {
				add(name)
			}
		}
	}
	if code && call || len(words) == 1 {
		finders = append(finders, typeRE)
	}
	for _, re := range finders {
		for _, m := range re.FindAllStringSubmatch(s, -1) {
			add(m[1])
		}
	}
	if len(out) == 0 {
		return []string{s}
	}
	return out
}

// fileNames are the path of a span that starts with a file, and the names of what it cites in it: app/models.py and
// cancel of app/models.py:cancel; none when the span is something else.
func fileNames(s string, code bool) []string {
	if i := strings.IndexAny(s, ":#"); i > 0 {
		f, ok := fileRef(s[:i])
		if !ok {
			return nil
		}
		in := strings.Trim(s[i:], ":# ")
		if in == "" || in[0] >= '0' && in[0] <= '9' {
			return []string{f}
		}
		return append([]string{f}, spanNames(in, code)...)
	}
	if f, ok := fileRef(s); ok {
		return []string{f}
	}
	return nil
}

// vague says whether name is too short or too common to tell that a note names something of a file that has it.
func vague(name string) bool {
	return len(name) < 3 || slices.Contains(vagueNames, strings.ToLower(name))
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
	t.Review = len(t.Names) > 0 || !hasAny(dir, head, rel, slices.DeleteFunc(names, vague))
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
