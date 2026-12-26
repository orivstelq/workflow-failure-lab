"use strict";
function paint(...children) { replace(root, ...children); }
function focusHeading() { root.querySelector("h1")?.focus({ preventScroll: true }); }


const root = document.querySelector("#workspace");
const stash = document.querySelector("#import-file");
const limits = { scenario: 65536, steps: 24, profiles: 12, faults: 40 };
const state = { token: "", route: "", generation: 0, draft: null, busy: false };
function setNav(section, crumb) {
  document.title = crumb + " · Workflow Failure Lab";
  document.querySelector("#navigation").replaceChildren(
    ...[["scenarios", "Experiments"], ["inspector", "Inspector"], ["compare", "Compare"], ["runs", "Recordings"], ["qualification", "Qualification"]].map(([key, name]) =>
      node("a", {
        class: "nav-link", href: `#${key}`, "aria-current": section === key ? "page" : null,
        onclick: (e) => { e.preventDefault(); go(key); },
      }, name)));
}

async function api(path, data) {
  const options = { cache: "no-store" };
  if (data !== undefined) {
    options.method = "POST";
    options.headers = { "Content-Type": "application/json", "X-WFLab-Token": state.token };
    options.body = typeof data === "string" ? data : JSON.stringify(data);
  }
  const response = await fetch(`/api${path}`, options);
  const raw = await response.text();
  let value;
  try { value = decode(raw); }
  catch { throw new Error(`Workspace request returned HTTP ${response.status}.`); }
  if (!response.ok) {
    const error = new Error(value.error ?? "Workspace request failed.");
    error.fields = value.fields ?? [];
    if (value.replay?.mismatch) error.message += " First difference at " + value.replay.mismatch.path + ".";
    throw error;
  }
  return value;
}

function go(route) {
  if (location.hash === `#${route}`) void render(true);
  else location.hash = route;
}

function download(name, value) {
  const url = URL.createObjectURL(new Blob([JSON.stringify(value)], { type: "application/json" }));
  const anchor = node("a", { href: url, download: name });
  document.body.append(anchor);
  anchor.click();
  anchor.remove();
  setTimeout(() => URL.revokeObjectURL(url), 1000);
}

function scenarioFile(scenario) {
  const slug = scenario.name.toLowerCase().replace(/[^a-z0-9]+/g, "-").replace(/^-|-$/g, "") || "scenario";
  download(`${slug}.json`, scenario);
}

async function render(focus = false) {
  const hash = location.hash.slice(1);
  // In-page skip navigation can focus the workspace without replacing its view.
  if (hash === "workspace") {
    history.replaceState(null, "", state.route ? `#${state.route}` : location.pathname);
    root.focus();
    return;
  }
  const route = hash || "scenarios";
  if (state.dirty && !confirm("Discard unsaved changes?")) {
    history.replaceState(null, "", "#" + state.route);
    return;
  }
  state.dirty = false;
  const generation = ++state.generation;
  state.route = route;
  state.draft = null;
  state.busy = false;
  const [section, id] = route.split("/");
  if (section === "runs" && id || section === "inspector") setNav("inspector", "Inspector");
  else if (section === "runs") setNav("runs", "Recordings");
  else if (section === "qualification") setNav("qualification", "Qualification");
  else if (section === "compare" || section.startsWith("compare?")) setNav("compare", "Compare");
  else setNav("scenarios", "Scenarios");
  root.setAttribute("aria-busy", "true");
  const current = () => generation === state.generation;
  try {
    if (route === "inspector") {
      const runs = await api("/runs");
      if (!current()) return;
      if (runs.length) go("runs/" + (runs.find(r => r.id === state.lastRun) ?? runs[0]).id);
      else paint(heading("Inspector"), empty("No executions yet", "Start with the reservation example or import a recording.", actions(linkButton("Experiments", "#scenarios", "primary"),linkButton("Recordings","#runs"))));
    } else if (route === "qualification") {
      const suite = await api("/suite");
      if (current()) renderQualification(suite);
    } else if (section === "runs" && id) {
      const run = await api(`/runs/${encodeURIComponent(id)}`);
      if (current()) renderRun(run);
    } else if (route === "runs") {
      const runs = await api("/runs");
      if (current()) renderRuns(runs);
    } else if (section === "compare" || section.startsWith("compare?")) {
      const runs = await api("/runs");
      const choices = new URLSearchParams(route.split("?")[1]);
      if (current()) renderCompare(runs, choices.get("left"), choices.get("right"), current);
    } else if (section === "scenarios" && id) {
      const [saved, library] = await Promise.all([api(`/scenarios/${encodeURIComponent(id)}`), api("/scenarios")]);
      if (current()) {state.library = library; edit(saved.scenario, saved);}
    } else {
      const scenarios = await api("/scenarios");
      if (current()) {state.library = scenarios; renderScenarios(scenarios);}
    }
    if (current() && focus) focusHeading();
  } catch (e) {
    if (current()) paint(heading("Workspace unavailable"), issue(e.message), button("Try again", () => render(true)));
  } finally {
    if (current()) root.setAttribute("aria-busy", "false");
  }
}

