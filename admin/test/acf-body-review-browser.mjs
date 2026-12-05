import assert from "node:assert/strict";
import {fileURLToPath} from "node:url";
import test from "node:test";
import {build} from "esbuild";
import {chromium} from "playwright";

const id = number => `20000000-0000-4000-8000-${String(number).padStart(12,"0")}`;

test("only an editor without a language restriction can stage selected ACF text, undo it, and save it with the original draft", {timeout:60_000}, async () => {
  const {outputFiles} = await build({entryPoints:[fileURLToPath(new URL("../src/main.tsx",import.meta.url))],
    bundle:true,platform:"browser",format:"esm",write:false,jsx:"automatic"});
  const origin = "http://desk.localhost";
  const contentPath = "/api/v1/content/"+id(1);
  const previewPath = contentPath+"/acf-body-review";
  const type = {type_id:id(2),key:"article",label:"Article"};
  const paragraph = (number,text) => ({id:id(number),type:"core.paragraph",version:1,attrs:{text}});
  const source = {id:id(3),type:"wordpress.source",version:1,attrs:{source_html:"<p>Original WP source.</p>",
    meta:[{key:"private_internal",value:"retained private marker"}]}};
  const body = {format:"pressprout.blocks",version:1,seo:{title:"Preserved SEO"},
    blocks:[paragraph(6,"Existing native paragraph"),source,paragraph(7,"Existing closing paragraph")]};
  const related = [{meta_key:"summary",field_key:"field_summary"},{meta_key:"sections_3_copy",field_key:"field_copy"}];
  const localJSON = {key:"group_fixture",fields:[{type:"text",key:"field_summary",name:"summary"}]};
  const heading = {id:id(8),type:"core.heading",version:1,attrs:{text:"Normalized heading",level:4}};
  const inserted = [paragraph(4,"Selected public summary"),heading,paragraph(5,"Selected repeater text")];
  const previewBody = {...body,blocks:[body.blocks[0],...inserted,source,body.blocks[2]]};
  const values = [{field_id:id(12),value_id:id(13),kind:"text",state:"scalar",text_value:"Unchanged field value"}];
  let article = {content_id:id(1),type_id:type.type_id,version:7,draft_revision:2,title:"ACF article",
    locale:"uk",slug:"acf-article",body,values,schema_version:1};
  const previews = [], saves = [];
  const browser = await chromium.launch({channel:process.env.PRESSPROUT_BROWSER_CHANNEL ?? "chrome"});
  async function open(session) {
    const page = await browser.newPage({locale:"en-US"});
    page.setDefaultTimeout(6000);
    await page.route(origin+"/**",async route => {
      const request = route.request();
      const path = new URL(request.url()).pathname;
      const method = request.method();
      const json = (payload,status=200) => route.fulfill({json:payload,status});
      if (/^\/admin\/[^.]*$/.test(path)) return route.fulfill({contentType:"text/html",
        body:'<div id="pressprout-admin"></div><script type="module" src="/bundle.js"></script>'});
      if (path === "/bundle.js") return route.fulfill({contentType:"application/javascript",body:outputFiles[0].text});
      if (path === "/api/v1/session") return json({username:"operator",role:"admin",capabilities:["content"],public_origin:"https://public.example",...session});
      if (path === "/api/v1/types") return json({items:[type]});
      if (path === "/api/v1/types/"+type.type_id) return json({version:1,definition:{...type,fields:[]}});
      if (path === "/api/v1/content") return json({items:[article]});
      if (path === contentPath && method === "GET") return json(article);
      if (path === contentPath && method === "PUT") {
        const payload = request.postDataJSON();
        saves.push({tag:request.headers()["if-match"],payload});
        article = {...article,...payload,version:8,draft_revision:3};
        return json(article);
      }
      if (path === previewPath && method === "POST") {
        previews.push({tag:request.headers()["if-match"],payload:request.postDataJSON()});
        if (article.version === 9) return json({title:"A newer version exists"},412);
        if (article.version === 8) return json({held:"already_present"});
        if (previews.length === 1) return json({held:"field_reference_mismatch",selection:2,
          issue:{attribute:"retained private marker"}});
        return json({body:previewBody,blocks:3,...(!request.postDataJSON().acf && {plain_headings:1})});
      }
      return json({items:[],layouts:[]});
    });
    await page.goto(origin+"/admin/");
    await page.locator(".ps-article-library").getByText(article.title,{exact:true}).click();
    await page.getByRole("textbox",{name:"Title",exact:true}).waitFor();
    return page;
  }
  try {
    for (const capabilities of [{capabilities:["seo"]},{capabilities:["content"],locale:"uk"},
      {capabilities:["content"],content_id:id(1)},{capabilities:["seo","media","menus","taxonomy","discussion","forms","themes","analytics","downloads","users","settings"]}]) {
      const viewer = await open(capabilities);
      assert.equal(await viewer.getByText("Convert WordPress ACF text",{exact:true}).count(),0);
      await viewer.close();
    }
    assert.equal(previews.length,0);
    const page = await open({capabilities:["content"]});
    const panel = page.getByText("Convert WordPress ACF text",{exact:true}).locator("..");
    const button = (name,scope=panel) => scope.getByRole("button",{name,exact:true});
    const field = number => panel.getByRole("group",{name:`Field ${number}`,exact:true});
    const input = (scope,name) => scope.getByRole("textbox",{name,exact:true});
    const pick = async (number,item) => {
      await input(field(number),"WordPress meta key").fill(item.meta_key);
      await input(field(number),"ACF field key").fill(item.field_key);
    };
    await panel.locator("summary").click();
    await page.getByRole("textbox",{name:"Title",exact:true}).fill("Locally edited title");
    await pick(1,related[0]);
    await button("Add field").click();
    await pick(2,related[0]);
    assert.equal(await button("Preview ACF text").isDisabled(),true);
    await pick(2,related[1]);
    await button("Preview ACF text").click();
    await panel.getByRole("status").filter({hasText:"Field 2: The ACF key does not match the retained field reference."}).waitFor();
    assert.equal(await panel.getByText("retained private marker",{exact:true}).count(),0);
    assert.deepEqual(previews[0],{tag:'"7"',payload:{fields:related}});

    const upload = panel.getByLabel("ACF Local JSON file (optional)",{exact:true});
    await upload.setInputFiles({name:"invalid.json",mimeType:"application/json",buffer:Buffer.from("{")});
    await panel.getByRole("alert").filter({hasText:"Choose a valid ACF JSON file"}).waitFor();
    assert.equal(await button("Preview ACF text").isDisabled(),true);
    await upload.setInputFiles({name:"group_fixture.json",mimeType:"application/json",buffer:Buffer.from(JSON.stringify(localJSON))});
    await button("Preview ACF text").click();
    const proposal = panel.getByRole("region",{name:"Proposed ACF blocks"});
    await proposal.waitFor();
    assert.equal(await proposal.getByLabel("Paragraph text",{exact:true}).count(),2);
    const note = "Whole-heading bold styling is converted to native headings. Other text emphasis is preserved.";
    assert.equal(await proposal.getByText(note,{exact:true}).count(),0);
    assert.deepEqual(previews[1],{tag:'"7"',payload:{fields:related,acf:localJSON}});
    await button("Add blocks to draft").click();
    assert.equal(saves.length,0);
    assert.equal(await button("Preview ACF text").isDisabled(),true);
    await button("Undo added blocks").click();
    assert.equal(await page.getByLabel("Title",{exact:true}).inputValue(),"Locally edited title");
    assert.equal(await page.getByLabel("Paragraph text",{exact:true}).count(),2);
    await button("Remove ACF JSON file").click();
    await button("Preview ACF text").click();
    await proposal.waitFor();
    await proposal.getByText(note,{exact:true}).waitFor();
    assert.deepEqual(previews[2],{tag:'"7"',payload:{fields:related}});

    await page.getByRole("combobox",{name:"Interface language",exact:true}).selectOption("uk");
    await page.getByText("Заголовки, повністю виділені жирним, стають нативними заголовками. Інші виділення в тексті зберігаються.",{exact:true}).waitFor();
    await page.getByRole("button",{name:"Додати блоки до чернетки",exact:true}).click();
    assert.equal(saves.length,0);
    await page.getByRole("button",{name:"Зберегти чернетку",exact:true}).click();
    await page.getByText("Чернетку збережено.",{exact:true}).waitFor();
    assert.equal(saves[0].tag,'"7"');
    assert.equal(saves[0].payload.title,"Locally edited title");
    assert.deepEqual(saves[0].payload.body,previewBody);
    assert.deepEqual(saves[0].payload.values,values);

    await page.getByRole("combobox",{name:"Мова інтерфейсу",exact:true}).selectOption("en");
    await panel.locator("summary").click();
    await pick(1,related[0]);
    await button("Add field").click();
    await pick(2,related[1]);
    await button("Preview ACF text").click();
    await panel.getByRole("status").filter({hasText:"These fields already have native blocks."}).waitFor();
    assert.equal(await panel.getByRole("button",{name:"Add blocks to draft"}).count(),0);
    assert.equal(previews.at(-1).tag,'"8"');
    await page.getByLabel("Title",{exact:true}).fill("Unsaved title after import");
    article = {...article,version:9,draft_revision:4};
    await button("Preview ACF text").click();
    await page.getByRole("region",{name:"A newer version is available"}).waitFor();
    assert.equal(await page.getByLabel("Title",{exact:true}).inputValue(),"Unsaved title after import");
    assert.equal(await panel.getByRole("button",{name:"Add blocks to draft"}).count(),0);
    assert.equal(saves.length,1);
  } finally {await browser.close();}
});
