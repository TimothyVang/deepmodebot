#!/usr/bin/env python3
"""Seal and independently replay a collected outcome attempt using a local Docker image."""
import argparse
from contextlib import contextmanager
import hashlib
import json
import os
from pathlib import Path
import re
import stat
import shutil
import tempfile
import subprocess
import sys
import threading
import uuid

EXCLUDED = {".git", ".omp", ".scratch", ".worktrees", "node_modules"}
IMAGE_ID = re.compile(r"sha256:[0-9a-f]{64}")
MAX_OUTPUT = 4 * 1024 * 1024
BOOTSTRAP = 'cp -R /base/. /work/ && exec node --test --test-reporter=tap "$@"'


def digest(value):
    return hashlib.sha256(json.dumps(value, sort_keys=True, separators=(",", ":")).encode()).hexdigest()


def docker(args, timeout=30):
    return subprocess.run(["docker", *args], capture_output=True, text=True,
                          encoding="utf-8", errors="replace", timeout=timeout, check=True)


def local_image(image):
    info = json.loads(docker(["image", "inspect", image]).stdout)[0]
    identity = info["Id"]
    if not IMAGE_ID.fullmatch(identity) or info.get("Os") != "linux":
        raise ValueError("a local Linux image with a full sha256 ID is required")
    if IMAGE_ID.fullmatch(image) and identity != image:
        raise ValueError("image identity mismatch")
    return identity


def safe_directory(folder):
    folder = Path(folder).absolute()
    for part in [folder, *folder.parents]:
        if part.is_symlink() or part.is_junction():
            raise ValueError(f"linked directory is forbidden: {part}")
    if not folder.is_dir() or "," in str(folder):
        raise ValueError(f"invalid mount directory: {folder}")
    return folder


def files_in(folder, excluded=frozenset()):
    folder = safe_directory(folder)
    files = {}
    for root, dirs, names in os.walk(folder, followlinks=False):
        root = Path(root)
        for name in dirs + names:
            path = root / name
            mode = path.lstat().st_mode
            if path.is_symlink() or path.is_junction() or not (stat.S_ISDIR(mode) or stat.S_ISREG(mode)):
                raise ValueError(f"nonregular input is forbidden: {path}")
        dirs[:] = sorted(name for name in dirs if name not in excluded)
        for name in sorted(name for name in names if name not in excluded):
            path = root / name
            rel = path.relative_to(folder).as_posix()
            files[rel] = hashlib.sha256(path.read_bytes()).hexdigest()
    return files


def oracle_tests(oracle):
    files = files_in(oracle)
    tests = [f".acceptance/{name}" for name in files if name.endswith(".mjs")]
    if not tests:
        raise ValueError("oracle has no .mjs checks")
    return sorted(tests)


def isolation_command(project, oracle, image, name, tests):
    return ["run", "--name", name, "--label", f"dmb.replay.project={digest(str(project))}",
            "--pull=never", "--network=none", "--read-only",
            "--cap-drop=ALL", "--security-opt=no-new-privileges", "--user=65534:65534",
            "--pids-limit=64", "--memory=512m", "--memory-swap=512m", "--cpus=1",
            "--log-driver=none", "--ulimit=nofile=256:256", "--ulimit=core=0",
            "--tmpfs=/work:rw,nosuid,nodev,size=128m,mode=1777",
            "--tmpfs=/tmp:rw,noexec,nosuid,nodev,size=32m,mode=1777",
            "--mount", f"type=bind,source={project},target=/base,readonly",
            "--mount", f"type=bind,source={oracle},target=/work/.acceptance,readonly",
            "--workdir=/work", "--env=HOME=/tmp", "--env=NODE_OPTIONS=",
            "--entrypoint=/bin/sh", image, "-c", BOOTSTRAP, "replay", *tests]


@contextmanager
def staged_project(project):
    project = safe_directory(project)
    files_in(project, EXCLUDED)
    scratch = Path(__file__).resolve().parents[2] / ".scratch" / "tmp"
    scratch.mkdir(parents=True, exist_ok=True)
    with tempfile.TemporaryDirectory(prefix="replay-", dir=scratch) as temporary:
        staged = Path(temporary) / "candidate"
        shutil.copytree(project, staged, symlinks=True, ignore=shutil.ignore_patterns(*EXCLUDED))
        yield staged


def run_isolated(project: Path, oracle: Path, image: str, timeout: int) -> tuple[int, str]:
    """Run Node acceptance tests in a fresh, unprivileged, offline container; never run them on the host."""
    if not IMAGE_ID.fullmatch(image):
        raise ValueError("a full local image ID is required")
    with staged_project(project) as staged:
        return _run_staged(staged, oracle, image, timeout, oracle_tests(oracle))


def read_pipe(pipe, chunks, process, overflow):
    size = 0
    while data := pipe.read(65536):
        size += len(data)
        if size > MAX_OUTPUT:
            overflow.set()
            process.kill()
            return
        chunks.append(data)


