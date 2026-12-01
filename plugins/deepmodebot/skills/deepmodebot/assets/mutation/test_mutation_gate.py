from hashlib import sha256
import importlib.util
import json
import os
from pathlib import Path
import shutil
import subprocess
import sys
import tempfile
import unittest


GATE = Path(__file__).with_name("mutation_gate.py").resolve()
PROJECT = GATE.parents[6]
SPEC = importlib.util.spec_from_file_location("mutation_gate_under_test", GATE)
mg = importlib.util.module_from_spec(SPEC)
SPEC.loader.exec_module(mg)

BASE_APP = "def classify(age, member):\n    return 'adult'\n"
APP = """def classify(age, member):
    if age < 18:
        return "minor"
    if member and age >= 65:
        return "senior"
    return "adult"
"""
STRONG = """import unittest
from app import classify


class Classify(unittest.TestCase):
    def test_minor(self):
        self.assertEqual(classify(17, False), "minor")

    def test_adult_boundary(self):
        self.assertEqual(classify(18, False), "adult")
        self.assertEqual(classify(30, False), "adult")

    def test_senior(self):
        self.assertEqual(classify(65, True), "senior")
        self.assertEqual(classify(64, True), "adult")

    def test_non_member_senior_age(self):
        self.assertEqual(classify(65, False), "adult")
"""
HOLLOW = """import unittest
from app import classify


class Classify(unittest.TestCase):
    def test_runs(self):
        self.assertEqual(classify(30, False), "adult")
        self.assertEqual(classify(10, False), "minor")
"""
BASE_CALC = "export function within() { return false; }\n"
CALC = """import { LOW } from "./node_modules/dep/index.mjs";

export function within(n, hi) {
  return n >= LOW && n <= hi;
}
"""
CALC_STRONG = """import test from "node:test";
import assert from "node:assert/strict";
import { within } from "./calc.mjs";

test("bounds", () => {
  assert.equal(within(5, 10), true);
  assert.equal(within(0, 10), true);
  assert.equal(within(10, 10), true);
  assert.equal(within(-1, 10), false);
  assert.equal(within(11, 10), false);
});
"""
CALC_HOLLOW = """import test from "node:test";
import assert from "node:assert/strict";
import { within } from "./calc.mjs";

test("middle", () => {
  assert.equal(within(5, 10), true);
});
"""

BASE_CLAMP = "def clamp(x, lo, hi):\n    return x\n"
CLAMP = """def clamp(x, lo, hi):
    if x < lo:
        return lo
    if x > hi:
        return hi
    return x
"""
CLAMP_STRONG = """import unittest
from clamp import clamp


class Clamp(unittest.TestCase):
    def test_mid(self):
        self.assertEqual(clamp(5, 0, 10), 5)

    def test_below(self):
        self.assertEqual(clamp(-3, 0, 10), 0)

    def test_above(self):
        self.assertEqual(clamp(15, 0, 10), 10)

    def test_edges(self):
        self.assertEqual(clamp(0, 0, 10), 0)
        self.assertEqual(clamp(10, 0, 10), 10)
"""
CLAMP_HOLLOW = """import unittest
from clamp import clamp


class Clamp(unittest.TestCase):
    def test_mid(self):
        self.assertEqual(clamp(5, 0, 10), 5)
"""


