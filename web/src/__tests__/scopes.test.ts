// SPDX-License-Identifier: MPL-2.0
import { describe, expect, it } from 'vitest'
import de from '@/locales/de.json'
import en from '@/locales/en.json'
import { SCOPES } from '@/lib/scopes'

// lib/scopes.ts is checked against the API type; the labels must follow.
describe('scope labels', () => {
  for (const [name, messages] of Object.entries({ de, en })) {
    it(`${name} names every scope on the integrations and the consent page`, () => {
      for (const s of SCOPES) {
        expect((messages.scopes as Record<string, string>)[s], `scopes.${s}`).toBeTruthy()
        expect((messages.connect.scope as Record<string, string>)[s], `connect.scope.${s}`).toBeTruthy()
      }
    })
  }
})
