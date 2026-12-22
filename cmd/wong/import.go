package main

import (
	"fmt"
	"path/filepath"
	"strings"
	"text/tabwriter"

	"github.com/spf13/cobra"

	"github.com/17tayyy/wong/internal/importer"
	"github.com/17tayyy/wong/memory/repos"
)

func newImportCmd(home string, brain *string) *cobra.Command {
	var from string
	var maps []string
	var dryRun bool
	cmd := &cobra.Command{
		Use:   "import",
		Short: "Import Claude Code's memory folders into the brain",
		Long: "Import Claude Code's memory folders into the brain.\n\n" +
			"Repos that share a parent directory become one project (~/acme/* -> acme), unless\n" +
			"it is a folder of unrelated repos such as ~/code or ~/projects; a repo directly\n" +
			"under home is its own project, and home itself goes to me/.\n" +
			"Run it again to bring what changed in Claude Code since: notes the brain has not\n" +
			"touched are updated, notes changed in the brain are kept, and notes changed on both\n" +
			"sides are reported. Nothing in ~/.claude is changed.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return runImport(cmd, home, *brain, from, maps, dryRun)
		},
	}
	cmd.Flags().StringVar(&from, "from", filepath.Join(claudeConfigDir(home), "projects"), "Claude Code projects directory")
	cmd.Flags().StringArrayVar(&maps, "map", nil, "send a directory or memory folder to a project: PATH=ID (ID \"me\" for global notes)")
	cmd.Flags().BoolVar(&dryRun, "dry-run", false, "show the plan and check for conflicts without writing")
	return cmd
}

// runImport imports the memory folders under from into brain, printing the plan and what happened.
func runImport(cmd *cobra.Command, home, brain, from string, maps []string, dryRun bool) error {
	sources, unmatched, res, err := importMemory(home, brain, from, maps, dryRun)
	for _, folder := range unmatched {
		fmt.Fprintf(cmd.ErrOrStderr(), "skipped %s: no folder on this machine matches it any more; to bring its notes in, run wong import --map '%s=ID' with a project id, or me\n", folder, folder)
	}
	out := cmd.OutOrStdout()
	w := tabwriter.NewWriter(out, 0, 0, 2, ' ', 0)
	for _, s := range sources {
		path := s.Path
		if path == "" {
			path = s.Folder
		}
		fmt.Fprintf(w, "%s\t-> %s\t%s\n", path, s.Target, notes(len(s.Notes)))
	}
	if err := w.Flush(); err != nil {
		return err
	}
	for _, warning := range res.Warnings {
		fmt.Fprintln(cmd.ErrOrStderr(), "warning:", warning)
	}
	for _, refused := range res.Refused {
		fmt.Fprintln(cmd.ErrOrStderr(), "not imported:", refused)
	}
	if err != nil {
		return err
	}
	verb := "dry run: would import"
	if !dryRun {
		verb = "imported"
	}
	fmt.Fprintf(out, "%s %s into %s: %d updated, %d unchanged, %d changed in the brain and kept\n",
		verb, notes(res.Written), brain, res.Updated, res.Unchanged, res.Kept)
	for _, rel := range res.Conflicts {
		fmt.Fprintf(cmd.ErrOrStderr(), "conflict: %s changed both in the brain and in Claude Code; left as it is\n", rel)
	}
	return nil
}

// importMemory plans where each memory folder goes and brings its notes into the brain, unless dryRun.
func importMemory(home, brain, from string, maps []string, dryRun bool) ([]importer.Source, []string, importer.Result, error) {
	overrides, err := parseMaps(maps)
	if err != nil {
		return nil, nil, importer.Result{}, err
	}
	sources, unmatched, err := importer.Plan(from, home, overrides)
	if err != nil {
		return nil, nil, importer.Result{}, err
	}
	rules, err := noteRules()
	if err != nil {
		return nil, nil, importer.Result{}, err
	}
	res, err := importer.Apply(brain, sources, rules, dryRun)
	if err == nil && !dryRun {
		err = recordRepos(sources)
	}
	return sources, unmatched, res, err
}

func recordRepos(sources []importer.Source) error {
	path, err := repos.DefaultPath()
	if err != nil {
		return err
	}
	reg, err := repos.Load(path)
	if err != nil {
		return err
	}
	for _, s := range sources {
		if id, ok := strings.CutPrefix(s.Target, "projects/"); ok && s.Repo != "" {
			reg.Add(id, s.Repo)
		}
	}
	return reg.Save(path)
}

func notes(n int) string {
	if n == 1 {
		return "1 note"
	}
	return fmt.Sprintf("%d notes", n)
}

func parseMaps(maps []string) (map[string]string, error) {
	out := map[string]string{}
	for _, m := range maps {
		i := strings.LastIndex(m, "=")
		if i <= 0 || i == len(m)-1 {
			return nil, fmt.Errorf("--map %q: want PATH=ID", m)
		}
		key := m[:i]
		if abs, err := filepath.Abs(key); err == nil && !strings.HasPrefix(key, "-") {
			key = abs
		}
		out[key] = m[i+1:]
	}
	return out, nil
}
