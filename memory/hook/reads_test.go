package hook

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/17tayyy/wong/memory/note"
	"github.com/17tayyy/wong/memory/product"
	"github.com/17tayyy/wong/memory/shelfindex"
)

type readsSink struct {
	got  []Read
	fail bool
}

func (s *readsSink) NoteReads(_ context.Context, reads []Read) error {
	if s.fail {
		return errors.New("the server is down")
	}
	s.got = append(s.got, reads...)
	return nil
}

func readsBrain(t *testing.T) string {
	t.Helper()
	brain := t.TempDir()
	for _, n := range []string{"alpha", "beta"} {
		p := filepath.Join(brain, "projects", "shop", n+".md")
		os.MkdirAll(filepath.Dir(p), 0o755)
		os.WriteFile(p, []byte("---\nname: "+n+"\ndescription: d\nkind: pitfall\nscope: project:shop\n---\n\nBody.\n"), 0o644)
	}
	return brain
}

func read(brain, session, note string, agent Agent) {
	in := Input{SessionID: session, ToolName: "Read"}
	in.ToolInput.FilePath = filepath.Join(brain, "projects", "shop", note+".md")
	NoteRead(in, Env{Agent: agent, Brain: brain})
}

func TestReadsASendFailedKeepsGoAtALaterEnd(t *testing.T) {
	brain := readsBrain(t)
	sink := &readsSink{fail: true}
	read(brain, "s1", "alpha", Claude)
	if err := SessionEnd(context.Background(), Input{SessionID: "s1"}, Env{Agent: Claude, Brain: brain, Reads: sink}); err == nil {
		t.Error("the failed send says nothing")
	}
	if len(sink.got) != 0 {
		t.Fatalf("sent while failing: %+v", sink.got)
	}
	sink.fail = false
	read(brain, "s2", "beta", Claude)
	if err := SessionEnd(context.Background(), Input{SessionID: "s2"}, Env{Agent: Claude, Brain: brain, Reads: sink}); err != nil {
		t.Fatal(err)
	}
	if len(sink.got) != 2 {
		t.Fatalf("the reads of both sessions once each: %+v", sink.got)
	}
	if left, _ := os.ReadDir(filepath.Join(brain, product.StateDir, "reads")); len(left) != 0 {
		t.Errorf("reads left after both sent: %v", left)
	}
	if err := SessionEnd(context.Background(), Input{SessionID: "s3"}, Env{Agent: Claude, Brain: brain, Reads: sink}); err != nil || len(sink.got) != 2 {
		t.Errorf("sent again: %+v, %v", sink.got, err)
	}
}

func TestReadsWithoutWhereToKeepThemStay(t *testing.T) {
	brain := readsBrain(t)
	read(brain, "s1", "alpha", Claude)
	if err := SessionEnd(context.Background(), Input{SessionID: "s1"}, Env{Agent: Claude, Brain: brain}); err != nil {
		t.Fatal(err)
	}
	sink := &readsSink{}
	SessionEnd(context.Background(), Input{SessionID: "s2"}, Env{Agent: Claude, Brain: brain, Reads: sink})
	if len(sink.got) != 1 || sink.got[0].Path != "projects/shop/alpha.md" {
		t.Errorf("the read kept without a store did not go later: %+v", sink.got)
	}
}

func TestOpenCodeKeepsWhatItCountedAcrossTurns(t *testing.T) {
	brain := readsBrain(t)
	sink := &readsSink{}
	end := func() {
		t.Helper()
		if err := SessionEnd(context.Background(), Input{SessionID: "oc"}, Env{Agent: OpenCode, Brain: brain, Reads: sink}); err != nil {
			t.Fatal(err)
		}
	}
	read(brain, "oc", "alpha", OpenCode)
	end()
	search := Input{SessionID: "oc", ToolName: "Grep"}
	search.ToolInput.Path = filepath.Join(brain, "projects")
	NoteRead(search, Env{Agent: OpenCode, Brain: brain})
	end()
	read(brain, "oc", "alpha", OpenCode)
	read(brain, "oc", "beta", OpenCode)
	end()
	if len(sink.got) != 2 {
		t.Fatalf("each note once in the session, whatever the turn: %+v", sink.got)
	}
	if b := sink.got[1]; b.Path != "projects/shop/beta.md" || b.Via != ViaSearch {
		t.Errorf("a read after a search of an earlier turn: %+v", b)
	}
}

