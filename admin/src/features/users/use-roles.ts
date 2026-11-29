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
      case "editor": return t("Editor");
      case "publisher": return t("Publisher");
      case "translator": return t("Translator");
      default: return custom.find(role => role.id === id)?.label ?? id;
    }
  }, [t, custom]);
}

/** A capability's name in the desk language. */
export function useCapabilityLabel() {
  const t = useMessages(usersMessages);
  return useCallback((capability: string) => {
    switch (capability) {
      case "content.read_draft": return t("Read drafts");
      case "content.preview": return t("Preview drafts");
      case "content.edit": return t("Edit drafts");
      case "content.publish": return t("Publish");
      case "discussion.moderate": return t("Moderate discussion");
      case "forms.review": return t("Review form entries");
      case "site.design_themes": return t("Design themes");
      case "site.manage_themes": return t("Manage themes");
      case "site.operate": return t("Manage users and settings");
      default: return capability;
    }
  }, [t]);
}
