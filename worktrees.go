package agentsessions

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

const worktreeListTimeout = 10 * time.Second

// listWorktrees returns the trusted working tree paths of the git clone
// containing dir (main worktree first, linked worktrees after). It uses
// read-only git plumbing with prompts and system config disabled.
func listWorktrees(ctx context.Context, dir string) ([]string, error) {
	abs, err := filepath.Abs(dir)
	if err != nil {
		return nil, err
	}
	common, err := gitCommonDir(ctx, abs)
	if err != nil {
		return nil, err
	}
	env := gitReadEnv(common)
	out, stderr, err := runGit(ctx, common, env, "worktree", "list", "--porcelain", "-z")
	sep := "\x00"
	if err != nil && strings.Contains(stderr, "unknown switch `z'") {
		out, _, err = runGit(ctx, common, env, "worktree", "list", "--porcelain")
		sep = "\n"
	}
	if err != nil {
		return nil, err
	}
	return parseWorktreePaths(out, sep, common), nil
}

func gitCommonDir(ctx context.Context, absDir string) (string, error) {
	out, _, err := runGit(ctx, absDir, gitUserEnv(), "rev-parse", "--git-common-dir")
	if err != nil {
		return "", err
	}
	common := strings.TrimRight(string(out), "\r\n")
	if common == "" {
		return "", errors.New("git named no repository directory")
	}
	common = filepath.FromSlash(common)
	if !filepath.IsAbs(common) {
		common = filepath.Join(absDir, common)
	}
	return filepath.Clean(common), nil
}

func runGit(ctx context.Context, dir string, env []string, args ...string) (stdout []byte, stderr string, err error) {
	tctx, cancel := context.WithTimeout(ctx, worktreeListTimeout)
	defer cancel()
	cmd := exec.CommandContext(tctx, "git", args...)
	cmd.Dir = dir
	cmd.Env = env
	var outBuf, errBuf bytes.Buffer
	cmd.Stdout = &outBuf
	cmd.Stderr = &errBuf
	err = cmd.Run()
	return outBuf.Bytes(), errBuf.String(), err
}

func gitUserEnv() []string {
	env := make([]string, 0, len(os.Environ())+1)
	for _, entry := range os.Environ() {
		if strings.HasPrefix(entry, "GIT_TERMINAL_PROMPT=") {
			continue
		}
		env = append(env, entry)
	}
	return append(env, "GIT_TERMINAL_PROMPT=0")
}

func gitReadEnv(gitDir string) []string {
	env := make([]string, 0, len(os.Environ())+4)
	for _, entry := range os.Environ() {
		key, _, _ := strings.Cut(entry, "=")
		if strings.HasPrefix(key, "GIT_") {
			continue
		}
		env = append(env, entry)
	}
	return append(env,
		"GIT_DIR="+gitDir,
		"GIT_TERMINAL_PROMPT=0",
		"GIT_CONFIG_NOSYSTEM=1",
		"GIT_CONFIG_GLOBAL="+os.DevNull,
	)
}

func parseWorktreePaths(out []byte, sep, common string) []string {
	home, _ := os.UserHomeDir()
	homeCanon := canonicalPath(home)
	commonCanon := canonicalPath(common)

	type entry struct {
		path string
		bare bool
		main bool
	}
	var entries []entry
	var cur *entry
	for _, line := range strings.Split(string(out), sep) {
		if line == "" {
			if cur != nil {
				entries = append(entries, *cur)
				cur = nil
			}
			continue
		}
		if p, ok := strings.CutPrefix(line, "worktree "); ok {
			if cur != nil {
				entries = append(entries, *cur)
			}
			cur = &entry{path: filepath.Clean(filepath.FromSlash(p)), main: len(entries) == 0}
			continue
		}
		if cur != nil && line == "bare" {
			cur.bare = true
		}
	}
	if cur != nil {
		entries = append(entries, *cur)
	}

	var kept []string
	var mainCanon string
	for _, e := range entries {
		if e.bare || e.path == "" {
			continue
		}
		p := canonicalPath(e.path)
		if isVolumeRoot(p) || (homeCanon != "" && samePath(p, homeCanon)) {
			continue
		}
		if e.main {
			mainCanon = p
			kept = append(kept, e.path)
			continue
		}
		if pathContains(p, commonCanon) || (mainCanon != "" && pathContains(p, mainCanon)) {
			continue
		}
		kept = append(kept, e.path)
	}
	return kept
}

func canonicalPath(p string) string {
	if p == "" {
		return ""
	}
	p = filepath.Clean(p)
	if resolved, err := filepath.EvalSymlinks(p); err == nil {
		return filepath.Clean(resolved)
	}
	return p
}

func isVolumeRoot(p string) bool {
	return p != "" && filepath.Dir(p) == p
}

func samePath(a, b string) bool {
	if runtime.GOOS == "windows" || runtime.GOOS == "darwin" {
		return strings.EqualFold(a, b)
	}
	return a == b
}

func pathContains(dir, target string) bool {
	if dir == "" || target == "" {
		return false
	}
	if samePath(dir, target) {
		return true
	}
	sep := string(filepath.Separator)
	prefix := dir
	if !strings.HasSuffix(prefix, sep) {
		prefix += sep
	}
	if runtime.GOOS == "windows" || runtime.GOOS == "darwin" {
		return len(target) > len(prefix) && strings.EqualFold(target[:len(prefix)], prefix)
	}
	return strings.HasPrefix(target, prefix)
}