function renderScenarios(items) {
  const newScenario = () => edit({ version: 1, name: "", workers: 2, input: {}, steps: [], profiles: [], activeProfile: "" });
  const controls = () => actions(button("New scenario", newScenario, "primary", "add"),
    button("Import JSON", () => stash.click(), "", "import"));
  const start = button("Open reservation example", async () => {
    try { edit(await api("/example")); }
    catch (e) { root.prepend(issue(e.message)); }
  }, "quiet");
  const columns = ["Scenario", "Steps", "Updated", "Actions"];
  const rows = items.map((item) => tableRow(
    tableCell(node("a", { href: `#scenarios/${item.id}` }, item.scenario.name), "wrap"),
    tableCell(code(item.scenario.steps.length)),
    tableCell(date(item.updated), "nowrap"),
    tableCell(actions(
      button("Run", () => runSaved(item), "small", "play", { "aria-label": `Run ${item.scenario.name}` }),
      button("Duplicate", () => edit({ ...item.scenario, name: `${item.scenario.name.slice(0, 85)} copy` }), "small",
        "", { "aria-label": `Duplicate ${item.scenario.name}` }),
      button("Export JSON", () => scenarioFile(item.scenario), "small quiet", "", { "aria-label": `Export ${item.scenario.name} JSON` })))));
  paint(
    heading("Experiments", "Configure an ordered workflow, then test a fault profile.", items.length ? controls() : null),
    items.length ? panel("Saved scenarios", table(columns, node("tbody", {}, rows), "", "Saved scenarios"), text(`${items.length} saved`, "muted"))
      : empty("No scenarios yet", "Start with a blank workflow or import a scenario file.", controls()),
    node("div", { class: "example" },
      node("div", {}, node("h3", {}, "Example"), muted("Retry a stock reservation after a worker crash.")), start));
}

stash.addEventListener("change", async () => {
  const file = stash.files?.[0];
  stash.value = "";
  if (!file) return;
  try {
    if (file.size > limits.scenario) throw new Error("Scenario JSON must fit in 64 KiB.");
    const scenario = await api("/validate", await readFileText(file));
    if (!scenario || Array.isArray(scenario) || typeof scenario !== "object") throw new Error("Scenario JSON must be an object.");
    edit(scenario);
  } catch (e) {
    root.prepend(issue(`Could not import JSON. ${e.message}`));
  }
});

function defaultStep(id) {
  return { id, action: "append", target: "", value: {}, operationKey: "", policy: "idempotent",
    durationMs: 25, timeoutMs: 100, retryLimit: 1, backoffMs: 20 };
}

function edit(scenario, saved = null, fromRun = null) {
  setNav("scenarios", fromRun ? "Edit pinned scenario" : saved ? "Edit scenario" : "New scenario");
  const draft = {
    scenario: decode(JSON.stringify(scenario)), saved, fromRun,
    errors: new Map(), alert: "", savedMessage: "",
  };
  const s = draft.scenario;
  if (!Array.isArray(s.steps) || s.steps.some((step) => !step || Array.isArray(step) || typeof step !== "object")) {
    draft.errors.set("steps", "Supply an array of step objects.");
    s.steps = [];
  }
  if (s.profiles == null) s.profiles = [];
  if (!Array.isArray(s.profiles) || s.profiles.some((profile) => !profile || Array.isArray(profile) || typeof profile !== "object")) {
    draft.errors.set("profiles", "Supply an array of fault profile objects.");
    s.profiles = [];
  }
  for (const [i, profile] of s.profiles.entries()) {
    if (!Array.isArray(profile.faults) || profile.faults.some((fault) => !fault || Array.isArray(fault) || typeof fault !== "object")) {
      draft.errors.set(`profiles.${i}.faults`, "Supply an array of fault objects.");
      profile.faults = [];
    }
  }
  draft.assertions = s.assertions ? pretty(s.assertions.properties) : "";
  draft.inputText = pretty(s.input) ?? "";
  draft.values = s.steps.map((step) => pretty(step.value) ?? "");
  state.draft = draft;
  drawEditor(draft);
  focusHeading();
}

function field(draft, path, label, input, hint = "", extra = "") {
  const id = `field-${path.replaceAll(".", "-")}`;
  const error = draft.errors.get(path);
  input.id = id;
  if (hint || error) input.setAttribute("aria-describedby", `${hint ? id+"-hint" : ""} ${error ? id+"-error" : ""}`.trim());
  if (error) input.setAttribute("aria-invalid", "true");
  return node("div", { class: `field ${extra}` },
    node("label", { for: id }, label), input,
    hint && node("p", { class: "hint", id: id+"-hint" }, hint),
    fieldMessage(draft, path, id+"-error"));
}

function fieldMessage(draft, path, id) {
  const value = draft.errors.get(path);
  return value && node("p", { class: "field-error", id }, value);
}

function input(value, update, attrs = {}) {
  return node("input", { type: "text", value: value ?? "", oninput: (e) => update(e.target.value), ...attrs });
}

function numberInput(value, update, min, max) {
  return input(value, (entry) => update(entry === "" ? null : Number(entry)), { type: "number", min, max, step: "1", class: "code" });
}

function textarea(value, update, rows) {
  return node("textarea", { class: "code", spellcheck: "false", rows, oninput: (e) => update(e.target.value) }, value);
}

function editorStatus(draft) {
  return node("div", { id: "editor-status" },
    draft.alert ? issue(draft.alert) : draft.savedMessage ? issue(draft.savedMessage, true) : null,
    fieldMessage(draft, "scenario"), fieldMessage(draft, "version"));
}

