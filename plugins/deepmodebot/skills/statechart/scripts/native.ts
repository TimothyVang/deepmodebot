import { inspect } from "node:util";
import { ask } from "./passes/label.ts";
import { execFile, spawnSync } from "node:child_process";
import { existsSync } from "node:fs";
import { fileURLToPath } from "node:url";
import { type CheckedView, type CheckResult, type Graph, type State, type Step, type Walk } from "./ir.ts";

export const messageOf = (error: unknown) =>
  typeof error === "object" &&
  error !== null &&
  "message" in error &&
  typeof error.message === "string"
    ? error.message
    : inspect(error);

const launcher = fileURLToPath(new URL("../../../../../bin/deepmodebot.mjs", import.meta.url));
const local = !process.env.DMB_BIN && existsSync(launcher);
const binary = process.env.DMB_BIN || (local ? process.execPath : "dmb");

export function native<T>(op: string, input: string | Uint8Array, ...args: string[]): T {
  const command = ["statechart", op, ...args];
  if (local) command.unshift(launcher);
  const result = spawnSync(binary, command, {
    input, encoding: "utf8", windowsHide: true, maxBuffer: 1 << 30,
  });
  if (result.error) throw result.error;
  if (result.status !== 0)
    throw new Error(result.stderr.trimEnd() || `dmb statechart ${op} failed (exit ${result.status})`);
  return JSON.parse(result.stdout);
}

function invokeModel<T>(args: string[], decode: (out: string, exit: 0 | 1) => T): Promise<T> {
  if (local) args.unshift(launcher);
  return new Promise((resolve, reject) => {
    execFile(binary, args, { encoding: "utf8", windowsHide: true, maxBuffer: 1 << 30 },
      (error, stdout, stderr) => {
        if (error?.signal) return reject(new Error(`${error.signal} killed the check, so the command wrote nothing.`));
        if (error && error.code !== 1) return reject(new Error(stderr.trimEnd() || error.message));
        try {
          resolve(decode(stdout, error ? 1 : 0));
        } catch (invalid) {
          reject(stderr ? new Error(stderr.trimEnd()) : invalid);
        }
      });
  });
}

export function checkModel<T>(spec: string, config: string): Promise<T> {
  return invokeModel(["statechart", "check", "--config=" + config, "--", spec], (out, exit) => {
    const result = JSON.parse(out);
    if (result.exit !== exit) throw new Error("Inconsistent statechart exit code");
    return result;
  });
}

export function nativeReport(spec: string, config: string, out: string, view?: string) {
  const args = ["statechart", "report", "--config=" + config, "--out=" + out];
  if (view) args.push("--view=" + view);
  return invokeModel([...args, "--", spec], (_, exit) => exit);
}

export type WireGraph = { states: Record<string, State>; stateOrder: string[]; steps: Step[] };

export function restoreGraph({ states, stateOrder, steps }: WireGraph): Graph {
  return { states: new Map(stateOrder.map(id => [id, states[id]])), steps };
}

export type WireResult = Omit<CheckResult, "graph" | "messages"> & {
  graph: WireGraph;
  outputs: string[];
  runs: Record<string, number>;
};

export function publish(result: WireResult, destination: string, view: CheckedView) {
  let answers;
  if (!result.paths || result.paths.length || result.properties.some(p => p.bug)) {
    const walked = native<Walk>("walk", JSON.stringify(result.graph));
    const asked = ask(restoreGraph(result.graph), walked, view);
    answers = { ...asked, group: walked.states.map((_, i) => asked.group(i)) };
  }
  const input = { result, answers, view: { title: view.title, colors: view.colors } };
  return native<0 | 1>("publish", JSON.stringify(input), destination);
}
