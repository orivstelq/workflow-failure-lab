import { test, expect } from "@playwright/test";
import { spawn, spawnSync, execFileSync } from "node:child_process";
import { once } from "node:events";
import { mkdtemp, readFile, rm, writeFile } from "node:fs/promises";
import { tmpdir } from "node:os";
import { resolve, join } from "node:path";
import { createInterface } from "node:readline";

const binary = resolve(process.env.WFLAB_BINARY || "dist/wflab");

async function stop(child) {
  if (child.exitCode === null && child.signalCode === null) {
    const closed = once(child, "exit");
    child.kill("SIGTERM");
    await closed;
  }
}

async function start(workspace) {
  const child = spawn(binary, ["serve", "--workspace", workspace, "--port", "0"], { stdio: ["ignore", "pipe", "pipe"] });
  const lines = createInterface({ input: child.stdout });
  let logs = "";
  child.stderr.setEncoding("utf8").on("data", (chunk) => { logs += chunk; });
  const url = await new Promise((resolve, reject) => {
    const timer = setTimeout(() => {
      child.kill("SIGKILL");
      reject(new Error(`Server did not start. ${logs}`));
    }, 8000);
    lines.once("line", (line) => {
      clearTimeout(timer);
      resolve(line);
    });
    child.once("exit", (code) => {
      clearTimeout(timer);
      reject(new Error(`Server exited with ${code}. ${logs}`));
    });
    child.once("error", (error) => {
      clearTimeout(timer);
      reject(error);
    });
  });
  expect(url).toMatch(/^http:\/\/127\.0\.0\.1:\d+$/);
  return { child, url };
}

const field = (page, id) => page.locator(`#field-${id}`);
const control = (page, name) => page.getByRole("button", { name, exact: true });
const save = (page) => control(page, "Save scenario").first().click();
const runTable = (page) => page.getByRole("table", { name: "Run history" });
const name = "Warehouse intake";
const json = (args) => JSON.parse(execFileSync(binary, args, { encoding: "utf8" }));

async function checkContrast(page, selectors) {
  const ratios = await page.locator(selectors).evaluateAll((elements) => {
    const rgb = (value) => Array.from(value.matchAll(/\d+(?:\.\d+)?/g), (part) => Number(part[0]));
    const luminance = (channels) => channels.slice(0, 3).map((n) => {
      const v = n / 255;
      return v <= 0.04045 ? v / 12.92 : ((v + 0.055) / 1.055) ** 2.4;
    }).reduce((value, channel, i) => value + channel * [0.2126, 0.7152, 0.0722][i], 0);
    return elements.filter((el) => el.getClientRects().length).map((el) => {
      let current = el;
      let background;
      while (current) {
        const color = rgb(getComputedStyle(current).backgroundColor);
        if (color.length === 3 || color[3] === 1) {
          background = luminance(color);
          break;
        }
        current = current.parentElement;
      }
      const foreground = luminance(rgb(getComputedStyle(el).color));
      const ratio = (Math.max(foreground, background) + 0.05) / (Math.min(foreground, background) + 0.05);
      return { label: el.textContent.trim().slice(0, 90), ratio };
    });
  });
  expect(ratios.length).toBeGreaterThan(0);
  for (const { label, ratio } of ratios) expect(ratio, label).toBeGreaterThanOrEqual(4.5);
}

