import assert from 'node:assert/strict';
import { spawnSync } from 'node:child_process';
import { createHash } from 'node:crypto';
import { copyFileSync, mkdirSync, mkdtempSync, rmSync, writeFileSync } from 'node:fs';
import { delimiter, join, resolve } from 'node:path';
import { dmbBin, testEnv } from './dmb-bin.mjs';

export const key = 'DMB_REVIEWED_WORKFLOW_SHA256';
export const workflowPath = '.deepmodebot/ci.yml';
export const receiptPath = '.scratch/dmb-ci-full.json';
const sha = bytes => createHash('sha256').update(bytes).digest('hex');
const workflow = `name: before
jobs:
  guard:
    steps:
      - run: dmb gate slop --root . --no-linters --json
  required:
    needs: guard
    steps:
      - run: node required.mjs
`;

export function reviewedWorkflow(t) {
  const scratch = resolve('.scratch/tmp');
  mkdirSync(scratch, { recursive: true });
  const root = mkdtempSync(join(scratch, 'ci-review-'));
  t.after(() => rmSync(root, { recursive: true, force: true, maxRetries: 5 }));
  const tools = join(root, '.scratch', 'tools');
  mkdirSync(tools, { recursive: true });
  mkdirSync(join(root, '.deepmodebot'));
  const dmb = join(tools, process.platform === 'win32' ? 'dmb.exe' : 'dmb');
  copyFileSync(dmbBin(), dmb);
  const env = testEnv();
  delete env[key];
  delete env.DMB_CI_BUILD_WORKER;
  const pathKey = Object.keys(env).find(name => name.toUpperCase() === 'PATH');
  env[pathKey] = tools + delimiter + env[pathKey];
  env.GIT_CONFIG_GLOBAL = join(root, 'no-git-config');
  env.GIT_CONFIG_NOSYSTEM = '1';
  const run = (exe, args, extra = {}, input) => {
    const result = spawnSync(exe, args, { cwd: root, env: { ...env, ...extra }, input, timeout: 30_000, windowsHide: true });
    if (result.error) throw result.error;
    return result;
  };
  const git = (...args) => {
    const result = run('git', ['-c', 'user.name=t', '-c', 'user.email=t@example.com', ...args]);
    assert.equal(result.status, 0, result.stderr.toString());
    return result.stdout;
  };
  const write = (file, content) => writeFileSync(join(root, file), content);
  const ci = (approval, ...args) => run(dmb, ['gate', 'ci', 'run', '--json', ...args], approval);
  const requireExit = (result, code) => {
    const output = result.stdout.toString() + result.stderr.toString();
    assert.equal(result.status, code, output);
    return output;
  };
  const jobs = result => {
    requireExit(result, 0);
    return Object.fromEntries(JSON.parse(result.stdout).jobs.map(job => [job.id, job.status]));
  };

  git('init', '-q', '-b', 'main');
  write('.gitignore', '/.scratch/\n');
  write('.gitattributes', '* text eol=lf\n');
  write('tsconfig.json', '{}\n');
  write(workflowPath, workflow);
  write('required.mjs', `import { appendFileSync, existsSync } from 'node:fs';
if (process.env.${key}) throw Error('workflow approval reached a non-guard step');
appendFileSync('.scratch/launches', 'required;');
if (existsSync('.scratch/fail')) throw Error('mandatory control failed');\n`);
  git('add', '.');
  git('commit', '-qm', 'baseline');
  const base = git('rev-parse', 'HEAD').toString().trim();
  git('switch', '-qc', 'candidate');
  const reviewed = workflow.replace('name: before', 'name: reviewed');
  write(workflowPath, reviewed);
  git('add', '--', workflowPath);
  git('commit', '-qm', 'reviewed workflow');
  const pin = (raw = reviewed) => {
    const head = git('rev-parse', 'HEAD').toString().trim();
    const patch = git('--no-optional-locks', '-c', 'core.quotePath=false', '--literal-pathspecs', 'diff', '--binary',
      '--full-index', '--no-color', '--no-ext-diff', '--no-textconv', '--no-renames', '--no-relative', '--src-prefix=a/',
      '--dst-prefix=b/', '--diff-algorithm=myers', '--no-indent-heuristic', '-U0', base, head, '--', workflowPath);
    return [base, head, sha(patch), sha(raw)];
  };
  const fields = pin();
  return { root, dmb, run, git, write, ci, requireExit, jobs, reviewed, pin, fields, approved: { [key]: fields.join(':') } };
}
