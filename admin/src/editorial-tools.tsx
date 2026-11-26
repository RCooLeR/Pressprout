import {useEffect, useState} from "react";
import type {ReactNode} from "react";
import {useDeskLanguage, useMessages} from "./desk-language";

type Assistant = typeof import("./editorial-assistant");
let loaded: Assistant | undefined;
const messages = {
  "Loading editorial tools…": "Завантаження редакційних інструментів…",
  "The editorial tools could not load. Save any changes before reloading the page.": "Не вдалося завантажити редакційні інструменти. Збережіть свої зміни, перш ніж оновити сторінку.",
};

export function EditorialTools({children}: {children: (assistant: Assistant) => ReactNode}) {
  const {locale} = useDeskLanguage();
  const t = useMessages(messages);
  const [assistant, setAssistant] = useState<Assistant | null | undefined>(loaded);
  useEffect(() => {
    if (assistant !== undefined) return;
    let mounted = true;
    void import("./editorial-assistant").then(module => {
      // Only cache the module's code. The active component owns account grants,
      // prompts and proposals and drops that state on its normal unmount.
      loaded = module;
      if (mounted) setAssistant(module);
    }, () => { if (mounted) setAssistant(null); });
    return () => { mounted = false; };
  }, [assistant]);
  if (assistant) return children(assistant);
  if (assistant === null) return <p lang={locale} role="alert">{t("The editorial tools could not load. Save any changes before reloading the page.")}</p>;
  return <p lang={locale} role="status">{t("Loading editorial tools…")}</p>;
}
