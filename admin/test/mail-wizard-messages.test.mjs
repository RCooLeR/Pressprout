import assert from "node:assert/strict";
import {readFile} from "node:fs/promises";
import {test} from "node:test";
import {sourceMessages} from "../scripts/convert-catalogs.mjs";

// The providers show these names in English in their own consoles.
const providerTerms = new Set(["Brevo SMTP Key", "Mailjet Secret Key", "Postmark Server Token", "Mailgun API Key", "SendGrid API Key"]);
// Correct in these languages exactly as in English.
const sameWords = {de: ["Optional."], da: ["Implicit TLS (port 465)"], sv: ["Implicit TLS (port 465)"]};

test("the mail setup wizard is translated in every desk language", async () => {
  const namespace = "features/mail/mail-wizard-messages";
  const keys = [...sourceMessages().defined.get(namespace).keys()];
  const locales = JSON.parse(await readFile(new URL("../src/desk-locales.json", import.meta.url), "utf8"));
  for (const locale of locales) {
    const catalog = JSON.parse(await readFile(new URL(`../src/locales/${locale}.json`, import.meta.url), "utf8"))[namespace];
    for (const key of keys) {
      if (!providerTerms.has(key) && !sameWords[locale]?.includes(key)) assert.notEqual(catalog[key], key, `${locale}: silent English fallback for ${key}`);
    }
  }
});
