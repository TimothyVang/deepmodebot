# Security, SSRF Egress, Scoped Idempotency, Rate Limits, and Testing

## 1. Outbound SSRF protection (DNS/socket IP pinning and redirects)

Any API that fetches user-supplied URLs, delivers webhooks, imports assets, or proxies OAuth callbacks faces Server-Side Request Forgery (SSRF) and DNS-rebinding TOCTOU attacks. Follow the `Anil-matcha/open-agent-connector` `ssrf.py` and `redirects.py` defense-in-depth pattern:

1. **Validate at the socket, not just URL parsing:** Checking `urlparse(url).hostname` before `fetch()` fails against DNS rebinding (`A 1.2.3.4` on lookup 1, `169.254.169.254` on connect) and IPv4-mapped IPv6 (`::ffff:127.0.0.1`), octal/hex IPs, or trailing dots.
2. **Resolve once and pin (`GuardedAnyIOBackend` + `GuardedTransport`):**
   - Resolve `getaddrinfo` inside the HTTP transport dialer.
   - Verify **every** resolved IP against `BLOCKED_IP_NETWORKS` (`127.0.0.0/8`, `10.0.0.0/8`, `172.16.0.0/12`, `192.168.0.0/16`, `100.64.0.0/10`, `::1/128`, `fc00::/7`, `fe80::/10`, `0.0.0.0/8`, multicast/unspecified).
   - **Always block cloud metadata (`169.254.0.0/16`, `fd00:ec2::254`, `metadata.google.internal`)** even when an internal admin flag enables `allow_private=True`.
   - Connect directly to the validated IP (preserving SNI / `Host` header for TLS) so the OS never re-resolves DNS.
3. **Hop-by-hop redirect validation:** Disable automatic redirects or implement an explicit redirect loop (max 3-5 hops). On every `3xx` `Location`:
   - Re-run full URL scheme (`https` only in prod) and IP-pinned guard checks.
   - Strip sensitive headers not in `SAFE_CROSS_ORIGIN_HEADERS` (drop `Authorization`, `Cookie`, `X-API-Key`, `Proxy-Authorization`) whenever origin changes.
4. **Hard resource caps:** Enforce connect/read/total timeouts and stream-read a strict max byte limit (e.g., `10 MiB`), aborting before buffering unbounded responses in memory.
5. **Return-URI validation (`validate_return_uri`):** For OAuth/checkout `return_uri` parameters, reject ASCII control characters, backslashes (`\`), whitespace, `@` userinfo (`https://trusted.com@evil.com`), non-HTTP(S) schemes (`javascript:`, `data:`), and origins outside an explicit exact-match allowlist.

## 2. Scoped idempotency (`Idempotency-Key`)

Non-idempotent `POST`/`PATCH` mutations (payments, emails, webhooks, resource creation, tool execution) need safe client retries without duplicate side effects. Follow `Anil-matcha/open-agent-connector` `idempotency.py`:

1. **Never use raw `Idempotency-Key` as a global key.** Scope it to the full authorization and action boundary:
   ```text
   scope_key = sha256(canonical_tuple(
     tenant_id, principal_id, action_id, connection_name, idempotency_key
   ))
   ```
   This prevents cross-tenant collisions and stops one action or principal from reading another's cached response.
2. **Bind canonical payload hash:** Canonicalize request parameters (RFC 8785 JCS or sorted-key UTF-8 JSON without floats ambiguity) and store `payload_hash = sha256(canonical_body)`.
3. **Durable coordination & three-state transition machine (never rely on an expiring lock alone):**
   - **New key:** Atomically insert `(scope_key, payload_hash, state='in_progress', fencing_token, expires_at)` using a **durable primary-store unique constraint** (DB row / transactional outbox — never a standalone expiring Redis `SET NX PX` lock, because lease expiry while a slow handler is still running or before its response commits permits duplicate side effects).
   - **In-progress collision:** If a concurrent duplicate arrives while `state='in_progress'`, return `409 Conflict` (or `425 Too Early`) with `Retry-After: 1` (never execute twice).
   - **Ambiguous outcomes & downstream propagation:** Derive a deterministic downstream idempotency key from `scope_key` when calling external side-effecting APIs, or commit side effects and the idempotency outcome together inside one DB transaction / outbox. Never blindly re-execute after a timeout or stale lease; reconcile downstream state with a higher fencing token before transitioning an in-doubt record to `completed` or `failed`.
   - **Completed replay:** If `payload_hash` differs, return `422` / `409 idempotency_key_reused_with_different_payload`. If `payload_hash` matches, replay the stored HTTP status, safe headers, and response body with `Idempotency-Replayed: true`.
4. **Failure handling:** Release or mark failed keys appropriately only when validation or pre-commit checks fail before any external side effect; retain completed responses for a bounded TTL (e.g., 24h).

## 3. Rate limiting and OWASP API Security Top 10

- **Standard headers:** Emit IETF `RateLimit-Policy: "default";q=120;w=60` and `RateLimit: "default";r=119;t=42` (`remaining`, `reset` seconds) plus `Retry-After` on `429`.
- **Fail-closed BOLA & BOPLA:** Enforce object ownership (`tenant_id` + `principal_id`) on every lookup by ID (Broken Object Level Authorization), and reject unknown or privileged request fields via strict allowlisted schemas (Broken Object Property Level Authorization / mass assignment).
- **Observability:** Propagate W3C `traceparent` and emit structured JSON logs keyed by `request_id`, `tenant_id`, `route_template`, `status`, and `latency_ms`.

## 4. Contract, fuzz, and security testing

| Check | Tool / Method | Catches |
|---|---|---|
| OpenAPI property fuzzing | **Schemathesis** (`schemathesis run openapi.json --checks all`) | Unhandled 500s, schema drift, stateful link breaks, response validation violations |
| Breaking spec diff | **`oasdiff breaking`** / **`buf breaking`** | Removed fields, tightened enums, changed status codes or types |
| Consumer-driven contract | **Pact** (when services/SDKs deploy independently) | Consumer assumptions broken by provider changes before integration deploy |
| SSRF negative tests | Local redirect server -> `169.254.169.254` / `127.0.0.1` + cross-origin header sink | DNS rebinding bypasses, unguarded redirects, leaked `Authorization` headers |
| Idempotency concurrency | Parallel identical requests + mismatched payload replay test | Double execution races and silent payload-mismatch replays |
