# Code Review Report

## Review Scope

- Scope: current uncommitted changes in `/Users/mac/work/ai/agents/sub2api-new/sub2api`
- Reviewed: 48 modified tracked files and 7 untracked Go source/test files
- Change size: 4,493 additions, 243 deletions
- Excluded artifacts: `SSE-重复读取问题调研.md`, `sub2api-source.tar.gz`
- Dimensions: security, architecture, performance/resources, reliability/data integrity, code quality/observability
- Documentation verification: **NONE**. Context7 tools were unavailable, so findings that depend on third-party API contracts were excluded or downgraded.

## Findings

### P1 - Debug capture can exhaust the server disk and memory

- File: `backend/internal/service/gateway_debug_capture.go:240`
- Dimension: Performance / Reliability
- Confidence: High

Every captured response is appended to disk without a per-capture byte limit, total directory quota, retention period, or deletion path. Platform-level capture can cover all traffic for a provider, so ordinary users in a captured group can create arbitrarily large or long-running responses until the filesystem fills. The admin list then walks and parses every historical metadata file before applying `limit` (`:280`), while body reads load the entire capture with `os.ReadFile` (`:365`), turning a large capture into an additional memory-exhaustion path.

Recommendation: enforce a hard response capture limit, global quota, TTL/retention cleanup, and admin deletion. Stream body downloads instead of using `os.ReadFile`, and make listing bounded before parsing the entire archive.

### P2 - Debug capture persists sensitive request data without sufficient redaction

- File: `backend/internal/service/gateway_debug_capture.go:140`
- Dimension: Security / Privacy
- Confidence: High

The feature writes complete request and response bodies to plaintext files. These bodies can contain customer prompts, model output, PII, tool payloads, and application secrets. Header sanitization only denies five exact names (`:423`), so custom authentication/signature headers remain stored. The captured path also uses the full `RequestURI` (`backend/internal/handler/gateway_debug_capture.go:80`), including query parameters. File permissions reduce exposure but do not provide retention, field-level redaction, or protection from filesystem/backup access.

Recommendation: treat capture data as sensitive operational data. Add configurable body/header/query redaction, encrypt at rest where appropriate, display an explicit retention policy, and default to a short TTL. Prefer allowlisting diagnostic headers over maintaining a small denylist.

### P2 - Web-search emulation bypasses the configured first-byte timeout

- File: `backend/internal/service/gateway_websearch_emulation.go:161`
- Dimension: Architecture / Reliability
- Confidence: High

`/v1/messages` selects the stream or non-stream timeout correctly, but the timeout becomes active only inside `HTTPUpstream`. A web-search-only request returns through `handleWebSearchEmulation` and calls `doWebSearch` directly, so the configured first-byte duration remains a passive context value and never becomes a deadline. A slow search provider can therefore exceed the configured limit without returning the expected `504 timeout_error`.

Recommendation: wrap the search operation with the selected first-byte deadline and map expiry to `UpstreamFirstByteTimeoutError`, or route it through the same timeout-aware upstream abstraction. Add stream and non-stream route tests for this branch.

### P2 - Admin settings API contract tests are currently broken

- File: `backend/internal/server/api_contract_test.go:837`
- Dimension: Code Quality / Tests
- Confidence: High

Both expected JSON fixtures for `GET /api/v1/admin/settings` omit the four first-byte timeout fields and four gateway debug capture fields. The handler now returns all eight fields, so the tagged API contract suite fails deterministically in both settings cases (`:837` and `:1092`).

Reproduction:

```text
go test -tags unit ./internal/server -run TestAPIContracts -count=1
FAIL: TestAPIContracts/GET_/api/v1/admin/settings
FAIL: TestAPIContracts/GET_/api/v1/admin/settings_falls_back_to_config_oauth_defaults
```

Recommendation: update both fixtures with the eight new fields and defaults, then keep them synchronized with `dto.SystemSettings`.

### P2 - Capture sessions are not finalized on panic paths

- File: `backend/internal/handler/gateway_debug_capture.go:100`
- Dimension: Reliability / Resources
- Confidence: High

Capture finalization is invoked manually after each forwarding branch instead of being registered with `defer` immediately after a session starts. If forwarding or response conversion panics, Gin or the handler recovery logic can finish the HTTP request while the capture response file remains open and metadata stays unfinished. Repeated panic-triggering requests can leak file descriptors and leave permanently incomplete captures.

Recommendation: make session cleanup idempotent and defer it immediately after `beginGatewayDebugCapture`; pass the final status/error through a small state holder. Add a panic-path test that asserts the file is closed and metadata is finalized.

### P3 - Nested monitor body overrides have quadratic recursive scanning

- File: `backend/internal/service/channel_monitor_checker.go:425`
- Dimension: Performance
- Confidence: Medium

`monitorBodyOverrideNeedsNestedPatch` scans a subtree, then `appendMonitorBodyMergeOps` calls it again at each nested level. Deep chained objects therefore cause repeated subtree scans, unbounded recursion depth, and one `sjson.SetBytes`/`DeleteBytes` rewrite per generated operation. The input is admin-controlled, so the immediate exposure is limited, but deeply nested or large templates can create avoidable CPU and allocation spikes in each monitor run.

Recommendation: use one bounded DFS to generate operations, with maximum depth/node limits, or merge parsed objects in memory and serialize once.

## Validation

Passed:

- `go test ./internal/repository ./internal/service ./internal/handler ./internal/server`
- `npm run test:run -- src/views/admin/__tests__/SettingsView.spec.ts` (27 tests)
- `npm run typecheck`
- `git diff --check`

Failed:

- `go test -tags unit ./internal/server -run TestAPIContracts -count=1` due to the missing settings fixture fields described above.

## Notes

- The core HTTP first-byte timer covers response-header wait and response-body first byte, preserves the first byte for downstream readers, cancels the upstream request on expiry, and has focused repository tests.
- `/antigravity/v1/messages` calls the same handler but does not receive the settings context injected for the exact `/v1/messages` route. This is not listed as a defect because the requested scope explicitly names `/v1/messages`; include the alias in the shared timeout middleware if product intent is broader.
- No third-party API-format claims were accepted as high-confidence findings because official documentation verification was unavailable.