function drawEditor(draft) {
  const s = draft.scenario;
  const addStep = () => {
    let n = 1;
    while (s.steps.some(({ id }) => id === `step-${n}`)) n++;
    s.steps.push(defaultStep(`step-${n}`));
    draft.values.push("{}");
    drawEditor(draft);
    document.getElementById(`field-steps-${s.steps.length-1}-id`)?.focus();
  };
  const addProfile = () => {
    let n = 1;
    while (s.profiles.some(({ name }) => name === `Fault profile ${n}`)) n++;
    const name = `Fault profile ${n}`;
    s.profiles.push({ name, faults: [] });
    if (!s.activeProfile) s.activeProfile = name;
    drawEditor(draft);
    document.getElementById(`field-profiles-${s.profiles.length-1}-name`)?.focus();
  };
  const name = field(draft, "name", "Scenario name", input(s.name, (v) => { s.name = v; }, { maxlength: 100, placeholder: "e.g. Inventory adjustment" }));
  const worker = field(draft, "workers", "Worker slots", numberInput(s.workers, (v) => { s.workers = v; }, 1, 8),
    "A late attempt can hold a slot after timeout.");
  const workflow = stack(
    node("section", { class: "panel pad stack" }, node("h2", {}, "Scenario settings"),
      node("div", { class: "form-grid" }, name, worker),
      field(draft, "input", "Input JSON", textarea(draft.inputText, (v) => { draft.inputText = v; }, 4),
        "Use an object. Reference a value with " + '{"$ref":"/input/key"}' + ".")),
    node("div", { class: "editor-section" }, node("h2", {}, "Ordered steps"),
      button("Add step", addStep, "small", "add", { disabled: s.steps.length >= limits.steps })),
    fieldMessage(draft, "steps"),
    s.steps.length ? s.steps.map((step, i) => stepForm(draft, step, i))
      : node("div", { class: "panel pad" }, muted("Add a step to define what the workflow does.")));
  const profiles = s.profiles.map((profile, i) => profileForm(draft, profile, i));
  const controls = () => actions(
    button("Save scenario", () => saveDraft(draft, false), "primary", "", { disabled: state.busy }),
    button(draft.fromRun ? "Save copy & run" : "Save & run", () => saveDraft(draft, true), "", "play", { disabled: state.busy }),
    draft.saved && button("Export saved JSON", () => scenarioFile(draft.saved.scenario), "quiet", "", { disabled: state.busy }));
  const back = draft.fromRun ? `runs/${draft.fromRun.id}` : "scenarios";
  paint(heading(draft.fromRun ? "Edit pinned scenario" : draft.saved ? "Edit scenario" : "New scenario",
    draft.fromRun ? `Based on run ${short(draft.fromRun.id)}. Save a copy to run the revised policy.` : "Set the input, step order, and active fault profile.",
    actions(button(draft.fromRun ? "Back to run" : "All scenarios", () => go(back), "quiet", "back"), controls())),
  editorStatus(draft),
  node("div", {class:"editing"}, scenarioRail(draft), node("div", { class: "editor" }, workflow,
    node("aside", { class: "panel pad stack", "aria-label": "Fault profiles" },
      node("div", { class: "editor-section" }, node("h2", {}, "Fault profiles"),
        button("Add profile", addProfile, "small", "add", { disabled: s.profiles.length >= limits.profiles })),
      field(draft, "activeProfile", "Active profile",
        select(s.activeProfile ?? "", [["", "No faults"], ...s.profiles.map((profile, i) =>
          [profile.name ?? "", profile.name || `Unnamed profile ${i+1}`])],
        (v) => { s.activeProfile = v; })),
      fieldMessage(draft, "profiles"), profiles,
      profiles.length ? null : muted("Add a profile to inject failures on specific attempts."),
      assertionEditor(draft)))),
  node("div", { class: "editor-footer" }, controls()));
}

function numberField(draft, path, label, model, key, min, max) {
  return field(draft, `${path}.${key}`, label, numberInput(model[key], (v) => { model[key] = v; }, min, max));
}

function stepForm(draft, step, i) {
  const s = draft.scenario;
  const p = `steps.${i}`;
  const move = (offset) => {
    const index = i + offset;
    [s.steps[i], s.steps[index]] = [s.steps[index], s.steps[i]];
    [draft.values[i], draft.values[index]] = [draft.values[index], draft.values[i]];
    draft.errors.clear();
    drawEditor(draft);
    const moved = document.querySelector(`[data-reorder="${index}-${offset}"]`);
    (moved?.disabled ? document.getElementById(`field-steps-${index}-id`) : moved)?.focus();
    announce(`Moved ${step.id} to position ${index+1}.`);
  };
  const label = node("h3", {}, text(String(i+1).padStart(2, "0"), "step-no"), text(step.id || "Unnamed step"));
  const erase = () => {
    s.steps.splice(i, 1);
    draft.values.splice(i, 1);
    draft.errors.clear();
    draft.alert = "";
    drawEditor(draft);
    announce(`Removed ${step.id}.`);
  };
  const head = node("div", { class: "panel-title step-head" }, label, actions(
    button("↑", () => move(-1), "small quiet", "", { "aria-label": `Move step ${i+1} up`, "data-reorder": `${i}--1`, disabled: i === 0 }),
    button("↓", () => move(1), "small quiet", "", { "aria-label": `Move step ${i+1} down`, "data-reorder": `${i}-1`, disabled: i === s.steps.length-1 }),
    button("Remove", erase, "small quiet", "", { "aria-label": `Remove step ${i+1}` })));
  return node("section", { class: "panel" }, head, node("div", { class: "step-fields stack" },
    node("div", { class: "form-grid" },
      field(draft, `${p}.id`, "Step ID", input(step.id, (v) => {
        const previous = step.id;
        step.id = v;
        label.lastChild.textContent = v || "Unnamed step";
        root.querySelector('[data-jump="'+i+'"]').textContent=(i+1)+"  "+(v || "Unnamed step");
        for (const profile of s.profiles) {
          for (const fault of profile.faults) {
            if (fault.step === previous) fault.step = v;
          }
        }
        for (const option of root.querySelectorAll("[data-step-index]")) {
          if (Number(option.dataset.stepIndex) === i) {
            option.value = v;
            option.textContent = v || "Unnamed step";
          }
        }
      }, { class: "code", maxlength: 40 })),
      field(draft, `${p}.action`, "Action", select(step.action, pairs(actionNames), (v) => {
        step.action = v;
        drawEditor(draft);
        document.getElementById(`field-steps-${i}-action`)?.focus();
      })),
      field(draft, `${p}.target`, "Target name", input(step.target, (v) => { step.target = v; },
        { class: "code", maxlength: 40, placeholder: "e.g. stock" })),
      field(draft, `${p}.policy`, "Target policy", select(step.policy, pairs(policyNames), (v) => { step.policy = v; }),
        step.action === "assert" ? "Assertions read target state." : ""),
      field(draft, `${p}.operationKey`, "Operation key", input(step.operationKey, (v) => { step.operationKey = v; },
        { class: "code", maxlength: 40, placeholder: "Defaults to step ID" })),
      field(draft, `${p}.value`, "Value JSON", textarea(draft.values[i], (v) => { draft.values[i] = v; }, 2),
        step.action === "increment" ? "Integer delta or reference." : step.action === "assert"
          ? 'Expected counter integer or record count, e.g. {"count":1}.' : "JSON record. References can point to input or an earlier result.", "span-all")),
    node("div", { class: "form-grid four" },
      numberField(draft, p, "Action time (ms)", step, "durationMs", 0, 60000),
      numberField(draft, p, "Timeout (ms)", step, "timeoutMs", 1, 60000),
      numberField(draft, p, "Retry limit", step, "retryLimit", 0, 4),
      numberField(draft, p, "Backoff (ms)", step, "backoffMs", 0, 60000))));
}

