package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// shelfWorld is a machine with no server, whose repository acme-api is linked to the brain's project acme, with a
// shelf of notes on many topics; it gives the repository's folder and the brain's.
func shelfWorld(t *testing.T) (repo, brain string) {
	t.Helper()
	home := t.TempDir()
	for k, v := range map[string]string{"HOME": home, "XDG_CONFIG_HOME": filepath.Join(home, ".config"), "WONG_BRAIN": "",
		"LINEAR_API_KEY": "", "GIT_CONFIG_GLOBAL": os.DevNull} {
		t.Setenv(k, v)
	}
	brain = filepath.Join(home, ".wong")
	repo = filepath.Join(home, "code", "acme-api")
	if out, err := exec.Command("git", "init", "-q", repo).CombinedOutput(); err != nil {
		t.Fatalf("git init: %v\n%s", err, out)
	}
	put := func(path, content string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	put(filepath.Join(home, ".config", "wong", "repos.yaml"), "acme:\n  - "+repo+"\n")
	note := func(name, kind, description, extra string) {
		put(filepath.Join(brain, "projects", "acme", name+".md"), "---\nname: "+name+"\ndescription: "+description+
			"\nkind: "+kind+"\nscope: project:acme\n"+extra+"---\n\nThe body of "+name+" stays out of the context.\n")
	}
	topics := []string{"logging", "metrics", "queues", "emails", "search", "exports", "caching", "uploads"}
	for i := range 40 {
		topic := topics[i%len(topics)]
		note(fmt.Sprintf("%s-%02d", topic, i), "pitfall", "Something about "+topic+" in the shop",
			fmt.Sprintf("tags: [%s]\nsources:\n  - file:acme-api/services/%s/handler%d.go\n", topic, topic, i))
	}
	note("payments-webhook-signature", "pitfall", "The payments webhook answers 401 when the signature secret rotated",
		"tags: [webhooks, payments]\n")
	note("billing-migrations", "decision", "Migrations of the billing models run by hand before a release",
		"applies_to:\n  - app/billing/**\n")
	put(filepath.Join(brain, "projects", "acme", "MEMORY.md"), "- index\n")
	return repo, brain
}

// say runs the hook of a message for agent, and gives what it answers.
func say(t *testing.T, agent, repo, session, message string) string {
	t.Helper()
	in, _ := json.Marshal(map[string]string{"session_id": session, "cwd": repo, "prompt": message})
	cmd := newRootCmd()
	var out, errs bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetErr(&errs)
	cmd.SetIn(bytes.NewReader(in))
	cmd.SetArgs([]string{"hook", "user-prompt-submit", "--agent", agent})
	if err := cmd.Execute(); err != nil || errs.Len() > 0 {
		t.Fatalf("user-prompt-submit: %v\n%s", err, errs.String())
	}
	return out.String()
}

// added is what the hook of a message adds to a Claude Code or Codex session.
func added(t *testing.T, answer string) string {
	t.Helper()
	if answer == "" {
		return ""
	}
	var a struct {
		HookSpecificOutput struct {
			HookEventName     string `json:"hookEventName"`
			AdditionalContext string `json:"additionalContext"`
		} `json:"hookSpecificOutput"`
	}
	if err := json.Unmarshal([]byte(answer), &a); err != nil || a.HookSpecificOutput.HookEventName != "UserPromptSubmit" {
		t.Fatalf("user-prompt-submit answered %q: %v", answer, err)
	}
	return a.HookSpecificOutput.AdditionalContext
}

func TestAMessageBringsTheNotesOfItsTopic(t *testing.T) {
	repo, _ := shelfWorld(t)

	got := added(t, say(t, "claude", repo, "s1", "the payments webhook gives a 401 since this morning"))

	want := "- payments-webhook-signature (~/.wong/projects/acme/payments-webhook-signature.md), a pitfall: The payments webhook answers 401 when the signature secret rotated"
	if !strings.Contains(got, `wong: notes of the brain's project "acme"`) || !strings.Contains(got, want) {
		t.Errorf("the context lacks the note on the webhook, %q:\n%s", want, got)
	}
	if strings.Contains(got, "body of") || strings.Contains(got, "logging-") || strings.Contains(got, "billing-migrations") {
		t.Errorf("the context carries a body or notes on other topics:\n%s", got)
	}

	if again := say(t, "claude", repo, "s1", "the payments webhook still gives a 401"); again != "" {
		t.Errorf("a note came twice in a session: %q", again)
	}
	if got := added(t, say(t, "codex", repo, "s2", "the payments webhook gives a 401")); !strings.Contains(got, want) {
		t.Errorf("Codex lacks the note on the webhook:\n%s", got)
	}
}

func TestAMessageBringsTheNotesOfTheFileItNames(t *testing.T) {
	repo, _ := shelfWorld(t)

	got := added(t, say(t, "claude", repo, "s1", "app/billing/invoice.py breaks on the last line"))

	if !strings.Contains(got, "- billing-migrations (") {
		t.Errorf("the context lacks the note that applies to app/billing/:\n%s", got)
	}
	if n := strings.Count(got, "\n- "); n > 5 {
		t.Errorf("a message brought %d notes, more than 5:\n%s", n, got)
	}
}

func TestAMessageOffTheShelfBringsNothing(t *testing.T) {
	repo, _ := shelfWorld(t)

	for _, message := range []string{"what time is it in Tokyo?", "thanks, that works", ""} {
		if got := say(t, "claude", repo, "s1", message); got != "" {
			t.Errorf("%q brought %q", message, got)
		}
	}
	if got := say(t, "claude", t.TempDir(), "s1", "the payments webhook gives a 401"); got != "" {
		t.Errorf("a folder outside any linked repository brought %q", got)
	}
}

func TestCursorTakesTheNotesOfAMessageAsJSON(t *testing.T) {
	repo, _ := shelfWorld(t)

	if got := say(t, "cursor", repo, "c1", "what time is it in Tokyo?"); got != "{}" {
		t.Errorf("Cursor got %q for an unrelated message", got)
	}
	var a map[string]string
	got := say(t, "cursor", repo, "c1", "the payments webhook gives a 401")
	if err := json.Unmarshal([]byte(got), &a); err != nil || !strings.Contains(a["additional_context"], "payments-webhook-signature") || len(a) != 1 {
		t.Errorf("Cursor got %q: %v", got, err)
	}
}

func TestEvalSaysWhatTheSearchFinds(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	brain := filepath.Join(home, ".wong")
	sample := filepath.Join("..", "..", "memory", "testdata", "eval")
	if err := os.CopyFS(brain, os.DirFS(filepath.Join(sample, "brain"))); err != nil {
		t.Fatal(err)
	}

	out, err := run(t, "--brain", brain, "eval", filepath.Join(sample, "cases.yaml"))
	if err != nil || !strings.Contains(out, "11   1/1     1     send.py sends the confirmation twice") ||
		!strings.Contains(out, "total: 11/11 of the notes wanted among the first 5 (100%), at least one in 11/11 cases, mean 1/first 1.00") {
		t.Errorf("eval: %v\n%s", err, out)
	}

	own := filepath.Join(home, ".config", "wong", "brain-eval.yaml")
	if _, err := run(t, "--brain", brain, "eval"); err == nil || !strings.Contains(err.Error(), own) {
		t.Errorf("without cases nor brain-eval.yaml: %v", err)
	}
	if err := os.MkdirAll(filepath.Dir(own), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(own, []byte("shelf: demo\ncases:\n  - text: the api returns a product twice\n    want: [deploy-viernes]\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	out, err = run(t, "--brain", brain, "eval")
	if err != nil || !strings.Contains(out, "1    0/1     -     the api returns a product twice\n     wanted deploy-viernes; came api-paginacion") {
		t.Errorf("eval with the cases of wong's config folder: %v\n%s", err, out)
	}
	if err := os.WriteFile(own, []byte("shelf: demo\ncases:\n  - text: zzz qqq\n    want: [deploy-viernes]\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	out, err = run(t, "--brain", brain, "eval")
	if err != nil || !strings.Contains(out, "     wanted deploy-viernes; came nothing\n") {
		t.Errorf("eval of a case the search finds nothing for: %v\n%s", err, out)
	}
	if _, err := run(t, "--brain", filepath.Join(home, "none"), "eval", filepath.Join(sample, "cases.yaml")); err == nil {
		t.Error("eval on a brain without the shelf passed")
	}
}
