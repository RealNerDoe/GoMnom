<!-- SPDX-License-Identifier: MPL-2.0 -->
<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { useRoute, useRouter } from 'vue-router'
import { api, call, ApiError, type ApplianceSetting, type Device, type Ingredient, type RecipeContent, type RecipeLine, type Unit } from '@/api/client'
import IngredientPicker from '@/components/IngredientPicker.vue'
import QuickIngredient from '@/components/QuickIngredient.vue'
import { useErrorText } from '@/composables/errors'
import { editableAmount } from '@/lib/amount'
import { useCatalogStore } from '@/stores/catalog'
import { useSessionStore } from '@/stores/session'

const { t, locale } = useI18n()
const route = useRoute()
const router = useRouter()
const session = useSessionStore()
const catalog = useCatalogStore()
const errorText = useErrorText()

const UNITS: Unit[] = ['g', 'kg', 'ml', 'l', 'tsp', 'tbsp', 'piece', 'can', 'pack', 'bunch', 'pinch', 'to_taste']
const DEVICES: Device[] = ['stove', 'oven', 'microwave', 'rice_cooker', 'thermomix', 'air_fryer', 'pressure_cooker', 'blender', 'grill']
const MODES: Partial<Record<Device, string[]>> = {
  oven: ['top_bottom', 'convection', 'grill', 'steam'],
  stove: ['low', 'medium', 'high'],
  pressure_cooker: ['low', 'high'],
  thermomix: ['knead', 'steam', 'high_temperature', 'sous_vide', 'fermentation'],
}
const TEMPERATURE: Device[] = ['thermomix', 'oven', 'air_fryer', 'grill']
const SPEEDS = ['spoon', '0.5', ...Array.from({ length: 19 }, (_, i) => String(1 + i * 0.5)), 'turbo']

interface Line {
  ingredientId?: string
  name: string
  amount: string
  unit: Unit
  note: string
  optional: boolean
  group: string
}
interface Step {
  text: string
  device: ApplianceSetting | null
  minutes: string
}

const id = computed(() => (route.params.id ? String(route.params.id) : ''))
const etag = ref('')
const title = ref('')
const description = ref('')
const language = ref<'de' | 'en'>('de')
const servings = ref(4)
const activeMinutes = ref(15)
const totalMinutes = ref(30)
const tags = ref('')
const batch = ref(false)
/** Proposed in the weekly votes; off keeps a recipe only to look up. */
const inVotes = ref(true)
const savedInVotes = ref(true)
const shelfLife = ref(1)
const devices = ref<Device[]>([])
const source = ref<RecipeContent['source']>()
const lines = ref<Line[]>([])
const steps = ref<Step[]>([])
const note = ref('')
const error = ref('')
const fields = ref<Record<string, string>>({})
const busy = ref(false)

function emptyLine(): Line {
  return { name: '', amount: '', unit: 'g', note: '', optional: false, group: '' }
}

function fromContent(c: RecipeContent): void {
  title.value = c.title
  description.value = c.description ?? ''
  language.value = c.language ?? 'de'
  servings.value = c.servings
  activeMinutes.value = c.activeMinutes
  totalMinutes.value = c.totalMinutes
  tags.value = (c.tags ?? []).join(', ')
  batch.value = c.batchSuitable ?? false
  shelfLife.value = c.shelfLifeDays ?? 0
  devices.value = [...(c.devices ?? [])]
  source.value = c.source
  lines.value = c.ingredients.map((l) => ({
    ingredientId: l.ingredientId, name: l.name, amount: editableAmount(l.amount), unit: l.unit,
    note: l.note ?? '', optional: l.optional ?? false, group: l.group ?? '',
  }))
  steps.value = c.steps.map((s) => ({ text: s.text, device: s.device ? { ...s.device } : null, minutes: s.device?.seconds ? String(s.device.seconds / 60) : '' }))
}

