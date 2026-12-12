<!-- SPDX-License-Identifier: MPL-2.0 -->
<script setup lang="ts">
/**
 * Offered after checking an item off: what it cost, as an observed price.
 * Never blocks the list: whoever keeps checking just skips it. Amount and
 * store are filled in from the list; only the price needs typing.
 *
 * Store: the one where a price was saved within the last hour (where the
 * person stands now), else the item's store, else the last one used. The
 * week's stores are one tap away; any other can be typed.
 */
import { reactive, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import type { PriceInput, PriceUnit, ShoppingItem } from '@/api/client'
import { parseMinor, parseRat } from '@/lib/amount'

const props = defineProps<{ item: ShoppingItem; name: string; currency: string; lastStore: string; currentStore: string; stores: string[] }>()
const emit = defineEmits<{ save: [body: PriceInput]; skip: []; off: [] }>()
const { t } = useI18n()

const PRICE_UNITS: readonly PriceUnit[] = ['g', 'kg', 'ml', 'l', 'piece', 'can', 'pack', 'bunch']
const form = reactive({ price: '', amount: '', unit: 'g' as PriceUnit, store: '' })
const invalid = ref(false)

/**
 * The amount as typed by people: grams and millilitres rounded up to whole
 * units like on the list, other units as a plain decimal.
 */
function plainAmount(s: string | undefined, unit: string | undefined): string {
  const f = s ? parseRat(s) : null
  if (!f) return s ?? ''
  if (unit === 'g' || unit === 'ml') return ((f.num + f.den - 1n) / f.den).toString()
  if (f.num % f.den === 0n) return (f.num / f.den).toString()
  return String(Math.round((Number(f.num) / Number(f.den)) * 1000) / 1000)
}

/** What the list says will be bought, after rounding up to packages. */
function prefill(): void {
  const it = props.item
  form.price = ''
  form.amount = plainAmount(it.buy ?? it.toBuy, it.unit)
  form.unit = PRICE_UNITS.includes(it.unit as PriceUnit) ? (it.unit as PriceUnit) : 'piece'
  form.store = props.currentStore || it.store || props.lastStore
  invalid.value = false
}
watch(() => props.item.id, prefill, { immediate: true })

/** Today in the device's time zone, not in UTC. */
function today(): string {
  const d = new Date()
  return `${d.getFullYear()}-${String(d.getMonth() + 1).padStart(2, '0')}-${String(d.getDate()).padStart(2, '0')}`
}

function save(): void {
  const minor = parseMinor(form.price, props.currency)
  const amount = form.amount.trim().replace(',', '.')
  if (!Number.isFinite(minor) || !amount) {
    invalid.value = true
    return
  }
  emit('save', { priceMinor: minor, amount, unit: form.unit, store: form.store.trim() || undefined, observedOn: today(), source: t('priceCapture.source') })
}
</script>

<template>
  <section
    class="price-capture"
    :aria-label="t('priceCapture.title', { name })"
    data-testid="price-capture"
  >
    <form @submit.prevent="save">
      <p class="price-capture-title">
        {{ t('priceCapture.title', { name }) }}
      </p>
      <div class="price-capture-fields">
        <div class="field">
          <label for="pc-price">{{ t('priceCapture.price', { currency }) }}</label>
          <input
            id="pc-price"
            v-model="form.price"
            inputmode="decimal"
            autocomplete="off"
            :aria-invalid="invalid"
            data-testid="capture-price"
          >
        </div>
        <div class="field">
          <label for="pc-amount">{{ t('priceCapture.amount') }}</label>
          <input
            id="pc-amount"
            v-model="form.amount"
            inputmode="decimal"
            autocomplete="off"
          >
        </div>
        <div class="field">
          <label for="pc-unit">{{ t('priceCapture.unit') }}</label>
          <select
            id="pc-unit"
            v-model="form.unit"
          >
            <option
              v-for="u in PRICE_UNITS"
              :key="u"
              :value="u"
            >
              {{ t(`units.${u}`) }}
            </option>
          </select>
        </div>
        <div class="field store">
          <label for="pc-store">{{ t('priceCapture.store') }}</label>
          <div
            v-if="stores.length"
            class="store-chips"
            role="group"
            :aria-label="t('priceCapture.stores')"
          >
            <button
              v-for="st in stores"
              :key="st"
              type="button"
              class="chip"
              :class="{ active: form.store === st }"
              :aria-pressed="form.store === st"
              data-testid="capture-store-chip"
              @click="form.store = st"
            >
              {{ st }}
            </button>
          </div>
          <input
            id="pc-store"
            v-model="form.store"
            maxlength="60"
            autocomplete="off"
            data-testid="capture-store"
          >
        </div>
      </div>
      <p
        v-if="invalid"
        class="field-error"
      >
        {{ t('priceCapture.invalid') }}
      </p>
      <div class="actions">
        <button
          type="submit"
          data-testid="capture-save"
        >
          {{ t('priceCapture.save') }}
        </button>
        <button
          type="button"
          class="secondary"
          data-testid="capture-skip"
          @click="emit('skip')"
        >
          {{ t('priceCapture.skip') }}
        </button>
        <button
          type="button"
          class="linklike"
          data-testid="capture-off"
          @click="emit('off')"
        >
          {{ t('priceCapture.off') }}
        </button>
      </div>
    </form>
  </section>
</template>
