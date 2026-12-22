import assert from "node:assert/strict";
import {fileURLToPath} from "node:url";
import test from "node:test";
import {build} from "esbuild";
import {chromium} from "playwright";

const id = number => `10000000-0000-4000-8000-${String(number).padStart(12, "0")}`;

test("Classic image occurrences map separately and apply through one draft save", {timeout:60_000}, async () => {
  const {outputFiles} = await build({entryPoints:[fileURLToPath(new URL("../src/main.tsx", import.meta.url))],
    bundle:true, platform:"browser", format:"esm", write:false, jsx:"automatic"});
  const origin = "http://desk.localhost";
  const contentPath = "/api/v1/content/" + id(1);
  const previewPath = contentPath + "/wordpress-classic-preview";
  const type = {type_id:id(2),key:"article",label:"Article"};
  const firstURL = "https://classic.example.test/a/photo.jpg?source=one";
  const secondURL = "https://classic.example.test/b/photo.jpg?source=two";
  const source = {id:id(3),type:"wordpress.source",version:1,attrs:{
    source_html:`<p>Before</p><img src="${firstURL}" alt="First alt"><p>Between</p><figure><img src="${secondURL}"><figcaption>Second caption</figcaption></figure>`,
  }};
  const original = {content_id:id(1),type_id:type.type_id,version:7,draft_revision:2,title:"Classic photos",locale:"en",
    slug:"classic-photos",body:{format:"pressprout.blocks",version:1,blocks:[source]},values:[],schema_version:1};
  const heldLine = '<font color="red">Naïve café stays plain text</font>';
  const textSource = {...source,id:id(6),attrs:{source_html:"<p>Résumé</p>\r\n" + heldLine}};
  const textArticle = {...original,content_id:id(7),title:"Classic prose",body:{...original.body,blocks:[textSource]}};
  const textPath = "/api/v1/content/" + textArticle.content_id;
  const images = [
    {id:id(4),filename:"photo.jpg",alt:"First alt"},
    {id:id(5),filename:"photo.jpg",alt:"",alt_missing:true,caption:"Second caption"},
  ];
  const versions = ["First choice", "Second choice", "Replacement"].map((name,index) => ({
    file_id:id(20+index),version_id:id(10+index),name,bytes:451,detected_type:"image/jpeg",editorial:true,inline_rendition:true,
  }));
  const draftWrites = [], previews = [], external = [];
  let release, started, finished, textPreviews = 0;
  const firstMapped = new Promise(resolve => {started = resolve;});
  const released = new Promise(resolve => {release = resolve;});
  const staleFinished = new Promise(resolve => {finished = resolve;});
  const browser = await chromium.launch({channel:process.env.PRESSPROUT_BROWSER_CHANNEL ?? "chrome"});
  try {
    const page = await browser.newPage({locale: "en-US"});
    page.setDefaultTimeout(6_000);
    await page.route("**/*", async route => {
      const request = route.request();
      const url = new URL(request.url());
      const path = url.pathname, method = request.method();
      if (url.origin !== origin) {
        external.push(url.href);
        return route.abort();
      }
      if (/^\/admin\/[^.]*$/.test(path)) return route.fulfill({contentType:"text/html",
        body:'<div id="pressprout-admin"></div><script type="module" src="/bundle.js"></script>'});
      if (path === "/bundle.js") return route.fulfill({contentType:"application/javascript",body:outputFiles[0].text});
      if (path === "/api/v1/session") return route.fulfill({json:{username:"editor",role:"editor",capabilities:["content"]}});
      if (path === "/api/v1/types") return route.fulfill({json:{items:[type]}});
      if (path === "/api/v1/types/" + type.type_id)
        return route.fulfill({json:{version:1,definition:{...type,fields:[]}}});
      if (path === "/api/v1/content") return route.fulfill({json:{items:[original,textArticle]}});
      if (path === contentPath && method === "GET") return route.fulfill({json:original});
      if (path === textPath && method === "GET") return route.fulfill({json:textArticle});
      if (path === textPath + "/wordpress-classic-preview" && method === "POST") {
        assert.equal(request.postDataJSON(),null);
        textPreviews++;
        if (textPreviews === 1) return route.fulfill({json:{held:"unsupported_attributes",issue:{line:2,tag:"font",attribute:"color"}}});
        const count = textPreviews === 2 ? 1 : 5;
        const body = {...textArticle.body,blocks:[
          ...Array.from({length:count}, (_, index) => ({id:id(50+index),type:"core.paragraph",version:1,attrs:{text:"Only text"}})),textSource,
        ]};
        return route.fulfill({json:{body,blocks:count}});
      }
      if (path === contentPath && method === "PUT") {
        draftWrites.push({tag:request.headers()["if-match"],body:request.postDataJSON()});
        return route.fulfill({json:{...original,...request.postDataJSON(),version:8,draft_revision:3}});
      }
      if (path === previewPath && method === "POST") {
        const payload = request.postDataJSON();
        previews.push({tag:request.headers()["if-match"],body:payload});
        if (!payload) return route.fulfill({json:{held:"image_mapping_required",images}});
        const isStale = previews.length === 2;
        if (isStale) {
          started();
          await released;
        }
        const blocks = images.flatMap((image,index) => [
          {id:id(30+index),type:"core.paragraph",version:1,attrs:{text:index ? "Between" : "Before"}},
          {id:id(40+index),type:"core.image",version:1,attrs:{
            version_id:payload.images[index].version_id,alt:image.alt,caption:image.caption ?? "",
          }},
        ]);
        try {
          await route.fulfill({json:{body:{...original.body,blocks:[...blocks,source]},blocks:blocks.length}});
        } finally {
          if (isStale) finished();
        }
        return;
      }
      if (path === "/api/v1/media/selections") {
        assert.equal(url.searchParams.get("kind"), "image");
        return route.fulfill({json:{items:versions}});
      }
      if (path === "/api/v1/media/selections/summaries") return route.fulfill({json:{items:versions}});
      return route.fulfill({json:{items:[],layouts:[]}});
    });

    const button = name => page.getByRole("button",{name,exact:true});
    const proposal = page.getByRole("region",{name:"Proposed native blocks"});
    const occurrence = index => page.getByRole("group",{name:`Image ${index}: photo.jpg`,exact:true});
    // Each occurrence picks its version in the media picker.
    const choose = async (index, version, labels = {choose:"Choose image", use:"Use this image", image:"Image"}) => {
      const field = page.getByRole("group",{name:`${labels.image} ${index}: photo.jpg`,exact:true});
      await field.getByRole("button",{name:labels.choose,exact:true}).click();
      const dialog = page.getByRole("dialog",{name:`${labels.image} ${index}: photo.jpg`,exact:true});
      await dialog.getByRole("button",{name:version.name,exact:true}).click();
      await dialog.getByRole("button",{name:labels.use,exact:true}).click();
      await dialog.waitFor({state:"detached"});
    };
    await page.goto(origin + "/admin/");
    await page.getByRole("region",{name:"Articles",exact:true}).getByText(original.title,{exact:true}).click();
    await page.getByLabel("Title",{exact:true}).fill("Edited title");
    await page.getByText("Convert WordPress Classic text",{exact:true}).click();
    await button("Preview Classic conversion").click();
    await occurrence(1).waitFor();
    await occurrence(2).waitFor();
    await page.getByText("Alt text · First alt",{exact:true}).waitFor();
    await page.getByText("No alt text in source",{exact:true}).waitFor();
    await page.getByText("Caption · Second caption",{exact:true}).waitFor();
    assert.equal(await button("Preview mapped conversion").isEnabled(),false);
    await choose(1,versions[0]);
    await choose(2,versions[1]);
    await button("Preview mapped conversion").click();
    await firstMapped;
    await page.getByRole("combobox",{name:"Interface language",exact:true}).selectOption("uk");
    await page.getByRole("status").filter({hasText:"Готуємо попередній перегляд перетворення Classic…"}).waitFor();
    assert.equal(previews.length,2);
    const firstAlt = page.getByText("First alt",{exact:true});
    assert.equal(await firstAlt.getAttribute("lang"),"en");
    await choose(1,versions[2],{choose:"Замінити зображення", use:"Використати це зображення", image:"Зображення"});
    release();
    await staleFinished;
    const ukProposal = page.getByRole("region",{name:"Запропоновані нативні блоки"});
    assert.equal(await ukProposal.count(),0);
    await button("Переглянути перетворення із зіставленими зображеннями").click();
    await ukProposal.getByText("4 редаговані блоки. Початкове джерело WordPress залишається в чернетці.").waitFor();
    await page.getByRole("combobox",{name:"Мова інтерфейсу",exact:true}).selectOption("en");
    assert.equal(previews.length,3);
    await proposal.getByText("4 editable blocks. The original WordPress source stays in the draft.").waitFor();
    const proposed = proposal.getByLabel("Paragraph text",{exact:true});
    assert.deepEqual(await proposed.allInnerTexts(),["Before","Between"]);
    await button("Use converted blocks").click();
    assert.equal(draftWrites.length,0);
    assert.equal(await page.getByLabel("Title",{exact:true}).inputValue(),"Edited title");
    const saved = page.waitForResponse(response => response.request().method() === "PUT" &&
      new URL(response.url()).pathname === contentPath);
    await button("Save draft").click();
    assert.equal((await saved).status(),200);
    await page.getByText("Draft saved.",{exact:true}).waitFor();

    const mappings = first => ({images:[{id:images[0].id,version_id:first},{id:images[1].id,version_id:versions[1].version_id}]});
    assert.deepEqual(previews,[
      {tag:'"7"',body:null},
      {tag:'"7"',body:mappings(versions[0].version_id)},
      {tag:'"7"',body:mappings(versions[2].version_id)},
    ]);
    assert.equal(draftWrites.length,1);
    assert.equal(draftWrites[0].tag,'"7"');
    const blocks = draftWrites[0].body.body.blocks;
    assert.deepEqual(blocks.map(block => block.type),["core.paragraph","core.image","core.paragraph","core.image","wordpress.source"]);
    assert.deepEqual(blocks[1].attrs,{version_id:versions[2].version_id,alt:"First alt",caption:""});
    assert.deepEqual(blocks[3].attrs,{version_id:versions[1].version_id,alt:"",caption:"Second caption"});
    assert.deepEqual(blocks[4],source);
    assert.deepEqual(external,[]);

    await button("All articles").click();
    await page.getByRole("region",{name:"Articles",exact:true}).getByText(textArticle.title,{exact:true}).click();
    await page.getByText("Convert WordPress Classic text",{exact:true}).click();
    await button("Preview Classic conversion").click();
    await page.getByRole("status").filter({hasText:"Source held."}).waitFor();
    await page.getByRole("combobox",{name:"Interface language",exact:true}).selectOption("uk");
    await page.getByRole("status").filter({hasText:"Джерело залишено без змін."}).waitFor();
    await page.getByText("Рядок джерела 2 · Тег font · Атрибут color",{exact:true}).waitFor();
    assert.equal(textPreviews,1);
    await page.getByText("Переглянути джерело WordPress у рядку 2",{exact:true}).click();
    const sourceField = name => page.getByRole("textbox",{name,exact:true});
    const selectedText = field => field.evaluate(element => element.value.slice(element.selectionStart,element.selectionEnd));
    const ukrainianSource = sourceField("Оригінальна розмітка WordPress");
    assert.equal(await ukrainianSource.getAttribute("lang"),"en");
    assert.equal(await ukrainianSource.getAttribute("readonly"),"");
    assert.equal(await selectedText(ukrainianSource),heldLine);
    assert.equal(await page.locator("font").count(),0);
    await page.getByRole("combobox",{name:"Мова інтерфейсу",exact:true}).selectOption("en");
    assert.equal(await selectedText(sourceField("Original WordPress markup")),heldLine);
    await page.getByRole("combobox",{name:"Interface language",exact:true}).selectOption("uk");
    await button("Переглянути перетворення Classic").click();
    await ukProposal.getByText("1 редагований блок. Початкове джерело WordPress залишається в чернетці.").waitFor();
    await button("Переглянути перетворення Classic").click();
    await ukProposal.getByText("5 редагованих блоків. Початкове джерело WordPress залишається в чернетці.").waitFor();
    assert.equal(await button("Переглянути перетворення із зіставленими зображеннями").count(),0);
  } finally {
    release();
    await browser.close();
  }
});
