package local

import (
	"context"
	"os"
	"path/filepath"
	"time"

	"github.com/17tayyy/wong/internal/remote"
	brainfs "github.com/17tayyy/wong/memory/brain"
	"github.com/17tayyy/wong/memory/hook"
	"github.com/17tayyy/wong/memory/search"
)

// Reads keeps the notes the sessions of a sealed brain read in the store of its decrypted copy on this machine, which
// the brain's server never sees: the copy this machine serves orders each shelf's index by them as it syncs, and lists
// them in its dashboard.
type Reads struct {
	// Brain is the brain's folder.
	Brain string
}

var _ remote.Keeper = Reads{}

func (r Reads) open() (*remote.Store, error) {
	if err := os.MkdirAll(filepath.Join(r.Brain, ".wong"), 0o700); err != nil {
		return nil, err
	}
	if err := brainfs.IgnoreState(r.Brain, "local*"); err != nil {
		return nil, err
	}
	return remote.Open(filepath.Join(r.Brain, dbPath))
}

// NoteReads keeps the reads in the copy's store, by this machine's name.
func (r Reads) NoteReads(_ context.Context, reads []hook.Read) error {
	st, err := r.open()
	if err != nil {
		return err
	}
	defer st.Close()
	name, _ := os.Hostname()
	if name == "" {
		name = "this machine"
	}
	_, err = st.AddReads(name, reads)
	return err
}

// NoteUtility is how the notes serve, by the reads the copy's store keeps.
func (r Reads) NoteUtility(_ context.Context) (search.Utilities, error) {
	st, err := r.open()
	if err != nil {
		return search.Utilities{}, err
	}
	defer st.Close()
	return st.NoteUtility(time.Now())
}
