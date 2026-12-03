#!/usr/bin/env python3
"""Monotonic resumable run state persisted in a bot-owned PR comment.

Enforces:
- Exact bot/user author identity verification (fails closed when identity is unavailable).
- Exact work-key match, strict allow-list schema validation, and SHA-256 integrity digest.
- Monotonic counter reconciliation (`max`) and ID/round union so switching hosts or
  ephemeral containers can never reset rework caps or replay handled feedback.
- Secret redaction and automatic history halving under GitHub's 60,000-char comment cap.
"""

from __future__ import annotations

import base64
import hashlib
import json
import re
import sys
from typing import Any

sys.dont_write_bytecode = True

STATE_VERSION = 1
MAX_COMMENT_CHARS = 60_000
MAX_HANDLED_IDS = 200
MAX_ROUNDS = 50
HEADER_RE = re.compile(r"<!--\s*deepmodebot:run-state\s+v(\d+)\s+key:([^\s>]+)\s*-->")
DATA_RE = re.compile(r"<!--\s*deepmodebot:run-state-data\s+([A-Za-z0-9+/=]+)\s+sha256:([0-9a-f]{64})\s*-->")
SECRET_RE = re.compile(
    r"(?:gh[pousr]_[A-Za-z0-9_]{20,}|github_pat_[A-Za-z0-9_]{20,}|sk-[A-Za-z0-9_-]{16,}|"
    r"AIza[0-9A-Za-z_-]{20,}|xox[baprs]-[A-Za-z0-9-]{16,}|Bearer\s+[A-Za-z0-9._-]{20,})"
)

ALLOWED_FIELDS = frozenset({
    "version",
    "key",
    "pr_number",
    "status",
    "head_sha",
    "spec_sha256",
    "rounds_used",
    "panel_attempts",
    "sync_rounds",
    "handled_comment_ids",
    "handled_review_ids",
    "rounds",
    "updated_at",
})


def redact_secrets(text: str) -> str:
    return SECRET_RE.sub("<redacted>", str(text or ""))


def _clean_str_list(items: Any, limit: int) -> list[str]:
    if not isinstance(items, list):
        return []
    seen: set[str] = set()
    out: list[str] = []
    for raw in items:
        val = redact_secrets(str(raw).strip())
        if val and val not in seen:
            seen.add(val)
            out.append(val)
    return out[-limit:]


def _clean_rounds(items: Any, limit: int) -> list[dict[str, str]]:
    if not isinstance(items, list):
        return []
    dedup: dict[tuple[str, str, str], dict[str, str]] = {}
    for raw in items:
        if not isinstance(raw, dict):
            continue
        kind = redact_secrets(str(raw.get("kind") or "").strip())[:40]
        rid = redact_secrets(str(raw.get("id") or "").strip())[:80]
        head_sha = redact_secrets(str(raw.get("head_sha") or "").strip())[:40]
        ts = redact_secrets(str(raw.get("ts") or "").strip())[:40]
        outcome = redact_secrets(str(raw.get("outcome") or "").strip())[:60]
        if not (kind or rid):
            continue
        dedup[(kind, rid, head_sha)] = {
            "kind": kind,
            "id": rid,
            "head_sha": head_sha,
            "ts": ts,
            "outcome": outcome,
        }
    ordered = sorted(dedup.values(), key=lambda r: (r["ts"], r["kind"], r["id"], r["head_sha"]))
    return ordered[-limit:]


def sanitize_state(raw: dict[str, Any], key: str) -> dict[str, Any]:
    """Rebuild state from an explicit allow-list with secret redaction and bounded history."""
    if not isinstance(raw, dict):
        raise ValueError("state must be a JSON object")
    pr_num = int(raw.get("pr_number") or 0)
    return {
        "version": STATE_VERSION,
        "key": redact_secrets(str(raw.get("key") or key).strip()),
        "pr_number": max(0, pr_num),
        "status": redact_secrets(str(raw.get("status") or "").strip())[:60],
        "head_sha": redact_secrets(str(raw.get("head_sha") or "").strip())[:40],
        "spec_sha256": redact_secrets(str(raw.get("spec_sha256") or "").strip())[:64],
        "rounds_used": max(0, int(raw.get("rounds_used") or 0)),
        "panel_attempts": max(0, int(raw.get("panel_attempts") or 0)),
        "sync_rounds": max(0, int(raw.get("sync_rounds") or 0)),
        "handled_comment_ids": _clean_str_list(raw.get("handled_comment_ids"), MAX_HANDLED_IDS),
        "handled_review_ids": _clean_str_list(raw.get("handled_review_ids"), MAX_HANDLED_IDS),
        "rounds": _clean_rounds(raw.get("rounds"), MAX_ROUNDS),
        "updated_at": redact_secrets(str(raw.get("updated_at") or "").strip())[:40],
    }


