// node native/blood/docs.test.mjs .scratch/dmb-blood.exe [dmb]
// --reference-only validates generated local fixtures against Rust.
import assert from "node:assert/strict";
import {spawnSync} from "node:child_process";
import {mkdirSync,writeFileSync} from "node:fs";
import {dirname,join} from "node:path";
import test from "node:test";
import {crc32,deflateRawSync} from "node:zlib";
import {rust,blood,referenceOnly,workspace} from "./live.test.mjs";

// Minimal ZIP32 writer. Both headers include sizes and CRCs, so a damaged
// document body can be distinguished from a damaged archive.
function archive(members,deflate) {
  const files = [];
  const directory = [];
  let offset = 0;
  for(const [name,text] of Object.entries(members)) {
    const filename = Buffer.from(name);
    const data = Buffer.from(text);
    const payload = deflate ? deflateRawSync(data) : data;
    const local = Buffer.alloc(30);
    local.writeUInt32LE(0x04034b50);
    local.writeUInt16LE(20,4);
    local.writeUInt16LE(0x800,6);
    local.writeUInt16LE(deflate ? 8 : 0,8);
    local.writeUInt16LE(33,12); // 1980-01-01
    local.writeUInt32LE(crc32(data),14);
    local.writeUInt32LE(payload.length,18);
    local.writeUInt32LE(data.length,22);
    local.writeUInt16LE(filename.length,26);
    const central = Buffer.alloc(46);
    central.writeUInt32LE(0x02014b50);
    central.writeUInt16LE(20,4);
    local.copy(central,6,4);
    central.writeUInt32LE(offset,42);
    directory.push(central,filename);
    files.push(local,filename,payload);
    offset += local.length+filename.length+payload.length;
  }
  const index = Buffer.concat(directory);
  const end = Buffer.alloc(22);
  end.writeUInt32LE(0x06054b50);
  end.writeUInt16LE(directory.length/2,8);
  end.writeUInt16LE(directory.length/2,10);
  end.writeUInt32LE(index.length,12);
  end.writeUInt32LE(offset,16);
  return Buffer.concat([...files,index,end]);
}

function compare(name,exercise) {
  test("gate docs "+name,()=>{
    function invoke(exe,label) {
      const {repo,env} = workspace("docs-"+name.split(" ")[0]+"-"+label);
      const records = [];
      function write(file,data) {
        const path = join(repo,file);
        mkdirSync(dirname(path),{recursive:true});
        writeFileSync(path,data);
      }
      function run(status,...args) {
        const result = spawnSync(exe,["gate","docs",...args],{
          cwd:repo,env,input:"",encoding:"utf8",windowsHide:true,timeout:30000,
        });
        if(result.error) throw result.error;
        const {stdout,stderr} = result;
        assert.equal(result.status,status,[exe,...args,stdout,stderr].join(" "));
        const output = args.includes("--json") && stdout ? JSON.parse(stdout) : stdout;
        records.push({status:result.status,output,stderr});
        return status===2 ? stderr : output;
      }
      function scan(status,...args) {
        const result = run(status,"--json",...args);
        assert.equal(result.ok,status===0);
        assert.equal(result.documents.length,result.files_checked);
        for(const severity of ["error","warning"]) {
          assert.equal(result[severity+"s"],result.findings.filter(f=>f.severity===severity).length);
        }
        return result;
      }
      exercise({run,scan,write});
      return records;
    }
    const expected = invoke(rust,"rust");
    if(!referenceOnly) assert.deepEqual(invoke(blood,"blood"),expected);
  });
}

const rules = result=>result.findings.map(f=>f.rule);
const pdf = Buffer.from("%PDF-1.7\n%\xff\xfe\n/Type /Pages /Count 2\n/Type/Page\n/Type  /Page >>\n%%EOF\n","latin1");
const worksheet = cells=>'<worksheet><sheetData><row>'+cells+'</row></sheetData></worksheet>';
const slide = text=>'<p:sld xmlns:p="urn:p" xmlns:a="urn:a"><p:sp><a:t>'+text+'</a:t></p:sp></p:sld>';
const document = text=>'<w:document xmlns:w="urn:w"><w:body><w:p><w:r><w:t>'+text+'</w:t></w:r></w:p></w:body></w:document>';

compare("usage and unsupported targets",({run,scan})=>{
  assert.match(run(0,"--help"),/Usage: dmb gate docs/);
  for(const args of [["--bad"],["a","b"],["--root"]]) assert.match(run(2,...args),/Usage:/);
  assert.match(run(2,"missing.pdf","--json"),/target does not exist/);
  assert.match(run(2,"README.md"),/unsupported document extension '.md'/);
  assert.equal(scan(0).files_checked,0);
});

compare("pdf header, page objects, Count fallback and trailing EOF",({write,run,scan})=>{
  write("docs/valid.pdf",pdf);
  assert.deepEqual(scan(0,"docs/valid.pdf").documents,[{file:"valid.pdf",kind:"pdf",stats:{bytes:pdf.length,approx_pages:2}}]);
  write("count.pdf","%PDF-1.5\n/Type /Pages /Count 1\n%%EOF");
  assert.equal(scan(0,"count.pdf").documents[0].stats.approx_pages,0);
  write("bad.pdf","/Type /Pages\n/Type /Page_1\n%%EOF"+" ".repeat(2048));
  assert.deepEqual(rules(scan(1,"bad.pdf")),["pdf-header","pdf-eof","pdf-no-pages"]);
  assert.match(run(1,"bad.pdf"),/docs \[FAIL\]/);
});

