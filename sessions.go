// Package agentsessions finds the coding-agent sessions recorded for a
// repository on this machine and maps each into the normalised session.Graph.
//
// Claude Code, Codex, Cursor, OpenCode, and Antigravity sessions are read from
// their local stores. Each vendor's parser lives in its own package; this one
// decides which stores to read, caches decoded transcripts and mapped graphs,
// and verifies balanced accounting.
package agentsessions

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/baum-ai/agentsessions/codextranscript"
	"github.com/baum-ai/agentsessions/collector"
	"github.com/baum-ai/agentsessions/collector/model"
	"github.com/baum-ai/agentsessions/metrics"
	"github.com/baum-ai/agentsessions/session"
	"github.com/baum-ai/agentsessions/vendors"
)

// Sources lists every source Load reads, in the order it reads them.
var Sources = []vendors.Slug{vendors.ClaudeCode, vendors.Codex, vendors.Cursor, vendors.OpenCode, vendors.Antigravity}

// ParseSource accepts a source slug as typed on the command line.
func ParseSource(name string) (vendors.Slug, error) {
	slug := vendors.Slug(name)
	if slices.Contains(Sources, slug) {
		return slug, nil
	}
	return "", fmt.Errorf("unknown vendor %q; use one of claude_code, codex, cursor, opencode, antigravity", name)
}

// Options narrows what Load reads. Zero values mean everything.
type Options struct {
	// PreviousPaths are directories the repository used to live at, so
	// sessions recorded there still count.
	PreviousPaths []string
	// CheckoutParents hold checkouts of the repository that are gone, each
	// in a directory of its own, whose sessions started at the top of their
	// checkout (collector.FindOptions.CheckoutParents): baum's fixes.
	CheckoutParents []string
	// Sources restricts the stores read; empty means Sources.
	Sources []vendors.Slug
	// Since drops sessions last modified before it.
	Since time.Time
	// StartedBefore drops sessions their agent's own store says began after
	// it. A session whose start discovery does not know (Cursor) is kept,
	// and Entire checkpoints are not filtered by it.
	StartedBefore time.Time
	// SessionIDs, when not empty, keeps only the sessions whose own ID (the
	// agent's native session ID, Session.ID) is listed. The others are never
	// mapped, and Entire sessions with other IDs are dropped.
	SessionIDs []string
	// Worktrees overrides git worktree discovery when non-nil. When nil,
	// Discover lists the clone's working trees with git.
	Worktrees []string
	// Store overrides, mainly for tests. Empty means the vendor default.
	ClaudeProjectsDir     string
	ClaudeProjectsDirs    []string
	CodexSessionsDir      string
	CodexSessionsDirs     []string
	CursorStorePaths      []string
	OpenCodeStorePaths    []string
	AntigravityStorePaths []string
}

func (o Options) wants(source vendors.Slug) bool {
	return len(o.Sources) == 0 || slices.Contains(o.Sources, source)
}

// wantsID reports whether a session with this ID passes SessionIDs.
func (o Options) wantsID(id string) bool {
	return len(o.SessionIDs) == 0 || slices.Contains(o.SessionIDs, id)
}

// Session is one mapped session tree.
type Session struct {
	// Source is the store the session was read from; Vendor the agent that
	// ran. They differ for Entire, which records other agents' sessions.
	Source vendors.Slug
	Vendor string
	ID     string
	// Path is the transcript file, the Cursor store plus composer id, the
	// OpenCode store plus session id, or the Entire checkpoint id.
	Path         string
	RepoRoot     string
	WorktreeRoot string
	ModifiedAt   time.Time
	Graph        *session.Graph
	// Notes are the mapper's remarks about the tree: a subagent nothing
	// spawned, a rollout that could not be read.
	Notes []string
	// CreatedCommits is independent, durable Git-hook evidence supplied by
	// the local resolver. It never changes the mapped transcript graph.
	CreatedCommits []string
	// Key identifies what the graph is mapped from: the session's files as
	// they stood (see mapKey), or the content of the Entire checkpoint it was
	// read from and the session's id there. Two sessions with the same Key
	// map to the same graph. It is empty when that cannot be described.
	Key string
	// Unmapped is set on a session LoadReusing did not map because its
	// caller already holds what it needs from the graph Key names. Graph is
	// then nil, and Transcript says whether that graph has a transcript.
	Unmapped   bool
	Transcript bool
}