def bounded_execution(command, timeout):
    with subprocess.Popen(command, stdout=subprocess.PIPE, stderr=subprocess.PIPE) as process:
        output, errors, overflow = [], [], threading.Event()
        readers = [threading.Thread(target=read_pipe, args=(pipe, chunks, process, overflow), daemon=True)
                   for pipe, chunks in ((process.stdout, output), (process.stderr, errors))]
        for reader in readers:
            reader.start()
        try:
            process.wait(timeout=timeout)
        except subprocess.TimeoutExpired:
            process.kill()
            process.wait(timeout=5)
            raise
        for reader in readers:
            reader.join(timeout=5)
        if overflow.is_set() or any(reader.is_alive() for reader in readers):
            raise ValueError("isolated output exceeds replay limit or did not close")
        return subprocess.CompletedProcess(command, process.returncode,
                                           b"".join(output).decode("utf-8", errors="replace"),
                                           b"".join(errors).decode("utf-8", errors="replace"))


def _run_staged(project, oracle, image, timeout, tests):
    if not IMAGE_ID.fullmatch(image) or not 1 <= timeout <= 600:
        raise ValueError("a full local image ID and timeout between 1 and 600 are required")
    if not tests:
        raise ValueError("explicit test files are required")
    project, oracle = safe_directory(project), safe_directory(oracle)
    files_in(project)
    oracle_tests(oracle)
    if (project / ".acceptance").exists():
        raise ValueError("candidate must not supply .acceptance")
    local_image(image)
    name = "dmb-replay-" + uuid.uuid4().hex
    try:
        result = bounded_execution(["docker", *isolation_command(project, oracle, image, name, tests)], timeout)
        if result.returncode in (125, 126, 127):
            raise RuntimeError(f"isolated runtime failed: {result.stderr[:2000]}")
        return result.returncode, result.stdout
    except subprocess.TimeoutExpired as error:
        raise TimeoutError("isolated execution timed out") from error
    finally:
        docker(["rm", "--force", name], timeout=15)


def runner():
    import importlib.util
    path = Path(__file__).with_name("run.py")
    spec = importlib.util.spec_from_file_location("_dmb_outcome_runner", path)
    module = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(module)
    return module


def outcome(stdout, returncode):
    parsed = runner().parse_tap(stdout, returncode)
    return {"passed": parsed["pass"], "total": len(parsed["results"]), "exit": parsed["exit"],
            "failed": sorted(r["name"] for r in parsed["results"] if not r["ok"]),
            "passing": sorted(r["name"] for r in parsed["results"] if r["ok"])}


def saved_outcome(measurement):
    hidden = measurement["hidden"]
    return {key: sorted(hidden[key]) if key in ("failed", "passing") else hidden[key]
            for key in ("passed", "total", "exit", "failed", "passing")}


def stable_output(stdout):
    return re.sub(r"(?m)^(\s*(?:# )?duration_ms:?)\s+[0-9.]+\s*$", r"\1 <elapsed>", stdout)


def frozen_oracle(measurements, attempt):
    key_path = measurements.parent / "key.json"
    key = json.loads(key_path.read_text(encoding="utf-8")) if key_path.exists() else {}
    oracle = key.get("oracle")
    saved = json.loads(measurements.read_text(encoding="utf-8"))[attempt]["hidden"]
    if "approved" in saved and oracle is None:
        raise ValueError("saved approval requires its original frozen oracle")
    if oracle is not None and oracle.get("digest") != runner().oracle_digest(oracle):
        raise ValueError("frozen oracle digest mismatch")
    return oracle, key


def input_binding(task, candidate, measurements, attempt, image, timeout):
    oracle, key = frozen_oracle(measurements, attempt)
    if oracle is not None:
        expected = oracle["checks"]
        current = {name: (task / "hidden" / name).read_text(encoding="utf-8")
                   for name in files_in(task / "hidden")}
        if expected != current:
            raise ValueError("original frozen oracle no longer matches hidden checks")
    base = files_in(task / "project", EXCLUDED)
    final = files_in(candidate, EXCLUDED)
    patch = {name: [base.get(name), final.get(name)] for name in sorted(base.keys() | final.keys())
             if base.get(name) != final.get(name)}
    return {"task": files_in(task, EXCLUDED), "base": digest(base), "candidate": digest(final),
            "patch": digest(patch), "oracle": digest(files_in(task / "hidden")),
            "measurement": hashlib.sha256(measurements.read_bytes()).hexdigest(),
            "image": local_image(image),
            "command": digest(isolation_command("<candidate>", "<oracle>", image, "<fresh>",
                                                oracle_tests(task / "hidden"))),
            "verifier": hashlib.sha256(Path(__file__).read_bytes() + Path(__file__).with_name("run.py").read_bytes()).hexdigest(),
            "timeout": timeout, "key": digest(key),
            "baseline_command": digest(sorted(oracle["specs"])) if oracle is not None else None}


def restore_specs(staged, specs):
    for name, text in specs.items():
        relative = Path(name)
        if relative.is_absolute() or ".." in relative.parts or ":" in name or "\\" in name:
            raise ValueError("unsafe frozen spec path")
        path = staged / relative
        path.parent.mkdir(parents=True, exist_ok=True)
        path.write_text(text, encoding="utf-8")


