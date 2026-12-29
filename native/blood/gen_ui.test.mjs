// node native/blood/gen_ui.test.mjs .scratch/dmb-blood.exe [dmb]
// node native/blood/gen_ui.test.mjs --reference-only
import assert from "node:assert/strict";
import {spawnSync} from "node:child_process";
import {existsSync,readFileSync,renameSync,writeFileSync} from "node:fs";
import {join} from "node:path";
import test from "node:test";
import {blood,rust,referenceOnly,workspace} from "./live.test.mjs";

const spec={
  title:'Roadmap <Q1> & "Q2" __A2UI_JSON__',
  subtitle:"Sprint\u2028one\u2029two <ok> __PAGE_TITLE__",
  mode_badge:"Review · 日",
  metrics:[{label:"Checks",value:3,tone:"ok"},{label:"Next",value:"now"}],
  decisions:[{question:"Ship?",options:["Yes","No"],choice:"No",why:"Tests",reverse:"Undo"},{question:"Next?"}],
  suggestions:[{title:"Improve coverage",prompt:"Test <modules>",evidence:["src/main.ts",42]},
    {title:"Write docs",priority:"P2",kind:"docs",selected:true}],
  findings:[{severity:"P0",category:"docs",location:"README.md",detail:"Link missing"}],
  timeline:[{at:"10:15",label:"Build"},{time:"10:30",detail:"Review"}],
  comparison:[{dimension:"Size",delta:"-2"},{label:"Budget",detail:"ok"}],
};

function compare(label,exercise) {
  test("gen-ui "+label,()=>{
    function scenario(exe) {
      const {repo,env,git}=workspace("gen-ui-"+label);
      const records=[];
      const artifacts=[];
      function file(name,content) {
        const path=join(env.HOME,name);
        writeFileSync(path,typeof content==="string"?content:JSON.stringify(content));
        return path;
      }
      function run(args,input="",status=0) {
        const argv=args[0]==="prompt"?args:["gen-ui",...args];
        const proc=spawnSync(exe,argv,{cwd:repo,env,input,encoding:"utf8",timeout:30000,windowsHide:true});
        if (proc.error) throw proc.error;
        const {stdout,stderr}=proc;
        assert.equal(proc.status,status,[exe,...argv,stdout,stderr].join(" "));
        const output=args.includes("--json")&&stdout.trim()?JSON.parse(stdout):stdout;
        records.push({argv,output,stderr,status});
        return output;
      }
      function generate(args,slug,input="",plain=false) {
        const base=join(repo,".scratch","gen-ui",slug);
        const jsonPath=join(base,"surface.a2ui.json");
        const htmlPath=join(base,"index.html");
        assert.ok(!existsSync(base),base);
        const output=run([...args,"--root",repo,...(plain?[]:["--json"])],input);
        const json=readFileSync(jsonPath,"utf8");
        const html=readFileSync(htmlPath,"utf8");
        const bundle=JSON.parse(json);
        const model=bundle.messages[2].updateDataModel.value;
        const timestamp=model.meta.generatedAt;
        assert.match(timestamp,/^\d{4}-\d\d-\d\dT\d\d:\d\d:\d\dZ$/);
        for (const [path,text] of [[jsonPath,json],[htmlPath,html]]) {
          const field='"generatedAt": "'+timestamp+'"';
          assert.ok(text.includes(field),path);
          artifacts.push({path,bytes:Buffer.from(text.replace(field,'"generatedAt": "<time>"'))});
        }
        if (plain) {
          assert.ok(output.includes(jsonPath));
          assert.ok(output.includes(htmlPath));
        } else {
          const meta=output.ui_surface??output;
          assert.equal(meta.opened_browser,false);
          assert.equal(meta.slug,slug);
          assert.equal(meta.a2ui_path,jsonPath);
          assert.equal(meta.html_path,htmlPath);
          assert.equal(meta.component_count,bundle.messages[1].updateComponents.components.length);
        }
        return {model,bundle,html,jsonPath,output};
      }
      exercise({repo,git,file,run,generate});
      return {home:env.HOME,records,artifacts};
    }
    const expected=scenario(rust);
    if (referenceOnly) return;
    // Keep paths identical without allowing existing files to satisfy a generation check.
    renameSync(expected.home,expected.home+"-reference");
    const actual=scenario(blood);
    assert.deepEqual(actual.records,expected.records);
    assert.equal(actual.artifacts.length,expected.artifacts.length);
    for (const [i,{path,bytes}] of expected.artifacts.entries()) {
      const other=actual.artifacts[i];
      assert.equal(other.path,path);
      if (!bytes.equals(other.bytes)) {
        let pos=0;
        while (bytes[pos]===other.bytes[pos]) pos++;
        assert.fail(path+" differs at byte "+pos+" expected "+JSON.stringify(bytes.toString("utf8",pos,pos+100))+
          " got "+JSON.stringify(other.bytes.toString("utf8",pos,pos+100)));
      }
    }
  });
}

