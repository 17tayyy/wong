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
	"time"
)

func TestHookNeverFailsTheSession(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))

	for _, input := range []string{"not json", `{"cwd": "` + home + `", "session_id": "s"}`} {
		for _, event := range []string{"session-start", "session-end", "user-prompt-submit", "stop"} {
			cmd := newRootCmd()
			var out bytes.Buffer
			cmd.SetOut(&out)
			cmd.SetErr(&out)
			cmd.SetIn(strings.NewReader(input))
			cmd.SetArgs([]string{"--brain", filepath.Join(home, ".wong"), "hook", event})
			if err := cmd.Execute(); err != nil {
				t.Errorf("hook %s with %q: %v", event, input, err)
			}
		}
	}

	if _, err := run(t, "hook", "session-middle"); err == nil {
		t.Error("an unknown hook was accepted")
	}
	if _, err := run(t, "hook", "session-start", "--agent", "aider"); err == nil {
		t.Error("an unknown agent was accepted")
	}
}

func TestClaudeHooksStayQuietInCursor(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	for _, event := range []string{"session-start", "pre-tool-use", "post-tool-use", "user-prompt-submit", "stop", "session-end"} {
		cmd := newRootCmd()
		var out bytes.Buffer
		cmd.SetOut(&out)
		cmd.SetErr(&out)
		cmd.SetIn(strings.NewReader(`{"session_id":"c1","cursor_version":"2026.10.22","workspace_roots":["` + home + `"],"tool_name":"Read","tool_input":{"file_path":"` + home + `/x"}}`))
		cmd.SetArgs([]string{"--brain", filepath.Join(home, ".wong"), "hook", event})
		if err := cmd.Execute(); err != nil || out.String() != "{}" {
			t.Errorf("hook %s from Claude Code's plugin in Cursor: %q, %v", event, out.String(), err)
		}
	}
}

// waitForFileClock returns once a new file is dated after the call: the system dates files some milliseconds behind time.Now.
func waitForFileClock(t *testing.T) {
	t.Helper()
	called, path := time.Now(), filepath.Join(t.TempDir(), "clock")
	for range 1000 {
		if err := os.WriteFile(path, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
		info, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		if info.ModTime().After(called) {
			return
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatal("new files are still dated before the session began")
}

// workedSession starts a session with the hooks in a linked repo and makes a commit in it; it returns the input of its hooks.
func workedSession(t *testing.T, id string) string {
	t.Helper()
	t.Setenv("CLAUDE_CODE_ENTRYPOINT", "cli")
	t.Setenv("CLAUDE_CODE_SESSION_ATTENDED", "1")
	repo := filepath.Join(os.Getenv("HOME"), "acme", "acme-api")
	git := func(args ...string) {
		out, err := exec.Command("git", append([]string{"-C", repo, "-c", "user.name=t", "-c", "user.email=t@t"}, args...)...).CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	if err := os.MkdirAll(repo, 0o755); err != nil {
		t.Fatal(err)
	}
	git("init", "-q")
	t.Chdir(repo)
	if out, err := run(t, "link", "--project", "acme"); err != nil {
		t.Fatalf("wong link: %v\n%s", err, out)
	}
	input := fmt.Sprintf(`{"session_id":%q,"cwd":%q,"stop_hook_active":false}`, id, repo)
	if out, err := runWithInput(t, input, "hook", "session-start"); err != nil {
		t.Fatalf("wong hook session-start: %v\n%s", err, out)
	}
	waitForFileClock(t)
	t.Setenv("GIT_COMMITTER_DATE", time.Now().Add(time.Minute).Format(time.RFC3339))
	git("commit", "-q", "--allow-empty", "-m", "work")
	return input
}

func TestStopAsksForNotesUnlessTurnedOff(t *testing.T) {
	noteEnv(t)
	stop := func(input string) string {
		t.Helper()
		out, err := runWithInput(t, input, "hook", "stop")
		if err != nil {
			t.Fatal(err)
		}
		return out
	}

	input := workedSession(t, "on")
	if out := stop(input); !strings.Contains(out, "at most 3 notes") {
		t.Errorf("after a commit and no note: %q", out)
	}
	if out := stop(input); out != "" {
		t.Errorf("on the next turn: %q", out)
	}

	input = workedSession(t, "saved")
	if out, err := runWithInput(t, "Body.", "note", "write", "--to", "acme", "--name", "deploys", "--description", "How acme deploys", "--kind", "project"); err != nil {
		t.Fatalf("wong note write: %v\n%s", err, out)
	}
	if out := stop(input); out != "" {
		t.Errorf("after wong note write: %q", out)
	}

	verify := func(want bool, args ...string) {
		t.Helper()
		if out, err := runWithInput(t, "", append([]string{"note", "verify"}, args...)...); (err == nil) != want {
			t.Fatalf("wong note verify %v: %v\n%s", args, err, out)
		}
	}
	input = workedSession(t, "upkeep")
	verify(true, "orca", "--source", "https://example.com/orca")
	verify(false, "broken")
	if out := stop(input); !strings.Contains(out, "saved no note") {
		t.Errorf("after wong note verify: %q", out)
	}

	input = workedSession(t, "elsewhere")
	t.Setenv("CLAUDE_CODE_SESSION_ID", "elsewhere")
	if out, err := runWithInput(t, "Body.", "note", "write", "--to", "shop", "--name", "carts", "--description", "How the shop keeps carts", "--kind", "project"); err != nil {
		t.Fatalf("wong note write: %v\n%s", err, out)
	}
	if out := stop(input); out != "" {
		t.Errorf("after wong note write in another project: %q", out)
	}

	input = workedSession(t, "headless")
	t.Setenv("CLAUDE_CODE_SESSION_ATTENDED", "0")
	if out := stop(input); out != "" {
		t.Errorf("in claude -p: %q", out)
	}

	input = workedSession(t, "off")
	for _, settings := range []string{"save:\n  ask: false\n", "save:\n  asks: true\n"} {
		configure(t, settings)
		if out := stop(input); strings.Contains(out, "saved no note") {
			t.Errorf("with %q: %q", settings, out)
		}
	}
	configure(t, "save:\n  ask: true\n")
	if out := stop(input); !strings.Contains(out, "at most 3 notes") {
		t.Errorf("turned on again: %q", out)
	}
}

func TestThePluginsCallHooksWongHas(t *testing.T) {
	for file, flag := range map[string]string{"hooks.json": "", "codex.json": " --agent codex"} {
		data, err := os.ReadFile(filepath.Join("..", "..", "plugin", "hooks", file))
		if err != nil {
			t.Fatal(err)
		}
		var config struct {
			Hooks map[string][]struct{ Hooks []struct{ Command string } }
		}
		if err := json.Unmarshal(data, &config); err != nil {
			t.Fatalf("%s: %v", file, err)
		}
		for event, name := range map[string]string{"SessionStart": "session-start", "PostToolUse": "post-tool-use", "Stop": "stop"} {
			if h := config.Hooks[event]; len(h) != 1 || len(h[0].Hooks) != 1 || h[0].Hooks[0].Command != "wong hook "+name+flag {
				t.Errorf("%s: %s runs %+v", file, event, h)
			}
		}
	}
}
