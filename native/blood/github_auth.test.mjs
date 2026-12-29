// node native/blood/github_auth.test.mjs .scratch/dmb-blood.exe
import assert from "node:assert/strict";
import {spawnSync} from "node:child_process";
import {generateKeyPairSync,verify} from "node:crypto";
import {copyFileSync,existsSync,linkSync,mkdirSync,mkdtempSync,readFileSync,realpathSync,
  rmSync,statSync,writeFileSync} from "node:fs";
import {delimiter,join,resolve} from "node:path";
import test from "node:test";
import {fileURLToPath} from "node:url";

// Executed by the curl fixture in a separate process with a public key only.
// Do not include the input or any decoded values in exceptions or test output.
function validSignature() {
  try {
    const jwt=readFileSync(0,"utf8");
    if (!/^[\w-]+\.[\w-]+\.[\w-]+$/.test(jwt)) return false;
    const [header,payload,signature]=jwt.split(".");
    const decode=value=>JSON.parse(Buffer.from(value,"base64url").toString("utf8"));
    const meta=decode(header);
    const claims=decode(payload);
    const now=Math.floor(Date.now()/1000);
    return meta.alg==="RS256" && meta.typ==="JWT" && claims.iss==="offline-client" &&
      Number.isSafeInteger(claims.iat) && Number.isSafeInteger(claims.exp) &&
      claims.exp-claims.iat===600 && Math.abs(now-claims.iat-60)<30 &&
      verify("RSA-SHA256",Buffer.from(header+"."+payload),readFileSync("public.pem"),
        Buffer.from(signature,"base64url"));
  } catch { return false; }
}

if (process.argv[2]==="--verify") process.exit(validSignature()?0:1);

const windows=process.platform==="win32";
const suffix=windows?".exe":"";
const scratch=fileURLToPath(new URL("../../.scratch/",import.meta.url));
const {installFixture,linkFixtureTool}=await import("./fixture.mjs");
const candidate=resolve(process.argv[2]);

function setup(home) {
  const paths=process.env.PATH.split(delimiter).filter(Boolean);
  const bin=join(home,"bin");
  mkdirSync(bin);
  const curl=join(bin,"curl"+suffix);
  const exe=join(bin,"dmb"+suffix);
  const tmp={TMP:home,TEMP:home,TMPDIR:home};
  installFixture(curl);
  // Place the fixture beside the candidate, ahead of any system curl on Windows.
  copyFileSync(candidate,exe);
  copyFileSync(fileURLToPath(import.meta.url),join(home,"verify.mjs"));
  const node=join(bin,"node"+suffix);
  if (windows) {
    try { linkSync(process.execPath,node); } catch { copyFileSync(process.execPath,node); }
  } else linkFixtureTool(process.execPath,node);
  const env={...tmp,PATH:bin,HOME:home,USERPROFILE:home,APPDATA:home,LOCALAPPDATA:home,
    DEEPMODEBOT_CONFIG_DIR:home,DEEPMODEBOT_HOME:home,DMB_AUTH_FIXTURE:"offline",
    HTTPS_PROXY:"http://127.0.0.1:1",ALL_PROXY:"http://127.0.0.1:1"};
  if (windows) Object.assign(env,{SystemRoot:process.env.SystemRoot,WINDIR:process.env.WINDIR,
    PATHEXT:".EXE",ComSpec:join(process.env.SystemRoot,"System32","cmd.exe")});
  const openssl=paths.concat(windows?["C:/Program Files/Git/usr/bin"]:[])
    .map(dir=>join(dir,"openssl"+suffix)).find(path=>statSync(path,{throwIfNoEntry:false})?.isFile());
  assert.ok(openssl,"real openssl is required for signing");
  if (!windows) linkFixtureTool(realpathSync(openssl),join(bin,"openssl"));
  else if (!existsSync("C:/Program Files/Git/usr/bin/openssl.exe")) {
    // Keep supporting DLLs available without exposing the rest of the host PATH.
    const dir=paths.find(path=>join(path,"openssl.exe")===openssl);
    assert.ok(dir && !existsSync(join(dir,"curl.exe")),"need an isolated OpenSSL directory");
    env.PATH+=delimiter+dir;
  }
  const options={cwd:home,env,input:"",encoding:"utf8",timeout:15000,windowsHide:true};
  const probe=spawnSync(curl,["--fixture-probe"],options);
  assert.equal(probe.stdout?.trim(),"offline-app-curl-v1");
  return args=>{
    const result=spawnSync(exe,["github-app",...args],options);
    assert.equal(result.status,0,"offline command failed: "+args[0]);
    assert.ok(result.stderr==="","unexpected diagnostics from "+args[0]);
    return result.stdout;
  };
}

test("GitHub App signs requests and reuses only fresh cached installation tokens",()=>{
  mkdirSync(scratch,{recursive:true});
  const home=realpathSync(mkdtempSync(join(scratch,"gh-auth-")));
  const run=setup(home);
  const pem=join(home,"ephemeral.pem");
  const cache=join(home,"token-cache.json");
  const routes=()=>readFileSync(join(home,"routes.txt"),"utf8").trim().split(/\r?\n/);
  const {publicKey,privateKey}=generateKeyPairSync("rsa",{modulusLength:2048});
  writeFileSync(join(home,"public.pem"),publicKey.export({type:"spki",format:"pem"}));
  writeFileSync(join(home,"github-app.json"),JSON.stringify({
    app_id:71,client_id:"offline-client",slug:"notes-app",html_url:"https://example.invalid/notes",
    owner:"local",app_owner:"local",private_key_path:pem
  }));
  const parse=text=>{
    try { return JSON.parse(text); } catch { assert.fail("invalid JSON returned by offline client"); }
  };
  const issue=()=>{
    const answer=run(["token","--repo","local/notes"]);
    assert.ok(answer.replaceAll("\r\n","\n")==="fixture-installation-only\n","unexpected token output");
  };
  try {
    writeFileSync(pem,privateKey.export({type:"pkcs8",format:"pem"}),{mode:0o600});
    const identity=parse(run(["whoami"]));
    assert.ok(identity.slug==="notes-app" && identity.bot==="notes-app[bot]");
    assert.ok(identity.installations?.length===1);
    const item=identity.installations[0];
    assert.ok(item.id===72 && item.account==="local" && item.selection==="selected");
    assert.deepEqual(routes(),["list"]);
    issue();
    assert.deepEqual(routes(),["list","lookup","issue"]);
    const saved=parse(readFileSync(cache,"utf8"));
    assert.ok(saved["72"]?.token==="fixture-installation-only");
    assert.ok(saved["72"].expires===Date.UTC(2099,0,1)/1000);
    issue();
    assert.deepEqual(routes(),["list","lookup","issue","lookup"]);
    saved["72"].expires=Math.floor(Date.now()/1000)+300;
    saved["72"].token="fixture-near-expiry";
    writeFileSync(cache,JSON.stringify(saved));
    issue();
    assert.deepEqual(routes(),["list","lookup","issue","lookup","lookup","issue"]);
    assert.ok(parse(readFileSync(cache,"utf8"))["72"]?.token==="fixture-installation-only");
  } finally {
    rmSync(home,{recursive:true,force:true,maxRetries:10,retryDelay:200});
  }
});
