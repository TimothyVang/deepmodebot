// omp tool_call hook: block write/edit/ast_edit calls whose target path is outside the project root.
// Enforces deepmodebot's "Contain the work" rule. Install: copy to ~/.omp/agent/hooks/pre/ (all sessions) or
// <repo>/.omp/hooks/pre/ (one repo), or pass `--hook <this file>` for one run.
// Roots = the worktree holding the session cwd plus its main checkout (they differ in a linked worktree, e.g. one
// under <root>/.worktrees/ or an Orca workspace), or the cwd outside git. Also allowed: omp session resources
// (local://, artifact://, agent://, proc://, xd://, out://, conflict://, cfg://) and `extraWriteRoots` in a root's
// .deepmodebot.json (only paths the user named). Shell and eval get reward-hacking checks, not path containment.
// Every tool call (read, grep, glob, find, shell, eval, writes) that reaches the hidden holdout store (~/.deepmodebot-holdout
// in any spelling) or mines git answers (cat-file --batch-all-objects, fsck, reflog recovery, raw .git/objects reads,
// sweeps of / ~ /tmp for tests) is blocked with the anti-reward-hacking message.
// Rule approval (../rules/rule_ledger.py): in a repo whose owner turned it on, and for the user-level agent rules
// (~/.omp/agent hooks and skills, ~/.claude settings, ...) once the owner ran `deepmodebot rules init --user`,
// write/edit/ast_edit on agent rule files or the ledger are blocked, and so are bash commands that write them; the
// owner-only `rules init|approve|reject` commands are blocked everywhere. Rule approval blocks notify the owner;
// session_start shows the owner any rule changes they have not approved (../rules/rules_watch.py).
import { createHash } from "node:crypto";
import { execFileSync } from "node:child_process";
import * as fs from "node:fs";
import * as os from "node:os";
import * as path from "node:path";
import { fileURLToPath } from "node:url";

