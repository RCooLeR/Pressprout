// Keep the editable source in the versioned template body. The leading comment
// is the explicit opt-in shared with internal/mail/templates.
export const mjmlPrefix = "<!-- pressprout:mjml -->\n";
export const blockLimit = 40;

const blockAttrs = {
  "mj-text": ["color", "font-size", "font-weight", "align"],
  "mj-button": ["background-color", "color", "href", "align"],
  "mj-image": ["src", "alt"],
  "mj-divider": ["border-color"],
  "mj-spacer": ["height"],
};
export type Tag = keyof typeof blockAttrs;
export type Block = {tag: Tag; attrs: Record<string, string>; text: string};
export type Design = {background?: string; paper?: string; blocks: Block[]};

function escapeXML(value: string) {
  return value.replaceAll("&", "&amp;").replaceAll("<", "&lt;").replaceAll(">", "&gt;").replaceAll('"', "&quot;");
}

export function writeDesign({background, paper, blocks}: Design) {
  const fill = (value?: string) => value ? ` background-color="${escapeXML(value)}"` : "";
  return [
    "<mjml>", `  <mj-body${fill(background)}>`, `    <mj-section${fill(paper)}>`, "      <mj-column>",
    ...blocks.map(({tag, attrs, text}) => {
      const attributes = Object.entries(attrs).map(([name, value]) => ` ${name}="${escapeXML(value)}"`).join("");
      return `        <${tag}${attributes}` + (text ? `>${escapeXML(text)}</${tag}>` : "/>");
    }),
    "      </mj-column>", "    </mj-section>", "  </mj-body>", "</mjml>",
  ].join("\n");
}

// Only round-trip a structure the canvas can represent. Keep anything else
// in the source editor so switching views can't silently discard markup.
export function readDesign(source: string): Design | undefined {
  if (source.includes("<!") || source.includes("<?")) return;
  const doc = new DOMParser().parseFromString(source, "application/xml");
  let node: Element = doc.documentElement;
  const design: Design = {blocks: []};
  for (const name of ["mjml", "mj-body", "mj-section", "mj-column"]) {
    if (node?.tagName !== name || Array.from(node.childNodes).some(child => child.nodeType !== Node.ELEMENT_NODE && child.textContent?.trim())) return;
    const color = node.getAttribute("background-color") ?? undefined;
    if (node.attributes.length && (node.attributes.length !== 1 || !color || !["mj-body", "mj-section"].includes(name))) return;
    if (name === "mj-body") design.background = color;
    if (name === "mj-section") design.paper = color;
    if (name !== "mj-column") {
      if (node.children.length !== 1) return;
      node = node.children[0];
    }
  }
  for (const child of Array.from(node.children)) {
    const tag = child.tagName as Tag;
    if (!Object.hasOwn(blockAttrs, tag) || child.children.length) return;
    const attrs: Record<string, string> = {};
    for (const {name, value} of Array.from(child.attributes)) {
      if (!blockAttrs[tag].includes(name)) return;
      attrs[name] = value;
    }
    const text = child.textContent ?? "";
    if (tag !== "mj-text" && tag !== "mj-button" && text.trim()) return;
    design.blocks.push({tag, attrs, text});
  }
  return design;
}

export const blockTypes = ["Heading", "Text", "Button", "Image", "Divider", "Spacer"] as const;
export type BlockType = typeof blockTypes[number];

export function newBlock(type: BlockType, text = "", href = ""): Block {
  switch (type) {
  case "Heading": return {tag: "mj-text", attrs: {"font-size": "26px", "font-weight": "bold", color: "#1d2b22"}, text};
  case "Text": return {tag: "mj-text", attrs: {"font-size": "16px", color: "#1d2b22"}, text};
  case "Button": return {tag: "mj-button", attrs: {href, "background-color": "#276b43", color: "#ffffff"}, text};
  case "Image": return {tag: "mj-image", attrs: {src: "", alt: ""}, text: ""};
  case "Divider": return {tag: "mj-divider", attrs: {"border-color": "#d4dfd8"}, text: ""};
  case "Spacer": return {tag: "mj-spacer", attrs: {height: "20px"}, text: ""};
  }
}

export function designFromText(body: string, subject: string) {
  const paragraphs = body.trim() ? body.split(/\n[ \t]*\n+/).filter(text => text.trim()) : [""];
  const blocks = (paragraphs.length > blockLimit ? [body] : paragraphs).map(text =>
    /^\{\{\s*[a-z_]+_link\s*\}\}$/.test(text.trim()) && subject.trim()
      ? newBlock("Button", subject, text.trim()) : newBlock("Text", text));
  return writeDesign({background: "#f1f4f2", paper: "#ffffff", blocks});
}

// Preserve placeholders when deliberately removing the design. The preview
// contains sample values and must never be used to reconstruct a template.
export function designText(design: Design) {
  return design.blocks.map(({tag, text, attrs}) => {
    if (tag === "mj-button") return [text, attrs.href].filter(Boolean).join("\n");
    if (tag === "mj-image") return attrs.alt;
    return text;
  }).filter(Boolean).join("\n\n");
}
