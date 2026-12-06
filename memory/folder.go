package memory

import (
	"fmt"
	"regexp"
)

var projectRE = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,62}$`)

// Folder is the folder of a shelf: me, or projects/<id>.
func Folder(shelf string) (string, error) {
	if shelf == "me" {
		return "me", nil
	}
	if !projectRE.MatchString(shelf) {
		return "", fmt.Errorf("%q is not a shelf of the brain: me, or a project's id", shelf)
	}
	return "projects/" + shelf, nil
}
