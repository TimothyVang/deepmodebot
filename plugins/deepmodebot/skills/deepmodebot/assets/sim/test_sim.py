"""Behavioral tests for assets/sim/sim.py (Self-Improvement Memory, arXiv:2611.18856) and its gate wiring."""

import importlib.util
import json
import os
import shutil
import stat
import subprocess
import sys
import tempfile
import time
import unittest
from pathlib import Path

sys.dont_write_bytecode = True

HERE = Path(__file__).resolve().parent


def load(name, path):
    spec = importlib.util.spec_from_file_location(name, path)
    mod = importlib.util.module_from_spec(spec)
    sys.modules[spec.name] = mod
    spec.loader.exec_module(mod)
    return mod


sim = load("sim_under_test", HERE / "sim.py")
slop_gate = load("slop_gate_for_sim_test", HERE.parent / "local-ci" / "slop_gate.py")


def git(repo, *args):
    subprocess.run(["git", "-C", str(repo), "-c", "user.name=t", "-c", "user.email=t@example.com", *args],
                   check=True, capture_output=True, timeout=30)


def remove_tree(path):
    for folder, _, files in os.walk(path):
        for name in files:
            os.chmod(os.path.join(folder, name), stat.S_IREAD | stat.S_IWRITE)
    shutil.rmtree(path, ignore_errors=True)


def rules(result):
    return {f["rule"] for f in result["findings"]}


class SimCase(unittest.TestCase):
    def setUp(self):
        self.tmp = Path(tempfile.mkdtemp(prefix="sim-test-")).resolve()
        self.addCleanup(remove_tree, self.tmp)
        self.repo = self.tmp / "repo"
        self.repo.mkdir()
        git(self.repo, "init", "-q", "-b", "main")
        (self.repo / "AGENTS.md").write_text("# Rules\n", encoding="utf-8")
        (self.repo / "app.py").write_text("x = 1\n", encoding="utf-8")
        git(self.repo, "add", ".")
        git(self.repo, "commit", "-q", "-m", "init")

    def enforce(self, commit=True):
        sim.init_store(self.repo)
        if commit:
            git(self.repo, "add", ".")
            git(self.repo, "commit", "-q", "-m", "sim")

    def edit_agents(self, text="# Rules\n- Verify completion with executed commands.\n"):
        (self.repo / "AGENTS.md").write_text(text, encoding="utf-8")

    def accepted_attempt(self, cause="premature completion without execution verification", **kw):
        data, sha = sim.load_or_empty(self.repo)
        sim.stamp_read_receipt(self.repo, sha, "proposer")
        prop = sim.stage_proposal(
            self.repo, root_cause=kw.pop("root_cause", cause) if "problem_id" not in kw else None,
            what=kw.pop("what", "Require executed commands before completion so claims carry evidence."),
            files=kw.pop("files", ["AGENTS.md"]), predicted=kw.pop("predicted", ["git-webserver", "fibsqrt"]),
            domain="coding", benchmark="tb2.1", policy="gemini-3.8-flash", **kw)
        return prop, sim.record_outcome(self.repo, proposal_id=prop["proposal_id"], passed=4, total=5,
                                        fixed=["git-webserver"], missed=["fibsqrt"])


class Enforcement(SimCase):
    def test_gate_stays_off_until_the_repo_opts_in(self):
        self.edit_agents()
        res = sim.check_repo(self.repo)
        self.assertTrue(res["ok"])
        self.assertFalse(res["enforced"])

    def test_policy_requirement_without_a_store_blocks_harness_edits(self):
        (self.repo / ".deepmodebot").mkdir()
        (self.repo / ".deepmodebot/policy.xml").write_text('<p><enforcement><sim required="true"/></enforcement></p>\n',
                                                          encoding="utf-8")
        res = sim.check_repo(self.repo)
        self.assertIn("sim-missing-store", rules(res))

    def test_the_diff_that_introduces_the_store_is_bootstrap(self):
        self.enforce(commit=False)
        self.edit_agents()
        res = sim.check_repo(self.repo)
        self.assertTrue(res["enforced"])
        self.assertTrue(res["ok"], res["findings"])

    def test_unrecorded_harness_edit_is_blocked_and_recorded_edit_passes(self):
        self.enforce()
        self.edit_agents()
        (self.repo / "app.py").write_text("x = 2\n", encoding="utf-8")
        blocked = sim.check_repo(self.repo)
        self.assertFalse(blocked["ok"])
        self.assertEqual(blocked["harness_files_changed"], ["AGENTS.md"])
        self.assertIn("sim-missing-update", rules(blocked))

        _, rec = self.accepted_attempt()
        self.assertEqual(rec["problem_id"], "P1")
        ok = sim.check_repo(self.repo)
        self.assertTrue(ok["ok"], ok["findings"])
        att = json.loads((self.repo / sim.SIM_REL).read_text(encoding="utf-8"))["problems"][0]["attempts"][0]
        self.assertEqual((att["fixed"], att["missed"], att["passed"], att["total"]), (["git-webserver"], ["fibsqrt"], 4, 5))

    def test_attempt_must_cover_every_changed_harness_file(self):
        self.enforce()
        self.edit_agents()
        (self.repo / ".omp/skills/x").mkdir(parents=True)
        (self.repo / ".omp/skills/x/SKILL.md").write_text("---\nname: x\n---\n", encoding="utf-8")
        self.accepted_attempt(files=["AGENTS.md"])
        res = sim.check_repo(self.repo)
        self.assertIn("sim-missing-update", rules(res))
        self.assertIn(".omp/skills/x/SKILL.md", res["findings"][0]["message"])

    def test_policy_paths_declare_repo_specific_harness_code(self):
        (self.repo / ".deepmodebot").mkdir()
        (self.repo / ".deepmodebot/policy.xml").write_text(
            '<p><enforcement><sim required="true" paths="gates/*"/></enforcement></p>\n', encoding="utf-8")
        self.enforce()
        (self.repo / "gates").mkdir()
        (self.repo / "gates/completion.py").write_text("STRICT = True\n", encoding="utf-8")
        (self.repo / "gates/test_completion.py").write_text("x = 1\n", encoding="utf-8")
        res = sim.check_repo(self.repo)
        self.assertEqual(res["harness_files_changed"], ["gates/completion.py"])

    def test_slop_gate_blocks_unrecorded_harness_edit(self):
        self.enforce()
        self.edit_agents()
        res = slop_gate.run_slop_gate(self.repo, run_linters=False)
        self.assertFalse(res["ok"])
        self.assertIn("sim-missing-update", rules(res))


