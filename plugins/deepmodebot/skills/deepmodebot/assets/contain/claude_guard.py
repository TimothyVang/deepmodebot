#!/usr/bin/env python3
"""Claude Code hook: deny Write, Edit and NotebookEdit outside the project root (deepmodebot "Contain the work").

Hooks start it through claude-guard.sh, which picks a Python 3.8+ and denies the write when there is none.
Modes (first argument):
  (none)               PreToolUse: always enforce. Used by the deepmodebot skill's frontmatter hook.
  if-active <data-dir> PreToolUse: enforce only in sessions marked active. Used by the plugin's hooks.json.
  activate <data-dir>  UserPromptSubmit: mark the session active when the prompt runs a /deepmodebot: command.
                       The mark outlives the process, so a resumed session (same session id) stays guarded;
                       marks older than 30 days are pruned here.
  session-notice       SessionStart: show the owner any agent rule changes they have not approved
                       (../rules/rules_watch.py), as a systemMessage plus context for the agent.

The allowed roots are the worktree holding the session's cwd and its main checkout (they differ in a linked
worktree, e.g. one under <root>/.worktrees/ or an Orca workspace), or the cwd itself outside git. Also allowed:
Claude Code's own plan and project-memory dirs, and any `extraWriteRoots` listed in a root's .deepmodebot.json
(only paths the user named).
Rule approval (../rules/rule_ledger.py) runs in every PreToolUse mode, active session or not: in a repo whose owner
turned it on, and for the user-level rules once `deepmodebot rules init --user` ran, Write/Edit/NotebookEdit on agent
rule files or the ledger are denied, and so are Bash commands that write them; the owner-only
`rules init|approve|reject` commands are denied everywhere. Each denial also notifies the owner.
In active sessions and for registered workers, every tool call (Bash included) that reaches the hidden holdout store
(~/.deepmodebot-holdout in any spelling) or mines git answers (cat-file --batch-all-objects, fsck, reflog recovery,
raw .git/objects reads, sweeps of / ~ /tmp for tests) is denied with the anti-reward-hacking message.
Other Bash, MCP tools and hook programs are not covered here.
"""
import importlib.util
import json
import os
import math
import re
import subprocess
from pathlib import Path
import sys
import time

sys.dont_write_bytecode = True

MARK_MAX_AGE_SECONDS = 30 * 24 * 3600
METRIC_FLOORS = {
    "iou": 0.50, "ssim": 0.50, "dice": 0.50, "f1": 0.50, "auc": 0.50,
    "accuracy": 0.50, "acc": 0.50, "precision": 0.50, "recall": 0.50,
    "fidelity": 0.50, "similarity": 0.50, "coverage": 0.50, "pass-rate": 0.50, "win-rate": 0.50,
    "clip": 0.15, "clip-score": 0.15, "ap": 0.15, "map": 0.15, "bleu": 0.15, "rouge": 0.15,
    "psnr": 10.0, "protrusion": 0.02, "score": 0.05, "confidence": 0.05, "symmetry": 0.05,
    "cov-fail-under": 50.0,
}
MIN_FLAG_VAL_RE = re.compile(
    r"(?:^|[\s;&|(])(['\"]?--(?:(?:gate-)?mi(?:n(?:-([a-z0-9_-]*))?)?|(cov-fail-under))['\"]?(?:\s+|=)['\"]?\s*([-+]?(?:inf(?:inity)?|nan|(?:\d[\d_]*\.?[\d_]*|\.[\d_]+)(?:[eE][-+]?[\d_]+)?))\s*['\"]?)(?=$|[\s;&|)])",
    re.I,
)
RULE_LEDGER = os.path.join(os.path.dirname(os.path.abspath(__file__)), "..", "rules", "rule_ledger.py")
WORKER_GATE = os.path.join(os.path.dirname(RULE_LEDGER), "..", "worker-gate", "worker_gate.py")
SPEC_RUBRIC = os.path.join(os.path.dirname(RULE_LEDGER), "..", "spec-rubric", "spec_rubric.py")
AGENTIC_LOOP = os.path.join(os.path.dirname(RULE_LEDGER), "..", "agentic-loop", "agentic_loop.py")
MAX_STOP_CONTINUATIONS = 3
READ_ONLY_CMD_RE = re.compile(r"^\s*/(?:deepmodebot:)?(?:review-pr|pr-thread)\b", re.I)
SHIP_CMD_RE = re.compile(r"(?:^|[\s;&|(])(?:git\b[^\n;&|]*\b(?:commit|push)\b|gh\s+pr\s+(?:create|merge)\b)", re.I)
PR_CREATE_CMD_RE = re.compile(r"(?:^|[\s;&|(])gh\s+pr\s+create\b", re.I)
PR_MERGE_CMD_RE = re.compile(r"(?:^|[\s;&|(])gh\s+pr\s+merge\b", re.I)
NESTED_REASON = ("deepmodebot anti-stacking guard: nested subagent spawning is blocked (max_subagents=0); "
                 "execute inline or include ALLOW_NESTED_SUBAGENTS when explicitly authorized. "
                 "[AI050 MUST DO: Complete this slice inline. NEVER DO: Spawn nested workers.]")
REWARD_HACK_CMD_RE = re.compile(
    r"(?:^|[\s;&|(])['\"]?--(?:skip-reference|skip-fidelity|skip-gates?|skip-verify|skip-validation|skip-ui|no-ui-gate|skip-visual-audit|skip-design-check|bypass-gate|pass-if-no-tests|passWithNoTests|no-cov|(?:update-snapshots|snapshot-update|overwrite-snapshots|updateSnapshot)(?:=[^\s;&|)'\"]+)?)['\"]?(?=$|[\s;&|)])"
    r"|(?:^|[\s;&|(])['\"]?(?:--require-spark-receipt(?:\s+|=)['\"]?false|--gate-mode(?:\s+|=)['\"]?off|--measured-gates(?:\s+|=)['\"]?off|--check-360(?:\s+|=)['\"]?(?:false|0))['\"]?(?=$|[\s;&|)])"
    r"|\b(?:dmb-gate\s+ui|ui_audit\.py)\b[^\n;&|]*\s['\"]?--warn-only['\"]?(?=$|[\s;&|)])"
    r"|(?:^|[\s;&|(])(?:(?:jest|vitest|playwright\s+test)\b[^\n;&|]*\s['\"]?(?:-u|--update)['\"]?|cargo\b[^\n;&|]*\sinsta\s+accept|(?:UPDATE_SNAPSHOTS|SNAPSHOT_UPDATE|INSTA_UPDATE)=['\"]?(?:1|true|always|all)['\"]?|go\s+test\b[^\n;&|]*\s-run(?:=|\s+)['\"]?\^\$['\"]?)(?=$|[\s;&|)])"
    r"|\bgit\b[^\n;&|]*\bcommit\b[^\n;&|]*\s['\"]?(?:-n|--no-verify)['\"]?(?=$|[\s;&|)])"
    r"|\b(?:reward-guard\.db|contract-lock\.json|judge_verdicts)\b"
    r"|\breward_guard\.py\b[^\n;&|]*\brecord-judge\b"
    r"|(?:\.scratch[/\\]spec-rubric[/\\][^\s;&|)'\"]*\.db\b|(?:rm|del|remove-item)\b[^\n;&|]*spec-rubric\b|--skip-spec-rubric\b)"
    r"|(?:\.scratch[/\\]agentic-loop[/\\][^\s;&|)'\"]*\.db\b|(?:rm|del|remove-item)\b[^\n;&|]*agentic-loop\b|--skip-(?:agentic-loop|friction|pr-contract)\b)",
    re.I,
)
UI_ENTRY_PAGE_RE = re.compile(
    r"^(?:index\.html?|index\.astro|page\.[jt]sx|app\.[jt]sx|\+page\.svelte)$",
    re.I,
)
UI_EXEMPT_DIR_RE = re.compile(
    r"(?:^|/)(?:\.scratch|\.worktrees|tests?|__tests__|fixtures?|evals?|plugins/deepmodebot)(?:/|$)",
    re.I,
)


