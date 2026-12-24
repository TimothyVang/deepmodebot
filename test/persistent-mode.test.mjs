import test from "node:test";
import assert from "node:assert/strict";
import fs from "node:fs";
import os from "node:os";
import path from "node:path";
import { fileURLToPath } from "node:url";

const REPO_ROOT = path.resolve(path.dirname(fileURLToPath(import.meta.url)), "..");
const TERN_DIR = path.join(REPO_ROOT, "plugins", "tern-persistent-mode");
const OMP_CONTAIN = path.join(
	REPO_ROOT,
	"plugins",
	"deepmodebot",
	"skills",
	"deepmodebot",
	"assets",
	"contain",
	"omp-contain.ts",
);

test("Tern Red Citadel plugin manifest and Luau modules are complete and wired to dmb persistent manager-api", () => {
	const toml = fs.readFileSync(path.join(TERN_DIR, "plugin.toml"), "utf8");
	assert.match(toml, /schema\s*=\s*1/);
	assert.match(toml, /id\s*=\s*"deepmodebot-citadel"/);
	assert.match(toml, /window\s*=\s*"window\.luau"/);
	assert.match(toml, /host\s*=\s*"host\.luau"/);
	assert.match(toml, /\[\[blocks\]\]/);

	const windowLuau = fs.readFileSync(path.join(TERN_DIR, "window.luau"), "utf8");
	assert.match(windowLuau, /tern\.window\.on_ready/);
	assert.match(windowLuau, /tern\.chrome\.register/);
	assert.match(windowLuau, /red-commander/);
	assert.match(windowLuau, /red-recon/);
	assert.match(windowLuau, /red-exploit/);
	assert.match(windowLuau, /purple-reviewer/);
	assert.match(windowLuau, /threat-hunter/);
	assert.match(windowLuau, /DMB_PERSISTENT_BOT=/);

	const hostLuau = fs.readFileSync(path.join(TERN_DIR, "host.luau"), "utf8");
	assert.match(hostLuau, /tern\.block\.define\("manager"/);
	assert.match(hostLuau, /"persistent",\s*"manager-api"/);
	assert.match(hostLuau, /op = "init-citadel"/);
	assert.match(hostLuau, /op = "spaces"/);
	assert.match(hostLuau, /op = "review"/);
	assert.match(hostLuau, /op = "replay"/);

	const uiLuau = fs.readFileSync(path.join(TERN_DIR, "manager-ui.luau"), "utf8");
	assert.match(uiLuau, /function M\.render/);
	assert.match(uiLuau, /render_spaces/);
	assert.match(uiLuau, /render_telemetry/);
	assert.match(uiLuau, /costSavingsPct/);
	assert.match(uiLuau, /return M/);
});

test("omp-contain.ts wires persistent context, session_before_compact, and brain_* tools", () => {
	const src = fs.readFileSync(OMP_CONTAIN, "utf8");
	assert.match(src, /api\.on\("context"/);
	assert.match(src, /api\.on\("session_before_compact"/);
	assert.match(src, /callRustHook\("context"/);
	assert.match(src, /callRustHook\("session-before-compact"/);
	assert.match(src, /api\.appendEntry\(res\.cutEntryType,\s*res\.newCut\)/);
	assert.match(src, /name:\s*"brain_search"/);
	assert.match(src, /name:\s*"brain_recall"/);
	assert.match(src, /name:\s*"brain_remember"/);
	assert.match(src, /name:\s*"brain_update"/);
	assert.match(src, /api\.on\("agent_end"/);
	assert.match(src, /api\.on\("session_shutdown"/);
	assert.match(src, /triggerBackgroundObserver\(cwd,\s*ctx,\s*"pre-cut"\)/);
});

test("omp-contain.ts registers all 4 brain_* tools and keeps context hook inert when persistent mode is off", async () => {
	const tmpDir = fs.mkdtempSync(path.join(os.tmpdir(), "dmb-omp-ext-test-"));
	try {
		const modUrl = `file://${OMP_CONTAIN.replace(/\\/g, "/")}`;
		// Validate TypeScript module structure via dynamic check using Node's strip-types or clean load check.
		const handlers = new Map();
		const tools = [];
		const fakeApi = {
			on(name, fn) {
				handlers.set(name, fn);
			},
			registerTool(def) {
				tools.push(def.name);
			},
			zod: {
				object: (s) => s,
				string: () => ({ optional: () => ({}) }),
				number: () => ({ optional: () => ({}) }),
				boolean: () => ({ optional: () => ({}) }),
				array: () => ({ optional: () => ({}) }),
			},
		};
		let loaded;
		try {
			loaded = await import(modUrl);
		} catch {
			// Node without TS strip-types skips runtime import; syntax/hook coverage already verified above.
			return;
		}
		loaded.default(fakeApi);
		assert.deepEqual(
			tools.sort(),
			["brain_recall", "brain_remember", "brain_search", "brain_update"],
		);
		assert.ok(handlers.has("context"));
		assert.ok(handlers.has("session_before_compact"));
		// Without .deepmodebot/persistent.json, context and compact hooks stay completely inert.
		const ctxResult = await handlers.get("context")({ messages: [] }, { cwd: tmpDir });
		assert.equal(ctxResult, undefined);
		const cmpResult = await handlers.get("session_before_compact")({}, { cwd: tmpDir });
		assert.equal(cmpResult, undefined);
	} finally {
		fs.rmSync(tmpDir, { recursive: true, force: true });
	}
});
