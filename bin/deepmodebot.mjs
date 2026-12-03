#!/usr/bin/env node
import { spawnSync } from "node:child_process";
import { existsSync, readFileSync, realpathSync } from "node:fs";
import { dirname, join, resolve } from "node:path";
import { createInterface } from "node:readline/promises";
import { fileURLToPath } from "node:url";
import { disableAutoUpdate, enableAutoUpdate } from "../lib/autoupdate.mjs";
import { CLIENTS, clientById } from "../lib/clients.mjs";
import { parseJson, run, which } from "../lib/run.mjs";
import { upgradeDecision } from "../lib/version.mjs";
import { clearState, log, readState, withLock, writeState } from "../lib/state.mjs";

const PKG = "deepmodebot";
const here = dirname(realpathSync(fileURLToPath(import.meta.url)));
const pkgRoot = resolve(here, "..");
const version = JSON.parse(readFileSync(join(pkgRoot, "package.json"), "utf8")).version;

const args = process.argv.slice(2);
const cmd = args.find((a) => !a.startsWith("-")) ?? "help";
const flag = (name) => args.includes(`--${name}`);
const option = (name) => {
  const i = args.indexOf(`--${name}`);
  return i >= 0 ? args[i + 1] : args.find((a) => a.startsWith(`--${name}=`))?.slice(name.length + 3);
};
const quiet = flag("quiet");
const say = (msg) => {
  if (!quiet) console.log(msg);
};

const HELP = `deepmodebot ${version}: install and auto-update the deepmodebot plugin in Claude Code, omp, Codex, and Google Antigravity.

Usage: deepmodebot <command>

  setup      Install the plugin into every detected tool, turn on auto-update, and bootstrap current git repo
             --clients claude,omp,codex,agy   only these tools
             --dry-run                        show the plan, change nothing
             --no-auto-update                 skip the hourly task
             --no-init                        skip bootstrapping current git repo (AGENTS.md/CLAUDE.md/CI/memory)
             --yes                            do not ask before changing anything
  init       Bootstrap a project with .deepmodebot/ci.yml, policy.xml, memory DB, and AGENTS.md/CLAUDE.md
             [dir]                            target repo directory (default: current directory)
             --check                          exit 1 if project setup is incomplete
    --install-hooks  install <1s .git/hooks/pre-commit running zero-token slop gate
    --dependabot     also generate .github/dependabot.yml with 7-day cooldown
  gate [sub]         Run parallel check gate (slop|guardrails|reward|spec|loop|friction|ci|perf|ui|seo|docs|sec|cleanup|agents|skill-check|map|guard|gap|rules|sim|worker|f2p|mutate|arena)
  sim [sub]          Self-Improvement Memory for harness edits (arXiv:2611.18856): init|read|propose|record|transfer|status|check
  autoloop [sub]     5-hour autonomous closed-loop daemon (run|plan|status|steer|queue-add|stop) with auto-route, auto-push, and next-value discovery
  rules [sub]        Track and approve the rules AI agents load in this repo (AGENTS.md, CLAUDE.md, .cursor/rules, skills, ...)
             status | review | log            what is approved, what waits, and every past decision
             init | approve <id>|--all | reject <id>|--all
                                              owner only: asks you to confirm y/N in this terminal
             --user                           the user-level rules in ~/.omp, ~/.claude, ~/.codex, ~/.gemini, ~/.agents
             watch [--notify toast,orca]      list rule changes you have not approved (the hourly task notifies)
  net [sub]          Run native concurrent Go engine (trending|pr-overlap|fetch-papers|webhook)
  studio [args]      Launch self-hosted Deepmode Studio (LangSmith + LangGraph + Sandbox + 109 omp OAuth providers + Web UI)
  serve [args]       Run headless Deepmode Studio control-plane daemon (--addr, --stdio MCP)
  providers [sub]    List or OAuth-login any of the 109 omp / custom models.yml providers (list|login|apikey)
  harnesses [--json] Detect installed subscription CLIs (agy, claude, codex, omp, direct)
  build-native       Compile native Rust (dmb-gate) and Go (dmb-net, dmb-studio) release binaries
  update             Upgrade this npm package, then re-sync the tools setup configured (--quiet for the hourly task)
  doctor             Show each tool's installed version next to this package's version
  uninstall  Remove the plugin from the configured tools and stop auto-update
  version    Print the package version

Run once with: npx deepmodebot@latest setup`;

