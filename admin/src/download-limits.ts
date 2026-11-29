import {parseJSON} from "./api";
import type {JSONInteger} from "./api";
import {defineMessages} from "./desk-language-packs";

export const packageLimits = {
  quota:"Grant quota",
  download_limit:"Download limit per grant",
  account_download_limit:"Download limit per account",
} as const;

export const packageLimitMessages = defineMessages("download-limits", [
  "Grant quota",
  "Download limit per grant",
  "Download limit per account",
  "Each limit is optional. Leave blank or enter 0 for unlimited. The account limit is shared across grants for the same account.",
  "Enter a whole number from 0 to 9223372036854775807.",
  "Unlimited",
]);

export type PackageLimit = keyof typeof packageLimits;
export const packageLimitKeys = Object.keys(packageLimits) as PackageLimit[];

export function parsePackageLimit(input: string): JSONInteger | undefined {
  if (input === "") return 0;
  if (!/^\d{1,19}$/.test(input)) return undefined;
  const exact = BigInt(input);
  return exact <= 9223372036854775807n ? parseJSON(String(exact)) as JSONInteger : undefined;
}
