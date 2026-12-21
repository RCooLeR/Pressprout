// The editor, preview, and queue share one versioned MJML source.
export const mjmlPrefix = "<!-- pressprout:mjml -->\n";
export const blockLimit = 40;
export const sectionLimit = 40;
export const layouts = [[100], [50, 50], [33, 67], [67, 33], [33, 34, 33], [25, 50, 25], [25, 25, 25, 25]];

const blockAttrs = {
  "mj-text": ["color", "font-size", "font-weight", "align"],
  "mj-button": ["background-color", "color", "href", "align", "font-size", "border-radius"],
  "mj-image": ["src", "alt", "width", "align"],
  "mj-divider": ["border-color", "border-width"],
  "mj-spacer": ["height"],
};
type Attributes = Record<string, string>;
export type Block = {tag: keyof typeof blockAttrs; attrs: Attributes; text: string};
export type Column = {attrs: Attributes; blocks: Block[]};
export type Section = {attrs: Attributes; columns: Column[]};
export type Design = {background?: string; sections: Section[]};
export type Position = {section: number; column: number; block: number};
export type Pattern = Block | Section;

export function allBlocks({sections}: Design) {
  return sections.flatMap(section => section.columns.flatMap(column => column.blocks));
}

export function widthsOf(section: Section) {
  return section.columns.map(column => parseInt(column.attrs.width) || 100 / section.columns.length);
}

// Keep the reading order when switching to fewer columns. A narrower layout
// moves the remaining blocks into the last column instead of deleting them.
export function layoutSection(widths: number[], section?: Section): Section {
  const previous = section?.columns ?? [];
  const columns = widths.map((width, i) => {
    const attrs = {...previous[i]?.attrs};
    if (widths.length > 1) attrs.width = width + "%";
    else delete attrs.width;
    const blocks = i === widths.length - 1 ? previous.slice(i).flatMap(item => item.blocks) : previous[i]?.blocks ?? [];
    return {attrs, blocks};
  });
  return {attrs: section?.attrs ?? {"background-color": "#ffffff"}, columns};
}

// Block destinations are gaps in the original column, including either end.
// A move in its own column shifts the later gaps by one.
export function placeBlock(design: Design, item: Block | Position, to: Position) {
  const next = structuredClone(design);
  const target = next.sections[to.section].columns[to.column].blocks;
  let index = to.block;
  let block: Block;
  if ("tag" in item) {
    block = item;
  } else {
    const from = next.sections[item.section].columns[item.column].blocks;
    block = from.splice(item.block, 1)[0];
    if (from === target && item.block < index) index--;
  }
  target.splice(index, 0, block);
  return {next, position: {...to, block: index}};
}

function escapeXML(value: string) {
  return value.replaceAll("&", "&amp;").replaceAll("<", "&lt;").replaceAll(">", "&gt;").replaceAll('"', "&quot;");
}

function attributes(attrs: Attributes) {
  return Object.entries(attrs).map(([name, value]) => ` ${name}="${escapeXML(value)}"`).join("");
}

export function writePattern(item: Pattern, indent = ""): string {
  if ("tag" in item) {
    const {tag, attrs, text} = item;
    return `${indent}<${tag}${attributes(attrs)}` + (text ? `>${escapeXML(text)}</${tag}>` : "/>");
  }
  return [
    `${indent}<mj-section${attributes(item.attrs)}>`,
    ...item.columns.flatMap(column => [
      `${indent}  <mj-column${attributes(column.attrs)}>`,
      ...column.blocks.map(block => writePattern(block, indent + "    ")),
      indent + "  </mj-column>",
    ]),
    indent + "</mj-section>",
  ].join("\n");
}

export function writeDesign({background, sections}: Design) {
  return [
    "<mjml>", `  <mj-body${background ? attributes({"background-color": background}) : ""}>`,
    ...sections.map(section => writePattern(section, "    ")), "  </mj-body>", "</mjml>",
  ].join("\n");
}

