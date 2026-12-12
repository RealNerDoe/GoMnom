<!-- SPDX-License-Identifier: MPL-2.0 -->
<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { api, call, ApiError, type Delivery, type MyNotifications } from '@/api/client'
import { useErrorText } from '@/composables/errors'
import { enablePush, pushSupported, removeDevice, thisDeviceId } from '@/composables/push'

const { t, d } = useI18n()
const errorText = useErrorText()

const state = ref<MyNotifications | null>(null)
const form = ref({ emailEnabled: true, quiet: false, start: '22:00', end: '07:00' })
const error = ref('')
const message = ref('')
const busy = ref(false)
const supported = pushSupported()
const localId = ref(thisDeviceId())

const thisDevice = computed(() => state.value?.devices.find((x) => x.id === localId.value) ?? null)

function apply(s: MyNotifications): void {
  state.value = s
  form.value = {
    emailEnabled: s.emailEnabled,
    quiet: !!s.quietHours,
    start: s.quietHours?.start ?? '22:00',
    end: s.quietHours?.end ?? '07:00',
  }
  localId.value = thisDeviceId()
}

async function load(): Promise<void> {
  try {
    apply(await call(api.GET('/me/notifications')))
  } catch (e) {
    error.value = errorText(e)
  }
}
onMounted(load)
let refresh: ReturnType<typeof setTimeout> | undefined
onUnmounted(() => clearTimeout(refresh))

async function run(fn: () => Promise<string | void>): Promise<void> {
  error.value = ''
  message.value = ''
  busy.value = true
  try {
    const msg = await fn()
    if (msg) message.value = msg
  } catch (e) {
    if (e instanceof Error && e.message === 'denied') error.value = t('notifications.denied')
    else if (e instanceof Error && e.message === 'unsupported') error.value = t('notifications.unsupported')
    else error.value = errorText(e)
  } finally {
    busy.value = false
  }
  await load()
}

const save = () => run(async () => {
  const quietHours = form.value.quiet ? { start: form.value.start, end: form.value.end } : undefined
  await call(api.PUT('/me/notifications', { body: { emailEnabled: form.value.emailEnabled, quietHours } }))
  return t('notifications.saved')
})

const verify = () => run(async () => {
  await call(api.POST('/me/email-verification'))
  return t('notifications.verifySent', { email: state.value?.email ?? '' })
})

const enable = () => run(async () => {
  await enablePush(state.value!.vapidPublicKey!)
  return t('notifications.enabled')
})

const remove = (id: string) => run(async () => {
  await removeDevice(id)
  return t('notifications.removed')
})

const test = () => run(async () => {
  try {
    const res = await call(api.POST('/me/notifications/test'))
    // Deliveries take a moment: show their outcome without a reload.
    if (res.queued) refresh = setTimeout(() => void load(), 4000)
    return res.queued ? t('notifications.testSent', { n: res.queued }, res.queued) : t('notifications.testNone')
  } catch (e) {
    if (e instanceof ApiError && e.status === 429) return t('notifications.testLimited')
    throw e
  }
})

function deliveryText(x: Delivery): string {
  if (x.status === 'pending' && x.deferred) return t('notifications.status.deferred')
  return t(`notifications.status.${x.status}`)
}
</script>

