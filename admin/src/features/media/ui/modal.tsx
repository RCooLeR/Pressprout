// A modal dialog on the native <dialog> element: showModal() makes the rest of the page inert
// and traps focus, Escape closes it, and focus returns to the control that opened it.
// Product-neutral; an extraction candidate for @rcooler/react-admin.
import {useEffect, useId, useRef} from "react";
import type {ReactNode} from "react";

export interface ModalProps {
  title: ReactNode;
  onClose: () => void;
  closeLabel: string;
  children: ReactNode;
  /** Buttons after the title, before the close button (previous and next item). */
  headerActions?: ReactNode;
  footer?: ReactNode;
  className?: string;
  /** The element focused when the dialog opens; the first focusable element by default. */
  initialFocus?: () => HTMLElement | null;
}

export function Modal({title, onClose, closeLabel, children, headerActions, footer, className, initialFocus}: ModalProps) {
  const dialog = useRef<HTMLDialogElement>(null);
  const titleID = useId();
  const close = useRef(onClose);
  close.current = onClose;
  useEffect(() => {
    const element = dialog.current;
    if (!element) return;
    const opener = document.activeElement instanceof HTMLElement ? document.activeElement : null;
    if (!element.open) element.showModal();
    initialFocus?.()?.focus();
    const cancel = (event: Event) => {
      event.preventDefault();
      close.current();
    };
    element.addEventListener("cancel", cancel);
    return () => {
      element.removeEventListener("cancel", cancel);
      if (element.open) element.close();
      if (opener?.isConnected) opener.focus();
    };
  }, []);
  return <dialog ref={dialog} className={["ps-modal", className].filter(Boolean).join(" ")} aria-labelledby={titleID}
    onClick={event => { if (event.target === dialog.current) onClose(); }}>
    <div className="ps-modal-frame">
      <header className="ps-modal-header">
        <h2 id={titleID}>{title}</h2>
        {headerActions}
        <button type="button" className="ps-modal-icon" aria-label={closeLabel} onClick={onClose}>
          <svg viewBox="0 0 24 24" width="18" height="18" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" aria-hidden="true">
            <path d="M6 6l12 12M18 6L6 18"/>
          </svg>
        </button>
      </header>
      <div className="ps-modal-body">{children}</div>
      {footer && <footer className="ps-modal-footer">{footer}</footer>}
    </div>
  </dialog>;
}

/** An icon button for a modal header, such as previous and next item. */
export function ModalIconButton({label, direction, disabled, onClick}: {label: string; direction: "previous" | "next"; disabled?: boolean; onClick: () => void}) {
  return <button type="button" className="ps-modal-icon" aria-label={label} disabled={disabled} onClick={onClick}>
    <svg viewBox="0 0 24 24" width="18" height="18" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" aria-hidden="true">
      <path d={direction === "previous" ? "M15 6l-6 6 6 6" : "M9 6l6 6-6 6"}/>
    </svg>
  </button>;
}
