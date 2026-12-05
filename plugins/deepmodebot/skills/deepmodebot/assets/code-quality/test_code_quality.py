#!/usr/bin/env python3
"""Unit tests for standalone polyglot code_quality.py."""
from __future__ import annotations

import importlib.util
import json
from pathlib import Path
import subprocess
import sys
import tempfile
import unittest

sys.dont_write_bytecode = True

HERE = Path(__file__).resolve().parent
SCRIPT = HERE / "code_quality.py"
SPEC = importlib.util.spec_from_file_location("code_quality", SCRIPT)
cq = importlib.util.module_from_spec(SPEC)
sys.modules[SPEC.name] = cq
SPEC.loader.exec_module(cq)

def _git(repo: Path, *args: str) -> None:
    subprocess.run(
        ["git", "-C", str(repo), *args],
        check=True,
        capture_output=True,
        text=True,
        timeout=20,
    )


class CodeQualityPythonTests(unittest.TestCase):
    def test_cognitive_and_nesting_drop_with_guard_clauses(self) -> None:
        nested = """
def cost_bad(o):
    if o.paid:
        if o.in_stock:
            if o.express:
                return 20
            else:
                return 5
        else:
            return 0
    else:
        return 0
"""
        flat = """
def cost_good(o):
    if not o.paid or not o.in_stock:
        return 0
    if o.express:
        return 20
    return 5
"""
        bad = cq.analyze_source("order.py", nested)[0]
        good = cq.analyze_source("order.py", flat)[0]
        self.assertEqual(bad.cognitive, 9)
        self.assertEqual(bad.nesting, 3)
        self.assertEqual(good.cognitive, 3)
        self.assertEqual(good.nesting, 1)
        self.assertLess(good.cognitive, bad.cognitive)

    def test_npath_multiplies_sequential_branches_and_handles_bigint(self) -> None:
        seq = """
def flags(a, b, c):
    out = []
    if a:
        out.append("a")
    if b:
        out.append("b")
    if c:
        out.append("c")
    return out
"""
        fn = cq.analyze_source("flags.py", seq)[0]
        self.assertEqual(fn.npath, 8)
        self.assertEqual(fn.cyclomatic, 4)

        # 1100 sequential branches -> 2^1100 exceeds both u64::MAX and float64 max
        many_ifs = "def huge(xs):\n" + "".join(f"    if xs[{i}]:\n        pass\n" for i in range(1100)) + "    return 1\n"
        huge = cq.analyze_source("huge.py", many_ifs)[0]
        self.assertEqual(huge.npath, 2**1100)
        self.assertTrue(cq._fmt_int(huge.npath).startswith(">1e33"))
        self.assertTrue(cq._fmt_avg(cq._safe_avg([huge.npath, 1])).startswith(">1e33"))

    def test_comprehension_mirrors_functional_pipeline_not_imperative_loop(self) -> None:
        imperative = """
def active_names_bad(users):
    out = []
    for u in users:
        if u.active:
            out.append(u.name)
    return out
"""
        functional = """
def active_names_good(users):
    return [u.name for u in users if u.active]
"""
        bad = cq.analyze_source("users.py", imperative)[0]
        good = cq.analyze_source("users.py", functional)[0]
        self.assertEqual(bad.cognitive, 3)
        self.assertEqual(good.cognitive, 0)
    def test_trivial_wrapper_detected_and_real_helper_not_flagged(self) -> None:
        src = """
def shipping_cost(weight, dist):
    return 2.5 + weight * 0.8 + dist * 0.01

def calculate_shipping(weight, dist):
    return shipping_cost(weight, dist)

def discounted_shipping(weight, dist):
    return shipping_cost(weight, dist) * 0.9
"""
        fns = {f.name: f for f in cq.analyze_source("ship.py", src)}
        self.assertFalse(fns["shipping_cost"].trivial_wrapper)
        self.assertTrue(fns["calculate_shipping"].trivial_wrapper)
        self.assertFalse(fns["discounted_shipping"].trivial_wrapper)

    def test_structural_erosion_high_cc_mass_share(self) -> None:
        # One monster function (CC > 10) vs one simple function
        branches = "".join(f"    if x == {i}:\n        return {i}\n" for i in range(12))
        src = f"def god(x):\n{branches}    return -1\n\ndef simple(x):\n    return x + 1\n"
        fns = cq.analyze_source("app.py", src)
        er = cq._compute_erosion(fns)
        self.assertGreater(er["high_cc_mass_pct"], 80.0)
        self.assertGreater(er["mass_cc"], 0.0)


