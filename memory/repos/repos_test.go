package repos

import (
	"path/filepath"
	"slices"
	"testing"

	"github.com/17tayyy/wong/memory/product"
)

func TestLoadDefaultStartsFromWongsRegistry(t *testing.T) {
	cfg := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", cfg)
	wong := Registry{}
	wong.Add("acme", "/home/dev/acme/acme-api")
	if err := wong.Save(filepath.Join(cfg, "wong", "repos.yaml")); err != nil {
		t.Fatal(err)
	}
	r, path, err := LoadDefault()
	if err != nil || path != filepath.Join(cfg, product.ConfigDir, "repos.yaml") || !slices.Equal(r["acme"], []string{"/home/dev/acme/acme-api"}) {
		t.Fatalf("LoadDefault() = %v, %s, %v", r, path, err)
	}
	mine := Registry{}
	mine.Add("tools", "/home/dev/tools")
	if err := mine.Save(path); err != nil {
		t.Fatal(err)
	}
	if r, _, _ := LoadDefault(); len(r) != 1 || r["acme"] != nil {
		t.Errorf("the own registry = %v", r)
	}
}

func TestLoadMissingFileIsEmpty(t *testing.T) {
	r, err := Load(filepath.Join(t.TempDir(), "repos.yaml"))
	if err != nil || len(r) != 0 {
		t.Errorf("Load() = %v, %v", r, err)
	}
}

func TestSaveAndLoad(t *testing.T) {
	path := filepath.Join(t.TempDir(), "wong", "repos.yaml")
	r := Registry{}
	r.Add("acme", "/home/dev/acme/acme-web")
	r.Add("acme", "/home/dev/acme/acme-api")
	r.Add("acme", "/home/dev/acme/acme-web")
	r.Add("side-project", "/home/dev/side-project")
	if err := r.Save(path); err != nil {
		t.Fatal(err)
	}

	got, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"/home/dev/acme/acme-api", "/home/dev/acme/acme-web"}; !slices.Equal(got["acme"], want) {
		t.Errorf("acme = %v", got["acme"])
	}
	if !slices.Equal(got["side-project"], []string{"/home/dev/side-project"}) {
		t.Errorf("side-project = %v", got["side-project"])
	}
}
