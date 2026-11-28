// A confirmation dialog on the native <dialog> element: showModal() makes the rest of the page
// inert and traps focus, Escape cancels, and focus returns to the control that opened it. The
// safe choice (Cancel) has the first focus, so Enter never confirms a destructive action by
// accident. Product-neutral; an extraction candidate for @rcooler/react-admin.
import {useEffect, useId, useRef} from "react";
import type {ReactNode} from "react";

export interface ConfirmDialogProps {
  title: ReactNode;
  children: ReactNode;
  confirmLabel: string;
  cancelLabel: string;
  /** Shown on the confirm button while the action runs; both buttons are disabled meanwhile. */
  busyLabel?: string;
  busy?: boolean;
  tone?: "danger" | "default";
  onConfirm: () => void;
  onCancel: () => void;
  className?: string;
}

export function ConfirmDialog({title, children, confirmLabel, cancelLabel, busyLabel, busy = false, tone = "default", onConfirm, onCancel, className}: ConfirmDialogProps) {
  const dialog = useRef<HTMLDialogElement>(null);
  const cancelButton = useRef<HTMLButtonElement>(null);
  const titleID = useId();
  const bodyID = useId();
  const cancel = useRef(onCancel);
  cancel.current = onCancel;
  const working = useRef(busy);
  working.current = busy;
  useEffect(() => {
    const element = dialog.current;
    if (!element) return;
    const opener = document.activeElement instanceof HTMLElement ? document.activeElement : null;
    if (!element.open) element.showModal();
    cancelButton.current?.focus();
    const onCancelEvent = (event: Event) => {
      event.preventDefault();
      if (!working.current) cancel.current();
    };
    element.addEventListener("cancel", onCancelEvent);
    return () => {
      element.removeEventListener("cancel", onCancelEvent);
      if (element.open) element.close();
      if (opener?.isConnected) opener.focus();
    };
  }, []);
  return <dialog ref={dialog} className={["ps-confirm-dialog", className].filter(Boolean).join(" ")} aria-labelledby={titleID} aria-describedby={bodyID}>
    <div className="ps-confirm-dialog-frame">
      <h2 id={titleID} className="ps-confirm-dialog-title">{title}</h2>
      <div id={bodyID} className="ps-confirm-dialog-body">{children}</div>
      <footer className="ps-confirm-dialog-footer">
        <button ref={cancelButton} type="button" className="rc-button" disabled={busy} onClick={onCancel}>{cancelLabel}</button>
        <button type="button" className={tone === "danger" ? "rc-button ps-confirm-dialog-danger" : "rc-button rc-button-primary"} disabled={busy}
          onClick={onConfirm}>{busy && busyLabel ? busyLabel : confirmLabel}</button>
      </footer>
    </div>
  </dialog>;
}
