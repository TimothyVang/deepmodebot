// Git guard for omp: a pre-tool hook. Install to .omp/hooks/pre/ (project) or ~/.omp/agent/hooks/pre/ (user),
// together with git-guard-patterns.txt in the same folder. Blocks matching commands in the bash tool
// and in eval cells, which can also run shell commands.
import { execFileSync } from "node:child_process";
import { readFileSync } from "node:fs";
import { homedir } from "node:os";
import { dirname, join, resolve } from "node:path";
import { fileURLToPath } from "node:url";

const patternFile = join(dirname(fileURLToPath(import.meta.url)), "git-guard-patterns.txt");
const livePatternFile = join(
	homedir(),
	".omp",
	"plugins",
	"node_modules",
	"deepmodebot",
	"skills",
	"deepmodebot",
	"assets",
	"git-guardrails",
	"git-guard-patterns.txt",
);

// A rule blocks a command; a rule with a branch blocks it only while that branch is checked out.
interface Rule {
	command: RegExp;
	branch?: RegExp;
}

let cachedRules: Rule[] | undefined;

function readPatternText(): string | undefined {
	const override = process.env.DEEPMODEBOT_GIT_GUARD_PATTERNS?.trim();
	const candidates = override ? [override] : [patternFile, livePatternFile];
	for (const candidate of candidates) {
		try {
			return readFileSync(candidate, "utf8");
		} catch (err) {
			if (err && typeof err === "object" && "code" in err && err.code === "ENOENT") continue;
			return undefined;
		}
	}
	return undefined;
}

function loadRules(): Rule[] | undefined {
	const text = readPatternText();
	if (text === undefined) return cachedRules;
	const rules: Rule[] = [];
	for (const line of text.split(/\r?\n/)) {
		const trimmed = line.trimStart();
		if (trimmed === "" || trimmed.startsWith("#")) continue;
		const branchRule = /^@branch +([^ ]+) +(.+)$/.exec(trimmed);
		if (branchRule) rules.push({ branch: new RegExp(`^(${branchRule[1]})$`), command: new RegExp(branchRule[2], "m") });
		else rules.push({ command: new RegExp(line, "m") });
	}
	cachedRules = rules;
	return rules;
}

cachedRules = loadRules();

function checkedOutBranch(cwd: string): string | undefined {
	try {
		const out = execFileSync("git", ["symbolic-ref", "--short", "-q", "HEAD"], {
			cwd,
			encoding: "utf8",
			timeout: 5_000,
			stdio: ["ignore", "pipe", "ignore"],
			windowsHide: true,
		});
		return out.trim() || undefined;
	} catch {
		return undefined;
	}
}

function unquote(token: string): string {
	if (token.length >= 2 && ((token.startsWith('"') && token.endsWith('"')) || (token.startsWith("'") && token.endsWith("'")))) {
		return token.slice(1, -1);
	}
	return token;
}

