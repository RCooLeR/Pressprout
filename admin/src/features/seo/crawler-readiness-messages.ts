import {defineMessages} from "../../desk-language-packs";
import {seoMessages} from "./seo-messages";

export const crawlerReadinessMessages = defineMessages("features/seo/crawler-readiness-messages", [
  "Crawler readiness",
  "Configuration on this server, not an external audit.",
  "Search indexing",
  "AI reading",
  "Model training",
  "Public content API",
  "Agent reading index",
  "Enabled",
  "Disabled",
  "Not reported",
  "Loading server configuration…",
  "Could not load server configuration.",
  "Loading SEO settings…",
  "Could not load SEO settings.",
  "Default robots rules",
  "Custom robots rules",
  "Configured routes",
  "No routes are selected.",
  "Configured routes may be omitted from the public index when they are unavailable or ineligible.",
  "Runtime options are managed by the server operator.",
  "Robots directives request crawler behavior; they do not restrict access or confirm search indexing.",
  "Public reading access and llms.txt do not grant training permission. This CMS records no separate training-permission setting.",
  "Review crawler-specific robots rules for your policy. Crawler compliance has not been checked.",
  "Markdown may omit presentation content. Canonical HTML remains the complete public view."
], [seoMessages]);
