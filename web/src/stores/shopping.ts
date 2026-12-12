// SPDX-License-Identifier: MPL-2.0
/**
 * The shopping list of one week, usable offline: the last list is kept in
 * localStorage, changes made offline are queued and sent in order once the
 * server is reachable. The server decides conflicts (5.6): checking is
 * last-writer-wins, amount changes on stale versions come back as
 * conflicts and are shown, never overwritten silently. Other devices'
 * changes arrive via server-sent events, with polling as the fallback.
 * Everything stored here is removed on logout.
 */
import { defineStore } from 'pinia'
import { computed, ref } from 'vue'
import { api, ApiError, call, type PriceInput, type ShoppingItem, type ShoppingList, type ShoppingOp } from '@/api/client'

const PREFIX = 'gomnom.shopping.'
const POLL_MS = 30_000

/** A change the user made, as sent to POST /shopping/{week}/ops. */
export type PendingOp = ShoppingOp & { name?: string }

/** A price noted while shopping, sent once the server is reachable. */
export interface PendingPrice {
  id: string
  ingredientId: string
  name: string
  body: PriceInput
}

/** An offline change the server did not apply. */
export interface OpConflict {
  op: PendingOp
  status: 'conflict' | 'gone' | 'invalid'
  item?: ShoppingItem
  error?: string
}

function read<T>(key: string): T | null {
  try {
    const raw = localStorage.getItem(PREFIX + key)
    return raw ? (JSON.parse(raw) as T) : null
  } catch {
    return null
  }
}

function write(key: string, value: unknown): void {
  try {
    if (value === null) localStorage.removeItem(PREFIX + key)
    else localStorage.setItem(PREFIX + key, JSON.stringify(value))
  } catch {
    // storage full or blocked: the list still works while the page is open
  }
}

/** Removes every cached list and queued change (logout). */
export function clearShoppingStorage(): void {
  try {
    for (let i = localStorage.length - 1; i >= 0; i--) {
      const key = localStorage.key(i)
      if (key?.startsWith(PREFIX)) localStorage.removeItem(key)
    }
  } catch {
    // nothing stored
  }
}

const OWNER_KEY = 'gomnom.shopping-owner'

/**
 * Binds the offline copies and the queue to the signed-in account. When a
 * different account signs in on this browser (e.g. after the previous
 * session expired without a logout), the other account's data is dropped
 * instead of being shown or replayed.
 */
export function claimShoppingStorage(userId: string): void {
  try {
    if (localStorage.getItem(OWNER_KEY) !== userId) {
      clearShoppingStorage()
      localStorage.setItem(OWNER_KEY, userId)
    }
  } catch {
    // storage blocked: nothing was kept either
  }
}

let seq = 0
function opId(): string {
  seq++
  return `${Date.now().toString(36)}-${seq}-${Math.random().toString(36).slice(2, 7)}`
}

