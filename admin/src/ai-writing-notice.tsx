import {APIError, errorText} from "./api";
import {useMessages} from "./desk-language";
import {aiWritingMessages} from "./ai-writing-messages";
import type {AIWritingMessage} from "./ai-writing-messages";

export interface WritingError {detail: string; backend: boolean;}

export function writingError(error: unknown): WritingError {
  return {detail:errorText(error), backend:error instanceof APIError};
}

export function WritingProblem({problem}: {problem: WritingError | string}) {
  const t = useMessages(aiWritingMessages);
  const detail = typeof problem === "string" ? problem : problem.detail;
  const backend = typeof problem !== "string" && problem.backend;
  return !backend && Object.hasOwn(aiWritingMessages, detail)
    ? t(detail as AIWritingMessage) : <span lang="en">{detail}</span>;
}
