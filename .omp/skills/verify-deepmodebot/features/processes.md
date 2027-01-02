# Windows process ownership

Run `dmb verify-control doctor` first. Use Windows, repo-local `TMP`/`TEMP`/`TMPDIR`, and an exclusive build lease. Never terminate another session's processes.

Run `npm run test:blood` from the repository root. For live Windows process ownership checks, create finite benign child process trees, named events and held process handles. Verify stdin closure, supervisor termination, an exited intermediate retaining stdout, direct/shell deadlines and nested descendants. Every observed descendant must exit and pipes must drain; exit code alone is insufficient.

Deadline fixtures first reach actual tree readiness before the bounded deadline begins. Bootstrap remains bounded by the fixture lifetime and is reported separately from the deadline phase. No fake processes/PIDs, mocked timeout/kill/clock, sleep-based synchronization, removed assertions or retry-until-green.

Argument/stdin and unsigned-exit propagation checks use a separate bounded 15-second process-start/exit allowance; they still require exact output, environment and exit values. That allowance is not a product latency target.

The supervisor assigns child trees to a kill-on-close Win32 Job Object without silent launcher breakaway. Verify process death and pipe drain directly; process ownership does not establish OS credential isolation or provider-side generation/billing cancellation.

Retain any readiness/cleanup failure and controller diagnostics. Fresh verification follows any ownership/coordination repair; do not erase or reclassify prior failures.

## Test world copies

Run `node --test test/world.test.mjs` against the checkout's `dmb`. In a disposable project, pair an old slot record with a replacement copy's PID. `world stop` must report zero ended and leave the replacement serving the same world. `world run` must refuse the occupied port without resetting it. Repeat shutdown with a legacy PID-only record. Then close a verified copy's listener without exiting. `world stop` must report one ended, the app process must be gone and the slot record removed.

## Live page

Run from a disposable project: `dmb live-view open --no-browser`, then `plan`, `visual`, `proof` and `ask "Ship it?" --choices "Yes|No"`. Open the printed address in a browser and press an answer. `ask` must print that answer and the page must show it. Without the token the address must return 401. A second `open` must print the same address. After `done` the page must say it is finished, and `stop` must end the process and remove `.scratch/live-view/session.json`.
