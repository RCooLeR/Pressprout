import {auditExpandedLayout} from "./expanded-layout.mjs";
import assert from "node:assert/strict";
import test from "node:test";
import {fileURLToPath} from "node:url";
import {build} from "esbuild";
import {chromium} from "playwright";

test("conditional defaults follow schema order and scope only when a new value is added", {timeout:60_000}, async () => {
  // An empty field shows its input at once; "Use default" adds the default that applies now.
  const id = number => `00000000-0000-4000-8000-${String(number).padStart(12,"0")}`;
  const type = {type_id:id(99),key:"article",label:"Article"};
  const flag = {id:id(1),key:"featured",label:"Featured",kind:"boolean"};
  const panels = {id:id(2),key:"panels",label:"Panels",kind:"container",layout:"repeater"};
  const mode = {id:id(3),parent_id:panels.id,key:"mode",label:"Mode",kind:"text"};
  const caption = {id:id(4),parent_id:panels.id,key:"caption",label:"Caption",kind:"text",editor_default:"Static fallback"};
  const serial = {id:id(5),key:"serial",label:"Serial",kind:"integer"};
  const conditional = (value, controller=mode.id, predicate="news")=>[{when:[[{field_id:controller,operator:"==",value:predicate}]],value}];
  const blank = {id:id(60),parent_id:panels.id,key:"subtitle",label:"Subtitle",kind:"text",
    conditional_defaults:conditional("Future copy",mode.id,"future")};
  const checked = {id:id(61),parent_id:panels.id,key:"checked",label:"Checked by default",kind:"boolean",editor_default:true,
    conditional_defaults:conditional(false)};
  const choices = {id:id(62),parent_id:panels.id,key:"options",label:"Choices",kind:"json",choice_list:true,
    choices:[{value:"first",label:"First choice"}],editor_default:["first"],conditional_defaults:conditional([])};
  let definition = {...type,site_id:id(98),namespace:"desk",fields:[flag,panels,mode,caption,serial,blank,checked,choices]};
  let version = 7;
  const initial = [
    {field_id:flag.id,value_id:id(6),kind:"boolean",state:"scalar",ordinal:0,boolean_value:true},
    {field_id:serial.id,value_id:id(7),kind:"integer",state:"scalar",ordinal:1,integer_value:"EXACT_INTEGER"},
  ];
  for (const [index,text] of ["news","feature","news","","","bulletin"].entries()) {
    const row = id(10+index);
    initial.push({field_id:panels.id,value_id:row,row_id:id(20+index),kind:"container",state:"container",ordinal:index+2,layout:"repeater"});
    initial.push({field_id:mode.id,value_id:id(30+index),parent_value_id:row,kind:"text",state:"scalar",text_value:text});
    if (index === 2) initial.push({field_id:caption.id,value_id:id(49),parent_value_id:row,kind:"text",state:"scalar",ordinal:1,text_value:"Saved caption"});
  }
  const document = JSON.stringify(initial).replace('"EXACT_INTEGER"',"9007199254740997");
  const {outputFiles} = await build({stdin:{
    contents:`import {useState} from 'react';
      import {createRoot} from 'react-dom/client';
      import {api} from './src/api';
      import {DeskLanguageProvider, DeskLanguageSelect} from './src/desk-language';
      import {SchemaEditor} from './src/schema';
      import {FieldsEditor} from './src/fields';
      const type = ${JSON.stringify(type)};
      const initial = ${JSON.stringify(document)};
      const unrestricted = new Set();
      function Fixture() {
        const [fields,setFields] = useState();
        const [values,setValues] = useState(initial);
        const [saved,setSaved] = useState(initial);
        const [identifier,setIdentifier] = useState(0);
        return <><DeskLanguageSelect/>
          <button onClick={async ()=>setFields((await api('/types/'+type.type_id)).definition.fields)}>Open working fields</button>
          {fields ? <>
            <FieldsEditor key={identifier} fields={fields} restricted={unrestricted} restrictedStructure={unrestricted} referenceScope="fixture"
              document={values} locale="en" disabled={false} update={setValues}/>
            <button onClick={()=>setSaved(values)}>Save working values</button>
            <button onClick={()=>{setValues(saved);setIdentifier(identifier+1);}}>Reopen saved values</button>
            <div hidden data-testid="wire-values">{values}</div>
          </> : <SchemaEditor types={[type]} onSaved={()=>{}} onDirty={()=>{}}/>}
        </>;
      }
      createRoot(document.getElementById('fixture')).render(<DeskLanguageProvider><Fixture/></DeskLanguageProvider>);`,
    loader:"tsx",resolveDir:fileURLToPath(new URL("..",import.meta.url)),
  },bundle:true,platform:"browser",format:"esm",write:false,jsx:"automatic"});
  const origin = "http://desk.localhost";
  const browser = await chromium.launch({channel:process.env.PRESSPROUT_BROWSER_CHANNEL ?? "chrome"});
  const writes = [];
  try {
    const page = await browser.newPage({locale:"en-US"});
    page.setDefaultTimeout(5_000);
    await page.route(origin+"/**",async route=>{
      const request=route.request();
      const path=new URL(request.url()).pathname;
      if (path === "/") return route.fulfill({contentType:"text/html",
        body:'<!doctype html><div id="fixture"></div><script type="module" src="/bundle.js"></script>'});
      if (path === "/bundle.js") return route.fulfill({contentType:"application/javascript",body:outputFiles[0].text});
      if (path !== "/api/v1/types/"+type.type_id) return route.fulfill({json:{items:[]}});
      if (request.method() === "PUT") {
        writes.push(request.headers()["if-match"]);
        definition = request.postDataJSON();
        version++;
      }
      return route.fulfill({json:{version,definition}});
    });
    const byButton = (target,name)=>target.getByRole("button",{name,exact:true});
    const group = (target,name)=>target.getByRole("group",{name,exact:true});
    const field = (target,name)=>target.getByLabel(name,{exact:true});
    await page.goto(origin);
    // Field rows start closed; the builder opens them all at once.
    await byButton(page,"Expand all fields").click();
    const schemaCaption = group(page,"Caption");
    await schemaCaption.getByText("Conditional editor defaults",{exact:true}).click();
    const rule = number=>group(schemaCaption,"Rule "+number);
    await byButton(schemaCaption,"Add conditional rule").click();
    await field(rule(1),"Condition field").selectOption(mode.id);
    await field(rule(1),"Comparison").selectOption("!=empty");
    await field(rule(1),"Default value").fill("Any mode");
    await byButton(schemaCaption,"Add conditional rule").click();
    await field(rule(2),"Condition field").selectOption(mode.id);
    await field(rule(2),"Comparison value").fill("news");
    await byButton(rule(2),"Add condition").click();
    await group(rule(2),"Group 1").getByLabel("Condition field",{exact:true}).nth(1).selectOption(flag.id);
    await byButton(rule(2),"Add alternative group").click();
    const alternative = group(rule(2),"Group 2");
    await field(alternative,"Condition field").selectOption(mode.id);
    await field(alternative,"Comparison value").fill("bulletin");
    await field(rule(2),"Default value").fill("Specific mode");
    await byButton(rule(2),"Move rule 2 up").click();
    await byButton(schemaCaption,"Add conditional rule").click();
    await field(rule(3),"Condition field").selectOption(flag.id);
    await field(rule(3),"Default value").fill("Enclosing checkbox");
    await byButton(schemaCaption,"Add conditional rule").click();
    await byButton(rule(4),"Remove rule 4").click();
    await page.getByRole("combobox",{name:"Interface language",exact:true}).selectOption("uk");
    assert.equal(await byButton(schemaCaption,"Додати умовне правило").isVisible(),true);
    await page.getByRole("combobox",{name:"Мова інтерфейсу",exact:true}).selectOption("en");
    await field(rule(1),"Default value").fill("&".repeat(11_000));
    await byButton(page,"Save schema").click();
    await page.getByRole("alert").filter({hasText:"Conditional rules for one field must fit in 64 KiB of JSON."}).waitFor();
    assert.deepEqual(writes,[]);
    await field(rule(1),"Default value").fill("Specific mode");
    await auditExpandedLayout(page, "Content type nested conditional rules");
    await byButton(page,"Save schema").click();
    await page.getByRole("status").filter({hasText:"Schema updated."}).waitFor();
    assert.deepEqual(writes,['"7"']);
    assert.deepEqual(definition.fields.find(field=>field.id===caption.id).conditional_defaults,[
      {when:[[{field_id:mode.id,operator:"==",value:"news"},{field_id:flag.id,operator:"==",value:"1"}],
        [{field_id:mode.id,operator:"==",value:"bulletin"}]],value:"Specific mode"},
      {when:[[{field_id:mode.id,operator:"!=empty"}]],value:"Any mode"},
      {when:[[{field_id:flag.id,operator:"==",value:"1"}]],value:"Enclosing checkbox"},
    ]);

    await byButton(page,"Open working fields").click();
    // Six rows start closed.
    await byButton(page,"Expand all").click();
    const row = number=>group(page,"Panels · Row "+number);
    for (const [number,value] of [[1,"Specific mode"],[2,"Any mode"],[4,"Enclosing checkbox"],[6,"Specific mode"]]) {
      assert.equal(await field(row(number),"Caption").inputValue(),"");
      assert.equal(await field(row(number),"Caption").getAttribute("placeholder"),value);
      await byButton(row(number),"Use default for Caption").click();
      assert.equal(await field(row(number),"Caption").inputValue(),value);
      assert.equal(await byButton(row(number),"Use default for Caption").count(),0);
    }
    // No rule applies to Subtitle here and it has no plain default: nothing to offer.
    assert.equal(await byButton(row(1),"Use default for Subtitle").count(),0);
    assert.equal(await field(row(1),"Subtitle").inputValue(),"");
    await byButton(row(1),"Use default for Checked by default").click();
    assert.equal(await field(row(1),"Checked by default").isChecked(),false);
    await byButton(row(1),"Use default for Choices").click();
    assert.equal(await field(row(1),"First choice").isChecked(),false);
    assert.equal(await field(row(3),"Caption").inputValue(),"Saved caption");
    await page.getByRole("checkbox",{name:"Featured",exact:true}).uncheck();
    await field(row(1),"Mode").fill("feature");
    await field(row(1),"Caption").fill("Manually edited caption");
    await byButton(row(5),"Use default for Caption").click();
    assert.equal(await field(row(5),"Caption").inputValue(),"Static fallback");
    assert.equal(await field(row(4),"Caption").inputValue(),"Enclosing checkbox");
    await byButton(page,"Save working values").click();
    await field(row(3),"Caption").fill("Temporary local edit");
    await byButton(page,"Reopen saved values").click();
    await byButton(page,"Expand all").click();
    assert.equal(await field(row(1),"Caption").inputValue(),"Manually edited caption");
    assert.equal(await field(row(3),"Caption").inputValue(),"Saved caption");
    assert.equal(await field(row(4),"Caption").inputValue(),"Enclosing checkbox");
    const wire = await page.getByTestId("wire-values").textContent();
    assert.match(wire,/"integer_value":\s*9007199254740997/);
    const values = JSON.parse(wire);
    for (const number of [1,2,4,5,6]) {
      assert.equal(values.find(value=>value.field_id===caption.id&&value.parent_value_id===id(9+number)).ordinal,1);
    }
  } finally { await browser.close(); }
});
