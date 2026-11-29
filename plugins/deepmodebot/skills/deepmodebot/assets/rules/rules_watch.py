#!/usr/bin/env python3
"""Tell the owner when agent rules changed without their approval.

    python -B rules_watch.py check [--cwd DIR] [--notify toast,orca] [--format text|json|claude|omp|agy]
    python -B rules_watch.py blocked --reason TEXT [--cwd DIR]

Sources: the user rule ledger (~/.deepmodebot/rules, `deepmodebot rules init --user`), every repo registered by
`deepmodebot rules init`, and the repo holding --cwd. A change is any rule file that is new, changed or removed
against the owner-signed ledger, plus agent proposals waiting for a decision.

Channels:
- `--format claude|omp|agy` prints the notice for a harness session-start hook (Claude Code SessionStart,
  omp session_start, Antigravity PreInvocation); `text` and `json` are for people and scripts.
- `--notify toast` shows a desktop notification (Windows toast, macOS osascript, Linux notify-send), again only when
  the set of changes differs from the last toast or a day has passed. `--notify orca` puts the notice in the Orca
  workspace comment and marks the workspace unread; it clears that comment once nothing is pending.
- `blocked` is the hook helper for a denied rule write: it toasts at once and logs the attempt.
Every notice and block is appended to ~/.deepmodebot/rules-watch.log. DEEPMODEBOT_NOTIFY_SINK=<file> writes each
toast and Orca update to that file as a JSON line instead of the OS and Orca (tests).
"""

from __future__ import annotations

import argparse
import hashlib
import importlib.util
import json
import os
import shutil
import subprocess
import sys
import time
from pathlib import Path

sys.dont_write_bytecode = True

HERE = Path(__file__).resolve().parent
NO_WINDOW = getattr(subprocess, "CREATE_NO_WINDOW", 0)
ORCA_PREFIX = "⚠ deepmodebot rules:"
TOAST_REPEAT_SECONDS = 24 * 3600
BLOCK_REPEAT_SECONDS = 60
SHOWN_ITEMS = 6
WIN_TOAST_APP = r"{1AC14E77-02E7-4E5D-B744-2EB1AE5198B7}\WindowsPowerShell\v1.0\powershell.exe"
WIN_TOAST_SCRIPT = r"""
$ErrorActionPreference = 'Stop'
[Windows.UI.Notifications.ToastNotificationManager, Windows.UI.Notifications, ContentType = WindowsRuntime] > $null
[Windows.Data.Xml.Dom.XmlDocument, Windows.Data.Xml.Dom.XmlDocument, ContentType = WindowsRuntime] > $null
$t = [Security.SecurityElement]::Escape($env:DMB_TOAST_TITLE)
$b = [Security.SecurityElement]::Escape($env:DMB_TOAST_BODY)
$x = New-Object Windows.Data.Xml.Dom.XmlDocument
$x.LoadXml("<toast><visual><binding template='ToastGeneric'><text>$t</text><text>$b</text></binding></visual></toast>")
[Windows.UI.Notifications.ToastNotificationManager]::CreateToastNotifier($env:DMB_TOAST_APP).Show(
  [Windows.UI.Notifications.ToastNotification]::new($x))
"""


def _ledger():
    mod = sys.modules.get("dmb_rule_ledger")
    if mod is None:
        spec = importlib.util.spec_from_file_location("dmb_rule_ledger", HERE / "rule_ledger.py")
        mod = importlib.util.module_from_spec(spec)
        sys.modules[spec.name] = mod
        spec.loader.exec_module(mod)
    return mod


def _state_dir() -> Path:
    return _ledger().user_home() / ".deepmodebot"


def _log(event: str, **fields) -> None:
    entry = {"at": time.strftime("%Y-%m-%dT%H:%M:%SZ", time.gmtime()), "event": event, **fields}
    try:
        _state_dir().mkdir(parents=True, exist_ok=True)
        with open(_state_dir() / "rules-watch.log", "a", encoding="utf-8") as handle:
            handle.write(json.dumps(entry, ensure_ascii=False) + "\n")
    except OSError:
        pass


