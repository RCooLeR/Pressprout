import $ from "jquery";
import Modal from "bootstrap/js/dist/modal.js";

const element = document.querySelector('[data-exhibit-gallery="1"]');
if (element && element.dataset.mounted !== "true") {
  const label = element.dataset.open;
  const failure = element.dataset.failure;
  const image = element.querySelector("img");
  const caption = element.querySelector(".exhibit-dialog-caption");
  const status = element.querySelector('[role="status"]');
  if (label && failure && image && caption && status && label.length <= 300 && failure.length <= 300) {
    const modal = new Modal(element, {keyboard: true, focus: true, backdrop: true});
    let trigger;
    let disposed = false;
    element.dataset.mounted = "true";
    // No global jQuery is installed. Bootstrap's native lifecycle events stay
    // native; jQuery owns bounded enhancement and namespaced button handlers.
    element.addEventListener("hidden.bs.modal", () => {
      $(image).removeAttr("src").attr("alt", "");
      $(caption).text("");
      $(status).text("");
      if (trigger?.isConnected) trigger.focus();
      trigger = undefined;
    });
    $(image).on("error.exhibit", () => {
      if (image.hasAttribute("src")) $(status).text(failure);
    });
    let count = 0;
    $(".exhibit-body figure").each((_, figure) => {
      if (count >= 80) return false;
      const original = figure.querySelector("img");
      if (!original || figure.querySelector("[data-exhibit-open]")) return;
      const text = figure.querySelector("figcaption")?.textContent?.trim() || "";
      const alt = original.getAttribute("alt") || "";
      if (!alt && !text) return; // Decorative images do not need a second focus target.
      const button = document.createElement("button");
      button.type = "button";
      button.className = "btn btn-sm exhibit-view-image";
      button.dataset.exhibitOpen = "1";
      button.setAttribute("aria-haspopup", "dialog");
      button.setAttribute("aria-controls", element.id);
      $(button).text(label).on("click.exhibit", () => {
        if (disposed) return;
        let url;
        try { url = new URL(original.currentSrc || original.src, location.href); } catch { return; }
        if (!["http:", "https:"].includes(url.protocol) || url.username || url.password) return;
        trigger = button;
        $(caption).text(text.slice(0, 4000));
        $(status).text("");
        // Reuse the already delivered rendition. Never derive an original-file
        // URL or remove authorization parameters from a protected preview URL.
        $(image).attr("alt", alt).attr("src", url.href);
        modal.show(button);
      });
      $(figure).append(button);
      count++;
    });
    // Ordinary page navigation replaces this document. Avoid retaining modal
    // state if the browser restores it from its back/forward cache.
    addEventListener("pagehide", event => {
      if (event.persisted) modal.hide();
      else { disposed = true; modal.dispose(); }
    });
  }
}
