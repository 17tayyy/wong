// Package shelfindex writes a shelf's MEMORY.md, which every turn loads, from its notes' frontmatter: what a person
// wrote by hand on top, the core of preferences that hold on every turn, the map of the shelf's subjects the
// librarian draws, and how to search the shelf for the rest, which is not listed.
package shelfindex

import (
	"cmp"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"unicode/utf8"

	"github.com/17tayyy/wong/memory/note"
	"github.com/17tayyy/wong/memory/product"
)

// Claude Code loads the first 200 lines or about 25 KB of MEMORY.md and cuts the rest.
const (
	DefaultMaxBytes = 6 << 10
	MinMaxBytes     = 2 << 10
	MaxMaxBytes     = 24 << 10
	MaxLines        = 200
)

// widths are how many characters of each description of the core the index tries, the most first: it takes the
// widest at which the whole core fits; 0 leaves descriptions out.
var widths = []int{160, 120, 100, 80, 60, 50, 40, 30, 20, 0}

// Entry is a note of the shelf and its file name.
type Entry struct {
	File string
	Note *note.Note
}

var (
	noteLineRE = regexp.MustCompile(`^\s*[-*+] .*\]\(([^)/:]+/)?[^)/:]+\.md\)`)
	headingRE  = regexp.MustCompile(`^(#{1,6})\s`)
)

// mapEnd is the line after the map of the shelf's subjects.
const mapEnd = "<!-- end of the map -->"

// marks are the lines of the index that name the product, and the expressions that find them: built from product.Name
// the first time they are needed after it changes, so that a binary that sets its own name when it starts writes and
// reads its own.
type marks struct {
	name string
	// cut is the line that says how many lines a person wrote were cut to keep the index within its size.
	cut   string
	cutRE *regexp.Regexp
	// write is the line below which the index is written from the notes, up to a size, and markRE finds it.
	write  string
	markRE *regexp.Regexp
	// mapStart is the line before the map of the shelf's subjects, which the librarian writes and the index keeps as
	// it is, and mapRE finds the map.
	mapStart string
	mapRE    *regexp.Regexp
}

var (
	marksMu sync.Mutex
	current *marks
)

// mark are the marks of the product as it is named now.
func mark() *marks {
	marksMu.Lock()
	defer marksMu.Unlock()
	if current != nil && current.name == product.Name {
		return current
	}
	name := regexp.QuoteMeta(product.Name)
	m := &marks{
		name:     product.Name,
		cut:      "<!-- " + product.Name + " cut %d lines written here, past the index's size; its history keeps them -->",
		cutRE:    regexp.MustCompile(`^<!-- ` + name + ` cut (\d+) lines written here, .*-->$`),
		write:    "<!-- " + product.Name + " writes the rest of this file from the notes, up to %d bytes; your own lines go above -->",
		markRE:   regexp.MustCompile(`(?m)^<!-- ` + name + ` writes the rest of this file from the notes, up to (\d+) bytes;.*-->[ \t]*$`),
		mapStart: "<!-- " + product.Name + "'s librarian writes this map of the shelf's subjects -->",
	}
	m.mapRE = regexp.MustCompile(`(?s)` + regexp.QuoteMeta(m.mapStart) + `\n(.*?)\n?` + regexp.QuoteMeta(mapEnd) + `[ \t]*\n?`)
	current = m
	return m
}

// Topic is a subject of a shelf for its map: what the shelf knows of it, in a line, and how many notes say it.
type Topic struct {
	Name    string
	Summary string
	Notes   int
}

// Map is the map an index holds, as its lines, or "" for none.
func Map(index string) string {
	if m := mark().mapRE.FindStringSubmatch(strings.ReplaceAll(index, "\r\n", "\n")); m != nil {
		return strings.TrimSpace(m[1])
	}
	return ""
}

// MapOf writes the topics as the lines of a map, within maxBytes.
func MapOf(topics []Topic, maxBytes int) string {
	var b strings.Builder
	b.WriteString("## Map\n")
	for _, t := range topics {
		name, summary := strings.Join(strings.Fields(t.Name), " "), strings.Join(strings.Fields(t.Summary), " ")
		if name == "" {
			continue
		}
		count := fmt.Sprintf("%d notes", t.Notes)
		if t.Notes == 1 {
			count = "1 note"
		}
		line := fmt.Sprintf("- **%s** (%s): %s\n", name, count, cut(summary, 160))
		if b.Len()+len(line) > maxBytes {
			break
		}
		b.WriteString(line)
	}
	if b.Len() == len("## Map\n") {
		return ""
	}
	return strings.TrimSpace(b.String())
}