// Use the npm that ships beside the node running us. A scheduled task can see a different
// `npm` on PATH (another Node install), which warns on stderr or targets another global root.
const bundledNpm = join(dirname(process.execPath), "node_modules", "npm", "bin", "npm-cli.js");
const npm = (npmArgs) => (existsSync(bundledNpm) ? run(process.execPath, [bundledNpm, ...npmArgs]) : run("npm", npmArgs));

/** The global npm root; the plugin must live there so tool configs never point into a temporary npx cache. */
function globalRoot() {
  const r = npm(["root", "-g"]);
  const root = r.code === 0 ? r.stdout.split(/\r?\n/).pop()?.trim() : undefined;
  return root && existsSync(root) ? root : undefined;
}

const isGlobalInstall = () => {
  const root = globalRoot();
  return root !== undefined && resolve(root, PKG).toLowerCase() === pkgRoot.toLowerCase();
};

const ctx = { run, pkgRoot, version };

function detectClients(only) {
  const wanted = only ? only.split(",").map((s) => s.trim()) : CLIENTS.map((c) => c.id);
  const unknown = wanted.filter((id) => !clientById(id));
  if (unknown.length) throw new Error(`unknown client(s): ${unknown.join(", ")} (use claude, omp, codex, agy)`);
  return wanted.map(clientById).filter((c) => which(c.bin));
}

function syncClients(ids) {
  const results = [];
  for (const id of ids) {
    const client = clientById(id);
    if (!client || !which(client.bin)) {
      results.push({ id, ok: false, detail: "not on PATH, skipped" });
      continue;
    }
    let res;
    try {
      res = client.ensure(ctx);
    } catch (e) {
      res = { ok: false, detail: String(e.message ?? e) };
    }
    results.push({ id, ...res });
  }
  return results;
}

function report(results) {
  for (const r of results) say(`  ${r.ok ? "ok  " : "FAIL"} ${clientById(r.id)?.label ?? r.id}: ${r.detail}`);
  return results.every((r) => r.ok);
}

async function confirm(question) {
  if (flag("yes") || !process.stdin.isTTY) return true;
  const rl = createInterface({ input: process.stdin, output: process.stdout });
  const answer = (await rl.question(`${question} [Y/n] `)).trim().toLowerCase();
  rl.close();
  return answer === "" || answer === "y" || answer === "yes";
}

