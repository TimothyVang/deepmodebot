// Thin omp extension adapter: delegates 100% of hook logic directly to native Rust `dmb hook omp` (zero Python).
import { execFileSync } from "node:child_process";
import * as fs from "node:fs";
import * as os from "node:os";
import * as path from "node:path";

function resolveDmbBin(): string {
	const ext = process.platform === "win32" ? ".exe" : "";
	const homeBin = path.join(os.homedir(), ".deepmodebot", "bin", `dmb${ext}`);
	return fs.existsSync(homeBin) ? homeBin : `dmb${ext}`;
}

function callRustHook(kind: string, event: unknown, ctx: Record<string, unknown>): Record<string, unknown> | undefined {
	const sessionMgr = ctx?.sessionManager as { getSessionId?(): string; getSessionFile?(): string } | undefined;
	const payload = {
		event: event ?? {},
		ctx: {
			cwd: ctx?.cwd ?? process.cwd(),
			agent: ctx?.agent,
			sessionId: sessionMgr?.getSessionId?.() ?? "",
			sessionFile: sessionMgr?.getSessionFile?.() ?? "",
		},
	};
	try {
		const out = execFileSync(resolveDmbBin(), ["hook", "omp", kind], {
			input: JSON.stringify(payload),
			encoding: "utf8",
			timeout: 10_000,
			stdio: ["pipe", "pipe", "ignore"],
			windowsHide: true,
		}).trim();
		if (!out) return undefined;
		const parsed = JSON.parse(out) as Record<string, unknown>;
		return parsed && Object.keys(parsed).length > 0 ? parsed : undefined;
	} catch {
		return undefined;
	}
}

export default function (api: { on(event: string, handler: (ev: unknown, ctx: Record<string, unknown>) => Promise<unknown>): void }): void {
	api.on("session_start", async (ev, ctx) => {
		const res = callRustHook("session-start", ev, ctx);
		const ui = ctx?.ui as { notify?(m: string, t?: string): void; setStatus?(k: string, t: string | undefined): void } | undefined;
		if (res && typeof res.notify === "string") ui?.notify?.(res.notify, "warning");
		if (res && typeof res.statusText === "string") ui?.setStatus?.("deepmodebot-rules", res.statusText);
	});
	api.on("before_agent_start", async (ev, ctx) => callRustHook("before-agent-start", ev, ctx));
	api.on("tool_call", async (ev, ctx) => callRustHook("tool-call", ev, ctx));
	api.on("session_stop", async (ev, ctx) => callRustHook("session-stop", ev, ctx));
}
