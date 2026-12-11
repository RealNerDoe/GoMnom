// SPDX-License-Identifier: MPL-2.0
/**
 * Exact amounts as the API sends them ("3/2", "250", "1/3") and their
 * display: kitchen fractions where they read naturally ("1 ½ EL"),
 * decimals otherwise ("0,15 l").
 */

export interface Fraction {
  num: bigint
  den: bigint
}

function gcd(a: bigint, b: bigint): bigint {
  a = a < 0n ? -a : a
  while (b) [a, b] = [b, a % b]
  return a
}

/** Parses "3/2" or "250" (the API's RatString form). */
export function parseRat(s: string): Fraction | null {
  const m = /^(\d+)(?:\/(\d+))?$/.exec(s.trim())
  if (!m) return null
  const num = BigInt(m[1]!)
  const den = BigInt(m[2] ?? '1')
  if (den === 0n) return null
  const g = gcd(num, den) || 1n
  return { num: num / g, den: den / g }
}

const VULGAR: Record<string, string> = {
  '1/2': '½', '1/3': '⅓', '2/3': '⅔', '1/4': '¼', '3/4': '¾', '1/8': '⅛', '3/8': '⅜', '5/8': '⅝', '7/8': '⅞',
}

/** Metric units read better as decimals ("312,5 g") than as fractions. */
const METRIC = new Set(['g', 'kg', 'ml', 'l'])

/**
 * Formats an exact amount for people: "1 ½", "⅓", "250", "0,15". Spoons,
 * pieces and packages use kitchen fractions, metric units decimals; decimals
 * follow the locale.
 */
export function formatAmount(s: string | undefined, locale = 'de', unit = ''): string {
  if (!s) return ''
  const f = parseRat(s)
  if (!f) return s
  const whole = f.num / f.den
  const rest = f.num % f.den
  if (rest === 0n) return whole.toString()
  const frac = METRIC.has(unit) ? undefined : VULGAR[`${rest}/${f.den}`]
  if (frac) return whole === 0n ? frac : `${whole} ${frac}`
  const value = Number(f.num) / Number(f.den)
  return new Intl.NumberFormat(locale, { maximumFractionDigits: value < 10 ? 2 : 1 }).format(value)
}

/** Formats euro cents as a currency amount (the AI budget is always in euros). */
export function formatCents(cents: number, locale = 'de'): string {
  return formatMinor(cents, 'EUR', locale)
}

/** Decimal places of a currency's smallest unit (EUR 2, JPY 0, KWD 3). */
export function currencyDecimals(currency: string): number {
  try {
    return new Intl.NumberFormat('en', { style: 'currency', currency }).resolvedOptions().maximumFractionDigits ?? 2
  } catch {
    return 2
  }
}

/**
 * Formats an amount in the smallest unit of a currency ("299" EUR →
 * "2,99 €", "299" JPY → "¥299").
 */
export function formatMinor(minor: number, currency = 'EUR', locale = 'de'): string {
  const digits = currencyDecimals(currency)
  try {
    return new Intl.NumberFormat(locale, { style: 'currency', currency }).format(minor / 10 ** digits)
  } catch {
    return `${(minor / 10 ** digits).toFixed(digits)} ${currency}`
  }
}

/** Parses "2,99" or "2.99" into the smallest unit; NaN when not a number. */
export function parseMinor(input: string, currency = 'EUR'): number {
  const s = input.trim().replace(',', '.')
  if (!/^\d+(\.\d+)?$/.test(s)) return Number.NaN
  return Math.round(Number(s) * 10 ** currencyDecimals(currency))
}

/** The other way round, for editing: 299 EUR → "2.99". */
export function editableMinor(minor: number, currency = 'EUR'): string {
  const digits = currencyDecimals(currency)
  return (minor / 10 ** digits).toFixed(digits)
}

/**
 * Formats an amount for editing without losing exactness: "1 ½", "0.15"
 * or "41 2/3". The server parses all of these back to the same value.
 */
export function editableAmount(s: string | undefined): string {
  if (!s) return ''
  const f = parseRat(s)
  if (!f) return s
  const whole = f.num / f.den
  const rest = f.num % f.den
  if (rest === 0n) return whole.toString()
  const frac = VULGAR[`${rest}/${f.den}`]
  if (frac) return whole === 0n ? frac : `${whole} ${frac}`
  // Exact as a decimal when the denominator has only factors 2 and 5.
  let d = f.den
  let digits = 0
  while (d % 10n === 0n || d % 2n === 0n || d % 5n === 0n) {
    if (d % 10n === 0n) d /= 10n
    else if (d % 2n === 0n) d /= 2n
    else d /= 5n
    digits++
  }
  if (d === 1n && digits <= 6) {
    const scale = 10n ** BigInt(digits)
    const scaled = (f.num * scale) / f.den
    const str = scaled.toString().padStart(digits + 1, '0')
    return `${str.slice(0, -digits)}.${str.slice(-digits)}`.replace(/\.?0+$/, '')
  }
  return whole === 0n ? `${rest}/${f.den}` : `${whole} ${rest}/${f.den}`
}

/**
 * A shopping quantity for people: grams and millilitres rounded up to
 * whole units and shown as kg or l from 1000 on, other units as kitchen
 * fractions. Returns the amount and the unit key to translate.
 */
export function shoppingQuantity(s: string | undefined, unit: string, locale = 'de'): { amount: string; unit: string } {
  const f = s ? parseRat(s) : null
  if (!f) return { amount: s ?? '', unit }
  if (unit === 'g' || unit === 'ml') {
    const n = (f.num + f.den - 1n) / f.den
    if (n >= 1000n) {
      const value = Number(n) / 1000
      return { amount: new Intl.NumberFormat(locale, { maximumFractionDigits: 2 }).format(value), unit: unit === 'g' ? 'kg' : 'l' }
    }
    return { amount: n.toString(), unit }
  }
  return { amount: formatAmount(s, locale, unit), unit }
}
