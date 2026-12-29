package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/17tayyy/wong/internal/github"
	"github.com/17tayyy/wong/internal/linear"
	"github.com/17tayyy/wong/memory/brain"
	"github.com/17tayyy/wong/memory/check"
	"github.com/17tayyy/wong/memory/graph"
	"github.com/17tayyy/wong/memory/hook"
	"github.com/17tayyy/wong/memory/link"
	"github.com/17tayyy/wong/memory/note"
	"github.com/17tayyy/wong/memory/repos"
)

func newNoteCmd(home string, brainDir *string) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "note",
		Short: "Read, write, verify and move notes in the brain",
		Long: "Read, write, verify and move notes in the brain.\n\n" +
			"A note is given by its path in the brain, its name or its file name without .md.",
	}
	cmd.AddCommand(newNoteShowCmd(home, brainDir), newNoteSearchCmd(brainDir), newNoteWriteCmd(brainDir), newNoteVerifyCmd(brainDir),
		newNoteMoveCmd(brainDir), newNoteArchiveCmd(brainDir, false), newNoteArchiveCmd(brainDir, true), newNoteRemoveCmd(brainDir))
	return cmd
}

func newNoteShowCmd(home string, brainDir *string) *cobra.Command {
	return &cobra.Command{
		Use:   "show <note>",
		Short: "Print a note and what wong check finds in it",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			rel, err := brain.Resolve(*brainDir, args[0])
			if err != nil {
				return err
			}
			data, err := os.ReadFile(filepath.Join(*brainDir, rel))
			if err != nil {
				return err
			}
			out := cmd.OutOrStdout()
			fmt.Fprintf(out, "%s\n\n%s", link.MemoryDir(*brainDir, home, rel), data)
			if brain.IsArchived(rel) {
				fmt.Fprintln(out, "\narchived: wong check leaves it alone; wong note unarchive brings it back")
				return nil
			}
			rep, err := checkNote(cmd, *brainDir, rel)
			if err != nil {
				return err
			}
			if len(rep.Findings) > 0 {
				fmt.Fprintln(out, "\nfindings:")
				printFindings(out, rep.Findings)
			}
			if g, err := graph.Load(*brainDir); err == nil {
				if n, err := note.Parse(data); err == nil {
					printRelated(out, g, filepath.ToSlash(rel), n)
				}
			}
			return nil
		},
	}
}

func newNoteSearchCmd(brainDir *string) *cobra.Command {
	var project string
	var limit int
	var archive bool
	cmd := &cobra.Command{
		Use:   "search <words>...",
		Short: "Find the notes that hold every word, in their name, description, tags or text",
		Long: "Find the notes that hold every word, in their name, description, tags or text, with or\n" +
			"without accents. Notes that hold the words in their name, description or tags come\n" +
			"first. --project searches one project and me. --archive searches the archived notes,\n" +
			"which a plain search leaves out.",
		Args: cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			g, err := graph.Load(*brainDir)
			if err != nil {
				return err
			}
			search, what := g.Search, "note"
			if archive {
				search, what = g.SearchArchive, "archived note"
			}
			hits := search(strings.Join(args, " "), project)
			out := cmd.OutOrStdout()
			if len(hits) == 0 {
				fmt.Fprintf(out, "no %s holds all of: %s\n", what, strings.Join(args, ", "))
				return nil
			}
			fmt.Fprintf(out, "%d %ss match", len(hits), what)
			if limit > 0 && len(hits) > limit {
				fmt.Fprintf(out, ", the first %d", limit)
				hits = hits[:limit]
			}
			fmt.Fprintln(out, ":")
			for _, h := range hits {
				fmt.Fprintf(out, "  %s — %s\n", h.Path, shorten(h.Description, 100))
				if h.Line != "" {
					fmt.Fprintf(out, "      > %s\n", shorten(h.Line, 120))
				}
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&project, "project", "", "search only this project's notes and me")
	cmd.Flags().IntVar(&limit, "limit", 20, "show at most this many notes (0 for all)")
	cmd.Flags().BoolVar(&archive, "archive", false, "search the archived notes instead")
	return cmd
}

// fitToMove refuses to move or archive a note that would be refused if it were written now.
func fitToMove(brainDir, rel string) error {
	rules, err := noteRules()
	if err != nil {
		return err
	}
	data, err := os.ReadFile(filepath.Join(brainDir, rel))
	if err != nil {
		return err
	}
	if why := rules.Refuse(data); why != "" {
		return fmt.Errorf("%s stays where it is: %s; if you are an agent, tell the user so, with this reason", rel, why)
	}
	return nil
}

// newNoteArchiveCmd puts a note in its shelf's archive, or with back, takes it out.
func newNoteArchiveCmd(brainDir *string, back bool) *cobra.Command {
	use, short, move, done := "archive <note>", "Keep a note that is no longer needed out of the way: out of MEMORY.md, check, the hooks and search", brain.Archive, "archived"
	if back {
		use, short, move, done = "unarchive <note>", "Bring an archived note back to its shelf and its MEMORY.md", brain.Unarchive, "brought back"
	}
	return &cobra.Command{
		Use:   use,
		Short: short,
		Long: short + ".\n\n" +
			"An archived note lives in archive/ inside its shelf, is listed in that folder's\n" +
			"MEMORY.md, keeps its history and syncs as any other, and links to it still work.\n" +
			"Agents see it only when asked: wong note search --archive, or reading the archive.\n" +
			"wong check only looks in it for characters nobody sees and orders to the agent.",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			rel, err := brain.Resolve(*brainDir, args[0])
			if err != nil {
				return err
			}
			if err := fitToMove(*brainDir, rel); err != nil {
				return err
			}
			dest, err := move(*brainDir, rel)
			if err != nil {
				return err
			}
			fmt.Fprintf(cmd.OutOrStdout(), "%s %s -> %s\n", done, rel, dest)
			return nil
		},
	}
}

