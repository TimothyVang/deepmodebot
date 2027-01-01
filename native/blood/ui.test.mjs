// node native/blood/ui.test.mjs .scratch/dmb-blood.exe [dmb]
// node native/blood/ui.test.mjs --reference-only
import assert from "node:assert/strict";
import {spawnSync} from "node:child_process";
import {createHash} from "node:crypto";
import {existsSync,mkdirSync,readFileSync,renameSync,writeFileSync} from "node:fs";
import {delimiter,dirname,isAbsolute,join} from "node:path";
import test from "node:test";
import {blood,rust,referenceOnly,workspace,moveFolder} from "./live.test.mjs";

function compare(label,gate,exercise,options={}) {
  test("UI "+label,options,()=>{
    function scenario(exe) {
      const {repo,env}=workspace("ui-"+label);
      const records=[];
      const read=path=>readFileSync(join(repo,path),"utf8");
      function write(path,body) {
        mkdirSync(dirname(join(repo,path)),{recursive:true});
        writeFileSync(join(repo,path),body);
      }
      function run(args,status=0,plain=false,program=exe) {
        // All visual-gate calls, including error cases, must avoid browser capture.
        const argv=["gate",gate,...args];
        if (gate==="visual-gate") argv.push("--no-screenshots");
        if (!plain) argv.push("--json");
        const proc=spawnSync(program,argv,{cwd:repo,env,input:"",encoding:"utf8",windowsHide:true,timeout:30000});
        if (proc.error) throw proc.error;
        const {stdout,stderr}=proc;
        assert.equal(proc.status,status,[program,...argv,stdout,stderr].join(" "));
        const output=plain || !stdout.trim() ? stdout : JSON.parse(stdout);
        records.push({status,output,stderr});
        return output;
      }
      exercise({repo,env,run,read,write,records});
      return {home:env.HOME,records:JSON.parse(JSON.stringify(records,(key,value)=>{
        if (key==="timestamp_utc") {
          assert.ok(Number.isFinite(Date.parse(value)));
          return "<timestamp>";
        }
        return value;
      }))};
    }
    const expected=scenario(rust);
    if (referenceOnly) return;
    moveFolder(expected.home,expected.home+"-reference");
    assert.deepEqual(scenario(blood).records,expected.records);
  });
}

compare("static","ui",({run,write,repo})=>{
  run(["--warn-only"],2);
  run(["--not-an-option"],2);
  assert.match(run(["--browser-snippet"],0,true),/overflowX/);
  write("app/title.tsx","export const Title = () => <h1>Saved reports</h1>;\n");
  assert.deepEqual(run(["app/title.tsx"]).findings,[]);
  write("app/Hero.tsx",[
    "export function Hero() {",
    "  window.addEventListener('scroll', onScroll);",
    "  ScrollTrigger.killAll();",
    '  return <section className="cursor-none">',
    '    <div className="bg-purple-500 blur-3xl" />',
    '    <h1 className="bg-clip-text text-transparent from-indigo-500 to-purple-500">',
    "      Elevate your workflow with a seamless experience",
    "    </h1>",
    "    <div onClick={openModal}>Launch</div>",
    "  </section>;",
    "}",
  ].join("\n"));
  write("app/layout.css","body { cursor: none; transition: all 1s; }\n.orb { filter: blur(24px); }\n"+
    "@keyframes shift { from { --glow: 0; } to { --glow: 1; } }\n");
  write("app/index.html","<!doctype html><html><body><img src='test.png'><button></button></body></html>");
  write("app/node_modules/ignored.css","body { cursor: none; }\n");
  write("app/notes.txt","body { cursor: none; }\n");
  const result=run(["--root",join(repo,"app"),"--fail-on-p1"],1);
  assert.equal(result.files,4);
  for (const rule of ["ui-clickable-div","ui-ai-slop-copy","ui-heavy-blur","ui-keyframe-css-var"]) {
    assert.ok(result.findings.some(item=>item.rule===rule),rule);
  }
  assert.deepEqual(run(["--root=app"],1),result);
  run(["app/layout.css"],1,true);
});

