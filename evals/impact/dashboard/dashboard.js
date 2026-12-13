'use strict';
const byId = id => document.getElementById(id);
const fmt = new Intl.NumberFormat(undefined, {maximumFractionDigits: 1});
const integer = new Intl.NumberFormat(undefined, {maximumFractionDigits: 0});
const money = new Intl.NumberFormat(undefined, {style: 'currency', currency: 'USD', maximumFractionDigits: 3});
const available = value => typeof value === 'number' && Number.isFinite(value);
const count = value => available(value) ? integer.format(value) : '—';
const decimal = value => available(value) ? fmt.format(value) : '—';
const percent = value => available(value) ? `${fmt.format(value * 100)}%` : '—';
const cost = value => available(value) ? money.format(value) : '—';
function seconds(value) {
  if (!available(value)) return '—';
  if (value < 60) return `${fmt.format(value)}s`;
  if (value < 3600) return `${fmt.format(value / 60)}m`;
  return `${fmt.format(value / 3600)}h`;
}
function node(tag, className, text) {
  const element = document.createElement(tag);
  if (className) element.className = className;
  if (text !== undefined) element.textContent = text;
  return element;
}
function kpi(label, value, note, accent = false) {
  const item = node('div', 'kpi');
  item.append(node('p', 'metric-label', label), node('p', `metric-value${accent ? ' accent' : ''}`, value), node('p', 'metric-note', note));
  return item;
}
const statusNames = {passed: 'Verified', failed: 'Verification failed', error: 'Execution error', blocked: 'Blocked', model_drift: 'Model drift', contaminated: 'Contaminated', abandoned: 'Unfinished / abandoned', missing: 'Not started'};
const total = (arms, field) => arms.every(arm => available(arm[field])) ? arms.reduce((sum, arm) => sum + arm[field], 0) : null;
const statusCount = (arms, name) => arms.reduce((sum, arm) => sum + (arm.statuses[name] || 0), 0);
const observedTotal = (arms, field) => arms.some(arm => available(arm[field])) ? arms.reduce((sum, arm) => sum + (arm[field] || 0), 0) : null;
function progressPanel(arms) {
  const panel = node('aside', 'status-panel');
  panel.setAttribute('aria-label', 'Attempt statuses and bottlenecks');
  panel.append(node('h3', '', 'Assignment status'));
  for (const [name, arm] of Object.entries(arms)) {
    const completed = arm.assigned - (arm.statuses.missing || 0) - (arm.statuses.abandoned || 0);
    const block = node('div', 'arm-status');
    const heading = node('p', 'arm-name');
    heading.append(node('span', '', name), node('span', '', `${count(completed)} / ${count(arm.assigned)} settled`));
    const progress = node('progress', 'progress');
    progress.max = arm.assigned;
    progress.value = completed;
    progress.setAttribute('aria-label', `${name} settled assignments`);
    const list = node('dl', 'status-list');
    for (const [status, label] of Object.entries(statusNames)) {
      list.append(node('dt', '', label), node('dd', status === 'passed' ? 'good' : ['failed', 'error', 'blocked', 'model_drift', 'contaminated'].includes(status) ? 'bad' : '', count(arm.statuses[status] || 0)));
    }
    block.append(heading, progress, list);
    panel.append(block);
  }
  const bottleneck = node('div', 'bottleneck');
  bottleneck.append(node('h3', '', 'Observed bottlenecks'));
  const timed = Object.entries(arms).filter(([, arm]) => available(arm.p95_seconds)).sort((a, b) => b[1].p95_seconds - a[1].p95_seconds);
  bottleneck.append(node('p', '', timed.length ? `Longest p95: ${timed[0][0]} · ${seconds(timed[0][1].p95_seconds)}. Only measured attempts are included.` : 'No attempt durations recorded yet.'));
  const values = Object.values(arms);
  bottleneck.append(node('p', '', `${count(total(values, 'retries'))} retries · ${count(total(values, 'tool_denials'))} tool denials.`));
  const unfinished = statusCount(values, 'abandoned');
  if (unfinished) bottleneck.append(node('p', '', `${count(unfinished)} unfinished attempts. A started attempt without a result remains unfinished, not verified.`));
  if (values.some(arm => !arm.effort.complete)) bottleneck.append(node('p', '', 'Operator effort coverage is incomplete. Corrections and intervention totals cover recorded notes only.'));
  panel.append(bottleneck);
  return panel;
}
const rows = [
  ['Verified / assigned', arm => `${count(arm.statuses.passed || 0)} / ${count(arm.assigned)}`],
  ['Verified rate', arm => percent(arm.pass_rate)],
  ['First-run reliability', arm => percent(arm.first_run)],
  ['All-three reliability', arm => percent(arm.all_three)],
  ['Verification failures', arm => count(arm.statuses.failed || 0)],
  ['Execution errors', arm => count(arm.statuses.error || 0)],
  ['Contaminated attempts', arm => count(arm.statuses.contaminated || 0)],
  ['Observed worker time', arm => seconds(arm.timed ? arm.worker_seconds : null)],
  ['Median / p95 attempt', arm => `${seconds(arm.p50_seconds)} / ${seconds(arm.p95_seconds)}`],
  ['Verification time · total', arm => seconds(arm.verification_seconds)],
  ['Verification time · observed', arm => seconds(arm.observed_verification_seconds)],
  ['Verified / worker hour', arm => decimal(arm.accepted_per_worker_hour)],
  ['Cost estimate · total USD', arm => cost(arm.cost_estimate)],
  ['Cost · observed USD', arm => cost(arm.observed_cost)],
  ['Tokens · total', arm => count(arm.tokens)],
  ['Tokens · observed', arm => count(arm.observed_tokens)],
  ['Tokens / verified', arm => decimal(arm.tokens_per_verified)],
  ['Tool / helper calls', arm => `${count(arm.tool_calls)} / ${count(arm.helper_calls)}`],
  ['Retries / retried tasks', arm => `${count(arm.retries)} / ${count(arm.retried_tasks)}`],
  ['Tool denials', arm => count(arm.tool_denials)],
  ['Correction turns', arm => count(arm.effort.correction_turns)],
  ['Corrections / verified', arm => decimal(arm.effort.corrections_per_verified)],
  ['Interventions', arm => count(arm.effort.interventions)],
  ['Active / review / rework', arm => [arm.effort.active_seconds, arm.effort.review_seconds, arm.effort.rework_seconds].map(seconds).join(' / ')],
  ['Verified / operator hour', arm => decimal(arm.effort.accepted_per_operator_hour)],
  ['Effort note coverage', arm => `${count(arm.effort.recorded)} / ${count(arm.assigned)}${arm.effort.complete ? ' · complete' : ' · partial'}`],
];
function comparison(arms) {
  const panel = node('section', 'arm-panel');
  const heading = node('div', 'arm-head');
  heading.append(node('h3', '', 'Arm comparison'), node('span', 'run-meta', 'FAILURE-INCLUSIVE'));
  const wrap = node('div', 'table-wrap');
  wrap.tabIndex = 0;
  wrap.setAttribute('role', 'region');
  wrap.setAttribute('aria-label', 'Arm comparison metrics; scroll horizontally if needed');
  const table = node('table');
  table.append(node('caption', '', 'Measured evidence only · — means unavailable'));
  const thead = node('thead');
  const tr = node('tr');
  for (const title of ['Metric', 'Baseline', 'Candidate']) { const th = node('th', '', title); th.scope = 'col'; tr.append(th); }
  thead.append(tr);
  const tbody = node('tbody');
  for (const [label, render] of rows) {
    const row = node('tr');
    const th = node('th', '', label); th.scope = 'row'; row.append(th);
    for (const arm of ['baseline', 'candidate']) row.append(node('td', '', render(arms[arm])));
    tbody.append(row);
  }
  table.append(thead, tbody); wrap.append(table); panel.append(heading, wrap);
  return panel;
}
function runPanel(run) {
  const section = node('section', 'run');
  const heading = node('div', 'section-heading');
  const title = node('div', 'run-heading');
  const h2 = node('h2', '', run.id);
  title.append(h2, node('span', `badge ${run.status}`, {partial: 'Partial evidence', complete: 'Collection complete', invalid: 'Invalid evidence', unavailable: 'Unavailable'}[run.status]));
  heading.append(title);
  section.append(heading);
  if (!run.report) { section.append(node('p', 'notice danger', run.message)); return section; }
  const report = run.report;
  heading.append(node('span', 'run-meta', `${report.mode.toUpperCase()} · ${count(report.assigned)} ASSIGNED`));
  const arms = Object.values(report.arms);
  const assigned = report.assigned;
  const settled = assigned - statusCount(arms, 'missing') - statusCount(arms, 'abandoned');
  const passed = statusCount(arms, 'passed');
  const metrics = node('div', 'kpi-grid');
  metrics.append(kpi('Assignment progress', `${count(settled)} / ${count(assigned)}`, `${percent(settled / assigned)} settled · not necessarily verified`, true),
    kpi('Verified outcomes', count(passed), `${percent(passed / assigned)} of all assignments`),
    kpi('Observed cost', cost(observedTotal(arms, 'observed_cost')), 'USD subtotal · known measurements only'),
    kpi('Observed verification', seconds(observedTotal(arms, 'observed_verification_seconds')), 'Time subtotal · known measurements only'));
  section.append(metrics);
  if (!report.complete) section.append(node('p', 'notice', 'Partial evidence — not a final comparison. Missing, unfinished, and drifted attempts are not successful outcomes.'));
  if (report.mode === 'controls') section.append(node('p', 'notice', 'Controls run — these outcomes validate the benchmark, not agent performance.'));
  if (report.complete && passed < assigned) section.append(node('p', 'notice', 'Collection complete does not mean success. Failed and blocked assignments remain in every rate denominator.'));
  const body = node('div', 'run-body');
  body.append(comparison(report.arms), progressPanel(report.arms)); section.append(body);
  return section;
}
function render(state) {
  byId('runs').replaceChildren(...state.runs.map(runPanel));
  const failures = state.failures;
  byId('failure-state').textContent = {available: 'Store connected', not_configured: 'No store configured', unavailable: 'Store unavailable'}[failures.status];
  byId('failure-metrics').replaceChildren(kpi('Escaped defects', count(failures.escaped_defects), 'Observed after verification'), kpi('Recurring failures', count(failures.recurring), 'Repeated failure patterns'), kpi('Counterexamples', count(failures.counterexamples), 'Stored regression evidence'));
  const invalid = state.runs.filter(run => !run.report).length;
  byId('connection').textContent = invalid ? `${invalid} run(s) need attention · remaining evidence refreshed` : 'Evidence refreshed · local and read-only';
  const time = byId('updated'); time.dateTime = state.updated_at;
  time.textContent = `Updated ${new Date(state.updated_at).toLocaleTimeString()}`;
}
let pending = false;
async function refresh() {
  if (pending) return;
  pending = true;
  const button = byId('refresh'); button.disabled = true; button.textContent = 'Refreshing…';
  const controller = new AbortController();
  const timeout = setTimeout(() => controller.abort(), 15000);
  try {
    const response = await fetch('/api/state', {cache: 'no-store', signal: controller.signal, credentials: 'omit'});
    if (!response.ok) throw new Error('Evidence endpoint unavailable');
    render(await response.json());
    byId('network-error').hidden = true;
  } catch (_error) {
    byId('runs').replaceChildren(node('p', 'notice danger', 'Current run state is unavailable. Previously displayed metrics have been removed to avoid presenting stale evidence.'));
    byId('failure-metrics').replaceChildren();
    byId('failure-state').textContent = 'Unavailable';
    byId('connection').textContent = 'Disconnected · evidence not current';
    byId('updated').textContent = '';
    const notice = byId('network-error'); notice.textContent = 'Cannot refresh local evidence. Check that the dashboard server is running, then choose Refresh now.'; notice.hidden = false;
  } finally { clearTimeout(timeout); pending = false; button.disabled = false; button.textContent = 'Refresh now'; }
}
byId('refresh').addEventListener('click', refresh);
byId('live').addEventListener('change', () => { if (byId('live').checked) refresh(); });
document.addEventListener('visibilitychange', () => { if (!document.hidden && byId('live').checked) refresh(); });
setInterval(() => { if (byId('live').checked && !document.hidden) refresh(); }, 5000);
refresh();
