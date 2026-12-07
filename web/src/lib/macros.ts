// SPDX-License-Identifier: MPL-2.0
import type { MacroCheck } from '@/api/client'

export const MACROS = ['protein', 'fat', 'carbs'] as const
export type Macro = (typeof MACROS)[number]

export const GROUPS = ['vegetables', 'legumes', 'fish', 'meat'] as const
export type Group = (typeof GROUPS)[number]

export type Preset = 'balanced' | 'protein' | 'lowcarb' | 'custom'

/** Energy split of the presets (protein, fat, carbs in %); mirrors internal/macros. */
export const PRESETS: Record<Exclude<Preset, 'custom'>, [number, number, number]> = {
  balanced: [20, 30, 50],
  protein: [30, 30, 40],
  lowcarb: [25, 45, 30],
}

/** The preset a split matches, else "custom". */
export function presetOf(protein: number, fat: number, carbs: number): Preset {
  for (const [name, [p, f, c]] of Object.entries(PRESETS)) {
    if (p === protein && f === fat && c === carbs) return name as Preset
  }
  return 'custom'
}

type T = (key: string, values?: Record<string, unknown>) => string

/** "Protein 24 % · Fett 31 % · KH 45 %" with whole percents. */
export function splitText(c: MacroCheck, t: T): string {
  return MACROS.map((m) => t(`nutritionTarget.short.${m}`, { n: Math.round(c[m]) })).join(' · ')
}

/** The issues of a check as one sentence part each. */
export function issuesText(c: MacroCheck, t: T): string {
  return c.issues.map((i) => t(`nutritionTarget.issues.${i}`)).join(', ')
}
