// Compares exit codes, output and written files for two dmb binaries in identical projects.
//
//   node test/parity.mjs OLD_DMB NEW_DMB
import { spawn, spawnSync } from "node:child_process";
import { createHash } from "node:crypto";
import { cpSync, mkdirSync, readdirSync, readFileSync, rmSync, writeFileSync } from "node:fs";
import { dirname, join, relative, resolve } from "node:path";
import { fileURLToPath } from "node:url";
import { stdoutMatches } from "./parity-stdout.mjs";

if (process.argv.length !== 4) {
  console.error("Usage: node test/parity.mjs OLD_DMB NEW_DMB");
  process.exit(2);
}
const [oldBin, newBin] = process.argv.slice(2).map((path) => resolve(path));
const base = join(dirname(fileURLToPath(import.meta.url)), "../.scratch/parity");
const seed = join(base, "seed");

const committed = {
  "AGENTS.md": "# Demo\n\nRun `npm test`.\n",
  "package.json": '{"name":"demo","version":"1.0.0","scripts":{"test":"node --test"}}\n',
  "src/app.ts": "export async function load(ids: string[]) {\n  const out = [];\n  for (const id of ids) out.push(await fetch(`/x/${id}`));\n  return out;\n}\n",
  "src/calc.py": "def add(a, b):\n    return a + b\n",
  "src/lib.rs": "pub fn add(a: i32, b: i32) -> i32 { a + b }\n",
  "web/index.html": '<!doctype html><html><head><title>Demo</title></head><body><img src="a.png"><button style="outline:none">Go</button></body></html>\n',
  "web/style.css": ".a{transition:all .3s;width:100vw}\n@keyframes spin{to{transform:rotate(1turn)}}\n",
  "docs/readme.md": "# Demo\n\nSee [missing](nowhere.md).\n",
  ".deepmodebot/ci.yml": "name: demo\njobs:\n  a:\n    steps:\n      - run: echo a\n  b:\n    needs: [a]\n    steps:\n      - run: echo b\n",
};
const uncommitted = {
  "src/new.ts": `const key = "${"AKIA"}1234567890ABCDEF";\n// ${"TODO"} later\nexport const f = (x: any) => { try { return x } catch {} };\n`,
  "src/calc.py": `def add(a, b):\n    if a:\n        if b:\n            for i in range(3):\n                if i:\n                    print(i)  # ${"noqa"}\n    return a + b\n`,
  "test/app.test.ts": `import { test } from "node:test";\ntest.${"skip"}("later", () => {});\n`,
};

const words = (text) => text.split(" ");
const gates = words("slop guardrails reward quality sim ci perf bench ui taste-init visual-gate motion motion-diff seo docs structure sec cleanup agents skill-check map guard gap worker f2p mutate arena");
const scans = ["slop", "guardrails", "reward", "sec", "structure", "gap scan", "sim status", "quality scan", "quality diff", "perf", "ci plan", "ci validate", "agents check", "taste-init check", "cleanup --dry-run", "skill-check"];
const commands = [
  "--help", "version", "gate --help", "gate nonsense", "check --root .",
  ...gates.flatMap((gate) => [`gate ${gate} --help`, `gate ${gate} --definitely-unknown`]),
  ...scans.flatMap((scan) => [`gate ${scan} --root .`, `gate ${scan} --root . --json`]),
  "gate ui web", "gate ui web --json", "gate ui web --fail-on-p1", "gate ui --browser-snippet", "gate motion scan web --json",
  "gate seo web --json", "gate docs docs/readme.md --json", "gate taste-init --list-presets --json", "gate guardrails list --json",
  "gate guardrails render-md", "gate map --root . --json", "gate guard --root . --path ../outside.txt", "gate ci run --root . --json",
  "gate slop --root . --prompt", "gate worker init-slice --root . --worker w1 --owned src/**", "gate worker check-write --root . --worker w1 --path docs/x.md",
  "prompt suggest --root . --limit 0 --json", "loop audit . --json", "board show --root .", "board show --root . --json", "rules status --root .", "autoroute menu",
].map(words);

