import assert from "node:assert/strict";
import test from "node:test";
import {fileURLToPath} from "node:url";
import {build} from "esbuild";
import {chromium} from "playwright";
import {deskSassPlugin} from "../styles.mjs";
import {auditExpandedLayout} from "./expanded-layout.mjs";

test("publication deliveries preserve readable columns in a keyboard scroll region", async () => {
  const admin = fileURLToPath(new URL("../", import.meta.url));
  const [script, styles] = await Promise.all([
    build({stdin:{contents:'import {createRoot} from "react-dom/client"; import {PublicationEvents} from "./publication-events"; createRoot(document.getElementById("root")).render(<main><PublicationEvents /></main>);',resolveDir:admin + "src",loader:"tsx"},bundle:true,write:false,jsx:"automatic"}),
    build({absWorkingDir:admin,entryPoints:["styles/desk.scss"],plugins:[deskSassPlugin()],bundle:true,write:false,external:["/admin/*"]}),
  ]);
  const id = "019ac000-0000-7000-8000-000000000001";
  const browser = await chromium.launch({channel:process.env.PRESSPROUT_BROWSER_CHANNEL ?? "chrome"});
  try {
    const page = await browser.newPage();
    await page.route("http://publication.localhost/**", route => {
      const path = new URL(route.request().url()).pathname;
      if (path === "/") return route.fulfill({contentType:"text/html",body:'<link rel="stylesheet" href="/style.css"><body class="ps-admin"><div id="root"></div><script src="/bundle.js"></script>'});
      if (path === "/style.css") return route.fulfill({contentType:"text/css",body:styles.outputFiles[0].text});
      if (path === "/bundle.js") return route.fulfill({contentType:"text/javascript",body:script.outputFiles[0].text});
      return route.fulfill({json:{event_id:id,event_name:"content.published",content_id:id,revision:2,publication_generation:3,occurred_at:"2026-01-01T12:00:00Z",deliveries:[{consumer:"worker-delivery",state:"failed",attempts:5,available_at:"2026-01-01T12:00:00Z",failure_reason:"handler_error"}]}});
    });
    await page.goto("http://publication.localhost/?publication_event=" + id);
    const region = page.getByRole("region",{name:"Worker deliveries",exact:true});
    await region.waitFor();
    for (const width of [360,768,1440,2400]) {
      await page.setViewportSize({width,height:1000});
      const dimensions = await region.evaluate(element => ({width:element.clientWidth,content:element.scrollWidth,table:element.querySelector("table").getBoundingClientRect().width,page:document.documentElement.scrollWidth}));
      assert.ok(dimensions.page <= width + 1);
      assert.ok(dimensions.table >= 640);
      if (width === 360) {
        assert.ok(dimensions.content > dimensions.width);
        await region.focus();
        await page.keyboard.press("End");
        assert.equal(await region.evaluate(element => element === document.activeElement),true);
      }
    }
    await auditExpandedLayout(page,"Diagnostics readable worker delivery columns");
  } finally {
    await browser.close();
  }
});
