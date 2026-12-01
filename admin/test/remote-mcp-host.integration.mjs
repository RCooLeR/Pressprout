import assert from "node:assert/strict";
import test from "node:test";
import {execFileSync} from "node:child_process";
import {createServer} from "node:http";
import {connect} from "node:net";
import {randomUUID, createHash} from "node:crypto";
import {mkdtemp, realpath, rm, writeFile} from "node:fs/promises";
import {tmpdir} from "node:os";
import {join, resolve, sep} from "node:path";
import {setTimeout as delay} from "node:timers/promises";
import {chromium} from "playwright";

function command(binary, args, cwd) {
  return execFileSync(binary, args, {cwd, encoding:"utf8", stdio:["ignore", "pipe", "pipe"], maxBuffer:8 << 20});
}

test("cross-site OAuth navigation retains explicit saved-article consent", {timeout:240_000}, async t => {
  const repository=resolve(import.meta.dirname,"../..");
  const dir=await mkdtemp(join(tmpdir(),"pressprout-remote-mcp-browser-"));
  const resolved=await realpath(dir), temporary=await realpath(tmpdir());
  assert.ok(resolved.startsWith(temporary+sep));
  const suffix=randomUUID().replaceAll("-", ""), network="pressprout-oauth-"+suffix, container="pressprout-oauth-db-"+suffix;
  let createdNetwork=false,createdContainer=false,browser,clientServer;
  t.after(async()=>{
    await browser?.close();
    await new Promise(resolve=>clientServer ? clientServer.close(resolve) : resolve());
    if(createdContainer)command("docker",["rm","-f",container],dir);
    if(createdNetwork)command("docker",["network","rm",network],dir);
    await rm(resolved,{recursive:true,force:true});
  });
  const modcache=command("go",["env","GOMODCACHE"],repository).trim();
  command("docker",["run","--rm","--pull","never","--network","none",
    "--mount",`type=bind,src=${repository},dst=/src,readonly`,
    "--mount",`type=bind,src=${dir},dst=/fixture`,
    "--mount",`type=bind,src=${modcache},dst=/gomodcache,readonly`,
    "--mount","type=volume,src=pressprout-go-check-cache,dst=/root/.cache/go-build",
    "-e","GOWORK=off","-e","GOMODCACHE=/gomodcache","-e","GOTOOLCHAIN=local","-e","GOPROXY=off","-e","CGO_ENABLED=0",
    "-w","/src","golang:1.27.4","go","build","-mod=readonly","-o","/fixture/pressprout","./cmd/pressprout"],dir);
  command("docker",["network","create","--driver","bridge","--opt","com.docker.network.bridge.enable_ip_masquerade=false",network],dir);createdNetwork=true;
  command("docker",["run","-d","--pull","never","--name",container,"--network",network,"-e","POSTGRES_HOST_AUTH_METHOD=trust","-e","POSTGRES_DB=pressprout_fixture","--mount",`type=bind,src=${dir},dst=/fixture,readonly`,"-p","127.0.0.1::8080","postgres:19-alpine"],dir);createdContainer=true;
  const until=Date.now()+30_000;
  for(;;){try{command("docker",["exec",container,"pg_isready","-U","postgres"],dir);break}catch{if(Date.now()>until)throw new Error("Disposable database unavailable");await delay(100)}}
  const port=command("docker",["port",container,"8080/tcp"],dir).trim().split(":").at(-1), origin=`http://127.0.0.1:${port}`;
  const password=randomUUID();await writeFile(join(dir,"database.dsn"),"postgres://postgres@127.0.0.1/pressprout_fixture?sslmode=disable",{mode:0o600});await writeFile(join(dir,"password"),password,{mode:0o600});
  const hostArgs=["/fixture/pressprout","--engine","postgres","--dsn-file","/fixture/database.dsn"];
  const host=(...args)=>command("docker",["exec",container,...hostArgs,...args],dir);
  const installed=JSON.parse(host("site","init","--username","mcp-owner","--password-file","/fixture/password"));
  clientServer=createServer((req,res)=>{res.setHeader("Content-Type","text/html");res.end(req.url.startsWith("/cb")?"<p>Callback received</p>":"<a id=connect>Connect</a>")});
  await new Promise(resolve=>clientServer.listen(0,"127.0.0.1",resolve));
  const clientOrigin=`http://localhost:${clientServer.address().port}`,redirect=clientOrigin+"/cb";
  await writeFile(join(dir,"oauth.json"),JSON.stringify({issuer:origin+"/oauth",resource:origin+"/mcp",clients:[{id:"browser-client",name:"Browser client",redirect_uris:[redirect]}]}),{mode:0o600});
  host("remote-mcp","configure","--site-id",installed.site_id,"--expected-generation","0","--config-file","/fixture/oauth.json","--allow-loopback-http");
  command("docker",["exec","-d",container,"sh","-c",'exec "$@" >/tmp/pressprout-host.log 2>&1',"sh",...hostArgs,"serve","--listen","0.0.0.0:8080","--ops-listen","127.0.0.1:8081","--public-origin",origin,"--admin-origin",origin,"--remote-mcp-config-file","/fixture/oauth.json","--remote-mcp-allow-loopback-http"],dir);
  const serving=Date.now()+30_000;for(;;){try{if((await fetch(origin+"/admin/")).ok)break}catch{}if(Date.now()>serving)throw new Error("Desk unavailable");await delay(100)}
  browser=await chromium.launch({channel:process.env.PRESSPROUT_BROWSER_CHANNEL??"chrome"});const context=await browser.newContext({locale:"en-US"}),page=await context.newPage();page.setDefaultTimeout(15_000);
  await page.goto(origin+"/admin/");await page.getByRole("textbox",{name:"Username",exact:true}).fill("mcp-owner");await page.getByLabel("Password",{exact:true}).fill(password);await page.getByRole("button",{name:"Sign in",exact:true}).click();
  await page.waitForResponse(response=>response.url().endsWith("/api/v1/session")&&response.ok());
  const created=await page.evaluate(async ({type})=>{const response=await fetch("/api/v1/content",{method:"POST",headers:{"Content-Type":"application/json"},body:JSON.stringify({type_id:type,locale:"en",title:"Browser consent article",slug:"browser-consent",body:{format:"pressprout.blocks",version:1,blocks:[]},values:[]})});return {status:response.status,body:await response.json()}},{type:installed.post_type_id});
  assert.equal(created.status,201);
  const verifier="a".repeat(43),challenge=createHash("sha256").update(verifier).digest("base64url");
  const query=new URLSearchParams({response_type:"code",client_id:"browser-client",redirect_uri:redirect,resource:origin+"/mcp",scope:"article:seo",code_challenge:challenge,code_challenge_method:"S256",state:"browser-state"});
  await page.goto(clientOrigin);await page.locator("#connect").evaluate((element,href)=>element.setAttribute("href",href),origin+"/oauth/authorize?"+query);
  await page.locator("#connect").click();await page.getByRole("link",{name:"Continue to the desk"}).click();
  await page.getByRole("heading",{name:"Review client request"}).waitFor();await page.getByText("Browser client",{exact:false}).waitFor();
  await page.getByLabel("Choose a saved article").selectOption(created.body.content_id);await page.getByLabel("Search description").check();
  await page.getByRole("link",{name:"Connected clients",exact:true}).click();
  await page.getByRole("heading",{name:"Connected clients",exact:true}).waitFor();await page.goBack();
  await page.getByRole("heading",{name:"Review client request",exact:true}).waitFor();
  assert.equal(await page.getByLabel("Search description").isChecked(),false);
  await page.getByLabel("Choose a saved article").selectOption(created.body.content_id);await page.getByLabel("Search description").check();
  await Promise.all([page.waitForURL(url=>url.origin===clientOrigin&&url.pathname==="/cb"),page.getByRole("button",{name:"Allow access"}).click()]);
  const callback=new URL(page.url());assert.equal(callback.searchParams.get("state"),"browser-state");assert.ok(callback.searchParams.get("code"));
  const token=await fetch(origin+"/oauth/token",{method:"POST",headers:{"Content-Type":"application/x-www-form-urlencoded"},body:new URLSearchParams({grant_type:"authorization_code",client_id:"browser-client",redirect_uri:redirect,resource:origin+"/mcp",code:callback.searchParams.get("code"),code_verifier:verifier})});assert.equal(token.status,200);const grant=await token.json();assert.equal(grant.scope,"article:seo");
  const slowResult=await new Promise((resolve,reject)=>{
    const socket=connect(Number(port),"127.0.0.1");let response="";
    socket.setTimeout(18_000,()=>{socket.destroy();reject(new Error("MCP body read did not time out"))});
    socket.on("error",reject);socket.on("connect",()=>socket.write(`POST /mcp HTTP/1.1\r\nHost: 127.0.0.1:${port}\r\nAuthorization: Bearer ${grant.access_token}\r\nContent-Type: application/json\r\nAccept: application/json, text/event-stream\r\nContent-Length: 100\r\n\r\n{`));
    socket.on("data",chunk=>{response+=chunk.toString();if(response.includes("\r\n")){socket.destroy();resolve(response.split("\r\n",1)[0])}});
  });
  assert.match(slowResult,/^HTTP\/1\.1 (400|408|500)/);
  await page.goto(origin+"/admin/remote-mcp");await page.getByRole("heading",{name:"Connected clients"}).waitFor();await page.getByRole("button",{name:"Revoke"}).click();await page.getByText("Revoked",{exact:true}).waitFor();
  const revoked=await fetch(origin+"/mcp",{method:"POST",headers:{"Authorization":"Bearer "+grant.access_token,"Content-Type":"application/json","Accept":"application/json, text/event-stream"},body:"{}"});assert.equal(revoked.status,401);
  await page.evaluate(()=>localStorage.setItem("pressprout.desk.language","ar"));await page.reload();
  await page.getByRole("heading",{name:"العملاء المتصلون",exact:true}).waitFor();
  assert.equal(await page.locator("html").getAttribute("dir"),"rtl");
});
