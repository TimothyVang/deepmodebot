import test from "node:test";
import assert from "node:assert/strict";
import fs from "node:fs";
import os from "node:os";
import path from "node:path";
import { execFileSync } from "node:child_process";
import { fileURLToPath } from "node:url";

const REPO_ROOT = path.resolve(path.dirname(fileURLToPath(import.meta.url)), "..");

function resolveBuiltDmb() {
	const ext = process.platform === "win32" ? ".exe" : "";
	for (const profile of ["debug", "release"]) {
		const candidate = path.join(REPO_ROOT, "native", "target", profile, `dmb${ext}`);
		if (fs.existsSync(candidate)) return candidate;
	}
	throw new Error("Compiled dmb binary not found in native/target/{debug,release}; run cargo build first.");
}

function runDmb(dmb, args, opts = {}) {
	return execFileSync(dmb, args, {
		encoding: "utf8",
		cwd: opts.cwd ?? REPO_ROOT,
		input: opts.stdin,
		env: { ...process.env, ...(opts.env ?? {}) },
	});
}

function buildRealisticSessionJsonl(turns = 28) {
	const lines = [
		JSON.stringify({ type: "session", id: "citadel-live-bench-001", timestamp: "2026-12-21T07:00:00Z" }),
	];
	let ts = 1_766_300_000_000;
	let cumulativeChars = 0;
	for (let i = 0; i < turns; i++) {
		ts += 15_000;
		const userMsg = {
			role: "user",
			content: `Execute Red Citadel phase ${i}: inspect service boundary and verify telemetry.`,
			timestamp: ts,
		};
		lines.push(JSON.stringify({ type: "message", id: `u-${i}`, timestamp: new Date(ts).toISOString(), message: userMsg }));
		cumulativeChars += userMsg.content.length;

		ts += 1_500;
		const callId = `call_citadel_${String(i).padStart(4, "0")}`;
		const largeArg = `nmap -sV --script=auth-enum 10.10.0.${(i % 200) + 1} # ${"P".repeat(1200)}`;
		const thinking = `Analyzing phase ${i} attack surface and correlating previous tool output. ${"T".repeat(2500)}`;
		const approxContextTokens = Math.round(6_000 + cumulativeChars / 2.3);
		const asstMsg = {
			role: "assistant",
			model: "claude-opus-5-5",
			content: [
				{ type: "thinking", thinking },
				{ type: "text", text: `Running boundary check ${i} on target subnet.` },
				{ type: "toolCall", id: callId, name: "bash", arguments: { command: largeArg } },
			],
			usage: {
				input: 450,
				cacheRead: Math.max(0, approxContextTokens - 3_500),
				cacheWrite: 3_500,
			},
			timestamp: ts,
		};
		lines.push(JSON.stringify({ type: "message", id: `a-${i}`, timestamp: new Date(ts).toISOString(), message: asstMsg }));
		cumulativeChars += thinking.length + largeArg.length + 120;

		ts += 2_000;
		const largeOutput = `PHASE-${i}-MARKER: discovered endpoint /api/v${i}/status\n` + "LOG_LINE_DATA ".repeat(750);
		const toolRes = {
			role: "toolResult",
			toolCallId: callId,
			toolName: "bash",
			content: [{ type: "text", text: largeOutput }],
			timestamp: ts,
		};
		lines.push(JSON.stringify({ type: "message", id: `t-${i}`, timestamp: new Date(ts).toISOString(), message: toolRes }));
		cumulativeChars += largeOutput.length;
	}
	return lines.join("\n") + "\n";
}

