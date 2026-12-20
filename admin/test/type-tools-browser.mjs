import {auditExpandedLayout} from "./expanded-layout.mjs";
import assert from "node:assert/strict";
import "./conditional-field-defaults-browser.mjs";
import {fileURLToPath} from "node:url";
import test from "node:test";
import {build} from "esbuild";
import {chromium} from "playwright";

test("type registration and schema review preserve form state across language switches", {timeout:60_000}, async () => {
  const {outputFiles} = await build({
    stdin: {
      contents: `
        import {createRoot} from "react-dom/client";
        import {useState} from "react";
        import {DeskLanguageProvider, DeskLanguageSelect} from "./desk-language";
        import {TypeRegistration, TypeTools} from "./type-tools";
        function Harness() {
          const [selected, setSelected] = useState("");
          return <DeskLanguageProvider><DeskLanguageSelect />
            <TypeRegistration disabled={false} onCreated={schema => setSelected(schema.definition.type_id)} />
            <TypeTools selected={selected} maxBytes={2200000} disabled={false} onApplied={schema => setSelected(schema.definition.type_id)} />
          </DeskLanguageProvider>;
        }
        createRoot(document.querySelector("#root")).render(<Harness />);
      `,
      resolveDir: fileURLToPath(new URL("../src/", import.meta.url)),
      loader: "tsx",
    },
    bundle: true, platform: "browser", format: "esm", write: false, jsx: "automatic",
  });
  const origin = "http://desk.localhost";
  const source = {
    format: "pressprout.schema", version: 1, source_schema_version: 9,
    definition: {
      site_id: "10000000-0000-4000-8000-000000000001", type_id: "10000000-0000-4000-8000-000000000002",
      namespace: "fixture", key: "review", label: "Authored label {version}", fields: [],
    },
  };
  const fieldID = "10000000-0000-4000-8000-000000000003";
  const registered = Promise.withResolvers();
  const registerResponse = Promise.withResolvers();
  const reviewing = Promise.withResolvers();
  const reviewResponse = Promise.withResolvers();
  const requests = [];
  let previews = 0;
  let writes = 0;
  const browser = await chromium.launch({channel:process.env.PRESSPROUT_BROWSER_CHANNEL ?? "chrome"});
  try {
    const page = await browser.newPage({locale:"uk-UA"});
    page.setDefaultTimeout(5000);
    await page.route(origin + "/**", async route => {
      const request = route.request();
      const path = new URL(request.url()).pathname;
      if (path === "/") return route.fulfill({contentType:"text/html", body:'<div id="root"></div><script type="module" src="/bundle.js"></script>'});
      if (path === "/bundle.js") return route.fulfill({contentType:"application/javascript", body:outputFiles[0].text});
      const body = request.postDataJSON();
      const tag = request.headers()["if-match"];
      requests.push({path, method:request.method(), body, tag});
      if (path === "/api/v1/types") {
        registered.resolve();
        await registerResponse.promise;
        return route.fulfill({status:201, json:{version:1, definition:body}});
      }
      if (path !== "/api/v1/types/import") return route.fulfill({status:404});
      const type_id = body.target_type_id;
      if (body.preview) {
        previews++;
        if (previews === 1) {
          reviewing.resolve();
          await reviewResponse.promise;
          return route.fulfill({json:{action:"update", type_id, current_version:7}});
        }
        if (previews === 2) return route.fulfill({json:{action:"conflict", type_id, current_version:8, conflicts:[
          {code:"field_removed", field_id:fieldID}, {code:"constructor"},
        ]}});
        if (previews === 3) return route.fulfill({json:{action:"unchanged", type_id, current_version:8}});
        return route.fulfill({status:422, json:{detail:"Unrecognized response from target."}});
      }
      writes++;
      if (writes === 1) return route.fulfill({status:412, json:{detail:"This version has changed. Reload it before saving again."}});
      return route.fulfill({json:{action:"unchanged", type_id, schema:{version:8, definition:{...source.definition, type_id}}}});
    });
    const field = name => page.getByLabel(name,{exact:true});
    const text = label => page.getByText(label,{exact:true});
    const button = name => page.getByRole("button",{name,exact:true});
    await page.goto(origin);
    await field("Назва типу").fill("My authored type");
    await field("Простір імен").fill("testing");
    await field("Ключ типу").fill("record");
    await button("Створити тип").click();
    await registered.promise;
    await field("Мова інтерфейсу").selectOption("en");
    assert.equal(await field("Type label").inputValue(),"My authored type");
    assert.equal(await field("Namespace").inputValue(),"testing");
    assert.equal(await field("Type key").inputValue(),"record");
    assert(await button("Create type").isDisabled());
    assert.equal(requests.length,1);
    assert.match(requests[0].body.type_id,/^[a-f0-9-]{36}$/);
    assert.deepEqual(requests[0].body,{type_id:requests[0].body.type_id,label:"My authored type",namespace:"testing",key:"record",fields:[]});
    registerResponse.resolve();
    await text("Content type created.").waitFor();
    await field("Interface language").selectOption("uk");
    await text("Тип вмісту створено.").waitFor();
    assert.equal(await page.getByRole("link",{name:"Експортувати активну схему"}).getAttribute("href"),
      "/api/v1/types/" + requests[0].body.type_id + "/export");

    await text("Імпортувати схему").click();
    const file = buffer => ({name:"schema.json", mimeType:"application/json", buffer:Buffer.from(buffer)});
    await field("Файл експорту схеми").setInputFiles(file("{}"));
    await text("Виберіть підтримуваний файл експорту схеми Pressprout.").waitFor();
    await field("Мова інтерфейсу").selectOption("en");
    await text("Select a supported Pressprout schema export.").waitFor();
    const encoded = JSON.stringify(source);
    const full = encoded + " ".repeat(2200000 - Buffer.byteLength(encoded));
    await field("Schema export file").setInputFiles(file(full + " "));
    await text("Choose a schema export no larger than 2200000 bytes.").waitFor();
    await field("Schema export file").setInputFiles(file(full));
    await text("Authored label {version}").waitFor();
    await page.getByText(/Source version 9/).waitFor();
    const destination = field("Destination type ID");
    assert.equal(await destination.getAttribute("placeholder"),source.definition.type_id);
    await button("Use a new ID").click();
    const destinationID = await destination.inputValue();
    assert.match(destinationID,/^[a-f0-9-]{36}$/);
    assert.notEqual(destinationID,source.definition.type_id);
    await button("Review import").click();
    await reviewing.promise;
    await field("Interface language").selectOption("uk");
    assert.equal(await field("ID цільового типу").inputValue(),destinationID);
    assert(await button("Переглянути імпорт").isDisabled());
    assert.equal(requests.length,2);
    assert.deepEqual(requests[1].body,{...source,target_type_id:destinationID,preview:true});
    reviewResponse.resolve();
    await text("Можна оновити активну схему.").waitFor();
    await field("Мова інтерфейсу").selectOption("en");
    assert.equal(requests.length,2);
    await auditExpandedLayout(page, "Content type import preview");
    await button("Apply reviewed schema").click();
    await text("This version has changed. Reload it before saving again.").waitFor();
    const conflicts = page.getByRole("list",{name:"Import conflicts",exact:true});
    await conflicts.getByText(fieldID,{exact:true}).waitFor();
    await field("Interface language").selectOption("uk");
    const localizedConflicts = page.getByRole("list",{name:"Конфлікти імпорту",exact:true});
    await localizedConflicts.getByText(/Наявне поле було б видалено/).waitFor();
    assert.equal(await localizedConflicts.locator("code").allTextContents().then(values => values.join(",")),fieldID + ",constructor");
    assert.equal(await button("Застосувати перевірену схему").count(),0);
    assert.deepEqual(requests.slice(2).map(({body,tag}) => [body.preview,tag]),[[false,'"7"'],[true,undefined]]);

    await button("Переглянути імпорт").click();
    await text("Збігається з активною схемою.").waitFor();
    await button("Застосувати перевірену схему").click();
    await text("Активна схема вже збігається з цим експортом.").waitFor();
    await field("Мова інтерфейсу").selectOption("en");
    await text("The active schema already matches this export.").waitFor();
    assert.equal(requests.at(-1).tag,'"8"');
    assert.equal(await field("Destination type ID").inputValue(),destinationID);
    await button("Review import").click();
    await text("Unrecognized response from target.").waitFor();
    await field("Interface language").selectOption("uk");
    await page.getByRole("alert").filter({hasText:"Помилка API (422)."}).waitFor();
    assert.equal(await text("Unrecognized response from target.").getAttribute("lang"),"en");
    assert.equal(requests.length,7);
    assert(requests.every(({method}) => method === "POST"));
  } finally {
    registerResponse.resolve();
    reviewResponse.resolve();
    await browser.close();
  }
});
