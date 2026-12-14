<!-- SPDX-License-Identifier: MPL-2.0 -->
<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { ApiError, type Deadline, type HouseholdProfile, type Weekday } from '@/api/client'
import { useErrorText } from '@/composables/errors'
import { useRouter } from 'vue-router'
import { api, call } from '@/api/client'
import { confirmDialog, promptDialog } from '@/composables/dialog'
import { withReauth } from '@/composables/reauth'
import { useHouseholdStore } from '@/stores/household'
import { downloadJSON, fileName } from '@/lib/download'
import { currencyDecimals } from '@/lib/amount'
import { useSessionStore } from '@/stores/session'

const { t, locale } = useI18n()
const session = useSessionStore()
const store = useHouseholdStore()
const errorText = useErrorText()

const WEEKDAYS: Weekday[] = ['monday', 'tuesday', 'wednesday', 'thursday', 'friday', 'saturday', 'sunday']
/** Levels of one diet, loosest first; a profile holds at most one. */
const DIET_LEVELS = ['pescatarian', 'vegetarian', 'vegan'] as const
/** Independent rules: every dish must meet each one chosen. */
const DIET_RULES = ['gluten_free', 'lactose_free'] as const
type DietLevel = (typeof DIET_LEVELS)[number] | ''

/** The chosen level, '' for none. */
const dietLevel = computed<DietLevel>({
  get: () => DIET_LEVELS.find((l) => profile.value?.dietTags.includes(l)) ?? '',
  set: (level) => {
    if (!profile.value) return
    const rest = profile.value.dietTags.filter((t) => !(DIET_LEVELS as readonly string[]).includes(t))
    profile.value.dietTags = (level ? [...rest, level] : rest) as typeof profile.value.dietTags
  },
})
const DEVICES = ['stove', 'oven', 'microwave', 'rice_cooker', 'thermomix', 'air_fryer', 'pressure_cooker', 'blender', 'grill'] as const
const STEPS = ['generationDeadline', 'votingOpens', 'votingCloses', 'finalization'] as const
const timezones = typeof Intl.supportedValuesOf === 'function' ? Intl.supportedValuesOf('timeZone') : ['Europe/Berlin', 'UTC']

const name = ref('')
const timezone = ref('')
const profile = ref<HouseholdProfile | null>(null)
const fieldErrors = ref<Record<string, string>>({})
const message = ref('')
const error = ref('')
const busy = ref(false)

const router = useRouter()
const title = computed(() => store.household?.name ?? '')
const isOwner = computed(() => store.household?.myRole === 'owner')
const others = computed(() => store.members.filter((m) => m.userId !== session.user?.id))
const transferTo = ref('')
const dangerMsg = ref('')
const dangerErr = ref('')
const canEdit = computed(() => store.household?.myRole === 'owner' || store.household?.myRole === 'admin')
/** Edits the day rules of the profile being edited. */
function setDayRule(day: Weekday, kind: 'max' | 'device', value: string): void {
  if (!profile.value) return
  const days = { ...(profile.value.days ?? {}) }
  const rule = { ...(days[day] ?? {}) }
  if (kind === 'max') {
    const n = Number(value)
    rule.maxActiveMinutes = value === '' || !Number.isFinite(n) ? undefined : n
  } else {
    const list = new Set(rule.unavailableDevices ?? [])
    if (list.has(value as never)) list.delete(value as never)
    else list.add(value as never)
    rule.unavailableDevices = [...list]
  }
  days[day] = rule
  profile.value.days = days
}

/** Common currencies first, then every other ISO 4217 code the browser knows. */
const COMMON_CURRENCIES = ['EUR', 'CHF', 'GBP', 'USD', 'DKK', 'SEK', 'NOK', 'PLN', 'CZK', 'HUF']
const currencies = computed(() => {
  const all = typeof Intl.supportedValuesOf === 'function' ? Intl.supportedValuesOf('currency') : []
  const current = profile.value?.currency
  const rest = all.filter((c) => !COMMON_CURRENCIES.includes(c))
  if (current && !COMMON_CURRENCIES.includes(current) && !rest.includes(current)) rest.unshift(current)
  return { common: COMMON_CURRENCIES, rest }
})
const currencyName = (code: string) => {
  try {
    return new Intl.DisplayNames([locale.value], { type: 'currency' }).of(code) ?? code
  } catch {
    return code
  }
}
const currencyCode = computed(() => profile.value?.currency || 'EUR')
const costStep = computed(() => 10 ** -currencyDecimals(currencyCode.value))