async function setup() {
  if (!isGlobalInstall() && !flag("dry-run")) {
    // Running from npx: install globally first so every tool points at a folder that stays put.
    say(`Installing ${PKG}@${version} globally so the tools have a stable copy...`);
    const r = npm(["install", "-g", `${PKG}@${version}`]);
    if (r.code !== 0) throw new Error(`npm install -g failed: ${r.out.slice(-400)}`);
    const root = globalRoot();
    const r2 = run(process.execPath, [join(root, PKG, "bin", "deepmodebot.mjs"), ...args]);
    console.log(r2.out);
    return r2.code;
  }
  const clients = detectClients(option("clients"));
  if (!clients.length) {
    console.log("No supported tool found on PATH (claude, omp, codex, agy).");
    return 1;
  }
  const gitRoot = findGitRoot(process.cwd());
  const doInit = Boolean(gitRoot) && !flag("no-init");
  say(`deepmodebot ${version} from ${pkgRoot}`);
  say("Plan:");
  for (const c of clients) say(`  - ${c.label}: install or update the deepmodebot plugin from this package`);
  const auto = !flag("no-auto-update");
  if (auto) say("  - turn on hourly auto-update (deepmodebot update --quiet)");
  if (doInit) say(`  - bootstrap ${gitRoot} (.deepmodebot/ci.yml, policy.xml, memory DB, AGENTS.md, CLAUDE.md)`);
  if (flag("dry-run")) return 0;
  if (!(await confirm("Apply?"))) return 1;

  const results = syncClients(clients.map((c) => c.id));
  const ok = report(results);
  const state = { clients: clients.map((c) => c.id), autoUpdate: auto, version, lastResult: results };
  if (auto) {
    const r = enableAutoUpdate({ run, node: process.execPath, bin: join(pkgRoot, "bin", "deepmodebot.mjs") });
    say(`  ${r.ok ? "ok  " : "FAIL"} auto-update: ${r.detail}`);
    state.autoUpdate = r.ok;
  }
  writeState(state);
  if (doInit) {
    const ir = runProjectInit(gitRoot, false);
    say(`  ${ir.code === 0 ? "ok  " : "FAIL"} project-init: ${ir.out.trim() || "done"}`);
  }
  say(ok ? "Done. Restart open tools to load the new version." : "Some tools failed; the hourly update retries them.");
  return ok ? 0 : 1;
}

function findGitRoot(startDir) {
  let cur = resolve(startDir);
  while (true) {
    if (existsSync(join(cur, ".git"))) return cur;
    const parent = dirname(cur);
    if (parent === cur) return null;
    cur = parent;
  }
}

function findPython() {
  if (process.platform === "win32" && which("py")) return ["py", ["-3", "-B"]];
  if (which("python3")) return ["python3", ["-B"]];
  if (which("python")) return ["python", ["-B"]];
  return null;
}

function runProjectInit(targetDir, checkOnly, extraFlags = []) {
  const py = findPython();
  if (!py) return { code: 1, out: "python 3 not found on PATH" };
  const script = join(pkgRoot, "plugins", "deepmodebot", "skills", "deepmodebot", "assets", "setup", "project_setup.py");
  if (!existsSync(script)) return { code: 1, out: `project_setup.py missing at ${script}` };
  const [exe, prefix] = py;
  const cliArgs = [...prefix, script, "--root", resolve(targetDir), ...(checkOnly ? ["--check"] : []), ...extraFlags];
  return run(exe, cliArgs);
}

function init() {
  const pos = args.filter((a) => !a.startsWith("-"));
  const targetDir = pos[1] || process.cwd();
  const extra = [];
  if (flag("install-hooks")) extra.push("--install-hooks");
  if (flag("dependabot")) extra.push("--dependabot");
  const res = runProjectInit(targetDir, flag("check"), extra);
  if (res.out.trim()) console.log(res.out.trim());
  return res.code;
}

function findNativeGate() {
  const ext = process.platform === "win32" ? ".exe" : "";
  const localBin = join(pkgRoot, "native", "dmb-gate", "target", "release", `dmb-gate${ext}`);
  if (existsSync(localBin)) return localBin;
  if (which(`dmb-gate${ext}`)) return `dmb-gate${ext}`;
  return null;
}

const SIM_SCRIPT = join(pkgRoot, "plugins", "deepmodebot", "skills", "deepmodebot", "assets", "sim", "sim.py");
const RULES_DIR = join(pkgRoot, "plugins", "deepmodebot", "skills", "deepmodebot", "assets", "rules");
const AUTOLOOP_SCRIPT = join(pkgRoot, "plugins", "deepmodebot", "skills", "deepmodebot", "assets", "loop", "autoloop.py");

// sim.py owns the store-writing subcommands; the native gate runs `sim check` and folds SIM into `slop`.
const SIM_PY_ONLY = ["init", "read", "propose", "record", "transfer", "status"];

