package titles

import (
	"database/sql"
	"os"
	"path/filepath"
	"testing"
	"time"

	_ "modernc.org/sqlite"

	"github.com/baum-ai/agentsessions/opencodetranscript/opencodetest"
)

func TestScannerCoversAllFiveAgents(t *testing.T) {
	home := t.TempDir()

	// 1. Claude Code (sessions/*.json + incremental JSONL)
	claudeSessionsDir := filepath.Join(home, ".claude", "sessions")
	claudeProjDir := filepath.Join(home, ".claude", "projects", "-repo")
	if err := os.MkdirAll(claudeSessionsDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(claudeProjDir, 0o755); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(claudeSessionsDir, "1234.json"), `{"sessionId":"claude-1","name":"Fallback Name"}`)
	claudeJSONL := filepath.Join(claudeProjDir, "claude-1.jsonl")
	writeFile(t, claudeJSONL, `{"type":"ai-title","aiTitle":"AI Generated Title"}`+"\n")

	// 2. Codex (session_index.jsonl)
	codexHome := filepath.Join(home, ".codex")
	writeFile(t, filepath.Join(codexHome, "session_index.jsonl"), `{"id":"codex-1","thread_name":"Refactor auth middleware"}`+"\n")

	// 3. OpenCode v2 (session_v2 via opencodetest)
	ocDir := filepath.Join(home, "opencode")
	if err := os.MkdirAll(ocDir, 0o755); err != nil {
		t.Fatal(err)
	}
	oc := opencodetest.New(t, ocDir)
	now := time.Now().UTC()
	oc.Session("oc-real", "", "/repo", now)
	oc.Session("oc-placeholder", "", "/repo", now)
	// Give oc-real a real title and oc-placeholder a placeholder title in session_v2.
	ocDBPath := filepath.Join(ocDir, "opencode.db")
	execSQL(t, ocDBPath,
		`UPDATE session_v2 SET title = 'Fix OpenCode v2 titles' WHERE id = 'oc-real'`,
		`UPDATE session_v2 SET title = 'New session - 2026-12-11' WHERE id = 'oc-placeholder'`,
	)

	// 4. Antigravity (conversation_summaries.db)
	agyDBPath := filepath.Join(home, "agy", "conversation_summaries.db")
	if err := os.MkdirAll(filepath.Dir(agyDBPath), 0o755); err != nil {
		t.Fatal(err)
	}
	execSQL(t, agyDBPath,
		`CREATE TABLE conversation_summaries (
			conversation_id TEXT PRIMARY KEY,
			title TEXT,
			step_count INTEGER,
			last_modified_time TEXT,
			workspace_uris TEXT,
			status TEXT,
			agent_name TEXT,
			parent_conversation_id TEXT,
			app_data_dir TEXT
		)`,
		`INSERT INTO conversation_summaries VALUES ('agy-1', 'Extract agentsessions', 10, '2026-12-11 16:00:00+00:00', '[]', 'IDLE', '', '', 'antigravity-cli')`,
	)

	// 5. Cursor (IDE state.vscdb + CLI JSONL)
	cursorDBPath := filepath.Join(home, "cursor", "state.vscdb")
	if err := os.MkdirAll(filepath.Dir(cursorDBPath), 0o755); err != nil {
		t.Fatal(err)
	}
	execSQL(t, cursorDBPath,
		`CREATE TABLE composerHeaders (composerId TEXT PRIMARY KEY, value TEXT)`,
		`CREATE TABLE cursorDiskKV (key TEXT PRIMARY KEY, value TEXT)`,
		`INSERT INTO composerHeaders VALUES ('cursor-ide-1', '{"name":"Cursor IDE Header Title"}')`,
		`INSERT INTO cursorDiskKV VALUES ('composerData:cursor-ide-2', '{"name":"Cursor KV Fallback Title"}')`,
	)
	cursorProjectsDir := filepath.Join(home, ".cursor", "projects")
	writeFile(t, filepath.Join(cursorProjectsDir, "repo", "agent-transcripts", "cursor-cli-1", "cursor-cli-1.jsonl"),
		`{"role":"user","message":{"content":[{"type":"text","text":"Debug CLI build"}]}}`+"\n")

	scanner := NewScanner()
	opts := Options{
		HomeDir:            home,
		Getenv:             func(string) string { return "" },
		CodexHome:          codexHome,
		OpenCodeDBPath:     ocDBPath,
		AntigravityDBPaths: []string{agyDBPath},
		CursorStorePath:    cursorDBPath,
		CursorProjectsDir:  cursorProjectsDir,
	}

	got := scanner.Scan(opts)
	want := map[string]string{
		"claude-1":     "AI Generated Title",
		"codex-1":      "Refactor auth middleware",
		"oc-real":      "Fix OpenCode v2 titles",
		"agy-1":        "Extract agentsessions",
		"cursor-ide-1": "Cursor IDE Header Title",
		"cursor-ide-2": "Cursor KV Fallback Title",
		"cursor-cli-1": "Debug CLI build",
	}
	for id, wantTitle := range want {
		if got[id] != wantTitle {
			t.Errorf("title[%q] = %q, want %q", id, got[id], wantTitle)
		}
	}
	if _, hasPlaceholder := got["oc-placeholder"]; hasPlaceholder {
		t.Errorf("placeholder OpenCode title should be ignored, got %q", got["oc-placeholder"])
	}

	// Append a custom-title to Claude JSONL and confirm incremental tail picks it up.
	f, err := os.OpenFile(claudeJSONL, os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteString(`{"type":"custom-title","customTitle":"Renamed\tBy\nUser"}` + "\n"); err != nil {
		t.Fatal(err)
	}
	_ = f.Close()

	got = scanner.Scan(opts)
	if got["claude-1"] != "Renamed By User" {
		t.Fatalf("incremental Claude custom-title = %q, want %q", got["claude-1"], "Renamed By User")
	}
}

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func execSQL(t *testing.T, dbPath string, stmts ...string) {
	t.Helper()
	db, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	for _, stmt := range stmts {
		if _, err := db.Exec(stmt); err != nil {
			t.Fatalf("exec %q: %v", stmt, err)
		}
	}
}
