"""Read-only, loopback operator dashboard for pinned impact runs."""
import argparse
import json
import math
import sqlite3
import sys
from datetime import datetime, timezone
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from pathlib import Path
from types import SimpleNamespace
from urllib.parse import urlsplit

HERE = Path(__file__).resolve().parent
sys.path.insert(0, str(HERE.parents[1]))
from evals.impact import pilot, run

ASSETS = HERE / 'dashboard'
ARM_FIELDS = ('assigned', 'pass_rate', 'first_run', 'all_three', 'timed', 'worker_seconds',
              'p50_seconds', 'p95_seconds', 'accepted_per_worker_hour', 'tool_calls', 'helper_calls',
              'cost_estimate', 'retried_tasks', 'retries', 'tool_denials', 'tokens',
              'tokens_per_verified', 'verification_seconds', 'observed_cost',
              'observed_verification_seconds', 'observed_tokens')
EFFORT_FIELDS = ('recorded', 'active_seconds', 'review_seconds', 'rework_seconds', 'correction_turns',
                 'interventions', 'accepted_per_operator_hour', 'corrections_per_verified')
STATUSES = ('passed', 'failed', 'error', 'blocked', 'model_drift', 'contaminated', 'abandoned', 'missing')


def number(value):
    return value if type(value) in (int, float) and math.isfinite(value) and value >= 0 else None


def public_report(report):
    arms = {}
    for name in pilot.ARMS:
        arm = report['arms'][name]
        effort = arm['effort']
        arms[name] = {**{field: number(arm.get(field)) for field in ARM_FIELDS},
                      'statuses': {status: number(arm['statuses'][status]) for status in STATUSES
                                   if status in arm['statuses']},
                      'effort': {**{field: number(effort.get(field)) for field in EFFORT_FIELDS},
                                 'complete': effort['complete'] is True}}
    return {'mode': report['mode'] if report['mode'] in ('agent', 'controls') else 'unknown',
            'assigned': number(report['assigned']), 'complete': report['complete'] is True,
            'elapsed_seconds': number(report.get('elapsed_seconds')), 'arms': arms}


def failure_metrics(store):
    if store is None:
        return {'status': 'not_configured'}
    from evals.impact import failures
    summary = failures.summary(store)
    values = {}
    for key in ('escaped_defects', 'recurring', 'counterexamples'):
        value = summary.get(key)
        values[key] = len(value) if isinstance(value, (list, dict)) else number(value)
    return {'status': 'available', **values}


def snapshot(ids, store=None):
    rows = []
    for name in ids:
        try:
            root = run.trials_root(name)
            run.read_plan(root)
            report = public_report(run.report(SimpleNamespace(id=name)))
            rows.append({'id': name, 'status': 'complete' if report['complete'] else 'partial',
                         'report': report})
        except FileNotFoundError:
            rows.append({'id': name, 'status': 'unavailable',
                         'message': 'Run evidence is unavailable. Check the run ID and local files.'})
        except (ValueError, KeyError, TypeError, OSError):
            rows.append({'id': name, 'status': 'invalid',
                         'message': 'Evidence could not be validated. Inspect the impact report locally.'})
    try:
        failures = failure_metrics(store)
    except (ImportError, ValueError, KeyError, TypeError, OSError, sqlite3.Error):
        failures = {'status': 'unavailable'}
    return {'updated_at': datetime.now(timezone.utc).isoformat(), 'runs': rows, 'failures': failures}


def make_server(ids, store=None, port=8768):
    ids = tuple(dict.fromkeys(pilot.slug(name) for name in ids))
    if not ids:
        raise ValueError('provide at least one run ID')

    class Handler(BaseHTTPRequestHandler):
        def log_message(self, *_args):
            pass

        def send_body(self, status, body, content_type='text/plain; charset=utf-8'):
            self.send_response(status)
            self.send_header('Content-Type', content_type)
            self.send_header('Content-Length', str(len(body)))
            self.send_header('Cache-Control', 'no-store')
            self.send_header('X-Content-Type-Options', 'nosniff')
            self.send_header('Referrer-Policy', 'no-referrer')
            self.send_header('Content-Security-Policy', "default-src 'self'; script-src 'self'; style-src 'self'; "
                             "connect-src 'self'; img-src 'self'; object-src 'none'; base-uri 'none'; "
                             "frame-ancestors 'none'; form-action 'none'")
            self.end_headers()
            self.wfile.write(body)

        def do_GET(self):
            authority = f'127.0.0.1:{self.server.server_port}'
            if self.headers.get('Host') != authority or self.headers.get('Origin', f'http://{authority}') != f'http://{authority}':
                self.send_body(403, b'Local origin required')
                return
            path = urlsplit(self.path).path
            if path == '/favicon.ico':
                self.send_body(204, b'')
                return
            if path == '/api/state':
                body = json.dumps(snapshot(ids, store), allow_nan=False).encode('utf8')
                self.send_body(200, body, 'application/json; charset=utf-8')
                return
            assets = {'/': ('index.html', 'text/html; charset=utf-8'),
                      '/dashboard.css': ('dashboard.css', 'text/css; charset=utf-8'),
                      '/dashboard.js': ('dashboard.js', 'text/javascript; charset=utf-8')}
            if path not in assets:
                self.send_body(404, b'Not found')
                return
            name, kind = assets[path]
            self.send_body(200, (ASSETS / name).read_bytes(), kind)

        def do_POST(self):
            self.send_body(405, b'Read-only dashboard')

        do_PUT = do_POST
        do_PATCH = do_POST
        do_DELETE = do_POST

    return ThreadingHTTPServer(('127.0.0.1', port), Handler)


def main():
    parser = argparse.ArgumentParser(description=__doc__, allow_abbrev=False)
    parser.add_argument('--id', required=True, action='extend', nargs='+', help='Pinned run slug(s); repeatable')
    parser.add_argument('--store', type=Path, help='Optional local failure store')
    parser.add_argument('--port', type=int, default=8768)
    args = parser.parse_args()
    try:
        server = make_server(args.id, args.store, args.port)
    except (ValueError, OSError) as exc:
        parser.error(str(exc))
    print(f'Impact operator dashboard: http://127.0.0.1:{server.server_port}/', flush=True)
    try:
        server.serve_forever()
    except KeyboardInterrupt:
        pass
    finally:
        server.server_close()
    return 0


if __name__ == '__main__':
    sys.exit(main())
