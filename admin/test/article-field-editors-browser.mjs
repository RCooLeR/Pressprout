import assert from "node:assert/strict";
import test from "node:test";
import {fileURLToPath} from "node:url";
import {build} from "esbuild";
import {chromium} from "playwright";

test("article fields persist native colors, dates, precise instants and code/HTML edits", {timeout:60_000}, async () => {
  const {outputFiles} = await build({entryPoints:[fileURLToPath(new URL("../src/main.tsx",import.meta.url))],
    bundle:true,platform:"browser",format:"esm",write:false,jsx:"automatic"});
  const origin="http://desk.localhost";
  const id=number=>`40000000-0000-4000-8000-${String(number).padStart(12,"0")}`;
  const type={type_id:id(1),key:"article",label:"Article"};
  const fields=[
    {id:id(10),key:"accent",label:"Accent",kind:"text",text_editor:"color"},
    {id:id(11),key:"event_date",label:"Event date",kind:"date"},
    {id:id(12),key:"event_time",label:"Event time",kind:"instant"},
    {id:id(13),key:"snippet",label:"Snippet",kind:"text",text_editor:"code"},
    {id:id(14),key:"introduction",label:"Introduction",kind:"text",text_editor:"html_source"},
  ];
  const scalar=(field,key,value)=>({field_id:id(field),value_id:id(field+20),kind:fields.find(item=>item.id===id(field)).kind,
    state:"scalar",ordinal:field-10,[key]:value});
  const precise="2027-01-02T09:30:45.123456789+02:00";
  let article={content_id:id(2),type_id:type.type_id,version:1,draft_revision:1,schema_version:1,
    title:"Field entry regression",slug:"field-entry-regression",locale:"en",visibility:"public",
    body:{format:"pressprout.blocks",version:1,blocks:[]},values:[
      scalar(10,"text_value","#112233"),scalar(11,"date_value","2027-01-02"),scalar(12,"instant_value",precise),
      scalar(13,"text_value",'const message = "hello";'),scalar(14,"text_value","<p>Original introduction</p>"),
    ]};
  const contentPath="/api/v1/content/"+article.content_id;
  const writes=[];
  const browser=await chromium.launch({channel:process.env.PRESSPROUT_BROWSER_CHANNEL ?? "chrome"});
  try {
    const page=await browser.newPage({locale:"en-US",timezoneId:"America/New_York"});
    page.setDefaultTimeout(5000);
    await page.route(origin+"/**",async route=>{
      const request=route.request(),path=new URL(request.url()).pathname;
      const reply=json=>route.fulfill({json});
      if (/^\/admin\/[^.]*$/.test(path)) return route.fulfill({contentType:"text/html",
        body:'<!doctype html><div id="pressprout-admin"></div><script type="module" src="/bundle.js"></script>'});
      if (path==="/bundle.js") return route.fulfill({contentType:"application/javascript",body:outputFiles[0].text});
      if (path==="/api/v1/session") return reply({username:"author",role:"editor",can_edit:true,can_operate:false,public_origin:"https://public.example"});
      if (path==="/api/v1/types") return reply({items:[type]});
      if (path==="/api/v1/types/"+type.type_id) return reply({version:1,definition:{...type,fields}});
      if (path==="/api/v1/content") return reply({items:[article]});
      if (path===contentPath) {
        if (request.method()==="PUT") {
          assert.equal(request.headers()["if-match"],`"${article.version}"`);
          const payload=request.postDataJSON(); writes.push(payload);
          article={...article,...payload,version:article.version+1,draft_revision:article.draft_revision+1};
        }
        return reply(article);
      }
      if (path.endsWith("/schedule")) return route.fulfill({status:404});
      return reply({items:[],layouts:[]});
    });
    const field=name=>page.getByLabel(name,{exact:true});
    const button=name=>page.getByRole("button",{name,exact:true});
    const value=(write,number,key)=>write.values.find(item=>item.field_id===id(number))[key];
    async function open() {
      await page.goto(origin+"/admin/");
      await page.locator(".ps-article-library").getByText(article.title,{exact:true}).click();
      await field("Accent").waitFor();
    }
    async function save() {
      await button("Save draft").click();
      await page.getByText("Draft saved.",{exact:true}).waitFor();
    }
    await open();
    assert.equal(await field("Choose color for Accent").getAttribute("type"),"color");
    assert.equal(await field("Event date").getAttribute("type"),"date");
    assert.equal(await field("Event time (UTC)").getAttribute("type"),"datetime-local");
    assert.equal(await field("Event time (UTC)").inputValue(),"2027-01-02T07:30:45");
    await field("Choose color for Accent").fill("#abcdef");
    assert.equal(await field("Accent").inputValue(),"#abcdef");
    await field("Event date").fill("2028-02-29");
    await save();
    assert.equal(value(writes[0],10,"text_value"),"#abcdef");
    assert.equal(value(writes[0],11,"date_value"),"2028-02-29");
    assert.equal(value(writes[0],12,"instant_value"),precise,"unrelated edits must preserve the exact stored instant");
    await open();
    assert.equal(await field("Accent").inputValue(),"#abcdef");
    assert.equal(await field("Event date").inputValue(),"2028-02-29");
    await field("Event time (UTC)").fill("2027-02-03T08:35:50");
    const code=field("Snippet");
    await code.fill('const message = "updated";');
    await code.evaluate(input=>{input.focus();input.setSelectionRange(6,13);});
    await code.press("ArrowRight");
    await code.pressSequentially("Text");
    assert.equal(await code.inputValue(),'const messageText = "updated";');
    assert.deepEqual(await code.evaluate(input=>[input.selectionStart,input.selectionEnd]),[17,17]);
    const htmlMode=page.getByRole("group",{name:"Introduction editing mode",exact:true});
    await htmlMode.getByRole("button",{name:"HTML source",exact:true}).click();
    const html=field("Introduction · HTML source");
    await html.fill('<p class="lead">Source-only markup</p>');
    assert.equal(await htmlMode.getByRole("button",{name:"Visual",exact:true}).isDisabled(),true);
    let source='<p>Café &amp; notes</p>\n<p>Second paragraph.</p>';
    await html.fill(source);
    await html.evaluate(input=>{input.focus();input.setSelectionRange(3,7);});
    await html.press("ArrowRight");
    await html.pressSequentially("!");
    source=source.replace("Café","Café!");
    assert.equal(await html.inputValue(),source);
    assert.deepEqual(await html.evaluate(input=>[input.selectionStart,input.selectionEnd]),[8,8]);
    await htmlMode.getByRole("button",{name:"Visual",exact:true}).click();
    await field("Introduction").waitFor();
    await htmlMode.getByRole("button",{name:"HTML source",exact:true}).click();
    assert.equal(await html.inputValue(),source,"switching modes without edits preserves source spelling");
    await save();
    assert.equal(value(writes[1],12,"instant_value"),"2027-02-03T08:35:50.123456789Z");
    assert.equal(value(writes[1],13,"text_value"),'const messageText = "updated";');
    assert.equal(value(writes[1],14,"text_value"),source);
    await open();
    assert.equal(await field("Event time (UTC)").inputValue(),"2027-02-03T08:35:50");
    await page.getByText("Exact timestamp",{exact:true}).click();
    assert.equal(await field("Event time").inputValue(),"2027-02-03T08:35:50.123456789Z");
    assert.equal(await field("Snippet").inputValue(),'const messageText = "updated";');
    await page.getByRole("group",{name:"Introduction editing mode",exact:true}).getByRole("button",{name:"HTML source",exact:true}).click();
    assert.equal(await field("Introduction · HTML source").inputValue(),source);
  } finally {await browser.close();}
});
