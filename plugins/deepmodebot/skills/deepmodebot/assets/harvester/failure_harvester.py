#!/usr/bin/env python3
"""Failure-signature circuit breaker and cross-run failure harvester for deepmodebot.

Clusters recurring failures across:
- loop.py goal logs (.scratch/goals/*/*-summary.json, trail.tsv, *-check.log)
- github-app/bot.py state (bot-state.json)
- dmb-studio SQLite DB (.deepmodebot/studio.db gate_verdicts & failed runs)

Maps recurring failure clusters onto the Enforcement Ladder (codebase -> static_gate -> prose)
and emits ready-to-run `sim.py propose` hints to turn repeat mistakes into hard checks.

Usage:
    python -B failure_harvester.py harvest --root . [--bot-state PATH] [--studio-db PATH] [--min-count 2] [--emit-sim] [--json]
    python -B failure_harvester.py breaker --root . [--threshold 3] [--json]
"""

from __future__ import annotations

import argparse
import hashlib
import importlib.util
import json
import re
import sqlite3
import sys
from pathlib import Path
from typing import Any

sys.dont_write_bytecode = True

DEFAULT_SAMPLE_LIMIT = 5
DEFAULT_BREAKER_THRESHOLD = 3


def _load_base_triage():
    name = "dmb_harvester_base_triage"
    if name in sys.modules:
        return sys.modules[name]
    path = Path(__file__).resolve().parent.parent / "loop" / "base_triage.py"
    if not path.is_file():
        return None
    spec = importlib.util.spec_from_file_location(name, path)
    mod = importlib.util.module_from_spec(spec)
    sys.modules[name] = mod
    spec.loader.exec_module(mod)
    return mod


def _fallback_signature(stage: str, text: str) -> str:
    clean = re.sub(r"\s+", " ", (text or "").strip())[-600:]
    digest = hashlib.sha256(f"{stage}|{clean}".encode("utf-8", errors="replace")).hexdigest()[:16]
    return f"{stage}:{digest}"


def compute_signature(stage: str, exit_code: int | None, output: str) -> str:
    mod = _load_base_triage()
    if mod is not None:
        return mod.failure_signature(stage, exit_code, output)
    return _fallback_signature(stage, output)


def recommend_enforcement_rung(dimension: str, key: str, sample_text: str = "") -> dict[str, str]:
    """Recommend the highest Enforcement Ladder rung (1=codebase, 2=static_gate, 3=prose) for a failure cluster."""
    hay = f"{dimension} {key} {sample_text}".lower()
    if any(tok in hay for tok in ("tampered", "assertionerror", "typeerror", "keyerror", "nil pointer", "panic", "boundary", "race", "integrity")):
        return {
            "rung": "1_codebase",
            "action": "Encode the invariant directly in types, assertions, or narrow API boundaries so the failure is impossible or loud.",
        }
    if any(tok in hay for tok in ("slop", "guardrail", "lint", "rule", "f2p", "mutate", "check", "suppression", "stub", "timeout", "flaky")):
        return {
            "rung": "2_static_gate",
            "action": "Add a deterministic check to guardrails.py / dmb-gate slop / local_ci so the mistake fails automatically before review.",
        }
    return {
        "rung": "3_prose_or_spec",
        "action": "Clarify acceptance criteria or add a focused playbook/spec check only if static enforcement cannot express the rule.",
    }


