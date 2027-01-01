# Deepmode in Blood

The npm launchers run the Blood CLI. Building, running and packaging Deepmode requires no Rust installation.
Historical comparisons use an isolated reference executable. Run `dmb --runtime` to identify the executable
you actually launched. The Blood build prints `deepmodebot-runtime:blood`.

## Compatibility

Some Python evaluation tools under `evals/` have not been ported to Blood yet.
A successful build or unit test run alone does not establish release parity;
the npm suite and the guardrail comparison must pass as well.

The npm launchers and some comparison tests use Node. The npm package ships the catalogs
and templates in `native/data` alongside the Blood sources.
Existing plugins, Studio assets and evaluation fixtures keep their original
formats. The runtime does not dispatch missing commands to Rust.

## Agent instruction checks

Run `dmb gate agents check --json` after renaming package scripts. In managed
check lists, the Blood CLI reports the file and line of an obsolete
`npm run NAME` or `npm test` command. It reads the root package manifest
without executing any scripts. Personal notes are outside this check.
The JSON engine field identifies this implementation as `blood`.

Restore a missing script if it is still required. Otherwise preview changes
with `dmb gate agents build --dry-run` and review them before writing with
`dmb gate agents build`.

## Loop cost reporting

Each loop summary includes `invocation_cost` for the current invocation.
`priced_attempts` counts harness attempts that reported a price, including
zero. `unpriced_attempts` counts attempts without price data. Retries and
fallbacks count separately even within one iteration.

`reported_usd` is the sum of known prices, or `null` when none were reported.
If any attempt is unpriced, treat the amount as partial. The existing
`spent_usd` budget counter can include spending carried over on resume.

## Statechart checks

Blood runs SANY and TLC, schedules rule checks, analyzes counterexamples
and renders diagrams. Set TLA2TOOLS to the absolute path of the pinned
jar and JAVA to the Java executable, or use mise for tool discovery.

`dmb statechart SPEC.tla` reads the adjacent `SPEC.cfg` and writes the report,
logs and available diagram in `SPEC-chart` beside the model. Use `--config FILE`
and `--out NEW_DIR` to override these paths. A nonempty destination is refused.

`dmb statechart check SPEC.tla [--config FILE]` writes JSON containing
the checked graph, verdicts, raw TLC outputs and their rule indexes.
`dmb statechart report SPEC.tla [--config FILE]` returns a JSON object
with an exit code and a files map containing report.md, plain logs and
chart.mmd when a chart is available. Add `--out NEW_DIR` to write them
together in a new directory and print the report. Existing files are preserved.
All three commands work without Node.
Exit 0 means the checks passed, 1 means a violation, and 2 indicates
a command or checker error. The plugin adds cancellation and custom JavaScript view callbacks.

Run the recorded comparisons with Node 24 or newer. The live suites also
require Java and the [pinned TLC jar](../../plugins/deepmodebot/skills/statechart/references/tooling.md)
in `TLA2TOOLS`. All three commands take the path to a built Blood executable.

```sh
node native/blood/statechart.test.mjs "$DMB_BIN"
node native/blood/statechart.native.mjs "$DMB_BIN"
node native/blood/statechart.live.mjs "$DMB_BIN"
```

## Stage release binaries

Run `dmb prebuilt stage artifacts` from the package root. It reads
`artifacts/win32-x64/dmb.exe`, `artifacts/linux-x64/dmb` and
`artifacts/darwin-arm64/dmb`. Each platform must test its own binary
before upload. Staging checks the embedded Blood marker without running
foreign executables, copies the files into `prebuilt/` and writes
`prebuilt/manifest.json`. Run `dmb prebuilt verify` to check the package
version, runtime and all three SHA-256 digests.

Run `dmb prebuilt pack .scratch/local-release` from the repository root to
package the running Blood executable. Create `.scratch` first if needed.
The destination must be new. Blood asks npm for its file list, copies the
selected files into a private staging folder, replaces any prebuilt files
with the local executable and its manifest, and checks the final archive
listing. The command runs npm offline with lifecycle scripts disabled and
prints the archive metadata as JSON. It requires Node.js and npm.

