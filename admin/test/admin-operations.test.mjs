import assert from "node:assert/strict";
import test from "node:test";
import {build} from "esbuild";
import {fileURLToPath} from "node:url";
import {operationCatalog} from "./operation-fixture.mjs";

const {outputFiles}=await build({entryPoints:[fileURLToPath(new URL("../src/features/admin-operations/model.ts",import.meta.url))],bundle:true,format:"esm",write:false});
const {selectableAdminOperations,adminOperationSelectionValid}=await import("data:text/javascript;base64,"+Buffer.from(outputFiles[0].text).toString("base64"));
const ref=(id,semantic_version=1)=>({id,semantic_version});

test("site consent cannot expand a frozen request through a later catalog or changed permission meaning",()=>{
  const requested=[ref("getAnalyticsSummary"),ref("getAnalyticsSettings"),ref("exportAnalytics",2),ref("futureOperation")];
  const eligible=[...requested,ref("setAnalyticsSettings")];
  const catalog={presets:[],operations:eligible.map(operation=>({...operation,eligible:operation.id!=="getAnalyticsSettings",domain:"analytics",effect:"read",scope_kind:"site",binding_kind:"per_call"}))};
  const allowed=selectableAdminOperations(requested,eligible,catalog);
  assert.deepEqual([...allowed],["getAnalyticsSummary"]);
  assert.equal(adminOperationSelectionValid(["getAnalyticsSummary"],allowed),true);
  for(const selected of [[],["setAnalyticsSettings"],["getAnalyticsSettings"],["exportAnalytics"],["futureOperation"],["getAnalyticsSummary","getAnalyticsSummary"]]) {
    assert.equal(adminOperationSelectionValid(selected,allowed),false);
  }
  assert.equal(selectableAdminOperations(requested,eligible).size,0);
  assert.equal(selectableAdminOperations(requested,[ref("getAnalyticsSummary",2)],catalog).size,0);
  assert.equal(selectableAdminOperations(requested,eligible,{...catalog,operations:catalog.operations.map(operation=>({...operation,scope_kind:"article"}))}).size,0);
});

test("content targets use per-call consent without inheriting a selected article grant",()=>{
  const requested=[ref("listDiscussion"),ref("moderateDiscussion"),ref("article")];
  const catalog={presets:[],operations:requested.map(operation=>({...operation,eligible:true,domain:"discussion",effect:"read",scope_kind:"article",binding_kind:operation.id==="article"?"selected_article":"per_call"}))};
  assert.deepEqual([...selectableAdminOperations(requested,requested,catalog)],["listDiscussion","moderateDiscussion"]);
  for(const change of [{scope_kind:"site"},{binding_kind:"selected_article"},{semantic_version:2},{eligible:false}]) {
    assert.equal(selectableAdminOperations(requested,requested,{...catalog,operations:catalog.operations.map(operation=>({...operation,...change}))}).size,0);
  }
});

test("editorial collection consent requires its exact current scope and does not imply article access",()=>{
  const requested=[ref("listArticles"),ref("listArticleFilters"),ref("article")];
  const catalog={presets:[],operations:requested.map(operation=>({...operation,eligible:true,domain:"content",effect:"read",scope_kind:operation.id==="article"?"article":"editorial",binding_kind:operation.id==="article"?"selected_article":"per_call"}))};
  assert.deepEqual([...selectableAdminOperations(requested,requested,catalog)],["listArticles","listArticleFilters"]);
  for(const change of [{scope_kind:"site"},{scope_kind:"article"},{binding_kind:"selected_article"},{domain:"analytics"},{semantic_version:2},{eligible:false}]) {
    assert.equal(selectableAdminOperations(requested,requested,{...catalog,operations:catalog.operations.map(operation=>({...operation,...change}))}).size,0);
  }
});


test("navigation consent keeps independent exact site read and write permissions",()=>{
 const requested=[ref("listNavigationMenus"),ref("getNavigationMenu"),ref("saveNavigationMenu"),ref("getNavigationLocations"),ref("assignNavigationLocations"),ref("deleteNavigationMenu")];
 const catalog={presets:[],operations:requested.map(operation=>({...operation,eligible:true,domain:"navigation",effect:["saveNavigationMenu","assignNavigationLocations","deleteNavigationMenu"].includes(operation.id)?"write":"read",scope_kind:"site",binding_kind:"per_call"}))};
 assert.deepEqual([...selectableAdminOperations(requested,requested,catalog)],requested.map(operation=>operation.id));
 for(const id of requested.map(operation=>operation.id)) assert.deepEqual([...selectableAdminOperations([ref(id)],[ref(id)],catalog)],[id]);
 for(const change of [{scope_kind:"article"},{scope_kind:"editorial"},{binding_kind:"selected_article"},{semantic_version:2},{eligible:false}]) {
  assert.equal(selectableAdminOperations(requested,requested,{...catalog,operations:catalog.operations.map(operation=>({...operation,...change}))}).size,0);
 }
});


