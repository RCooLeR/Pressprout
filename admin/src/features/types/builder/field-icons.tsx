// Line icons for the field types in the builder's table and type picker. They decorate a type's
// name, which is always shown beside them, so they are hidden from assistive technology.
import type {LayoutThumbnail} from "../../../api";
import type {FieldTypeID} from "./field-types";

const paths: Record<FieldTypeID, string> = {
  text: "M5 6h14M12 6v13",
  textarea: "M4 6h16M4 10h16M4 14h16M4 18h10",
  number: "M9 4 7 20M17 4l-2 16M4 9h16M3 15h16",
  integer: "M7 8l3-2v12M14 9a2.5 2.5 0 1 1 4 2l-4 7h5",
  price: "M12 3v18M16 7a4 3 0 0 0-8 0c0 4 8 2 8 6a4 3 0 0 1-8 0",
  range: "M3 12h18M9 9v6",
  email: "M3 6h18v12H3zM3 7l9 6 9-6",
  url: "M10 14a4 4 0 0 0 6 0l3-3a4 4 0 0 0-6-6l-1 1M14 10a4 4 0 0 0-6 0l-3 3a4 4 0 0 0 6 6l1-1",
  wysiwyg: "M4 5h16M4 9h10M4 13h16M4 17h8M17 15l3 3-3 3",
  code: "m8 7-5 5 5 5M16 7l5 5-5 5",
  image: "M3 4h18v16H3zM21 17l-5-5-9 8",
  gallery: "M6 3h15v13H6zM3 7v12a2 2 0 0 0 2 2h12",
  video: "M3 5h18v14H3zM10 9l5 3-5 3z",
  file: "M14 3H6v18h12V7zM14 3v4h4",
  select: "M3 6h18v12H3zM14 11l2 2 2-2",
  checkbox: "M4 4h16v16H4zM8 12l3 3 5-6",
  radio: "M12 4a8 8 0 1 0 0 16 8 8 0 0 0 0-16zM12 9a3 3 0 1 0 0 6 3 3 0 0 0 0-6z",
  button_group: "M2 7h20v10H2zM9 7v10M15 7v10",
  true_false: "M7 7h10a5 5 0 0 1 0 10H7A5 5 0 0 1 7 7zM16 9a3 3 0 1 0 0 6 3 3 0 0 0 0-6z",
  post_object: "M6 3h9l3 3v15H6zM9 10h6M9 14h6",
  relationship: "M4 6h7v5H4zM13 13h7v5h-7zM11 8h3v7",
  link: "M9 15 15 9M10 6l1-1a5 5 0 0 1 7 7l-1 1M14 18l-1 1a5 5 0 0 1-7-7l1-1",
  date_picker: "M3 5h18v16H3zM3 10h18M8 3v4M16 3v4",
  date_time_picker: "M3 5h13v14H3zM3 10h13M18 13a4 4 0 1 0 0 8 4 4 0 0 0 0-8zM18 15v2l1 1",
  time_picker: "M12 3a9 9 0 1 0 0 18 9 9 0 0 0 0-18zM12 7v5l3 2",
  color_picker: "M12 3a9 9 0 1 0 0 18c1 0 2-1 1-2.5S14 15 16 15h2a3 3 0 0 0 3-3 9 9 0 0 0-9-9z",
  message: "M4 5h16v11H9l-5 4z",
  group: "M3 4h18v16H3zM7 9h10M7 14h10",
  repeater: "M4 7h16M4 12h16M4 17h16M18 4l2 3-2 3",
  flexible_content: "M3 3h8v8H3zM13 3h8v5h-8zM13 10h8v11h-8zM3 13h8v8H3z",
  layout: "M3 4h18v6H3zM3 14h8v6H3zM13 14h8v6h-8z",
  json: "M8 4c-2 0-2 2-2 4s-2 4-2 4 2 0 2 4 0 4 2 4M16 4c2 0 2 2 2 4s2 4 2 4-2 0-2 4 0 4-2 4",
  reference_id: "M5 9h14M5 15h14M10 4 8 20M16 4l-2 16",
  container: "M3 4h18v16H3z",
};

export function FieldTypeIcon({type, size = 18}: {type: FieldTypeID; size?: number}) {
  return <svg className="ps-fg-icon" width={size} height={size} viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.7"
    strokeLinecap="round" strokeLinejoin="round" aria-hidden="true" focusable="false"><path d={paths[type]}/></svg>;
}

// The drawings a flexible layout can show in the module picker: wireframes of common sections.
const thumbnails: Record<LayoutThumbnail, string> = {
  hero: "M6 6h88v48H6zM20 24h40M20 32h28",
  cards: "M6 10h26v40H6zM37 10h26v40H37zM68 10h26v40H68z",
  accordion: "M6 8h88v10H6zM6 22h88v18H6zM6 44h88v10H6z",
  benefits: "M18 15a7 7 0 1 0 0 14 7 7 0 0 0 0-14zM50 15a7 7 0 1 0 0 14 7 7 0 0 0 0-14zM82 15a7 7 0 1 0 0 14 7 7 0 0 0 0-14zM8 38h20M40 38h20M72 38h20",
  cta: "M6 20h88v22H6zM62 26h26v10H62z",
  slider: "M16 10h68v38H16zM10 29H6M90 29h4M44 54h1M50 54h1M56 54h1",
  stats: "M14 22h16M42 22h16M70 22h16M12 36h20M40 36h20M68 36h20",
  tabs: "M6 10h20v8H6zM28 10h20v8H28zM50 10h20v8H50zM6 18h88v34H6z",
  "text-image": "M8 16h36M8 24h36M8 32h30M8 40h34M54 10h38v38H54z",
  quote: "M14 16v10h8M30 16v10h8M14 36h70M14 44h50",
  list: "M8 12h50M8 20h80M8 30h50M8 38h80M8 48h50",
  form: "M8 10h84v9H8zM8 23h84v9H8zM8 38h24v10H8z",
  gallery: "M6 8h28v20H6zM38 8h28v20H38zM70 8h24v20H70zM6 32h28v20H6zM38 32h28v20H38zM70 32h24v20H70z",
  text: "M8 12h84M8 20h84M8 28h70M8 36h84M8 44h60",
};

export function LayoutDrawing({thumbnail}: {thumbnail?: LayoutThumbnail}) {
  return <svg className="ps-fg-drawing" viewBox="0 0 100 60" fill="none" stroke="currentColor" strokeWidth="2" aria-hidden="true" focusable="false">
    <path d={thumbnails[thumbnail ?? "text"]}/>
  </svg>;
}
