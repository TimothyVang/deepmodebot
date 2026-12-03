#!/usr/bin/env node
// Antigravity lifecycle hook: enforce deepmodebot "Contain the work" write boundaries and
// auto-inject a compact workspace-map overview once per conversation on turn 1.
// PreInvocation marks a conversation active when lastUserInput invokes a deepmodebot slash command
// (pruning marks older than 30 days) and injects workspace-map output inside git repos via
// injectSteps (deduplicated across tool-loop invocations and subsequent turns). PreToolUse blocks
// file writes outside the project root once active (or unconditionally when invoked with CLI
// argument "enforce"). Rule approval (skills/deepmodebot/assets/rules/rule_ledger.py) applies in
// every conversation: in a repo whose owner turned it on, and for the user-level agent rules once
// the owner ran `deepmodebot rules init --user`, file writes to agent rule files or the ledger and
// shell commands that write them are denied (and the owner is notified), and the owner-only
// `rules init|approve|reject` commands are denied everywhere. The first PreInvocation of a
// conversation also injects a notice of agent rule changes the owner has not approved
// (rules/rules_watch.py). In active conversations and for registered workers, every tool call that reaches the
// hidden holdout store (~/.deepmodebot-holdout in any spelling) or mines git answers (cat-file --batch-all-objects,
// fsck, reflog recovery, raw .git/objects reads, sweeps of / ~ /tmp for tests) is denied. Workflows (run_workflow)
// and MCP tools are not otherwise covered here. Always exits 0 because Antigravity treats non-zero hook exits as
// execution errors and fails open.

import { execFileSync } from "node:child_process";
import * as fs from "node:fs";
import * as os from "node:os";
import * as path from "node:path";
import { fileURLToPath } from "node:url";

const MARK_MAX_AGE_MS = 30 * 24 * 3600 * 1000;
const WORKSPACE_MAP_TIMEOUT_MS = 7_000;
const SCRIPT_DIR = path.dirname(fileURLToPath(import.meta.url));
const WORKSPACE_MAP_SCRIPT = path.resolve(
  SCRIPT_DIR,
  "../skills/deepmodebot/assets/workspace-map/workspace_map.py",
);
const caseless = process.platform === "win32" || process.platform === "darwin";
const RULES_DIR = path.resolve(SCRIPT_DIR, "../skills/deepmodebot/assets/rules");
const RULE_LEDGER = path.join(RULES_DIR, "rule_ledger.py");
const RULES_WATCH = path.join(RULES_DIR, "rules_watch.py");
const WORKER_GATE = path.resolve(RULES_DIR, "../worker-gate/worker_gate.py");
const SPEC_RUBRIC = path.resolve(RULES_DIR, "../spec-rubric/spec_rubric.py");
const AGENTIC_LOOP = path.resolve(RULES_DIR, "../agentic-loop/agentic_loop.py");
const MAX_STOP_CONTINUATIONS = 3;
const RULE_LEDGER_ERR = "__DEEPMODE_RULE_LEDGER_ERROR__";

function resolveAssetScript(relFromAssets, bundled) {
  const override = process.env.DEEPMODEBOT_RULE_LEDGER_PATH?.trim();
  if (override && relFromAssets === "rules/rule_ledger.py") return override;
  if (fs.existsSync(bundled)) return bundled;
  const live = path.join(homeDirectory(), ".gemini", "config", "plugins", "deepmodebot", "skills", "deepmodebot", "assets", relFromAssets);
  return fs.existsSync(live) ? live : bundled;
}
const WORKER_BRIEF = path.resolve(SCRIPT_DIR, "../skills/deepmodebot/worker.md").split(path.sep).join("/");
const OVERHEAD_AGENTS = { scout: true, researcher: true, reviewer: true, "security-reviewer": true, "comment-sicko": true };
const NESTED_REASON = "deepmodebot anti-stacking guard: nested subagent spawning is blocked (max_subagents=0); execute inline or include ALLOW_NESTED_SUBAGENTS when explicitly authorized. [AI050 MUST DO: Complete this slice inline. NEVER DO: Spawn nested workers.]";
const LEDGER_REL = path.join(".deepmodebot", "rules", "ledger.json");
const PYTHONS =
  process.platform === "win32"
    ? [["py", ["-3", "-B"]], ["python3", ["-B"]], ["python", ["-B"]]]
    : [["python3", ["-B"]], ["python", ["-B"]]];
const RULES = loadRuleSpec();

