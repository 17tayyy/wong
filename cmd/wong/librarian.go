package main

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/spf13/cobra"

	"github.com/17tayyy/wong/internal/librarian"
	"github.com/17tayyy/wong/internal/remote"
	"github.com/17tayyy/wong/memory/check"
	"github.com/17tayyy/wong/memory/note"
)

func newLibrarianCmd(brain *string) *cobra.Command {
	var most int
	var list, undo bool
	var accept, discard []string
	cmd := &cobra.Command{
		Use:   "librarian",
		Short: "Go over the new and changed notes with your own Claude: search keys, shelf maps, and proposals you decide",
		Long: "Go over the new and changed notes with your own Claude Code, on this machine.\n\n" +
			"It does by itself what does not change what a note says: it fills the keys the search\n" +
			"reads, keeping those you wrote, and draws the map of subjects in each shelf's MEMORY.md.\n" +
			"What would change it waits for you: notes that repeat each other to merge, notes wong\n" +
			"check finds wrong to fix, and notes nobody wrote, verified or read in 120 days to\n" +
			"archive, once wong has counted the reads for as long. --proposals shows them, --accept\n" +
			"and --discard settle them by their id.\n\n" +
			"It runs claude -p, signed in as you have it, with no tools and no hooks, and sends it\n" +
			"the notes it looks at: at most --max a pass, and none when nothing changed. Notes with\n" +
			"visibility: local, with what looks like a secret or with orders to the agent are left out.\n" +
			"With a server it pulls before the pass and pushes after it, so that the notes the\n" +
			"librarian of another machine went over are not gone over again; the notes both\n" +
			"changed before they could sync are listed for wong resolve.\n\n" +
			"--undo puts back what the last pass changed, and what you accepted since, but the notes\n" +
			"that changed after. Agents: accept or discard a proposal only when the user says so.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			s, err := readSettings()
			if err != nil {
				return err
			}
			rules, err := noteRules()
			if err != nil {
				return err
			}
			out := cmd.OutOrStdout()
			lib := &librarian.Librarian{Brain: *brain, Rules: rules, Max: s.Librarian.Max, Ask: librarian.Claude(s.Librarian.Model),
				Say: func(what string) { fmt.Fprintln(out, what+"…") }}
			if most > 0 {
				lib.Max = most
			}
			switch {
			case undo:
				return undoLibrarian(out, lib)
			case list:
				return printProposals(out, lib)
			case len(accept) > 0:
				return settleProposals(out, "accepted", accept, lib.Accept)
			case len(discard) > 0:
				return settleProposals(out, "discarded", discard, lib.Discard)
			}
			lib.Check = func(ctx context.Context) ([]check.Finding, error) {
				opts, err := checkOptions(ctx, *brain, cmd.ErrOrStderr())
				if err != nil {
					return nil, err
				}
				rep, err := check.Run(ctx, opts)
				return rep.Findings, err
			}
			ctx, stop := signal.NotifyContext(cmd.Context(), os.Interrupt, syscall.SIGTERM)
			defer stop()
			push := pullForLibrarian(ctx, *brain, cmd.ErrOrStderr())
			res, err := lib.Pass(ctx)
			did := res.Looked+len(res.Keys)+len(res.Maps)+len(res.Skipped) > 0
			if err == nil || did {
				printPass(out, res)
			}
			if did {
				push()
			}
			return errors.Join(err, printConflicts(out, *brain))
		},
	}
	cmd.Flags().IntVar(&most, "max", 0, fmt.Sprintf("look at no more than this many notes (default %d, or librarian.max in config.yaml)", librarian.DefaultMax))
	cmd.Flags().BoolVar(&list, "proposals", false, "show the proposals that wait for you")
	cmd.Flags().StringSliceVar(&accept, "accept", nil, "do what a proposal says, by its id (repeatable)")
	cmd.Flags().StringSliceVar(&discard, "discard", nil, "drop a proposal, by its id (repeatable)")
	cmd.Flags().BoolVar(&undo, "undo", false, "put back what the last pass changed, and what you accepted since")
	cmd.MarkFlagsMutuallyExclusive("max", "proposals", "accept", "discard", "undo")
	return cmd
}

// pullForLibrarian brings what the server has, so that the pass neither goes over what another machine's did nor ends in
// a conflict with it, and returns what sends the pass. The librarian works the same with the server away or with none,
// and never joins to the server a folder that has not synced with it, such as a brain to try things on.
func pullForLibrarian(ctx context.Context, brain string, errOut io.Writer) (push func()) {
	if st, err := remote.LoadState(brain); err == nil && len(st.Files) == 0 {
		return func() {}
	}
	client, err := remoteClient(10 * time.Second)
	if err == nil && client != nil {
		_, err = remote.Pull(ctx, client, brain)
	}
	if err != nil {
		fmt.Fprintln(errOut, "wong librarian: going on with the notes as they are here:", err)
	}
	if err != nil || client == nil {
		return func() {}
	}
	return func() {
		res, err := remote.Push(ctx, client, brain)
		for _, r := range res.Refused {
			err = errors.Join(err, fmt.Errorf("%s was not pushed: %s", r.Path, r.Reason))
		}
		if err != nil {
			fmt.Fprintln(errOut, "wong librarian:", err)
		}
	}
}

func many(n int, what string) string {
	if n == 1 {
		return "1 " + what
	}
	return fmt.Sprintf("%d %ss", n, what)
}

