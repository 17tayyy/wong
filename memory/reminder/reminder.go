// Package reminder keeps what a session leaves undone that is no knowledge for a note and too small for a task: each
// one is a file of its own in the brain, which comes due on a date or when something happens, until someone does it.
package reminder

import (
	"bytes"
	"cmp"
	"crypto/rand"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"go.yaml.in/yaml/v3"

	"github.com/17tayyy/wong/memory/note"
	"github.com/17tayyy/wong/memory/secrets"
)

const (
	// Dir is the folder of the brain that holds the reminders, apart from the shelves so nothing takes one for a note.
	Dir = "reminders"
	// ByUser signs what the user did themselves; BySession signs what a session of an agent did.
	ByUser = "user"

	maxText = 300
	dueHour = 9
)

// Who a reminder is for.
const (
	ForAgent = "agent"
	ForUser  = "user"
)

// States of a reminder.
const (
	Open = "open"
	Due  = "due"
	Done = "done"
)

var (
	// ErrInvalid is a reminder that lacks something or says it in a way nobody can act on.
	ErrInvalid = errors.New("invalid reminder")
	// ErrNotFound is an id that no reminder left to do has.
	ErrNotFound = errors.New("no such reminder")
)

// Reminder is something left to do in a project.
type Reminder struct {
	ID      string `yaml:"-"`
	Text    string `yaml:"text"`
	Project string `yaml:"project"`
	For     string `yaml:"for"`
	// When is its trigger, as ParseTrigger reads it; without one it is due from the start.
	When string `yaml:"when,omitempty"`
	// At is, for a date, its hour where the user is, as In sets it; without it, it is the hour of whoever looks.
	At *time.Time `yaml:"at,omitempty"`
	// Seen is what the repo already had when the reminder was made, or when a machine with a clone of it first looked at
	// one made without: for release:<repo>, the newest version tag of the clone and those its remote had and the clone
	// lacked; for main:<repo>, the last commit of its main branch.
	Seen    []string  `yaml:"seen,omitempty"`
	By      string    `yaml:"by"`
	Created time.Time `yaml:"created"`
	// Happened is what set its trigger off; a date needs none.
	Happened *Event `yaml:"happened,omitempty"`
	Finished *Mark  `yaml:"done,omitempty"`
}

// Event is what set a reminder's trigger off, and when it happened.
type Event struct {
	What string    `yaml:"what"`
	At   time.Time `yaml:"at"`
}

// Mark says who did a reminder, and when.
type Mark struct {
	By string    `yaml:"by"`
	At time.Time `yaml:"at"`
}

// Trigger is what makes a reminder due: a Date, or something of Kind that happens to Ref.
type Trigger struct {
	Kind string
	Ref  string
}

// Kinds of trigger.
const (
	None    = ""
	Date    = "date"
	Issue   = "issue"
	Release = "release"
	Main    = "main"
)

var (
	linearRE = regexp.MustCompile(`^[A-Z][A-Z0-9]{0,9}-\d+$`)
	githubRE = regexp.MustCompile(`^[\w.-]+/[\w.-]+#\d+$`)
	repoRE   = regexp.MustCompile(`^(?:[\w.-]+/)?[\w.-]+$`)
	idRE     = regexp.MustCompile(`^[a-z0-9]+$`)
	// sessionRE is the shape of the id of an agent's session.
	sessionRE = regexp.MustCompile(`^[\w-]{1,128}$`)
)

// ParseTrigger reads a trigger: nothing, a date (2026-12-17), issue:<ref> with a Linear issue (ENG-15) or a GitHub one
// (owner/repo#15), release:<repo> or main:<repo>, with the repo's folder or its owner/name.
func ParseTrigger(s string) (Trigger, error) {
	if s == "" {
		return Trigger{}, nil
	}
	if _, err := time.Parse(time.DateOnly, s); err == nil {
		return Trigger{Date, s}, nil
	}
	kind, ref, _ := strings.Cut(s, ":")
	switch {
	case kind == Issue && (linearRE.MatchString(ref) || githubRE.MatchString(ref)),
		(kind == Release || kind == Main) && repoRE.MatchString(ref):
		return Trigger{kind, ref}, nil
	}
	return Trigger{}, fmt.Errorf("%w: when %q not understood: use a date such as 2026-12-17, issue:ENG-15, issue:<owner>/<repo>#15, "+
		"release:<repo> or main:<repo>", ErrInvalid, s)
}

// Trigger is the reminder's trigger; one that does not parse never comes due.
func (r Reminder) Trigger() Trigger {
	t, err := ParseTrigger(r.When)
	if err != nil {
		return Trigger{Kind: "unknown", Ref: r.When}
	}
	return t
}

// GitHubIssue says whether the ref of an issue trigger is GitHub's rather than Linear's.
func GitHubIssue(ref string) bool { return strings.Contains(ref, "#") }

// Of says whether the trigger names the repository in a folder called dir, whose GitHub name is full, if it has one.
func (t Trigger) Of(dir, full string) bool {
	if strings.Contains(t.Ref, "/") {
		return strings.EqualFold(t.Ref, full)
	}
	return t.Ref == dir || full != "" && strings.EqualFold(t.Ref, path.Base(full))
}

