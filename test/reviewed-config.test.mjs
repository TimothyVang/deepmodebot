import assert from "node:assert/strict";
import { spawnSync } from "node:child_process";
import { createHash } from "node:crypto";
import { copyFileSync, mkdirSync, mkdtempSync, readFileSync, rmSync, writeFileSync } from "node:fs";
import { delimiter, join, resolve } from "node:path";
import test from "node:test";
import { dmbBin, testEnv } from "./dmb-bin.mjs";

const ciPath = ".deepmodebot/ci.yml", policyPath = ".deepmodebot/policy.xml";
const approvalKey = "DMB_REVIEWED_CONFIG_SHA256";
const workflow = `name: reviewed
jobs:
  guard:
    inputs:
      - input.txt
    steps:
      - run: dmb gate slop --root . --no-linters --json
  downstream:
    needs: [guard]
    inputs:
      - input.txt
    steps:
      - run: echo checked
  independent:
    inputs:
      - input.txt
      - check-env.mjs
    steps:
      - run: node check-env.mjs
`;
const reviewedPolicy = '<deepmode-policy version="2"/>\n';
const sha256 = bytes => createHash("sha256").update(bytes).digest("hex");

test("ordinary cached CI honors only the caller-pinned config pair", t => {
  const scratch = resolve(".scratch", "tmp");
  mkdirSync(scratch, { recursive: true });
  const root = mkdtempSync(join(scratch, "reviewed-config-"));
  t.after(() => rmSync(root, { recursive: true, force: true, maxRetries: 5 }));
  const tools = join(root, ".scratch", "tools");
  mkdirSync(tools, { recursive: true });
  mkdirSync(join(root, ".deepmodebot"));
  const dmb = join(tools, process.platform === "win32" ? "dmb.exe" : "dmb");
  copyFileSync(dmbBin(), dmb);
  const env = testEnv();
  const pathKey = Object.keys(env).find(key => key.toUpperCase() === "PATH");
  env[pathKey] = tools + delimiter + env[pathKey];
  env.GIT_CONFIG_GLOBAL = join(root, "no-git-config");
  env.GIT_CONFIG_NOSYSTEM = "1";
  delete env[approvalKey];
  const write = (file, text) => writeFileSync(join(root, file), text);
  const run = (program, args, extra = {}) => {
    const result = spawnSync(program, args, { cwd: root, env: { ...env, ...extra }, windowsHide: true, timeout: 30_000 });
    if (result.error) throw result.error;
    return result;
  };
  const git = (...args) => {
    const result = run("git", ["-c", "user.name=t", "-c", "user.email=t@example.com", ...args]);
    assert.equal(result.status, 0, result.stderr.toString());
    return result.stdout;
  };
  const patch = () => git("--no-optional-locks", "-c", "core.quotePath=false", "--literal-pathspecs", "diff", "--binary",
    "--full-index", "--no-color", "--no-ext-diff", "--no-textconv", "--no-renames", "--no-relative", "--src-prefix=a/",
    "--dst-prefix=b/", "--diff-algorithm=myers", "--no-indent-heuristic", "-U0", "HEAD", "--", ciPath, policyPath);
  const review = ci => {
    const bytes = patch();
    return { bytes, env: { [approvalKey]: [sha256(bytes), sha256(ci), sha256(reviewedPolicy)].join(":") } };
  };
  const ci = (approval, ...flags) => run(dmb, ["gate", "ci", "run", "--cached", "--json", ...flags], approval);
  const statuses = result => {
    assert.equal(result.status, 0, result.stdout.toString() + result.stderr.toString());
    return Object.fromEntries(JSON.parse(result.stdout).jobs.map(({ id, status }) => [id, status]));
  };
  const rejects = result => {
    const text = result.stdout.toString() + result.stderr.toString();
    assert.equal(result.status, 1, text);
    assert.match(text, /config-tamper/);
  };
  const blockedPaths = (result, files) => {
    const text = result.stdout.toString();
    assert.equal(result.status, 1, text + result.stderr.toString());
    let report = JSON.parse(text);
    if (report.jobs) {
      assert.equal(report.jobs.find(job => job.id === "guard").status, "failed", text);
      report = JSON.parse(readFileSync(join(root, ".scratch/logs/ci-guard.log"), "utf8"));
    }
    assert.deepEqual(report.findings.filter(({ rule }) => rule === "config-tamper").map(({ file }) => file).sort(), files);
  };

  git("init", "-q", "-b", "main");
  write(".gitignore", "/.scratch/\n");
  write(".gitattributes", "* text eol=lf\n");
  write("input.txt", "input\n");
  write("check-env.mjs", `if (process.env.${approvalKey}) throw Error("approval reached another step");\n`);
  write(ciPath, workflow.replace("name: reviewed", "name: before"));
  write(policyPath, '<deepmode-policy version="1"/>\n');
  write("tsconfig.json", "{}\n");
  git("add", "-A");
  git("commit", "-qm", "baseline");
  assert.deepEqual(statuses(ci()), { guard: "passed", downstream: "passed", independent: "passed" });
  assert.deepEqual(statuses(ci()), { guard: "cached", downstream: "cached", independent: "cached" });

  write(ciPath, workflow);
  write(policyPath, reviewedPolicy);
  git("add", "--", policyPath);
  const approved = review(workflow);
  assert.deepEqual(statuses(ci(approved.env)), { guard: "passed", downstream: "passed", independent: "passed" });
  assert.deepEqual(statuses(ci(approved.env)), { guard: "passed", downstream: "passed", independent: "cached" });
  assert.deepEqual(statuses(ci({}, "--jobs", "independent")), { independent: "cached" });
  blockedPaths(ci(), [ciPath, policyPath]);

  write(ciPath, workflow + "\n");
  rejects(ci(approved.env));
  write(ciPath, workflow);
  write(policyPath, reviewedPolicy.replace('version="2"', 'version="3"'));
  rejects(ci(approved.env));
  write(policyPath, reviewedPolicy.replaceAll("\n", "\r\n"));
  assert.deepEqual(patch(), approved.bytes);
  rejects(ci(approved.env));
  write(policyPath, reviewedPolicy);
  write("tsconfig.json", '{"compilerOptions":{"strict":false}}\n');
  blockedPaths(ci(approved.env), ["tsconfig.json"]);
  write("tsconfig.json", "{}\n");

  git("add", "--", ciPath);
  blockedPaths(run(dmb, ["gate", "slop", "--staged", "--no-linters", "--json"], approved.env), [ciPath, policyPath]);
  for (const flags of [["--full"], ["--build-worktree", "."]]) {
    const unsupported = run(dmb, ["gate", "ci", "run", ...flags], approved.env);
    assert.equal(unsupported.status, 1, unsupported.stdout.toString());
    assert.match(unsupported.stderr.toString(), /cannot be used with --full or --build-worktree/);
  }

  git("restore", "--staged", "--", ciPath, policyPath);
  write(ciPath, workflow.replace("name: reviewed", "name: replacement-base"));
  git("add", "--", ciPath);
  git("commit", "-qm", "different baseline");
  write(ciPath, workflow);
  rejects(ci(approved.env));
});
