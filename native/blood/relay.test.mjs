// node native/blood/relay.test.mjs .scratch/dmb-blood.exe
import assert from "node:assert/strict";
import {spawn, spawnSync} from "node:child_process";
import {randomUUID} from "node:crypto";
import {once} from "node:events";
import {mkdirSync, mkdtempSync, readFileSync, rmSync} from "node:fs";
import {join, resolve} from "node:path";
import {createInterface} from "node:readline";
import test from "node:test";
import {setTimeout as delay} from "node:timers/promises";
import {fileURLToPath} from "node:url";

const exe = resolve(process.argv[2]);
const scratch = fileURLToPath(new URL("../../.scratch/", import.meta.url));
const targetId = "win-1";
const version = "2026-07-28";
const _meta = {"io.modelcontextprotocol/protocolVersion": version};

function fixture(t) {
  mkdirSync(scratch, {recursive:true});
  const home = mkdtempSync(join(scratch, "relay-"));
  t.after(() => rmSync(home, {recursive:true, force:true, maxRetries:3}));
  const env = {...process.env, HOME:home, USERPROFILE:home, DMB_RELAY_TOKEN:randomUUID()};
  delete env.DMB_RELAY_PORT;
  return {cwd:home, env, windowsHide:true, timeout:15000};
}

function run(options, mode, input = "") {
  const child = spawnSync(exe, ["relay", mode], {...options, input, encoding:"utf8"});
  assert.ifError(child.error);
  assert.equal(child.status, 0, child.stderr);
  assert.ok(!child.stdout.includes(options.env.DMB_RELAY_TOKEN));
  return child.stdout.trim();
}

function mcp(options, frames) {
  const input = frames.map(frame => typeof frame === "string" ? frame :
    JSON.stringify({jsonrpc:"2.0", ...frame})).join("\n") + "\n";
  const replies = run(options, "--mcp", input).split(/\r?\n/).map(line => JSON.parse(line));
  for (const reply of replies) assert.equal(reply.jsonrpc, "2.0");
  return replies;
}

function call(id, tool, args) {
  return {id, method:"tools/call", params:{_meta, name:"demo_app_" + tool, arguments:args}};
}

function content(reply) {
  assert.equal(reply.result.resultType, "result");
  assert.equal(reply.result.isError, false, reply.result.content[0].text);
  return JSON.parse(reply.result.content[0].text);
}

test("relay local MCP validates frames, negotiates both protocols and retains state", t => {
  const options = fixture(t);
  const replies = mcp(options, [
    "{", {id:null, method:"ping"}, {method:"notifications/initialized"},
    {id:1, method:"initialize", params:{protocolVersion:"2024-11-05"}},
    {id:2, method:"server/discover"}, {id:3, method:"tools/list", params:{_meta}},
    call(4, "act", {targetId, id:1, op:"fill", revision:1, value:"local"}),
    call(5, "observe", {targetId}), call(6, "observe", {targetId:"missing"}),
    call(7, "unknown", {}), {id:8, method:"bad"},
    {id:9, method:"tools/list", params:{_meta:{"io.modelcontextprotocol/protocolVersion":"bad"}}},
  ]);
  assert.equal(replies.length, 11);
  assert.deepEqual(replies.filter(r => r.id === null).map(r => r.error.code), [-32700,-32600]);
  const byId = new Map(replies.map(r => [r.id, r]));
  assert.equal(byId.get(1).result.protocolVersion, "2024-11-05");
  assert.equal(byId.get(2).result.protocolVersion, version);
  assert.deepEqual(byId.get(3).result.tools.map(tool => tool.name),
    ["demo_app_targets", "demo_app_observe", "demo_app_act", "demo_app_wait"]);
  assert.equal(byId.get(3).result.tools[1].inputSchema.properties.includeText.type, "boolean");
  assert.equal(content(byId.get(4)).revision, 2);
  assert.equal(content(byId.get(5)).elements[0].value, "local");
  assert.equal(byId.get(6).result.isError, true);
  assert.match(byId.get(6).result.content[0].text, /Unknown targetId/);
  assert.equal(byId.get(7).error.code, -32602);
  assert.equal(byId.get(8).error.code, -32601);
  assert.equal(byId.get(9).error.code, -32022);
});

test("relay stdio wait yields to actions and expires on its own deadline", t => {
  const replies = mcp(fixture(t), [
    call(1, "wait", {targetId, textContains:"Submitted: sample", timeoutMs:2000}),
    call(2, "act", {targetId, id:1, revision:1, op:"fill", value:"sample"}),
    call(3, "act", {targetId, id:2, revision:2, op:"invoke"}),
    call(4, "wait", {targetId, textContains:"never", timeoutMs:25}),
  ]);
  const results = new Map(replies.map(reply => [reply.id, content(reply)]));
  assert.equal(results.size, 4);
  assert.deepEqual(results.get(1), {matched:true, revision:3});
  assert.deepEqual(results.get(4), {matched:false, revision:3});
});