// New makes a reminder from what its maker gives, with an id of its own.
func New(text, project, who, when, by string, now time.Time) (Reminder, error) {
	r := Reminder{ID: newID(), Text: strings.Join(strings.Fields(text), " "), Project: strings.TrimSpace(project),
		For: cmp.Or(who, ForAgent), When: strings.TrimSpace(when), By: by, Created: now.UTC().Truncate(time.Second)}
	return r, r.valid()
}

func (r Reminder) valid() error {
	switch {
	case r.Text == "":
		return fmt.Errorf("%w: it needs a text that says what is left to do", ErrInvalid)
	case len([]rune(r.Text)) > maxText:
		return fmt.Errorf("%w: its text is longer than %d characters; keep it to what is left to do", ErrInvalid, maxText)
	case r.Project == "" || r.Project == "me" || strings.HasPrefix(r.Project, ".") || strings.ContainsAny(r.Project, `/\`):
		return fmt.Errorf("%w: %q is not a project id", ErrInvalid, r.Project)
	case r.For != ForAgent && r.For != ForUser:
		return fmt.Errorf("%w: it is for %q, and it can be for the %s or the %s", ErrInvalid, r.For, ForAgent, ForUser)
	}
	if found := secrets.Scan([]byte(r.Text)); len(found) > 0 {
		return fmt.Errorf("%w: its text holds what looks like a secret (%s): take it out", ErrInvalid, found[0].Kind)
	}
	_, err := ParseTrigger(r.When)
	return err
}

// Unfit says why the reminder is not to be kept as it is, as for a note, since what it says reaches the agent too: it
// holds characters nobody sees or orders to the agent. It is "" for one that is fit, and for one already done, which
// nobody is shown.
func (r Reminder) Unfit(rules note.Rules) string {
	if r.Finished != nil {
		return ""
	}
	texts := []string{r.Text, r.When, r.By, r.Project, r.For}
	if r.Happened != nil {
		texts = append(texts, r.Happened.What)
	}
	for _, text := range texts {
		if why := rules.RefuseNote(&note.Note{Body: text}); why != "" {
			return why
		}
	}
	return ""
}

// BySession signs what a session of an agent did, by its id.
func BySession(id string) string { return strings.TrimSpace("session " + id) }

// ValidSession fails for what is not the id of a session, which would sign with any text.
func ValidSession(id string) error {
	if !sessionRE.MatchString(id) {
		return fmt.Errorf("%w: the session's id has only letters, digits, - and _, up to 128; leave it out if you do not know it", ErrInvalid)
	}
	return nil
}

func newID() string {
	const letters = "abcdefghjkmnpqrstuvwxyz23456789"
	raw := make([]byte, 6)
	rand.Read(raw)
	for i, b := range raw {
		raw[i] = letters[int(b)%len(letters)]
	}
	return string(raw)
}

// In sets the hour a date comes due at, 9:00 of its day in zone, the user's, so that it is the same wherever it is
// looked at. A reminder without a date stays as it is.
func (r Reminder) In(zone *time.Location) Reminder {
	if t := r.Trigger(); t.Kind == Date {
		at := hourOf(t.Ref, zone)
		r.At = &at
	}
	return r
}

// Zoned says whether when the reminder comes due is known without knowing the user's time zone.
func (r Reminder) Zoned() bool {
	return r.Trigger().Kind != Date || r.At != nil
}

func hourOf(date string, zone *time.Location) time.Time {
	day, _ := time.Parse(time.DateOnly, date)
	return time.Date(day.Year(), day.Month(), day.Day(), dueHour, 0, 0, 0, zone)
}

// DueAt is when the reminder came due, as of now: a date does at the hour In set, or else at 9:00 of its day in now's
// time zone. It is false while it has not, and once it is done.
func (r Reminder) DueAt(now time.Time) (time.Time, bool) {
	if r.Finished != nil {
		return time.Time{}, false
	}
	switch t := r.Trigger(); {
	case r.Happened != nil:
		return r.Happened.At, true
	case t.Kind == None:
		return r.Created, true
	case t.Kind == Date:
		at := hourOf(t.Ref, now.Location())
		if r.At != nil {
			at = *r.At
		}
		return at, !now.Before(at)
	}
	return time.Time{}, false
}

// State is how the reminder stands now: Open, Due or Done.
func (r Reminder) State(now time.Time) string {
	if r.Finished != nil {
		return Done
	}
	if _, due := r.DueAt(now); due {
		return Due
	}
	return Open
}

// Waits says whether the reminder still waits for something of a kind to happen.
func (r Reminder) Waits(kind string) bool {
	return r.Finished == nil && r.Happened == nil && r.Trigger().Kind == kind
}

// Note says when the reminder comes due, or why it did, to go after its text; nothing for one without a trigger.
func (r Reminder) Note(now time.Time) string {
	switch {
	case r.Happened != nil:
		return r.Happened.What
	case r.When == "":
		return ""
	case r.State(now) == Due:
		return "due since " + r.When
	}
	return "waits for " + r.When
}

// Path is the reminder's file in the brain.
func (r Reminder) Path() string { return Dir + "/" + r.ID + ".yaml" }

// IDOf is the id of the reminder a path of the brain holds, if it is one's.
func IDOf(p string) (string, bool) {
	id, ok := strings.CutSuffix(path.Base(p), ".yaml")
	return id, ok && path.Dir(p) == Dir && idRE.MatchString(id)
}

// Marshal is the content of the reminder's file.
func (r Reminder) Marshal() ([]byte, error) {
	var buf bytes.Buffer
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := errors.Join(enc.Encode(r), enc.Close()); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// Parse reads the reminder in a file of the brain.
func Parse(p string, data []byte) (Reminder, error) {
	id, ok := IDOf(p)
	if !ok {
		return Reminder{}, fmt.Errorf("%w: %s is not the file of one", ErrInvalid, p)
	}
	var r Reminder
	if err := yaml.Unmarshal(data, &r); err != nil {
		return Reminder{}, fmt.Errorf("%s: %w", p, err)
	}
	r.ID = id
	return r, nil
}

// Load reads the reminders left to do of a project, or of every one when project is "", the oldest first. Those that
// do not parse are left out, and said in the error.
func Load(brain, project string) ([]Reminder, error) {
	entries, err := os.ReadDir(filepath.Join(brain, Dir))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	var all []Reminder
	for _, e := range entries {
		rel := Dir + "/" + e.Name()
		if _, ok := IDOf(rel); !ok {
			continue
		}
		data, rerr := os.ReadFile(filepath.Join(brain, Dir, e.Name()))
		if rerr != nil {
			err = errors.Join(err, rerr)
			continue
		}
		r, perr := Parse(rel, data)
		if perr != nil {
			err = errors.Join(err, perr)
			continue
		}
		all = append(all, r)
	}
	return Left(all, project), err
}

// Left keeps the reminders left to do of a project, or of every one when project is "", the oldest first.
func Left(all []Reminder, project string) []Reminder {
	left := slices.DeleteFunc(all, func(r Reminder) bool { return r.Finished != nil || project != "" && r.Project != project })
	slices.SortFunc(left, func(a, b Reminder) int { return cmp.Or(a.Created.Compare(b.Created), cmp.Compare(a.ID, b.ID)) })
	return left
}

// Save writes the reminder in the brain.
func Save(brain string, r Reminder) error {
	data, err := r.Marshal()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Join(brain, Dir), 0o755); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(brain, filepath.FromSlash(r.Path())), data, 0o644)
}

// Update writes what was learned of a reminder that was read a while ago, joined with what its file says by now, such as
// that someone did it, and returns the two as one. It fails with ErrNotFound when the file is gone.
func Update(brain string, r Reminder) (Reminder, error) {
	kept, err := os.ReadFile(filepath.Join(brain, filepath.FromSlash(r.Path())))
	if errors.Is(err, fs.ErrNotExist) {
		return r, fmt.Errorf("%w: %s is gone", ErrNotFound, r.Path())
	}
	if err != nil {
		return r, err
	}
	data, err := r.Marshal()
	if err != nil {
		return r, err
	}
	if data, err = Merge(r.Path(), kept, data); err != nil {
		return r, err
	}
	if r, err = Parse(r.Path(), data); err != nil {
		return r, err
	}
	return r, Save(brain, r)
}

// Finish marks a reminder of the brain done, keeping who did it and when.
func Finish(brain, id, by string, now time.Time) (Reminder, error) {
	left, err := Load(brain, "")
	i := slices.IndexFunc(left, func(r Reminder) bool { return r.ID == id })
	if i < 0 {
		return Reminder{}, errors.Join(fmt.Errorf("%w: nothing left to do has the id %q", ErrNotFound, id), err)
	}
	r := left[i].Done(by, now)
	return r, Save(brain, r)
}

// Done is the reminder once by did it.
func (r Reminder) Done(by string, now time.Time) Reminder {
	r.Finished = &Mark{By: by, At: now.UTC().Truncate(time.Second)}
	return r
}

// Merge joins two versions of a reminder's file that changed apart, as on two computers: what either saw happen
// happened, what either did is done, and what the repo already had is what either knew; when both did, the first one
// counts, whichever side it is on.
func Merge(p string, a, b []byte) ([]byte, error) {
	x, err := Parse(p, a)
	if err != nil {
		return nil, err
	}
	y, err := Parse(p, b)
	if err != nil {
		return nil, err
	}
	if x.Happened == nil || y.Happened != nil && cmp.Or(y.Happened.At.Compare(x.Happened.At), cmp.Compare(y.Happened.What, x.Happened.What)) < 0 {
		x.Happened = y.Happened
	}
	if x.Finished == nil || y.Finished != nil && cmp.Or(y.Finished.At.Compare(x.Finished.At), cmp.Compare(y.Finished.By, x.Finished.By)) < 0 {
		x.Finished = y.Finished
	}
	if len(x.Seen) == 0 || len(y.Seen) > 0 && slices.Compare(y.Seen, x.Seen) < 0 {
		x.Seen = y.Seen
	}
	return x.Marshal()
}
