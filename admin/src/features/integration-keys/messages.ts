import {defineMessages} from "../../desk-language-packs";
import {usersMessages} from "../users/users-messages";

export const integrationKeyMessages = defineMessages("features/integration-keys/messages", [
  "Integration keys", "User integration keys", "Create key", "Key name", "Permissions", "Expiry (your time zone)",
  "Use keys only on a server. Keep them out of browser code, URLs and agent prompts.",
  "Choose an expiry within {days} days. Each owner can have {owner} active keys; the site limit is {site}.",
  "Inactive keys also count toward the retained limits: {retainedOwner} per owner and {retainedSite} per site.",
  "HTTPS is required to create, rotate or use keys. Existing keys can still be inspected, reduced or revoked.",
  "Only the owner can create, rotate or reduce these keys. Operators can inspect and revoke them.",
  "Loading keys…", "Could not load keys.", "No keys on this page.", "Next page", "First page", "Reload keys", "Reload keys and discard edits",
  "Cancel", "Reduce access", "Rotate secret", "Revoke key", "Confirm rotation", "Confirm revocation",
  "Rotating immediately replaces the secret. The old secret stops working; permissions and expiry stay the same.",
  "Revoking ends this key’s access. This cannot be undone.",
  "Save reduced access", "Permissions can only be reduced. Create a separate key if more access is needed.",
  "This key changed. Reload the keys and review its current permissions before trying again.",
  "The request may have completed. Reload keys before acting again. If a secret was lost, revoke or rotate its key.",
  "The request was refused. Review the permissions, expiry and available key limits.",
  "Key updated.", "Save this secret now. It will not be shown again.", "Key secret", "Copy secret", "Copied", "Select and copy the secret manually.", "I have saved the secret",
  "All permitted languages",
  "A key holds the capabilities you choose from your own. Your current account permissions always apply.",
  "Your current account has no capability to give a key.",
  "Reading and previewing drafts come with content, SEO or publishing. With a language, only content, SEO, publishing, discussion and forms apply.",
  "Choose at least one permission.", "Leave it empty to use every language your account can.",
  "Created", "Last used", "Never", "Active", "Expired", "Revoked", "Owner permissions changed", "Disabled by restore", "Owner erased",
], [usersMessages]);
