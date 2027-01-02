import assert from "node:assert/strict";
import test from "node:test";
import { stdoutMatches } from "./parity-stdout.mjs";

const main = ["--help"];
const blood = "  setup, update, doctor, uninstall, build-native  Manage the Blood installation";
const go = "  setup, update, doctor, uninstall, build-native  Manage the dmb installation";
const bloodPrebuilt = "  prebuilt   Stage and verify Blood release artifacts";
const goPrebuilt = "  prebuilt   Stage and verify Go release artifacts";
const help = (line, prebuilt = bloodPrebuilt) => `Usage: dmb <command> [args...]\n${line}\n${prebuilt}\n`;

test("parity allows the reviewed stdout replacements at their exact locations", () => {
  assert.equal(stdoutMatches(main, help(blood), help(go)), true);
  assert.equal(stdoutMatches(main, help(blood), help(blood, goPrebuilt)), true);
  assert.equal(stdoutMatches(main, help(blood), help(go, goPrebuilt)), true);
  assert.equal(stdoutMatches(["gate", "--help"],
    "dmb-gate 0.11.14 — parallel Blood gate engine\nUsage:\n",
    "dmb-gate 0.11.14 — parallel gate engine\nUsage:\n"), true);
  const before = '{"engine":"blood","ok":false,"issues":["AGENTS.md missing managed deepmodebot block markers","CLAUDE.md is missing",".omp/RULES.md is missing"]}\n';
  const after = before.replace('"blood"', '"go"');
  const agents = ["gate", "agents", "check", "--root", ".", "--json"];
  assert.equal(stdoutMatches(agents, before, after), true);
  assert.equal(stdoutMatches(agents, before, after.replace('"ok":false', '"ok":true')), false);
  assert.equal(stdoutMatches(["gate", "agents", "check", "--json"], before, after), false);
});

test("parity rejects wrong argv, wording, positions, duplicate lines and unapproved changes", () => {
  assert.equal(stdoutMatches(["setup", "--help"], help(blood), help(go)), false);
  assert.equal(stdoutMatches(main, help(blood), help(go.replace("the dmb", "Go"))), false);
  assert.equal(stdoutMatches(main, help(blood), go + "\n" + help("")), false);
  assert.equal(stdoutMatches(main, "\n" + help(blood), "\n" + help(go)), false);
  assert.equal(stdoutMatches(main, help(blood) + blood + "\n", help(go) + blood + "\n"), false);
  assert.equal(stdoutMatches(main, help(blood) + go + "\n", help(go) + go + "\n"), false);
  const before = help(blood), after = help(go, goPrebuilt);
  assert.equal(stdoutMatches(["setup", "--help"], before, after), false);
  assert.equal(stdoutMatches(main, before, help(go, goPrebuilt.replace("Go", "golang"))), false);
  assert.equal(stdoutMatches(main, before, help(goPrebuilt, go)), false);
  assert.equal(stdoutMatches(main, help(blood, `\n${bloodPrebuilt}`), help(go, `\n${goPrebuilt}`)), false);
  assert.equal(stdoutMatches(main, before + bloodPrebuilt + "\n", after + bloodPrebuilt + "\n"), false);
  assert.equal(stdoutMatches(main, before + goPrebuilt + "\n", after + goPrebuilt + "\n"), false);
  assert.equal(stdoutMatches(main, before, after.replace("Usage:", "Commands:")), false);
  assert.equal(stdoutMatches(main, before, after.trimEnd()), false);
});