test("relay responds to an open MCP pipe before EOF", async t => {
  const child = spawn(exe, ["relay", "--mcp"], {...fixture(t), timeout:5000, stdio:["pipe","pipe","pipe"]});
  const closed = once(child, "close");
  const lines = createInterface({input:child.stdout})[Symbol.asyncIterator]();
  try {
    child.stdin.write(JSON.stringify({jsonrpc:"2.0", ...call(1, "observe", {targetId})}) + "\n");
    const first = await lines.next();
    assert.equal(first.done, false);
    assert.equal(content(JSON.parse(first.value)).revision, 1);
    child.stdin.write(JSON.stringify({jsonrpc:"2.0", ...call(2, "wait", {targetId, textContains:"never", timeoutMs:30})}) + "\n");
    const second = await lines.next();
    assert.equal(second.done, false);
    assert.deepEqual(content(JSON.parse(second.value)), {matched:false, revision:1});
  } finally {
    child.stdin.end();
    await closed;
  }
  assert.equal(child.exitCode, 0);
});

test("relay fails closed without a loopback token", t => {
  const options = fixture(t);
  delete options.env.DMB_RELAY_TOKEN;
  const res = spawnSync(exe, ["relay", "--serve-relay"], {...options, encoding:"utf8"});
  assert.equal(res.status, 2);
  assert.match(res.stderr, /DMB_RELAY_TOKEN/);
  assert.equal(res.stdout, "");
});

test("relay HTTP multiplexes waits and actions and shares state with remote MCP", async t => {
  const options = fixture(t);
  const child = spawn(exe, ["relay", "--serve-relay"], {...options, timeout:30000,
    stdio:["ignore","pipe","pipe"]});
  const closed = once(child, "close");
  const stop = () => {
    if (child.pid && child.exitCode === null && child.signalCode === null) child.kill("SIGKILL");
  };
  process.once("exit", stop);
  let errors = "";
  child.stderr.setEncoding("utf8").on("data", chunk => { errors += chunk; });
  try {
    const lines = createInterface({input:child.stdout});
    const {value} = await lines[Symbol.asyncIterator]().next();
    assert.ok(value, "Missing relay announcement " + errors);
    const {url, endpointFile} = JSON.parse(value);
    assert.match(url, /^http:\/\/127\.0\.0\.1:[1-9]\d*\/?$/);
    const port = new URL(url).port;
    assert.equal(resolve(endpointFile), join(options.cwd, ".dmb-relays", "demo-app", child.pid + "-" + port));
    assert.deepEqual(JSON.parse(readFileSync(endpointFile, "utf8")),
      {pid:child.pid, port:Number(port), app:"demo-app", tokenRequired:true});
    const headers = {authorization:"Bearer " + options.env.DMB_RELAY_TOKEN, "content-type":"application/json"};
    const send = (path, init = {}) => fetch(new URL(path, url), {signal:AbortSignal.timeout(7000), ...init});
    assert.equal((await send("/healthz")).status, 401);
    assert.deepEqual(await (await send("/healthz", {headers})).json(), {ok:true, app:"demo-app", pid:child.pid});
    assert.equal((await send("/missing", {headers})).status, 404);
    async function rpc(op, args, error) {
      const body = op === null ? "{" : JSON.stringify({op, args});
      const res = await send("/rpc", {method:"POST", headers, body});
      const data = await res.json();
      assert.equal(res.status, error ? 400 : 200, data.error);
      assert.equal(data.ok, !error);
      if (error) assert.match(data.error, error);
      return data.result;
    }
    await rpc(null, {}, /.+/);
    await rpc("observe", {}, /targetId is required/);
    await rpc("observe", {targetId:"bad"}, /Unknown targetId/);
    await rpc("waitFor", {targetId, textContains:"x", timeoutMs:-1}, /Invalid relay/);
    const [target] = await rpc("targets", {filter:"DEMO"});
    assert.equal(target.targetId, targetId);
    const before = await rpc("observe", {targetId, includeText:false});
    assert.equal(before.text, undefined);
    const click = {targetId, revision:before.revision, id:2, op:"click"};
    await rpc("act", click, /disabled/);
    await rpc("act", {...click, id:1.5}, /Invalid relay/);
    const fill = await rpc("act", {...click, id:1, op:"fill", value:"relay"});
    assert.equal(fill.revision, before.revision + 1);
    await rpc("act", click, /STALE_REVISION/);
    const wait = {targetId, textContains:"Submitted: relay"};
    assert.deepEqual(await rpc("waitFor", {...wait, timeoutMs:0}), {matched:false, revision:fill.revision});
    // Give the pending wait a head start. A serialized server would time out
    // the wait before it could service this second connection.
    const [waited, acted] = await Promise.all([
      rpc("waitFor", {...wait, timeoutMs:3000}),
      delay(100).then(() => rpc("act", {...click, revision:fill.revision})),
    ]);
    assert.deepEqual(acted, {ok:true, revision:fill.revision + 1});
    assert.deepEqual(waited, {matched:true, revision:acted.revision});
    const remote = {...options, env:{...options.env, DMB_RELAY_PORT:port}};
    const [reply] = mcp(remote, [call("remote", "observe", {targetId})]);
    assert.equal(reply.id, "remote");
    const observed = content(reply);
    assert.equal(observed.text, wait.textContains);
    assert.equal(observed.revision, acted.revision);
  } finally {
    stop();
    process.off("exit", stop);
    await closed;
  }
});

test("relay self-test completes the loopback and stdio proof", t => {
  const output = run(fixture(t), "--self-test");
  assert.match(output, /OK:.*server\/discover 2026-07-28.*Submitted: hello \(revision 3\)/);
});
