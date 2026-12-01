import {createRoot} from "react-dom/client";
import {ReadingTools, type Labels, type Section} from "./ReadingTools";

// Contract v1 is a small set of contextually escaped data attributes from the
// server template. React owns only the initially empty mount, never the article.
const mount = document.querySelector<HTMLElement>('[data-reading-tools="1"]');
if (mount && mount.dataset.mounted !== "true") {
  const keys: (keyof Labels)[] = ["title", "size", "standard", "large", "appearance", "system", "light", "dark", "outline"];
  const labels = {} as Labels;
  const valid = keys.every(key => {
    const value = mount.dataset[key];
    if (!value || value.length > 300) return false;
    labels[key] = value;
    return true;
  });
  if (valid) {
    const sections: Section[] = [];
    // Only public article headings enter the outline. Stable native block IDs
    // stay intact; generated IDs are unique and used only within this document.
    for (const heading of document.querySelectorAll<HTMLElement>(".article-body h2, .article-body h3")) {
      if (sections.length === 80) break;
      const title = heading.textContent?.trim();
      if (!title) continue;
      if (!heading.id) {
        let suffix = sections.length + 1;
        while (document.getElementById(`reading-section-${suffix}`)) suffix++;
        heading.id = `reading-section-${suffix}`;
      }
      sections.push({id: heading.id, title: title.slice(0, 300)});
    }
    mount.dataset.mounted = "true";
    createRoot(mount).render(<ReadingTools labels={labels} sections={sections}/>);
  }
}
