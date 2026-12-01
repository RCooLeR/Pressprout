import type {BlockKind, InsertableBlock} from "./block-model";

// Stroke icons for the block canvas (20 px grid, currentColor). Decorative: every control that
// shows one also has a text label or an aria-label.

const paths = {
  "paragraph": "M11 4v12M14 4v12M15 4H8.5a3.5 3.5 0 0 0 0 7H11",
  "heading": "M5 4v12M13 4v12M5 10h8M16 9l2-1v8",
  "rich-text": "M4 5h12M4 9h12M4 13h12M4 17h7",
  "quote": "M5 13c0-4 1.5-6 4-7M11 13c0-4 1.5-6 4-7M5 13h3v3H5zM11 13h3v3h-3z",
  "bulleted-list": "M8 5h9M8 10h9M8 15h9M3.5 5h.01M3.5 10h.01M3.5 15h.01",
  "numbered-list": "M8 5h9M8 10h9M8 15h9M3 4h1v3M3 9.5c0-.6.5-1 1-1s1 .4 1 1-2 1.8-2 2.5h2M3 14h2l-1 1.2c.6 0 1 .4 1 .9s-.5.9-1 .9H3",
  "list": "M8 5h9M8 10h9M8 15h9M3.5 5h.01M3.5 10h.01M3.5 15h.01",
  "image": "M3 4h14v12H3zM3 13l4-4 3 3 2-2 5 5M12.5 7.5h.01",
  "product": "M3 6l7-3 7 3v9l-7 3-7-3zM3 6l7 3 7-3M10 9v9",
  "resource": "M8.5 11.5l3-3M7 9.5L5.5 11a2.5 2.5 0 0 0 3.5 3.5l1.5-1.5M13 10.5l1.5-1.5A2.5 2.5 0 0 0 11 5.5L9.5 7",
  "section": "M4 4h12v4H4zM4 11h12v5H4zM7 6h6M7 13.5h6",
  "field-row": "M3 4h14v4H3zM3 10h6v6H3zM11 10h6v6h-6z",
  "source": "M7 6l-4 4 4 4M13 6l4 4-4 4M11 4l-2 12",
  "extension": "M8 3h4v3a1.5 1.5 0 1 0 3 0V3h2v5h-3a1.5 1.5 0 1 0 0 3h3v6H3V3h5z",
  "plus": "M10 4v12M4 10h12",
  "list-view": "M3 5h2M3 10h2M3 15h2M8 5h9M8 10h9M8 15h9",
  "up": "M5 12.5l5-5 5 5",
  "down": "M5 7.5l5 5 5-5",
  "more": "M10 4.5h.01M10 10h.01M10 15.5h.01",
  "close": "M5 5l10 10M15 5L5 15",
  "settings": "M10 7.5a2.5 2.5 0 1 0 0 5 2.5 2.5 0 0 0 0-5zM10 2.5v2M10 15.5v2M2.5 10h2M15.5 10h2M4.7 4.7l1.4 1.4M13.9 13.9l1.4 1.4M4.7 15.3l1.4-1.4M13.9 6.1l1.4-1.4",
  "replace": "M4 8a6 6 0 0 1 10.5-3M16 12a6 6 0 0 1-10.5 3M14.5 2v3h-3M5.5 18v-3h3",
  "undo": "M7 7h6a4 4 0 0 1 0 8H9M7 7l3-3M7 7l3 3",
  "redo": "M13 7H7a4 4 0 0 0 0 8h4M13 7l-3-3M13 7l-3 3",
  "drag": "M7.5 5h.01M12.5 5h.01M7.5 10h.01M12.5 10h.01M7.5 15h.01M12.5 15h.01",
  "pattern": "M3 3h6v6H3zM11 3h6v6h-6zM3 11h6v6H3zM11 11h6v6h-6z",
} as const;

export type IconName = keyof typeof paths;

export function BlockIcon({name, size = 20}: {name: IconName | BlockKind | InsertableBlock; size?: number}) {
  return <svg className="ps-block-icon" width={size} height={size} viewBox="0 0 20 20" fill="none" stroke="currentColor" strokeWidth="1.6"
    strokeLinecap="round" strokeLinejoin="round" aria-hidden="true" focusable="false">
    <path d={paths[name as IconName] ?? paths.extension}/>
  </svg>;
}
