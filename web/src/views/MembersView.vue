<!-- SPDX-License-Identifier: MPL-2.0 -->
<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { useRouter } from 'vue-router'
import { api, call, type Invitation, type Member, type Role } from '@/api/client'
import { confirmDialog } from '@/composables/dialog'
import { useErrorText } from '@/composables/errors'
import { useHouseholdStore } from '@/stores/household'
import { useSessionStore } from '@/stores/session'

const { t, d } = useI18n()
const session = useSessionStore()
const store = useHouseholdStore()
const router = useRouter()
const errorText = useErrorText()

const ROLES: Role[] = ['owner', 'admin', 'member']
const EXPIRY = [1, 7, 30]

const error = ref('')
const message = ref('')

const invitations = ref<Invitation[]>([])
const inviteRole = ref<Role>('member')
const inviteLabel = ref('')
const inviteDays = ref(7)
const inviteEmail = ref('')
const createdLink = ref<{ url: string; expiresAt: string } | null>(null)
const canShare = typeof navigator !== 'undefined' && typeof navigator.share === 'function'

const householdName = computed(() => session.current?.name ?? '')
const myRole = computed(() => session.current?.role ?? 'member')
const isManager = computed(() => myRole.value === 'owner' || myRole.value === 'admin')
const invitableRoles = computed<Role[]>(() => (myRole.value === 'owner' ? ROLES : ['member']))
// The last owner cannot leave; offering the button would only produce an error.
const canLeave = computed(() => myRole.value !== 'owner' || store.members.filter((m) => m.role === 'owner').length > 1)

async function load(): Promise<void> {
  if (!session.current) return
  error.value = ''
  try {
    await store.loadMembers(session.current.id)
    invitations.value = isManager.value
      ? (await call(api.GET('/households/{householdId}/invitations', { params: { path: { householdId: session.current.id } } }))).items
      : []
  } catch (e) {
    error.value = errorText(e)
  }
}
watch(
  () => session.current?.id,
  () => {
    createdLink.value = null
    void load()
  },
  { immediate: true },
)

function canManage(m: Member): boolean {
  if (m.userId === session.user?.id) return false
  if (myRole.value === 'owner') return true
  return myRole.value === 'admin' && m.role === 'member'
}

function assignable(m: Member): Role[] {
  return myRole.value === 'owner' ? ROLES : ROLES.filter((r) => r === 'member' || r === m.role)
}

function initial(name: string): string {
  return name.trim().charAt(0).toUpperCase()
}

async function update(userId: string, body: { role?: Role }, done?: string): Promise<void> {
  if (!session.current) return
  error.value = ''
  message.value = ''
  try {
    await call(api.PATCH('/households/{householdId}/members/{userId}', {
      params: { path: { householdId: session.current.id, userId } },
      body,
    }))
    if (done) message.value = done
  } catch (e) {
    error.value = errorText(e)
  }
  await load()
}

async function remove(m: Member): Promise<void> {
  if (!session.current) return
  const self = m.userId === session.user?.id
  const question = self ? t('members.confirmLeave') : t('members.confirmRemove', { name: m.displayName })
  const label = self ? t('members.leave') : t('members.remove')
  if (!(await confirmDialog(question, { confirmLabel: label, danger: true }))) return
  try {
    await call(api.DELETE('/households/{householdId}/members/{userId}', {
      params: { path: { householdId: session.current.id, userId: m.userId } },
    }))
    if (self) {
      await session.refresh()
      await router.push('/')
    } else {
      await load()
    }
  } catch (e) {
    error.value = errorText(e)
  }
}

async function createInvitation(): Promise<void> {
  if (!session.current) return
  error.value = ''
  message.value = ''
  try {
    const res = await call(api.POST('/households/{householdId}/invitations', {
      params: { path: { householdId: session.current.id } },
      body: { role: inviteRole.value, label: inviteLabel.value || undefined, expiresInDays: inviteDays.value, email: inviteEmail.value.trim() || undefined },
    }))
    createdLink.value = { url: res.url, expiresAt: res.invitation.expiresAt }
    const mailedTo = inviteEmail.value.trim()
    inviteLabel.value = ''
    inviteEmail.value = ''
    await load()
    // After the reload, which clears earlier notes.
    if (res.emailSent) message.value = t('members.mailed', { email: mailedTo })
    else if (res.emailError) error.value = t('members.notMailed')
  } catch (e) {
    error.value = errorText(e)
  }
}

async function copyLink(): Promise<void> {
  if (!createdLink.value) return
  await navigator.clipboard.writeText(createdLink.value.url)
  message.value = t('members.linkCopied')
}

async function shareLink(): Promise<void> {
  if (!createdLink.value) return
  try {
    await navigator.share({ title: householdName.value, url: createdLink.value.url })
  } catch {
    // cancelled by the user
  }
}

async function revoke(inv: Invitation): Promise<void> {
  if (!session.current) return
  if (!(await confirmDialog(t('members.confirmRevoke'), { confirmLabel: t('members.revoke'), danger: true }))) return
  try {
    await call(api.DELETE('/households/{householdId}/invitations/{invitationId}', {
      params: { path: { householdId: session.current.id, invitationId: inv.id } },
    }))
    createdLink.value = null
    await load()
  } catch (e) {
    error.value = errorText(e)
  }
}
</script>

