// Thin omp extension adapter: delegates 100% of git & reward-hack checks to native Rust `dmb hook git`.
import { execFileSync } from "node:child_process";
import { createHash } from "node:crypto";
import * as fs from "node:fs";
import * as os from "node:os";
import * as path from "node:path";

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

export default function (api: {
	on(
		event: string,
		handler: (ev: { toolName?: string; prompt?: string; reason?: string; input?: Record<string, unknown> }, ctx?: {
			cwd?: string;
			agent?: { kind?: string };
			sessionManager?: { getSessionId?(): string; getSessionFile?(): string };
		}) => Promise<unknown>,
	): void;
}): void {
	let promptHash: string | undefined;
	api.on("before_agent_start", async (ev, ctx) => {
		if (ev.reason === "revive") return;
		promptHash = ctx?.agent?.kind !== "sub" && typeof ev.prompt === "string"
			? createHash("sha256").update(ev.prompt).digest("hex")
			: undefined;
	});
	api.on("session_shutdown", async () => { promptHash = undefined; });
	api.on("tool_call", async (ev, ctx) => {
		if (ev.toolName !== "bash" && ev.toolName !== "eval") return undefined;
		const cmd = String(ev.input?.command ?? ev.input?.code ?? "");
		if (!cmd.trim()) return undefined;
		const inputCwd =
			typeof ev.input?.cwd === "string" && ev.input.cwd.trim() ? ev.input.cwd.trim() : undefined;
		const baseCwd =
			typeof ctx?.cwd === "string" && ctx.cwd.trim() ? ctx.cwd.trim() : process.cwd();
		const effectiveCwd = inputCwd
			? path.isAbsolute(inputCwd)
				? inputCwd
				: path.resolve(baseCwd, inputCwd)
			: baseCwd;
		try {
			const out = execFileSync(resolveDmbBin(), ["hook", "git", "--json", "--cwd", effectiveCwd], {
				input: JSON.stringify({
					tool_input: { command: cmd, ...(inputCwd ? { cwd: effectiveCwd } : {}) },
					cwd: effectiveCwd,
					ompContext: {
						toolName: ev.toolName,
						agent: ctx?.agent,
						sessionId: ctx?.sessionManager?.getSessionId?.()?.trim() ||
							(ctx?.sessionManager?.getSessionFile?.()?.trim() ? "" : process.env.OMP_SESSION_ID?.trim() || `omp-pid-${process.pid}`),
						sessionFile: ctx?.sessionManager?.getSessionFile?.(),
						promptHash,
					},
				}),
				encoding: "utf8",
				timeout: 5_000,
				stdio: ["pipe", "pipe", "pipe"],
				windowsHide: true,
			}).trim();
			if (!out) {
				return {
					block: true,
					reason: "deepmodebot git-guard failed closed: empty response from `dmb hook git`.",
				};
			}
			const parsed = JSON.parse(out) as { block?: boolean; reason?: string } | null;
			if (!parsed || typeof parsed !== "object" || Array.isArray(parsed)) {
				return {
					block: true,
					reason: "deepmodebot git-guard failed closed: invalid JSON verdict from `dmb hook git`.",
				};
			}
			if (parsed.block) {
				return { block: true, reason: parsed.reason ?? "Blocked by deepmodebot git guard." };
			}
			return undefined;
		} catch (err) {
			const detail = err instanceof Error ? err.message : String(err);
			return {
				block: true,
				reason: `deepmodebot git-guard failed closed: ${detail}`,
			};
		}
	});
}