/** Cost targets are stored in the smallest unit; the form shows them in the main unit. */
function costTarget(key: 'costPerServingMinMinor' | 'costPerServingMaxMinor') {
  return computed({
    get: () => {
      const v = profile.value?.targets[key]
      return v ? v / 10 ** currencyDecimals(currencyCode.value) : ''
    },
    set: (v: number | string) => {
      if (!profile.value) return
      const n = Number(v)
      profile.value.targets[key] = v === '' || !Number.isFinite(n) ? 0 : Math.round(n * 10 ** currencyDecimals(currencyCode.value))
    },
  })
}
const costMin = costTarget('costPerServingMinMinor')
const costMax = costTarget('costPerServingMaxMinor')

/** Days whose appliance choice is open. */
const openDays = ref(new Set<Weekday>())
function toggleDay(day: Weekday): void {
  const next = new Set(openDays.value)
  if (next.has(day)) next.delete(day)
  else next.add(day)
  openDays.value = next
}
const unavailable = (day: Weekday) => profile.value?.days?.[day]?.unavailableDevices ?? []
/** "all appliances" or "without oven, stove". */
function deviceSummary(day: Weekday): string {
  const list = unavailable(day)
  if (!list.length) return t('dayRules.allDevices')
  return t('dayRules.without', { list: list.map((d) => t(`devices.${d}`)).join(', ') })
}

const coverage = computed(() => profile.value?.slotTemplate.reduce((n, s) => n + s.mealsCovered, 0) ?? 0)

function fill(): void {
  const h = store.household
  if (!h) return
  name.value = h.name
  timezone.value = h.timezone
  profile.value = JSON.parse(JSON.stringify(h.profile)) as HouseholdProfile
}

async function load(): Promise<void> {
  if (!session.current) return
  error.value = ''
  try {
    await store.load(session.current.id)
    fill()
  } catch (e) {
    error.value = errorText(e)
  }
}

watch(
  () => session.current?.id,
  async () => {
    await load()
    if (session.current) await store.loadMembers(session.current.id).catch(() => undefined)
  },
  { immediate: true },
)

async function transfer(): Promise<void> {
  const target = others.value.find((m) => m.userId === transferTo.value)
  if (!session.current || !target) return
  dangerMsg.value = ''
  dangerErr.value = ''
  if (!(await confirmDialog(t('household.transferConfirm', { name: target.displayName }), { confirmLabel: t('household.transfer') }))) return
  try {
    const done = await withReauth(() =>
      call(api.POST('/households/{householdId}/transfer-ownership', {
        params: { path: { householdId: session.current!.id } },
        body: { userId: target.userId },
      })).then(() => true),
    )
    if (!done) return
    await session.refresh()
    await load()
    dangerMsg.value = t('household.transferred')
  } catch (e) {
    dangerErr.value = errorText(e)
  }
}

async function exportHousehold(): Promise<void> {
  if (!session.current) return
  dangerErr.value = ''
  try {
    const res = await api.GET('/households/{householdId}/export', { params: { path: { householdId: session.current.id } } })
    const data = await call(Promise.resolve(res))
    downloadJSON(data, fileName(res.response.headers.get('Content-Disposition'), 'gomnom-household.json'))
  } catch (e) {
    dangerErr.value = errorText(e)
  }
}

async function deleteHousehold(): Promise<void> {
  if (!session.current) return
  dangerMsg.value = ''
  dangerErr.value = ''
  const name = session.current.name
  const typed = await promptDialog(t('household.deletePrompt', { name }), '', t('household.delete'))
  if (typed === null) return
  if (typed !== name) {
    dangerErr.value = t('household.deleteMismatch')
    return
  }
  try {
    const done = await withReauth(() =>
      call(api.DELETE('/households/{householdId}', { params: { path: { householdId: session.current!.id } } })).then(() => true),
    )
    if (!done) return
    await session.refresh()
    await router.push('/')
  } catch (e) {
    dangerErr.value = errorText(e)
  }
}

