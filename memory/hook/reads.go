package hook

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	brainfs "github.com/17tayyy/wong/memory/brain"
	"github.com/17tayyy/wong/memory/product"
	"github.com/17tayyy/wong/memory/search"
)

// How a note a session read had reached it, the first that holds: the hook of the user's messages gave it, the hook
// on files gave it as the session touched one, the session searched the brain before, the index of its shelf lists
// it, or none of these.
const (
	ViaPrompt = "prompt"
	ViaFile   = "file"
	ViaSearch = "search"
	ViaIndex  = "index"
	ViaOther  = "other"
)

// Read is a note of the brain a session read, by path in the brain, when, how it had reached the session and whether
// the hook of the user's messages had given it before. Nothing of what the session or the user said is kept.
type Read struct {
	Path     string    `json:"path"`
	At       time.Time `json:"at"`
	Via      string    `json:"via"`
	Prompted bool      `json:"prompted"`
}

// Valid says whether a read is of a note of the brain, by one of the ways a note reaches a session.
func (r Read) Valid() bool {
	return isNote(r.Path) && slices.Contains([]string{ViaPrompt, ViaFile, ViaSearch, ViaIndex, ViaOther}, r.Via)
}

// UtilityServer says how the notes of the brain serve, for this computer's search and check.
type UtilityServer interface {
	NoteUtility(ctx context.Context) (search.Utilities, error)
}

// keepUtility keeps in the brain's own state the utilities of its notes as the server has them now.
func keepUtility(ctx context.Context, brain string, from UtilityServer) error {
	u, err := from.NoteUtility(ctx)
	if err != nil {
		return err
	}
	return search.SaveUtilities(brain, u)
}

// ReadsServer keeps the notes the sessions read: the server, or this computer's store without one.
type ReadsServer interface {
	NoteReads(ctx context.Context, reads []Read) error
}

const (
	promptedDir = "prompted"
	readsDir    = "reads"
	// searched is the line of a session's reads that says it searched the brain.
	searched = "searched"
)

// NoteRead keeps the notes of the brain the session reads with the tool it is about to use, each once in the
// session, with how each reached it, and that it searched the brain when it does. It says whether the tool only
// looks something up, a search or a note of the brain's tool, for the hook to tell the agent nothing of files.
func NoteRead(in Input, env Env) (lookup bool) {
	tool := in.ToolName
	var paths []string
	switch {
	case strings.HasSuffix(tool, "__search_notes"):
		keep(env.Brain, readsDir, in.SessionID, []string{searched})
		return true
	case tool == "Grep" || tool == "Glob":
		if within(env.Brain, absolute(in.ToolInput.Path, in.Cwd, env.Home)) {
			keep(env.Brain, readsDir, in.SessionID, []string{searched})
		}
		return true
	case strings.HasSuffix(tool, "__read_note"):
		lookup = true
		if p := noteNamed(env.Brain, in.ToolInput.Note); p != "" {
			paths = []string{p}
		}
	case tool == "Read" || tool == "Bash" || tool == "Shell" || tool == "read":
		files, _ := touched(in, env, true)
		for _, f := range files {
			f = absolute(f, in.Cwd, env.Home)
			rel, err := filepath.Rel(filepath.Clean(env.Brain), filepath.Clean(f))
			if err == nil && within(env.Brain, f) && isNote(filepath.ToSlash(rel)) {
				paths = append(paths, filepath.ToSlash(rel))
			}
		}
	}
	if len(paths) == 0 || !sessionRE.MatchString(in.SessionID) {
		return lookup
	}
	had := readState(env.Brain, readsDir, in.SessionID)
	prompted := readState(env.Brain, promptedDir, in.SessionID)
	shown := seen(env.Brain, in.SessionID)
	var lines []string
	for _, p := range paths {
		if slices.ContainsFunc(had, func(l string) bool { var r Read; return json.Unmarshal([]byte(l), &r) == nil && r.Path == p }) {
			continue
		}
		full := filepath.Join(env.Brain, filepath.FromSlash(p))
		r := Read{Path: p, At: time.Now().UTC(), Prompted: slices.Contains(prompted, full)}
		switch {
		case r.Prompted:
			r.Via = ViaPrompt
		case shown[full]:
			r.Via = ViaFile
		case slices.Contains(had, searched):
			r.Via = ViaSearch
		case indexed(env.Brain, p):
			r.Via = ViaIndex
		default:
			r.Via = ViaOther
		}
		line, _ := json.Marshal(r)
		lines = append(lines, string(line))
	}
	keep(env.Brain, readsDir, in.SessionID, lines)
	return lookup
}

