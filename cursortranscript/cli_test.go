package cursortranscript

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestDiscoverAndDecodeCLITranscripts(t *testing.T) {
	projectsDir := t.TempDir()

	// Nested layout: <slug>/agent-transcripts/<sid>/<sid>.jsonl
	nestedPath := filepath.Join(projectsDir, "repo-a", "agent-transcripts", "cli-nested", "cli-nested.jsonl")
	if err := os.MkdirAll(filepath.Dir(nestedPath), 0o755); err != nil {
		t.Fatal(err)
	}
	nestedContent := strings.Join([]string{
		`{"role":"user","message":{"content":[{"type":"text","text":"Fix the flaky test"}]}}`,
		`{"role":"assistant","message":{"content":[{"type":"text","text":"Checking now."},{"type":"tool_use","name":"read_file","input":{"path":"main.go"}}]}}`,
		`{"role":"assistant","message":{"content":"truncated-eof`,
	}, "\n")
	if err := os.WriteFile(nestedPath, []byte(nestedContent), 0o644); err != nil {
		t.Fatal(err)
	}

	// Flat layout: <slug>/agent-transcripts/<sid>.jsonl
	flatPath := filepath.Join(projectsDir, "repo-b", "agent-transcripts", "cli-flat.jsonl")
	if err := os.MkdirAll(filepath.Dir(flatPath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(flatPath, []byte(`{"role":"user","title":"Explicit CLI Title","message":{"content":"hello"}}`+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	found, err := DiscoverCLITranscripts([]string{projectsDir}, time.Time{})
	if err != nil {
		t.Fatal(err)
	}
	if len(found) != 2 {
		t.Fatalf("DiscoverCLITranscripts = %d sessions (%+v), want 2", len(found), found)
	}

	recs, err := DecodeCLITranscriptFile(nestedPath)
	if err != nil {
		t.Fatal(err)
	}
	if len(recs) != 2 {
		t.Fatalf("decoded %d records, want 2 (torn final line ignored)", len(recs))
	}
	if recs[0].Role != "user" || recs[0].Text() != "Fix the flaky test" {
		t.Fatalf("rec[0] = %+v", recs[0])
	}
	tools := recs[1].ToolUses()
	if len(tools) != 1 || tools[0].Name != "read_file" {
		t.Fatalf("tools = %+v", tools)
	}

	if got := FirstCLITitle(nestedPath); got != "Fix the flaky test" {
		t.Fatalf("FirstCLITitle(nested) = %q", got)
	}
	if got := FirstCLITitle(flatPath); got != "Explicit CLI Title" {
		t.Fatalf("FirstCLITitle(flat) = %q", got)
	}
}
