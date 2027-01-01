import test from "node:test";
import assert from "node:assert/strict";
import vm from "node:vm";
import fs from "node:fs";
const root="internal/saya/ui/";
const read=n=>fs.readFileSync(root+n,"utf8");
const piya=vm.runInNewContext(read("piya.js")+";Piya");
const blank=()=>piya.ready({title:"",brief:{}});
test("the essentials are few, and no question is asked twice",()=>{
 const p=blank();
 assert.equal(piya.essentials.length,14);
 assert.equal(piya.remaining(p).length,90);
 const names=piya.groups.flatMap(g=>g[2]);
 assert.deepEqual([...names].sort(),[...piya.topics.map(t=>t.name)].sort());
 for(const t of piya.topics)assert.equal(t.list.length,5,t.name);
 for(const x of piya.essentials)if(x.old)assert.ok(!piya.remaining(p).some(y=>y.key===x.old));
 // The numbers of the questions are what saved answers go by.
 assert.equal(piya.topics[3].list[0].q,"Where does the story begin?");
 assert.equal(piya.topics[19].list[4].q,"Who signs off on the build?");
});
test("every answer is explained, and every text and drawing belongs to an answer",()=>{
 const answers=vm.runInNewContext(read("answers.js")+";Answers"), art=vm.runInNewContext(read("sketches.js")+";Sketches");
 const all=[...piya.essentials,...piya.topics.flatMap(t=>t.list)].filter(x=>x.opts.length);
 for(const x of all)assert.deepEqual(Object.keys(answers.all[x.key]||{}),[...x.opts],x.key);
 assert.equal(Object.keys(answers.all).length,all.length);
 for(const x of all)for(const o of x.opts)assert.ok(answers.about(x.key,o).length>8,x.key+": "+o);
 for(const o of [piya.decide,piya.skip])assert.ok(answers.about("3.1",o));
 const drawn=all.flatMap(x=>x.opts.map(o=>[x.key,o,art.svg(x.key,o)])).filter(x=>x[2]);
 assert.equal(drawn.length,art.names.length);
 for(const [k,o,svg] of drawn)assert.doesNotMatch(svg,/undefined|NaN/,k+o);
 for(const k of ["genre","view","style"])for(const o of piya.essentials.find(x=>x.key===k).opts)assert.ok(art.svg(k,o),o);
 // Names are what saved games hold.
 assert.equal(piya.essentials.find(x=>x.key==="genre").opts.length,14);
});
test("options, own words and You decide",()=>{
 const p=blank(), feel=piya.essentials.find(x=>x.key==="feel"), view=piya.essentials.find(x=>x.key==="view");
 for(const o of ["Tense","Scared","Curious"])assert.ok(piya.pick(p,feel,o));
 assert.equal(piya.pick(p,feel,"Clever"),false);
 piya.pick(p,view,view.opts[0]);piya.pick(p,view,view.opts[1]);
 assert.deepEqual([...piya.picks(p,"view")],[view.opts[1]]);
 piya.write(p,"view","from very high up");
 assert.equal(piya.spoken(p,"view"),view.opts[1]+"\nfrom very high up");
 piya.setMark(p,"genre","You decide");
 assert.ok(piya.answered(p,"genre"));
 piya.write(p,"genre","a ferry game");
 assert.equal(piya.spoken(p,"genre"),"a ferry game");
 const travel=piya.topics[3].list[1];
 piya.setMark(p,travel.key,"Skip");
 assert.ok(!piya.prompt(p).includes(travel.q));
 piya.pick(p,travel,"On foot");
 assert.equal(piya.mark(p,travel.key),"");
 assert.match(piya.prompt(p),/\[World\] How does the player travel\?\nOn foot/);
 p.interview.skip=["World"];
 assert.ok(!piya.prompt(p).includes("[World]"));
 assert.match(piya.essentialsText(p),/## Feeling\nTense, Scared, Curious/);
 assert.match(piya.essentialsText(p),/## Goal, winning and losing\nUndecided/);
});
test("a project of an earlier Saya keeps every answer",()=>{
 const p=piya.ready({title:"Old",brief:{vision:"Pirates",loop:"",notes:"n"},interview:{depth:"Exhaustive",cursor:"3.0",skip:["Combat"],
  answers:{"0.1":"A pirate game","2.0":"Sail and trade","10.0":"You decide","13.0":"Gamepad","13.0.1":"Two pads","3.0":"On a ship","3.0.0":"The dock","4.0":"Ask later","6.0":"Fast"}}});
 assert.equal(p.brief.vision,"Pirates");               // not overwritten
 assert.equal(p.interview.answers["0.1"],"A pirate game"); // and the other answer stays
 assert.equal(p.brief.loop,"Sail and trade");
 assert.equal(piya.spoken(p,"style"),"You decide");
 assert.equal(p.interview.answers["13.0"],"Gamepad");   // has a follow-up, so both stay together
 assert.equal(piya.answered(p,"4.0"),false);
 assert.equal(p.interview.answers["6.0"],"Fast");
 const all=piya.essentialsText(p)+piya.prompt(p);
 for(const t of ["Pirates","A pirate game","Sail and trade","Gamepad","Two pads","On a ship","The dock"])assert.equal(all.split(t).length,2,t);
 assert.ok(!all.includes("Fast"));
});
test("pictures and sources are named in the brief",()=>{
 const p=blank();
 assert.equal(piya.sourcesText(p),"");
 p.sources=[{id:"a",kind:"image",name:"harbour.png",file:"0123456789ab.png",use:"Place",note:"the fog\nand lights"},{id:"b",kind:"link",name:"x",url:"https://example.com/a"}];
 assert.equal(piya.sourcesText(p),"## Pictures and sources\n- harbour.png (0123456789ab.png) · Place: the fog and lights\n- https://example.com/a");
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