async function load(): Promise<void> {
  const householdId = session.current?.id
  if (!householdId) return
  await catalog.load(householdId).catch(() => {})
  if (!id.value) {
    lines.value = [emptyLine(), emptyLine(), emptyLine()]
    steps.value = [{ text: '', device: null, minutes: '' }]
    return
  }
  try {
    const res = await api.GET('/households/{householdId}/recipes/{recipeId}', { params: { path: { householdId, recipeId: id.value } } })
    const r = await call(Promise.resolve(res))
    etag.value = res.response.headers.get('ETag') ?? ''
    fromContent(r.content)
    inVotes.value = savedInVotes.value = r.inVotes
    // From the recipe page: "add to the catalog" opens the form at that line.
    const line = Number(route.query.line)
    if (Number.isInteger(line) && lines.value[line] && !lines.value[line]!.ingredientId) creating.value = line
  } catch (e) {
    error.value = errorText(e)
  }
}
watch([id, () => session.current?.id], () => void load(), { immediate: true })

function toContent(): RecipeContent {
  const ingredients: RecipeLine[] = lines.value
    .filter((l) => l.name.trim() || l.ingredientId)
    .map((l) => ({
      ingredientId: l.ingredientId, name: l.name.trim(), unit: l.unit,
      amount: l.unit === 'to_taste' ? undefined : l.amount.trim() || undefined,
      note: l.note.trim() || undefined, optional: l.optional || undefined, group: l.group.trim() || undefined,
    }))
  return {
    title: title.value, description: description.value || undefined, language: language.value,
    servings: servings.value, activeMinutes: activeMinutes.value, totalMinutes: totalMinutes.value,
    tags: tags.value.split(',').map((s) => s.trim()).filter(Boolean), devices: devices.value,
    batchSuitable: batch.value, shelfLifeDays: shelfLife.value, ingredients,
    steps: steps.value.filter((s) => s.text.trim()).map((s) => {
      if (!s.device) return { text: s.text }
      const d: ApplianceSetting = { ...s.device }
      const sec = Math.round(Number(s.minutes.replace(',', '.')) * 60)
      d.seconds = Number.isFinite(sec) && sec > 0 ? sec : undefined
      for (const k of ['temperatureC', 'watts'] as const) if (!d[k]) delete d[k]
      for (const k of ['model', 'speed', 'mode'] as const) if (!d[k]) delete d[k]
      if (!d.reverse) delete d.reverse
      return { text: s.text, device: d }
    }),
    source: source.value,
  }
}

async function save(): Promise<void> {
  busy.value = true
  error.value = ''
  fields.value = {}
  const householdId = session.current!.id
  const body = { content: toContent(), note: note.value.trim() || undefined }
  try {
    const r = id.value
      ? await call(api.PUT('/households/{householdId}/recipes/{recipeId}', {
        params: { path: { householdId, recipeId: id.value }, header: { 'If-Match': etag.value } }, body,
      }))
      : await call(api.POST('/households/{householdId}/recipes', { params: { path: { householdId } }, body }))
    if (inVotes.value !== savedInVotes.value) {
      const params = { params: { path: { householdId, recipeId: r.id } } }
      await call(inVotes.value
        ? api.DELETE('/households/{householdId}/recipes/{recipeId}/vote-exclusion', params)
        : api.PUT('/households/{householdId}/recipes/{recipeId}/vote-exclusion', params))
      savedInVotes.value = inVotes.value
    }
    await router.push({ name: 'recipe', params: { id: r.id } })
  } catch (e) {
    if (e instanceof ApiError && e.status === 412) error.value = t('editor.conflict')
    else {
      error.value = errorText(e)
      if (e instanceof ApiError) fields.value = e.fields
    }
  } finally {
    busy.value = false
  }
}

function move<T>(list: T[], i: number, delta: number): void {
  const j = i + delta
  if (j < 0 || j >= list.length) return
  ;[list[i], list[j]] = [list[j]!, list[i]!]
}

function setDevice(s: Step, kind: string): void {
  s.device = kind ? { kind: kind as Device } : null
}

/** The line whose ingredient is being added to the catalog right now. */
const creating = ref<number | null>(null)

async function created(l: Line, ing: Ingredient): Promise<void> {
  l.ingredientId = ing.id
  creating.value = null
  await catalog.load(session.current!.id, true).catch(() => {})
}

