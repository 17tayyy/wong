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

const (
	symbol = `[A-Za-z_]\w*`
	// brackets are what tells code from words in a span.
	brackets = "([{"
)

var (
	// argumentsRE finds the arguments of a call, and insidesRE the index, the fields or the types between other brackets:
	// what a span goes on to say, which subjects takes out as \x00 and \x01.
	argumentsRE = regexp.MustCompile(`\([^()\[\]{}]*\)`)
	insidesRE   = regexp.MustCompile(`\[[^()\[\]{}]*\]|\{[^()\[\]{}]*\}`)
	// headRE finds the symbol a span is about: Cache in *Cache{}, Changes in c.Changes, RATE in RATE: int = 5.
	headRE = regexp.MustCompile(`^[*&<@\x01]*(?:` + symbol + `(?:\.|::|#))*(` + symbol + `)(?:$|[\x00\x01({\[<>]|\s*(?::\s*[\w.\x01]+\s*)?:?=(?:[^=]|$))`)
	// calledRE and declaredRE find the symbols a span calls, and declares or imports.
	calledRE   = regexp.MustCompile(`(` + symbol + `)(?:<[^()]*>|\x01)?[\x00(]`)
	declaredRE = regexp.MustCompile(`\b(?:class|const|def|enum|func|function|import|interface|let|type|var)\s+(?:\x00\s*)?(` + symbol + `)`)
	// wordRE finds the words that are symbols wherever a span has them: camelCase, snake_case and --flags.
	wordRE = regexp.MustCompile(`(--[a-z][\w-]+|\b[A-Za-z]\w*(?:_\w+|[a-z0-9][A-Z]\w*))`)
	// identifierRE finds any identifier of three letters or more, typeRE those written as a type is, and plainRE what has
	// none of its own: the text between quotes and the flags.
	identifierRE = regexp.MustCompile(`\b[A-Za-z_]\w{2,}`)
	typeRE       = regexp.MustCompile(`\b[A-Z]\w*[a-z]\w*`)
	plainRE      = regexp.MustCompile(`"[^"]*"|'[^']*'|--[a-z][\w-]+`)
	lineAnchorRE = regexp.MustCompile(`(:\d+)+$`)
	hostNameRE   = regexp.MustCompile(`^[\w-]+(\.[\w-]+)*\.(com|org|net|io|dev|app)$`)
	letterRE     = regexp.MustCompile(`\pL`)
)

// notNames are the words of the languages themselves, which name nothing.
var notNames = strings.Fields("true True false False nil null None undefined if else for while switch return func function catch def class const let var " +
	"import async await self this str int bool string number boolean void struct interface enum")

// vagueNames are in any file: a change in their lines counts, but a file that has them is not one the note names
// something of.
var vagueNames = strings.Fields("main master head HEAD any array bytes ctx dict err error float from list map new object set tuple type")

// maxTouched is how many of the names a change touched are said.
const maxTouched = 4

// touch is what the changes of a file say of a note that cites it: whether to review it, and the names they touched.
type touch struct {
	Review bool     `json:"review,omitempty"`
	Names  []string `json:"names,omitempty"`
}

// names are what a note names, to look for in what changed of its sources.
type names struct {
	// subjects are the symbols, the paths and the keys it is about: when a file has none of them, nobody can tell what the
	// note says of it.
	subjects []string
	// others are the rest of the identifiers it has between backquotes, such as the arguments of a call and the types in
	// it. They are in too many files to tell that the note names something of one.
	others []string
}

// namesOf are what a note names: the identifiers and paths between backquotes in its text, and its keys.
func namesOf(n *note.Note) names {
	var out names
	add := func(span string, code bool) {
		for _, name := range subjects(span, code) {
			if isName(name) && !slices.Contains(out.subjects, name) {
				out.subjects = append(out.subjects, name)
			}
		}
		if code || len(strings.Fields(span)) == 1 || strings.ContainsAny(span, brackets) {
			for _, name := range identifiers(span) {
				if isName(name) && !slices.Contains(out.others, name) {
					out.others = append(out.others, name)
				}
			}
		}
	}
	for _, m := range backtickRE.FindAllStringSubmatch(n.Description+"\n"+n.Body, -1) {
		add(m[1], true)
	}
	for _, k := range n.Keys {
		add(k, false)
	}
	out.others = slices.DeleteFunc(out.others, func(name string) bool { return slices.Contains(out.subjects, name) })
	return out
}