function profileForm(draft, profile, i) {
  const s = draft.scenario;
  const p = `profiles.${i}`;
  const add = () => {
    profile.faults.push({ step: s.steps[0]?.id ?? "", attempt: 1, kind: "crash_after_commit", boundary: "after_commit" });
    drawEditor(draft);
    document.getElementById(`field-profiles-${i}-faults-${profile.faults.length-1}-kind`)?.focus();
  };
  return node("section", { class: "profile stack tight" },
    node("div", { class: "editor-section" }, node("h3", {}, `Profile ${i+1}`),
      button("Remove", () => {
        if (s.activeProfile === profile.name) s.activeProfile = "";
        s.profiles.splice(i, 1);
        draft.errors.clear();
        drawEditor(draft);
      }, "small quiet", "", { "aria-label": `Remove profile ${i+1}` })),
    field(draft, `${p}.name`, "Profile name", input(profile.name, (v) => {
      if (s.activeProfile === profile.name) s.activeProfile = v;
      profile.name = v;
      const option = document.getElementById("field-activeProfile").options[i+1];
      option.value = v;
      option.textContent = v || `Unnamed profile ${i+1}`;
    }, { maxlength: 100 })),
    fieldMessage(draft, `${p}.faults`),
    profile.faults.map((fault, j) => faultForm(draft, profile, fault, i, j)),
    actions(button("Add fault", add, "small", "add", { disabled: profile.faults.length >= limits.faults })));
}

function faultForm(draft, profile, fault, i, j) {
  const p = `profiles.${i}.faults.${j}`;
  const step = select(fault.step, [["", "Choose a step"], ...draft.scenario.steps.map(({ id }) => [id, id || "Unnamed step"])],
    (v) => { fault.step = v; });
  [...step.options].slice(1).forEach((option, index) => { option.dataset.stepIndex = index; });
  return node("div", { class: "form-grid rule" },
    field(draft, `${p}.kind`, "Fault type", select(fault.kind, Object.entries(faults).map(([k, [v]]) => [k, v]), (v) => {
      fault.kind = v;
      fault.boundary = faults[v][1];
      if (v === "late_completion") {
        const selected = draft.scenario.steps.find((step) => step.id === fault.step);
        fault.delayMs = (selected?.timeoutMs ?? 100) + (selected?.backoffMs ?? 20) + 50;
      } else delete fault.delayMs;
      drawEditor(draft);
      document.getElementById(`field-${p.replaceAll(".", "-")}-kind`)?.focus();
    }), "", "span-all"),
    field(draft, `${p}.step`, "Fault step", step),
    numberField(draft, p, "Attempt", fault, "attempt", 1, 5),
    field(draft, `${p}.boundary`, "Execution boundary", Object.assign(select(fault.boundary, pairs(boundaries), () => {}), {disabled:true})),
    fault.kind === "late_completion" && numberField(draft, p, "Late delay (ms)", fault, "delayMs", 1, 240000),
    actions(button("Remove fault", () => {
      profile.faults.splice(j, 1);
      draft.errors.clear();
      drawEditor(draft);
    }, "small quiet", "", { "aria-label": `Remove fault ${j+1} from profile ${i+1}` })));
}

// Keep the original JSON tokens through validation. JSON.parse by itself
// would discard repeated keys before the Go decoder could reject them.
function saveRequest(draft) {
  const {input,steps,assertions,...base} = draft.scenario;
  const compact = raw => raw.replace(/"(?:[^"\\]|\\.)*"|\s+/g, token => token.startsWith('"') ? token : "");
  const object = (meta, fields) => JSON.stringify(meta).slice(0,-1) + "," + fields + "}";
  const actions = steps.map(({value,...step},i)=>object(step,'"value":'+compact(draft.values[i])));
  const fields = ['"input":'+compact(draft.inputText),'"steps":['+actions.join(",")+']'];
  if (assertions) fields.push('"assertions":{"version":1,"properties":'+compact(draft.assertions)+'}');
  return object({id:draft.saved?.id ?? "",revision:draft.saved?.revision ?? 0},'"scenario":'+object(base,fields.join(",")));
}

