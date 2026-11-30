import type {DragEvent, ReactNode} from "react";
import {useMessages} from "../../../desk-language";
import {BlockIcon} from "./block-icons";
import type {IconName} from "./block-icons";
import {blockEditorMessages} from "./block-editor-messages";
import type {TransformTarget} from "./block-model";
import {MenuButton} from "./ui/menu-button";
import type {MenuItem} from "./ui/menu-button";
import {RovingToolbar} from "./ui/roving-toolbar";

// The selected block's toolbar: a drag handle, block type (and what it can become), move up and
// down, the block's own controls, and the options menu. The handle is for pointers only; the
// move buttons and Alt+Shift+arrows are the keyboard's way to move a block.

export function BlockToolbar({number, count, icon, label, transforms, tools, canDuplicate, onTransform, onMove, onInsert, onDuplicate,
  onSettings, onRemove, onCreatePattern, onDragStart, onDragEnd}: {
  /** The block's position, from 1. */
  number: number;
  count: number;
  icon: IconName;
  label: string;
  transforms: readonly {target: TransformTarget; label: string}[];
  /** The block's own controls; each control carries data-toolbar-item. */
  tools?: ReactNode;
  canDuplicate: boolean;
  onTransform: (target: TransformTarget) => void;
  onMove: (delta: -1 | 1) => void;
  onInsert: (where: "before" | "after") => void;
  onDuplicate: () => void;
  onSettings: () => void;
  onRemove: () => void;
  /** Opens "Create pattern"; undefined when patterns cannot be saved here. */
  onCreatePattern?: () => void;
  onDragStart: (event: DragEvent<HTMLElement>) => void;
  onDragEnd: () => void;
}) {
  const t = useMessages(blockEditorMessages);
  const typeContent = <><BlockIcon name={icon}/><span className="ps-toolbar-type-label">{label}</span></>;
  const options: MenuItem[] = [
    {key: "settings", label: t("Show block settings"), onSelect: onSettings},
    {key: "before", label: t("Add block before"), onSelect: () => onInsert("before")},
    {key: "after", label: t("Add block after"), onSelect: () => onInsert("after")},
    ...(canDuplicate ? [{key: "duplicate", label: t("Duplicate"), shortcut: "Ctrl+Shift+D", onSelect: onDuplicate}] : []),
    ...(onCreatePattern ? [{key: "pattern", label: t("Create pattern…"), onSelect: onCreatePattern}] : []),
    {key: "remove", label: t("Remove block"), shortcut: "Shift+Alt+Z", danger: true, onSelect: onRemove},
  ];
  return <RovingToolbar label={t("Block tools")} className="ps-block-toolbar">
    <span className="ps-drag-handle" draggable aria-hidden="true" title={t("Drag to move")} onDragStart={onDragStart} onDragEnd={onDragEnd}>
      <BlockIcon name="drag"/>
    </span>
    {transforms.length ? <MenuButton toolbarItem className="ps-toolbar-type" label={t("{type}: change block type", {type: label})}
      menuLabel={t("Transform to")} content={typeContent}
      items={transforms.map(transform => ({key: transform.target, label: transform.label, onSelect: () => onTransform(transform.target)}))}/>
      : <span className="ps-toolbar-type ps-toolbar-type-static">{typeContent}</span>}
    <span className="ps-toolbar-group">
      <button type="button" className="ps-icon-button" data-toolbar-item="" data-mover="up" disabled={number === 1}
        aria-label={t("Move block {number} up", {number})} onClick={() => onMove(-1)}><BlockIcon name="up"/></button>
      <button type="button" className="ps-icon-button" data-toolbar-item="" data-mover="down" disabled={number === count}
        aria-label={t("Move block {number} down", {number})} onClick={() => onMove(1)}><BlockIcon name="down"/></button>
    </span>
    {tools && <span className="ps-toolbar-group">{tools}</span>}
    <MenuButton toolbarItem className="ps-toolbar-more" label={t("Options")} content={<BlockIcon name="more"/>} items={options} align="end"/>
  </RovingToolbar>;
}
