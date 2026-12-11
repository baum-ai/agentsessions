package cursortranscript

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"
)

// CLISession describes one Cursor Agent CLI JSONL transcript on disk under
// ~/.cursor/projects/<slug>/agent-transcripts/.
type CLISession struct {
	SessionID  string
	Path       string
	WorkingDir string
	ModifiedAt time.Time
}

// CLIBlock is one content item inside a Cursor Agent CLI message.
type CLIBlock struct {
	Type  string          `json:"type"`
	Text  string          `json:"text,omitempty"`
	Name  string          `json:"name,omitempty"`
	Input json.RawMessage `json:"input,omitempty"`
}

// CLIRecord is one decoded JSONL record from a Cursor Agent CLI transcript.
type CLIRecord struct {
	Role   string
	Title  string
	Blocks []CLIBlock
}

// DefaultCLIProjectsDir returns ~/.cursor/projects under home (empty means
// os.UserHomeDir).
func DefaultCLIProjectsDir(home string) string {
	if home == "" {
		var err error
		home, err = os.UserHomeDir()
		if err != nil {
			return ""
		}
	}
	if home == "" {
		return ""
	}
	return filepath.Join(home, ".cursor", "projects")
}

// DiscoverCLITranscripts finds Cursor Agent CLI JSONL transcripts under
// projectsDirs (supporting both <slug>/agent-transcripts/<id>/<id>.jsonl and
// <slug>/agent-transcripts/<id>.jsonl layouts), optionally filtering by
// modification time >= since. Results are ordered by ModifiedAt, then SessionID.
func DiscoverCLITranscripts(projectsDirs []string, since time.Time) ([]CLISession, error) {
	if len(projectsDirs) == 0 {
		if def := DefaultCLIProjectsDir(""); def != "" {
			projectsDirs = []string{def}
		}
	}
	var out []CLISession
	seen := map[string]bool{}
	for _, projectsDir := range projectsDirs {
		if projectsDir == "" {
			continue
		}
		entries, err := os.ReadDir(projectsDir)
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				continue
			}
			return nil, err
		}
		for _, proj := range entries {
			if !proj.IsDir() {
				continue
			}
			txRoot := filepath.Join(projectsDir, proj.Name(), "agent-transcripts")
			txEntries, err := os.ReadDir(txRoot)
			if err != nil {
				continue
			}
			wd := DecodeCLIProjectSlug(proj.Name())
			for _, te := range txEntries {
				var sid, jsonlPath string
				if te.IsDir() {
					sid = te.Name()
					jsonlPath = filepath.Join(txRoot, sid, sid+".jsonl")
				} else if strings.HasSuffix(te.Name(), ".jsonl") {
					sid = strings.TrimSuffix(te.Name(), ".jsonl")
					jsonlPath = filepath.Join(txRoot, te.Name())
				} else {
					continue
				}
				if sid == "" || seen[sid] {
					continue
				}
				info, err := os.Stat(jsonlPath)
				if err != nil || info.IsDir() {
					continue
				}
				mod := info.ModTime().UTC()
				if !since.IsZero() && mod.Before(since) {
					continue
				}
				seen[sid] = true
				out = append(out, CLISession{
					SessionID:  sid,
					Path:       jsonlPath,
					WorkingDir: wd,
					ModifiedAt: mod,
				})
			}
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if !out[i].ModifiedAt.Equal(out[j].ModifiedAt) {
			return out[i].ModifiedAt.Before(out[j].ModifiedAt)
		}
		return out[i].SessionID < out[j].SessionID
	})
	return out, nil
}

// DecodeCLIProjectSlug best-effort decodes a Cursor CLI project directory slug
// (e.g. "Users-dev-repo" -> "/Users/dev/repo" when that directory exists).
func DecodeCLIProjectSlug(slug string) string {
	if slug == "" {
		return ""
	}
	candidate := "/" + strings.ReplaceAll(slug, "-", "/")
	if _, err := os.Stat(candidate); err == nil {
		return candidate
	}
	return "/" + slug
}