func newNoteWriteCmd(brainDir *string) *cobra.Command {
	var to, name, description, kind, pending string
	var sources, tags, appliesTo, supersedes []string
	var distinct bool
	cmd := &cobra.Command{
		Use:   "write --to <project|me> --name <name> --description <text> --kind <kind> < body.md",
		Short: "Create a note from its body on stdin and add it to MEMORY.md",
		Long: "Create a note from its body on stdin and add it to the folder's MEMORY.md.\n\n" +
			"--to is a project id or me for global notes. --kind is preference, project,\n" +
			"person, client, decision, reference or pitfall (what was tried and failed, or what\n" +
			"is fragile, in the files it cites). --source, repeatable, is linear:<ID>,\n" +
			"file:<repo>/<path>, commit:<repo>@<sha>, note:<name> or a URL. --pending release or\n" +
			"main marks work left for the next v* tag or push to the main branch. --applies-to,\n" +
			"repeatable, is a glob from a repo's root (app/billing/**, *.sql) of the files the note\n" +
			"holds for: wong shows it before an agent reads or changes one of them. --supersedes,\n" +
			"repeatable, names a note this one replaces, as a newer decision does an older one: the\n" +
			"old note stays for its history, and wong shows it as superseded.\n\n" +
			"It refuses a --tag that is a spelling of a tag in use (wong tags lists them), a [[link]]\n" +
			"that reaches no note, and a note on the same shelf that covers the same subject: update\n" +
			"that one instead, or pass --distinct when the subject is really different. Afterwards it\n" +
			"lists the related notes the new one does not link yet.\n\n" +
			"It also refuses a note with characters nobody sees, or with text that orders the agent to\n" +
			"skip its instructions, hide something from the user or send secrets out; config.yaml sets\n" +
			"the second check.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			k, err := note.ParseKind(kind)
			if err != nil {
				return err
			}
			folder, scope, err := brain.Folder(to)
			if err != nil {
				return err
			}
			if err := validSources(sources); err != nil {
				return err
			}
			if err := note.CheckPending(pending); err != nil {
				return err
			}
			for _, g := range appliesTo {
				if err := note.CheckGlob(g); err != nil {
					return err
				}
			}
			body, err := io.ReadAll(cmd.InOrStdin())
			if err != nil {
				return err
			}
			if strings.TrimSpace(string(body)) == "" {
				return errors.New("write the note's body on stdin")
			}
			n := note.New(name, description, k, scope, "\n"+strings.TrimSpace(string(body))+"\n")
			n.Sources, n.Pending, n.AppliesTo, n.Supersedes = sources, pending, appliesTo, supersedes
			rules, err := noteRules()
			if err != nil {
				return err
			}
			if why := rules.RefuseNote(n); why != "" {
				return fmt.Errorf("the note was not written: %s; if you are an agent, tell the user so, with this reason", why)
			}
			g, err := graph.Load(*brainDir)
			if err != nil {
				return err
			}
			if n.Tags, err = g.CheckTags(tags); err != nil {
				return fmt.Errorf("%w; tags in use: %s", err, tagList(g))
			}
			if missing := append(g.Missing(n.Description+"\n"+n.Body, ""), g.UnknownSupersedes(n)...); len(missing) > 0 {
				return fmt.Errorf("%s: link only to notes that exist, by their name or file name", strings.Join(missing, "; "))
			}
			if stem, err := brain.Stem(name); err == nil && !distinct {
				var same []string
				for _, o := range g.Similar(graph.Note{Path: filepath.ToSlash(filepath.Join(folder, stem+".md")), Note: n}) {
					same = append(same, fmt.Sprintf("%s (%s)", o.Path, o.Description))
				}
				if len(same) > 0 {
					return fmt.Errorf("this looks like the same subject as %s: update that note instead, or pass --distinct if it is a different one", strings.Join(same, ", "))
				}
			}
			data, err := n.Marshal()
			if err != nil {
				return err
			}
			if _, err := note.Parse(data); err != nil {
				return err
			}
			rel, err := brain.Write(*brainDir, folder, n)
			if err != nil {
				return err
			}
			for _, session := range []string{"CLAUDE_CODE_SESSION_ID", "CODEX_THREAD_ID"} {
				hook.SessionSaved(*brainDir, os.Getenv(session))
			}
			fmt.Fprintln(cmd.OutOrStdout(), "wrote", rel)
			printRelated(cmd.OutOrStdout(), g, filepath.ToSlash(rel), n)
			rep, err := checkNote(cmd, *brainDir, rel)
			if err != nil {
				return err
			}
			printFindings(cmd.ErrOrStderr(), rep.Findings)
			return nil
		},
	}
	cmd.Flags().StringVar(&to, "to", "", "project id, or me for a global note")
	cmd.Flags().StringVar(&name, "name", "", "the note's name")
	cmd.Flags().StringVar(&description, "description", "", "one line: what the note says")
	cmd.Flags().StringVar(&kind, "kind", "", note.KindNames)
	cmd.Flags().StringArrayVar(&sources, "source", nil, "where a claim comes from (repeatable)")
	cmd.Flags().StringArrayVar(&tags, "tag", nil, "a tag for the note, reusing those in use (repeatable)")
	cmd.Flags().StringArrayVar(&appliesTo, "applies-to", nil, "a glob of the files the note holds for, from a repo's root (repeatable)")
	cmd.Flags().StringArrayVar(&supersedes, "supersedes", nil, "the name of a note this one replaces (repeatable)")
	cmd.Flags().StringVar(&pending, "pending", "", "release or main: the note leaves work for the next v* tag or push to the main branch")
	cmd.Flags().BoolVar(&distinct, "distinct", false, "write it although a note on the same shelf looks like the same subject")
	for _, f := range []string{"to", "name", "description", "kind"} {
		_ = cmd.MarkFlagRequired(f)
	}
	return cmd
}