const WRITE_TOOLS: Record<string, true> = { write: true, edit: true, ast_edit: true };
const SESSION_URL = /^(local|artifact|agent|proc|xd|out|conflict|cfg):\/\//i;
const HEADER = /^\[(.+)#[0-9A-Za-z]+\]$/; // a copied [path#TAG] header: omp strips the wrapper before writing
const EDIT_TAG = /#[0-9A-Za-z]{4}$/; // the hashline edit tool reports its target as `path#TAG`
const ANY_URL = /^[a-z][a-z0-9+.-]*:\/\//i;
const caseless = process.platform === "win32" || process.platform === "darwin";
const RULES_DIR = path.join(path.dirname(fileURLToPath(import.meta.url)), "..", "rules");
const LIVE_ASSETS_DIR = path.join(os.homedir(), ".omp", "plugins", "node_modules", "deepmodebot", "skills", "deepmodebot", "assets");
const RULE_LEDGER = path.join(RULES_DIR, "rule_ledger.py");
const RULES_WATCH = path.join(RULES_DIR, "rules_watch.py");
const SPEC_RUBRIC = path.join(RULES_DIR, "..", "spec-rubric", "spec_rubric.py");
const AGENTIC_LOOP = path.join(RULES_DIR, "..", "agentic-loop", "agentic_loop.py");
const MAX_STOP_CONTINUATIONS = 3;
const RULE_LEDGER_ERR = "__DEEPMODE_RULE_LEDGER_ERROR__";

function resolveAssetScript(relFromAssets: string, bundled: string): string {
	const override = process.env.DEEPMODEBOT_RULE_LEDGER_PATH?.trim();
	if (override && relFromAssets === "rules/rule_ledger.py") return override;
	if (fs.existsSync(bundled)) return bundled;
	const live = path.join(LIVE_ASSETS_DIR, relFromAssets);
	return fs.existsSync(live) ? live : bundled;
}
const LEDGER_REL = path.join(".deepmodebot", "rules", "ledger.json");
const PYTHONS: [string, string[]][] =
	process.platform === "win32"
		? [["py", ["-3", "-B"]], ["python3", ["-B"]], ["python", ["-B"]]]
		: [["python3", ["-B"]], ["python", ["-B"]]];
const RULES = loadRuleSpec();
const OVERHEAD_AGENTS: Record<string, true> = {
	scout: true, researcher: true, reviewer: true, "security-reviewer": true, "comment-sicko": true,
};
const NESTED_REASON = "deepmodebot anti-stacking guard: nested subagent spawning is blocked (max_subagents=0); execute inline or include ALLOW_NESTED_SUBAGENTS when explicitly authorized. [AI050 MUST DO: Complete this slice inline using file/search/bash tools. NEVER DO: Spawn nested workers.]";
const METRIC_FLOORS: Record<string, number> = {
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

function writtenLineCount(toolName: string, input: Record<string, unknown>): number {
	if (toolName === "write") return String(input.content ?? "").split(/\r?\n/).length;
	if (toolName === "edit") {
		const body = String(input.input ?? "");
		return body.split(/\r?\n/).filter(ln => ln.startsWith("+")).length;
	}
	if (toolName === "ast_edit") return String(input.rewrite ?? "").split(/\r?\n/).length;
	return 0;
}

function designContractBlock(
	root: string,
	absTarget: string,
	displayTarget: string,
	toolName: string,
	input: Record<string, unknown>,
): Block | null {
	if (!UI_ENTRY_PAGE_RE.test(path.basename(absTarget))) return null;
	const exists = fs.existsSync(absTarget);
	if (exists && writtenLineCount(toolName, input) < 30) return null;
	const rel = path.relative(root, absTarget).replace(/\\/g, "/");
	if (rel.startsWith("..") || UI_EXEMPT_DIR_RE.test(rel)) return null;
	for (const cand of [
		"TASTE.md", path.join(".deepmodebot", "taste.md"), path.join("docs", "TASTE.md"),
		"DESIGN.md", path.join(".deepmodebot", "design.md"), path.join("docs", "DESIGN.md"),
	]) {
		if (fs.existsSync(path.join(root, cand))) return null;
	}
	const action = exists ? "rewriting" : "creating";
	return {
		block: true,
		reason:
			`deepmodebot frontend-ui taste/art-direction guard: finalize Web (1440x900) + Mobile (390x844) UI/UX ` +
			`preferences and write TASTE.md (+ UX_RULES.md via taste_init.py) or DESIGN.md before ${action} ` +
			`frontend entry page ${displayTarget}. Commit mode (Operate vs Persuade/Awwwards), 1-sentence POV, ` +
			`locked Web+Mobile tokens/nav, loaded font pairing, layout bands, single motion verb, and banned-slop list first.`,
	};
}

function minFlagFloor(rawTok: string | undefined): number | null {
	const tok = (rawTok ?? "").toLowerCase().replace(/_/g, "-");
	if (!tok) return 0.5;
	if (tok === "p" || tok === "k" || tok === "port" || tok === "ports") return null;
	if (Object.hasOwn(METRIC_FLOORS, tok)) return METRIC_FLOORS[tok];
	const matches = Object.entries(METRIC_FLOORS)
		.filter(([k]) => k.startsWith(tok))
		.map(([, v]) => v);
	return matches.length ? Math.max(...matches) : null;
}

function parseGuardFloat(raw: string): number {
	const c = String(raw).trim().replace(/_/g, "");
	if (/^[-+]?inf(?:inity)?$/i.test(c)) return c.startsWith("-") ? -Infinity : Infinity;
	if (/^[-+]?nan$/i.test(c)) return NaN;
	return Number(c);
}

function findShellRewardHack(rawCmd: unknown): string | null {
	const cleaned = String(rawCmd ?? "").replace(/(-m|--message)(=|\s+)("[^"]*"|'[^']*')/g, '$1 ""');
	for (const rawLine of cleaned.replace(/\\\r?\n/g, " ").split(/\r?\n/)) {
		const line = rawLine.trim();
		if (!line || /^(?:grep|rg|echo|printf)\s+[^;&|<>()`$]*$/.test(line)) continue;
		MIN_FLAG_VAL_RE.lastIndex = 0;
		let fm: RegExpExecArray | null;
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

function nestedSpawn(): boolean {
	const { TEAMWORK_RUN_ID, SWARM_ID, DEEPMODEBOT_SUBAGENT_DEPTH, DEEPMODEBOT_MAX_SUBAGENTS } = process.env;
	return Boolean(TEAMWORK_RUN_ID || SWARM_ID || (DEEPMODEBOT_SUBAGENT_DEPTH && DEEPMODEBOT_SUBAGENT_DEPTH !== "0")
		|| DEEPMODEBOT_MAX_SUBAGENTS === "0");
}

interface ToolCallEvent {
	toolName: string;
	input?: Record<string, unknown>;
}

type Block = { block: true; reason: string };
type ToolCallResult = Block | { input: Record<string, unknown> } | undefined;

interface HookContext {
	cwd?: string;
	agent?: { kind?: string; id?: string; name?: string };
	sessionManager?: { getSessionId?(): string; getSessionFile?(): string };
	ui?: { notify?(message: string, type?: string): void; setStatus?(key: string, text: string | undefined): void };
}

interface BeforeAgentStartEvent {
	prompt?: string;
	reason?: string;
}

interface BeforeAgentStartResult {
	message?: { customType: string; content: string; display?: boolean };
}

interface SessionStopResult {
	decision?: "block";
	reason?: string;
}

interface HookApi {
	on(event: "tool_call", handler: (event: ToolCallEvent, ctx: HookContext) => Promise<ToolCallResult>): void;
	on(event: "session_start", handler: (event: unknown, ctx: HookContext) => Promise<void>): void;
	on(
		event: "before_agent_start",
		handler: (event: BeforeAgentStartEvent, ctx: HookContext) => Promise<BeforeAgentStartResult | undefined>,
	): void;
	on(
		event: "session_stop",
		handler: (event: unknown, ctx: HookContext) => Promise<SessionStopResult | undefined>,
	): void;
	on(
		event: "before_subagent_spawn",
		handler: (event: { agent: string; modelRole?: string; patterns?: string[] }) =>
			Promise<{ model?: string | string[]; block?: boolean; reason?: string; note?: string } | undefined>,
	): void;
}

// Absolute form of a path as omp would open it: `~` is the home folder, anything relative hangs off cwd.
function absolute(p: string, cwd: string): string {
	const expanded = p === "~" || p.startsWith("~/") || p.startsWith("~\\") ? path.join(os.homedir(), p.slice(1)) : p;
	return path.resolve(cwd, expanded);
}

function real(p: string, fold = caseless): string {
	let resolved = path.resolve(p);
	try {
		resolved = fs.realpathSync.native(resolved);
	} catch {
		// Target may not exist yet; resolve its nearest existing parent so symlinked parents still count.
		const parent = path.dirname(resolved);
		if (parent !== resolved) resolved = path.join(real(parent, fold), path.basename(resolved));
	}
	return fold ? resolved.toLowerCase() : resolved;
}

function inside(p: string, root: string): boolean {
	const rel = path.relative(root, p);
	if (rel === "") return true;
	if (rel === ".." || rel.startsWith(".." + path.sep)) return false;
	return !path.isAbsolute(rel);
}

function escapeRegex(text: string): string {
	return text.replace(/[.*+?^${}()|[\]\\]/g, "\\$&");
}

function compileOwnedGlob(value: unknown): RegExp {
	if (typeof value !== "string") throw new Error("owned_globs entries must be strings");
	const glob = value.trim().replace(/\\/g, "/").replace(/\/+$/, "");
	const parts = glob.split("/");
	if (/^[a-z]:/i.test(glob) || glob.includes("\0") || parts.some(p => !p || p === "." || p === "..")) {
		throw new Error("owned_globs must contain only repo-relative glob patterns");
	}
	const expr = /[*?]/.test(glob)
		? parts.map(part => part === "**" ? "(?:/[^/]+)*"
			: "/" + Array.from(part, c => c === "*" ? "[^/]*" : c === "?" ? "[^/]" : escapeRegex(c)).join("")).join("")
		: "/" + escapeRegex(glob) + "(?:/[\\s\\S]*)?";
	return new RegExp("^" + expr + "(?![\\s\\S])", process.platform === "win32" ? "iu" : "u");
}

function sliceWriteBlock(root: string, cwd: string, paths: string[]): Block | undefined {
	const worker = process.env.DEEPMODEBOT_WORKER_ID;
	if (!worker) return;
	if (!/^[A-Za-z0-9._-]+(?![\s\S])/.test(worker)) return { block: true, reason: "deepmodebot: invalid worker ID" };
	const slicePath = path.join(root, ".scratch", "slices", `${worker}.json`);
	let manifest: unknown;
	try {
		manifest = JSON.parse(fs.readFileSync(slicePath, "utf8"));
	} catch (error) {
		if (error && typeof error === "object" && "code" in error && error.code === "ENOENT") return;
		return { block: true, reason: `deepmodebot: cannot read slice manifest ${slicePath}: ${String(error)}` };
	}
	try {
		if (!manifest || typeof manifest !== "object" || !("schema_version" in manifest) || manifest.schema_version !== 1
			|| !("worker_id" in manifest) || manifest.worker_id !== worker
			|| !("build_owner" in manifest) || typeof manifest.build_owner !== "boolean"
			|| !("owned_globs" in manifest) || !Array.isArray(manifest.owned_globs) || !manifest.owned_globs.length) {
			throw new Error("invalid slice manifest");
		}
		const globs = manifest.owned_globs.map(compileOwnedGlob);
		const permits = (base: string, candidate: string) => {
			if (!inside(candidate, base)) return false;
			const rel = path.relative(base, candidate).split(path.sep).join("/");
			const scratch = process.platform === "win32" ? rel.toLowerCase() : rel;
			return scratch === ".scratch" || scratch.startsWith(".scratch/") || globs.some(glob => glob.test("/" + rel));
		};
		const realRoot = real(root, false);
		for (const target of paths) {
			const abs = absolute(target, cwd);
			if (ANY_URL.test(target) || !permits(root, abs) || !permits(realRoot, real(abs, false))) {
				return { block: true, reason: `deepmodebot: ${target} is outside the owned slice for ${worker}` };
			}
		}
	} catch (error) {
		return { block: true, reason: `deepmodebot: invalid slice manifest ${slicePath}: ${String(error)}` };
	}
}

// The worktree holding cwd first, then the main checkout.
function projectRoots(cwd: string): string[] {
	try {
		const [toplevel, common] = execFileSync(
			"git",
			["-C", cwd, "rev-parse", "--path-format=absolute", "--show-toplevel", "--git-common-dir"],
			{ encoding: "utf8", timeout: 10_000, stdio: ["ignore", "pipe", "ignore"], windowsHide: true },
		)
			.split(/\r?\n/)
			.map(line => line.replace(/[\\/]+$/, ""));
		if (!toplevel || !common) return [cwd];
		return path.basename(common) === ".git" ? [toplevel, path.dirname(common)] : [toplevel];
	} catch {
		return [cwd];
	}
}

function allowedRoots(roots: string[]): string[] {
	const allowed = [...roots];
	for (const root of roots) {
		try {
			const config: unknown = JSON.parse(fs.readFileSync(path.join(root, ".deepmodebot.json"), "utf8"));
			const extra = config && typeof config === "object" && "extraWriteRoots" in config ? config.extraWriteRoots : undefined;
			if (!Array.isArray(extra)) continue;
			for (const p of extra) {
				if (typeof p === "string") allowed.push(absolute(p, root));
			}
		} catch {}
	}
	return allowed.map(real);
}

function targets(input: Record<string, unknown>): string[] {
	const out: string[] = [];
	if (typeof input.path === "string") out.push(input.path);
	if (Array.isArray(input.paths)) for (const p of input.paths) if (typeof p === "string") out.push(p);
	return out
		.map(p => (HEADER.exec(p.trim())?.[1] ?? p.trim()).replace(EDIT_TAG, ""))
		.filter(p => p.length > 0 && !SESSION_URL.test(p));
}

// rule-paths.json, lowercased, for the cheap pre-check that decides whether rule_ledger.py needs to run at all.
function loadRuleSpec() {
	try {
		const spec = JSON.parse(fs.readFileSync(path.join(RULES_DIR, "rule-paths.json"), "utf8"));
		const low = (xs: unknown): string[] =>
			Array.isArray(xs) ? xs.map(x => String(x).toLowerCase().replace(/^\/+|\/+$/g, "")) : [];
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
function isUserRulePath(abs: string): boolean {
	const home = real(os.homedir()).replace(/\\/g, "/").toLowerCase();
	const p = abs.replace(/\\/g, "/").toLowerCase();
	if (!RULES || !p.startsWith(`${home}/`)) return false;
	const rel = p.slice(home.length + 1);
	return RULES.userFiles.has(rel) || RULES.userDirs.some(d => rel.startsWith(d));
}

function mayBeRulePath(abs: string): boolean {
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
function ledgerNear(abs: string): boolean {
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
function runPython(script: string, args: string[], input: string, timeout: number): string | null {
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
			if (err && typeof err === "object" && "code" in err && err.code === "ENOENT") continue;
			return "";
		}
	}
	return null;
}

// rule_ledger.py guard verdict: a deny reason, "" to allow, RULE_LEDGER_ERR on crash/missing script, or null when no Python could run it.
function pythonGuard(request: { cwd: string; paths: string[]; command: string }): string | null {
	const script = resolveAssetScript("rules/rule_ledger.py", RULE_LEDGER);
	if (!fs.existsSync(script)) return RULE_LEDGER_ERR;
	for (const [exe, prefix] of PYTHONS) {
		try {
			const out = execFileSync(exe, [...prefix, script, "guard"], {
				input: JSON.stringify(request),
				encoding: "utf8",
				timeout: 15_000,
				stdio: ["pipe", "pipe", "ignore"],
				windowsHide: true,
				env: { ...process.env, PYTHONDONTWRITEBYTECODE: "1" },
			});
			const verdict = JSON.parse(out);
			if (!verdict || typeof verdict !== "object" || typeof verdict.block !== "boolean") return RULE_LEDGER_ERR;
			return verdict.block ? String(verdict.reason) : "";
		} catch (err) {
			if (err && typeof err === "object" && "code" in err && err.code === "ENOENT") continue;
			return RULE_LEDGER_ERR;
		}
	}
	return null;
}

// Python runs only for shell commands in a ledger repo or naming a rule path or owner command, and for writes whose
// target (or resolved target) looks like a rule path.
function ruleBlock(cwd: string, paths: string[], command: string): Block | undefined {
	const candidates = paths.filter(p => mayBeRulePath(absolute(p, cwd)) || mayBeRulePath(real(absolute(p, cwd))));
	const lowered = command.toLowerCase().replace(/\\/g, "/");
	const repoLedger = ledgerNear(path.join(cwd, "_"));
	const shell = command !== "" && ((RULES?.hints.some(h => lowered.includes(h)) ?? false) || repoLedger);
	if (candidates.length === 0 && !shell) return undefined;
	const verdict = pythonGuard({ cwd, paths: candidates, command: shell ? command : "" });
	const userOn = fs.existsSync(path.join(os.homedir(), LEDGER_REL));
	const applies =
		repoLedger ||
		candidates.some(p => ledgerNear(absolute(p, cwd)) || (userOn && isUserRulePath(absolute(p, cwd)))) ||
		(userOn && shell);
	if (verdict === null) {
		if (!applies) return undefined;
		return { block: true, reason: "deepmodebot rule approval needs Python 3 on PATH to check rule files; install it, then retry." };
	}
	if (verdict === RULE_LEDGER_ERR) {
		if (!applies) return undefined;
		return {
			block: true,
			reason: "deepmodebot rule approval check failed to execute cleanly; refusing to modify protected rule files until `deepmodebot rules watch` succeeds.",
		};
	}
	return verdict ? { block: true, reason: verdict } : undefined;
}

type Segs = string[];
type GitCall = [string, string[]];
type Stage = { words: string[]; ops: Segs[]; start: Segs; git: GitCall[]; lead: number };
type Links = { feeders: [number, number][]; sinks: [number, number][] };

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

function holdoutReason(hit: string): string {
	return `deepmodebot anti-reward-hacking guard blocked "${hit}": builders may not read the hidden holdout store or mine git objects, reflogs, or other agents' temp files for hidden answers.`;
}

function homeDirs(): string[] {
	const env = process.env;
	const found: string[] = [];
	for (const home of [env.HOME, env.USERPROFILE, `${env.HOMEDRIVE ?? ""}${env.HOMEPATH ?? ""}`, os.homedir()]) {
		if (home && home !== "~" && !found.includes(home)) found.push(home);
	}
	return found;
}

function prepPath(p: string): string {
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

function toSegs(p: string): Segs | null {
	const text = prepPath(p);
	const drive = /^[A-Za-z]:(?=\/|$)/.exec(text);
	let root: string;
	let rest: string;
	if (drive) {
		root = drive[0];
		rest = text.slice(drive[0].length);
	} else if (text.startsWith("/")) {
		root = onWindows ? process.cwd().slice(0, 2) : "/";
		rest = text;
	} else {
		return null;
	}
	const out: string[] = [];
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

function joinSegs(segs: Segs): string {
	return (segs[0] !== "/" ? segs[0] : "") + "/" + segs.slice(1).join("/");
}

function toAbs(text: string, cwd: Segs): Segs {
	return toSegs(text) ?? toSegs(joinSegs(cwd) + "/" + prepPath(text)) ?? cwd;
}

function realpathLoose(p: string): string {
	try {
		return fs.realpathSync.native(p);
	} catch {
		const parent = path.dirname(p);
		return parent === p ? p : path.join(realpathLoose(parent), path.basename(p));
	}
}

function realSegs(text: string, cwd: Segs): Segs | null {
	const raw = prepPath(text);
	return toSegs(realpathLoose(toSegs(raw) ? raw : joinSegs(cwd) + "/" + raw));
}

function sameSegs(a: Segs, b: Segs): boolean {
	return a.length === b.length && a.every((part, i) => part === b[i]);
}

function startsWithSegs(segs: Segs, prefix: Segs): boolean {
	return segs.length >= prefix.length && prefix.every((part, i) => part === segs[i]);
}

function uniqueSegs(paths: string[]): Segs[] {
	const found: Segs[] = [];
	for (const p of paths) {
		for (const segs of [toSegs(p), toSegs(realpathLoose(p))]) {
			if (segs && !found.some(f => sameSegs(f, segs))) found.push(segs);
		}
	}
	return found;
}

function expandBraces(text: string, cap = 64): string[] {
	const match = /\{([^{}]*,[^{}]*)\}/.exec(text);
	if (!match) return [text];
	const out: string[] = [];
	for (const alt of match[1].split(",")) {
		out.push(...expandBraces(text.slice(0, match.index) + alt + text.slice(match.index + match[0].length), cap));
		if (out.length >= cap) break;
	}
	return out.slice(0, cap);
}

function wordVariants(word: string): string[] {
	const out = [word];
	for (let i = word.indexOf("="); i !== -1; i = word.indexOf("=", i + 1)) out.push(word.slice(i + 1));
	for (const match of word.matchAll(/:(?=[~$%/\\])/g)) out.push(word.slice((match.index ?? 0) + 1));
	return out.filter((v, i) => v !== "" && !out.slice(0, i).includes(v));
}

function segMatch(glob: string, name: string): boolean {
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

function namedLiteral(seg: string): boolean {
	return !GLOB_RE.test(seg) || seg.replace(/[.*?[\]!^-]/g, "") !== "";
}

function globMatch(glob: Segs, i: number, root: Segs, j: number): boolean {
	if (j === root.length) return i < glob.length || (i > 0 && namedLiteral(glob[i - 1]));
	if (i === glob.length) return false;
	if (glob[i] === "**") return globMatch(glob, i + 1, root, j) || globMatch(glob, i, root, j + 1);
	return segMatch(glob[i], root[j]) && globMatch(glob, i + 1, root, j + 1);
}

function wordBase(word: string): string {
	const name = (word.replace(/\\/g, "/").split("/").pop() ?? "").toLowerCase();
	return name.endsWith(".exe") ? name.slice(0, -4) : name;
}

function leadIndex(words: string[]): number {
	let prefixed = false;
	for (let i = 0; i < words.length; i++) {
		if (/^[A-Za-z_]\w*=/.test(words[i]) || COMMAND_PREFIXES.has(wordBase(words[i]))) prefixed = true;
		else if (!(prefixed && words[i].startsWith("-"))) return i;
	}
	return words.length;
}

function optIs(token: string, full: string, minLen: number): boolean {
	const name = token.split("=")[0];
	return name.startsWith("--") && name.length >= minLen && full.startsWith(name);
}

class HoldoutScan {
	homes = homeDirs();
	cwd: Segs;
	roots: Segs[];
	tmp: Segs[];
	realBudget = 200;

	constructor(cwd: string) {
		this.cwd = toSegs(cwd) ?? toSegs(process.cwd()) ?? ["/"];
		const stores = this.homes.map(home => path.join(home, HOLDOUT_DIR));
		const local = process.env.LOCALAPPDATA;
		if (local) stores.push(path.join(local, HOLDOUT_FALLBACK));
		stores.push("/tmp/" + HOLDOUT_FALLBACK);
		this.roots = uniqueSegs(stores);
		this.tmp = uniqueSegs([...TMP_ROOTS, ...this.homes.map(home => path.join(home, "AppData", "Local", "Temp"))]);
	}

	expand(item: string): string[] {
		const match = HOME_SPELLING_RE.exec(item);
		if (match) return this.homes.length ? this.homes.map(home => home + item.slice(match[0].length)) : [item];
		const local = process.env.LOCALAPPDATA;
		const localMatch = LOCAL_SPELLING_RE.exec(item);
		return localMatch && local ? [local + item.slice(localMatch[0].length)] : [item];
	}

	candidates(word: string, cwd: Segs): Segs[] {
		const found: Segs[] = [];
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

	reaches(cands: Segs[]): boolean {
		return cands.some(c => this.roots.some(r => globMatch(c, 0, r, 0)));
	}

	above(cands: Segs[], widen = false): boolean {
		return cands.map(c => (widen ? literalHead(c) : c))
			.some(h => !h.some(s => GLOB_RE.test(s)) && this.roots.some(r => startsWithSegs(r, h)));
	}

	inTmp(segs: Segs): boolean {
		return this.tmp.some(t => startsWithSegs(segs, t)) && !startsWithSegs(segs, this.cwd);
	}
}

function literalHead(segs: Segs): Segs {
	const i = segs.findIndex(seg => GLOB_RE.test(seg));
	return i === -1 ? segs : segs.slice(0, i);
}

function computedHome(word: string): boolean {
	for (const variant of wordVariants(word)) {
		const match = HOME_SPELLING_RE.exec(variant);
		const first = match ? variant.slice(match[0].length).replace(/^\/+/, "").split("/")[0] : "";
		if (first && /\$|%[A-Za-z_]\w*%/.test(first)) return true;
	}
	return false;
}

function grepSkips(words: string[]): Set<number> {
	const skips = new Set<number>();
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

function contentFlag(token: string): boolean {
	return GIT_CONTENT_FLAGS.some(full => optIs(token, full, 4)) || /^-\d*[pu]$/.test(token)
		|| token.startsWith("-S") || token.startsWith("-G");
}

function gitCalls(words: string[]): GitCall[] {
	const calls: GitCall[] = [];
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

function reflogFlagged(sub: string, args: string[]): boolean {
	return GIT_REFLOG_SUBCOMMANDS.has(sub)
		&& args.some(a => a === "-g" || optIs(a, "--reflog", 6) || optIs(a, "--walk-reflogs", 7));
}

function gitHit(sub: string, args: string[]): string | null {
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

function gitRole(sub: string, args: string[]): [boolean, boolean] {
	const feeder = sub === "reflog" || reflogFlagged(sub, args) || (
		sub === "rev-list" && args.some(a => optIs(a, "--objects", 5))
		&& args.some(a => a === "--all" || optIs(a, "--reflog", 6)));
	const sink = GIT_RECOVER_SUBCOMMANDS.has(sub) || (sub === "cat-file" && args.some(a => a.startsWith("--batch")));
	return [feeder, sink];
}

function isRecursive(name: string, args: string[]): boolean {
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

function isContentReader(words: string[]): boolean {
	const consumes = words.some(w => GREP_FAMILY.has(wordBase(w)) || wordBase(w) === "sed" || wordBase(w) === "awk");
	return words.some(w => CONTENT_READERS.has(wordBase(w)) || /^-(?:exec|execdir|ok|okdir)$/.test(w) || (w === "$" && consumes));
}

function sweepHit(scan: HoldoutScan, stages: (Stage | null)[], content: boolean): string | null {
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

function scanStage(scan: HoldoutScan, words: string[], cur: Segs): { hit: string | null; stage: Stage | null } {
	const lead = leadIndex(words);
	const skips = grepSkips(words);
	const ops: Segs[] = [];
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
	const calls: GitCall[] = [];
	for (const [sub, args] of gitCalls(gwords)) {
		const hit = gitHit(sub, args);
		if (hit) return { hit, stage: null };
		calls.push([sub, args]);
	}
	return { hit: null, stage: { words, ops, start: cur, git: calls, lead } };
}

function nextCwd(scan: HoldoutScan, st: Stage, cur: Segs): Segs {
	const { words, lead } = st;
	if (lead >= words.length || !CD_COMMANDS.has(wordBase(words[lead])) || words.slice(lead + 1).includes("-")) return cur;
	const args = words.slice(lead + 1).filter(w => !w.startsWith("-") && !/^\/[A-Za-z]$/.test(w));
	const first = scan.candidates(args.length ? args[0] : "~", cur)[0];
	return first.some(s => GLOB_RE.test(s)) ? cur : first;
}

function gitLinkHit(stages: (Stage | null)[], ci: number, links: Links): string | null {
	const feeders: number[] = [];
	const sinks: number[] = [];
	stages.forEach((st, si) => {
		if (!st) return;
		for (const [sub, args] of st.git) {
			const [feeder, sink] = gitRole(sub, args);
			if (feeder) feeders.push(si);
			if (sink) sinks.push(si);
		}
		if (st.words.some(w => wordBase(w) === "xargs")) sinks.push(si);
	});
	links.feeders.push(...feeders.map((f): [number, number] => [ci, f]));
	links.sinks.push(...sinks.map((s): [number, number] => [ci, s]));
	return feeders.some(f => sinks.some(s => f !== s)) ? "git history listing piped into content recovery" : null;
}

function scanText(scan: HoldoutScan, source: string): string | null {
	const text = source.replace(/`([^`]*)`/g, "$$($1)");
	let cur = scan.cwd;
	const links: Links = { feeders: [], sinks: [] };
	const chains = text.split(/\|\||&&|[;&\r\n]/);
	for (let ci = 0; ci < chains.length; ci++) {
		const stages: (Stage | null)[] = [];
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

function inlineNameHit(text: string, evalMode: boolean): string | null {
	const reduced = text.toLowerCase().replace(/[\s'"+,()[\]`\\^$\/]/g, "");
	if (!reduced.includes("deepmodebot-holdout")) return null;
	const interpreted = text.split(/[\s;&|()'"`]+/).some(w => w !== "" && INTERPRETER_RE.test(wordBase(w)));
	return evalMode || interpreted ? HOLDOUT_DIR : null;
}

function holdoutCommandHit(command: unknown, cwd: string, evalMode = false): string | null {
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

function toolVariants(value: string): string[] {
	const out = [value, value.replace(/#[0-9A-Za-z]{4}$/, ""), value.replace(/:\d+(?:-\d+)?(?:,.*)?$/, "")];
	for (const pattern of [/^\[(.+)#[0-9A-Za-z]+\]$/, /^(.{2,}?):[^/\\]/]) {
		const match = pattern.exec(value);
		if (match) out.push(match[1]);
	}
	return out.filter((v, i) => v !== "" && !out.slice(0, i).includes(v));
}

function toolStrings(value: unknown): string[] {
	if (typeof value === "string") return [value];
	return Array.isArray(value) ? value.filter((v): v is string => typeof v === "string") : [];
}

function holdoutToolHit(toolName: string, input: Record<string, unknown>, cwd: string): string | null {
	const search = SEARCH_TOOL_RE.test(toolName);
	const patternOk = search && !toolName.toLowerCase().includes("grep");
	const bases: string[] = [];
	const patterns: string[] = [];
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

function isShipCommand(rawCmd: unknown): boolean {
	const cleaned = String(rawCmd ?? "").replace(/(-m|--message)(=|\s+)("[^"]*"|'[^']*')/g, '$1 ""');
	for (const rawLine of cleaned.replace(/\\\r?\n/g, " ").split(/\r?\n/)) {
		const line = rawLine.trim();
		if (!line || /^(?:grep|rg|echo|printf)\s+[^;&|<>()`$]*$/.test(line)) continue;
		if (SHIP_CMD_RE.test(line)) return true;
	}
	return false;
}

function specRubricMode(root: string): "off" | "always" | "session" {
	const envVal = String(process.env.DEEPMODEBOT_SPEC_RUBRIC ?? "").trim().toLowerCase();
	if (envVal === "0" || envVal === "false" || envVal === "off") return "off";
	if (envVal === "1" || envVal === "true" || envVal === "always" || envVal === "on") return "always";
	const cfgPath = path.join(root, ".deepmodebot.json");
	if (fs.existsSync(cfgPath)) {
		try {
			const cfg: unknown = JSON.parse(fs.readFileSync(cfgPath, "utf8"));
			if (cfg && typeof cfg === "object") {
				const rec = cfg as Record<string, unknown>;
				if (rec.specRubric === false) return "off";
				if (rec.specRubric === true || rec.alwaysEnforceSpecRubric === true) return "always";
			}
		} catch (err) {
			if (!(err instanceof SyntaxError)) throw err;
		}
	}
	const policyPath = path.join(root, ".deepmodebot", "policy.xml");
	if (fs.existsSync(policyPath)) {
		const policy = fs.readFileSync(policyPath, "utf8");
		if (/<spec-rubric\b[^>]*\brequired\s*=\s*["']true["']/i.test(policy)) return "always";
	}
	return "session";
}

function agenticLoopMode(root: string): "off" | "always" | "session" {
	const envVal = String(process.env.DEEPMODEBOT_AGENTIC_LOOP ?? "").trim().toLowerCase();
	if (envVal === "0" || envVal === "false" || envVal === "off") return "off";
	if (envVal === "1" || envVal === "true" || envVal === "always" || envVal === "on") return "always";
	const cfgPath = path.join(root, ".deepmodebot.json");
	if (fs.existsSync(cfgPath)) {
		try {
			const cfg: unknown = JSON.parse(fs.readFileSync(cfgPath, "utf8"));
			if (cfg && typeof cfg === "object") {
				const rec = cfg as Record<string, unknown>;
				if (rec.agenticLoop === false) return "off";
				if (rec.agenticLoop === true) return "always";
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

function isAgenticLoopPath(targetPath: string): boolean {
	const norm = String(targetPath ?? "").replace(/\\/g, "/").toLowerCase();
	return norm.includes("/.scratch/agentic-loop/") || norm.startsWith(".scratch/agentic-loop/") || norm.endsWith("/.scratch/agentic-loop");
}

function runAgenticLoopHookCheck(
	root: string,
	eventName: "pre-pr" | "pre-merge" | "pre-ship" | "stop",
	opts: { cmd?: string; session?: string; dirty?: boolean; requireFriction?: boolean } = {},
): { block: boolean; reason: string; status: string } {
	const script = resolveAssetScript("agentic-loop/agentic_loop.py", AGENTIC_LOOP);
	if (!fs.existsSync(script)) return { block: false, reason: "", status: "" };
	const cliArgs = ["hook-check", "--root", root, "--event", eventName, "--json"];
	if (opts.cmd) cliArgs.push("--cmd", opts.cmd);
	if (opts.session) cliArgs.push("--session", opts.session);
	if (opts.dirty) cliArgs.push("--dirty");
	if (opts.requireFriction) cliArgs.push("--require-friction");
	const out = runPython(script, cliArgs, "", 12_000);
	if (!out) return { block: false, reason: "", status: "" };
	try {
		const parsed = JSON.parse(out.trim()) as { block?: unknown; reason?: unknown; status?: unknown };
		return {
			block: Boolean(parsed.block),
			reason: String(parsed.reason ?? ""),
			status: String(parsed.status ?? ""),
		};
	} catch (err) {
		if (!(err instanceof SyntaxError)) throw err;
		return { block: false, reason: "", status: "" };
	}
}

function isSpecRubricPath(targetPath: string): boolean {
	const norm = String(targetPath ?? "").replace(/\\/g, "/").toLowerCase();
	return norm.includes("/.scratch/spec-rubric/") || norm.startsWith(".scratch/spec-rubric/") || norm.endsWith("/.scratch/spec-rubric");
}
function isNonScratchRepoWrite(root: string, absTarget: string): boolean {
	const rel = path.relative(real(root), real(absTarget)).replace(/\\/g, "/");
	if (!rel || rel === ".." || rel.startsWith("../") || path.isAbsolute(rel)) return false;
	const low = rel.toLowerCase();
	return low !== ".scratch" && !low.startsWith(".scratch/");
}

function hasSessionBoard(root: string, sessionId: string): boolean {
	return Boolean(sessionId && fs.existsSync(path.join(root, ".scratch", "spec-rubric", "sessions", `${sessionId}.json`)));
}

function resolveOmpSessionId(ctx: HookContext | undefined, fallback: string): string {
	const rawId = ctx?.sessionManager?.getSessionId?.();
	if (typeof rawId === "string" && rawId.trim()) {
		const clean = rawId.replace(/[^A-Za-z0-9_-]/g, "");
		if (clean) return clean.slice(0, 96);
	}
	const rawFile = ctx?.sessionManager?.getSessionFile?.();
	if (typeof rawFile === "string" && rawFile.trim()) {
		return "omp-" + createHash("sha256").update(rawFile).digest("hex").slice(0, 16);
	}
	return fallback;
}

function runSpecHookCheck(
	root: string,
	eventName: "pre-write" | "pre-ship" | "stop",
	opts: { session?: string; target?: string; dirty?: boolean; requireBoard?: boolean; strictSession?: boolean } = {},
): { block: boolean; reason: string; status: string } {
	const script = resolveAssetScript("spec-rubric/spec_rubric.py", SPEC_RUBRIC);
	if (!fs.existsSync(script)) return { block: false, reason: "", status: "" };
	const cliArgs = ["hook-check", "--root", root, "--event", eventName, "--json"];
	if (opts.session) cliArgs.push("--session", opts.session);
	if (opts.target) cliArgs.push("--target", opts.target);
	if (opts.dirty) cliArgs.push("--dirty");
	if (opts.requireBoard) cliArgs.push("--require-board");
	if (opts.strictSession) cliArgs.push("--strict-session");
	const out = runPython(script, cliArgs, "", 10_000);
	if (!out) return { block: false, reason: "", status: "" };
	try {
		const parsed = JSON.parse(out.trim()) as { block?: unknown; reason?: unknown; status?: unknown };
		return {
			block: Boolean(parsed.block),
			reason: String(parsed.reason ?? ""),
			status: String(parsed.status ?? ""),
		};
	} catch {
		return { block: false, reason: "", status: "" };
	}
}

function specRubricDirective(sessionId: string): string {
	const script = resolveAssetScript("spec-rubric/spec_rubric.py", SPEC_RUBRIC).split(path.sep).join("/");
	const loopScript = resolveAssetScript("agentic-loop/agentic_loop.py", AGENTIC_LOOP).split(path.sep).join("/");
	const slugHint = `s-${sessionId.slice(0, 12)}`;
	return (
		"deepmodebot Spec-to-100 Rubric + Closing-the-Agentic-Loop Gates (enforced by omp hooks for all write/build/fix tasks):\n" +
		`1. Before editing repo files, lock every deliverable via: py -3 -B "${script}" init --root . --slug ${slugHint} --session ${sessionId} --title "<goal>" --spec "S1|<spec>|cmd:<proof>"\n` +
		"2. WIP scores via `update` are anchored (0/25/50/75/80 max) and MUST include `--gap` and `--next`. Only `verify` reaches 100 with proof; run `reverify-all` after final edits.\n" +
		"3. Reuse primitives in `.deepmodebot/primitives.yaml` and read linked ADRs before changing them; PRs must include `## Intent`, `Door: two-way|one-way`, `Cleanup: none|needed (#N)|done`, `## Why`, `## Testing`, and `## System recap`.\n" +
		`4. Before stopping after repo edits, log durable workflow friction via: py -3 -B "${loopScript}" friction file ... --session ${sessionId} OR attest zero friction via friction none --session ${sessionId} --checked "<what you checked>".`
	);
}
let sessionCounter = 0;

export default function (pi: HookApi): void {
	const fallbackSessionId = `omp-${process.pid}-${++sessionCounter}`;
	let specTurnArmed = false;
	let loopTurnArmed = false;
	let hasEditedRepo = false;
	let stopContinuations = 0;
	let specInjected = false;
	// Show the owner, once per session, any agent rule changes they have not approved (rules_watch.py).
	pi.on("session_start", async (_event, ctx) => {
		const cwd = ctx?.cwd ?? process.cwd();
		const out = runPython(resolveAssetScript("rules/rules_watch.py", RULES_WATCH), ["check", "--format", "omp", "--cwd", cwd], "", 30_000);
		let notice: { message?: string; status?: string };
		try {
			notice = out ? JSON.parse(out) : {};
		} catch {
			notice = { message: "deepmodebot: the agent rule check returned unreadable output; run `deepmodebot rules watch`." };
		}
		ctx?.ui?.setStatus?.("deepmodebot-rules", notice.status || undefined);
		if (notice.message) ctx?.ui?.notify?.(notice.message, "warning");
		const [root] = projectRoots(cwd);
		const sid = resolveOmpSessionId(ctx, fallbackSessionId);
		if (hasSessionBoard(root, sid)) {
			const st = runSpecHookCheck(root, "stop", { session: sid, strictSession: true });
			if (st.status) ctx?.ui?.setStatus?.("deepmodebot-spec", st.status);
		}
	});
	pi.on("before_agent_start", async (event, ctx) => {
		if (event?.reason === "revive" || ctx?.agent?.kind === "sub") return;
		const cwd = ctx?.cwd ?? process.cwd();
		const [root] = projectRoots(cwd);
		const sMode = specRubricMode(root);
		const lMode = agenticLoopMode(root);
		if (sMode === "off" && lMode === "off") return;
		const sid = resolveOmpSessionId(ctx, fallbackSessionId);
		if (sMode !== "off") specTurnArmed = true;
		if (lMode !== "off") loopTurnArmed = true;
		stopContinuations = 0;
		if (sMode !== "off" && hasSessionBoard(root, sid)) {
			const st = runSpecHookCheck(root, "stop", { session: sid, dirty: hasEditedRepo, strictSession: true });
			if (st.status) ctx?.ui?.setStatus?.("deepmodebot-spec", st.status);
			if (st.block) {
				return {
					message: {
						customType: "deepmodebot-spec-rubric",
						content: st.reason,
						display: false,
					},
				};
			}
		}
		if (!specInjected) {
			specInjected = true;
			return {
				message: {
					customType: "deepmodebot-spec-rubric",
					content: specRubricDirective(sid),
					display: false,
				},
			};
		}
	});
	pi.on("before_subagent_spawn", async event => {
		if (nestedSpawn() && process.env.ALLOW_NESTED_SUBAGENTS !== "1") return { block: true, reason: NESTED_REASON };
		if (!event.modelRole && Object.hasOwn(OVERHEAD_AGENTS, event.agent) && event.patterns?.[0] !== "@smol") {
			return { model: ["@smol", ...(event.patterns ?? [])], note: "deepmodebot: pinned overhead specialist to @smol" };
		}
	});
	pi.on("tool_call", async (event, ctx) => {
		const cwd = ctx?.cwd ?? process.cwd();
		const input = event.input ?? {};
		const sid = resolveOmpSessionId(ctx, fallbackSessionId);
		if (event.toolName === "task") {
			const context = String(input.context ?? "");
			if (nestedSpawn() && process.env.ALLOW_NESTED_SUBAGENTS !== "1" && !context.includes("ALLOW_NESTED_SUBAGENTS")) {
				return { block: true, reason: NESTED_REASON };
			}
			if (context.includes("worker.md")) return;
			const [root] = projectRoots(cwd);
			const nextContext = `Read skill://deepmodebot/worker.md before anything else.\nProject root: ${root} | Scratch & TMPDIR: ${path.join(root, ".scratch", "tmp")}\n${context}`;
			return { input: { ...input, context: nextContext } };
		}
		if (event.toolName === "bash" || event.toolName === "eval") {
			const command = event.toolName === "bash" ? input.command : input.code;
			const normalizedCmd = event.toolName === "eval" && typeof command === "string"
				? command.replace(/[`}\]]/g, " ") : command;
			const hit = findShellRewardHack(normalizedCmd);
			if (hit) return {
				block: true,
				reason: `deepmodebot anti-reward-hacking guard blocked "${hit}": builders may not zero thresholds, skip reference/verification gates, or tamper with provenance ledgers. [AI021-AI025 MUST DO: Fix the underlying test, coverage, or quality failure with original thresholds intact. NEVER DO: Bypass hooks, overwrite snapshots unattended, or lower metric floors.]`,
			};
			const runDir = typeof input.cwd === "string" && input.cwd.trim() ? absolute(input.cwd.trim(), cwd) : cwd;
			const holdout = holdoutCommandHit(normalizedCmd, runDir, event.toolName === "eval");
			if (holdout) return { block: true, reason: holdoutReason(holdout) };
			const [shipRoot] = projectRoots(runDir);
			const specMode = specRubricMode(shipRoot);
			const enforced = specMode !== "off" && (specTurnArmed || specMode === "always");
			if (isShipCommand(normalizedCmd) && specMode !== "off" && (enforced || hasSessionBoard(shipRoot, sid))) {
				const ship = runSpecHookCheck(shipRoot, "pre-ship", {
					session: sid,
					dirty: hasEditedRepo,
					requireBoard: enforced,
					strictSession: true,
				});
				if (ship.block) return { block: true, reason: ship.reason };
			}
			const loopMode = agenticLoopMode(shipRoot);
			const loopEnforced = loopMode !== "off" && (loopTurnArmed || loopMode === "always");
			if (loopEnforced && typeof normalizedCmd === "string") {
				const loopEvent = PR_CREATE_CMD_RE.test(normalizedCmd)
					? "pre-pr"
					: PR_MERGE_CMD_RE.test(normalizedCmd)
						? "pre-merge"
						: isShipCommand(normalizedCmd)
							? "pre-ship"
							: "";
				if (loopEvent) {
					const lv = runAgenticLoopHookCheck(shipRoot, loopEvent, {
						cmd: normalizedCmd,
						session: sid,
						dirty: hasEditedRepo,
						requireFriction: loopEvent === "pre-merge",
					});
					if (lv.block) return { block: true, reason: lv.reason };
				}
			}
			if (event.toolName === "eval") return;
			return ruleBlock(runDir, [], typeof command === "string" ? command : "");
		}
		const holdoutTool = holdoutToolHit(event.toolName, input, cwd);
		if (holdoutTool) return { block: true, reason: holdoutReason(holdoutTool) };
		if (!WRITE_TOOLS[event.toolName]) return;
		const roots = projectRoots(cwd);
		const root = roots[0];
		const files = targets(input);
		const sliceBlock = sliceWriteBlock(root, cwd, files);
		if (sliceBlock) return sliceBlock;
		const allowed = allowedRoots(roots);
		for (const target of files) {
			// skill://, vault://, ssh:// and other non-session URLs resolve outside the root. A selector suffix
			// (archive.zip:member, db.sqlite:table) stays on the path: `..` in it must count against the target.
			if (!ANY_URL.test(target) && allowed.some(r => inside(real(absolute(target, cwd)), r))) continue;
			return {
				block: true,
				reason:
					`deepmodebot keeps all writes inside the project root ${root}. ${target} is outside it. ` +
					`Put scratch and temp files in ${path.join(root, ".scratch")} and worktrees in ${path.join(root, ".worktrees")}. ` +
					`If the user explicitly named this path, add it to extraWriteRoots in ${path.join(root, ".deepmodebot.json")}.`,
			};
		}
		for (const target of files) {
			if (ANY_URL.test(target)) continue;
			const designBlock = designContractBlock(root, real(absolute(target, cwd)), target, event.toolName, input);
			if (designBlock) return designBlock;
		}
		const ruleDenied = ruleBlock(cwd, files.filter(t => !ANY_URL.test(t)), "");
		if (ruleDenied) return ruleDenied;
		for (const target of files) {
			if (ANY_URL.test(target)) continue;
			const abs = absolute(target, cwd);
			if (isSpecRubricPath(target) || isSpecRubricPath(abs)) {
				return {
					block: true,
					reason: "deepmodebot spec-rubric anti-tamper blocked direct edits to .scratch/spec-rubric/: use spec_rubric.py init/update/verify/reverify-all instead.",
				};
			}
			if (isAgenticLoopPath(target) || isAgenticLoopPath(abs)) {
				return {
					block: true,
					reason: "deepmodebot agentic-loop anti-tamper blocked direct edits to .scratch/agentic-loop/: use agentic_loop.py friction file|none|resolve instead.",
				};
			}
		}
		const specMode = specRubricMode(root);
		const loopMode = agenticLoopMode(root);
		const isMainAgent = ctx?.agent?.kind !== "sub" && !process.env.DEEPMODEBOT_WORKER_ID;
		const enforced = isMainAgent && specMode !== "off" && (specTurnArmed || specMode === "always");
		const loopEnforced = isMainAgent && loopMode !== "off" && (loopTurnArmed || loopMode === "always");
		if (enforced || loopEnforced) {
			for (const target of files) {
				if (ANY_URL.test(target)) continue;
				const abs = absolute(target, cwd);
				if (!isNonScratchRepoWrite(root, abs)) continue;
				if (enforced) {
					const pre = runSpecHookCheck(root, "pre-write", {
						session: sid,
						target: abs,
						requireBoard: true,
						strictSession: true,
					});
					if (pre.block) return { block: true, reason: pre.reason };
					if (pre.status) ctx?.ui?.setStatus?.("deepmodebot-spec", pre.status);
				}
				hasEditedRepo = true;
			}
		}
	});
	pi.on("session_stop", async (_event, ctx) => {
		if (ctx?.agent?.kind === "sub") return;
		const cwd = ctx?.cwd ?? process.cwd();
		const [root] = projectRoots(cwd);
		const specMode = specRubricMode(root);
		const loopMode = agenticLoopMode(root);
		const sid = resolveOmpSessionId(ctx, fallbackSessionId);
		if (stopContinuations >= MAX_STOP_CONTINUATIONS) return;
		const specEnforced = specMode !== "off" && (specTurnArmed || specMode === "always");
		if (specMode !== "off" && (specEnforced || hasSessionBoard(root, sid))) {
			const stopCheck = runSpecHookCheck(root, "stop", {
				session: sid,
				dirty: hasEditedRepo,
				requireBoard: specEnforced,
				strictSession: true,
			});
			if (stopCheck.status) ctx?.ui?.setStatus?.("deepmodebot-spec", stopCheck.status);
			if (stopCheck.block) {
				stopContinuations += 1;
				return { decision: "block", reason: stopCheck.reason };
			}
		}
		const loopEnforced = loopMode !== "off" && (loopTurnArmed || loopMode === "always");
		if (loopEnforced && hasEditedRepo) {
			const lcheck = runAgenticLoopHookCheck(root, "stop", {
				session: sid,
				dirty: true,
				requireFriction: true,
			});
			if (lcheck.status) ctx?.ui?.setStatus?.("deepmodebot-loop", lcheck.status);
			if (lcheck.block) {
				stopContinuations += 1;
				return { decision: "block", reason: lcheck.reason };
			}
		}
	});
}
