package hook

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/17tayyy/wong/memory/product"
)

var ask = SaveAsk{Files: 5, Notes: 3}

// attend makes the test's process look like a session of Claude Code with a person in front.
func attend(t *testing.T) {
	t.Helper()
	t.Setenv("CLAUDE_CODE_ENTRYPOINT", "cli")
	t.Setenv("CLAUDE_CODE_SESSION_ATTENDED", "1")
}

func begun(t *testing.T) (Env, string, Input) {
	t.Helper()
	attend(t)
	env, repo := newEnv(t)
	commitAt(t, repo, "before the session", time.Now().Add(-time.Hour))
	in := Input{SessionID: "s1", Cwd: repo}
	SessionBegan(in, env)
	return env, repo, in
}

func commitAt(t *testing.T, repo, subject string, at time.Time) {
	t.Helper()
	t.Setenv("GIT_COMMITTER_DATE", at.Format(time.RFC3339))
	run(t, repo, "commit", "-q", "--allow-empty", "-m", subject)
}

func commitNow(t *testing.T, repo string) { commitAt(t, repo, "work", time.Now().Add(time.Minute)) }

func edit(env Env, in Input, tool string, files ...string) {
	for _, f := range files {
		in.ToolName, in.ToolInput.FilePath = tool, f
		SessionEdited(in, env)
	}
}

func files(dir string, n int) []string {
	var out []string
	for i := range n {
		out = append(out, filepath.Join(dir, fmt.Sprintf("f%d.go", i)))
	}
	return out
}

// noteAt writes a note as wong note write leaves it: a file no hook on a tool sees.
func noteAt(t *testing.T, env Env, rel string, at time.Time) {
	t.Helper()
	path := filepath.Join(env.Brain, filepath.FromSlash(rel))
	write(t, path, "---\nname: n\ndescription: d\n---\nBody.\n")
	if err := os.Chtimes(path, at, at); err != nil {
		t.Fatal(err)
	}
}

func TestASessionThatWorkedAndSavedNothingIsAskedOnce(t *testing.T) {
	for name, work := range map[string]func(*testing.T, Env, string, Input){
		"a commit":   func(t *testing.T, _ Env, repo string, _ Input) { commitNow(t, repo) },
		"five files": func(_ *testing.T, env Env, repo string, in Input) { edit(env, in, "Edit", files(repo, 5)...) },
	} {
		t.Run(name, func(t *testing.T) {
			env, repo, in := begun(t)
			work(t, env, repo, in)

			got := AskToSave(in, env, ask)

			var out struct {
				HookSpecificOutput struct{ HookEventName, AdditionalContext string }
			}
			if err := json.Unmarshal([]byte(got), &out); err != nil || out.HookSpecificOutput.HookEventName != "Stop" {
				t.Fatalf("answer %q: %v", got, err)
			}
			for _, want := range []string{
				product.Name + ": this session has done work and saved no note", "a pitfall", "a decision and why", "what the user prefers",
				"at most 3 notes", "`" + product.Name + " note search <words>`", "`" + product.Name + " note write --to acme`",
				"Do not save how the work stands", "Nothing to save is a valid answer",
			} {
				if !strings.Contains(out.HookSpecificOutput.AdditionalContext, want) {
					t.Errorf("the request lacks %q:\n%s", want, got)
				}
			}

			going := in
			going.StopHookActive = true
			if got := AskToSave(going, env, ask); got != "" {
				t.Errorf("asked again as the agent answers: %s", got)
			}
			edit(env, in, "Edit", files(filepath.Join(repo, "more"), 6)...)
			SessionBegan(in, env)
			if got := AskToSave(in, env, ask); got != "" {
				t.Errorf("asked again on the next turn: %s", got)
			}
		})
	}
}

func TestASessionThatSavedANoteIsNotAsked(t *testing.T) {
	later := time.Now().Add(time.Minute)
	for name, save := range map[string]func(*testing.T, Env, Input){
		"in its project":      func(t *testing.T, env Env, _ Input) { noteAt(t, env, "projects/acme/new.md", later) },
		"in me":               func(t *testing.T, env Env, _ Input) { noteAt(t, env, "me/new.md", later) },
		"an old one, updated": func(t *testing.T, env Env, _ Input) { noteAt(t, env, "projects/acme/a.md", later) },
		"elsewhere, with a tool": func(_ *testing.T, env Env, in Input) {
			edit(env, in, "Write", filepath.Join(env.Brain, "projects/shop/n.md"))
		},
	} {
		t.Run(name, func(t *testing.T) {
			env, repo, in := begun(t)
			commitNow(t, repo)
			save(t, env, in)
			if got := AskToSave(in, env, ask); got != "" {
				t.Errorf("asked: %s", got)
			}
		})
	}
}

func TestWhatIsNoNoteOfTheSessionDoesNotCountAsOne(t *testing.T) {
	env, repo, in := begun(t)
	commitNow(t, repo)
	noteAt(t, env, "projects/acme/pulled.md", time.Now().Add(-time.Hour))
	noteAt(t, env, "projects/shop/other-session.md", time.Now().Add(time.Minute))
	noteAt(t, env, "projects/acme/MEMORY.md", time.Now().Add(time.Minute))
	if got := AskToSave(in, env, ask); got == "" {
		t.Error("not asked")
	}
}

