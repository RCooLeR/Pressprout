import {parseJSON} from "./api";
import type {JSONInteger} from "./api";

export const packageLimits = {
  quota:"Grant quota",
  download_limit:"Download limit per grant",
  account_download_limit:"Download limit per account",
} as const;

export const packageLimitMessages = {
  "Grant quota":"Максимальна кількість дозволів",
  "Download limit per grant":"Ліміт завантажень на один дозвіл",
  "Download limit per account":"Ліміт завантажень на один обліковий запис",
  "Each limit is optional. Leave blank or enter 0 for unlimited. The account limit is shared across grants for the same account.":"Усі ліміти необов’язкові. Залиште поле порожнім або введіть 0, щоб зняти обмеження. Ліміт облікового запису спільний для всіх його дозволів.",
  "Enter a whole number from 0 to 9223372036854775807.":"Введіть ціле число від 0 до 9223372036854775807.",
  "Unlimited":"Без обмежень",
} as const;

export type PackageLimit = keyof typeof packageLimits;
export const packageLimitKeys = Object.keys(packageLimits) as PackageLimit[];

export function parsePackageLimit(input: string): JSONInteger | undefined {
  if (input === "") return 0;
  if (!/^\d{1,19}$/.test(input)) return undefined;
  const exact = BigInt(input);
  return exact <= 9223372036854775807n ? parseJSON(String(exact)) as JSONInteger : undefined;
}
