(() => {
  const presets=[
    ["fyia","Fyia","Godot editor",["godot.inspect","godot.scene"]],
    ["misa","Misa","Character creation",["character.create"]],
    ["caro","Caro","Manual prop handoff",["prop.create"]],
    ["sadi","Sadi","Cutscene creation",["cinematic.create"]],
    ["reviewer","QA reviewer","Independent evidence review",["qa.review"]],
    ["my-module","My module","Custom worker",["example.task"]]
  ];
  const spec=n=>{
    const [id,name,role,offers]=presets[n];
    return JSON.stringify({schema:1,id,name,role,offers},null,2);
  };
  Object.assign(acts,{
    async workshop() {
      const registry=await send("registry",undefined,"GET");
      const rows=S.modules.filter(m=>registry[m.id]?.offers?.length).map(m=>{
        const v=registry[m.id];
        return `<section class="sheet pad"><b>${esc(m.name)}</b> · ${esc(m.id)}<p>${esc(v.offers.join(", "))}</p>
          <p>${m.has_key?"Key issued":"Key required"} · ${m.link?.state==="connected"?"Connected":"No confirmed connection"} · ${v.from?.length||0} approved senders</p>
          ${btn("registry","Permissions",m.id)} ${btn("moduleSetup","Open module",m.id)}</section>`;
      }).join("");
      panel("Module Workshop",`<p>Register a capability, export a starter kit, then issue a dedicated key in the module tab. Registration does not install a program or start a worker.</p>
        <select id="preset" aria-label="Module template">${presets.map((x,n)=>`<option value="${n}">${esc(x[1])}</option>`).join("")}</select>
        <textarea id="manifest" aria-label="Manifest JSON" style="min-height:230px">${esc(spec(0))}</textarea>
        <div class="acts">${btn("workEvent","Validate","validate")}${btn("workEvent","Register","register","go")}${btn("workEvent","Export worker kit","export")}</div>
        <pre id="workNote"></pre><h3>Registered capabilities</h3>${rows||"<p>No registered capabilities.</p>"}`);
      $("preset").onchange=e=>{$("manifest").value=spec(Number(e.target.value));$("workNote").textContent="";};
    },
    moduleSetup(id){$("workspace").close();go(id);},
    async workEvent(action) {
      let b;
      try { b=JSON.parse($("manifest").value); } catch {throw Error("Enter valid manifest JSON.");}
      const v=await send("workshop/validate",b);
      if(action==="validate"){$("workNote").textContent="Valid manifest for "+v.id+". This checks structure only.";return;}
      if(action==="register"&&!confirm("Register "+v.id+" with "+v.offers.join(", ")+"? Existing launch settings stay unchanged."))return;
      const result=await send("workshop/"+action,v);
      if(action==="export"){$("workNote").textContent="Kit saved in "+result.folder;return;}
      S=await send("state",undefined,"GET");drawSide();await acts.workshop();
      $("manifest").value=JSON.stringify(v,null,2);
      $("preset").value=String(presets.findIndex(p=>p[0]===v.id));
      $("workNote").textContent="Registered "+v.id+". Open the module below to create its key.";
    }
  });
})();