test("draft creation is independent editorial consent and never inherits a selected article grant",()=>{
 const requested=[ref("createDraft"),ref("article"),ref("save")];
 const catalog={presets:[],operations:requested.map(operation=>({...operation,eligible:true,domain:"content",effect:"write",scope_kind:operation.id==="createDraft"?"editorial":"article",binding_kind:operation.id==="createDraft"?"per_call":"selected_article"}))};
 assert.deepEqual([...selectableAdminOperations(requested,requested,catalog)],["createDraft"]);
 for(const change of [{scope_kind:"article"},{scope_kind:"site"},{domain:"analytics"},{binding_kind:"selected_article"},{semantic_version:2},{eligible:false}]) {
  assert.equal(selectableAdminOperations(requested,requested,{...catalog,operations:catalog.operations.map(operation=>({...operation,...change}))}).size,0);
 }
});


test("schema consent keeps native read and edit-dependent discovery separate",()=>{
  const requested=[ref("listTypes"),ref("typeSchema"),ref("listEditorialModuleFields"),ref("article")];
  const definitions=requested.map(operation=>({...operation,eligible:true,
    domain:operation.id==="listEditorialModuleFields"?"modules":operation.id==="article"?"content":"schemas",
    effect:"read",scope_kind:operation.id==="article"?"article":"editorial",
    binding_kind:operation.id==="article"?"selected_article":"per_call"}));
  const catalog={presets:[],operations:definitions};
  assert.deepEqual([...selectableAdminOperations(requested,requested,catalog)],["listTypes","typeSchema","listEditorialModuleFields"]);
  assert.deepEqual([...selectableAdminOperations(requested,requested.slice(0,2),catalog)],["listTypes","typeSchema"]);
  for(const change of [{scope_kind:"site"},{scope_kind:"article"},{binding_kind:"selected_article"},{domain:"content"},{semantic_version:2},{eligible:false}]) {
    assert.equal(selectableAdminOperations(requested,requested,{...catalog,operations:definitions.map(operation=>({...operation,...change}))}).size,0);
  }
});


test("translation discovery is an independent per-call article permission",()=>{
  const requested=[ref("listTranslations"),ref("article")];
  const catalog={presets:[],operations:requested.map(operation=>({...operation,eligible:true,domain:"content",effect:"read",scope_kind:"article",binding_kind:operation.id==="article"?"selected_article":"per_call"}))};
  assert.deepEqual([...selectableAdminOperations(requested,requested,catalog)],["listTranslations"]);
  for(const change of [{scope_kind:"site"},{scope_kind:"editorial"},{binding_kind:"selected_article"},{domain:"discussion"},{semantic_version:2},{eligible:false}]) {
    assert.equal(selectableAdminOperations(requested,requested,{...catalog,operations:catalog.operations.map(operation=>({...operation,...change}))}).size,0);
  }
});

test("translation creation requires its exact editorial consent without inheriting reads or history",()=>{
  const requested=[ref("createTranslation"),ref("createDraft"),ref("article"),ref("history")];
  const catalog={presets:[],operations:requested.map(operation=>({...operation,eligible:true,domain:"content",
    effect:["createTranslation","createDraft"].includes(operation.id)?"write":"read",
    scope_kind:["article","history"].includes(operation.id)?"article":"editorial",
    binding_kind:["article","history"].includes(operation.id)?"selected_article":"per_call"}))};
  assert.deepEqual([...selectableAdminOperations([ref("createTranslation")],requested,catalog)],["createTranslation"]);
  assert.deepEqual([...selectableAdminOperations([ref("createDraft")],requested,catalog)],["createDraft"]);
  for(const change of [{scope_kind:"article"},{scope_kind:"site"},{domain:"schemas"},{binding_kind:"selected_article"},{semantic_version:2},{eligible:false}]) {
    assert.equal(selectableAdminOperations([ref("createTranslation")],requested,{...catalog,operations:catalog.operations.map(operation=>({...operation,...change}))}).size,0);
  }
});


