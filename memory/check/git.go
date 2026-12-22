package check

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
)

type repo struct {
	dir string
	// atRef says the repo's files are those of a ref, such as origin/HEAD, rather than its working tree's.
	atRef   bool
	tracked []string
	deleted map[string]deletion
	remote  map[string]bool
	release struct {
		name string
		when time.Time
	}
	head struct {
		branch, sha, full string
		when              time.Time
	}
	// origin is what the repo's origin has, once asked.
	origin struct {
		asked bool
		refs  map[string]string
		err   error
	}
}

type deletion struct {
	commit string
	when   time.Time
}

func openRepo(dir, ref string) (*repo, error) {
	r := &repo{dir: dir, atRef: ref != "", deleted: map[string]deletion{}, remote: map[string]bool{}}
	out, err := git(dir, "", "ls-files", "-z")
	if ref != "" {
		out, err = git(dir, "", "ls-tree", "-r", "-z", "--name-only", ref)
	}
	if err != nil {
		return nil, err
	}
	if out != "" {
		r.tracked = strings.Split(strings.TrimSuffix(out, "\x00"), "\x00")
	}
	out, err = git(dir, "", "log", "--all", "--no-renames", "--diff-filter=D", "--name-only", "--format=%x00%h %ct")
	if err != nil {
		return nil, err
	}
	for _, block := range strings.Split(out, "\x00")[1:] {
		head, paths, _ := strings.Cut(block, "\n")
		commit, unix, _ := strings.Cut(head, " ")
		seconds, err := strconv.ParseInt(unix, 10, 64)
		if err != nil {
			return nil, fmt.Errorf("git log in %s: unexpected line %q", dir, head)
		}
		for _, p := range strings.Split(paths, "\n") {
			if p = strings.TrimSpace(p); p == "" {
				continue
			}
			if _, seen := r.deleted[p]; !seen {
				r.deleted[p] = deletion{commit, time.Unix(seconds, 0)}
			}
		}
	}
	out, err = git(dir, "", "rev-list", "--remotes")
	if err != nil {
		return nil, err
	}
	for _, sha := range strings.Fields(out) {
		r.remote[sha] = true
	}
	r.readDeploys()
	return r, nil
}

// readDeploys reads the repo's newest version tag and the last commit of its main branch on the remote.
func (r *repo) readDeploys() {
	if out, err := git(r.dir, "", "for-each-ref", "--sort=-creatordate", "--count=1", "--format=%(refname:short) %(creatordate:unix)", "refs/tags/v*"); err == nil {
		if name, unix, ok := strings.Cut(strings.TrimSpace(out), " "); ok {
			if seconds, err := strconv.ParseInt(unix, 10, 64); err == nil {
				r.release.name, r.release.when = name, time.Unix(seconds, 0)
			}
		}
	}
	for _, ref := range []string{"origin/HEAD", "origin/main", "origin/master"} {
		out, err := git(r.dir, "", "log", "-1", "--format=%H %ct", ref)
		sha, unix, ok := strings.Cut(strings.TrimSpace(out), " ")
		seconds, perr := strconv.ParseInt(unix, 10, 64)
		if err != nil || !ok || perr != nil {
			continue
		}
		branch := ref
		if ref == "origin/HEAD" {
			if b, err := git(r.dir, "", "rev-parse", "--abbrev-ref", ref); err == nil {
				branch = strings.TrimSpace(b)
			}
		}
		r.head.full = sha
		r.head.branch, r.head.sha, r.head.when = strings.TrimPrefix(branch, "origin/"), sha[:min(len(sha), 7)], time.Unix(seconds, 0)
		break
	}
}

func (r *repo) rel(path string) (string, bool) {
	if filepath.IsAbs(path) {
		rel, err := filepath.Rel(r.dir, path)
		if err != nil || rel == ".." || strings.HasPrefix(rel, "../") {
			return "", false
		}
		return rel, true
	}
	return strings.TrimPrefix(path, filepath.Base(r.dir)+"/"), true
}

func (r *repo) has(path string) bool {
	rel, ok := r.rel(path)
	if !ok {
		return false
	}
	if slices.ContainsFunc(r.tracked, func(p string) bool { return sameFile(p, rel) }) {
		return true
	}
	if r.atRef {
		dir := strings.TrimSuffix(rel, "/") + "/"
		return slices.ContainsFunc(r.tracked, func(p string) bool { return strings.HasPrefix(p, dir) })
	}
	_, err := os.Stat(filepath.Join(r.dir, rel))
	return err == nil
}