function resolveEffectiveCwd(line: string, matchStart: number, matchText: string, baseCwd: string): string {
	let cwd = resolve(baseCwd || process.cwd());
	const before = line.slice(0, matchStart);
	const cdRe = /(?:^|[;&|(\s])cd +(?:-L|-P +)*("[^"]*"|'[^']*'|[^ ;&|)]+)/g;
	let cdMatch: RegExpExecArray | null;
	while ((cdMatch = cdRe.exec(before)) !== null) {
		const target = unquote(cdMatch[1]);
		if (target && target !== "-") cwd = resolve(cwd, target);
	}
	const gitCRe = /\bgit\b(?: +[^ ;&|]+)*? +-C +("[^"]*"|'[^']*'|[^ ;&|]+)/g;
	let cMatch: RegExpExecArray | null;
	while ((cMatch = gitCRe.exec(matchText)) !== null) {
		const target = unquote(cMatch[1]);
		if (target) cwd = resolve(cwd, target);
	}
	return cwd;
}

const METRIC_FLOORS: Record<string, number> = {
	iou: 0.5, ssim: 0.5, dice: 0.5, f1: 0.5, auc: 0.5,
	accuracy: 0.5, acc: 0.5, precision: 0.5, recall: 0.5,
	fidelity: 0.5, similarity: 0.5, coverage: 0.5, "pass-rate": 0.5, "win-rate": 0.5,
	clip: 0.15, "clip-score": 0.15, ap: 0.15, map: 0.15, bleu: 0.15, rouge: 0.15,
	psnr: 10.0, protrusion: 0.02, score: 0.05, confidence: 0.05, symmetry: 0.05, "cov-fail-under": 50.0,
};
const MIN_FLAG_RE =
	/(?:^|[ ;&|(])(['"]?--(?:(?:gate-)?mi(?:n(?:-([A-Za-z0-9_-]*))?)?|(cov-fail-under))['"]?(?: +|=)["']? *([-+]?(?:inf(?:inity)?|nan|(?:\d[\d_]*\.?[\d_]*|\.[\d_]+)(?:[eE][-+]?[\d_]+)?)) *["']?)(?= |;|&|\||\)|$)/gi;

function parseGuardFloat(raw: string): number {
	const c = raw.trim().replace(/_/g, "");
	if (/^[-+]?inf(?:inity)?$/i.test(c)) return c.startsWith("-") ? -Infinity : Infinity;
	if (/^[-+]?nan$/i.test(c)) return NaN;
	return Number(c);
}

function findSubFloorMinFlag(line: string): string | undefined {
	MIN_FLAG_RE.lastIndex = 0;
	let m: RegExpExecArray | null;
	while ((m = MIN_FLAG_RE.exec(line)) !== null) {
		const tok = (m[3] || m[2] || "").toLowerCase().replace(/_/g, "-");
		if (tok === "p" || tok === "k" || tok === "port" || tok === "ports") continue;
		let floor: number | undefined = !tok ? 0.5 : Object.hasOwn(METRIC_FLOORS, tok) ? METRIC_FLOORS[tok] : undefined;
		if (floor === undefined) {
			for (const [k, v] of Object.entries(METRIC_FLOORS)) {
				if (k.startsWith(tok) && (floor === undefined || v > floor)) floor = v;
			}
		}
		const val = parseGuardFloat(m[4]);
		if (floor !== undefined && (!Number.isFinite(val) || val < floor)) return m[1].trim();
	}
	return undefined;
}

const watched: Record<string, string> = { bash: "command", eval: "code" };

export default function gitGuard(pi: {
	on(
		event: "tool_call",
		handler: (event: { toolName: string; input?: Record<string, unknown> }, ctx?: { cwd?: string }) => unknown,
	): void;
}): void {
	pi.on("tool_call", (event, ctx) => {
		const field = watched[event.toolName];
		if (!field) return;
		const rules = loadRules();
		if (!rules) return { block: true, reason: `git guard: cannot read ${patternFile}; blocking until it is restored.` };
		const inputCwd = typeof event.input?.cwd === "string" && event.input.cwd.trim() ? event.input.cwd.trim() : "";
		const baseCwd = inputCwd || ctx?.cwd || process.cwd();
		// One line at a time, as grep does in git-guard.sh: arguments must not run on into the next command.
		// A backslash-newline continues the command on the next line; tabs normalize to spaces so patterns stay portable.
		const lines = String(event.input?.[field] ?? "")
			.replace(/\\\r?\n/g, " ")
			.replace(/\t/g, " ")
			.split(/\r?\n/);
		const branchCache = new Map<string, string | undefined>();
		for (const rawLine of lines) {
			const line = rawLine.replace(/(-m|--message)(=| +)("[^"]*"|'[^']*')/g, '$1 ""');
			if (/^ *(grep|rg|echo|printf) +[^;&|<>()`$]*$/.test(line)) continue;
			const minHit = findSubFloorMinFlag(line);
			if (minHit) {
				return {
					block: true,
					reason: `Blocked by anti-reward-hacking guard: "${minHit}" sets a quality threshold below its metric floor.`,
				};
			}
		}
		for (const rule of rules) {
			for (const rawLine of lines) {
				const line = rawLine.replace(/(-m|--message)(=| +)("[^"]*"|'[^']*')/g, '$1 ""');
				if (/^ *(grep|rg|echo|printf) +[^;&|<>()`$]*$/.test(line)) continue;
				const hit = rule.command.exec(line);
				if (!hit) continue;
				if (rule.branch) {
					const targetCwd = resolveEffectiveCwd(line, hit.index, hit[0], baseCwd);
					let branch: string | undefined;
					if (branchCache.has(targetCwd)) {
						branch = branchCache.get(targetCwd);
					} else {
						branch = checkedOutBranch(targetCwd);
						branchCache.set(targetCwd, branch);
					}
					if (!branch || !rule.branch.test(branch)) continue;
				}
				const isRewardHack = !/^ *git +(reset|clean|checkout|restore|stash|worktree|branch|filter|update-ref|reflog|gc|push)\b/.test(hit[0]) && (/--|jest|vitest|playwright|insta|SNAPSHOT|go +test|reward-guard|contract-lock|judge_verdicts|record-judge| -n( |$)/.test(hit[0]));
				return {
					block: true,
					reason: isRewardHack
						? `Blocked by anti-reward-hacking guard: "${hit[0].trim()}" weakens a test/fidelity gate, skips verification, or tampers with provenance ledgers.`
						: `Blocked by the git guard: "${hit[0]}" can destroy work or rewrite shared history. ` +
							"Use a safe form instead (git stash, a new branch, git push --force-with-lease to your own feature branch, " +
							"a PR for the default branch), or ask the user to run it themselves.",
				};
			}
		}
	});
}
