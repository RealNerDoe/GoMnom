<!-- SPDX-License-Identifier: MPL-2.0 -->
<script setup lang="ts">
/**
 * Free-text ingredient input with catalog suggestions (combobox). Typing
 * keeps the text and clears the mapping; choosing a suggestion maps the
 * line to a catalog ingredient. Unmapped lines are allowed.
 */
import { computed, ref, useId } from 'vue'
import { useI18n } from 'vue-i18n'
import { useCatalogStore } from '@/stores/catalog'

const props = defineProps<{ name: string; ingredientId?: string; label: string }>()
const emit = defineEmits<{ update: [value: { name: string; ingredientId?: string }] }>()

const { locale } = useI18n()
const catalog = useCatalogStore()
const listId = useId()
const open = ref(false)
const active = ref(0)

const suggestions = computed(() => (open.value ? catalog.search(props.name, locale.value) : []))

function onInput(ev: Event): void {
  emit('update', { name: (ev.target as HTMLInputElement).value, ingredientId: undefined })
  open.value = true
  active.value = 0
}

function choose(i: number): void {
  const ing = suggestions.value[i]
  if (!ing) return
  emit('update', { name: catalog.name(ing, locale.value), ingredientId: ing.id })
  open.value = false
}

function onKey(ev: KeyboardEvent): void {
  if (!suggestions.value.length) return
  if (ev.key === 'ArrowDown') {
    active.value = (active.value + 1) % suggestions.value.length
    ev.preventDefault()
  } else if (ev.key === 'ArrowUp') {
    active.value = (active.value + suggestions.value.length - 1) % suggestions.value.length
    ev.preventDefault()
  } else if (ev.key === 'Enter' && open.value) {
    choose(active.value)
    ev.preventDefault()
  } else if (ev.key === 'Escape') {
    open.value = false
  }
}
</script>

<template>
  <div class="combobox">
    <input
      :value="name"
      role="combobox"
      :aria-label="label"
      :placeholder="label"
      :aria-expanded="suggestions.length > 0"
      :aria-controls="listId"
      :aria-activedescendant="suggestions.length ? `${listId}-${active}` : undefined"
      aria-autocomplete="list"
      autocomplete="off"
      maxlength="120"
      :class="{ mapped: !!ingredientId }"
      @input="onInput"
      @keydown="onKey"
      @focus="open = true"
      @blur="open = false"
    >
    <ul
      v-if="suggestions.length"
      :id="listId"
      role="listbox"
      class="combobox-list"
    >
      <li
        v-for="(s, i) in suggestions"
        :id="`${listId}-${i}`"
        :key="s.id"
        role="option"
        :aria-selected="i === active"
        @mousedown.prevent="choose(i)"
      >
        {{ catalog.name(s, locale) }}
        <small v-if="!s.builtin">★</small>
      </li>
    </ul>
  </div>
</template>
