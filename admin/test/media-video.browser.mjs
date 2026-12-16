import assert from "node:assert/strict";
import test from "node:test";
import {readFile} from "node:fs/promises";
import {fileURLToPath} from "node:url";
import {build} from "esbuild";
import {chromium} from "playwright";

// An MP4 in the media library: the operator plays the original, allows public playback, and
// chooses a poster and subtitles. A poster without a public rendition needs explicit approval.
test("an operator allows an MP4's public playback and gives it a poster and subtitles", {timeout:60_000}, async () => {
  const {outputFiles} = await build({entryPoints:[fileURLToPath(new URL("../src/main.tsx", import.meta.url))],
    bundle:true, platform:"browser", format:"esm", write:false, jsx:"automatic"});
  const css = await readFile(new URL("../dist/admin.css", import.meta.url), "utf8");
  const origin = "http://video.localhost";
  const id = number => `70000000-0000-4000-8000-${String(number).padStart(12, "0")}`;
  const file = (number, name, type) => ({version_id:id(number), file_id:id(number + 100), name, detected_type:type, bytes:2048,
    editorial:false, featured_rendition:false, inline_rendition:false, public_video:false, created_at:"2026-12-01T09:00:00Z", attached:false, version_count:1});
  const film = file(1, "film.mp4", "video/mp4");
  const versions = new Map([film, file(2, "poster.png", "image/png")].map(item => [item.version_id, item]));
  let companions = {revision:"0", poster_version_id:null, subtitles:[]};
  let refuse = true;
  let next = 10;
  const writes = [];
  const errors = [];
  const browser = await chromium.launch({channel:process.env.PRESSPROUT_BROWSER_CHANNEL ?? "chrome"});
  try {
    const page = await browser.newPage({locale:"en-US", viewport:{width:1280, height:1000}});
    page.setDefaultTimeout(6_000);
    page.on("pageerror", error => errors.push(error.message));
    await page.route(origin + "/**", async route => {
      const request = route.request();
      const url = new URL(request.url());
      const path = url.pathname;
      const reply = (json, status = 200) => route.fulfill({status, json});
      if (/^\/admin\/[^.]*$/.test(path)) return route.fulfill({contentType:"text/html",
        body:'<!doctype html><link rel="stylesheet" href="/admin.css"><body class="ps-admin"><div id="pressprout-admin"></div><script type="module" src="/bundle.js"></script>'});
      if (path === "/bundle.js") return route.fulfill({contentType:"text/javascript", body:outputFiles[0].text});
      if (path === "/admin.css") return route.fulfill({contentType:"text/css", body:css});
      if (path === "/api/v1/session") return reply({username:"operator", role:"admin", capabilities:["content","publish","media","settings"], public_origin:"https://public.example"});
      if (path === "/api/v1/site/reading") return reply({version:1, default_locale:"en", locales:[{locale:"en"}, {locale:"uk"}], posts_per_page:20});
      if (path === "/api/v1/media/files/months") return reply({items:[]});
      if (path === "/api/v1/media/selections") return reply({items:[...versions.values()].filter(item => item.detected_type.startsWith("image/"))});
      if (path === "/api/v1/media/selections/summaries")
        return reply({items:url.searchParams.get("ids").split(",").map(value => versions.get(value)).filter(Boolean)});
      if (path === "/api/v1/media/files" && request.method() === "POST") {
        const version = file(next++, url.searchParams.get("name"), "text/vtt");
        versions.set(version.version_id, version);
        writes.push(["upload", version.name]);
        return reply(version, 201);
      }
      if (path === "/api/v1/media/files") return reply({items:[...versions.values()]});
      const list = /^\/api\/v1\/media\/files\/([^/]+)\/versions$/.exec(path);
      if (list) return reply({items:[...versions.values()].filter(item => item.file_id === list[1])});
      if (/\/preview$/.test(path)) return route.fulfill({status:422, json:{title:"No preview"}});
      if (/\/texts$/.test(path)) return reply({version_id:film.version_id, locale:"en", alt:"", caption:"", revision:0});
      const setting = /^\/api\/v1\/media\/versions\/([^/]+)\/(public-video|video-companions|inline-rendition)$/.exec(path);
      if (setting) {
        if (request.method() === "GET") return reply(companions);
        const body = request.postDataJSON();
        writes.push([setting[2], setting[1], body]);
        if (setting[2] === "public-video") {
          if (refuse) return reply({type:"urn:pressprout:problem:video-format", title:"The video must be H.264, not H.265."}, 422);
          versions.get(setting[1]).public_video = body.enabled;
          return reply(body.enabled ? {public_video:true, width:1620, height:1080, duration_ms:849000} : {public_video:false});
        }
        if (setting[2] === "inline-rendition") {
          versions.get(setting[1]).inline_rendition = body.enabled;
          return reply({inline_rendition:body.enabled});
        }
        if (body.revision !== companions.revision) return reply({title:"Stale selection"}, 409);
        companions = {...body, revision:String(Number(body.revision) + 1)};
        return reply(companions);
      }
      return reply({items:[]});
    });

    await page.goto(`${origin}/admin/media?item=${film.file_id}`);
    const details = page.getByRole("dialog", {name:"Attachment details"});
    const player = details.locator("video");
    await player.waitFor();
    assert.equal(await player.getAttribute("src"), `/api/v1/media/versions/${film.version_id}/preview`);
    assert.equal(await player.getAttribute("preload"), "metadata");
    assert.equal(await player.getAttribute("autoplay"), null);

    // A refusal names the reason; a valid file becomes playable and can be withdrawn.
    await details.getByRole("button", {name:"Allow public playback"}).click();
    await details.getByRole("alert").filter({hasText:"must be H.264, not H.265"}).waitFor();
    refuse = false;
    await details.getByRole("button", {name:"Allow public playback"}).click();
    await details.getByRole("status").filter({hasText:"Public playback allowed."}).waitFor();
    await details.getByRole("button", {name:"Revoke public playback"}).waitFor();

    const form = details.getByRole("form", {name:"Poster and subtitles"});
    const save = form.getByRole("button", {name:"Save poster and subtitles"});
    assert.ok(await save.isDisabled());
    await form.getByRole("group", {name:"Poster"}).getByRole("button", {name:"Choose image"}).click();
    const picker = page.getByRole("dialog", {name:"Poster"});
    await picker.getByRole("button", {name:/poster\.png/}).click();
    await picker.getByRole("button", {name:"Use this image"}).click();
    await form.locator("bdi", {hasText:"poster.png"}).waitFor();
    await form.locator("input[type=file]").setInputFiles([
      {name:"film.uk.vtt", mimeType:"text/vtt", buffer:Buffer.from("WEBVTT\n\n00:00.000 --> 00:02.000\nHello\n")}, {name:"film.en.vtt", mimeType:"text/vtt", buffer:Buffer.from("WEBVTT\n")}]);
    const tracks = form.getByRole("list", {name:"Subtitles"}).getByRole("listitem");
    await tracks.nth(1).waitFor();
    assert.equal(await tracks.nth(0).getByLabel("Language").inputValue(), "uk");
    assert.equal(await tracks.nth(0).getByLabel("Name in the player").inputValue(), "Українська");
    await player.locator('track[src^="blob:"]').first().waitFor({state:"attached"});
    assert.equal(await player.getAttribute("poster"), "/api/v1/media/versions/" + id(2) + "/preview");
    assert.equal(await player.evaluate(video => {
      video.textTracks[0].mode = "showing";
      return video.textTracks[0].mode;
    }), "showing");
    // The same language twice cannot be saved.
    await tracks.nth(1).getByLabel("Language").fill("uk");
    await form.getByRole("alert").filter({hasText:"Use each language only once per track type."}).waitFor();
    assert.ok(await save.isDisabled());
    await tracks.nth(1).getByLabel("Track type").selectOption("captions");
    assert.equal(await form.getByRole("alert").count(), 0);
    assert.equal(await player.locator("track").nth(1).getAttribute("kind"), "captions");
    const writeCount = writes.length;
    await form.locator("input[type=file]").setInputFiles(Array.from({length:31}, (_, i) => ({
      name: "extra-" + i + ".vtt", mimeType:"text/vtt", buffer:Buffer.from("WEBVTT\n")})));
    await form.getByRole("alert").filter({hasText:"Tracks remaining: 30"}).waitFor();
    assert.equal(writes.length, writeCount);
    await tracks.nth(1).getByLabel("Language").fill("de");
    assert.equal(await tracks.nth(1).getByLabel("Name in the player").inputValue(), "Deutsch");
    await tracks.nth(1).getByRole("button", {name:"Remove film.en.vtt"}).click();
    await player.locator("track").nth(1).waitFor({state:"detached"});
    assert.equal(await player.locator("track").count(), 1);
    assert.equal(companions.subtitles.length, 0);
    assert.ok(await save.isDisabled());
    writes.length = 0;
    await form.getByRole("button", {name:"Approve inline image"}).click();
    await save.click();
    await form.getByRole("status").filter({hasText:"Poster and subtitles saved."}).waitFor();
    assert.deepEqual(writes, [["inline-rendition", id(2), {enabled:true}],
      ["video-companions", film.version_id, {revision:"0", poster_version_id:id(2), subtitles:[{version_id:id(10), locale:"uk", label:"Українська"}]}]]);
    assert.ok(await save.isDisabled());
    assert.equal(await details.getByRole("form").count(), 2);

    // The saved choice returns with its names, and an unchanged poster is not approved again.
    versions.get(id(2)).inline_rendition = false;
    await page.reload();
    await form.locator("bdi", {hasText:"film.uk.vtt"}).waitFor();
    writes.length = 0;
    const label = tracks.first().getByLabel("Name in the player");
    await label.fill("My draft");
    companions.revision = "2";
    await save.click();
    await form.getByRole("alert").filter({hasText:"Another editor changed"}).waitFor();
    assert.equal(await label.inputValue(), "My draft");
    assert.equal(companions.subtitles[0].label, "Українська");
    assert.deepEqual(writes.map(write => write[0]), ["video-companions"]);
    page.once("dialog", dialog => dialog.accept());
    await page.reload();
    writes.length = 0;
    await form.getByRole("button", {name:"Remove film.uk.vtt"}).click();
    await save.click();
    await form.getByRole("status").filter({hasText:"Poster and subtitles saved."}).waitFor();
    assert.deepEqual(writes, [["video-companions", film.version_id, {revision:"2", poster_version_id:id(2), subtitles:[]}]]);
    assert.deepEqual(errors, []);
  } finally {
    await browser.close();
  }
});
