import {auditExpandedLayout} from "./expanded-layout.mjs";
import assert from "node:assert/strict";
import test from "node:test";
import {fileURLToPath} from "node:url";
import {build} from "esbuild";
import {deskSassPlugin} from "../styles.mjs";
import {chromium} from "playwright";

test("Reading settings preserves staged entries, paginates published targets and reconciles conflicts", {timeout:60_000}, async () => {
  const {outputFiles} = await build({stdin:{
    contents:`import {createRoot} from 'react-dom/client';
      import {DeskLanguageProvider, DeskLanguageSelect} from './src/desk-language';
      import {Reading} from './src/features/settings/reading';
      createRoot(document.getElementById('fixture')).render(<DeskLanguageProvider>
        <DeskLanguageSelect/><Reading onDirty={()=>{}} onBusy={()=>{}}/>
      </DeskLanguageProvider>);`,
    loader:"tsx", resolveDir:fileURLToPath(new URL("..",import.meta.url)),
  },bundle:true,platform:"browser",format:"esm",write:false,jsx:"automatic"});
  const {outputFiles:styles} = await build({absWorkingDir:fileURLToPath(new URL("../",import.meta.url)),
    entryPoints:["styles/desk.scss"],plugins:[deskSassPlugin()],bundle:true,write:false,external:["/admin/*"]});
  const origin = "http://desk.localhost";
  const routePrefix = "/api/v1/site/reading";
  const home = {content_id:"a",title:"Майстерня",path:"/uk/workshop"};
  const alternate = {content_id:"b",title:"Бібліотека",path:"/uk/library"};
  const posts = {content_id:"c",title:"Дописник",path:"/uk/posts"};
  let settings = {version:0,default_locale:"en",posts_per_page:20,locales:[{locale:"en"}]};
  let postsAvailable = true;
  const writes = [], searches = [];
  const browser = await chromium.launch({channel:process.env.PRESSPROUT_BROWSER_CHANNEL ?? "chrome"});
  try {
    const page = await browser.newPage({locale:"en-US",viewport:{width:2400,height:1200}});
    page.setDefaultTimeout(5000);
    await page.route(origin+"/**", async route=>{
      const request = route.request();
      const {pathname:path, searchParams:params} = new URL(request.url());
      if (path === "/") return route.fulfill({contentType:"text/html",
        body:'<!doctype html><html><head><meta name="viewport" content="width=device-width,initial-scale=1"><link rel="stylesheet" href="/style.css"></head><body class="ps-admin"><div id="fixture"></div><script type="module" src="/bundle.js"></script></body></html>'});
      if (path === "/style.css") return route.fulfill({contentType:"text/css",body:styles[0].text});
      if (path === "/bundle.js") return route.fulfill({contentType:"application/javascript",body:outputFiles[0].text});
      if (path === routePrefix+"/targets") {
        assert.equal(params.get("locale"),"uk");
        if (params.get("kind") === "posts-page") {
          const requested = params.get("content_id");
          return route.fulfill({json:{items:postsAvailable && (!requested || requested === posts.content_id) ? [posts] : []}});
        }
        if (params.has("content_id")) return route.fulfill({json:{items:[home,alternate,posts].filter(row=>row.content_id===params.get("content_id"))}});
        searches.push(Object.fromEntries(params));
        if (params.has("after")) return route.fulfill({json:{items:[alternate]}});
        return route.fulfill({json:{items:[home,posts],next:"first"}});
      }
      assert.equal(path,routePrefix);
      if (request.method() === "GET") return route.fulfill({json:settings});
      writes.push({tag:request.headers()["if-match"],body:request.postDataJSON()});
      if (writes.at(-1).tag !== `"${settings.version}"`) return route.fulfill({status:409,json:{current:settings}});
      const current = settings;
      const pending = writes.at(-1).body;
      settings = {version:settings.version+1,feed_items:pending.feed_items ?? current.feed_items,
        feed_content:pending.feed_content ?? current.feed_content,...pending,locales:pending.locales.map(entry=>{
        const prior = current.locales.find(old=>old.locale===entry.locale);
        const selected = Object.hasOwn(entry,"posts_page_id") ? entry.posts_page_id : prior?.posts_page_id;
        return {...entry,posts_page_id:selected ?? undefined,
          site_title:(entry.site_title ?? prior?.site_title) || undefined,tagline:(entry.tagline ?? prior?.tagline) || undefined};
      })};
      return route.fulfill({json:settings});
    });
    const button = name => page.getByRole("button",{name,exact:true});
    const field = name => page.getByLabel(name,{exact:true});
    await page.goto(origin);
    await field("Language tag").fill("uk");
    await button("Add language").click();
    assert.ok((await field("Posts per page").boundingBox()).width<150,"short numeric inputs stay compact on wide screens");
    const localeCards=page.locator(".ps-reading-locale");
    const firstCard=await localeCards.nth(0).boundingBox(), secondCard=await localeCards.nth(1).boundingBox();
    assert.equal(firstCard.y,secondCard.y,"locale profiles share a row when space permits");
    assert.ok(firstCard.width<=672,"profile fields have a readable maximum line length");
    await page.setViewportSize({width:390,height:844});
    assert.ok((await localeCards.nth(1).boundingBox()).y>(await localeCards.nth(0).boundingBox()).y,"locale profiles stack on phones");
    assert.equal(await page.evaluate(()=>document.documentElement.scrollWidth>innerWidth),false);
    await page.setViewportSize({width:2400,height:1200});
    // Site titles and taglines moved to General settings; Reading links there and never sends them.
    assert.equal(await page.getByRole("group",{name:"Site profile for uk",exact:true}).count(),0);
    assert.equal(await page.getByRole("link",{name:"Site titles and taglines are in General settings."}).getAttribute("href"),"/admin/settings/general");
    await field("uk as default").check();
    const homeGroup = page.getByRole("group",{name:"Homepage for uk",exact:true});
    await homeGroup.getByLabel("Homepage content",{exact:true}).selectOption("static");
    assert.equal(await button("Save reading settings").isDisabled(),true);
    await page.getByText("Find a published article or page",{exact:true}).click();
    await homeGroup.getByLabel("Search published titles",{exact:true}).fill("бібліотека");
    await homeGroup.getByRole("button",{name:"Search",exact:true}).click();
    await button("Show more titles").click();
    await button("Choose Бібліотека").click();
    assert.deepEqual(searches,[{locale:"uk"},{locale:"uk",q:"бібліотека"},{locale:"uk",q:"бібліотека",after:"first"}]);
    await page.getByText("Selected homepage: Бібліотека",{exact:false}).waitFor();
    const postsGroup = page.getByRole("group",{name:"Posts page for uk",exact:true});
    await postsGroup.getByText("Find a published page",{exact:true}).click();
    await postsGroup.getByRole("button",{name:"Choose Дописник",exact:true}).click();
    if (process.env.PRESSPROUT_EXPANDED_AUDIT) await page.locator(".ps-reading-locale").filter({has:homeGroup}).locator("details").evaluateAll(elements => elements.forEach(element => {element.open = true;}));
    await auditExpandedLayout(page,"Reading multilingual profiles and page choices");
    assert.equal(await field("Posts per page").inputValue(),"20");
    await field("Posts per page").fill("101");
    assert.equal(await button("Save reading settings").isDisabled(),true);
    await field("Posts per page").fill("1");
    assert.equal(await field("Feed items").inputValue(),"20");
    assert.equal(await field("Feed content").inputValue(),"links");
    await field("Feed items").fill("0");
    assert.equal(await button("Save reading settings").isDisabled(),true);
    await field("Feed items").fill("2");
    await field("Feed content").selectOption("full");
    await field("Interface language").selectOption("uk");
    await page.getByText("Вибрана головна сторінка: Бібліотека",{exact:false}).waitFor();
    await page.getByText("Вибрана сторінка дописів: Дописник",{exact:false}).waitFor();
    assert.equal(await field("Дописів на сторінці").inputValue(),"1");
    assert.equal(await field("Записів у стрічці").inputValue(),"2");
    assert.equal(await field("Вміст стрічки").inputValue(),"full");
    assert.equal(await field("uk як типова мова").isChecked(),true);

    settings = {version:1,default_locale:"uk",posts_per_page:20,locales:[{locale:"en"},{locale:"uk",content_id:"a",site_title:"Майстерня саду"}]};
    await button("Зберегти налаштування читання").click();
    await page.getByRole("alert").filter({hasText:"Ваші правки залишилися"}).waitFor();
    assert.equal(await button("Зберегти налаштування читання").isDisabled(),true);
    await button("Переглянути збережені налаштування").click();
    await page.getByText("Вибрана головна сторінка: Майстерня",{exact:false}).waitFor();
    await button("Залишити мої зміни").click();
    await button("Зберегти налаштування читання").click();
    await page.getByRole("status").filter({hasText:"Налаштування читання збережено."}).waitFor();
    const expected = {default_locale:"uk",posts_per_page:1,feed_items:2,feed_content:"full",
      locales:[{locale:"en"},{locale:"uk",content_id:"b",posts_page_id:"c"}]};
    assert.deepEqual(writes,[{tag:'"0"',body:expected},{tag:'"1"',body:expected}]);
    postsAvailable = false;
    await page.reload();
    await page.getByText("Збережена сторінка дописів більше недоступна.",{exact:false}).waitFor();
    assert.equal(await button("Зберегти налаштування читання").isDisabled(),true);
    await field("Дописів на сторінці").fill("2");
    await button("Зберегти налаштування читання").click();
    await page.getByRole("status").filter({hasText:"Налаштування читання збережено."}).waitFor();
    assert.deepEqual(writes.at(-1).body.locales,[{locale:"en"},{locale:"uk",content_id:"b"}]);
    assert.equal("feed_items" in writes.at(-1).body,false);
    assert.equal("feed_content" in writes.at(-1).body,false);
    assert.equal(settings.locales[1].posts_page_id,"c");
    assert.equal(settings.locales[1].site_title,"Майстерня саду","a saved title survives Reading saves");
    await button("Скасувати призначення сторінки дописів").click();
    await button("Зберегти налаштування читання").click();
    await page.getByRole("status").filter({hasText:"Налаштування читання збережено."}).waitFor();
    assert.deepEqual(writes.at(-1).body.locales,[{locale:"en"},{locale:"uk",content_id:"b",posts_page_id:null}]);
    await button("Повернути типові налаштування").click();
    await button("Зберегти налаштування читання").click();
    await page.getByRole("status").filter({hasText:"Налаштування читання збережено."}).waitFor();
    assert.deepEqual(settings,{version:5,default_locale:"en",posts_per_page:20,feed_items:20,feed_content:"links",
      locales:[{locale:"en",posts_page_id:undefined,site_title:undefined,tagline:undefined}]});

    await field("Мова інтерфейсу").selectOption("en");
    await field("Feed items").fill("13");
    settings.version++;
    settings.locales.push({locale:"uk",site_title:"Сад",tagline:"Поради"});
    await button("Save reading settings").click();
    await button("Review saved settings").click();
    await page.getByText("Сад",{exact:true}).waitFor();
    await page.getByText("Поради",{exact:true}).waitFor();
    await button("Keep my changes").click();
    await button("Save reading settings").click();
    await page.getByRole("status").filter({hasText:"Reading settings saved."}).waitFor();
    await page.reload();
    assert.equal(await field("Feed items").inputValue(),"13");
    assert.equal(settings.locales[1].site_title,"Сад");
    assert.equal(settings.locales[1].tagline,"Поради");

    postsAvailable = true;
    const save = button("Save reading settings");
    const conflict = postsGroup.getByRole("alert").filter({hasText:"Choose different pages"});
    const choosePosts = async () => {
      await postsGroup.getByText("Find a published page").click();
      await postsGroup.getByRole("button",{name:"Choose Дописник"}).click();
    };
    await choosePosts();
    await save.click();
    await page.getByText("Reading settings saved.").waitFor();
    await page.reload();
    await homeGroup.getByLabel("Homepage content").selectOption("static");
    await homeGroup.getByText("Find a published article or page").click();
    await homeGroup.getByRole("button",{name:"Choose Дописник"}).click();
    await conflict.waitFor();
    assert.ok(await save.isDisabled());
    await button("Clear Posts page").click();
    assert.ok(await save.isEnabled());
    await choosePosts();
    await conflict.waitFor();
    assert.ok(await save.isDisabled());
    await button("Clear Posts page").click();
    await save.click();
    await page.getByText("Reading settings saved.").waitFor();
    assert.deepEqual(writes.at(-1).body.locales[1],{locale:"uk",content_id:"c",posts_page_id:null});

    await button("Remove uk").click();
    settings.version++;
    settings.locales[1].tagline = "Новини";
    await button("Save reading settings").click();
    await button("Review saved settings").click();
    await page.getByRole("alert").filter({hasText:"This language changed elsewhere"}).waitFor();
    await button("Keep my changes").click();
    await button("Remove uk").waitFor();
    assert.equal(await button("Save reading settings").isDisabled(),true);
  } finally { await browser.close(); }
});