// Only round-trip markup the canvas can represent. Never drop unsupported
// nodes or pass arbitrary CSS from the source to an element in the desk.
function parseXML(source: string) {
  if (source.includes("<!") || source.includes("<?")) return;
  return new DOMParser().parseFromString(source, "application/xml").documentElement;
}

function readAttrs(node: Element, names: string[], container = true) {
  if (container && Array.from(node.childNodes).some(child => child.nodeType !== Node.ELEMENT_NODE && child.textContent?.trim())) return;
  const attrs: Attributes = {};
  for (const {name, value} of Array.from(node.attributes)) {
    if (!names.includes(name)) return;
    if (name.endsWith("color") && !/^#[a-f0-9]{6}$/i.test(value)) return;
    if (name === "width" && !(node.tagName === "mj-column" ? /^([1-9]\d|100)%$/ : /^([1-9]\d?|[1-5]\d{2}|600)px$/).test(value)) return;
    if (name === "font-size" && !/^(1[2-9]|[23]\d|40)px$/.test(value)) return;
    if (name === "border-width" && !/^([1-9]|10)px$/.test(value)) return;
    if (name === "height" && !/^([4-9]|[1-5]\d|6[0-4])px$/.test(value)) return;
    if ((name === "padding" || name === "border-radius") && !/^(\d|[1-5]\d|6[0-4])px$/.test(value)) return;
    if (name === "align" && !["left", "center", "right"].includes(value)) return;
    if (name === "font-weight" && !["normal", "bold"].includes(value)) return;
    attrs[name] = value;
  }
  return attrs;
}

function readBlock(node: Element): Block | undefined {
  const tag = node.tagName as Block["tag"];
  if (!Object.hasOwn(blockAttrs, tag) || node.children.length) return;
  const attrs = readAttrs(node, [...blockAttrs[tag], "padding"], false);
  const text = node.textContent ?? "";
  if (!attrs || tag !== "mj-text" && tag !== "mj-button" && text.trim()) return;
  return {tag, attrs, text};
}

function readSection(node: Element): Section | undefined {
  if (node.tagName !== "mj-section" || !node.children.length || node.children.length > 4) return;
  const attrs = readAttrs(node, ["background-color", "padding"]);
  if (!attrs) return;
  const columns: Column[] = [];
  for (const child of Array.from(node.children)) {
    const column = readAttrs(child, ["background-color", "padding", "width"]);
    if (child.tagName !== "mj-column" || !column) return;
    const blocks: Block[] = [];
    for (const element of Array.from(child.children)) {
      const block = readBlock(element);
      if (!block) return;
      blocks.push(block);
    }
    columns.push({attrs: column, blocks});
  }
  const widths = columns.map(column => column.attrs.width);
  if (widths.some(Boolean) && widths.reduce((sum, width) => sum + parseInt(width), 0) !== 100) return;
  return {attrs, columns};
}

export function readPattern(source: string) {
  const node = parseXML(source);
  if (!node) return;
  return node.tagName === "mj-section" ? readSection(node) : readBlock(node);
}

export function readDesign(source: string): Design | undefined {
  const root = parseXML(source);
  if (root?.tagName !== "mjml" || !readAttrs(root, []) || root.children.length !== 1) return;
  const body = root.children[0];
  const attrs = readAttrs(body, ["background-color"]);
  if (body.tagName !== "mj-body" || !attrs || !body.children.length || body.children.length > sectionLimit) return;
  const sections: Section[] = [];
  for (const node of Array.from(body.children)) {
    const section = readSection(node);
    if (!section) return;
    sections.push(section);
  }
  const design = {background: attrs["background-color"], sections};
  if (allBlocks(design).length <= blockLimit) return design;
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
  return writeDesign({background: "#f1f4f2", sections: [{attrs: {"background-color": "#ffffff"}, columns: [{attrs: {}, blocks}]}]});
}

// A preview contains sample values and must never be used to reconstruct a template.
export function designText(design: Design) {
  return allBlocks(design).map(({tag, text, attrs}) => {
    if (tag === "mj-button") return [text, attrs.href].filter(Boolean).join("\n");
    if (tag === "mj-image") return attrs.alt;
    return text;
  }).filter(Boolean).join("\n\n");
}