test("publication consent requires separate exact per-call permissions",()=>{
  const requested=[ref("publish"),ref("unpublish"),ref("article"),ref("save")];
  const catalog={presets:[],operations:requested.map(operation=>({...operation,eligible:true,domain:"content",effect:"write",scope_kind:"article",binding_kind:["article","save"].includes(operation.id)?"selected_article":"per_call"}))};
  assert.deepEqual([...selectableAdminOperations(requested,requested,catalog)],["publish","unpublish"]);
  assert.deepEqual([...selectableAdminOperations(requested,requested.slice(0,1),catalog)],["publish"]);
  for(const change of [{scope_kind:"site"},{scope_kind:"editorial"},{binding_kind:"selected_article"},{domain:"discussion"},{semantic_version:2},{eligible:false}]) {
    assert.equal(selectableAdminOperations(requested,requested,{...catalog,operations:catalog.operations.map(operation=>({...operation,...change}))}).size,0);
  }
});


test("scheduling consent preserves separate current read and write article permissions",()=>{
  const requested=[ref("getSchedule"),ref("schedule"),ref("cancelSchedule"),ref("publish"),ref("article")];
  const catalog={presets:[],operations:requested.map(operation=>({...operation,eligible:true,domain:"content",effect:["getSchedule","article"].includes(operation.id)?"read":"write",scope_kind:"article",binding_kind:operation.id==="article"?"selected_article":"per_call"}))};
  assert.deepEqual([...selectableAdminOperations(requested,requested,catalog)],["getSchedule","schedule","cancelSchedule","publish"]);
  assert.deepEqual([...selectableAdminOperations([ref("schedule")],requested,catalog)],["schedule"]);
  for(const change of [{scope_kind:"site"},{scope_kind:"editorial"},{binding_kind:"selected_article"},{domain:"discussion"},{semantic_version:2},{eligible:false}]) {
    assert.equal(selectableAdminOperations(requested,requested,{...catalog,operations:catalog.operations.map(operation=>({...operation,...change}))}).size,0);
  }
});

test("SEO read consent keeps editorial, article and site authority distinct",()=>{
  const requested=[ref("listEditorialSEODrafts"),ref("getSEOOverview"),ref("getArticleSEOFocus"),ref("getSiteSEOSettings")];
  const catalog={presets:[],operations:requested.map(operation=>({...operation,eligible:true,domain:"seo",effect:"read",scope_kind:operation.id==="getSiteSEOSettings"?"site":operation.id==="getArticleSEOFocus"?"article":"editorial",binding_kind:"per_call"}))};
  assert.deepEqual([...selectableAdminOperations(requested,requested,catalog)],requested.map(operation=>operation.id));
  for(const operation of catalog.operations) {
    assert.deepEqual([...selectableAdminOperations([ref(operation.id)],requested,catalog)],[operation.id]);
    const changes=[... ["site","article","editorial"].filter(scope=>scope!==operation.scope_kind).map(scope_kind=>({scope_kind})),{binding_kind:"selected_article"},{domain:"content"},{semantic_version:2},{eligible:false}];
    for(const change of changes) {
      assert.equal(selectableAdminOperations([ref(operation.id)],requested,{presets:[],operations:[{...operation,...change}]}).size,0);
    }
  }
});


test("article review consent requires exact permissions and does not imply publication",()=>{
  const requested=[ref("listArticleEditorialReviews"),ref("listEligibleEditorialReviewers"),ref("requestEditorialReview"),ref("decideEditorialReview")];
  const catalog={presets:[],operations:requested.map(operation=>({...operation,eligible:true,domain:"reviews",effect:["requestEditorialReview","decideEditorialReview"].includes(operation.id)?"write":"read",scope_kind:"article",binding_kind:"per_call"}))};
  assert.deepEqual([...selectableAdminOperations(requested,requested,catalog)],requested.map(operation=>operation.id));
  assert.deepEqual([...selectableAdminOperations([ref("requestEditorialReview")],requested,catalog)],["requestEditorialReview"]);
  assert.equal(selectableAdminOperations([ref("publish")],requested,catalog).size,0);
  for(const change of [{scope_kind:"site"},{scope_kind:"editorial"},{binding_kind:"selected_article"},{domain:"content"},{semantic_version:2},{eligible:false}]) {
    assert.equal(selectableAdminOperations(requested,requested,{...catalog,operations:catalog.operations.map(operation=>({...operation,...change}))}).size,0);
  }
});


