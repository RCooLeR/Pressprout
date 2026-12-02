import assert from "node:assert/strict";
import {createServer} from "node:http";
import {connect} from "node:net";
import {createHash} from "node:crypto";
import {readFile} from "node:fs/promises";
import {setTimeout as delay} from "node:timers/promises";
import {chromium} from "/desk/node_modules/playwright/index.mjs";
const origin="http://127.0.0.1:18080",port=18080,clientOrigin="http://localhost:19090",redirect=clientOrigin+"/cb";
const password=await readFile("/fixture/password","utf8"),installed=JSON.parse(await readFile("/fixture/installed.json","utf8"));
const clientServer=createServer((req,res)=>{res.setHeader("Content-Type","text/html");res.end(req.url.startsWith("/cb")?"<p>Callback received</p>":"<a id=connect>Connect</a>")});
await new Promise(resolve=>clientServer.listen(19090,"127.0.0.1",resolve));
let browser;
try {
  const until=Date.now()+30000;for(;;){try{if((await fetch(origin+"/admin/")).ok)break}catch{}if(Date.now()>until)throw new Error("readiness");await delay(100)}
  browser=await chromium.launch({headless:true,args:["--no-sandbox"]});const context=await browser.newContext({locale:"en-US"}),page=await context.newPage();page.setDefaultTimeout(15_000);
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
  const nativeQuery=new URLSearchParams(query);
  nativeQuery.set("scope","article:full-read article:save");
  nativeQuery.set("state","native-draft-state");
  await page.goto(clientOrigin);await page.locator("#connect").evaluate((element,href)=>element.setAttribute("href",href),origin+"/oauth/authorize?"+nativeQuery);
  await page.locator("#connect").click();await page.getByRole("link",{name:"Continue to the desk"}).click();
  await page.getByRole("heading",{name:"Review client request",exact:true}).waitFor();
  await page.getByLabel("Choose a saved article").selectOption(created.body.content_id);
  const readChoice=page.getByLabel("Read saved article and fields",{exact:true}),saveChoice=page.getByLabel("Save changes to this article",{exact:true});
  assert.equal(await readChoice.isChecked(),false);assert.equal(await saveChoice.isChecked(),false);assert.equal(await saveChoice.isDisabled(),true);
  await readChoice.check();assert.equal(await saveChoice.isChecked(),false);await saveChoice.check();
  await Promise.all([page.waitForURL(url=>url.origin===clientOrigin&&url.pathname==="/cb"),page.getByRole("button",{name:"Allow access"}).click()]);
  const nativeCallback=new URL(page.url());assert.equal(nativeCallback.searchParams.get("state"),"native-draft-state");assert.ok(nativeCallback.searchParams.get("code"));
  const nativeToken=await fetch(origin+"/oauth/token",{method:"POST",headers:{"Content-Type":"application/x-www-form-urlencoded"},body:new URLSearchParams({grant_type:"authorization_code",client_id:"browser-client",redirect_uri:redirect,resource:origin+"/mcp",code:nativeCallback.searchParams.get("code"),code_verifier:verifier})});
  assert.equal(nativeToken.status,200);const nativeGrant=await nativeToken.json();assert.deepEqual(nativeGrant.scope.split(" ").sort(),["article:full-read","article:save"]);
  await page.goto(origin+"/admin/remote-mcp");
  let rpcID=0;
  const rpc=async(method,params)=>{
    const response=await page.evaluate(async ({token,id,method,params})=>{
      const result=await fetch("/mcp",{method:"POST",headers:{"Authorization":"Bearer "+token,"Content-Type":"application/json","Accept":"application/json, text/event-stream","MCP-Protocol-Version":"2025-11-25"},body:JSON.stringify({jsonrpc:"2.0",id,method,params})});
      return {status:result.status,message:await result.json()};
    },{token:nativeGrant.access_token,id:++rpcID,method,params});
    assert.equal(response.status,200);assert.equal(response.message.error,undefined);return response.message.result;
  };
  await rpc("initialize",{protocolVersion:"2025-11-25",capabilities:{},clientInfo:{name:"native-browser-fixture",version:"1"}});
  const listed=await rpc("tools/list",{});assert.deepEqual(listed.tools.map(tool=>tool.name).sort(),["get_saved_article","save_draft"]);
  const call=async(name,args)=>{
    const result=await rpc("tools/call",{name,arguments:args});
    assert.notEqual(result.isError,true);assert.equal(result.content.length,1);assert.equal(result.content[0].type,"text");assert.equal(result.structuredContent,undefined);
    return JSON.parse(result.content[0].text);
  };
  const initial=await call("get_saved_article",{});assert.equal(initial.article.title,"Browser consent article");assert.match(initial.etag,/^"[1-9][0-9]*"$/);
  const edited=await call("save_draft",{if_match:initial.etag,draft:{title:"Saved through the agent",slug:initial.article.slug,body:initial.article.body,values:initial.article.values,term_ids:initial.article.term_ids}});
  assert.equal(edited.article.title,"Saved through the agent");assert.notEqual(edited.etag,initial.etag);
  const reread=await call("get_saved_article",{});assert.equal(reread.etag,edited.etag);assert.deepEqual(reread.article,edited.article);
  await page.goto(origin+"/admin/remote-mcp");await page.getByRole("heading",{name:"Connected clients",exact:true}).waitFor();
  await page.getByText("Read saved article and fields",{exact:true}).waitFor();await page.getByText("Save changes to this article",{exact:true}).waitFor();
  const nativeRead=await page.evaluate(async id=>{const response=await fetch("/api/v1/content/"+id);return {status:response.status,etag:response.headers.get("ETag"),article:await response.json()}},created.body.content_id);
  assert.equal(nativeRead.status,200);assert.equal(nativeRead.etag,edited.etag);assert.deepEqual(nativeRead.article,edited.article);
  await page.getByRole("button",{name:"Revoke",exact:true}).click();
  await page.getByText("Revoked",{exact:true}).nth(1).waitFor();
  const nativeRevoked=await fetch(origin+"/mcp",{method:"POST",headers:{"Authorization":"Bearer "+nativeGrant.access_token,"Content-Type":"application/json","Accept":"application/json, text/event-stream"},body:"{}"});assert.equal(nativeRevoked.status,401);
  await page.evaluate(()=>localStorage.setItem("pressprout.desk.language","ar"));await page.reload();
  await page.getByRole("heading",{name:"العملاء المتصلون",exact:true}).waitFor();
  assert.equal(await page.locator("html").getAttribute("dir"),"rtl");
  console.log("PASS private-network browser consent, native read/save, REST parity, revoke and RTL");
} catch(error) { console.error("FAIL private-network browser flow:",error.name);console.error(String(error.stack||"").split("\n").slice(1,5).join("\n"));process.exitCode=1 }
finally { await browser?.close();await new Promise(resolve=>clientServer.close(resolve)) }
