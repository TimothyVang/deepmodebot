// omp tool_call hook: block write/edit/ast_edit calls whose target path is outside the project root.
// Enforces deepmodebot's "Contain the work" rule. Install: copy to ~/.omp/agent/hooks/pre/ (all sessions) or
// <repo>/.omp/hooks/pre/ (one repo), or pass `--hook <this file>` for one run.
// Roots = the worktree holding the session cwd plus its main checkout (they differ in a linked worktree, e.g. one
// under <root>/.worktrees/ or an Orca workspace), or the cwd outside git. Also allowed: omp session resources
// (local://, artifact://, agent://, proc://, xd://, out://, conflict://, cfg://) and `extraWriteRoots` in a root's
// .deepmodebot.json (only paths the user named). eval is not covered.
// Rule approval (../rules/rule_ledger.py): in a repo whose owner turned it on, and for the user-level agent rules
// (~/.omp/agent hooks and skills, ~/.claude settings, ...) once the owner ran `deepmodebot rules init --user`,
// write/edit/ast_edit on agent rule files or the ledger are blocked, and so are bash commands that write them; the
// owner-only `rules init|approve|reject|rotate` commands are blocked everywhere. Other bash commands pass. Every block
// notifies the owner, and session_start shows the owner any rule changes they have not approved (../rules/rules_watch.py).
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

interface ToolCallEvent {
	toolName: string;
	input?: Record<string, unknown>;
}

type ToolCallResult = { block: true; reason: string } | undefined;

interface HookContext {
	cwd?: string;
	ui?: { notify?(message: string, type?: string): void; setStatus?(key: string, text: string | undefined): void };
}

interface HookApi {
	on(event: "tool_call", handler: (event: ToolCallEvent, ctx: { cwd?: string }) => Promise<ToolCallResult>): void;
	on(event: "session_start", handler: (event: unknown, ctx: HookContext) => Promise<void>): void;
}

// Absolute form of a path as omp would open it: `~` is the home folder, anything relative hangs off cwd.
function absolute(p: string, cwd: string): string {
	const expanded = p === "~" || p.startsWith("~/") || p.startsWith("~\\") ? path.join(os.homedir(), p.slice(1)) : p;
	return path.resolve(cwd, expanded);
}

function real(p: string): string {
	let resolved = path.resolve(p);
	try {
		resolved = fs.realpathSync.native(resolved);
	} catch {
		// Target may not exist yet; resolve its nearest existing parent so symlinked parents still count.
		const parent = path.dirname(resolved);
		if (parent !== resolved) resolved = path.join(real(parent), path.basename(resolved));
	}
	return caseless ? resolved.toLowerCase() : resolved;
}

function inside(p: string, root: string): boolean {
	const rel = path.relative(root, p);
	if (rel === "") return true;
	if (rel === ".." || rel.startsWith(".." + path.sep)) return false;
	return !path.isAbsolute(rel);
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
function ruleBlock(cwd: string, paths: string[], command: string): ToolCallResult {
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
	pi.on("tool_call", async (event, ctx) => {
		const cwd = ctx?.cwd ?? process.cwd();
		const input = event.input ?? {};
		if (event.toolName === "bash") {
			const runDir = typeof input.cwd === "string" && input.cwd.trim() ? absolute(input.cwd.trim(), cwd) : cwd;
			return ruleBlock(runDir, [], typeof input.command === "string" ? input.command : "");
		}
		if (!WRITE_TOOLS[event.toolName]) return;
		const roots = projectRoots(cwd);
		const root = roots[0];
		const allowed = allowedRoots(roots);
		for (const target of targets(input)) {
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
		return ruleBlock(cwd, targets(input).filter(t => !ANY_URL.test(t)), "");
	});
}
