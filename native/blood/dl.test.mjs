// node native/blood/dl.test.mjs .scratch/dmb-blood.exe path/to/reference/dmb.exe
// node native/blood/dl.test.mjs --reference-only path/to/reference/dmb.exe
import assert from "node:assert/strict";
import {spawnSync} from "node:child_process";
import {mkdirSync,readFileSync,writeFileSync} from "node:fs";
import {dirname,join} from "node:path";
import test from "node:test";
import {blood,referenceOnly,rust,workspace} from "./live.test.mjs";

function compare(label,exercise) {
  test("dl "+label,()=>{
    function scenario(binary) {
      const {repo,env}=workspace("dl-"+label+(binary===rust?"-rust":"-blood"));
      const records=[];
      function write(file,data) {
        const path=join(repo,file);
        mkdirSync(dirname(path),{recursive:true});
        writeFileSync(path,Buffer.isBuffer(data)||typeof data==="string"?data:JSON.stringify(data));
      }
      function run(args,status=0,executable=binary) {
        const proc=spawnSync(executable,["dl",...args],{cwd:repo,env,input:"",encoding:"utf8",timeout:15000,windowsHide:true});
        if (proc.error) throw proc.error;
        const {stdout,stderr}=proc;
        assert.equal(proc.status,status,[executable,...args,stdout,stderr].join(" "));
        const output=stdout.trimStart().startsWith("{")?JSON.parse(stdout):stdout;
        records.push({args,status,output,stderr});
        return output;
      }
      function budget() {
        const state=JSON.parse(readFileSync(join(repo,"trial","budget.json"),"utf8"));
        for (const row of state.log) {
          if ("k" in row) {
            assert.ok(Number.isFinite(Date.parse(row.t)));
            delete row.t;
          }
        }
        records.push({state});
        return state;
      }
      exercise({run,write,budget});
      return records;
    }
    const expected=scenario(rust);
    if (referenceOnly) return;
    const actual=scenario(blood);
    // Allow last-bit differences from floating point library functions only.
    for (const [i,{output}] of expected.entries()) {
      if (!output||typeof output!=="object") continue;
      for (const [j,row] of (output.tensors??[output]).entries()) {
        const got=actual[i].output.tensors?.[j]??actual[i].output;
        for (const key of ["eff_rank","std","mcnemar_p","se","z"]) {
          if (typeof row[key]==="number"&&typeof got[key]==="number"&&
            Math.abs(row[key]-got[key])<=1e-12*Math.max(1,Math.abs(row[key]))) got[key]=row[key];
        }
      }
    }
    assert.deepEqual(actual,expected);
  });
}

function checkpoint(header,data=Buffer.alloc(0)) {
  const json=Buffer.from(JSON.stringify(header));
  const prefix=Buffer.alloc(8);
  prefix.writeBigUInt64LE(BigInt(json.length));
  return Buffer.concat([prefix,json,data]);
}

function weights() {
  const header={__metadata__:{format:"test"}};
  const parts=[];
  let offset=0;
  for (const dtype of ["F16","BF16","F32","F64","I32","I64"]) {
    const width=Number(dtype.slice(-2))/8;
    const bytes=Buffer.alloc(4*width);
    for (const [i,value] of [1,-2,0,3].entries()) {
      const at=i*width;
      switch (dtype) {
        case "F16": bytes.writeUInt16LE([0x3c00,0xc000,0,0x4200][i],at); break;
        case "BF16": bytes.writeUInt16LE([0x3f80,0xc000,0,0x4040][i],at); break;
        case "F32": bytes.writeFloatLE(value,at); break;
        case "F64": bytes.writeDoubleLE(value,at); break;
        case "I32": bytes.writeInt32LE(value,at); break;
        case "I64": bytes.writeBigInt64LE(BigInt(value),at); break;
      }
    }
    header[dtype]={dtype,shape:[2,2],data_offsets:[offset,offset+bytes.length]};
    offset+=bytes.length;
    parts.push(bytes);
  }
  return checkpoint(header,Buffer.concat(parts));
}