export const useShoppingStore = defineStore('shopping', () => {
  const householdId = ref('')
  const week = ref('')
  const list = ref<ShoppingList | null>(null)
  const pending = ref<PendingOp[]>([])
  // Prices belong to the household, not to a week's list.
  const prices = ref<PendingPrice[]>([])
  const priceErrors = ref<{ name: string; error: string }[]>([])
  const conflicts = ref<OpConflict[]>([])
  const offline = ref(false)
  const live = ref(false)
  const loading = ref(false)
  const missing = ref(false)
  let source: EventSource | null = null
  let poll: ReturnType<typeof setInterval> | null = null
  let flushing: Promise<void> | null = null

  const cacheKey = computed(() => `${householdId.value}.${week.value}`)

  function persist(): void {
    write(`list.${cacheKey.value}`, list.value)
    write(`ops.${cacheKey.value}`, pending.value.length ? pending.value : null)
  }

  /** Applies a change to the local copy so the UI follows at once. */
  function applyLocal(op: PendingOp): void {
    const l = list.value
    if (!l) return
    const item = l.items.find((i) => i.id === op.itemId)
    switch (op.kind) {
      case 'check':
      case 'uncheck':
        if (item) item.checked = op.kind === 'check'
        break
      case 'set_amount':
        if (item) item.amount = op.amount
        break
      case 'delete':
        l.items = l.items.filter((i) => i.id !== op.itemId)
        break
      case 'add':
        l.items.push({
          id: `local-${op.id}`, week: week.value, key: `local:${op.id}`, name: op.name ?? '', category: 'other', manual: true,
          amount: op.amount, toTaste: false, review: false, optional: false, restock: false, packages: [], sources: [],
          checked: false, conflict: false, obsolete: false, version: 0,
        })
        break
    }
  }

  async function fetchList(): Promise<void> {
    const res = await call(api.GET('/households/{householdId}/shopping/{week}', {
      params: { path: { householdId: householdId.value, week: week.value } },
    }))
    list.value = res
    // Changes not yet sent stay visible on top of the server state.
    for (const op of pending.value) applyLocal(op)
    offline.value = false
    missing.value = false
    persist()
  }

  /** Opens the list of a week; falls back to the cached copy offline. */
  async function open(hh: string, w: string): Promise<void> {
    if (householdId.value !== hh || week.value !== w) {
      close()
      householdId.value = hh
      week.value = w
      list.value = read<ShoppingList>(`list.${cacheKey.value}`)
      pending.value = read<PendingOp[]>(`ops.${cacheKey.value}`) ?? []
      prices.value = read<PendingPrice[]>(`prices.${hh}`) ?? []
      conflicts.value = []
    }
    loading.value = true
    try {
      await flush()
      await fetchList()
    } catch (e) {
      if (e instanceof ApiError && e.status === 0) offline.value = true
      else if (e instanceof ApiError && e.status === 404) {
        missing.value = true
        list.value = null
      } else throw e
    } finally {
      loading.value = false
    }
    connect()
  }

  /** Sends queued changes in order; keeps them while offline. */
  function flush(): Promise<void> {
    if (flushing) return flushing
    // Cleared via .finally on the promise: an empty queue completes the
    // body synchronously, before the assignment would happen.
    flushing = (async () => {
      while (pending.value.length) {
        const batch = pending.value.slice(0, 200)
        let res
        try {
          res = await call(api.POST('/households/{householdId}/shopping/{week}/ops', {
            params: { path: { householdId: householdId.value, week: week.value } },
            body: { ops: batch.map(({ name, ...op }) => ({ ...op, ...(op.kind === 'add' ? { name } : {}) })) },
          }))
        } catch (e) {
          if (e instanceof ApiError && e.status === 0) {
            offline.value = true
            return
          }
          throw e
        }
        for (const r of res.results) {
          if (r.status === 'applied') continue
          const op = batch.find((o) => o.id === r.id)
          if (op) conflicts.value.push({ op, status: r.status, item: r.item, error: r.error })
        }
        pending.value = pending.value.slice(batch.length)
        persist()
      }
      if (!(await flushPrices())) return
      offline.value = false
    })().finally(() => {
      flushing = null
    })
    return flushing
  }

  function persistPrices(): void {
    write(`prices.${householdId.value}`, prices.value.length ? prices.value : null)
  }

  /**
   * Sends queued prices. The queue id is the Idempotency-Key, so a retry
   * after a lost response never records a purchase twice. Returns false
   * while offline.
   */
  async function flushPrices(): Promise<boolean> {
    while (prices.value.length) {
      const p = prices.value[0]!
      try {
        await call(api.POST('/households/{householdId}/ingredients/{ingredientId}/prices', {
          params: { path: { householdId: householdId.value, ingredientId: p.ingredientId }, header: { 'Idempotency-Key': `price-${p.id}` } },
          body: p.body,
        }))
      } catch (e) {
        if (e instanceof ApiError && e.status === 0) {
          offline.value = true
          return false
        }
        priceErrors.value.push({ name: p.name, error: e instanceof Error ? e.message : String(e) })
      }
      prices.value = prices.value.slice(1)
      persistPrices()
    }
    return true
  }

  /** Notes what an item cost; sent now or once back online. */
  async function recordPrice(ingredientId: string, name: string, body: PriceInput): Promise<void> {
    prices.value.push({ id: opId(), ingredientId, name, body })
    persistPrices()
    await flush()
  }

  /** Records a change, shows it at once and sends it when possible. */
  async function change(op: Omit<PendingOp, 'id'>): Promise<void> {
    const full = { ...op, id: opId() } as PendingOp
    // An item added offline is only known locally: change the queued add.
    if (full.itemId?.startsWith('local-')) {
      const addId = full.itemId.slice('local-'.length)
      const add = pending.value.find((p) => p.id === addId)
      if (add && full.kind === 'delete') pending.value = pending.value.filter((p) => p !== add)
      else if (add && full.kind === 'set_amount') add.amount = full.amount
      applyLocal(full)
      persist()
      return
    }
    pending.value.push(full)
    applyLocal(full)
    persist()
    await flush()
    if (!offline.value) await fetchList()
  }

  /** Accepts that the plan now needs more than was checked. */
  async function acknowledge(item: ShoppingItem): Promise<void> {
    await call(api.PATCH('/households/{householdId}/shopping-items/{itemId}', {
      params: { path: { householdId: householdId.value, itemId: item.id } },
      body: { acknowledge: true },
    }))
    await fetchList()
  }

  /** Re-applies my amount over the current version after a conflict. */
  async function keepMine(c: OpConflict): Promise<void> {
    dismiss(c)
    if (c.item && c.op.kind === 'set_amount') await change({ kind: 'set_amount', itemId: c.item.id, version: c.item.version, amount: c.op.amount })
  }

  function dismiss(c: OpConflict): void {
    conflicts.value = conflicts.value.filter((x) => x !== c)
  }

  async function refreshIfNewer(version: number): Promise<void> {
    if (pending.value.length || (list.value && list.value.version >= version)) return
    try {
      await fetchList()
    } catch {
      // the next event or poll tries again
    }
  }

  function startPolling(): void {
    poll ??= setInterval(() => {
      if (pending.value.length || prices.value.length) void flush()
      else void fetchList().catch(() => (offline.value = true))
    }, POLL_MS)
  }

  /** Live updates via SSE; polling where SSE is missing or broken. */
  function connect(): void {
    if (source || !householdId.value) return
    if (typeof EventSource === 'undefined') {
      startPolling()
      return
    }
    source = new EventSource(`/api/v1/households/${encodeURIComponent(householdId.value)}/events`, { withCredentials: true })
    source.onopen = () => {
      live.value = true
      if (poll) {
        clearInterval(poll)
        poll = null
      }
      void flush().then(() => refreshIfNewer(Number.MAX_SAFE_INTEGER))
    }
    source.addEventListener('shopping', (ev) => {
      try {
        const data = JSON.parse((ev as MessageEvent<string>).data) as { week: string; version: number }
        if (data.week === week.value) void refreshIfNewer(data.version)
      } catch {
        // ignore malformed events
      }
    })
    source.onerror = () => {
      live.value = false
      // The browser reconnects by itself; poll meanwhile.
      startPolling()
    }
  }

  function close(): void {
    source?.close()
    source = null
    live.value = false
    if (poll) clearInterval(poll)
    poll = null
  }

  /** Called on logout: forget everything, here and in storage. */
  function reset(): void {
    close()
    householdId.value = ''
    week.value = ''
    list.value = null
    pending.value = []
    prices.value = []
    priceErrors.value = []
    conflicts.value = []
    clearShoppingStorage()
  }

  return {
    householdId, week, list, pending, prices, priceErrors, conflicts, offline, live, loading, missing,
    open, flush, change, recordPrice, acknowledge, keepMine, dismiss, close, reset,
  }
})