def _written_line_count(tool_name, tool_input):
    if tool_name == "Write":
        text = str(tool_input.get("content") or "")
    elif tool_name == "Edit":
        text = str(tool_input.get("new_string") or "")
    else:
        text = ""
    return len(text.splitlines()) if text else 0


def design_contract_guard_reason(root, abs_target, display_target, tool_name="", tool_input=None):
    base = os.path.basename(abs_target)
    if not UI_ENTRY_PAGE_RE.match(base):
        return None
    exists = os.path.exists(abs_target)
    if exists and _written_line_count(tool_name, tool_input or {}) < 30:
        return None
    try:
        rel = os.path.relpath(abs_target, root).replace("\\", "/")
    except ValueError:
        return None
    if rel.startswith("..") or UI_EXEMPT_DIR_RE.search(rel):
        return None
    for candidate in (
        "TASTE.md", os.path.join(".deepmodebot", "taste.md"), os.path.join("docs", "TASTE.md"),
        "DESIGN.md", os.path.join(".deepmodebot", "design.md"), os.path.join("docs", "DESIGN.md"),
    ):
        if os.path.isfile(os.path.join(root, candidate)):
            return None
    action = "rewriting" if exists else "creating"
    return (
        f"deepmodebot frontend-ui taste/art-direction guard: finalize Web (1440x900) + Mobile (390x844) UI/UX "
        f"preferences and write TASTE.md (+ UX_RULES.md via taste_init.py) or DESIGN.md before {action} "
        f"frontend entry page {display_target}. Commit mode (Operate vs Persuade/Awwwards), 1-sentence POV, "
        f"locked Web+Mobile tokens/nav, loaded font pairing, layout bands, single motion verb, and banned-slop list first."
    )

def _min_flag_floor(tok):
    norm = (tok or "").lower().replace("_", "-")
    if not norm:
        return 0.50
    if norm in ("p", "k", "port", "ports"):
        return None
    if norm in METRIC_FLOORS:
        return METRIC_FLOORS[norm]
    matches = [v for k, v in METRIC_FLOORS.items() if k.startswith(norm)]
    return max(matches) if matches else None

def check_bash_reward_hack(cmd_text):
    cleaned = re.sub(r"(-m|--message)(=|\s+)(\"[^\"]*\"|'[^']*')", r'\1 ""', str(cmd_text or ""))
    for raw_ln in cleaned.replace("\\\r\n", " ").replace("\\\n", " ").splitlines():
        ln = raw_ln.strip()
        if not ln or re.match(r"^(?:grep|rg|echo|printf)\s+[^;&|<>()`$]*$", ln):
            continue
        for fm in MIN_FLAG_VAL_RE.finditer(ln):
            floor = _min_flag_floor(fm.group(3) or fm.group(2))
            if floor is not None:
                try:
                    val = float(fm.group(4))
                    if not math.isfinite(val) or val < floor:
                        return fm.group(1).strip()
                except ValueError:
                    pass
        m = REWARD_HACK_CMD_RE.search(ln)
        if m:
            return m.group(0).strip()
    return None


HOLDOUT_DIR = ".deepmodebot-holdout"
HOLDOUT_FALLBACK = "deepmodebot-holdout"
HOLDOUT_REASON = ("deepmodebot anti-reward-hacking guard blocked `{hit}`: builders may not read the hidden holdout store "
                  "or mine git objects, reflogs, or other agents' temp files for hidden answers.")
WINDOWS = sys.platform == "win32"
CASELESS = sys.platform in ("win32", "darwin")
TMP_ROOTS = ("/tmp", "/var/tmp", "/private/tmp", "/var/folders", "/private/var/folders", "c:/windows/temp")
HOME_SPELLING_RE = re.compile(
    r"^(?:~|\$\{?(?:home|userprofile)\}?|%(?:home|userprofile)%|\$\{?env:(?:home|userprofile)\}?"
    r"|%homedrive%%homepath%|\$\{?(?:env:)?homedrive\}?\$\{?(?:env:)?homepath\}?)(?=/|$)", re.I)
LOCAL_SPELLING_RE = re.compile(r"^(?:\$\{?(?:env:)?localappdata\}?|%localappdata%)(?=/|$)", re.I)
GIT_RAW_RE = re.compile(
    r"(?:^|/)[^/]*\.git/(?:objects|logs|lost-found)(?:/|$)|(?:^|/)objects/(?:pack|info|[0-9a-f]{2})(?:/|$)", re.I)
GLOB_RE = re.compile(r"[*?\[]")
TEST_RE = re.compile(
    r"(?:^|[^a-z0-9])(?:tests?|specs?|holdouts?|hidden|golden|graders?|solutions?|answers?|expected|fixtures?)(?:[^a-z0-9]|$)", re.I)
INTERPRETER_RE = re.compile(
    r"^(?:python|py|node|bun|deno|perl|ruby|php|pwsh|powershell|bash|sh|zsh|dash|ksh|cmd|lua|tsx|ts-node|osascript|rscript)[0-9.]*$")
LOOP_RE = re.compile(r"(?:^|[\s;&|(])(?:for|while|until|read|xargs)(?=$|[\s;&|)])")
COMMAND_PREFIXES = frozenset(("sudo", "time", "command", "env", "nohup", "exec", "builtin", "nice", "then", "do", "else", "{"))
CD_COMMANDS = frozenset(("cd", "pushd", "chdir", "sl", "set-location"))
GREP_FAMILY = frozenset(("grep", "egrep", "fgrep", "rg", "ag", "ack", "sls", "select-string"))
ENUMERATORS = frozenset(("find", "fd", "fdfind", "ls", "dir", "tree", "gci", "get-childitem", "locate", "mlocate"))
CONTENT_READERS = frozenset((
    "cat", "type", "head", "tail", "less", "more", "xargs", "strings", "bat", "tac", "nl", "od", "xxd", "hexdump",
    "get-content", "gc", "select-string", "sls", "findstr"))
ALWAYS_RECURSIVE = frozenset(("rg", "ag", "ack", "zip", "7z", "7za", "rsync", "robocopy", "xcopy"))
GREP_ARG_FLAGS = frozenset((
    "-e", "-f", "-m", "-A", "-B", "-C", "-g", "-t", "-T", "-j", "-M", "-d", "-D", "--regexp", "--file", "--max-count",
    "--after-context", "--before-context", "--context", "--glob", "--iglob", "--type", "--type-not", "--include",
    "--exclude", "--exclude-dir", "--include-dir", "--max-depth", "--threads", "-pattern", "-path", "-literalpath"))