compare("inspect",({run,write})=>{
  const inspect=["wsp","inspect"];
  write("model/a.json",{matrix:[[1,-2],[0,3]],bias:[0.1,0.2,-0.5],scalar:2,empty:[],
    projection:[[1,0,0],[0,1,0]],cube:[[[1,2]]],["layer.".repeat(10)]:[0]});
  write("model/config.json",{ignored:[1]});
  write("model/tokenizer.json",{invalid:"ignored"});
  write("model/b.safetensors",weights());
  const {tensors}=run([...inspect,"model/a.json","--json"]);
  assert.equal(tensors.find(t=>t.name==="projection").eff_rank,2);
  const matrix=tensors.find(t=>t.name==="matrix");
  const shard=run([...inspect,"model/b.safetensors","--json"]);
  assert.equal(shard.tensors.length,6);
  for (const tensor of shard.tensors) assert.deepEqual(tensor,{...matrix,name:tensor.name});
  const merged=run([...inspect,"--no-ranks","model","--json"]);
  assert.equal(merged.tensors.length,tensors.length+6);
  assert.ok(merged.tensors.every(t=>t.eff_rank===null));
  run([...inspect,"model"]);
  run([...inspect,"model/a.json","--no-ranks"]);
});

compare("errors",({run,write})=>{
  for (const args of [[],["--help"],["wsp"],["wsp","unknown"]]) run(args);
  for (const args of [["unknown"],["wsp","budget"],["wsp","inspect","--json"],["hf-passes"]]) run(args,2);
  const inspect=file=>run(["wsp","inspect",file,"--json"],1);
  for (const json of [[1],{w:[1,"wrong"]},{w:[[1,2],[3]]}]) {
    write("bad.json",json);
    inspect("bad.json");
  }
  write("empty/config.json",{});
  inspect("empty");
  inspect("weights.pt");
  for (const data of [Buffer.alloc(5),weights().subarray(0,12),checkpoint([]),
    checkpoint({x:{dtype:"U8",shape:[1],data_offsets:[0,1]}}),
    checkpoint({x:{dtype:"F32",shape:[1],data_offsets:[0,0]}}),weights().subarray(0,-1)]) {
    write("bad.safetensors",data);
    inspect("bad.safetensors");
  }
});

compare("stats",({run})=>{
  const stats=(a,b,status=0)=>run(["wsp","stats","--orig",a,"--edited",b,"--json"],status);
  const result=stats("0,0,0,0,0,1","1,1,1,1,1,0");
  assert.equal(result.rescues,5);
  assert.equal(result.losses,1);
  assert.equal(stats("1","1").z,null);
  stats(" 0.49,,0.5,-1,1e-2 ","0.5, 0.3, 0, 1");
  stats("","",1);
  stats("1,0","0",1);
  stats("invalid","1",2);
  stats("1","NaN",2);
});

compare("budget",({run,budget})=>{
  const args=["wsp","budget","trial"];
  run([...args,"init","--total","2"]);
  run([...args,"refund"],1);
  run([...args,"spend","--kind","score","--note","first pass"]);
  run([...args,"init","--total","9"]);
  run([...args,"spend"]);
  run([...args,"spend"],1);
  assert.equal(budget().log.length,2);
  assert.equal(run([...args,"status"],0,rust).remaining,0);
  run([...args,"refund","--note","rerun"],0,rust);
  assert.equal(run(args).remaining,1);
  run([...args,"spend"]);
  run([...args,"refund","--note","discard"]);
  assert.equal(budget().used,1);
  run(["wsp","budget","default","init","--total","invalid"]);
});

compare("hf-passes",({run,write})=>{
  const cmd=["hf-passes","model"];
  const report=()=>run([...cmd,"--json"]);
  run(cmd,1);
  write("model/config.json",{});
  assert.equal(report().warnings.length,2);
  run(cmd);
  write("model/README.md","# Demo\n");
  write("model/tokenizer_config.json",{chat_template:null});
  write("model/config.json",{model_type:"gpt2",num_attention_heads:8});
  assert.equal(report().block_path,"transformer.h");
  write("model/README.md","---\r\nlicense: 'apache-2.0'\r\n---\r\n# Demo\r\n");
  write("model/tokenizer_config.json",{chat_template:"{{ messages }}"});
  write("model/one.safetensors",weights());
  write("model/two.safetensors",weights());
  for (const model_type of ["gpt_neox","llava","llama"]) {
    write("model/config.json",{model_type,hidden_size:256,num_hidden_layers:3,num_attention_heads:8,
      num_key_value_heads:2,torch_dtype:"float16",vocab_size:2048});
    const result=report();
    assert.equal(result.card_license,"apache-2.0");
    assert.equal(result.safetensors_shards,2);
    assert.equal(result.gqa_ratio,4);
    assert.ok(result.ok&&result.has_chat_template);
    run(cmd);
  }
});