func TestANoteTheIndexListsCountsAsReachedByTheIndex(t *testing.T) {
	brain := readsBrain(t)
	for index, want := range map[string]bool{
		"## Pitfalls\n- alpha — d\n- beta-two — d\n": true,
		"- [Alpha](alpha.md) — d\n":                  true,
		"- alphabet — d\n- see alpha later\n":        false,
	} {
		os.WriteFile(filepath.Join(brain, "projects", "shop", "MEMORY.md"), []byte(index), 0o644)
		if got := indexed(brain, "projects/shop/alpha.md"); got != want {
			t.Errorf("index %q lists alpha: %v, want %v", index, got, want)
		}
	}
	// The index shelfindex writes lists its core, the preferences, and not the notes on its map.
	pref, pit := note.New("alpha", "d", note.Preference, "project:shop", "B.\n"), note.New("alpha", "d", note.Pitfall, "project:shop", "B.\n")
	for n, want := range map[*note.Note]bool{pref: true, pit: false} {
		index := shelfindex.Build(shelfindex.WithMap("", "## Map\n- **alpha** (1 note): what alpha says"), []shelfindex.Entry{{File: "alpha.md", Note: n}}, 0)
		os.WriteFile(filepath.Join(brain, "projects", "shop", "MEMORY.md"), []byte(index), 0o644)
		if got := indexed(brain, "projects/shop/alpha.md"); got != want {
			t.Errorf("index %q lists alpha: %v, want %v", index, got, want)
		}
	}
	os.WriteFile(filepath.Join(brain, "projects", "shop", "MEMORY.md"), []byte("## Pitfalls\n- alpha — d\n"), 0o644)
	sink := &readsSink{}
	read(brain, "s1", "alpha", Claude)
	SessionEnd(context.Background(), Input{SessionID: "s1"}, Env{Agent: Claude, Brain: brain, Reads: sink})
	if len(sink.got) != 1 || sink.got[0].Via != ViaIndex {
		t.Errorf("a note of the index shelfindex writes: %+v", sink.got)
	}
}

// slowSink keeps what it is sent, taking its time, as a server far away does.
type slowSink struct {
	mu  sync.Mutex
	got []Read
}

func (s *slowSink) NoteReads(_ context.Context, reads []Read) error {
	time.Sleep(30 * time.Millisecond)
	s.mu.Lock()
	defer s.mu.Unlock()
	s.got = append(s.got, reads...)
	return nil
}

func TestTwoEndsAtOnceSendEachReadOnce(t *testing.T) {
	brain := readsBrain(t)
	sink := &slowSink{}
	read(brain, "a", "alpha", Claude)
	read(brain, "b", "beta", OpenCode)
	var wg sync.WaitGroup
	for _, end := range []struct {
		session string
		agent   Agent
	}{{"a", Claude}, {"b", OpenCode}, {"c", Claude}} {
		wg.Add(1)
		go func() {
			defer wg.Done()
			SessionEnd(context.Background(), Input{SessionID: end.session}, Env{Agent: end.agent, Brain: brain, Reads: sink})
		}()
	}
	wg.Wait()
	if len(sink.got) != 2 {
		t.Errorf("three ends at once sent %d reads, want the two once each: %+v", len(sink.got), sink.got)
	}
	if _, err := os.Stat(filepath.Join(brain, product.StateDir, "reads", ".lock")); err == nil {
		t.Error("the lock stays after the ends")
	}
}

func TestAnEndTakesTheLockADeadEndLeft(t *testing.T) {
	brain := readsBrain(t)
	lock := filepath.Join(brain, product.StateDir, "reads", ".lock")
	os.MkdirAll(filepath.Dir(lock), 0o755)
	os.WriteFile(lock, nil, 0o644)
	old := time.Now().Add(-2 * readsStale)
	os.Chtimes(lock, old, old)
	sink := &readsSink{}
	read(brain, "s1", "alpha", Claude)
	SessionEnd(context.Background(), Input{SessionID: "s1"}, Env{Agent: Claude, Brain: brain, Reads: sink})
	if len(sink.got) != 1 {
		t.Errorf("the read did not go past a stale lock: %+v", sink.got)
	}
}