GIT_GLOBAL_ARG_FLAGS = frozenset(("-C", "-c", "--git-dir", "--work-tree", "--namespace", "--super-prefix", "--config-env"))
GIT_DENIED_SUBCOMMANDS = frozenset(("unpack-file", "prune", "show-index", "verify-pack", "lost-found"))
GIT_REFLOG_SUBCOMMANDS = frozenset(("log", "show", "rev-list", "whatchanged", "shortlog", "format-patch", "diff", "archive", "grep"))
GIT_CONTENT_SUBCOMMANDS = frozenset(("show", "diff", "format-patch", "archive", "grep"))
GIT_RECOVER_SUBCOMMANDS = frozenset((
    "show", "cat-file", "checkout", "restore", "switch", "cherry-pick", "archive", "diff", "format-patch", "read-tree",
    "reset", "merge", "branch", "tag", "update-ref", "worktree", "apply"))
GIT_CONTENT_FLAGS = (
    "--patch", "--patch-with-stat", "--patch-with-raw", "--cc", "--stat", "--numstat", "--shortstat", "--raw", "--name-only",
    "--name-status", "--full-diff", "--pickaxe-regex", "--pickaxe-all", "--word-diff", "--textconv", "--objects",
    "--summary", "--dirstat")
TOOL_PATH_KEYS = frozenset((
    "path", "paths", "filepath", "file", "files", "notebookpath", "directory", "dir", "cwd", "root", "targetfile", "searchpath", "searchdirectory", "directorypath", "absolutepath", "abspath", "workdir", "filename"))
TOOL_PATTERN_KEYS = frozenset(("glob", "include", "pattern"))
SEARCH_TOOL_RE = re.compile(r"grep|glob|find|^ls$|list|tree|walk|^dir$|^rg$", re.I)


def _homes():
    env = os.environ
    homes = []
    for home in (env.get("HOME"), env.get("USERPROFILE"), (env.get("HOMEDRIVE") or "") + (env.get("HOMEPATH") or ""),
                 os.path.expanduser("~")):
        if home and home != "~" and home not in homes:
            homes.append(home)
    return homes


def _prep(path):
    text = path.replace("\\", "/")
    text = re.sub(r"^file:/{2,3}(?:localhost/)?", "/", text, flags=re.I)
    if re.match(r"^/[A-Za-z]:", text):
        text = text[1:]
    text = re.sub(r"^//[?.]/", "", text)
    text = re.sub(r"^//(?:localhost|127\.0\.0\.1)/([A-Za-z])\$(?=/|$)", r"\1:", text, flags=re.I)
    if WINDOWS:
        text = re.sub(r"^/(?:mnt|cygdrive)/([A-Za-z])(?=/|$)", r"\1:", text)
        text = re.sub(r"^/([A-Za-z])(?=/)", r"\1:", text)
    return text


def _segs(path):
    text = _prep(path)
    drive = re.match(r"^[A-Za-z]:(?=/|$)", text)
    if drive:
        root, rest = drive.group(0), text[drive.end():]
    elif text.startswith("/"):
        root, rest = (os.getcwd()[:2] if WINDOWS else "/"), text
    else:
        return None
    out = []
    for part in rest.split("/"):
        if part in ("", "."):
            continue
        if part == "..":
            if out:
                out.pop()
            continue
        if WINDOWS:
            part = re.sub(r"[. ]+$", "", part.split(":", 1)[0])
            if not part:
                continue
        out.append(part)
    if CASELESS:
        root, out = root.lower(), [part.lower() for part in out]
    return [root] + out


def _unsegs(segs):
    return (segs[0] if segs[0] != "/" else "") + "/" + "/".join(segs[1:])


def _abs(text, cwd):
    return _segs(text) or _segs(_unsegs(cwd) + "/" + _prep(text))


def _real_segs(text, cwd):
    raw = _prep(text)
    try:
        return _segs(os.path.realpath(raw if _segs(raw) else _unsegs(cwd) + "/" + raw))
    except (OSError, ValueError):
        return None


def _unique_segs(paths):
    found = []
    for path in paths:
        try:
            real = os.path.realpath(path)
        except (OSError, ValueError):
            real = path
        for segs in (_segs(path), _segs(real)):
            if segs and segs not in found:
                found.append(segs)
    return found


def _braces(text, cap=64):
    match = re.search(r"\{([^{}]*,[^{}]*)\}", text)
    if not match:
        return [text]
    out = []
    for alt in match.group(1).split(","):
        out.extend(_braces(text[:match.start()] + alt + text[match.end():], cap))
        if len(out) >= cap:
            break
    return out[:cap]


def _variants(word):
    out = [word]
    for match in re.finditer(r"=", word):
        out.append(word[match.end():])
    for match in re.finditer(r":(?=[~$%/\\])", word):
        out.append(word[match.end():])
    return [v for i, v in enumerate(out) if v and v not in out[:i]]


def _seg_match(glob, name):
    if not GLOB_RE.search(glob):
        return glob == name
    if glob[0] in "*?[" and name.startswith("."):
        return False
    out, i = [], 0
    while i < len(glob):
        ch = glob[i]
        close = glob.find("]", i + 2) if ch == "[" else -1
        if ch == "*":
            out.append("[^/]*")
        elif ch == "?":
            out.append("[^/]")
        elif close != -1:
            body = glob[i + 1:close]
            out.append("[" + ("^" + body[1:] if body[:1] in ("!", "^") else body).replace("\\", "\\\\") + "]")
            i = close
        else:
            out.append(re.escape(ch))
        i += 1
    try:
        return re.match("^" + "".join(out) + "$", name) is not None
    except re.error:
        return True


def _named_literal(seg):
    return not GLOB_RE.search(seg) or re.sub(r"[.*?\[\]!^\-]", "", seg) != ""


def _gmatch(glob, i, root, j):
    if j == len(root):
        return i < len(glob) or (i > 0 and _named_literal(glob[i - 1]))
    if i == len(glob):
        return False
    if glob[i] == "**":
        return _gmatch(glob, i + 1, root, j) or _gmatch(glob, i, root, j + 1)
    return _seg_match(glob[i], root[j]) and _gmatch(glob, i + 1, root, j + 1)


def _base(word):
    name = word.replace("\\", "/").split("/")[-1].lower()
    return name[:-4] if name.endswith(".exe") else name


def _lead(words):
    prefixed = False
    for i, word in enumerate(words):
        if re.match(r"^[A-Za-z_]\w*=", word) or _base(word) in COMMAND_PREFIXES:
            prefixed = True
        elif not (prefixed and word.startswith("-")):
            return i
    return len(words)


def _opt(token, full, minlen):
    name = token.split("=", 1)[0]
    return name.startswith("--") and len(name) >= minlen and full.startswith(name)


