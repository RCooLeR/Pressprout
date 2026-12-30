import {api} from "../../api";
import type {GardenSummary} from "../../api";
import type {SectionNavigation, SectionTheme} from "../pages/pages-api";

export interface GardenFormerAddress {
  full_address: string;
  segments_before_language: number;
  created_at: string;
}

export interface GardenActiveTheme {
  id?: string;
  version?: string;
  digest?: string;
  inherited: boolean;
}

export interface GardenDetail extends GardenSummary {
  site_id: string;
  segments?: string[];
  former_addresses?: GardenFormerAddress[];
  active_theme?: GardenActiveTheme;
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
  layout?: string;
  token_set?: string;
  navigation?: SectionNavigation;
  menu_key?: string;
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
  layout?: string;
  token_set?: string;
  navigation?: SectionNavigation;
  menu_key?: string;
}

export interface GardensCatalog {
  items: GardenDetail[];
  theme?: SectionTheme;
}

export const listGardensWithTheme = (signal?: AbortSignal) =>
  api<GardensCatalog>("/gardens", "GET", undefined, undefined, signal).then(res => ({items: res.items ?? [], theme: res.theme}));

export const listGardens = (signal?: AbortSignal) =>
  listGardensWithTheme(signal).then(res => res.items);

export const createGarden = (input: CreateGardenInput) =>
  api<GardenDetail>("/gardens", "POST", input);

export const updateGarden = (id: string, input: UpdateGardenInput) =>
  api<GardenDetail>(`/gardens/${encodeURIComponent(id)}`, "PUT", input);

export const deleteGarden = (id: string, expectedVersion: number) =>
  api<null>(`/gardens/${encodeURIComponent(id)}?expected_version=${encodeURIComponent(String(expectedVersion))}`, "DELETE");

export const deleteGardenFormerAddress = (id: string, fullAddress: string) =>
  api<null>(`/gardens/${encodeURIComponent(id)}/former-addresses?address=${encodeURIComponent(fullAddress)}`, "DELETE");

export interface GardenMoveBlocker {
  code: string;
  message: string;
  translation_group_id?: string;
  content_id?: string;
  locale?: string;
  proposed_path?: string;
}

export interface GardenMoveItemPreview {
  translation_group_id: string;
  content_id: string;
  type_id: string;
  source_garden_id: string;
  locale: string;
  title: string;
  version: number;
  trashed?: boolean;
  published: boolean;
  current_path?: string;
  current_public_url?: string;
  target_path?: string;
  target_public_url?: string;
  has_schedule?: boolean;
  has_password?: boolean;
  path_conflict?: boolean;
}

export interface GardenMovePreview {
  target_garden_id: string;
  can_move: boolean;
  tree_version: number;
  moved_groups: number;
  published_count: number;
  detached_from_tree: number;
  attached_to_tree: number;
  blockers: GardenMoveBlocker[];
  items: GardenMoveItemPreview[];
}

export interface GardenMoveRequest {
  translation_group_ids?: string[];
  branch_root_group_id?: string;
  attach_to_tree?: boolean;
  target_parent_group_id?: string;
  path_overrides?: Record<string, string>;
  /** The start of an address that the pages lose in the garden. */
  remove_path_prefix?: string;
  expected_tree_version?: number;
  expected_versions?: Record<string, number>;
}

export interface GardenMoveResult {
  target_garden_id: string;
  moved_groups: number;
  moved_items: number;
  republished_items: number;
  updated_schedules: number;
  updated_passwords: number;
  tree_version: number;
}

export const GARDEN_MOVE_BATCH_SIZE = 50;

export function chunkGroupIDs(ids: readonly string[], batchSize = GARDEN_MOVE_BATCH_SIZE): string[][] {
  const unique = [...new Set(ids.filter(Boolean))];
  if (unique.length === 0) return [];
  const size = Math.max(1, Math.min(200, batchSize));
  const out: string[][] = [];
  for (let i = 0; i < unique.length; i += size) {
    out.push(unique.slice(i, i + size));
  }
  return out;
}

export const previewGardenMove = (targetGardenID: string, input: GardenMoveRequest, signal?: AbortSignal) =>
  api<GardenMovePreview>(`/gardens/${encodeURIComponent(targetGardenID)}/move/preview`, "POST", input, undefined, signal);

export const moveContentToGarden = (targetGardenID: string, input: GardenMoveRequest) =>
  api<GardenMoveResult>(`/gardens/${encodeURIComponent(targetGardenID)}/move`, "POST", input);

export interface CopyGardenInput {
  parent_garden_id?: string;
  key: string;
  name: string;
  address: string;
  segments_before_language: number;
  publish_copies?: boolean;
}

export interface CopyGardenResult {
  garden: GardenDetail;
  articles_copied: number;
  articles_published: number;
  terms_copied: number;
  media_files_copied: number;
  menus_copied: number;
  page_tree_nodes_copied: number;
  options_copied: number;
  archives_copied: number;
}

export const copyGarden = (sourceGardenID: string, input: CopyGardenInput) =>
  api<CopyGardenResult>(`/gardens/${encodeURIComponent(sourceGardenID)}/copy`, "POST", input);
