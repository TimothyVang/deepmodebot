import assert from 'node:assert/strict';
import { execFileSync } from 'node:child_process';
import { fileURLToPath } from 'node:url';
import test from 'node:test';
import { dmbBin, testEnv } from './dmb-bin.mjs';

const architecture = 'skill://software-architecture';
const env = {
  ...testEnv(),
  DEEPMODEBOT_SKILL_DIR: fileURLToPath(new URL('../plugins/deepmodebot/skills/deepmodebot', import.meta.url)),
};

function route(prompt, decision) {
  const args = decision ? ['verify', '--strict', '--decision-stdin'] : ['menu'];
  return JSON.parse(execFileSync(dmbBin(), ['autoroute', ...args, '--prompt', prompt, '--json'], {
    env, encoding: 'utf8', input: JSON.stringify(decision),
  }));
}

test('PostgreSQL symptoms independently recommend architecture without generic PG matches', () => {
  for (const term of ['Postgres', 'PostgreSQL', 'psql', 'PgBouncer', 'autovacuum', 'pg_stat_statements',
    'pg_stat_activity', 'pg_stat_replication', 'pg_stat_user_tables', 'pg_stat_progress_vacuum',
    'pg_locks', 'pg_blocking_pids()', 'pg_replication_slots', 'XID wraparound', 'MultiXact wraparound']) {
    const hints = route(`Investigate ${term}`).advisory_prior.reference_skill_hints;
    assert.ok(hints.includes(architecture), term);
  }
  const unrelated = route('Format PG ratings, postgresqlish, my_psql and pg_locks_backup').advisory_prior;
  assert.ok(!unrelated.reference_skill_hints.includes(architecture));
});

test('a PostgreSQL-only decision locks architecture once, not event compatibility', () => {
  const prompt = 'Rehearse PostgreSQL DDL with PgBouncer and inspect pg_locks';
  const result = route(prompt, {
    primary_mode: 'feature', size: 'M', self_grill: 'checks', confidence: 0.95,
    decoded_intent: prompt, deliverables: ['Lock rehearsal'],
  });
  assert.equal(result.status, 'APPROVED', JSON.stringify(result.violations));
  const targets = result.locked_plan.read_targets;
  assert.deepEqual(targets.filter(t => t === architecture), [architecture]);
  assert.ok(!targets.some(t => t.startsWith('skill://data-contracts')));
});