func isName(s string) bool {
	return letterRE.MatchString(s) && !slices.Contains(notNames, s)
}

// subjects are the names a span is about, as the code has them: Changes of c.Changes(n), RATE of RATE = 5. A span that
// has none is a name as it is. A span of several words that is not code, as a key may be, is not looked into for words
// that look like a symbol.
func subjects(span string, code bool) []string {
	s := strings.TrimSpace(span)
	if names := fileNames(s, code); len(names) > 0 {
		return names
	}
	s = lineAnchorRE.ReplaceAllString(s, "")
	if hostNameRE.MatchString(s) {
		return []string{s}
	}
	bare := s
	for last := ""; bare != last; {
		last = bare
		bare = insidesRE.ReplaceAllString(argumentsRE.ReplaceAllString(bare, "\x00"), "\x01")
	}
	var out []string
	add := func(name string) {
		if !slices.Contains(out, name) {
			out = append(out, name)
		}
	}
	finders := []*regexp.Regexp{headRE, calledRE, declaredRE}
	if words := strings.Fields(bare); code || len(words) == 1 {
		finders = append(finders, wordRE)
		for _, w := range words {
			for _, name := range fileNames(w, code) {
				add(name)
			}
		}
	}
	for _, re := range finders {
		for _, m := range re.FindAllStringSubmatch(bare, -1) {
			add(m[1])
		}
	}
	if len(out) == 0 {
		return []string{s}
	}
	return out
}

// identifiers are the ones a span has, whatever they are in it: all of them when it is written as code, such as
// dict[str, Membership], and otherwise the words that look like a symbol or a type.
func identifiers(span string) []string {
	if _, ok := fileRef(span); ok || hostNameRE.MatchString(span) {
		return nil
	}
	if i := strings.IndexAny(span, ":#"); i > 0 {
		if _, ok := fileRef(span[:i]); ok {
			span = span[i:]
		}
	}
	re := typeRE
	if strings.ContainsAny(span, brackets+"=,") {
		re = identifierRE
	}
	return append(wordRE.FindAllString(span, -1), re.FindAllString(plainRE.ReplaceAllString(span, ""), -1)...)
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
		return append([]string{f}, subjects(in, code)...)
	}
	if f, ok := fileRef(s); ok {
		return []string{f}
	}
	return nil
}

// vague says whether name is too short or too common to tell that a note names something of a file that has it.
func vague(name string) bool {
	return len(name) < 3 || slices.Contains(vagueNames, name)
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
func (c *Cache) touched(dir, ref, rel string, named names, since time.Time) touch {
	r := c.at(dir, ref)
	if r == nil {
		return touch{Review: true}
	}
	rel = strings.TrimSuffix(rel, "/")
	sum := fnv.New64a()
	sum.Write([]byte(strings.Join(named.subjects, "\x00") + "\x01" + strings.Join(named.others, "\x00")))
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
		t = judge(dir, r.Head, rel, named, lines)
	}
	if r.Touched == nil {
		r.Touched = map[string]touch{}
	}
	r.Touched[key], c.dirty = t, true
	return t
}

// judge looks for names, and for the file's own name, in lines, the ones changed of rel up to the commit head.
func judge(dir, head, rel string, named names, lines string) touch {
	own := path.Base(rel)
	isOwn := func(name string) bool { return path.Base(name) == own }
	subjects := slices.DeleteFunc(slices.Clone(named.subjects), isOwn)
	var t touch
	for _, n := range slices.Concat(subjects, slices.DeleteFunc(slices.Clone(named.others), isOwn), []string{own}) {
		if mentions(lines, n) {
			t.Names = append(t.Names, n)
		}
	}
	t.Review = len(t.Names) > 0 || !hasAny(dir, head, rel, slices.DeleteFunc(subjects, vague))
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