class GateCase(unittest.TestCase):
    def setUp(self):
        scratch = PROJECT / ".scratch" / "tmp"
        scratch.mkdir(parents=True, exist_ok=True)
        workspace = self.enterContext(tempfile.TemporaryDirectory(prefix="test-mutation-", dir=scratch))
        self.root = Path(workspace) / "repo with spaces"
        self.root.mkdir()
        self.env = dict(os.environ, TMPDIR=workspace, TMP=workspace, TEMP=workspace, PYTHONDONTWRITEBYTECODE="1",
                        PYTEST_DISABLE_PLUGIN_AUTOLOAD="1")
        self.git("init", "-q")
        self.write(".gitignore", ".scratch/\n__pycache__/\n.pytest_cache/\nnode_modules/\n")

    def git(self, *args):
        return subprocess.check_output(["git", *args], cwd=self.root, env=self.env, text=True,
                                       stderr=subprocess.STDOUT, timeout=20)

    def write(self, path, text):
        target = self.root / path
        target.parent.mkdir(parents=True, exist_ok=True)
        target.write_text(text, encoding="utf-8", newline="\n")

    def commit(self):
        self.git("add", "-A")
        self.git("-c", "user.name=Mutation Fixture", "-c", "user.email=mutation@example.invalid",
                 "-c", "commit.gpgsign=false", "commit", "-qm", "fixture")
        return self.git("rev-parse", "HEAD").strip()

    def python_repo(self, test):
        self.write("app.py", BASE_APP)
        base = self.commit()
        self.write("app.py", APP)
        self.write("test_app.py", test)
        return base

    def clamp_repo(self, test):
        self.write("clamp.py", BASE_CLAMP)
        base = self.commit()
        self.write("clamp.py", CLAMP)
        self.write("test_clamp.py", test)
        return base

    def snapshot(self):
        files = {}
        for path in sorted(self.root.rglob("*")):
            relative = path.relative_to(self.root).as_posix()
            if path.is_file() and relative.split("/")[0] not in {".git", ".scratch"}:
                files[relative] = sha256(path.read_bytes()).hexdigest()
        return files, self.git("status", "--porcelain=v1", "--untracked-files=all")

    def leftovers(self):
        tmp = self.root / ".scratch" / "tmp"
        return sorted(p.name for p in tmp.glob("mutate-*")) if tmp.exists() else []

    def gate(self, base, *args, status=0, via_node=False):
        launcher = (["node", str(PROJECT / "bin" / "deepmodebot.mjs"), "gate", "mutate"] if via_node
                    else [sys.executable, "-B", str(GATE)])
        command = [*launcher, "run", "--root", str(self.root), "--base", base, "--json", *args]
        run = subprocess.run(command, env=self.env, cwd=self.root, capture_output=True, text=True,
                             encoding="utf-8", timeout=300)
        self.assertEqual(run.returncode, status, run.stdout + run.stderr)
        return json.loads(run.stdout)


