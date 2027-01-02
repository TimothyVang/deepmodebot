import { Buffer } from "node:buffer";
import fs from "node:fs";
import { checkModel, restoreGraph, type WireResult } from "./native.ts";
import { splitLines } from "./frontends/dot.ts";
import { readMessages } from "./frontends/messages.ts";
import { PART, ruleKey, type CheckResult } from "./ir.ts";

export function* fileLines(file: string) {
  const fd = fs.openSync(file, "r");
  try {
    let buf = Buffer.allocUnsafe(PART);
    let kept = 0;
    for (;;) {
      if (kept === buf.length) buf = Buffer.concat([buf], buf.length * 2);
      const n = fs.readSync(fd, buf, kept, buf.length - kept, null);
      if (!n) break;
      const end = kept + n;
      const cut = buf.lastIndexOf(10, end - 1);
      if (cut === -1) {
        kept = end;
        continue;
      }
      yield* splitLines(buf.toString("utf8", 0, cut));
      kept = buf.copy(buf, 0, cut + 1, end);
    }
    yield* splitLines(buf.toString("utf8", 0, kept));
  } finally {
    fs.closeSync(fd);
  }
}

export const PINNED_FLAGS = ["-workers", "1", "-fp", "0", "-lncheck", "final"];

export async function check(specFile: string, configFile: string): Promise<CheckResult> {
  const { outputs, runs, graph, ...result } = await checkModel<WireResult>(specFile, configFile);
  const output = (key?: string) => {
    const raw = outputs[key === undefined ? 0 : runs[key]];
    if (raw === undefined) throw new Error(`Missing TLC output for ${key}`);
    return raw;
  };
  const messages = (key?: string) => ({ [Symbol.iterator]: () => readMessages(output(key)) });
  for (const verdict of [...result.rules, ...result.properties]) {
    const key = ruleKey(verdict.rule);
    verdict.messages = Object.hasOwn(runs, key) ? messages(key) : undefined;
  }
  return {
    ...result, graph: restoreGraph(graph), messages: messages(),
  };
}
