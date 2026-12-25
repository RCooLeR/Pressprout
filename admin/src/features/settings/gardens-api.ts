import {api} from "../../api";
import type {GardenSummary} from "../../api";

export interface GardenFormerAddress {
  full_address: string;
  segments_before_language: number;
  created_at: string;
}

export interface GardenDetail extends GardenSummary {
  site_id: string;
  segments?: string[];
  former_addresses?: GardenFormerAddress[];
  article_count: number;
  version: number;
  updated_at: string;
}

export interface CreateGardenInput {
  parent_garden_id?: string;
  key: string;
  name: string;
  address: string;
  segments_before_language: number;
  all_types: boolean;
  type_ids?: string[];
  default_locale?: string;
  locales?: string[];
}

export interface UpdateGardenInput {
  expected_version: number;
  name?: string;
  address?: string;
  segments_before_language?: number;
  state?: "open" | "closed";
  all_types?: boolean;
  type_ids?: string[];
}

export const listGardens = (signal?: AbortSignal) =>
  api<{items: GardenDetail[]}>("/gardens", "GET", undefined, undefined, signal).then(res => res.items ?? []);

export const createGarden = (input: CreateGardenInput) =>
  api<GardenDetail>("/gardens", "POST", input);

export const updateGarden = (id: string, input: UpdateGardenInput) =>
  api<GardenDetail>(`/gardens/${encodeURIComponent(id)}`, "PUT", input);

export const deleteGarden = (id: string, expectedVersion: number) =>
  api<null>(`/gardens/${encodeURIComponent(id)}?expected_version=${encodeURIComponent(String(expectedVersion))}`, "DELETE");

export const deleteGardenFormerAddress = (id: string, fullAddress: string) =>
  api<null>(`/gardens/${encodeURIComponent(id)}/former-addresses?address=${encodeURIComponent(fullAddress)}`, "DELETE");
