package hook

import (
	"fmt"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/17tayyy/wong/memory"
	"github.com/17tayyy/wong/memory/check"
	"github.com/17tayyy/wong/memory/graph"
	"github.com/17tayyy/wong/memory/note"
	"github.com/17tayyy/wong/memory/product"
)

// NoteWritten answers PostToolUse on files of the brain with what the brain's tool needs to check them and sync them, for the agent to fix at once.
func NoteWritten(in Input, env Env) string {
	if env.Brain == "" {
		return answer(env.Agent, "PostToolUse", "")
	}
	files, created := touched(in, env, false)
	var reasons []string
	for _, file := range files {
		if reason := noteFixes(file, created[file], env); reason != "" {
			reasons = append(reasons, reason)
		}
	}
	return answer(env.Agent, "PostToolUse", strings.Join(reasons, "\n"))
}

// noteFixes says what a file of the brain lacks for the brain's tool to check it and sync it, or "" when it lacks nothing.
func noteFixes(file string, created bool, env Env) string {
	rel, err := filepath.Rel(filepath.Clean(env.Brain), filepath.Clean(file))
	rel = filepath.ToSlash(rel)
	if err != nil || !memory.Synced(rel) {
		return ""
	}
	data, err := os.ReadFile(file)
	if err != nil {
		return ""
	}
	var fixes []string
	kept, err := memory.Kept(rel, data)
	if err != nil {
		fixes = append(fixes, err.Error())
	}
	if leak := memory.Leaks(rel, data); leak != "" && !kept {
		fixes = append(fixes, product.Name+" will not send this file to its server while "+leak)
	}
	if why := memory.Unfit(rel, data, env.Rules); why != "" {
		fixes = append(fixes, why+"; and tell the user so, with this reason")
	}
	if project, scope, ok := shelfOf(rel); ok {
		if n, err := note.Parse(data); err != nil {
			fixes = append(fixes, fmt.Sprintf("its frontmatter does not parse (%v), so %s leaves it out", err, product.Name))
		} else {
			fixes = append(fixes, lint(n, rel, scope, project, created, env)...)
		}
	}
	if len(fixes) == 0 {
		return ""
	}
	return fmt.Sprintf("%[1]s: %[2]s is saved, but needs this so %[1]s can check it and sync it. Fix it now, in one edit; these fields go at the top level "+
		"of the frontmatter, beside name and description, not under metadata:\n- %[3]s\n", product.Name, rel, strings.Join(fixes, "\n- "))
}

// shelfOf returns the project and scope of a note on a shelf, me or a project's folder, and false for any other file.
func shelfOf(rel string) (string, string, bool) {
	if path.Ext(rel) != ".md" || path.Base(rel) == "MEMORY.md" {
		return "", "", false
	}
	shelf := path.Dir(rel)
	if shelf == "me" {
		return "", "global", true
	}
	project, ok := strings.CutPrefix(shelf, "projects/")
	if !ok || strings.Contains(project, "/") {
		return "", "", false
	}
	return project, "project:" + project, true
}

// lint lists what a note lacks or gets wrong in the brain's format, checked against the rest of the brain.
func lint(n *note.Note, rel, scope, project string, created bool, env Env) []string {
	var fixes []string
	if n.Kind == "" {
		fix := "add `kind`: " + note.KindNames
		if k := note.KindOf(n.ClaudeType()); k != "" {
			fix += fmt.Sprintf(" (its metadata.type says %s)", k)
		}
		fixes = append(fixes, fix)
	}
	if n.Scope != scope {
		fixes = append(fixes, fmt.Sprintf("set `scope: %s`", scope))
	}
	if err := note.CheckPending(n.Pending); err != nil {
		fixes = append(fixes, err.Error())
	}
	if note.Cited(n.Kind) && len(n.Sources) == 0 {
		fix := fmt.Sprintf("add `sources`: a %[1]s needs what it relies on, so %[2]s notices when it stops being true", n.Kind, product.Name)
		if product.ServerNeedsSources {
			fix += fmt.Sprintf("; %s's server does not take a new one without them", product.Name)
		}
		fixes = append(fixes, fix)
	}
	if says := note.State(n); says != "" {
		fixes = append(fixes, fmt.Sprintf("it reads as how work stands (%s), with no sources: that lives in the issue tracker, git and %s, not in "+
			"the brain. Keep only what outlasts it, as a pitfall or a decision with its sources, or delete the note", says, product.Name))
	}
	g, err := graph.Load(env.Brain)
	if err != nil {
		return fixes
	}
	others := graph.New(slices.DeleteFunc(slices.Clone(g.Notes), func(o graph.Note) bool { return o.Path == rel }))
	if len(n.Tags) == 0 {
		fix := "add a few `tags` for what it is about"
		if used := others.TagList(20); len(used) > 0 {
			fix += ", reusing those in use: " + strings.Join(used, ", ")
		}
		fixes = append(fixes, fix)
	} else if tags, err := others.CheckTags(n.Tags); err != nil {
		fixes = append(fixes, err.Error())
	} else if !slices.Equal(tags, n.Tags) {
		fixes = append(fixes, "write the tags as ["+strings.Join(tags, ", ")+"]")
	}
	fixes = append(fixes, g.Missing(n.Description+"\n"+n.Body, "")...)
	fixes = append(fixes, g.UnknownSupersedes(n)...)
	if created {
		for _, o := range g.Similar(graph.Note{Path: rel, Note: n}) {
			fixes = append(fixes, fmt.Sprintf("%s (%s) seems to cover the same subject: if it does, add what is new to it and delete this one", o.Path, o.Description))
		}
	}
	var declared []string
	for _, o := range g.Notes {
		declared = append(declared, o.Sources...)
	}
	if sources := check.Undeclared(n, env.Repos[project], env.Home, check.KnownTeams(env.Brain, declared)); len(sources) > 0 {
		fixes = append(fixes, "declare what it cites in `sources`, so "+product.Name+" notices when it changes: "+strings.Join(sources, ", "))
	}
	return fixes
}
