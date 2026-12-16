import {deskBase} from "./desk/router";

const attemptKey = "pressprout-passive-sign-in";
const destinationKey = "pressprout-sign-in-destination";

export function reservePassiveSignIn(): boolean {
  try {
    if (window.location.origin === "null" || window.sessionStorage.getItem(attemptKey)) return false;
    window.sessionStorage.setItem(attemptKey, "1");
    return true;
  } catch {
    return false;
  }
}

function authorizationURL(value: string) {
  const url = new URL(value);
  const local = /^(localhost|.+\.localhost|127(?:\.\d{1,3}){3}|\[::1\])$/i.test(url.hostname);
  if (url.username || url.password || (url.protocol !== "https:" && !(local && url.protocol === "http:"))) {
    throw new Error("Shared sign-in could not be completed. Try again or contact the site operator.");
  }
  return url.href;
}

export function openAuthorizationURL(value: string) {
  window.location.assign(authorizationURL(value));
}

export function openSignInURL(value: string) {
  const url = authorizationURL(value);
  try {
    const {pathname, search, hash} = window.location;
    const tab = hash.startsWith("#profile-") ? hash : "";
    if (pathname.startsWith(deskBase)) window.sessionStorage.setItem(destinationKey, pathname + search + tab);
  } catch { /* A blocked store must not prevent explicit sign-in. */ }
  window.location.assign(url);
}

// Consume once, even if the user skipped the provider and opened another Desk screen.
export function restoreSignInDestination() {
  try {
    const saved = window.sessionStorage.getItem(destinationKey);
    if (!saved) return;
    window.sessionStorage.removeItem(destinationKey);
    const {origin, pathname, search, hash} = window.location;
    if (pathname !== deskBase || search || hash || !saved.startsWith(deskBase)) return;
    const url = new URL(saved, origin);
    if (url.origin === origin && url.pathname.startsWith(deskBase)) {
      window.history.replaceState(window.history.state, "", url.pathname + url.search + url.hash);
    }
  } catch { /* Keep the current screen when storage or the saved route is unavailable. */ }
}
