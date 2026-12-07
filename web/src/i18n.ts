// SPDX-License-Identifier: MPL-2.0
import { createI18n } from 'vue-i18n'
import de from './locales/de.json'
import en from './locales/en.json'

export const SUPPORTED_LOCALES = ['de', 'en'] as const
export type Locale = (typeof SUPPORTED_LOCALES)[number]
export const FALLBACK_LOCALE: Locale = 'en'

const STORAGE_KEY = 'gomnom.locale'

/** Picks the first supported language from the browser preferences. */
export function detectLocale(preferred: readonly string[]): Locale {
  for (const tag of preferred) {
    const base = tag.toLowerCase().split('-')[0]
    const match = SUPPORTED_LOCALES.find((l) => l === base)
    if (match) return match
  }
  return FALLBACK_LOCALE
}

/** Stored choice of this device; storage may be unavailable (private mode). */
export function storedLocale(): Locale | null {
  try {
    const v = localStorage.getItem(STORAGE_KEY)
    return SUPPORTED_LOCALES.find((l) => l === v) ?? null
  } catch {
    return null
  }
}

export function rememberLocale(locale: Locale): void {
  try {
    localStorage.setItem(STORAGE_KEY, locale)
  } catch {
    // Not persisted; the choice still applies to this session.
  }
}

export function initialLocale(): Locale {
  return storedLocale() ?? detectLocale(typeof navigator === 'undefined' ? [] : navigator.languages)
}

const datetimeFormats = {
  de: { short: { dateStyle: 'medium', timeStyle: 'short' } },
  en: { short: { dateStyle: 'medium', timeStyle: 'short' } },
} as const

export const i18n = createI18n({
  legacy: false,
  locale: initialLocale(),
  fallbackLocale: FALLBACK_LOCALE,
  messages: { de, en },
  datetimeFormats,
})

export function setLocale(locale: Locale): void {
  i18n.global.locale.value = locale
  document.documentElement.lang = locale
  rememberLocale(locale)
}
