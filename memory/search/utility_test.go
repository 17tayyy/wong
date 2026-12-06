package search

import (
	"slices"
	"testing"
)

func TestUtilityMovesTheOrderOnlyWithinItsWeight(t *testing.T) {
	scores := []float64{10, 9, 7, 0}
	utility := []float64{-1, 1, 1, 1}
	got := slices.Clone(scores)
	Nudge(got, utility, 0.2)
	if want := []float64{8, 10.8, 8.4, 0}; !slices.EqualFunc(got, want, func(a, b float64) bool { return a-b < 1e-9 && b-a < 1e-9 }) {
		t.Fatalf("nudged = %v, want %v", got, want)
	}
	order := func(s []float64) []int {
		var out []int
		for _, h := range Hits(s) {
			out = append(out, h.I)
		}
		return out
	}
	if o := order(got); !slices.Equal(o, []int{1, 2, 0}) {
		t.Errorf("order = %v: the note found nowhere came in, or one that serves did not climb", o)
	}
	far := []float64{10, 6}
	Nudge(far, []float64{-1, 1}, 0.2)
	if far[0] <= far[1] {
		t.Errorf("a note that scores 6 climbed over one that scores 10 by its utility alone: %v", far)
	}
	off := slices.Clone(scores)
	Nudge(off, utility, 0)
	if !slices.Equal(off, scores) {
		t.Error("a weight of 0 moved the scores")
	}
	Nudge(off, []float64{5}, 0.2)
	if off[0] != 12 {
		t.Errorf("a utility past 1 moved a note more than the weight: %v", off[0])
	}
}
