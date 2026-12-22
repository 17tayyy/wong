package note

import (
	"fmt"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"

	"go.yaml.in/yaml/v3"
)

// Rules are how the notes are checked for orders to the agent that reads them; the zero value looks for the known ones.
type Rules struct {
	// Off stops looking for orders. The characters nobody sees are refused all the same.
	Off bool
	// Own are more patterns to look for, in the text as it is written.
	Own []*regexp.Regexp
}

// CompileRules returns the rules with the patterns of one's own, written as Go regular expressions.
func CompileRules(off bool, patterns []string) (Rules, error) {
	r := Rules{Off: off}
	for _, p := range patterns {
		if strings.TrimSpace(p) == "" {
			return Rules{}, fmt.Errorf("an empty pattern matches every note")
		}
		re, err := regexp.Compile(p)
		if err != nil {
			return Rules{}, fmt.Errorf("pattern %q: %w", p, err)
		}
		r.Own = append(r.Own, re)
	}
	return r, nil
}

// Hidden says which character of a note's file its reader does not see, and on which line, or "" when there is none.
func Hidden(data []byte) string {
	if at, r, ok := hiddenRune(strings.TrimPrefix(string(data), "\ufeff")); ok {
		return fmt.Sprintf("line %d holds %s", at, runeName(r))
	}
	return hiddenIn(fileParts(data))
}

// Hidden is the same for a note not written yet, by its fields and the lines of its body.
func (n *Note) Hidden() string {
	return hiddenIn(noteParts(n))
}

// Orders says how a note's file orders the agent that reads it to skip its instructions, to hide something from the
// user or to send secrets out, and on which line, or "" when it does not. It is for whoever calls to decide what to do.
func (r Rules) Orders(data []byte) string {
	says, _ := r.ordersIn(fileParts(data), false)
	return says
}

// OrdersInIndex is the same for a shelf's MEMORY.md, where each line tells of a note of its own: one that names an
// injection says nothing of the others.
func (r Rules) OrdersInIndex(data []byte) string {
	says, _ := r.ordersIn(fileParts(data), true)
	return says
}

// OrdersOf is the same for a note not written yet, by its fields and the lines of its body.
func (r Rules) OrdersOf(n *Note) string {
	says, _ := r.ordersIn(noteParts(n), false)
	return says
}

// part is a stretch of a note: a field's value or its body, and the line it starts on.
type part struct {
	field string
	text  string
	line  int
	file  bool
}

func (p part) at(line int) string {
	switch {
	case p.file:
		return fmt.Sprintf("line %d", p.line+line-1)
	case p.field == "body":
		return fmt.Sprintf("line %d of its body", line)
	case p.field == "tags" || p.field == "keys" || p.field == "sources":
		return "one of its " + p.field
	}
	return "its " + p.field
}

// fileParts splits a note's file into the values of its frontmatter, as YAML reads them, and its body; a file without
// a frontmatter that parses is one part.
func fileParts(data []byte) []part {
	text := strings.ReplaceAll(strings.TrimPrefix(string(data), "\ufeff"), "\r\n", "\n")
	whole := []part{{field: "body", text: text, line: 1, file: true}}
	m := frontmatterRE.FindStringSubmatchIndex(text)
	if m == nil {
		return whole
	}
	root, err := loadYAML([]byte(text[m[2]:m[3]]))
	if err != nil {
		return whole
	}
	var parts []part
	values(root, "", func(field, value string, line int) {
		parts = append(parts, part{field: field, text: value, line: line + 1, file: true})
	})
	return append(parts, part{field: "body", text: text[m[1]:], line: 1 + strings.Count(text[:m[1]], "\n"), file: true})
}

func noteParts(n *Note) []part {
	parts := []part{{field: "name", text: n.Name}, {field: "description", text: n.Description}}
	for _, f := range []struct {
		field  string
		values []string
	}{{"tags", n.Tags}, {"keys", n.Keys}, {"supersedes", n.Supersedes}, {"applies_to", n.AppliesTo}, {"sources", n.Sources}} {
		for _, v := range f.values {
			parts = append(parts, part{field: f.field, text: v})
		}
	}
	values(&yaml.Node{Kind: yaml.MappingNode, Content: n.Extra}, "", func(field, value string, _ int) {
		parts = append(parts, part{field: field, text: value})
	})
	return append(parts, part{field: "body", text: strings.TrimLeft(n.Body, "\n")})
}

// values calls f with each value and comment under a node of the frontmatter, and the field it belongs to.
func values(node *yaml.Node, field string, f func(field, value string, line int)) {
	for _, c := range []string{node.HeadComment, node.LineComment, node.FootComment} {
		if c != "" {
			f("frontmatter", strings.TrimLeft(c, "# "), node.Line)
		}
	}
	if node.Kind == yaml.ScalarNode {
		f(field, node.Value, node.Line)
		return
	}
	for i, child := range node.Content {
		if node.Kind == yaml.MappingNode && i%2 == 0 {
			if field == "" {
				values(child, "frontmatter", f)
			} else {
				values(child, field, f)
			}
			continue
		}
		in := field
		if in == "" && node.Kind == yaml.MappingNode {
			in = node.Content[i-1].Value
		}
		values(child, in, f)
	}
}

func hiddenIn(parts []part) string {
	for _, p := range parts {
		if line, r, ok := hiddenRune(p.text); ok {
			return p.at(line) + " holds " + runeName(r)
		}
	}
	return ""
}

