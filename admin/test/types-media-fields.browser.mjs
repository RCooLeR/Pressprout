import assert from "node:assert/strict";
import test from "node:test";
import {fileURLToPath} from "node:url";
import {build} from "esbuild";
import {chromium} from "playwright";

// Image, file and gallery fields in the article editor pick library versions in the media
// picker: a single image, a file of any type, and several gallery images at once, skipping those
// already in the gallery and stopping at the gallery's maximum.
const id = number => `72000000-0000-4000-8000-${String(number).padStart(12, "0")}`;
const version = (number, name, type = "image/png") => ({file_id:id(100 + number), version_id:id(number), name, bytes:1000 + number,
  detected_type:type, created_at:"2026-11-28T10:00:00Z", editorial:true});
const library = [version(1, "reading-room.png"), version(2, "east-wing.png"), version(3, "garden.png"), version(4, "plan.pdf", "application/pdf"), version(5, "trail.png")];

test("image, file and gallery fields use the media picker", {timeout:60_000}, async () => {
  const photo = {id:id(10), key:"photo", label:"Photo", kind:"reference", reference_editor:"image"};
  const plan = {id:id(11), key:"plan", label:"Site plan", kind:"reference", reference_editor:"file"};
  const gallery = {id:id(12), key:"gallery", label:"Gallery", kind:"reference", reference_editor:"image", reference_list:true, max_rows:3};
  const initial = [{field_id:gallery.id, value_id:id(20), kind:"reference", state:"scalar", ordinal:0, reference_value:id(1)}];
  const {outputFiles} = await build({stdin:{contents:`import {useState} from "react";
      import {createRoot} from "react-dom/client";
      import {DeskLanguageProvider} from "./src/desk-language";
      import {FieldsEditor} from "./src/fields";
      const session = {username:"editor", role:"editor", public_origin:"https://public.example", capabilities:["content"]};
      const fields = ${JSON.stringify([photo, plan, gallery])};
      const none = new Set();
      function Fixture() {
        const [values, setValues] = useState(${JSON.stringify(JSON.stringify(initial))});
        // Inside a form, as in the article editor: the picker's search must not submit the draft.
        return <form className="ps-admin" onSubmit={event => { event.preventDefault(); window.draftSubmits = (window.draftSubmits ?? 0) + 1; }}>
          <FieldsEditor fields={fields} restricted={none} restrictedStructure={none} referenceScope="fixture"
          document={values} locale="en" disabled={false} update={setValues} session={session}/>
          <output data-testid="wire">{values}</output></form>;
      }
      createRoot(document.getElementById("fixture")).render(<DeskLanguageProvider><Fixture/></DeskLanguageProvider>);`,
    loader:"tsx", resolveDir:fileURLToPath(new URL("..", import.meta.url))}, bundle:true, platform:"browser", format:"esm", write:false, jsx:"automatic"});
  const origin = "http://fields.localhost";
  const requests = [];
  const browser = await chromium.launch({channel:process.env.PRESSPROUT_BROWSER_CHANNEL ?? "chrome"});
  try {
    const page = await browser.newPage({locale:"en-US"});
    page.setDefaultTimeout(5000);
    const errors = [];
    page.on("pageerror", error => errors.push(error.message));
    await page.route(origin + "/**", route => {
      const url = new URL(route.request().url());
      if (url.pathname === "/") return route.fulfill({contentType:"text/html", body:'<!doctype html><div id="fixture"></div><script type="module" src="/bundle.js"></script>'});
      if (url.pathname === "/bundle.js") return route.fulfill({contentType:"application/javascript", body:outputFiles[0].text});
      requests.push(url.pathname + url.search);
      if (url.pathname === "/api/v1/media/selections/summaries") {
        const ids = url.searchParams.get("ids").split(",");
        return route.fulfill({json:{items:library.filter(item => ids.includes(item.version_id))}});
      }
      if (url.pathname === "/api/v1/media/selections") {
        const kind = url.searchParams.get("kind");
        return route.fulfill({json:{items:library.filter(item => item.name.startsWith(url.searchParams.get("prefix") ?? "") && (kind !== "image" || item.detected_type.startsWith("image/")))}});
      }
      if (/\/texts$/.test(url.pathname)) return route.fulfill({json:{locale:url.searchParams.get("locale"), alt:"", caption:"Library caption", revision:1}});
      return route.fulfill({status:404, json:{detail:"Not found"}});
    });
    await page.goto(origin);
    const wire = async () => JSON.parse(await page.getByTestId("wire").textContent());
    const button = (scope, name) => scope.getByRole("button", {name, exact:true});

    // Empty image and file fields show their picker at once.
    const photoField = page.getByRole("group", {name:"Photo", exact:true});
    await photoField.getByText("No image selected").waitFor();
    await button(photoField, "Choose image").click();
    let dialog = page.getByRole("dialog", {name:"Photo"});
    await dialog.getByLabel("Search media", {exact:true}).fill("east");
    await button(dialog, "Search").click();
    await page.waitForTimeout(200);
    assert.equal(await page.evaluate(() => window.draftSubmits ?? 0), 0, "the picker search stays out of the draft form");
    assert.ok(requests.some(request => request.includes("prefix=east")), requests.join("\n"));
    await button(dialog, "east-wing.png").click();
    await button(dialog, "Use this image").click();
    await dialog.waitFor({state:"detached"});
    await photoField.getByText("east-wing.png").first().waitFor();
    assert.equal((await wire()).find(value => value.field_id === photo.id).reference_value, id(2));
    // Removing an optional image leaves the field without a value.
    await button(photoField, "Remove image").click();
    assert.equal((await wire()).some(value => value.field_id === photo.id), false);
    await photoField.getByText("No image selected").waitFor();

    const planField = page.getByRole("group", {name:"Site plan", exact:true});
    await button(planField, "Choose file").click();
    dialog = page.getByRole("dialog", {name:"Site plan"});
    await button(dialog, "plan.pdf").click();
    await button(dialog, "Use this file").click();
    await planField.getByText("plan.pdf").first().waitFor();
    assert.ok(requests.includes("/api/v1/media/selections?limit=40&kind=file") || requests.some(request => request.startsWith("/api/v1/media/selections?") && request.includes("kind=file")), requests.join("\n"));

    const galleryField = page.getByRole("group", {name:"Gallery", exact:true});
    await galleryField.getByText("reading-room.png").first().waitFor();
    await button(galleryField, "Add image to Gallery").click();
    dialog = page.getByRole("dialog", {name:"Add image to Gallery"});
    assert.equal(await button(dialog, "reading-room.png").isDisabled(), true, "an image already in the gallery cannot be picked again");
    for (const name of ["garden.png", "east-wing.png"]) {
      await dialog.getByLabel("Search media").fill(name);
      await button(dialog, "Search").click();
      await button(dialog, "reading-room.png").waitFor({state:"detached"});
      await button(dialog, name).click();
    }
    await dialog.getByText("2 of 2 selected").waitFor();
    const search = async name => {
      await dialog.getByLabel("Search media").fill(name);
      await button(dialog, "Search").click();
      await button(dialog, name).waitFor();
    };
    await search("trail.png");
    assert.equal(await button(dialog, "trail.png").isDisabled(), true);
    await search("east-wing.png");
    await button(dialog, "east-wing.png").click();
    await search("trail.png");
    await button(dialog, "trail.png").click();
    await button(dialog, "trail.png").click();
    await search("east-wing.png");
    await button(dialog, "east-wing.png").click();
    await button(dialog, "Add to gallery").click();
    await dialog.waitFor({state:"detached"});
    const images = (await wire()).filter(value => value.field_id === gallery.id).sort((a, b) => Number(a.ordinal) - Number(b.ordinal));
    assert.deepEqual(images.map(value => value.reference_value), [id(1), id(3), id(2)]);
    assert.equal(await button(galleryField, "Add image to Gallery").count(), 0, "a full gallery offers no more images");
    await button(galleryField, "Move Gallery image 3 up").click();
    const moved = (await wire()).filter(value => value.field_id === gallery.id).sort((a, b) => Number(a.ordinal) - Number(b.ordinal));
    assert.deepEqual(moved.map(value => value.reference_value), [id(1), id(2), id(3)]);
    // Replacing one image keeps its place and identity; the others cannot be picked twice.
    const first = galleryField.getByRole("group", {name:"Gallery image 1", exact:true});
    await button(first, "Replace image").click();
    dialog = page.getByRole("dialog", {name:"Gallery image 1"});
    assert.equal(await button(dialog, "east-wing.png").isDisabled(), true);
    await button(dialog, "trail.png").click();
    await button(dialog, "Use this image").click();
    await dialog.waitFor({state:"detached"});
    const replaced = (await wire()).filter(value => value.field_id === gallery.id).sort((a, b) => Number(a.ordinal) - Number(b.ordinal));
    assert.deepEqual(replaced.map(value => [value.value_id, value.reference_value]), [[id(20), id(5)], ...moved.slice(1).map(value => [value.value_id, value.reference_value])]);
    assert.deepEqual(errors, []);
  } finally {
    await browser.close();
  }
});

