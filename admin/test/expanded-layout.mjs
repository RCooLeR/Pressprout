import assert from "node:assert/strict";
import {mkdir, writeFile} from "node:fs/promises";
import {join} from "node:path";
import {fileURLToPath} from "node:url";

let styles;
// Optional visual inspection of existing mocked/disposable fixture states. The
// normal browser suite neither compiles extra styles nor writes audit artifacts.
export async function auditExpandedLayout(page, name) {
  const directory = process.env.PRESSPROUT_EXPANDED_AUDIT;
  if (!directory) return;
  if (!styles) styles = (async () => {
    const {build} = await import("esbuild");
    const {deskSassPlugin} = await import("../styles.mjs");
    const result = await build({absWorkingDir:fileURLToPath(new URL("../",import.meta.url)),entryPoints:["styles/desk.scss"],
      plugins:[deskSassPlugin()],bundle:true,external:["/admin/*"],write:false});
    return result.outputFiles[0].text;
  })();
  const css = await styles;
  const stylesheet = new URL("/admin/expanded-layout-audit.css?state=" + encodeURIComponent(name),page.url()).href;
  await page.route(stylesheet,route => route.fulfill({contentType:"text/css",body:css}));
  await page.addStyleTag({url:stylesheet});
  await page.evaluate(() => document.body.classList.add("ps-admin"));
  const previous = page.viewportSize();
  const scroll = await page.evaluate(() => ({x:scrollX,y:scrollY}));
  const checks = [];
  await mkdir(directory,{recursive:true});
  const label = name.toLowerCase().replace(/[^a-z0-9]+/g,"-");
  for (const width of [360,768,1440,2400]) {
    await page.setViewportSize({width,height:1000});
    await page.evaluate(() => new Promise(resolve => requestAnimationFrame(() => requestAnimationFrame(resolve))));
    const metrics = await page.evaluate(() => ({viewport:innerWidth,document:document.documentElement.scrollWidth,
      regions:[...document.querySelectorAll(".ps-menus-editor,.ps-menus-columns")].filter(element=>element.checkVisibility()).map(element=>({element:element.className,width:element.clientWidth,content:element.scrollWidth})),
      clipped:[...document.querySelectorAll("main label,main legend,main summary")].filter(element => element.checkVisibility() && element.clientWidth && element.scrollWidth > element.clientWidth + 2).map(element=>element.tagName+"."+element.className)}));
    checks.push({width,...metrics});
    await page.screenshot({path:join(directory,`${label}-${width}.png`),fullPage:true});
    assert.ok(metrics.document <= width + 1,`${name} overflows at ${width}px: ${JSON.stringify(metrics)}`);
    for (const region of metrics.regions) assert.ok(region.content <= region.width + 1,`${name} menu region overflows at ${width}px: ${JSON.stringify(region)}`);
  }
  await writeFile(join(directory,`${label}.json`),JSON.stringify(checks,null,2));
  await page.setViewportSize(previous);
  await page.evaluate(({x,y}) => scrollTo(x,y),scroll);
}