function runNativeSlop(nativeBin, passArgs, root) {
  const ledger = ".deepmodebot/rules/ledger.json";
  const staged = passArgs.includes("--staged");
  const base = !staged && !passArgs.includes("--files") ? option("base") : undefined;
  const indexHasLedger = staged && run("git", ["-C", root, "cat-file", "-e", `:${ledger}`]).code === 0;
  const storedLedger = existsSync(join(root, ledger)) || indexHasLedger
    || run("git", ["-C", root, "cat-file", "-e", `${base || "HEAD"}:${ledger}`]).code === 0;
  const res = run(nativeBin, passArgs);
  const py = findPython();
  if (!py) {
    if (storedLedger) {
      console.error("slop: Python is required to check the owner rule ledger.");
      return res.code || 1;
    }
    if (res.out) console.log(res.out);
    return res.code;
  }
  const [exe, prefix] = py;
  const json = passArgs.includes("--json");
  const guardScript = join(pkgRoot, "plugins", "deepmodebot", "skills", "deepmodebot", "assets", "guardrails", "guardrails.py");
  const guardArgs = ["scan", "--root", root, "--no-linters", ...(staged ? ["--staged"] : []), ...(base ? ["--base", base] : []), ...(json ? ["--json"] : [])];
  const guardRes = existsSync(guardScript) ? run(exe, [...prefix, guardScript, ...guardArgs]) : { code: 0, stdout: "{}", out: "" };
  const rules = storedLedger
    ? run(exe, [...prefix, join(RULES_DIR, "rule_ledger.py"), "check", "--root", root, ...(staged ? ["--staged"] : []), ...(base ? ["--base", base] : []), ...(json ? ["--json"] : [])])
    : { code: 0, stdout: '{"findings":[]}', out: "" };
  const exitCode = res.code || guardRes.code || rules.code;
  if (json) {
    const slop = parseJson(res.stdout);
    const guardReport = existsSync(guardScript) ? parseJson(guardRes.stdout) : { findings: [], guardrail_prompt: "" };
    const ledgerReport = storedLedger ? parseJson(rules.stdout) : { findings: [] };
    if (slop?.findings && guardReport?.findings && ledgerReport?.findings) {
      for (const extra of [...guardReport.findings, ...ledgerReport.findings]) {
        slop.findings.push(extra);
        slop.counts[extra.severity] = (slop.counts[extra.severity] ?? 0) + 1;
      }
      slop.ok = exitCode === 0;
      slop.guardrail_prompt = guardReport.guardrail_prompt || "";
      console.log(JSON.stringify(slop));
    } else {
      if (res.out) console.log(res.out);
      if (guardRes.out) console.error(guardRes.out);
      if (rules.out) console.error(rules.out);
      return exitCode || 1;
    }
  } else {
    if (res.out) console.log(res.out);
    if (guardRes.code !== 0 && guardRes.out) console.log(guardRes.out);
    if (storedLedger && rules.out) console.log(rules.out);
  }
  return exitCode;
}

