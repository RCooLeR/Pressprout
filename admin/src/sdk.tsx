import { createRoot } from "react-dom/client";
import { App } from "./app";
import { DeskLanguageProvider, initialDeskLocale } from "./desk-language";
import { loadDeskLocale } from "./desk-language-packs";
import { DeskThemeProvider } from "./desk-theme";
import { ExtensionProvider } from "./admin-extension-runtime";
import { validateOptions } from "./admin-extension-state";
import { takeRecoveryEmailLink, takeResetLink } from "./account-recovery";
import { reservePassiveSignIn, restoreSignInDestination } from "./passive-sign-in";
import type { DeskOptions } from "./sdk-public";
export type * from "./sdk-public";
export { AdminWidget } from "./admin-extension-runtime";
export function newID() {
  return crypto.randomUUID();
}
const mounted = new WeakSet<HTMLElement>();
export async function mountDesk(element: HTMLElement, options: DeskOptions = {}) {
  if (mounted.has(element)) throw new Error("The desk is already mounted on this element.");
  validateOptions(options);
  mounted.add(element);
  try {
    const url = new URL(window.location.href),
      failed = url.searchParams.get("signin") === "failed",
      linked = url.searchParams.get("signin") === "linked";
    const localSignIn = failed || linked || url.searchParams.get("signin") === "local";
    const initialConfirmLink = takeRecoveryEmailLink(), initialResetLink = initialConfirmLink ? null : takeResetLink();
    if (initialResetLink || initialConfirmLink || localSignIn) reservePassiveSignIn();
    if (localSignIn) {
      url.searchParams.delete("signin");
      window.history.replaceState(window.history.state, "", url.pathname + url.search + window.location.hash);
    }
    if (!linked && !initialResetLink && !initialConfirmLink) restoreSignInDestination();
    await loadDeskLocale(initialDeskLocale()).catch(() => undefined);
    const root = createRoot(element);
    root.render(
      <DeskLanguageProvider>
        <DeskThemeProvider>
          <ExtensionProvider options={options}>
            <App
              initialResetLink={initialResetLink}
              initialConfirmLink={initialConfirmLink}
              localSignIn={localSignIn}
              initialNotice={linked
                ? "Linked sign-in added. Sign in again with your password or your organization."
                : ""}
              initialProblem={failed
                ? "Shared sign-in could not be completed. Try again or contact the site operator."
                : ""}
            />
          </ExtensionProvider>
        </DeskThemeProvider>
      </DeskLanguageProvider>,
    );
    return () => {
      root.unmount();
      mounted.delete(element);
    };
  } catch (error) {
    mounted.delete(element);
    throw error;
  }
}
