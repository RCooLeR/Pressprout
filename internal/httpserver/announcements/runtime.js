(() => {
  const locale = document.currentScript.dataset.locale;
  const base = "/_pressprout/announcements/";

  function render(item, expires) {
    const key = "pressprout:announcement:" + item.key;
    try {
      if (sessionStorage.getItem(key)) return;
    } catch { /* Storage is optional. */ }

    const host = document.createElement("pressprout-announcement");
    const root = host.attachShadow({mode: "open"});
    const style = document.createElement("link");
    style.rel = "stylesheet";
    style.href = base + "style.css";
    const modal = item.placement === "dialog";
    const panel = document.createElement(modal ? "dialog" : "aside");
    panel.className = item.placement;
    panel.setAttribute("aria-labelledby", item.title ? "title" : "message");
    if (item.title) panel.setAttribute("aria-describedby", "message");
    const copy = document.createElement("div");
    copy.setAttribute("dir", "auto");
    if (!modal) copy.setAttribute("role", "status");
    if (item.title) {
      const title = document.createElement("strong");
      title.id = "title";
      title.textContent = item.title;
      copy.append(title);
    }
    const message = document.createElement("span");
    message.id = "message";
    message.textContent = item.message;
    copy.append(message);
    panel.append(copy);
    if (item.link_label && item.link_url) {
      const link = document.createElement("a");
      link.href = new URL(item.link_url, location.origin).href;
      if (link.protocol === "https:" || link.origin === location.origin) {
        link.textContent = item.link_label;
        panel.append(link);
      }
    }
    const close = document.createElement("button");
    close.type = "button";
    close.textContent = "\u00d7";
    close.setAttribute("aria-label", item.close_label);
    panel.append(close);

    let timer, consentObserver;
    function remove() {
      clearTimeout(timer);
      consentObserver?.disconnect();
      if (modal && panel.open) panel.close();
      host.remove();
    }
    function dismiss() {
      try { sessionStorage.setItem(key, "1"); } catch { /* Close for this page only. */ }
      remove();
    }
    close.addEventListener("click", dismiss);
    panel.addEventListener("cancel", dismiss);
    function checkExpiry() {
      const remaining = expires - Date.now();
      if (remaining <= 0) remove();
      else if (Number.isFinite(remaining)) timer = setTimeout(checkExpiry, Math.min(remaining, 2147483647));
    }

    // Consent can finish loading after the page. Never cover its controls
    // with a modal, or count yielding to them as a visitor dismissal.
    function consentVisible() {
      return document.querySelector(".consent-banner, .consent-dialog[open]")?.getClientRects().length > 0;
    }
    // Keep the panel out of the page until its isolated stylesheet is ready.
    style.onload = () => {
      if (Date.now() >= expires || (modal && (document.querySelector(":modal") || consentVisible()))) {
        remove();
        return;
      }
      root.append(panel);
      if (modal) {
        close.autofocus = true;
        panel.showModal();
        if (document.querySelector("script[data-consent-config]")) {
          consentObserver = new MutationObserver(() => { if (consentVisible()) remove(); });
          consentObserver.observe(document.body, {childList: true, subtree: true, attributeFilter: ["hidden", "open"]});
        }
      }
      checkExpiry();
    };
    style.onerror = remove;
    root.append(style);
    if (item.placement === "bar") document.body.prepend(host);
    else document.body.append(host);
  }

  async function load() {
    const query = new URLSearchParams({locale, path: decodeURIComponent(location.pathname)});
    const response = await fetch(base + "current?" + query, {
      cache: "no-store", credentials: "omit", referrerPolicy: "no-referrer",
    });
    if (response.status !== 200) return;
    const item = await response.json();
    const expires = item.expires_in_ms ? Date.now() + item.expires_in_ms : Infinity;
    setTimeout(() => {
      if (Date.now() < expires) render(item, expires);
    }, item.delay_seconds * 1000);
  }

  load().catch(() => { /* A message must never interrupt the page. */ });
})();
