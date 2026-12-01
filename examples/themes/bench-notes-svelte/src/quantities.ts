const SCALE = 1_000_000n;
const decimalPattern = /^(?:0|[1-9][0-9]{0,5})(?:\.[0-9]{1,6})?$/;
const countPattern = /^(?:[1-9][0-9]{0,2}|1000)$/;

// Check length and grammar before BigInt: no exponents, whitespace or coercion.
export function parseAmount(text: string): bigint | null {
  if (text.length > 13 || !decimalPattern.test(text)) {
    return null;
  }
  const [whole, fraction = ""] = text.split(".");
  const amount = BigInt(whole!) * SCALE + BigInt(fraction.padEnd(6, "0"));
  return amount > 0n ? amount : null;
}

export function parseCount(text: string): number | null {
  return text.length <= 4 && countPattern.test(text) ? Number(text) : null;
}

export interface ScaledAmount {
  millionths: bigint;
  belowResolution: boolean;
}

export function scaleAmount(amount: bigint, target: number, base: number): ScaledAmount {
  const numerator = amount * BigInt(target);
  const denominator = BigInt(base);
  const millionths = (numerator + denominator / 2n) / denominator;
  return {millionths, belowResolution: millionths === 0n && numerator > 0n};
}

// Reuse locale formatters across all rows and updates. Exact quantities never
// pass through Number; only constant digits and a decimal separator do.
export function createAmountFormatter(locale: string): (amount: ScaledAmount) => string {
  const integer = new Intl.NumberFormat(locale, {maximumFractionDigits: 0});
  const digitFormatter = new Intl.NumberFormat(locale, {useGrouping: false});
  const decimal = new Intl.NumberFormat(locale).formatToParts(1.1)
    .find(part => part.type === "decimal")?.value ?? ".";
  const digits = Array.from({length: 10}, (_, digit) => digitFormatter.format(digit));

  return amount => {
    const value = amount.belowResolution ? 1n : amount.millionths;
    const whole = integer.format(value / SCALE);
    const fraction = (value % SCALE).toString().padStart(6, "0").replace(/0+$/, "");
    const localized = fraction.replace(/[0-9]/g, digit => digits[Number(digit)]!);
    return `${amount.belowResolution ? "< " : ""}${whole}${fraction ? decimal + localized : ""}`;
  };
}