class History(SimCase):
    def test_committed_attempts_are_append_only(self):
        self.enforce()
        self.edit_agents()
        self.accepted_attempt()
        git(self.repo, "add", ".")
        git(self.repo, "commit", "-q", "-m", "p1")

        store = self.repo / sim.SIM_REL
        data = json.loads(store.read_text(encoding="utf-8"))
        data["problems"][0]["attempts"][0]["missed"] = []
        data["problems"][0]["attempts"][0]["fixed"] = ["git-webserver", "fibsqrt"]
        store.write_text(json.dumps(data), encoding="utf-8")
        self.assertIn("sim-history-tamper", rules(sim.check_repo(self.repo)))

        data["problems"] = []
        store.write_text(json.dumps(data), encoding="utf-8")
        self.assertIn("sim-history-tamper", rules(sim.check_repo(self.repo)))

        store.unlink()
        self.assertIn("sim-history-tamper", rules(sim.check_repo(self.repo)))

    def test_hand_edited_prediction_breaks_the_proposal_digest(self):
        self.enforce()
        self.edit_agents()
        self.accepted_attempt()
        store = self.repo / sim.SIM_REL
        data = json.loads(store.read_text(encoding="utf-8"))
        att = data["problems"][0]["attempts"][0]
        att["predicted"], att["missed"] = ["git-webserver"], []
        store.write_text(json.dumps(data), encoding="utf-8")
        self.assertIn("sim-proposal-digest-invalid", rules(sim.check_repo(self.repo)))

    def test_same_root_cause_appends_to_one_problem_and_keeps_misses(self):
        self.enforce()
        self.edit_agents()
        self.accepted_attempt()
        self.edit_agents("# Rules\n- Check optimality, not only feasibility.\n")
        self.accepted_attempt(cause="  Premature completion WITHOUT execution verification ", sample="s2",
                              what="Add a feasibility-vs-optimality check to the completion gate.")
        data = json.loads((self.repo / sim.SIM_REL).read_text(encoding="utf-8"))
        self.assertEqual([p["id"] for p in data["problems"]], ["P1"])
        self.assertEqual(len(data["problems"][0]["attempts"]), 2)
        self.assertTrue(all(a["missed"] == ["fibsqrt"] for a in data["problems"][0]["attempts"]))
        self.assertTrue(sim.check_repo(self.repo)["ok"])


