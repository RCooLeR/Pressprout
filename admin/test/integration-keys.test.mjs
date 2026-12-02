import assert from "node:assert/strict";
import test from "node:test";
import {build} from "esbuild";
import {fileURLToPath} from "node:url";

async function model() {
  const {outputFiles} = await build({entryPoints:[fileURLToPath(new URL("../src/features/integration-keys/model.ts",import.meta.url))],bundle:true,format:"esm",write:false});
  return import("data:text/javascript;base64,"+Buffer.from(outputFiles[0].text).toString("base64"));
}
test("key reductions keep exact expiry and cannot widen any existing restriction", async () => {
  const {editKey,keyPolicy,validKeyForm} = await model();
  const now=Date.now(), expiry=new Date(now+7*86400000).toISOString();
  const key={name:"Author",policy:{operations:["article","save"],scope:{locale:"uk",type_id:"type",content_id:"article"},expires_at:expiry}};
  const form=editKey(key);
  assert.equal(keyPolicy(form).expires_at,expiry);
  assert.equal(validKeyForm({...form,save:false},90,now),true);
  for (const changes of [{locale:""},{type:""},{content:""},{locale:"en"},{type:"other"},{content:"other"}]) assert.equal(validKeyForm({...form,...changes},90,now),false);
  assert.equal(validKeyForm({...form,expires:""},90,now),false);
  assert.equal(validKeyForm({...form,expires:"2026-02-31T12:00"},90,now),false);
  assert.equal(validKeyForm({...form,name:"😀".repeat(80)},90,now),true);
  assert.equal(validKeyForm({...form,name:"😀".repeat(81)},90,now),false);
  const readOnly=editKey({...key,policy:{...key.policy,operations:["article"]}});
  assert.equal(validKeyForm({...readOnly,save:true},90,now),false);
});
