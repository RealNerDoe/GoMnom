<!-- SPDX-License-Identifier: MPL-2.0 -->
<!--
  Dropdown menu rendered inside the page (no native popup), with keyboard
  support: Enter/Space/ArrowDown open it, arrows move between items,
  Escape and Tab close it and return focus to the trigger.
-->
<script setup lang="ts">
import { nextTick, onBeforeUnmount, ref } from 'vue'

const props = withDefaults(defineProps<{ label: string; align?: 'start' | 'end' }>(), { align: 'start' })
defineSlots<{
  trigger(): unknown
  default(props: { close: () => void }): unknown
}>()

const open = ref(false)
const root = ref<HTMLElement | null>(null)
const button = ref<HTMLButtonElement | null>(null)
const panel = ref<HTMLElement | null>(null)
const id = `menu-${Math.random().toString(36).slice(2, 9)}`

function items(): HTMLElement[] {
  return Array.from(panel.value?.querySelectorAll<HTMLElement>('[role^="menuitem"]:not([disabled])') ?? [])
}

async function show(focusFirst = true): Promise<void> {
  open.value = true
  document.addEventListener('pointerdown', onOutside, true)
  await nextTick()
  if (focusFirst) {
    const list = items()
    ;(list.find((el) => el.getAttribute('aria-checked') === 'true') ?? list[0])?.focus()
  }
}

function close(returnFocus = true): void {
  if (!open.value) return
  open.value = false
  document.removeEventListener('pointerdown', onOutside, true)
  if (returnFocus) button.value?.focus()
}

function toggle(): void {
  if (open.value) close()
  else void show()
}

function onOutside(e: Event): void {
  if (root.value && !root.value.contains(e.target as Node)) close(false)
}

function onKey(e: KeyboardEvent): void {
  const list = items()
  const i = list.indexOf(document.activeElement as HTMLElement)
  switch (e.key) {
    case 'Escape':
      e.preventDefault()
      close()
      break
    case 'Tab':
      close(false)
      break
    case 'ArrowDown':
      e.preventDefault()
      list[(i + 1) % list.length]?.focus()
      break
    case 'ArrowUp':
      e.preventDefault()
      list[(i - 1 + list.length) % list.length]?.focus()
      break
    case 'Home':
      e.preventDefault()
      list[0]?.focus()
      break
    case 'End':
      e.preventDefault()
      list[list.length - 1]?.focus()
      break
  }
}

function onTriggerKey(e: KeyboardEvent): void {
  if (e.key === 'ArrowDown') {
    e.preventDefault()
    void show()
  }
}

onBeforeUnmount(() => document.removeEventListener('pointerdown', onOutside, true))
</script>

<template>
  <div
    ref="root"
    class="menu"
  >
    <button
      ref="button"
      type="button"
      class="menu-trigger"
      :aria-label="props.label"
      aria-haspopup="menu"
      :aria-expanded="open"
      :aria-controls="id"
      @click="toggle"
      @keydown="onTriggerKey"
    >
      <slot name="trigger" />
    </button>
    <div
      v-show="open"
      :id="id"
      ref="panel"
      class="menu-panel"
      :class="`align-${props.align}`"
      role="menu"
      :aria-label="props.label"
      @keydown="onKey"
    >
      <slot :close="close" />
    </div>
  </div>
</template>