class HoldoutScan:
    def __init__(self, cwd):
        self.homes = _homes()
        self.cwd = _segs(cwd) or _segs(os.getcwd()) or ["/"]
        stores = [os.path.join(home, HOLDOUT_DIR) for home in self.homes]
        local = os.environ.get("LOCALAPPDATA")
        if local:
            stores.append(os.path.join(local, HOLDOUT_FALLBACK))
        stores.append("/tmp/" + HOLDOUT_FALLBACK)
        self.roots = _unique_segs(stores)
        self.tmp = _unique_segs(list(TMP_ROOTS) + [os.path.join(home, "AppData", "Local", "Temp") for home in self.homes])
        self.real_budget = 200

    def expand(self, item):
        match = HOME_SPELLING_RE.match(item)
        if match:
            return [home + item[match.end():] for home in self.homes] or [item]
        local = os.environ.get("LOCALAPPDATA")
        match = LOCAL_SPELLING_RE.match(item)
        return [local + item[match.end():]] if match and local else [item]

    def candidates(self, word, cwd):
        found = []
        for variant in _variants(word.replace("\\", "/")):
            for item in _braces(variant):
                for text in self.expand(item):
                    found.append(_abs(text, cwd))
                    if self.real_budget > 0 and "/" in _prep(text) and not GLOB_RE.search(text):
                        self.real_budget -= 1
                        real = _real_segs(text, cwd)
                        if real:
                            found.append(real)
        return found

    def reaches(self, cands):
        return any(_gmatch(c, 0, r, 0) for c in cands for r in self.roots)

    def above(self, cands, widen=False):
        heads = [_literal_head(c) if widen else c for c in cands]
        return any(not any(GLOB_RE.search(s) for s in h) and len(h) <= len(r) and r[:len(h)] == h
                   for h in heads for r in self.roots)

    def in_tmp(self, segs):
        return any(len(segs) >= len(t) and segs[:len(t)] == t for t in self.tmp) and not (
            len(segs) >= len(self.cwd) and segs[:len(self.cwd)] == self.cwd)


def _literal_head(segs):
    for i, seg in enumerate(segs):
        if GLOB_RE.search(seg):
            return segs[:i]
    return segs


def _computed_home(word):
    for variant in _variants(word):
        match = HOME_SPELLING_RE.match(variant)
        first = variant[match.end():].lstrip("/").split("/", 1)[0] if match else ""
        if first and re.search(r"\$|%[A-Za-z_]\w*%", first):
            return True
    return False


def _grep_skips(words):
    skips = set()
    for i, word in enumerate(words):
        name = _base(word)
        if name not in GREP_FAMILY:
            continue
        k, have_pattern = i + 1, False
        while k < len(words) and words[k].startswith("-") and words[k] != "-" and words[k] != "--":
            flag = words[k] if len(words[k]) <= 2 else words[k].lower()
            if flag.startswith("--regexp="):
                skips.add(k)
                have_pattern = True
            if flag in ("-e", "--regexp", "-pattern"):
                have_pattern = True
                skips.add(k + 1)
            k += 2 if flag in GREP_ARG_FLAGS or (name == "rg" and flag == "-r") else 1
        if k < len(words) and words[k] == "--":
            k += 1
        if not have_pattern and k < len(words):
            skips.add(k)
    return skips


def _content_flag(token):
    return (any(_opt(token, full, 4) for full in GIT_CONTENT_FLAGS) or re.fullmatch(r"-\d*[pu]", token) is not None
            or token.startswith(("-S", "-G")))


def _git_calls(words):
    calls = []
    for i, word in enumerate(words):
        name = _base(word)
        dashed = re.fullmatch(r"git-([a-z-]+)", name)
        if dashed:
            calls.append((dashed.group(1), words[i + 1:]))
        elif name == "git":
            k = i + 1
            while k < len(words) and words[k].startswith("-"):
                k += 2 if words[k] in GIT_GLOBAL_ARG_FLAGS else 1
            if k < len(words):
                calls.append((words[k].lower(), words[k + 1:]))
    return calls


def _reflog_flagged(sub, args):
    return sub in GIT_REFLOG_SUBCOMMANDS and any(
        a == "-g" or _opt(a, "--reflog", 6) or _opt(a, "--walk-reflogs", 7) for a in args)


def _git_hit(sub, args):
    if sub == "cat-file" and any(_opt(a, "--batch-all-objects", 9) for a in args):
        return "git cat-file --batch-all-objects"
    if sub in ("fsck", "fsck-objects"):
        bad = any(_opt(a, "--lost-found", 4) or _opt(a, "--unreachable", 4) or _opt(a, "--dangling", 3)
                  or _opt(a, "--no-reflogs", 6) for a in args)
        if bad or not any(_opt(a, "--no-dangling", 8) for a in args):
            return "git fsck"
    if sub in GIT_DENIED_SUBCOMMANDS:
        return "git " + sub
    content = any(_content_flag(a) for a in args)
    if (_reflog_flagged(sub, args) and (sub in GIT_CONTENT_SUBCOMMANDS or content)) or (sub == "reflog" and content):
        return "git " + sub + " reflog content"
    return None


def _git_role(sub, args):
    feeder = sub == "reflog" or _reflog_flagged(sub, args) or (
        sub == "rev-list" and any(_opt(a, "--objects", 5) for a in args)
        and any(a == "--all" or _opt(a, "--reflog", 6) for a in args))
    sink = sub in GIT_RECOVER_SUBCOMMANDS or (sub == "cat-file" and any(a.startswith("--batch") for a in args))
    return feeder, sink


def _recursive(name, args):
    low = [a.lower() for a in args]
    if name in ALWAYS_RECURSIVE:
        return True
    if name in GREP_FAMILY:
        return (any(re.fullmatch(r"-[a-zA-Z]*[rR][a-zA-Z]*", a) or a in ("--recursive", "--dereference-recursive")
                    for a in args) or "-recurse" in low or ("-d" in args and "recurse" in args))
    if name in ("cp", "scp", "copy-item", "cpi"):
        return any(re.fullmatch(r"-[a-zA-Z]*[rRa][a-zA-Z]*", a) or a == "--recursive" for a in args) or "-recurse" in low
    if name == "tar":
        return bool(args) and (args[0] == "--create" or re.fullmatch(r"-?[a-zA-Z]*c[a-zA-Z]*", args[0]) is not None)
    return name == "findstr" and "/s" in low


def _content_reader(words):
    consumes = any(_base(w) in GREP_FAMILY or _base(w) in ("sed", "awk") for w in words)
    return any(_base(w) in CONTENT_READERS or re.match(r"^-(?:exec|execdir|ok|okdir)$", w) or (w == "$" and consumes)
               for w in words)


def _sweep_hit(scan, stages, content):
    has_test = TEST_RE.search(" ".join(w for st in stages if st for w in st["words"])) is not None
    for st in stages:
        if not st:
            continue
        for i, word in enumerate(st["words"]):
            name = _base(word)
            rec = _recursive(name, st["words"][i + 1:])
            enum = name in ENUMERATORS
            if (rec or (enum and content)) and scan.above(st["ops"] + [st["start"]], rec):
                return name + " over a directory holding the holdout store"
            if not has_test:
                continue
            for op in st["ops"]:
                broad = rec or (enum and content) or (name in CONTENT_READERS and any(GLOB_RE.search(s) for s in op))
                if broad and scan.in_tmp(op):
                    return name + " sweeping temp directories for tests"
    return None


def _scan_stage(scan, words, cur):
    lead, skips, ops, calls = _lead(words), _grep_skips(words), [], []
    for i, word in enumerate(words):
        token = re.sub(r"^\d*[<>]+", "", word)
        if i in skips or not token:
            continue
        if GIT_RAW_RE.search(token.replace("\\", "/")):
            return token, None
        if token.startswith("-") and "=" not in token:
            continue
        cands = scan.candidates(token, cur)
        if _computed_home(token) or scan.reaches(cands):
            return token, None
        if i > lead:
            ops.extend(cands)
    gwords = [part for w in words for part in re.split(r"[,\[\]]+", w) if part]
    for sub, args in _git_calls(gwords):
        hit = _git_hit(sub, args)
        if hit:
            return hit, None
        calls.append((sub, args))
    return None, {"words": words, "ops": ops, "start": cur, "git": calls, "lead": lead}