<template>
  <header class="page-head">
    <h1>{{ t('members.title') }}</h1>
    <p>{{ t('members.subtitle', { name: householdName }) }}</p>
  </header>
  <p
    v-if="error"
    class="alert error"
    role="alert"
    style="margin-bottom: 1rem"
  >
    {{ error }}
  </p>
  <p
    v-if="message"
    class="alert success"
    role="status"
    style="margin-bottom: 1rem"
  >
    {{ message }}
  </p>

  <div class="layout-split">
    <div>
      <section class="card">
        <ul class="list">
          <li
            v-for="m in store.members"
            :key="m.userId"
            class="list-row"
          >
            <span
              class="avatar"
              aria-hidden="true"
            >{{ initial(m.displayName) }}</span>
            <div class="list-main">
              <span class="list-title">
                {{ m.displayName }}
                <span
                  v-if="m.userId === session.user?.id"
                  class="badge accent"
                >{{ t('members.you') }}</span>
              </span>
              <span
                v-if="m.email"
                class="list-sub"
              >{{ m.email }}</span>
            </div>
            <div class="list-end">
              <select
                v-if="canManage(m)"
                :value="m.role"
                :name="`role-${m.userId}`"
                :aria-label="t('members.role') + ' ' + m.displayName"
                @change="update(m.userId, { role: ($event.target as HTMLSelectElement).value as Role })"
              >
                <option
                  v-for="r in assignable(m)"
                  :key="r"
                  :value="r"
                >
                  {{ t(`roles.${r}`) }}
                </option>
              </select>
              <span
                v-else
                class="badge"
              >{{ t(`roles.${m.role}`) }}</span>
              <button
                v-if="canManage(m) || (m.userId === session.user?.id && canLeave)"
                type="button"
                class="ghost danger"
                @click="remove(m)"
              >
                {{ m.userId === session.user?.id ? t('members.leave') : t('members.remove') }}
              </button>
            </div>
          </li>
        </ul>
      </section>

      <section
        v-if="isManager"
        class="card"
        data-testid="invite"
      >
        <div class="card-head">
          <h2>{{ t('members.invite') }}</h2>
          <p>{{ t('members.inviteHint') }}</p>
        </div>

        <div
          v-if="createdLink"
          class="card-section"
          data-testid="invite-link"
        >
          <p class="label">
            {{ t('members.linkTitle') }}
          </p>
          <input
            class="mono"
            name="invite-link"
            :value="createdLink.url"
            readonly
            :aria-label="t('members.linkTitle')"
            @focus="($event.target as HTMLInputElement).select()"
          >
          <p
            class="hint"
            style="margin: 0.5rem 0 0.75rem"
          >
            {{ t('members.linkHint', { time: d(new Date(createdLink.expiresAt), 'short') }) }}
          </p>
          <div class="actions">
            <button
              type="button"
              @click="copyLink"
            >
              {{ t('members.copyLink') }}
            </button>
            <button
              v-if="canShare"
              type="button"
              class="secondary"
              @click="shareLink"
            >
              {{ t('members.share') }}
            </button>
          </div>
        </div>

        <form
          class="card-section form-grid"
          @submit.prevent="createInvitation"
        >
          <div class="form-grid two">
            <div class="field">
              <label for="inv-role">{{ t('members.inviteRole') }}</label>
              <select
                id="inv-role"
                v-model="inviteRole"
                name="inviteRole"
              >
                <option
                  v-for="r in invitableRoles"
                  :key="r"
                  :value="r"
                >
                  {{ t(`roles.${r}`) }}
                </option>
              </select>
            </div>
            <div class="field">
              <label for="inv-days">{{ t('members.inviteExpiry') }}</label>
              <select
                id="inv-days"
                v-model.number="inviteDays"
                name="inviteDays"
              >
                <option
                  v-for="n in EXPIRY"
                  :key="n"
                  :value="n"
                >
                  {{ n === 1 ? t('members.day') : t('members.days', { n }) }}
                </option>
              </select>
            </div>
          </div>
          <div class="field">
            <label for="inv-label">{{ t('members.inviteLabel') }}</label>
            <input
              id="inv-label"
              v-model="inviteLabel"
              name="inviteLabel"
              maxlength="40"
              :placeholder="t('members.inviteLabelPlaceholder')"
            >
          </div>
          <div class="field">
            <label for="inv-email">{{ t('members.inviteEmail') }}</label>
            <input
              id="inv-email"
              v-model="inviteEmail"
              type="email"
              name="inviteEmail"
              maxlength="254"
              autocomplete="off"
              :placeholder="t('members.inviteEmailPlaceholder')"
              data-testid="invite-email"
            >
          </div>
          <div>
            <button
              type="submit"
              :class="{ secondary: !!createdLink }"
            >
              {{ t('members.createLink') }}
            </button>
          </div>
        </form>

        <div class="card-section">
          <p
            class="label"
            style="margin-bottom: 0.5rem"
          >
            {{ t('members.pending') }}
          </p>
          <ul
            v-if="invitations.length"
            class="list"
          >
            <li
              v-for="inv in invitations"
              :key="inv.id"
              class="list-row"
            >
              <div class="list-main">
                <span class="list-title">{{ inv.label || t(`roles.${inv.role}`) }}</span>
                <span class="list-sub">{{ t('members.pendingItem', { role: t(`roles.${inv.role}`), time: d(new Date(inv.expiresAt), 'short') }) }}</span>
              </div>
              <div class="list-end">
                <button
                  type="button"
                  class="ghost danger"
                  @click="revoke(inv)"
                >
                  {{ t('members.revoke') }}
                </button>
              </div>
            </li>
          </ul>
          <p
            v-else
            class="hint"
          >
            {{ t('members.pendingNone') }}
          </p>
        </div>
      </section>
    </div>
  </div>
</template>
