import { execFileSync } from "node:child_process";
import { copyFile, mkdir, mkdtemp, readFile, realpath, rm, writeFile } from "node:fs/promises";
import { tmpdir } from "node:os";
import { join, resolve, sep } from "node:path";
import { fileURLToPath } from "node:url";

export const adminRoot = fileURLToPath(new URL("../", import.meta.url));
export function node(args, cwd) {
  return execFileSync(process.execPath, args, {
    cwd,
    encoding: "utf8",
    env: process.env,
    maxBuffer: 8 << 20,
    stdio: ["ignore", "pipe", "pipe"],
  });
}
export function npm(args, cwd) {
  if (!process.env.npm_execpath) {
    throw new Error("Run packed SDK checks through npm run test:sdk or npm run test:browser.");
  }
  return node([process.env.npm_execpath, ...args], cwd);
}
export const exampleOwner = { ID: "commerce.catalog", Version: "0.1.0", Digest: "a".repeat(64) };
export const exampleBackend = {
  api: "pressprout.admin",
  version: 1,
  modules: [{
    package: exampleOwner,
    aggregates: ["commerce.catalog.products"],
    commands: ["save-product", "publish-offer", "withdraw-offer", "purge-product"].map(command => ({id: `commerce.catalog.${command}`, aggregate: "commerce.catalog.products"})),
  }],
};

