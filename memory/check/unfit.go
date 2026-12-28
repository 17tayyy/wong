package check

import (
	"os"
	"path/filepath"

	"github.com/17tayyy/wong/memory/note"
)

const (
	hiddenRef = "hidden character"
	ordersRef = "orders to the agent"
)

// unfit finds what a note already in the brain would be refused for if it were written now.
func unfit(rel string, data []byte, rules note.Rules) []Finding {
	var out []Finding
	if hidden := note.Hidden(data); hidden != "" {
		out = append(out, Finding{rel, Review, hiddenRef, hidden + ", which nobody sees"})
	}
	find := rules.Orders
	if filepath.Base(rel) == "MEMORY.md" {
		find = rules.OrdersInIndex
	}
	if orders := find(data); orders != "" {
		out = append(out, Finding{rel, Review, ordersRef, orders})
	}
	return out
}

// UnfitFile is the same for one file of the brain, such as a MEMORY.md, which has nothing to find when it is not there.
func UnfitFile(brain, rel string, rules note.Rules) []Finding {
	data, err := os.ReadFile(filepath.Join(brain, rel))
	if err != nil {
		return nil
	}
	return unfit(rel, data, rules)
}

// Unfit reports whether a finding is something a note is refused for: characters nobody sees, or orders to the agent.
func (f Finding) Unfit() bool {
	return f.Ref == hiddenRef || f.Ref == ordersRef
}
