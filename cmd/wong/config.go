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

	"github.com/17tayyy/wong/memory/hook"
	"github.com/17tayyy/wong/memory/note"
	"github.com/17tayyy/wong/memory/product"
)

// settings are what this machine's config.yaml sets; what it leaves out keeps its default.
type settings struct {
	Injection struct {
		Orders   *bool    `yaml:"orders"`
		Patterns []string `yaml:"patterns"`
	} `yaml:"injection"`
	Save struct {
		Ask *bool `yaml:"ask"`
	} `yaml:"save"`
	Librarian struct {
		// Daily runs a pass, once a day, as a session of Claude Code starts.
		Daily bool   `yaml:"daily"`
		Model string `yaml:"model"`
		Max   int    `yaml:"max"`
	} `yaml:"librarian"`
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

// readSettings reads the file in settingsPath, and is empty without one.
func readSettings() (settings, error) {
	path := settingsPath()
	data, err := os.ReadFile(path)
	if path == "" || errors.Is(err, fs.ErrNotExist) {
		return settings{}, nil
	}
	if err != nil {
		return settings{}, err
	}
	var s settings
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	if err := dec.Decode(&s); err != nil && !errors.Is(err, io.EOF) {
		return settings{}, fmt.Errorf("%s: %w", path, err)
	}
	return s, nil
}

// saveAsk is when this machine asks a session to save what it learned: never when turned off, or when the settings cannot be read.
func saveAsk() hook.SaveAsk {
	s, err := readSettings()
	if err != nil || (s.Save.Ask != nil && !*s.Save.Ask) {
		return hook.SaveAsk{}
	}
	return hook.SaveAsk{Files: 5, Notes: 3}
}

// noteRules reads how this machine checks the notes for orders to the agent; with an error, the rules are the default ones.
func noteRules() (note.Rules, error) {
	path := settingsPath()
	s, err := readSettings()
	if err != nil {
		return note.Rules{}, err
	}
	rules, err := note.CompileRules(s.Injection.Orders != nil && !*s.Injection.Orders, s.Injection.Patterns)
	if err != nil {
		return note.Rules{}, fmt.Errorf("%s: %w", path, err)
	}
	return rules, nil
}
