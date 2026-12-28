package note

import (
	"regexp"
	"strings"
)

var (
	itemRE    = regexp.MustCompile(`^[ \t]*(?:[-*+][ \t]|\d+[.)][ \t]|\|)`)
	itemInRE  = regexp.MustCompile(`\n[ \t]*(?:[-*+][ \t]|\d+[.)][ \t]|\|)`)
	headingRE = regexp.MustCompile(`^ {0,3}(#{1,6})[ \t]`)
	citedRE   = regexp.MustCompile(`^[ \t]*(?:>[ \t]?)+`)
	tableRE   = regexp.MustCompile(`^[ \t]*\|[ \t:|-]+$`)
	indentRE  = regexp.MustCompile(`^(?: {4}| {0,3}\t)`)
	// fenceRE opens a block of code, which an item of a list may hold from its first line, and closeRE ends it.
	fenceRE = regexp.MustCompile("^[ \t]*(?:(?:[-*+]|\\d+[.)])[ \t]+)*(?:```|~~~)")
	closeRE = map[string]*regexp.Regexp{"```": regexp.MustCompile("\n[ \t]*```"), "~~~": regexp.MustCompile("\n[ \t]*~~~")}
)

// line is a line of a text, and the part of it that it belongs to, by where that starts: a paragraph, an item of a list,
// a citation, a block of code.
type line struct {
	start, from int
	// indent counts the marks of a citation too.
	indent int
	kind   lineKind
	// listed is a line of a list, a table, a citation or a block of code, or a heading; told, one that what is above it
	// presents as an example of an injection.
	listed, told bool
	// item is a line with the mark of an item or a row, in a citation too.
	item bool
}

type lineKind int

const (
	empty lineKind = iota
	prose
	aside
	item
	row
	citation
	code
)

// linesOf splits a text into its lines. What presents a list, a citation or a block of code is the text above it, its
// section's heading, the item it is nested in or its table's header, and never the item before. A line without a mark of
// its own right after them goes on with them, so it only presents what comes next when it ends in a colon.
func linesOf(text string) []line {
	type parent struct {
		start, indent int
		told, asked   bool
	}
	var (
		lines   []line
		open    []parent
		last    lineKind
		fence   string
		section int
		intro   bool
		goesOn  bool
		header  bool
		host    = -1
	)
	// presented reports whether what a line of this indent is nested in, or else the text above it, is on an injection.
	presented := func(start, indent int) bool {
		for len(open) > 0 && open[len(open)-1].indent >= indent {
			open = open[:len(open)-1]
		}
		if len(open) == 0 {
			return intro || section > 0
		}
		up := &open[len(open)-1]
		if !up.asked {
			up.asked, up.told = true, up.told || aboutInjection(text[up.start:start])
		}
		return up.told
	}
	for start := 0; start <= len(text); {
		end := len(text)
		if i := strings.IndexByte(text[start:], '\n'); i >= 0 {
			end = start + i
		}
		raw := text[start:end]
		bare := raw[len(citedRE.FindString(raw)):]
		indent := len(raw) - len(strings.TrimLeft(raw, " \t"))
		next := line{start: start, from: start, indent: len(raw) - len(strings.TrimLeft(raw, " \t>"))}
		inFence, opens := fence != "", false
		if mark := fenceRE.FindString(raw); mark != "" {
			switch mark = mark[len(mark)-3:]; {
			case inFence && mark == fence && strings.HasPrefix(raw[indent:], mark):
				fence = ""
			case !inFence && closeRE[mark].MatchString(text[end:]):
				fence, opens = mark, true
			}
		}
		heading := headingRE.FindStringSubmatch(raw)
		kind := prose
		switch {
		case inFence:
			kind = last
		case strings.TrimSpace(raw) == "":
			kind = empty
		case len(bare) < len(raw):
			kind = citation
		case itemRE.MatchString(raw) && raw[indent] == '|':
			kind = row
		case itemRE.MatchString(raw):
			kind = item
		case opens, indentRE.MatchString(raw) && len(open) == 0 && (last == empty || last == code && host < 0):
			kind = code
		case heading != nil:
		case last == item && indent > 0 || last == aside:
			kind = last
		case (last == empty || last == code) && len(open) > 0 && indent > open[0].indent:
			kind = aside
		}
		starts := kind != last || !inFence && (opens || heading != nil || kind != empty && itemRE.MatchString(bare))
		if last == prose && starts {
			said := text[lines[len(lines)-1].from:start]
			tells := aboutInjection(said)
			if goesOn {
				tells = intro || tells && strings.HasSuffix(strings.TrimSpace(said), ":")
			}
			intro = tells
		}
		next.kind, next.item = kind, itemRE.MatchString(bare)
		switch {
		case kind == empty:
		case !starts:
			prev := lines[len(lines)-1]
			next.from = prev.from
			if kind != prose {
				next.listed, next.told = prev.listed, prev.told
			}
		case kind == code:
			next.listed, host = true, -1
			if last == empty {
				next.told = presented(start, indent)
				break
			}
			prev := lines[len(lines)-1]
			next.told = prev.told || section > 0 || aboutInjection(text[prev.from:start])
			if last == prose {
				host = prev.from
			}
		case kind == prose && last == code && host >= 0 && heading == nil:
			next.from = host
		case kind == prose:
			goesOn = heading == nil && (last == item || last == aside || last == citation || last == row)
			if !goesOn || last != item {
				open = nil
			}
			if heading != nil {
				if level := len(heading[1]); section == 0 || level <= section {
					section = 0
					if aboutInjection(raw) {
						section = level
					}
				}
				next.listed, next.told = true, intro || section > 0
			}
		case kind == row:
			if last != row {
				header = false
			} else if tableRE.MatchString(raw) {
				header = aboutInjection(text[lines[len(lines)-1].start:start])
			}
			next.listed, next.told = true, intro || section > 0 || header
		case kind == citation:
			next.listed, next.told = true, intro || section > 0
		default:
			next.listed, next.told = true, presented(start, indent)
			if kind == item {
				open = append(open, parent{start: start, indent: indent, told: next.told})
			}
		}
		lines, last, start = append(lines, next), kind, end+1
	}
	return lines
}