test("SEO writes require exact independent consent and preserve native scope",()=>{
  const writes=[ref("saveEditorialSEO"),ref("setArticleSEOFocus"),ref("setSiteSEOSettings")];
  const reads=[ref("getArticleSEOFocus"),ref("getSiteSEOSettings")];
  const requested=[...writes,...reads,ref("publish")];
  const catalog={presets:[],operations:requested.map(operation=>({...operation,eligible:true,domain:operation.id==="publish"?"content":"seo",effect:writes.some(write=>write.id===operation.id)||operation.id==="publish"?"write":"read",scope_kind:operation.id.includes("SiteSEO")?"site":"article",binding_kind:"per_call"}))};
  assert.deepEqual([...selectableAdminOperations(reads,requested,catalog)],reads.map(operation=>operation.id));
  for(const operation of catalog.operations.filter(operation=>writes.some(write=>write.id===operation.id))) {
    assert.deepEqual([...selectableAdminOperations([ref(operation.id)],requested,catalog)],[operation.id]);
    const changes=[... ["site","article","editorial"].filter(scope=>scope!==operation.scope_kind).map(scope_kind=>({scope_kind})),{binding_kind:"selected_article"},{domain:"content"},{semantic_version:2},{eligible:false}];
    for(const change of changes) assert.equal(selectableAdminOperations([ref(operation.id)],requested,{presets:[],operations:[{...operation,...change}]}).size,0);
  }
});

test("review queue and comment permissions retain exact independent scopes",()=>{
  const requested=[ref("listEditorialReviews"),ref("listEditorialReviewComments"),ref("appendEditorialReviewComment")];
  const catalog={presets:[],operations:requested.map(operation=>({...operation,eligible:true,domain:"reviews",effect:operation.id==="appendEditorialReviewComment"?"write":"read",scope_kind:operation.id==="listEditorialReviews"?"editorial":"article",binding_kind:"per_call"}))};
  for(const operation of catalog.operations) {
    assert.deepEqual([...selectableAdminOperations([ref(operation.id)],requested,catalog)],[operation.id]);
    const changes=[... ["site","article","editorial"].filter(scope=>scope!==operation.scope_kind).map(scope_kind=>({scope_kind})),{binding_kind:"selected_article"},{domain:"discussion"},{semantic_version:2},{eligible:false}];
    for(const change of changes) assert.equal(selectableAdminOperations([ref(operation.id)],requested,{presets:[],operations:[{...operation,...change}]}).size,0);
  }
});

test("trash and restore keep independent exact article consent without purge or publish grants",()=>{
 const requested=[ref("trashArticle"),ref("restoreTrashedArticle"),ref("publish"),ref("article")];
 const catalog=operationCatalog(requested.map(x=>x.id));
 assert.deepEqual([...selectableAdminOperations(requested,requested,catalog)],["trashArticle","restoreTrashedArticle","publish"]);
 assert.deepEqual([...selectableAdminOperations([ref("trashArticle")],requested,catalog)],["trashArticle"]);
 for(const id of ["trashArticle","restoreTrashedArticle"]){
 const malformed=structuredClone(catalog);malformed.operations.find(x=>x.id===id).domain="settings";
 assert.equal(selectableAdminOperations([ref(id)],requested,malformed).size,0);
 const wrongScope=structuredClone(catalog);wrongScope.operations.find(x=>x.id===id).scope_kind="site";
 assert.equal(selectableAdminOperations([ref(id)],requested,wrongScope).size,0);
 }
});


test("retained revision restoration is independent exact article consent",()=>{
 const requested=[ref("restoreRevision"),ref("history"),ref("save"),ref("restoreTrashedArticle")];
 const catalog=operationCatalog(requested.map(x=>x.id));
 assert.deepEqual([...selectableAdminOperations([ref("restoreRevision")],requested,catalog)],["restoreRevision"]);
 assert.equal(selectableAdminOperations([ref("history"),ref("save")],[ref("restoreRevision")],catalog).size,0);
 for(const change of [{scope_kind:"site"},{scope_kind:"editorial"},{domain:"settings"},{binding_kind:"selected_article"},{semantic_version:2},{eligible:false}]) {
  const altered=structuredClone(catalog);Object.assign(altered.operations.find(x=>x.id==="restoreRevision"),change);
  assert.equal(selectableAdminOperations([ref("restoreRevision")],requested,altered).size,0);
 }
});


