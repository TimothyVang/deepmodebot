import copy
import hashlib
import json
import os
from pathlib import Path
import shutil
import subprocess
import unittest
from unittest.mock import patch

ROOT = Path(__file__).resolve().parents[2]
CORPUS = Path(__file__).with_name("cases-v2.json")


def _dmb_cmd():
    exe = os.environ.get("DMB_BIN") or shutil.which("dmb")
    return [exe] if exe else ["node", str(ROOT / "bin" / "deepmodebot.mjs")]


def json_digest(value):
    encoded = json.dumps(value, sort_keys=True, separators=(",", ":"), ensure_ascii=False).encode()
    return hashlib.sha256(encoded).hexdigest()


def load_corpus():
    source = CORPUS.read_text(encoding="utf-8")
    native("review-prepare", "--corpus", "-", payload=source)
    return json.loads(source)


def native(*args, payload):
    result = subprocess.run([*_dmb_cmd(), "verify-control", *args], input=payload, capture_output=True,
                            encoding="utf-8", timeout=30, check=False)
    if result.returncode != 0:
        raise ValueError(result.stderr.strip().removeprefix("error: "))
    return result.stdout


def finding(fid, file="src/a.py", line=12):
    return {"id": fid, "file": file, "line": line, "severity": "P1",
            "claim": "a behavior is wrong", "evidence": "specific source evidence"}


def worksheet(case_id, status, error, findings, expected, decisions):
    return {"case_id": case_id, "status": status, "error": error, "expected_bugs": expected,
            "findings": [{"finding": f, "finding_sha256": json_digest(f), **d}
                         for f, d in zip(findings, decisions)]}


