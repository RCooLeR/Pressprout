import {defineMessages} from "../../desk-language-packs";

export const searchMessages = defineMessages("features/settings/search-messages", [
  "Search settings", "Search mode", "Use server configuration", "Keyword only", "Ranked search", "Embedding profile",
  "Unavailable profile", "No embedding profile is configured on this server.", "Current search", "Keyword search",
  "The selected profile is no longer available. Choose the server's current profile or use keyword search.",
  "The index is not ready. Readers receive keyword results until indexing completes.",
  "The vector index is unavailable. Readers receive keyword results.",
  "Ranked search is available in some languages. Other languages use keyword search.",
  "The index is ready. Model failures and busy requests still use keyword results.",
  "Keyword search is enabled for this host.", "Index readiness", "Last successful build", "Ready", "Not ready",
  "Changes apply on every server. Connection credentials and installed models are managed by the server operator.",
  "Desired mode: {mode}",
]);