// WithMap is index with lines as its map in place of the one it had; empty lines take the map out.
func WithMap(index, lines string) string {
	index = mark().mapRE.ReplaceAllString(strings.ReplaceAll(index, "\r\n", "\n"), "")
	if lines = strings.TrimSpace(lines); lines == "" {
		return index
	}
	block := mark().mapStart + "\n" + lines + "\n" + mapEnd + "\n"
	if loc := mark().markRE.FindStringIndex(index); loc != nil {
		return index[:loc[0]] + block + index[loc[0]:]
	}
	return strings.TrimRight(index, "\n") + "\n\n" + block
}

func writeMark(maxBytes int) string {
	return fmt.Sprintf(mark().write, maxBytes)
}

// MaxOf is the size the index was last written to, or DefaultMaxBytes for one that was not written from its notes.
func MaxOf(index string) int {
	if m := mark().markRE.FindStringSubmatch(index); m != nil {
		if n, err := strconv.Atoi(m[1]); err == nil {
			return Clamp(n)
		}
	}
	return DefaultMaxBytes
}

// Clamp keeps a size within what Claude Code reads.
func Clamp(maxBytes int) int {
	if maxBytes <= 0 {
		return DefaultMaxBytes
	}
	return min(max(maxBytes, MinMaxBytes), MaxMaxBytes)
}

// Hand is what a person wrote in the index: what is above the mark, without the lines of notes and the headings
// left with nothing under them.
func Hand(index string) string {
	index = mark().mapRE.ReplaceAllString(strings.ReplaceAll(index, "\r\n", "\n"), "")
	if loc := mark().markRE.FindStringIndex(index); loc != nil {
		index = index[:loc[0]]
	}
	var lines []string
	for _, line := range strings.Split(strings.ReplaceAll(index, "\r\n", "\n"), "\n") {
		if !noteLineRE.MatchString(line) {
			lines = append(lines, strings.TrimRight(line, " \t"))
		}
	}
	for i := len(lines) - 1; i >= 0; i-- {
		h := headingRE.FindStringSubmatch(lines[i])
		if h == nil {
			continue
		}
		next := i + 1
		for next < len(lines) && lines[next] == "" {
			next++
		}
		if next == len(lines) {
			lines = slices.Delete(lines, i, next)
			continue
		}
		if n := headingRE.FindStringSubmatch(lines[next]); n != nil && len(n[1]) <= len(h[1]) {
			lines = slices.Delete(lines, i, next)
		}
	}
	var out []string
	for _, line := range lines {
		if line == "" && (len(out) == 0 || out[len(out)-1] == "") {
			continue
		}
		out = append(out, line)
	}
	return strings.TrimSpace(strings.Join(out, "\n"))
}

// kindOf is a note's kind, from the type Claude Code gives it when it has none of the brain's.
func kindOf(n *note.Note) note.Kind {
	if n.Kind != "" {
		return n.Kind
	}
	return note.KindOf(n.ClaudeType())
}

// InCore says whether a note goes in the core of its shelf's index, which every turn loads: a preference that holds
// everywhere, not only for some files, whose notes reach the agent as it touches them.
func InCore(n *note.Note) bool {
	return n != nil && n.Visibility != note.Local && kindOf(n) == note.Preference && len(n.AppliesTo) == 0
}

// The headings of the core and of the notes the sessions read most, which the index lists in the order it keeps.
const (
	coreHeading = "## Core"
	readHeading = "## Most read"
)

// order is the section of index under heading, below the mark, by each note's label.
func order(index, heading string) []string {
	index = mark().mapRE.ReplaceAllString(strings.ReplaceAll(index, "\r\n", "\n"), "")
	loc := mark().markRE.FindStringIndex(index)
	if loc == nil {
		return nil
	}
	var labels []string
	in := false
	for _, line := range strings.Split(index[loc[1]:], "\n") {
		if strings.HasPrefix(line, "#") {
			in = strings.TrimSpace(line) == heading
			continue
		}
		if item, ok := strings.CutPrefix(line, "- "); in && ok {
			label, _, _ := strings.Cut(item, " — ")
			labels = append(labels, label)
		}
	}
	return labels
}

// Core is the core of a shelf with these notes, in the order its index has them: the notes it lists, as it lists them,
// then the others, the last confirmed first.
func Core(index string, entries []Entry) []Entry {
	at := map[string]int{}
	for i, l := range order(index, coreHeading) {
		if _, ok := at[l]; !ok {
			at[l] = i
		}
	}
	place := func(e Entry) int {
		if i, ok := at[label(e)]; ok {
			return i
		}
		return len(at)
	}
	core := slices.DeleteFunc(slices.Clone(entries), func(e Entry) bool { return !InCore(e.Note) })
	slices.SortStableFunc(core, func(a, b Entry) int {
		return cmp.Or(cmp.Compare(place(a), place(b)), b.Note.Verified.Compare(a.Note.Verified),
			cmp.Compare(strings.ToLower(a.Note.Name), strings.ToLower(b.Note.Name)), cmp.Compare(a.Note.Name, b.Note.Name), cmp.Compare(a.File, b.File))
	})
	return core
}