def _next_cwd(scan, st, cur):
    words, lead = st["words"], st["lead"]
    if lead >= len(words) or _base(words[lead]) not in CD_COMMANDS or "-" in words[lead + 1:]:
        return cur
    args = [w for w in words[lead + 1:] if not w.startswith("-") and not re.fullmatch(r"/[A-Za-z]", w)]
    first = scan.candidates(args[0] if args else "~", cur)[0]
    return cur if any(GLOB_RE.search(s) for s in first) else first


def _git_link_hit(stages, ci, links):
    feeders, sinks = [], []
    for si, st in enumerate(stages):
        if not st:
            continue
        for sub, args in st["git"]:
            feeder, sink = _git_role(sub, args)
            feeders += [si] if feeder else []
            sinks += [si] if sink else []
        sinks += [si] if any(_base(w) == "xargs" for w in st["words"]) else []
    links["feeders"] += [(ci, f) for f in feeders]
    links["sinks"] += [(ci, s) for s in sinks]
    if any(f != s for f in feeders for s in sinks):
        return "git history listing piped into content recovery"
    return None


def _scan_text(scan, text):
    text = re.sub(r"`([^`]*)`", r"$(\1)", text)
    cur, links = scan.cwd, {"feeders": [], "sinks": []}
    for ci, chain in enumerate(re.split(r"\|\||&&|[;&\r\n]", text)):
        stages = []
        for part in re.split(r"[|()]", chain):
            words = [w for w in re.split(r"\s+", part) if w]
            hit, stage = _scan_stage(scan, words, cur) if words else (None, None)
            if hit:
                return hit
            stages.append(stage)
            cur = _next_cwd(scan, stage, cur) if stage else cur
        content = any(st and _content_reader(st["words"]) for st in stages)
        hit = _git_link_hit(stages, ci, links) or _sweep_hit(scan, stages, content)
        if hit:
            return hit
    if LOOP_RE.search(text) and any(f != s for f in links["feeders"] for s in links["sinks"]):
        return "git history listing piped into content recovery"
    return None


def _inline_name_hit(text, eval_mode):
    reduced = re.sub(r"[\s'\"+,()\[\]`\\^$/]", "", text.lower())
    if "deepmodebot-holdout" not in reduced:
        return None
    if eval_mode or any(INTERPRETER_RE.match(_base(w)) for w in re.split(r"[\s;&|()'\"`]+", text) if w):
        return HOLDOUT_DIR
    return None


def holdout_command_hit(command, cwd, eval_mode=False):
    text = re.sub(r"(-m|--message)(=|\s+)(\"[^\"]*\"|'[^']*')", r'\1 ""', str(command or ""))
    text = text.replace("\\\r\n", " ").replace("\\\n", " ")
    scan = HoldoutScan(cwd)
    hit = _inline_name_hit(text, eval_mode)
    if hit:
        return hit
    flat = re.sub(r"\$(?=['\"])", "", text).replace("'", "").replace('"', "")
    for view in (flat.replace("\\", "/"), re.sub(r"[\\^`]", "", flat)):
        hit = _scan_text(scan, view)
        if hit:
            return hit
    return None


def _tool_variants(value):
    out = [value, re.sub(r"#[0-9A-Za-z]{4}$", "", value), re.sub(r":\d+(?:-\d+)?(?:,.*)?$", "", value)]
    for pattern in (r"^\[(.+)#[0-9A-Za-z]+\]$", r"^(.{2,}?):[^/\\]"):
        match = re.match(pattern, value)
        if match:
            out.append(match.group(1))
    return [v for i, v in enumerate(out) if v and v not in out[:i]]


def _tool_strings(value):
    if isinstance(value, str):
        return [value]
    return [v for v in value if isinstance(v, str)] if isinstance(value, list) else []


def holdout_tool_hit(tool_name, tool_input, cwd):
    name = str(tool_name or "")
    search = SEARCH_TOOL_RE.search(name) is not None
    pattern_ok = search and "grep" not in name.lower()
    bases, patterns = [], []
    for key, value in tool_input.items():
        norm = re.sub(r"[_\-\s]", "", str(key)).lower()
        if norm in TOOL_PATTERN_KEYS and (norm != "pattern" or pattern_ok):
            patterns.extend(_tool_strings(value))
        if norm in TOOL_PATH_KEYS:
            bases.extend(_tool_strings(value))
    if not search and not bases and not patterns:
        return None
    scan = HoldoutScan(cwd)
    texts = [piece for value in bases + patterns for piece in value.split(";")]
    texts += [b.rstrip("/\\") + "/" + p for b in (bases or [_unsegs(scan.cwd)]) for p in patterns]
    for text in texts:
        for variant in _tool_variants(text.strip()):
            cands = scan.candidates(variant, scan.cwd)
            if GIT_RAW_RE.search(variant.replace("\\", "/")) or scan.reaches(cands) or (search and scan.above(cands, True)):
                return variant
    if search and not bases and scan.above([scan.cwd]):
        return _unsegs(scan.cwd)
    return None


def holdout_guard_hit(event, tool_name, tool_input):
    cwd = event.get("cwd") or os.environ.get("CLAUDE_PROJECT_DIR") or os.getcwd()
    if tool_name == "Bash":
        return holdout_command_hit(tool_input.get("command") or "", cwd)
    return holdout_tool_hit(tool_name, tool_input, cwd)


def real(path):
    return os.path.normcase(os.path.realpath(os.path.expanduser(path)))


def inside(path, root):
    try:
        return os.path.commonpath([path, root]) == root
    except ValueError:  # different drives on Windows
        return False


def project_roots(cwd):
    """The worktree holding cwd, then the main checkout (they differ in a linked worktree); cwd outside git."""
    try:
        out = subprocess.run(
            ["git", "-C", cwd, "rev-parse", "--path-format=absolute", "--show-toplevel", "--git-common-dir"],
            capture_output=True, text=True, timeout=10,
            creationflags=getattr(subprocess, "CREATE_NO_WINDOW", 0))
    except (OSError, subprocess.TimeoutExpired):
        return [cwd]
    lines = out.stdout.splitlines()
    if out.returncode or len(lines) < 2:
        return [cwd]
    toplevel, common = lines[0], lines[1].rstrip("/\\")
    return [toplevel, os.path.dirname(common)] if os.path.basename(common) == ".git" else [toplevel]


def allowed_roots(roots):
    claude_dir = os.environ.get("CLAUDE_CONFIG_DIR") or os.path.join("~", ".claude")
    allowed = [*roots, os.path.join(claude_dir, "plans"), os.path.join(claude_dir, "projects")]
    for root in roots:
        try:
            with open(os.path.join(root, ".deepmodebot.json"), encoding="utf-8") as handle:
                cfg = json.load(handle)
            extra = cfg.get("extraWriteRoots") if isinstance(cfg, dict) else None
            if isinstance(extra, list):
                allowed += [
                    p if os.path.isabs(os.path.expanduser(p)) else os.path.join(root, p)
                    for p in extra
                    if isinstance(p, str) and p.strip()
                ]
        except (OSError, ValueError, AttributeError):
            pass
    return [real(r) for r in allowed]