class Verdicts(GateCase):
    def test_strong_tests_kill_every_mutant(self):
        base = self.python_repo(STRONG)
        before = self.snapshot()
        result = self.gate(base, "--max-mutants", "50")
        self.assertTrue(result["ok"], result)
        self.assertEqual(result["score"], 1.0)
        self.assertEqual(result["survived"], [])
        self.assertEqual(result["survived_boundary"], [])
        self.assertEqual(result["invalid"], 0)
        self.assertGreaterEqual(result["killed"], 8)
        self.assertEqual({m["status"] for m in result["mutants"]}, {"killed"})
        operators = {m["operator"] for m in result["mutants"]}
        self.assertTrue({"rel-swap", "logic-swap", "guard-true", "guard-false", "return-const"} <= operators, operators)
        self.assertEqual(self.snapshot(), before)
        self.assertEqual(self.leftovers(), [])

    def test_hollow_tests_leave_named_survivors(self):
        base = self.python_repo(HOLLOW)
        before = self.snapshot()
        result = self.gate(base, "--max-mutants", "50", "--min-score", "1", status=1)
        self.assertFalse(result["ok"])
        self.assertLess(result["score"], 1.0)
        boundary = [m for m in result["survived_boundary"] if m["line"] == 2]
        self.assertEqual(len(boundary), 1, result["survived_boundary"])
        self.assertEqual((boundary[0]["file"], boundary[0]["operator"], boundary[0]["original"], boundary[0]["mutated"]),
                         ("app.py", "rel-swap", "if age < 18:", "if age <= 18:"))
        self.assertEqual({m["operator"] for m in result["survived"]} & {"rel-swap"}, set())
        self.assertIn("survived-boundary: app.py:2: if age < 18: => if age <= 18: (rel-swap)", result["violations"])
        self.assertEqual(self.snapshot(), before)
        self.assertEqual(self.leftovers(), [])

    def test_min_score_tolerates_survivors_without_hiding_them(self):
        base = self.python_repo(HOLLOW)
        result = self.gate(base, "--max-mutants", "50", "--min-score", "0.1")
        self.assertTrue(result["ok"], result)
        self.assertTrue(result["survived"] or result["survived_boundary"])
        self.assertTrue(any(note.startswith("survivors-tolerated") for note in result["notes"]))

    def test_clamp_strong_suite_passes_at_default_despite_equivalent_boundary_survivors(self):
        base = self.clamp_repo(CLAMP_STRONG)
        result = self.gate(base)
        self.assertTrue(result["ok"], result)
        self.assertAlmostEqual(result["score"], 4 / 6)
        self.assertEqual(result["survived"], [])
        self.assertEqual({m["original"] for m in result["survived_boundary"]}, {"if x < lo:", "if x > hi:"})
        self.assertEqual({m["operator"] for m in result["survived_boundary"]}, {"rel-swap"})
        self.assertTrue(any(note.startswith("survivors-tolerated") for note in result["notes"]), result["notes"])
        self.gate(base, "--min-score", "1.0", status=1)

    def test_clamp_hollow_suite_fails_at_default_with_non_boundary_survivors(self):
        base = self.clamp_repo(CLAMP_HOLLOW)
        result = self.gate(base, status=1)
        self.assertAlmostEqual(result["score"], 2 / 6)
        self.assertTrue(result["survived"], result)
        self.assertEqual({m["operator"] for m in result["survived"]}, {"guard-false"})
        self.assertEqual(len(result["survived_boundary"]), 2)
        self.assertEqual(sum(v.startswith("survived-mutant: ") for v in result["violations"]), 2)
        self.assertEqual(sum(v.startswith("survived-boundary: ") for v in result["violations"]), 2)

    def test_mutant_limit_and_seed_are_deterministic(self):
        base = self.python_repo(STRONG)
        first = self.gate(base, "--max-mutants", "3", "--seed", "5")
        again = self.gate(base, "--max-mutants", "3", "--seed", "5")
        self.assertEqual(len(first["mutants"]), 3)
        self.assertEqual(first["mutants"], again["mutants"])

    def test_untracked_and_tracked_changes_are_both_mutated(self):
        self.write("app.py", BASE_APP)
        self.write("keep.py", "def keep(x):\n    return x\n")
        base = self.commit()
        self.write("keep.py", "def keep(x):\n    return x + 1\n")
        self.write("app.py", APP)
        self.write("test_app.py", STRONG + "\n\nclass Keep(unittest.TestCase):\n    def test_keep(self):\n"
                   "        from keep import keep\n        self.assertEqual(keep(1), 2)\n")
        result = self.gate(base, "--max-mutants", "50")
        self.assertEqual({m["file"] for m in result["mutants"]}, {"app.py", "keep.py"})

    def test_unchanged_lines_are_never_mutated(self):
        self.write("app.py", APP)
        self.write("test_app.py", STRONG)
        base = self.commit()
        self.write("app.py", APP.replace('"adult"', '"grown"'))
        self.write("test_app.py", STRONG.replace('"adult"', '"grown"'))
        result = self.gate(base, "--max-mutants", "50")
        self.assertEqual({m["line"] for m in result["mutants"]}, {6})


