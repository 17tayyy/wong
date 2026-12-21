package check

import "github.com/17tayyy/wong/memory/note"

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
	if orders := rules.Orders(data); orders != "" {
		out = append(out, Finding{rel, Review, ordersRef, orders})
	}
	return out
}

// Unfit reports whether a finding is something a note is refused for: characters nobody sees, or orders to the agent.
func (f Finding) Unfit() bool {
	return f.Ref == hiddenRef || f.Ref == ordersRef
}
