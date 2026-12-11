// Package titles provides fast, incremental, cache-backed session title
// scanning across Claude Code, Codex, OpenCode (v1 and v2), Antigravity
// (including Orca agy-sessions containers), and Cursor (IDE and Agent CLI).
package titles

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/baum-ai/agentsessions/antigravitytranscript"
	"github.com/baum-ai/agentsessions/cursortranscript"
	"github.com/baum-ai/agentsessions/opencodetranscript"
)

// Options overrides default discovery paths (mainly for tests or multi-account
// setups). Zero fields resolve to each agent's standard local path.
type Options struct {
	HomeDir            string
	Getenv             func(string) string
	ExtraClaudeDirs    []string
	CodexHome          string
	CodexHomes         []string
	OpenCodeDBPath     string
	OpenCodeDBPaths    []string
	AntigravityDBPaths []string
	CursorStorePath    string
	CursorProjectsDir  string
}

type cachedTitles struct {
	stamp  string
	titles map[string]string
}

// Scanner aggregates persisted session titles across all 5 supported agents
// with per-file / per-DB incremental caches so repeated polling is cheap.
type Scanner struct {
	mu          sync.Mutex
	claude      *claudeScanner
	codex       *codexScanner
	opencode    *openCodeScanner
	antigravity *antigravityScanner
	cursor      *cursorScanner
}

// NewScanner initializes a stateful Scanner with per-agent incremental caches.
func NewScanner() *Scanner {
	return &Scanner{
		claude:      newClaudeScanner(),
		codex:       newCodexScanner(),
		opencode:    newOpenCodeScanner(),
		antigravity: newAntigravityScanner(),
		cursor:      newCursorScanner(),
	}
}

// Scan returns a map of native session ID -> sanitized display title across all
// supported agents.
func (s *Scanner) Scan(opts Options) map[string]string {
	s.mu.Lock()
	defer s.mu.Unlock()

	getenv := opts.Getenv
	if getenv == nil {
		getenv = os.Getenv
	}
	home := opts.HomeDir
	if home == "" {
		home, _ = os.UserHomeDir()
	}

	out := map[string]string{}

	// 1. Claude Code (~/.claude + CLAUDE_CONFIG_DIR + ExtraClaudeDirs)
	claudeDirs := make([]string, 0, 2+len(opts.ExtraClaudeDirs))
	if home != "" {
		claudeDirs = append(claudeDirs, filepath.Join(home, ".claude"))
	}
	if envDir := strings.TrimSpace(getenv("CLAUDE_CONFIG_DIR")); envDir != "" {
		claudeDirs = append(claudeDirs, envDir)
	}
	claudeDirs = append(claudeDirs, opts.ExtraClaudeDirs...)
	s.claude.scan(claudeDirs, out)

	// 2. Codex CLI (session_index.jsonl)
	var codexHomes []string
	if len(opts.CodexHomes) > 0 {
		codexHomes = opts.CodexHomes
	} else if opts.CodexHome != "" {
		codexHomes = []string{opts.CodexHome}
	} else {
		if envHome := strings.TrimSpace(getenv("CODEX_HOME")); envHome != "" {
			codexHomes = append(codexHomes, envHome)
		}
		if home != "" {
			codexHomes = append(codexHomes, filepath.Join(home, ".codex"))
		}
	}
	for _, ch := range codexHomes {
		s.codex.scan(ch, out)
	}

	// 3. OpenCode (opencode.db + opencode-*.db, v2 + v1)
	var ocDBs []string
	if len(opts.OpenCodeDBPaths) > 0 {
		ocDBs = opts.OpenCodeDBPaths
	} else if opts.OpenCodeDBPath != "" {
		ocDBs = []string{opts.OpenCodeDBPath}
	} else {
		ocDBs = defaultOpenCodeDBs(home, getenv)
	}
	for _, dbPath := range ocDBs {
		s.opencode.scan(dbPath, out)
	}

	// 4. Antigravity / agy (conversation_summaries.db across default + Orca roots)
	agyDBs := opts.AntigravityDBPaths
	if len(agyDBs) == 0 {
		agyDBs = defaultAntigravityDBs(home, getenv)
	}
	s.antigravity.scan(agyDBs, out)

	// 5. Cursor (IDE state.vscdb + Agent CLI agent-transcripts)
	cursorStore := opts.CursorStorePath
	if cursorStore == "" {
		cursorStore = cursortranscript.DefaultStorePath()
	}
	cursorProjects := opts.CursorProjectsDir
	if cursorProjects == "" {
		cursorProjects = cursortranscript.DefaultCLIProjectsDir(home)
	}
	s.cursor.scan(cursorStore, cursorProjects, out)

	return out
}

// SanitizeTitle collapses whitespace and strips ASCII control characters.
func SanitizeTitle(raw string) string {
	cleaned := strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f {
			return ' '
		}
		return r
	}, raw)
	return strings.Join(strings.Fields(cleaned), " ")
}

// dbStamp computes a lightweight change fingerprint for a SQLite DB and its
// optional -wal sidecar.
func dbStamp(path string) (string, bool) {
	info, err := os.Stat(path)
	if err != nil || info.IsDir() {
		return "", false
	}
	key := fmt.Sprintf("%d:%d", info.Size(), info.ModTime().UnixNano())
	if wi, err := os.Stat(path + "-wal"); err == nil {
		key += fmt.Sprintf(":%d:%d", wi.Size(), wi.ModTime().UnixNano())
	}
	return key, true
}

func defaultOpenCodeDBs(home string, getenv func(string) string) []string {
	var paths []string
	seen := map[string]bool{}
	add := func(p string) {
		if p == "" {
			return
		}
		p = filepath.Clean(p)
		if !seen[p] {
			seen[p] = true
			paths = append(paths, p)
		}
	}
	if override := strings.TrimSpace(getenv("OPENCODE_DB")); filepath.IsAbs(override) {
		add(override)
	}
	var dataDir string
	if xdg := strings.TrimSpace(getenv("XDG_DATA_HOME")); filepath.IsAbs(xdg) {
		dataDir = filepath.Join(xdg, "opencode")
	} else if home != "" {
		dataDir = filepath.Join(home, ".local", "share", "opencode")
	}
	if dataDir != "" {
		for _, p := range opencodetranscript.StoresIn(dataDir) {
			add(p)
		}
	}
	return paths
}

func defaultAntigravityDBs(home string, getenv func(string) string) []string {
	var dirs []string
	if home != "" {
		for _, name := range antigravitytranscript.AppDirNames {
			dirs = append(dirs, filepath.Join(home, ".gemini", name))
		}
		for _, container := range antigravitytranscript.OrcaContainerDirs(home, "", getenv) {
			dirs = append(dirs, antigravitytranscript.ExpandAppDir(container)...)
		}
	}
	if envDir := strings.TrimSpace(getenv("ANTIGRAVITY_APP_DATA_DIR")); filepath.IsAbs(envDir) {
		dirs = append(dirs, antigravitytranscript.ExpandAppDir(envDir)...)
	}
	var dbs []string
	seen := map[string]bool{}
	for _, d := range dirs {
		dbPath := filepath.Clean(filepath.Join(d, antigravitytranscript.SummaryDBName))
		if seen[dbPath] {
			continue
		}
		if info, err := os.Stat(dbPath); err == nil && !info.IsDir() {
			seen[dbPath] = true
			dbs = append(dbs, dbPath)
		}
	}
	return dbs
}
