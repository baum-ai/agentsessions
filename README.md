# agentsessions

Pure-Go (`CGO_ENABLED=0`) discovery, lossless decoding, normalized session-graph mapping, bounded caching, and schema-drift verification for coding-agent session traces.

## Supported Agents

| Agent | Slug | Transcript Reader | Graph Mapper | Collector | Storage |
| --- | --- | --- | --- | --- | --- |
| Claude Code | `claude_code` | `claudetranscript` | `claudesession` | `collector/claudecode` | JSONL |
| OpenAI Codex | `codex` | `codextranscript` | `codexsession` | `collector/codex` | JSONL + `.jsonl.zst` |
| Cursor | `cursor` | `cursortranscript` | `cursorsession` | `collector/cursor` | SQLite (`state.vscdb`) |
| OpenCode | `opencode` | `opencodetranscript` | `opencodesession` | `collector/opencode` | SQLite (v1 & v2) |
| Antigravity (`agy`) | `antigravity` | `antigravitytranscript` | `antigravitysession` | `collector/antigravity` | JSONL + SQLite summaries |

## Layered Architecture & Dependency Isolation

`agentsessions` is organized in layers so callers only import what they need:

- **Layer 0 (Core I/O & Utilities):**
  - `vendors` — canonical agent slugs (zero dependencies)
  - `sourcepath`, `prompttext`, `gitevidence`, `metrics`, `sessionimages`
  - `sqliteread` — read-only, WAL-safe SQLite opener (SQLite dependency isolated here)
- **Layer 2 (Lossless Readers & Local Discovery):**
  - Pure JSONL (no SQLite): `claudetranscript`, `codextranscript`, `collector/claudecode`, `collector/codex`
  - SQLite-backed: `cursortranscript`, `opencodetranscript`, `antigravitytranscript`, `collector/{cursor,opencode,antigravity}`
  - Multi-agent collector: `collector` (`FindStores`, `FindSessions`)
- **Layer 3 (Canonical Graph, Mappers & Drift CI):**
  - `session` — normalized `session.Graph`, deterministic UUIDv5 IDs, `session.Validate`
  - `traceprocessing` — `Local` and `Hosted` profiles, accounting primitives, Codex code-mode normalization
  - `claudesession`, `codexsession`, `cursorsession`, `opencodesession`, `antigravitysession`
  - Root `agentsessions` — `Discover`, `Load`, `LoadReusing`, `Map`, `Inspect`, bounded LRU map cache (`DefaultMapCacheBytes = 64 MiB`), incremental CRC-32C JSONL tail cache (`DefaultTailCacheBytes = 64 MiB`), and weighted decode budget (`DefaultDecodeBudgetBytes = 256 MiB`)
  - `transcriptcheck` & `cmd/transcriptcheck` — schema drift verification

## Configuration Hooks

- **Multi-root discovery:** Callers with custom agent home directories can pass per-call overrides (`Options.ClaudeProjectsDirs`, `Options.CodexSessionsDirs`) or register process-wide providers via `collector.SetClaudeConfigDirsProvider` and `collector.SetCodexHomesProvider`.
- **Ephemeral run directories:** `collector/model.RegisterAgentRunDirPrefix` adds directory prefixes ignored by repository attribution (none registered by default).
- **Generation-run markers:** `agentsessions.RegisterGenerationRunMarker` registers prompt prefix markers matched by `IsGenerationRun` (none registered by default).
- **Prompt lead prefixes:** `prompttext.RegisterLeadPrefix` registers wrapper prefixes stripped by `prompttext.Strip` (none registered by default).
- **Metrics:** `metrics.SetSink` wires counter and gauge telemetry (no-op by default).

## Verification

```sh
CGO_ENABLED=0 go build ./...
go vet ./...
go test -race ./...
```

## License

MIT — see [LICENSE](LICENSE).