test("consent settings and histories require separate exact site permissions",()=>{
 const requested=[ref("getConsentSettings"),ref("setConsentSettings"),ref("getConsentPolicies"),ref("getConsentReceipts")];
 const catalog=operationCatalog(requested.map(item=>item.id));
 assert.deepEqual([...selectableAdminOperations(requested,requested,catalog)],requested.map(item=>item.id));
 for(const op of requested) assert.deepEqual([...selectableAdminOperations([op],[op],catalog)],[op.id]);
});


test("taxonomy writes require separate site-wide consent",()=>{
 const requested=[ref("createTaxonomyTerm"),ref("updateTaxonomyTerm"),ref("deleteTaxonomyTerm")];
 const catalog=operationCatalog(requested.map(item=>item.id));
 assert.deepEqual([...selectableAdminOperations(requested,requested,catalog)],requested.map(item=>item.id));
 for(const id of requested.map(item=>item.id)) assert.deepEqual([...selectableAdminOperations([ref(id)],[ref(id)],catalog)],[id]);
 for(const change of [{scope_kind:"article"},{scope_kind:"editorial"},{domain:"content"},{binding_kind:"selected_article"},{semantic_version:2},{eligible:false}]) {
  assert.equal(selectableAdminOperations(requested,requested,{...catalog,operations:catalog.operations.map(operation=>({...operation,...change}))}).size,0);
 }
});

test("measurement grants remain independent and require site scope",()=>{
 const requested=[ref("getMeasurementSettings")];
 const catalog=operationCatalog(["getMeasurementSettings","setMeasurementSettings"]);
 assert.deepEqual([...selectableAdminOperations(requested,catalog.operations,catalog)],["getMeasurementSettings"]);
 for(const change of [{scope_kind:"article"},{binding_kind:"selected_article"},{semantic_version:2},{eligible:false}]){
  assert.equal(selectableAdminOperations(requested,catalog.operations,{...catalog,operations:catalog.operations.map(item=>({...item,...change}))}).size,0);
 }
 assert.equal(adminOperationSelectionValid(["setMeasurementSettings"],new Set(["getMeasurementSettings"])),false);
});

test("media metadata reads require exact independent site grants",()=>{
 const ids=["getMediaTexts","listMediaMonths","getImageDescription","getMediaRights","listMediaRightsHistory"];
 const requested=ids.map(id=>ref(id)),catalog=operationCatalog(ids);
 for(const operation of requested) assert.deepEqual([...selectableAdminOperations([operation],requested,catalog)],[operation.id]);
 assert.equal(selectableAdminOperations([ref("listMedia")],requested,catalog).size,0);
 for(const change of [{scope_kind:"article"},{scope_kind:"editorial"},{domain:"content"},{effect:"write"},{binding_kind:"selected_article"},{semantic_version:2},{eligible:false}]) {
  const altered=structuredClone(catalog);altered.operations.forEach(operation=>Object.assign(operation,change));
  assert.equal(selectableAdminOperations(requested,requested,altered).size,0);
 }
});

test("media metadata writes retain separate exact site consent",()=>{
 const requested=[ref("setImageDescription"),ref("saveMediaRights")];const catalog=operationCatalog(requested.map(x=>x.id));
 assert.deepEqual([...selectableAdminOperations(requested,requested,catalog)],requested.map(x=>x.id));
 for(const op of requested)assert.deepEqual([...selectableAdminOperations([op],requested,catalog)],[op.id]);
 for(const change of [{scope_kind:"media"},{scope_kind:"article"},{domain:"settings"},{binding_kind:"selected_article"},{semantic_version:2},{eligible:false}])assert.equal(selectableAdminOperations(requested,requested,{...catalog,operations:catalog.operations.map(x=>({...x,...change}))}).size,0);
});