function toggle<T extends string>(list: T[], value: T): void {
  const i = list.indexOf(value)
  if (i >= 0) list.splice(i, 1)
  else list.push(value)
}

function addSlot(): void {
  const used = new Set(profile.value?.slotTemplate.map((s) => s.weekday))
  const free = WEEKDAYS.find((d) => !used.has(d)) ?? 'monday'
  profile.value?.slotTemplate.push({ weekday: free, class: 'single', mealsCovered: 1 })
}

function onClassChange(i: number): void {
  const slot = profile.value?.slotTemplate[i]
  if (slot) slot.mealsCovered = slot.class === 'batch' ? 2 : 1
}

/**
 * Weekday, week and time a deadline falls on: daysBefore counts back from
 * Monday 00:00 of the planned week, so 1-7 lie in the week before it and
 * 8-14 in the week before that.
 */
function resolve(d: Deadline): string {
  const day = WEEKDAYS[(((7 - (d.daysBefore % 7)) % 7) + 7) % 7] ?? 'monday'
  const key = d.daysBefore > 7 ? 'household.resolvesTwoWeeks' : 'household.resolves'
  return t(key, { weekday: t(`weekdays.${day}`), time: d.time })
}

function err(field: string): string | undefined {
  return Object.entries(fieldErrors.value).find(([k]) => k === field || k.startsWith(field + '/'))?.[1]
}

async function save(): Promise<void> {
  if (!session.current || !profile.value) return
  busy.value = true
  message.value = ''
  error.value = ''
  fieldErrors.value = {}
  try {
    // An emptied number field means "default" (0 on the server).
    const p = { ...profile.value }
    for (const k of ['priceCurrentDays', 'priceOutdatedDays'] as const) {
      if (typeof p[k] !== 'number') p[k] = 0
    }
    await store.save(session.current.id, { name: name.value, timezone: timezone.value, profile: p })
    fill()
    await session.refresh() // name in the switcher
    message.value = t('household.saved')
  } catch (e) {
    if (e instanceof ApiError && e.status === 412) {
      await load()
      error.value = t('household.conflict')
    } else {
      if (e instanceof ApiError) fieldErrors.value = e.fields
      error.value = errorText(e)
    }
  } finally {
    busy.value = false
  }
}
</script>