export async function packedConsumer(t, { backend = exampleBackend, directory } = {}) {
  const dir = directory ?? await mkdtemp(join(tmpdir(), "pressprout-sdk-consumer-"));
  const resolved = await realpath(dir), temporary = await realpath(tmpdir());
  if (!resolved.startsWith(temporary + sep)) throw new Error("SDK consumer must be an isolated temporary directory.");
  if (!directory) {
    t.after(async () => {
      await rm(resolved, { recursive: true, force: true });
    });
  }
  node([join(adminRoot, "build-sdk.mjs")], adminRoot);
  const packed = JSON.parse(
    npm(["pack", join(adminRoot, "sdk-package"), "--json", "--pack-destination", resolved], adminRoot),
  );
  const metadata = Array.isArray(packed) ? packed[0] : Object.values(packed)[0];
  const archive = join(resolved, metadata.filename);
  const core = JSON.parse(await readFile(join(adminRoot, "package.json"), "utf8"));
  const packageJSON = {
    name: "pressprout-desk-consumer",
    version: "0.1.0",
    private: true,
    type: "module",
    dependencies: {
      "pressprout-admin": "file:" + archive.replaceAll("\\", "/"),
      react: core.dependencies.react,
      "react-dom": core.dependencies["react-dom"],
      "@types/react": core.devDependencies["@types/react"],
      typescript: core.devDependencies.typescript,
    },
  };
  await writeFile(join(resolved, "package.json"), JSON.stringify(packageJSON));
  // Reuse pinned registry resolutions, not sibling source or node_modules. This
  // lets the independent npm ci consume only previously cached tarballs offline.
  const lock = JSON.parse(await readFile(join(adminRoot, "package-lock.json"), "utf8"));
  lock.name = packageJSON.name;
  lock.version = packageJSON.version;
  lock.packages[""] = { name: packageJSON.name, version: packageJSON.version, dependencies: packageJSON.dependencies };
  lock.packages["node_modules/pressprout-admin"] = {
    version: metadata.version,
    resolved: packageJSON.dependencies["pressprout-admin"],
    integrity: metadata.integrity,
    dependencies: { esbuild: core.devDependencies.esbuild },
    peerDependencies: { react: core.dependencies.react, "react-dom": core.dependencies["react-dom"] },
  };
  await writeFile(join(resolved, "package-lock.json"), JSON.stringify(lock, null, 2));
  npm(["ci", "--offline", "--ignore-scripts", "--no-audit", "--no-fund"], resolved);
  await copyFile(join(adminRoot, "examples/commerce-desk.tsx"), join(resolved, "commerce.tsx"));
  for (const name of ["commerce-quotes.tsx", "commerce-quotes-values.mjs", "commerce-quotes-values.d.mts", "commerce-orders-values.mjs", "commerce-orders-values.d.mts"]) {
    await copyFile(join(adminRoot, "examples", name), join(resolved, name));
  }
  await copyFile(join(adminRoot, "examples/commerce-values.mjs"), join(resolved, "commerce-values.mjs"));
  await copyFile(join(adminRoot, "examples/commerce-values.d.mts"), join(resolved, "commerce-values.d.mts"));
  for (const name of ["commerce-manifest.mjs", "commerce-manifest.d.mts"]) {
    await copyFile(join(adminRoot, "examples", name), join(resolved, name));
  }
  await writeFile(join(resolved, "modules.json"), JSON.stringify(backend));
  await writeFile(
    join(resolved, "entry.tsx"),
    `
import {mountDesk,AdminWidget} from "pressprout-admin/sdk";
import type {AdminViewProps,ExtensionDefinition,ExtensionSection,TextWidgetProps} from "pressprout-admin/sdk";
import {useEffect,useState} from "react";
import {commerceDeskOptions} from "./commerce";
import backend from "./modules.json";
const base=commerceDeskOptions(backend as Parameters<typeof commerceDeskOptions>[0]);
// An extension may list its views in a top-level section of its own, named by one of the desk's icons.
const section:ExtensionSection={title:{en:"Commerce",ar:"التجارة"},icon:"packages",order:26};
const sectioned:ExtensionDefinition={...base.manifest!.extensions[0],section};
// @ts-expect-error A section icon is a desk icon name, never a URL.
const remoteIcon:ExtensionSection={title:{en:"Commerce"},icon:"https://invalid.example/icon.svg"};
void sectioned;void remoteIcon;
function UnsafeWidget(props:TextWidgetProps){useEffect(()=>props.onChange("changed-without-permission"),[]);return <input id={props.inputId} aria-labelledby={props.labelledBy} value={props.value} readOnly/>;}
function HiddenWidget():never{throw new Error("A hidden widget was mounted");}
function FailedWidget():never{throw new Error("Expected widget render failure");}
function InvalidWidget(props:TextWidgetProps){useEffect(()=>props.reportValidity("Old widget error"),[props.reportValidity]);return <input id={props.inputId} aria-labelledby={props.labelledBy} aria-invalid={props.invalid} value={props.value} readOnly/>;}
function ValidWidget(props:TextWidgetProps){return <input id={props.inputId} aria-labelledby={props.labelledBy} aria-invalid={props.invalid} value={props.value} readOnly/>;}
const Catalog=base.views!["commerce.catalog.product-inspector"];
function CatalogWithProbe(props:AdminViewProps){return <><button type="button" disabled={props.busy} onClick={()=>props.navigate("commerce.catalog.probe")}>Open SDK probe</button><Catalog {...props}/></>;}
function Probe(props:AdminViewProps){
 const [value,setValue]=useState("9007199254740993"),[validityID,setValidityID]=useState("commerce.catalog.probe-invalid"),[explode,setExplode]=useState(false);
 if(explode)throw new Error("Expected view render failure");
 return <>
 <AdminWidget id="commerce.catalog.probe-readonly" kind="text" label="Read only exact value" value={value} readOnly onChange={setValue}/>
 <output aria-label="Unchanged value">{value}</output>
 <AdminWidget id="commerce.catalog.probe-missing" kind="text" label="Missing widget value" value="001.9007199254740993" onChange={setValue}/>
 <AdminWidget id="commerce.catalog.probe-hidden" kind="text" label="Hidden private value" value="private-not-passed" hidden onChange={setValue}/>
 <AdminWidget id="commerce.catalog.probe-failed" kind="text" label="Failed widget exact value" value="opaque-exact-0001" onChange={setValue}/>
 <AdminWidget id={validityID} kind="text" label="Validity message" value="validation-value" onChange={setValue}/>
 <button type="button" onClick={()=>setValidityID("commerce.catalog.probe-valid")}>Switch widget identity</button>
 <button type="button" disabled={props.busy} onClick={()=>{props.draft.replace({text:"timed-draft"});void props.client.read("commerce.catalog.products","21000000-0000-4000-8000-000000000099").catch(()=>{});}}>Start delayed read</button>
 <output aria-label="Work state">{props.busy?"busy":"ready"}</output><output aria-label="Scoped draft">{JSON.stringify(props.draft.value)}</output>
 <button type="button" onClick={()=>{props.setBusy(true);setExplode(true);}}>Fail SDK view</button>
 <button type="button" onClick={()=>props.navigate("commerce.catalog.product-inspector")}>Open catalog</button>
 </>;
}
const extension=base.manifest!.extensions[0];
const manifest={...base.manifest!,extensions:[{...extension,widgets:[...extension.widgets,
 {id:"commerce.catalog.probe-readonly",version:1 as const,kind:"text" as const},
 {id:"commerce.catalog.probe-missing",version:1 as const,kind:"text" as const},
 {id:"commerce.catalog.probe-hidden",version:1 as const,kind:"text" as const},
 {id:"commerce.catalog.probe-failed",version:1 as const,kind:"text" as const},
 {id:"commerce.catalog.probe-invalid",version:1 as const,kind:"text" as const},
 {id:"commerce.catalog.probe-valid",version:1 as const,kind:"text" as const}],views:[...extension.views,
 {id:"commerce.catalog.probe",version:1 as const,title:{en:"An independently bundled catalog inspector with a deliberately long accessible navigation label",ar:"فاحص الكتالوج"},aggregates:["commerce.catalog.products"],commands:[]}]}]};
await mountDesk(document.getElementById("pressprout-admin")!,{...base,manifest,widgets:{...base.widgets,
 "commerce.catalog.probe-readonly":{kind:"text",render:UnsafeWidget},"commerce.catalog.probe-hidden":{kind:"text",render:HiddenWidget},"commerce.catalog.probe-failed":{kind:"text",render:FailedWidget},"commerce.catalog.probe-invalid":{kind:"text",render:InvalidWidget},"commerce.catalog.probe-valid":{kind:"text",render:ValidWidget}},views:{...base.views,"commerce.catalog.product-inspector":CatalogWithProbe,"commerce.catalog.probe":Probe}});
`,
  );
  await writeFile(
    join(resolved, "build.mjs"),
    `
import {buildDesk} from "pressprout-admin/build";
import {commerceManifest} from "./commerce-manifest.mjs";
import {readFile} from "node:fs/promises";
const modules=JSON.parse(await readFile(new URL("./modules.json",import.meta.url),"utf8"));
const manifest=commerceManifest(modules);
manifest.extensions[0].views.push({id:"commerce.catalog.probe",version:1,title:{en:"Probe"},aggregates:["commerce.catalog.products"],commands:[]});
await buildDesk({entry:"entry.tsx",outdir:"web",modules,manifest});
`,
  );
  node([
    join(resolved, "node_modules/typescript/bin/tsc"),
    "--ignoreConfig",
    "--noEmit",
    "--skipLibCheck",
    "--strict",
    "--target",
    "ES2022",
    "--module",
    "ESNext",
    "--moduleResolution",
    "Bundler",
    "--jsx",
    "react-jsx",
    "--resolveJsonModule",
    "entry.tsx",
    "commerce.tsx",
  ], resolved);
  node([join(resolved, "build.mjs")], resolved);
  return { dir: resolved, metadata, backend };
}