function scenarioRail(draft) {
  const library=state.library ?? [];
  return node("aside",{class:"library", "aria-label":"Experiment navigation"},
    node("h2",{},"Scenarios"),
    library.length ? library.map(item=>node("a",{href:"#scenarios/"+item.id,
      "aria-current":item.id===draft.saved?.id?"page":null},item.scenario.name)) : muted("No saved scenarios"),
    node("h2",{},"Steps"),
    draft.scenario.steps.map((step,i)=>button((i+1)+"  "+step.id,()=>{
      document.getElementById("field-steps-"+i+"-id").focus();
    },"quiet small", "", {"data-jump":i})));
}

async function saveDraft(draft, run) {
  if (state.busy) return;
  draft.errors = new Map();
  draft.savedMessage = "";
  draft.alert = "";
  const s = draft.scenario;
  const parse = (path, value, apply) => {
    try {
      if (new TextEncoder().encode(value).length > 512*1024) throw new Error();
      apply(decode(value));
    }
    catch { draft.errors.set(path, "Enter valid JSON."); }
  };
  if (draft.assertions.trim()) parse("assertions", draft.assertions, properties => { s.assertions = {version:1, properties}; });
  else delete s.assertions;
  parse("input", draft.inputText, (value) => { s.input = value; });
  draft.values.forEach((value, i) => parse(`steps.${i}.value`, value, (parsed) => { s.steps[i].value = parsed; }));
  const requireNumber = (path, value) => {
    if (!Number.isSafeInteger(value)) draft.errors.set(path, "Enter a whole number.");
  };
  requireNumber("workers", s.workers);
  for (const [i, step] of s.steps.entries()) {
    for (const key of ["durationMs", "timeoutMs", "retryLimit", "backoffMs"]) {
      requireNumber(`steps.${i}.${key}`, step[key]);
    }
  }
  for (const [i, profile] of s.profiles.entries()) {
    for (const [j, fault] of profile.faults.entries()) {
      const path = `profiles.${i}.faults.${j}`;
      requireNumber(`${path}.attempt`, fault.attempt);
      if (fault.kind === "late_completion") requireNumber(`${path}.delayMs`, fault.delayMs);
    }
  }
  if (draft.errors.size) {
    draft.alert = "Fix the highlighted fields to save.";
    drawEditor(draft);
    root.querySelector('[aria-invalid="true"]')?.focus();
    return;
  }
  if (new TextEncoder().encode(saveRequest(draft)).length > limits.scenario + 1024) {
    draft.errors.set("scenario", "Scenario must fit in 64 KiB of JSON.");
    drawEditor(draft);
    focusHeading();
    return;
  }
  const active = () => state.draft === draft;
  state.busy = true;
  root.querySelectorAll("button, input, textarea, select").forEach((control) => { control.disabled = true; });
  let succeeded = false;
  try {
    const saved = await api("/scenarios", saveRequest(draft));
    if (!active()) return;
    draft.saved = saved;
    state.library = [saved, ...(state.library ?? []).filter(item => item.id !== saved.id)];
    state.dirty = false;
    if (run) {
      const detail = await api("/runs", { id: saved.id, revision: saved.revision });
      if (active()) go(`runs/${detail.id}`);
      return;
    }
    if (!draft.fromRun) {
      state.route = `scenarios/${saved.id}`;
      history.replaceState(null, "", `#${state.route}`);
      setNav("scenarios", "Edit scenario");
    }
    draft.savedMessage = `Saved ${saved.scenario.name}.`;
    succeeded = true;
  } catch (error) {
    draft.alert = error.message;
    for (const field of error.fields ?? []) draft.errors.set(field.path, field.message);
  } finally {
    if (active()) {
      state.busy = false;
      drawEditor(draft);
      if (succeeded) announce(draft.savedMessage);
      else (root.querySelector('[aria-invalid="true"]') ?? root.querySelector("h1"))?.focus();
    }
  }
}

async function runSaved(saved) {
  if (state.busy) return;
  const generation = state.generation;
  state.busy = true;
  announce(`Running ${saved.scenario.name}.`);
  try {
    const run = await api("/runs", { id: saved.id, revision: saved.revision });
    if (generation === state.generation) go(`runs/${run.id}`);
  } catch (error) {
    if (generation === state.generation) root.prepend(issue(error.message));
  } finally {
    if (generation === state.generation) state.busy = false;
  }
}

function renderRuns(runs) {
  const body = node("tbody", {});
  function show(query) {
    const visible = runs.filter((run) => `${run.name} ${run.id} ${run.outcome.status} ${run.started}`.toLowerCase().includes(query.toLowerCase().trim()));
    body.replaceChildren(...visible.map((run) => tableRow(
      tableCell(runLink(run.id, run.name), "wrap"), tableCell(runLink(run.id), "nowrap"),
      tableCell(badge(run.outcome.status), "nowrap"), tableCell(code(run.attempts)),
      tableCell(code(timeMS(run.outcome.timeMs))), tableCell(date(run.started), "nowrap"))));
    if (!visible.length) body.append(tableRow(node("td", { colspan: "6", class: "section-note" }, "No runs match this search.")));
  }
  show("");
  paint(heading("Recordings", "Open a run to inspect its evidence or verify replay.", importRecording()),
    runs.length
      ? stack(keyedFilter("Search runs", show, "Search name, ID, or status"),
        panel("Run history", table(["Scenario", "Run ID", "Scheduler outcome", "Attempts", "Virtual time", "Started"], body, "", "Run history"), text(`${runs.length} recorded`, "muted")))
      : empty("No runs yet", "Run a saved scenario to record its attempts and target effects.",
        linkButton("Open scenarios", "#scenarios", "primary")));
}