// DecodeCLITranscriptFile opens path and decodes its JSONL records.
func DecodeCLITranscriptFile(path string) ([]CLIRecord, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return DecodeCLITranscript(f)
}

// DecodeCLITranscript decodes a Cursor Agent CLI JSONL transcript from r.
// A torn final line at EOF is silently ignored.
func DecodeCLITranscript(r io.Reader) ([]CLIRecord, error) {
	br := bufio.NewReaderSize(r, 64*1024)
	var records []CLIRecord
	for {
		line, err := br.ReadBytes('\n')
		if err != nil && !errors.Is(err, io.EOF) {
			return nil, err
		}
		eof := errors.Is(err, io.EOF)
		trimmed := bytes.TrimSpace(line)
		if len(trimmed) > 0 {
			rec, ok, perr := parseCLIRecord(trimmed)
			if perr != nil {
				if eof {
					return records, nil
				}
				return nil, perr
			}
			if ok {
				records = append(records, rec)
			}
		}
		if eof {
			return records, nil
		}
	}
}

func parseCLIRecord(raw []byte) (CLIRecord, bool, error) {
	var wire struct {
		Role    string `json:"role"`
		Title   string `json:"title"`
		Message *struct {
			Content json.RawMessage `json:"content"`
		} `json:"message"`
	}
	if err := json.Unmarshal(raw, &wire); err != nil {
		return CLIRecord{}, false, err
	}
	rec := CLIRecord{
		Role:  wire.Role,
		Title: strings.TrimSpace(wire.Title),
	}
	if wire.Message != nil && len(bytes.TrimSpace(wire.Message.Content)) > 0 {
		var text string
		if json.Unmarshal(wire.Message.Content, &text) == nil {
			if strings.TrimSpace(text) != "" {
				rec.Blocks = []CLIBlock{{Type: "text", Text: text}}
			}
		} else {
			var blocks []CLIBlock
			if json.Unmarshal(wire.Message.Content, &blocks) == nil {
				rec.Blocks = blocks
			}
		}
	}
	if rec.Role == "" && rec.Title == "" && len(rec.Blocks) == 0 {
		return CLIRecord{}, false, nil
	}
	return rec, true, nil
}

// FirstCLITitle scans at most the first 16 lines of a Cursor Agent CLI JSONL
// transcript and returns the explicit record title or first non-empty user
// message text.
func FirstCLITitle(path string) string {
	f, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer f.Close()
	br := bufio.NewReaderSize(f, 32*1024)
	for i := 0; i < 16; i++ {
		line, err := br.ReadBytes('\n')
		trimmed := bytes.TrimSpace(line)
		if len(trimmed) > 0 {
			if rec, ok, perr := parseCLIRecord(trimmed); perr == nil && ok {
				if rec.Title != "" {
					return rec.Title
				}
				if rec.Role == "user" {
					for _, b := range rec.Blocks {
						if b.Type == "text" && strings.TrimSpace(b.Text) != "" {
							return strings.TrimSpace(b.Text)
						}
					}
				}
			}
		}
		if err != nil {
			break
		}
	}
	return ""
}

// TextBlocks joins all non-empty text blocks of r with newlines.
func (r CLIRecord) Text() string {
	var parts []string
	for _, b := range r.Blocks {
		if b.Type == "text" && strings.TrimSpace(b.Text) != "" {
			parts = append(parts, b.Text)
		}
	}
	return strings.Join(parts, "\n")
}

// ToolUses returns the tool_use blocks of r.
func (r CLIRecord) ToolUses() []CLIBlock {
	var out []CLIBlock
	for _, b := range r.Blocks {
		if b.Type == "tool_use" && b.Name != "" {
			out = append(out, b)
		}
	}
	return slices.Clip(out)
}