// TaskShown are the notes the hook on files told the agent of a task whose brain is in brain, by path in it.
func TaskShown(brain string) []string {
	var out []string
	for p := range seen(brain, taskSession) {
		if rel, err := filepath.Rel(filepath.Clean(brain), p); err == nil && within(brain, p) {
			out = append(out, filepath.ToSlash(rel))
		}
	}
	slices.Sort(out)
	return out
}

// endedMark is the line of a session's reads that says it ended before all of them were kept.
const endedMark = "ended"

// sentMark starts the line of a session's reads that says the store kept the read of the note that follows it.
const sentMark = "sent "

// pendingReads are the notes a session read that no store kept yet.
func pendingReads(lines []string) []Read {
	sent := map[string]bool{}
	for _, l := range lines {
		if p, ok := strings.CutPrefix(l, sentMark); ok {
			sent[p] = true
		}
	}
	var out []Read
	for _, l := range lines {
		var r Read
		if l != searched && l != endedMark && !strings.HasPrefix(l, sentMark) && json.Unmarshal([]byte(l), &r) == nil && r.Path != "" && !sent[r.Path] {
			out = append(out, r)
		}
	}
	return out
}

// sendReads hands to to the reads of every session of the brain that no store kept yet, and marks them kept once to
// takes them: those a send that failed left are sent again at a later end. The session that ended forgets its reads
// once all of them are kept, unless stays, as OpenCode's, which end at every turn: its file keeps the notes counted and
// whether it searched, for the next turns, until the two days the state of a session lasts.
// Only one end sends at a time, so that two ending together do not send the same reads twice; one that cannot have
// its turn in time leaves its reads for a later end.
func sendReads(ctx context.Context, brain, ended string, stays bool, to ReadsServer) error {
	unlock, ok := lockReads(brain)
	if !ok {
		return nil
	}
	defer unlock()
	entries, _ := os.ReadDir(filepath.Join(brain, product.StateDir, readsDir))
	var errs []error
	for _, e := range entries {
		session := e.Name()
		if !sessionRE.MatchString(session) {
			continue
		}
		lines := readState(brain, readsDir, session)
		done := slices.Contains(lines, endedMark) || (session == ended && !stays)
		pending := pendingReads(lines)
		if len(pending) > 0 {
			err := errors.New("nowhere to keep them")
			if to != nil {
				err = to.NoteReads(ctx, pending)
			}
			if err != nil {
				if to != nil {
					errs = append(errs, err)
				}
				if done && !slices.Contains(lines, endedMark) {
					keep(brain, readsDir, session, []string{endedMark})
				}
				continue
			}
			marks := make([]string, len(pending))
			for i, r := range pending {
				marks[i] = sentMark + r.Path
			}
			keep(brain, readsDir, session, marks)
		}
		if done {
			os.Remove(statePath(brain, readsDir, session))
		}
	}
	return errors.Join(errs...)
}

// How long an end waits for another to send, and how old a lock is when the end that took it died holding it.
const (
	readsWait  = 5 * time.Second
	readsStale = time.Minute
)