compare("taste","taste-init",({run,repo,read,write,records})=>{
  const root=["--root",repo];
  const date=["--approved-on","2025-05-19"];
  const presets=run(["--list-presets"]);
  assert.ok(presets.web_presets.swiss && presets.mobile_patterns["bottom-tabs"]);
  run(["--list-presets"],0,true);
  assert.equal(run(["check",...root],1).errors.length,2);
  run(["init",...root,"--web-preset","missing"],2);
  run(["init",...root,"--mobile-pattern","missing"],2);
  assert.deepEqual(run([...root,...date,"--no-ux-rules"]).written,["TASTE.md"]);
  records.push(read("TASTE.md"));
  assert.ok(!existsSync(join(repo,"UX_RULES.md")));
  run(["check",...root],1,true);
  run(["init",...root,...date],1);
  const chosen=["init",...root,...date,"--project","Queue Reports","--mode","persuade",
    "--web-preset","swiss","--mobile-pattern","sheet-drawer","--accent","#f23c14",
    "--pov","A quiet archive of previous results.","--force"];
  assert.deepEqual(run(chosen).written,["TASTE.md","UX_RULES.md"]);
  assert.match(read("TASTE.md"),/#f23c14/);
  records.push(read("TASTE.md"),read("UX_RULES.md"));
  run(["check",...root]);
  run(["check",...root],0,true,rust);
  write("TASTE.md","<project-name>\n");
  assert.equal(run(["check",...root],1).errors.length,3);
  run(chosen,0,true);
  renameSync(join(repo,"TASTE.md"),join(repo,"saved.md"));
  write("docs/TASTE.md",read("saved.md"));
  run(["check",...root]);
});

const hash=text=>createHash("sha256").update(text).digest("hex");
const html="<!doctype html><html><body><h1>Reports</h1></body></html>\n";
// Synthetic inputs for the metrics parser only. No screenshot or shipping evidence.
const metrics={
  desktop:{viewport:"1440x900",overflowX:0,bodySizePx:16,h1SizePx:64,h1ToBodyRatio:4,
    fonts:["Instrument Serif"],loadedWebfonts:["Instrument Serif"],maxNestedBorderDepth:1,
    transitionAllCount:0,cls:0.01,loafMaxBlockingMs:12},
  mobile:{viewport:"390x844",overflowX:0,tinyMobileTargets:[]},
  reduced_motion:{hiddenTextCount:0,hiddenText:[]},
  console_errors:[],page_errors:[],invisible_focus_stops:0,
};

compare("metrics","visual-gate",({run,read,write,repo})=>{
  const target=join(repo,"site","index.html");
  const out=".scratch/fixture";
  const path=out+"/ui-gate-receipt.json";
  const verify=["--verify-receipt",path];
  const base=[target,"--out-dir",out];
  const probe=[...base,"--metrics-json","input.json","--mode","operate","--wait-ms","25"];
  write("site/index.html",html);
  run([],2);
  run(["missing.html"],2);
  run(verify,2);
  write("invalid.json","{");
  run(["--verify-receipt","invalid.json"],2);
  const missing=run(base,1);
  assert.equal(missing.probe_source,"none");
  assert.deepEqual(JSON.parse(read(path)),missing);
  assert.equal(run(verify,1).probe_ok,false);
  for (const body of ["{","{}",'{"desktop":{"overflowX":0,"bodySizePx":16}}']) {
    write("input.json",body);
    run(probe,1);
  }
  write("input.json",JSON.stringify(metrics));
  const clean=run(probe);
  assert.equal(clean.ok,true);
  assert.deepEqual(clean.screenshots,{});
  assert.deepEqual(clean.file_hashes,{"index.html":hash(html)});
  assert.equal(clean.source_sha256,hash("index.html:"+hash(html)+"\n"));
  assert.deepEqual(JSON.parse(read(path)),clean);
  const checked=run(verify,1);
  assert.equal(checked.screenshots_ok,false);
  assert.ok(checked.fresh_ok && checked.probe_ok && checked.findings_ok);
  assert.deepEqual(run(verify,1,false,rust),checked);
  write("site/index.html",html+"<!-- changed -->\n");
  assert.equal(run([target,...verify],1).fresh_ok,false);
  run(verify,1,true);
  write("site/style.css","body { color: black; }\n");
  write("site/ignored.txt","notes\n");
  const directory=run(["site","--metrics-json","input.json"]);
  assert.deepEqual(Object.keys(directory.file_hashes).sort(),["index.html","style.css"]);
  assert.deepEqual(JSON.parse(read(".scratch/ui-gate/ui-gate-receipt.json")),directory);
  const bad={
    desktop:{...metrics.desktop,overflowX:8,overflowOffenders:["#banner"],maxNestedBorderDepth:3,
      cls:0.15,transitionAllCount:4,h1ToBodyRatio:1.1,fonts:["Arial"],loadedWebfonts:[],loafMaxBlockingMs:270},
    mobile:{...metrics.mobile,overflowX:4,tinyMobileTargets:["#button"],brokenImages:["logo.png"]},
    reduced_motion:{hiddenTextCount:1,hiddenText:["Title"]},
    console_errors:["Missing icon"],page_errors:["Example exception"],invisible_focus_stops:2,
  };
  write("input.json",JSON.stringify(bad));
  const failure=run([...base,"--metrics-json","input.json"],1);
  assert.ok(failure.counts.P0>0 && failure.counts.P1>0);
  assert.deepEqual(JSON.parse(read(path)),failure);
  assert.equal(run(verify,1).findings_ok,false);
  run(probe,1,true);
});

compare("motion-errors","motion-diff",({run})=>{
  run([],2);
  run(["one"],2);
  run(["one","two","--mode","unknown"],2);
  for (const fps of ["0","-5","NaN","invalid"]) run(["one","two","--fps",fps],2);
  run(["one","two"],2);
});

// Uncompressed monochrome YUV4MPEG2 clips let the CLI use the real local decoder.
function clip(offset) {
  const frames=[Buffer.from("YUV4MPEG2 W64 H36 F25:1 Ip A1:1 Cmono\n")];
  for (const value of [20,20,20,40,60,80,100,120,140,160,160,160]) {
    frames.push(Buffer.from("FRAME\n"),Buffer.alloc(64*36,value+offset));
  }
  return Buffer.concat(frames);
}

const ffmpegName=process.platform==="win32" ? "ffmpeg.exe" : "ffmpeg";
const decoderDir=process.env.PATH.split(delimiter).find(dir=>isAbsolute(dir) && existsSync(join(dir,ffmpegName)));
compare("motion-clips","motion-diff",({run,write,env})=>{
  env.PATH+=delimiter+decoderDir;
  write("reference.y4m",clip(0));
  write("candidate.y4m",clip(40));
  const same=["reference.y4m","reference.y4m"];
  const changed=["reference.y4m","candidate.y4m"];
  const report=run(same);
  assert.equal(report.ok,true);
  assert.equal(report.activity_curve_rmse,0);
  assert.equal(report.pixel_mismatch.max,0);
  run([...same,"--fps","25","--mode","pixel"],0,true);
  const difference=run([...changed,"--mode","pixel"],1);
  assert.ok(difference.pixel_mismatch.mean>0);
  assert.match(difference.failures.join("\n"),/pixel mismatch/);
  run([...changed,"--mode","motion"]);
},{skip:decoderDir ? false : "requires local ffmpeg"});