For a multi-platform archive, stage the three artifacts as above and run
`dmb prebuilt pack .scratch/full-release --staged`. This verifies all three
digests before packing. Neither command publishes the archive.

To populate a clean package directory without creating an archive, use
`dmb prebuilt stage-local <trusted-executable>`. It runs the supplied
executable with `--runtime` and `--version` before staging it.

## Install the native commands offline

Extract a trusted Deepmode release archive and keep the package directory in
place. From that directory, run the matching executable for your platform.
Use `prebuilt/linux-x64/dmb build-native --prebuilt` on Linux,
`prebuilt/darwin-arm64/dmb build-native --prebuilt` on macOS, or
`.\prebuilt\win32-x64\dmb.exe build-native --prebuilt` in PowerShell.
On Unix, enable execute permission on the extracted executable first if needed.

The Blood installer checks the package identity, version, runtime marker and
manifest digest before copying the six native commands to
`$DEEPMODEBOT_HOME/bin` (by default `~/.deepmodebot/bin`). Keep the extracted
package available for assets. The installer leaves PATH, agent configuration
and automatic updates unchanged. This path requires no npm, Node, compiler
or agent client. Use `dmb-studio --help` for usage. Running `dmb-studio`
without arguments starts Studio.

## Build from a checkout

Put [Blood 0.0.24](https://github.com/anomalyco/blood/releases/tag/v0.0.24)
and Clang on PATH. Windows needs MSVC and Windows SDK libraries, including
`winsqlite3`. Linux and macOS link SQLite with FTS5. On Linux, install the
SQLite development package.

On Windows, a plain `blood test` in the root or `native/blood` runs two groups through the
checkout's `blood.cmd`: first every ordinary test on half the processors (at
most 12), then the `merge-queue` Git tests on up to four workers. Both groups
always run, and either one failing fails the command. Any other selection runs
one test at a time. Set `BLOOD_JOBS` to run everything as one group with that
many workers. When PATH selects the Git for Windows `cmd` launcher,
tests use the same installation's `mingw64\bin\git.exe` directly if available.
Test deadlines are unchanged.

