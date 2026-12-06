// Package search is how the brain's tool finds the notes of the brain for a text: BM25 over a note's name, description, tags,
// keys, paths and body, each weighed apart, plus how closely its paths reach the files the text names. Every search
// of the brain goes through it, so that they all find and order the same.
package search

import (
	"cmp"
	"math"
	"path"
	"slices"
	"strings"

	"github.com/17tayyy/wong/memory/note"
)

const (
	fieldName = iota
	fieldDescription
	fieldTags
	fieldKeys
	fieldPaths
	fieldBody
	fields
)

// weight is how much a word counts in each field, and spread how much a long field dilutes it.
var (
	weight = [fields]float64{3, 2, 3, 3, 1.5, 0.6}
	spread = [fields]float64{0.5, 0.5, 0.3, 0.5, 0.5, 0.75}
)

const (
	k1 = 1.2
	// scale puts BM25 on the scale of pathScore and of the thresholds of the configuration: a rare word of the text in a
	// note's name scores about 10, as the same file does.
	scale = 4
)

// Doc is a note as the search reads it: how often each word is in each field, and the paths it cites or applies to.
type Doc struct {
	Terms     [fields]map[string]int
	Len       [fields]int
	Sources   []string
	AppliesTo []string
}

// NewDoc reads a note for the search.
func NewDoc(n *note.Note) Doc { return FileDoc(n, "") }

// FileDoc reads for the search a note kept in a file of this path, whose name, when it is not the note's, finds it
// as its name does.
func FileDoc(n *note.Note, file string) Doc {
	var d Doc
	name := n.Name
	if stem := strings.TrimSuffix(path.Base(file), ".md"); file != "" && stem != n.Name {
		name += " " + stem
	}
	paths := append(slices.Clone(n.Sources), n.AppliesTo...)
	for f, text := range [fields]string{name, n.Description, strings.Join(n.Tags, " "), strings.Join(n.Keys, " "),
		strings.Join(paths, " "), n.Body} {
		d.Terms[f] = map[string]int{}
		for _, w := range Words(text) {
			d.Terms[f][w]++
			d.Len[f]++
		}
	}
	d.Sources, d.AppliesTo = n.Sources, n.AppliesTo
	return d
}

// Index is a set of notes to search, with what BM25 needs of them all.
type Index struct {
	docs []Doc
	df   map[string]int
	avg  [fields]float64
}

// New is the index of these notes.
func New(docs []Doc) *Index {
	ix := &Index{docs: docs, df: map[string]int{}}
	for _, d := range docs {
		seen := map[string]bool{}
		for f := range fields {
			ix.avg[f] += float64(d.Len[f])
			for w := range d.Terms[f] {
				if !seen[w] {
					seen[w] = true
					ix.df[w]++
				}
			}
		}
	}
	for f := range fields {
		ix.avg[f] /= float64(max(len(docs), 1))
	}
	return ix
}

// Notes is the index of these notes.
func Notes(notes []*note.Note) *Index {
	docs := make([]Doc, len(notes))
	for i, n := range notes {
		docs[i] = NewDoc(n)
	}
	return New(docs)
}

// Query is what a search looks for: a text, the files and folders it is about besides those the text names, and the
// repository it is on, which notes cite as the first folder of their file: sources.
type Query struct {
	Text  string
	Paths []string
	Repo  string
}

// Scores is how much each note of the index has to do with the query, in the index's order: the BM25 of the words of
// the query in its fields, and pathScore for the files the query names. A word no note holds counts as the best of
// the words it begins.
func (ix *Index) Scores(q Query) []float64 {
	words := slices.Compact(slices.Sorted(slices.Values(Words(q.Text + " " + strings.Join(q.Paths, " ")))))
	mentions := mentioned(q.Text)
	for _, p := range q.Paths {
		if m, ok := mentionOf(p, true); ok && !slices.Contains(mentions, m) {
			mentions = append(mentions, m)
		}
	}
	groups := make([][]string, 0, len(words))
	for _, w := range words {
		groups = append(groups, ix.forms(w))
	}
	n := float64(len(ix.docs))
	out := make([]float64, len(ix.docs))
	for i, d := range ix.docs {
		score := 0.0
		for _, forms := range groups {
			best := 0.0
			for _, w := range forms {
				tf := 0.0
				for f := range fields {
					if c := d.Terms[f][w]; c > 0 {
						norm := 1.0
						if ix.avg[f] > 0 {
							norm = 1 - spread[f] + spread[f]*float64(d.Len[f])/ix.avg[f]
						}
						tf += weight[f] * float64(c) / norm
					}
				}
				if tf > 0 {
					df := float64(ix.df[w])
					best = max(best, math.Log(1+(n-df+0.5)/(df+0.5))*tf/(k1+tf))
				}
			}
			score += best
		}
		out[i] = scale*score + float64(pathScore(d, q.Repo, mentions))
	}
	return out
}

// minPrefix is how long a word no note holds has to be to stand for the words it begins, as one being typed does.
const minPrefix = 4

// forms are the words of the index a word of a query stands for: itself, or when no note holds it, those it begins.
func (ix *Index) forms(w string) []string {
	if ix.df[w] > 0 || len(w) < minPrefix {
		return []string{w}
	}
	var out []string
	for v := range ix.df {
		if strings.HasPrefix(v, w) {
			out = append(out, v)
		}
	}
	return out
}

// Hit is a note of an index by its place in it, with its score for a query.
type Hit struct {
	I     int
	Score float64
}

// Search is the notes of the index that have to do with the query, the best first, and in the index's order when
// they score alike.
func (ix *Index) Search(q Query) []Hit { return Hits(ix.Scores(q)) }

// Hits are the notes of these scores above 0, the best first, and in their order when they score alike.
func Hits(scores []float64) []Hit {
	var hits []Hit
	for i, s := range scores {
		if s > 0 {
			hits = append(hits, Hit{I: i, Score: s})
		}
	}
	slices.SortStableFunc(hits, func(a, b Hit) int { return cmp.Compare(b.Score, a.Score) })
	return hits
}

// Matches says whether a line of text holds a word of the query, as the search compares words.
func Matches(line, query string) bool {
	words := Words(query)
	return slices.ContainsFunc(Words(line), func(w string) bool { return slices.Contains(words, w) })
}
