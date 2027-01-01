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

// Developer with a stubbed page and API: board is what the server holds.
function developer(board, routes={demo:{offers:["sample.check"]}}) {
 const posts=[], asked=[], fields={};
 const field=id=>fields[id]||(fields[id]={value:"",dispatchEvent(){}});
 const ctx={acts:{},S:{models:[],modules:Object.keys(routes).map(id=>({id,has_key:true}))},
  esc:s=>String(s??"").replace(/[&<>"']/g,c=>"&#"+c.charCodeAt(0)+";"),btn:(a,t,id="")=>`<button data-act="${a}" data-id="${id}">${t}</button>`,
  module:id=>ctx.S.modules.find(m=>m.id===id),confirm:()=>true,Event:class{},document:{querySelectorAll:()=>[]},$:field,
  sure:async(title,text)=>{asked.push(title+" "+text);return ctx.yes;},yes:true,TextEncoder,
  async send(path,body){
   if(path==="registry")return routes;
   posts.push(body);
   if(body.action==="plan")body.items.forEach(x=>board.push({after:[],...x,id:"t"+board.length,state:"draft",revision:1}));
   return {items:board};
  }};
 vm.createContext(ctx);
 vm.runInContext(read("developer.js")+";globalThis.Developer=Developer",ctx);
 const page={html:""};
 const open=(project={id:"p",revision:1,title:"Corsairs",brief:{scope:"dock"},steps:[]},brief="# brief")=>ctx.Developer(project,(t,h)=>{page.html=h;},brief);
 return {ctx,posts,asked,fields:field,page,open};
}
const task=(id,state,after=[],more={})=>({id,state,after,module:"demo",capability:"sample.check",task:"Task "+id,criteria:"done",revision:1,...more});

test("a cancelled prerequisite is named, and Replace re-links the waiting task",async()=>{
 const d=developer([task("a","cancelled"),task("b","draft",["a"]),task("c","draft")]);
 await d.open();
 assert.match(d.page.html,/A prerequisite was cancelled: Task a\. This task cannot be sent/);
 assert.match(d.page.html,/id="sup-a"/);
 d.fields("sup-a").value="c";
 await d.ctx.acts.taskAction("supersede/a");
 assert.deepEqual(JSON.parse(JSON.stringify(d.posts.at(-2))),{project:"p",revision:1,action:"supersede",id:"a",note:"",replacement:"c"});
 assert.match(d.asked.at(-1),/^Replace this task\? The task that waits for it will wait for “Task c” instead\./);
});

test("Take back asks first and sends nothing on Cancel",async()=>{
 const d=developer([task("a","running",[],{module:"demo"})]);
 await d.open();
 assert.match(d.page.html,/data-act="taskAction" data-id="requeue\/a"/);
 d.ctx.yes=false;
 const before=d.posts.length;
 await d.ctx.acts.taskAction("requeue/a");
 assert.equal(d.posts.length,before);
 assert.match(d.asked.at(-1),/^Take this task back\?/);
 d.ctx.yes=true;
 await d.ctx.acts.taskAction("requeue/a");
 assert.equal(d.posts.at(-2).action,"requeue");
});

test("a review shows the brief, the criteria and the worker's evidence apart",async()=>{
 const d=developer([task("t1","review",[],{evidence:"<b>claim</b>"}),task("r1","draft",[],{module:"reviewer",capability:"qa.review",task:"Saya's fixed text",review_of:"t1",brief:"Build the harbour",worker_evidence:"<b>claim</b>"})],{demo:{offers:["sample.check"]},reviewer:{offers:["qa.review"]}});
 await d.open();
 const review=d.page.html.slice(d.page.html.indexOf("Review: Build the harbour"));
 assert.match(review,/Saya's instruction to the reviewer<\/b><pre>Saya&#39;s fixed text<\/pre>/);
 assert.match(review,/Brief of the reviewed task<\/b>.*<pre>Build the harbour<\/pre>/s);
 assert.match(review,/Written by the worker under review, not by Saya\..*<pre>&#60;b&#62;claim&#60;\/b&#62;<\/pre>/s);
});

test("a task's history is listed with its notes",async()=>{
 const d=developer([task("a","changes",[],{history:[{at:"2026-12-31T10:00:00Z",by:"owner",to:"draft"},{at:"2026-12-31T11:00:00Z",by:"demo",from:"running",to:"review",note:"rig_v1 <glb>"}]})]);
 await d.open();
 assert.match(d.page.html,/History · 2 steps/);
 assert.match(d.page.html,/demo · running → review<pre>rig_v1 &#60;glb&#62;<\/pre>/);
});

test("drafting from milestones twice drafts each milestone once",async()=>{
 const board=[];
 const d=developer(board);
 const project={id:"p",revision:2,title:"Corsairs",brief:{scope:"dock"},steps:[{id:"m1",task:"Dock scene",owner:"demo",done:false},{id:"m2",task:"Boarding",owner:"demo",done:false}]};
 await d.open(project);
 await d.ctx.acts.planSteps();
 await assert.rejects(d.ctx.acts.planSteps(),/Every unfinished milestone has tasks already/);
 project.steps.push({id:"m3",task:"Storm",owner:"demo",done:false});
 await d.ctx.acts.planSteps();
 assert.deepEqual(board.map(x=>x.task+"@"+x.milestone),["Dock scene@m1","Boarding@m2","Storm@m3"]);
 const old=developer([]);
 await old.open({...project,steps:[{task:"Old",owner:"demo",done:false}]});
 await assert.rejects(old.ctx.acts.planSteps(),/Save the project in Manager once/);
});

test("Append project brief stays within the 16 KiB task limit, counted in bytes",async()=>{
 const d=developer([]);
 await d.open(undefined,"é".repeat(12000)); // 24,000 bytes in 12,000 characters
 d.fields("taskBody").value="Build the dock. ";
 d.ctx.acts.insertBrief();
 const size=Buffer.byteLength(d.fields("taskBody").value);
 assert.ok(size<=16384&&size>16000,"task body is "+size+" bytes");
 assert.match(d.fields("taskNote").textContent,/cut to fit the 16 KiB task limit/);
 d.fields("taskBody").value="日本".repeat(3000); // 6,000 characters, 18,000 bytes
 await assert.rejects(d.ctx.acts.draftTask(),/18,000 bytes/);
});

test("milestone owners get a capability their module offers, and accepted tasks raise no revision warning",async()=>{
 const board=[task("old","accepted",[],{revision:1,review:"ok",evidence:"done"})];
 const d=developer(board,{fyia:{offers:["godot.inspect"]}});
 const project={id:"p",revision:2,title:"Corsairs",brief:{scope:"dock"},steps:[{id:"m1",task:"Dock scene",owner:"fyia",done:false}]};
 await d.open(project);
 assert.doesNotMatch(d.page.html,/old references an earlier brief/);
 d.fields("route").value="2"; // a profile of another module is selected
 await d.ctx.acts.planSteps();
 assert.equal(board.at(-1).capability,"godot.inspect");
});

test("an independent review goes to the chosen module that offers qa.review",async()=>{
 const d=developer([task("a","review",[],{module:"fyia",evidence:"dock.tscn"})],{fyia:{offers:["godot.scene"]},"qa-godot":{offers:["qa.review"]},"qa-art":{offers:["qa.review"]}});
 await d.open();
 assert.match(d.page.html,/<select id="qa-by-a" aria-label="Reviewer"><option value="qa-art" >qa-art<\/option><option value="qa-godot" >/);
 d.fields("qa-by-a").value="qa-godot";
 await d.ctx.acts.taskAction("qa/a");
 assert.equal(d.posts.at(-2).reviewer,"qa-godot");
});
