import {test,expect} from "@playwright/test";
import {createServer} from "node:http";
import {readFile} from "node:fs/promises";
import {execFileSync} from "node:child_process";
import {once} from "node:events";
import {accessible} from "./accessibility.mjs";

const prefix="/workflow-failure-lab/";
let server;
let url=process.env.WFLAB_PAGES_URL;
test.beforeAll(async()=>{
  if(url) return;
  execFileSync("go",["run","./scripts/site"]);
  server=createServer(async(req,res)=>{
    const path=new URL(req.url,"http://localhost").pathname;
    if(!path.startsWith(prefix) || !/^[a-z./-]+$/.test(path)) return res.writeHead(404).end();
    const name=path.endsWith("/")?path+"index.html":path;
    try{
      const data=await readFile("dist/pages"+name);
      const type={html:"text/html",js:"text/javascript",css:"text/css",json:"application/json",png:"image/png"}[name.split(".").pop()];
      res.writeHead(200,{"content-type":type}).end(data);
    }catch{res.writeHead(404).end();}
  });
  server.listen(0,"127.0.0.1");await once(server,"listening");
  url="http://127.0.0.1:"+server.address().port+prefix;
});
test.afterAll(()=>server?.close());

test("project path, navigation, paired traces, reset and reload",async({page},info)=>{
  const errors=[];
  page.on("pageerror",err=>errors.push(err.message));
  page.on("request",req=>{if(!req.url().startsWith(url)) errors.push(req.url());});
  const visit=await page.goto(url);
  expect(visit.ok()).toBe(true);
  expect(await page.locator("figure img").evaluate(img=>img.naturalWidth)).toBe(1440);
  await accessible(page);
  if(process.env.WFLAB_SCREENSHOTS) await page.screenshot({path:process.env.WFLAB_SCREENSHOTS+"/landing-"+info.project.name+".png"});
  await page.getByRole("link",{name:"Install",exact:true}).click();
  await expect(page.locator("#install")).toBeInViewport();
  await page.getByRole("link",{name:"Try demo"}).click();
  await expect(page).toHaveURL(url+"demo/");
  await page.reload();
  const exp=page.getByRole("combobox",{name:"Fault experiment"});
  const policy=page.getByRole("combobox",{name:"Stock policy"});
  const btn=name=>page.getByRole("button",{name,exact:true});
  await expect(exp).toHaveValue("lost_response");
  await expect(page.locator(".status")).toContainText("2 stock commits · counter -2");
  await expect(page.locator("#event-detail")).toContainText("None recorded");
  await accessible(page);
  if(process.env.WFLAB_SCREENSHOTS) await page.screenshot({path:process.env.WFLAB_SCREENSHOTS+"/demo-"+info.project.name+".png"});
  await btn("Receipt committed").first().click();
  await expect(page.locator("#event-detail")).toContainText('"value": -1');
  await btn("Next").click();
  await expect(page.locator("#event-detail")).toContainText("Response lost");
  await btn("Previous").click();
  await page.getByLabel("Filter by step").selectOption("reserve-stock");
  await page.getByLabel("Filter by source").selectOption("engine");
  await page.getByLabel("Search timeline").fill("retry");
  await btn("Retry scheduled").click();
  await expect(page.locator("#event-detail")).toContainText("120 ms");
  await page.getByRole("link",{name:"Compare policies"}).click();
  await expect(page.locator("#comparison")).toContainText("Receipt reused");
  await page.getByRole("link",{name:"Back to experiment"}).click();
  await policy.selectOption("right");
  await expect(page.locator(".status")).toContainText("1 stock commit · counter -1");
  for(const key of ["control","before_action","during_attempt","crash_after_commit","duplicate_delivery","late_completion","lost_response"]){
    await exp.selectOption(key);
    for(const side of ["left","right"]){
      await policy.selectOption(side);
      await expect(page.locator(".status")).toContainText("Succeeded");
      await expect(page.getByRole("table",{name:"Policy comparison"}).locator("tbody tr")).toHaveCount(2);
      await expect(page.locator("details.finding")).toHaveCount(4);
    }
  }
  await btn("Reset").click();
  await expect(exp).toHaveValue("lost_response");
  await expect(policy).toHaveValue("left");
  await page.setViewportSize({width:320,height:700});
  await accessible(page);
  await page.getByRole("link",{name:"Overview"}).click();
  await expect(page).toHaveURL(url);
  await accessible(page);
  expect(errors).toEqual([]);
});