def _load_json(path: Path) -> dict:
    try:
        data = json.loads(path.read_text(encoding="utf-8"))
    except (OSError, ValueError):
        return {}
    return data if isinstance(data, dict) else {}


def _save_json(path: Path, data: dict) -> None:
    try:
        path.parent.mkdir(parents=True, exist_ok=True)
        tmp = path.with_name(f".{path.name}.{os.getpid()}.tmp")
        tmp.write_text(json.dumps(data, ensure_ascii=False), encoding="utf-8")
        os.replace(tmp, path)
    except OSError:
        pass


def _file_sha(path: Path, cache: dict, rel: str) -> str | None:
    """SHA-256 the way the ledger hashes a rule (link text for symlinks, CRLF as LF), cached by size and mtime."""
    rl = _ledger()
    try:
        st = os.lstat(path)
    except OSError:
        return None
    key = [st.st_size, st.st_mtime_ns]
    hit = cache.get(rel)
    if isinstance(hit, list) and len(hit) == 3 and hit[:2] == key:
        return hit[2]
    try:
        if path.is_symlink():
            data = os.readlink(path).encode("utf-8", "surrogateescape")
        elif path.is_file():
            data = rl._eol(path.read_bytes())
        else:
            return None
    except OSError:
        return None
    sha = rl._sha(data)
    cache[rel] = key + [sha]
    return sha


def _user_entry() -> dict:
    """Pending user-level rule changes. Only approved files are hashed (through a size/mtime cache); a file the
    owner never approved is pending whatever its content, so its size and mtime stand in for the hash."""
    rl = _ledger()
    home = rl.user_home()
    entry = {"scope": "user", "root": str(home), "label": "~", "changes": [], "problem": "", "initialized": False,
             "files": 0}
    src = rl.Source(home)
    raw = src.read(rl.LEDGER_REL)
    if raw is None:
        entry["files"] = len(rl.rule_files(src))
        return entry
    entry["initialized"] = True
    try:
        ledger = rl.parse_ledger(raw)
    except rl.RuleError as exc:
        entry["problem"] = str(exc)
        return entry
    if not rl.signature_ok(ledger):
        entry["problem"] = "the user rule ledger was edited without the owner passphrase (bad signature)"
        return entry
    cache_path = home / rl.STORE_REL / "hash-cache.json"
    cache = _load_json(cache_path)
    approved = ledger["approved"]
    present = set()
    for rel in rl.rule_files(src):
        path = home / rel
        if rel in approved:
            sha = _file_sha(path, cache, rel)
            if sha is not None:
                present.add(rel)
                if sha != approved[rel]:
                    entry["changes"].append({"kind": "changed", "item": rel, "sha": sha})
            continue
        try:
            st = os.lstat(path)
        except OSError:
            continue
        present.add(rel)
        entry["changes"].append({"kind": "new", "item": rel, "sha": f"{st.st_size}:{st.st_mtime_ns}"})
    _save_json(cache_path, {rel: v for rel, v in cache.items() if rel in approved})
    for rel in sorted(set(approved) - present):
        entry["changes"].append({"kind": "removed", "item": rel, "sha": ""})
    entry["changes"].sort(key=lambda c: (c["item"], c["kind"]))
    for prop in rl.load_proposals(home):
        entry["changes"].append({"kind": "proposal", "item": prop["item"], "sha": str(prop.get("id", ""))})
    return entry


def _repo_entry(root: Path) -> dict | None:
    rl = _ledger()
    try:
        st = rl.status(root)
    except (rl.RuleError, OSError, ValueError):
        return None
    if not st.get("enabled"):
        return None
    changes = [{"kind": row["state"], "item": row["item"], "sha": ",".join(row.get("ids") or [])}
               for row in st.get("items", []) if row.get("state") != "approved"]
    changes += [{"kind": "proposal", "item": p["item"], "sha": str(p.get("id", ""))} for p in st.get("proposals", [])]
    return {"scope": "repo", "root": str(root), "label": str(root), "changes": changes,
            "problem": st.get("problem") or "", "initialized": True, "files": len(st.get("items", []))}