def collect_loop_events(root: Path) -> list[dict[str, Any]]:
    """Read loop.py summary and trail records under <root>/.scratch/goals/."""
    goals_dir = root / ".scratch" / "goals"
    if not goals_dir.is_dir():
        return []
    events: list[dict[str, Any]] = []
    for summary_path in sorted(goals_dir.glob("*/*-summary.json")):
        if summary_path.name == "latest-summary.json":
            continue
        try:
            data = json.loads(summary_path.read_text(encoding="utf-8"))
        except (OSError, ValueError):
            continue
        if not isinstance(data, dict):
            continue
        exit_code = data.get("exit_code")
        if exit_code in (0, None):
            continue
        goal_slug = summary_path.parent.name
        stage = str(data.get("stage") or "check")
        reason = str(data.get("exit_reason") or f"exit_{exit_code}")
        sig = str(data.get("last_failure_signature") or "")
        if not sig:
            check_logs = sorted(summary_path.parent.glob(f"{data.get('run_id', '*')}*-check.log"))
            tail = ""
            if check_logs:
                try:
                    tail = check_logs[-1].read_text(encoding="utf-8", errors="replace")[-1500:]
                except OSError:
                    tail = ""
            sig = compute_signature(stage, data.get("check_exit") if isinstance(data.get("check_exit"), int) else 1, tail or reason)
        events.append({
            "source": "loop",
            "lane": f"goal:{goal_slug}",
            "item": f"goal:{goal_slug}",
            "ts": str(data.get("finished_at") or data.get("run_id") or ""),
            "status": "failed",
            "reason": reason,
            "gate": stage,
            "signature": sig,
            "pointer": f"{summary_path.relative_to(root).as_posix()}:1",
            "human_event": "checkpoint" if exit_code == 6 else "",
        })
    return events


def collect_bot_events(bot_state_path: Path | None) -> list[dict[str, Any]]:
    """Read blocked/red-main/breaker items from github-app/bot.py bot-state.json."""
    if not bot_state_path or not bot_state_path.is_file():
        return []
    try:
        state = json.loads(bot_state_path.read_text(encoding="utf-8"))
    except (OSError, ValueError):
        return []
    if not isinstance(state, dict):
        return []
    events: list[dict[str, Any]] = []
    items = state.get("items") or {}
    if isinstance(items, dict):
        for key, rec in sorted(items.items()):
            if not isinstance(rec, dict):
                continue
            status = str(rec.get("status") or "")
            if status not in ("blocked", "merged-red", "merged-reverting", "awaiting-base-ci"):
                continue
            repo = key.split("#", 1)[0]
            err_text = str(rec.get("lastError") or rec.get("workspaceIncomplete") or status)
            sig = str(rec.get("failureSignature") or compute_signature("bot", 1, err_text))
            events.append({
                "source": "bot",
                "lane": f"repo:{repo}",
                "item": key,
                "ts": str(rec.get("updatedAt") or rec.get("at") or ""),
                "status": "failed",
                "reason": status,
                "gate": "pr-conversation",
                "signature": sig,
                "pointer": f"{bot_state_path.name}:{key}",
                "human_event": "human_required" if status == "blocked" else "",
            })
    red_main = state.get("redMain") or {}
    if isinstance(red_main, dict):
        for key, rec in sorted(red_main.items()):
            if not isinstance(rec, dict):
                continue
            failing = ",".join(rec.get("failing") or ["base_ci"])
            events.append({
                "source": "bot",
                "lane": f"repo:{key.split(':', 1)[0]}",
                "item": key,
                "ts": str(rec.get("since") or ""),
                "status": "failed",
                "reason": "red-main",
                "gate": failing,
                "signature": compute_signature("red-main", 1, failing),
                "pointer": f"{bot_state_path.name}:redMain:{key}",
                "human_event": "",
            })
    return events


