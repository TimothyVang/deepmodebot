BEGIN READ ONLY;
SET LOCAL search_path = pg_catalog;
SET LOCAL lock_timeout = '250ms';
SET LOCAL statement_timeout = '3s';

WITH activity AS MATERIALIZED (
    SELECT pid, state, wait_event_type, wait_event, xact_start, backend_type
    FROM pg_stat_activity
    WHERE datid = (SELECT oid FROM pg_database WHERE datname = current_database())
      AND pid <> pg_backend_pid()
), clients AS (
    SELECT CASE
        WHEN state = 'active' THEN COALESCE(wait_event_type, 'active_no_wait_observed')
        WHEN state IN ('idle in transaction', 'idle in transaction (aborted)') THEN 'idle_in_transaction'
        WHEN state IS NULL THEN 'unknown'
        ELSE 'other'
    END AS bucket, count(*) AS sessions
    FROM activity WHERE backend_type = 'client backend'
    GROUP BY 1
), waiters AS MATERIALIZED (
    SELECT a.pid, a.wait_event, a.xact_start, min(l.waitstart) AS wait_start
    FROM activity a LEFT JOIN pg_locks l ON l.pid = a.pid AND NOT l.granted
    WHERE a.wait_event_type = 'Lock'
    GROUP BY a.pid, a.wait_event, a.xact_start
    ORDER BY wait_start NULLS LAST, a.pid
    LIMIT 21
)
SELECT json_build_object(
    'sampled_at', statement_timestamp(),
    'server_version_num', current_setting('server_version_num')::int,
    'read_only', current_setting('transaction_read_only')::boolean,
    'in_recovery', pg_is_in_recovery(),
    'database_oid', d.oid,
    'xid_age', age(d.datfrozenxid),
    'multixact_age', mxid_age(d.datminmxid),
    'xid_freeze_max_age', current_setting('autovacuum_freeze_max_age')::int,
    'multixact_freeze_max_age', current_setting('autovacuum_multixact_freeze_max_age')::int,
    'client_sessions', COALESCE((SELECT json_object_agg(bucket, sessions) FROM clients), '{}'::json),
    'unknown_state_count', (SELECT count(*) FROM activity WHERE state IS NULL),
    'waiters_truncated', (SELECT count(*) > 20 FROM waiters),
    'lock_waiters', COALESCE((
        SELECT json_agg(json_build_object(
            'pid', w.pid, 'event', w.wait_event, 'xact_start', w.xact_start,
            'wait_start', w.wait_start, 'blocking_pids', pg_blocking_pids(w.pid)
        ) ORDER BY w.wait_start NULLS LAST, w.pid)
        FROM (SELECT * FROM waiters ORDER BY wait_start NULLS LAST, pid LIMIT 20) w
    ), '[]'::json)
) AS snapshot
FROM pg_database d WHERE d.datname = current_database();
ROLLBACK;