class FailClosed(GateCase):
    def test_red_baseline_fails_before_any_mutant(self):
        base = self.python_repo(STRONG.replace('"minor"', '"kid"'))
        result = self.gate(base, status=1)
        self.assertTrue(result["violations"][0].startswith("baseline-red"), result)
        self.assertEqual(result["mutants"], [])
        self.assertEqual(self.leftovers(), [])

    def test_unrunnable_test_command_fails_and_cleans_up(self):
        base = self.python_repo(STRONG)
        result = self.gate(base, "--test-cmd", "no-such-binary-for-mutation-gate", status=1)
        self.assertTrue(result["violations"][0].startswith("test-command-error"), result)
        self.assertEqual(self.leftovers(), [])

    def test_timeout_is_its_own_violation_and_cleans_up(self):
        self.write("spin.py", "def count(n):\n    i = 0\n    while i != n:\n        i = i + 2\n    return i\n")
        base = self.commit()
        self.write("spin.py", "def count(n):\n    i = 0\n    while i != n:\n        i = i + 1\n    return i\n")
        self.write("test_spin.py", "import unittest\nfrom spin import count\n\n\nclass Spin(unittest.TestCase):\n"
                   "    def test_count(self):\n        self.assertEqual(count(3), 3)\n")
        result = self.gate(base, "--timeout", "4", status=1)
        self.assertEqual([m["status"] for m in result["mutants"]], ["timeout"])
        self.assertTrue(result["violations"][0].startswith("timeout: spin.py:4:"), result)
        self.assertEqual(result["survived"], [])
        self.assertEqual(result["score"], 0.0)
        self.assertEqual(self.leftovers(), [])

    def test_source_change_without_mutable_lines_fails_closed(self):
        self.write("app.py", "LIMIT = 4\n")
        self.write("test_app.py", STRONG)
        base = self.commit()
        self.write("app.py", "LIMIT = 5\n")
        result = self.gate(base, status=1)
        self.assertIn("no-mutable-lines", result["notes"])
        self.assertTrue(result["violations"][0].startswith("no-mutable-lines"), result)

    def test_unsupported_language_change_is_not_waved_through(self):
        self.write("tool.sh", "echo a\n")
        base = self.commit()
        self.write("tool.sh", "echo b\n")
        result = self.gate(base, status=1)
        self.assertTrue(result["violations"][0].startswith("no-mutable-lines"), result)
        self.assertIn("unsupported-language: tool.sh", result["notes"])

    def test_docs_config_and_tests_only_pass_with_note(self):
        self.write("app.py", APP)
        self.write("test_app.py", HOLLOW)
        self.write("README.md", "a\n")
        base = self.commit()
        self.write("README.md", "b\n")
        self.write("test_app.py", STRONG)
        self.write("settings.json", "{}\n")
        result = self.gate(base)
        self.assertTrue(result["ok"], result)
        self.assertIn("no-mutable-lines", result["notes"])
        self.assertIsNone(result["score"])

    def test_bad_base_fails_closed(self):
        self.python_repo(STRONG)
        result = self.gate("no-such-revision", status=1)
        self.assertTrue(result["violations"][0].startswith("mutation-error"), result)

    def test_option_bounds_are_rejected(self):
        base = self.python_repo(STRONG)
        for flag, value in (("--max-mutants", "0"), ("--min-score", "1.5"), ("--min-score", "-0.1")):
            run = subprocess.run([sys.executable, "-B", str(GATE), "run", "--root", str(self.root), "--base", base,
                                  flag, value], env=self.env, capture_output=True, text=True, timeout=30)
            self.assertEqual(run.returncode, 2, (flag, value, run.stderr))


class JavaScript(GateCase):
    def js_repo(self, test):
        self.write("node_modules/dep/index.mjs", "export const LOW = 0;\n")
        self.write("calc.mjs", BASE_CALC)
        base = self.commit()
        self.write("calc.mjs", CALC)
        self.write("calc.test.mjs", test)
        return base

    def test_strong_js_tests_kill_all_and_dependencies_survive_cleanup(self):
        base = self.js_repo(CALC_STRONG)
        before = self.snapshot()
        result = self.gate(base, "--max-mutants", "50", via_node=True)
        self.assertTrue(result["ok"], result)
        self.assertEqual({m["operator"] for m in result["mutants"]}, {"rel-swap", "logic-swap"})
        self.assertEqual(self.snapshot(), before)
        self.assertTrue((self.root / "node_modules" / "dep" / "index.mjs").is_file())
        self.assertEqual(self.leftovers(), [])

    def test_baseline_that_executes_no_tests_fails_closed(self):
        self.write("node_modules/dep/index.mjs", "export const LOW = 0;\n")
        self.write("calc.mjs", BASE_CALC)
        base = self.commit()
        self.write("calc.mjs", CALC)
        result = self.gate(base, via_node=True, status=1)
        self.assertTrue(result["violations"][0].startswith("baseline-red"), result)
        self.assertEqual(result["mutants"], [])
        self.assertEqual(self.leftovers(), [])

    def test_hollow_js_tests_leave_survivors(self):
        base = self.js_repo(CALC_HOLLOW)
        result = self.gate(base, "--max-mutants", "50", "--min-score", "1", via_node=True, status=1)
        self.assertTrue(any(m["operator"] == "rel-swap" and m["original"] == "return n >= LOW && n <= hi;"
                            for m in result["survived_boundary"]), result["survived_boundary"])


