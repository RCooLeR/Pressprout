import {api} from "./api";

export type ScheduleAction = "publish" | "replace" | "withdraw";

export interface Schedule {
  generation: number; state: string; revision: number; path: string;
  visibility: string; due_at: string; timezone: string; failure_reason?: string; publication_event_id?: string;
  action: ScheduleAction; end_at?: string; window_started_at?: string; window_publication_event_id?: string;
  expected_public_revision?: number; expected_publication_generation?: number;
  warnings?: string[];
}

// A 204 means the article exists but has no schedule. A 404 is still an error.
export function readSchedule(id: string) {
  return api<Schedule | null>(`/content/${id}/schedule?optional=true`);
}
