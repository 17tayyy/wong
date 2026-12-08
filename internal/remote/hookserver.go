package remote

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/17tayyy/wong/memory/check"
	"github.com/17tayyy/wong/memory/hook"
	"github.com/17tayyy/wong/memory/link"
	"github.com/17tayyy/wong/memory/search"
)

// HookServer is a Client as the hooks of a session reach it, syncing the brain in a folder.
type HookServer struct {
	c     *Client
	brain string
	home  string
	// sealed keeps the reads of a sealed brain on this machine, which the server never hears of.
	sealed Keeper
	// pullErr is what the last Pull failed with, for Notices to say when the brain is sealed to this machine.
	pullErr error
}

var (
	_ hook.Server     = (*HookServer)(nil)
	_ hook.Notifier   = (*HookServer)(nil)
	_ hook.Reporter   = (*HookServer)(nil)
	_ hook.TaskLister = (*HookServer)(nil)
	_ Keeper          = (*HookServer)(nil)
)

// Keeper keeps the notes the sessions read and says how the notes serve.
type Keeper interface {
	hook.ReadsServer
	hook.UtilityServer
}

// NewHookServer returns c as the hooks reach it for the brain in brain, or nil when c is nil; sealed, when set, keeps
// the reads of the brain on this machine once the brain is end-to-end encrypted.
func NewHookServer(c *Client, brain, home string, sealed Keeper) hook.Server {
	if c == nil {
		return nil
	}
	return &HookServer{c: c, brain: brain, home: home, sealed: sealed}
}

// NoteReads sends the server the notes the sessions read, but those kept on this machine; those of a sealed brain go
// to sealed, on this machine, and without it stay with the hooks. It pushes the brain first: the server orders the
// indexes by the reads, after what the session wrote, and the session end's own push then finds nothing in its way.
func (s *HookServer) NoteReads(ctx context.Context, reads []hook.Read) error {
	if err := s.c.Unlock(ctx); err != nil {
		return err
	}
	if s.c.Key != nil {
		if s.sealed == nil {
			return ErrSealedReads
		}
		return s.sealed.NoteReads(ctx, reads)
	}
	reads = slices.DeleteFunc(slices.Clone(reads), func(r hook.Read) bool {
		data, err := os.ReadFile(filepath.Join(s.brain, filepath.FromSlash(r.Path)))
		kept, _ := Kept(r.Path, data)
		return err == nil && kept
	})
	if len(reads) == 0 {
		return nil
	}
	_, _ = Push(ctx, s.c, s.brain)
	return s.c.NoteReads(ctx, reads)
}

// NoteUtility is how the notes serve as the server has it, or for a sealed brain as sealed has it on this machine;
// none, with no error, for a sealed brain this machine has no key or no store of its own for.
func (s *HookServer) NoteUtility(ctx context.Context) (search.Utilities, error) {
	if err := s.c.Unlock(ctx); errors.Is(err, ErrLocked) {
		return search.Utilities{}, nil
	} else if err != nil {
		return search.Utilities{}, err
	}
	if s.c.Key != nil {
		if s.sealed == nil {
			return search.Utilities{}, nil
		}
		return s.sealed.NoteUtility(ctx)
	}
	return s.c.NoteUtility(ctx)
}

// Pull applies the server's changes; the notes that changed on both sides are left for Notices, which says how wong resolves them.
func (s *HookServer) Pull(ctx context.Context) ([]string, string, error) {
	_, s.pullErr = Pull(ctx, s.c, s.brain)
	return nil, "", s.pullErr
}

// Push sends what changed in the brain, and fails with each file the server refused and why.
func (s *HookServer) Push(ctx context.Context) error {
	res, err := Push(ctx, s.c, s.brain)
	for _, r := range res.Refused {
		err = errors.Join(err, fmt.Errorf("%s was not pushed: %s", r.Path, r.Reason))
	}
	return err
}

// Findings are the server's open tasks on a project's notes.
func (s *HookServer) Findings(ctx context.Context, project string) ([]check.Finding, []string, error) {
	tasks, err := OpenTasks(ctx, s.c, s.brain, project)
	var findings []check.Finding
	for _, t := range tasks {
		findings = append(findings, check.Finding{Note: t.Note, Severity: check.Severity(t.Severity), Ref: t.Ref, Message: t.Message})
	}
	return findings, nil, err
}

// ReportFindings tells the server what the check found, leaving out the notes kept on this machine, which it is not to hear of.
func (s *HookServer) ReportFindings(ctx context.Context, project string, findings []check.Finding) error {
	return s.c.ReportFindings(ctx, project, slices.DeleteFunc(slices.Clone(findings), func(f check.Finding) bool {
		data, err := os.ReadFile(filepath.Join(s.brain, f.Note))
		kept, _ := Kept(f.Note, data)
		return err == nil && kept
	}))
}

// TasksCommand is the command that lists the server's tasks on a project.
func (s *HookServer) TasksCommand(project string) string {
	return fmt.Sprintf("`wong tasks --project %s`", project)
}

// Notices says what the agent is to tell the user after the pull: notes left in conflict, a brain sealed to this
// machine, a brain moved to another server, the account's notice and the machines that wait for the brain's key.
func (s *HookServer) Notices(ctx context.Context) string {
	var b strings.Builder
	if st, err := LoadState(s.brain); err == nil && len(st.Conflicts) > 0 {
		fmt.Fprintf(&b, "wong: %d notes of the brain changed both here and on another machine; the server's versions are in %s. "+
			"Compare them, keep or merge, then run `wong resolve <path> --keep local|server` (ask the user if unsure).\n\n",
			len(st.Conflicts), link.MemoryDir(s.brain, s.home, ".wong/conflicts"))
	}
	if errors.Is(s.pullErr, ErrLocked) {
		b.WriteString("wong: the brain is end-to-end encrypted and this machine has no key yet, so it did not sync; it asked for one. " +
			"Tell the user to run `wong keys` here to see this machine's code and `wong keys approve` on a machine that has the key, " +
			"approving it only if it shows the same code, or to run `wong keys recover` here with the recovery code.\n\n")
	}
	if st, err := s.c.Standing(ctx); err == nil {
		if st.Moved != "" {
			approve := ""
			if s.c.Key != nil {
				approve = ", and to approve this machine from one that has the key"
			}
			fmt.Fprintf(&b, "wong: the user moved their brain to %s, but this machine still syncs with the old server. Tell the user to run "+
				"`wong setup %s` here%s.\n\n", st.Moved, st.Moved, approve)
		}
		if st.Notice != "" {
			fmt.Fprintf(&b, "wong: about the user's wong account: %s Tell the user at the start of your answer.\n\n", strings.TrimSpace(st.Notice+" "+st.Link))
		}
	}
	if keys, err := s.c.Keys(ctx); err == nil && keys.Wrapped != nil && len(keys.Pending) > 0 {
		names := make([]string, len(keys.Pending))
		for i, p := range keys.Pending {
			names[i] = p.Device
		}
		verb := "wait"
		if len(names) == 1 {
			verb = "waits"
		}
		fmt.Fprintf(&b, "wong: %s %s for the key of the end-to-end encrypted brain. Tell the user to run `wong keys approve` "+
			"in a terminal here and to approve each one only if it shows the same code.\n\n", strings.Join(names, ", "), verb)
	}
	return b.String()
}