def collect_studio_events(studio_db_path: Path | None, limit: int = 500) -> list[dict[str, Any]]:
    """Read failed gate verdicts and runs from dmb-studio's SQLite store."""
    if not studio_db_path or not studio_db_path.is_file():
        return []
    events: list[dict[str, Any]] = []
    try:
        conn = sqlite3.connect(f"file:{studio_db_path}?mode=ro", uri=True)
        conn.row_factory = sqlite3.Row
    except sqlite3.Error:
        return []
    try:
        tables = {r[0] for r in conn.execute("SELECT name FROM sqlite_master WHERE type='table'")}
        if "gate_verdicts" in tables:
            rows = conn.execute(
                "SELECT id, run_id, thread_id, gate_name, exit_code, fingerprint, output, created_at "
                "FROM gate_verdicts WHERE ok = 0 ORDER BY id DESC LIMIT ?",
                (limit,),
            ).fetchall()
            for r in rows:
                gate = str(r["gate_name"] or "gate")
                fp = str(r["fingerprint"] or "")
                sig = fp if fp else compute_signature(gate, r["exit_code"], str(r["output"] or ""))
                events.append({
                    "source": "studio",
                    "lane": f"thread:{r['thread_id']}",
                    "item": str(r["run_id"] or r["thread_id"]),
                    "ts": str(r["created_at"] or ""),
                    "status": "failed",
                    "reason": f"gate_failed:{gate}",
                    "gate": gate,
                    "signature": sig,
                    "pointer": f"{studio_db_path.name}:gate_verdict:{r['id']}",
                    "human_event": "",
                })
    except sqlite3.Error:
        return events
    finally:
        conn.close()
    return events


def cluster_failures(
    events: list[dict[str, Any]],
    *,
    sample_limit: int = DEFAULT_SAMPLE_LIMIT,
    min_count: int = 1,
) -> dict[str, list[dict[str, Any]]]:
    """Cluster failure events along 4 dimensions: signature, reason, gate, human."""
    dimensions = (
        ("signature", lambda e: str(e.get("signature") or "")),
        ("reason", lambda e: str(e.get("reason") or "")),
        ("gate", lambda e: str(e.get("gate") or "")),
        ("human", lambda e: str(e.get("human_event") or "")),
    )
    result: dict[str, list[dict[str, Any]]] = {}
    for dim, key_fn in dimensions:
        groups: dict[str, list[dict[str, Any]]] = {}
        for ev in events:
            k = key_fn(ev).strip()
            if not k:
                continue
            groups.setdefault(k, []).append(ev)
        clusters: list[dict[str, Any]] = []
        for k, grp in groups.items():
            if len(grp) < min_count:
                continue
            ordered = sorted(grp, key=lambda e: (str(e.get("ts") or ""), str(e.get("pointer") or "")))
            items = sorted({str(e.get("item") or "") for e in grp if e.get("item")})
            gates = sorted({str(e.get("gate") or "") for e in grp if e.get("gate")})
            ladder = recommend_enforcement_rung(dim, k, " ".join(gates))
            clusters.append({
                "dimension": dim,
                "key": k,
                "count": len(grp),
                "items": items,
                "gates": gates,
                "first_seen": str(ordered[0].get("ts") or ""),
                "last_seen": str(ordered[-1].get("ts") or ""),
                "samples": [str(e.get("pointer") or "") for e in ordered[:sample_limit]],
                "enforcement": ladder,
            })
        clusters.sort(key=lambda c: (-c["count"], -len(c["items"]), c["key"]))
        result[dim] = clusters
    return result


def evaluate_circuit_breaker(
    events: list[dict[str, Any]],
    *,
    threshold: int = DEFAULT_BREAKER_THRESHOLD,
) -> dict[str, dict[str, Any]]:
    """Compute per-lane consecutive identical-signature circuit breaker status.

    A green/passed event resets the streak; a different signature resets streak to 1;
    reaching `threshold` pauses further claiming on that lane.
    """
    lanes: dict[str, dict[str, Any]] = {}
    if threshold <= 0:
        return lanes
    ordered = sorted(events, key=lambda e: (str(e.get("ts") or ""), str(e.get("pointer") or "")))
    for ev in ordered:
        lane = str(ev.get("lane") or "default")
        st = lanes.setdefault(lane, {"lane": lane, "signature": "", "streak": 0, "paused": False, "last_item": ""})
        if ev.get("status") in ("passed", "success", "merged"):
            st["signature"] = ""
            st["streak"] = 0
            st["paused"] = False
            st["last_item"] = str(ev.get("item") or "")
            continue
        sig = str(ev.get("signature") or "").strip()
        if not sig:
            st["signature"] = ""
            st["streak"] = 0
            continue
        if st["signature"] == sig:
            st["streak"] += 1
        else:
            st["signature"] = sig
            st["streak"] = 1
        st["last_item"] = str(ev.get("item") or "")
        if st["streak"] >= threshold:
            st["paused"] = True
    return lanes


