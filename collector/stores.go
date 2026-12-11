package collector

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/baum-ai/agentsessions/codextranscript"
	"github.com/baum-ai/agentsessions/collector/antigravity"
	"github.com/baum-ai/agentsessions/collector/cursor"
	"github.com/baum-ai/agentsessions/collector/opencode"
	"github.com/baum-ai/agentsessions/vendors"
)

// Store is one local file holding agent session data. Most sources write one
// session per file; Cursor keeps every session of an editor profile, and
// OpenCode every session of a machine, in a single SQLite store, so a store
// is not the same thing as a session.
type Store struct {
	Source vendors.Slug `json:"source"`
	Path   string       `json:"path"`
	// ModifiedAt is the file's last modification time, and the only cheap
	// signal for filtering by recency before a store is parsed.
	ModifiedAt time.Time `json:"modified_at"`
	SizeBytes  int64     `json:"size_bytes"`
}

// StoreOptions configures FindStores.
type StoreOptions struct {
	// ClaudeProjectsDir overrides the Claude Code session stores with one
	// directory. The default is the projects folder of every known Claude Code
	// configuration directory (~/.claude, CLAUDE_CONFIG_DIR, and any provider
	// registered with SetClaudeConfigDirsProvider).
	ClaudeProjectsDir string
	// ClaudeProjectsDirs overrides them with several, when ClaudeProjectsDir
	// is empty.
	ClaudeProjectsDirs []string
	// CodexSessionsDir overrides the Codex session stores with one
	// directory. The default is the sessions folder of every known Codex home
	// (~/.codex, CODEX_HOME, and any provider registered with
	// SetCodexHomesProvider). The archived_sessions folder beside each is
	// listed too.
	CodexSessionsDir string
	// CodexSessionsDirs overrides them with several, when CodexSessionsDir
	// is empty.
	CodexSessionsDirs []string
	// CursorStorePaths overrides Cursor state store discovery. Each entry is
	// either a `state.vscdb` file or a directory searched for one.
	CursorStorePaths []string
	// OpenCodeStorePaths overrides OpenCode store discovery. Each entry is
	// either an OpenCode database file or a directory searched for one.
	OpenCodeStorePaths []string
	// AntigravityStorePaths overrides Antigravity store discovery.
	AntigravityStorePaths []string
	// Sources restricts the search; empty means every known source.
	Sources []vendors.Slug
	// Since and Until, when set, bound a store's modification time.
	Since time.Time
	Until time.Time
}

// FindStores locates every local agent session store on this machine, without
// scoping to a repository. It is the discovery path for whole-machine
// reporting; FindSessions remains the repository-scoped path used for
// backfill and upload, where one file must map to exactly one session.
//
// Missing stores yield no results rather than an error, so the search works
// on a machine that has only some of these tools installed.
func FindStores(opts StoreOptions) ([]Store, error) {
	var claudeDirs, codexDirs []string
	if opts.wants(vendors.ClaudeCode) {
		var err error
		if claudeDirs, err = claudeProjectsDirs(opts.ClaudeProjectsDir, opts.ClaudeProjectsDirs); err != nil {
			return nil, err
		}
	}
	if opts.wants(vendors.Codex) {
		var err error
		if codexDirs, err = codexSessionsDirs(opts.CodexSessionsDir, opts.CodexSessionsDirs); err != nil {
			return nil, err
		}
	}

	var stores []Store
	for _, claudeDir := range claudeDirs {
		found, err := claudeStores(claudeDir)
		if err != nil {
			return nil, err
		}
		stores = append(stores, found...)
	}
	for _, codexDir := range codexDirs {
		found, err := codexStores(codexDir)
		if err != nil {
			return nil, err
		}
		stores = append(stores, found...)
	}
	if opts.wants(vendors.Cursor) {
		for _, file := range cursor.ListFiles(opts.CursorStorePaths) {
			stores = append(stores, Store{
				Source:     vendors.Cursor,
				Path:       file.Path,
				ModifiedAt: file.ModifiedAt,
				SizeBytes:  file.SizeBytes,
			})
		}
	}

	if opts.wants(vendors.OpenCode) {
		for _, file := range opencode.ListFiles(opts.OpenCodeStorePaths) {
			stores = append(stores, Store{
				Source:     vendors.OpenCode,
				Path:       file.Path,
				ModifiedAt: file.ModifiedAt,
				SizeBytes:  file.SizeBytes,
			})
		}
	}

	if opts.wants(vendors.Antigravity) {
		for _, file := range antigravity.ListFiles(opts.AntigravityStorePaths) {
			stores = append(stores, Store{
				Source:     vendors.Antigravity,
				Path:       file.Path,
				ModifiedAt: file.ModifiedAt,
				SizeBytes:  file.SizeBytes,
			})
		}
	}

	stores = slices.DeleteFunc(stores, func(store Store) bool {
		return (!opts.Since.IsZero() && store.ModifiedAt.Before(opts.Since)) ||
			(!opts.Until.IsZero() && store.ModifiedAt.After(opts.Until))
	})
	sort.Slice(stores, func(i, j int) bool {
		if !stores[i].ModifiedAt.Equal(stores[j].ModifiedAt) {
			return stores[i].ModifiedAt.Before(stores[j].ModifiedAt)
		}
		return stores[i].Path < stores[j].Path
	})
	return stores, nil
}

