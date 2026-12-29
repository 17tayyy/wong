package remote

import (
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/17tayyy/wong/memory/check"
	"github.com/17tayyy/wong/memory/reminder"
)

// remind applies the event to a reminder that may wait for it; full is the GitHub name of the repo it came from.
func (e event) remind(r reminder.Reminder, full string) (reminder.Reminder, bool) {
	switch {
	case e.Issue != nil:
		return check.IssueReminder(r, *e.Issue)
	case e.Tag != "":
		return check.ReleaseReminder(r, e.Repo, full, e.Tag, e.By, e.When)
	case e.Branch != "":
		return check.MainReminder(r, e.Repo, full, e.Branch, e.Commit, e.By, e.When)
	}
	return r, false
}

// remindLocal applies an event to left, the reminders of the brain on this machine, and keeps those it made due, with
// what their files say by now.
func remindLocal(brain string, left []reminder.Reminder, ev event, full string) error {
	var errs error
	for i, r := range left {
		if now, ok := ev.remind(r, full); ok {
			var err error
			if left[i], err = reminder.Update(brain, now); !errors.Is(err, reminder.ErrNotFound) {
				errs = errors.Join(errs, err)
			}
		}
	}
	return errs
}

// Reminders returns the reminders left to do of a project, or of every one when project is "".
func (s *Store) Reminders(project string) ([]reminder.Reminder, error) {
	left, _, err := s.reminders(project)
	return left, err
}

// reminders returns too the sha of the file of each, by id.
func (s *Store) reminders(project string) ([]reminder.Reminder, map[string]string, error) {
	rows, err := s.db.Query(`SELECT path, sha, content FROM files WHERE deleted = 0 AND path LIKE ? ORDER BY path`, reminder.Dir+"/%")
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	var all []reminder.Reminder
	shas := map[string]string{}
	for rows.Next() {
		var p, sha string
		var content []byte
		if err := rows.Scan(&p, &sha, &content); err != nil {
			return nil, nil, err
		}
		if r, err := reminder.Parse(p, content); err == nil {
			all = append(all, r)
			shas[r.ID] = sha
		}
	}
	return reminder.Left(all, project), shas, rows.Err()
}

// SaveReminder keeps a new reminder, unless it holds characters nobody sees or orders to the agent.
func (s *Store) SaveReminder(machine string, r reminder.Reminder) error {
	if why := r.Unfit(s.rules); why != "" {
		return refuse(ErrUnfit, "The reminder did not save: %s.", why)
	}
	return s.saveReminder(machine, r, "")
}

func (s *Store) saveReminder(machine string, r reminder.Reminder, base string) error {
	data, err := r.Marshal()
	if err != nil {
		return err
	}
	return s.commit(machine, "", []Upload{upload(r.Path(), base, data)})
}

// FinishReminder marks a reminder done, keeping who did it and when.
func (s *Store) FinishReminder(machine, id, by string) (reminder.Reminder, error) {
	left, shas, err := s.reminders("")
	if err != nil {
		return reminder.Reminder{}, err
	}
	i := slices.IndexFunc(left, func(r reminder.Reminder) bool { return r.ID == id })
	if i < 0 {
		return reminder.Reminder{}, refuse(reminder.ErrNotFound, "No reminder left to do has the id %q; list_reminders lists them.", id)
	}
	r := left[i].Done(by, time.Now())
	return r, s.saveReminder(machine, r, shas[id])
}

// remind applies a webhook's event to the reminders that wait for it, and says how many it made due. A brain that
// takes no changes now keeps them as they are, for its machines to see to.
func (s *Store) remind(ev event, source, full string) (int, error) {
	left, shas, err := s.reminders("")
	if err != nil {
		return 0, err
	}
	hook, _, _ := strings.Cut(source, " ")
	due := 0
	for _, r := range left {
		now, ok := ev.remind(r, full)
		if !ok {
			continue
		}
		var refused *NoteError
		switch err := s.saveReminder(hook+" webhook", now, shas[r.ID]); {
		case errors.As(err, &refused), errors.Is(err, ErrMustSeal):
		case err != nil:
			return due, err
		default:
			due++
		}
	}
	return due, nil
}
