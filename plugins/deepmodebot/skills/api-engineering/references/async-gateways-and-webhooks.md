# Async Jobs, Multi-Provider Gateways, Webhooks, and Streaming

## 1. Async 202 Accepted job lifecycles

Never hold synchronous HTTP request threads open for multi-second media generation, batch exports, or external LLM pipelines.

1. **Submit (`POST /v1/predictions`):** Validate inputs synchronously before enqueueing. Persist a durable job row and return `202 Accepted` with `Location: /v1/predictions/{request_id}/result`, `Retry-After`, and `{ "request_id": "...", "status": "queued" }`.
2. **Poll (`GET /v1/predictions/{request_id}/result`):** Expose explicit, exhaustive lifecycle states (`queued`, `running`, `completed`, `failed`, `cancelled`) and `ETag`/`If-None-Match` or `Cache-Control: no-store` as appropriate.
3. **Resumable client support (`Anil-matcha/Seedance-3-API` pattern):**
   - Provide `wait=False` on submission to return `request_id` immediately for event-driven callers.
   - Provide resumable `wait(request_id, timeout=...)` polling that treats `completed`, `failed`, and `cancelled` as terminal and includes `request_id` on timeout errors so callers can resume polling instead of re-submitting duplicate paid work.
4. **Cancellation (`POST /v1/predictions/{request_id}/cancel`):** Make cancellation idempotent; return current terminal state if already completed.

## 2. Multi-provider gateway failover and cooldowns

When routing requests across multiple upstream model or API providers (synthesized from `SamurAIGPT/pixelrelay` `cooldown.py` and `gateway/dispatcher.py`):

1. **Pre-dispatch capability validation:** Fail fast before touching any upstream provider. Check model/endpoint capability constraints (e.g., reject `is_image_edit` jobs missing `input_image` with `422` immediately instead of burning provider retries).
2. **Provider capability filtering:** Resolve `candidates = providers_for(job.model)` rather than hardcoding global fallback lists.
3. **Monotonic cooldown tracker (`CooldownTracker`):**
   - Key cooldowns by `(provider_id, capability_or_model)`.
   - Store `expires_at` using a **monotonic clock** (`time.monotonic()` / `Instant::now()`), never wall-clock `time.time()`, so NTP jumps never extend or clear outages.
   - Trigger cooldown on `429`, `502`/`503`/`504`, or network timeouts (respecting upstream `Retry-After` up to a max cap). Never cool down a provider on caller `4xx` validation errors (`400`/`401`/`403`/`422`).
4. **Attempt ledger and bounded failover:** Record `(provider, attempt, status, latency_ms, error_code)` per dispatch; fail over only across `providers_remaining` that are not in cooldown and only when the operation is safe to retry (idempotent or pre-commit). If all providers are in cooldown, probe one half-open canary or return `503` with `Retry-After` matching the earliest cooldown expiry.

## 3. Webhooks: fail-closed verification and dual-secret rotation

Prefer [Standard Webhooks](https://www.standardwebhooks.com/) (`webhook-id`, `webhook-timestamp`, `webhook-signature`) for new webhook contracts, or support legacy `t=<unix>,v1=<hex>` headers (`Anil-matcha/open-agent-email` `sdks/typescript/src/webhooks.ts`) where an upstream already emits Stripe-style headers.

### Verification rules

- **Standard Webhooks format (symmetric & asymmetric):**
  - **Signed content:** `<webhook-id>.<webhook-timestamp>.<raw_utf8_body>` over the exact raw request bytes before JSON parsing or whitespace normalization.
  - **HMAC-SHA256 (`whsec_<base64>`):** Strip the `whsec_` prefix and base64-decode the secret key; parse space-delimited entries in `webhook-signature` (`v1,<base64_sig> v1,<base64_rotated>`).
  - **Asymmetric Ed25519 (`pk_`):** Verify space-delimited `v1a,<base64_sig>` signatures against the same `<webhook-id>.<webhook-timestamp>.<raw_utf8_body>` payload.
- **Stripe / `open-agent-email` `t=...,v1=...` format:** Compute HMAC-SHA256 over `<t>.<raw_utf8_body>` and parse comma-delimited `v1=<hex>` signatures (`t=...,v1=<old_or_new>,v1=<rotated>`).
- **Anti-replay window:** Reject missing or non-numeric timestamps and timestamps outside `abs(now - t) <= 300` seconds (`DEFAULT_TOLERANCE_SECONDS = 300`).
- **Dual-secret zero-downtime rotation:** Verify every candidate signature matching the expected version prefix (`v1,` / `v1a,` or `v1=`) in constant time (`crypto.timingSafeEqual` / `hmac.compare_digest`) and accept only if `anyMatch` is true (never early-return on the first mismatch). Keep dual signing active for 24h during rotation.
- **Hard fail-closed rule:** Reject `SamurAIGPT/pixelrelay`'s `webhook_verify.py` anti-pattern of `return True` when `signing_secret` or `public_key` is unset. An unset verification key MUST raise or return `false` (`401`/`500`) in every environment; tests must pass an explicit test secret (e.g., `whsec_...`) rather than bypassing verification when unset.

### Outbound webhook delivery hygiene

- Require HTTPS targets passing SSRF IP-pinning (`references/security-idempotency-and-testing.md`).
- Set short connect/read timeouts (e.g., 5s connect, 10s total), disable redirects or re-validate every hop, retry with jittered exponential backoff and DLQ, and expose `webhook-id` so receivers can deduplicate at-least-once deliveries.

## 4. Real-time streaming (SSE and WebSockets)

- **Prefer SSE for server-to-client feeds:** Plain HTTP/2 multiplexing, built-in `Last-Event-ID` resume, and `retry: <ms>` pacing without connection-upgrade proxies.
- **WebSocket client resilience (`Anil-matcha/open-agent-email` `listen.ts`):**
  - Normalize `https:` -> `wss:` (`http:` -> `ws:` only for local dev).
  - Use an `AsyncGenerator` or bounded queue with exponential backoff (`1000ms` base up to `30000ms` cap + jitter) and heartbeat pings (`pingIntervalMs: 25000`, closing stale sockets that miss pong).
  - **Auth warning:** Putting long-lived `api_key` values in WS query strings leaks credentials into reverse-proxy, CDN, and browser history logs. Use `Authorization` headers on non-browser clients, or exchange an authenticated `POST /v1/ws-ticket` for a single-use, 30-second opaque ticket.