test("form receipt review uses independent editorial grants",()=>{
 const requested=[ref("listFormSubmissions"),ref("getFormSubmission")],catalog=operationCatalog(requested.map(x=>x.id));
 for(const op of requested) assert.deepEqual([...selectableAdminOperations([op],requested,catalog)],[op.id]);
 for(const change of [{scope_kind:"site"},{scope_kind:"article"},{domain:"content"},{effect:"write"},{binding_kind:"selected_article"},{semantic_version:2},{eligible:false}]) {
  const altered=structuredClone(catalog);altered.operations.forEach(operation=>Object.assign(operation,change));
  assert.equal(selectableAdminOperations(requested,requested,altered).size,0);
 }
});

test("media text write requires its exact site grant",()=>{
 const requested=[ref("setMediaTexts")],catalog=operationCatalog(["setMediaTexts","setImageDescription"]);
 assert.deepEqual([...selectableAdminOperations(requested,requested,catalog)],["setMediaTexts"]);
 for(const change of [{scope_kind:"article"},{scope_kind:"editorial"},{domain:"content"},{binding_kind:"selected_article"},{semantic_version:2},{eligible:false}]) {
  const altered=structuredClone(catalog);Object.assign(altered.operations[0],change);
  assert.equal(selectableAdminOperations(requested,requested,altered).size,0);
 }
});

test("form promotion consent cannot be presented as a receipt read",()=>{
 const id="createDraftFromFormSubmission", requested=[ref(id)], catalog=operationCatalog([id,"getFormSubmission"]);
 assert.deepEqual([...selectableAdminOperations(requested,catalog.operations,catalog)],[id]);
 assert.equal(selectableAdminOperations([ref("getFormSubmission")],requested,catalog).size,0);
 for(const change of [{effect:"read"},{scope_kind:"site"},{scope_kind:"article"},{domain:"content"},{binding_kind:"selected_article"},{semantic_version:2},{eligible:false}]) {
  const altered=structuredClone(catalog);altered.operations.forEach(operation=>Object.assign(operation,change));
  assert.equal(selectableAdminOperations(requested,requested,altered).size,0);
 }
});

test("layout discovery is an independent editorial read",()=>{
 const requested=[ref("listLayouts")],catalog=operationCatalog(["listLayouts","listTypes"]);
 assert.deepEqual([...selectableAdminOperations(requested,requested,catalog)],["listLayouts"]);
 for(const change of [{scope_kind:"site"},{scope_kind:"article"},{domain:"media"},{binding_kind:"selected_article"},{semantic_version:2},{eligible:false}]) {
  const altered=structuredClone(catalog);Object.assign(altered.operations[0],change);
  assert.equal(selectableAdminOperations(requested,requested,altered).size,0);
 }
});

test("role discovery uses independent site read grants",()=>{
 const requested=[ref("listGrantCapabilities"),ref("listManagedUserRoles")],catalog=operationCatalog(requested.map(x=>x.id));
 for(const operation of requested) assert.deepEqual([...selectableAdminOperations([operation],requested,catalog)],[operation.id]);
 for(const change of [{scope_kind:"article"},{scope_kind:"editorial"},{domain:"content"},{effect:"write"},{binding_kind:"selected_article"},{semantic_version:2},{eligible:false}]) {
  const altered=structuredClone(catalog);altered.operations.forEach(operation=>Object.assign(operation,change));
  assert.equal(selectableAdminOperations(requested,requested,altered).size,0);
 }
});

test("custom role writes use separate site operator grants",()=>{
 const requested=[ref("createManagedUserRole"),ref("updateManagedUserRole"),ref("deleteManagedUserRole")], catalog=operationCatalog(requested.map(x=>x.id));
 for(const operation of requested) assert.deepEqual([...selectableAdminOperations([operation],requested,catalog)],[operation.id]);
 for(const change of [{scope_kind:"article"},{domain:"content"},{effect:"read"},{binding_kind:"selected_article"},{semantic_version:2},{eligible:false}]) {
  const altered=structuredClone(catalog);altered.operations.forEach(operation=>Object.assign(operation,change));
  assert.equal(selectableAdminOperations(requested,requested,altered).size,0);
 }
});

test("taxonomy inspections require separate site read grants",()=>{
 const requested=[ref("taxonomyTermUsage"),ref("listTaxonomyTranslations"),ref("listTaxonomyAliases")],catalog=operationCatalog(requested.map(x=>x.id));
 for(const operation of requested) assert.deepEqual([...selectableAdminOperations([operation],requested,catalog)],[operation.id]);
 for(const change of [{scope_kind:"article"},{scope_kind:"editorial"},{domain:"content"},{effect:"write"},{binding_kind:"selected_article"},{semantic_version:2},{eligible:false}]) {
  const altered=structuredClone(catalog);altered.operations.forEach(operation=>Object.assign(operation,change));
  assert.equal(selectableAdminOperations(requested,requested,altered).size,0);
 }
});

