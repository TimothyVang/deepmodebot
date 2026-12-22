// Thin omp extension adapter: delegates 100% of hook logic directly to native Rust `dmb hook omp` (zero Python).
import { execFile } from "node:child_process";
import * as fs from "node:fs";
import * as os from "node:os";
import * as path from "node:path";

const FALLBACK_SESSION_ID = `omp-pid-${process.pid}`;
const PUSH_REVOCATIONS = Symbol.for("deepmodebot.omp.pushRevocations");
const shared = globalThis as typeof globalThis & { [PUSH_REVOCATIONS]?: Set<string> };
// Stop content-hashes every untracked file for anti-tamper freshness; on a cold OS cache a single
// fingerprint of a large untracked tree was measured at 15s, so it gets more than per-tool budgets.
const HOOK_TIMEOUT_MS = 10_000;
const STOP_HOOK_TIMEOUT_MS = 60_000;
// Commit, push and merge commands re-check the spec board and the full-CI receipt, which hash the whole
// tree; under load that outran the 10s budget and failed closed on a legitimate merge.
const SHIP_HOOK_TIMEOUT_MS = 60_000;
const SHIP_COMMAND = /\b(?:git(?:\.exe)?\b[^\n]*\b(?:commit|push)\b|gh(?:\.exe)?\s+pr\s+(?:create|merge))/i;