@unittest.skipUnless(shutil.which("go"), "go toolchain not installed")
class Go(GateCase):
    def test_uncompilable_mutants_are_invalid_and_replaced(self):
        self.write("go.mod", "module example.com/label\n\ngo 1.21\n")
        self.write("label.go", "package label\n\nfunc Label(n int, name string) string { return name }\n")
        base = self.commit()
        self.write("label.go", "package label\n\nfunc Label(n int, name string) string {\n\tif n > 0 {\n"
                   "\t\treturn name + \"!\"\n\t}\n\treturn name\n}\n")
        self.write("label_test.go", "package label\n\nimport \"testing\"\n\nfunc TestLabel(t *testing.T) {\n"
                   "\tif Label(1, \"x\") != \"x!\" || Label(0, \"x\") != \"x\" || Label(-1, \"x\") != \"x\" {\n"
                   "\t\tt.Fatal(\"label\")\n\t}\n}\n")
        result = self.gate(base, "--max-mutants", "50", "--timeout", "120")
        self.assertTrue(result["ok"], result)
        self.assertGreaterEqual(result["invalid"], 1)
        self.assertEqual(result["survived"], [])
        self.assertTrue(any(m["status"] == "invalid" and m["operator"] == "arith-swap" for m in result["mutants"]))


