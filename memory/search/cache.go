package search

import (
	"bytes"
	"encoding/gob"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/17tayyy/wong/memory/brain"
	"github.com/17tayyy/wong/memory/note"
	"github.com/17tayyy/wong/memory/product"
)

// Entry is a note of a folder of the brain on disk as the search keeps it between runs: what the hooks show of it and
// its words, without its body.
type Entry struct {
	File        string
	Size        int64
	Modified    int64
	Broken      bool
	Name        string
	Description string
	Kind        note.Kind
	Supersedes  []string
	Doc         Doc
}

// Note is the note an entry keeps, without its body, tags or keys, which only its words keep.
func (e Entry) Note() *note.Note {
	return &note.Note{Name: e.Name, Description: e.Description, Kind: e.Kind, Supersedes: e.Supersedes,
		Sources: e.Doc.Sources, AppliesTo: e.Doc.AppliesTo}
}

// cacheVersion changes when what Entry keeps, or how Words reads a text, does, so that an older cache is read again.
const cacheVersion = 2

type cache struct {
	Version int
	Entries []Entry
}

// CacheDir is where the brain keeps the search's cache of each folder, in its own state, out of the brain's git.
func CacheDir(brainDir string) string { return filepath.Join(brainDir, product.StateDir, "search") }

// Folder is the notes of a folder of the brain on disk, such as projects/<id>, but its index and those whose
// frontmatter does not parse, by file name. It reads only the notes that changed since it last did, and keeps the
// rest in the brain's state folder, under search/, so that a hook on every message does not read and parse the whole folder.
func Folder(brainDir, folder string) ([]Entry, error) {
	dir := filepath.Join(brainDir, folder)
	files, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	path := filepath.Join(CacheDir(brainDir), strings.ReplaceAll(filepath.ToSlash(folder), "/", "~")+".gob")
	var old cache
	if data, err := os.ReadFile(path); err == nil {
		if gob.NewDecoder(bytes.NewReader(data)).Decode(&old) != nil || old.Version != cacheVersion {
			old = cache{}
		}
	}
	known := map[string]Entry{}
	for _, e := range old.Entries {
		known[e.File] = e
	}
	fresh := cache{Version: cacheVersion}
	changed := false
	for _, f := range files {
		name := f.Name()
		if f.IsDir() || !strings.HasSuffix(name, ".md") || name == "MEMORY.md" {
			continue
		}
		info, err := f.Info()
		if err != nil {
			continue
		}
		e, ok := known[name]
		if !ok || e.Size != info.Size() || e.Modified != info.ModTime().UnixNano() {
			changed = true
			e = read(filepath.Join(dir, name))
			e.File, e.Size, e.Modified = name, info.Size(), info.ModTime().UnixNano()
		}
		fresh.Entries = append(fresh.Entries, e)
	}
	if (changed || len(fresh.Entries) != len(old.Entries)) && brain.IgnoreState(brainDir, "search/") == nil {
		save(path, fresh)
	}
	return slices.DeleteFunc(fresh.Entries, func(e Entry) bool { return e.Broken }), nil
}

func read(path string) Entry {
	data, err := os.ReadFile(path)
	if err != nil {
		return Entry{Broken: true}
	}
	n, err := note.Parse(data)
	if err != nil {
		return Entry{Broken: true}
	}
	if n.Name == "" {
		n.Name = strings.TrimSuffix(filepath.Base(path), ".md")
	}
	return Entry{Name: n.Name, Description: n.Description, Kind: n.Kind, Supersedes: n.Supersedes, Doc: FileDoc(n, path)}
}

func save(path string, c cache) {
	var buf bytes.Buffer
	if gob.NewEncoder(&buf).Encode(c) != nil || os.MkdirAll(filepath.Dir(path), 0o755) != nil {
		return
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".tmp-*")
	if err != nil {
		return
	}
	_, err = tmp.Write(buf.Bytes())
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err != nil || os.Rename(tmp.Name(), path) != nil {
		os.Remove(tmp.Name())
	}
}
