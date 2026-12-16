import {useEffect, useState} from "react";
import {Notice} from "@rcooler/react-admin";
import {APIError, errorText} from "../../api";
import {useDeskLanguage, useMessages} from "../../desk-language";
import {deskPlural} from "../../desk-language-packs";
import {accessLost, endOtherSessions, endSession, readSessions} from "./api";
import type {AccountSession} from "./api";
import {sessionsEnded, usersMessages} from "./users-messages";

// Sessions: where the account is signed in now, this browser first, and a way to end the others.
export function ProfileSessions({onBusy, onNotice, close}: {
  onBusy: (busy: boolean) => void; onNotice: (notice: string) => void; close: (message?: string) => void;
}) {
  const t = useMessages(usersMessages);
  const {locale} = useDeskLanguage();
  const [sessions, setSessions] = useState<AccountSession[]>();
  const [problem, setProblem] = useState("");
  const [ending, setEnding] = useState(false);
  const [endFailure, setEndFailure] = useState("");
  const [bulkFailure, setBulkFailure] = useState("");
  const [revision, setRevision] = useState(0);
  useEffect(() => {
    const request = new AbortController();
    setProblem("");
    readSessions(request.signal).then(page => { if (!request.signal.aborted) setSessions(page.items); }).catch(error => {
      if (request.signal.aborted) return;
      if (accessLost(error)) close(t("Your session ended. Sign in again."));
      else setProblem(errorText(error));
    });
    return () => request.abort();
  }, [revision]);
  useEffect(() => { onBusy(ending); }, [ending, onBusy]);

  const endOthers = async () => {
    if (ending) return;
    setEnding(true);
    setBulkFailure("");
    setEndFailure("");
    try {
      const {ended} = await endOtherSessions();
      onNotice(deskPlural(locale, sessionsEnded, ended));
    } catch (error) {
      if (accessLost(error)) { close(t("Your session ended. Sign in again.")); return; }
      setBulkFailure(errorText(error));
    } finally {
      setRevision(previous => previous + 1);
      setEnding(false);
    }
  };
  // One other session ends on its own; one that already ended just leaves the list.
  const endOne = async (id: string) => {
    if (ending) return;
    setEnding(true);
    setBulkFailure("");
    setEndFailure("");
    try {
      await endSession(id);
      onNotice(t("Signed out of the session."));
    } catch (error) {
      if (accessLost(error)) { close(t("Your session ended. Sign in again.")); return; }
      if (!(error instanceof APIError && error.status === 404)) setEndFailure(errorText(error));
    } finally {
      setEnding(false);
      setRevision(previous => previous + 1);
    }
  };
  const time = new Intl.DateTimeFormat(locale, {dateStyle: "medium", timeStyle: "medium"});
  const others = sessions?.filter(session => !session.current).length ?? 0;
  return <section className="ps-users-section" aria-labelledby="ps-profile-sessions">
    <h2 id="ps-profile-sessions">{t("Sessions")}</h2>
    <p className="ps-users-lead">{t("Each sign-in lasts up to eight hours.")}</p>
    {problem && <Notice tone="error" inline><p>{t("Could not load your sessions.")} <span lang="en">{problem}</span></p>
      <button type="button" className="rc-button" onClick={() => setRevision(previous => previous + 1)}>{t("Retry")}</button></Notice>}
    {endFailure && <Notice tone="error" inline><p>{t("Could not sign out of the session.")} <span lang="en">{endFailure}</span></p></Notice>}
    {!sessions && !problem && <p role="status">{t("Loading your sessions…")}</p>}
    {sessions && <div className="ps-users-matrix-box"><table className="ps-users-sessions">
      <caption className="visually-hidden">{t("Your sessions")}</caption>
      <thead><tr><th scope="col">{t("Session")}</th><th scope="col">{t("Signed in")}</th><th scope="col">{t("Expires")}</th>
        <th scope="col"><span className="visually-hidden">{t("Actions")}</span></th></tr></thead>
      <tbody>{sessions.map((session, index) => <tr key={session.id}>
        <td>{session.current ? <strong>{t("This browser")}</strong> : t("Another session")}</td>
        <td><time dateTime={session.signed_in_at}>{time.format(new Date(session.signed_in_at))}</time></td>
        <td><time dateTime={session.expires_at}>{time.format(new Date(session.expires_at))}</time></td>
        <td>{!session.current && <button type="button" className="rc-button" disabled={ending} aria-label={[t("Sign out of this session"), index + 1, time.format(new Date(session.signed_in_at))].join(", ")}
          onClick={() => void endOne(session.id)}>{t("Sign out")}</button>}</td>
      </tr>)}</tbody>
    </table></div>}
    {bulkFailure && <Notice tone="error" inline><p>{t("Could not sign out everywhere else. Select “Sign out everywhere else” to try again.")} <span lang="en">{bulkFailure}</span></p></Notice>}
    <div className="ps-users-actions">
      <button type="button" className="rc-button" disabled={ending || !others} onClick={() => void endOthers()}>{t("Sign out everywhere else")}</button>
    </div>
  </section>;
}