// MostRead are the notes the index lists as the ones the sessions read most, in its order, but those of the core.
func MostRead(index string, entries []Entry) []Entry {
	byLabel := map[string]Entry{}
	for _, e := range entries {
		if e.Note != nil && e.Note.Visibility != note.Local && !InCore(e.Note) {
			byLabel[label(e)] = e
		}
	}
	var out []Entry
	for _, l := range order(index, readHeading) {
		if e, ok := byLabel[l]; ok {
			out = append(out, e)
			delete(byLabel, l)
		}
	}
	return out
}

// WithCore is index with its core in the order of core and read as the notes the sessions read most, for Build to
// keep as many as fit: the librarian picks and orders them by how the notes serve, and the index keeps that order
// itself, so that every computer and the server write the same.
func WithCore(index string, core, read []Entry) string {
	index = strings.ReplaceAll(index, "\r\n", "\n")
	topics, size := Map(index), MaxOf(index)
	index = mark().mapRE.ReplaceAllString(index, "")
	if loc := mark().markRE.FindStringIndex(index); loc != nil {
		index = index[:loc[0]]
	}
	var b strings.Builder
	if index = strings.TrimSpace(index); index != "" {
		b.WriteString(index + "\n\n")
	}
	b.WriteString(writeMark(size) + "\n" + coreHeading + "\n")
	for _, e := range core {
		b.WriteString("- " + label(e) + "\n")
	}
	if len(read) > 0 {
		b.WriteString(readHeading + "\n")
		for _, e := range read {
			b.WriteString("- " + label(e) + "\n")
		}
	}
	return WithMap(b.String(), topics)
}

// Build is the index of a shelf with these notes, keeping what a person wrote in index on top and within maxBytes and
// MaxLines; maxBytes 0 keeps the size index was written to. Below what a person wrote it has the shelf's core, the
// preferences that hold on every turn, in the order the index had them; as many of the notes it lists as the ones the
// sessions read most as fit, in its order; the map of its subjects the librarian
// draws, or without one its tags; and how to search the shelf for the rest. Notes kept on their computer are left out,
// so that every computer and the server write the same index. A shelf with neither notes nor lines of a person's
// has it empty.
func Build(index string, entries []Entry, maxBytes int) string {
	if maxBytes <= 0 {
		maxBytes = MaxOf(index)
	}
	maxBytes = Clamp(maxBytes)
	entries = slices.DeleteFunc(slices.Clone(entries), func(e Entry) bool { return e.Note == nil || e.Note.Visibility == note.Local })
	core, read := Core(index, entries), MostRead(index, entries)
	hand, topics := Hand(index), Map(index)
	if len(entries) == 0 && hand == "" {
		return ""
	}
	others := slices.DeleteFunc(slices.Clone(entries), func(e Entry) bool { return InCore(e.Note) })
	// What the shelf is about: its map, or, without one or past the room the core leaves, its tags.
	var abouts []string
	if topics != "" {
		abouts = append(abouts, mark().mapStart+"\n"+topics+"\n"+mapEnd)
	}
	if slices.ContainsFunc(others, func(e Entry) bool { return len(e.Note.Tags) > 0 }) {
		abouts = append(abouts, "## Tags\nThe other notes, by tag: "+byTag(others))
	}
	fits := func(s string) bool { return len(s) <= maxBytes && strings.Count(s, "\n") <= MaxLines }
	r := func(hand, about string, k, width int) string {
		return render(hand, about, maxBytes, core, k, width, nil, 0, len(entries)-k)
	}
	// What a person wrote stays whole while the core still fits beside it, by name at least; past that, it takes up to
	// half the index, so that the core keeps room.
	if !fits(r(hand, "", len(core), 0)) {
		hand = fitHand(hand, func(hand string) bool {
			return len(hand) <= maxBytes/2 && strings.Count(hand, "\n") < MaxLines/2 && fits(r(hand, "", 0, 0))
		})
	}
	// The first of the map and the tags that leaves room for the whole core, by name at least, stays.
	about := ""
	for _, a := range abouts {
		if fits(r(hand, a, len(core), 0)) {
			about = a
			break
		}
	}
	for _, w := range widths {
		if fits(r(hand, about, len(core), w)) {
			// The room the core leaves goes to the notes the sessions read most: as many as fit, with a short
			// description when that leaves as many.
			best, most := r(hand, about, len(core), w), 0
			for _, rw := range []int{min(w, readWidth), 0} {
				j := 0
				for j < len(read) && fits(render(hand, about, maxBytes, core, len(core), w, read[:j+1], rw, len(entries)-len(core)-j-1)) {
					j++
				}
				if j > most {
					best, most = render(hand, about, maxBytes, core, len(core), w, read[:j], rw, len(entries)-len(core)-j), j
				}
			}
			return best
		}
	}
	k := len(core)
	for k > 0 && !fits(r(hand, about, k, 0)) {
		k--
	}
	return r(hand, about, k, 0)
}

