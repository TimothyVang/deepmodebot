---
name: api-engineering
description: "Contract-first HTTP/REST/GraphQL/gRPC API design, OpenAPI/TypeSpec specs, RFC 9745/8594 versioning, RFC 9457 Problem Details, keyset cursor pagination, async 202 jobs, multi-provider gateway failover, webhooks, SSRF egress, scoped idempotency, rate limits, contract testing, and SDK/CLI/MCP distribution. Not for databases/monorepos, event/dataset byte replay, or secret vaults."
metadata:
  as-of: "2027-01-02"
---

# API Engineering

Use when designing, reviewing, securing, testing, or exposing HTTP/REST, GraphQL, gRPC, webhook, WebSocket, or API-backed SDK/CLI/MCP surfaces. Patterns synthesize `Anil-matcha` and `SamurAIGPT` API architectures with IETF, OpenAPI, OWASP, and Standard Webhooks specifications.

| Reference | Read when |
|---|---|
| `references/contracts-versioning-and-errors.md` | Authoring OpenAPI 3.1/3.2 or TypeSpec contracts, choosing REST/gRPC/GraphQL, adding RFC 9745/8594 deprecation headers, designing RFC 9457 error catalogs, or signing keyset pagination cursors |
| `references/async-gateways-and-webhooks.md` | Building `202 Accepted` async job flows, multi-provider cooldown/failover dispatchers, HMAC/Ed25519 webhooks with dual-secret rotation, or SSE/WebSocket reconnect streams |
| `references/security-idempotency-and-testing.md` | Hardening outbound SSRF DNS/IP pinning and redirect hops, scoping `Idempotency-Key` storage, emitting IETF `RateLimit` headers, enforcing BOLA/BOPLA, or running Schemathesis/Pact/`oasdiff` |
| `references/multi-surface-sdk-cli-mcp.md` | Shipping SDKs, agent-ready CLIs with typed exit codes and cached schema introspection, or MCP servers (curated `outputSchema` tools vs progressive discovery meta-tools) |

## Scope boundaries

- **Databases, monorepos, ORMs, domain ontologies, and internal event/dataset schemas** -> `skill://software-architecture`.
- **Credential storage, `.env`, OAuth/OIDC brokers, MFA, and secret rotation infrastructure** -> `skill://secrets-and-auth`.
- **Server runtime hot paths, epoll/io_uring, caching, and general backend perf** -> `skill://domain-rules`.
- **Harness setup, MCP protocol config, and agent SDK selection** -> `skill://agent-harnesses`.

## Non-negotiable rules

1. **Contract before implementation.** Keep OpenAPI 3.1/3.2, TypeSpec, or `.proto` as the single source of truth; lint specs (`spectral`/`redocly`/`vacuum`) and gate breaking changes (`oasdiff`/`buf breaking`) in CI.
2. **Actionable machine errors.** Return RFC 9457 `application/problem+json` with a documented `code`, `retryable` boolean, `fix` guidance, and `docs` link (`errors.py` catalog pattern). Never leak stack traces, internal hostnames, or raw secrets.
3. **Bind and sign cursors.** Use keyset pagination with deterministic tie-breakers instead of `OFFSET`; bind opaque cursors to the query filter/sort hash and authenticate them with HMAC-SHA256 or AEAD.
4. **Never block HTTP workers on slow jobs.** Return `202 Accepted` with `request_id`, `Location`, and `Retry-After`; expose resumable status polling with explicit terminal states (`completed`, `failed`, `cancelled`).
5. **Fail closed on webhook and return-URI checks.** Validate raw body bytes with constant-time `timingSafeEqual`, bounded timestamp tolerance (`300s`), and multi-secret rotation windows. Reject unconfigured secrets or keys (`return True` when secret is unset is a critical vulnerability).
6. **Pin outbound sockets and scope idempotency.** Resolve DNS once, block `169.254.0.0/16` metadata and private networks on the connected socket, re-check every redirect hop, strip cross-origin auth headers, and scope `Idempotency-Key` to `(tenant_id, principal_id, action_id, connection_name, key)` plus canonical payload hash.
7. **Verify against the real wire contract.** Run Schemathesis OpenAPI fuzzing, Pact consumer contracts when teams deploy separately, SSRF redirect-hop tests, and concurrent idempotency race tests.
8. **Derive SDK, CLI, and MCP from one contract.** Give CLIs semantic exit codes and cached schema introspection; give MCP tools explicit `readOnlyHint`/`idempotentHint`/`outputSchema`/`isError`, or progressive discovery meta-tools when action counts grow large.
