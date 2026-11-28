import {useCallback, useState} from "react";

// A polite live region for results that have no visible focus change, such as a moved tree
// item. Render the region once and call announce with the sentence to read. Product-neutral.

export function useAnnouncer() {
  const [message, setMessage] = useState({text: "", serial: 0});
  const announce = useCallback((text: string) => setMessage(previous => ({text, serial: previous.serial + 1})), []);
  // The serial keys the node so that the same sentence twice is read twice.
  const region = <p className="visually-hidden" role="status" aria-live="polite" aria-atomic="true">
    <span key={message.serial}>{message.text}</span>
  </p>;
  return {announce, region};
}