def execute_attempt(task, candidate, image, timeout, oracle):
    with staged_project(candidate) as staged:
        code, stdout = _run_staged(staged, task / "hidden", image, timeout, oracle_tests(task / "hidden"))
        if oracle is None:
            return outcome(stdout, code), stdout
        restore_specs(staged, oracle["specs"])
        base_code, base_stdout = _run_staged(staged, task / "hidden", image, timeout, sorted(oracle["specs"]))
        module = runner()
        verdict = module.hidden_verdict(module.parse_tap(stdout, code),
                                        module.parse_tap(base_stdout, base_code), oracle)
        return verdict, stdout + "\n# replay baseline output\n" + base_stdout


def seal_attempt(task, candidate, measurements, attempt, receipt, image, timeout=60):
    task, candidate = safe_directory(task), safe_directory(candidate)
    measurements = Path(measurements).absolute()
    image = local_image(image)
    binding = input_binding(task, candidate, measurements, attempt, image, timeout)
    oracle, _ = frozen_oracle(measurements, attempt)
    actual, stdout = execute_attempt(task, candidate, image, timeout, oracle)
    measurement = json.loads(measurements.read_text(encoding="utf-8"))[attempt]
    expected = measurement["hidden"] if oracle is not None else saved_outcome(measurement)
    if actual != expected:
        raise ValueError(f"saved verdict mismatch: saved={expected}, executed={actual}")
    if binding != input_binding(task, candidate, measurements, attempt, image, timeout):
        raise ValueError("inputs changed during sealing")
    record = {"schema": 1, "task": str(task), "candidate": str(candidate),
              "measurements": str(measurements), "attempt": attempt, "binding": binding,
              "verdict": actual, "stdout": stdout, "output": digest(stable_output(stdout))}
    record["seal"] = digest(record)
    with Path(receipt).open("x", encoding="utf-8") as stream:
        json.dump(record, stream, indent=2)
    return actual


def replay_attempt(receipt):
    record = json.loads(Path(receipt).read_text(encoding="utf-8"))
    seal = record.pop("seal")
    if record.get("schema") != 1 or digest(record) != seal:
        raise ValueError("replay seal was modified")
    task, candidate, measurements = (Path(record[key]) for key in ("task", "candidate", "measurements"))
    image, timeout = record["binding"]["image"], record["binding"]["timeout"]
    binding = input_binding(task, candidate, measurements, record["attempt"], image, timeout)
    if binding != record["binding"]:
        raise ValueError("replay inputs changed")
    oracle, _ = frozen_oracle(measurements, record["attempt"])
    actual, stdout = execute_attempt(task, candidate, image, timeout, oracle)
    if actual != record["verdict"] or digest(stable_output(stdout)) != record["output"]:
        raise ValueError("reexecuted verdict or output mismatch")
    if binding != input_binding(task, candidate, measurements, record["attempt"], image, timeout):
        raise ValueError("inputs changed during replay")
    return actual


def seal_from_args(args):
    if args.task_dir is not None:
        if args.candidate_dir is None or args.measurements is None or args.run_id is not None:
            raise ValueError("--task-dir requires --candidate-dir and --measurements, without --run-id")
        task, candidate, measurements = args.task_dir, args.candidate_dir, args.measurements
    else:
        if args.candidate_dir is not None or args.measurements is not None:
            raise ValueError("explicit input paths require --task-dir")
        paths = runner().task_paths(args.task, args.run_id)
        key = json.loads(paths.key.read_text(encoding="utf-8"))
        task = paths.home
        candidate = Path(key["candidates"][args.candidate]["folder"])
        measurements = paths.runs / "measurements.json"
    return seal_attempt(task, candidate, measurements, args.candidate, args.receipt, args.image, args.timeout)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    sub = parser.add_subparsers(dest="action", required=True)
    seal = sub.add_parser("seal")
    task = seal.add_mutually_exclusive_group(required=True)
    task.add_argument("--task")
    task.add_argument("--task-dir", type=Path)
    seal.add_argument("--candidate-dir", type=Path)
    seal.add_argument("--measurements", type=Path)
    seal.add_argument("--run-id")
    seal.add_argument("--candidate", required=True)
    seal.add_argument("--image", default="node:24-slim")
    seal.add_argument("--timeout", type=int, default=60)
    seal.add_argument("--receipt", type=Path, required=True)
    replay = sub.add_parser("replay")
    replay.add_argument("--receipt", type=Path, required=True)
    args = parser.parse_args()
    try:
        if args.action == "replay":
            result = replay_attempt(args.receipt)
        else:
            result = seal_from_args(args)
        print(json.dumps(result, sort_keys=True))
        return 0
    except (ValueError, KeyError, OSError, RuntimeError, subprocess.SubprocessError) as error:
        print(f"replay failed: {error}", file=sys.stderr)
        return 1


if __name__ == "__main__":
    sys.exit(main())
