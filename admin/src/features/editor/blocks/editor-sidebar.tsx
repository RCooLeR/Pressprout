import {useCallback, useEffect, useId, useRef, useState} from "react";
import type {ReactNode} from "react";
import {useMessages} from "../../../desk-language";
import {blockEditorMessages} from "./block-editor-messages";

// The edit screen's sidebar. The Publish box stays on top in both editors (it never remounts when
// the body switches editor). With the block editor two tabs follow, like the familiar settings
// sidebar: Article (the other boxes) and Block (the selected block's settings, filled by the canvas
// through a portal). Selecting a block opens Block.

export function EditorSidebar({blockMode, selected, reveal, top, children, inspectorRef}: {
  blockMode: boolean;
  /** The selected block's ID; a new selection opens the Block tab. */
  selected: string;
  /** Increase to open the Block tab and bring it into view. */
  reveal: number;
  /** Shown on top, above the tabs in block mode (the Publish box). */
  top?: ReactNode;
  /** The article's boxes. */
  children: ReactNode;
  inspectorRef: (element: HTMLDivElement | null) => void;
}) {
  const t = useMessages(blockEditorMessages);
  const [tab, setTab] = useState<"article" | "block">("article");
  const id = useId();
  const blockPanel = useRef<HTMLDivElement | null>(null);
  const panelRef = useCallback((element: HTMLDivElement | null) => { blockPanel.current = element; inspectorRef(element); }, [inspectorRef]);
  useEffect(() => { if (blockMode && selected) setTab("block"); }, [blockMode, selected]);
  useEffect(() => {
    if (!reveal || !blockMode) return;
    setTab("block");
    requestAnimationFrame(() => {
      blockPanel.current?.scrollIntoView({block: "nearest"});
      document.getElementById(`${id}-tab-block`)?.focus({preventScroll: true});
    });
  }, [reveal]);
  const showBlock = blockMode && tab === "block";
  return <>
    {top}
    {blockMode && <div role="tablist" aria-label={t("Sidebar")} className="ps-sidebar-tabs" onKeyDown={event => {
      if (event.key !== "ArrowLeft" && event.key !== "ArrowRight") return;
      event.preventDefault();
      const next = tab === "article" ? "block" : "article";
      setTab(next);
      document.getElementById(`${id}-tab-${next}`)?.focus();
    }}>
      {(["article", "block"] as const).map(key => <button key={key} id={`${id}-tab-${key}`} type="button" role="tab" aria-selected={tab === key}
        aria-controls={`${id}-panel-${key}`} tabIndex={tab === key ? 0 : -1} onClick={() => setTab(key)}>{t(key === "article" ? "Article" : "Block")}</button>)}
    </div>}
    <div id={`${id}-panel-article`} role={blockMode ? "tabpanel" : undefined} aria-labelledby={blockMode ? `${id}-tab-article` : undefined}
      hidden={showBlock} className="ps-sidebar-panel">{children}</div>
    <div id={`${id}-panel-block`} role={blockMode ? "tabpanel" : undefined} aria-labelledby={blockMode ? `${id}-tab-block` : undefined}
      hidden={!showBlock} className="ps-sidebar-panel ps-sidebar-block" ref={panelRef}/>
  </>;
}