function gate() {
  const passArgs = args.slice(1);
  const sub = passArgs[0] && !passArgs[0].startsWith("-") ? passArgs[0] : "slop";
  const pyOnly = new Set(["guardrails", "spec", "loop", "friction", "seo", "docs", "sec", "rules", "worker", "f2p", "mutate", "arena"]);
  const advisory = (sub === "perf" || sub === "sec") && passArgs.includes("--advisory");
  if (advisory) passArgs.splice(passArgs.indexOf("--advisory"), 1);
  if (sub === "perf" && !advisory && !passArgs.includes("--fail-on-high")) passArgs.push("--fail-on-high");
  const root = resolve(option("root") || process.cwd());
  const rewardLedger = sub === "reward" && passArgs.some((a) => ["lock-contract", "record-provenance", "run-judge", "verdict"].includes(a));
  const simStore = sub === "sim" && passArgs.some((a) => SIM_PY_ONLY.includes(a));
  const lockedReward = sub === "slop" && (
    existsSync(join(root, ".scratch", "reward-guard"))
    || passArgs.includes("--prompt")
    || passArgs.includes("--files")
    || existsSync(join(root, ".deepmodebot", "guardrails"))
  );
  const nativeBin = pyOnly.has(sub) || rewardLedger || simStore || lockedReward ? null : findNativeGate();
  if (nativeBin) {
    if (sub === "slop") return runNativeSlop(nativeBin, passArgs, root);
    const res = run(nativeBin, passArgs);
    if (res.out.trim()) console.log(res.out.trim());
    return res.code;
  }
  const py = findPython();
  if (!py) {
    console.error("Neither native dmb-gate nor python 3 found.");
    return 1;
  }
  const rest = passArgs[0] === sub ? passArgs.slice(1) : passArgs;
  if (sub === "rules" && rest[0] !== "check") rest.unshift("check");
  if (sub === "ci" && !["validate", "plan", "run"].includes(rest[0])) rest.unshift("run");
  if (sub === "agents" && !["build", "check", "user"].includes(rest[0])) rest.unshift("check");
  if (sub === "sec" && !advisory && !rest.includes("--strict")) rest.push("--strict");
  if (sub === "sim" && !["init", "read", "propose", "record", "transfer", "status", "check"].includes(rest[0])) rest.unshift("check");
  if (sub === "spec" && !["init", "add-spec", "update", "verify", "block", "reverify-all", "status", "verdict", "hook-check"].includes(rest[0])) {
    rest.unshift("verdict", "--strict");
  }
  if (sub === "loop" && !["primitives", "adr", "pr-check", "ship-tick", "friction", "audit", "hook-check"].includes(rest[0])) {
    rest.unshift("audit");
  }
  if (sub === "friction") {
    rest.unshift("friction");
    if (!["file", "none", "list", "resolve", "sweep", "check"].includes(rest[1])) rest.splice(1, 0, "list");
  }
  const map = {
    slop: join(pkgRoot, "plugins", "deepmodebot", "skills", "deepmodebot", "assets", "local-ci", "slop_gate.py"),
    reward: join(pkgRoot, "plugins", "deepmodebot", "skills", "deepmodebot", "assets", "reward-guard", "reward_guard.py"),
    spec: join(pkgRoot, "plugins", "deepmodebot", "skills", "deepmodebot", "assets", "spec-rubric", "spec_rubric.py"),
    loop: join(pkgRoot, "plugins", "deepmodebot", "skills", "deepmodebot", "assets", "agentic-loop", "agentic_loop.py"),
    friction: join(pkgRoot, "plugins", "deepmodebot", "skills", "deepmodebot", "assets", "agentic-loop", "agentic_loop.py"),
    ci: join(pkgRoot, "plugins", "deepmodebot", "skills", "deepmodebot", "assets", "local-ci", "local_ci.py"),
    perf: join(pkgRoot, "plugins", "deepmodebot", "skills", "deepmodebot", "assets", "perf-audit", "perf_audit.py"),
    ui: join(pkgRoot, "plugins", "deepmodebot", "skills", "frontend-ui", "scripts", "ui_audit.py"),
    docs: join(pkgRoot, "plugins", "deepmodebot", "skills", "office-documents", "scripts", "doc_audit.py"),
    sec: join(pkgRoot, "plugins", "deepmodebot", "skills", "deepmodebot", "assets", "security-audit", "static_sec_audit.py"),
    cleanup: join(pkgRoot, "plugins", "deepmodebot", "skills", "deepmodebot", "assets", "cleanup", "self_cleanup.py"),
    agents: join(pkgRoot, "plugins", "deepmodebot", "skills", "deepmodebot", "assets", "agents-md", "agents_md.py"),
    gap: join(pkgRoot, "plugins", "deepmodebot", "skills", "deepmodebot", "assets", "gap-audit", "gap_audit.py"),
    rules: join(RULES_DIR, "rule_ledger.py"),
    sim: SIM_SCRIPT,
    worker: join(pkgRoot, "plugins", "deepmodebot", "skills", "deepmodebot", "assets", "worker-gate", "worker_gate.py"),
    f2p: join(pkgRoot, "plugins", "deepmodebot", "skills", "deepmodebot", "assets", "f2p-gate", "f2p_gate.py"),
    mutate: join(pkgRoot, "plugins", "deepmodebot", "skills", "deepmodebot", "assets", "mutation", "mutation_gate.py"),
    arena: join(pkgRoot, "plugins", "deepmodebot", "skills", "deepmodebot", "assets", "arena", "arena_discriminate.py"),
    guardrails: join(pkgRoot, "plugins", "deepmodebot", "skills", "deepmodebot", "assets", "guardrails", "guardrails.py"),
  };
  const script = map[sub] || map.slop;
  if ((sub === "worker" || sub === "f2p" || sub === "mutate" || sub === "arena") && !existsSync(script)) {
    console.error(`${{ worker: "Worker", f2p: "F2P", mutate: "Mutation", arena: "Arena" }[sub]} gate is not present in this installation: ${script}`);
    return 1;
  }
  const [exe, prefix] = py;
  const res = run(exe, [...prefix, script, ...rest]);
  if (res.out.trim()) console.log(res.out.trim());
  return res.code;
}

