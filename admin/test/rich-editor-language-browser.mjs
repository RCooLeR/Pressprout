import assert from "node:assert/strict";
import test from "node:test";
import {fileURLToPath} from "node:url";
import {build} from "esbuild";
import {chromium} from "playwright";

test("the rich editors keep marks, selection and drafts when the desk language changes", {timeout:60_000}, async () => {
  const {outputFiles} = await build({
    entryPoints:[fileURLToPath(new URL("../src/main.tsx", import.meta.url))],
    bundle:true, platform:"browser", format:"esm", write:false, jsx:"automatic",
  });
  const id = suffix => `10000000-0000-4000-8000-${String(suffix).padStart(12, "0")}`;
  const type = {type_id:id(2), key:"article", label:"Article"};
  const field = {id:id(3), key:"intro", label:"Introduction", kind:"text", text_editor:"html_source"};
  const article = {
    content_id:id(1), type_id:type.type_id, version:1, draft_revision:1, published_revision:0,
    title:"English edition", locale:"en", slug:"english-edition", schema_version:1,
    body:{format:"pressprout.blocks", version:1, list_blocks:[id(6)], blocks:[{id:id(4), type:"core.rich-text", version:1, attrs:{
      document:{type:"doc", content:[{type:"paragraph", content:[{type:"text", text:"Large and small"}]}]},
    }},{id:id(6),type:"core.list",version:1,attrs:{ordered:false,items:[{id:id(7),content:[
      {type:"text",text:"2",marks:[{type:"superscript"}]},
    ]}]}},{id:id(10),type:"core.heading",version:1,attrs:{level:3,text:"Old heading"}}]},
    values:[{field_id:field.id, value_id:id(5), state:"scalar", kind:"text",
      text_value:'<p><a href="/source" target="_blank" rel="sponsored"><sup>A second note.</sup></a></p>'}],
  };
  const path = "/api/v1/content/" + article.content_id;
  const requests = [];
  const writes = [];
  const browser = await chromium.launch({channel:process.env.PRESSPROUT_BROWSER_CHANNEL ?? "chrome"});
  try {
    const context = await browser.newContext({locale:"en-US"});
    const page = await context.newPage();
    await page.route("http://desk.localhost/**", route => {
      const request = route.request();
      const {pathname} = new URL(request.url());
      if (/^\/admin\/[^.]*$/.test(pathname)) return route.fulfill({contentType:"text/html",
        body:'<!doctype html><div id="pressprout-admin"></div><script type="module" src="/bundle.js"></script>'});
      if (pathname === "/bundle.js") return route.fulfill({contentType:"application/javascript", body:outputFiles[0].text});
      const method = request.method();
      requests.push({pathname, method});
      if (pathname === "/api/v1/session") return route.fulfill({json:{
        username:"editor", role:"editor", site_id:id(8), user_id:id(9), capabilities:["content"], public_origin:"https://public.example",
      }});
      if (pathname === "/api/v1/types") return route.fulfill({json:{items:[type]}});
      if (pathname === "/api/v1/types/" + type.type_id) return route.fulfill({json:{version:1, definition:{...type, fields:[field]}}});
      if (pathname === "/api/v1/content") return route.fulfill({json:{items:[article]}});
      if (pathname === path && method === "GET") return route.fulfill({json:article});
      if (pathname === path && method === "PUT") {
        const changes = request.postDataJSON();
        writes.push(changes);
        return route.fulfill({json:{...article, ...changes, version:2, draft_revision:2}});
      }
      return route.fulfill({json:{items:[], layouts:[]}});
    });
    const button = name => page.getByRole("button", {name, exact:true}).last();
    const textbox = name => page.getByRole("textbox", {name, exact:true});
    const language = name => page.getByRole("combobox", {name, exact:true});
    const reads = () => requests.filter(request => request.pathname === path && request.method === "GET").length;
    const select = (input, start, end) => input.evaluate(async (element, {start, end}) => {
      element.focus();
      const node = document.createTreeWalker(element, NodeFilter.SHOW_TEXT).nextNode();
      window.getSelection().setBaseAndExtent(node, start, node, end);
      await new Promise(resolve => requestAnimationFrame(() => requestAnimationFrame(resolve)));
    }, {start, end});
    page.setDefaultTimeout(5_000);
    await page.goto("http://desk.localhost/admin/");
    await page.locator(".ps-article-library").getByText(article.title, {exact:true}).click();
    assert.equal(await page.getByLabel("Slug", {exact:true}).evaluate(input => input.form.id), "article-draft-form");
    const structured = page.getByRole("button", {name:"Block editor", exact:true});
    if (await structured.getAttribute("aria-pressed") !== "true") await structured.click();
    await textbox("Rich text").focus();
    const englishEditor = textbox("Rich text");
    await select(englishEditor, 0, 5);
    const bodyElement = await englishEditor.elementHandle();
    await button("Bold").click();
    const interfaceLanguage = language("Interface language");
    const ukrainianSteps = await interfaceLanguage.evaluate(select =>
      [...select.options].findIndex(option => option.value === "uk") - select.selectedIndex);
    assert.ok(ukrainianSteps > 0);
    await interfaceLanguage.focus();
    for (let step = 0; step < ukrainianSteps; step++) await page.keyboard.press("ArrowDown");
    await page.keyboard.press("Enter");
    const bodyEditor = textbox("Форматований текст");
    await bodyEditor.waitFor();
    assert.equal(await bodyEditor.evaluate((current, original) => current === original, bodyElement), true);
    assert.equal(await bodyEditor.getAttribute("lang"), "en");
    assert.equal(await page.getByRole("group", {name:"Форматування — Форматований текст", exact:true}).getAttribute("aria-label"),
      "Форматування — Форматований текст");
    assert.equal(await bodyEditor.locator("strong").textContent(), "Large");
    await button("Верхній індекс").click();
    assert.equal(await bodyEditor.locator("strong sup").textContent(), "Large");
    await button("Посилання").click();
    const ukrainianURL = textbox("Адреса посилання");
    await ukrainianURL.fill("javascript:void(0)");
    await language("Відкривати посилання").selectOption("_blank");
    await textbox("Зв’язок посилання").fill("NoFollow ugc nofollow");
    await button("Застосувати посилання").click();
    await page.getByRole("alert").filter({hasText:"Введіть безпечну адресу посилання."}).waitFor();
    await language("Мова інтерфейсу").click();
    await language("Мова інтерфейсу").selectOption("en");
    assert.equal(await textbox("Link URL").inputValue(), "javascript:void(0)");
    assert.equal(await textbox("Link URL").getAttribute("aria-invalid"), "true");
    assert.equal(await language("Open link in").inputValue(), "_blank");
    assert.equal(await textbox("Link relationship").inputValue(), "NoFollow ugc nofollow");
    await textbox("Link URL").fill("/related");
    await button("Apply link").click();
    assert.equal(await englishEditor.locator("a[href='/related']").textContent(), "Large");
    assert.equal(await englishEditor.locator("a[href='/related']").getAttribute("target"), "_blank");
    assert.equal(await englishEditor.locator("a[href='/related']").getAttribute("rel"), "nofollow ugc noopener");
    await button("Subscript").click();
    assert.equal(await englishEditor.locator("a[href='/related'] sub").textContent(), "Large");
    assert.equal(await englishEditor.locator("sup").count(),0);

    await page.keyboard.press("End");
    const cdp = await context.newCDPSession(page);
    await cdp.send("Input.imeSetComposition", {text:"暫", selectionStart:1, selectionEnd:1});
    await englishEditor.getByText(/暫/).waitFor();
    await language("Interface language").selectOption("uk");
    assert.equal(await bodyEditor.evaluate((current, original) => current === original, bodyElement), true);
    await cdp.send("Input.insertText", {text:"語"});
    await bodyEditor.getByText(/語/).waitFor();
    assert.equal(await bodyEditor.textContent(), "Large and small語");
    assert.equal(reads(), 1);
    assert.equal(writes.length, 0);

    await button("Текст пункту").getByText("2",{exact:true}).waitFor();
    assert.equal(await button("Текст пункту").locator("sup").textContent(),"2");
    await button("Текст пункту").click();
    const item = textbox("Текст пункту");
    await select(item,0,1);
    await button("Нижній індекс").click();
    assert.equal(await item.locator("sub").textContent(),"2");
    assert.equal(await item.locator("sup").count(),0);

    await button("Introduction").click();
    const intro = textbox("Introduction");
    const introElement = await intro.elementHandle();
    assert.equal(await intro.getAttribute("lang"), "en");
    await select(intro, 0, 1);
    await page.getByRole("combobox", {name:"Стиль тексту", exact:true}).selectOption("2");
    await intro.getByRole("heading", {name:"A second note.", exact:true}).waitFor();
    assert.equal(await intro.locator("a").getAttribute("rel"), "sponsored noopener");
    await language("Мова інтерфейсу").selectOption("en");
    assert.equal(await intro.evaluate((current, original) => current === original, introElement), true);
    assert.equal(await page.getByRole("combobox", {name:"Text style", exact:true}).inputValue(), "2");
    await select(intro, 2, 3);
    await button("Link").click();
    assert.equal(await language("Open link in").inputValue(), "_blank");
    assert.equal(await textbox("Link relationship").inputValue(), "sponsored");
    await textbox("Link URL").fill("/updated");
    await button("Apply link").click();
    await button("Subscript").click();
    assert.equal(await intro.locator("a sub").textContent(),"A second note.");
    await language("Interface language").selectOption("uk");
    await button("Вихідний HTML").click();
    const source = textbox("Introduction · Вихідний HTML");
    const savedHTML = '<h2><a href="/updated" target="_blank" rel="sponsored"><sub>A second note.</sub></a></h2>';
    assert.equal(await source.inputValue(), savedHTML);
    assert.equal(await source.getAttribute("lang"), "en");

    const heading = page.locator('.ps-block[data-block-type="core.heading"]');
    const editHeading = heading.getByRole("button", {name:"Текст заголовка", exact:true});
    assert.equal(await textbox("Текст заголовка").inputValue(), "Old heading");
    // Selecting the heading shows its settings in the sidebar's Block tab.
    await textbox("Текст заголовка").focus();
    await button("Додати форматування заголовка").click();
    assert.equal(await editHeading.textContent(), "Old heading");
    await editHeading.click();
    const headingText = textbox("Текст заголовка");
    await select(headingText, 0, 3);
    await button("Курсив").click();
    assert.equal(await headingText.locator("em").textContent(), "Old");
    await button("Скасувати дію").click();
    assert.equal(await headingText.locator("em").count(), 0);
    await button("Повторити дію").click();
    await headingText.press("Escape");
    await page.getByRole("combobox", {name:"Рівень заголовка", exact:true}).selectOption("5");
    assert.equal(await editHeading.locator("em").textContent(), "Old");

    await button("Додати блок у кінці").click();
    await page.getByRole("dialog", {name:"Додати блок", exact:true}).getByRole("button", {name:"Заголовок", exact:true}).click();
    await editHeading.last().click();
    await headingText.fill("First");
    await headingText.press("End");
    await headingText.press("Enter");
    await headingText.pressSequentially("Second");
    await headingText.evaluate(element => {
      const data = new DataTransfer();
      data.setData("text/plain", " plus\nThird");
      element.dispatchEvent(new ClipboardEvent("paste", {bubbles:true, cancelable:true, clipboardData:data}));
    });
    assert.equal(await headingText.locator("p").count(), 1);
    await headingText.press("Escape");
    const saved = page.waitForResponse(response => new URL(response.url()).pathname === path && response.request().method() === "PUT");
    await button("Зберегти чернетку").click();
    await saved;
    await button("Зберегти чернетку").waitFor();
    assert.equal(writes.length, 1);
    assert.equal(reads(), 1);
    assert.equal(writes[0].values[0].text_value, savedHTML);
    const text = writes[0].body.blocks[0].attrs.document.content[0].content;
    assert.equal(text.map(run => run.text).join(""), "Large and small語");
    const linked = text.find(run => run.text.includes("Large"));
    assert.ok(linked.marks.some(mark => mark.type === "bold"));
    assert.deepEqual(linked.marks.find(mark => mark.type === "link").attrs,
      {href:"/related", target:"_blank", rel:"nofollow ugc"});
    assert.ok(linked.marks.some(mark=>mark.type==="subscript"));
    assert.ok(!linked.marks.some(mark=>mark.type==="superscript"));
    assert.deepEqual(writes[0].body.blocks[1].attrs.items[0],
      {id:id(7),content:[{type:"text",text:"2",marks:[{type:"subscript"}]}]});
    const [, , converted, added] = writes[0].body.blocks;
    assert.deepEqual(converted, {id:id(10), type:"core.heading", version:2, attrs:{level:5, document:{
      type:"doc", content:[{type:"paragraph", content:[{type:"text", text:"Old", marks:[{type:"italic"}]}, {type:"text", text:" heading"}]}],
    }}});
    assert.equal(added.type, "core.heading");
    assert.equal(added.version, 2);
    assert.deepEqual(added.attrs, {level:2, document:{type:"doc", content:[{type:"paragraph", content:[
      {type:"text", text:"First"}, {type:"hardBreak"}, {type:"text", text:"Second plus"},
      {type:"hardBreak"}, {type:"text", text:"Third"},
    ]}]}});
  } finally {
    await browser.close();
  }
});
