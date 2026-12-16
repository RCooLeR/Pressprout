import assert from "node:assert/strict";
import test from "node:test";
import {fileURLToPath} from "node:url";
import {build} from "esbuild";

// The pure parts of the mail, security and identity decisions: the routes document as a draft
// and back, its checks, the profile's password rule, security event helpers and the new
// catalogs' Polish texts.
async function load() {
  const {outputFiles} = await build({bundle:true, format:"esm", platform:"browser", write:false, stdin:{
    contents:`export {draftFromDocument, documentFromDraft, draftProblems, connectionProblems, withFallback, withoutConnection, emptyConnection, absoluteReference, credentialSet} from './features/mail/routes-model';
      export {mailView} from './features/mail/mail-screen';
      export {mailMessages} from './features/mail/mail-messages';
      export {needsPassword, switchTexts} from './features/users/profile-notifications';
      export {notificationMessages} from './features/users/notification-messages';
      export {eventScope, readEventFilter} from './features/security/security-events';
      export {eventsMessages} from './features/security/events-messages';
      export {catalogTranslation} from './desk-language-packs';`,
    resolveDir:fileURLToPath(new URL("../src/", import.meta.url)), loader:"tsx",
  }, jsx:"automatic"});
  return import("data:text/javascript;base64," + Buffer.from(outputFiles[0].text).toString("base64"));
}

test("a routes document becomes a draft and the same document again, without empty or null settings", async () => {
  const {draftFromDocument, documentFromDraft} = await load();
  const document = {version:1, default:"primary", fallback:"backup", connections:{
    primary:{address:"smtp.example.org:587", username:"mailer", password_file:"/run/secrets/smtp-password", use_fallback:true},
    backup:{transport:"postmark", token_file:"C:\\secrets\\postmark", message_stream:"outbound", from_address:"news@example.org"},
    sink:{address:"127.0.0.1:1025", mode:"plain", allow_local_plaintext:true},
  }, senders:{"news@example.org":"backup"}};
  const draft = draftFromDocument(document);
  assert.deepEqual(draft.connections.map(c => c.key), ["backup", "primary", "sink"]);
  assert.deepEqual(documentFromDraft(draft), document);
  assert.deepEqual(draftFromDocument(undefined), {connections:[], defaultKey:"", fallback:"", senders:[]});
  const json = JSON.stringify(documentFromDraft({...draft, senders:[{sender:" ", connection:"primary"}]}));
  assert.ok(!json.includes("null") && !json.includes('""') && !json.includes("senders"));
});

test("the routes editor finds what the server would refuse before saving", async () => {
  const {draftProblems, emptyConnection, absoluteReference, credentialSet} = await load();
  const primary = {...emptyConnection("primary"), address:"smtp.example.org:587", username:"mailer", passwordFile:"/run/secrets/p"};
  assert.deepEqual(draftProblems({connections:[primary], defaultKey:"primary", fallback:"", senders:[]}), []);
  assert.deepEqual(draftProblems({connections:[], defaultKey:"", fallback:"", senders:[]}), [{code:"no-connection"}]);
  const codes = draft => draftProblems(draft).map(problem => problem.code);
  assert.deepEqual(codes({connections:[{...primary, passwordFile:"secrets/p"}], defaultKey:"primary", fallback:"", senders:[]}), ["absolute"]);
  assert.deepEqual(codes({connections:[{...primary, passwordFile:""}], defaultKey:"primary", fallback:"", senders:[]}), ["credentials"]);
  assert.deepEqual(codes({connections:[{...primary, key:"Primary"}], defaultKey:"Primary", fallback:"", senders:[]}), ["key"]);
  assert.deepEqual(codes({connections:[primary, primary], defaultKey:"primary", fallback:"primary", senders:[]}), ["duplicate-key", "fallback"]);
  assert.deepEqual(codes({connections:[{...primary, useFallback:true}], defaultKey:"", fallback:"", senders:[{sender:"x", connection:"none"}]}),
    ["use-fallback", "default", "sender", "sender-connection"]);
  assert.deepEqual(codes({connections:[{...emptyConnection("pm"), transport:"postmark"}], defaultKey:"pm", fallback:"", senders:[]}), ["token"]);
  assert.deepEqual(codes({connections:[{...emptyConnection("sink"), address:"127.0.0.1:1025", mode:"plain"}], defaultKey:"sink", fallback:"", senders:[]}), ["plain"]);
  assert.ok(absoluteReference("/run/x") && absoluteReference("D:\\x") && absoluteReference("\\\\host\\share\\x") && !absoluteReference("x/y"));
  assert.equal(credentialSet(primary), true);
  assert.equal(credentialSet(emptyConnection("none")), false);
});

test("addresses below tools/mail open the notification settings", async () => {
  const {mailView} = await load();
  assert.deepEqual(mailView("notifications", new URLSearchParams()), {view:"notifications"});
});

test("a new notification address takes the password; clearing it or the same address does not", async () => {
  const {needsPassword, switchTexts} = await load();
  assert.equal(needsPassword(undefined, "me@example.org"), true);
  assert.equal(needsPassword("me@example.org", " ME@example.org "), false);
  assert.equal(needsPassword("me@example.org", ""), false);
  assert.deepEqual(Object.keys(switchTexts), ["account.new_device_sign_in", "review.requested", "review.decided", "content.published"]);
});