// Interactive: the owner answers the y/N prompt in this terminal, so the child shares our stdio.
function rules() {
  const py = findPython();
  if (!py) {
    console.error("python 3 not found on PATH");
    return 1;
  }
  const passArgs = args.slice(1);
  const watch = passArgs[0] === "watch";
  const script = join(RULES_DIR, watch ? "rules_watch.py" : "rule_ledger.py");
  const cmd = watch ? ["check", "--cwd", process.cwd(), ...passArgs.slice(1)] : passArgs.length ? passArgs : ["status"];
  const [exe, prefix] = py;
  const res = spawnSync(exe, [...prefix, script, ...cmd], { stdio: "inherit", windowsHide: true });
  return res.status ?? 1;
}

// Hourly task: toast and mark Orca when agent rules changed without the owner's approval.
function notifyUnapprovedRules() {
  const py = findPython();
  if (!py) return;
  const [exe, prefix] = py;
  const r = run(exe, [...prefix, join(RULES_DIR, "rules_watch.py"), "check", "--notify", "toast,orca"]);
  if (r.code !== 0) log(`rules watch failed: ${r.out.slice(-200)}`);
  else if (r.out.trim() && !r.out.includes("nothing pending")) say(r.out.trim());
}

function sim() {
  const py = findPython();
  if (!py) {
    console.error("python 3 not found on PATH");
    return 1;
  }
  const passArgs = args.slice(1);
  const [exe, prefix] = py;
  const res = spawnSync(exe, [...prefix, SIM_SCRIPT, ...(passArgs.length ? passArgs : ["status"])], { stdio: "inherit", windowsHide: true });
  return res.status ?? 1;
}

function autoloop() {
  const py = findPython();
  if (!py) {
    console.error("python 3 not found on PATH");
    return 1;
  }
  const passArgs = args.slice(1);
  const [exe, prefix] = py;
  const res = spawnSync(exe, [...prefix, AUTOLOOP_SCRIPT, ...(passArgs.length ? passArgs : ["status"])], { stdio: "inherit", windowsHide: true });
  return res.status ?? 1;
}

function findNativeNet() {
  const ext = process.platform === "win32" ? ".exe" : "";
  const localBin = join(pkgRoot, "native", "dmb-net", "bin", `dmb-net${ext}`);
  if (existsSync(localBin)) return localBin;
  if (which(`dmb-net${ext}`)) return `dmb-net${ext}`;
  return null;
}

