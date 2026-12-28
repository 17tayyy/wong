package main

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/spf13/cobra"

	"github.com/17tayyy/wong/memory/check"
	"github.com/17tayyy/wong/memory/reminder"
	"github.com/17tayyy/wong/memory/repos"
)

// issueWait is how long leaving a reminder waits to hear whether the issue it waits for can be read.
const issueWait = 5 * time.Second

func newReminderCmd(brain *string) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "reminder",
		Short: "Keep what is left to do in a project, and bring it back when its time comes",
		Long: "Keep what is left to do in a project and is no knowledge for a note: a reminder comes due\n" +
			"on a date or when something happens, and then shows when a session starts in its project,\n" +
			"until someone marks it done.",
	}
	cmd.AddCommand(newReminderAddCmd(brain), newReminderLsCmd(brain), newReminderDoneCmd(brain))
	return cmd
}

func newReminderAddCmd(brain *string) *cobra.Command {
	var project, who, when, session string
	cmd := &cobra.Command{
		Use:   "add <text>",
		Short: "Leave a reminder in a project",
		Long: "Leave a reminder in a project. Without --when, it is due from the next session on.\n\n" +
			"--when takes what makes it due:\n" +
			"  2026-12-17                that day, at 9:00 where this machine is\n" +
			"  issue:ENG-15              the Linear issue closes, completed or canceled\n" +
			"  issue:acme/acme-api#15    the GitHub issue closes\n" +
			"  release:acme-api          the repo gets its next v* tag\n" +
			"  main:acme-api             the repo's main branch gets new commits\n\n" +
			"A repo is named by its folder, or by its owner/name on GitHub.\n\n" +
			"Like wong note write, it refuses text with characters nobody sees or orders to the agent.",
		Example: `  wong reminder add "Delete the note on the old webhook" --when issue:ENG-15
  wong reminder add "See how the trial went" --when 2026-12-17 --for user`,
		Args: cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			reg, err := registry()
			if err != nil {
				return err
			}
			if project = strings.TrimSpace(project); project == "" {
				if project = projectHere(reg); project == "" {
					return errors.New("this folder is in no project of the brain: say which with --project")
				}
			} else if known := projectIDs(*brain, reg); !slices.Contains(known, project) {
				return fmt.Errorf("there is no project %q in the brain; the projects are: %s", project, strings.Join(known, ", "))
			}
			by, err := signer(session)
			if err != nil {
				return err
			}
			r, err := reminder.New(strings.Join(args, " "), project, who, when, by, time.Now())
			if err != nil {
				return err
			}
			rules, err := noteRules()
			if err != nil {
				return err
			}
			if why := r.Unfit(rules); why != "" {
				return fmt.Errorf("the reminder was not left: %s; if you are an agent, tell the user so, with this reason", why)
			}
			r = r.In(time.Local)
			if r.Seen, err = check.Seen(cmd.Context(), reg, r.When); err != nil {
				fmt.Fprintf(cmd.ErrOrStderr(), "wong: %v; the reminder goes by the last fetch here\n", err)
			} else if len(r.Seen) == 0 && (r.Waits(reminder.Release) || r.Waits(reminder.Main)) {
				fmt.Fprintf(cmd.ErrOrStderr(), "wong: no repo linked on this machine is %s: without webhooks, what counts is what comes after a machine that has it first looks at it\n", r.Trigger().Ref)
			}
			if r.Waits(reminder.Issue) {
				opts, err := checkOptions(cmd.Context(), *brain, cmd.ErrOrStderr())
				if err != nil {
					return err
				}
				ctx, stop := context.WithTimeout(cmd.Context(), issueWait)
				defer stop()
				if err := check.CanRead(ctx, opts, r.When); err != nil {
					fmt.Fprintf(cmd.ErrOrStderr(), "wong: %s could not be read here: %v; without webhooks, the reminder does not come due until a machine can read it\n", r.Trigger().Ref, err)
				}
			}
			if err := reminder.Save(*brain, r); err != nil {
				return err
			}
			note := r.Note(time.Now())
			if note == "" {
				note = "due from the next session on"
			}
			fmt.Fprintf(cmd.OutOrStdout(), "%s: a reminder for the %s in %s, %s\n", r.ID, r.For, r.Project, note)
			return nil
		},
	}
	cmd.Flags().StringVar(&project, "project", "", "the project it is of (default: the one of this folder's repo)")
	cmd.Flags().StringVar(&who, "for", reminder.ForAgent, "who it is for: agent or user")
	cmd.Flags().StringVar(&when, "when", "", "what makes it due: a date, issue:<ref>, release:<repo> or main:<repo>")
	sessionFlag(cmd, &session, "leaves it")
	return cmd
}