// HasTranscript reports whether the session's graph records anything the
// agent did, as HasTranscript does; for an unmapped session, whether the
// graph its Key names does.
func (s Session) HasTranscript() bool {
	if s.Unmapped {
		return s.Transcript
	}
	return HasTranscript(s.Graph)
}

// Root is the session's top-level session row, or nil for an empty graph.
func (s Session) Root() *session.Session {
	return Root(s.Graph)
}

// Root returns the top-level session of a graph, or nil.
func Root(graph *session.Graph) *session.Session {
	if graph == nil {
		return nil
	}
	for i := range graph.Sessions {
		if graph.Sessions[i].TopLevel() {
			return &graph.Sessions[i]
		}
	}
	return nil
}

// Failure is one session discovery found but could not map. It never costs
// its siblings: Load returns the sessions it could map alongside these.
type Failure struct {
	Source vendors.Slug
	Path   string
	Err    error
}

// Report is what Load dropped along the way.
type Report struct {
	// Skipped are files discovery could not read.
	Skipped []model.SkippedFile
	// Failures are sessions that were found but did not map.
	Failures []Failure
}

// Load returns every session recorded for the git repository containing dir,
// mapped and ordered by modification time.
//
// A session belongs to the repository when it was recorded in any of the
// clone's working trees, the main checkout or a linked worktree, whichever of
// them dir is in; git's own list of worktrees says which those are. Each
// Entire session is returned once, from the newest checkpoint that recorded
// it, and not at all when the agent's own store holds it.
func Load(ctx context.Context, dir string, opts Options) ([]Session, Report, error) {
	d, err := Discover(ctx, dir, opts)
	if err != nil {
		return nil, Report{}, err
	}
	return d.Load(ctx)
}

// Discovery is what Load finds before it reads any session: the clone's
// worktrees and the session files recorded in them. Finding them reads
// directories and file metadata, never a transcript (except SQLite stores), so
// a caller can tell from Fingerprint whether anything Load reads changed before
// paying for the decode.
type Discovery struct {
	dir       string
	opts      Options
	worktrees []string
	wanted    []collector.Session
	skipped   []model.SkippedFile
}

// Discover finds what Load would read for the repository containing dir.
func Discover(ctx context.Context, dir string, opts Options) (*Discovery, error) {
	d := &Discovery{dir: dir, opts: opts}
	if opts.Worktrees != nil {
		d.worktrees = slices.Clone(opts.Worktrees)
	} else if listed, err := listWorktrees(ctx, dir); err == nil {
		d.worktrees = listed
	}
	found, scan, err := collector.FindSessions(dir, collector.FindOptions{
		ClaudeProjectsDir:     opts.ClaudeProjectsDir,
		ClaudeProjectsDirs:    opts.ClaudeProjectsDirs,
		CodexSessionsDir:      opts.CodexSessionsDir,
		CodexSessionsDirs:     opts.CodexSessionsDirs,
		CursorStorePaths:      opts.CursorStorePaths,
		OpenCodeStorePaths:    opts.OpenCodeStorePaths,
		AntigravityStorePaths: opts.AntigravityStorePaths,
		PreviousPaths:         opts.PreviousPaths,
		CheckoutParents:       opts.CheckoutParents,
		Worktrees:             d.worktrees,
		Since:                 opts.Since,
	})
	if err != nil {
		return nil, err
	}
	d.skipped = scan.Skipped
	for _, s := range found {
		startedLater := !opts.StartedBefore.IsZero() && !s.StartedAt.IsZero() && s.StartedAt.After(opts.StartedBefore)
		if opts.wants(s.Source) && opts.wantsID(s.SessionID) && (opts.Since.IsZero() || !s.ModifiedAt.Before(opts.Since)) && !startedLater {
			d.wanted = append(d.wanted, s)
		}
	}
	return d, nil
}

// Worktrees are the clone's working trees, empty when none were listed.
func (d *Discovery) Worktrees() []string { return slices.Clone(d.worktrees) }

