import {useEffect, useRef, useState} from "react";
import type {ReactNode} from "react";
import {DeskIcon} from "./desk-icons";

export function AccountMenu({username, children}: {username: string; children: ReactNode}) {
  const menu = useRef<HTMLDetailsElement>(null);
  const trigger = useRef<HTMLElement>(null);
  const [open, setOpen] = useState(false);

  useEffect(() => {
    const element = menu.current;
    if (!open || !element) return;
    const dismissOutside = (event: Event) => {
      if (event.target instanceof Node && !element.contains(event.target)) element.open = false;
    };
    document.addEventListener("pointerdown", dismissOutside);
    document.addEventListener("focusin", dismissOutside);
    return () => {
      document.removeEventListener("pointerdown", dismissOutside);
      document.removeEventListener("focusin", dismissOutside);
    };
  }, [open]);

  return <details className="ps-account-menu" ref={menu} onToggle={event => {
    if (event.target === event.currentTarget) setOpen(event.currentTarget.open);
  }} onKeyDown={event => {
    if (event.key !== "Escape" || !event.currentTarget.open || event.currentTarget.querySelector("dialog[open]")) return;
    event.preventDefault();
    event.currentTarget.open = false;
    trigger.current?.focus();
  }}>
    <summary ref={trigger}><DeskIcon name="users" size={16}/><bdi>{username}</bdi></summary>
    <div className="ps-account-panel">{children}</div>
  </details>;
}