<template>
  <section
    class="card notifications-section"
    data-testid="notifications"
  >
    <div class="card-head">
      <h2>{{ t('notifications.title') }}</h2>
      <p>{{ t('notifications.hint') }}</p>
    </div>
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

    <template v-if="state">
      <h3 class="group-title">
        {{ t('notifications.push') }}
      </h3>
      <p
        v-if="!state.pushAvailable"
        class="hint"
      >
        {{ t('notifications.pushOff') }}
      </p>
      <p
        v-else-if="!supported"
        class="hint"
      >
        {{ t('notifications.unsupported') }}
      </p>
      <div
        v-else-if="!thisDevice"
        class="actions"
      >
        <button
          type="button"
          :disabled="busy"
          data-testid="push-enable"
          @click="enable"
        >
          {{ t('notifications.enableHere') }}
        </button>
      </div>
      <ul
        v-if="state.devices.length"
        class="list"
        data-testid="push-devices"
      >
        <li
          v-for="dev in state.devices"
          :key="dev.id"
          class="list-row"
        >
          <div class="list-main">
            <span class="list-title">
              {{ dev.label || t('notifications.device') }}
              <span
                v-if="dev.id === localId"
                class="badge accent"
              >{{ t('notifications.thisDevice') }}</span>
            </span>
            <span class="list-sub">
              {{ dev.lastSuccessAt ? t('notifications.lastDelivery', { time: d(new Date(dev.lastSuccessAt), 'short') }) : t('notifications.noDelivery') }}
              <template v-if="dev.lastError"> · {{ dev.lastError }}</template>
            </span>
          </div>
          <div class="list-end">
            <button
              type="button"
              class="ghost danger"
              :disabled="busy"
              @click="remove(dev.id)"
            >
              {{ t('notifications.remove') }}
            </button>
          </div>
        </li>
      </ul>

      <h3 class="group-title">
        {{ t('notifications.email') }}
      </h3>
      <p
        v-if="!state.mailAvailable"
        class="hint"
      >
        {{ t('notifications.mailOff') }}
      </p>
      <template v-else>
        <p data-testid="email-status">
          {{ state.email }} ·
          <span
            v-if="state.emailVerifiedAt"
            class="badge accent"
          >{{ t('notifications.verified') }}</span>
          <span
            v-else
            class="badge"
          >{{ t('notifications.unverified') }}</span>
        </p>
        <div
          v-if="!state.emailVerifiedAt"
          class="actions"
        >
          <button
            type="button"
            class="secondary"
            :disabled="busy"
            data-testid="verify-email"
            @click="verify"
          >
            {{ t('notifications.verify') }}
          </button>
        </div>
      </template>

      <form
        class="form-grid"
        style="margin-top: 1rem"
        data-testid="notification-prefs"
        @submit.prevent="save"
      >
        <label
          v-if="state.mailAvailable"
          class="check-row"
        >
          <input
            v-model="form.emailEnabled"
            type="checkbox"
            name="emailEnabled"
          >
          <span>{{ t('notifications.emailEnabled') }}</span>
        </label>
        <label class="check-row">
          <input
            v-model="form.quiet"
            type="checkbox"
            name="quiet"
            data-testid="quiet-toggle"
          >
          <span>{{ t('notifications.quiet') }}</span>
        </label>
        <div
          v-if="form.quiet"
          class="field-row"
        >
          <label class="field">
            <span class="label">{{ t('notifications.quietStart') }}</span>
            <input
              v-model="form.start"
              type="time"
              name="quietStart"
              required
            >
          </label>
          <label class="field">
            <span class="label">{{ t('notifications.quietEnd') }}</span>
            <input
              v-model="form.end"
              type="time"
              name="quietEnd"
              required
            >
          </label>
        </div>
        <p
          v-if="form.quiet"
          class="hint"
        >
          {{ t('notifications.quietHint') }}
        </p>
        <div class="actions">
          <button
            type="submit"
            :disabled="busy"
            data-testid="notification-save"
          >
            {{ t('notifications.save') }}
          </button>
          <button
            type="button"
            class="secondary"
            :disabled="busy"
            data-testid="notification-test"
            @click="test"
          >
            {{ t('notifications.test') }}
          </button>
        </div>
      </form>

      <h3 class="group-title">
        {{ t('notifications.recent') }}
      </h3>
      <ul
        v-if="state.recent.length"
        class="list"
        data-testid="deliveries"
      >
        <li
          v-for="x in state.recent"
          :key="x.id"
          class="list-row"
        >
          <div class="list-main">
            <span class="list-title">{{ x.title }}</span>
            <span class="list-sub">
              {{ t(`notifications.channel.${x.channel}`) }} · {{ d(new Date(x.createdAt), 'short') }}
              <template v-if="x.lastError"> · {{ x.lastError }}</template>
            </span>
          </div>
          <span
            class="badge"
            :class="{ accent: x.status === 'sent', danger: x.status === 'failed' }"
          >{{ deliveryText(x) }}</span>
        </li>
      </ul>
      <p
        v-else
        class="hint"
      >
        {{ t('notifications.noRecent') }}
      </p>
    </template>
  </section>
</template>