func TestASessionWithoutWorkIsNotAsked(t *testing.T) {
	env, repo, in := begun(t)
	run(t, repo, "checkout", "-q", "-b", "other")
	run(t, repo, "reset", "-q", "--hard", "HEAD")
	edit(env, in, "Edit", files(repo, 4)...)
	edit(env, in, "Edit", files(repo, 4)...)
	edit(env, in, "Write", files(filepath.Join(env.Home, "scratch"), 5)...)
	if got := AskToSave(in, env, ask); got != "" {
		t.Errorf("asked: %s", got)
	}
	commitNow(t, repo)
	if got := AskToSave(in, env, ask); got == "" {
		t.Error("not asked once the work came")
	}
}

func TestTheRequestTurnedOff(t *testing.T) {
	env, repo, in := begun(t)
	commitNow(t, repo)
	if got := AskToSave(in, env, SaveAsk{}); got != "" {
		t.Errorf("asked: %s", got)
	}
}

func TestTheOtherHooksKeepNothingForTheRequest(t *testing.T) {
	attend(t)
	env, repo := newEnv(t)
	in := Input{SessionID: "s1", Cwd: repo, ToolName: "Write"}
	in.ToolInput.FilePath = filepath.Join(repo, "x.go")
	SessionStart(context.Background(), in, env)
	FileNotes(in, env)
	NoteWritten(in, env)
	if _, err := os.Stat(filepath.Join(env.Brain, product.StateDir, workDir)); !os.IsNotExist(err) {
		t.Errorf("a program that does not ask keeps what the sessions do: %v", err)
	}
}

func TestSessionsThatAreNeverAsked(t *testing.T) {
	for name, change := range map[string]func(*testing.T, *Env, *Input){
		"claude -p":          func(t *testing.T, _ *Env, _ *Input) { t.Setenv("CLAUDE_CODE_SESSION_ATTENDED", "0") },
		"the Agent SDK":      func(t *testing.T, _ *Env, _ *Input) { t.Setenv("CLAUDE_CODE_ENTRYPOINT", "sdk-ts") },
		"a repo not linked":  func(_ *testing.T, env *Env, _ *Input) { env.Repos = nil },
		"no session id":      func(_ *testing.T, _ *Env, in *Input) { in.SessionID = "" },
		"a start not kept":   func(_ *testing.T, _ *Env, in *Input) { in.SessionID = "s2" },
		"an aborted turn":    func(_ *testing.T, env *Env, in *Input) { env.Agent, in.Status = Cursor, "aborted" },
		"a Cursor follow-up": func(_ *testing.T, env *Env, in *Input) { env.Agent, in.Status, in.LoopCount = Cursor, "completed", 1 },
		"a Cursor background agent": func(_ *testing.T, env *Env, in *Input) {
			env.Agent, in.SessionID, in.Background = Cursor, "s3", true
			SessionBegan(*in, *env)
		},
		"no place to remember it": func(t *testing.T, env *Env, _ *Input) {
			state := filepath.Join(env.Brain, product.StateDir, workDir, "s1")
			if err := os.Chmod(state, 0o444); err != nil {
				t.Fatal(err)
			}
			if f, err := os.OpenFile(state, os.O_APPEND|os.O_WRONLY, 0); err == nil {
				f.Close()
				t.Skip("this user writes in read-only files")
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			env, repo, in := begun(t)
			commitNow(t, repo)
			change(t, &env, &in)
			if got := AskToSave(in, env, ask); got != "" && got != "{}" {
				t.Errorf("asked: %s", got)
			}
		})
	}
}

func TestTheRequestInCodexAndCursor(t *testing.T) {
	env, repo, in := begun(t)
	commitNow(t, repo)

	env.Agent = Codex
	for source, asks := range map[string]bool{`"exec"`: false, `"mcp"`: false, `{"subagent":"review"}`: false, "": false, `"cli"`: true} {
		dir := t.TempDir()
		in.SessionID, in.TranscriptPath = "codex-"+filepath.Base(dir), filepath.Join(dir, "rollout.jsonl")
		SessionBegan(in, env)
		if source != "" {
			write(t, in.TranscriptPath, `{"type":"session_meta","payload":{"id":"x","source":`+source+"}}\n{}\n")
		}
		got := AskToSave(in, env, ask)
		if (got != "") != asks || (asks && !strings.HasPrefix(got, `{"decision":"block","reason":"`)) {
			t.Errorf("a Codex session from %s: %q", source, got)
		}
	}

	env.Agent, in = Cursor, Input{SessionID: "s1", Cwd: repo, Status: "completed"}
	if got := AskToSave(in, env, ask); !strings.HasPrefix(got, `{"followup_message":"`) || !strings.Contains(got, "the maintain-brain skill") {
		t.Errorf("Cursor: %q", got)
	}
	if got := AskToSave(in, env, ask); got != "{}" {
		t.Errorf("Cursor, the next turn: %q", got)
	}
}
