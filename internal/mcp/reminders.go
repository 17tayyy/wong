package mcp

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/17tayyy/wong/memory/reminder"
)

// projectArg is the project a tool is called on, by its id or by the repo it works in; "" when it names neither.
func (s *Server) projectArg(project, repo string) (string, error) {
	project = strings.TrimSpace(project)
	if project == "" && repo == "" {
		return "", nil
	}
	b, err := s.store.Brain()
	if err != nil {
		return "", err
	}
	if project == "" {
		p, ok := projectOf(b, repo)
		if !ok {
			return "", argErr("no project is linked to the repo %s; pass a project id", repo)
		}
		return p, nil
	}
	if known := projects(b); !slices.Contains(slices.Collect(maps.Keys(known)), project) {
		return "", argErr("there is no project %q in the brain; the projects are: %s", project, strings.Join(slices.Sorted(maps.Keys(known)), ", "))
	}
	return project, nil
}

// signature signs what an agent does over MCP with its session's id, or with the machine its token is of.
func signature(session, machine string) (string, error) {
	if session = strings.TrimSpace(session); session == "" {
		return reminder.BySession("on " + machine), nil
	}
	if err := reminder.ValidSession(session); err != nil {
		return "", argErr("%v", err)
	}
	return reminder.BySession(session), nil
}

func addReminder(s *Server, machine string, args json.RawMessage) (string, error) {
	var a struct{ Text, Project, Repo, For, When, Session string }
	if err := decode(args, &a); err != nil {
		return "", err
	}
	project, err := s.projectArg(a.Project, a.Repo)
	if err != nil {
		return "", err
	}
	if project == "" {
		return "", argErr("say which project the reminder is of, with project or repo")
	}
	by, err := signature(a.Session, machine)
	if err != nil {
		return "", err
	}
	now := time.Now()
	r, err := reminder.New(a.Text, project, a.For, a.When, by, now)
	if errors.Is(err, reminder.ErrInvalid) {
		return "", argErr("%v", err)
	}
	if err != nil {
		return "", err
	}
	if err := s.store.SaveReminder(machine, r); err != nil {
		return "", err
	}
	when := cmp.Or(r.Note(now), "shows from the next session on")
	if !r.Zoned() {
		when = "comes due " + userHour(r)
	}
	said := fmt.Sprintf("Left reminder %s for the %s in %s; it %s.", r.ID, r.For, r.Project, when)
	if r.Waits(reminder.Release) || r.Waits(reminder.Main) {
		said += " The webhooks count from now; without them, what counts is what comes after a machine with a clone of the repo first looks at it, when a session starts there."
	}
	if r.Waits(reminder.Issue) {
		said += " The webhooks tell when it closes; without them, it comes due once a machine that can read the issue, in Linear or GitHub, looks at it, as when a session starts in the project, and never if none can."
	}
	return said, nil
}

// userHour is when a date left over MCP comes due: the server knows no time zone of the user's to tell whether it has.
func userHour(r reminder.Reminder) string {
	return "on " + r.Trigger().Ref + " at 9:00, the user's time"
}

func listReminders(s *Server, _ string, args json.RawMessage) (string, error) {
	var a struct{ Project, Repo string }
	if err := decode(args, &a); err != nil {
		return "", err
	}
	project, err := s.projectArg(a.Project, a.Repo)
	if err != nil {
		return "", err
	}
	left, err := s.store.Reminders(project)
	if err != nil {
		return "", err
	}
	if len(left) == 0 {
		return "No reminders left to do.", nil
	}
	now := time.Now()
	var out strings.Builder
	for _, r := range left {
		state, note := r.State(now), r.Note(now)
		if !r.Zoned() {
			state, note = "due "+userHour(r), ""
		}
		fmt.Fprintf(&out, "- %s [%s] %s, for the %s: %s", r.ID, state, r.Project, r.For, r.Text)
		if note != "" {
			fmt.Fprintf(&out, " (%s)", note)
		}
		fmt.Fprintf(&out, "; left by %s on %s\n", r.By, r.Created.Format(time.DateOnly))
	}
	return out.String(), nil
}

func doneReminder(s *Server, machine string, args json.RawMessage) (string, error) {
	var a struct{ ID, Session string }
	if err := decode(args, &a); err != nil {
		return "", err
	}
	by, err := signature(a.Session, machine)
	if err != nil {
		return "", err
	}
	r, err := s.store.FinishReminder(machine, strings.TrimSpace(a.ID), by)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("Marked %s done: %s", r.ID, r.Text), nil
}