/** Shown below a line: unmapped, or the catalog name when it differs from the text. */
function lineStatus(l: Line): string {
  if (!l.ingredientId) return t('editor.unmapped')
  const ing = catalog.byId.get(l.ingredientId)
  const name = ing ? catalog.name(ing, locale.value) : l.ingredientId
  return name.toLowerCase() === l.name.trim().toLowerCase() ? '' : t('editor.mapped', { name })
}

function fieldError(path: string): string {
  return fields.value[path] ?? ''
}
const lineErrors = (i: number) =>
  Object.entries(fields.value).filter(([k]) => k.startsWith(`/ingredients/${i}/`)).map(([, v]) => v).join(' ')
const stepErrors = (i: number) =>
  Object.entries(fields.value).filter(([k]) => k.startsWith(`/steps/${i}/`)).map(([, v]) => v).join(' ')
</script>

<template>
  <header class="page-head">
    <h1>{{ id ? t('editor.editTitle') : t('editor.newTitle') }}</h1>
  </header>
  <form
    class="stack"
    novalidate
    data-testid="recipe-form"
    @submit.prevent="save"
  >
    <section class="card form-grid">
      <h2>{{ t('editor.basics') }}</h2>
      <div class="field">
        <label for="r-title">{{ t('editor.title') }}</label>
        <input
          id="r-title"
          v-model="title"
          name="title"
          maxlength="120"
          required
          :aria-invalid="!!fieldError('/title')"
        >
        <span
          v-if="fieldError('/title')"
          class="field-error"
        >{{ fieldError('/title') }}</span>
      </div>
      <div class="field">
        <label for="r-desc">{{ t('editor.description') }}</label>
        <textarea
          id="r-desc"
          v-model="description"
          rows="2"
          maxlength="2000"
        />
      </div>
      <div class="field-row">
        <div class="field">
          <label for="r-servings">{{ t('editor.servings') }}</label>
          <input
            id="r-servings"
            v-model.number="servings"
            type="number"
            min="1"
            max="50"
          >
        </div>
        <div class="field">
          <label for="r-active">{{ t('editor.activeMinutes') }}</label>
          <input
            id="r-active"
            v-model.number="activeMinutes"
            type="number"
            min="0"
            max="2880"
          >
        </div>
        <div class="field">
          <label for="r-total">{{ t('editor.totalMinutes') }}</label>
          <input
            id="r-total"
            v-model.number="totalMinutes"
            type="number"
            min="0"
            max="2880"
          >
          <span
            v-if="fieldError('/totalMinutes')"
            class="field-error"
          >{{ fieldError('/totalMinutes') }}</span>
        </div>
        <div class="field">
          <label for="r-shelf">{{ t('editor.shelfLife') }}</label>
          <input
            id="r-shelf"
            v-model.number="shelfLife"
            type="number"
            min="0"
            max="5"
          >
        </div>
      </div>
      <div class="field">
        <label for="r-tags">{{ t('editor.tags') }}</label>
        <input
          id="r-tags"
          v-model="tags"
          :placeholder="t('editor.tagsHint')"
        >
      </div>
      <div class="chips">
        <label class="chip">
          <input
            v-model="batch"
            type="checkbox"
          >
          <span>{{ t('editor.batch') }}</span>
        </label>
        <label class="chip">
          <input
            v-model="inVotes"
            type="checkbox"
            aria-describedby="in-votes-hint"
            data-testid="in-votes"
          >
          <span>{{ t('editor.inVotes') }}</span>
        </label>
        <select
          v-model="language"
          class="compact"
          :aria-label="t('editor.language')"
        >
          <option value="de">
            Deutsch
          </option>
          <option value="en">
            English
          </option>
        </select>
      </div>
      <p
        id="in-votes-hint"
        class="hint"
      >
        {{ t('editor.inVotesHint') }}
      </p>
    </section>

    <section class="card">
      <div class="card-head">
        <h2>{{ t('editor.ingredients') }}</h2>
      </div>
      <p
        v-if="fieldError('/ingredients')"
        class="field-error"
      >
        {{ fieldError('/ingredients') }}
      </p>
      <ol
        class="editor-lines"
        data-testid="ingredient-lines"
      >
        <li
          v-for="(l, i) in lines"
          :key="i"
          class="editor-line"
        >
          <input
            v-model="l.amount"
            class="amount-input"
            :aria-label="t('editor.amount')"
            :disabled="l.unit === 'to_taste'"
            inputmode="decimal"
            maxlength="32"
            :placeholder="l.unit === 'to_taste' ? '' : '1 ½'"
          >
          <select
            v-model="l.unit"
            class="compact"
            :aria-label="t('editor.unit')"
          >
            <option
              v-for="u in UNITS"
              :key="u"
              :value="u"
            >
              {{ t(`units.${u}`) }}
            </option>
          </select>
          <IngredientPicker
            :name="l.name"
            :ingredient-id="l.ingredientId"
            :label="t('editor.ingredient')"
            @update="(v) => { l.name = v.name; l.ingredientId = v.ingredientId }"
          />
          <input
            v-model="l.note"
            class="note-input"
            :aria-label="t('editor.note')"
            :placeholder="t('editor.note')"
            maxlength="200"
          >
          <label class="check-row compact-check">
            <input
              v-model="l.optional"
              type="checkbox"
            >
            <span>{{ t('editor.optional') }}</span>
          </label>
          <span class="line-tools">
            <button
              type="button"
              class="ghost icon"
              :aria-label="t('editor.moveUp')"
              @click="move(lines, i, -1)"
            >↑</button>
            <button
              type="button"
              class="ghost icon"
              :aria-label="t('editor.moveDown')"
              @click="move(lines, i, 1)"
            >↓</button>
            <button
              type="button"
              class="ghost icon danger"
              :aria-label="t('editor.removeLine')"
              @click="lines.splice(i, 1)"
            >×</button>
          </span>
          <small
            v-if="l.name.trim() && lineStatus(l)"
            class="line-status"
            :class="{ warn: !l.ingredientId }"
          >
            {{ lineStatus(l) }}
            <button
              v-if="!l.ingredientId && creating !== i"
              type="button"
              class="linklike"
              :data-testid="`add-to-catalog-${i}`"
              @click="creating = i"
            >{{ t('quickIngredient.open') }}</button>
          </small>
          <QuickIngredient
            v-if="creating === i && session.current"
            class="line-status"
            :household-id="session.current.id"
            :name="l.name"
            :unit="l.unit"
            @created="(ing) => created(l, ing)"
            @cancel="creating = null"
            @keydown.enter.prevent
          />
          <small
            v-if="lineErrors(i)"
            class="field-error line-status"
          >{{ lineErrors(i) }}</small>
        </li>
      </ol>
      <button
        type="button"
        class="secondary"
        data-testid="add-line"
        @click="lines.push(emptyLine())"
      >
        + {{ t('editor.addIngredient') }}
      </button>
    </section>

    <section class="card">
      <div class="card-head">
        <h2>{{ t('editor.steps') }}</h2>
      </div>
      <p
        v-if="fieldError('/steps')"
        class="field-error"
      >
        {{ fieldError('/steps') }}
      </p>
      <ol class="editor-steps">
        <li
          v-for="(s, i) in steps"
          :key="i"
          class="editor-step"
        >
          <label
            class="step-label"
            :for="`step-${i}`"
          >{{ t('editor.step', { n: i + 1 }) }}</label>
          <textarea
            :id="`step-${i}`"
            v-model="s.text"
            rows="2"
            maxlength="2000"
            :placeholder="t('editor.step', { n: i + 1 })"
          />
          <div class="device-row">
            <select
              class="compact"
              :value="s.device?.kind ?? ''"
              :aria-label="t('editor.device')"
              @change="setDevice(s, ($event.target as HTMLSelectElement).value)"
            >
              <option value="">
                {{ t('editor.noDevice') }}
              </option>
              <option
                v-for="dv in DEVICES"
                :key="dv"
                :value="dv"
              >
                {{ t(`devices.${dv}`) }}
              </option>
            </select>
            <template v-if="s.device">
              <select
                v-if="s.device.kind === 'thermomix'"
                v-model="s.device.model"
                class="compact"
                :aria-label="t('editor.model')"
              >
                <option :value="undefined">
                  {{ t('editor.model') }}
                </option>
                <option
                  v-for="m in ['tm5', 'tm6', 'tm7']"
                  :key="m"
                  :value="m"
                >
                  {{ m.toUpperCase() }}
                </option>
              </select>
              <input
                v-if="TEMPERATURE.includes(s.device.kind)"
                v-model.number="s.device.temperatureC"
                type="number"
                class="small-input"
                :aria-label="t('editor.temperature')"
                :placeholder="'°C'"
              >
              <select
                v-if="s.device.kind === 'thermomix'"
                v-model="s.device.speed"
                class="compact"
                :aria-label="t('editor.speed')"
              >
                <option :value="undefined">
                  {{ t('editor.speed') }}
                </option>
                <option
                  v-for="sp in SPEEDS"
                  :key="sp"
                  :value="sp"
                >
                  {{ sp }}
                </option>
              </select>
              <label
                v-if="s.device.kind === 'thermomix'"
                class="check-row compact-check"
              >
                <input
                  v-model="s.device.reverse"
                  type="checkbox"
                >
                <span>{{ t('editor.reverse') }}</span>
              </label>
              <select
                v-if="MODES[s.device.kind]"
                v-model="s.device.mode"
                class="compact"
                :aria-label="t('editor.mode')"
              >
                <option :value="undefined">
                  {{ t('editor.mode') }}
                </option>
                <option
                  v-for="m in MODES[s.device.kind]"
                  :key="m"
                  :value="m"
                >
                  {{ t(`modes.${m}`) }}
                </option>
              </select>
              <input
                v-if="s.device.kind === 'microwave'"
                v-model.number="s.device.watts"
                type="number"
                class="small-input"
                :aria-label="t('editor.watts')"
                placeholder="W"
              >
              <span class="with-suffix">
                <input
                  v-model="s.minutes"
                  class="small-input"
                  inputmode="decimal"
                  :aria-label="t('editor.duration')"
                >
                <span aria-hidden="true">{{ t('editor.minutesShort') }}</span>
              </span>
            </template>
            <span class="line-tools">
              <button
                type="button"
                class="ghost icon"
                :aria-label="t('editor.moveUp')"
                @click="move(steps, i, -1)"
              >↑</button>
              <button
                type="button"
                class="ghost icon"
                :aria-label="t('editor.moveDown')"
                @click="move(steps, i, 1)"
              >↓</button>
              <button
                type="button"
                class="ghost icon danger"
                :aria-label="t('editor.removeStep')"
                @click="steps.splice(i, 1)"
              >×</button>
            </span>
          </div>
          <small
            v-if="stepErrors(i)"
            class="field-error"
          >{{ stepErrors(i) }}</small>
        </li>
      </ol>
      <button
        type="button"
        class="secondary"
        data-testid="add-step"
        @click="steps.push({ text: '', device: null, minutes: '' })"
      >
        + {{ t('editor.addStep') }}
      </button>
    </section>

    <section class="savebar">
      <div
        v-if="id"
        class="field grow"
      >
        <label for="r-note">{{ t('editor.changeNote') }}</label>
        <input
          id="r-note"
          v-model="note"
          maxlength="200"
          :placeholder="t('editor.notePlaceholder')"
        >
      </div>
      <p
        v-if="error"
        class="alert error"
        role="alert"
      >
        {{ error }}
      </p>
      <div class="actions">
        <button
          type="submit"
          :disabled="busy"
          data-testid="save-recipe"
        >
          {{ t('editor.save') }}
        </button>
        <RouterLink
          class="button secondary"
          :to="id ? { name: 'recipe', params: { id } } : { name: 'recipes' }"
        >
          {{ t('editor.cancel') }}
        </RouterLink>
      </div>
    </section>
  </form>
</template>
