package hook

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/17tayyy/wong/memory/product"
	"github.com/17tayyy/wong/memory/repos"
)

// SaveAsk is when AskToSave asks and how many notes it asks for at most. Its zero value never asks.
type SaveAsk struct {
	// Files is how many files a session edits before it counts as work without a commit.
	Files int
	Notes int
}

// workDir keeps what each session did, a line for each thing.
const (
	workDir     = "work"
	workKept    = 30 * 24 * time.Hour
	beganMark   = "began "
	editedMark  = "edited "
	savedMark   = "saved"
	askedMark   = "asked"
	aloneMark   = "alone"
	maxReflog   = 200
	maxMetaLine = 1 << 20
)

// SessionBegan keeps when a session began, for AskToSave to tell what came after; one that resumes keeps its first start.
// Call it once SessionStart has pulled the brain, so that the notes the pull brings are not taken for the session's.
func SessionBegan(in Input, env Env) {
	if _, ok := began(readState(env.Brain, workDir, in.SessionID)); ok {
		return
	}
	lines := []string{beganMark + time.Now().Format(time.RFC3339Nano)}
	if in.Background {
		lines = append(lines, aloneMark)
	}
	keepFor(env.Brain, workDir, in.SessionID, lines, workKept)
}

// SessionEdited keeps the files of the linked repositories a tool of the session edited, and that it wrote a note.
func SessionEdited(in Input, env Env) {
	files, _ := touched(in, env, false)
	had := readState(env.Brain, workDir, in.SessionID)
	if slices.Contains(had, askedMark) {
		return
	}
	var lines []string
	for _, f := range files {
		f = absolute(f, in.Cwd, env.Home)
		line := ""
		if rel, err := filepath.Rel(filepath.Clean(env.Brain), f); err == nil && filepath.IsLocal(rel) {
			if isNote(filepath.ToSlash(rel)) {
				line = savedMark
			}
		} else if project, _ := env.Repos.Containing(repos.InMain(f)); project != "" {
			line = editedMark + f
		}
		if line != "" && !slices.Contains(had, line) && !slices.Contains(lines, line) {
			lines = append(lines, line)
		}
	}
	keepFor(env.Brain, workDir, in.SessionID, lines, workKept)
}

// AskToSave answers Stop, which comes at the end of every turn: once in a session of a linked repository that did work
// and saved no note, it asks the agent to save what is worth keeping. It is silent when nobody is there to read the
// session, and while the agent goes on because of a Stop hook, this one or another.
func AskToSave(in Input, env Env, ask SaveAsk) string {
	if !wantsNotes(in, env, ask) {
		return answer(env.Agent, "Stop", "")
	}
	keepFor(env.Brain, workDir, in.SessionID, []string{askedMark}, workKept)
	if !slices.Contains(readState(env.Brain, workDir, in.SessionID), askedMark) {
		return answer(env.Agent, "Stop", "")
	}
	dir, _ := toplevel(in.Cwd)
	return answer(env.Agent, "Stop", fmt.Sprintf("%[1]s: this session has done work and saved no note in the brain. Before you finish, look back for what "+
		"it learned that the code and its history do not say: a pitfall (what was tried and failed, or what is fragile), a decision and why, "+
		"or what the user prefers or corrected. Save what is worth it, at most %[2]d notes: for each, look first for a note that covers it with "+
		"`%[1]s note search <words>` and update that one, or else write it with `%[1]s note write --to %[3]s` (`--to me` for a preference that "+
		"holds in every project); the %[4]s skill has the format. Do not save how the work stands, nor what the repo already records. "+
		"Nothing to save is a valid answer. End with one line that tells the user what you saved, or that there was nothing to save. "+
		"%[1]s asks this once a session.", product.Name, ask.Notes, env.Repos.ProjectOf(repos.InMain(dir)), skill(env.Agent)))
}