// lockReads takes the lock of the brain's reads, a file under the brain's state folder, reads/, that one end at a time makes.
func lockReads(brain string) (unlock func(), ok bool) {
	dir := filepath.Join(brain, product.StateDir, readsDir)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, false
	}
	lock := filepath.Join(dir, ".lock")
	for deadline := time.Now().Add(readsWait); ; {
		f, err := os.OpenFile(lock, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644)
		if err == nil {
			f.Close()
			return func() { os.Remove(lock) }, true
		}
		if info, serr := os.Stat(lock); serr == nil && time.Since(info.ModTime()) > readsStale {
			os.Remove(lock)
			continue
		}
		if time.Now().After(deadline) {
			return nil, false
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func isNote(rel string) bool {
	parts := strings.Split(rel, "/")
	if !strings.HasSuffix(rel, ".md") || parts[len(parts)-1] == "MEMORY.md" {
		return false
	}
	return (len(parts) == 2 && parts[0] == "me") || (len(parts) == 3 && parts[0] == "projects")
}

// noteNamed is the note of the brain a path or a name gives, by path in it; empty when none or several.
func noteNamed(brain, ref string) string {
	ref = strings.TrimSpace(ref)
	if strings.HasSuffix(ref, ".md") {
		if isNote(ref) {
			return ref
		}
		return ""
	}
	if ref == "" || strings.ContainsAny(ref, `/\`) {
		return ""
	}
	var found []string
	for _, dir := range append([]string{"me"}, prefixed("projects/", projects(brain))...) {
		if _, err := os.Stat(filepath.Join(brain, filepath.FromSlash(dir), ref+".md")); err == nil {
			found = append(found, dir+"/"+ref+".md")
		}
	}
	if len(found) != 1 {
		return ""
	}
	return found[0]
}

func prefixed(prefix string, ids []string) []string {
	out := make([]string, len(ids))
	for i, id := range ids {
		out[i] = prefix + id
	}
	return out
}

// indexed says whether the index of the shelf of the note at rel lists it: by a link to its file, or, as shelfindex
// writes the index, as an item that starts with its name.
func indexed(brain, rel string) bool {
	data, err := os.ReadFile(filepath.Join(brain, filepath.FromSlash(filepath.Dir(rel)), "MEMORY.md"))
	if err != nil {
		return false
	}
	file := filepath.Base(rel)
	stem := strings.TrimSuffix(file, ".md")
	for _, line := range strings.Split(string(data), "\n") {
		for rest := line; ; {
			i := strings.Index(rest, file)
			if i < 0 {
				break
			}
			if i == 0 || strings.ContainsRune("(/[ \t", rune(rest[i-1])) {
				return true
			}
			rest = rest[i+len(file):]
		}
		item, ok := strings.CutPrefix(strings.TrimSpace(line), "- ")
		if !ok {
			item, ok = strings.CutPrefix(strings.TrimSpace(line), "* ")
		}
		if after, found := strings.CutPrefix(item, stem); ok && found && (after == "" || strings.ContainsRune(" \t:,", rune(after[0])) || strings.HasPrefix(after, "—")) {
			return true
		}
	}
	return false
}

func within(dir, file string) bool {
	rel, err := filepath.Rel(filepath.Clean(dir), filepath.Clean(file))
	return err == nil && filepath.IsLocal(rel)
}

func statePath(brain, kind, session string) string {
	return filepath.Join(brain, product.StateDir, kind, session)
}

func readState(brain, kind, session string) []string {
	if !sessionRE.MatchString(session) {
		return nil
	}
	f, err := os.Open(statePath(brain, kind, session))
	if err != nil {
		return nil
	}
	defer f.Close()
	var out []string
	s := bufio.NewScanner(f)
	s.Buffer(make([]byte, 64<<10), 1<<20)
	for s.Scan() {
		out = append(out, s.Text())
	}
	return out
}

// keep adds lines to what the hooks keep of a session under kind, out of the brain's history, and drops what it kept of
// sessions untouched for two days.
func keep(brain, kind, session string, lines []string) {
	keepFor(brain, kind, session, lines, 48*time.Hour)
}

// keepFor is keep for the sessions untouched for less than age.
func keepFor(brain, kind, session string, lines []string, age time.Duration) {
	if len(lines) == 0 || !sessionRE.MatchString(session) {
		return
	}
	dir := filepath.Dir(statePath(brain, kind, session))
	if err := os.MkdirAll(dir, 0o755); err != nil || brainfs.IgnoreState(brain, kind+"/") != nil {
		return
	}
	if entries, err := os.ReadDir(dir); err == nil {
		for _, e := range entries {
			if info, err := e.Info(); err == nil && time.Since(info.ModTime()) > age {
				os.Remove(filepath.Join(dir, e.Name()))
			}
		}
	}
	f, err := os.OpenFile(statePath(brain, kind, session), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return
	}
	defer f.Close()
	for _, l := range lines {
		fmt.Fprintln(f, l)
	}
}
