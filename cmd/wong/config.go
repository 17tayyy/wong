package main

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"

	"go.yaml.in/yaml/v3"

	"github.com/17tayyy/wong/memory/note"
	"github.com/17tayyy/wong/memory/product"
)

// settings are what this machine's config.yaml sets; what it leaves out keeps its default.
type settings struct {
	Injection struct {
		Orders   *bool    `yaml:"orders"`
		Patterns []string `yaml:"patterns"`
	} `yaml:"injection"`
}

// settingsPath is the file in WONG_CONFIG, or config.yaml in wong's configuration folder, "" on a machine without one.
func settingsPath() string {
	if path := os.Getenv("WONG_CONFIG"); path != "" {
		return path
	}
	dir, err := os.UserConfigDir()
	if err != nil {
		return ""
	}
	return filepath.Join(dir, product.ConfigDir, "config.yaml")
}

// noteRules reads how this machine checks the notes for orders to the agent; with an error, the rules are the default ones.
func noteRules() (note.Rules, error) {
	path := settingsPath()
	data, err := os.ReadFile(path)
	if path == "" || errors.Is(err, fs.ErrNotExist) {
		return note.Rules{}, nil
	}
	if err != nil {
		return note.Rules{}, err
	}
	var s settings
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	if err := dec.Decode(&s); err != nil && !errors.Is(err, io.EOF) {
		return note.Rules{}, fmt.Errorf("%s: %w", path, err)
	}
	rules, err := note.CompileRules(s.Injection.Orders != nil && !*s.Injection.Orders, s.Injection.Patterns)
	if err != nil {
		return note.Rules{}, fmt.Errorf("%s: %w", path, err)
	}
	return rules, nil
}