class ScoringBehaviorTests(unittest.TestCase):
    def setUp(self):
        self.corpus = {"cases": [
            {"id": "bug", "kind": "bug", "expected_bugs": ["b1", "b2"]},
            {"id": "clean", "kind": "clean", "expected_bugs": []},
            {"id": "failed", "kind": "bug", "expected_bugs": ["b3"]},
            {"id": "failed-clean", "kind": "clean", "expected_bugs": []},
        ]}
        self.run = {"model_requested": "model-a", "model_observed": ["provider/model-a"],
                    "cli": {"version": "18.19.0", "sha256": "cli-hash"}, "mode": "diff-only",
                    "settings": ["--no-tools"], "corpus_sha256": json_digest(self.corpus),
                    "results": [
                        {"case_id": "bug", "status": "valid", "findings": [finding("F1"), finding("F2", line=30), finding("F3", line=40)]},
                        {"case_id": "clean", "status": "valid", "findings": [finding("F1", "src/clean.py")]},
                        {"case_id": "failed", "status": "failed", "error": "timeout", "findings": []},
                        {"case_id": "failed-clean", "status": "failed", "error": "malformed JSON", "findings": []},
                    ]}
        self.adj = {"run_sha256": "run-hash", "corpus_sha256": self.run["corpus_sha256"],
                    "model_requested": self.run["model_requested"], "model_observed": self.run["model_observed"],
                    "cli": self.run["cli"], "mode": self.run["mode"], "settings": self.run["settings"],
                    "cases": [
                        worksheet("bug", "valid", None, self.run["results"][0]["findings"], ["b1", "b2"], [
                            {"maps_to": "b1", "adjudication": "true_positive", "rationale": "maps to distinct bug"},
                            {"maps_to": None, "adjudication": "false_positive", "rationale": "duplicate claim"},
                            {"maps_to": None, "adjudication": "false_positive", "rationale": "unmapped unsupported claim"}]),
                        worksheet("clean", "valid", None, self.run["results"][1]["findings"], [], [
                            {"maps_to": None, "adjudication": "false_positive", "rationale": "clean control has no defect"}]),
                        worksheet("failed", "failed", "timeout", [], ["b3"], []),
                        worksheet("failed-clean", "failed", "malformed JSON", [], [], []),
                    ]}

    def score(self, run=None, adj=None, corpus=None):
        return json.loads(native("review-score", "--stdin", payload=json.dumps({
            "run": run or self.run, "adjudication": adj or self.adj, "corpus": corpus or self.corpus,
            "run_digest": "run-hash",
        }, ensure_ascii=False)))

    def test_duplicate_unmapped_and_clean_findings_are_false_positives(self):
        score = self.score()
        self.assertEqual((score["true_positives"], score["false_positives"]), (1, 3))
        self.assertEqual(score["missed_expected_bugs"], 2)
        self.assertEqual(score["bug_recall"], 1 / 3)
        self.assertEqual(score["clean_case_false_positive_rate"], 1.0)

    def test_duplicate_true_positive_mapping_is_false_positive_not_another_true_positive(self):
        adj = copy.deepcopy(self.adj)
        adj["cases"][0]["findings"][1].update(
            maps_to="b1", adjudication="true_positive", rationale="repeats b1")
        score = self.score(adj=adj)
        self.assertEqual((score["true_positives"], score["false_positives"]), (1, 3))

    def test_failed_bug_remains_a_miss_and_failed_clean_is_not_clean_success(self):
        score = self.score()
        self.assertEqual(score["expected_bug_denominator_including_failures"], 3)
        self.assertEqual(score["failed_bug_cases"], 1)
        self.assertEqual(score["failed_clean_cases"], 1)
        self.assertEqual(score["invalid_cases"], [
            {"case_id": "failed", "error": "timeout"},
            {"case_id": "failed-clean", "error": "malformed JSON"},
        ])

    def test_pending_adjudication_cannot_be_scored(self):
        adj = copy.deepcopy(self.adj)
        adj["cases"][0]["findings"][0]["adjudication"] = ""
        with self.assertRaises(ValueError):
            self.score(adj=adj)

    def test_missing_case_or_finding_cannot_inflate_score(self):
        adj = copy.deepcopy(self.adj)
        adj["cases"].pop(0)
        with self.assertRaises(ValueError):
            self.score(adj=adj)
        adj = copy.deepcopy(self.adj)
        adj["cases"][0]["findings"].pop()
        with self.assertRaises(ValueError):
            self.score(adj=adj)
        adj = copy.deepcopy(self.adj)
        added = finding("invented")
        adj["cases"][0]["findings"].append(
            {"finding": added, "finding_sha256": json_digest(added),
             "maps_to": None, "adjudication": "false_positive", "rationale": "unsupported"})
        with self.assertRaises(ValueError):
            self.score(adj=adj)

    def test_scoring_rejects_duplicate_run_cases(self):
        duplicate_run = {**self.run, "results": self.run["results"] + self.run["results"][:1]}
        duplicate_adj = {**self.adj, "cases": self.adj["cases"] + self.adj["cases"][:1]}
        with self.assertRaisesRegex(ValueError, 'duplicate run case: bug'):
            self.score(run=duplicate_run, adj=duplicate_adj)

    def test_scoring_rejects_self_consistent_invalid_labels(self):
        for index, labels, error in ((0, ['b1', 'b1'], 'expected bug labels must be globally unique'),
                                     (1, ['clean-label'], 'clean control has expected bug labels')):
            with self.subTest(index=index):
                corpus = copy.deepcopy(self.corpus)
                corpus['cases'][index]['expected_bugs'] = labels
                digest = json_digest(corpus)
                run = {**self.run, 'corpus_sha256': digest}
                adj = copy.deepcopy(self.adj)
                adj['corpus_sha256'] = digest
                adj['cases'][index]['expected_bugs'] = labels
                with self.assertRaisesRegex(ValueError, error):
                    self.score(run=run, adj=adj, corpus=corpus)

    def test_mutated_finding_status_or_expected_labels_are_rejected(self):
        for mutate in ("finding", "status", "labels"):
            adj = copy.deepcopy(self.adj)
            if mutate == "finding":
                adj["cases"][0]["findings"][0]["finding"]["claim"] = "changed"
            elif mutate == "status":
                adj["cases"][0]["status"] = "failed"
            else:
                adj["cases"][0]["expected_bugs"].clear()
            with self.subTest(mutate=mutate), self.assertRaises(ValueError):
                self.score(adj=adj)

    def test_model_cli_version_settings_and_corpus_digest_must_match(self):
        for key, value in (("model_requested", "other"), ("cli", {"sha256": "other"}),
                           ("settings", ["--no-tools", "--no-lsp"]), ("corpus_sha256", "other")):
            adj = copy.deepcopy(self.adj)
            adj[key] = value
            with self.subTest(key=key), self.assertRaises(ValueError):
                self.score(adj=adj)
        changed_corpus = copy.deepcopy(self.corpus)
        changed_corpus["cases"][0]["expected_bugs"].append("extra")
        with self.assertRaises(ValueError):
            self.score(corpus=changed_corpus)

    def test_zero_denominators_are_unavailable(self):
        corpus = {"cases": [{"id": "bug", "kind": "bug", "expected_bugs": ["b"]}]}
        run = {**self.run, "corpus_sha256": json_digest(corpus),
               "results": [{"case_id": "bug", "status": "valid", "findings": []}]}
        adj = {**self.adj, "corpus_sha256": run["corpus_sha256"],
               "cases": [worksheet("bug", "valid", None, [], ["b"], [])]}
        score = self.score(run=run, adj=adj, corpus=corpus)
        self.assertIsNone(score["precision"])
        self.assertIsNone(score["clean_case_false_positive_rate"])
        self.assertEqual(score["bug_recall"], 0.0)