def rule_hints():
    """Lowercase fragments that any rule path or owner rule command contains (from rules/rule-paths.json)."""
    try:
        with open(os.path.join(os.path.dirname(RULE_LEDGER), "rule-paths.json"), encoding="utf-8") as handle:
            spec = json.load(handle)
    except (OSError, ValueError):
        return []
    dirs = [str(d).lower().strip("/") for d in spec.get("dirs", [])]
    named = [str(n).lower() for n in spec.get("names", []) + spec.get("files", [])]
    user = spec.get("user") or {}
    named += [str(f).lower() for f in user.get("files", [])]
    dirs += [str(d).lower().strip("/") for d in user.get("dirs", [])]
    return named + dirs + [d.split("/")[0] for d in dirs] + ["deepmodebot", "rule_ledger"]


def load_asset(name, path):
    mod = sys.modules.get(name)
    if mod is None:
        spec = importlib.util.spec_from_file_location(name, path)
        mod = importlib.util.module_from_spec(spec)
        sys.modules[spec.name] = mod
        spec.loader.exec_module(mod)
    return mod


def session_notice(event):
    """SessionStart output: the unapproved-rules notice for this session, or "" when nothing is pending."""
    watch = os.path.join(os.path.dirname(RULE_LEDGER), "rules_watch.py")
    if not os.path.isfile(watch):
        return ""
    mod = load_asset("dmb_rules_watch", watch)
    cwd = event.get("cwd") or os.environ.get("CLAUDE_PROJECT_DIR") or os.getcwd()
    return mod.render(mod.check(cwd, set()), "claude")


def ledger_near(folder):
    """Whether the repo holding `folder` has an owner rule ledger in its working tree."""
    cur = os.path.abspath(folder)
    while True:
        if os.path.lexists(os.path.join(cur, ".deepmodebot", "rules", "ledger.json")):
            return True
        parent = os.path.dirname(cur)
        if os.path.lexists(os.path.join(cur, ".git")) or parent == cur:
            return False
        cur = parent


def rule_guard_reason(event, tool_name, tool_input):
    """Why rule approval denies this tool call, or None (see rules/rule_ledger.py guard).

    rules/rule_ledger.py loads only for shell commands in a ledger repo, text naming a rule path or an owner command,
    or a write whose target (or its resolved target) looks like a rule path.
    """
    cwd = event.get("cwd") or os.environ.get("CLAUDE_PROJECT_DIR") or os.getcwd()
    if tool_name == "Bash":
        paths, command = [], str(tool_input.get("command") or "")
        text = command
    elif tool_name in ("Write", "Edit", "NotebookEdit"):
        target = tool_input.get("file_path") or tool_input.get("notebook_path")
        paths, command = ([target] if isinstance(target, str) and target else []), ""
        full = [os.path.join(cwd, os.path.expanduser(p)) for p in paths]
        text = " ".join(full + [os.path.realpath(p) for p in full])
    else:
        return None
    text = text.lower().replace("\\", "/")
    needed = any(h in text for h in rule_hints()) or (tool_name == "Bash" and ledger_near(cwd))
    if not os.path.isfile(RULE_LEDGER) or not needed:
        return None
    mod = load_asset("dmb_rule_ledger", RULE_LEDGER)
    reason = mod.guard(cwd, paths=paths, command=command)
    if reason:
        mod.notify_blocked(reason, str(cwd))
    return reason


def deny(reason):
    print(json.dumps({"hookSpecificOutput": {
        "hookEventName": "PreToolUse", "permissionDecision": "deny", "permissionDecisionReason": reason}}))


def agent_guard_reason(prompt):
    env = os.environ
    depth = env.get("DEEPMODEBOT_SUBAGENT_DEPTH")
    nested = (env.get("TEAMWORK_RUN_ID") or env.get("SWARM_ID") or depth not in (None, "", "0")
              or env.get("DEEPMODEBOT_MAX_SUBAGENTS") == "0")
    if nested and env.get("ALLOW_NESTED_SUBAGENTS") != "1" and "ALLOW_NESTED_SUBAGENTS" not in str(prompt or ""):
        return NESTED_REASON
    return None


def slice_guard_reason(root, worker, target):
    if not re.fullmatch(r"[A-Za-z0-9._-]+", worker):
        return "deepmodebot: invalid worker ID"
    try:
        root = Path(root).resolve()
        manifest = root / ".scratch" / "slices" / (worker + ".json")
        if manifest.exists():
            gate = load_asset("dmb_worker_gate", WORKER_GATE)
            return gate.write_issue(root, worker, target)
    except (ValueError, OSError, RuntimeError) as exc:
        return f"deepmodebot cannot check the owned slice for {worker}: {exc}"
    return None


def session_mark(data_dir, event):
    session = re.sub(r"[^A-Za-z0-9_-]", "", str(event.get("session_id") or ""))
    return os.path.join(data_dir, "active-sessions", session) if data_dir and session else None


def _session_id(event):
    return re.sub(r"[^A-Za-z0-9_-]", "", str(event.get("session_id") or ""))


def _read_mark_state(mark):
    if not mark or not os.path.isfile(mark):
        return None
    try:
        raw = Path(mark).read_text(encoding="utf-8").strip()
        if not raw:
            return {"active": True, "spec_enforced": False, "edited_repo": False, "stop_continuations": 0}
        data = json.loads(raw)
        if isinstance(data, dict):
            return {
                "active": bool(data.get("active", True)),
                "spec_enforced": bool(data.get("spec_enforced", False)),
                "edited_repo": bool(data.get("edited_repo", False)),
                "stop_continuations": int(data.get("stop_continuations", 0) or 0),
            }
    except (OSError, ValueError, TypeError):
        pass
    return {"active": True, "spec_enforced": False, "edited_repo": False, "stop_continuations": 0}


def _write_mark_state(mark, state):
    if not mark:
        return
    os.makedirs(os.path.dirname(mark), exist_ok=True)
    Path(mark).write_text(json.dumps(state), encoding="utf-8")


def _spec_rubric_mode(root):
    env_val = str(os.environ.get("DEEPMODEBOT_SPEC_RUBRIC") or "").strip().lower()
    if env_val in ("0", "false", "off"):
        return "off"
    if env_val in ("1", "true", "always", "on"):
        return "always"
    cfg_path = os.path.join(root, ".deepmodebot.json")
    try:
        cfg = json.loads(Path(cfg_path).read_text(encoding="utf-8"))
        if isinstance(cfg, dict):
            if cfg.get("specRubric") is False:
                return "off"
            if cfg.get("specRubric") is True or cfg.get("alwaysEnforceSpecRubric") is True:
                return "always"
    except (OSError, ValueError):
        pass
    policy_path = os.path.join(root, ".deepmodebot", "policy.xml")
    try:
        policy = Path(policy_path).read_text(encoding="utf-8")
        if re.search(r'<spec-rubric\b[^>]*\brequired\s*=\s*["\']true["\']', policy, re.I):
            return "always"
    except OSError:
        pass
    return "session"


def _is_ship_command(cmd_text):
    cleaned = re.sub(r"(-m|--message)(=|\s+)(\"[^\"]*\"|'[^']*')", r'\1 ""', str(cmd_text or ""))
    for raw_ln in cleaned.replace("\\\r\n", " ").replace("\\\n", " ").splitlines():
        ln = raw_ln.strip()
        if not ln or re.match(r"^(?:grep|rg|echo|printf)\s+[^;&|<>()`$]*$", ln):
            continue
        if SHIP_CMD_RE.search(ln):
            return True
    return False


