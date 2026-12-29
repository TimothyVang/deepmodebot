// node native/blood/seo.test.mjs .scratch/dmb-blood.exe [dmb]
// --reference-only validates the fixtures against Rust. All URLs are static markup.
import assert from "node:assert/strict";
import {spawnSync} from "node:child_process";
import {mkdirSync,writeFileSync} from "node:fs";
import {dirname,join} from "node:path";
import test from "node:test";
import {rust,blood,referenceOnly,workspace} from "./live.test.mjs";

function compare(name,exercise) {
  test("gate seo "+name,()=>{
    function invoke(exe,label) {
      const {repo,env} = workspace("seo-"+name.split(" ")[0]+"-"+label);
      const records = [];
      function write(file,text) {
        const path = join(repo,file);
        mkdirSync(dirname(path),{recursive:true});
        writeFileSync(path,text);
      }
      function run(status,...args) {
        const proc = spawnSync(exe,["gate","seo",...args],{
          cwd:repo,env,input:"",encoding:"utf8",windowsHide:true,timeout:30000,
        });
        if(proc.error) throw proc.error;
        const {stdout,stderr} = proc;
        assert.equal(proc.status,status,[exe,...args,stdout,stderr].join(" "));
        const output = args.includes("--json") && stdout ? JSON.parse(stdout) : stdout;
        records.push({status:proc.status,output,stderr});
        return status===2 ? stderr : output;
      }
      function scan(status,...args) {
        const report = run(status,"--json",...args);
        assert.equal(report.ok,status===0);
        assert.equal(report.errors,report.findings.filter(f=>f.severity==="error").length);
        assert.equal(report.warnings,report.findings.filter(f=>f.severity==="warning").length);
        return report;
      }
      exercise({write,scan,run});
      return records;
    }
    const reference = invoke(rust,"rust");
    if(!referenceOnly) assert.deepEqual(invoke(blood,"blood"),reference);
  });
}

const title = "Field guide to local restoration projects";
const description = "Explore profiles of volunteer groups restoring rivers and parks in local communities.";
const viewport = '<meta name="viewport" content="width=device-width, initial-scale=1" />';
const canonical = '<link rel="canonical" href="https://example.invalid/guide" />';
const social = ["title","description","image"].map(key=>'<meta property="og:'+key+'" content="Example" />').join("\n");
const tags = '<title>'+title+'</title><meta name="description" content="'+description+'" />'+social;
const ld = text=>'<script type="application/ld+json">'+text+'</script>';
const page = (body="",head=tags)=>'<!doctype html><html lang="en"><head>'+viewport+canonical+head+
  '</head><body><h1>Local projects</h1>'+body+'</body></html>';
const rules = report=>report.findings.map(f=>f.rule);

compare("usage, missing targets and empty workspace",({scan,run})=>{
  assert.match(run(0,"--help"),/Usage: dmb gate seo/);
  for(const args of [["--bogus"],["--root"],["one","two"]]) assert.match(run(2,...args),/Usage:/);
  assert.match(run(2,"missing.html","--json"),/target does not exist: missing.html/);
  assert.equal(scan(0).html_files_checked,0);
  assert.match(run(0,"--strict"),/seo \[OK\]: 0 HTML file/);
});

compare("directory detection versus explicit files",({scan,write})=>{
  write("site/index.html",page());
  write("site/docs/page.htm",page());
  write("site/page.astro",page());
  write("site/components/card.tsx","export const Card = () => <aside>Card</aside>");
  write("site/teaser-fragment.html","<html></html>");
  write("site/partial.html","<html></html>");
  write("site/node_modules/example.html","<html></html>");
  write("site/late.html","é".repeat(1536)+"<html></html>");
  write("site/intro.html","é".repeat(920)+page());
  write("site/other.txt","<html></html>");
  write("site/sitemap.xml","<urlset/>");
  const site = scan(0,"--root","site","--strict");
  assert.equal(site.html_files_checked,4);
  assert.equal(site.site_files.has_sitemap_xml,true);
  const single = scan(0,"site/index.html");
  assert.equal(single.html_files_checked,1);
  assert.equal(single.site_files.has_sitemap_xml,false);
  for(const target of ["teaser-fragment.html","other.txt"]) {
    const report = scan(1,"site/"+target);
    assert.equal(report.html_files_checked,1);
    assert.equal(report.findings[0].file,target);
  }
});

