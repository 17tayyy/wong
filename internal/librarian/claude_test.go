package librarian

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestOnlyWhatClaudeSaysOfTheNotesIsAnAnswerOfNoUse(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	for says, ofTheNotes := range map[string]bool{
		`{"is_error":true,"result":"API Error: this request appears to violate our Usage Policy"}`: true,
		`{"is_error":true,"result":"Prompt is too long"}`:                                          true,
		`{"is_error":false,"stop_reason":"refusal","result":""}`:                                   true,
		`{"is_error":true,"result":"Claude usage limit reached"}`:                                  false,
		`{"is_error":true,"result":"Not logged in"}`:                                               false,
		`command failed`: false,
	} {
		script := "#!/bin/sh\ncat > /dev/null\necho '" + says + "'\n"
		if err := os.WriteFile(filepath.Join(dir, "claude"), []byte(script), 0o755); err != nil {
			t.Fatal(err)
		}
		if _, err := Claude("")(t.Context(), "", "{}"); err == nil || errors.Is(err, ErrAnswer) != ofTheNotes {
			t.Errorf("claude said %s: %v", says, err)
		}
	}
}