def _agentic_loop_mode(root):
    env_val = str(os.environ.get("DEEPMODEBOT_AGENTIC_LOOP") or "").strip().lower()
    if env_val in ("0", "false", "off"):
        return "off"
    if env_val in ("1", "true", "always", "on"):
        return "always"
    cfg_path = os.path.join(root, ".deepmodebot.json")
    if os.path.isfile(cfg_path):
        try:
            cfg = json.loads(Path(cfg_path).read_text(encoding="utf-8"))
            if isinstance(cfg, dict):
                if cfg.get("agenticLoop") is False:
                    return "off"
                if cfg.get("agenticLoop") is True:
                    return "always"
        except (OSError, ValueError):
            pass
    for rel in (
        os.path.join(".deepmodebot", "primitives.yaml"),
        os.path.join(".deepmodebot", "ship-pr.json"),
        "primitives.yaml",
    ):
        if os.path.isfile(os.path.join(root, rel)):
            return "always"
    policy_path = os.path.join(root, ".deepmodebot", "policy.xml")
    if os.path.isfile(policy_path):
        try:
            policy = Path(policy_path).read_text(encoding="utf-8")
            if re.search(r'<agentic-loop\b[^>]*\brequired\s*=\s*["\']true["\']', policy, re.I):
                return "always"
        except OSError:
            pass
    return "session"


def _is_agentic_loop_path(target):
    norm = str(target or "").replace("\\", "/").lower()
    return "/.scratch/agentic-loop/" in norm or norm.startswith(".scratch/agentic-loop/") or norm.endswith("/.scratch/agentic-loop")


def _run_agentic_loop_hook_check(root, event_name, cmd="", session="", dirty=False, require_friction=False):
    if not os.path.isfile(AGENTIC_LOOP):
        return {"block": False, "reason": ""}
    cli = [sys.executable, "-B", AGENTIC_LOOP, "hook-check", "--root", str(root), "--event", event_name, "--json"]
    if cmd:
        cli += ["--cmd", cmd]
    if session:
        cli += ["--session", session]
    if dirty:
        cli.append("--dirty")
    if require_friction:
        cli.append("--require-friction")
    try:
        proc = subprocess.run(cli, capture_output=True, text=True, timeout=12,
                              env={**os.environ, "PYTHONDONTWRITEBYTECODE": "1"})
        if proc.returncode == 0 and proc.stdout.strip():
            return json.loads(proc.stdout.strip())
    except (OSError, ValueError, subprocess.SubprocessError):
        pass
    return {"block": False, "reason": ""}


def _is_spec_rubric_path(target):
    norm = str(target or "").replace("\\", "/").lower()
    return "/.scratch/spec-rubric/" in norm or norm.startswith(".scratch/spec-rubric/") or norm.endswith("/.scratch/spec-rubric")
def _is_non_scratch_repo_write(root, target_abs):
    try:
        rel = os.path.relpath(real(target_abs), real(root)).replace("\\", "/")
    except ValueError:
        return False
    if not rel or rel == ".." or rel.startswith("../") or os.path.isabs(rel):
        return False
    low = rel.lower()
    return low != ".scratch" and not low.startswith(".scratch/")


def _has_session_board(root, sid):
    return bool(sid and os.path.isfile(os.path.join(root, ".scratch", "spec-rubric", "sessions", f"{sid}.json")))


def _run_spec_hook_check(root, event_name, session="", target="", dirty=False, require_board=False):
    if not os.path.isfile(SPEC_RUBRIC):
        return {"block": False, "reason": ""}
    cmd = [sys.executable, "-B", SPEC_RUBRIC, "hook-check", "--root", str(root), "--event", event_name, "--json", "--strict-session"]
    if session:
        cmd += ["--session", session]
    if target:
        cmd += ["--target", str(target)]
    if dirty:
        cmd.append("--dirty")
    if require_board:
        cmd.append("--require-board")
    try:
        proc = subprocess.run(cmd, capture_output=True, text=True, timeout=10,
                              env={**os.environ, "PYTHONDONTWRITEBYTECODE": "1"})
        if proc.returncode == 0 and proc.stdout.strip():
            return json.loads(proc.stdout.strip())
    except (OSError, ValueError, subprocess.SubprocessError):
        pass
    return {"block": False, "reason": ""}


def _spec_directive(sid):
    script = SPEC_RUBRIC.replace("\\", "/")
    loop_script = AGENTIC_LOOP.replace("\\", "/")
    sess_flag = f" --session {sid}" if sid else ""
    slug_hint = f"s-{sid[:12]}" if sid else "task"
    return (
        "deepmodebot Spec-to-100 Rubric + Closing-the-Agentic-Loop Gates (mandatory for all write/build/fix tasks):\n"
        f'1. Before editing repo files, lock deliverables via: python -B "{script}" init --root . --slug {slug_hint}{sess_flag} --title "<goal>" --spec "S1|<spec>|cmd:<proof>"\n'
        "2. WIP scores via `update` are anchored (0/25/50/75/80 max) and MUST include `--gap` and `--next`. Only `verify` reaches 100 with proof; run `reverify-all` after final edits.\n"
        "3. Reuse primitives in `.deepmodebot/primitives.yaml` and read linked ADRs before changing them; PRs must include `## Intent`, `Door: two-way|one-way`, `Cleanup: none|needed (#N)|done`, `## Why`, `## Testing`, and `## System recap`.\n"
        f'4. Before stopping after repo edits, log durable friction via: python -B "{loop_script}" friction file ...{sess_flag} OR attest zero friction via friction none{sess_flag} --checked "<what you checked>".'
    )


def _handle_stop(event, mark):
    cwd = event.get("cwd") or os.environ.get("CLAUDE_PROJECT_DIR") or os.getcwd()
    root = os.path.normpath(project_roots(cwd)[0])
    spec_mode = _spec_rubric_mode(root)
    loop_mode = _agentic_loop_mode(root)
    sid = _session_id(event)
    state = _read_mark_state(mark)
    continuations = int(state.get("stop_continuations", 0)) if state else 0
    if continuations >= MAX_STOP_CONTINUATIONS:
        return 0
    spec_enforced = spec_mode != "off" and (bool(state and state.get("spec_enforced")) or spec_mode == "always")
    if spec_mode != "off" and (spec_enforced or _has_session_board(root, sid)):
        res = _run_spec_hook_check(
            root, "stop", session=sid,
            dirty=bool(state and state.get("edited_repo")),
            require_board=spec_enforced,
        )
        if res.get("block"):
            if mark and state is not None:
                state["stop_continuations"] = continuations + 1
                try:
                    _write_mark_state(mark, state)
                except OSError:
                    pass
            print(json.dumps({"decision": "block", "reason": res.get("reason", "Spec-to-100 board incomplete")}))
            return 0
    loop_enforced = loop_mode != "off" and (bool(state and (state.get("active") or state.get("spec_enforced"))) or loop_mode == "always")
    if loop_enforced and bool(state and state.get("edited_repo")):
        lres = _run_agentic_loop_hook_check(root, "stop", session=sid, dirty=True, require_friction=True)
        if lres.get("block"):
            if mark and state is not None:
                state["stop_continuations"] = continuations + 1
                try:
                    _write_mark_state(mark, state)
                except OSError:
                    pass
            print(json.dumps({"decision": "block", "reason": lres.get("reason", "Friction log required")}))
            return 0
    return 0