compare("malformed markup and JSON-LD diagnostics",({write,run,scan})=>{
  write("bad.html",'<html><head>'+ld("{bad")+ld('[false,{},{"@context":"https://schema.org","@graph":[]}]')+
    '</head><body><h3>Missing levels</h3><img src="p.png"><a href="/docs">Read more</a><input></body></html>');
  const bad = scan(1,"bad.html");
  for(const rule of ["html-lang","title-missing","meta-description","viewport","h1-missing","img-alt",
    "anchor-text","agentic-form-labels","json-ld-parse","json-ld-shape","json-ld-context","json-ld-type"]) {
    assert.ok(rules(bad).includes(rule),rule);
  }
  assert.match(run(1,"bad.html"),/seo \[FAIL\]/);
  write("good.html",page("",tags+ld('{"@context":"https://schema.org","@type":"Thing","name":"<1234567é"}')));
  assert.deepEqual(scan(0,"good.html","--strict").findings,[]);
  write("canonical.html",page("",tags+canonical));
  assert.deepEqual(rules(scan(1,"canonical.html")),["canonical-invalid"]);
});

compare("next metadata, JSX attributes and missing metadata",({write,scan})=>{
  const metadata = "export const metadata = {\n title: '"+title+"',\n description: \""+description+"\",\n openGraph: {}\n};\n";
  const html = page('<label htmlFor="query">Search</label><input id="query"/><img alt={caption} src="pic.png" width="20" height="20"/>',"");
  for(const ext of ["tsx","jsx","astro"]) {
    write("app/layout."+ext,metadata+html);
    assert.deepEqual(scan(0,"app/layout."+ext,"--strict").findings,[]);
  }
  write("fallback.html",metadata+html);
  assert.deepEqual(rules(scan(1,"fallback.html")),["title-missing","meta-description","opengraph","opengraph","opengraph"]);
  write("broken.tsx",metadata+html+'<img alt={café');
  assert.equal(scan(0,"broken.tsx").html_files_checked,1);
});

compare("labels and strict warnings",({write,scan,run})=>{
  const labelled = '<label for="q">Query</label><input id="q"><textarea aria-label="Details"></textarea>'+
    '<select aria-labelledby="title"></select><input type="hidden"><input type="submit"><input type="button">'+
    '<a href="/guide" aria-label="Restoration projects">Click here</a>';
  write("index.html",page(labelled));
  assert.deepEqual(scan(0,"--strict").findings,[]);
  write("index.html",page(labelled+'<input aria-label=" "><select id="missing"></select><a href="/x">here</a>'));
  const normal = scan(0);
  assert.deepEqual(rules(normal),["anchor-text","agentic-form-labels"]);
  assert.match(normal.findings[1].message,/^2 form control/);
  assert.deepEqual(scan(1,"--strict"),{...normal,ok:false});
  assert.match(run(0),/\[WARNING\] index.html \(agentic-form-labels\)/);
});

compare("robots, sitemap and llms.txt",({write,scan})=>{
  write("index.html",page());
  write("robots.txt","User-agent: *\nAllow: /\nSitemap: /sitemap.xml\n");
  write("sitemap.xml","<urlset/>");
  write("llms.txt","Missing heading\n"+"é".repeat(12500));
  const bad = scan(1);
  assert.deepEqual(bad.site_files,{has_robots_txt:true,has_sitemap_xml:true,has_llms_txt:true});
  assert.deepEqual(rules(bad),["robots-sitemap","robots-ai-policy","llms-txt-h1","llms-txt-summary","llms-txt-size"]);
  assert.deepEqual(scan(0,"index.html","--strict").findings,[]);
  write("robots.txt","User-agent: claude-searchbot\nAllow: /\nsItEmAp: https://example.invalid/sitemap.xml\n");
  write("llms.txt","# Local projects\n\n> Restoration groups by location.\n");
  assert.deepEqual(scan(0,"--strict").findings,[]);
});
