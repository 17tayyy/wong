package check

import "time"

// Issue is an issue of Linear, or of GitHub for a reminder, as the check reads it: where it stands, and when it was closed, if it was.
type Issue struct {
	Identifier string
	State      string
	Type       string
	ClosedAt   time.Time
}

// Closed reports whether the issue is done or cancelled.
func (i Issue) Closed() bool {
	return i.Type == "completed" || i.Type == "canceled"
}