test("security events name what refused them and keep their filters in the address", async () => {
  const {eventScope, readEventFilter} = await load();
  assert.deepEqual(eventScope({kind:"ip_blocked", scope:"203.0.113.0/24"}), {message:"Block entry {network}", values:{network:"203.0.113.0/24"}});
  assert.deepEqual(eventScope({kind:"locked_out", scope:"account"}), {message:"Sign-in limit per account"});
  assert.deepEqual(eventScope({kind:"rate_limited", scope:"future-scope"}), {message:"Limit {scope}", values:{scope:"future-scope"}});
  assert.deepEqual(readEventFilter(new URLSearchParams("kind=locked_out&address=%20198.51.100.9%20")), {kind:"locked_out", address:"198.51.100.9"});
  assert.deepEqual(readEventFilter(new URLSearchParams("kind=other")), {kind:"", address:""});
});

test("the new catalogs have a Polish text for every key", async () => {
  const {mailMessages, notificationMessages, eventsMessages, catalogTranslation} = await load();
  for (const catalog of [mailMessages, notificationMessages, eventsMessages]) {
    // Names that read the same in every language (SMTP, HTTPS) need no translation.
    const missing = Object.keys(catalog).filter(key => catalog[key] !== key && catalogTranslation("pl", catalog, key) === undefined);
    assert.deepEqual(missing, []);
  }
});

test("SES connection round trips with deployment-managed credentials and validates settings", async () => {
  const {draftFromDocument, documentFromDraft, draftProblems, emptyConnection} = await load();
  const document = {version:1, default:"ses", connections:{ses:{transport:"ses", region:"us-east-1", configuration_set:"delivery", from_address:"mail@example.org"}}};
  const draft = draftFromDocument(document);
  assert.deepEqual(documentFromDraft(draft), document);
  assert.deepEqual(draftProblems(draft), []);
  const bad = {...emptyConnection("ses"), transport:"ses", region:"bad/region", configurationSet:"bad set"};
  assert.deepEqual(draftProblems({connections:[bad], defaultKey:"ses", fallback:"", senders:[]}).map(p => p.code), ["region", "configuration-set"]);
});

test("Postmark source server ID survives route edits and rejects invalid values", async () => {
  const {draftFromDocument, documentFromDraft, draftProblems} = await load();
  const document = {version:1, default:"postmark", connections:{postmark:{transport:"postmark",token_file:"/private/postmark-token",message_stream:"outbound",event_server_id:23}}};
  const draft = draftFromDocument(document);
  assert.deepEqual(documentFromDraft(draft), document);
  assert.deepEqual(draftProblems(draft), []);
  draft.connections[0].eventServerID = "-1";
  assert.deepEqual(draftProblems(draft).map(problem => problem.code), ["event-server"]);
});


test("Mailgun routes preserve regional configuration and validate worker credential references", async () => {
  const {draftFromDocument, documentFromDraft, draftProblems, credentialSet} = await load();
  const document = {version:1, default:"primary", connections:{primary:{transport:"mailgun",region:"eu",domain:"example.test",token_file:"/run/secrets/mailgun"}}};
  const draft = draftFromDocument(document);
  assert.equal(draft.connections[0].transport, "mailgun");
  assert.deepEqual(draftProblems(draft), []);
  assert.equal(credentialSet(draft.connections[0]), true);
  assert.deepEqual(documentFromDraft(draft), document);
  draft.connections[0].region = "elsewhere";
  assert.deepEqual(draftProblems(draft).map(problem => problem.code), ["mailgun"]);
});


test("SendGrid routes preserve the region and worker credential reference", async () => {
  const {draftFromDocument, documentFromDraft, draftProblems, credentialSet} = await load();
  const document = {version:1, default:"primary", connections:{primary:{transport:"sendgrid",region:"eu",token_file:"/run/secrets/sendgrid"}}};
  const draft = draftFromDocument(document);
  assert.equal(draft.connections[0].transport, "sendgrid");
  assert.deepEqual(draftProblems(draft), []);
  assert.equal(credentialSet(draft.connections[0]), true);
  assert.deepEqual(documentFromDraft(draft), document);
  draft.connections[0].region = "au";
  assert.deepEqual(draftProblems(draft).map(problem => problem.code), ["sendgrid"]);
});

test("clearing or removing a fallback clears orphaned useFallback flags so single-SMTP routes save cleanly", async () => {
  const {withFallback, withoutConnection, draftProblems, emptyConnection} = await load();
  const primary = {...emptyConnection("primary"), address:"smtp.example.org:587", useFallback:true};
  const backup = {...emptyConnection("backup"), address:"backup.example.org:587"};
  const two = {connections:[primary, backup], defaultKey:"primary", fallback:"backup", senders:[]};
  assert.deepEqual(draftProblems(two), []);
  const cleared = withFallback(two, "");
  assert.equal(cleared.connections[0].useFallback, false);
  assert.deepEqual(draftProblems(cleared), []);
  const single = withoutConnection(two, 1);
  assert.equal(single.connections.length, 1);
  assert.equal(single.fallback, "");
  assert.equal(single.connections[0].useFallback, false);
  assert.deepEqual(draftProblems(single), []);
});
