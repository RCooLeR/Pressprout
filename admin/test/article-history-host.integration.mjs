import assert from "node:assert/strict";
import test from "node:test";
import {execFileSync} from "node:child_process";
import {randomUUID} from "node:crypto";
import {copyFile, mkdtemp, realpath, rm} from "node:fs/promises";
import {writeFileSync} from "node:fs";
import {tmpdir} from "node:os";
import path from "node:path";

test("history grants work over the private network", {timeout:300_000}, async t => {
const repository=path.resolve(import.meta.dirname,"../..");
const fixture=await mkdtemp(path.join(tmpdir(),"pressprout-private-mcp-"));
const resolved=await realpath(fixture), temporary=await realpath(tmpdir());
assert.ok(resolved.startsWith(temporary+path.sep));
t.after(async()=>{await rm(resolved,{recursive:true,force:true})});
await copyFile(path.join(import.meta.dirname,"article-history-private-browser.mjs"),path.join(fixture,"browser.mjs"));
const dependencies=await realpath(path.join(repository,"admin","node_modules"));
const modcache=execFileSync("go",["env","GOMODCACHE"],{cwd:repository,encoding:"utf8"}).trim();
const suffix=randomUUID().replaceAll("-","");
const network="pressprout-private-mcp-"+suffix,container="pressprout-private-mcp-db-"+suffix;
let networkCreated=false,containerCreated=false;
function docker(args,encoding="utf8"){return execFileSync("docker",args,{cwd:fixture,encoding,stdio:["ignore","pipe","pipe"],timeout:300000,maxBuffer:8<<20})}
function host(...args){return docker(["exec",container,"/fixture/pressprout","--engine","postgres","--dsn-file","/fixture/database.dsn",...args])}
try {
  console.log("Building Linux host from current source");
  docker(["run","--rm","--pull","never","--network","none","--mount",`type=bind,src=${repository},dst=/src,readonly`,"--mount",`type=bind,src=${fixture},dst=/fixture`,"--mount",`type=bind,src=${modcache},dst=/gomodcache,readonly`,"--mount","type=volume,src=pressprout-go-check-cache,dst=/root/.cache/go-build","-e","GOWORK=off","-e","GOMODCACHE=/gomodcache","-e","GOTOOLCHAIN=local","-e","GOPROXY=off","-e","CGO_ENABLED=0","-w","/src","golang:1.27.4","go","build","-mod=readonly","-o","/fixture/pressprout","./cmd/pressprout"]);
  docker(["network","create","--driver","bridge","--opt","com.docker.network.bridge.enable_ip_masquerade=false",network]);networkCreated=true;
  docker(["run","-d","--pull","never","--name",container,"--network",network,"-e","POSTGRES_HOST_AUTH_METHOD=trust","-e","POSTGRES_DB=pressprout_fixture","--mount",`type=bind,src=${fixture},dst=/fixture`,"postgres:19-alpine"]);containerCreated=true;
  const until=Date.now()+30000;for(;;){try{docker(["exec",container,"pg_isready","-h","127.0.0.1","-U","postgres","-d","pressprout_fixture"]);break}catch{if(Date.now()>until)throw new Error("database unavailable");Atomics.wait(new Int32Array(new SharedArrayBuffer(4)),0,0,200)}}
  writeFileSync(path.join(fixture,"database.dsn"),"postgres://postgres@127.0.0.1/pressprout_fixture?sslmode=disable",{mode:0o600});
  writeFileSync(path.join(fixture,"password"),randomUUID(),{mode:0o600});
  writeFileSync(path.join(fixture,"oauth.json"),JSON.stringify({issuer:"http://127.0.0.1:18080/oauth",resource:"http://127.0.0.1:18080/mcp",shared_article_operations:true,shared_article_history:true,clients:[{id:"browser-client",name:"Browser client",redirect_uris:["http://localhost:19090/cb"]}]}),{mode:0o600});
  const installed=JSON.parse(host("site","init","--username","mcp-owner","--password-file","/fixture/password"));
  writeFileSync(path.join(fixture,"installed.json"),JSON.stringify(installed),{mode:0o600});
  host("remote-mcp","configure","--site-id",installed.site_id,"--expected-generation","0","--config-file","/fixture/oauth.json","--allow-loopback-http");
  docker(["exec","-d",container,"sh","-c",'exec "$@" >/dev/null 2>&1',"sh","/fixture/pressprout","--engine","postgres","--dsn-file","/fixture/database.dsn","serve","--listen","127.0.0.1:18080","--ops-listen","127.0.0.1:18081","--public-origin","http://127.0.0.1:18080","--admin-origin","http://127.0.0.1:18080","--remote-mcp-config-file","/fixture/oauth.json","--remote-mcp-allow-loopback-http"]);
  console.log("Running Chromium in private network namespace");
  let output;
  try{output=docker(["run","--rm","--pull","never","--network",`container:${container}`,"--mount",`type=bind,src=${fixture},dst=/fixture,readonly`,"--mount",`type=bind,src=${dependencies},dst=/node_modules,readonly`,"mcr.microsoft.com/playwright:v1.65.1-noble","node","/fixture/browser.mjs"]);}
  catch(error){const safe=(String(error.stdout||"")+String(error.stderr||"")).split("\n").filter(line=>line.startsWith("History-only current article HTTP status:")||line.startsWith("FAIL private-network")||/^\s+at /.test(line)).join("\n");console.error(safe||"Browser runner failed");throw new Error("browser flow failed")}
  console.log(output.trim());
} finally {
  try {if(containerCreated)docker(["rm","-f",container])} finally {
    try {if(networkCreated)docker(["network","rm",network])} finally {await rm(resolved,{recursive:true,force:true})}
  }
}
});
