// Identifies common automated scanner/bot probe paths (WordPress probes, backup dumps,
// .env/.git leaks, PHP shells) so editors can focus 404 reports on genuine broken links.
// Scanners try WordPress paths under any folder ("/blog/wp-includes/wlwmanifest.xml"), so a probe
// segment counts wherever it appears.
const botProbePattern =
  /(^|\/)(wp-admin|wp-login\.php|wp-includes|wp-content|wp-json|xmlrpc\.php|wlwmanifest\.xml|sitemap_index\.xml|phpmyadmin|pma|cgi-bin|vendor\/phpunit|\.env|\.git|\.well-known\/acme-challenge\/.*test|admin\.php|config\.php|shell\.php|setup\.php|install\.php)(\/|$)|\.(php|asp|aspx|jsp|sql|bak|old|orig|zip|tar|gz|tgz|rar|7z|env|ini|log)$/i;

/** Returns true when a missing path matches common automated scanner noise. */
export function isBotProbePath(path: string): boolean {
  return botProbePattern.test(path.trim());
}