func printPass(out io.Writer, res librarian.Result) {
	if res.Looked == 0 && len(res.Keys) == 0 && len(res.Skipped) == 0 {
		fmt.Fprintln(out, "no note is new or changed since the last pass")
	} else {
		fmt.Fprintf(out, "looked at %s, and filled the keys of %d\n", many(res.Looked, "note"), len(res.Keys))
	}
	for _, rel := range res.Keys {
		fmt.Fprintln(out, "  keys ", rel)
	}
	for _, folder := range res.Maps {
		fmt.Fprintln(out, "  map  ", folder+"/MEMORY.md")
	}
	for _, s := range res.Skipped {
		fmt.Fprintf(out, "  left  %s until it changes: %s\n", s.What, s.Why)
	}
	if res.Waiting > 0 {
		fmt.Fprintf(out, "%s, %d of them new: wong librarian --proposals shows them\n", waiting(res.Waiting), len(res.Proposed))
	}
	if res.Left > 0 {
		fmt.Fprintf(out, "%s left for the next pass\n", many(res.Left, "note"))
	}
	if res.MapsLeft > 0 {
		fmt.Fprintf(out, "%s left for the next pass\n", many(res.MapsLeft, "map"))
	}
	if len(res.Keys)+len(res.Maps) > 0 {
		fmt.Fprintln(out, "wong librarian --undo puts it back")
	}
}

func waiting(n int) string {
	if n == 1 {
		return "1 proposal waits for you"
	}
	return fmt.Sprintf("%d proposals wait for you", n)
}

func undoLibrarian(out io.Writer, lib *librarian.Librarian) error {
	res, err := lib.Undo()
	if errors.Is(err, librarian.ErrNothing) {
		fmt.Fprintln(out, err)
		return nil
	}
	for _, rel := range res.Back {
		fmt.Fprintln(out, "put back", rel)
	}
	for _, rel := range res.Left {
		fmt.Fprintf(out, "left %s as it is: it changed since\n", rel)
	}
	return err
}

func settleProposals(out io.Writer, done string, ids []string, settle func(string) (librarian.Proposal, error)) error {
	var errs []error
	for _, id := range ids {
		pr, err := settle(id)
		if err != nil {
			errs = append(errs, err)
			continue
		}
		fmt.Fprintf(out, "%s %s: %s\n", done, pr.ID, proposalTitle(pr))
	}
	return errors.Join(errs...)
}

func proposalTitle(pr librarian.Proposal) string {
	if pr.Kind == librarian.Merge {
		return fmt.Sprintf("merge %s into %s", pr.Other, pr.Note)
	}
	return pr.Kind + " " + pr.Note
}

func printProposals(out io.Writer, lib *librarian.Librarian) error {
	proposals, err := lib.Proposals()
	if err != nil {
		return err
	}
	if len(proposals) == 0 {
		fmt.Fprintln(out, "no proposal waits for you")
		return nil
	}
	for _, pr := range proposals {
		fmt.Fprintf(out, "%s  %s\n        %s\n", pr.ID, proposalTitle(pr), pr.Why)
		if pr.Kind != librarian.Archive {
			now, then, err := lib.Preview(pr)
			if err != nil {
				return err
			}
			for _, line := range headerChanges(now, then) {
				fmt.Fprintln(out, "        "+line)
			}
			for _, line := range librarian.Diff(now.Description+"\n\n"+strings.TrimSpace(now.Body), then.Description+"\n\n"+strings.TrimSpace(then.Body)) {
				fmt.Fprintln(out, "        "+line)
			}
		}
		if pr.Kind == librarian.Merge {
			fmt.Fprintf(out, "        and %s goes to the archive\n", pr.Other)
		}
		fmt.Fprintln(out)
	}
	fmt.Fprintf(out, "%s: wong librarian --accept <id>, or --discard <id>\n", waiting(len(proposals)))
	return nil
}

// headerChanges are the fields of a note's header, but its description, that change, each with what it says and would.
func headerChanges(now, then *note.Note) []string {
	fields := func(n *note.Note) [][2]string {
		verified := ""
		if !n.Verified.IsZero() {
			verified = n.Verified.Format(time.DateOnly)
		}
		list := func(l []string) string { return strings.Join(l, ", ") }
		return [][2]string{{"tags", list(n.Tags)}, {"keys", list(n.Keys)}, {"applies_to", list(n.AppliesTo)}, {"supersedes", list(n.Supersedes)},
			{"pending", n.Pending}, {"sources", list(n.Sources)}, {"verified", verified}}
	}
	var out []string
	after := fields(then)
	for i, f := range fields(now) {
		if f[1] != after[i][1] {
			out = append(out, fmt.Sprintf("%s: %s -> %s", f[0], cmp.Or(f[1], "none"), cmp.Or(after[i][1], "none")))
		}
	}
	return out
}

// librarianNotice is the line a session starts with while proposals of the librarian wait for the user.
func librarianNotice(brain string, rules note.Rules) string {
	proposals, err := (&librarian.Librarian{Brain: brain, Rules: rules}).Proposals()
	if err != nil || len(proposals) == 0 {
		return ""
	}
	verb, them := "wait", "them"
	if len(proposals) == 1 {
		verb, them = "waits", "it"
	}
	return fmt.Sprintf("wong librarian: %s for the notes of the brain %s for the user's decision. Tell the user that `wong librarian --proposals` shows %s; "+
		"accept or discard one only when they say so.\n\n", many(len(proposals), "proposal"), verb, them)
}