var (
	dirProvidersMu       sync.RWMutex
	claudeConfigProvider func() []string
	codexHomesProvider   func() []string
)

// SetClaudeConfigDirsProvider registers an optional callback returning
// additional Claude Code configuration roots (e.g. ~/.claude.personal) to
// include alongside ~/.claude and CLAUDE_CONFIG_DIR when no override is passed.
// Passing nil restores the default behavior.
func SetClaudeConfigDirsProvider(fn func() []string) {
	dirProvidersMu.Lock()
	claudeConfigProvider = fn
	dirProvidersMu.Unlock()
}

// SetCodexHomesProvider registers an optional callback returning additional
// Codex home directories to include alongside ~/.codex and CODEX_HOME when no
// override is passed. Passing nil restores the default behavior.
func SetCodexHomesProvider(fn func() []string) {
	dirProvidersMu.Lock()
	codexHomesProvider = fn
	dirProvidersMu.Unlock()
}

// DefaultClaudeConfigDirs returns the default Claude Code configuration
// directories for this process: ~/.claude, CLAUDE_CONFIG_DIR (when absolute),
// plus any roots supplied by SetClaudeConfigDirsProvider, deduplicated.
func DefaultClaudeConfigDirs() ([]string, error) {
	dirProvidersMu.RLock()
	extra := claudeConfigProvider
	dirProvidersMu.RUnlock()
	return defaultAgentRoots("CLAUDE_CONFIG_DIR", ".claude", extra)
}

// DefaultCodexHomes returns the default Codex home directories for this
// process: ~/.codex, CODEX_HOME (when absolute), plus any roots supplied by
// SetCodexHomesProvider, deduplicated.
func DefaultCodexHomes() ([]string, error) {
	dirProvidersMu.RLock()
	extra := codexHomesProvider
	dirProvidersMu.RUnlock()
	return defaultAgentRoots("CODEX_HOME", ".codex", extra)
}

