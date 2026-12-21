package mcp

import (
	"strings"
	"testing"
)

func TestReminders(t *testing.T) {
	store, c := setup(t)

	out, failed := c.tool("add_reminder", `{"text":"Delete the old note","repo":"git@github.com:acme/api.git","when":"issue:ENG-15"}`)
	if failed || !strings.Contains(out, "for the agent in acme; it waits for issue:ENG-15") {
		t.Fatalf("add_reminder = %q", out)
	}
	left, err := store.Reminders("acme")
	if err != nil || len(left) != 1 || left[0].By != "session on codex" {
		t.Fatalf("the store keeps %+v, %v", left, err)
	}
	id := left[0].ID
	for _, args := range []string{`{"text":"x"}`, `{"text":"x","project":"nope"}`, `{"text":"x","project":"acme","when":"soon"}`, `{"text":" ","project":"acme"}`} {
		if out, failed := c.tool("add_reminder", args); !failed {
			t.Errorf("add_reminder %s = %q", args, out)
		}
	}
	if out, _ := c.tool("list_reminders", `{"project":"acme"}`); !strings.Contains(out, id+" [open] acme, for the agent: Delete the old note (waits for issue:ENG-15); left by session on codex") {
		t.Errorf("list_reminders = %q", out)
	}
	if out, failed := c.tool("done_reminder", `{"id":"`+id+`","session":"s1"}`); failed || !strings.Contains(out, "Marked "+id+" done") {
		t.Errorf("done_reminder = %q", out)
	}
	if out, _ := c.tool("list_reminders", `{}`); !strings.Contains(out, "No reminders left to do") {
		t.Errorf("after done = %q", out)
	}
	if out, failed := c.tool("done_reminder", `{"id":"`+id+`"}`); !failed {
		t.Errorf("done twice = %q", out)
	}
}
