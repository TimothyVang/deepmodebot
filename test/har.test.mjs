import assert from "node:assert/strict";
import { spawnSync } from "node:child_process";
import { existsSync, mkdirSync, mkdtempSync, readFileSync, rmSync, writeFileSync } from "node:fs";
import { join } from "node:path";
import test from "node:test";
import { fileURLToPath } from "node:url";
import { dmbBin } from "./dmb-bin.mjs";

test("HAR sanitization preserves shapes without disclosing values or overwriting files", t => {
  const scratch = fileURLToPath(new URL("../.scratch/", import.meta.url));
  mkdirSync(scratch, { recursive: true });
  const dir = mkdtempSync(join(scratch, "har-"));
  t.after(() => rmSync(dir, { recursive: true, force: true }));
  const input = join(dir, "fixture.har");
  const output = join(dir, "clean.har");
  const run = () => spawnSync(dmbBin(), ["har", "sanitize", "--har", input, "--output", output], { cwd: dir, encoding: "utf8", timeout: 10_000 });
  const request = { method: "POST", url: "https://api.test/v1/items?%74oken=private&page+size=2&%74oken=repeat#frag",
    headers: [{ name: "Authorization", value: "private" }], cookies: [{ name: "sid", value: "private" }],
    postData: { mimeType: "application/json", text: '{"password":"private","n":73}' } };
  const response = { status: 201, headers: [{ name: "Set-Cookie", value: "private" }],
    content: { mimeType: "application/json; charset=utf-8", text: '{"rows":[{"id":42,"ok":true,"name":"private","gone":null},{"tail":"private"}]}' } };
  const entries = [{ request, response }, ...[
    { mimeType: "text/html", text: '"private"' },
    { mimeType: "application/JSON", text: '"private"' },
    { mimeType: "application/json", text: "invalid" },
    { mimeType: "application/json", encoding: "base64", text: "InByaXZhdGUi" },
  ].map(content => ({ request, response: { ...response, content } }))];
  writeFileSync(input, JSON.stringify({ log: { entries } }));
  const first = run();
  assert.equal(first.status, 0, first.stderr);
  assert.match(first.stdout, /Review URL paths, field names and body shapes/);
  const bytes = readFileSync(output);
  assert.doesNotMatch(bytes.toString(), /private|Authorization|Set-Cookie|#frag|"tail"/);
  const [firstEntry, ...rest] = JSON.parse(bytes).log.entries;
  assert.equal(firstEntry.request.url, "https://api.test/v1/items?%74oken=REDACTED&page+size=REDACTED&%74oken=REDACTED");
  assert.deepEqual(firstEntry.request.queryString, ["token", "page size", "token"].map(name => ({name, value:"REDACTED"})));
  assert.deepEqual(JSON.parse(firstEntry.request.postData.text), { password: "REDACTED", n: 0 });
  assert.equal(firstEntry.response.status, 201);
  assert.deepEqual(JSON.parse(firstEntry.response.content.text), { rows: [{ id: 0, ok: false, name: "REDACTED", gone: null }] });
  for (const row of rest) assert.equal(Object.hasOwn(row.response.content, "text"), false);
  const duplicate = run();
  assert.equal(duplicate.status, 1, duplicate.stderr);
  assert.match(duplicate.stderr, /(?:already exists|file exists)/i);
  assert.deepEqual(readFileSync(output), bytes);
  rmSync(output);
  const invalid = ["not json", '{"log":{"entries":[]}}', ...[
    "file:///tmp/example", "https://user:pw@api.test/path", "https://user:pw@api.test?a=b",
  ].map(url => JSON.stringify({ log: { entries: [{ request: { ...request, url }, response }] } }))];
  for (const raw of invalid) {
    writeFileSync(input, raw);
    const result = run();
    assert.equal(result.status, 1, result.stderr);
    assert.equal(existsSync(output), false);
  }
});