function net() {
  const passArgs = args.slice(1);
  const bin = findNativeNet();
  if (!bin) {
    console.error("dmb-net binary not built yet. Run: deepmodebot build-native");
    return 1;
  }
  const res = run(bin, passArgs);
  if (res.out.trim()) console.log(res.out.trim());
  return res.code;
}
function findNativeStudio() {
  const ext = process.platform === "win32" ? ".exe" : "";
  const localBin = join(pkgRoot, "native", "dmb-studio", "bin", `dmb-studio${ext}`);
  if (existsSync(localBin)) return localBin;
  if (which(`dmb-studio${ext}`)) return `dmb-studio${ext}`;
  return null;
}

function runStudioSubcommand(sub) {
  const passArgs = args.slice(1);
  let bin = findNativeStudio();
  if (!bin) {
    const studioDir = join(pkgRoot, "native", "dmb-studio");
    if (existsSync(join(studioDir, "go.mod")) && which("go")) {
      say("Building native Go dmb-studio binary (one-time)...");
      const ext = process.platform === "win32" ? ".exe" : "";
      const outBin = join(studioDir, "bin", `dmb-studio${ext}`);
      const b = run("go", ["build", "-C", studioDir, "-ldflags=-s -w", "-o", outBin, "."]);
      if (b.code !== 0) {
        console.error(b.out || "failed to build dmb-studio");
        return b.code;
      }
      bin = outBin;
    } else {
      console.error("dmb-studio binary not built yet. Run: deepmodebot build-native");
      return 1;
    }
  }
  const res = spawnSync(bin, [sub, ...passArgs], {
    stdio: "inherit",
    env: { ...process.env, DMB_DEEPMODE_ROOT: pkgRoot },
  });
  return res.status ?? 1;
}

const studio = () => runStudioSubcommand("studio");
const serve = () => runStudioSubcommand("serve");
const providers = () => runStudioSubcommand("providers");
const harnesses = () => runStudioSubcommand("harnesses");

function buildNative() {
  const ext = process.platform === "win32" ? ".exe" : "";
  let code = 0;
  const cargoManifest = join(pkgRoot, "native", "dmb-gate", "Cargo.toml");
  if (existsSync(cargoManifest) && which("cargo")) {
    const r = run("cargo", ["build", "--release", "--manifest-path", cargoManifest]);
    if (r.out.trim()) console.log(r.out.trim());
    if (r.code !== 0) code = r.code;
  }
  for (const name of ["dmb-net", "dmb-studio"]) {
    const goDir = join(pkgRoot, "native", name);
    if (existsSync(join(goDir, "go.mod")) && which("go")) {
      const outBin = join(goDir, "bin", `${name}${ext}`);
      const r = run("go", ["build", "-C", goDir, "-ldflags=-s -w", "-o", outBin, "."]);
      if (r.out.trim()) console.log(r.out.trim());
      if (r.code !== 0) code = r.code;
    }
  }
  return code;
}

