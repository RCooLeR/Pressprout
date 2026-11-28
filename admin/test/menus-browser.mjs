import {auditExpandedLayout} from "./expanded-layout.mjs";
import assert from "node:assert/strict";
import test from "node:test";
import {fileURLToPath} from "node:url";
import {build} from "esbuild";
import {deskSassPlugin} from "../styles.mjs";
import {chromium} from "playwright";

test("menus support drag ordering and nesting, keyboard moves and persisted additions", {timeout:60000}, async () => {
  const {outputFiles} = await build({stdin:{contents:'import {createRoot} from "react-dom/client"; import {Navigation} from "./navigation"; import {DeskLanguageProvider} from "./desk-language"; createRoot(document.getElementById("root")).render(<DeskLanguageProvider><Navigation onDirty={() => {}} /></DeskLanguageProvider>);', resolveDir:fileURLToPath(new URL("../src", import.meta.url)), loader:"tsx"}, bundle:true, platform:"browser", format:"esm", write:false, jsx:"automatic"});
  const {outputFiles:styles} = await build({absWorkingDir:fileURLToPath(new URL("../", import.meta.url)),entryPoints:["styles/desk.scss"],plugins:[deskSassPlugin()],
    bundle:true,write:false,external:["/admin/*"]});
  const css = styles[0].text;
  let stored = {locale:"en",key:"primary",version:1,entries:[{label:"Home",url:"/"},{label:"About",url:"/about"},{label:"Contact",url:"/contact"}]};
  let created = {locale:"en",key:"secondary",version:0,entries:[]};
  const errors = [];
  const browser = await chromium.launch({channel:process.env.PRESSPROUT_BROWSER_CHANNEL ?? "chrome"});
  try {
    const page = await browser.newPage({locale:"en-US",viewport:{width:1400,height:1000}});
    page.setDefaultTimeout(5000);
    page.on("pageerror",error => errors.push(error.message));
    await page.route("http://menus.localhost/**",async route => {
      const path = new URL(route.request().url()).pathname;
      if (path === "/") return route.fulfill({contentType:"text/html",body:'<html><head><link rel="stylesheet" href="/style.css"></head><body class="ps-admin"><div id="root"></div><script type="module" src="/bundle.js"></script></body></html>'});
      if (path === "/style.css") return route.fulfill({contentType:"text/css",body:css});
      if (path === "/bundle.js") return route.fulfill({contentType:"text/javascript",body:outputFiles[0].text});
      if (path === "/api/v1/navigation/en/primary") {
        if (route.request().method() === "PUT") {
          assert.equal(route.request().headers()["if-match"],`"${stored.version}"`);
          stored = {...stored,version:stored.version + 1,entries:route.request().postDataJSON().entries};
        }
        return route.fulfill({json:stored});
      }
      if (path === "/api/v1/navigation/en/secondary") {
        if (route.request().method() === "PUT") {
          assert.equal(route.request().headers()["if-match"],`"${created.version}"`);
          created = {...created,version:created.version + 1,entries:route.request().postDataJSON().entries};
        }
        return route.fulfill({json:created});
      }
      if (path === "/api/v1/navigation/en") return route.fulfill({json:{items:[{key:"primary",version:stored.version}]}});
      if (path === "/api/v1/content") return route.fulfill({json:{items:[{content_id:"article-one",title:"Latest news"}]}});
      return route.fulfill({json:{items:[]}});
    });
    await page.goto("http://menus.localhost/");
    const heading = label => page.locator(".ps-menu-item-heading").filter({has:page.getByText(label,{exact:true})});
    const branch = label => page.locator(".ps-menu-branch").filter({has:heading(label)}).last();
    await heading("Home").waitFor();

    await heading("Contact").locator(".ps-menu-handle").dragTo(branch("Home").locator(":scope > .ps-menu-drop").first());

    assert.deepEqual(await page.locator(".ps-menu-tree > .ps-menu-branch > fieldset strong").allTextContents(),["Contact","Home","About"]);
    const grip = await heading("About").locator(".ps-menu-handle").boundingBox();
    await page.mouse.move(grip.x + grip.width / 2, grip.y + grip.height / 2);
    await page.mouse.down();
    await page.mouse.move(grip.x + grip.width / 2 + 12, grip.y + grip.height / 2, {steps:5});
    const nestTarget = branch("Home").locator(":scope > .ps-menu-drop-inside");
    await nestTarget.waitFor({state:"visible"});
    const nestBox = await nestTarget.boundingBox();
    await page.mouse.move(nestBox.x + nestBox.width / 2, nestBox.y + nestBox.height / 2, {steps:5});
    await page.mouse.up();
    assert.equal(await branch("Home").locator(":scope > .ps-menu-branch").count(),1);
    await page.getByRole("button",{name:"Save menu",exact:true}).click();
    await page.getByText("Navigation menu saved.",{exact:true}).waitFor();
    assert.equal(stored.entries[1].children[0].label,"About");
    if (await branch("About").locator(":scope > fieldset > details").getAttribute("open") === null) await heading("About").click();
    const about = branch("About").locator(":scope > fieldset");
    await auditExpandedLayout(page, "Menu nested item expanded");
    await about.getByRole("button",{name:"Outdent item",exact:true}).focus();
    await page.keyboard.press("Enter");
    await heading("About").click();
    const moved = branch("About").locator(":scope > fieldset");
    await moved.getByRole("button",{name:"Move item up",exact:true}).focus();
    await page.keyboard.press("Enter");
    assert.deepEqual(await page.locator(".ps-menu-tree > .ps-menu-branch > fieldset strong").allTextContents(),["Contact","About","Home"]);
    await page.getByText("Custom links",{exact:true}).click();
    const custom = page.locator(".ps-menu-sources details").filter({has:page.getByText("Custom links",{exact:true})});
    await custom.getByLabel("URL",{exact:true}).fill("/help");
    await custom.getByLabel("Link text",{exact:true}).fill("Help");
    await custom.getByRole("button",{name:"Add link to menu",exact:true}).click();
    await page.getByLabel("Latest news",{exact:true}).check();
    await page.getByRole("button",{name:"Add articles to menu",exact:true}).click();
    await page.getByRole("button",{name:"Save menu",exact:true}).click();
    await page.getByText("Navigation menu saved.",{exact:true}).waitFor();
    assert.deepEqual(stored.entries.map(entry => entry.label),["Contact","About","Home","Help","Latest news"]);
    assert.equal(stored.entries.at(-1).content_id,"article-one");
    await page.reload();
    await heading("Latest news").waitFor();
    assert.deepEqual(await page.locator(".ps-menu-tree > .ps-menu-branch > fieldset strong").allTextContents(),stored.entries.map(entry => entry.label));
    await page.setViewportSize({width:390,height:844});
    await heading("About").click();
    await branch("About").getByRole("button",{name:"Indent item",exact:true}).click();
    assert.equal(await branch("Contact").locator(":scope > .ps-menu-branch").count(),1);
    assert.equal(await page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth),true);
    {
      for (const label of ["Contact","About"]) {
        const details = branch(label).locator(":scope > fieldset > details");
        if (await details.getAttribute("open") === null) await heading(label).click();
      }
      await branch("About").locator(":scope > fieldset").getByRole("button",{name:"Add submenu item",exact:true}).click();
      const third = page.getByRole("group",{name:"Menu item 1.1.1",exact:true});
      await third.getByLabel("Link label",{exact:true}).fill("Third level field guide");
      await third.getByLabel("Link URL",{exact:true}).fill("/third");
      await third.getByRole("button",{name:"Add submenu item",exact:true}).click();
      const fourth = page.getByRole("group",{name:"Menu item 1.1.1.1",exact:true});
      await fourth.getByLabel("Link label",{exact:true}).fill("Fourth level editorial resources");
      await fourth.getByLabel("Link URL",{exact:true}).fill("/fourth");
      await auditExpandedLayout(page, "Menu four-level expanded hierarchy");
    }
    await branch("Contact").locator(":scope > fieldset").getByRole("button",{name:"Close item",exact:true}).click();
    assert.equal(await heading("Contact").evaluate(element => element === document.activeElement),true);
    // Keep every source and item panel open: this is the busiest supported layout.
    await page.locator(".ps-menu-sources details,.ps-menu-item details").evaluateAll(elements => elements.forEach(element => {element.open = true;}));
    for (const width of [360,768,1440,2400]) {
      await page.setViewportSize({width,height:1000});
      const source = await page.locator(".ps-menu-sources").boundingBox();
      const tree = await page.locator(".ps-menu-structure").boundingBox();
      assert.ok(source.width <= (width >= 992 ? 310 : width));
      if (width >= 992) {
        assert.ok(tree.x >= source.x + source.width);
        assert.ok(Math.abs(tree.y - source.y) < 2);
      } else assert.ok(tree.y >= source.y + source.height);
      assert.equal(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth),true);
      const item=branch("Contact").locator(":scope > fieldset");
      const name=await item.getByLabel("Link label",{exact:true}).boundingBox();
      const destination=await item.getByLabel("Link URL",{exact:true}).boundingBox();
      const options=await item.getByRole("group",{name:"Link options (optional)",exact:true}).boundingBox();
      assert.ok(destination.y>=name.y+name.height,"the item name is read before its destination");
      assert.ok(options.y>=destination.y+destination.height,"optional settings follow the destination");
      assert.ok(options.y-destination.y-destination.height<=32,`optional settings remain close to their destination at ${width}: ${options.y-destination.y-destination.height}`);
      if (width>=1440) assert.ok(destination.width>=380,"long destinations have useful editing space");
      if (width===360) assert.ok(Math.abs(name.width-destination.width)<3,"phone destination fields use their row width");
      assert.equal(await item.locator(".ps-menu-move-actions").getByRole("button",{name:"Remove item",exact:true}).count(),0);
      assert.equal(await item.locator(".ps-menu-end-actions").getByRole("button",{name:"Remove item",exact:true}).count(),1);
      const save = page.getByRole("button",{name:"Save menu",exact:true});
      assert.equal(await page.locator(".ps-menu-structure").getByRole("button",{name:"Save menu",exact:true}).count(),1);
      await save.scrollIntoViewIfNeeded();
      assert.equal(await save.isVisible(),true);
    }
    await page.locator(".ps-menu-sources").getByText("No categories or tags in this locale.",{exact:true}).waitFor();
    assert.equal(await page.locator(".ps-menu-tree").getByText("No categories or tags in this locale.",{exact:true}).count(),0);
    await auditExpandedLayout(page,"Navigation all panels open English");
    // Switching to another menu still protects the unsaved four-level draft.
    let guarded = false;
    page.once("dialog",async dialog => {guarded = true; await dialog.dismiss();});
    await page.getByRole("button",{name:"Create a new menu",exact:true}).click();
    await page.getByLabel("Menu key",{exact:true}).fill("secondary");
    await page.getByRole("button",{name:"Load menu",exact:true}).click();
    assert.equal(guarded,true);
    await page.getByRole("heading", {name:"primary · en",exact:true}).waitFor();
    await page.evaluate(() => {
      localStorage.setItem("pressprout.desk.language","uk");
      dispatchEvent(new StorageEvent("storage",{key:"pressprout.desk.language",storageArea:localStorage}));
    });
    await page.getByRole("heading",{name:"Меню",exact:true}).waitFor();
    await page.locator(".ps-menu-sources details,.ps-menu-item details").evaluateAll(elements => elements.forEach(element => {element.open = true;}));
    await page.getByRole("heading",{name:"Збережені меню",exact:true}).waitFor();
    assert.ok(await page.getByRole("button",{name:/^Відкрити меню /}).count()>0);
    assert.equal(await page.locator(".ps-menu-kind").getByText("Custom link",{exact:true}).count(),0);
    await auditExpandedLayout(page,"Navigation all panels open Ukrainian");
    for (const width of [360,768,1440,2400]) {
      await page.setViewportSize({width,height:1000});
      assert.equal(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth),true);
    }
    await page.evaluate(() => localStorage.setItem("pressprout.desk.language","en"));
    await page.reload();
    await heading("Latest news").waitFor();
    await page.getByRole("button",{name:"Create a new menu",exact:true}).click();
    assert.equal(await page.getByLabel("Menu key",{exact:true}).inputValue(),"");
    assert.equal(await page.getByLabel("Menu key",{exact:true}).evaluate(element => element === document.activeElement),true);
    await page.getByLabel("Menu key",{exact:true}).fill("secondary");
    await page.getByRole("button",{name:"Load menu",exact:true}).click();
    await page.getByRole("status").filter({hasText:"New menu"}).waitFor();
    await page.getByRole("button",{name:"Add menu item",exact:true}).click();
    await page.getByLabel("Link label",{exact:true}).fill("Support");
    await page.getByLabel("Link URL",{exact:true}).fill("/support");
    await page.getByRole("button",{name:"Save menu changes",exact:true}).click();
    await page.getByText("Navigation menu saved.",{exact:true}).waitFor();
    assert.deepEqual(created.entries,[{label:"Support",url:"/support"}]);
    await page.getByLabel("Menu key",{exact:true}).fill("primary");
    await page.getByRole("button",{name:"Load menu",exact:true}).click();
    await heading("Latest news").waitFor();
    await page.getByLabel("Menu key",{exact:true}).fill("secondary");
    await page.getByRole("button",{name:"Load menu",exact:true}).click();
    await heading("Support").waitFor();
    assert.deepEqual(errors,[]);
  } finally {await browser.close();}
});
