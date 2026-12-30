const {webkit}=require('playwright'),fs=require('fs'),assert=require("node:assert");
(async()=>{
 const browser=await webkit.launch({headless:true});
 try{
 const page=await browser.newPage({viewport:{width:1150,height:760}});
 const errors=[];page.on('pageerror',e=>{errors.push(e.message);console.log(e.stack.slice(0,330))});page.setDefaultTimeout(8000);
 const S={ready:true,beginning:false,models:[],jobs:[],modules:[],catalog:[],unfit:[],settings:{folders:[],goal:"balanced",no_images:[]},computer:{cards:[],memory:32000,available:24000},builds:[],events:[],leases:[],warnings:[],energy:{}};
 let p=null,jobs=[];
 await page.route('**/*',async route=>{
 let r=route.request(),f=new URL(r.url()).pathname.slice(1)||'index.html';
 if(f.startsWith('api/')){
   let json={},data=r.postDataJSON()||{};
   if(f==='api/projects'&&r.method()==='GET')json={items:p?[p]:[],skipped:0};
   else if(f==='api/projects')json=p={...data,id:'abc',revision:1,updated:new Date().toISOString()};
   else if(f==='api/projects/abc')json=p;
   else if(f==='api/tasks'){if(data.action==='plan')jobs.push(...data.items.map(x=>({...x,id:'test',state:'draft',revision:1})));json={items:jobs}}
   else if(f==='api/workshop/validate')json=data;
   return route.fulfill({json});
 }
 if(!['index.html','saya.js','manager.js','developer.js','piya.js','workshop.js','saya.css'].includes(f))return route.abort();
 return route.fulfill({path:__dirname+'/../internal/saya/ui/'+f});
 });
 await page.addInitScript(()=>{window.EventSource=class{constructor(){window.stream=this}}});
 await page.goto('http://127.0.0.1:8411/');
 await page.evaluate(S=>window.stream.onmessage({data:JSON.stringify(S)}),S);
 const click=async act=>page.locator('[data-act="'+act+'"]').first().click();
 await click('projects');await click('newGame');await page.fill('#projectTitle','Demo');await page.selectOption('#depth','Exhaustive');
 await page.fill('#answer','first');await page.click('[data-nav="Next"]');await page.fill('#answer','followup');await click('saveProject');
 await page.waitForSelector('[data-act="developer"]');
 assert.equal(p.interview.answers["0.0.0"],'followup');assert.equal(await page.inputValue('#answer'),'followup');
 await click('developer');await page.fill('#taskBody','create');await click('draftTask');await page.waitForSelector('summary:has-text("draft")');
 await click('dismissPanel');await click('workshop');await click('workEvent');await page.waitForSelector('#workNote:has-text("Valid")');
 assert.deepEqual(errors,[]);console.log('PASS Manager/Piya save, restored follow-up, task draft, Workshop validation UI (fixture)');
 }finally{await browser.close()}
})().catch(e=>{console.error(e.stack.slice(-1100));process.exitCode=1});