function put(files) {
  for (const [path, text] of Object.entries(files)) {
    mkdirSync(dirname(join(seed, path)), { recursive: true });
    writeFileSync(join(seed, path), text);
  }
}

function git(...args) {
  const identity = ["-c", "user.name=parity", "-c", "user.email=parity@example.com", "-c", "core.autocrlf=false"];
  const result = spawnSync("git", [...identity, ...args], { cwd: seed, encoding: "utf8" });
  if (result.status !== 0) throw new Error(`git ${args[0]}: ${result.stderr}`);
}

const normalize = (text, root) => text.replaceAll("\\\\", "/").replaceAll("\\", "/").replaceAll(root.replaceAll("\\", "/"), "<ROOT>")
  .replace(/\b\d{4}-\d\d-\d\d[T ]\d\d:\d\d:\d\d(\.\d+)?(Z|[+-]\d\d:?\d\d)?/g, "<TIME>")
  .replace(/\b\d+(\.\d+)?\s?(ms|s)\b/g, "<DURATION>")
  .replace(/("(?:seconds|elapsed\w*|duration\w*|took\w*|\w+_ms)"\s*:\s*)[\d.]+/g, "$1<NUMBER>");

/** Written files with a digest of their text; only the name of a file whose bytes differ on every run. */
function written(root, dir = root) {
  return readdirSync(dir, { withFileTypes: true }).flatMap((entry) => {
    const path = join(dir, entry.name);
    if (entry.name === ".git") return [];
    if (entry.isDirectory()) return written(root, path);
    const name = relative(root, path);
    if (/\.(db|db-wal|db-shm|lock)$|^receipt\.json$|^ast-cache/.test(entry.name)) return [name];
    return [`${name} ${createHash("sha256").update(normalize(readFileSync(path, "utf8"), root)).digest("hex").slice(0, 12)}`];
  });
}

function run(bin, args, cwd, env) {
  return new Promise((done, fail) => {
    const child = spawn(bin, args, { cwd, env, stdio: ["ignore", "pipe", "pipe"], timeout: 120_000 });
    const text = { stdout: "", stderr: "" };
    for (const stream of ["stdout", "stderr"]) child[stream].setEncoding("utf8").on("data", (chunk) => { text[stream] += chunk; });
    child.on("error", fail);
    child.on("close", (code, signal) => done({
      command: args.join(" "), exit: String(code ?? signal), stdout: normalize(text.stdout, cwd), stderr: normalize(text.stderr, cwd),
    }));
  });
}

async function observe(bin, name) {
  const root = join(base, name);
  cpSync(seed, root, { recursive: true });
  const env = { ...process.env, DEEPMODEBOT_HOME: join(base, `${name}-home`), NO_COLOR: "1" };
  const results = [];
  for (const args of commands) results.push(await run(bin, args, root, env));
  return { results, files: written(root) };
}

rmSync(base, { recursive: true, force: true });
put(committed);
git("init", "-q", "-b", "main");
git("add", "-A");
git("commit", "-qm", "seed");
put(uncommitted);
const [before, after] = await Promise.all([observe(oldBin, "one"), observe(newBin, "two")]);

let differences = 0;
before.results.forEach((old, index) => {
  for (const field of ["exit", "stdout", "stderr"]) {
    const next = after.results[index][field];
    if (field === "stdout" ? stdoutMatches(commands[index], old.stdout, next) : old[field] === next) continue;
    differences++;
    const [was, now] = [old[field].split("\n"), next.split("\n")];
    console.log(`${field} differs: dmb ${old.command}`);
    for (let at = 0; at < Math.max(was.length, now.length); at++) {
      if (was[at] === now[at]) continue;
      console.log(`  line ${at + 1}\n  old: ${was[at]?.slice(0, 300) ?? "(missing)"}\n  new: ${now[at]?.slice(0, 300) ?? "(missing)"}`);
    }
  }
});
for (const [label, from, other] of [["old", before.files, after.files], ["new", after.files, before.files]]) {
  for (const file of from.filter((name) => !other.includes(name))) {
    differences++;
    console.log(`file only written by ${label}: ${file}`);
  }
}
console.log(`${commands.length} commands compared, ${differences} differences`);
process.exit(differences ? 1 : 0);
