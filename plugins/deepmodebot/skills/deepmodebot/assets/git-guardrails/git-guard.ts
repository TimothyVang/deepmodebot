// Thin omp extension adapter: delegates 100% of git & reward-hack checks to native Rust `dmb hook git`.
import { execFileSync } from "node:child_process";
import * as fs from "node:fs";
import * as os from "node:os";
import * as path from "node:path";

function resolveDmbBin(): string {
	const ext = process.platform === "win32" ? ".exe" : "";
	const homeBin = path.join(os.homedir(), ".deepmodebot", "bin", `dmb${ext}`);
	return fs.existsSync(homeBin) ? homeBin : `dmb${ext}`;
}

export default function (api: { on(event: string, handler: (ev: { toolName: string; input?: Record<string, unknown> }, ctx?: { cwd?: string }) => Promise<unknown>): void }): void {
	api.on("tool_call", async (ev, ctx) => {
		if (ev.toolName !== "bash" && ev.toolName !== "eval") return undefined;
		const cmd = String(ev.input?.command ?? ev.input?.code ?? "");
		if (!cmd.trim()) return undefined;
		try {
			const out = execFileSync(resolveDmbBin(), ["hook", "git", "--json", "--cwd", ctx?.cwd ?? process.cwd()], {
				input: JSON.stringify({ tool_input: { command: cmd }, cwd: ctx?.cwd ?? process.cwd() }),
				encoding: "utf8",
				timeout: 5_000,
				stdio: ["pipe", "pipe", "ignore"],
				windowsHide: true,
			}).trim();
			if (!out) return undefined;
			const parsed = JSON.parse(out) as { block?: boolean; reason?: string };
			if (parsed.block) return { block: true, reason: parsed.reason ?? "Blocked by deepmodebot git guard." };
		} catch {
			// Ignore transient spawn error; containment hook enforces independently.
		}
		return undefined;
	});
}