// fitHand cuts what a person wrote from its end, by lines, until fits takes it, and says so in its last line: the
// history of the file keeps what was cut.
func fitHand(hand string, fits func(string) bool) string {
	if fits(hand) {
		return hand
	}
	var lines []string
	cut := 0
	for _, line := range strings.Split(hand, "\n") {
		if m := mark().cutRE.FindStringSubmatch(line); m != nil {
			n, _ := strconv.Atoi(m[1])
			cut += n
			continue
		}
		lines = append(lines, line)
	}
	for keep := len(lines) - 1; keep >= 0; keep-- {
		text := fmt.Sprintf(mark().cut, cut+len(lines)-keep)
		if kept := strings.TrimSpace(strings.Join(lines[:keep], "\n")); kept != "" {
			text = kept + "\n" + text
		}
		if fits(text) {
			return text
		}
	}
	return ""
}

// readWidth is how many characters of each description of the notes the sessions read most the index tries.
const readWidth = 60

// render writes the first k notes of the core, with descriptions of up to width characters, the notes the sessions
// read most with descriptions of up to readW, what the shelf is about, and how to search the rest notes it does not
// list.
func render(hand, about string, maxBytes int, core []Entry, k, width int, read []Entry, readW, rest int) string {
	var b strings.Builder
	if hand != "" {
		b.WriteString(hand + "\n\n")
	}
	b.WriteString(writeMark(maxBytes) + "\n")
	if len(core) > 0 {
		b.WriteString(coreHeading + "\n")
		for _, e := range core[:k] {
			b.WriteString(line(e, width) + "\n")
		}
	}
	if len(read) > 0 {
		b.WriteString(readHeading + "\n")
		for _, e := range read {
			b.WriteString(line(e, readW) + "\n")
		}
	}
	if about != "" {
		b.WriteString(about + "\n")
	}
	if rest > 0 {
		more := fmt.Sprintf("%d more notes", rest)
		if rest == 1 {
			more = "1 more note"
		}
		fmt.Fprintf(&b, "## Search\n%s: search_notes or `%s note search <words>`; those on a file come as you touch it.\n", more, product.Name)
	}
	return b.String()
}

// label is how the index names a note: by its name, and its file when the name is not the file's.
func label(e Entry) string {
	name := strings.Join(strings.Fields(e.Note.Name), " ")
	if stem := strings.TrimSuffix(e.File, ".md"); stem != name {
		name += " (" + e.File + ")"
	}
	return name
}

func line(e Entry, width int) string {
	desc := strings.Join(strings.Fields(e.Note.Description), " ")
	if desc == "" || width == 0 {
		return "- " + label(e)
	}
	return "- " + label(e) + " — " + cut(desc, width)
}

// cut shortens s to at most width characters, at a word when it can.
func cut(s string, width int) string {
	if utf8.RuneCountInString(s) <= width {
		return s
	}
	r := []rune(s)[:width-1]
	if i := strings.LastIndexByte(string(r), ' '); i > len(string(r))/2 {
		return strings.TrimRight(string(r)[:i], " ,.;:—-") + "…"
	}
	return strings.TrimRight(string(r), " ") + "…"
}

// maxTags is how many tags the sum of the notes left out names, the ones with most notes.
const maxTags = 25

func byTag(rest []Entry) string {
	count := map[string]int{}
	untagged := 0
	for _, e := range rest {
		if len(e.Note.Tags) == 0 {
			untagged++
		}
		for _, t := range e.Note.Tags {
			count[t]++
		}
	}
	tags := make([]string, 0, len(count))
	for t := range count {
		tags = append(tags, t)
	}
	slices.SortFunc(tags, func(a, b string) int { return cmp.Or(cmp.Compare(count[b], count[a]), cmp.Compare(a, b)) })
	var parts []string
	for _, t := range tags[:min(len(tags), maxTags)] {
		parts = append(parts, fmt.Sprintf("%s (%d)", t, count[t]))
	}
	if more := len(tags) - maxTags; more > 0 {
		parts = append(parts, fmt.Sprintf("%d more tags", more))
	}
	if untagged > 0 {
		parts = append(parts, fmt.Sprintf("no tag (%d)", untagged))
	}
	return strings.Join(parts, ", ")
}
