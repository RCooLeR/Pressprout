import type {RichHTMLImage} from "./rich-html";

// The classic editor's inline images, between the editor and React. The editor (a lazily loaded
// Tiptap surface) renders each image node as an empty element and announces it here; the classic
// body renders the image's preview and tools into that element through a portal, so they keep the
// desk's language and session. While the editor is mounted it also lends its image commands:
// insert at the caret, change, remove and select an image.

export type ImageAttrs = RichHTMLImage["attrs"];

export interface ImageView {
  key: number;
  element: HTMLElement;
  attrs: ImageAttrs;
  selected: boolean;
}

/** The mounted editor's image commands. */
export interface ImageCommands {
  /** Inserts images at the caret: in place of an empty paragraph, else after (or before) the text block, splitting it at the caret. */
  insert(images: readonly ImageAttrs[]): boolean;
  update(key: number, attrs: Partial<ImageAttrs>): void;
  remove(key: number): void;
  select(key: number): void;
}

export class ClassicImageViews {
  commands?: ImageCommands;
  /** Opens an image's details from the keyboard (Enter on a selected image). */
  openDetails?: (key: number) => void;
  private views = new Map<number, ImageView>();
  private listeners = new Set<() => void>();
  private snapshot: readonly ImageView[] = [];

  subscribe = (listener: () => void) => {
    this.listeners.add(listener);
    return () => { this.listeners.delete(listener); };
  };

  getSnapshot = () => this.snapshot;

  view(key: number): ImageView | undefined {
    return this.views.get(key);
  }

  set(view: ImageView) {
    this.views.set(view.key, view);
    this.publish();
  }

  patch(key: number, patch: Partial<ImageView>) {
    const view = this.views.get(key);
    if (view) this.set({...view, ...patch});
  }

  delete(key: number) {
    if (this.views.delete(key)) this.publish();
  }

  private publish() {
    this.snapshot = [...this.views.values()];
    for (const listener of this.listeners) listener();
  }
}
