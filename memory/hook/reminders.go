package hook

import (
	"context"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/17tayyy/wong/memory/check"
	"github.com/17tayyy/wong/memory/product"
	"github.com/17tayyy/wong/memory/reminder"
)

// remindersWait is how long the start of a session waits to hear whether the issues the reminders wait for closed.
const remindersWait = 5 * time.Second

// reminders says how the session leaves a reminder, and adds the project's that are due: the agent's, and the user's when
// no other place shows them. Of one that would be refused today, it says why instead of its text. The commands carry the session's id, since not every agent says it to what it runs.
func reminders(ctx context.Context, b *strings.Builder, in Input, env Env, project string) {
	session := ""
	if sessionRE.MatchString(in.SessionID) {
		session = " --session " + in.SessionID
	}
	fmt.Fprintf(b, "\nWhat you leave undone in this project that is no knowledge for a note goes in a reminder, which shows when a session "+
		"starts here: `%s reminder add \"<what is left>\"%s`, with `--when` a date, issue:<ref>, release:<repo> or main:<repo> when it has "+
		"to wait, and `--for user` when it is the user's to do.\n", product.Name, session)
	ctx, stop := context.WithTimeout(ctx, remindersWait)
	defer stop()
	left, err := check.Reminders(ctx, check.Options{Brain: env.Brain, Repos: env.Repos, Tracker: env.Tracker, GitHub: env.GitHub, Project: project})
	if err != nil {
		lead := product.Name + ": the reminders: "
		fmt.Fprintln(os.Stderr, lead+strings.ReplaceAll(err.Error(), "\n", "\n"+lead))
	}
	now := time.Now()
	due := map[string][]string{}
	var unfit []check.Finding
	for _, r := range left {
		if r.State(now) != reminder.Due {
			continue
		}
		if why := r.Unfit(env.Rules); why != "" {
			unfit = append(unfit, check.Finding{Note: r.Path(), Message: why})
			continue
		}
		line := "- " + r.ID + ": " + r.Text
		if why := r.Note(now); why != "" {
			line += " (" + why + ")"
		}
		due[r.For] = append(due[r.For], line)
	}
	warnUnfit(b, unfit)
	done := fmt.Sprintf("`%s reminder done <id>%s`", product.Name, session)
	if lines := due[reminder.ForUser]; len(lines) > 0 && product.SessionShowsUserReminders {
		fmt.Fprintf(b, "\n%s: reminders for the user in this project are due. Tell the user about them before you start on their request, and once they "+
			"say one is done, mark it with %s:\n%s\n", product.Name, done, strings.Join(lines, "\n"))
	}
	if lines := due[reminder.ForAgent]; len(lines) > 0 {
		fmt.Fprintf(b, "\n%s: reminders that earlier work on this project left for you are due. When you have finished what the user asked, do each one and "+
			"mark it with %s; ask the user about any you are unsure of:\n%s\n", product.Name, done, strings.Join(lines, "\n"))
	}
}