func wantsNotes(in Input, env Env, ask SaveAsk) bool {
	if ask.Files <= 0 || ask.Notes <= 0 || in.StopHookActive || in.LoopCount > 0 || (in.Status != "" && in.Status != "completed") || !attended(in, env.Agent) {
		return false
	}
	did := readState(env.Brain, workDir, in.SessionID)
	start, ok := began(did)
	if !ok {
		SessionBegan(in, env)
		return false
	}
	if slices.Contains(did, askedMark) || slices.Contains(did, savedMark) || slices.Contains(did, aloneMark) {
		return false
	}
	dir, isRepo := toplevel(in.Cwd)
	project := env.Repos.ProjectOf(repos.InMain(dir))
	if !isRepo || project == "" || wroteNote(env.Brain, project, start) {
		return false
	}
	edited := 0
	for _, l := range did {
		if strings.HasPrefix(l, editedMark) {
			edited++
		}
	}
	return edited >= ask.Files || committed(dir, start)
}

func began(lines []string) (time.Time, bool) {
	for _, l := range lines {
		if at, ok := strings.CutPrefix(l, beganMark); ok {
			t, err := time.Parse(time.RFC3339Nano, at)
			return t, err == nil
		}
	}
	return time.Time{}, false
}

// wroteNote says whether a note of the project or of me/ was written after start, by a tool or by a command. A pull
// gives a note the time it was written at, so the ones it brings from before do not count.
func wroteNote(brain, project string, start time.Time) bool {
	for _, shelf := range []string{"me", "projects/" + project} {
		entries, _ := os.ReadDir(filepath.Join(brain, filepath.FromSlash(shelf)))
		for _, e := range entries {
			if !isNote(shelf + "/" + e.Name()) {
				continue
			}
			if info, err := e.Info(); err == nil && info.ModTime().After(start) {
				return true
			}
		}
	}
	return false
}

// committed says whether a commit was made in the checkout at dir after start. It reads the reflog, where a pull or a
// change of branch does not pass for a commit.
func committed(dir string, start time.Time) bool {
	out, err := git(dir, "reflog", "show", "-n", strconv.Itoa(maxReflog), "--date=unix", "--format=%gd %gs", "HEAD")
	if err != nil {
		return false
	}
	for line := range strings.Lines(out) {
		at, what, _ := strings.Cut(strings.TrimPrefix(line, "HEAD@{"), "} ")
		if sec, err := strconv.ParseInt(at, 10, 64); err == nil && sec > start.Unix() && strings.HasPrefix(what, "commit") {
			return true
		}
	}
	return false
}

// attended says whether a person reads the session, as far as its agent tells: claude -p, the Agent SDK and codex exec
// have nobody. Cursor only tells it of its background agents, as they start.
func attended(in Input, agent Agent) bool {
	switch agent {
	case Claude, "":
		entry := os.Getenv("CLAUDE_CODE_ENTRYPOINT")
		return os.Getenv("CLAUDE_CODE_SESSION_ATTENDED") != "0" && !strings.HasPrefix(entry, "sdk-") && entry != "claude-code-github-action"
	case Codex:
		source := codexSource(in.TranscriptPath)
		return source != "" && source != "exec" && source != "mcp"
	}
	return true
}

// codexSource is what started a Codex session, as the first line of its transcript says: cli, vscode, exec or mcp;
// empty when it does not say, as for a session that keeps no transcript.
func codexSource(transcript string) string {
	f, err := os.Open(transcript)
	if err != nil {
		return ""
	}
	defer f.Close()
	s := bufio.NewScanner(f)
	s.Buffer(make([]byte, 64<<10), maxMetaLine)
	var meta struct {
		Payload struct {
			Source any `json:"source"`
		} `json:"payload"`
	}
	if !s.Scan() || json.Unmarshal(s.Bytes(), &meta) != nil {
		return ""
	}
	source, _ := meta.Payload.Source.(string)
	return source
}