def _validate_decoded(payload: Any, expected_key: str) -> dict[str, Any]:
    if not isinstance(payload, dict):
        raise ValueError("not an object")
    extra = set(payload.keys()) - ALLOWED_FIELDS
    if extra:
        raise ValueError(f"unexpected keys: {sorted(extra)}")
    if payload.get("version") != STATE_VERSION:
        raise ValueError(f"unsupported version: {payload.get('version')!r}")
    if str(payload.get("key") or "") != expected_key:
        raise ValueError("key mismatch inside payload")
    for int_field in ("pr_number", "rounds_used", "panel_attempts", "sync_rounds"):
        val = payload.get(int_field, 0)
        if isinstance(val, bool) or not isinstance(val, int) or val < 0:
            raise ValueError(f"invalid {int_field}")
    return sanitize_state(payload, expected_key)


def encode_run_state_comment(state: dict[str, Any], key: str, *, rounds_cap: int | None = None) -> str:
    """Encode a sanitized run state into a PR comment body, halving history if > 60,000 chars."""
    clean = sanitize_state(state, key)
    clean["key"] = key

    def _render(obj: dict[str, Any]) -> str:
        raw_bytes = json.dumps(obj, separators=(",", ":"), sort_keys=True).encode("utf-8")
        digest = hashlib.sha256(raw_bytes).hexdigest()
        b64 = base64.b64encode(raw_bytes).decode("ascii")
        cap_part = f"/{rounds_cap}" if rounds_cap is not None else ""
        head_short = (obj["head_sha"] or "none")[:7]
        summary = (
            f"_deepmodebot run state (status: `{obj['status'] or 'active'}`, "
            f"rounds: `{obj['rounds_used']}{cap_part}`, panel: `{obj['panel_attempts']}`, head: `{head_short}`)_"
        )
        return (
            f"<!-- deepmodebot:run-state v{STATE_VERSION} key:{key} -->\n"
            f"{summary}\n"
            f"<!-- deepmodebot:run-state-data {b64} sha256:{digest} -->"
        )

    body = _render(clean)
    while len(body) > MAX_COMMENT_CHARS and (
        clean["rounds"] or clean["handled_comment_ids"] or clean["handled_review_ids"]
    ):
        clean["rounds"] = clean["rounds"][len(clean["rounds"]) // 2 + 1 :] if clean["rounds"] else []
        clean["handled_comment_ids"] = (
            clean["handled_comment_ids"][len(clean["handled_comment_ids"]) // 2 + 1 :]
            if clean["handled_comment_ids"]
            else []
        )
        clean["handled_review_ids"] = (
            clean["handled_review_ids"][len(clean["handled_review_ids"]) // 2 + 1 :]
            if clean["handled_review_ids"]
            else []
        )
        body = _render(clean)
    return body


def _author_matches(comment: dict[str, Any], expected_login: str | None, expected_author_id: int | str | None) -> bool:
    author = comment.get("user") or comment.get("author") or {}
    if not isinstance(author, dict):
        return False
    if expected_author_id is not None and author.get("id") is not None:
        return str(author.get("id")) == str(expected_author_id)
    if expected_login:
        login = str(author.get("login") or "").strip().lower()
        want = expected_login.strip().lower()
        if not login or not want:
            return False
        if login == want:
            return True
        # GraphQL strips "[bot]" on Bot actors while REST includes it; match strictly when typename confirms Bot.
        if author.get("__typename") == "Bot" and f"{login}[bot]" == want:
            return True
        if want.endswith("[bot]") and login == want[:-5] and author.get("__typename") == "Bot":
            return True
    return False


def parse_trusted_run_state(
    comments: list[dict[str, Any]],
    expected_key: str,
    *,
    expected_login: str | None = None,
    expected_author_id: int | str | None = None,
) -> tuple[dict[str, Any] | None, int | str | None, list[dict[str, Any]]]:
    """Find the lowest-id trusted run-state comment matching identity, key, digest, and schema.

    Returns (state_or_None, comment_id_or_None, ignored_records).
    Fails closed if neither expected_login nor expected_author_id is provided.
    """
    ignored: list[dict[str, Any]] = []
    if not expected_login and expected_author_id is None:
        for c in comments or []:
            body = str(c.get("body") or "")
            if HEADER_RE.search(body):
                ignored.append({"comment_id": c.get("id"), "reason": "identity_unavailable"})
        return None, None, ignored

    trusted: list[tuple[tuple[int, str], dict[str, Any], int | str | None]] = []
    for idx, c in enumerate(comments or []):
        body = str(c.get("body") or "")
        hm = HEADER_RE.search(body)
        if not hm:
            continue
        cid = c.get("id")
        if not _author_matches(c, expected_login, expected_author_id):
            ignored.append({"comment_id": cid, "reason": "untrusted_author"})
            continue
        version_str, key = hm.group(1), hm.group(2)
        if version_str != str(STATE_VERSION):
            ignored.append({"comment_id": cid, "reason": "malformed"})
            continue
        if key != expected_key:
            ignored.append({"comment_id": cid, "reason": "key_mismatch"})
            continue
        dm = DATA_RE.search(body)
        if not dm:
            ignored.append({"comment_id": cid, "reason": "malformed"})
            continue
        b64_payload, claimed_sha = dm.group(1), dm.group(2)
        try:
            raw_bytes = base64.b64decode(b64_payload, validate=True)
        except Exception:
            ignored.append({"comment_id": cid, "reason": "malformed"})
            continue
        actual_sha = hashlib.sha256(raw_bytes).hexdigest()
        if actual_sha != claimed_sha:
            ignored.append({"comment_id": cid, "reason": "digest_mismatch"})
            continue
        try:
            decoded = json.loads(raw_bytes.decode("utf-8"))
            validated = _validate_decoded(decoded, expected_key)
        except Exception:
            ignored.append({"comment_id": cid, "reason": "malformed"})
            continue
        sort_key = (int(cid), "") if isinstance(cid, int) else (idx, str(cid or ""))
        trusted.append((sort_key, validated, cid))

    if not trusted:
        return None, None, ignored
    trusted.sort(key=lambda item: item[0])
    _, best_state, best_id = trusted[0]
    return best_state, best_id, ignored


def reconcile_run_state(local: dict[str, Any] | None, remote: dict[str, Any] | None, key: str) -> dict[str, Any]:
    """Monotonically merge local and PR-comment run states (counters only ever rise)."""
    if not local and not remote:
        return sanitize_state({"key": key}, key)
    if not local:
        return sanitize_state(remote, key)
    if not remote:
        return sanitize_state(local, key)

    loc = sanitize_state(local, key)
    rem = sanitize_state(remote, key)
    newer = rem if rem["updated_at"] > loc["updated_at"] else loc
    return {
        "version": STATE_VERSION,
        "key": key,
        "pr_number": max(loc["pr_number"], rem["pr_number"]),
        "status": newer["status"] or loc["status"] or rem["status"],
        "head_sha": newer["head_sha"] or loc["head_sha"] or rem["head_sha"],
        "spec_sha256": newer["spec_sha256"] or loc["spec_sha256"] or rem["spec_sha256"],
        "rounds_used": max(loc["rounds_used"], rem["rounds_used"]),
        "panel_attempts": max(loc["panel_attempts"], rem["panel_attempts"]),
        "sync_rounds": max(loc["sync_rounds"], rem["sync_rounds"]),
        "handled_comment_ids": _clean_str_list(
            loc["handled_comment_ids"] + rem["handled_comment_ids"], MAX_HANDLED_IDS
        ),
        "handled_review_ids": _clean_str_list(
            loc["handled_review_ids"] + rem["handled_review_ids"], MAX_HANDLED_IDS
        ),
        "rounds": _clean_rounds(loc["rounds"] + rem["rounds"], MAX_ROUNDS),
        "updated_at": max(loc["updated_at"], rem["updated_at"]),
    }
