import assert from "node:assert/strict";
import test from "node:test";
import {build} from "esbuild";
import {fileURLToPath} from "node:url";

async function model() {
  const {outputFiles} = await build({entryPoints:[fileURLToPath(new URL("../src/features/integration-keys/model.ts",import.meta.url))],bundle:true,format:"esm",write:false});
  return import("data:text/javascript;base64,"+Buffer.from(outputFiles[0].text).toString("base64"));
}

test("a key holds chosen capabilities in their fixed order, optionally narrowed to a language", async () => {
  const {editKey,keyPolicy,localDateTime,validKeyForm} = await model();
  const now=Date.now();
  const form={...editKey(),name:"Writer",capabilities:["seo","content"],expires:localDateTime(new Date(now+86400000).toISOString())};
  assert.deepEqual(keyPolicy(form),{capabilities:["content","seo"],expires_at:keyPolicy(form).expires_at});
  assert.equal(validKeyForm(form,90,now),true);
  assert.deepEqual(keyPolicy({...form,locale:" uk "}).capabilities,["content","seo"]);
  assert.equal(keyPolicy({...form,locale:" uk "}).locale,"uk");
  assert.equal(keyPolicy({...form,capabilities:[]}),undefined);
  assert.equal(keyPolicy({...form,capabilities:["content","content"]}),undefined);
  assert.equal(keyPolicy({...form,capabilities:["content.read_draft"]}),undefined);
  // A language narrows a key to the capabilities used inside one.
  assert.equal(keyPolicy({...form,capabilities:["content","settings"],locale:"uk"}),undefined);
  assert.deepEqual(keyPolicy({...form,capabilities:["content","settings"]}).capabilities,["content","settings"]);
});

test("MCP counts the full lifetime while HTTP allows longer keys", async () => {
  const {editKey,localDateTime,mcpLifetime,validKeyForm}=await model();
  const now=Date.now(), instant=days=>new Date(now+days*86400000).toISOString();
  const form={...editKey(),name:"Writer",capabilities:["content"],expires:localDateTime(instant(30))};
  assert.equal(mcpLifetime(form,now),"within");
  form.expires=localDateTime(instant(60));
  assert.equal(mcpLifetime(form,now),"long");
  assert.equal(validKeyForm(form,90,now),true);
  const existing=editKey({name:"Writer",created_at:instant(-10),policy:{capabilities:["content"],expires_at:instant(21)}});
  assert.equal(mcpLifetime(existing,now),"long");
  existing.expires=localDateTime(instant(20));
  assert.equal(mcpLifetime(existing,now),"within");
  existing.original.created_at=instant(-31);
  assert.equal(mcpLifetime(existing,now),"closed");
});

test("key reductions keep exact expiry and cannot widen capabilities or the language", async () => {
  const {editKey,keyPolicy,validKeyForm} = await model();
  const now=Date.now(), expiry=new Date(now+7*86400000).toISOString();
  const key={name:"Author",policy:{capabilities:["content","seo"],locale:"uk",expires_at:expiry}};
  const form=editKey(key);
  assert.equal(keyPolicy(form).expires_at,expiry);
  assert.equal(validKeyForm(form,90,now),false);
  assert.equal(validKeyForm({...form,capabilities:["seo","content"]},90,now),false);
  assert.equal(validKeyForm({...form,capabilities:["seo"]},90,now),true);
  for (const changes of [{locale:""},{locale:"en"},{capabilities:["content","seo","publish"]}]) assert.equal(validKeyForm({...form,...changes},90,now),false);
  assert.equal(validKeyForm({...form,expires:""},90,now),false);
  assert.equal(validKeyForm({...form,expires:"2026-02-31T12:00"},90,now),false);
  assert.equal(validKeyForm({...form,capabilities:["content"],name:"😀".repeat(80)},90,now),true);
  assert.equal(validKeyForm({...form,capabilities:["content"],name:"😀".repeat(81)},90,now),false);
  const siteWide=editKey({...key,policy:{capabilities:["content","settings"],expires_at:expiry}});
  assert.equal(validKeyForm({...siteWide,locale:"uk"},90,now),false);
  assert.equal(validKeyForm({...siteWide,capabilities:["content"],locale:"uk"},90,now),true);
});