func newNoteVerifyCmd(brainDir *string) *cobra.Command {
	var sources []string
	cmd := &cobra.Command{
		Use:   "verify <note> [--source <source>]...",
		Short: "Add sources and mark a note verified today, if wong check finds nothing in it",
		Long: "Add sources and mark a note verified today, if wong check finds nothing in it.\n\n" +
			"When something is left, the note is put back as it was and the findings are\n" +
			"listed: fix them and run it again.",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			rel, err := brain.Resolve(*brainDir, args[0])
			if err != nil {
				return err
			}
			if err := validSources(sources); err != nil {
				return err
			}
			path := filepath.Join(*brainDir, rel)
			info, err := os.Stat(path)
			if err != nil {
				return err
			}
			original, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			n, err := note.Parse(original)
			if err != nil {
				return fmt.Errorf("%s: %w", rel, err)
			}
			for _, s := range sources {
				if !slices.Contains(n.Sources, s) {
					n.Sources = append(n.Sources, s)
				}
			}
			if slices.ContainsFunc(n.Sources, func(s string) bool { return strings.HasPrefix(s, "linear:") }) && linearClient(cmd.Context(), *brainDir, cmd.ErrOrStderr()) == nil {
				return errors.New("the note cites Linear issues and this machine cannot read Linear: connect Linear from the dashboard's Webhooks page, when the server has a Linear application, or set LINEAR_API_KEY to a personal API key")
			}
			n.Verified, _ = time.Parse(time.DateOnly, time.Now().Format(time.DateOnly))
			data, err := n.Marshal()
			if err != nil {
				return err
			}
			if err := os.WriteFile(path, data, 0o644); err != nil {
				return err
			}
			rep, err := checkNote(cmd, *brainDir, rel)
			if err == nil && len(rep.Findings) > 0 {
				printFindings(cmd.ErrOrStderr(), rep.Findings)
				err = fmt.Errorf("%s still has %d findings; it was left as it was", rel, len(rep.Findings))
			}
			if err != nil {
				restore := os.WriteFile(path, original, 0o644)
				if restore == nil {
					restore = os.Chtimes(path, info.ModTime(), info.ModTime())
				}
				return errors.Join(err, restore)
			}
			fmt.Fprintf(cmd.OutOrStdout(), "verified %s on %s\n", rel, n.Verified.Format(time.DateOnly))
			return nil
		},
	}
	cmd.Flags().StringArrayVar(&sources, "source", nil, "a source to add (repeatable)")
	return cmd
}