func (r *repo) deletedAt(path string) (deletion, bool) {
	rel, ok := r.rel(path)
	if !ok {
		return deletion{}, false
	}
	var found deletion
	for p, d := range r.deleted {
		if sameFile(p, rel) && (d.when.After(found.when) || d.when.Equal(found.when) && d.commit > found.commit) {
			found = d
		}
	}
	return found, found.commit != ""
}

// commits maps each of shas that names a commit in this repo to its full hash.
func (r *repo) commits(shas []string) (map[string]string, error) {
	full := map[string]string{}
	if len(shas) == 0 {
		return full, nil
	}
	var in strings.Builder
	for _, s := range shas {
		in.WriteString(s + "^{commit}\n")
	}
	out, err := git(r.dir, in.String(), "cat-file", "--batch-check=%(objectname)")
	if err != nil {
		return nil, err
	}
	for i, line := range strings.Split(strings.TrimSuffix(out, "\n"), "\n") {
		if i < len(shas) && !strings.Contains(line, " ") {
			full[shas[i]] = line
		}
	}
	return full, nil
}

func sameFile(tracked, rel string) bool {
	return tracked == rel || strings.HasSuffix(tracked, "/"+rel)
}

func git(dir, stdin string, args ...string) (string, error) {
	cmd := exec.Command("git", append([]string{"-C", dir, "-c", "core.quotePath=false"}, args...)...)
	if stdin != "" {
		cmd.Stdin = strings.NewReader(stdin)
	}
	out, err := cmd.Output()
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		return "", fmt.Errorf("git %s in %s: %s", args[0], dir, strings.TrimSpace(string(exit.Stderr)))
	}
	return string(out), err
}

// remoteWait is how long a repo's remote has to answer.
const remoteWait = 5 * time.Second

// originRefs are the version tags and the main branch the repo's origin has now, by name, asked once; none when it has
// no origin.
func (r *repo) originRefs(ctx context.Context) (map[string]string, error) {
	if !r.origin.asked {
		r.origin.asked = true
		r.origin.refs, r.origin.err = lsRemote(ctx, r.dir, "HEAD", "refs/heads/"+r.head.branch, "refs/tags/v*")
	}
	return r.origin.refs, r.origin.err
}

// lsRemote lists the refs of a repo's origin that match the patterns, by name, with the commit or tag each is at; none
// when it has no origin. Git asks the user for no password, in the terminal or in a window: an empty GIT_ASKPASS goes
// before core.askPass and SSH_ASKPASS, and runs nothing.
func lsRemote(ctx context.Context, dir string, patterns ...string) (map[string]string, error) {
	if _, err := git(dir, "", "remote", "get-url", "origin"); err != nil {
		return nil, nil
	}
	ctx, stop := context.WithTimeout(ctx, remoteWait)
	defer stop()
	cmd := exec.CommandContext(ctx, "git", append([]string{"-C", dir, "ls-remote", "origin"}, patterns...)...)
	cmd.WaitDelay = time.Second
	cmd.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0", "GIT_ASKPASS=", "SSH_ASKPASS_REQUIRE=never", "GCM_INTERACTIVE=never")
	if _, err := git(dir, "", "config", "core.sshCommand"); err != nil && os.Getenv("GIT_SSH_COMMAND")+os.Getenv("GIT_SSH") == "" {
		cmd.Env = append(cmd.Env, "GIT_SSH_COMMAND=ssh -oBatchMode=yes")
	}
	out, err := cmd.Output()
	var exit *exec.ExitError
	switch {
	case ctx.Err() != nil:
		return nil, errors.New("it took too long to answer")
	case errors.As(err, &exit):
		why, _, _ := strings.Cut(strings.TrimSpace(string(exit.Stderr)), "\n")
		return nil, errors.New(strings.TrimSpace(why))
	case err != nil && !errors.Is(err, exec.ErrWaitDelay):
		return nil, err
	}
	refs := map[string]string{}
	for _, line := range strings.Split(string(out), "\n") {
		if sha, ref, ok := strings.Cut(line, "\t"); ok {
			refs[ref] = sha
		}
	}
	return refs, nil
}
