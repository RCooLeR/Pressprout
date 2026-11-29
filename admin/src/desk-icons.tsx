// Outline icons for the desk shell. Each icon is one path on a 24-unit grid,
// drawn with the current text colour so it follows the light and dark themes.
const paths = {
  plus: "M12 5v14M5 12h14",
  overview: "M4 4h6v6H4zM14 4h6v6h-6zM4 14h6v6H4zM14 14h6v6h-6z",
  analytics: "M4 20V11M10 20V5M16 20v-6M21 20H3",
  articles: "M14 3H7a2 2 0 0 0-2 2v14a2 2 0 0 0 2 2h10a2 2 0 0 0 2-2V8zM14 3v5h5M9 13h6M9 17h6",
  media: "M5 4h14a2 2 0 0 1 2 2v12a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2V6a2 2 0 0 1 2-2zM21 15l-5-5L6 20M8.5 8a1.5 1.5 0 1 0 0 3a1.5 1.5 0 1 0 0-3z",
  downloads: "M12 4v11M7 10l5 5 5-5M5 20h14",
  packages: "M12 3l8 4.5v9L12 21l-8-4.5v-9zM4 7.5l8 4.5 8-4.5M12 12v9",
  trash: "M4 7h16M9 7V4h6v3M6 7l1 13h10l1-13",
  reviews: "M3 12a9 9 0 1 0 18 0a9 9 0 1 0-18 0zM8.5 12.5l2.5 2.5 4.5-5",
  contributions: "M3 13h5l1.5 3h5l1.5-3h5M5.5 5h13L21 13v6a1 1 0 0 1-1 1H4a1 1 0 0 1-1-1v-6z",
  calendar: "M5 5h14a2 2 0 0 1 2 2v12a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2V7a2 2 0 0 1 2-2zM3 10h18M8 3v4M16 3v4",
  quality: "M4 18a8 8 0 1 1 16 0M12 18l4-6",
  seo: "M4 11a7 7 0 1 0 14 0a7 7 0 1 0-14 0zM20 20l-4-4",
  guides: "M5 3h13v18H7a2 2 0 0 1-2-2zM5 17a2 2 0 0 1 2-2h11",
  navigation: "M4 6h16M4 12h16M4 18h10",
  reading: "M4 11l8-7 8 7M6 9.5V20h12V9.5",
  options: "M4 7h10M18 7h2M4 17h4M12 17h8M14 7a2 2 0 1 0 4 0a2 2 0 1 0-4 0zM8 17a2 2 0 1 0 4 0a2 2 0 1 0-4 0z",
  taxonomy: "M5 9h15M4 15h15M10 3L8 21M16 3l-2 18",
  themes: "M5 3h14a2 2 0 0 1 2 2v14a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2V5a2 2 0 0 1 2-2zM3 9h18M9 21V9",
  redirects: "M4 7h11a4 4 0 0 1 0 8H8M11 12l-3 3 3 3",
  types: "M12 3l9 5-9 5-9-5zM3 13l9 5 9-5",
  users: "M5.5 8a3.5 3.5 0 1 0 7 0a3.5 3.5 0 1 0-7 0zM3 20a6 6 0 0 1 12 0M16 4.5a3.5 3.5 0 0 1 0 7M18 14.5a6 6 0 0 1 3 5.5",
  mail: "M5 5h14a2 2 0 0 1 2 2v10a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2V7a2 2 0 0 1 2-2zM3 7l9 6 9-6",
  diagnostics: "M3 12h4l3-8 4 16 3-8h4",
  security: "M12 3l8 3v6c0 4.5-3.4 8.2-8 9-4.6-.8-8-4.5-8-9V6z",
  network: "M3 12a9 9 0 1 0 18 0a9 9 0 1 0-18 0zM3 12h18M12 3a14 14 0 0 1 0 18a14 14 0 0 1 0-18",
  external: "M14 4h6v6M20 4l-9 9M18 14v5a1 1 0 0 1-1 1H5a1 1 0 0 1-1-1V7a1 1 0 0 1 1-1h5",
  menu: "M4 7h16M4 12h16M4 17h16",
  signOut: "M10 4H4v16h6M9 12h12M17 8l4 4-4 4",
  close: "M6 6l12 12M18 6L6 18",
  sun: "M8 12a4 4 0 1 0 8 0a4 4 0 1 0-8 0zM12 2v2M12 20v2M4.9 4.9l1.4 1.4M17.7 17.7l1.4 1.4M2 12h2M20 12h2M4.9 19.1l1.4-1.4M17.7 6.3l1.4-1.4",
  moon: "M20 14.5A8 8 0 1 1 9.5 4a6.5 6.5 0 0 0 10.5 10.5z",
} as const;

export type DeskIconName = keyof typeof paths;

export function DeskIcon({name, size = 18}: {name: DeskIconName; size?: number}) {
  return <svg className="ps-icon-glyph" viewBox="0 0 24 24" width={size} height={size} aria-hidden="true" focusable="false"
    fill="none" stroke="currentColor" strokeWidth={1.75} strokeLinecap="round" strokeLinejoin="round">
    <path d={paths[name]}/>
  </svg>;
}