class NativeReviewAdmissionTests(unittest.TestCase):
    def test_enriched_mode_requires_pinned_context_directory(self):
        for options, error in (([], "requires --context-repos-dir"),
                               (["--context-repos-dir", "evals/review"], "must be beneath")):
            result = subprocess.run([*_dmb_cmd(), "verify-control", "review-run", "--model", "test/model",
                                     "--mode", "enriched", *options], capture_output=True, encoding="utf-8", timeout=10)
            self.assertEqual(result.returncode, 2)
            self.assertIn(error, result.stderr)
            self.assertEqual(result.stdout, "")

    def test_review_output_cannot_escape_the_evidence_directory(self):
        result = subprocess.run([*_dmb_cmd(), "verify-control", "review-run", "--model", "test/model",
                                 "--out", "evals/review/cases-v2.json"], capture_output=True, encoding="utf-8", timeout=10)
        self.assertEqual(result.returncode, 2)
        self.assertIn("must be beneath", result.stderr)
        self.assertEqual(result.stdout, "")

    def test_nonfinite_and_nonpositive_caps_fail_before_launch(self):
        for cap in ("nan", "inf", "-inf", "0", "-1"):
            result = subprocess.run([*_dmb_cmd(), "verify-control", "review-run", "--model", "test/model",
                                     "--max-cost", cap, "--corpus", "nonexistent.json"],
                                    capture_output=True, encoding="utf-8", timeout=10)
            self.assertEqual(result.returncode, 2)
            self.assertIn("positive and finite", result.stderr)
            self.assertEqual(result.stdout, "")


class CorpusContextTests(unittest.TestCase):
    def test_case_ids_cannot_escape_or_use_reserved_directories(self):
        corpus = load_corpus()
        for identifier in ("../previous", "/absolute", "C:\\outside", "a/b", "a\\b",
                           ".", "", "CON", "com1", [], None):
            corpus["cases"][0]["id"] = identifier
            with self.subTest(identifier=identifier), \
                    patch.object(Path, "read_text", return_value=json.dumps(corpus)), \
                    self.assertRaisesRegex(ValueError, "portable directory slugs"):
                load_corpus()

    def test_case_ids_cannot_collide_on_case_insensitive_filesystems(self):
        corpus = load_corpus()
        corpus["cases"][1]["id"] = corpus["cases"][0]["id"].upper()
        with patch.object(Path, "read_text", return_value=json.dumps(corpus)), \
                self.assertRaisesRegex(ValueError, "duplicate case id"):
            load_corpus()

    def test_forward_patch_can_have_bugs_but_cannot_use_unrelated_context(self):
        corpus = load_corpus()
        forward = next(c for c in corpus["cases"]
                       if c["input_direction"] == "forward-repair" and c["kind"] == "bug")
        self.assertTrue(forward["expected_bugs"])
        forward["context"]["head"] = "0" * 40
        with patch.object(Path, "read_text", return_value=json.dumps(corpus)):
            with self.assertRaisesRegex(ValueError, "immutable forward and reverse"):
                load_corpus()

    def test_live_run_rejects_mismatched_split_before_dispatch(self):
        result = subprocess.run([*_dmb_cmd(), "verify-control", "review-run", "--model", "test/model",
                                 "--split", "holdout", "--only", "pytest-indirect-fixture-param-clean"],
                                capture_output=True, encoding="utf-8", timeout=10)
        self.assertEqual(result.returncode, 2)
        self.assertIn("unknown or other-split", result.stderr)
        self.assertEqual(result.stdout, "")


if __name__ == "__main__":
    unittest.main()
