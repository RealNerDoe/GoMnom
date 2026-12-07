// SPDX-License-Identifier: MPL-2.0
import { describe, expect, it } from 'vitest'
import { mount } from '@vue/test-utils'
import { h } from 'vue'
import AppMenu from '../components/AppMenu.vue'

function mountMenu() {
  return mount(AppMenu, {
    attachTo: document.body,
    props: { label: 'Menu' },
    slots: {
      trigger: () => 'Open',
      default: () => [
        h('button', { role: 'menuitem', class: 'a' }, 'A'),
        h('button', { role: 'menuitemradio', 'aria-checked': 'true', class: 'b' }, 'B'),
        h('button', { role: 'menuitem', class: 'c' }, 'C'),
      ],
    },
  })
}

describe('AppMenu', () => {
  it('opens on click, focuses the checked item and cycles with arrows', async () => {
    const w = mountMenu()
    const trigger = w.get('.menu-trigger')
    expect(trigger.attributes('aria-expanded')).toBe('false')
    await trigger.trigger('click')
    expect(trigger.attributes('aria-expanded')).toBe('true')
    expect(document.activeElement?.className).toBe('b')
    await w.get('.menu-panel').trigger('keydown', { key: 'ArrowDown' })
    expect(document.activeElement?.className).toBe('c')
    await w.get('.menu-panel').trigger('keydown', { key: 'ArrowDown' })
    expect(document.activeElement?.className).toBe('a')
    await w.get('.menu-panel').trigger('keydown', { key: 'Escape' })
    expect(trigger.attributes('aria-expanded')).toBe('false')
    expect(document.activeElement).toBe(trigger.element)
    w.unmount()
  })

  it('closes on a click outside', async () => {
    const w = mountMenu()
    await w.get('.menu-trigger').trigger('click')
    document.body.dispatchEvent(new Event('pointerdown', { bubbles: true }))
    await w.vm.$nextTick()
    expect(w.get('.menu-trigger').attributes('aria-expanded')).toBe('false')
    w.unmount()
  })
})
