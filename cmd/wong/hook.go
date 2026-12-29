package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"slices"
	"time"

	"github.com/spf13/cobra"

	"github.com/17tayyy/wong/internal/github"
	"github.com/17tayyy/wong/internal/librarian"
	"github.com/17tayyy/wong/internal/local"
	"github.com/17tayyy/wong/internal/remote"
	"github.com/17tayyy/wong/memory/hook"
	"github.com/17tayyy/wong/memory/repos"
)

func newHookCmd(home string, brain *string) *cobra.Command {
	var agent string
	var detached bool
	kinds := []string{"session-start", "session-end", "pre-tool-use", "post-tool-use", "user-prompt-submit", "stop"}
	cmd := &cobra.Command{
		Use:       "hook session-start|session-end|pre-tool-use|post-tool-use|user-prompt-submit|stop",
		Short:     "Answer the hooks of Claude Code, Codex, Cursor and OpenCode (wong setup installs them)",
		Args:      cobra.ExactArgs(1),
		ValidArgs: kinds,
		RunE: func(cmd *cobra.Command, args []string) error {
			if !slices.Contains(kinds, args[0]) {
				return fmt.Errorf("unknown hook %q", args[0])
			}
			if !slices.Contains([]hook.Agent{hook.Claude, hook.Codex, hook.Cursor, hook.OpenCode}, hook.Agent(agent)) {
				return fmt.Errorf("unknown agent %q: claude, codex, cursor or opencode", agent)
			}
			if os.Getenv(librarian.Running) != "" {
				return nil
			}
			raw, err := io.ReadAll(cmd.InOrStdin())
			if err != nil {
				fmt.Fprintln(cmd.ErrOrStderr(), "wong hook: reading the hook input:", err)
				return nil
			}
			if args[0] == "session-end" && hook.Agent(agent) != hook.Claude && !detached {
				if err := detach(raw, "hook", "session-end", "--agent", agent, "--detached", "--brain", *brain); err != nil {
					fmt.Fprintln(cmd.ErrOrStderr(), "wong hook:", err)
				}
				return nil
			}
			in, err := hook.ReadInput(raw)
			if err != nil {
				fmt.Fprintln(cmd.ErrOrStderr(), "wong hook:", err)
				return nil
			}
			if in.CursorVersion != "" && hook.Agent(agent) == hook.Claude {
				fmt.Fprint(cmd.OutOrStdout(), "{}")
				return nil
			}
			env := hook.Env{Agent: hook.Agent(agent), Brain: *brain, Home: home}
			path, err := repos.DefaultPath()
			if err == nil {
				env.Repos, err = repos.Load(path)
			}
			if err != nil {
				fmt.Fprintln(cmd.ErrOrStderr(), "wong hook:", err)
				return nil
			}
			if env.Rules, err = noteRules(); err != nil {
				fmt.Fprintln(cmd.ErrOrStderr(), "wong hook:", err)
			}
			switch args[0] {
			case "pre-tool-use":
				fmt.Fprint(cmd.OutOrStdout(), hook.FileNotes(in, env))
				return nil
			case "post-tool-use":
				if saveAsk() != (hook.SaveAsk{}) {
					hook.SessionEdited(in, env)
				}
				fmt.Fprint(cmd.OutOrStdout(), hook.NoteWritten(in, env))
				return nil
			case "user-prompt-submit":
				fmt.Fprint(cmd.OutOrStdout(), promptContext(env.Agent, hook.PromptNotes(in, env, promptPick)))
				return nil
			case "stop":
				fmt.Fprint(cmd.OutOrStdout(), hook.AskToSave(in, env, saveAsk()))
				return nil
			}
			if c := linearClient(cmd.Context(), *brain, cmd.ErrOrStderr()); c != nil {
				env.Tracker = c
			}
			env.GitHub = github.New()
			client, err := remoteClient(5 * time.Second)
			if err != nil {
				fmt.Fprintln(cmd.ErrOrStderr(), "wong hook:", err)
			}
			env.Server = remote.NewHookServer(client, *brain, home, local.Reads{Brain: *brain})
			if client == nil && err == nil {
				env.Reads = local.Reads{Brain: *brain}
			}
			if args[0] == "session-start" {
				env.Repo = func(context.Context, hook.Input) string { return librarianNotice(*brain, env.Rules) }
				fmt.Fprint(cmd.OutOrStdout(), hook.SessionStart(cmd.Context(), in, env))
				if saveAsk() != (hook.SaveAsk{}) {
					hook.SessionBegan(in, env)
				}
				if s, err := readSettings(); err == nil && s.Librarian.Daily && env.Agent == hook.Claude && librarian.Due(*brain, time.Now()) {
					if err := detach(nil, "librarian", "--brain", *brain); err != nil {
						fmt.Fprintln(cmd.ErrOrStderr(), "wong hook:", err)
					}
				}
				return nil
			}
			began := time.Now()
			endErr := hook.SessionEnd(cmd.Context(), in, env)
			if err == nil {
				endErr = errors.Join(endErr, countReads(cmd.Context(), client, *brain, began))
			}
			if endErr != nil {
				fmt.Fprintln(cmd.ErrOrStderr(), "wong hook:", endErr)
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&agent, "agent", string(hook.Claude), "the agent that runs the hook: claude, codex, cursor or opencode")
	cmd.Flags().BoolVar(&detached, "detached", false, "")
	cmd.Flags().MarkHidden("detached")
	return cmd
}

// countReads tells the librarian where the reads of a session that just ended are counted: by the server, or on this
// machine when there is none or the brain is sealed.
func countReads(ctx context.Context, client *remote.Client, brain string, began time.Time) error {
	where := ""
	if client != nil {
		if client.Unlock(ctx) != nil {
			return nil
		}
		if client.Key == nil {
			where = client.URL
		}
	}
	return librarian.CountReads(brain, where, began)
}

// promptPick is how many notes each message of the user brings at most, from what score and how close to the best one.
var promptPick = hook.Pick{Max: 5, MinScore: 6, BestShare: 0.8}

// promptContext is the answer to the hook of each message that adds notes to the session's context: nothing when there
// are none, for Cursor, which needs JSON, an empty object, and for OpenCode's plugin the bare text.
func promptContext(agent hook.Agent, notes string) string {
	var out []byte
	switch {
	case agent == hook.Cursor && notes == "":
		return "{}"
	case agent == hook.Cursor:
		out, _ = json.Marshal(map[string]string{"additional_context": notes})
	case agent == hook.OpenCode:
		return notes
	case notes == "":
		return ""
	default:
		out, _ = json.Marshal(map[string]any{"hookSpecificOutput": map[string]string{"hookEventName": "UserPromptSubmit", "additionalContext": notes}})
	}
	return string(out)
}

// detach runs wong again with args and input on its stdin, in a session of its own, and returns without waiting for it.
func detach(input []byte, args ...string) error {
	self, err := os.Executable()
	if err != nil {
		return err
	}
	r, w, err := os.Pipe()
	if err != nil {
		return err
	}
	child := exec.Command(self, args...)
	child.Stdin = r
	child.SysProcAttr = detachedAttr()
	err = child.Start()
	r.Close()
	if err != nil {
		w.Close()
		return err
	}
	_, err = w.Write(input)
	return errors.Join(err, w.Close(), child.Process.Release())
}