function statGrid(run) {
  return node("dl", { class: "panel stats" },
    [["Scheduler outcome", badge(run.outcome.status)],
      ["Invariant verdict", run.review && !run.review.error ? badge(run.review.verdict, verdicts[run.review.verdict]) : "Unavailable"],
      ["Attempts", code(run.attempts)],
      ["Committed mutations", code(run.recording.receipts.length)], ["Virtual duration", code(timeMS(run.outcome.timeMs))],
      ["Active fault profile", run.recording.scenario.activeProfile || "No faults"]]
      .map(([label, value]) => node("div", { class: "stat" }, node("dt", {}, label), node("dd", {}, value))));
}

async function verifyRun(id, el, control) {
  control.disabled = true;
  el.replaceChildren(muted("Recomputing events and target receipts…"));
  try {
    const verdict = await api("/replay", { id });
    el.replaceChildren(verdict.verified ? issue("Replay verified. Events and receipts match.", true)
      : stack(issue(`Replay mismatch at ${verdict.mismatch.path}.`), prettyBlock(verdict.mismatch)));
  } catch (error) {
    el.replaceChildren(issue(error.message));
  } finally {
    control.disabled = false;
  }
}

function runActions(run, status) {
  const ready = run.outcome.status === "succeeded" || run.outcome.status === "failed";
  const replay = button("Verify replay", () => verifyRun(run.id, status, replay), "quiet", "", { disabled: !ready });
  const record = ready && linkButton("Export recording", `/api/runs/${run.id}/recording`, "", "import");
  return actions(linkButton("Compare", `#compare?left=${run.id}`, "quiet"), replay, record);
}

function renderRun(run) {
  state.lastRun = run.id;
  const recorded = run.recording;
  const status = node("div", {});
  const title = heading(run.name, null, runActions(run, status));
  title.querySelector(".page-title").append(node("p", { class: "muted" },
    code(short(run.id)), " · Started ", date(run.started), " · Recording v", recorded.version, " · ", code(recorded.engine)));
  const rows = recorded.scenario.steps.map(step => {
    const events = recorded.events.filter(e => e.step === step.id);
    const ended = events.find(e => ["acknowledged","retry_exhausted"].includes(e.kind));
    const label = ended ? eventNames[ended.kind] : events.length ? outcomes[run.outcome.status] : "Not started";
    return tableRow(...[code(step.id),label,events.filter(e=>e.kind==="attempt_started").length,
      recorded.receipts.filter(r=>r.step===step.id).length, timeMS(step.timeoutMs),step.retryLimit,timeMS(step.backoffMs),
      step.action==="assert" ? "Read only" : policyNames[step.policy]].map(v=>tableCell(v)));
  });
  paint(title, status,run.outcome.message ? issue(run.outcome.message) : null,statGrid(run),
    node("details",{class:"steps"},node("summary",{},"Step states and policies"),
      table(["Step","State","Attempts","Commits","Timeout","Retries","Backoff","Policy"],node("tbody",{},rows))),
    investigation(recorded,run.review),
    node("div",{class:"link-row"},button("Rerun with edits",()=>edit(recorded.scenario,null,run),"quiet"),
      node("details",{},node("summary",{},"Pinned scenario JSON"),prettyBlock(recorded.scenario))));
}

function outcomeRow(label, run, business) {
  return tableRow(node("th", { scope: "row" }, text(label, label === "A" ? "side-a" : "side-b")),
    tableCell(badge(run.outcome.status)), tableCell(badge(business,verdicts[business])), tableCell(code(run.attempts)), tableCell(code(timeMS(run.outcome.timeMs))),
    tableCell(runLink(run.id), "nowrap"));
}

function renderCompare(runs, left, right, current) {
  if (runs.length < 2) {
    paint(heading("Compare", "Review the effect of a policy or fault change across two runs."),
      empty("Two runs are needed", "Choose a scenario and save at least two runs.",
        linkButton("Open runs", "#runs", "primary")));
    return;
  }
  const data = node("div", {});
  const options = [["", "Choose a run"], ...runs.map((run) => [run.id,
    `${run.name} · ${short(run.id)} · ${outcomes[run.outcome.status]} · ${dateFormat.format(new Date(run.started))}`])];
  if (!options.some(([id]) => id === left)) left = "";
  if (!options.some(([id]) => id === right)) right = "";
  const first = select(left, options, () => update());
  const second = select(right, options, () => update());
  first.id = "compare-a";
  second.id = "compare-b";
  const choose = (letter, select) => node("div", { class: "field" },
    node("label", { class: "compare-select-label", for: select.id }, text(letter, letter === "A" ? "side-a" : "side-b"), `Run ${letter}`),
    select);
  let request = 0;
  async function update() {
    const seq = ++request;
    const a = first.value;
    const b = second.value;
    const params = new URLSearchParams();
    if (a) params.set("left", a);
    if (b) params.set("right", b);
    state.route = params.size ? `compare?${params}` : "compare";
    history.replaceState(null, "", `#${state.route}`);
    if (!a || !b) {
      data.replaceChildren(empty("Select two runs", "Pick a baseline and a run to compare against it."));
      return;
    }
    if (a === b) {
      data.replaceChildren(issue("Choose two different runs."));
      return;
    }
    try {
      data.replaceChildren(muted("Comparing persisted evidence…"));
      const result = await api(`/compare?${params}`);
      if (current() && seq === request) drawComparison(data, result);
    } catch (e) {
      if (current() && seq === request) data.replaceChildren(issue(e.message));
    }
  }
  paint(heading("Compare", "Review the effect of a policy or fault change across two runs."),
    node("section", { class: "panel pad compare-picker" }, node("div", { class: "form-grid" }, choose("A", first), choose("B", second))),
    data);
  void update();
}