// Fingerprint describes everything Load would read: the worktrees and each
// session file's path, size and modification time (or the hash of generated
// content). Two discoveries with the same fingerprint load the same sessions.
// ok is false when a file cannot be described, and nothing should be assumed
// unchanged.
func (d *Discovery) Fingerprint() (string, bool) {
	h := sha256.New()
	_, _ = fmt.Fprintf(h, "%q\x00", d.worktrees)
	for _, s := range d.wanted {
		key, ok := mapKeyOnly(s)
		if !ok {
			return "", false
		}
		_, _ = fmt.Fprintf(h, "%s\x00%s\x00%s\x00%s\x00%s\x00%d\x00%q\x00%s\x01", s.Source, s.SessionID, s.Path, s.RepoRoot, s.WorktreeRoot, s.ModifiedAt.UnixNano(), s.Warnings, key)
		// A Codex thread's name comes from the index beside its rollouts.
		if index := codextranscript.IndexPath(s.Path); s.Source == vendors.Codex && index != "" {
			if info, err := os.Stat(index); err == nil {
				_, _ = fmt.Fprintf(h, "%s\x00%d\x00%d\x01", index, info.Size(), info.ModTime().UnixNano())
			}
		}
	}
	return hex.EncodeToString(h.Sum(nil)), true
}

// Load maps the discovered sessions and reads the Entire checkpoints, as
// Load does.
func (d *Discovery) Load(ctx context.Context) ([]Session, Report, error) {
	return d.LoadReusing(ctx, nil)
}

// Reuse tells LoadReusing which sessions it need not map. Given a session's
// Key, ok says the caller already holds everything it needs from the graph
// that Key names, and transcript whether that graph has a transcript
// (HasTranscript). It is called from one goroutine at a time.
type Reuse func(key string) (transcript, ok bool)

// LoadReusing is Load, except that a session whose Key reuse accepts is not
// mapped: it is returned Unmapped, without its graph or mapper notes (its
// discovery warnings are kept), and an Entire checkpoint is not read when
// what Load needs from it is already known. Which sessions are returned,
// their order and every other field are what Load returns. A nil reuse maps
// everything.
func (d *Discovery) LoadReusing(ctx context.Context, reuse Reuse) ([]Session, Report, error) {
	metrics.Inc("sessions.load.calls")
	wanted := d.wanted
	report := Report{Skipped: d.skipped}
	keys := make([]string, len(wanted))
	reused := make([]bool, len(wanted))
	transcript := make([]bool, len(wanted))
	var toMap []collector.Session
	for i, s := range wanted {
		keys[i] = sessionKey(s)
		if reuse != nil && keys[i] != "" {
			transcript[i], reused[i] = reuse(keys[i])
		}
		if reused[i] {
			metrics.Inc("sessions.load.reused")
			continue
		}
		toMap = append(toMap, s)
	}
	mappedOnly, err := mapAll(ctx, toMap)
	if err != nil {
		return nil, report, err
	}
	mapped := make([]mapped, len(wanted))
	for i, next := 0, 0; i < len(wanted); i++ {
		if reused[i] {
			continue
		}
		mapped[i] = mappedOnly[next]
		next++
		// A file that changed while it was mapped gave a graph the key
		// computed before does not describe.
		if keys[i] != "" && sessionKey(wanted[i]) != keys[i] {
			keys[i] = ""
		}
	}
	var sessions []Session
	for i, s := range wanted {
		if mapped[i].err != nil {
			report.Failures = append(report.Failures, Failure{Source: s.Source, Path: s.Path, Err: mapped[i].err})
			continue
		}
		next := Session{
			Source: s.Source, Vendor: s.Source.String(), ID: s.SessionID, Path: s.Path,
			RepoRoot: s.RepoRoot, WorktreeRoot: s.WorktreeRoot, ModifiedAt: s.ModifiedAt,
			Graph: mapped[i].graph, Notes: mapped[i].notes, Key: keys[i],
		}
		if reused[i] {
			next.Notes, next.Unmapped, next.Transcript = slices.Clone(s.Warnings), true, transcript[i]
		}
		sessions = append(sessions, next)
	}

	slices.SortStableFunc(sessions, func(a, b Session) int {
		if c := a.ModifiedAt.Compare(b.ModifiedAt); c != 0 {
			return c
		}
		if c := strings.Compare(string(a.Source), string(b.Source)); c != 0 {
			return c
		}
		return strings.Compare(a.ID, b.ID)
	})
	return sessions, report, nil
}

// ErrUnbalanced reports a tree whose mapper could not account for every
// record it read. Such a tree understates what happened and is not returned.
var ErrUnbalanced = errors.New("mapper did not account for every record")