compare("render",({file,run,generate})=>{
  const rich=generate(["render","--slug","..Plan / Review!..","--stdin"],"Plan-Review",JSON.stringify(spec));
  assert.equal(rich.model.meta.title,spec.title);
  assert.equal(rich.model.findings.length,5);
  assert.deepEqual(rich.model.decisions[1].options,["Proceed"]);
  assert.deepEqual(rich.model.suggestions[0].evidence,["src/main.ts","42"]);
  assert.ok(rich.html.includes("<title>Roadmap &lt;Q1&gt; &amp; &quot;Q2&quot; __A2UI_JSON__</title>"));
  assert.ok(rich.html.includes("Sprint\\u2028one\\u2029two \\u003cok> __PAGE_TITLE__"));
  assert.ok(!rich.html.includes("<Q1>"));
  const validation=run(["validate-a2ui","--file",rich.jsonPath,"--json"]);
  assert.equal(validation.valid,true);
  assert.equal(validation.component_count,rich.output.component_count);
  assert.match(run(["validate",rich.jsonPath]),/^OK \(/);
  const fallback=generate(["render","--slug","..."],"surface","{}",true);
  assert.equal(fallback.model.meta.title,"Deepmodebot Visual Cockpit");
  const path=file("input.json",{title:"From disk"});
  const disk=generate(["render","--slug","x".repeat(70),"--file",path,"--stdin"],"x".repeat(64),"ignored");
  assert.equal(disk.model.meta.title,"From disk");
});

compare("validation",({file,run,generate})=>{
  const {bundle}=generate(["render","--slug","base"],"base","{}");
  function validate(data,valid=false) {
    const result=run(["validate",file("case.json",data),"--json"],"",valid?0:2);
    assert.equal(result.valid,valid);
    assert.equal(result.errors.length===0,valid);
    return result.errors.join("\n");
  }
  validate([]);
  validate({});
  validate({version:"1.0",catalog:{},messages:[]});
  function change(edit,valid=false) {
    const copy=structuredClone(bundle);
    const [a,b,c]=copy.messages;
    edit(copy,b.updateComponents.components,c.updateDataModel.value,a.createSurface);
    return validate(copy,valid);
  }
  change(b=>{b.version="0.9";b.catalog.protocolVersion="0";b.catalog.components={}});
  change(b=>{b.messages.push(b.messages[0],{version:"1.0",bogus:{}},null)});
  change(b=>{b.messages[1].version="2";b.messages[2].updateComponents={}});
  change((b,c,m,create)=>{create.surfaceId="";create.catalogId="unknown";b.messages[2].updateDataModel.path="/x"});
  change(b=>{b.messages[2].updateDataModel.value=[]});
  change((b,c)=>{c.length=0});
  change((b,c)=>{c.push(c[0],null,{}, {id:"unknown",component:"Unknown"})});
  change((b,c)=>{c[0].id="not-root"});
  assert.match(change((b,c)=>{c[0].children=["root","missing"]}),/cycle detected/);
  assert.match(change((b,c)=>{c.push({id:"extra",component:"Text",text:"Unused"})}),/orphan/);
  change((b,c)=>{c[0].children=[12];c[1].child=false;delete c[1].text});
  change((b,c)=>{c[0].title={"@path":"relative"};c[0].subtitle={"@path":"/missing"};c[1].text=123});
  change((b,c,m)=>{m["x/y"]={"~tag":["ok"]};c[1].text={"@path":"/x~1y/~0tag/0"}},true);
  change((b,c,m)=>{m.invalid=[42];c[1].text={"@path":"/invalid/0"}});
  change((b,c,m)=>{m.note="<iframe>";c[1].text="<script>"});
  change((b,c,m)=>{m.deep="leaf";for(let i=0;i<67;i++) m.deep=[m.deep]});
  run(["validate-a2ui","--file",file("invalid.json",{version:"0"})],"",2);
});

compare("suggest",({repo,git,generate})=>{
  writeFileSync(join(repo,"README.md"),"# Guide\n[Read more](missing.md)\n- [ ] Add unit tests\n");
  writeFileSync(join(repo,"worker.ts"),"// TODO: test the parser\nexport const id = 4;\n");
  git("add","README.md","worker.ts");
  git("commit","-qm","Add local tasks");
  const one=generate(["from-suggest","--slug","preview","--limit","1"],"preview");
  assert.equal(one.model.suggestions.length,1);
  assert.ok(one.model.findings.length);
  const all=generate(["prompt","suggest","--ui"],"suggest");
  assert.ok(all.model.suggestions.length>1);
  assert.equal(all.output.total_leverage_tasks,all.model.suggestions.length);
  assert.deepEqual(all.model.suggestions[0],one.model.suggestions[0]);
  generate(["from-suggest","--slug","plain"],"plain","",true);
});

compare("grill",({repo,git,file,generate})=>{
  const custom=generate(["from-grill","--spec-stdin","--slug","decisions"],"decisions",JSON.stringify({decisions:spec.decisions}));
  assert.match(custom.model.meta.title,/Decision & Plan Grill/);
  assert.equal(custom.model.decisions.length,2);
  generate(["from-grill","--spec-file",file("spec.json",spec),"--slug","disk"],"disk","",true);
  writeFileSync(join(repo,"auth.ts"),"// Explain a local fixture\nexport const check = user => user.active;\n");
  git("add","auth.ts");
  const diff=generate(["from-grill"],"grill");
  assert.ok(diff.model.findings.some(f=>f.category==="sensitive-path"));
  assert.ok(diff.model.findings.some(f=>f.category==="added-comment"));
  git("commit","-qm","Fixture change");
  const base=generate(["from-grill","--base","HEAD~1","--slug","base"],"base");
  assert.deepEqual(base.model.findings,diff.model.findings);
});

compare("errors",({repo,file,run})=>{
  run(["--help"]);
  const malformed=file("malformed.json","{");
  for (const args of [
    [],["unknown"],["render"],["render","--slug"],["render","--bad"],["validate"],["validate","--unknown"],
    ["validate",malformed],["from-grill"],["from-suggest"],["from-suggest","--limit","bad"],
    ["from-grill","--root",repo,"--spec-file",malformed],["render","--root",repo,"--slug","bad","--file",malformed],
  ]) run(args,"",2);
  run(["render","--root",repo,"--slug","invalid","--stdin"],JSON.stringify({title:"<script>"}),2);
});