function drawComparison(container, comparison) {
  const { left, right, settings, attempts, leftReceipts, rightReceipts, firstTraceDifference: diff } = comparison;
  const replayStatus = node("div", { id: "compare-feedback" });
  const controls = (label, run) => {
    const ready = ["failed", "succeeded"].includes(run.outcome.status);
    const verify = button(`Verify replay ${label}`, () => verifyRun(run.id, replayStatus, verify), "small quiet", "", { disabled: !ready });
    const rerun = button(`Rerun ${label} with edits`, async () => {
      const generation = state.generation;
      try {
        const detail = await api(`/runs/${run.id}`);
        if (generation === state.generation) edit(detail.recording.scenario, null, detail);
      } catch (error) {
        if (generation === state.generation) replayStatus.replaceChildren(issue(error.message));
      }
    }, "small quiet");
    return actions(verify, rerun, ready && linkButton(`Export ${label}`, `/api/runs/${run.id}/recording`, "small quiet"));
  };
  const attemptRows = attempts.map(({ step, left, right }) => tableRow(tableCell(code(step), "wrap"), tableCell(code(left)), tableCell(code(right))));
  const settingRows = settings.map(({ path, left, right }) => tableRow(tableCell(code(path.replace(/^scenario\./, "")), "wrap"),
    tableCell(code(JSON.stringify(left)), "wrap"), tableCell(code(JSON.stringify(right)), "wrap")));
  const describeDiff = (value) => !value ? "No entry" : eventNames[value.kind] ?? (value.action ? "Receipt committed" : "Trace entry");
  const difference = diff ? node("div", { class: "pad stack tight" },
    code(diff.path), node("div", { class: "form-grid" },
      node("div", { class: "stack tight" }, actions(text("A", "side-a"), text(describeDiff(diff.left))), prettyBlock(diff.left)),
      node("div", { class: "stack tight" }, actions(text("B", "side-b"), text(describeDiff(diff.right))), prettyBlock(diff.right))))
    : node("p", { class: "section-note" }, "Events and committed receipts match.");
  const receiptRows = (list) => list.length ? table(["Receipt", "Step / Try", "Target", "Result"], node("tbody", {},
    list.map((r) => tableRow(tableCell(code(`#${r.seq}`)), tableCell(code(`${r.step} / ${r.attempt}`), "wrap"),
      tableCell(code(r.target), "wrap"), tableCell(code(JSON.stringify(r.result)), "wrap")))))
    : node("p", { class: "section-note" }, "No committed mutations.");
  container.replaceChildren(
    stack(node("div", { class: "actions compare-actions" }, controls("A", left), controls("B", right)),
    replayStatus,
    comparison.leftEngine !== comparison.rightEngine && issue("Different scheduler versions. Trace changes may reflect execution semantics."),
    node("div", { class: "compare-grid" },
      panel("Terminal results",
        node("div", {}, table(["Run", "Workflow", "Business", "Attempts", "Virtual time", "Run ID"],
          node("tbody", {}, outcomeRow("A", left, comparison.leftBusiness), outcomeRow("B", right, comparison.rightBusiness))),
          (left.outcome.message || right.outcome.message) && node("div", { class: "section-note" },
            left.outcome.message && node("p", {}, text("A", "side-a"), " ", left.outcome.message),
            right.outcome.message && node("p", {}, text("B", "side-b"), " ", right.outcome.message)))),
      panel("Attempts by step", table(["Step", "A", "B"], node("tbody", {}, attemptRows))),
      node("div", { class: "span-all" }, panel("Changed settings", settings.length
        ? table(["Setting", "Run A", "Run B"], node("tbody", {}, settingRows))
        : node("p", { class: "section-note" }, "The pinned settings match."), text(`${settings.length} changed`, "muted"))),
      panel("Committed effects · Run A", receiptRows(leftReceipts), text(`${leftReceipts.length} mutations`, "muted")),
      panel("Committed effects · Run B", receiptRows(rightReceipts), text(`${rightReceipts.length} mutations`, "muted")),
      node("div", { class: "span-all" }, panel("First trace difference", difference)))));
}

document.querySelector(".skip").addEventListener("click", (event) => {
  event.preventDefault();
  root.focus();
});
window.addEventListener("hashchange", () => void render(true));

async function start() {
  try {
    state.token = (await api("/session")).token;
    await render();
  } catch (e) {
    root.setAttribute("aria-busy", "false");
    paint(heading("Workspace unavailable"), issue(e.message));
  }
}
void start();

function readFileText(file) {
  return file.arrayBuffer().then(bytes => new TextDecoder("utf-8", {fatal:true}).decode(bytes));
}

function assertionEditor(draft) {
  const s = draft.scenario;
  const kind = select("counter", pairs(properties), () => {});
  kind.setAttribute("aria-label","Property kind");
  function insert() {
    let list;
    try {
      list = decode(draft.assertions || "[]");
      if (!Array.isArray(list)) throw new Error();
    } catch {
      draft.errors.set("assertions", "Enter a JSON array before adding another check.");
      drawEditor(draft);
      return;
    }
    const type = kind.value;
    const op = s.steps.find(step => step.action === (type === "counter" ? "increment" : "append")) ?? s.steps[0];
    const entry = {id:"check-" + (list.length + 1), kind:type};
    if (["counter","record-count"].includes(type)) Object.assign(entry,{target:op?.target ?? "",expected:1});
    else if (type === "max-attempts") Object.assign(entry,{step:op?.id ?? "",expected:1});
    else if (type === "terminal") entry.state="succeeded";
    else if (!["fenced-acks","must-complete"].includes(type)) entry.key=op?.operationKey || op?.id || "";
    draft.assertions=pretty([...list,entry]);
    state.dirty=true;
    draft.errors.delete("assertions");
    drawEditor(draft);
    document.getElementById("field-assertions").focus();
  }
  return node("section",{class:"rule stack"},node("h2",{},"Business assertions"),
    actions(kind,button("Add check",insert,"small")),
    field(draft,"assertions","Properties JSON",textarea(draft.assertions,v=>{draft.assertions=v;},7),
      "Edit the expected values. Leave blank for the default receipt and acknowledgment checks."));
}