for(const deflate of [false,true]) {
  compare((deflate?"deflated":"stored")+" Office archives in mixed directory",({write,scan,run})=>{
    write("release/report.pdf",pdf);
    write("release/readme.txt","not a document");
    write("release/node_modules/skip.pdf","invalid");
    write("release/budget.xlsx",archive({
      "xl/sharedStrings.xml":"<sst><si><t>Total</t></si></sst>",
      "xl/worksheets/sheet1.xml":worksheet('<c r="A1" t="s"><v>0</v></c><c r="B1"><f>SUM(B2:B3)</f><v>8</v></c>'),
      "xl/_rels/workbook.xml.rels":'<Relationships><Relationship Target="worksheets/sheet1.xml"/></Relationships>',
    },deflate));
    write("release/deck.pptx",archive({"ppt/slides/slide1.xml":slide("Project summary &amp; next steps")},deflate));
    write("release/notes/intro.docx",archive({
      "word/document.xml":document("Introduction — café"),
      "_rels/.rels":'<Relationships><Relationship Target="/word/document.xml"/><Relationship TargetMode="External" Target="https://example.invalid/"/></Relationships>',
    },deflate));
    const report = scan(0,"--strict","--root","release");
    assert.deepEqual(report.findings,[]);
    assert.deepEqual(report.documents.map(doc=>[doc.file,doc.stats]),[
      ["budget.xlsx",{sheets:1,formulas:1,error_cells:0}],["deck.pptx",{slides:1}],
      ["notes/intro.docx",{paragraphs:1}],["report.pdf",{approx_pages:2,bytes:pdf.length}],
    ]);
    assert.match(run(0,"release"),/docs \[OK\]: 4 file/);

    write("release/budget.xlsx",archive({
      "xl/sharedStrings.xml":"<sst><si><r><t>Tot</t></r><r><t>al</t></r></si></sst>",
      "xl/worksheets/sheet1.xml":worksheet('<c r="A1" t="s"><v>0</v></c><c r="B1" t="n"><v>12.50</v></c><c r="C1" t="e"><f>#REF!+1</f><v>#DIV/0!</v></c>'),
    },deflate));
    const sheet = scan(1,"release/budget.xlsx");
    assert.deepEqual(rules(sheet),["xlsx-hardcoded-total","xlsx-formula-error","xlsx-cell-error"]);
    assert.deepEqual(sheet.documents[0].stats,{sheets:1,formulas:1,error_cells:2});

    write("release/deck.pptx",archive({
      "ppt/slides/slide1.xml":slide("Draft {{owner}}"),
      "ppt/slides/slide2.xml":slide(""),
      "ppt/slides/slide3.xml":slide("word ".repeat(141)),
      "ppt/slides/slideNotes.xml":slide("ignore"),
    },deflate));
    const deck = scan(1,"release/deck.pptx");
    assert.equal(deck.documents[0].stats.slides,3);
    assert.deepEqual(rules(deck),["pptx-unfilled-placeholder","pptx-blank-slide","pptx-dense-slide"]);

    write("release/notes/intro.docx",archive({
      "word/document.xml":document("Hello {{name}}"),
      "word/_rels/document.xml.rels":'<Relationships><Relationship Target="../media/missing.png"/></Relationships>',
    },deflate));
    const doc = scan(1,"release/notes/intro.docx");
    assert.deepEqual(rules(doc),["ooxml-broken-rel","docx-unfilled-placeholder"]);
    assert.match(doc.findings[0].message,/'media\/missing.png'/);
    assert.equal(scan(1,"release").files_checked,4);
  });
}

compare("malformed archives, XML and missing parts",({write,scan})=>{
  write("broken.docx","not an archive");
  write("mismatch.xlsx",archive({"xl/worksheets/sheet1.xml":"<worksheet></wrong>"},true));
  write("links.pptx",archive({"_rels/.rels":"<Relationships>","ppt/slides/slide1.xml":slide("Data")},false));
  const invalid = scan(1);
  assert.deepEqual(rules(invalid),["corrupt-container","ooxml-xml-parse","corrupt-container"]);
  assert.equal(invalid.files_checked,1);
  for(const [ext,rule] of [["xlsx","xlsx-empty"],["pptx","pptx-no-slides"],["docx","docx-missing-body"]]) {
    write("empty."+ext,archive({"[Content_Types].xml":"<Types/>"},true));
    assert.deepEqual(rules(scan(1,"empty."+ext)),[rule]);
  }
});

compare("warnings change strict exit status",({write,run,scan})=>{
  write("empty.docx",archive({"word/document.xml":document("  ")},false));
  const result = scan(0);
  assert.deepEqual(rules(result),["docx-empty-text"]);
  assert.deepEqual(scan(1,"--strict"),{...result,ok:false});
  assert.match(run(1,"--strict"),/\[WARNING\] empty.docx \(docx-empty-text\)/);
});

compare("archive limits include unused members",({write,scan})=>{
  const body = {"word/document.xml":document("Published")};
  write("boundary.docx",archive({...body,"unused.txt":" ".repeat(1024*1024)},true));
  assert.equal(scan(0,"boundary.docx").files_checked,1);
  write("large.docx",archive({...body,"unused.txt":" ".repeat(1024*1024+1)},true));
  const large = scan(1,"large.docx");
  assert.deepEqual(rules(large),["corrupt-container"]);
  assert.match(large.findings[0].message,/unused.txt.*compression ratio/);
  const extras = Object.fromEntries(Array.from({length:2000},(_,i)=>["notes/"+i,""]));
  write("many.docx",archive({...body,...extras},false));
  assert.match(scan(1,"many.docx").findings[0].message,/max entries/);
});