def build_sim_proposal_hints(clusters: dict[str, list[dict[str, Any]]], *, min_count: int = 2) -> list[dict[str, Any]]:
    """Generate SIM proposal scaffolds for recurring failure clusters so prose rules move up the ladder."""
    hints: list[dict[str, Any]] = []
    for c in clusters.get("signature", []):
        if c["count"] < min_count:
            continue
        rung = c["enforcement"]["rung"]
        gates = ", ".join(c["gates"]) or "unknown"
        hints.append({
            "signature": c["key"],
            "count": c["count"],
            "rung": rung,
            "root_cause": f"Recurring failure signature {c['key']} ({c['count']}x across {gates})",
            "suggested_action": c["enforcement"]["action"],
            "samples": c["samples"],
        })
    return hints[:10]


def harvest_all(
    root: Path,
    *,
    bot_state: Path | None = None,
    studio_db: Path | None = None,
    min_count: int = 1,
    threshold: int = DEFAULT_BREAKER_THRESHOLD,
) -> dict[str, Any]:
    events = (
        collect_loop_events(root)
        + collect_bot_events(bot_state)
        + collect_studio_events(studio_db)
    )
    clusters = cluster_failures(events, min_count=min_count)
    breakers = evaluate_circuit_breaker(events, threshold=threshold)
    paused_lanes = [lane for lane, st in sorted(breakers.items()) if st["paused"]]
    return {
        "total_events": len(events),
        "paused_lanes": paused_lanes,
        "breakers": breakers,
        "clusters": clusters,
        "sim_hints": build_sim_proposal_hints(clusters, min_count=max(2, min_count)),
    }


def main(argv: list[str] | None = None) -> int:
    parser = argparse.ArgumentParser(description="Harvest failure clusters and evaluate lane circuit breakers.")
    sub = parser.add_subparsers(dest="cmd", required=True)

    for name in ("harvest", "breaker"):
        p = sub.add_parser(name)
        p.add_argument("--root", default=".")
        p.add_argument("--bot-state", default="")
        p.add_argument("--studio-db", default="")
        p.add_argument("--min-count", type=int, default=1)
        p.add_argument("--threshold", type=int, default=DEFAULT_BREAKER_THRESHOLD)
        p.add_argument("--json", action="store_true")

    args = parser.parse_args(argv)
    root = Path(args.root).resolve()
    bot_state = Path(args.bot_state).resolve() if args.bot_state else None
    studio_db = Path(args.studio_db).resolve() if args.studio_db else (root / ".deepmodebot" / "studio.db")
    report = harvest_all(
        root,
        bot_state=bot_state,
        studio_db=studio_db if studio_db.is_file() else None,
        min_count=args.min_count,
        threshold=args.threshold,
    )
    if args.cmd == "breaker":
        out = {"paused_lanes": report["paused_lanes"], "breakers": report["breakers"]}
        print(json.dumps(out, indent=2) if args.json else f"paused_lanes={len(out['paused_lanes'])}")
        return 1 if out["paused_lanes"] else 0

    if args.json:
        print(json.dumps(report, indent=2))
    else:
        print(f"harvested {report['total_events']} failure event(s); paused lanes: {len(report['paused_lanes'])}")
        for c in report["clusters"].get("signature", [])[:10]:
            print(f"  [{c['count']}x] {c['key']} ({', '.join(c['gates'])}) -> {c['enforcement']['rung']}")
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