function importRecording() {
  const file = node("input",{type:"file",accept:".json,application/json",hidden:true,id:"recording-file"});
  const control = button("Import recording",()=>file.click(),"","import");
  file.onchange=async()=>{
    const input=file.files[0];
    if (!input) return;
    file.value="";
    control.disabled=true;
    const feedback=muted("Replaying recording in isolated stores…");
    feedback.setAttribute("role","status");
    root.prepend(feedback);
    try {
      if (input.size>16*1024*1024) throw new Error("Recording must fit in 16 MiB.");
      const run=await api("/import",await readFileText(input));
      if (control.isConnected) go("runs/"+run.id);
    } catch(e) { feedback.replaceWith(issue(e.message)); }
    finally {control.disabled=false;}
  };
  return actions(control,file);
}

function renderQualification(suite) {
  const status=node("div",{"role":"status"});
  const results=node("div",{class:"stack"});
  const raw=textarea(pretty(suite),()=>{results.replaceChildren();status.replaceChildren();state.dirty=true;},23);
  raw.id="definition";
  const file=node("input",{type:"file",hidden:true,accept:".json,application/json",id:"suite-file"});
  const start=button("Run suite",run,"primary","play");
  const load=button("Import definition",()=>file.click());
  const save=button("Export definition",()=>{
    const a=node("a",{href:URL.createObjectURL(new Blob([raw.value],{type:"application/json"})),download:"qualification.json"});
    a.click();setTimeout(()=>URL.revokeObjectURL(a.href),1000);
    state.dirty=false;
  });
  file.onchange=async()=>{
    const item=file.files[0];file.value="";
    if(!item || state.dirty && !confirm("Replace the edited definition?")) return;
    try {
      if(item.size>262144) throw new Error("Definition must fit in 256 KiB.");
      raw.value=await readFileText(item);
      results.replaceChildren();
      status.replaceChildren(muted("Definition loaded. Run the suite to validate it."));
      state.dirty=false;
    } catch(e) {status.replaceChildren(issue(e.message));}
  };
  async function run(){
    if(start.disabled) return;
    for(const el of [start,raw,load]) el.disabled=true;
    results.replaceChildren();
    status.replaceChildren(muted("Executing in fresh SQLite stores…"));
    try {
      const report=await api("/qualify",raw.value);
      const passed=report.results.filter(r=>r.passed).length;
      status.replaceChildren(issue(report.name+" · "+passed+" of "+report.results.length+" qualified",report.passed));
      const detail=node("section",{class:"stack"});
      const buttons=[];
      function show(r) {
        buttons.forEach((b,i)=>b.setAttribute("aria-pressed",String(report.results[i]===r)));
        const expected=r.expect.violations??[];
        const rows=r.findings.map(f=>tableRow(tableCell(code(f.id)),tableCell(expected.includes(f.id)?"Violated":"Passed"),
          tableCell(badge(f.status,verdicts[f.status])),tableCell(f.actual===undefined?"—":JSON.stringify(f.actual)),
          tableCell([...f.receiptSeqs.map(n=>"R"+n),...f.eventSeqs.map(n=>"E"+n)].join(", ") || "—","wrap")));
        detail.replaceChildren(node("h2",{},r.name),muted("Expected workflow "+r.expect.workflow+" · Observed "+r.outcome.status+" · "+r.attempts+" attempts · "+r.commits+" commits"),
          ...r.unobserved.map(f=>issue("Fault not observed at "+f.step+" / "+f.attempt+" · "+f.kind)),
          table(["Check","Expected","Observed","Value","Witnesses"],node("tbody",{},rows)),
          node("details",{},node("summary",{},"Case evidence"),prettyBlock(r)));
        announce("Selected "+r.name+". "+(r.passed?"Qualified.":"Failed qualification."));
      }
      const rows=report.results.map(r=>{
        const btn=button(r.name,()=>show(r),"small case");
        buttons.push(btn);
        return tableRow(tableCell(btn),tableCell(badge(r.outcome.status)),tableCell(badge(r.business,verdicts[r.business])),
          tableCell(badge(r.passed?"passed":"failed",r.passed?"Pass":"Fail")), tableCell(code(r.outcome.timeMs)));
      });
      results.replaceChildren(actions(code(short(report.id)),button("Export report",()=>download("report.json",report),"small")),
        table(["Case","Workflow","Business","Qualification","Virtual ms"],node("tbody",{},rows),"","Qualification results"),detail);
      show(report.results.find(r=>!r.passed)??report.results[0]);
    } catch(e) {
      status.replaceChildren(issue([e.message,...(e.fields??[]).map(f=>f.path+" "+f.message)].join(" · ")));
    } finally {
      for(const el of [start,raw,load]) el.disabled=false;
    }
  }
  paint(heading("Qualification","Check the control and up to 31 cases against declared expectations.",actions(file,load,save,start)),
    node("div",{class:"qualification"},stack(node("label",{for:"definition"},"Experiment definition · JSON"),raw),
      stack(status,results)));
}
root.addEventListener("input",()=>{if (state.draft) state.dirty=true;});
root.addEventListener("click",e=>{
  if(state.draft && /^(Add |Move |Remove)/.test(e.target.closest("button")?.textContent.trim()??"")) state.dirty=true;
},true);
window.addEventListener("beforeunload",e=>{if(state.dirty){e.preventDefault();e.returnValue=true;}});
