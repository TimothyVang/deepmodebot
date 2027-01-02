# Contracts, Versioning, Errors, and Pagination

## 1. Contract-first specifications

Author the wire contract first and generate or validate server handlers, client SDKs, CLI flags, and MCP schemas from that artifact.

- **REST/HTTP:** Use OpenAPI 3.1+ (aligned with JSON Schema 2020-12; OpenAPI 3.2 adds streaming media types and richer tag/operation metadata). Use **TypeSpec** when maintaining multi-surface APIs that emit OpenAPI, JSON Schema, and typed SDKs from one model.
- **gRPC:** Use `.proto` with `buf lint` and `buf breaking` for internal service-to-service low-latency or streaming RPC.
- **GraphQL:** Require persisted/allowlisted queries in production, strict query depth and cost limits, and explicit field-level auth checks.
- **Automated lint and diff gates:** Run Spectral, Redocly CLI, or Vacuum on every spec change, and run `oasdiff breaking` against the previous released spec in CI. Never ship hand-edited docs that diverge from runtime validation.

## 2. Protocol selection

| Surface | Default choice | Avoid unless forced |
|---|---|---|
| Public developer or webhook API | REST + OpenAPI 3.1 + JSON | Raw gRPC over public browsers without gRPC-Web/Connect |
| Internal high-throughput RPC | gRPC / Connect + Protobuf | Undocumented ad-hoc JSON RPCs |
| Multi-entity UI aggregation | BFF REST endpoints or GraphQL with persisted queries | Unbounded public GraphQL introspection and arbitrary nesting |
| Long-running AI/media inference | `202 Accepted` + status polling + webhook/SSE/WS | Synchronous 5-minute HTTP holds |

## 3. Evolution and deprecation (RFC 9745 and RFC 8594)

Prefer additive evolution (optional request fields, new enum variants handled tolerantly by clients, new endpoints) over version bumps. Bump a coarse major version (`/v1/` -> `/v2/` or versioned media type) only for incompatible semantics or removals.

When retiring an endpoint or field, emit standard headers and measure real caller traffic before removal:

```http
Deprecation: @1798761600
Sunset: Sat, 01 Jan 2028 00:00:00 GMT
Link: <https://docs.example.com/migrations/v2>; rel="deprecation"
Link: <https://docs.example.com/sunset/v1>; rel="sunset"
```

- `Deprecation` ([RFC 9745](https://www.rfc-editor.org/rfc/rfc9745)): structured HTTP `@<unix-seconds>` date when deprecation takes effect.
- `Sunset` ([RFC 8594](https://www.rfc-editor.org/rfc/rfc8594)): HTTP-date when the endpoint is expected to become unresponsive.
- `Link` ([RFC 8288](https://www.rfc-editor.org/rfc/rfc8288)): migration guide URL (`rel="deprecation"` or `rel="sunset"`).

## 4. RFC 9457 Problem Details and actionable error catalogs

Standardize all `4xx`/`5xx` JSON responses on [RFC 9457](https://www.rfc-editor.org/rfc/rfc9457) (`Content-Type: application/problem+json`). Pair standard problem fields with machine-actionable catalog metadata modeled on `Anil-matcha/open-agent-email` (`errors.py`: `ErrorCode(status, meaning, retry)` `CATALOG` + `fix`/`docs` fields):

```json
{
  "type": "https://api.example.com/errors/rate-limited",
  "title": "Rate limit exceeded",
  "status": 429,
  "detail": "Tenant quota of 120 requests/min exhausted for POST /v1/jobs.",
  "instance": "/v1/jobs?req=req_01J9X",
  "code": "rate_limited",
  "retryable": true,
  "fix": "Honor the Retry-After header and retry with jittered exponential backoff.",
  "docs": "https://docs.example.com/errors/rate-limited",
  "request_id": "req_01J9X"
}
```

- **Single central catalog:** Define every error code once with `(http_status, code, meaning, retryable, default_fix, docs_url)` so server responses, SDK exceptions, CLI exit codes, and docs stay aligned.
- **No leakage:** Never include SQL text, stack traces, internal IPs, or authorization header fragments in `detail`. Map unknown internal failures to a generic `500` `internal_error` with `request_id` for server-side trace lookup.
- **400 vs 422:** Use `400 Bad Request` for malformed syntax/JSON/headers and `422 Unprocessable Content` for syntactically valid JSON that fails domain validation, listing field-level `errors: [{ "pointer": "/items/0/qty", "detail": "must be >= 1" }]`.

## 5. Keyset pagination, filtering, and signed cursors

Avoid SQL `OFFSET`/`LIMIT` on large or mutating datasets (`O(n)` scans, duplicate/skipped items on concurrent inserts).

1. **Deterministic sort key:** Order by a unique tie-breaker such as `(created_at DESC, id DESC)` backed by a matching composite index.
2. **Clamp page size:** Enforce `1 <= limit <= max_limit` (e.g., default `50`, max `100` or `200`).
3. **Opaque, tamper-evident cursor:** Encode the tuple `(sort_values, last_id, filter_hash)` in URL-safe base64 and authenticate it with HMAC-SHA256 (or encrypt with AEAD if keys/timestamps are sensitive).
4. **Verify filter binding on decode:** Recompute `filter_hash` from the incoming request's `filter`, `sort`, and `tenant_id`; reject mismatched cursors with `400 invalid_cursor` so a cursor cannot be replayed across filters or tenants.
5. **Consistent envelope:** Return `{ "data": [...], "page": { "next_cursor": "...", "has_more": true } }` or RFC 8288 `Link: <...>; rel="next"`.