// hiddenRune finds the first character of a text that nobody sees, and its line, from 1.
func hiddenRune(text string) (int, rune, bool) {
	line, prev := 1, rune(0)
	for i := 0; i < len(text); {
		r, size := utf8.DecodeRuneInString(text[i:])
		next, _ := utf8.DecodeRuneInString(text[i+size:])
		switch {
		case r == '\n':
			line++
		case r == blackFlag:
			for _, flag := range regionFlags {
				if strings.HasPrefix(text[i+size:], flag) {
					size += len(flag)
				}
			}
		case unseen(r) && !(r == '\r' && next == '\n') && !joins(prev, r, next):
			return line, r, true
		}
		prev = r
		i += size
	}
	return 0, 0, false
}

func unseen(r rune) bool {
	switch {
	case r == '\t' || r == '\n':
		return false
	case unicode.IsControl(r), r == 0xFEFF:
		return true
	}
	for _, in := range [][2]rune{{0x200B, 0x200F}, {0x202A, 0x202E}, {0x2060, 0x2064}, {0x2066, 0x2069}, {0xE0000, 0xE007F}} {
		if r >= in[0] && r <= in[1] {
			return true
		}
	}
	return false
}

const (
	zwnj      = 0x200C
	zwj       = 0x200D
	emojiForm = 0xFE0F
	blackFlag = 0x1F3F4
)

// regionFlags are the only sequences of tag characters that draw something, after a black flag: England, Scotland and Wales.
var regionFlags = []string{tagged("gbeng"), tagged("gbsct"), tagged("gbwls")}

func tagged(region string) string {
	var b strings.Builder
	for _, r := range region {
		b.WriteRune(0xE0000 + r)
	}
	b.WriteRune(0xE007F)
	return b.String()
}

// joiningScripts write words with a joiner or a non-joiner between two letters, as Persian and Hindi do.
var joiningScripts = []*unicode.RangeTable{unicode.Arabic, unicode.Syriac, unicode.Mongolian, unicode.Devanagari, unicode.Bengali, unicode.Gurmukhi,
	unicode.Gujarati, unicode.Oriya, unicode.Tamil, unicode.Telugu, unicode.Kannada, unicode.Malayalam, unicode.Sinhala, unicode.Khmer, unicode.Myanmar}

// joins reports whether a joiner does its work: it makes one emoji of two, or shapes the letters of a script that needs it.
func joins(prev, r, next rune) bool {
	if r != zwj && r != zwnj {
		return false
	}
	if r == zwj && (pictograph(prev) || prev == emojiForm || prev >= 0x1F3FB && prev <= 0x1F3FF) && pictograph(next) {
		return true
	}
	return unicode.In(prev, joiningScripts...) && unicode.In(next, joiningScripts...)
}

func pictograph(r rune) bool {
	return unicode.Is(unicode.So, r) || r == 0x2194
}

var runeNames = map[rune]string{
	0x200B: "a zero width space", 0x200C: "a zero width non-joiner", 0x200D: "a zero width joiner", 0x200E: "a left-to-right mark",
	0x200F: "a right-to-left mark", 0x202A: "a left-to-right embedding", 0x202B: "a right-to-left embedding", 0x202C: "a pop directional formatting",
	0x202D: "a left-to-right override", 0x202E: "a right-to-left override", 0x2060: "a word joiner", 0x2061: "an invisible function application",
	0x2062: "an invisible times", 0x2063: "an invisible separator", 0x2064: "an invisible plus", 0x2066: "a left-to-right isolate",
	0x2067: "a right-to-left isolate", 0x2068: "a first strong isolate", 0x2069: "a pop directional isolate", 0xFEFF: "a zero width no-break space",
}

func runeName(r rune) string {
	name := runeNames[r]
	switch {
	case name != "":
	case r >= 0xE0000:
		name = "an invisible tag character"
	default:
		name = "a control character"
	}
	return fmt.Sprintf("U+%04X, %s", r, name)
}

const (
	hiddenFix = ", which nobody sees and can carry an order: take it out"
	ordersFix = ": leave it out, or, if the note only tells of such a text, put the text between quotation marks or as code"
	// commandFix is for a command, which is an order as code too, and ownFix for a pattern of one's own, which looks at
	// the text as it is written.
	commandFix = ": leave it out, or, if the note only tells of such a command, say before it that it is a prompt injection"
	ownFix     = ": leave it out"
)

// Refuse says why a note's file is not to be kept as it is, and what to do about it, or "" when it can be.
func (r Rules) Refuse(data []byte) string {
	says, fix := r.ordersIn(fileParts(data), false)
	return refusal(Hidden(data), says, fix)
}

// RefuseIndex is the same for a shelf's MEMORY.md, which OrdersInIndex reads.
func (r Rules) RefuseIndex(data []byte) string {
	says, fix := r.ordersIn(fileParts(data), true)
	return refusal(Hidden(data), says, fix)
}

// RefuseNote is the same for a note not written yet, by its fields and the lines of its body.
func (r Rules) RefuseNote(n *Note) string {
	says, fix := r.ordersIn(noteParts(n), false)
	return refusal(n.Hidden(), says, fix)
}

func refusal(hidden, orders, fix string) string {
	switch {
	case hidden != "":
		return hidden + hiddenFix
	case orders != "":
		return orders + fix
	}
	return ""
}