def collect(cwd: str | None = None) -> list[dict]:
    rl = _ledger()
    entries = [_user_entry()]
    roots = {os.path.normcase(str(p)): p for p in rl.registered_repos()}
    if cwd:
        here = rl.project_root(cwd)
        if not rl.is_user_root(here) and rl.ledger_enabled(here):
            roots.setdefault(os.path.normcase(str(here)), here)
    for root in roots.values():
        if Path(root).is_dir():
            entry = _repo_entry(Path(root))
            if entry:
                entries.append(entry)
    return entries


def _shown(entry: dict, change: dict) -> str:
    return f"~/{change['item']}" if entry["scope"] == "user" else f"{entry['label']}: {change['item']}"


def summary(entries: list[dict]) -> dict:
    """Notice text for people (message), for the agent (agent_note), a one-line status, and a change fingerprint."""
    changes = [(e, c) for e in entries for c in e["changes"]]
    problems = [e for e in entries if e["problem"]]
    uninit = next((e for e in entries if e["scope"] == "user" and not e["initialized"]), None)
    lines, review = [], []
    if changes:
        lines.append(f"{len(changes)} agent rule change(s) you have not approved:")
        lines += [f"  {c['kind']:8} {_shown(e, c)}" for e, c in changes[:SHOWN_ITEMS]]
        if len(changes) > SHOWN_ITEMS:
            lines.append(f"  ... and {len(changes) - SHOWN_ITEMS} more")
        if any(e["scope"] == "user" for e, _ in changes):
            review.append("deepmodebot rules review --user")
        review += [f"deepmodebot rules review --root \"{e['root']}\"" for e in entries if e["scope"] == "repo" and e["changes"]]
    for e in problems:
        lines.append(f"Rule ledger problem in {e['label']}: {e['problem']}")
    if uninit is not None:
        lines.append(f"Your {uninit['files']} user-level agent rules (~/.omp, ~/.claude, ~/.codex, ~/.gemini, ~/.agents) are "
                     "not under review yet, so changes to them go unnoticed.")
        review.append("deepmodebot rules init --user")
    if not lines:
        return {"pending": 0, "message": "", "agent_note": "", "status": "", "fingerprint": ""}
    message = "deepmodebot: " + "\n".join(lines)
    if review:
        message += "\nIn your own terminal: " + " ; ".join(dict.fromkeys(review))
    count = len(changes)
    status = (f"⚠ {count} unapproved agent rule change(s)" if count else
              "⚠ agent rule ledger problem" if problems else "⚠ user agent rules not reviewed")
    agent_note = (message + "\nAgents never change agent rule files themselves. Tell the user about this notice, and "
                  "propose rule changes with `rule_ledger.py propose` instead of writing them.")
    blob = "\n".join(sorted(f"{e['root']}|{c['kind']}|{c['item']}|{c['sha']}" for e, c in changes)
                     + [f"problem|{e['root']}|{e['problem']}" for e in problems]
                     + (["uninitialized"] if uninit is not None else []))
    return {"pending": count, "message": message, "agent_note": agent_note, "status": status,
            "fingerprint": hashlib.sha256(blob.encode("utf-8")).hexdigest()}


def _sink(kind: str, **fields) -> bool:
    path = os.environ.get("DEEPMODEBOT_NOTIFY_SINK")
    if not path:
        return False
    with open(path, "a", encoding="utf-8") as handle:
        handle.write(json.dumps({"channel": kind, **fields}, ensure_ascii=False) + "\n")
    return True