class CodeQualityBraceLanguageTests(unittest.TestCase):
    def test_typescript_rust_go_baml_extraction_and_metrics(self) -> None:
        ts_src = """
export function costBad(o: Order): number {
  if (o.paid) {
    if (o.inStock) {
      if (o.express) { return 20; } else { return 5; }
    } else { return 0; }
  } else { return 0; }
}

export const activeNames = (users: User[]) => {
  return users.filter(u => u.active).map(u => u.name);
};
"""
        ts_fns = {f.name: f for f in cq.analyze_source("order.ts", ts_src)}
        self.assertIn("costBad", ts_fns)
        self.assertIn("activeNames", ts_fns)
        self.assertEqual(ts_fns["costBad"].cognitive, 9)
        self.assertEqual(ts_fns["costBad"].nesting, 3)
        self.assertEqual(ts_fns["activeNames"].cognitive, 0)

        rs_src = """
/* nested /* comment with if (x) {} */ still comment */
pub fn dispatch(code: u32) -> &'static str {
    match code {
        1 => "one",
        2 => "two",
        3 => "three",
        _ => "other",
    }
}
"""
        rs_fns = {f.name: f for f in cq.analyze_source("lib.rs", rs_src)}
        self.assertIn("dispatch", rs_fns)
        self.assertEqual(rs_fns["dispatch"].cognitive, 1)
        self.assertEqual(rs_fns["dispatch"].cyclomatic, 4)

        go_src = """
func (s *Store) Check(a bool, b bool, c bool) string {
    res := ""
    if a { res += "a" }
    if b { res += "b" }
    if c { res += "c" }
    return res
}
"""
        go_fns = {f.name: f for f in cq.analyze_source("store.go", go_src)}
        self.assertIn("Store.Check", go_fns)
        self.assertEqual(go_fns["Store.Check"].npath, 8)

        baml_src = """
function label(status: Status) -> string {
    match (status) {
        Status.Open => "open",
        Status.Paused => "paused",
        Status.Closed => "closed",
    }
}
"""
        baml_fns = {f.name: f for f in cq.analyze_source("status.baml", baml_src)}
        self.assertIn("label", baml_fns)
        self.assertEqual(baml_fns["label"].exits, 1)

    def test_unmatched_angle_in_type_header_terminates_and_path_filter_scopes_scan(self) -> None:
        # Regression: `<` inside a class/JSX header without matching `>` before `{` must never loop.
        weird_tsx = "class Widget extends Base<Props { render() { return <div />; } }\n"
        fns = cq.analyze_source("widget.tsx", weird_tsx)
        self.assertIsInstance(fns, list)

        with tempfile.TemporaryDirectory() as td:
            repo = Path(td)
            (repo / "a.py").write_text("def only_a(x):\n    return x\n", encoding="utf-8")
            (repo / "b.py").write_text("def only_b(x):\n    return x\n", encoding="utf-8")
            proc = subprocess.run(
                [sys.executable, "-B", str(SCRIPT), "--root", str(repo), "a.py", "--functions", "--json"],
                capture_output=True, text=True, timeout=10,
            )
            self.assertEqual(proc.returncode, 0, proc.stderr)
            data = json.loads(proc.stdout)
            self.assertEqual([f["name"] for f in data["functions"]], ["only_a"])


class CodeQualityDiffAndCliTests(unittest.TestCase):
    def test_significance_thresholds_match_compare_contract(self) -> None:
        self.assertFalse(cq.MetricChange("cognitive", 4, 6).significant())
        self.assertTrue(cq.MetricChange("cognitive", 4, 7).significant())
        self.assertFalse(cq.MetricChange("nesting", 2, 3).significant())
        self.assertTrue(cq.MetricChange("nesting", 2, 4).significant())
        self.assertFalse(cq.MetricChange("npath", 1, 2).significant())
        self.assertFalse(cq.MetricChange("npath", 6, 10).significant())
        self.assertTrue(cq.MetricChange("npath", 4, 8).significant())

    def test_git_diff_and_cli_always_exit_zero(self) -> None:
        with tempfile.TemporaryDirectory() as td:
            repo = Path(td)
            _git(repo, "init")
            _git(repo, "config", "user.email", "test@example.com")
            _git(repo, "config", "user.name", "Test")
            (repo / "src").mkdir()
            app = repo / "src" / "app.py"
            app.write_text("def handle(x):\n    if x > 0:\n        return x\n    return 0\n", encoding="utf-8")
            _git(repo, "add", ".")
            _git(repo, "commit", "-m", "base")

            # Introduce significant complexity regression
            app.write_text(
                "def handle(x, a, b, c):\n"
                "    if x > 0:\n"
                "        if a:\n"
                "            if b:\n"
                "                if c:\n"
                "                    return 1\n"
                "                else:\n"
                "                    return 2\n"
                "    return 0\n",
                encoding="utf-8",
            )

            proc = subprocess.run(
                [sys.executable, "-B", str(SCRIPT), "diff", "--root", str(repo), "--base", "HEAD", "--json"],
                capture_output=True,
                text=True,
                timeout=20,
            )
            self.assertEqual(proc.returncode, 0, proc.stderr)
            data = json.loads(proc.stdout)
            self.assertEqual(len(data["significant_worse"]), 1)
            self.assertEqual(data["significant_worse"][0]["name"], "handle")

            # Also verify overview & --functions CLI views exit 0
            for extra in ([], ["--functions"], ["--files"], ["--json"]):
                run = subprocess.run(
                    [sys.executable, "-B", str(SCRIPT), "--root", str(repo), *extra],
                    capture_output=True,
                    text=True,
                    timeout=20,
                )
                self.assertEqual(run.returncode, 0, run.stderr)
                self.assertTrue(run.stdout.strip())


if __name__ == "__main__":
    unittest.main()