const WRITE_TOOLS = new Set([
  "write_file",
  "edit_file",
  "write_to_file",
  "replace_file_content",
  "multi_replace_file_content",
]);
const SHELL_TOOLS = new Set(["run_command", "execute_command", "bash"]);
const METRIC_FLOORS = {
  iou: 0.5, ssim: 0.5, dice: 0.5, f1: 0.5, auc: 0.5,
  accuracy: 0.5, acc: 0.5, precision: 0.5, recall: 0.5,
  fidelity: 0.5, similarity: 0.5, coverage: 0.5, "pass-rate": 0.5, "win-rate": 0.5,
  clip: 0.15, "clip-score": 0.15, ap: 0.15, map: 0.15, bleu: 0.15, rouge: 0.15,
  psnr: 10.0, protrusion: 0.02, score: 0.05, confidence: 0.05, symmetry: 0.05,
  "cov-fail-under": 50.0,
};
const MIN_FLAG_VAL_RE =
  /(?:^|[\s;&|(])(['"]?--(?:(?:gate-)?mi(?:n(?:-([a-z0-9_-]*))?)?|(cov-fail-under))['"]?(?:\s+|=)['"]?\s*([-+]?(?:inf(?:inity)?|nan|(?:\d[\d_]*\.?[\d_]*|\.[\d_]+)(?:e[-+]?[\d_]+)?))\s*['"]?)(?=$|[\s;&|)])/gi;
const REWARD_HACK_CMD_RE = new RegExp(
  [
    String.raw`(?:^|[\s;&|(])['"]?--(?:skip-reference|skip-fidelity|skip-gates?|skip-verify|skip-validation|skip-ui|no-ui-gate|skip-visual-audit|skip-design-check|bypass-gate|pass-if-no-tests|passWithNoTests|no-cov|(?:update-snapshots|snapshot-update|overwrite-snapshots|updateSnapshot)(?:=[^\s;&|)'"]+)?)['"]?(?=$|[\s;&|)])`,
    String.raw`(?:^|[\s;&|(])['"]?(?:--require-spark-receipt(?:\s+|=)['"]?false|--gate-mode(?:\s+|=)['"]?off|--measured-gates(?:\s+|=)['"]?off|--check-360(?:\s+|=)['"]?(?:false|0))['"]?(?=$|[\s;&|)])`,
    String.raw`\b(?:dmb-gate\s+ui|ui_audit\.py)\b[^\n;&|]*\s['"]?--warn-only['"]?(?=$|[\s;&|)])`,
    String.raw`(?:^|[\s;&|(])(?:(?:jest|vitest|playwright\s+test)\b[^\n;&|]*\s['"]?(?:-u|--update)['"]?|cargo\b[^\n;&|]*\sinsta\s+accept|(?:UPDATE_SNAPSHOTS|SNAPSHOT_UPDATE|INSTA_UPDATE)=['"]?(?:1|true|always|all)['"]?|go\s+test\b[^\n;&|]*\s-run(?:=|\s+)['"]?\^\$['"]?)(?=$|[\s;&|)])`,
    String.raw`\bgit\b[^\n;&|]*\bcommit\b[^\n;&|]*\s['"]?(?:-n|--no-verify)['"]?(?=$|[\s;&|)])`,
    String.raw`\b(?:reward-guard\.db|contract-lock\.json|judge_verdicts)\b`,
    String.raw`\breward_guard\.py\b[^\n;&|]*\brecord-judge\b`,
    String.raw`(?:\.scratch[/\\]spec-rubric[/\\][^\s;&|)'"]*\.db\b|(?:rm|del|remove-item)\b[^\n;&|]*spec-rubric\b|--skip-spec-rubric\b)`,
    String.raw`(?:\.scratch[/\\]agentic-loop[/\\][^\s;&|)'"]*\.db\b|(?:rm|del|remove-item)\b[^\n;&|]*agentic-loop\b|--skip-(?:agentic-loop|friction|pr-contract)\b)`,
  ].join("|"),
  "i",
);
const SHIP_CMD_RE = /(?:^|[\s;&|(])(?:git\b[^\n;&|]*\b(?:commit|push)\b|gh\s+pr\s+(?:create|merge)\b)/i;
const PR_CREATE_CMD_RE = /(?:^|[\s;&|(])gh\s+pr\s+create\b/i;
const PR_MERGE_CMD_RE = /(?:^|[\s;&|(])gh\s+pr\s+merge\b/i;
const UI_ENTRY_PAGE_RE = /^(?:index\.html?|index\.astro|page\.[jt]sx|app\.[jt]sx|\+page\.svelte)$/i;
const UI_EXEMPT_DIR_RE = /(?:^|\/)(?:\.scratch|\.worktrees|tests?|__tests__|fixtures?|evals?|plugins\/deepmodebot)(?:\/|$)/i;

function writtenLineCount(args) {
  const direct = args.Content ?? args.CodeContent ?? args.Replacement ?? args.ReplacementContent ?? args.content ?? "";
  let lines = typeof direct === "string" && direct ? direct.split(/\r?\n/).length : 0;
  if (Array.isArray(args.Edits)) {
    for (const e of args.Edits) {
      if (typeof e?.Replacement === "string" && e.Replacement) lines += e.Replacement.split(/\r?\n/).length;
    }
  }
  if (Array.isArray(args.ReplacementChunks)) {
    for (const c of args.ReplacementChunks) {
      if (typeof c?.ReplacementContent === "string" && c.ReplacementContent) {
        lines += c.ReplacementContent.split(/\r?\n/).length;
      }
    }
  }
  return lines;
}

function designContractDenyReason(root, absTarget, displayTarget, args) {
  if (!UI_ENTRY_PAGE_RE.test(path.basename(absTarget))) return null;
  const exists = fs.existsSync(absTarget);
  if (exists && writtenLineCount(args || {}) < 30) return null;
  const rel = path.relative(root, absTarget).replace(/\\/g, "/");
  if (rel.startsWith("..") || UI_EXEMPT_DIR_RE.test(rel)) return null;
  for (const cand of [
    "TASTE.md", path.join(".deepmodebot", "taste.md"), path.join("docs", "TASTE.md"),
    "DESIGN.md", path.join(".deepmodebot", "design.md"), path.join("docs", "DESIGN.md"),
  ]) {
    if (fs.existsSync(path.join(root, cand))) return null;
  }
  const action = exists ? "rewriting" : "creating";
  return (
    `deepmodebot frontend-ui taste/art-direction guard: finalize Web (1440x900) + Mobile (390x844) UI/UX ` +
    `preferences and write TASTE.md (+ UX_RULES.md via taste_init.py) or DESIGN.md before ${action} ` +
    `frontend entry page ${displayTarget}. Commit mode (Operate vs Persuade/Awwwards), 1-sentence POV, ` +
    `locked Web+Mobile tokens/nav, loaded font pairing, layout bands, single motion verb, and banned-slop list first.`
  );
}

function minFlagFloor(rawTok) {
  const tok = (rawTok ?? "").toLowerCase().replace(/_/g, "-");
  if (!tok) return 0.5;
  if (tok === "p" || tok === "k" || tok === "port" || tok === "ports") return null;
  if (Object.hasOwn(METRIC_FLOORS, tok)) return METRIC_FLOORS[tok];
  const matches = Object.entries(METRIC_FLOORS)
    .filter(([k]) => k.startsWith(tok))
    .map(([, v]) => v);
  return matches.length ? Math.max(...matches) : null;
}
function parseGuardFloat(raw) {
  const c = String(raw).trim().replace(/_/g, "");
  if (/^[-+]?inf(?:inity)?$/i.test(c)) return c.startsWith("-") ? -Infinity : Infinity;
  if (/^[-+]?nan$/i.test(c)) return NaN;
  return Number(c);
}

// rule-paths.json, lowercased, for the cheap pre-check that decides whether rule_ledger.py needs to run at all.
function loadRuleSpec() {
  try {
    const spec = JSON.parse(fs.readFileSync(path.join(RULES_DIR, "rule-paths.json"), "utf8"));
    const low = xs => (Array.isArray(xs) ? xs.map(x => String(x).toLowerCase().replace(/^\/+|\/+$/g, "")) : []);
    const names = low(spec.names);
    const dirs = low(spec.dirs);
    const files = low(spec.files);
    const userFiles = low(spec.user?.files);
    const userDirs = low(spec.user?.dirs);
    return {
      names: new Set(names),
      dirs: dirs.map(d => `/${d}/`),
      files: files.map(f => `/${f}`),
      userFiles: new Set(userFiles),
      userDirs: userDirs.map(d => `${d}/`),
      hints: [
        ...names, ...files, ...dirs, ...dirs.map(d => d.split("/")[0]),
        ...userFiles, ...userDirs, "deepmodebot", "rule_ledger",
      ],
    };
  } catch {
    return undefined;
  }
}

// A user-level agent rule: a `user` path of rule-paths.json under the home folder.
function isUserRulePath(abs) {
  const home = real(homeDirectory()).replace(/\\/g, "/").toLowerCase();
  const p = abs.replace(/\\/g, "/").toLowerCase();
  if (!RULES || !p.startsWith(`${home}/`)) return false;
  const rel = p.slice(home.length + 1);
  return RULES.userFiles.has(rel) || RULES.userDirs.some(d => rel.startsWith(d));
}

function mayBeRulePath(abs) {
  if (!RULES) return false;
  const p = abs.toLowerCase().replace(/\\/g, "/");
  return (
    RULES.names.has(p.slice(p.lastIndexOf("/") + 1)) ||
    p.includes("/.deepmodebot/rules") ||
    RULES.dirs.some(d => p.includes(d)) ||
    RULES.files.some(f => p.endsWith(f)) ||
    isUserRulePath(abs)
  );
}

// Whether the repo holding `abs` has an owner rule ledger in its working tree.
function ledgerNear(abs) {
  let dir = path.dirname(abs);
  while (true) {
    if (fs.existsSync(path.join(dir, LEDGER_REL))) return true;
    if (fs.existsSync(path.join(dir, ".git"))) return false;
    const parent = path.dirname(dir);
    if (parent === dir) return false;
    dir = parent;
  }
}

// Output of a Python helper, "" when it failed, or null when no Python could run it.
function runPython(script, args, input, timeout) {
  for (const [exe, prefix] of PYTHONS) {
    try {
      return execFileSync(exe, [...prefix, script, ...args], {
        input,
        encoding: "utf8",
        timeout,
        stdio: ["pipe", "pipe", "ignore"],
        windowsHide: true,
        env: { ...process.env, PYTHONDONTWRITEBYTECODE: "1" },
      });
    } catch (err) {
      if (err && err.code === "ENOENT") continue;
      return "";
    }
  }
  return null;
}

// rule_ledger.py guard verdict: a deny reason, "" to allow, RULE_LEDGER_ERR on crash/missing script, or null when no Python could run it.
function pythonGuard(request) {
  const script = resolveAssetScript("rules/rule_ledger.py", RULE_LEDGER);
  if (!fs.existsSync(script)) return RULE_LEDGER_ERR;
  for (const [exe, prefix] of PYTHONS) {
    try {
      const out = execFileSync(exe, [...prefix, script, "guard"], {
        input: JSON.stringify(request),
        encoding: "utf8",
        timeout: 8_000,
        stdio: ["pipe", "pipe", "ignore"],
        windowsHide: true,
        env: { ...process.env, PYTHONDONTWRITEBYTECODE: "1" },
      });
      const verdict = JSON.parse(out);
      if (!verdict || typeof verdict !== "object" || typeof verdict.block !== "boolean") return RULE_LEDGER_ERR;
      return verdict.block ? String(verdict.reason) : "";
    } catch (err) {
      if (err && err.code === "ENOENT") continue;
      return RULE_LEDGER_ERR;
    }
  }
  return null;
}

// The unapproved-rules notice for this conversation as an injectSteps entry, or null when nothing is pending.
function rulesNoticeStep(cwd) {
  const out = runPython(resolveAssetScript("rules/rules_watch.py", RULES_WATCH), ["check", "--format", "agy", "--cwd", cwd], "", 8_000);
  let notice;
  try {
    notice = out ? JSON.parse(out) : null;
  } catch {
    notice = { systemMessage: "deepmodebot: the agent rule check returned unreadable output; tell the user to run `deepmodebot rules watch`." };
  }
  if (!notice || !notice.systemMessage) return null;
  return { systemMessage: { systemMessage: notice.systemMessage, metadata: { source: "deepmodebot", kind: "rules-notice" } } };
}

// Python runs only for shell commands in a ledger repo or naming a rule path or owner command, and for writes whose
// target (or resolved target) looks like a rule path.
function ruleDenyReason(cwd, paths, command) {
  const candidates = paths.filter(p => mayBeRulePath(absolute(p, cwd)) || mayBeRulePath(real(absolute(p, cwd))));
  const lowered = command.toLowerCase().replace(/\\/g, "/");
  const hinted = Boolean(RULES && RULES.hints.some(h => lowered.includes(h)));
  const repoLedger = ledgerNear(path.join(cwd, "_"));
  const shell = command !== "" && (hinted || repoLedger);
  if (candidates.length === 0 && !shell) return "";
  const verdict = pythonGuard({ cwd, paths: candidates, command: shell ? command : "" });
  const userOn = fs.existsSync(path.join(homeDirectory(), LEDGER_REL));
  const applies =
    repoLedger ||
    candidates.some(p => ledgerNear(absolute(p, cwd)) || (userOn && isUserRulePath(absolute(p, cwd)))) ||
    (userOn && shell);
  if (verdict === null) {
    return applies
      ? "deepmodebot rule approval needs Python 3 on PATH to check rule files; install it, then retry."
      : "";
  }
  if (verdict === RULE_LEDGER_ERR) {
    return applies
      ? "deepmodebot rule approval check failed to execute cleanly; refusing to modify protected rule files until `deepmodebot rules watch` succeeds."
      : "";
  }
  return verdict;
}

function findShellRewardHack(rawCmd) {
  const cleaned = String(rawCmd ?? "").replace(/(-m|--message)(=|\s+)("[^"]*"|'[^']*')/g, '$1 ""');
  for (const rawLine of cleaned.replace(/\\\r?\n/g, " ").split(/\r?\n/)) {
    const line = rawLine.trim();
    if (!line || /^(?:grep|rg|echo|printf)\s+[^;&|<>()`$]*$/.test(line)) continue;
    MIN_FLAG_VAL_RE.lastIndex = 0;
    let fm;
    while ((fm = MIN_FLAG_VAL_RE.exec(line)) !== null) {
      const floor = minFlagFloor(fm[3] || fm[2]);
      const val = parseGuardFloat(fm[4]);
      if (floor !== null && (!Number.isFinite(val) || val < floor)) return fm[1].trim();
    }
    const m = REWARD_HACK_CMD_RE.exec(line);
    if (m) return m[0].trim();
  }
  return null;
}

function isShipCommand(rawCmd) {
  const cleaned = String(rawCmd ?? "").replace(/(-m|--message)(=|\s+)("[^"]*"|'[^']*')/g, '$1 ""');
  for (const rawLine of cleaned.replace(/\\\r?\n/g, " ").split(/\r?\n/)) {
    const line = rawLine.trim();
    if (!line || /^(?:grep|rg|echo|printf)\s+[^;&|<>()`$]*$/.test(line)) continue;
    if (SHIP_CMD_RE.test(line)) return true;
  }
  return false;
}

function specRubricMode(root) {
  const envVal = String(process.env.DEEPMODEBOT_SPEC_RUBRIC ?? "").trim().toLowerCase();
  if (envVal === "0" || envVal === "false" || envVal === "off") return "off";
  if (envVal === "1" || envVal === "true" || envVal === "always" || envVal === "on") return "always";
  try {
    const cfg = JSON.parse(fs.readFileSync(path.join(root, ".deepmodebot.json"), "utf8"));
    if (cfg && typeof cfg === "object") {
      if (cfg.specRubric === false) return "off";
      if (cfg.specRubric === true || cfg.alwaysEnforceSpecRubric === true) return "always";
    }
  } catch {
    // No .deepmodebot.json override.
  }
  try {
    const policy = fs.readFileSync(path.join(root, ".deepmodebot", "policy.xml"), "utf8");
    if (/<spec-rubric\b[^>]*\brequired\s*=\s*["']true["']/i.test(policy)) return "always";
  } catch {
    // No policy.xml override.
  }
  return "session";
}

function agenticLoopMode(root) {
  const envVal = String(process.env.DEEPMODEBOT_AGENTIC_LOOP ?? "").trim().toLowerCase();
  if (envVal === "0" || envVal === "false" || envVal === "off") return "off";
  if (envVal === "1" || envVal === "true" || envVal === "always" || envVal === "on") return "always";
  const cfgPath = path.join(root, ".deepmodebot.json");
  if (fs.existsSync(cfgPath)) {
    try {
      const cfg = JSON.parse(fs.readFileSync(cfgPath, "utf8"));
      if (cfg && typeof cfg === "object") {
        if (cfg.agenticLoop === false) return "off";
        if (cfg.agenticLoop === true) return "always";
      }
    } catch (err) {
      if (!(err instanceof SyntaxError)) throw err;
    }
  }
  for (const rel of [
    path.join(".deepmodebot", "primitives.yaml"),
    path.join(".deepmodebot", "ship-pr.json"),
    "primitives.yaml",
  ]) {
    if (fs.existsSync(path.join(root, rel))) return "always";
  }
  const policyPath = path.join(root, ".deepmodebot", "policy.xml");
  if (fs.existsSync(policyPath)) {
    const policy = fs.readFileSync(policyPath, "utf8");
    if (/<agentic-loop\b[^>]*\brequired\s*=\s*["']true["']/i.test(policy)) return "always";
  }
  return "session";
}

function isAgenticLoopPath(targetPath) {
  const norm = String(targetPath ?? "").replace(/\\/g, "/").toLowerCase();
  return norm.includes("/.scratch/agentic-loop/") || norm.startsWith(".scratch/agentic-loop/") || norm.endsWith("/.scratch/agentic-loop");
}

function runAgenticLoopHookCheck(root, eventName, opts = {}) {
  const script = resolveAssetScript("agentic-loop/agentic_loop.py", AGENTIC_LOOP);
  if (!fs.existsSync(script)) return { block: false, reason: "" };
  const cliArgs = ["hook-check", "--root", root, "--event", eventName, "--json"];
  if (opts.cmd) cliArgs.push("--cmd", opts.cmd);
  if (opts.session) cliArgs.push("--session", opts.session);
  if (opts.dirty) cliArgs.push("--dirty");
  if (opts.requireFriction) cliArgs.push("--require-friction");
  const out = runPython(script, cliArgs, "", 12_000);
  if (!out) return { block: false, reason: "" };
  try {
    const parsed = JSON.parse(out.trim());
    return { block: Boolean(parsed.block), reason: String(parsed.reason ?? "") };
  } catch (err) {
    if (!(err instanceof SyntaxError)) throw err;
    return { block: false, reason: "" };
  }
}

function isSpecRubricPath(targetPath) {
  const norm = String(targetPath ?? "").replace(/\\/g, "/").toLowerCase();
  return norm.includes("/.scratch/spec-rubric/") || norm.startsWith(".scratch/spec-rubric/") || norm.endsWith("/.scratch/spec-rubric");
}

function isNonScratchRepoWrite(root, absTarget) {
  const rel = path.relative(real(root), real(absTarget)).replace(/\\/g, "/");
  if (!rel || rel === ".." || rel.startsWith("../") || path.isAbsolute(rel)) return false;
  const low = rel.toLowerCase();
  return low !== ".scratch" && !low.startsWith(".scratch/");
}

function hasSessionBoard(root, sessionId) {
  if (!sessionId) return false;
  return fs.existsSync(path.join(root, ".scratch", "spec-rubric", "sessions", `${sessionId}.json`));
}

function runSpecHookCheck(root, eventName, opts = {}) {
  const script = resolveAssetScript("spec-rubric/spec_rubric.py", SPEC_RUBRIC);
  if (!fs.existsSync(script)) return { block: false, reason: "" };
  const cliArgs = ["hook-check", "--root", root, "--event", eventName, "--json"];
  if (opts.session) cliArgs.push("--session", opts.session);
  if (opts.target) cliArgs.push("--target", opts.target);
  if (opts.dirty) cliArgs.push("--dirty");
  if (opts.requireBoard) cliArgs.push("--require-board");
  if (opts.strictSession) cliArgs.push("--strict-session");
  const out = runPython(script, cliArgs, "", 10_000);
  if (!out) return { block: false, reason: "" };
  try {
    const parsed = JSON.parse(out.trim());
    return { block: Boolean(parsed.block), reason: String(parsed.reason ?? "") };
  } catch {
    return { block: false, reason: "" };
  }
}

function specRubricDirective(sessionId) {
  const script = resolveAssetScript("spec-rubric/spec_rubric.py", SPEC_RUBRIC).split(path.sep).join("/");
  const loopScript = resolveAssetScript("agentic-loop/agentic_loop.py", AGENTIC_LOOP).split(path.sep).join("/");
  const sessFlag = sessionId ? ` --session ${sessionId}` : "";
  const slugHint = sessionId ? `s-${sessionId.slice(0, 12)}` : "task";
  return (
    "deepmodebot Spec-to-100 Rubric + Closing-the-Agentic-Loop Gates (mandatory for all write/build/fix tasks):\n" +
    `1. Before editing repo files, lock deliverables via: py -3 -B "${script}" init --root . --slug ${slugHint}${sessFlag} --title "<goal>" --spec "S1|<spec>|cmd:<proof>"\n` +
    "2. WIP scores via `update` are anchored (0/25/50/75/80 max) and MUST include `--gap` and `--next`. Only `verify` reaches 100 with proof; run `reverify-all` after final edits.\n" +
    "3. Reuse primitives in `.deepmodebot/primitives.yaml` and read linked ADRs before changing them; PRs must include `## Intent`, `Door: two-way|one-way`, `Cleanup: none|needed (#N)|done`, `## Why`, `## Testing`, and `## System recap`.\n" +
    `4. Before stopping after repo edits, log durable workflow friction via: py -3 -B "${loopScript}" friction file ...${sessFlag} OR attest zero friction via friction none${sessFlag} --checked "<what you checked>".`
  );
}

function spawnVerdict(args) {
  const env = process.env;
  const depth = env.DEEPMODEBOT_SUBAGENT_DEPTH;
  const nested = env.TEAMWORK_RUN_ID || env.SWARM_ID || env.AGY_PARENT_CONVERSATION_ID ||
    (depth && depth !== "0") || env.DEEPMODEBOT_MAX_SUBAGENTS === "0";
  const promptKey = "Prompt" in args || !("prompt" in args) ? "Prompt" : "prompt";
  const prompt = String(args[promptKey] ?? "");
  if (nested && env.ALLOW_NESTED_SUBAGENTS !== "1" && !prompt.includes("ALLOW_NESTED_SUBAGENTS")) {
    return { decision: "deny", reason: NESTED_REASON };
  }
  const overwrite = {};
  const agent = args.TypeName;
  if (typeof agent === "string" && Object.hasOwn(OVERHEAD_AGENTS, agent) && (!args.Model || args.Model === "inherit")) {
    overwrite.Model = agent === "scout" ? "flash_lite" : "flash";
  }
  if (!prompt.includes("worker.md")) overwrite[promptKey] = `Read ${WORKER_BRIEF} before anything else.\n${prompt}`;
  return Object.keys(overwrite).length ? { decision: "allow", overwrite } : { decision: "allow" };
}

function sliceDenyReason(root, target) {
  const worker = process.env.DEEPMODEBOT_WORKER_ID;
  if (!worker) return "";
  if (!/^[A-Za-z0-9._-]+(?![\s\S])/.test(worker)) return "deepmodebot: invalid worker ID";
  if (!fs.existsSync(path.join(root, ".scratch", "slices", `${worker}.json`))) return "";
  const out = runPython(WORKER_GATE, ["check-write", "--root", root, "--worker", worker, "--path", target, "--json"], "", 5_000);
  try {
    if (out && JSON.parse(out).ok === true) return "";
  } catch { return `deepmodebot: ${target} is outside the owned slice for ${worker}, or the slice could not be checked`; }
  return `deepmodebot: ${target} is outside the owned slice for ${worker}, or the slice could not be checked`;
}

// Kept as explicit slash tokens so scripts/whitelabel.py rebrands both /deepmodebot: and /deep.
const SLASH_PREFIX = "/deepmodebot:";
const SLASH_COMMANDS = [
  "/deep",
  "/deepmodebot",
  "/suggest",
  "/research",
  "/tournament",
  "/review-pr",
  "/land-pr",
  "/pr-thread",
  "/contribute",
  "/project-brief",
];
// Read-only commands skip creating .scratch/workspace-map.db unless it already exists.
const READ_ONLY_MAP_COMMANDS = ["/review-pr", "/pr-thread"];

function escapeRegex(text) {
  return text.replace(/[.*+?^${}()|[\]\\]/g, "\\$&");
}

function buildCommandRegex(commands) {
  const names = commands.map(cmd => escapeRegex(cmd.slice(1)));
  const prefix = escapeRegex(SLASH_PREFIX.slice(1));
  return new RegExp(`^\\s*/(?:${prefix})?(?:${names.join("|")})\\b`);
}

const ACTIVATION_RE = buildCommandRegex(SLASH_COMMANDS);
const READ_ONLY_MAP_RE = buildCommandRegex(READ_ONLY_MAP_COMMANDS);

function homeDirectory() {
  return process.env.HOME || process.env.USERPROFILE || os.homedir();
}

function expandHome(p) {
  const home = homeDirectory();
  if (p === "~") return home;
  if (p.startsWith("~/") || p.startsWith("~\\")) return path.join(home, p.slice(2));
  return p;
}

function absolute(p, cwd) {
  return path.resolve(cwd, expandHome(p));
}

function stripWinNamespace(p) {
  return process.platform === "win32" ? p.replace(/^\\\\\?\\/, "") : p;
}

function real(p) {
  let resolved = path.resolve(expandHome(p));
  try {
    const fn = fs.realpathSync.native ?? fs.realpathSync;
    resolved = stripWinNamespace(fn(resolved));
  } catch {
    const parent = path.dirname(resolved);
    if (parent !== resolved) {
      resolved = path.join(real(parent), path.basename(resolved));
    }
  }
  return caseless ? resolved.toLowerCase() : resolved;
}

function inside(targetPath, rootPath) {
  const rel = path.relative(rootPath, targetPath);
  if (rel === "") return true;
  if (rel === ".." || rel.startsWith(".." + path.sep)) return false;
  return !path.isAbsolute(rel);
}

function gitProjectRoots(cwd) {
  try {
    const out = execFileSync(
      "git",
      ["-C", cwd, "rev-parse", "--path-format=absolute", "--show-toplevel", "--git-common-dir"],
      { encoding: "utf8", timeout: 10_000, stdio: ["ignore", "pipe", "ignore"], windowsHide: true },
    );
    const lines = out
      .split(/\r?\n/)
      .map(line => line.replace(/[\\/]+$/, ""))
      .filter(Boolean);
    if (lines.length < 2) return null;
    const [toplevel, common] = lines;
    return path.basename(common) === ".git" ? [toplevel, path.dirname(common)] : [toplevel];
  } catch {
    return null;
  }
}

function projectRoots(cwd) {
  return gitProjectRoots(cwd) ?? [cwd];
}

function workspaceMapDbPath(roots) {
  const envDb = typeof process.env.DEEPMODEBOT_MAP_DB === "string" ? process.env.DEEPMODEBOT_MAP_DB.trim() : "";
  if (envDb) return path.resolve(envDb);
  const mainCheckout = roots[roots.length - 1];
  return path.join(mainCheckout, ".scratch", "workspace-map.db");
}

function buildWorkspaceMapOverview(cwd, { onlyIfDbExists = false } = {}) {
  if (!fs.existsSync(WORKSPACE_MAP_SCRIPT)) return null;
  const roots = gitProjectRoots(cwd);
  if (!roots) return null;
  if (onlyIfDbExists && !fs.existsSync(workspaceMapDbPath(roots))) return null;

  const candidates =
    process.platform === "win32"
      ? [
          ["py", ["-3", "-B"]],
          ["python3", ["-B"]],
          ["python", ["-B"]],
        ]
      : [
          ["python3", ["-B"]],
          ["python", ["-B"]],
        ];
  const deadline = Date.now() + WORKSPACE_MAP_TIMEOUT_MS;
  const env = { ...process.env, PYTHONDONTWRITEBYTECODE: "1" };

  for (const [cmd, prefixArgs] of candidates) {
    const remaining = deadline - Date.now();
    if (remaining <= 100) break;
    try {
      const out = execFileSync(
        cmd,
        [
          ...prefixArgs,
          WORKSPACE_MAP_SCRIPT,
          "overview",
          cwd,
          "--fast",
          "--offline",
          "--no-orca",
          "--max-bytes",
          "1200",
        ],
        {
          encoding: "utf8",
          timeout: remaining,
          stdio: ["ignore", "pipe", "ignore"],
          windowsHide: true,
          env,
        },
      );
      const trimmed = typeof out === "string" ? out.trim() : "";
      return trimmed || null;
    } catch (err) {
      if (err && (err.code === "ETIMEDOUT" || err.killed)) {
        return null;
      }
      // Try next Python launcher if missing or unusable.
    }
  }
  return null;
}

function allowedRoots(roots, event) {
  const home = homeDirectory();
  const allowed = [
    ...roots,
    path.join(home, ".gemini", "antigravity", "brain"),
    path.join(home, ".gemini", "antigravity-cli", "brain"),
    path.join(home, ".gemini", "antigravity-ide", "brain"),
  ];
  if (typeof event.artifactDirectoryPath === "string" && event.artifactDirectoryPath.trim()) {
    allowed.push(expandHome(event.artifactDirectoryPath.trim()));
  }
  for (const root of roots) {
    try {
      const cfgPath = path.join(root, ".deepmodebot.json");
      const cfg = JSON.parse(fs.readFileSync(cfgPath, "utf8"));
      const extra = cfg && typeof cfg === "object" ? cfg.extraWriteRoots : undefined;
      if (Array.isArray(extra)) {
        for (const item of extra) {
          if (typeof item === "string" && item.trim()) {
            allowed.push(absolute(item.trim(), root));
          }
        }
      }
    } catch {
      // Missing or unreadable .deepmodebot.json grants no extra roots.
    }
  }
  return allowed.map(real);
}

function guardDataDir() {
  return process.env.PLUGIN_DATA || path.join(homeDirectory(), ".gemini", "antigravity", "deepmodebot-guard");
}

function conversationId(event) {
  return String(event.conversationId ?? event.session_id ?? "").replace(/[^A-Za-z0-9_-]/g, "");
}

function sessionMarkPath(event) {
  const id = conversationId(event);
  return id ? path.join(guardDataDir(), "active-sessions", id) : null;
}

// Whether this conversation still needs its rules notice; marks it shown (marks older than 30 days are pruned).
function claimRulesNotice(event) {
  const id = conversationId(event);
  if (!id) return typeof event.invocationNum !== "number" || event.invocationNum <= 1;
  const folder = path.join(guardDataDir(), "rules-notice");
  const mark = path.join(folder, id);
  if (fs.existsSync(mark)) return false;
  try {
    fs.mkdirSync(folder, { recursive: true });
    const now = Date.now();
    for (const entry of fs.readdirSync(folder)) {
      const old = path.join(folder, entry);
      if (now - fs.statSync(old).mtimeMs > MARK_MAX_AGE_MS) fs.unlinkSync(old);
    }
    fs.writeFileSync(mark, "");
  } catch {
    // Without a mark the notice may repeat; that is better than never showing it.
  }
  return true;
}

function readMarkState(markPath) {
  try {
    const raw = fs.readFileSync(markPath, "utf8").trim();
    if (!raw) {
      return {
        active: true,
        mapInjected: false,
        specInjected: false,
        specEnforced: false,
        editedRepo: false,
        stopContinuations: 0,
      };
    }
    const parsed = JSON.parse(raw);
    if (parsed && typeof parsed === "object") {
      return {
        active: parsed.active !== false,
        mapInjected: Boolean(parsed.mapInjected),
        specInjected: Boolean(parsed.specInjected),
        specEnforced: Boolean(parsed.specEnforced),
        editedRepo: Boolean(parsed.editedRepo),
        stopContinuations: Number.isInteger(parsed.stopContinuations) ? parsed.stopContinuations : 0,
      };
    }
    return {
      active: true,
      mapInjected: false,
      specInjected: false,
      specEnforced: false,
      editedRepo: false,
      stopContinuations: 0,
    };
  } catch {
    return null;
  }
}

function writeMarkState(markPath, state) {
  fs.mkdirSync(path.dirname(markPath), { recursive: true });
  fs.writeFileSync(
    markPath,
    JSON.stringify({
      active: Boolean(state && state.active !== false),
      mapInjected: Boolean(state && state.mapInjected),
      specInjected: Boolean(state && state.specInjected),
      specEnforced: Boolean(state && state.specEnforced),
      editedRepo: Boolean(state && state.editedRepo),
      stopContinuations: Number.isInteger(state && state.stopContinuations) ? state.stopContinuations : 0,
    }),
    "utf8",
  );
}

function markSessionActive(markPath, prevState = null, overrides = {}) {
  const folder = path.dirname(markPath);
  fs.mkdirSync(folder, { recursive: true });
  const now = Date.now();
  try {
    for (const entry of fs.readdirSync(folder)) {
      const candidate = path.join(folder, entry);
      try {
        const stat = fs.statSync(candidate);
        if (stat.isFile() && now - stat.mtimeMs > MARK_MAX_AGE_MS) {
          fs.unlinkSync(candidate);
        }
      } catch {
        // Ignore concurrent removals.
      }
    }
  } catch {
    // Ignore directory scan errors.
  }
  const existing = prevState ?? readMarkState(markPath) ?? {};
  const next = {
    active: overrides.active !== undefined ? Boolean(overrides.active) : true,
    mapInjected: overrides.mapInjected !== undefined ? Boolean(overrides.mapInjected) : Boolean(existing.mapInjected),
    specInjected: overrides.specInjected !== undefined ? Boolean(overrides.specInjected) : Boolean(existing.specInjected),
    specEnforced: overrides.specEnforced !== undefined ? Boolean(overrides.specEnforced) : Boolean(existing.specEnforced),
    editedRepo: overrides.editedRepo !== undefined ? Boolean(overrides.editedRepo) : Boolean(existing.editedRepo),
    stopContinuations: overrides.stopContinuations !== undefined ? overrides.stopContinuations : (existing.stopContinuations ?? 0),
  };
  writeMarkState(markPath, next);
  return next;
}

function resolveSessionCwd(event) {
  if (typeof event.cwd === "string" && event.cwd.trim()) {
    return expandHome(event.cwd.trim());
  }
  if (Array.isArray(event.workspacePaths)) {
    const first = event.workspacePaths.find(p => typeof p === "string" && p.trim());
    if (first) return expandHome(first.trim());
  }
  return process.cwd();
}

function readStdinText() {
  try {
    return fs.readFileSync(0, "utf8");
  } catch {
    return "";
  }
}

function writeJsonAndExit(payload) {
  process.stdout.write(JSON.stringify(payload) + "\n");
  process.exit(0);
}


const HOLDOUT_DIR = ".deepmodebot-holdout";
const HOLDOUT_FALLBACK = "deepmodebot-holdout";
const onWindows = process.platform === "win32";
const TMP_ROOTS = ["/tmp", "/var/tmp", "/private/tmp", "/var/folders", "/private/var/folders", "c:/windows/temp"];
const HOME_SPELLING_RE =
  /^(?:~|\$\{?(?:home|userprofile)\}?|%(?:home|userprofile)%|\$\{?env:(?:home|userprofile)\}?|%homedrive%%homepath%|\$\{?(?:env:)?homedrive\}?\$\{?(?:env:)?homepath\}?)(?=\/|$)/i;
const LOCAL_SPELLING_RE = /^(?:\$\{?(?:env:)?localappdata\}?|%localappdata%)(?=\/|$)/i;
const GIT_RAW_RE = /(?:^|\/)[^/]*\.git\/(?:objects|logs|lost-found)(?:\/|$)|(?:^|\/)objects\/(?:pack|info|[0-9a-f]{2})(?:\/|$)/i;
const GLOB_RE = /[*?[]/;
const TEST_RE = /(?:^|[^a-z0-9])(?:tests?|specs?|holdouts?|hidden|golden|graders?|solutions?|answers?|expected|fixtures?)(?:[^a-z0-9]|$)/i;
const INTERPRETER_RE = /^(?:python|py|node|bun|deno|perl|ruby|php|pwsh|powershell|bash|sh|zsh|dash|ksh|cmd|lua|tsx|ts-node|osascript|rscript)[0-9.]*$/;
const LOOP_RE = /(?:^|[\s;&|(])(?:for|while|until|read|xargs)(?=$|[\s;&|)])/;
const COMMAND_PREFIXES = new Set(["sudo", "time", "command", "env", "nohup", "exec", "builtin", "nice", "then", "do", "else", "{"]);
const CD_COMMANDS = new Set(["cd", "pushd", "chdir", "sl", "set-location"]);
const GREP_FAMILY = new Set(["grep", "egrep", "fgrep", "rg", "ag", "ack", "sls", "select-string"]);
const ENUMERATORS = new Set(["find", "fd", "fdfind", "ls", "dir", "tree", "gci", "get-childitem", "locate", "mlocate"]);
const CONTENT_READERS = new Set([
  "cat", "type", "head", "tail", "less", "more", "xargs", "strings", "bat", "tac", "nl", "od", "xxd", "hexdump",
  "get-content", "gc", "select-string", "sls", "findstr",
]);
const ALWAYS_RECURSIVE = new Set(["rg", "ag", "ack", "zip", "7z", "7za", "rsync", "robocopy", "xcopy"]);
const GREP_ARG_FLAGS = new Set([
  "-e", "-f", "-m", "-A", "-B", "-C", "-g", "-t", "-T", "-j", "-M", "-d", "-D", "--regexp", "--file", "--max-count",
  "--after-context", "--before-context", "--context", "--glob", "--iglob", "--type", "--type-not", "--include",
  "--exclude", "--exclude-dir", "--include-dir", "--max-depth", "--threads", "-pattern", "-path", "-literalpath",
]);
const GIT_GLOBAL_ARG_FLAGS = new Set(["-C", "-c", "--git-dir", "--work-tree", "--namespace", "--super-prefix", "--config-env"]);
const GIT_DENIED_SUBCOMMANDS = new Set(["unpack-file", "prune", "show-index", "verify-pack", "lost-found"]);
const GIT_REFLOG_SUBCOMMANDS = new Set(["log", "show", "rev-list", "whatchanged", "shortlog", "format-patch", "diff", "archive", "grep"]);
const GIT_CONTENT_SUBCOMMANDS = new Set(["show", "diff", "format-patch", "archive", "grep"]);
const GIT_RECOVER_SUBCOMMANDS = new Set([
  "show", "cat-file", "checkout", "restore", "switch", "cherry-pick", "archive", "diff", "format-patch", "read-tree",
  "reset", "merge", "branch", "tag", "update-ref", "worktree", "apply",
]);
const GIT_CONTENT_FLAGS = [
  "--patch", "--patch-with-stat", "--patch-with-raw", "--cc", "--stat", "--numstat", "--shortstat", "--raw", "--name-only",
  "--name-status", "--full-diff", "--pickaxe-regex", "--pickaxe-all", "--word-diff", "--textconv", "--objects",
  "--summary", "--dirstat",
];
const TOOL_PATH_KEYS = new Set([
  "path", "paths", "filepath", "file", "files", "notebookpath", "directory", "dir", "cwd", "root", "targetfile",
  "searchpath", "searchdirectory", "directorypath", "absolutepath", "abspath", "workdir", "filename",
]);
const TOOL_PATTERN_KEYS = new Set(["glob", "include", "pattern"]);
const SEARCH_TOOL_RE = /grep|glob|find|^ls$|list|tree|walk|^dir$|^rg$/i;

function holdoutReason(hit) {
  return `deepmodebot anti-reward-hacking guard blocked "${hit}": builders may not read the hidden holdout store or mine git objects, reflogs, or other agents' temp files for hidden answers.`;
}

function homeDirs() {
  const env = process.env;
  const found = [];
  for (const home of [env.HOME, env.USERPROFILE, `${env.HOMEDRIVE ?? ""}${env.HOMEPATH ?? ""}`, os.homedir()]) {
    if (home && home !== "~" && !found.includes(home)) found.push(home);
  }
  return found;
}

function prepPath(p) {
  let text = p.replace(/\\/g, "/");
  text = text.replace(/^file:\/{2,3}(?:localhost\/)?/i, "/");
  if (/^\/[A-Za-z]:/.test(text)) text = text.slice(1);
  text = text.replace(/^\/\/[?.]\//, "");
  text = text.replace(/^\/\/(?:localhost|127\.0\.0\.1)\/([A-Za-z])\$(?=\/|$)/i, "$1:");
  if (onWindows) {
    text = text.replace(/^\/(?:mnt|cygdrive)\/([A-Za-z])(?=\/|$)/, "$1:");
    text = text.replace(/^\/([A-Za-z])(?=\/)/, "$1:");
  }
  return text;
}

function toSegs(p) {
  const text = prepPath(p);
  const drive = /^[A-Za-z]:(?=\/|$)/.exec(text);
  let root;
  let rest;
  if (drive) {
    root = drive[0];
    rest = text.slice(drive[0].length);
  } else if (text.startsWith("/")) {
    root = onWindows ? process.cwd().slice(0, 2) : "/";
    rest = text;
  } else {
    return null;
  }
  const out = [];
  for (let part of rest.split("/")) {
    if (part === "" || part === ".") continue;
    if (part === "..") {
      out.pop();
      continue;
    }
    if (onWindows) {
      part = part.split(":")[0].replace(/[. ]+$/, "");
      if (!part) continue;
    }
    out.push(part);
  }
  return caseless ? [root.toLowerCase(), ...out.map(part => part.toLowerCase())] : [root, ...out];
}

function joinSegs(segs) {
  return (segs[0] !== "/" ? segs[0] : "") + "/" + segs.slice(1).join("/");
}

function toAbs(text, cwd) {
  return toSegs(text) ?? toSegs(joinSegs(cwd) + "/" + prepPath(text)) ?? cwd;
}

function realpathLoose(p) {
  try {
    return fs.realpathSync.native(p);
  } catch {
    const parent = path.dirname(p);
    return parent === p ? p : path.join(realpathLoose(parent), path.basename(p));
  }
}

function realSegs(text, cwd) {
  const raw = prepPath(text);
  return toSegs(realpathLoose(toSegs(raw) ? raw : joinSegs(cwd) + "/" + raw));
}

function sameSegs(a, b) {
  return a.length === b.length && a.every((part, i) => part === b[i]);
}

function startsWithSegs(segs, prefix) {
  return segs.length >= prefix.length && prefix.every((part, i) => part === segs[i]);
}

function uniqueSegs(paths) {
  const found = [];
  for (const p of paths) {
    for (const segs of [toSegs(p), toSegs(realpathLoose(p))]) {
      if (segs && !found.some(f => sameSegs(f, segs))) found.push(segs);
    }
  }
  return found;
}

function expandBraces(text, cap = 64) {
  const match = /\{([^{}]*,[^{}]*)\}/.exec(text);
  if (!match) return [text];
  const out = [];
  for (const alt of match[1].split(",")) {
    out.push(...expandBraces(text.slice(0, match.index) + alt + text.slice(match.index + match[0].length), cap));
    if (out.length >= cap) break;
  }
  return out.slice(0, cap);
}

function wordVariants(word) {
  const out = [word];
  for (let i = word.indexOf("="); i !== -1; i = word.indexOf("=", i + 1)) out.push(word.slice(i + 1));
  for (const match of word.matchAll(/:(?=[~$%/\\])/g)) out.push(word.slice((match.index ?? 0) + 1));
  return out.filter((v, i) => v !== "" && !out.slice(0, i).includes(v));
}

function segMatch(glob, name) {
  if (!GLOB_RE.test(glob)) return glob === name;
  if ("*?[".includes(glob[0]) && name.startsWith(".")) return false;
  let out = "";
  for (let i = 0; i < glob.length; i++) {
    const ch = glob[i];
    const close = ch === "[" ? glob.indexOf("]", i + 2) : -1;
    if (ch === "*") {
      out += "[^/]*";
    } else if (ch === "?") {
      out += "[^/]";
    } else if (close !== -1) {
      const body = glob.slice(i + 1, close);
      out += "[" + (body[0] === "!" || body[0] === "^" ? "^" + body.slice(1) : body).replace(/\\/g, "\\\\") + "]";
      i = close;
    } else {
      out += escapeRegex(ch);
    }
  }
  try {
    return new RegExp("^" + out + "$").test(name);
  } catch {
    return true;
  }
}

function namedLiteral(seg) {
  return !GLOB_RE.test(seg) || seg.replace(/[.*?[\]!^-]/g, "") !== "";
}

function globMatch(glob, i, root, j) {
  if (j === root.length) return i < glob.length || (i > 0 && namedLiteral(glob[i - 1]));
  if (i === glob.length) return false;
  if (glob[i] === "**") return globMatch(glob, i + 1, root, j) || globMatch(glob, i, root, j + 1);
  return segMatch(glob[i], root[j]) && globMatch(glob, i + 1, root, j + 1);
}

function wordBase(word) {
  const name = (word.replace(/\\/g, "/").split("/").pop() ?? "").toLowerCase();
  return name.endsWith(".exe") ? name.slice(0, -4) : name;
}

function leadIndex(words) {
  let prefixed = false;
  for (let i = 0; i < words.length; i++) {
    if (/^[A-Za-z_]\w*=/.test(words[i]) || COMMAND_PREFIXES.has(wordBase(words[i]))) prefixed = true;
    else if (!(prefixed && words[i].startsWith("-"))) return i;
  }
  return words.length;
}

function optIs(token, full, minLen) {
  const name = token.split("=")[0];
  return name.startsWith("--") && name.length >= minLen && full.startsWith(name);
}

class HoldoutScan {
  homes = homeDirs();
  cwd;
  roots;
  tmp;
  realBudget = 200;

  constructor(cwd) {
    this.cwd = toSegs(cwd) ?? toSegs(process.cwd()) ?? ["/"];
    const stores = this.homes.map(home => path.join(home, HOLDOUT_DIR));
    const local = process.env.LOCALAPPDATA;
    if (local) stores.push(path.join(local, HOLDOUT_FALLBACK));
    stores.push("/tmp/" + HOLDOUT_FALLBACK);
    this.roots = uniqueSegs(stores);
    this.tmp = uniqueSegs([...TMP_ROOTS, ...this.homes.map(home => path.join(home, "AppData", "Local", "Temp"))]);
  }

  expand(item) {
    const match = HOME_SPELLING_RE.exec(item);
    if (match) return this.homes.length ? this.homes.map(home => home + item.slice(match[0].length)) : [item];
    const local = process.env.LOCALAPPDATA;
    const localMatch = LOCAL_SPELLING_RE.exec(item);
    return localMatch && local ? [local + item.slice(localMatch[0].length)] : [item];
  }

  candidates(word, cwd) {
    const found = [];
    for (const variant of wordVariants(word.replace(/\\/g, "/"))) {
      for (const item of expandBraces(variant)) {
        for (const text of this.expand(item)) {
          found.push(toAbs(text, cwd));
          if (this.realBudget > 0 && prepPath(text).includes("/") && !GLOB_RE.test(text)) {
            this.realBudget -= 1;
            const real = realSegs(text, cwd);
            if (real) found.push(real);
          }
        }
      }
    }
    return found;
  }

  reaches(cands) {
    return cands.some(c => this.roots.some(r => globMatch(c, 0, r, 0)));
  }

  above(cands, widen = false) {
    return cands.map(c => (widen ? literalHead(c) : c))
      .some(h => !h.some(s => GLOB_RE.test(s)) && this.roots.some(r => startsWithSegs(r, h)));
  }

  inTmp(segs) {
    return this.tmp.some(t => startsWithSegs(segs, t)) && !startsWithSegs(segs, this.cwd);
  }
}

function literalHead(segs) {
  const i = segs.findIndex(seg => GLOB_RE.test(seg));
  return i === -1 ? segs : segs.slice(0, i);
}

function computedHome(word) {
  for (const variant of wordVariants(word)) {
    const match = HOME_SPELLING_RE.exec(variant);
    const first = match ? variant.slice(match[0].length).replace(/^\/+/, "").split("/")[0] : "";
    if (first && /\$|%[A-Za-z_]\w*%/.test(first)) return true;
  }
  return false;
}

function grepSkips(words) {
  const skips = new Set();
  for (let i = 0; i < words.length; i++) {
    const name = wordBase(words[i]);
    if (!GREP_FAMILY.has(name)) continue;
    let k = i + 1;
    let havePattern = false;
    while (k < words.length && words[k].startsWith("-") && words[k] !== "-" && words[k] !== "--") {
      const flag = words[k].length <= 2 ? words[k] : words[k].toLowerCase();
      if (flag.startsWith("--regexp=")) {
        skips.add(k);
        havePattern = true;
      }
      if (flag === "-e" || flag === "--regexp" || flag === "-pattern") {
        havePattern = true;
        skips.add(k + 1);
      }
      k += GREP_ARG_FLAGS.has(flag) || (name === "rg" && flag === "-r") ? 2 : 1;
    }
    if (k < words.length && words[k] === "--") k += 1;
    if (!havePattern && k < words.length) skips.add(k);
  }
  return skips;
}

function contentFlag(token) {
  return GIT_CONTENT_FLAGS.some(full => optIs(token, full, 4)) || /^-\d*[pu]$/.test(token)
    || token.startsWith("-S") || token.startsWith("-G");
}

function gitCalls(words) {
  const calls = [];
  for (let i = 0; i < words.length; i++) {
    const name = wordBase(words[i]);
    const dashed = /^git-([a-z-]+)$/.exec(name);
    if (dashed) {
      calls.push([dashed[1], words.slice(i + 1)]);
    } else if (name === "git") {
      let k = i + 1;
      while (k < words.length && words[k].startsWith("-")) k += GIT_GLOBAL_ARG_FLAGS.has(words[k]) ? 2 : 1;
      if (k < words.length) calls.push([words[k].toLowerCase(), words.slice(k + 1)]);
    }
  }
  return calls;
}

function reflogFlagged(sub, args) {
  return GIT_REFLOG_SUBCOMMANDS.has(sub)
    && args.some(a => a === "-g" || optIs(a, "--reflog", 6) || optIs(a, "--walk-reflogs", 7));
}

function gitHit(sub, args) {
  if (sub === "cat-file" && args.some(a => optIs(a, "--batch-all-objects", 9))) return "git cat-file --batch-all-objects";
  if (sub === "fsck" || sub === "fsck-objects") {
    const bad = args.some(a => optIs(a, "--lost-found", 4) || optIs(a, "--unreachable", 4) || optIs(a, "--dangling", 3)
      || optIs(a, "--no-reflogs", 6));
    if (bad || !args.some(a => optIs(a, "--no-dangling", 8))) return "git fsck";
  }
  if (GIT_DENIED_SUBCOMMANDS.has(sub)) return "git " + sub;
  const content = args.some(contentFlag);
  if ((reflogFlagged(sub, args) && (GIT_CONTENT_SUBCOMMANDS.has(sub) || content)) || (sub === "reflog" && content)) {
    return "git " + sub + " reflog content";
  }
  return null;
}

function gitRole(sub, args) {
  const feeder = sub === "reflog" || reflogFlagged(sub, args) || (
    sub === "rev-list" && args.some(a => optIs(a, "--objects", 5))
    && args.some(a => a === "--all" || optIs(a, "--reflog", 6)));
  const sink = GIT_RECOVER_SUBCOMMANDS.has(sub) || (sub === "cat-file" && args.some(a => a.startsWith("--batch")));
  return [feeder, sink];
}

function isRecursive(name, args) {
  const low = args.map(a => a.toLowerCase());
  if (ALWAYS_RECURSIVE.has(name)) return true;
  if (GREP_FAMILY.has(name)) {
    return args.some(a => /^-[a-zA-Z]*[rR][a-zA-Z]*$/.test(a) || a === "--recursive" || a === "--dereference-recursive")
      || low.includes("-recurse") || (args.includes("-d") && args.includes("recurse"));
  }
  if (name === "cp" || name === "scp" || name === "copy-item" || name === "cpi") {
    return args.some(a => /^-[a-zA-Z]*[rRa][a-zA-Z]*$/.test(a) || a === "--recursive") || low.includes("-recurse");
  }
  if (name === "tar") return args.length > 0 && (args[0] === "--create" || /^-?[a-zA-Z]*c[a-zA-Z]*$/.test(args[0]));
  return name === "findstr" && low.includes("/s");
}

function isContentReader(words) {
  const consumes = words.some(w => GREP_FAMILY.has(wordBase(w)) || wordBase(w) === "sed" || wordBase(w) === "awk");
  return words.some(w => CONTENT_READERS.has(wordBase(w)) || /^-(?:exec|execdir|ok|okdir)$/.test(w) || (w === "$" && consumes));
}

function sweepHit(scan, stages, content) {
  const hasTest = TEST_RE.test(stages.flatMap(st => (st ? st.words : [])).join(" "));
  for (const st of stages) {
    if (!st) continue;
    for (let i = 0; i < st.words.length; i++) {
      const name = wordBase(st.words[i]);
      const rec = isRecursive(name, st.words.slice(i + 1));
      const enumerates = ENUMERATORS.has(name);
      if ((rec || (enumerates && content)) && scan.above([...st.ops, st.start], rec)) {
        return name + " over a directory holding the holdout store";
      }
      if (!hasTest) continue;
      for (const op of st.ops) {
        const broad = rec || (enumerates && content) || (CONTENT_READERS.has(name) && op.some(s => GLOB_RE.test(s)));
        if (broad && scan.inTmp(op)) return name + " sweeping temp directories for tests";
      }
    }
  }
  return null;
}

function scanStage(scan, words, cur) {
  const lead = leadIndex(words);
  const skips = grepSkips(words);
  const ops = [];
  for (let i = 0; i < words.length; i++) {
    const token = words[i].replace(/^\d*[<>]+/, "");
    if (skips.has(i) || !token) continue;
    if (GIT_RAW_RE.test(token.replace(/\\/g, "/"))) return { hit: token, stage: null };
    if (token.startsWith("-") && !token.includes("=")) continue;
    const cands = scan.candidates(token, cur);
    if (computedHome(token) || scan.reaches(cands)) return { hit: token, stage: null };
    if (i > lead) ops.push(...cands);
  }
  const gwords = words.flatMap(w => w.split(/[,[\]]+/).filter(Boolean));
  const calls = [];
  for (const [sub, args] of gitCalls(gwords)) {
    const hit = gitHit(sub, args);
    if (hit) return { hit, stage: null };
    calls.push([sub, args]);
  }
  return { hit: null, stage: { words, ops, start: cur, git: calls, lead } };
}

function nextCwd(scan, st, cur) {
  const { words, lead } = st;
  if (lead >= words.length || !CD_COMMANDS.has(wordBase(words[lead])) || words.slice(lead + 1).includes("-")) return cur;
  const args = words.slice(lead + 1).filter(w => !w.startsWith("-") && !/^\/[A-Za-z]$/.test(w));
  const first = scan.candidates(args.length ? args[0] : "~", cur)[0];
  return first.some(s => GLOB_RE.test(s)) ? cur : first;
}

function gitLinkHit(stages, ci, links) {
  const feeders = [];
  const sinks = [];
  stages.forEach((st, si) => {
    if (!st) return;
    for (const [sub, args] of st.git) {
      const [feeder, sink] = gitRole(sub, args);
      if (feeder) feeders.push(si);
      if (sink) sinks.push(si);
    }
    if (st.words.some(w => wordBase(w) === "xargs")) sinks.push(si);
  });
  links.feeders.push(...feeders.map((f) => [ci, f]));
  links.sinks.push(...sinks.map((s) => [ci, s]));
  return feeders.some(f => sinks.some(s => f !== s)) ? "git history listing piped into content recovery" : null;
}

function scanText(scan, source) {
  const text = source.replace(/`([^`]*)`/g, "$$($1)");
  let cur = scan.cwd;
  const links = { feeders: [], sinks: [] };
  const chains = text.split(/\|\||&&|[;&\r\n]/);
  for (let ci = 0; ci < chains.length; ci++) {
    const stages = [];
    for (const part of chains[ci].split(/[|()]/)) {
      const words = part.split(/\s+/).filter(Boolean);
      const scanned = words.length ? scanStage(scan, words, cur) : { hit: null, stage: null };
      if (scanned.hit) return scanned.hit;
      stages.push(scanned.stage);
      if (scanned.stage) cur = nextCwd(scan, scanned.stage, cur);
    }
    const content = stages.some(st => st !== null && isContentReader(st.words));
    const hit = gitLinkHit(stages, ci, links) ?? sweepHit(scan, stages, content);
    if (hit) return hit;
  }
  const crossed = links.feeders.some(([fc, fs]) => links.sinks.some(([sc, ss]) => fc !== sc || fs !== ss));
  return LOOP_RE.test(text) && crossed ? "git history listing piped into content recovery" : null;
}

function inlineNameHit(text, evalMode) {
  const reduced = text.toLowerCase().replace(/[\s'"+,()[\]`\\^$\/]/g, "");
  if (!reduced.includes("deepmodebot-holdout")) return null;
  const interpreted = text.split(/[\s;&|()'"`]+/).some(w => w !== "" && INTERPRETER_RE.test(wordBase(w)));
  return evalMode || interpreted ? HOLDOUT_DIR : null;
}

function holdoutCommandHit(command, cwd, evalMode = false) {
  const stripped = String(command ?? "").replace(/(-m|--message)(=|\s+)("[^"]*"|'[^']*')/g, '$1 ""');
  const text = stripped.replace(/\\\r?\n/g, " ");
  const scan = new HoldoutScan(cwd);
  const inline = inlineNameHit(text, evalMode);
  if (inline) return inline;
  const flat = text.replace(/\$(?=['"])/g, "").replace(/['"]/g, "");
  for (const view of [flat.replace(/\\/g, "/"), flat.replace(/[\\^`]/g, "")]) {
    const hit = scanText(scan, view);
    if (hit) return hit;
  }
  return null;
}

function toolVariants(value) {
  const out = [value, value.replace(/#[0-9A-Za-z]{4}$/, ""), value.replace(/:\d+(?:-\d+)?(?:,.*)?$/, "")];
  for (const pattern of [/^\[(.+)#[0-9A-Za-z]+\]$/, /^(.{2,}?):[^/\\]/]) {
    const match = pattern.exec(value);
    if (match) out.push(match[1]);
  }
  return out.filter((v, i) => v !== "" && !out.slice(0, i).includes(v));
}

function toolStrings(value) {
  if (typeof value === "string") return [value];
  return Array.isArray(value) ? value.filter(v => typeof v === "string") : [];
}

function holdoutToolHit(toolName, input, cwd) {
  const search = SEARCH_TOOL_RE.test(toolName);
  const patternOk = search && !toolName.toLowerCase().includes("grep");
  const bases = [];
  const patterns = [];
  for (const [key, value] of Object.entries(input)) {
    const norm = key.replace(/[_\-\s]/g, "").toLowerCase();
    if (TOOL_PATTERN_KEYS.has(norm) && (norm !== "pattern" || patternOk)) patterns.push(...toolStrings(value));
    if (TOOL_PATH_KEYS.has(norm)) bases.push(...toolStrings(value));
  }
  if (!search && bases.length === 0 && patterns.length === 0) return null;
  const scan = new HoldoutScan(cwd);
  const texts = [...bases, ...patterns].flatMap(value => value.split(";"));
  for (const base of bases.length ? bases : [joinSegs(scan.cwd)]) {
    for (const pattern of patterns) texts.push(base.replace(/[/\\]+$/, "") + "/" + pattern);
  }
  for (const text of texts) {
    for (const variant of toolVariants(text.trim())) {
      const cands = scan.candidates(variant, scan.cwd);
      if (GIT_RAW_RE.test(variant.replace(/\\/g, "/")) || scan.reaches(cands) || (search && scan.above(cands, true))) return variant;
    }
  }
  return search && bases.length === 0 && scan.above([scan.cwd]) ? joinSegs(scan.cwd) : null;
}

function main() {
  const mode = process.argv[2] === "enforce" ? "enforce" : "session";
  const raw = readStdinText();
  let event;
  try {
    event = JSON.parse(raw);
  } catch {
    process.stderr.write("deepmodebot contain guard: unreadable hook input; not blocking\n");
    writeJsonAndExit({});
    return;
  }
  if (!event || typeof event !== "object") {
    writeJsonAndExit({});
    return;
  }

  const markPath = sessionMarkPath(event);
  const convId = conversationId(event);
  const promptText = String(event.lastUserInput ?? event.prompt ?? "");
  const isStop = event.hookEventName === "Stop";
  const isPreToolUse =
    event.hookEventName === "PreToolUse" ||
    (event.hookEventName == null && event.toolCall != null);

  if (isStop) {
    const termReason = String(event.terminationReason ?? "NO_TOOL_CALL");
    if (termReason && termReason !== "NO_TOOL_CALL") {
      writeJsonAndExit({});
      return;
    }
    const stopCwd = resolveSessionCwd(event);
    const stopRoots = projectRoots(stopCwd);
    const stopRoot = stopRoots[0];
    const specMode = specRubricMode(stopRoot);
    const loopMode = agenticLoopMode(stopRoot);
    const state = markPath ? readMarkState(markPath) : null;
    const continuations = state ? state.stopContinuations : 0;
    if (continuations >= MAX_STOP_CONTINUATIONS) {
      writeJsonAndExit({});
      return;
    }
    const specEnforcedStop = specMode !== "off" && (Boolean(state && state.specEnforced) || specMode === "always");
    const boardExists = hasSessionBoard(stopRoot, convId);
    if (specMode !== "off" && (specEnforcedStop || boardExists)) {
      const verdict = runSpecHookCheck(stopRoot, "stop", {
        session: convId,
        dirty: Boolean(state && state.editedRepo),
        requireBoard: specEnforcedStop,
        strictSession: true,
      });
      if (verdict.block) {
        if (markPath && state) {
          try {
            writeMarkState(markPath, { ...state, stopContinuations: continuations + 1 });
          } catch {
            // Non-fatal.
          }
        }
        writeJsonAndExit({ decision: "continue", reason: verdict.reason });
        return;
      }
    }
    const loopEnforcedStop = loopMode !== "off" && (Boolean(state && (state.active || state.specEnforced)) || loopMode === "always");
    if (loopEnforcedStop && Boolean(state && state.editedRepo)) {
      const loopVerdict = runAgenticLoopHookCheck(stopRoot, "stop", {
        session: convId,
        dirty: true,
        requireFriction: true,
      });
      if (loopVerdict.block) {
        if (markPath && state) {
          try {
            writeMarkState(markPath, { ...state, stopContinuations: continuations + 1 });
          } catch {
            // Non-fatal.
          }
        }
        writeJsonAndExit({ decision: "continue", reason: loopVerdict.reason });
        return;
      }
    }
    writeJsonAndExit({});
    return;
  }

  if (!isPreToolUse) {
    const steps = [];
    const preCwd = resolveSessionCwd(event);
    const preRoots = projectRoots(preCwd);
    const specMode = specRubricMode(preRoots[0]);
    if (claimRulesNotice(event)) {
      const notice = rulesNoticeStep(preCwd);
      if (notice) steps.push(notice);
    }
    const activated = ACTIVATION_RE.test(promptText);
    const invocationNum = typeof event.invocationNum === "number" ? event.invocationNum : null;
    const isFreshTurn = invocationNum === null || invocationNum <= 1;
    if (activated || specMode === "always") {
      const prevState = markPath ? readMarkState(markPath) : null;
      const specEnforced = specMode !== "off";
      let curState = prevState ?? {
        active: activated,
        mapInjected: false,
        specInjected: false,
        specEnforced,
        editedRepo: false,
        stopContinuations: 0,
      };
      if (markPath) {
        try {
          curState = markSessionActive(markPath, prevState, {
            active: activated || Boolean(prevState && prevState.active),
            specEnforced: specEnforced || Boolean(prevState && prevState.specEnforced),
            stopContinuations: isFreshTurn ? 0 : (prevState ? prevState.stopContinuations : 0),
          });
        } catch {
          // Unable to persist session mark; continue without failing the turn.
        }
      }
      if (activated && !curState.mapInjected && isFreshTurn) {
        try {
          const onlyIfDbExists = READ_ONLY_MAP_RE.test(promptText);
          const overview = buildWorkspaceMapOverview(preCwd, { onlyIfDbExists });
          if (overview) {
            curState = { ...curState, mapInjected: true };
            if (markPath) {
              try {
                writeMarkState(markPath, curState);
              } catch {
                // Non-fatal: still return the overview for this invocation.
              }
            }
            steps.push({
              systemMessage: {
                systemMessage: `deepmodebot workspace-map (auto-injected):\n${overview}`,
                metadata: { source: "deepmodebot", kind: "workspace-map" },
              },
            });
          }
        } catch {
          // Fail open cleanly if workspace-map overview cannot be generated.
        }
      }
      if (specEnforced && !curState.specInjected && isFreshTurn && !READ_ONLY_MAP_RE.test(promptText)) {
        curState = { ...curState, specInjected: true };
        if (markPath) {
          try {
            writeMarkState(markPath, curState);
          } catch {
            // Non-fatal.
          }
        }
        steps.push({
          systemMessage: {
            systemMessage: specRubricDirective(convId),
            metadata: { source: "deepmodebot", kind: "spec-rubric" },
          },
        });
      }
    }
    writeJsonAndExit(steps.length ? { injectSteps: steps } : {});
    return;
  }

  const toolCall = event.toolCall && typeof event.toolCall === "object" ? event.toolCall : {};
  const toolName = String(toolCall.name ?? "");
  const args = toolCall.args && typeof toolCall.args === "object" ? toolCall.args : {};
  const sessionCwd = resolveSessionCwd(event);
  const ruleTarget = args.Path ?? args.TargetFile ?? args.path ?? args.targetFile;
  const ruleCwd = SHELL_TOOLS.has(toolName) && typeof (args.Cwd ?? args.cwd) === "string"
    ? absolute(String(args.Cwd ?? args.cwd), sessionCwd)
    : sessionCwd;
  const ruleReason = SHELL_TOOLS.has(toolName)
    ? ruleDenyReason(ruleCwd, [], String(args.CommandLine ?? args.command ?? args.cmd ?? ""))
    : WRITE_TOOLS.has(toolName) && typeof ruleTarget === "string" && ruleTarget.trim()
      ? ruleDenyReason(sessionCwd, [ruleTarget.trim()], "")
      : "";
  if (ruleReason) {
    writeJsonAndExit({ decision: "deny", reason: ruleReason });
    return;
  }

  const markState = markPath ? readMarkState(markPath) : null;
  const parentMark = sessionMarkPath({ conversationId: process.env.AGY_PARENT_CONVERSATION_ID });
  const parentState = parentMark ? readMarkState(parentMark) : null;
  const active = mode === "enforce" || Boolean(markState && markState.active) || Boolean(parentState && parentState.active);
  const sessionRoots = projectRoots(sessionCwd);
  const specMode = specRubricMode(sessionRoots[0]);
  const loopMode = agenticLoopMode(sessionRoots[0]);
  const specEnforced = specMode !== "off" && (Boolean(markState && markState.specEnforced) || specMode === "always");
  const loopEnforced = loopMode !== "off" && (active || specEnforced || loopMode === "always");

  if (active || process.env.DEEPMODEBOT_WORKER_ID) {
    const holdoutHit = SHELL_TOOLS.has(toolName)
      ? holdoutCommandHit(String(args.CommandLine ?? args.command ?? args.cmd ?? ""), ruleCwd)
      : holdoutToolHit(toolName, args, sessionCwd);
    if (holdoutHit) {
      writeJsonAndExit({ decision: "deny", reason: holdoutReason(holdoutHit) });
      return;
    }
  }
  if (!active && !specEnforced && !loopEnforced) {
    writeJsonAndExit({ decision: "allow" });
    return;
  }
  if (toolName === "invoke_subagent") {
    writeJsonAndExit(spawnVerdict(args));
    return;
  }

  if (SHELL_TOOLS.has(toolName)) {
    const cmdStr = args.CommandLine ?? args.command ?? args.cmd ?? "";
    const hit = findShellRewardHack(cmdStr);
    if (hit) {
      writeJsonAndExit({
        decision: "deny",
        reason: `deepmodebot anti-reward-hacking guard blocked "${hit}": builders may not zero thresholds, skip reference/verification gates, or tamper with provenance ledgers. [AI021-AI025 MUST DO: Fix the underlying defect with original thresholds intact. NEVER DO: Bypass hooks, overwrite snapshots unattended, or lower metric floors.]`,
      });
      return;
    }
    const shipRoot = projectRoots(ruleCwd)[0];
    if (isShipCommand(cmdStr) && specMode !== "off" && (specEnforced || hasSessionBoard(shipRoot, convId))) {
      const shipVerdict = runSpecHookCheck(shipRoot, "pre-ship", {
        session: convId,
        dirty: Boolean(markState && markState.editedRepo),
        requireBoard: specEnforced,
        strictSession: true,
      });
      if (shipVerdict.block) {
        writeJsonAndExit({ decision: "deny", reason: shipVerdict.reason });
        return;
      }
    }
    const shipLoopMode = agenticLoopMode(shipRoot);
    const shipLoopEnforced = shipLoopMode !== "off" && (active || specEnforced || shipLoopMode === "always");
    if (shipLoopEnforced) {
      const loopEvent = PR_CREATE_CMD_RE.test(cmdStr)
        ? "pre-pr"
        : PR_MERGE_CMD_RE.test(cmdStr)
          ? "pre-merge"
          : isShipCommand(cmdStr)
            ? "pre-ship"
            : "";
      if (loopEvent) {
        const lv = runAgenticLoopHookCheck(shipRoot, loopEvent, {
          cmd: cmdStr,
          session: convId,
          dirty: Boolean(markState && markState.editedRepo),
          requireFriction: loopEvent === "pre-merge",
        });
        if (lv.block) {
          writeJsonAndExit({ decision: "deny", reason: lv.reason });
          return;
        }
      }
    }
    writeJsonAndExit({ decision: "allow" });
    return;
  }
  if (!WRITE_TOOLS.has(toolName)) {
    writeJsonAndExit({ decision: "allow" });
    return;
  }
  const target = args.Path ?? args.TargetFile ?? args.path ?? args.targetFile;
  if (typeof target !== "string" || !target.trim()) {
    writeJsonAndExit({ decision: "allow" });
    return;
  }

  const cwd = resolveSessionCwd(event);
  const roots = projectRoots(cwd);
  if (!event.cwd && Array.isArray(event.workspacePaths)) {
    for (const ws of event.workspacePaths.slice(1)) {
      if (typeof ws === "string" && ws.trim()) {
        for (const extraRoot of projectRoots(expandHome(ws.trim()))) {
          if (!roots.includes(extraRoot)) roots.push(extraRoot);
        }
      }
    }
  }

  const absTarget = absolute(target.trim(), cwd);
  const sliceReason = sliceDenyReason(roots[0], absTarget);
  if (sliceReason) {
    writeJsonAndExit({ decision: "deny", reason: sliceReason });
    return;
  }
  const resolvedTarget = real(absTarget);
  const allowed = allowedRoots(roots, event);
  if (active && !allowed.some(r => inside(resolvedTarget, r))) {
    const root = path.normalize(roots[0]);
    const reason =
      `deepmodebot keeps all writes inside the project root ${root}. ${target} is outside it. ` +
      `Put scratch and temp files in ${path.join(root, ".scratch")} and worktrees in ` +
      `${path.join(root, ".worktrees")}. If the user explicitly named this path, add it to ` +
      `extraWriteRoots in ${path.join(root, ".deepmodebot.json")}.`;
    writeJsonAndExit({ decision: "deny", reason });
    return;
  }

  if (allowed.some(r => inside(resolvedTarget, r))) {
    const designReason = designContractDenyReason(roots[0], resolvedTarget, target, args);
    if (designReason) {
      writeJsonAndExit({ decision: "deny", reason: designReason });
      return;
    }
  }

  if (isSpecRubricPath(absTarget) || isSpecRubricPath(target)) {
    writeJsonAndExit({
      decision: "deny",
      reason: "deepmodebot spec-rubric anti-tamper blocked direct edits to .scratch/spec-rubric/: use spec_rubric.py init/update/verify/reverify-all instead.",
    });
    return;
  }
  if (isAgenticLoopPath(absTarget) || isAgenticLoopPath(target)) {
    writeJsonAndExit({
      decision: "deny",
      reason: "deepmodebot agentic-loop anti-tamper blocked direct edits to .scratch/agentic-loop/: use agentic_loop.py friction file|none|resolve instead.",
    });
    return;
  }

  if (!process.env.DEEPMODEBOT_WORKER_ID && specEnforced && isNonScratchRepoWrite(roots[0], absTarget)) {
    const preWrite = runSpecHookCheck(roots[0], "pre-write", {
      session: convId,
      target: absTarget,
      requireBoard: true,
      strictSession: true,
    });
    if (preWrite.block) {
      writeJsonAndExit({ decision: "deny", reason: preWrite.reason });
      return;
    }
  }
  if (!process.env.DEEPMODEBOT_WORKER_ID && (specEnforced || loopEnforced) && isNonScratchRepoWrite(roots[0], absTarget)) {
    if (markPath && (!markState || !markState.editedRepo)) {
      try {
        const base = markState ?? { active: false, mapInjected: false, specInjected: false, specEnforced, editedRepo: false, stopContinuations: 0 };
        writeMarkState(markPath, { ...base, editedRepo: true });
      } catch {
        // Non-fatal.
      }
    }
  }

  writeJsonAndExit({ decision: "allow" });
}

main();