def toast(title: str, body: str, *, wait: bool = True) -> bool:
    if _sink("toast", title=title, body=body):
        return True
    body = body[:400]
    if sys.platform == "win32":
        exe = shutil.which("powershell.exe") or shutil.which("powershell")
        if not exe:
            return False
        cmd = [exe, "-NoProfile", "-NonInteractive", "-WindowStyle", "Hidden", "-Command", WIN_TOAST_SCRIPT]
        env = {**os.environ, "DMB_TOAST_TITLE": title, "DMB_TOAST_BODY": body, "DMB_TOAST_APP": WIN_TOAST_APP}
    elif sys.platform == "darwin":
        cmd = ["osascript", "-e", "on run argv\ndisplay notification (item 2 of argv) with title (item 1 of argv)\nend run",
               title, body]
        env = None
    elif shutil.which("notify-send"):
        cmd, env = ["notify-send", title, body], None
    else:
        return False
    try:
        if wait:
            return subprocess.run(cmd, env=env, capture_output=True, timeout=30, creationflags=NO_WINDOW).returncode == 0
        subprocess.Popen(cmd, env=env, stdin=subprocess.DEVNULL, stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL,
                         creationflags=NO_WINDOW)
        return True
    except (OSError, subprocess.SubprocessError):
        return False


def _orca(*args: str) -> dict | None:
    exe = shutil.which("orca")
    if not exe:
        return None
    try:
        out = subprocess.run([exe, *args, "--json"], capture_output=True, text=True, encoding="utf-8", errors="replace",
                             timeout=30, creationflags=NO_WINDOW)
    except (OSError, subprocess.SubprocessError):
        return None
    try:
        data = json.loads(out.stdout)
    except ValueError:
        return None
    return data if isinstance(data, dict) else None


def _orca_worktrees() -> list[dict]:
    data = _orca("worktree", "list") or {}
    result = data.get("result", data)
    rows = result.get("worktrees") if isinstance(result, dict) else result
    return [w for w in rows or [] if isinstance(w, dict) and w.get("path") and not w.get("isArchived")]


def _same(a: str, b: str) -> bool:
    return os.path.normcase(os.path.abspath(a)) == os.path.normcase(os.path.abspath(b))


def _inside(path: str, root: str) -> bool:
    try:
        return os.path.commonpath([os.path.normcase(os.path.abspath(path)), os.path.normcase(os.path.abspath(root))]) \
            == os.path.normcase(os.path.abspath(root))
    except ValueError:
        return False


def orca_notify(entries: list[dict], notice: dict, cwd: str | None, fresh: bool) -> list[str]:
    """Comment on the Orca workspaces the changes belong to (marked unread when the change set is new); clear our
    comment where nothing is pending. Comments someone else wrote are left alone."""
    short = notice["status"].lstrip("⚠ ").strip()
    comment = f"{ORCA_PREFIX} {short}. Run `deepmodebot rules review --user` (or in the repo) to decide." if notice["message"] else ""
    if os.environ.get("DEEPMODEBOT_NOTIFY_SINK"):
        _sink("orca", comment=comment, cwd=cwd or "", unread=fresh and bool(comment))
        return []
    rows = _orca_worktrees()
    targets: set[str] = set()
    if notice["message"]:
        for e in entries:
            if not (e["changes"] or e["problem"] or not e["initialized"]):
                continue
            if e["scope"] == "repo":
                targets |= {w["id"] for w in rows if _same(w["path"], e["root"])}
            else:
                here = [w for w in rows if cwd and _inside(cwd, w["path"])]
                latest = sorted(rows, key=lambda w: w.get("lastActivityAt") or 0)[-1:]
                targets |= {w["id"] for w in here or latest}
    marked = []
    for w in rows:
        current = str(w.get("comment") or "")
        ours = current.startswith(ORCA_PREFIX)
        selector = f"id:{w['id']}"
        if w["id"] in targets:
            args = ["worktree", "set", "--worktree", selector]
            if fresh:
                args.append("--unread")
            if (not current or ours) and current != comment:
                args += ["--comment", comment]
            if len(args) > 4:
                _orca(*args)
            marked.append(w["path"])
        elif ours:
            _orca("worktree", "set", "--worktree", selector, "--comment", "")
    return marked


