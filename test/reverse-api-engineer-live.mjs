import assert from "node:assert/strict";
import { spawnSync } from "node:child_process";
import { existsSync, mkdirSync, mkdtempSync, readFileSync, writeFileSync } from "node:fs";
import { dirname, join } from "node:path";
import { fileURLToPath } from "node:url";
import { binaryOverride, sourceBinary } from "../bin/blood-source.mjs";

const root = fileURLToPath(new URL("../", import.meta.url));
const native = binaryOverride() ?? sourceBinary(root);
const requirements = join(root, "plugins/deepmodebot/skills/reverse-api-engineer/requirements.txt");
const prefix = join(root, ".scratch/evidence/rae-handoff-");
mkdirSync(dirname(prefix), { recursive: true });
const evidence = mkdtempSync(prefix);
const recording = join(evidence, "recording.har");
const reviewed = join(evidence, "review.har");
const marker = "RAE_SYNTHETIC_PRIVATE_VALUE";
const endpoint = "http://127.0.0.1:41999/v1/items";

const produceRecording = String.raw`
from importlib.metadata import version
from pathlib import Path
import json
import sys

from reverse_api.browser.har import Exchange, Recorder

path, endpoint, marker = sys.argv[1:]
recorder = Recorder(None)
recorder.exchanges.append(Exchange(
    page="local-fixture",
    kind="Fetch",
    request={
        "method": "POST",
        "url": f"{endpoint}?cursor={marker}",
        "urlFragment": f"#{marker}",
        "headers": {"Content-Type": "application/json", "Authorization": marker, "Cookie": f"session={marker}"},
        "postData": json.dumps({"filter": marker, "limit": 12}),
    },
    response={"status": 201, "mimeType": "application/json", "headers": {"Set-Cookie": f"session={marker}"}},
    body=json.dumps({"items": [{"name": marker, "id": 19}, {"id": 20}]}),
))
recorder.save(Path(path))
print(f"RAE {version('reverse-api-engineer')} Recorder.save: {path}")
`;

function run(executable, args, expected = 0) {
  const result = spawnSync(executable, args, { cwd: root, encoding: "utf8", timeout: 120_000 });
  if (result.error) throw result.error;
  assert.equal(result.status, expected, `${executable}: ${result.stdout}${result.stderr}`);
  return result;
}

const uv = ["run", "--no-project", "--with-requirements", requirements];
process.stdout.write(run("uv", [...uv, "python", "-c", produceRecording, recording, endpoint, marker]).stdout);

const args = ["har", "import-rae", "--har", recording, "--output", reviewed];
const imported = run(native, args);
process.stdout.write(imported.stdout);
const clean = readFileSync(reviewed, "utf8");
const [{ request, response }] = JSON.parse(clean).log.entries;
assert.equal(request.method, "POST");
assert.equal(request.url, `${endpoint}?cursor=REDACTED`);
assert.deepEqual(request.headers, []);
assert.deepEqual(request.cookies, []);
assert.deepEqual(JSON.parse(request.postData.text), { filter: "REDACTED", limit: 0 });
assert.equal(response.status, 201);
assert.deepEqual(response.headers, []);
assert.deepEqual(response.cookies, []);
assert.deepEqual(JSON.parse(response.content.text), { items: [{ id: 0, name: "REDACTED" }] });
assert.ok(![clean, imported.stdout, imported.stderr].some(text => text.includes(marker)));

run(native, args, 1);
assert.equal(readFileSync(reviewed, "utf8"), clean);

const other = join(evidence, "other.har");
const refused = join(evidence, "refused.har");
const nonRae = JSON.parse(readFileSync(recording, "utf8"));
nonRae.log.creator.name = "Other recorder";
writeFileSync(other, JSON.stringify(nonRae));
const rejected = run(native, ["har", "import-rae", "--har", other, "--output", refused], 1);
assert.match(rejected.stderr, /missing RAE creator marker/);
assert.ok(!existsSync(refused));
const generic = join(evidence, "generic.har");
run(native, ["har", "sanitize", "--har", other, "--output", generic]);
assert.equal(readFileSync(generic, "utf8"), clean);
console.log("PASS: RAE import preserved HTTP contract, stripped private values, refused overwrite and non-RAE inputs; generic sanitizer still accepts other HARs.");