// Map turns one discovered session into its graph. The notes are the
// mapper's remarks; an error means the tree must not be used.
//
// A session whose files have not changed since it was last mapped is not
// read again: the graph comes from a process-wide cache (see mapCache) and
// is shared with every other caller that mapped the same files, so callers
// must not change it.
func Map(s collector.Session) (*session.Graph, []string, error) {
	return mapCtx(context.Background(), s)
}

// mapCtx is Map, waiting for decode budget only while ctx lives. A cancelled
// wait returns ctx's error, which is never cached.
func mapCtx(ctx context.Context, s collector.Session) (*session.Graph, []string, error) {
	metrics.Inc("sessions.map.calls")
	key, cacheable := mapKeyOnly(s)
	if cacheable {
		if entry, ok := cache.get(key); ok {
			return entry.graph, mapNotes(s, entry), entry.err
		}
	}
	// The cost is only needed to decode, and a compressed rollout's takes
	// opening it.
	_, cost, _ := mapKey(s)
	// A transcript that grew is decoded from where its kept lines end.
	release, err := decodeBudget.acquire(ctx, tails.pending(s, cost))
	if err != nil {
		return nil, nil, err
	}
	defer release()
	if decodeObserver != nil {
		defer decodeObserver(cost)()
	}
	metrics.Inc("sessions.map.decodes." + string(s.Source))
	if s.Source == vendors.Cursor || s.Source == vendors.OpenCode || s.Source == vendors.Antigravity {
		// Transcript files count the bytes they read (tailCache).
		metrics.Add("sessions.map.decoded_bytes", cost)
	}
	graph, notes, err := mapSession(s)
	entry := &mapEntry{key: key, session: mapIdentity(s), graph: graph, notes: notes, err: err, cost: graphBytes(graph) + int64(len(key)), transcript: cost}
	// A file that could not be opened or read may read next time (too many
	// open files, a permission fixed); only what its content caused is kept.
	var pathErr *fs.PathError
	if cacheable && !errors.As(err, &pathErr) {
		cache.put(entry)
	}
	return graph, mapNotes(s, entry), err
}

// racyWindow is how recently a session file may have been modified and its
// session still get a Key. A file rewritten at the same size within its
// modification time's resolution looks unchanged, so, as git does with its
// index, a file modified this recently, or in the future, is not trusted to
// describe its content: the session is mapped, and not reused, until it is
// older.
const racyWindow = 2 * time.Second

// sessionKey is the Key of a session mapped from s: a digest of mapKey, or
// "" when a file cannot be described or was modified within racyWindow.
func sessionKey(s collector.Session) string {
	now := time.Now()
	for _, f := range s.Files {
		if f.Data != nil {
			continue
		}
		info, err := os.Stat(f.Path)
		if err != nil || info.ModTime().After(now.Add(-racyWindow)) {
			return ""
		}
	}
	key, ok := mapKeyOnly(s)
	if !ok {
		return ""
	}
	sum := sha256.Sum256([]byte(key))
	return "map:" + hex.EncodeToString(sum[:])
}

// mapNotes are the discovery warnings followed by the mapper's notes, or none
// when the session did not map.
func mapNotes(s collector.Session, entry *mapEntry) []string {
	if entry.err != nil {
		return nil
	}
	return slices.Concat(s.Warnings, entry.notes)
}

// mapSession reads and maps the session's files; its notes are the mapper's
// alone.
func mapSession(s collector.Session) (*session.Graph, []string, error) {
	return mapSessionWith(s, tails)
}

// mapSessionWith is mapSession reading transcripts through t, or decoding
// each whole, with every line kept as read, when t is nil.
func mapSessionWith(s collector.Session, t *tailCache) (*session.Graph, []string, error) {
	mapped, err := inspectWith(s, t, false)
	if err != nil {
		return nil, nil, err
	}
	return mapped.Graph, mapped.Notes, nil
}

// HasTranscript reports whether a graph records anything the agent did: a
// model call, an assistant message or a tool use. A snapshot Entire wrote with
// only its metadata and the prompt has none.
func HasTranscript(graph *session.Graph) bool {
	return graph != nil &&
		len(graph.ModelInvocations)+len(graph.AssistantMessages)+len(graph.ToolUses) > 0
}

// Fuller reports whether a is a better reading of a session than b: one with
// a transcript over one without, and otherwise the one written later.
func Fuller(a, b Session) bool {
	if ha, hb := a.HasTranscript(), b.HasTranscript(); ha != hb {
		return ha
	}
	return a.ModifiedAt.After(b.ModifiedAt)
}