class Protocol(SimCase):
    def test_existing_record_must_be_read_before_proposing(self):
        self.enforce()
        self.edit_agents()
        self.accepted_attempt()
        (self.repo / ".scratch/sim/read-receipt.json").unlink()
        with self.assertRaisesRegex(ValueError, "read the current SIM"):
            sim.stage_proposal(self.repo, problem_id="P1", what="Tighten the completion gate further.",
                               files=["AGENTS.md"], domain="coding", policy="m")

    def test_held_out_feedback_never_enters_sim(self):
        self.enforce()
        with self.assertRaisesRegex(ValueError, "evolve"):
            sim.stage_proposal(self.repo, root_cause="completion without evidence", what="Gate completion on evidence.",
                               files=["AGENTS.md"], domain="coding", policy="m", split="held_out")
        self.edit_agents()
        self.accepted_attempt()
        store = self.repo / sim.SIM_REL
        data = json.loads(store.read_text(encoding="utf-8"))
        data["problems"][0]["attempts"][0]["split"] = "held_out"
        store.write_text(json.dumps(data), encoding="utf-8")
        self.assertIn("sim-holdout-leakage", rules(sim.check_repo(self.repo)))

    def test_rejected_candidate_leaves_sim_unchanged(self):
        self.enforce()
        before = (self.repo / sim.SIM_REL).read_text(encoding="utf-8")
        prop = sim.stage_proposal(self.repo, root_cause="completion without evidence", what="Gate completion on evidence.",
                                  files=["AGENTS.md"], predicted=["t1"], domain="coding", policy="m")
        res = sim.record_outcome(self.repo, proposal_id=prop["proposal_id"], accepted=False)
        self.assertFalse(res["updated_sim"])
        self.assertEqual((self.repo / sim.SIM_REL).read_text(encoding="utf-8"), before)

    def test_every_prediction_must_be_resolved(self):
        self.enforce()
        prop = sim.stage_proposal(self.repo, root_cause="completion without evidence", what="Gate completion on evidence.",
                                  files=["AGENTS.md"], predicted=["t1", "t2"], domain="coding", policy="m")
        with self.assertRaisesRegex(ValueError, "unresolved"):
            sim.record_outcome(self.repo, proposal_id=prop["proposal_id"], passed=1, total=2, fixed=["t1"], missed=[])

    def test_check_cmd_records_the_measured_outcome(self):
        self.enforce()
        prop = sim.stage_proposal(self.repo, root_cause="completion without evidence", what="Gate completion on evidence.",
                                  files=["AGENTS.md"], predicted=["t1"], domain="coding", policy="m")
        res = sim.record_outcome(self.repo, proposal_id=prop["proposal_id"], check_cmd=f'"{sys.executable}" -c "raise SystemExit(3)"')
        att = json.loads((self.repo / sim.SIM_REL).read_text(encoding="utf-8"))["problems"][0]["attempts"][0]
        self.assertEqual(res["problem_id"], "P1")
        self.assertEqual((att["passed"], att["total"], att["fixed"], att["missed"]), (0, 1, [], ["t1"]))


class Transfer(SimCase):
    def test_transfer_modes_carry_the_record_the_paper_compares(self):
        self.enforce()
        self.edit_agents()
        self.accepted_attempt()
        src = self.repo / sim.SIM_REL
        out = self.tmp / "out"
        full = sim.transfer(src, out / "full.json", into="tb4", domain="coding", benchmark="tb4", policy="gemini")
        prob_only = sim.transfer(src, out / "po.json", into="tb4", domain="coding", mode="problem-only")
        none = sim.transfer(src, out / "none.json", into="tb4", domain="coding", mode="none")
        full_data = json.loads((out / "full.json").read_text(encoding="utf-8"))
        po_data = json.loads((out / "po.json").read_text(encoding="utf-8"))
        self.assertEqual((full["problems"], prob_only["problems"], none["problems"]), (1, 1, 0))
        self.assertEqual(len(full_data["problems"][0]["attempts"]), 1)
        self.assertEqual(full_data["carried_from"]["into"], "tb4")
        self.assertEqual(po_data["problems"][0]["attempts"], [])
        self.assertEqual(sim.validate_store(full_data), [])
        self.assertEqual(sim.validate_store(po_data), [])

    def test_prompt_carries_every_attempt_and_the_crsi_directives(self):
        self.enforce()
        self.edit_agents()
        self.accepted_attempt()
        text = sim.render_prompt(sim.load_or_empty(self.repo)[0], "selector")
        self.assertIn('role="selector"', text)
        self.assertIn("fibsqrt", text)
        self.assertIn(sim.CRSI_DIRECTIVES[7], text)


class LoopGate(SimCase):
    def test_loop_records_proposals_staged_this_iteration(self):
        self.enforce()
        base = sim.load_or_empty(self.repo)[0]
        started = time.time() - 1
        self.edit_agents()
        sim.stage_proposal(self.repo, root_cause="completion without evidence", what="Gate completion on evidence.",
                           files=["AGENTS.md"], predicted=["t1"], domain="coding", policy="m", round_num=1)
        ok, notes = sim.loop_gate(self.repo, base_data=base, ignore=set(), since_epoch=started, check_passed=True, accepted=True)
        self.assertTrue(ok, notes)
        att = json.loads((self.repo / sim.SIM_REL).read_text(encoding="utf-8"))["problems"][0]["attempts"][0]
        self.assertEqual((att["fixed"], att["passed"], att["total"]), (["t1"], 1, 1))

    def test_loop_fails_a_harness_edit_without_a_proposal(self):
        self.enforce()
        base = sim.load_or_empty(self.repo)[0]
        self.edit_agents()
        ok, notes = sim.loop_gate(self.repo, base_data=base, ignore=set(), since_epoch=time.time(), check_passed=True, accepted=True)
        self.assertFalse(ok)
        self.assertIn("sim-missing-update", notes)


if __name__ == "__main__":
    unittest.main()
