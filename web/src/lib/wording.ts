// SPDX-License-Identifier: MPL-2.0
import type { Ingredient, ShoppingItem } from '@/api/client'
import { fold } from '@/stores/catalog'

/** A word and its forms without a German or English plural ending. */
function forms(s: string): string[] {
  const f = fold(s)
  const out = [f]
  for (const suffix of ['en', 'er', 'n', 'e', 's']) {
    if (f.endsWith(suffix) && f.length - suffix.length >= 3) out.push(f.slice(0, -suffix.length))
  }
  return out
}

/**
 * How the recipes name an item when that differs from the catalog
 * ingredient, e.g. "Vollkornreis" for "Reis". Plurals ("Zwiebeln") and
 * synonyms of the ingredient do not count, so only real differences
 * show up before shopping.
 */
export function recipeWordings(it: ShoppingItem, ing: Ingredient | undefined): string[] {
  if (!ing) return []
  const known = new Set([ing.name.de ?? '', ing.name.en ?? '', ...ing.synonyms].filter(Boolean).flatMap(forms))
  const out: string[] = []
  for (const s of it.sources) {
    const name = s.name?.trim()
    if (!name || forms(name).some((f) => known.has(f))) continue
    if (!out.some((o) => fold(o) === fold(name))) out.push(name)
  }
  return out
}
