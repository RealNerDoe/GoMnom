// SPDX-License-Identifier: MPL-2.0
import { defineStore } from 'pinia'
import { computed, ref } from 'vue'
import { api, call, type Ingredient } from '@/api/client'

/** Normalizes names for searching: lower case, no accents. */
export function fold(s: string): string {
  return s
    .toLowerCase()
    .normalize('NFD')
    .replace(/\p{M}/gu, '')
    .replace(/ß/g, 'ss')
    .trim()
}

/** The ingredients visible to the current household, loaded once per household. */
export const useCatalogStore = defineStore('catalog', () => {
  const householdId = ref('')
  const items = ref<Ingredient[]>([])
  const byId = computed(() => new Map(items.value.map((i) => [i.id, i])))

  async function load(id: string, force = false): Promise<void> {
    if (!force && householdId.value === id && items.value.length) return
    items.value = (await call(api.GET('/households/{householdId}/ingredients', { params: { path: { householdId: id } } }))).items
    householdId.value = id
  }

  function name(i: Ingredient, locale: string): string {
    return (locale === 'en' ? (i.name.en ?? i.name.de) : (i.name.de ?? i.name.en)) ?? i.id
  }

  /** Ingredients whose name or synonym contains all words of query. */
  function search(query: string, locale: string, limit = 8): Ingredient[] {
    const words = fold(query).split(/\s+/).filter(Boolean)
    if (!words.length) return []
    const scored: { i: Ingredient; score: number }[] = []
    for (const i of items.value) {
      const names = [i.name.de ?? '', i.name.en ?? '', ...i.synonyms].map(fold)
      if (!words.every((w) => names.some((n) => n.includes(w)))) continue
      const primary = fold(name(i, locale))
      const score = (primary.startsWith(words[0]!) ? 0 : 2) + (i.builtin ? 1 : 0) + primary.length / 100
      scored.push({ i, score })
    }
    return scored.sort((a, b) => a.score - b.score).slice(0, limit).map((s) => s.i)
  }

  return { householdId, items, byId, load, name, search }
})
