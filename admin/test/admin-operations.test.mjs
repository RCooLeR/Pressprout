import assert from "node:assert/strict";
import test from "node:test";
import {build} from "esbuild";
import {fileURLToPath} from "node:url";

const {outputFiles}=await build({entryPoints:[fileURLToPath(new URL("../src/features/admin-operations/model.ts",import.meta.url))],bundle:true,format:"esm",write:false});
const {selectableSiteOperations,siteOperationSelectionValid}=await import("data:text/javascript;base64,"+Buffer.from(outputFiles[0].text).toString("base64"));
const ref=(id,semantic_version=1)=>({id,semantic_version});

test("site consent cannot expand a frozen request through a later catalog or changed permission meaning",()=>{
  const requested=[ref("getAnalyticsSummary"),ref("getAnalyticsSettings"),ref("exportAnalytics",2),ref("futureOperation")];
  const eligible=[...requested,ref("setAnalyticsSettings")];
  const catalog={presets:[],operations:eligible.map(operation=>({...operation,eligible:operation.id!=="getAnalyticsSettings",domain:"analytics",effect:"read",scope_kind:"site"}))};
  const allowed=selectableSiteOperations(requested,eligible,catalog);
  assert.deepEqual([...allowed],["getAnalyticsSummary"]);
  assert.equal(siteOperationSelectionValid(["getAnalyticsSummary"],allowed),true);
  for(const selected of [[],["setAnalyticsSettings"],["getAnalyticsSettings"],["exportAnalytics"],["futureOperation"],["getAnalyticsSummary","getAnalyticsSummary"]]) {
    assert.equal(siteOperationSelectionValid(selected,allowed),false);
  }
  assert.equal(selectableSiteOperations(requested,eligible).size,0);
  assert.equal(selectableSiteOperations(requested,[ref("getAnalyticsSummary",2)],catalog).size,0);
  assert.equal(selectableSiteOperations(requested,eligible,{...catalog,operations:catalog.operations.map(operation=>({...operation,scope_kind:"article"}))}).size,0);
});
