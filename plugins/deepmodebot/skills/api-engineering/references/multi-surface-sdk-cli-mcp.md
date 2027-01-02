# Multi-Surface Distribution: SDK, CLI, and MCP Servers

Ship HTTP APIs alongside first-class SDK, CLI, and MCP surfaces derived from one central OpenAPI/TypeSpec contract and error catalog.

## 1. Thin, idiomatic SDKs (`Seedance-3-API` and `open-agent-email`)

- **Central endpoint table:** Keep `BASE_URL` (overridable for staging/self-hosted/proxy tests) and an `ENDPOINTS` table in one module rather than scattering raw URL strings across methods.
- **Explicit timeouts and retry policy:** Never leave HTTP client timeouts infinite (`timeout=None`). Retry only on `429`, `502`/`503`/`504`, or network reset with bounded jittered exponential backoff, honoring `Retry-After`, and ONLY on safe/idempotent methods or mutations whose endpoint contract explicitly guarantees server-side idempotency — reusing the exact same `Idempotency-Key` and canonical payload within the documented retention window (never assume attaching an `Idempotency-Key` header makes an arbitrary upstream mutation safe to retry).
- **Sync vs async-job ergonomics (`Seedance-3-API` pattern):**
  - Provide non-blocking submit (`wait=False`) returning `{ request_id, status }` for webhook/queue callers.
  - Provide resumable `wait(request_id, poll_interval=..., timeout=...)` that handles `completed`, `failed`, and `cancelled` and embeds `request_id` in timeout errors so callers do not re-submit duplicate jobs.
- **Typed exceptions with remediation:** Surface `status`, `code`, `retryable`, `fix`, `docs`, and `request_id` directly on raised SDK errors (`Anil-matcha/open-agent-email` `errors.py` pattern).

## 2. Agent-ready CLIs (`SamurAIGPT/muapi-cli`)

Design CLIs for both human terminal users and autonomous coding agents:

1. **Deterministic exit codes (`exitcodes.py` pattern):** Map API/RFC 9457 outcomes to stable non-zero exit codes so scripts and agents branch cleanly without parsing prose:
   ```text
   OK = 0
   ERROR = 1
   AUTH_ERROR = 3
   RATE_LIMITED = 4
   NOT_FOUND = 5
   BILLING_ERROR = 6
   TIMEOUT = 7
   VALIDATION = 8
   ```
2. **Machine-first output flags:** Support `--json` / `--jsonl` on every command, write structured payloads to `stdout` and diagnostics/progress spinners to `stderr` (only when TTY), and support `--limit` / field projection to avoid flooding context windows.
3. **Cached OpenAPI introspection (`schema_introspect.py` pattern):** Cache `/openapi.json` locally with a bounded TTL (e.g., 1 hour) under the project/user cache dir so `cli schema <operation>` or dynamic payload validation works offline and fast without hitting the API on every invocation. Keep a `--refresh-schema` bypass flag.
4. **Never leak secrets in argv or logs:** Accept API keys via environment variables or stdin (`--token-stdin`), never positional flags that show up in `ps` or shell history.

## 3. MCP server exposure (two architectural patterns)

Choose the MCP tool topology based on action surface size and tenant authorization requirements:

### Pattern A: Curated typed tools (`muapi-cli` `commands/mcp_server.py`)

Use when exposing ~5-25 stable operations.

- **Explicit MCP annotations:** Declare `annotations: { "readOnlyHint": ..., "idempotentHint": ..., "destructiveHint": ..., "openWorldHint": ... }` on every tool so host harnesses apply accurate permission prompts.
- **Strict input and output schemas:** Pair `inputSchema` with explicit `outputSchema` (`_prediction_output_schema()` pattern) so MCP clients validate structured JSON results rather than scraping markdown text.
- **Structured tool errors:** Return `isError: true` with `{ "code", "retryable", "fix", "request_id" }` instead of swallowing failures into generic text strings.

### Pattern B: Progressive discovery meta-tools + scoped direct tools (`open-agent-connector` `mcp_service.py`)

Use when wrapping dozens or hundreds of SaaS connectors/actions where loading every JSON schema upfront would exhaust the LLM context window or expose unauthorized tools.

1. **Five discovery & execution meta-tools:**
   - `list_apps` (available integrations)
   - `list_connections` (caller's active tenant/principal connections)
   - `search_actions` (keyword/category search over action metadata)
   - `get_action_guide` (lazy-load exact `inputSchema`, auth scopes, and examples for one action)
   - `execute_action` (validates against schema, enforces idempotency key, runs SSRF/auth checks)
2. **Principal-scoped direct tools:** When pinning high-frequency direct tools alongside meta-tools, filter both `tools/list` and `tools/call` through `principal.can_access_action(action_id)` — never trust client-filtered tool visibility as authorization.
3. **Shared guardrails:** Route MCP `execute_action` through the exact same scoped idempotency, rate-limit, SSRF IP-pinning, and RFC 9457 error catalog middleware as the HTTP API.