export function hookTimeoutMs(kind: string, event: unknown): number {
	if (kind === "session-stop") return STOP_HOOK_TIMEOUT_MS;
	if (kind !== "tool-call" || !event || typeof event !== "object") return HOOK_TIMEOUT_MS;
	const ev = event as { toolName?: unknown; input?: { command?: unknown; code?: unknown } };
	if (ev.toolName !== "bash" && ev.toolName !== "eval") return HOOK_TIMEOUT_MS;
	const text = ev.input?.command ?? ev.input?.code;
	if (typeof text !== "string") return HOOK_TIMEOUT_MS;
	// Join line continuations (`\` in sh, a backtick in PowerShell) as the native classifier does.
	const joined = text.replace(/[\\`]\r?\n/g, " ");
	return SHIP_COMMAND.test(joined) ? SHIP_HOOK_TIMEOUT_MS : HOOK_TIMEOUT_MS;
}

function resolveDmbBin(): string {
	const ext = process.platform === "win32" ? ".exe" : "";
	const home = os.homedir();
	for (const candidate of [
		path.join(home, ".deepmodebot", "bin", `dmb${ext}`),
		path.join(home, ".cargo", "bin", `dmb${ext}`),
	]) {
		if (fs.existsSync(candidate)) return candidate;
	}
	return `dmb${ext}`;
}

function resolveSessionId(ctx: Record<string, unknown>): { sessionId: string; sessionFile: string } {
	const sessionMgr = ctx?.sessionManager as { getSessionId?(): string; getSessionFile?(): string } | undefined;
	const rawSid = sessionMgr?.getSessionId?.();
	const sessionFile = sessionMgr?.getSessionFile?.() ?? "";
	if (typeof rawSid === "string" && rawSid.trim()) {
		return { sessionId: rawSid.trim(), sessionFile };
	}
	if (sessionFile.trim()) {
		return { sessionId: "", sessionFile };
	}
	const envSid = typeof process.env.OMP_SESSION_ID === "string" ? process.env.OMP_SESSION_ID.trim() : "";
	return { sessionId: envSid || FALLBACK_SESSION_ID, sessionFile };
}

function parseHookVerdict(
	kind: string,
	out: string,
	failClosed: boolean,
): Record<string, unknown> | undefined {
	if (!out) {
		return failClosed
			? { block: true, reason: `deepmodebot hook failed closed: empty response from dmb hook omp ${kind}` }
			: undefined;
	}
	const parsed = JSON.parse(out) as unknown;
	if (!parsed || typeof parsed !== "object" || Array.isArray(parsed)) {
		return failClosed
			? { block: true, reason: `deepmodebot hook failed closed: invalid JSON verdict from dmb hook omp ${kind}` }
			: undefined;
	}
	const obj = parsed as Record<string, unknown>;
	return Object.keys(obj).length > 0 ? obj : undefined;
}

export function hookContext(ctx: Record<string, unknown>) {
	return {
		cwd: ctx?.cwd ?? process.cwd(),
		agent: ctx?.agent,
		...resolveSessionId(ctx),
		quota_budget: ctx?.quota_budget,
		taskSize: ctx?.taskSize,
	};
}

export function runHookProcess(bin: string, args: string[], input: string, timeout: number): Promise<string> {
	const { promise, resolve, reject } = Promise.withResolvers<string>();
	const child = execFile(bin, args, { encoding: "utf8", timeout, windowsHide: true, killSignal: "SIGKILL" }, (err, stdout) => {
		if (err) reject(err);
		else resolve(stdout);
	});
	child.stdin?.on("error", reject);
	child.stdin?.end(input);
	return promise;
}

let hookTail: Promise<unknown> = Promise.resolve();

function callRustHook(
	kind: string,
	event: unknown,
	ctx: Record<string, unknown>,
	failClosed = false,
): Promise<Record<string, unknown> | undefined> {
	const payload = { event: event ?? {}, ctx: hookContext(ctx) };
	// Session-state updates must stay ordered even when omp dispatches parallel tools.
	const verdict = hookTail.then(async () => {
		try {
			const out = await runHookProcess(resolveDmbBin(), ["hook", "omp", kind], JSON.stringify(payload), hookTimeoutMs(kind, event));
			return parseHookVerdict(kind, out.trim(), failClosed);
		} catch (err) {
			if (!failClosed) return undefined;
			const detail = err instanceof Error ? err.message : String(err);
			return { block: true, reason: `deepmodebot hook failed closed: ${detail}` };
		}
	});
	hookTail = verdict;
	return verdict;
}

type PauseNotice = (message: string) => void;

export function stopDecision(result: Record<string, unknown> | undefined, notice: PauseNotice) {
	if (!result) return;
	if (result.decision === "block" && result.pause !== true) return result;
	if (result.pause !== true && result.block !== true) return result;
	const reason = typeof result.reason === "string" ? result.reason : "Verification unavailable";
	notice(`Deepmode paused, verification incomplete. ${reason}`);
	return { continue: false };
}

type OmpExtensionApi = {
	on(event: string, handler: (ev: unknown, ctx: Record<string, unknown>) => Promise<unknown>): void;
	appendEntry?(customType: string, data: unknown): void;
	registerTool?(def: {
		name: string;
		label: string;
		description: string;
		parameters: unknown;
		execute(
			toolCallId: string,
			params: Record<string, unknown>,
			signal: AbortSignal | undefined,
			onUpdate: unknown,
			ctx: Record<string, unknown>,
		): Promise<{ content: { type: "text"; text: string }[] }>;
	}): void;
	zod?: {
		object(shape: Record<string, unknown>): unknown;
		string(): { optional(): unknown; describe?(s: string): unknown };
		number(): { optional(): unknown; describe?(s: string): unknown };
		boolean(): { optional(): unknown; describe?(s: string): unknown };
		array(item: unknown): { optional(): unknown; describe?(s: string): unknown };
	};
};

function persistentEnabledFor(cwd: string): boolean {
	try {
		const p = path.join(cwd, ".deepmodebot", "persistent.json");
		if (!fs.existsSync(p)) return false;
		const parsed = JSON.parse(fs.readFileSync(p, "utf8")) as { enabled?: unknown };
		return parsed?.enabled === true;
	} catch {
		return false;
	}
}

async function runDmbPersistent(args: string[], timeoutMs = HOOK_TIMEOUT_MS): Promise<string> {
	return runHookProcess(resolveDmbBin(), ["persistent", ...args], "", timeoutMs);
}

function appendOpt(args: string[], flag: string, value: unknown): void {
	if (typeof value === "string" && value) args.push(flag, value);
}

function appendFlag(args: string[], flag: string, value: unknown): void {
	if (value === true) args.push(flag);
}

function triggerBackgroundObserver(cwd: string, ctx: Record<string, unknown>, trigger: string): void {
	if (!persistentEnabledFor(cwd)) return;
	const { sessionFile } = resolveSessionId(ctx);
	if (!sessionFile) return;
	const bin = resolveDmbBinary();
	if (!bin) return;
	try {
		const child = spawn(
			bin,
			["persistent", "observe", "--root", cwd, "--session", sessionFile, "--if-due", "--trigger", trigger],
			{ cwd, stdio: "ignore", detached: true, windowsHide: true },
		);
		child.unref();
	} catch {
		// Observer is best-effort and must never interrupt the active OMP turn.
	}
}

function buildBrainSearchTool(z: NonNullable<OmpExtensionApi["zod"]>) {
	return {
		name: "brain_search",
		label: "Brain search",
		description:
			"Hybrid persistent memory search (FTS5 + trigram + local embeddings + [[wikilink]] graph + temporal + optional reranker) and shared project space lookup.",
		parameters: z.object({
			query: z.string(),
			limit: z.number().optional(),
			bot: z.string().optional(),
			project: z.string().optional(),
			history: z.boolean().optional(),
			embed: z.boolean().optional(),
			sources: z.array(z.string()).optional(),
			space: z.string().optional(),
			peersOnly: z.boolean().optional(),
		}),
		async execute(_id: string, params: Record<string, unknown>, _s: AbortSignal | undefined, _u: unknown, ctx: Record<string, unknown>) {
			const cwd = String(ctx?.cwd ?? process.cwd());
			const sources = Array.isArray(params.sources) ? (params.sources as string[]) : [];
			if (sources.length === 1 && sources[0] === "shared") {
				const args = ["space", "visible", "--root", cwd, "--json"];
				appendOpt(args, "--space", params.space);
				appendOpt(args, "--bot", params.bot);
				appendFlag(args, "--peers-only", params.peersOnly);
				const out = await runDmbPersistent(args);
				return { content: [{ type: "text" as const, text: out.trim() || "[]" }] };
			}
			const args = ["search", "--root", cwd, "--query", String(params.query ?? ""), "--json"];
			if (typeof params.limit === "number") args.push("--limit", String(Math.max(1, Math.trunc(params.limit))));
			appendOpt(args, "--bot", params.bot);
			appendOpt(args, "--project", params.project);
			appendFlag(args, "--history", params.history);
			appendFlag(args, "--embed", params.embed);
			const out = await runDmbPersistent(args, 20_000);
			return { content: [{ type: "text" as const, text: out.trim() || "{}" }] };
		},
	};
}

function buildBrainRecallTool(z: NonNullable<OmpExtensionApi["zod"]>) {
	return {
		name: "brain_recall",
		label: "Brain recall",
		description:
			"Resolve a trimmed context pointer (t:<id>, a:<id>, w:<ts36>) word for word from the session journal, a shared space finding (share:<id>), or a persistent Markdown note path.",
		parameters: z.object({
			ref: z.string(),
			space: z.string().optional(),
			bot: z.string().optional(),
		}),
		async execute(_id: string, params: Record<string, unknown>, _s: AbortSignal | undefined, _u: unknown, ctx: Record<string, unknown>) {
			const cwd = String(ctx?.cwd ?? process.cwd());
			const { sessionFile } = resolveSessionId(ctx);
			const args = ["recall", "--root", cwd, "--ref", String(params.ref ?? "")];
			appendOpt(args, "--session", sessionFile);
			appendOpt(args, "--space", params.space);
			appendOpt(args, "--bot", params.bot);
			const out = await runDmbPersistent(args);
			return { content: [{ type: "text" as const, text: out.trim() }] };
		},
	};
}

function buildBrainRememberTool(z: NonNullable<OmpExtensionApi["zod"]>) {
	return {
		name: "brain_remember",
		label: "Brain remember",
		description:
			"Record an active owner-explicit persistent memory note (decision, finding, ioc, ttp, lesson, preference) with optional rationale and supersedes reference.",
		parameters: z.object({
			text: z.string(),
			kind: z.string().optional(),
			why: z.string().optional(),
			scope: z.string().optional(),
			supersedes: z.string().optional(),
			bot: z.string().optional(),
		}),
		async execute(_id: string, params: Record<string, unknown>, _s: AbortSignal | undefined, _u: unknown, ctx: Record<string, unknown>) {
			const cwd = String(ctx?.cwd ?? process.cwd());
			const args = ["remember", "--root", cwd, "--text", String(params.text ?? ""), "--json"];
			appendOpt(args, "--kind", params.kind);
			appendOpt(args, "--why", params.why);
			appendOpt(args, "--scope", params.scope);
			appendOpt(args, "--supersedes", params.supersedes);
			appendOpt(args, "--bot", params.bot);
			const out = await runDmbPersistent(args);
			return { content: [{ type: "text" as const, text: out.trim() }] };
		},
	};
}

function buildBrainUpdateTool(z: NonNullable<OmpExtensionApi["zod"]>) {
	return {
		name: "brain_update",
		label: "Brain update",
		description:
			"Transition a persistent memory note lifecycle state (candidate|active|conflicted|superseded|withdrawn|unsupported).",
		parameters: z.object({
			id: z.string(),
			state: z.string(),
			confirm: z.boolean().optional(),
			bot: z.string().optional(),
		}),
		async execute(_id: string, params: Record<string, unknown>, _s: AbortSignal | undefined, _u: unknown, ctx: Record<string, unknown>) {
			const cwd = String(ctx?.cwd ?? process.cwd());
			const args = ["update", "--root", cwd, "--id", String(params.id ?? ""), "--state", String(params.state ?? ""), "--json"];
			appendFlag(args, "--confirm", params.confirm);
			appendOpt(args, "--bot", params.bot);
			const out = await runDmbPersistent(args);
			return { content: [{ type: "text" as const, text: out.trim() }] };
		},
	};
}

function registerPersistentBrainTools(api: OmpExtensionApi): void {
	if (typeof api.registerTool !== "function" || !api.zod) return;
	const z = api.zod;
	api.registerTool(buildBrainSearchTool(z));
	api.registerTool(buildBrainRecallTool(z));
	api.registerTool(buildBrainRememberTool(z));
	api.registerTool(buildBrainUpdateTool(z));
}

export default function (api: OmpExtensionApi): void {
	registerPersistentBrainTools(api);
	api.on("session_start", async (ev, ctx) => {
		const res = await callRustHook("session-start", ev, ctx);
		if (!res) return;
		const ui = ctx?.ui as
			| { notify?(m: string, t?: string): void; setStatus?(k: string, t: string | undefined): void }
			| undefined;
		if (typeof res.notify === "string" && res.notify) {
			ui?.notify?.(res.notify, "warning");
		} else if (res.notify && typeof res.notify === "object") {
			const n = res.notify as { message?: unknown; type?: unknown };
			if (typeof n.message === "string" && n.message) {
				const nType = typeof n.type === "string" && n.type ? n.type : "warning";
				ui?.notify?.(n.message, nType);
			}
		}
		const rulesStatus =
			typeof res.status === "string" && res.status
				? res.status
				: typeof res.statusText === "string" && res.statusText
					? res.statusText
					: undefined;
		if (rulesStatus) ui?.setStatus?.("deepmodebot-rules", rulesStatus);
		if (typeof res.specStatus === "string" && res.specStatus) {
			ui?.setStatus?.("deepmodebot-spec", res.specStatus);
		}
	});
	api.on("before_agent_start", async (ev, ctx) => {
		const res = await callRustHook("before-agent-start", ev, ctx);
		const ui = ctx?.ui as { setStatus?(k: string, t: string | undefined): void } | undefined;
		if (res && typeof res.specStatus === "string" && res.specStatus) {
			ui?.setStatus?.("deepmodebot-spec", res.specStatus);
		}
		return res;
	});
	api.on("before_subagent_spawn", async (ev, ctx) => callRustHook("before-subagent-spawn", ev, ctx));
	api.on("tool_call", async (ev, ctx) => callRustHook("tool-call", ev, ctx, true));
	api.on("context", async (ev, ctx) => {
		const cwd = String(ctx?.cwd ?? process.cwd());
		if (!persistentEnabledFor(cwd)) return undefined;
		const sessionMgr = ctx?.sessionManager as { getBranch?(): unknown[]; getEntries?(): unknown[] } | undefined;
		const entries = sessionMgr?.getBranch?.() ?? sessionMgr?.getEntries?.() ?? [];
		const base = ev && typeof ev === "object" ? (ev as Record<string, unknown>) : {};
		const res = await callRustHook("context", { ...base, entries, now: Date.now() }, ctx, false);
		if (!res || !Array.isArray(res.messages)) return undefined;
		if (res.newCut && typeof res.cutEntryType === "string" && typeof api.appendEntry === "function") {
			api.appendEntry(res.cutEntryType, res.newCut);
			triggerBackgroundObserver(cwd, ctx, "pre-cut");
		}
		return { messages: res.messages };
	});
	api.on("session_before_compact", async (ev, ctx) => {
		const cwd = String(ctx?.cwd ?? process.cwd());
		if (!persistentEnabledFor(cwd)) return undefined;
		const res = await callRustHook("session-before-compact", ev, ctx, false);
		if (!res || !res.compaction || typeof res.compaction !== "object") return undefined;
		return { compaction: res.compaction };
	});
	api.on("agent_end", async (_ev, ctx) => {
		triggerBackgroundObserver(String(ctx?.cwd ?? process.cwd()), ctx, "turn");
	});
	api.on("session_shutdown", async (_ev, ctx) => {
		triggerBackgroundObserver(String(ctx?.cwd ?? process.cwd()), ctx, "shutdown");
	});
	api.on("session_stop", async (ev, ctx) => {
		const ui = ctx?.ui as
			| { notify?(message: string, type: string): void; setStatus?(key: string, value?: string): void }
			| undefined;
		const result = await callRustHook("session-stop", ev, ctx, true);
		if (!result) ui?.setStatus?.("deepmodebot-pause", undefined);
		return stopDecision(result, (message) => {
			const { sessionId, sessionFile } = resolveSessionId(ctx);
			(shared[PUSH_REVOCATIONS] ??= new Set()).add(sessionId || sessionFile);
			ui?.setStatus?.("deepmodebot-pause", "Paused: verification incomplete");
			if (ctx.hasUI && ui?.notify) ui.notify(message, "warning");
			else console.error(message);
		});
	});
}