class Sites(unittest.TestCase):
    def sites(self, lang, line):
        masked = mg.mask(line, lang)
        return [(line[s:e], r, op) for s, e, r, op in mg.find_sites(masked, lang)]

    def test_strings_comments_and_docstrings_are_never_mutated(self):
        self.assertEqual(self.sites("python", 'x = "a == b and c"  # d != e or f'), [])
        self.assertEqual(self.sites("python", 'x = f"{a} - {b} == True"'), [])
        self.assertEqual(self.sites("python", '"""\nif a == b:\n"""'), [])
        self.assertEqual(self.sites("js", 'const s = `${a + b} == ${c}`; // a && b'), [])
        self.assertEqual(self.sites("js", "const re = /a < b|c > d/.test(s);"), [])
        self.assertEqual(self.sites("rust", "let s = r#\"a == \"b\"#; /* x && y /* z == 1 */ w */"), [])
        self.assertEqual(self.sites("go", "s := `a == b`"), [])

    def test_unary_and_non_operators_are_left_alone(self):
        for lang, line in (("python", "x = -1"), ("python", "def f(a) -> int: return a"),
                           ("python", "y = 1e-5"), ("python", "z = a[1:-1]"), ("python", "w = x ** -y"),
                           ("js", "i++; j--; k += 1; const f = (a) => a;"), ("js", "let v: Array<string> = [];"),
                           ("rust", "fn f<'a>(x: &'a str) -> &'a str { let c = '<'; x }"),
                           ("rust", "let v = vec![1]; println!(\"{}\", v.len());"),
                           ("go", "ch <- v"), ("js", "return -x;")):
            self.assertEqual([s for s in self.sites(lang, line) if s[2] in {"arith-swap", "rel-swap", "drop-not"}], [],
                             (lang, line))

    def test_each_operator_family_produces_the_documented_swap(self):
        cases = [("python", "a == b", ("==", "!=", "eq-swap")), ("python", "a != b", ("!=", "==", "eq-swap")),
                 ("python", "a < b", ("<", "<=", "rel-swap")), ("python", "a >= b", (">=", ">", "rel-swap")),
                 ("python", "a and b", ("and", "or", "logic-swap")), ("python", "a or b", ("or", "and", "logic-swap")),
                 ("python", "a + b", ("+", "-", "arith-swap")), ("python", "x = True", ("True", "False", "bool-swap")),
                 ("python", "if not a: pass", ("not ", "", "drop-not")),
                 ("js", "a === b", ("===", "!==", "eq-swap")), ("js", "a && b", ("&&", "||", "logic-swap")),
                 ("js", "a || b", ("||", "&&", "logic-swap")), ("js", "x = a - b", ("-", "+", "arith-swap")),
                 ("js", "x = !a", ("!", "", "drop-not")), ("js", "x = false", ("false", "true", "bool-swap")),
                 ("go", "if a > b {", (">", ">=", "rel-swap")), ("rust", "let c = a <= b;", ("<=", "<", "rel-swap"))]
        for lang, line, expected in cases:
            self.assertIn(expected, self.sites(lang, line), (lang, line))

    def test_guards_and_return_constants(self):
        self.assertEqual({(s, r) for s, r, op in self.sites("python", "    if x > 1:") if op.startswith("guard")},
                         {("x > 1", "True"), ("x > 1", "False")})
        self.assertEqual({(s, r) for s, r, op in self.sites("js", "} else if (x) {") if op.startswith("guard")},
                         {("x", "true"), ("x", "false")})
        self.assertEqual([r for s, r, op in self.sites("go", "if x {") if op.startswith("guard")], ["true", "false"])
        self.assertEqual([s for s, r, op in self.sites("go", "if err := f(); err != nil {") if op.startswith("guard")], [])
        self.assertEqual([s for s, r, op in self.sites("rust", "if let Some(v) = x {") if op.startswith("guard")], [])
        self.assertEqual([s for s, r, op in self.sites("python", "if __name__ == '__main__':") if op.startswith("guard")], [])
        self.assertIn(("0", "1", "return-const"), self.sites("python", "    return 0"))
        self.assertIn(("7", "0", "return-const"), self.sites("js", "  return 7;"))
        self.assertIn(('"x"', '""', "return-const"), self.sites("python", '    return "x"'))
        self.assertEqual(self.sites("python", "    return value"), [])

    def test_main_block_and_rust_test_modules_are_excluded(self):
        py = "def f(a):\n    return a == 1\n\n\nif __name__ == '__main__':\n    f(1 == 1)\n"
        self.assertEqual({m.line for m in mg.file_mutants("a.py", "python", py, {1, 2, 5, 6})}, {2})
        rs = "fn f(a: i32) -> bool { a == 1 }\n#[cfg(test)]\nmod tests { fn g(a: i32) -> bool { a == 2 } }\n"
        self.assertEqual({m.line for m in mg.file_mutants("a.rs", "rust", rs, {1, 2, 3})}, {1})

    def test_mutation_never_changes_other_lines_or_line_endings(self):
        text = "a = 1\r\nif a == 1:\r\n    pass\r\n"
        [mutant] = [m for m in mg.file_mutants("a.py", "python", text, {2}) if m.operator == "eq-swap"]
        self.assertEqual(mg.mutated_bytes(text, mutant), b"a = 1\r\nif a != 1:\r\n    pass\r\n")

    def test_selection_is_seeded_and_spreads_across_lines(self):
        text = "".join(f"x{i} = a == {i} and b\n" for i in range(6))
        mutants = mg.file_mutants("a.py", "python", text, set(range(1, 7)))
        self.assertEqual(mg.spread(mutants, 3), mg.spread(list(reversed(mutants)), 3))
        self.assertEqual({m.line for m in mg.spread(mutants, 1)[:6]}, set(range(1, 7)))
        self.assertNotEqual([m.line for m in mg.spread(mutants, 1)], [m.line for m in mg.spread(mutants, 2)])


class Classification(unittest.TestCase):
    def test_paths(self):
        expected = {"src/app.py": "source", "src/app.test.ts": "test", "tests/helper.py": "test", "test/x.js": "test",
                    "pkg/a.spec.js": "test", "pkg/a_test.go": "test", "types/a.d.ts": "docs", "README.md": "docs",
                    "package.json": "docs", ".scratch/x.py": "ignored", "tool.sh": "unsupported", "a/b.rs": "source"}
        for path, kind in expected.items():
            self.assertEqual(mg.classify(path), kind, path)


if __name__ == "__main__":
    unittest.main()
