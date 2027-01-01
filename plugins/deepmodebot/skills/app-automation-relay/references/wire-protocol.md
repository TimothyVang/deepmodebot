# Relay wire protocol

The Blood adapter in `native/blood/relay_adapter.blood` supplies typed targets, observations, controls and actions. Both transports use the same mapping in `native/blood/relay_demo.blood`. The wire format is specific to this relay.

| Local RPC `op` | `args` | Result |
|---|---|---|
| `targets` | `{filter?}` | `{targetId, title, location, owned}[]` |
| `observe` | `{targetId, includeText?}` | Target revision, viewport, visible entries `{id, role, name?, value?, states}`, optional text |
| `act` | `{targetId, revision, id, op, value?, key?}` | `{ok, revision}`; a stale revision fails without dispatch |
| `waitFor` | `{targetId, textContains, timeoutMs?}` | `{matched, revision}`; a timeout is not success |

## Running the starter

- `dmb relay --mcp`: newline-delimited JSON-RPC on stdio. With no `DMB_RELAY_PORT`, the process owns its adapter. In the starter this is a demo form. Exposed tools end in `_targets`, `_observe`, `_act`, and `_wait`. `server/discover` supports the `2026-07-28` protocol; legacy clients can use `initialize`.
- `dmb relay --serve-relay`: provision a fresh shared secret in `DMB_RELAY_TOKEN` first. The daemon binds `127.0.0.1:0` and prints the URL and announcement path. The announcement contains the port, PID and app name, **not** the token. Never put the token in argv, tool arguments, or logs.
- For shared access, start `--mcp` with the selected `DMB_RELAY_PORT` and the same secret. Alternatively, POST `{"op":"targets","args":{}}` to `/rpc` with JSON content type and bearer authorization. Success returns `{ok:true,result}`; rejected operations return `{ok:false,error}`. `/healthz` also requires authentication. Stop the daemon you started after clients disconnect.
- `dmb relay --self-test` uses a private ephemeral port and secret, writes no discovery file, and checks the state from a separate MCP process. It requires curl on PATH and leaves host app configuration unchanged.

## Editing the Blood adapter

To try the adapter outside a checkout, run these commands in an empty directory
with Blood 0.0.24 and an installed Deepmode package. Use a shell that writes
UTF-8 files when redirecting output.

```sh
printf '%s\n' 'Package { name: "dmb" }' > package.blood
dmb relay --adapter-source > relay_adapter.blood
blood check
blood lint
blood test
```

The standalone test exercises the in-memory form. Edit `relay_demo_targets`
and `relay_demo_observe` to describe the selected app, `relay_demo_apply` to
validate and dispatch actions, and `relay_demo_sample` to sample state once.
The transport repeats samples until the requested state appears or the
deadline expires. Blocking the adapter would prevent other clients from acting.

To integrate changes, replace `native/blood/relay_adapter.blood` in a development
checkout with the tested file. Keep its namespace and function signatures.
Run `blood run dmb.main -- relay --self-test` from the checkout root while
the demo contract is intact. For a different app, adapt the demo assertions
in `relay_proof.blood` and test against an authorized instance. The installed
binary never loads edited source at runtime.

## Porting to a shared native app

Pin the adapter to the explicitly selected target. Keep one app attachment and serialize revision checks with mutations. Never persist a native element pointer or an ID across revisions. Use target notifications for invalidation and waits; if the API only supports polling, bound the interval, timeout and snapshot size.

When clients must automatically share and release a native handle, add per-client leases tied to a live connection. On final disconnect, release only resources the relay owns. Do not rely on a PID or announcement alone to establish identity or ownership. The starter uses explicit port selection and process lifetime, not lease discovery or automatic shutdown.
