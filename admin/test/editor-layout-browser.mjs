import assert from "node:assert/strict";
import test from "node:test";
import {fileURLToPath} from "node:url";
import {build} from "esbuild";
import {deskSassPlugin} from "../styles.mjs";
import {chromium} from "playwright";
import {reloadDesk} from "./desk-menu.mjs";

test("Classic article composition uses the available desktop width and stacks readable editor panels on phones", {timeout:60_000}, async () => {
  const root=fileURLToPath(new URL("../",import.meta.url));
  const {outputFiles}=await build({absWorkingDir:root,plugins:[deskSassPlugin()],entryPoints:["src/main.tsx","styles/desk.scss"],
    bundle:true,platform:"browser",format:"esm",write:false,jsx:"automatic",outdir:"layout-test",external:["/admin/*"]});
  const javascript=outputFiles.find(file=>file.path.endsWith("main.js")).text;
  const css=outputFiles.find(file=>file.path.endsWith("desk.css")).text;
  const type={type_id:"10000000-0000-4000-8000-000000000001",key:"post",label:"Post"};
  const contentID="10000000-0000-4000-8000-000000000002";
  const origin="http://layout.localhost";
  let article;
  const writes=[],errors=[];
  const browser=await chromium.launch({channel:process.env.PRESSPROUT_BROWSER_CHANNEL ?? "chrome"});
  try {
    const page=await browser.newPage({locale:"en-US",colorScheme:"light",viewport:{width:2400,height:1200}});
    page.setDefaultTimeout(5000);
    page.on("pageerror",error=>errors.push(error.message));
    await page.route(origin+"/**",route=>{
      const request=route.request(),url=new URL(request.url()),path=url.pathname;
      const reply=json=>route.fulfill({json});
      if (/^\/admin\/[^.]*$/.test(path)) return route.fulfill({contentType:"text/html",body:'<!doctype html><meta name="viewport" content="width=device-width,initial-scale=1"><style>'+css+'</style><body class="ps-admin"><div id="pressprout-admin"></div><script type="module" src="/bundle.js"></script>'});
      if (path==="/bundle.js") return route.fulfill({contentType:"text/javascript",body:javascript});
      if (path==="/api/v1/session") return reply({username:"author",role:"publisher",capabilities:["content","publish"],can_preview:true,public_origin:"https://public.example"});
      if (path==="/api/v1/types") return reply({items:[type]});
      if (path==="/api/v1/types/"+type.type_id) return reply({version:1,definition:{...type,namespace:"core",fields:[]}});
      if (path==="/api/v1/content" || path==="/api/v1/content/"+contentID) {
        if (request.method()==="POST" || request.method()==="PUT") {
          const payload=request.postDataJSON();writes.push(payload);
          article={...article,...payload,content_id:contentID,version:(article?.version ?? 0)+1,draft_revision:(article?.draft_revision ?? 0)+1,schema_version:1};
          return reply(article);
        }
        return reply(path.endsWith(contentID) ? article : {items:article ? [article] : []});
      }
      if (path.endsWith("/schedule")) return route.fulfill({status:404});
      return reply({items:[],layouts:[]});
    });
    const button=name=>page.getByRole("button",{name,exact:true});
    const field=name=>page.getByRole("textbox",{name,exact:true});
    await page.goto(origin+"/admin/");
    // An empty library repeats the header's button in its list.
    await button("New article").first().click();
    const title=field("Title");
    const longTitle="A descriptive article title that remains readable on a narrow phone screen without overflowing the document";
    await title.fill(longTitle);
    const body=field("Article body");
    await body.waitFor();
    await title.press("Enter");
    assert.equal(await body.evaluate(editor=>document.activeElement===editor),true,"Enter from the title enters the ready writing canvas");
    await body.fill("A literal <em>tag</em> stays text.");
    await body.press("ControlOrMeta+End");
    await body.pressSequentially(" A second sentence.");
    const bodyText=await body.innerText();

    const bounds=()=>page.evaluate(()=>{
      const box=selector=>document.querySelector(selector).getBoundingClientRect().toJSON();
      return {main:box(".ps-editor-main"),sidebar:box(".ps-document-sidebar"),supplement:box(".ps-editor-supplement"),
        nav:box(".rc-admin-menu-frame"),documentWidth:document.documentElement.scrollWidth};
    });
    for (const width of [2400,1440]) {
      await page.setViewportSize({width,height:1200});
      const geometry=await bounds();
      const leftGutter=geometry.main.left-geometry.nav.right,rightGutter=width-geometry.sidebar.right;
      assert.ok(leftGutter>=12 && leftGutter<=40,JSON.stringify({width,leftGutter}));
      assert.ok(rightGutter>=12 && rightGutter<=40,JSON.stringify({width,rightGutter}));
      assert.ok(geometry.sidebar.width>=250 && geometry.sidebar.width<=334,JSON.stringify({width,sidebar:geometry.sidebar.width}));
      const gap=geometry.sidebar.left-geometry.main.right;
      assert.ok(gap>=16 && gap<=32,"Publish and the writing column have a visible gutter");
      assert.ok(geometry.supplement.top-geometry.main.bottom>=8 && geometry.supplement.top-geometry.main.bottom<=24,
        "the next main-column panel follows the editor regardless of sidebar height");
      assert.ok(Math.abs(geometry.sidebar.top-geometry.main.top)<4,"the Publish box begins alongside the writing column");
      assert.ok(geometry.main.width>geometry.sidebar.width*2);
      if (width===2400) assert.ok(geometry.main.width>1600,"the writing column must not inherit the article library's width cap");
      assert.ok(geometry.documentWidth<=width+1);
      const sidebar=page.locator(".ps-document-sidebar");
      await sidebar.getByRole("heading",{name:"Publish",exact:true}).waitFor();
      await sidebar.getByRole("button",{name:"Create draft",exact:true}).waitFor();
      assert.equal(await sidebar.getByRole("region",{name:"Categories",exact:true}).locator(".rc-postbox-title").innerText(),"Categories");
      assert.equal(await sidebar.getByRole("region",{name:"Tags",exact:true}).locator(".rc-postbox-title").innerText(),"Tags");
    }
    assert.equal(await page.getByLabel("Slug",{exact:true}).evaluate(input=>input.form.id),"article-draft-form");
    const insert=page.locator(".ps-insert-menu > summary");
    await insert.focus();
    await insert.press("Enter");
    await page.getByRole("button",{name:"Add heading",exact:true}).waitFor();
    await insert.press("Enter");
    assert.equal(await page.getByRole("button",{name:"Add heading",exact:true}).isVisible(),false);
    const modes=page.getByRole("group",{name:"Body editing mode",exact:true});
    const tabsBox=await modes.boundingBox(),canvasBox=await page.locator(".ps-classic-body").boundingBox();
    assert.ok(Math.abs(tabsBox.x+tabsBox.width-canvasBox.x-canvasBox.width)<=2,"Visual/Code controls align at the right edge of the editor");
    await modes.getByRole("button",{name:"Code",exact:true}).click();
    const source=field("Body HTML");
    const html=await source.inputValue();
    assert.match(html,/&lt;em&gt;tag&lt;\/em&gt;/,"code view exposes HTML without changing literal author text");
    await modes.getByRole("button",{name:"Visual",exact:true}).click();
    assert.equal(await body.innerText(),bodyText);
    const locale=page.getByLabel("Locale",{exact:true});
    await locale.fill("");
    assert.equal(await locale.evaluate(input=>input.form.checkValidity()),false);
    await locale.fill("en");
    await page.getByLabel("Slug",{exact:true}).fill("classic-layout");
    await button("Create draft").click();
    await page.getByText("Draft created.",{exact:true}).waitFor();
    assert.equal(writes.length,1);
    assert.equal(writes[0].title,longTitle);
    assert.ok(writes[0].body.blocks.length>0);
    const publishing=page.getByRole("region",{name:"Publish",exact:true});
    assert.equal(await publishing.getByRole("button",{name:"Publish",exact:true}).evaluate(button=>button.form.id),"article-publication-form");
    assert.equal(await publishing.getByRole("button",{name:"Save draft",exact:true}).evaluate(button=>button.form.id),"article-draft-form");
    await publishing.getByText("Schedule publication",{exact:true}).click();
    assert.ok(await publishing.locator(".ps-schedule").evaluate(details=>details.open),"the Publish box opens the saved article's schedule");

    await button("Switch to dark theme").click();
    assert.equal(await page.locator("html").getAttribute("data-bs-theme"),"dark");
    const dark=await page.locator(".ps-publish-box").evaluate(panel=>({paper:getComputedStyle(panel).backgroundColor,text:getComputedStyle(panel).color}));
    assert.notEqual(dark.paper,"rgb(255, 255, 255)");
    assert.notEqual(dark.text,dark.paper);
    for (const width of [768,360]) {
      await page.setViewportSize({width,height:1000});
      const geometry=await bounds();
      assert.ok(geometry.documentWidth<=width+1);
      assert.ok(geometry.sidebar.top>=geometry.main.bottom,"document panels follow the main column on phones");
      assert.ok(geometry.sidebar.top-geometry.main.bottom<=24 && geometry.supplement.top>=geometry.sidebar.bottom,
        "Publish is immediately after writing and before SEO and review on phones");
      const publishToggle=page.getByRole("button",{name:"Toggle panel: Publish",exact:true});
      if (await publishToggle.getAttribute("aria-expanded")==="true") await publishToggle.click();
      assert.equal(await publishing.getByRole("button",{name:"Save draft",exact:true}).isVisible(),false);
      await page.getByRole("link",{name:"Publishing settings"}).click();
      assert.ok(await publishing.getByRole("button",{name:"Save draft",exact:true}).isVisible());
      if (width===360) assert.ok(geometry.sidebar.width>300,"stacked document panels use the phone width");
      assert.ok(await title.evaluate(input=>input.clientHeight>=input.scrollHeight-1),"the title remains readable without clipped lines");
      await modes.getByRole("button",{name:"Code",exact:true}).click();
      assert.equal(await source.inputValue(),html);
      await modes.getByRole("button",{name:"Visual",exact:true}).click();
      assert.equal(await body.innerText(),bodyText);
      if (width===360) {
        const structure=page.getByRole("group",{name:"Article body structure",exact:true});
        assert.ok((await structure.boundingBox()).height<=60,"paragraph structure controls stay on one compact mobile row");
        assert.equal(await structure.getByRole("button",{name:"Add list item",exact:true}).count(),0);
        const insertColors=await insert.evaluate(element=>({paper:getComputedStyle(element).backgroundColor,ink:getComputedStyle(element).color}));
        assert.notEqual(insertColors.paper,"rgb(255, 255, 255)");
        assert.notEqual(insertColors.paper,insertColors.ink);
      }
    }
    article={...article,published_revision:article.draft_revision,visibility:"public",path:"/en/classic-layout"};
    await reloadDesk(page);
    await page.getByRole("region",{name:"Articles",exact:true}).getByRole("link",{name:longTitle,exact:true}).click();
    assert.equal(await field("Title").inputValue(),longTitle);
    assert.equal(await field("Article body").innerText(),bodyText);
    await page.locator(".ps-desk-language select").selectOption("uk");
    const rail=page.locator(".ps-publish-box");
    // The published revision is the current draft, so the button updates it.
    const publishNow=rail.getByRole("button",{name:"Оновити",exact:true});
    await publishNow.waitFor();
    for (const width of [2400,360]) {
      await page.setViewportSize({width,height:1000});
      const save=await rail.locator(".ps-publish-draft-actions button").first().boundingBox();
      const preview=await rail.locator(".ps-publish-draft-actions button").last().boundingBox();
      const removals=await rail.locator(".ps-publish-removals").boundingBox();
      const primary=await publishNow.boundingBox();
      assert.ok(preview.x>=save.x+save.width && preview.y<save.y+save.height,"translated draft and preview actions share a row");
      assert.ok(primary.x>=removals.x+removals.width && primary.y<removals.y+removals.height,"Update stays to the right of removal actions");
    }
    assert.deepEqual(errors,[]);
  } finally {await browser.close();}
});