func newReminderLsCmd(brain *string) *cobra.Command {
	var project string
	cmd := &cobra.Command{
		Use:   "ls",
		Short: "List the reminders left to do, the ones of this folder's project or every one",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			opts, err := checkOptions(cmd.Context(), *brain, cmd.ErrOrStderr())
			if err != nil {
				return err
			}
			if opts.Project = project; project == "" {
				opts.Project = projectHere(opts.Repos)
			}
			left, err := check.Reminders(cmd.Context(), opts)
			if err != nil {
				fmt.Fprintln(cmd.ErrOrStderr(), "wong:", strings.ReplaceAll(err.Error(), "\n", "\nwong: "))
			}
			if len(left) == 0 {
				fmt.Fprintln(cmd.OutOrStdout(), "no reminders left to do")
				return nil
			}
			now := time.Now()
			w := tabwriter.NewWriter(cmd.OutOrStdout(), 0, 0, 2, ' ', 0)
			for _, r := range left {
				text := r.Text
				if note := r.Note(now); note != "" {
					text += " (" + note + ")"
				}
				fmt.Fprintf(w, "%s\t%s\t%s\tfor the %s\t%s\n", r.ID, r.State(now), r.Project, r.For, text)
			}
			return w.Flush()
		},
	}
	cmd.Flags().StringVar(&project, "project", "", "list only this project's reminders")
	return cmd
}

func newReminderDoneCmd(brain *string) *cobra.Command {
	var session string
	cmd := &cobra.Command{
		Use:   "done <id>...",
		Short: "Mark reminders done: they leave the lists, and the brain keeps who did them and when",
		Args:  cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			by, err := signer(session)
			if err != nil {
				return err
			}
			var errs error
			for _, id := range args {
				r, err := reminder.Finish(*brain, id, by, time.Now())
				if err != nil {
					errs = errors.Join(errs, err)
					continue
				}
				fmt.Fprintf(cmd.OutOrStdout(), "done %s: %s\n", r.ID, r.Text)
			}
			return errs
		},
	}
	sessionFlag(cmd, &session, "did it")
	return cmd
}

func sessionFlag(cmd *cobra.Command, session *string, what string) {
	cmd.Flags().StringVar(session, "session", os.Getenv("CLAUDE_CODE_SESSION_ID"),
		"the agent's session that "+what+", instead of the user (default: Claude Code's, when it runs this)")
}

// signer signs what a session did with its id, and what no session did as the user's.
func signer(session string) (string, error) {
	if session == "" {
		return reminder.ByUser, nil
	}
	if err := reminder.ValidSession(session); err != nil {
		return "", err
	}
	return reminder.BySession(session), nil
}

func registry() (repos.Registry, error) {
	path, err := repos.DefaultPath()
	if err != nil {
		return nil, err
	}
	return repos.Load(path)
}

// projectIDs are the projects the brain has notes or repos of, and those this machine's repos are linked to.
func projectIDs(brain string, reg repos.Registry) []string {
	ids := slices.Collect(maps.Keys(reg))
	folders, _ := filepath.Glob(filepath.Join(brain, "projects", "*"))
	for _, f := range folders {
		if info, err := os.Stat(f); err == nil && info.IsDir() {
			ids = append(ids, filepath.Base(f))
		}
	}
	if data, err := os.ReadFile(filepath.Join(brain, repos.RemotesFile)); err == nil {
		remotes, _ := repos.ParseRemotes(data)
		for _, r := range remotes {
			ids = append(ids, r.Project)
		}
	}
	slices.Sort(ids)
	return slices.Compact(ids)
}

// projectHere is the project of the repo the command runs in, or "" when it is in none.
func projectHere(reg repos.Registry) string {
	top, err := gitOut("", "rev-parse", "--show-toplevel")
	if err != nil {
		return ""
	}
	return reg.ProjectOf(repos.InMain(top))
}
