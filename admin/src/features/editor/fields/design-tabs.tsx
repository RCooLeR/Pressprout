// Content and Design tabs around a module's fields or a block's settings. Both panels stay mounted, so
// typing keeps its state; an invalid field in the hidden Content tab brings that tab back on save.
import {useRef, useState} from "react";
import type {ReactNode} from "react";
import {TabPanels} from "@rcooler/react-admin";
import {useMessages} from "../../../desk-language";
import {designMessages} from "./design-panel";

export function DesignTabs({label, content, design, contentLabel}: {
  label: string; content: ReactNode; design: ReactNode;
  /** The first tab's name: "Content" for a module, "Settings" for a block. */
  contentLabel?: "Content" | "Settings";
}) {
  const t = useMessages(designMessages);
  const [current, setCurrent] = useState("content");
  const first = useRef<HTMLDivElement>(null);
  return <div className="ps-design-tabs" onInvalidCapture={event => {
    if (current !== "content" && first.current?.contains(event.target as Node)) setCurrent("content");
  }}>
    <TabPanels label={label} current={current} onSelect={setCurrent} keepMounted tabs={[
      {key: "content", label: t(contentLabel ?? "Content"), content: <div ref={first}>{content}</div>},
      {key: "design", label: t("Design"), content: design},
    ]}/>
  </div>;
}
