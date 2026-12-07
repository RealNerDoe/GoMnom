// SPDX-License-Identifier: MPL-2.0
import { describe, expect, it } from 'vitest'
import { baseCompile } from '@intlify/message-compiler'
import de from '../locales/de.json'
import en from '../locales/en.json'
import { detectLocale } from '../i18n'

function keys(obj: Record<string, unknown>, prefix = ''): string[] {
  return Object.entries(obj).flatMap(([k, v]) =>
    typeof v === 'object' && v !== null ? keys(v as Record<string, unknown>, `${prefix}${k}.`) : [`${prefix}${k}`],
  )
}

function entries(obj: Record<string, unknown>, prefix = ''): [string, string][] {
  return Object.entries(obj).flatMap(([k, v]) =>
    typeof v === 'object' && v !== null ? entries(v as Record<string, unknown>, `${prefix}${k}.`) : [[`${prefix}${k}`, String(v)] as [string, string]],
  )
}

describe('detectLocale', () => {
  it('picks the first supported base language', () => {
    expect(detectLocale(['fr-FR', 'de-AT', 'en'])).toBe('de')
    expect(detectLocale(['en-GB'])).toBe('en')
  })
  it('falls back to English', () => {
    expect(detectLocale(['fr', 'it'])).toBe('en')
    expect(detectLocale([])).toBe('en')
  })
})

describe('message catalogs', () => {
  it('German and English define the same keys', () => {
    expect(keys(de).sort()).toEqual(keys(en).sort())
  })
  it('every message compiles (e.g. a bare @ is linked-message syntax)', () => {
    const errors: string[] = []
    for (const [locale, catalog] of [['de', de], ['en', en]] as const) {
      for (const [key, message] of entries(catalog)) {
        baseCompile(message, { onError: (e) => errors.push(`${locale}.${key}: ${e.message}`) })
      }
    }
    expect(errors).toEqual([])
  })
})