func newNoteMoveCmd(brainDir *string) *cobra.Command {
	var to string
	cmd := &cobra.Command{
		Use:   "move <note> --to <project|me>",
		Short: "Move a note to another project or to me, updating its scope and both MEMORY.md",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			rel, err := brain.Resolve(*brainDir, args[0])
			if err != nil {
				return err
			}
			if err := fitToMove(*brainDir, rel); err != nil {
				return err
			}
			dest, err := brain.Move(*brainDir, rel, to)
			if err != nil {
				return err
			}
			fmt.Fprintf(cmd.OutOrStdout(), "moved %s -> %s\n", rel, dest)
			return nil
		},
	}
	cmd.Flags().StringVar(&to, "to", "", "project id, or me for a global note")
	_ = cmd.MarkFlagRequired("to")
	return cmd
}

func newNoteRemoveCmd(brainDir *string) *cobra.Command {
	return &cobra.Command{
		Use:   "remove <note>",
		Short: "Delete a note and its line in MEMORY.md (the server's history keeps it, and the brain's git if it is a repo)",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			rel, err := brain.Resolve(*brainDir, args[0])
			if err != nil {
				return err
			}
			linkers, err := brain.Remove(*brainDir, rel)
			if err != nil {
				return err
			}
			fmt.Fprintln(cmd.OutOrStdout(), "removed", rel)
			for _, l := range linkers {
				fmt.Fprintf(cmd.ErrOrStderr(), "%s links to it: fix or drop the link\n", l)
			}
			return nil
		},
	}
}

func checkNote(cmd *cobra.Command, brainDir, rel string) (check.Report, error) {
	opts, err := checkOptions(cmd.Context(), brainDir, cmd.ErrOrStderr())
	if err != nil {
		return check.Report{}, err
	}
	opts.Note = rel
	return check.Run(cmd.Context(), opts)
}

func checkOptions(ctx context.Context, brainDir string, warn io.Writer) (check.Options, error) {
	path, err := repos.DefaultPath()
	if err != nil {
		return check.Options{}, err
	}
	reg, err := repos.Load(path)
	if err != nil {
		return check.Options{}, err
	}
	rules, err := noteRules()
	if err != nil {
		return check.Options{}, err
	}
	opts := check.Options{Brain: brainDir, Repos: reg, GitHub: github.New(), Rules: rules}
	if c := linearClient(ctx, brainDir, warn); c != nil {
		opts.Tracker = c
	}
	return opts, nil
}

// linearClient is how this machine reads Linear: with the personal key in LINEAR_API_KEY, or with the token the brain
// keeps once Linear was connected from the dashboard, renewed when it is about to expire; nil with neither.
func linearClient(ctx context.Context, brainDir string, warn io.Writer) *linear.Client {
	if key := os.Getenv("LINEAR_API_KEY"); key != "" {
		return linear.New(key)
	}
	c, _, err := linear.OAuth{}.FromBrain(ctx, brainDir)
	if err != nil {
		fmt.Fprintln(warn, "wong:", err)
	}
	return c
}

func validSources(sources []string) error {
	for _, s := range sources {
		if !check.ValidSource(s) {
			return fmt.Errorf("source %q not understood: use linear:<ID>, file:<repo>/<path>, commit:<repo>@<sha>, note:<name> or a URL", s)
		}
	}
	return nil
}

// printRelated lists the notes that share sources or tags with a note it does not link yet.
func printRelated(out io.Writer, g *graph.Graph, rel string, n *note.Note) {
	if related := g.Related(graph.Note{Path: rel, Note: n}, 5); len(related) > 0 {
		fmt.Fprintln(out, "\nrelated, not linked yet (link the ones that help with [[name]]):")
		for _, r := range related {
			fmt.Fprintln(out, "  "+r)
		}
	}
}

func tagList(g *graph.Graph) string {
	if tags := g.TagList(30); len(tags) > 0 {
		return strings.Join(tags, ", ")
	}
	return "none yet"
}

func printFindings(out io.Writer, findings []check.Finding) {
	for _, f := range findings {
		fmt.Fprintf(out, "  %s  %s  %s\n", f.Severity, f.Ref, f.Message)
	}
}
