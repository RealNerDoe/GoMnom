// SPDX-License-Identifier: MPL-2.0
import { describe, expect, it } from 'vitest'
import type { Ingredient, ShoppingItem } from '@/api/client'
import { recipeWordings } from '@/lib/wording'

const rice = { name: { de: 'Reis', en: 'Rice' }, synonyms: ['basmatireis', 'jasminreis'] } as unknown as Ingredient
const onion = { name: { de: 'Zwiebel', en: 'Onion' }, synonyms: [] } as unknown as Ingredient
const item = (...names: string[]) => ({ sources: names.map((name) => ({ dishId: 'd', title: 'T', name })) }) as unknown as ShoppingItem

describe('recipeWordings', () => {
  it('names what the catalog ingredient does not cover', () => {
    expect(recipeWordings(item('Vollkornreis', 'Reis', 'Basmatireis', 'vollkornreis'), rice)).toEqual(['Vollkornreis'])
  })
  it('ignores plurals and missing names', () => {
    expect(recipeWordings(item('Zwiebeln', 'zwiebel', ''), onion)).toEqual([])
  })
  it('needs the ingredient', () => {
    expect(recipeWordings(item('Vollkornreis'), undefined)).toEqual([])
  })
})
