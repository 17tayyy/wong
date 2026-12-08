package remote

import (
	"errors"
	"path"
	"slices"
	"strings"
	"time"

	"github.com/17tayyy/wong/memory/hook"
	"github.com/17tayyy/wong/memory/noteuse"
	"github.com/17tayyy/wong/memory/product"
	"github.com/17tayyy/wong/memory/search"
)

// How the notes' use weighs: each read weighs half every HalfLifeWeeks weeks, the search moves a note by its utility at
// most SearchWeight of its score, and each shelf's MEMORY.md lists at most MostRead of the notes the sessions read most.
const (
	HalfLifeWeeks = 8
	SearchWeight  = 0.2
	MostRead      = 50
)

// ErrSealedReads refuses the reads of a sealed brain: a read names its note, which the server of a sealed brain never learns.
var ErrSealedReads = errors.New("this brain is end-to-end encrypted: the notes its sessions read stay on the machines that hold its key")

const readsSchema = `
CREATE TABLE IF NOT EXISTS reads (
	seq      INTEGER PRIMARY KEY AUTOINCREMENT,
	path     TEXT NOT NULL,
	at       TEXT NOT NULL,
	via      TEXT NOT NULL,
	prompted INTEGER NOT NULL DEFAULT 0,
	machine  TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS reads_at ON reads(at);`

// AddReads keeps the notes of the brain a machine's sessions read, those that are of a note by a way a note reaches a
// session, and forgets the reads that no longer weigh. It says how many it kept. A sealed brain keeps none.
func (s *Store) AddReads(machine string, reads []hook.Read) (int, error) {
	sealed, err := s.Sealed()
	if err != nil {
		return 0, err
	}
	if sealed {
		return 0, ErrSealedReads
	}
	tx, err := s.db.Begin()
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	now := time.Now().UTC()
	kept := 0
	for _, r := range reads {
		if !r.Valid() {
			continue
		}
		at := r.At.UTC()
		if at.IsZero() || at.After(now) {
			at = now
		}
		if _, err := tx.Exec(`INSERT INTO reads (path, at, via, prompted, machine) VALUES (?, ?, ?, ?, ?)`,
			r.Path, at.Format(time.RFC3339Nano), r.Via, r.Prompted, machine); err != nil {
			return 0, err
		}
		kept++
	}
	if _, err := tx.Exec(`DELETE FROM reads WHERE at < ?`, noteuse.Since(now, HalfLifeWeeks).Format(time.RFC3339Nano)); err != nil {
		return 0, err
	}
	return kept, tx.Commit()
}

// Reads are the notes the sessions read since a time, the oldest first.
func (s *Store) Reads(since time.Time) ([]noteuse.Read, error) {
	rows, err := s.db.Query(`SELECT path, at FROM reads WHERE at >= ? ORDER BY at, seq`, since.UTC().Format(time.RFC3339Nano))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []noteuse.Read
	for rows.Next() {
		var r noteuse.Read
		var at string
		if err := rows.Scan(&r.Path, &at); err != nil {
			return nil, err
		}
		r.At, _ = time.Parse(time.RFC3339Nano, at)
		out = append(out, r)
	}
	return out, rows.Err()
}

// NoteUse is the utility of every note the sessions read, by path in the brain, as of now.
func (s *Store) NoteUse(now time.Time) (map[string]*noteuse.Utility, error) {
	reads, err := s.Reads(noteuse.Since(now, HalfLifeWeeks))
	if err != nil {
		return nil, err
	}
	return noteuse.Of(nil, reads, now, HalfLifeWeeks), nil
}

// NoteUtility is the utility of the notes, for a machine's search to move them by. A sealed brain has none to give.
func (s *Store) NoteUtility(now time.Time) (search.Utilities, error) {
	sealed, err := s.Sealed()
	if err != nil {
		return search.Utilities{}, err
	}
	if sealed {
		return search.Utilities{}, ErrSealedReads
	}
	of, err := s.NoteUse(now)
	if err != nil {
		return search.Utilities{}, err
	}
	return noteuse.Utilities(of, SearchWeight), nil
}

// ReadFolders are the folders of the shelves whose notes these reads are of.
func ReadFolders(reads []hook.Read) []string {
	var out []string
	for _, r := range reads {
		if r.Valid() && !slices.Contains(out, path.Dir(r.Path)) {
			out = append(out, path.Dir(r.Path))
		}
	}
	slices.Sort(out)
	return out
}

// OrderIndexes writes the MEMORY.md of each of these folders, or of every shelf for none, with its notes ordered by
// how the sessions read them: its core by utility and the notes they read most listed after it. Only an index written
// from its notes changes, and only when the order does. A sealed brain's server cannot read the notes, so it orders none.
func (s *Store) OrderIndexes(folders []string) error {
	sealed, err := s.Sealed()
	if err != nil || sealed {
		return err
	}
	b, err := s.Brain()
	if err != nil {
		return err
	}
	if folders == nil {
		for p := range b.Files {
			if _, ok := NoteProject(p); ok && !slices.Contains(folders, path.Dir(p)) {
				folders = append(folders, path.Dir(p))
			}
		}
		slices.Sort(folders)
	}
	of, err := s.NoteUse(time.Now())
	if err != nil {
		return err
	}
	figure := func(key func(*noteuse.Utility) float64) func(string) float64 {
		return func(p string) float64 {
			if u := of[p]; u != nil {
				return key(u)
			}
			return 0
		}
	}
	score, read := figure(func(u *noteuse.Utility) float64 { return u.Score }), figure(func(u *noteuse.Utility) float64 { return u.Read })
	var ups []Upload
	for _, folder := range folders {
		cur, ok := b.Files[folder+"/MEMORY.md"]
		if !ok || !fromNotes(string(cur.Content)) || !(folder == "me" || strings.HasPrefix(folder, "projects/") && strings.Count(folder, "/") == 1) {
			continue
		}
		text, _, _ := noteuse.OrderIndex(string(cur.Content), folder, b.shelfEntries(folder, nil), score, read, MostRead, 0)
		if text != string(cur.Content) {
			ups = append(ups, upload(folder+"/MEMORY.md", cur.Sha, []byte(text)))
		}
	}
	if len(ups) == 0 {
		return nil
	}
	return s.commit(product.Name, NewOp("order"), ups)
}
