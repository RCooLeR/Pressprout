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
  assert.equal(validKeyForm({...readOnly,history:true},90,now),false);
});

test("revision history is explicit and can be issued without current draft access", async () => {
  const {editKey,keyPolicy,localDateTime,validKeyForm} = await model();
  const now=Date.now();
  const form={...editKey(),name:"History reader",expires:localDateTime(new Date(now+86400000).toISOString())};
  assert.deepEqual(keyPolicy(form).operations,["article"]);
  assert.equal(form.history,false);
  const history={...form,read:false,history:true};
  assert.deepEqual(keyPolicy(history).operations,["history"]);
  assert.equal(validKeyForm(history,90,now),true);
  assert.equal(keyPolicy({...history,save:true}),undefined);
  assert.equal(keyPolicy({...history,history:false}),undefined);
  assert.deepEqual(keyPolicy({...form,history:true,save:true}).operations,["article","history","save"]);
});

test("reducing history access cannot grant draft access or resurrect a removed permission", async () => {
  const {editKey,keyPolicy,validKeyForm} = await model();
  const now=Date.now(),expires_at=new Date(now+86400000).toISOString();
  const historyKey={name:"History reader",policy:{operations:["history"],scope:{content_id:"selected"},expires_at}};
  const form=editKey(historyKey);
  assert.equal(form.read,false);
  assert.equal(form.history,true);
  assert.equal(validKeyForm(form,90,now),true);
  assert.equal(validKeyForm({...form,read:true},90,now),false);
  assert.equal(validKeyForm({...form,save:true},90,now),false);
  const full=editKey({...historyKey,policy:{...historyKey.policy,operations:["article","history","save"]}});
  const reduced={...full,read:false,save:false};
  assert.equal(validKeyForm(reduced,90,now),true);
  assert.deepEqual(keyPolicy(reduced).operations,["history"]);
  assert.equal(validKeyForm({...reduced,history:false},90,now),false);
});

test("site permissions preserve exact selected operations and cannot hide content restrictions", async () => {
  const {editKey,keyPolicy,localDateTime,validKeyForm} = await model();
  const now=Date.now(),expires_at=new Date(now+86400000).toISOString();
  const form={...editKey(),read:false,name:"Reports",expires:localDateTime(expires_at),adminOperations:["getAnalyticsSummary","exportAnalytics"]};
  assert.deepEqual(keyPolicy(form).operations,["getAnalyticsSummary","exportAnalytics"]);
  assert.equal(validKeyForm(form,90,now),true);
  for(const restriction of [{locale:"uk"},{type:"type"},{content:"article"}]) assert.equal(keyPolicy({...form,...restriction}),undefined);
  assert.equal(keyPolicy({...form,adminOperations:["getAnalyticsSummary","getAnalyticsSummary"]}),undefined);
  const original={name:"Reports",policy:{operations:form.adminOperations,scope:{},expires_at},operation_versions:{getAnalyticsSummary:1,exportAnalytics:1}};
  const reduced=editKey(original);
  assert.equal(validKeyForm({...reduced,adminOperations:["getAnalyticsSummary"]},90,now),true);
  assert.equal(validKeyForm({...reduced,adminOperations:["getAnalyticsSummary","setAnalyticsSettings"]},90,now),false);
  assert.equal(validKeyForm({...reduced,adminOperations:[]},90,now),false);
  assert.equal(validKeyForm({...reduced,read:true},90,now),false);
  assert.equal(keyPolicy(reduced).expires_at,expires_at);
  assert.equal(Object.hasOwn(keyPolicy(reduced),"operation_versions"),false);
});

test("translation creation preserves type scope and refuses hidden language or article restrictions", async () => {
  const {editKey,keyPolicy,localDateTime,validKeyForm}=await model();
  const now=Date.now(),expires_at=new Date(now+86400000).toISOString();
  const form={...editKey(),read:false,name:"Translation job",expires:localDateTime(expires_at),type:"type",adminOperations:["createTranslation"]};
  assert.equal(validKeyForm(form,90,now),true);
  assert.deepEqual(keyPolicy(form).operations,["createTranslation"]);
  assert.equal(keyPolicy(form).scope.type_id,"type");
  for(const restriction of [{locale:"uk"},{content:"article"},{locale:"uk",content:"article"}]) {
    assert.equal(keyPolicy({...form,...restriction}),undefined);
  }
  assert.equal(keyPolicy({...form,locale:"uk",adminOperations:["createDraft","createTranslation"]}),undefined);
  assert.equal(validKeyForm({...form,locale:"uk",adminOperations:["createDraft"]},90,now),true);
  const original={name:"Translation job",policy:{operations:["article","createTranslation"],scope:{type_id:"type"},expires_at}};
  const reduction=editKey(original);
  assert.equal(validKeyForm({...reduction,locale:"uk"},90,now),false);
  assert.equal(validKeyForm({...reduction,adminOperations:[],locale:"uk"},90,now),true);
});

