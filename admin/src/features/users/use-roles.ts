import {useCallback, useEffect, useState} from "react";
import {errorText} from "../../api";
import {useMessages} from "../../desk-language";
import {listCustomRoles} from "./api";
import type {CustomRole} from "./api";
import {usersMessages} from "./users-messages";

/** The site's custom roles, every page of them; a failed read keeps the built-in roles usable. */
export function useCustomRoles(onDenied: (error: unknown) => boolean) {
  const [roles, setRoles] = useState<CustomRole[]>([]);
  const [pending, setPending] = useState(true);
  const [problem, setProblem] = useState("");
  const [attempt, setAttempt] = useState(0);
  useEffect(() => {
    const request = new AbortController();
    setPending(true);
    setProblem("");
    (async () => {
      const all: CustomRole[] = [];
      let after = "";
      do {
        const page = await listCustomRoles(after, request.signal);
        all.push(...page.items.filter(role => !all.some(known => known.id === role.id)));
        after = page.next ?? "";
      } while (after && !request.signal.aborted);
      if (!request.signal.aborted) setRoles(all);
    })().catch(error => {
      if (!request.signal.aborted && !onDenied(error)) setProblem(errorText(error));
    }).finally(() => {
      if (!request.signal.aborted) setPending(false);
    });
    return () => request.abort();
  }, [attempt]);
  return {roles, pending, problem, retry: () => setAttempt(previous => previous + 1)};
}

/** A role's name in the desk language; custom roles keep the label the site gave them. */
export function useRoleLabel(custom: readonly CustomRole[]) {
  const t = useMessages(usersMessages);
  return useCallback((id: string) => {
    switch (id) {
      case "admin": return t("Administrator");
      case "garden_admin": return t("Garden admin");
      case "editor": return t("Editor");
      case "publisher": return t("Publisher");
      case "translator": return t("Translator");
      case "reviewer": return t("Reviewer");
      case "author": return t("Author");
      case "viewer": return t("Viewer");
      default: return custom.find(role => role.id === id)?.label ?? id;
    }
  }, [t, custom]);
}

/** A capability's name in the desk language. */
export function useCapabilityLabel() {
  const t = useMessages(usersMessages);
  return useCallback((capability: string) => {
    switch (capability) {
      case "content": return t("Edit content");
      case "seo": return t("Edit SEO");
      case "publish": return t("Publish");
      case "media": return t("Manage media");
      case "menus": return t("Manage menus");
      case "taxonomy": return t("Manage categories and tags");
      case "discussion": return t("Moderate discussion");
      case "forms": return t("Review form entries");
      case "themes": return t("Manage themes");
      case "analytics": return t("View analytics");
      case "downloads": return t("Manage downloads");
      case "users": return t("Manage users");
      case "settings": return t("Manage settings");
      case "agents": return t("Connect AI agents");
      case "admin_bar": return t("View admin bar");
      case "debug_bar": return t("Use debug bar and logs");
      case "view": return t("View drafts");
      case "own_content": return t("Edit own content");
      case "review": return t("Review drafts");
      case "trash": return t("Manage Trash");
      case "comment": return t("Comment on drafts");
      default: return capability;
    }
  }, [t]);
}