test("builds from blank, follows receipts, compares, restarts, and replays", async ({ page }, testInfo) => {
  const temporary = await mkdtemp(join(tmpdir(), "wflab-browser-"));
  const workspace = join(temporary, "workspace");
  const recordingPath = join(temporary, "recording.json");
  const browserErrors = [];
  page.on("pageerror", (error) => browserErrors.push(error.message));
  let server;
  try {
    server = await start(workspace);
    await page.goto(server.url);
    await expect(page.getByRole("heading", { name: "No scenarios yet" })).toBeVisible();
    await expect(control(page, "Import JSON")).toBeVisible();
    await page.keyboard.press("Tab");
    await expect(page.getByRole("link", { name: "Skip to workspace" })).toBeFocused();
    await page.keyboard.press("Enter");
    await expect(page.locator("main")).toBeFocused();

    const create = control(page, "New scenario");
    await create.focus();
    await expect(create).toHaveCSS("outline-style", "solid");
    await page.keyboard.press("Enter");
    await field(page, "name").fill(name);
    await field(page, "input").fill('{"sku":"TN-81","delta":3,"note":"<b>inspect label</b>"}');
    await control(page, "Add step").click();
    await field(page, "steps-0-id").fill("adjust-stock");
    await field(page, "steps-0-action").selectOption("increment");
    await field(page, "steps-0-policy").selectOption("non-idempotent");
    await field(page, "steps-0-value").fill('{"$ref":"/input/delta"}');
    await save(page);
    await expect(field(page, "steps-0-target")).toHaveAttribute("aria-invalid", "true");
    await expect(field(page, "name")).toHaveValue(name);
    await expect(field(page, "steps-0-value")).toHaveValue('{"$ref":"/input/delta"}');
    await field(page, "steps-0-target").fill("stock");

    await control(page, "Add step").click();
    await field(page, "steps-1-id").fill("write-notification");
    await field(page, "steps-1-target").fill("notifications");
    await field(page, "steps-1-value").fill('{"sku":{"$ref":"/input/sku"},"stock":{"$ref":"/steps/adjust-stock/value"},"note":{"$ref":"/input/note"}}');
    await control(page, "Move step 2 up").focus();
    await page.keyboard.press("Enter");
    await expect(field(page, "steps-0-id")).toHaveValue("write-notification");
    await control(page, "Move step 1 down").focus();
    await page.keyboard.press("Enter");
    await expect(field(page, "steps-0-id")).toHaveValue("adjust-stock");

    await control(page, "Add profile").click();
    await field(page, "profiles-0-name").fill("Lost worker");
    await control(page, "Add fault").click();
    await field(page, "profiles-0-faults-0-kind").selectOption("crash_after_commit");
    await field(page, "profiles-0-faults-0-step").selectOption("adjust-stock");
    await expect(field(page, "activeProfile")).toHaveValue("Lost worker");
    await expect(field(page, "profiles-0-faults-0-boundary")).toHaveValue("after_commit");
    await save(page);
    await expect(page.locator("#editor-status").getByText(`Saved ${name}.`, { exact: true })).toBeVisible();
    const editRoute = new URL(page.url()).hash;

    await control(page, "All scenarios").click();
    await control(page, `Run ${name}`).click();
    await expect(page.getByRole("heading", { name })).toBeVisible();
    await expect(page.getByText("Committed mutations", { exact: true }).locator("..")).toContainText("3");
    const runA = new URL(page.url()).hash.split("/").at(-1);
    expect(runA).toMatch(/^[0-9a-f]{32}$/);
    const stat = (label) => page.getByText(label, { exact: true }).locator("..");
    await expect(stat("Scheduler outcome")).toContainText("Succeeded");
    await expect(stat("Invariant verdict")).toContainText("Violated");
    const finding = page.locator("details.finding").filter({ hasText: "once-adjust-stock" });
    await expect(finding.locator("summary")).toContainText("Violated");
    const recording = json(["inspect", "--workspace", workspace, "--recording", runA]);
    const referenceReceipts = recording.receipts.filter((r) => r.key === "adjust-stock");
    expect(referenceReceipts.map((r) => r.seq)).toEqual([1, 2]);
    const referenceEvents = recording.events.filter((e) => referenceReceipts.some((r) => r.seq === e.receipt));
    expect(referenceEvents.length).toBeGreaterThan(0);
    await expect(finding.getByRole("button", { name: /^Event #/ })).toHaveCount(referenceEvents.length);
    await expect(finding.getByRole("button", { name: /^Receipt #/ })).toHaveCount(2);
    if (process.env.WFLAB_SCREENSHOTS) {
      await page.screenshot({ path: join(process.env.WFLAB_SCREENSHOTS, `invariant-review-${testInfo.project.name}.png`) });
    }
    await page.getByRole("combobox", { name: "Filter by source" }).selectOption("engine");
    const witness = finding.getByRole("button", { name: "Receipt #2" });
    await witness.focus();
    await page.keyboard.press("Enter");
    const inspector = page.locator("#event-detail");
    await expect(inspector.getByRole("heading", { name: "Receipt #2 · Receipt committed" })).toBeFocused();
    await expect(inspector.getByRole("article")).toHaveCount(1);
    await expect(inspector.getByRole("article")).toContainText(referenceReceipts[1].token);
    await expect(page.getByRole("combobox", { name: "Filter by source" })).toHaveValue("");
    await inspector.getByRole("button", { name: "Back to invariant check" }).click();
    await expect(witness).toBeFocused();
    for (const event of referenceEvents) {
      await finding.getByRole("button", { name: `Event #${event.seq}`, exact: true }).click();
      await expect(inspector.getByRole("heading", { name: new RegExp(`^Event #${event.seq} ·`) })).toBeFocused();
      await expect(inspector).toContainText(event.token);
    }
    await checkContrast(page, ".finding .pill, .finding .subline, .finding .witness, .finding .property-name");
    expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(testInfo.project.use.viewport.width);
    await control(page, "Worker crash").click();
    const receipt = page.getByRole("article").getByRole("heading", { name: "Receipt #1" });
    await expect(receipt).toBeVisible();
    await expect(page.locator("#event-detail")).toContainText("lease-0001");
    await expect(page.locator("#event-detail")).toContainText('"value": 3');
    await expect(page.locator("main")).not.toContainText(/^(null|undefined)$/m);
    await checkContrast(page, ".nav-link, h1, .muted, .pill, tbody .event-button, .data-list dt, .data-list dd, .stats dt");
    if (process.env.WFLAB_SCREENSHOTS && testInfo.project.name === "desktop") {
      await page.screenshot({ path: join(process.env.WFLAB_SCREENSHOTS, "run-detail.png"), fullPage: true });
    }
    await page.getByRole("combobox", { name: "Filter by source" }).selectOption("target");
    await expect(control(page, "Receipt committed")).toHaveCount(3);
    const downloadEvent = page.waitForEvent("download");
    await page.getByRole("link", { name: "Export recording", exact: true }).click();
    await (await downloadEvent).saveAs(recordingPath);
    const original = await readFile(recordingPath);
    expect(json(["replay", recordingPath])).toEqual({ verified: true, mismatch: null });

    await page.goto(server.url+editRoute);
    await field(page, "steps-0-policy").selectOption("idempotent");
    await control(page, "Save & run").first().click();
    const status = page.getByText("Committed mutations", { exact: true }).locator("..");
    await expect(status).toContainText("2");
    await expect(stat("Scheduler outcome")).toContainText("Succeeded");
    await expect(stat("Invariant verdict")).toContainText("Passed");
    const runB = new URL(page.url()).hash.split("/").at(-1);
    expect(runB).not.toBe(runA);

    await page.getByRole("link", { name: "Compare", exact: true }).last().click();
    await page.getByLabel("Run A").selectOption(runA);
    await page.getByLabel("Run B").selectOption(runB);
    await expect(page.getByRole("heading", { name: "Changed settings" })).toBeVisible();
    await expect(page.getByText("steps[0].policy", { exact: true })).toBeVisible();
    await expect(page.getByRole("heading", { name: "Committed effects · Run A" }).locator("..")).toContainText("3 mutations");
    await expect(page.getByRole("heading", { name: "Committed effects · Run B" }).locator("..")).toContainText("2 mutations");
    await expect(page.getByText("receipts[1]", { exact: true })).toBeVisible();
    await checkContrast(page, ".side-a, .side-b, .pill, .muted");
    if (process.env.WFLAB_SCREENSHOTS && testInfo.project.name === "desktop") {
      await page.screenshot({ path: join(process.env.WFLAB_SCREENSHOTS, "compare.png"), fullPage: true });
    }
    await control(page, "Verify replay B").click();
    await expect(page.getByText("Replay verified. Events and receipts match.")).toBeVisible();
    await control(page, "Rerun A with edits").click();
    await expect(page.getByRole("heading", { name: "Edit pinned scenario" })).toBeVisible();
    await expect(field(page, "steps-0-policy")).toHaveValue("non-idempotent");

    await stop(server.child);
    server = await start(workspace);
    await page.goto(server.url+"#runs");
    await expect(runTable(page).locator("tbody tr")).toHaveCount(2);
    await page.getByRole("searchbox", { name: "Search runs" }).fill(runA.slice(0, 8));
    await expect(runTable(page).locator("tbody tr")).toHaveCount(1);
    await expect(runTable(page).getByRole("link", { name: runA.slice(0, 8) })).toBeVisible();
    await page.goto(server.url+editRoute);
    await expect(field(page, "steps-0-policy")).toHaveValue("idempotent");
    expect((json(["list", "--workspace", workspace])).length).toBe(2);
    const after = execFileSync(binary, ["inspect", "--workspace", workspace, "--recording", runA], { encoding: "utf8" });
    expect(after.trim()).toBe(original.toString().trim());
    expect(json(["replay", recordingPath]).verified).toBe(true);

    await control(page, "All scenarios").click();
    await control(page, `Duplicate ${name}`).click();
    await expect(field(page, "name")).toHaveValue(`${name} copy`);
    await control(page, "All scenarios").click();
    const exportEvent = page.waitForEvent("download");
    await control(page, `Export ${name} JSON`).click();
    const exported = await exportEvent;
    const scenarioPath = join(temporary, exported.suggestedFilename());
    await exported.saveAs(scenarioPath);
    expect(json(["validate", scenarioPath]).valid).toBe(true);
    await page.locator("#import-file").setInputFiles(scenarioPath);
    await expect(field(page, "name")).toHaveValue(name);
    await expect(field(page, "steps-0-policy")).toHaveValue("idempotent");
    expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(testInfo.project.use.viewport.width);
    expect(browserErrors).toEqual([]);
  } finally {
    if (server) await stop(server.child);
    await rm(temporary, { recursive: true, force: true });
  }
});


test("failed run without a commit exposes inconclusive checks", async ({ page }) => {
  const temporary = await mkdtemp(join(tmpdir(), "wflab-inconclusive-"));
  const workspace = join(temporary, "workspace");
  let server;
  try {
    const example = json(["example"]);
    example.steps[0].retryLimit = 0;
    example.profiles[0].faults = [{ step: example.steps[0].id, attempt: 1, boundary: "before_action", kind: "before_action" }];
    const path = join(temporary, "scenario.json");
    await writeFile(path, JSON.stringify(example));
    const result = spawnSync(binary, ["run", "--workspace", workspace, path], { encoding: "utf8" });
    expect(result.status).toBe(3);
    const { id } = JSON.parse(result.stdout);
    server = await start(workspace);
    await page.goto(server.url + "#runs/" + id);
    await expect(page.getByText("Scheduler outcome", { exact: true }).locator("..")).toContainText("Failed");
    await expect(page.getByText("Invariant verdict", { exact: true }).locator("..")).toContainText("Inconclusive");
    const check = page.locator(".finding").first();
    await check.locator("summary").focus();
    await page.keyboard.press("Enter");
    await expect(check).toContainText("This recording has no witnesses for this check.");
    await expect(check.getByRole("button")).toHaveCount(0);
  } finally {
    if (server) await stop(server.child);
    await rm(temporary, { recursive: true, force: true });
  }
});

import {accessible} from "./accessibility.mjs";

test("qualifies, checks explicit assertions and imports a verified recording",async({page},testInfo)=>{
  const tmp=await mkdtemp(join(tmpdir(),"wflab-suite-"));
  const server=await start(tmp);
  const errors=[];
  page.on("pageerror",e=>errors.push(e.message));
  try {
    await page.goto(server.url);
    await expect(control(page,"New scenario")).toBeVisible();
    await accessible(page);
    await page.getByRole("link",{name:"Qualification"}).click();
    await control(page,"Run suite").click();
    await expect(page.getByText(/9 of 9 qualified/)).toBeVisible();
    await control(page,"unprotected").click();
    await expect(page.getByText("quantity",{exact:true})).toBeVisible();
    await accessible(page);
    if(process.env.WFLAB_SCREENSHOTS && testInfo.project.name==="desktop"){
      await page.screenshot({path:join(process.env.WFLAB_SCREENSHOTS,"qualification.png")});
    }
    const def=page.locator("#definition");
    const initial=await def.inputValue();
    const d=JSON.parse(initial);
    d.cases[0].expect.violations=[];
    await def.fill(JSON.stringify(d));
    await control(page,"Run suite").click();
    await expect(page.getByText(/8 of 9 qualified/)).toBeVisible();
    const download=page.waitForEvent("download");
    await control(page,"Export definition").click();
    await download;
    await page.getByRole("link",{name:"Experiments"}).click();
    await control(page,"Open reservation example").click();
    await control(page,"Add check").click();
    await field(page,"assertions").fill('[{"id":"stock","kind":"counter","target":"available","expected":-1}]');
    await accessible(page);
    await control(page,"Save & run").first().click();
    await expect(page.getByText("Expected -1 · Observed -2")).toBeVisible();
    await accessible(page);
    await control(page,"Next").click();
    await expect(page.locator("#event-detail")).toContainText("Lease expired");
    await control(page,"Previous").click();
    await expect(page.locator("#event-detail")).toContainText("Worker crash");
    await page.getByRole("link",{name:"Recordings"}).click();
    await page.locator("#recording-file").setInputFiles(resolve("internal/lab/testdata/reservation-v1.json"));
    await expect(page.getByText("wflab-scheduler-v1",{exact:true})).toBeVisible();
    await control(page,"Verify replay").click();
    await expect(page.getByText(/Replay verified/)).toBeVisible();
    await page.setViewportSize({width:320,height:700});
    await accessible(page);
    await page.setViewportSize({width:720,height:510});
    await accessible(page);
    expect(errors).toEqual([]);
  } finally {
    await stop(server.child);
    await rm(tmp,{recursive:true,force:true});
  }
});

test("rejects ambiguous templates and preserves exact signed counters",async({page})=>{
  const tmp=await mkdtemp(join(tmpdir(),"wflab-numbers-"));
  const server=await start(tmp);
  try {
    await page.goto(server.url);
    await control(page,"Open reservation example").click();
    await field(page,"activeProfile").selectOption("");
    await field(page,"input").fill('{"quantity":1,"quantity":2}');
    await save(page);
    await expect(page.getByRole("alert")).toContainText(/duplicate/i);
    await field(page,"input").fill('{"quantity":9223372036854775807,"sku":"v 1","reservation":"two words"}');
    await control(page,"Save & run").first().click();
    await expect(page.getByText("Scheduler outcome",{exact:true}).locator("..")).toContainText("Succeeded");
    const raw=execFileSync(binary,["inspect","--workspace",tmp,"--recording",new URL(page.url()).hash.split("/").at(-1)],{encoding:"utf8"});
    expect(raw).toContain('"value":9223372036854775807');
    expect(raw).toContain('"reservation":"two words"');
    await control(page,"Receipt committed").first().click();
    await expect(page.locator("#event-detail")).toContainText("9223372036854775807");
  } finally {
    await stop(server.child);
    await rm(tmp,{recursive:true,force:true});
  }
});