test("media selection reads use separate site grants",()=>{
 const requested=[ref("listMediaSelections"),ref("mediaSelectionSummaries")],catalog=operationCatalog(requested.map(x=>x.id));
 for(const operation of requested) assert.deepEqual([...selectableAdminOperations([operation],requested,catalog)],[operation.id]);
 for(const change of [{scope_kind:"article"},{domain:"content"},{effect:"write"},{binding_kind:"selected_article"},{semantic_version:2},{eligible:false}]) {const altered=structuredClone(catalog);altered.operations.forEach(operation=>Object.assign(operation,change));assert.equal(selectableAdminOperations(requested,requested,altered).size,0)}
});

test("redirect inventories require independent site read consent",()=>{
 const requested=[ref("listSiteRedirects"),ref("listPrefixRedirects")],catalog=operationCatalog(requested.map(x=>x.id));
 for(const operation of requested) assert.deepEqual([...selectableAdminOperations([operation],requested,catalog)],[operation.id]);
 for(const change of [{scope_kind:"article"},{scope_kind:"editorial"},{domain:"content"},{effect:"write"},{binding_kind:"selected_article"},{semantic_version:2},{eligible:false}]) {const altered=structuredClone(catalog);altered.operations.forEach(operation=>Object.assign(operation,change));assert.equal(selectableAdminOperations(requested,requested,altered).size,0)}
});

test("managed account reads use separate site operator grants",()=>{
 const requested=[ref("listManagedUsers"),ref("countManagedUsers"),ref("getManagedUser")],catalog=operationCatalog(requested.map(x=>x.id));
 for(const operation of requested) assert.deepEqual([...selectableAdminOperations([operation],requested,catalog)],[operation.id]);
 for(const change of [{scope_kind:"article"},{domain:"content"},{effect:"write"},{binding_kind:"selected_article"},{semantic_version:2},{eligible:false}]) {const altered=structuredClone(catalog);altered.operations.forEach(operation=>Object.assign(operation,change));assert.equal(selectableAdminOperations(requested,requested,altered).size,0)}
});

test("operational reports require separate site read grants",()=>{
 const requested=[ref("getSiteHealth"),ref("getCrawlerReadiness")],catalog=operationCatalog(requested.map(x=>x.id));
 for(const operation of requested) assert.deepEqual([...selectableAdminOperations([operation],requested,catalog)],[operation.id]);
 for(const change of [{scope_kind:"article"},{scope_kind:"editorial"},{domain:"content"},{effect:"write"},{binding_kind:"selected_article"},{semantic_version:2},{eligible:false}]) {const altered=structuredClone(catalog);altered.operations.forEach(operation=>Object.assign(operation,change));assert.equal(selectableAdminOperations(requested,requested,altered).size,0)}
});

test("account audit reads use separate site operator grants",()=>{
 const requested=[ref("listAccountActivity"),ref("listManagedUserGrantHistory")],catalog=operationCatalog(requested.map(x=>x.id));
 for(const operation of requested) assert.deepEqual([...selectableAdminOperations([operation],requested,catalog)],[operation.id]);
 for(const change of [{scope_kind:"article"},{domain:"content"},{effect:"write"},{binding_kind:"selected_article"},{semantic_version:2},{eligible:false}]) {const altered=structuredClone(catalog);altered.operations.forEach(operation=>Object.assign(operation,change));assert.equal(selectableAdminOperations(requested,requested,altered).size,0)}
});

test("private schema reads require independent operator site grants",()=>{
 const requested=[ref("getTypeSettings"),ref("getFieldGroup")],catalog=operationCatalog(requested.map(x=>x.id));
 for(const operation of requested) assert.deepEqual([...selectableAdminOperations([operation],requested,catalog)],[operation.id]);
 for(const change of [{scope_kind:"article"},{scope_kind:"editorial"},{domain:"content"},{effect:"write"},{binding_kind:"selected_article"},{semantic_version:2},{eligible:false}]) {const altered=structuredClone(catalog);altered.operations.forEach(operation=>Object.assign(operation,change));assert.equal(selectableAdminOperations(requested,requested,altered).size,0)}
});
