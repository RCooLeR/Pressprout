const attemptKey = "pressprout-passive-sign-in";

export function reservePassiveSignIn(): boolean {
  try {
    if (window.location.origin === "null" || window.sessionStorage.getItem(attemptKey)) return false;
    window.sessionStorage.setItem(attemptKey, "1");
    return true;
  } catch {
    return false;
  }
}

export function openAuthorizationURL(value: string) {
  const url = new URL(value);
  const local = /^(localhost|.+\.localhost|127(?:\.\d{1,3}){3}|\[::1\])$/i.test(url.hostname);
  if (url.username || url.password || (url.protocol !== "https:" && !(local && url.protocol === "http:"))) {
    throw new Error("Shared sign-in could not be completed. Try again or contact the site operator.");
  }
  window.location.assign(url.href);
}
