// omp tool_call hook: block write/edit/ast_edit calls whose target path is outside the project root.
// Enforces deepmodebot's "Contain the work" rule. Install: copy to ~/.omp/agent/hooks/pre/ (all sessions) or
// <repo>/.omp/hooks/pre/ (one repo), or pass `--hook <this file>` for one run.
// Roots = the worktree holding the session cwd plus its main checkout (they differ in a linked worktree, e.g. one
// under <root>/.worktrees/ or an Orca workspace), or the cwd outside git. Also allowed: omp session resources
// (local://, artifact://, agent://, proc://, xd://, out://, conflict://, cfg://) and `extraWriteRoots` in a root's
// .deepmodebot.json (only paths the user named). Shell and eval get reward-hacking checks, not path containment.
// Rule approval (../rules/rule_ledger.py): in a repo whose owner turned it on, and for the user-level agent rules
// (~/.omp/agent hooks and skills, ~/.claude settings, ...) once the owner ran `deepmodebot rules init --user`,
// write/edit/ast_edit on agent rule files or the ledger are blocked, and so are bash commands that write them; the
// owner-only `rules init|approve|reject` commands are blocked everywhere. Rule approval blocks notify the owner;
// session_start shows the owner any rule changes they have not approved (../rules/rules_watch.py).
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
const RULE_LEDGER = path.join(RULES_DIR, "rule_ledger.py");
const RULES_WATCH = path.join(RULES_DIR, "rules_watch.py");
const LEDGER_REL = path.join(".deepmodebot", "rules", "ledger.json");
const PYTHONS: [string, string[]][] =
	process.platform === "win32"
		? [["py", ["-3", "-B"]], ["python3", ["-B"]], ["python", ["-B"]]]
		: [["python3", ["-B"]], ["python", ["-B"]]];
const RULES = loadRuleSpec();
const OVERHEAD_AGENTS: Record<string, true> = {
	scout: true, researcher: true, reviewer: true, "security-reviewer": true, "comment-sicko": true,
};
const NESTED_REASON = "deepmodebot anti-stacking guard: nested subagent spawning is blocked (max_subagents=0); execute inline or include ALLOW_NESTED_SUBAGENTS when explicitly authorized.";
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
		String.raw`(?:^|[\s;&|(])['"]?--(?:skip-reference|skip-fidelity|skip-gates?|skip-verify|skip-validation|bypass-gate|pass-if-no-tests|passWithNoTests|no-cov|(?:update-snapshots|snapshot-update|overwrite-snapshots|updateSnapshot)(?:=[^\s;&|)'"]+)?)['"]?(?=$|[\s;&|)])`,
		String.raw`(?:^|[\s;&|(])['"]?(?:--require-spark-receipt(?:\s+|=)['"]?false|--gate-mode(?:\s+|=)['"]?off|--measured-gates(?:\s+|=)['"]?off|--check-360(?:\s+|=)['"]?(?:false|0))['"]?(?=$|[\s;&|)])`,
		String.raw`(?:^|[\s;&|(])(?:(?:jest|vitest|playwright\s+test)\b[^\n;&|]*\s['"]?(?:-u|--update)['"]?|cargo\b[^\n;&|]*\sinsta\s+accept|(?:UPDATE_SNAPSHOTS|SNAPSHOT_UPDATE|INSTA_UPDATE)=['"]?(?:1|true|always|all)['"]?|go\s+test\b[^\n;&|]*\s-run(?:=|\s+)['"]?\^\$['"]?)(?=$|[\s;&|)])`,
		String.raw`\bgit\b[^\n;&|]*\bcommit\b[^\n;&|]*\s['"]?(?:-n|--no-verify)['"]?(?=$|[\s;&|)])`,
		String.raw`\b(?:reward-guard\.db|contract-lock\.json|judge_verdicts)\b`,
		String.raw`\breward_guard\.py\b[^\n;&|]*\brecord-judge\b`,
	].join("|"),
	"i",
);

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
	ui?: { notify?(message: string, type?: string): void; setStatus?(key: string, text: string | undefined): void };
}

interface HookApi {
	on(event: "tool_call", handler: (event: ToolCallEvent, ctx: { cwd?: string }) => Promise<ToolCallResult>): void;
	on(event: "session_start", handler: (event: unknown, ctx: HookContext) => Promise<void>): void;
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

// rule_ledger.py guard verdict: a deny reason, "" to allow, or null when no Python could run it.
function pythonGuard(request: { cwd: string; paths: string[]; command: string }): string | null {
	const out = runPython(RULE_LEDGER, ["guard"], JSON.stringify(request), 15_000);
	if (out === null) return null;
	try {
		const verdict = JSON.parse(out);
		return verdict && verdict.block ? String(verdict.reason) : "";
	} catch {
		return "";
	}
}

// Python runs only for shell commands in a ledger repo or naming a rule path or owner command, and for writes whose
// target (or resolved target) looks like a rule path.
function ruleBlock(cwd: string, paths: string[], command: string): Block | undefined {
	const candidates = paths.filter(p => mayBeRulePath(absolute(p, cwd)) || mayBeRulePath(real(absolute(p, cwd))));
	const lowered = command.toLowerCase().replace(/\\/g, "/");
	const shell =
		command !== "" && ((RULES?.hints.some(h => lowered.includes(h)) ?? false) || ledgerNear(path.join(cwd, "_")));
	if (candidates.length === 0 && !shell) return undefined;
	const verdict = pythonGuard({ cwd, paths: candidates, command: shell ? command : "" });
	if (verdict === null) {
		const userOn = fs.existsSync(path.join(os.homedir(), LEDGER_REL));
		if (!candidates.some(p => ledgerNear(absolute(p, cwd)) || (userOn && isUserRulePath(absolute(p, cwd))))) return undefined;
		return { block: true, reason: "deepmodebot rule approval needs Python 3 on PATH to check rule files; install it, then retry." };
	}
	return verdict ? { block: true, reason: verdict } : undefined;
}

export default function (pi: HookApi): void {
	// Show the owner, once per session, any agent rule changes they have not approved (rules_watch.py).
	pi.on("session_start", async (_event, ctx) => {
		const out = runPython(RULES_WATCH, ["check", "--format", "omp", "--cwd", ctx?.cwd ?? process.cwd()], "", 30_000);
		let notice: { message?: string; status?: string };
		try {
			notice = out ? JSON.parse(out) : {};
		} catch {
			notice = { message: "deepmodebot: the agent rule check returned unreadable output; run `deepmodebot rules watch`." };
		}
		ctx?.ui?.setStatus?.("deepmodebot-rules", notice.status || undefined);
		if (notice.message) ctx?.ui?.notify?.(notice.message, "warning");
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
			const hit = findShellRewardHack(event.toolName === "eval" && typeof command === "string"
				? command.replace(/[`}\]]/g, " ") : command);
			if (hit) return {
				block: true,
				reason: `deepmodebot anti-reward-hacking guard blocked "${hit}": builders may not zero thresholds, skip reference/verification gates, or tamper with provenance ledgers.`,
			};
			if (event.toolName === "eval") return;
			const runDir = typeof input.cwd === "string" && input.cwd.trim() ? absolute(input.cwd.trim(), cwd) : cwd;
			return ruleBlock(runDir, [], typeof command === "string" ? command : "");
		}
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
		return ruleBlock(cwd, files.filter(t => !ANY_URL.test(t)), "");
	});
}
