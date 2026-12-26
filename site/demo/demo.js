"use strict";
const main = document.querySelector("#demo");
function openDemo(data) {
  const content = node("div",{});
  const fault = select("lost_response",[["control","No fault"],...Object.entries(faults).map(([k,[v]])=>[k,v])],draw);
  const policy = select("left",[["left","Non-idempotent"],["right","Idempotent"]],draw);
  const reset = button("Reset",()=>{fault.value="lost_response";policy.value="left";draw();fault.focus();});
  const bar = node("div",{class:"demo-bar"},node("label",{},"Fault experiment",fault),
    node("label",{},"Stock policy",policy),reset);
  main.replaceChildren(heading("Reservation retry","Recorded demo · Explore replay-verified native executions. Changing a setting selects a recording."),bar,content);
  function stock(r){return r.receipts.filter(rc=>rc.target==="available");}
  function draw(){
    const pair = data[fault.value];
    const r = pair[policy.value];
    const d = pair.difference;
    const step = r.scenario.steps[0];
    const verdict = record => record.findings.some(f=>f.status==="violated")?"violated":
      record.findings.every(f=>f.status==="passed")?"passed":"inconclusive";
    const row = record => tableRow(...[policyNames[record.scenario.steps[0].policy],outcomes[record.outcome.status],
      verdicts[verdict(record)],stock(record).length,stock(record).at(-1)?.result.value??0,
      record.events.filter(e=>e.kind==="attempt_started" && e.step===step.id).length].map(v=>tableCell(v)));
    const compare = node("section",{id:"comparison",tabindex:"-1",class:"stack"},
      node("h2",{},"Compare stock policies"),
      table(["Policy","Workflow","Business","Stock commits","Counter","Stock attempts"],node("tbody",{},row(pair.left),row(pair.right)),"","Policy comparison"),
      node("h3",{},"First evidence divergence"),
      d ? stack(code(d.path),node("div",{class:"form-grid"},[d.left,d.right].map((v,i)=>
        stack(node("strong",{},(i?"Idempotent":"Non-idempotent")+" · "+(eventNames[v?.kind]??(v?.action?"Receipt committed":"No entry"))),prettyBlock(v)))))
        : muted("The policies produced the same sequence of events and effects."),
      node("a",{href:"#demo"},"Back to experiment"));
    const obs=verdict(r);
    const summary=node("div",{class:"status"},
      text("Workflow "+outcomes[r.outcome.status]),badge(obs,"Business "+verdicts[obs]),
      node("strong",{},stock(r).length+" stock commit"+(stock(r).length===1?"":"s")+" · counter "+(stock(r).at(-1)?.result.value??0)),
      code(timeMS(r.outcome.timeMs)+" virtual"),node("a",{href:"#comparison"},"Compare policies"));
    const retry=r.events.find(e=>e.kind==="attempt_started" && e.step===step.id && e.attempt===2);
    const first=stock(r).find(rc=>rc.attempt===1);
    const lost=r.events.find(e=>["response_lost","worker_crash"].includes(e.kind));
    const guide=first && retry && lost ? muted("R"+first.seq+" committed at "+timeMS(first.timeMs)+". No acknowledgment followed for attempt 1. The retry began at "+timeMS(retry.timeMs)+".") : null;
    replace(content,summary,guide,node("details",{class:"steps"},node("summary",{},"Workflow and input · "+step.retryLimit+" retry · "+timeMS(step.timeoutMs)+" timeout · "+timeMS(step.backoffMs)+" backoff"),prettyBlock(r.scenario)),
      investigation(r,{policyVersion:r.scenario.assertions.version,verdict:obs,findings:r.findings}),compare);
    announce(fault.selectedOptions[0].text+". "+policy.selectedOptions[0].text+". Business "+obs+".");
  }
  draw();
}
fetch("recordings.json").then(response=>{
  if(!response.ok) throw new Error();
  return response.json();
}).then(openDemo).catch(()=>main.replaceChildren(issue("Could not load recordings. Refresh to retry.")));