test("first media pick, list clear, or repeater row inside an unused group creates its enclosing groups", {timeout:60_000}, async () => {
  const reqGroup = {id:id(30), key:"req_img", label:"Required image group", kind:"container", layout:"group", required:true, max_rows:1};
  const reqPic = {id:id(31), parent_id:reqGroup.id, key:"pic", label:"Hero photo", kind:"reference", reference_editor:"image", reference_list:true, max_rows:1};
  const optGroup = {id:id(32), key:"opt_img", label:"Optional image group", kind:"container", layout:"group", max_rows:1};
  const optPic = {id:id(33), parent_id:optGroup.id, key:"pic", label:"Side photo", kind:"reference", reference_editor:"image", reference_list:true, max_rows:1};
  const galGroup = {id:id(34), key:"gal_group", label:"Gallery group", kind:"container", layout:"group", max_rows:1};
  const galList = {id:id(35), parent_id:galGroup.id, key:"gallery", label:"Album", kind:"reference", reference_editor:"image", reference_list:true, max_rows:3};
  const repGroup = {id:id(36), key:"rep_group", label:"Repeater group", kind:"container", layout:"group", max_rows:1};
  const rep = {id:id(37), parent_id:repGroup.id, key:"items", label:"Items", kind:"container", layout:"repeater"};
  const repText = {id:id(38), parent_id:rep.id, key:"caption", label:"Caption", kind:"text"};
  const outerGroup = {id:id(39), key:"outer", label:"Outer group", kind:"container", layout:"group", max_rows:1};
  const innerGroup = {id:id(40), parent_id:outerGroup.id, key:"inner", label:"Inner group", kind:"container", layout:"group", max_rows:1};
  const nestedPic = {id:id(41), parent_id:innerGroup.id, key:"pic", label:"Nested photo", kind:"reference", reference_editor:"image", reference_list:true, max_rows:1};
  const blocks = {id:id(42), key:"blocks", label:"Blocks", kind:"container", layout:"blocks", one_layout:true};
  const cardLayout = {id:id(43), parent_id:blocks.id, key:"card", label:"Card", kind:"container", layout:"card"};
  const cardGroup = {id:id(44), parent_id:cardLayout.id, key:"media", label:"Card media", kind:"container", layout:"group", max_rows:1};
  const cardPic = {id:id(45), parent_id:cardGroup.id, key:"pic", label:"Card photo", kind:"reference", reference_editor:"image", reference_list:true, max_rows:1};

  const fields = [reqGroup, reqPic, optGroup, optPic, galGroup, galList, repGroup, rep, repText, outerGroup, innerGroup, nestedPic, blocks, cardLayout, cardGroup, cardPic];
  const {outputFiles} = await build({stdin:{contents:`import {useState} from "react";
      import {createRoot} from "react-dom/client";
      import {DeskLanguageProvider} from "./src/desk-language";
      import {FieldsEditor} from "./src/fields";
      const session = {username:"editor", role:"editor", public_origin:"https://public.example", capabilities:["content"]};
      const fields = ${JSON.stringify(fields)};
      function Fixture() {
        const [values, setValues] = useState("[]");
        return <form className="ps-admin" onSubmit={event => event.preventDefault()}>
          <FieldsEditor fields={fields} referenceScope="fixture" document={values} locale="en" disabled={false} update={setValues} session={session}/>
          <output data-testid="wire">{values}</output>
        </form>;
      }
      createRoot(document.getElementById("fixture")).render(<DeskLanguageProvider><Fixture/></DeskLanguageProvider>);`,
    loader:"tsx", resolveDir:fileURLToPath(new URL("..", import.meta.url))}, bundle:true, platform:"browser", format:"esm", write:false, jsx:"automatic"});

  const origin = "http://fields.localhost";
  const browser = await chromium.launch({channel:process.env.PRESSPROUT_BROWSER_CHANNEL ?? "chrome"});
  try {
    const page = await browser.newPage({locale:"en-US"});
    page.setDefaultTimeout(5000);
    const errors = [];
    page.on("pageerror", error => errors.push(error.message));
    await page.route(origin + "/**", route => {
      const url = new URL(route.request().url());
      if (url.pathname === "/") return route.fulfill({contentType:"text/html", body:'<!doctype html><div id="fixture"></div><script type="module" src="/bundle.js"></script>'});
      if (url.pathname === "/bundle.js") return route.fulfill({contentType:"application/javascript", body:outputFiles[0].text});
      if (url.pathname === "/api/v1/media/selections/summaries") {
        const ids = url.searchParams.get("ids").split(",");
        return route.fulfill({json:{items:library.filter(item => ids.includes(item.version_id))}});
      }
      if (url.pathname === "/api/v1/media/selections") {
        return route.fulfill({json:{items:library.filter(item => item.detected_type.startsWith("image/"))}});
      }
      if (/\/texts$/.test(url.pathname)) return route.fulfill({json:{locale:"en", alt:"", caption:"", revision:1}});
      return route.fulfill({status:404, json:{detail:"Not found"}});
    });
    await page.goto(origin);
    const wire = async () => JSON.parse(await page.getByTestId("wire").textContent());
    const button = (scope, name) => scope.getByRole("button", {name, exact:true});
    const assertParentsValid = async label => {
      const vals = await wire();
      const ids = new Set(vals.map(v => v.value_id));
      for (const v of vals) {
        if (v.parent_value_id) assert.ok(ids.has(v.parent_value_id), `${label}: missing parent ${v.parent_value_id} for ${v.field_id}`);
      }
      return vals;
    };

    const pickSingleImage = async (groupName, fieldLabel, fileName) => {
      const group = page.getByRole("group", {name:groupName, exact:true});
      await button(group, "Choose image").click();
      const dialog = page.getByRole("dialog", {name:fieldLabel});
      await button(dialog, fileName).click();
      await button(dialog, "Use this image").click();
      await dialog.waitFor({state:"detached"});
    };

    // 1. Required group: single-image reference list creates group + image.
    await pickSingleImage("Required image group", "Hero photo", "reading-room.png");
    let vals = await assertParentsValid("required group");
    assert.ok(vals.some(v => v.field_id === reqGroup.id && v.state === "container"));
    assert.ok(vals.some(v => v.field_id === reqPic.id && v.reference_value === id(1)));

    // 2. Optional group: single-image reference list creates group + image.
    await pickSingleImage("Optional image group", "Side photo", "east-wing.png");
    vals = await assertParentsValid("optional group");
    assert.ok(vals.some(v => v.field_id === optGroup.id && v.state === "container"));
    assert.ok(vals.some(v => v.field_id === optPic.id && v.reference_value === id(2)));

    // 3. Gallery of three in unused group: creates group + image.
    const galBox = page.getByRole("group", {name:"Gallery group", exact:true});
    await button(galBox, "Add image to Album").click();
    const galDialog = page.getByRole("dialog", {name:"Add image to Album"});
    await button(galDialog, "garden.png").click();
    await button(galDialog, "Add to gallery").click();
    await galDialog.waitFor({state:"detached"});
    vals = await assertParentsValid("gallery group");
    assert.ok(vals.some(v => v.field_id === galGroup.id && v.state === "container"));
    assert.ok(vals.some(v => v.field_id === galList.id && v.reference_value === id(3)));

    // 4. Repeater row inside unused group: creates group + repeater row.
    const repBox = page.getByRole("group", {name:"Repeater group", exact:true});
    await button(repBox, "Add Items row").click();
    vals = await assertParentsValid("repeater group");
    assert.ok(vals.some(v => v.field_id === repGroup.id && v.state === "container"));
    assert.ok(vals.some(v => v.field_id === rep.id && v.state === "container"));

    // 5. Group inside a group: creates outer group + inner group + image.
    await pickSingleImage("Inner group", "Nested photo", "trail.png");
    vals = await assertParentsValid("nested group");
    assert.ok(vals.some(v => v.field_id === outerGroup.id && v.state === "container"));
    assert.ok(vals.some(v => v.field_id === innerGroup.id && v.state === "container"));
    assert.ok(vals.some(v => v.field_id === nestedPic.id && v.reference_value === id(5)));

    // 6. Group inside a flexible block: creates block row + layout + group + image.
    const blocksBox = page.getByRole("group", {name:"Blocks", exact:true});
    await button(blocksBox, "Add Blocks module").click();
    await button(page.getByRole("dialog"), "Card").click();
    await pickSingleImage("Card media", "Card photo", "reading-room.png");
    vals = await assertParentsValid("group inside block");
    assert.ok(vals.some(v => v.field_id === cardGroup.id && v.state === "container"));
    assert.ok(vals.some(v => v.field_id === cardPic.id && v.reference_value === id(1)));

    assert.deepEqual(errors, []);
  } finally {
    await browser.close();
  }
});