test("comment permissions preserve selectors while whole-site settings reject them", async () => {
  const {editKey,keyPolicy,validKeyForm}=await model();
  const now=Date.now(),expires_at=new Date(now+86400000).toISOString();
  const original={name:"Moderator",policy:{operations:["listDiscussion","moderateDiscussion"],scope:{locale:"uk",type_id:"type",content_id:"article"},expires_at}};
  const form=editKey(original);
  assert.equal(form.read,false);
  assert.deepEqual(keyPolicy(form).scope,original.policy.scope);
  assert.equal(validKeyForm(form,90,now),true);
  assert.equal(validKeyForm({...form,adminOperations:["listDiscussion"]},90,now),true);
  for(const changes of [{locale:""},{type:""},{content:""},{locale:"en"},{adminOperations:["listDiscussion","setDiscussionPolicy"]}]) {
    assert.equal(validKeyForm({...form,...changes},90,now),false);
  }
  for(const operation of ["getDiscussionSettings","setDiscussionSettings","getGeneralSettings","setGeneralSettings","getAnalyticsOverview","unknownRetainedOperation"]) {
    assert.equal(keyPolicy({...form,adminOperations:[...form.adminOperations,operation]}),undefined);
  }
});

test("article discovery retains every selected content restriction", async () => {
  const {editKey,keyPolicy,localDateTime,validKeyForm}=await model();
  const now=Date.now(), expires=localDateTime(new Date(now+86400000).toISOString());
  const form={...editKey(),read:false,name:"Discovery",expires,adminOperations:["listArticles"],locale:"uk",type:"type",content:"article"};
  assert.equal(validKeyForm(form,90,now),true);
  assert.deepEqual(keyPolicy(form).operations,["listArticles"]);
  assert.deepEqual(keyPolicy(form).scope,{locale:"uk",type_id:"type",content_id:"article"});
  assert.equal(keyPolicy({...form,adminOperations:["listArticles","getAnalyticsSettings"]}),undefined);
});


test("creation keys retain locale and type restrictions but cannot target an existing article",async()=>{
 const {editKey,keyPolicy,localDateTime,validKeyForm}=await model();
 const now=Date.now(),expires=localDateTime(new Date(now+86400000).toISOString());
 const form={...editKey(),read:false,name:"Creator",expires,adminOperations:["createDraft"],locale:"uk",type:"type"};
 assert.equal(validKeyForm(form,90,now),true);
 assert.deepEqual(keyPolicy(form).operations,["createDraft"]);
 assert.deepEqual(keyPolicy(form).scope,{locale:"uk",type_id:"type",content_id:undefined});
 assert.equal(keyPolicy({...form,content:"existing-article"}),undefined);
 assert.equal(keyPolicy({...form,adminOperations:["createDraft","listArticles"],content:"existing-article"}),undefined);
 assert.equal(validKeyForm({...form,content:"existing-article"},90,now),false);
});


test("taxonomy keys allow a locale but reject article and type selectors",async()=>{
  const {editKey,keyPolicy,localDateTime,validKeyForm}=await model();
  const now=Date.now(), expires=localDateTime(new Date(now+86400000).toISOString());
  const form={...editKey(),read:false,name:"Taxonomy",expires,adminOperations:["listTaxonomyTerms"],locale:"uk"};
  assert.equal(validKeyForm(form,90,now),true);
  assert.deepEqual(keyPolicy(form).operations,["listTaxonomyTerms"]);
  assert.equal(keyPolicy({...form,type:"type"}),undefined);
  assert.equal(keyPolicy({...form,content:"article"}),undefined);
});

test("form receipt keys allow locale and type restrictions but reject article restrictions",async()=>{
 const {keyPolicy,editKey}=await model();
 const form={...editKey(),read:false,adminOperations:["listFormSubmissions","getFormSubmission","createDraftFromFormSubmission"],locale:"en",type:"7e2ed2f7-2929-4f83-a91d-b29c09ab26d4",expires:"2026-12-10T12:00"};
 assert.deepEqual(keyPolicy(form)?.scope,{locale:"en",type_id:form.type,content_id:undefined});
 assert.equal(keyPolicy({...form,content:"2c56942b-df36-4211-ae68-64a5bfdb4d91"}),undefined);
});