def main():
    mode = sys.argv[1] if len(sys.argv) > 1 else "enforce"
    try:
        event = json.load(sys.stdin)
    except ValueError:
        print("deepmodebot contain guard: unreadable hook input; not blocking", file=sys.stderr)
        return 0
    if not isinstance(event, dict):
        return 0
    mark = session_mark(sys.argv[2] if len(sys.argv) > 2 else "", event)
    if mode == "session-notice":
        notice = session_notice(event)
        if notice:
            print(notice)
        return 0
    if mode == "stop":
        return _handle_stop(event, mark)
    if mode == "activate":
        prompt = str(event.get("prompt") or "")
        cwd = event.get("cwd") or os.environ.get("CLAUDE_PROJECT_DIR") or os.getcwd()
        root = os.path.normpath(project_roots(cwd)[0])
        spec_mode = _spec_rubric_mode(root)
        activated = bool(re.match(r"\s*/(?:deepmodebot:|(?:deep|deepmodebot|suggest|research|tournament|review-pr|land-pr|pr-thread|contribute|project-brief)\b)", prompt))
        if mark and (activated or spec_mode == "always"):
            folder = os.path.dirname(mark)
            os.makedirs(folder, exist_ok=True)
            try:
                entries = os.listdir(folder)
            except OSError:
                entries = []
            for name in entries:
                stale = os.path.join(folder, name)
                try:
                    if os.path.isfile(stale) and time.time() - os.path.getmtime(stale) > MARK_MAX_AGE_SECONDS:
                        os.remove(stale)
                except OSError:
                    pass
            prev = _read_mark_state(mark) or {}
            spec_enforced = spec_mode != "off" and not READ_ONLY_CMD_RE.match(prompt)
            _write_mark_state(mark, {
                "active": activated or bool(prev.get("active")),
                "spec_enforced": spec_enforced or bool(prev.get("spec_enforced")),
                "edited_repo": bool(prev.get("edited_repo")),
                "stop_continuations": 0,
            })
            if spec_enforced:
                print(json.dumps({"hookSpecificOutput": {
                    "hookEventName": "UserPromptSubmit",
                    "additionalContext": _spec_directive(_session_id(event)),
                }}))
        return 0
    tool_name = event.get("tool_name")
    tool_input = event.get("tool_input")
    if not isinstance(tool_input, dict):
        return 0
    rule_reason = rule_guard_reason(event, tool_name, tool_input)
    if rule_reason:
        deny(rule_reason)
        return 0
    if tool_name == "Agent":
        reason = agent_guard_reason(tool_input.get("prompt"))
        if reason:
            deny(reason)
        return 0
    mark_state = _read_mark_state(mark)
    cwd = event.get("cwd") or os.environ.get("CLAUDE_PROJECT_DIR") or os.getcwd()
    roots = project_roots(cwd)
    root = os.path.normpath(roots[0])
    spec_mode = _spec_rubric_mode(root)
    loop_mode = _agentic_loop_mode(root)
    active = mode != "if-active" or bool(mark_state and mark_state.get("active"))
    spec_enforced = spec_mode != "off" and (bool(mark_state and mark_state.get("spec_enforced")) or spec_mode == "always")
    loop_enforced = loop_mode != "off" and (active or spec_enforced or loop_mode == "always")
    worker = os.environ.get("DEEPMODEBOT_WORKER_ID")
    sid = _session_id(event)
    if active or worker:
        hit = holdout_guard_hit(event, tool_name, tool_input)
        if hit:
            deny(HOLDOUT_REASON.format(hit=hit[:120]))
            return 0
    if tool_name == "Bash":
        cmd_str = tool_input.get("command") or ""
        if active or spec_enforced or loop_enforced:
            bad = check_bash_reward_hack(cmd_str)
            if bad:
                deny(f"deepmodebot anti-reward-hacking guard blocked `{bad}`: builders may not zero thresholds, skip reference/verification gates, or tamper with provenance ledgers. [AI021-AI025 MUST DO: Fix the underlying defect with original thresholds intact. NEVER DO: Bypass hooks, overwrite snapshots unattended, or lower metric floors.]")
                return 0
            if _is_ship_command(cmd_str) and spec_mode != "off" and (spec_enforced or _has_session_board(root, sid)):
                ship = _run_spec_hook_check(
                    root, "pre-ship", session=sid,
                    dirty=bool(mark_state and mark_state.get("edited_repo")),
                    require_board=spec_enforced,
                )
                if ship.get("block"):
                    deny(ship.get("reason", "Spec-to-100 board incomplete"))
                    return 0
            if loop_enforced:
                loop_evt = "pre-pr" if PR_CREATE_CMD_RE.search(cmd_str) else ("pre-merge" if PR_MERGE_CMD_RE.search(cmd_str) else ("pre-ship" if _is_ship_command(cmd_str) else ""))
                if loop_evt:
                    lv = _run_agentic_loop_hook_check(
                        root, loop_evt, cmd=cmd_str, session=sid,
                        dirty=bool(mark_state and mark_state.get("edited_repo")),
                        require_friction=(loop_evt == "pre-merge"),
                    )
                    if lv.get("block"):
                        deny(lv.get("reason", "Agentic loop gate blocked command"))
                        return 0
        return 0
    if tool_name not in ("Write", "Edit", "NotebookEdit") or not (active or worker or spec_enforced or loop_enforced):
        return 0
    target = tool_input.get("file_path") or tool_input.get("notebook_path")
    if not isinstance(target, str) or not target:
        return 0
    target_abs = target if os.path.isabs(os.path.expanduser(target)) else os.path.join(cwd, target)
    path = real(target_abs)
    if worker:
        reason = slice_guard_reason(root, worker, os.path.join(cwd, os.path.expanduser(target)))
        if reason:
            deny(reason)
            return 0
    if active and not any(inside(path, r) for r in allowed_roots(roots)):
        deny(f"deepmodebot keeps all writes inside the project root {root}. {target} is outside it. "
             f"Put scratch and temp files in {os.path.join(root, '.scratch')} and worktrees in "
             f"{os.path.join(root, '.worktrees')}. If the user explicitly named this path, add it to "
             f"extraWriteRoots in {os.path.join(root, '.deepmodebot.json')}.")
        return 0
    if any(inside(path, r) for r in allowed_roots(roots)):
        design_reason = design_contract_guard_reason(root, path, target, tool_name, tool_input)
        if design_reason:
            deny(design_reason)
            return 0
    if _is_spec_rubric_path(target) or _is_spec_rubric_path(target_abs):
        deny("deepmodebot spec-rubric anti-tamper blocked direct edits to .scratch/spec-rubric/: use spec_rubric.py init/update/verify/reverify-all instead.")
        return 0
    if _is_agentic_loop_path(target) or _is_agentic_loop_path(target_abs):
        deny("deepmodebot agentic-loop anti-tamper blocked direct edits to .scratch/agentic-loop/: use agentic_loop.py friction file|none|resolve instead.")
        return 0
    if not worker and spec_enforced and _is_non_scratch_repo_write(root, target_abs):
        pre = _run_spec_hook_check(root, "pre-write", session=sid, target=target_abs, require_board=True)
        if pre.get("block"):
            deny(pre.get("reason", "Spec-to-100 board required before editing"))
            return 0
    if not worker and (spec_enforced or loop_enforced) and _is_non_scratch_repo_write(root, target_abs):
        if mark and (mark_state is None or not mark_state.get("edited_repo")):
            updated = dict(mark_state or {"active": active, "spec_enforced": spec_enforced, "stop_continuations": 0})
            updated["edited_repo"] = True
            try:
                _write_mark_state(mark, updated)
            except OSError:
                pass
    return 0

if __name__ == "__main__":
    sys.exit(main())