<template>
  <header class="page-head">
    <h1>{{ t('household.title') }}</h1>
    <p>{{ t('household.subtitle', { name: title }) }}</p>
  </header>
  <p
    v-if="store.household && !canEdit"
    class="alert info"
    style="margin-bottom: 1rem"
  >
    {{ t('household.readOnly') }}
  </p>

  <form
    v-if="profile"
    novalidate
    data-testid="household-form"
    @submit.prevent="save"
  >
    <fieldset
      :disabled="!canEdit || busy"
      class="plain"
    >
      <section class="card">
        <div class="card-head">
          <h2>{{ t('household.basics') }}</h2>
        </div>
        <div class="form-grid two">
          <div class="field">
            <label for="hh-name">{{ t('household.name') }}</label>
            <input
              id="hh-name"
              v-model="name"
              name="name"
              maxlength="80"
              :aria-invalid="!!err('/name')"
            >
            <small
              v-if="err('/name')"
              class="field-error"
            >{{ err('/name') }}</small>
          </div>
          <div class="field">
            <label for="hh-tz">{{ t('household.timezone') }}</label>
            <select
              id="hh-tz"
              v-model="timezone"
              name="timezone"
            >
              <option
                v-for="tz in timezones"
                :key="tz"
                :value="tz"
              >
                {{ tz }}
              </option>
            </select>
          </div>
          <div class="field">
            <label for="hh-servings">{{ t('household.servings') }}</label>
            <input
              id="hh-servings"
              v-model.number="profile.defaultServings"
              name="defaultServings"
              type="number"
              min="1"
              max="20"
            >
          </div>
        </div>
      </section>

      <section class="card">
        <div class="card-head">
          <h2>{{ t('household.kitchen') }}</h2>
        </div>
        <div class="card-section">
          <p class="label">
            {{ t('household.diet') }}
          </p>
          <p
            class="hint"
            style="margin: 0.15rem 0 0.75rem"
          >
            {{ t('household.dietHint') }}
          </p>
          <fieldset
            class="plain field"
            data-testid="diet-level"
          >
            <legend class="label">
              {{ t('household.dietLevel') }}
            </legend>
            <div class="stack diet-levels">
              <label
                v-for="l in ['', ...DIET_LEVELS] as DietLevel[]"
                :key="l || 'none'"
                class="check-row diet-option"
              >
                <input
                  v-model="dietLevel"
                  type="radio"
                  name="dietLevel"
                  :value="l"
                >
                <span>
                  <span class="diet-name">{{ l ? t(`diets.${l}`) : t('household.dietNone') }}</span>
                  <span class="diet-hint">{{ t(`household.dietLevelHint.${l || 'none'}`) }}</span>
                </span>
              </label>
            </div>
          </fieldset>
          <fieldset class="plain field">
            <legend class="label">
              {{ t('household.dietRules') }}
            </legend>
            <p
              class="hint"
              style="margin: 0 0 0.5rem"
            >
              {{ t('household.dietRulesHint') }}
            </p>
            <div class="chips">
              <label
                v-for="d in DIET_RULES"
                :key="d"
                class="chip"
              >
                <input
                  type="checkbox"
                  name="dietTags"
                  :value="d"
                  :checked="profile.dietTags.includes(d)"
                  @change="toggle(profile.dietTags, d)"
                >
                <span>{{ t(`diets.${d}`) }}</span>
              </label>
            </div>
          </fieldset>
        </div>
        <div class="card-section">
          <p
            class="label"
            style="margin-bottom: 0.75rem"
          >
            {{ t('household.devices') }}
          </p>
          <div
            class="chips"
            role="group"
            :aria-label="t('household.devices')"
          >
            <label
              v-for="d in DEVICES"
              :key="d"
              class="chip"
            >
              <input
                type="checkbox"
                name="devices"
                :value="d"
                :checked="profile.devices.includes(d)"
                @change="toggle(profile.devices, d)"
              >
              <span>{{ t(`devices.${d}`) }}</span>
            </label>
          </div>
        </div>
      </section>

      <section
        v-if="profile"
        class="card"
        data-testid="day-rules"
      >
        <div class="card-head">
          <h2>{{ t('dayRules.title') }}</h2>
          <p>{{ t('dayRules.hint') }}</p>
        </div>
        <div
          class="day-rules"
          role="list"
        >
          <div
            class="day-rule day-rule-head"
            aria-hidden="true"
          >
            <span>{{ t('dayRules.colDay') }}</span>
            <span>{{ t('dayRules.colActive') }}</span>
            <span v-if="profile.devices.length">{{ t('dayRules.colDevices') }}</span>
          </div>
          <div
            v-for="day in WEEKDAYS"
            :key="day"
            class="day-rule"
            role="listitem"
          >
            <span class="day-name">{{ t(`weekdays.${day}`) }}</span>
            <label class="day-max">
              <input
                type="number"
                class="small-input"
                min="0"
                max="600"
                :disabled="!canEdit"
                :aria-label="t('dayRules.maxActiveFor', { day: t(`weekdays.${day}`) })"
                :value="profile.days?.[day]?.maxActiveMinutes ?? ''"
                :placeholder="t('dayRules.none')"
                @change="setDayRule(day, 'max', ($event.target as HTMLInputElement).value)"
              >
              <span aria-hidden="true">{{ t('dayRules.minutes') }}</span>
            </label>
            <button
              v-if="profile.devices.length"
              type="button"
              class="day-devices-toggle"
              :class="{ restricted: unavailable(day).length }"
              :aria-expanded="openDays.has(day)"
              :aria-controls="`day-devices-${day}`"
              :aria-label="`${t(`weekdays.${day}`)}: ${deviceSummary(day)}`"
              @click="toggleDay(day)"
            >
              <span>{{ deviceSummary(day) }}</span>
              <span
                class="chevron"
                aria-hidden="true"
              />
            </button>
            <div
              v-if="openDays.has(day) && profile.devices.length"
              :id="`day-devices-${day}`"
              class="day-devices"
            >
              <span class="hint">{{ t('dayRules.devicesHint') }}</span>
              <span
                class="chips"
                role="group"
                :aria-label="`${t(`weekdays.${day}`)}: ${t('dayRules.unavailable')}`"
              >
                <label
                  v-for="dev in profile.devices"
                  :key="dev"
                  class="chip"
                >
                  <input
                    type="checkbox"
                    :disabled="!canEdit"
                    :checked="unavailable(day).includes(dev)"
                    @change="setDayRule(day, 'device', dev)"
                  >
                  <span>{{ t(`devices.${dev}`) }}</span>
                </label>
              </span>
            </div>
          </div>
        </div>
        <div class="field leftover-field">
          <label for="leftover-cap">{{ t('dayRules.leftoverCap') }}</label>
          <input
            id="leftover-cap"
            v-model.number="profile.leftoverCapDays"
            type="number"
            min="0"
            max="5"
            class="small-input"
            :disabled="!canEdit"
          >
          <span class="hint">{{ t('dayRules.leftoverHint') }}</span>
        </div>
      </section>

      <section class="card">
        <div class="card-head">
          <h2>{{ t('household.targets') }}</h2>
          <p>{{ t('household.targetsHint') }}</p>
        </div>
        <div class="form-grid two">
          <div class="field">
            <label for="t-active">{{ t('household.activeMax') }}</label>
            <input
              id="t-active"
              v-model.number="profile.targets.activeMinutesMax"
              name="activeMinutesMax"
              type="number"
              min="1"
            >
          </div>
          <div class="field">
            <label for="t-total">{{ t('household.totalMax') }}</label>
            <input
              id="t-total"
              v-model.number="profile.targets.totalMinutesMax"
              name="totalMinutesMax"
              type="number"
              min="1"
              :aria-invalid="!!err('/profile/targets/totalMinutesMax')"
            >
            <small
              v-if="err('/profile/targets/totalMinutesMax')"
              class="field-error"
            >{{ err('/profile/targets/totalMinutesMax') }}</small>
          </div>
          <div class="field">
            <label for="t-cmin">{{ t('household.costMin', { currency: currencyCode }) }}</label>
            <input
              id="t-cmin"
              v-model.number="costMin"
              name="costPerServingMinMinor"
              type="number"
              min="0"
              :step="costStep"
            >
          </div>
          <div class="field">
            <label for="t-cmax">{{ t('household.costMax', { currency: currencyCode }) }}</label>
            <input
              id="t-cmax"
              v-model.number="costMax"
              name="costPerServingMaxMinor"
              type="number"
              min="0"
              :step="costStep"
            >
          </div>
        </div>
        <small
          v-if="fieldErrors['/profile/targets']"
          class="field-error"
        >{{ fieldErrors['/profile/targets'] }}</small>
      </section>

      <section
        class="card"
        data-testid="price-settings"
      >
        <div class="card-head">
          <h2>{{ t('household.prices') }}</h2>
          <p>{{ t('household.pricesHint') }}</p>
        </div>
        <div class="form-grid two">
          <div class="field">
            <label for="h-currency">{{ t('household.currency') }}</label>
            <select
              id="h-currency"
              v-model="profile.currency"
              name="currency"
              :disabled="!canEdit"
              :aria-invalid="!!err('/profile/currency')"
            >
              <optgroup :label="t('household.currencyCommon')">
                <option
                  v-for="c in currencies.common"
                  :key="c"
                  :value="c"
                >
                  {{ c }} – {{ currencyName(c) }}
                </option>
              </optgroup>
              <optgroup :label="t('household.currencyOther')">
                <option
                  v-for="c in currencies.rest"
                  :key="c"
                  :value="c"
                >
                  {{ c }} – {{ currencyName(c) }}
                </option>
              </optgroup>
            </select>
            <small class="hint">{{ t('household.currencyHint') }}</small>
            <small
              v-if="err('/profile/currency')"
              class="field-error"
            >{{ err('/profile/currency') }}</small>
          </div>
          <div class="field">
            <label for="h-pcur">{{ t('household.priceCurrentDays') }}</label>
            <input
              id="h-pcur"
              v-model.number="profile.priceCurrentDays"
              name="priceCurrentDays"
              type="number"
              min="7"
              max="365"
              placeholder="90"
              :disabled="!canEdit"
              :aria-invalid="!!err('/profile/priceCurrentDays')"
            >
            <small
              v-if="err('/profile/priceCurrentDays')"
              class="field-error"
            >{{ err('/profile/priceCurrentDays') }}</small>
          </div>
          <div class="field">
            <label for="h-pold">{{ t('household.priceOutdatedDays') }}</label>
            <input
              id="h-pold"
              v-model.number="profile.priceOutdatedDays"
              name="priceOutdatedDays"
              type="number"
              min="7"
              max="1825"
              placeholder="365"
              :disabled="!canEdit"
              :aria-invalid="!!err('/profile/priceOutdatedDays')"
            >
            <small class="hint">{{ t('household.priceDaysHint') }}</small>
            <small
              v-if="err('/profile/priceOutdatedDays')"
              class="field-error"
            >{{ err('/profile/priceOutdatedDays') }}</small>
          </div>
        </div>
      </section>

      <section class="card">
        <div class="card-head">
          <h2>{{ t('household.slots') }}</h2>
          <p>{{ t('household.slotsHint') }}</p>
        </div>
        <div class="slot-list">
          <div
            v-for="(slot, i) in profile.slotTemplate"
            :key="i"
            class="slot-row"
            :class="{ invalid: !!err(`/profile/slotTemplate/${i}`) }"
          >
            <label>
              <span class="slot-label">{{ t('household.weekday') }}</span>
              <select
                v-model="slot.weekday"
                :name="`slot-${i}-weekday`"
              >
                <option
                  v-for="d in WEEKDAYS"
                  :key="d"
                  :value="d"
                >
                  {{ t(`weekdays.${d}`) }}
                </option>
              </select>
            </label>
            <label>
              <span class="slot-label">{{ t('household.class') }}</span>
              <select
                v-model="slot.class"
                :name="`slot-${i}-class`"
                @change="onClassChange(i)"
              >
                <option value="single">
                  {{ t('slotClass.single') }}
                </option>
                <option value="batch">
                  {{ t('slotClass.batch') }}
                </option>
              </select>
            </label>
            <label>
              <span class="slot-label">{{ t('household.meals') }}</span>
              <input
                v-model.number="slot.mealsCovered"
                :name="`slot-${i}-meals`"
                type="number"
                :min="slot.class === 'batch' ? 2 : 1"
                :max="slot.class === 'batch' ? 3 : 1"
              >
            </label>
            <button
              type="button"
              class="ghost danger"
              @click="profile.slotTemplate.splice(i, 1)"
            >
              {{ t('household.removeSlot') }}
            </button>
          </div>
        </div>
        <ul
          v-if="err('/profile/slotTemplate')"
          class="field-error"
        >
          <li
            v-for="(msg, key) in fieldErrors"
            v-show="String(key).startsWith('/profile/slotTemplate')"
            :key="key"
          >
            {{ msg }}
          </li>
        </ul>
        <div
          class="actions"
          style="margin-top: 1rem"
        >
          <button
            type="button"
            class="secondary"
            :disabled="profile.slotTemplate.length >= 7"
            @click="addSlot"
          >
            {{ t('household.addSlot') }}
          </button>
          <span
            class="badge"
            :class="{ accent: coverage === 7 }"
          >{{ t('household.coverage', { n: coverage }) }}</span>
        </div>
      </section>

      <section class="card">
        <div class="card-head">
          <h2>{{ t('household.schedule') }}</h2>
          <p>{{ t('household.scheduleHint') }}</p>
        </div>
        <div class="schedule">
          <div
            class="schedule-row schedule-head"
            aria-hidden="true"
          >
            <span />
            <span>{{ t('household.daysBefore') }}</span>
            <span>{{ t('household.time') }}</span>
          </div>
          <div
            v-for="step in STEPS"
            :key="step"
            class="schedule-row"
          >
            <span class="schedule-label">{{ t(`household.${step}`) }}</span>
            <label>
              <span class="visually-hidden">{{ t('household.daysBefore') }}</span>
              <input
                v-model.number="profile.schedule[step].daysBefore"
                :name="`${step}-days`"
                type="number"
                min="1"
                max="14"
              >
            </label>
            <label>
              <span class="visually-hidden">{{ t('household.time') }}</span>
              <input
                v-model="profile.schedule[step].time"
                :name="`${step}-time`"
                type="time"
              >
            </label>
            <span class="resolved">{{ resolve(profile.schedule[step]) }}</span>
            <small
              v-if="err(`/profile/schedule/${step}`)"
              class="field-error full"
            >{{ err(`/profile/schedule/${step}`) }}</small>
          </div>
        </div>
      </section>
    </fieldset>

    <div
      v-if="canEdit || error || message"
      class="savebar"
    >
      <button
        v-if="canEdit"
        type="submit"
        :disabled="busy"
      >
        {{ busy ? t('household.saving') : t('household.save') }}
      </button>
      <p
        v-if="error"
        class="alert error"
        role="alert"
      >
        {{ error }}
      </p>
      <p
        v-if="message"
        class="alert success"
        role="status"
      >
        {{ message }}
      </p>
    </div>
  </form>

  <section
    v-if="profile && canEdit"
    class="card"
    data-testid="household-data"
  >
    <div class="card-head">
      <h2>{{ t('data.householdTitle') }}</h2>
      <p>{{ t('data.householdHint') }}</p>
    </div>
    <div class="actions">
      <button
        type="button"
        class="secondary"
        data-testid="export-household"
        @click="exportHousehold"
      >
        {{ t('data.export') }}
      </button>
    </div>
  </section>

  <section
    v-if="profile && isOwner"
    class="card danger-zone"
    data-testid="danger-zone"
  >
    <div class="card-head">
      <h2>{{ t('household.danger') }}</h2>
    </div>
    <p
      v-if="dangerErr"
      class="alert error"
      role="alert"
      style="margin-bottom: 1rem"
    >
      {{ dangerErr }}
    </p>
    <p
      v-if="dangerMsg"
      class="alert success"
      role="status"
      style="margin-bottom: 1rem"
    >
      {{ dangerMsg }}
    </p>
    <div class="card-section form-grid">
      <div>
        <p class="label">
          {{ t('household.transfer') }}
        </p>
        <p class="hint">
          {{ t('household.transferHint') }}
        </p>
      </div>
      <template v-if="others.length">
        <div class="field">
          <label for="transfer-to">{{ t('household.transferTo') }}</label>
          <select
            id="transfer-to"
            v-model="transferTo"
            name="transferTo"
          >
            <option
              value=""
              disabled
            >
              –
            </option>
            <option
              v-for="m in others"
              :key="m.userId"
              :value="m.userId"
            >
              {{ m.displayName }}
            </option>
          </select>
        </div>
        <div>
          <button
            type="button"
            class="secondary"
            :disabled="!transferTo"
            @click="transfer"
          >
            {{ t('household.transfer') }}
          </button>
        </div>
      </template>
      <p
        v-else
        class="hint"
      >
        {{ t('household.noOtherMembers') }}
      </p>
    </div>
    <div class="card-section form-grid">
      <div>
        <p class="label">
          {{ t('household.delete') }}
        </p>
        <p class="hint">
          {{ t('household.deleteHint') }}
        </p>
      </div>
      <div>
        <button
          type="button"
          class="danger-solid"
          @click="deleteHousehold"
        >
          {{ t('household.delete') }}
        </button>
      </div>
    </div>
  </section>
  <p
    v-else-if="error"
    class="alert error"
    role="alert"
  >
    {{ error }}
  </p>
</template>
