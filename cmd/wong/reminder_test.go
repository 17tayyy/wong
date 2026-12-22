package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestReminder(t *testing.T) {
	brain := noteEnv(t)
	t.Setenv("CLAUDE_CODE_SESSION_ID", "")

	out, err := runWithInput(t, "", "--brain", brain, "reminder", "add", "Delete the old note", "--project", "acme")
	if err != nil || !strings.Contains(out, "a reminder for the agent in acme, due from the next session on") {
		t.Fatalf("add = %q, %v", out, err)
	}
	id, _, _ := strings.Cut(out, ":")
	if out, err := runWithInput(t, "", "--brain", brain, "reminder", "add", "Look at the release", "--project", "acme", "--for", "user", "--when", "release:acme-api", "--session", "s1"); err != nil ||
		!strings.Contains(out, "for the user in acme, waits for release:acme-api") {
		t.Fatalf("add = %q, %v", out, err)
	}
	if out, err := runWithInput(t, "", "--brain", brain, "reminder", "add", "x", "--project", "acme", "--when", "soon"); err == nil {
		t.Errorf("a trigger nobody understands passed: %q", out)
	}

	dated, err := runWithInput(t, "", "--brain", brain, "reminder", "add", "See how it went", "--project", "other", "--when", "2099-12-17")
	if err != nil {
		t.Fatal(err)
	}
	dated, _, _ = strings.Cut(dated, ":")
	if data, _ := os.ReadFile(filepath.Join(brain, "reminders", dated+".yaml")); !strings.Contains(string(data), "at: "+time.Date(2099, 12, 17, 9, 0, 0, 0, time.Local).Format(time.RFC3339)+"\n") {
		t.Errorf("the hour of a date is not kept with its zone: %s", data)
	}
	if _, err := runWithInput(t, "", "--brain", brain, "reminder", "done", dated); err != nil {
		t.Fatal(err)
	}

	out, err = runWithInput(t, "", "--brain", brain, "reminder", "ls", "--project", "acme")
	if err != nil || !strings.Contains(out, id+"  due   acme  for the agent  Delete the old note\n") || !strings.Contains(out, "open  acme  for the user   Look at the release (waits for release:acme-api)") {
		t.Errorf("ls = %q, %v", out, err)
	}
	if out, _ := runWithInput(t, "", "--brain", brain, "reminder", "ls", "--project", "other"); !strings.Contains(out, "no reminders left to do") {
		t.Errorf("another project's = %q", out)
	}
	if out, err := runWithInput(t, "", "--brain", brain, "reminder", "done", id, "--session", "s2"); err != nil || out != "done "+id+": Delete the old note\n" {
		t.Errorf("done = %q, %v", out, err)
	}
	if out, _ := runWithInput(t, "", "--brain", brain, "reminder", "ls", "--project", "acme"); strings.Contains(out, id) {
		t.Errorf("ls after done = %q", out)
	}
	if data, _ := os.ReadFile(filepath.Join(brain, "reminders", id+".yaml")); !strings.Contains(string(data), "done:\n  by: session s2\n  at: ") {
		t.Errorf("the brain keeps %q", data)
	}
	if _, err := runWithInput(t, "", "--brain", brain, "reminder", "done", id); err == nil {
		t.Error("it was done twice")
	}
}
