import assert from "node:assert/strict";
import test from "node:test";
import {fileURLToPath} from "node:url";
import {build} from "esbuild";

async function load(path) {
  const {outputFiles} = await build({entryPoints:[fileURLToPath(new URL("../src/" + path, import.meta.url))],
    bundle:true, platform:"neutral", format:"esm", write:false});
  return import("data:text/javascript;base64," + Buffer.from(outputFiles[0].text).toString("base64"));
}

const {ownLanguageName, subtitleLocale, subtitlesFor, withLocale} = await load("features/media/video-subtitles.ts");

test("a subtitle file name tells its language, and anything else keeps the fallback", () => {
  for (const [name, locale] of [
    ["film.uk.vtt", "uk"], ["film-EN-gb.vtt", "en-GB"], ["film_de.VTT", "de"], ["pl.vtt", "pl"], ["backup-uk-v2.vtt", "uk"],
    ["film.vtt", "sk"], ["film.v3.vtt", "sk"], ["lesson-2.vtt", "sk"], ["film.zz.vtt", "sk"], ["film.uk.srt", "sk"],
  ]) assert.equal(subtitleLocale(name, "sk"), locale, name);
});

test("a subtitle label starts as the language's own name and follows it until someone edits it", () => {
  assert.equal(ownLanguageName("uk"), "Українська");
  assert.equal(ownLanguageName("not a language"), "");
  const track = subtitlesFor({version_id:"v1", name:"film.uk.vtt"}, "en");
  assert.deepEqual(track, {version_id:"v1", locale:"uk", label:"Українська"});
  assert.equal(withLocale(track, "de").label, "Deutsch");
  assert.equal(withLocale({...track, label:"Українські субтитри"}, "de").label, "Українські субтитри");
});

test("a video field is a single reference that can be public in themes", async () => {
  const {fieldTypeOf, withFieldType} = await load("features/types/builder/field-types.ts");
  const field = {id:"f1", key:"film", kind:"text", public:true};
  const video = withFieldType(field, "video");
  assert.equal(video.kind, "reference");
  assert.equal(video.reference_editor, "video");
  assert.equal(video.public, true);
  assert.equal(fieldTypeOf(video), "video");
  assert.equal(withFieldType(video, "file").public, undefined);
});
