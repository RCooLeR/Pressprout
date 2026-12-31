(() => {
  const locale = document.currentScript.dataset.locale;
  const base = "/_pressprout/announcements/";

  // Remember only which actions this browser has counted, without a visitor ID.
  // The consent policy declares the storage key for cleanup on withdrawal.
  function firstAction(item, action, policy) {
    const key = "pressprout-announcements";
    try {
      const saved = JSON.parse(localStorage.getItem(key) || "{}");
      const flags = saved.site === policy.site && saved.epoch === policy.epoch ? saved.flags : {};
      const bit = {view: 1, click: 2, dismiss: 4}[action];
      if (flags[item.id] & bit) return false;
      flags[item.id] = (flags[item.id] || 0) | bit;
      // Keep bounded history as old messages leave the site.
      if (Object.keys(flags).length > 128) delete flags[Object.keys(flags)[0]];
      localStorage.setItem(key, JSON.stringify({site: policy.site, epoch: policy.epoch, flags}));
      return true;
    } catch { return false; }
  }

  // Use the layer initialized by the consent adapter. Never load a tag here
  // or queue events while a destination is blocked or still initializing.
  function googleEvent(controller, item, action) {
    const {services, vendors} = controller.state.config.policy;
    const ga = services.find(s => s.kind === "ga4");
    const gtm = services.find(s => s.kind === "gtm");
    const name = "announcement_" + action;
    const fields = {announcement_id: item.id, announcement_placement: item.placement};
    if (window.self !== window.top || (ga && !controller.isAllowed(ga.id))) return false;
    if (ga && vendors?.google?.ga4_delivery !== "gtm") {
      if (location.search || location.hash) return false;
      const layer = gtm ? window.dataLayer : window.rcoolerConsentLayer;
      if (!layer?.some(entry => entry?.[0] === "config" && entry[1] === ga.measurement_id)) return false;
      // The Google tag API consumes Arguments objects on its configured layer.
      function command() { layer.push(arguments); }
      command("event", name, {...fields, send_to: ga.measurement_id,
        page_location: location.origin + location.pathname, page_referrer: ""});
      return true;
    }
    if (!gtm || gtm.category !== "analytics" || !controller.isAllowed(gtm.id)) return false;
    const layer = window.dataLayer;
    if (!layer?.some(entry => entry?.event === "gtm.js") ||
        !layer.findLast(entry => entry?.event === "rcooler_consent_update")?.rcooler_consent?.analytics) return false;
    layer.push({event: name, ...fields});
    return true;
  }

  function track(panel, item, expires) {
    const service = "announcement-analytics";
    let controller, unsubscribe, visibility, tags;
    let stopped = false, visible = false, counted = false, forwarded = false;
    function record(action) {
      if (stopped || !controller || Date.now() >= expires || document.visibilityState !== "visible") return;
      try {
        const state = controller.state;
        if (!state.decided || state.pending || state.delivery !== "received" || !state.choices.analytics ||
            state.privacy_signals.gpc || navigator.globalPrivacyControl || navigator.doNotTrack === "1" ||
            !controller.isAllowed(service)) return;
        if (item.statistics && (action !== "view" || !counted)) {
          if (action === "view") counted = true;
          const first = firstAction(item, action, state.config.policy);
          fetch(base + "event", {method: "POST", keepalive: true, cache: "no-store", mode: "same-origin",
            referrerPolicy: "origin", headers: {"Content-Type": "application/json"},
            body: JSON.stringify({action, first, id: item.id, key: item.key, consent_event: state.event_id}),
          }).catch(() => {});
        }
        if (action !== "view" || !forwarded) {
          if (googleEvent(controller, item, action) && action === "view") {
            forwarded = true;
            tags?.disconnect();
          }
        }
      } catch { /* Measurement cannot block navigation or dismissal. */ }
    }
    function view() {
      if (visible && panel.isConnected) record("view");
    }
    function click(event) {
      if (event.target.closest("a") && (event.type === "click" || event.button === 1)) record("click");
    }
    if (item.id && window.rcoolerConsent && window.IntersectionObserver) {
      window.rcoolerConsent.then(installation => {
        if (stopped) return;
        controller = installation.controller;
        const {policy} = controller.state.config;
        if (!policy.services.some(s => s.id === service && s.kind === "custom" && s.category === "analytics")) return;
        visibility = new IntersectionObserver(entries => {
          visible = entries.at(-1).intersectionRatio >= 0.5;
          view();
        }, {threshold: 0.5});
        visibility.observe(panel);
        // A vendor may finish its own policy recheck after the receipt arrives.
        if (policy.services.some(s => s.kind === "ga4" || s.kind === "gtm")) {
          tags = new MutationObserver(view);
          tags.observe(document.head, {childList: true});
        }
        unsubscribe = controller.subscribe(() => queueMicrotask(view));
        document.addEventListener("visibilitychange", view);
        panel.addEventListener("click", click);
        panel.addEventListener("auxclick", click);
      }).catch(() => {});
    }
    return {
      dismiss() { record("dismiss"); },
      stop() {
        stopped = true;
        unsubscribe?.();
        visibility?.disconnect();
        tags?.disconnect();
        document.removeEventListener("visibilitychange", view);
        panel.removeEventListener("click", click);
        panel.removeEventListener("auxclick", click);
      },
    };
  }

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
    let countdown, countdownInterval;
    function formatCountdown(ms) {
      const total = Math.max(0, Math.ceil(ms / 1000));
      const days = Math.floor(total / 86400);
      const hours = Math.floor((total % 86400) / 3600);
      const minutes = Math.floor((total % 3600) / 60);
      const seconds = total % 60;
      if (days > 0) return `${days}d ${hours}h ${minutes}m ${seconds}s`;
      if (hours > 0) return `${hours}h ${minutes}m ${seconds}s`;
      return `${minutes}m ${seconds}s`;
    }
    function updateCountdown() {
      const remaining = expires - Date.now();
      if (remaining <= 0) {
        remove();
        return;
      }
      countdown.textContent = formatCountdown(remaining);
    }
    if (item.show_countdown && item.expires_in_ms && Number.isFinite(expires)) {
      countdown = document.createElement("time");
      countdown.className = "countdown";
      countdown.setAttribute("aria-live", "off");
      countdown.textContent = formatCountdown(expires - Date.now());
      panel.append(countdown);
    }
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

    let timer, consentObserver, tracking;
    function remove() {
      tracking?.stop();
      clearTimeout(timer);
      clearInterval(countdownInterval);
      consentObserver?.disconnect();
      if (modal && panel.open) panel.close();
      host.remove();
    }
    function dismiss() {
      tracking?.dismiss();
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
      if (countdown) {
        updateCountdown();
        countdownInterval = setInterval(updateCountdown, 1000);
      }
      tracking = track(panel, item, expires);
    };
    style.onerror = remove;
    root.append(style);
    if (item.placement === "inline") {
      const slot = document.querySelector("[data-pressprout-announcement-slot]");
      if (slot) slot.append(host);
      else (document.querySelector("main") || document.body).prepend(host);
    } else if (item.placement === "bar") {
      document.body.prepend(host);
    } else {
      document.body.append(host);
    }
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
