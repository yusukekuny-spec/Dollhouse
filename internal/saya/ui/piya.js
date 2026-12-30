const Piya = (() => {
  const bank = `Vision|What should the player feel in the first minute?|Describe the game in one sentence.|What makes this worth playing twice?|Which references matter and why?|What would make it feel like the wrong game?
Players|Who is the primary player?|How long is a typical session?|What experience should beginners bring?|Which habits should experts master?|Who might have trouble getting started?
Core loop|What does the player do most often?|What changes after one successful loop?|What does failure cost?|What decisions should feel difficult?|When should the player take a break?
World|Where does the story begin?|How does the player travel?|Which rules define this world?|What landmarks guide exploration?|How do places change over time?
Story|What is the immediate objective?|What is the central conflict?|How much agency changes the ending?|How do players recover the plot after a break?|Which topics or tones should writers avoid?
Characters|Who can the player control?|What choices shape identity?|How do companions influence play?|What makes dialogue distinctive?|How should characters develop?
Combat|What is the combat rhythm?|How does the player defend?|What signals danger?|What distinguishes bosses?|How are encounters balanced?
Progression|What does the player unlock first?|Which upgrades change play style?|How can builds be reset?|What rewards exploration?|How is grinding limited?
Economy|Which resources are scarce?|How are prices determined?|What stops runaway accumulation?|Can players trade or craft?|What happens to unused items?
Levels|Describe the tutorial space.|What makes an area navigable?|What shortcuts reward mastery?|How should optional objectives work?|How does difficulty rise?
Art|What visual style fits the game?|What should silhouettes communicate?|Which colors indicate danger?|How realistic are materials and lighting?|What is the visual quality target?
Animation|How snappy is movement?|Which actions can be interrupted?|How do characters show weight?|What animation transitions matter most?|What does an idle character do?
Sound|Which events need audible cues?|How should ambience change by area?|When should music fall silent?|What voices and languages are needed?|What audio controls are essential?
Controls|Which input device comes first?|How is the camera controlled?|How should targeting work?|Which inputs need remapping?|What actions must be possible one-handed?
Interface|What must always be visible?|Where does the player find objectives?|How should inventory be organized?|How do menus behave during play?|What information should stay hidden?
Accessibility|Which barriers must be removed?|How are subtitles presented?|What alternatives exist for color cues?|Which motion effects can be disabled?|Which difficulty assists are appropriate?
Multiplayer|How many players join?|Who owns the world state?|How are rewards shared?|What happens after a disconnect?|What prevents griefing?
Technology|Which platforms and engine are required?|What hardware is the minimum?|What frame rate and resolution matter?|How should saves and migration work?|What must run offline?
Production|What is the smallest playable slice?|What resources and time are available?|Which assets already exist?|What can be cut first?|Which tools or licenses are prohibited?
Acceptance|What proves the prototype is enjoyable?|Which failures block a release?|What should playtesters demonstrate?|Which performance numbers must be recorded?|Who signs off on the build?`.split("\n").map(line=>line.split("|"));
  const levels = {Quick:1,Standard:3,Detailed:5,Exhaustive:5};
  const follow = ["Give a concrete example.","What edge case should we handle?","How could a playtester verify this?"];
  function questions(i) {
    const rows=[];
    bank.forEach(([group,...list],g)=>{
      if (i.skip?.includes(group)) return;
      list.slice(0,levels[i.depth]||1).forEach((q,n)=>{
        const id=g+"."+n;
        rows.push({id,group,q});
        if(i.depth==="Exhaustive" && i.answers[id]?.trim() && !["You decide","Ask later","Skip"].includes(i.answers[id])) {
          follow.forEach((t,k)=>rows.push({id:id+"."+k,group,q:q+" — "+t,parent:id}));
        }
      });
    });
    return rows;
  }
  function prompt(i) {
    const lines=questions({...i,depth:"Exhaustive"}).filter(x=>i.answers[x.id] && i.answers[x.id]!=="Skip").map(x=>"["+x.group+"] "+x.q+"\n"+i.answers[x.id]);
    return lines.length ? "## Piya interview\n"+lines.join("\n\n") : "";
  }
  function mount(i,changed) {
    const host=$("piya");
    function paint(target) {
      const qs=questions(i);
      const pos=Math.max(0,qs.findIndex(x=>x.id===target)), x=qs[pos];
      i.cursor=x?.id||"";
      const a=i.answers;
      host.innerHTML=`<h3>Piya · Game design interview</h3>
        <div class="acts"><select id="depth" aria-label="Interview depth">${Object.keys(levels).map(k=>`<option ${k===i.depth?"selected":""}>${k}</option>`).join("")}</select>
        <select id="topic" aria-label="Topic">${bank.map(([g])=>i.skip.includes(g)?"":`<option ${g===x?.group?"selected":""}>${g}</option>`).join("")}</select></div>
        <details><summary>Choose topics · up to 400 questions</summary>${bank.map(([g])=>`<p><label><input type="checkbox" data-topic="${g}" ${i.skip.includes(g)?"":"checked"}> ${g}</label></p>`).join("")}</details>
        ${x?`<p>${pos+1} of ${qs.length} · ${qs.filter(y=>a[y.id] && a[y.id]!=="Ask later").length} answered or skipped</p>
        <label for="answer"><b>${esc(x.q)}</b></label>${x.parent?`<p>${esc(a[x.parent])}</p>`:""}
        <textarea id="answer" maxlength="500" placeholder="Your answer or reference link">${esc(a[x.id])}</textarea>
        <div class="acts">${["Back","Ask later","You decide","Skip","Next","Next unanswered"].map(t=>`<button type="button" class="b ${t==="Next"?"go":""}" data-nav="${t}">${t}</button>`).join("")}</div>`:"<p>Select a topic to begin.</p>"}
        <p>Save the project to resume here. Excluded topics stay saved and are left out of the developer prompt.</p>
        <div class="acts">${btn("saveProject","Save project")}${btn("copyPrompt","Copy developer prompt")}</div>`;
      if(x) $("answer").oninput=e=>{a[x.id]=e.target.value; changed();};
      $("depth").onchange=e=>{i.depth=e.target.value;changed();paint(x?.id);};
      $("topic").onchange=e=>{changed();paint(qs.find(y=>y.group===e.target.value)?.id);};
      host.querySelectorAll("[data-topic]").forEach(el=>el.onchange=()=>{
        i.skip=[...host.querySelectorAll("[data-topic]:not(:checked)")].map(t=>t.dataset.topic);
        changed();paint(x?.id);host.querySelector("details").open=true;
      });
      host.onclick=e=>{
        const nav=e.target.dataset.nav;
        if(!nav || !x) return;
        if(["Ask later","You decide","Skip"].includes(nav)) {
          if(a[x.id]?.trim() && a[x.id]!==nav && !confirm("Replace the current answer with "+nav+"?"))return;
          a[x.id]=nav;
        }
        const rows=questions(i), j=rows.findIndex(y=>y.id===x.id);
        const remaining=[...rows.slice(j+1),...rows.slice(0,j+1)];
        const dest=nav==="Next unanswered" ? remaining.find(y=>!a[y.id] || a[y.id]==="Ask later") : rows[j+(nav==="Back"?-1:1)];
        changed();paint(dest?.id||x.id);
        if(!dest && nav!=="Back") host.insertAdjacentHTML("beforeend","<p>End of this interview. Save the project to keep your answers.</p>");
      };
    }
    paint(i.cursor);
  }
  return {mount,prompt,questions};
})();