For cached x64 Windows test verdicts, run `.\blood.cmd setup-test-sdk` once
per checkout. This downloads the [Microsoft 10.0.19041.5 x64 SDK](https://www.nuget.org/packages/Microsoft.Windows.SDK.CPP.x64/10.0.19041.5),
checks its SHA-256 and extracts the import and runtime libraries under
`.scratch`. Blood 0.0.24 cannot fingerprint some newer SDK archives.
Run `.\blood.cmd test` from a regular terminal with Visual Studio C++ Build
Tools installed. An explicit `LIB` takes precedence. Without setup, tests
still run with the installed SDK and may not reuse verdicts. The setup
does not change `blood build`, global paths or installed SDKs.

The root `workspace.blood` selects the package in `native/blood`. Run the CLI
directly from the checkout without npm, Node, Rust or Python.

```sh
blood run dmb.main -- --runtime
blood run dmb.main -- --version
blood run dmb.main -- check --root .
```

For a standalone install in your Deepmode home directory, run
`blood run dmb.main -- build-native`. For npm launcher development,
unset `DMB_BIN` and invoke the wrapper from the repository root.

```sh
node bin/deepmodebot.mjs --runtime
node bin/deepmodebot.mjs --version
```

Run `blood run dmb.main -- prebuilt cache native/target/blood` from the
repository root to populate the executable cache without Node.js. Blood
checks a temporary copy against the running executable and probes its
runtime and version before publishing it. The command prints the chosen
path. The [npm launcher](../../bin/blood-source.mjs) reuses a fresh build
without requiring a compiler and calls the same command on a cache miss.

The default executable path is
`native/target/blood/release/dmb` (`dmb.exe` on Windows). If Windows locks
`dmb.exe` during a source change, the launcher builds and reuses
`release/next/dmb.exe`. Keeping the filename lets nested CI steps run the
same build rather than an installed copy. Use the launcher to select a
current build when another session is running. Set
`DMB_BLOOD_TARGET_DIR` to change the directory above `release/`.
`DMB_BIN` explicitly selects an existing executable and bypasses automatic
selection.

Outside a Git checkout, the [launcher](../../bin/deepmodebot.mjs) uses a
packaged binary for Windows x64, Linux x64 and macOS arm64. It checks the
Blood manifest, SHA-256 digest and version. A missing or invalid binary on
these targets is an error. Other targets attempt a source build and require
a compatible toolchain. Keep the package data with the executable. The
launcher sets `DMB_PACKAGE_ROOT` so commands can locate their assets.

## Test the port

From the repository root, run `npm run test:package` to build a local
tarball and install it offline in an isolated consumer directory under
`.scratch`. The test checks all six CLI aliases, the runtime and version,
the packaged rule catalog, and the Blood sources and data files. To test
an existing build, pass its path after `--`. Release jobs use
`npm run test:package -- --staged --keep` to check all three prebuilt digests
and run the host binary from the installed archive. The publish step uses
that same verified file at `.scratch/deepmodebot-release.tgz`. For a local
single-platform archive, run `npm run test:package -- --keep`.

Run the compiler checks and unit tests from `native/blood`. For a standalone
build on Windows, use `-o dmb.exe`.

```sh
blood check
blood lint
blood test
blood build -o dmb
./dmb --runtime
```

The [Blood CLI suite](../../test/cli) compares command output, tool discovery,
GitHub review context, PR workflows, plugin validation, shared memory stores,
provider listings, research cache behavior, verification evidence and board
freshness. Startup and recovery checks compare SQLite events, session pointers
and interrupted loops. OMP checks cover MCP negotiation, error responses,
resource reads, discovery, and local run and task execution. A disposable
health probe exercises binary rollback. Agent instruction checks cover
preview and write behavior, backup contents, marker repair, mirrored skills
and refusal to write through directory links. Personal instruction writes
require a preview that resolves to the isolated test home.
Quality checks compare scan rankings and Git diffs with independent caches.
Each CLI checks the other's receipts and acknowledgments for staged changes,
expired approvals and edited records.
The suite uses Git, the same system SQLite library as the CLI and a release
Rust reference. For sealed PR reviews, it runs a copy of its own executable
as a synthetic reviewer. It also runs as an offline `gh` for GitHub App
status, installation checks, polling, PR overlap, comments and roadmap sync.
The scanner cases compare performance findings, motion storyboards and
structure indexes in isolated Git repositories. Media cases compare SVG and
PNG bytes across brands and reruns, then check decoded pixels.
The PR thread tests replay offline issue comments, compare text and HTML
output, and exercise live refresh with a local arena server.
Offline worktrees cover update previews, local copy updates and cleanup
refusals for dirty worktrees. The GitHub App cases compare configuration
bytes before and after each read-only command and verify the fixture
executable's SHA-256 digest.
Install comparisons use disposable homes and a local plugin package. Unix
also exercises an empty uninstall with a stand-in for crontab. Windows skips
that case to keep the real task scheduler untouched. Git hook cases pass
command strings to the guard in disposable worktrees with no remote.
Board lifecycle cases compare session pointers and SQLite records after
successful changes and rejected requests.

Loop comparisons cover review consensus, audit baselines, sprint manifests,
protected inputs and private holdouts. The runner stages its own offline
OMP harness to test retries, price reporting, checkpoint resumption and
rollback with separate staged and unstaged edits.
The suite also launches Blood proof workers to check parallel execution, lock release
after timeouts and the receipt hash for bounded output on both pipes.
A Blood server listens on an ephemeral loopback port for GitHub trending
searches and catalog updates. It also serves synthetic OpenAI, Anthropic and
Google responses for plain and read-only tool turns. The suite compares
request bodies and SQLite run records without contacting external services.
It also exercises research sources, cache sharing and expiration, plus media
metadata, channel redirects, retry responses and rendered files.

The remaining integration suites use Node 24 for assertions, `node:sqlite` and
loopback servers. Each suite builds the [offline Blood tools](../../test/fixtures)
once unless `DMB_TEST_FIXTURE_BIN` points to an existing fixture executable.
Use a release reference on Windows because the debug direct loop can exhaust
its thread stack.

From the repository root, after the launcher build above, run these examples
in Bash. Append `.exe` to both executable paths on Windows. Adjust the paths
if you changed either target directory.

```sh
mkdir -p .scratch/rust-reference
git archive 4e49037ba49a3ebbce0ee60b91e8623e303bba34 native plugins | tar -x -C .scratch/rust-reference
cargo build --release --locked --manifest-path .scratch/rust-reference/native/Cargo.toml --bin dmb --bin dmb-gate
candidate="$PWD/native/target/blood/release/dmb"
reference="$PWD/.scratch/rust-reference/native/target/release/dmb"

blood run parity.main -- "$candidate" "$reference"
node native/blood/studio_extra.test.mjs "$candidate" "$reference"
node native/blood/provider_login.test.mjs "$candidate" "$reference"
```

For the full [CI comparison set](../../.github/workflows/test.yml) and the
separate npm launcher tests, reuse those paths.

```sh
export DMB_TEST_FIXTURE_BIN="$PWD/.scratch/offline-fixture"
(cd test/fixtures && blood build -o "$DMB_TEST_FIXTURE_BIN") || exit 1
blood run parity.main -- "$candidate" "$reference" || exit 1
for suite in native/blood/*.test.mjs; do
  node "$suite" "$candidate" "$reference" || exit 1
done
DMB_BIN="$candidate" npm test
```

## Working with the CLI

- **Task boards.** `dmb start`, `note`, `checkpoint` and `resume` share the
  SQLite task boards. `dmb prove --slug task`, revalidation and stop hooks
  can execute recorded commands. Only use them in trusted repositories.
- **Quality and maps.** Run `dmb gate quality scan --functions --top 10 --no-receipt`
  for source metrics or `dmb gate quality diff --json` for a Git comparison.
  `dmb map overview . --offline --no-orca --json` refreshes a local workspace map.
  The workspace map indexes tracked Blood declarations. Use
  `dmb gate map --root native/blood` to include untracked source files and
  `dmb gate quality scan --functions --no-receipt native/blood/main.blood`
  to measure the CLI entry point. The scanner skips effect lists, foreign
  bindings without bodies and example declarations inside raw strings.
- **Studio.** `dmb studio --no-open` starts the service. `dmb serve --stdio`
  runs the Studio MCP server. Keep HTTP on loopback and protect the Studio
  database and access token. Studio can run local tools. The `worktree` tier
  separates Git changes but provides no OS isolation. The `local` and `none`
  tiers use the repository directly.
- **Evaluation.** Impact grading, scheduling, frozen reports and effort notes
  run in Blood. For example, `dmb verify-control run --id audit-1 impact -- report --id pilot-1`
  reads the pinned experiment in `.scratch/impact/pilot-1` and records its
  output in `.scratch/evidence/audit-1`. An incomplete report exits with 1.
  Use `effort --help` in place of `report --id pilot-1` to see required fields.
  To watch one or more pinned runs, use
  `dmb verify-control run --id monitor-1 impact -- dashboard --id pilot-1 pilot-2 --port 0`.
  Blood prints the loopback URL and serves the packaged dashboard until you
  press Ctrl+C. The default port is 8768. Use `--store FILE` to include
  aggregate failure counts. Each refresh reads the current evidence again.
  To compare two Git revisions, replace `--controls` in the plan command below
  with `--model PROVIDER/MODEL --baseline HEAD~1 --candidate HEAD --max-cost 1 --max-time 5m`.
  Planning records the installed OMP version and pins both commits. Live runs
  require `--allow-model-runs` and repeat preflight before launching OMP.
  For a single-skill experiment, set both revisions to the same commit and
  add either `--retire-skill NAME` or `--compress-skill NAME`. Blood checks
  dependencies before retirement and requires a byte reduction for compression.
  Only the candidate receives the change. Inspect a pinned tree or preview
  edits without a model or Docker using either command below.

  ```sh
  dmb verify-control run --id deps-1 impact -- skills inspect --ref HEAD --skill deepmodebot
  dmb verify-control run --id edits-1 impact -- skills preview --ref HEAD --skill deepmodebot
  ```
- **Sandbox execution.** Docker requires a local daemon and the preinstalled
  `node:24-slim` image. SSH requires explicit opt-in and an existing host
  key. Only explicit sandbox execution runs in the container or on the SSH
  host. Ordinary harnesses run on the host.
- **Sandbox proxy.** Local and worktree boxes accept `proxy_rules` mapping
  exact public host names to request headers. Box commands get a loopback
  `DMB_SECRET_PROXY` URL and a per-box `DMB_SECRET_PROXY_TOKEN`. Send the
  token in `X-DMB-Proxy-Token` and the HTTPS URL in `X-DMB-Target-URL`.
  The proxy requires system curl, uses port 443, does not follow redirects and accepts
  text uploads. Keep header values private. Only use trusted destinations.
- **Providers.** `dmb providers list --connected --json` lists connections.
  `dmb providers login <provider-id>` starts the configured login flow.
  The `direct` harness can use configured providers without a separate agent
  CLI. Custom providers come from the OMP agent directory's `models.yml`
  (normally `~/.omp/agent/models.yml`). Command-based API keys are disabled.
- **Installation.** Preview client changes with `dmb setup --dry-run` or
  `dmb update --no-self-update --dry-run`. Inspect login startup settings with
  `dmb studio autostart status`. The `on` and `off` commands change user settings.

The comparison suites exercise specific fixtures. They do not establish
compatibility with every provider, a live account, or every OS startup
manager. Live model runs and evaluation commands can use credentials,
contact external services and incur charges.

## Run impact controls without Python

Use a local Docker daemon with the Linux image `node:24-slim` already present.
Planning pins its image ID and the corpus, which defaults to the 30 public
tasks included in the package. Pass `--corpus FILE` to use another corpus.
Repeat `--exclude FILE` to reject overlaps by task ID, prompt or oracle.

```sh
dmb verify-control run --id plan-1 impact -- plan --controls --id pilot-1
dmb verify-control run --id check-1 impact -- preflight --id pilot-1
dmb verify-control run --id batch-1 impact -- run --id pilot-1 --limit 2
dmb verify-control run --id batch-2 impact -- run --id pilot-1
dmb verify-control run --id audit-1 impact -- report --id pilot-1
```

Give each invocation a fresh outer evidence ID. Keep the inner experiment ID
to resume. Preflight grades both original and reference projects for each task
in isolated containers. A run skips existing attempt directories, including
interrupted attempts, and stops at the first blocked grade. Control runs
use no live models.

## Reserve private tasks and plan campaigns

Keep the incoming JSON file or directory and its separate SQLite history
outside the repository or under `.scratch`. Each reservation consumes six
tasks from each of the five lanes. Back up the database and the adjacent
`.lease-history` markers together. Deleting an output does not release tasks.
The selector uses the packaged Unicode 15.1 normalization and case-folding
tables in `native/data/impact-unicode.json` to compare prompts and files.

```sh
dmb verify-control run --id lease-1 impact -- holdout --pool .scratch/pool --history .scratch/history.db --seed 7
dmb verify-control run --id schedule-1 impact -- campaign --plan-only --id pilot --pool .scratch/pool --history .scratch/history.db --model provider/one --model provider/two --cycles 2 --baseline HEAD~1 --candidate HEAD --max-time 5m --max-cost 1
```

These examples consume three separate batches in total. Planning pins Git
revisions, OMP and a local Docker image. Each cycle shares its new batch
across models. A plan-only schedule grants no permission to launch models.
To authorize a live campaign, use a fresh campaign ID and replace
`--plan-only` with `--allow-model-runs`. This can start 180 attempts per
model per cycle. Blood verifies original and reference controls, recorded
traces and test output before publishing each cycle's paired decision.
Every model must qualify in every cycle for the candidate to be selected.

## Prepare and run a finite schedule

For two local control jobs, save `{"mode":"controls","limit":2}` in
`request.json`. The verifier image must already be available locally.

```sh
dmb verify-control run --id prep impact -- scheduler prepare --id batch --request request.json --count 2 --max-attempts 4 --budget 0 --wall-seconds 600
dmb verify-control run --id launch impact -- scheduler run --id batch --approve APPROVAL_FROM_PREP
dmb verify-control run --id inspect impact -- scheduler status --id batch
```

Inspect `.scratch/impact/schedules/batch/plan.json` before using the
`approve` digest. Each schedule can be claimed once. The foreground
runner checks cancellation, free storage and the wall deadline while
waiting and during each job. From another terminal, use
`dmb verify-control run --id stop impact -- scheduler cancel --id batch`
to request cancellation. Model campaigns additionally require
`--allow-model-runs` at launch. The budget reserves the declared caps
for every attempt across all jobs.

## Rank trials and replay a decision

The following examples assume an existing live campaign named `bench`
and a recorded delivery named `previous`. None launches a model.

```sh
dmb verify-control run --id ranking impact -- strategy rank --run bench-c1-m0 --arm baseline --lane feature
dmb verify-control run --id replay impact -- strategy shadow --dispatch previous --campaign bench --allow-model provider/one
dmb verify-control run --id preview impact -- strategy dispatch --campaign bench --lane feature --allow-model provider/one --id proposed --repo . --prompt "Check the feature" --dry-run
```

Shadow replay checks the recorded selection and delivery hashes. Dry runs
cannot serve as delivery evidence. Dispatch requires an explicit model
allowlist and either `--dry-run` or `--allow-model-runs`. Add repeated
`--history-campaign` options to include matching campaigns with distinct
tasks. To include local engineering guidance, pass `--lessons DB` and an
optional `--lesson-lane`. Dispatch checks the recipient project, seal and
expiry before adding any advice.

## Reproduce a failure from a local artifact

Use `dmb verify-control run --id ID impact --` before each command below,
with a fresh evidence ID each time. Replace `TASK` with the ID from intake.

```sh
failures --store .scratch/events.db ingest --project . --event event.json --authorize
failures --store .scratch/events.db confirm --task TASK --oracle oracle.json --authorize
failures --store .scratch/events.db replay --task TASK --artifact candidate.json --authorize
failures --store .scratch/events.db export --task TASK --output .scratch/regression --authorize
```

The oracle contains 1 to 64 distinct JSON pointers with `equals` or
`absent` assertions. The baseline must fail at least one assertion.
Blood checks the frozen baseline again on replay and clears a previous
success if a new replay fails. A separate Blood process receives only
the oracle and artifact. The low-level command
`dmb verify-control impact-regression` accepts `[oracle, artifact]` on
stdin. Exit codes 0, 1 and 2 indicate success, failed assertions and
invalid input respectively.

Existing stores retain the v1 verifier identity for their receipts. The export
contains an independent Blood package, oracle and baseline. Its `verifier_sha`
identifies `main.blood`. From the exported directory, run
`blood run -- baseline.json` to reproduce the failure and
`blood run -- /path/to/current.json` to check the current result.

To observe a trusted local program, register it **before** confirming the
task. The operator supplies a separate JSON array of arguments starting
with an absolute executable path. Each harness must be in the project
and appear by absolute path in that array.

```sh
failures --store .scratch/events.db register-runner --task TASK --project . --argv argv.json --harness producer.mjs --authorize
failures --store .scratch/events.db confirm --task TASK --oracle oracle.json --live --authorize
failures --store .scratch/events.db replay --task TASK --live --authorize
```

Blood checks the pinned executable and harness hashes before each run.
It requires two identical JSON observations, limits each stream to
1 MiB and enforces a 10-second timeout. Only register trusted producers.
They run in the project and can change files there.

## Check a local program against a consumer contract

```sh
dmb verify-control run --id contract-1 impact -- contracts --root . --base HEAD --spec contract.json --trust-programs
```

The spec contains a `command` argument array, `examples` and `assumptions`
arrays of input/output pairs, and a `properties` array. Supported properties
are `integer_range` and `idempotent`. The program reads one JSON value
from stdin and returns one JSON value. Blood tests up to 256 invocations
per mutation in disposable copies. A successful report requires at least
one killed mutant, no survivors, and valid observations throughout.

## Replay a disposable application workflow

```sh
dmb verify-control run --id app-1 impact -- fuzz --target desktop --seed 17 --steps 120 --allow-disposable-targets --output .scratch/app.json
dmb verify-control run --id app-2 impact -- fuzz --target desktop --replay .scratch/app.json --allow-disposable-targets
```

Blood generates the seeded plan, validates replay actions, enforces the
deadline and checks the observed state after each action. A failed run's
`replay` contains the dispatched prefix. Both bundled targets can run
without Python or an evaluation checkout.

- For desktop, put `tclsh` with Tk 8.6 on PATH. Blood also checks the
  Tk installation bundled with Git for Windows. It invokes controls in a
  withdrawn application without sending global keyboard or mouse input.
- For browser, use `--target browser` and set `DMB_PLAYWRIGHT_DRIVER` to
  the absolute path of a trusted Playwright driver directory containing
  `node` (`node.exe` on Windows) and `package/cli.js`. The adapter was
  tested with Playwright 1.66.0. In the Deepmode checkout, Blood also
  checks `.scratch/playwright-driver`. It starts a fresh
  headless browser, blocks network access and reads the live DOM.
  Install a local Chromium browser supported by the driver. On Windows
  the adapter looks for Chrome and Edge first.

The selected toolkit is required. A trusted desktop subject supplies UTF-8 Tcl/Tk
source with a `create_app` procedure returning the root widget `.`. The Blood
driver starts Tk withdrawn and checks the reported widget properties.

Use `--subject-format` for operator-owned subjects. Pin the entry file
under the checkout's `.scratch` by SHA-256. Only use
`--trust-desktop-entrypoint` with trusted Tk code, which runs with your
privileges. The supervisor caps each output stream at 8 MiB.

## Monitor an approved local file deployment

Use `dmb verify-control run --id ID impact -- recovery approve --help`
for the approval options. Supply four distinct files for the current
target, deployment, rollback, and trusted health probe. The rollback
must match the target byte for byte. The probe receives the target path
and prints a JSON object with a finite numeric `value`. Executables run
directly. Build the probe with `blood build` before approving its executable.

Review the saved approval before running
`dmb verify-control run --id ID impact -- recovery run --approval FILE --digest SHA256`
with a fresh evidence ID. The digest is single-use. A rise from baseline
by at least the threshold triggers rollback. A probe error or file drift
stops the run and can leave the deployment in place. Inspect the adjacent
`.recovery-SHA256.json` receipt before taking further action.

## Transfer a verified engineering lesson

The `impact transfer` commands use explicit local SQLite files. Intake
requires matching original, baseline and candidate observations for a
supported lesson and lane. Export creates a new public receipt file.
Import requires both `--authorize` and `--authorize-source` and rechecks
the source project's evidence. Keep the adjacent private `.key` files
local. The receiver can recommend only predefined guidance for its own
project, and the receipt expires after seven days. See
`dmb verify-control run --id transfer-help impact -- transfer --help`
for the exact flags.
