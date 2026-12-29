package memory

import (
	"bytes"
	"fmt"
	"path"
	"strings"

	"github.com/17tayyy/wong/memory/note"
	"github.com/17tayyy/wong/memory/reminder"
	"github.com/17tayyy/wong/memory/secrets"
)

// MaxFileSize is the largest file of the brain the server keeps; a bigger one stays on its computer.
const MaxFileSize = 1 << 20

// Synced says whether a file of a computer's brain folder travels to the server: the shelves, the skills, the
// reminders and the map of repositories to projects, without anything of the computer's own, which lives in folders starting with a dot.
func Synced(rel string) bool {
	for _, part := range strings.Split(rel, "/") {
		if strings.HasPrefix(part, ".") {
			return false
		}
	}
	return strings.HasPrefix(rel, "me/") || strings.HasPrefix(rel, "projects/") || strings.HasPrefix(rel, "skills/") ||
		strings.HasPrefix(rel, reminder.Dir+"/") || rel == "remotes.yaml"
}

// Kept says whether a file of the brain is a note with visibility: local, which stays on its computer.
func Kept(rel string, data []byte) (bool, error) {
	if !strings.HasSuffix(rel, ".md") {
		return false, nil
	}
	return note.KeptLocal(data)
}

// Unfit says why a note, a shelf's MEMORY.md or a reminder left to do is not to be kept as it is: it holds characters
// nobody sees, or it orders the agent that reads it to do what the rules look for; "" for one that is fit, and for any
// other file.
func Unfit(rel string, data []byte, rules note.Rules) string {
	if _, ok := reminder.IDOf(rel); ok {
		r, err := reminder.Parse(rel, data)
		if err != nil {
			return ""
		}
		return r.Unfit(rules)
	}
	if !strings.HasSuffix(rel, ".md") || !strings.HasPrefix(rel, "me/") && !strings.HasPrefix(rel, "projects/") {
		return ""
	}
	if path.Base(rel) == "MEMORY.md" {
		return rules.RefuseIndex(data)
	}
	return rules.Refuse(data)
}

// Leaks says what looks like a secret in a file of the brain, by line and kind, or "" when it has none.
func Leaks(rel string, data []byte) string {
	if bytes.IndexByte(data, 0) >= 0 {
		return ""
	}
	found := secrets.Scan(data)
	if len(found) == 0 {
		return ""
	}
	advice := "take it out"
	if strings.HasSuffix(rel, ".md") {
		advice += ", or set visibility: local to keep the note on this machine"
	}
	return fmt.Sprintf("it holds what looks like a secret, at %s: %s", secrets.List(found), advice)
}