function update() {
  const state = readState();
  if (!state.clients?.length) {
    console.log("Nothing configured yet. Run: npx deepmodebot@latest setup");
    return 1;
  }
  // The hand-off child runs while its parent holds the lock; it must not wait on that lock.
  const lockHeld = flag("no-self-update") && process.env.DEEPMODEBOT_LOCK_HELD === "1";
  const outcome = (lockHeld ? (fn) => fn() : withLock)(() => {
    if (!flag("no-self-update")) {
      // Read the registry's latest manifest first and install only a stable, newer release that ships
      // the command: npm's first-publish placeholder (0.0.0-stage, no bin) once replaced a working install.
      const view = npm(["view", `${PKG}@latest`, "name", "version", "bin", "--json"]);
      const latest = view.code === 0 ? parseJson(view.stdout) : undefined;
      const decision = latest ? upgradeDecision(version, latest) : { install: false, reason: "registry unreachable" };
      if (decision.install) {
        const r = npm(["install", "-g", `${PKG}@${latest.version}`]);
        const root = globalRoot();
        const installedBin = root && join(root, PKG, "bin", "deepmodebot.mjs");
        if (r.code !== 0 || !installedBin || !existsSync(installedBin) || readInstalledVersion(root) !== latest.version) {
          log(`upgrade to ${latest.version} failed or left no command; restoring ${version}: ${r.out.slice(-200)}`);
          npm(["install", "-g", `${PKG}@${version}`]);
          say(`npm upgrade failed; kept ${version}`);
        } else {
          log(`upgraded ${decision.reason}`);
        }
      } else {
        say(`no upgrade: ${decision.reason}`);
      }
      // Hand off to the freshly installed copy so new client logic runs this sync.
      const root = globalRoot();
      const candidate = root && join(root, PKG, "bin", "deepmodebot.mjs");
      const fresh = candidate && existsSync(candidate) ? candidate : undefined;
      const isOtherCopy = fresh && resolve(fresh).toLowerCase() !== resolve(here, "deepmodebot.mjs").toLowerCase();
      const wasUpgraded = fresh && readInstalledVersion(root) !== version;
      if (isOtherCopy || wasUpgraded) {
        process.env.DEEPMODEBOT_LOCK_HELD = "1";
        const r2 = run(process.execPath, [fresh, "update", "--no-self-update", ...(quiet ? ["--quiet"] : [])]);
        if (!quiet) console.log(r2.out);
        return { code: r2.code };
      }
    }
    const results = syncClients(state.clients);
    const ok = report(results);
    writeState({ ...state, version, lastResult: results, lastUpdate: new Date().toISOString() });
    log(`${version}: ${results.map((r) => `${r.id}=${r.ok ? "ok" : "FAIL"} (${r.detail})`).join("; ")}`);
    notifyUnapprovedRules();
    return { code: ok ? 0 : 1 };
  });
  if (outcome.skipped) {
    say("Another update is running; skipped.");
    return 0;
  }
  return outcome.code;
}

function readInstalledVersion(root) {
  try {
    return JSON.parse(readFileSync(join(root, PKG, "package.json"), "utf8")).version;
  } catch {
    return undefined;
  }
}

function doctor() {
  const state = readState();
  console.log(`deepmodebot package ${version} at ${pkgRoot}${isGlobalInstall() ? "" : " (not the global install)"}`);
  console.log(`auto-update: ${state.autoUpdate ? "on" : "off"}${state.lastUpdate ? `, last run ${state.lastUpdate}` : ""}`);
  let ok = true;
  for (const c of CLIENTS) {
    if (!which(c.bin)) {
      console.log(`  -    ${c.label}: not on PATH`);
      continue;
    }
    const v = c.installedVersion(run);
    const managed = state.clients?.includes(c.id);
    const good = v === version;
    if (managed && !good) ok = false;
    console.log(`  ${good ? "ok  " : managed ? "FAIL" : "-   "} ${c.label}: ${v ?? "not installed"}${managed ? "" : " (not managed by setup)"}`);
  }
  return ok ? 0 : 1;
}

function uninstall() {
  const state = readState();
  for (const id of state.clients ?? []) {
    const c = clientById(id);
    if (c && which(c.bin)) say(`  ${c.label}: ${c.uninstall(ctx).detail}`);
  }
  disableAutoUpdate({ run });
  clearState();
  say(`Removed. To remove the package itself: npm uninstall -g ${PKG}`);
  return 0;
}

const commands = { setup, init, gate, rules, sim, autoloop, net, studio, serve, providers, harnesses, "build-native": buildNative, update, doctor, uninstall, version: () => (console.log(version), 0), help: () => (console.log(HELP), 0) };
const handler = flag("version") ? commands.version : flag("help") || flag("h") ? commands.help : commands[cmd];
if (!handler) {
  console.error(`Unknown command: ${cmd}\n\n${HELP}`);
  process.exit(2);
}
try {
  process.exitCode = await handler();
} catch (e) {
  console.error(`deepmodebot: ${e.message ?? e}`);
  log(`error in ${cmd}: ${e.message ?? e}`);
  process.exitCode = 1;
}

