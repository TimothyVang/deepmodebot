// Thin omp extension adapter: delegates 100% of hook logic directly to native Rust `dmb hook omp` (zero Python).
import { execFile } from "node:child_process";
import * as fs from "node:fs";
import * as os from "node:os";
import * as path from "node:path";

const FALLBACK_SESSION_ID = `omp-pid-${process.pid}`;
const PUSH_REVOCATIONS = Symbol.for("deepmodebot.omp.pushRevocations");
const shared = globalThis as typeof globalThis & { [PUSH_REVOCATIONS]?: Set<string> };
// Stop checks tree freshness and quality receipts; stay below omp's 30s extension handler timeout
// (and above Rust's 20s stop recovery deadline) so child processes are reaped cleanly on stall.
const HOOK_TIMEOUT_MS = 10_000;
const STOP_HOOK_TIMEOUT_MS = 25_000;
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

export default function (api: {
	on(event: string, handler: (ev: unknown, ctx: Record<string, unknown>) => Promise<unknown>): void;
}): void {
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
	api.on("tool_result", async (ev, ctx) => {
		await callRustHook("tool-result", ev, ctx);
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
			if (result?.reason === "") return;
			if (ctx.hasUI && ui?.notify) ui.notify(message, "warning");
			else console.error(message);
		});
	});
}
