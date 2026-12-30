import test from "node:test";
import assert from "node:assert/strict";
import vm from "node:vm";
import fs from "node:fs";
const root="internal/saya/ui/";
const read=n=>fs.readFileSync(root+n,"utf8");
const piya=vm.runInNewContext(read("piya.js")+";Piya");
test("interview depth, exclusions and recovery",()=>{
 const i={depth:"Quick",answers:{},skip:[]};
 assert.equal(piya.questions(i).length,20);
 i.depth="Detailed";
 for(const q of piya.questions(i))i.answers[q.id]="confirmed";
 i.depth="Exhaustive";
 assert.equal(piya.questions(i).length,400);
 i.skip=["Multiplayer"];
 assert.equal(piya.questions(i).length,380);
 assert.ok(!piya.prompt(i).includes("[Multiplayer]"));
 i.answers["0.0"]="Skip";
 assert.equal(piya.questions(i).length,377);
});
test("workspace scripts load in a single classic script environment",()=>{
 const context=vm.createContext({document:{addEventListener(){},getElementById(){return null}},EventSource:class{},location:{hash:"",search:""},sessionStorage:{getItem(){}},addEventListener(){},URLSearchParams, setInterval(){},setTimeout(){},matchMedia(){return {matches:false}}});
 for(const [,file] of read("index.html").matchAll(/<script src="([^"]+)"/g))vm.runInContext(read(file),context,{filename:file});
 for(const action of ["projects","developer","workshop","report","taskAction","reviewProject","copyPrompt"])assert.equal(vm.runInContext("typeof acts."+action,context),"function");
});

test("planning accepts only declared targets and data fields",()=>{
 const parse=vm.runInNewContext(read("developer.js").replace("return async(p,show,brief)=>","return parsePlan; return async(p,show,brief)=>")+";Developer",{acts:{}});
 const choices=[["misa","character.create"]];
 const x={task:"hero",criteria:"rigged",module:"misa",capability:"character.create"};
 assert.equal(parse(JSON.stringify([x]),choices).length,1);
 for(const wrong of [{module:"fyia"},{command:"run"},{criteria:""}])assert.throws(()=>parse(JSON.stringify([{...x,...wrong}]),choices));
});
