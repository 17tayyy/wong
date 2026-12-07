package main

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/spf13/cobra"

	"github.com/17tayyy/wong/memory"
)

func newEvalCmd(brain *string) *cobra.Command {
	return &cobra.Command{
		Use:   "eval [cases]",
		Short: "Measure whether the brain's search finds the notes it should",
		Long: "Measure whether the brain's search finds the notes it should, for a YAML file of cases: each a text,\n" +
			"and if it wants the files it is about, on a shelf, with the names of the notes it should find:\n\n" +
			"  shelf: acme\n" +
			"  cases:\n" +
			"    - text: the payment webhook answers 401\n" +
			"      paths: [app/billing/webhooks.py]\n" +
			"      want: [stripe-retries]\n\n" +
			"It prints, for each case and in total, how many of those came among the first " + strconv.Itoa(memory.EvalTop) + " notes and at\n" +
			"what place the first of them came. It searches as the hook of each message does, on this machine's\n" +
			"brain. Without a file it reads brain-eval.yaml in wong's config folder, so that your cases, which\n" +
			"name your notes, stay out of any repository.",
		Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			path := ""
			if len(args) == 1 {
				path = args[0]
			} else {
				conf, err := os.UserConfigDir()
				if err != nil {
					return err
				}
				path = filepath.Join(conf, "wong", "brain-eval.yaml")
			}
			cases, err := memory.ReadEvalCases(path)
			if err != nil {
				return err
			}
			results, err := memory.Eval(*brain, cases)
			if err != nil {
				return err
			}
			printEval(cmd.OutOrStdout(), results)
			return nil
		},
	}
}

func printEval(out io.Writer, results []memory.EvalResult) {
	fmt.Fprintf(out, "%-4s %-7s %-5s %s\n", "case", "top "+strconv.Itoa(memory.EvalTop), "first", "text")
	for i, r := range results {
		first := "-"
		if r.First > 0 {
			first = strconv.Itoa(r.First)
		}
		wanted := min(len(r.Case.Want), memory.EvalTop)
		fmt.Fprintf(out, "%-4d %-7s %-5s %s\n", i+1, fmt.Sprintf("%d/%d", r.Found, wanted), first,
			shorten(strings.Join(strings.Fields(r.Case.Text+" "+strings.Join(r.Case.Paths, " ")), " "), 90))
		if r.Found < wanted {
			came := "nothing"
			if len(r.Top) > 0 {
				came = strings.Join(r.Top, ", ")
			}
			fmt.Fprintf(out, "     wanted %s; came %s\n", strings.Join(r.Case.Want, ", "), came)
		}
	}
	t := memory.Total(results)
	fmt.Fprintf(out, "\ntotal: %d/%d of the notes wanted among the first %d (%.0f%%), at least one in %d/%d cases, mean 1/first %.2f\n",
		t.Found, t.Wanted, memory.EvalTop, 100*float64(t.Found)/float64(max(t.Wanted, 1)), t.AnyFound, t.Cases, t.MRR)
}