def check(cwd: str | None, channels: set[str]) -> dict:
    entries = collect(cwd)
    notice = summary(entries)
    notice["entries"] = entries
    state_path = _state_dir() / "rules-watch-state.json"
    state = _load_json(state_path)
    fingerprint = notice["fingerprint"]
    if "toast" in channels:
        due = fingerprint and (state.get("fingerprint") != fingerprint
                               or time.time() - float(state.get("toasted_at") or 0) > TOAST_REPEAT_SECONDS)
        if due and toast("deepmodebot: agent rules need your review", notice["message"][len("deepmodebot: "):]):
            state.update(fingerprint=fingerprint, toasted_at=time.time())
            notice["toasted"] = True
        elif not fingerprint:
            state.pop("fingerprint", None)
            state.pop("toasted_at", None)
    if "orca" in channels:
        notice["orca"] = orca_notify(entries, notice, cwd, fresh=state.get("orca_fingerprint") != fingerprint)
        state["orca_fingerprint"] = fingerprint
    if channels:
        _save_json(state_path, state)
    if notice["message"] and channels:
        _log("notice", pending=notice["pending"], fingerprint=notice["fingerprint"], channels=sorted(channels))
    return notice


def notify_blocked(reason: str, cwd: str = "") -> None:
    """A guard denied an agent's rule write: log it and toast the owner (at most once a minute per reason)."""
    _log("blocked", reason=reason, cwd=cwd)
    state_path = _state_dir() / "rules-watch-state.json"
    state = _load_json(state_path)
    key = hashlib.sha256(reason.encode("utf-8")).hexdigest()[:16]
    last = state.get("blocked") if isinstance(state.get("blocked"), dict) else {}
    if time.time() - float(last.get(key) or 0) < BLOCK_REPEAT_SECONDS:
        return
    head = reason.split(". ", 1)[0].replace("deepmodebot rule approval: ", "", 1)
    toast("deepmodebot blocked an agent rule change", head, wait=False)
    last = {k: v for k, v in last.items() if time.time() - float(v) < BLOCK_REPEAT_SECONDS}
    state["blocked"] = {**last, key: time.time()}
    _save_json(state_path, state)


def render(notice: dict, fmt: str) -> str:
    if fmt == "json":
        return json.dumps(notice, indent=2, ensure_ascii=False)
    if not notice["message"]:
        return "" if fmt in ("claude", "agy") else ("{}" if fmt == "omp" else "deepmodebot rules: nothing pending.")
    if fmt == "claude":
        return json.dumps({"systemMessage": notice["message"],
                           "hookSpecificOutput": {"hookEventName": "SessionStart", "additionalContext": notice["agent_note"]}},
                          ensure_ascii=False)
    if fmt == "omp":
        return json.dumps({"message": notice["message"], "status": notice["status"]}, ensure_ascii=False)
    if fmt == "agy":
        return json.dumps({"systemMessage": notice["agent_note"]}, ensure_ascii=False)
    return notice["message"]


def main(argv: list[str] | None = None) -> int:
    p = argparse.ArgumentParser(description="Notify the owner about agent rules changed without approval.")
    sub = p.add_subparsers(dest="cmd", required=True)
    sp = sub.add_parser("check", help="Collect unapproved rule changes and notify.")
    sp.add_argument("--cwd", default=None, help="Also check the repo holding this folder.")
    sp.add_argument("--notify", default="", help="Comma-separated channels: toast, orca.")
    sp.add_argument("--format", default="text", choices=("text", "json", "claude", "omp", "agy"))
    sp = sub.add_parser("blocked", help="Hook helper: a guard denied an agent rule write.")
    sp.add_argument("--reason", required=True)
    sp.add_argument("--cwd", default="")
    args = p.parse_args(argv)
    if args.cmd == "blocked":
        notify_blocked(args.reason, args.cwd)
        return 0
    channels = {c.strip() for c in args.notify.split(",") if c.strip()}
    unknown = channels - {"toast", "orca"}
    if unknown:
        p.error(f"unknown channel(s): {', '.join(sorted(unknown))}")
    out = render(check(args.cwd, channels), args.format)
    if out:
        print(out)
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