func defaultAgentRoots(envVar, defaultName string, extra func() []string) ([]string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, fmt.Errorf("resolve session stores: %w", err)
	}
	var out []string
	add := func(dir string) {
		dir = strings.TrimSpace(dir)
		if dir == "" {
			return
		}
		if dir == "~" || strings.HasPrefix(dir, "~/") || strings.HasPrefix(dir, `~\`) {
			dir = filepath.Join(home, dir[1:])
		}
		if !filepath.IsAbs(dir) {
			return
		}
		dir = filepath.Clean(dir)
		if !slices.Contains(out, dir) {
			out = append(out, dir)
		}
	}
	add(filepath.Join(home, defaultName))
	add(os.Getenv(envVar))
	if extra != nil {
		for _, dir := range extra() {
			add(dir)
		}
	}
	return out, nil
}

// claudeProjectsDirs resolves the Claude Code session stores to read: the
// one override, else the several, else the projects folder of every known
// Claude Code configuration directory.
func claudeProjectsDirs(override string, overrides []string) ([]string, error) {
	if override != "" {
		return []string{override}, nil
	}
	if len(overrides) > 0 {
		return overrides, nil
	}
	roots, err := DefaultClaudeConfigDirs()
	if err != nil {
		return nil, err
	}
	dirs := make([]string, 0, len(roots))
	for _, root := range roots {
		dirs = append(dirs, filepath.Join(root, "projects"))
	}
	return dirs, nil
}

// codexSessionsDirs resolves the Codex session stores to read: the one
// override, else the several, else the sessions folder of every known Codex
// home.
func codexSessionsDirs(override string, overrides []string) ([]string, error) {
	if override != "" {
		return []string{override}, nil
	}
	if len(overrides) > 0 {
		return overrides, nil
	}
	roots, err := DefaultCodexHomes()
	if err != nil {
		return nil, err
	}
	dirs := make([]string, 0, len(roots))
	for _, root := range roots {
		dirs = append(dirs, filepath.Join(root, "sessions"))
	}
	return dirs, nil
}

// wants reports whether a source is in scope.
func (o StoreOptions) wants(source vendors.Slug) bool {
	return len(o.Sources) == 0 || slices.Contains(o.Sources, source)
}

// claudeStores lists the transcripts under the Claude Code project store.
// Only top-level files count: subdirectories hold sidecar data (subagents,
// memory) rather than sessions.
func claudeStores(projectsDir string) ([]Store, error) {
	projects, err := os.ReadDir(projectsDir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	var stores []Store
	for _, project := range projects {
		if !project.IsDir() {
			continue
		}
		files, err := os.ReadDir(filepath.Join(projectsDir, project.Name()))
		if err != nil {
			continue
		}
		for _, file := range files {
			if file.IsDir() || filepath.Ext(file.Name()) != ".jsonl" {
				continue
			}
			info, err := file.Info()
			if err != nil {
				continue
			}
			stores = append(stores, Store{
				Source:     vendors.ClaudeCode,
				Path:       filepath.Join(projectsDir, project.Name(), file.Name()),
				ModifiedAt: info.ModTime().UTC(),
				SizeBytes:  info.Size(),
			})
		}
	}
	return stores, nil
}

// codexStores lists the rollout files under the Codex session store, which is
// laid out by date rather than by project.
func codexStores(sessionsDir string) ([]Store, error) {
	var stores []Store
	for _, root := range codexStoreRoots(sessionsDir) {
		var listed []Store
		err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				if path == root {
					return err
				}
				if d != nil && d.IsDir() {
					return fs.SkipDir
				}
				return nil
			}
			if d.IsDir() || !codextranscript.IsRolloutName(d.Name()) {
				return nil
			}
			info, err := d.Info()
			if err != nil {
				return nil
			}
			listed = append(listed, Store{
				Source:     vendors.Codex,
				Path:       path,
				ModifiedAt: info.ModTime().UTC(),
				SizeBytes:  info.Size(),
			})
			return nil
		})
		if err != nil && !os.IsNotExist(err) {
			return nil, err
		}
		// A compressed rollout is left out when its plain copy was listed too.
		plain := make(map[string]bool, len(listed))
		for _, store := range listed {
			plain[store.Path] = true
		}
		for _, store := range listed {
			if !codextranscript.Compressed(store.Path) || !plain[codextranscript.PlainPath(store.Path)] {
				stores = append(stores, store)
			}
		}
	}
	return stores, nil
}

func codexStoreRoots(sessionsDir string) []string {
	sessionsDir = filepath.Clean(sessionsDir)
	roots := []string{sessionsDir}
	archived := filepath.Join(filepath.Dir(sessionsDir), "archived_sessions")
	if archived != sessionsDir {
		roots = append(roots, archived)
	}
	return roots
}
