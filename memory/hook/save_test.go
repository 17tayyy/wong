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
		"elsewhere, with a tool": func(t *testing.T, env Env, in Input) {
			noteAt(t, env, "projects/shop/n.md", later)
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

func TestTheUpkeepOfANoteIsNotSavingOne(t *testing.T) {
	const upkeep = "---\nname: a\ndescription: d\nkind: project\ntags: [billing]\nsources:\n  - file:acme-api/x.go\nverified: 2026-12-29\n---\nSee [[gone]].\n"
	later := time.Now().Add(time.Minute)
	put := func(t *testing.T, env Env, text string) string {
		path := filepath.Join(env.Brain, "projects", "acme", "a.md")
		write(t, path, text)
		if err := os.Chtimes(path, later, later); err != nil {
			t.Fatal(err)
		}
		return path
	}
	for name, how := range map[string]func(Env, Input, string){
		"by a command": func(Env, Input, string) {},
		"with a tool":  func(env Env, in Input, path string) { edit(env, in, "Edit", path) },
	} {
		t.Run(name, func(t *testing.T) {
			env, repo, in := begun(t)
			commitNow(t, repo)
			how(env, in, put(t, env, upkeep))
			if got := AskToSave(in, env, ask); got == "" {
				t.Error("not asked after the sources, tags and date of a note changed")
			}

			env, repo, in = begun(t)
			commitNow(t, repo)
			how(env, in, put(t, env, upkeep+"It broke when the queue was full.\n"))
			SessionBegan(Input{SessionID: "another", Cwd: repo}, env)
			if got := AskToSave(in, env, ask); got != "" {
				t.Errorf("asked after the note says something new, with another session begun since: %s", got)
			}
		})
	}
}

func TestANoteACommandSavesForTheSession(t *testing.T) {
	env, repo, in := begun(t)
	commitNow(t, repo)
	SessionSaved(env.Brain, "unknown")
	SessionSaved(env.Brain, in.SessionID)
	if got := AskToSave(in, env, ask); got != "" {
		t.Errorf("asked: %s", got)
	}
	if left := readState(env.Brain, workDir, "unknown"); left != nil {
		t.Errorf("kept for a session no hook saw start: %v", left)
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

// stopOf reads what an agent sends to Stop, as its real program writes it.
func stopOf(t *testing.T, format string, args ...any) Input {
	t.Helper()
	in, err := ReadInput(fmt.Appendf(nil, format, args...))
	if err != nil {
		t.Fatal(err)
	}
	return in
}

func TestTheRequestInCodex(t *testing.T) {
	env, repo, _ := begun(t)
	commitNow(t, repo)
	env.Agent = Codex
	for source, asks := range map[string]bool{`"exec"`: false, `"mcp"`: false, `{"subagent":"review"}`: false, "": false, `"cli"`: true} {
		dir := t.TempDir()
		transcript := filepath.Join(dir, "rollout.jsonl")
		if source != "" {
			write(t, transcript, `{"timestamp":"2026-12-29T01:37:20.469Z","ordinal":0,"type":"session_meta","payload":{"id":"x","originator":"o","source":`+source+"}}\n{}\n")
		}
		in := stopOf(t, `{"session_id":"codex-%s","turn_id":"01a2bf71-de53-7d02-8d92-fb00aaa89aaa","transcript_path":%q,"cwd":%q,"hook_event_name":"Stop",`+
			`"model":"gpt-6.1-sol","permission_mode":"default","stop_hook_active":false,"last_assistant_message":"Committed."}`, filepath.Base(dir), transcript, repo)
		SessionBegan(in, env)
		got := AskToSave(in, env, ask)
		if (got != "") != asks || (asks && !strings.HasPrefix(got, `{"decision":"block","reason":"`)) {
			t.Errorf("a Codex session from %s: %q", source, got)
		}
	}
}

func TestTheRequestInCursor(t *testing.T) {
	for name, id := range map[string]string{
		"with both ids":            `"conversation_id":"s1","session_id":"s1"`,
		"with the conversation id": `"conversation_id":"s1"`,
	} {
		t.Run(name, func(t *testing.T) {
			env, repo, _ := begun(t)
			commitNow(t, repo)
			env.Agent = Cursor
			stop := func(status string, loops int) string {
				return AskToSave(stopOf(t, `{%s,"generation_id":"g1","model":"composer","status":%q,"loop_count":%d,"input_tokens":1,"output_tokens":1,"cache_read_tokens":0,"cache_write_tokens":0,`+
					`"hook_event_name":"stop","cursor_version":"2026.12.23-045d656","workspace_roots":[%q],"user_email":null,"transcript_path":null}`, id, status, loops, repo), env, ask)
			}
			if got := stop("aborted", 0); got != "{}" {
				t.Errorf("an aborted turn: %q", got)
			}
			if got := stop("completed", 0); !strings.HasPrefix(got, `{"followup_message":"`) || !strings.Contains(got, "the maintain-brain skill") {
				t.Errorf("not asked: %q", got)
			}
			if got := stop("completed", 1) + stop("completed", 0); got != "{}{}" {
				t.Errorf("asked again: %q", got)
			}
		})
	}
}
