import {useEffect, useState} from "react";
import {Notice} from "@rcooler/react-admin";
import {errorText} from "../../api";
import {useMessages} from "../../desk-language";
import {loadAliases, releaseAlias} from "./term-api";
import type {Term} from "./term-api";
import {archivePath} from "./taxonomies";
import {taxonomiesMessages} from "./taxonomies-messages";

// The archive addresses of one localization: the current one, and earlier slugs that still
// redirect to it until an operator releases them.
export function TermAddresses({term, publicOrigin, disabled, onBusy, dismissLabel}: {
  term: Term;
  publicOrigin: string;
  disabled: boolean;
  onBusy: (busy: boolean) => void;
  dismissLabel: string;
}) {
  const t = useMessages(taxonomiesMessages);
  const [aliases, setAliases] = useState<string[]>();
  const [problem, setProblem] = useState("");
  const [message, setMessage] = useState("");
  const [releasing, setReleasing] = useState(false);
  const [revision, setRevision] = useState(0);
  const link = (slug: string) => archivePath(term.locale, term.kind, slug);
  const absolute = (slug: string) => new URL(link(slug), publicOrigin || window.location.origin).href;
  useEffect(() => {
    const request = new AbortController();
    setProblem("");
    loadAliases(term.term_id, term.locale, request.signal).then(items => { if (!request.signal.aborted) setAliases(items); },
      error => { if (!request.signal.aborted) setProblem(errorText(error)); });
    return () => request.abort();
  }, [term.term_id, term.locale, term.slug, revision]);

  async function release(slug: string) {
    if (disabled || releasing ||
      !window.confirm(t("Release {address}? It will stop redirecting to this archive and another term can use the address.", {address: link(slug)}))) return;
    setReleasing(true);
    onBusy(true);
    setProblem("");
    setMessage("");
    try {
      await releaseAlias(term.term_id, term.locale, slug);
      setMessage(t("Archive address released."));
      setRevision(previous => previous + 1);
    } catch (error) {
      setProblem(errorText(error));
    } finally {
      setReleasing(false);
      onBusy(false);
    }
  }

  return <div className="ps-term-addresses">
    {problem && <Notice tone="error" inline><span lang="en">{problem}</span></Notice>}
    {message && <Notice tone="success" inline dismissLabel={dismissLabel} onDismiss={() => setMessage("")}>{message}</Notice>}
    <dl>
      <dt>{t("Current address")}</dt>
      <dd><a href={absolute(term.slug)}>{link(term.slug)}</a></dd>
      <dt>{t("Previous addresses")}</dt>
      <dd>
        {aliases === undefined ? !problem && <span role="status" className="ps-term-none">…</span>
          : aliases.length === 0 ? <span className="ps-term-none">{t("No previous addresses.")}</span>
          : <ul>{aliases.map(slug => <li key={slug}>
            <a href={absolute(slug)}>{link(slug)}</a>
            <button type="button" className="rc-button ps-term-release" disabled={disabled || releasing}
              aria-label={t("Release {address}", {address: link(slug)})} onClick={() => void release(slug)}>{t("Release address")}</button>
          </li>)}</ul>}
      </dd>
    </dl>
  </div>;
}
