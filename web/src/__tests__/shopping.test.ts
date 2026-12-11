// SPDX-License-Identifier: MPL-2.0
import { createPinia, setActivePinia } from 'pinia'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import type { ShoppingItem, ShoppingList } from '../api/client'
import { claimShoppingStorage, useShoppingStore } from '../stores/shopping'

function item(id: string, extra: Partial<ShoppingItem> = {}): ShoppingItem {
  return {
    id, week: '2026-W51', key: id, name: id, category: 'other', manual: false, toTaste: false, review: false, optional: false,
    restock: false, packages: [], sources: [], checked: false, conflict: false, obsolete: false, version: 1, ...extra,
  }
}

function json(body: unknown, status = 200): Response {
  return new Response(JSON.stringify(body), { status, headers: { 'Content-Type': 'application/json' } })
}

describe('shopping store', () => {
  let server: ShoppingList
  let online: boolean
  let sentOps: unknown[]

  beforeEach(() => {
    setActivePinia(createPinia())
    localStorage.clear()
    online = true
    sentOps = []
    server = { week: '2026-W51', version: 3, planVersion: 1, currency: 'EUR', knownMinor: 0, unpriced: 0, items: [item('milk'), item('bread', { manual: true, amount: '1', version: 2 })] }
    vi.stubGlobal('fetch', vi.fn(async (r: Request) => {
      if (!online) throw new TypeError('offline')
      if (r.url.endsWith('/ops')) {
        const body = (await r.json()) as { ops: { id: string; kind: string; itemId?: string; version?: number }[] }
        sentOps.push(...body.ops)
        return json({
          results: body.ops.map((op) => {
            const it = server.items.find((i) => i.id === op.itemId)
            if (op.kind === 'check' && it) {
              it.checked = true
              return { id: op.id, status: 'applied', item: it }
            }
            if (op.kind === 'set_amount' && it && op.version !== it.version) return { id: op.id, status: 'conflict', item: it }
            return { id: op.id, status: 'applied' }
          }),
        })
      }
      return json(server)
    }))
  })
  afterEach(() => vi.unstubAllGlobals())

  it('queues changes offline, keeps them across reloads and merges on reconnect', async () => {
    const shop = useShoppingStore()
    await shop.open('hh', '2026-W51')
    expect(shop.list?.items).toHaveLength(2)

    online = false
    await shop.change({ kind: 'check', itemId: 'milk' })
    // Someone else changed the bread meanwhile (version 3 on the server).
    await shop.change({ kind: 'set_amount', itemId: 'bread', version: 2, amount: '2' })
    await shop.change({ kind: 'add', name: 'Kerzen' })
    expect(shop.offline).toBe(true)
    expect(shop.pending).toHaveLength(3)
    expect(shop.list?.items.find((i) => i.id === 'milk')?.checked).toBe(true)
    expect(shop.list?.items.some((i) => i.name === 'Kerzen')).toBe(true)

    // A reload while offline still shows the list and the queue.
    setActivePinia(createPinia())
    const again = useShoppingStore()
    await again.open('hh', '2026-W51')
    expect(again.pending).toHaveLength(3)
    expect(again.list?.items.find((i) => i.id === 'milk')?.checked).toBe(true)

    server.items[1]!.version = 3
    server.items[1]!.amount = '3'
    online = true
    await again.open('hh', '2026-W51')
    expect(sentOps).toHaveLength(3)
    expect(again.pending).toHaveLength(0)
    expect(again.offline).toBe(false)
    expect(again.conflicts).toHaveLength(1)
    expect(again.conflicts[0]?.item?.amount).toBe('3')
    expect(again.list?.items.find((i) => i.id === 'milk')?.checked).toBe(true)
  })

  it('removes an item added offline without sending it', async () => {
    const shop = useShoppingStore()
    await shop.open('hh', '2026-W51')
    online = false
    await shop.change({ kind: 'add', name: 'Kerzen' })
    const local = shop.list!.items.find((i) => i.name === 'Kerzen')!
    await shop.change({ kind: 'delete', itemId: local.id })
    expect(shop.pending).toHaveLength(0)
    expect(shop.list?.items.some((i) => i.name === 'Kerzen')).toBe(false)
  })

  it('forgets everything on reset', async () => {
    const shop = useShoppingStore()
    await shop.open('hh', '2026-W51')
    online = false
    await shop.change({ kind: 'check', itemId: 'milk' })
    expect(Object.keys(localStorage).some((k) => k.startsWith('gomnom.shopping.'))).toBe(true)
    shop.reset()
    expect(shop.list).toBeNull()
    expect(Object.keys(localStorage).some((k) => k.startsWith('gomnom.shopping.'))).toBe(false)
  })
})

describe('shopping storage owner', () => {
  beforeEach(() => localStorage.clear())

  it('keeps the data for the same account and drops it for another one', () => {
    claimShoppingStorage('anna')
    localStorage.setItem('gomnom.shopping.queue', '[1]')
    claimShoppingStorage('anna')
    expect(localStorage.getItem('gomnom.shopping.queue')).toBe('[1]')
    claimShoppingStorage('ben')
    expect(localStorage.getItem('gomnom.shopping.queue')).toBeNull()
    expect(localStorage.getItem('gomnom.shopping-owner')).toBe('ben')
  })
})