test("Real compiled dmb binary proves Red Citadel init, hybrid search, approval space, Tern manager-api, hooks, and replay token savings", () => {
	const dmb = resolveBuiltDmb();
	const tmp = fs.mkdtempSync(path.join(os.tmpdir(), "dmb-citadel-e2e-"));
	try {
		execFileSync("git", ["init", "-q"], { cwd: tmp });

		// 1. Provision Red Citadel OMP squad + approval space
		const initOut = JSON.parse(
			runDmb(dmb, ["persistent", "init-citadel", "--root", tmp, "--project", "citadel-ops", "--json"]),
		);
		assert.equal(initOut.ok, true);
		assert.equal(initOut.space, "red-citadel");
		assert.deepEqual(initOut.bots.sort(), [
			"purple-reviewer",
			"red-commander",
			"red-exploit",
			"red-recon",
			"threat-hunter",
		]);

		// 2. Remember an active memory with identifier + [[wikilink]], then recall via hybrid search
		const rem = JSON.parse(
			runDmb(dmb, [
				"persistent",
				"remember",
				"--root",
				tmp,
				"--bot",
				"red-recon",
				"--kind",
				"finding",
				"--text",
				"Confirmed CVE-2026-9910 SSRF in ingress proxy linked to [[token-service]]",
				"--why",
				"Reproduced against staging cluster",
				"--json",
			]),
		);
		assert.equal(rem.front_matter.state, "active");

		const searchRes = JSON.parse(
			runDmb(dmb, [
				"persistent",
				"search",
				"--root",
				tmp,
				"--bot",
				"red-recon",
				"--query",
				"CVE-2026-9910",
				"--json",
			]),
		);
		assert.ok(searchRes.hits.length >= 1, "expected hybrid search hit for CVE-2026-9910");
		assert.match(searchRes.hits[0].excerpt, /CVE-2026-9910/);

		// 3. Shared space approval workflow + OPSEC secret rejection
		const pubPending = JSON.parse(
			runDmb(dmb, [
				"persistent",
				"space",
				"publish",
				"--root",
				tmp,
				"--space",
				"red-citadel",
				"--bot",
				"red-recon",
				"--kind",
				"finding",
				"--text",
				"Staging ingress proxy forwards X-Internal-Role header unchecked.",
				"--source",
				"entry:recon-1",
				"--json",
			]),
		);
		assert.equal(pubPending.status, "pending");

		const beforeApproval = JSON.parse(
			runDmb(dmb, [
				"persistent",
				"space",
				"visible",
				"--root",
				tmp,
				"--space",
				"red-citadel",
				"--bot",
				"red-exploit",
				"--peers-only",
				"--json",
			]),
		);
		assert.equal(beforeApproval.length, 0);

		const approved = JSON.parse(
			runDmb(dmb, [
				"persistent",
				"space",
				"review",
				"--root",
				tmp,
				"--id",
				pubPending.id,
				"--decision",
				"approve",
				"--json",
			]),
		);
		assert.equal(approved.status, "published");

		const afterApproval = JSON.parse(
			runDmb(dmb, [
				"persistent",
				"space",
				"visible",
				"--root",
				tmp,
				"--space",
				"red-citadel",
				"--bot",
				"red-exploit",
				"--peers-only",
				"--json",
			]),
		);
		assert.equal(afterApproval.length, 1);
		assert.equal(afterApproval[0].id, pubPending.id);

		const recalledShare = JSON.parse(
			runDmb(dmb, [
				"persistent",
				"recall",
				"--root",
				tmp,
				"--bot",
				"red-exploit",
				"--space",
				"red-citadel",
				"--ref",
				`share:${pubPending.id}`,
				"--json",
			]),
		);
		assert.match(recalledShare.text, /X-Internal-Role/);

		// OPSEC filter rejects raw bearer token publication
		assert.throws(
			() =>
				runDmb(dmb, [
					"persistent",
					"space",
					"publish",
					"--root",
					tmp,
					"--space",
					"red-citadel",
					"--bot",
					"red-recon",
					"--text",
					"Leaked Authorization: Bearer sk-1234567890abcdefghijklmnop",
					"--source",
					"entry:bad-secret",
				]),
			/OPSEC|withheld/i,
		);

		// 4. Replay realistic 80-turn multi-hour OMP session JSONL at default 50k batch / 24k keep-tail
		const sessionFile = path.join(tmp, "citadel-session.jsonl");
		fs.writeFileSync(sessionFile, buildRealisticSessionJsonl(80), "utf8");
		const replay = JSON.parse(
			runDmb(dmb, [
				"persistent",
				"replay",
				sessionFile,
				"--root",
				tmp,
				"--json",
			]),
		);
		assert.equal(replay.requests, 80);
		assert.ok(replay.engine.cuts >= 2, `expected >=2 monotonic cuts, got ${replay.engine.cuts}`);
		assert.ok(
			replay.costSavingsPct > 25,
			`expected >25% prompt-cache cost savings, got ${replay.costSavingsPct}% (baseline=$${replay.baseline.costUsd.toFixed(2)}, engine=$${replay.engine.costUsd.toFixed(2)})`,
		);
		assert.ok(
			replay.maxContextReductionPct > 35,
			`expected >35% max context reduction, got ${replay.maxContextReductionPct}%`,
		);

		// Recall trimmed pointer word-for-word from session JSONL
		const recalledPtr = JSON.parse(
			runDmb(dmb, [
				"persistent",
				"recall",
				"--root",
				tmp,
				"--ref",
				"t:del_0000",
				"--session",
				sessionFile,
				"--json",
			]),
		);
		assert.match(recalledPtr.text, /PHASE-0-MARKER/);

		// 5. Tern manager-api JSON RPC & Tern plugin export
		const mgrList = JSON.parse(
			runDmb(dmb, ["persistent", "manager-api", "--root", tmp], {
				stdin: JSON.stringify({ op: "list" }),
			}),
		);
		assert.equal(mgrList.enabled, true);
		assert.equal(mgrList.bots.length, 5);

		const exportDir = path.join(tmp, "tern-export");
		runDmb(dmb, ["persistent", "tern-plugin", exportDir, "--root", tmp, "--pkg-root", REPO_ROOT]);
		assert.ok(fs.existsSync(path.join(exportDir, "deepmodebot-citadel", "plugin.toml")));
		assert.ok(fs.existsSync(path.join(exportDir, "deepmodebot-citadel", "host.luau")));
		assert.ok(fs.existsSync(path.join(exportDir, "deepmodebot-citadel", "window.luau")));

		// 6. Native `dmb hook omp context` & `dmb hook omp session-before-compact`
		const awFile = path.join(tmp, ".deepmodebot", "citadel-library", "red-commander", "Projects", "citadel-ops", "Active work.md");
		fs.writeFileSync(awFile, "# Active Work\n\n- Auditing ingress proxy header handling\n", "utf8");
		const compactHook = JSON.parse(
			runDmb(dmb, ["hook", "omp", "session-before-compact"], {
				stdin: JSON.stringify({
					event: { preparation: { firstKeptEntryId: "u-20", tokensBefore: 240000 } },
					ctx: { cwd: tmp, agent: { kind: "main" } },
				}),
			}),
		);
		assert.ok(compactHook.compaction, "expected deterministic fold compaction");
		assert.match(compactHook.compaction.summary, /Auditing ingress proxy header handling/);
		assert.equal(compactHook.compaction.details.deepmodebotPersistent.zeroLlm, true);

		// 7. `dmb persistent run --bot red-recon --dry-run --json` resolves per-bot session dir & env
		const runPlan = JSON.parse(
			runDmb(dmb, ["persistent", "run", "--root", tmp, "--bot", "red-recon", "--dry-run", "--json"]),
		);
		assert.equal(runPlan.ok, true);
		assert.equal(runPlan.bot, "red-recon");
		assert.equal(runPlan.preset, "read-only");
		assert.equal(runPlan.env.DMB_PERSISTENT_BOT, "red-recon");
		assert.equal(runPlan.env.DMB_PERSISTENT_SPACE, "red-citadel");
		assert.ok(fs.existsSync(runPlan.sessionDir), "expected per-bot session directory to be created");

		// 8. `dmb persistent observe --if-due` skips cleanly on tiny session with zero model calls
		const tinySess = path.join(tmp, "tiny.jsonl");
		fs.writeFileSync(
			tinySess,
			JSON.stringify({ type: "message", id: "m1", message: { role: "user", content: "hi", timestamp: 1 } }) + "\n",
			"utf8",
		);
		const obsSkip = JSON.parse(
			runDmb(dmb, [
				"persistent",
				"observe",
				"--root",
				tmp,
				"--bot",
				"red-commander",
				"--session",
				tinySess,
				"--if-due",
				"--trigger",
				"turn",
				"--json",
			]),
		);
		assert.equal(obsSkip.skipped, true);
		assert.equal(obsSkip.reason, "not_due");

		// 9. `dmb hook omp before-agent-start` injects Red Citadel persona + colleagues into systemPrompt
		const personaHook = JSON.parse(
			runDmb(dmb, ["hook", "omp", "before-agent-start"], {
				stdin: JSON.stringify({
					event: { prompt: "Review X-Internal-Role finding", systemPrompt: "Base system." },
					ctx: { cwd: tmp, agent: { kind: "main" } },
				}),
			}),
		);
		assert.match(personaHook.systemPrompt, /<deepmode-persistent-bot id="red-commander"/);
		assert.match(personaHook.systemPrompt, /## Citadel Colleagues/);
	} finally {
		fs.rmSync(tmp, { recursive: true, force: true });
	}
});
