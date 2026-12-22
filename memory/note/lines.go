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
	fenceRE   = regexp.MustCompile("^[ \t]*(?:```|~~~)")
	closeRE   = map[string]*regexp.Regexp{"```": regexp.MustCompile("\n[ \t]*```"), "~~~": regexp.MustCompile("\n[ \t]*~~~")}
)

// line is a line of a text, and what it is part of: a paragraph, or an item of a list.
type line struct {
	start, from int
	// listed is a line of a list, a table or a citation, or a heading; told, one that what is above it presents as an
	// example of an injection.
	listed, told bool
}

type lineKind int

const (
	empty lineKind = iota
	prose
	aside
	item
	row
	citation
)

// linesOf splits a text into its lines. What presents a list is the text above it, its section's heading, the item it
// is nested in or its table's header, and never the item before. In an index each line stands alone.
func linesOf(text string, index bool) []line {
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
		header  bool
	)
	for start := 0; start <= len(text); {
		end := len(text)
		if i := strings.IndexByte(text[start:], '\n'); i >= 0 {
			end = start + i
		}
		raw := text[start:end]
		next := line{start: start, from: start}
		if index {
			lines, start = append(lines, next), end+1
			continue
		}
		bare := raw[len(citedRE.FindString(raw)):]
		indent := len(raw) - len(strings.TrimLeft(raw, " \t"))
		mark, inFence := strings.TrimSpace(fenceRE.FindString(raw)), fence != ""
		switch {
		case inFence && mark == fence:
			fence = ""
		case !inFence && mark != "" && closeRE[mark].MatchString(text[end:]):
			fence, inFence = mark, true
		}
		heading := headingRE.FindStringSubmatch(raw)
		kind := prose
		switch {
		case strings.TrimSpace(raw) == "":
			kind = empty
		case inFence:
			if kind = last; last == empty {
				kind = aside
			}
		case itemRE.MatchString(bare) && len(bare) < len(raw):
			kind = citation
		case itemRE.MatchString(bare) && strings.HasPrefix(strings.TrimSpace(bare), "|"):
			kind = row
		case itemRE.MatchString(bare):
			kind = item
		case len(bare) < len(raw):
			kind = citation
		case heading != nil:
		case last == item && indent > 0 || last == aside:
			kind = last
		case indent > 0 && len(open) > 0 && last != prose:
			kind = aside
		}
		starts := kind != last || heading != nil && !inFence || !inFence && kind != empty && itemRE.MatchString(bare)
		if last == prose && starts {
			intro = aboutInjection(text[lines[len(lines)-1].from:start])
		}
		switch {
		case kind == empty:
		case !starts:
			prev := lines[len(lines)-1]
			next.from = prev.from
			if kind != prose {
				next.listed, next.told = prev.listed, prev.told
			}
		case kind == prose:
			open = nil
			if heading != nil {
				if level := len(heading[1]); section == 0 || level <= section {
					section = 0
					if aboutInjection(raw) {
						section = level
					}
				}
				next.listed, next.told = true, intro || section > 0
			}
		case kind == item:
			for len(open) > 0 && open[len(open)-1].indent >= indent {
				open = open[:len(open)-1]
			}
			next.listed, next.told = true, intro || section > 0
			if len(open) > 0 {
				up := &open[len(open)-1]
				if !up.asked {
					up.asked, up.told = true, up.told || aboutInjection(text[up.start:start])
				}
				next.told = up.told
			}
			open = append(open, parent{start: start, indent: indent, told: next.told})
		case kind == row:
			if last != row {
				header = false
			} else if tableRE.MatchString(raw) {
				header = aboutInjection(text[lines[len(lines)-1].start:start])
			}
			next.listed, next.told = true, intro || section > 0 || header
		case kind == citation:
			next.listed, next.told = true, intro || section > 0
		}
		lines, last, start = append(lines, next), kind, end+1
	}
	return lines
}
