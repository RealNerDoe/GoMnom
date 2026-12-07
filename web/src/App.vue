<!-- SPDX-License-Identifier: MPL-2.0 -->
<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import { useRoute, useRouter } from 'vue-router'
import AppMenu from './components/AppMenu.vue'
import OfflineBanner from './components/OfflineBanner.vue'
import AppDialog from './components/AppDialog.vue'
import ReauthDialog from './components/ReauthDialog.vue'
import { SUPPORTED_LOCALES, setLocale } from './i18n'
import { createHousehold } from './composables/households'
import { useSessionStore } from './stores/session'
import { DEFAULT_TABS, NAV_TABS } from './lib/navTabs'

const { t, locale } = useI18n()
const session = useSessionStore()
const router = useRouter()
const route = useRoute()
/** Pages of the household management highlight the gear. */
const managing = computed(() => route.matched.some((r) => r.path === '/manage'))
const signedIn = computed(() => session.user !== null)
const tabs = computed(() => session.user?.navTabs ?? DEFAULT_TABS)
const initial = computed(() => (session.user?.displayName ?? '?').trim().charAt(0).toUpperCase())

function selectHousehold(id: string, close: () => void): void {
  session.selectHousehold(id)
  close()
}

async function newHousehold(close: () => void): Promise<void> {
  close()
  await createHousehold(t, session, router)
}

async function logout(close: () => void): Promise<void> {
  close()
  await session.logout()
  await router.push({ name: 'login' })
}
</script>

<template>
  <a
    class="skip-link"
    href="#main"
  >{{ t('app.skipToContent') }}</a>
  <header class="topbar">
    <div class="wrap topbar-inner">
      <RouterLink
        to="/"
        class="brand"
      >
        <img
          src="/favicon.png"
          alt=""
          width="28"
          height="28"
        >
        <span>{{ t('app.name') }}</span>
      </RouterLink>

      <AppMenu
        v-if="signedIn && session.current"
        :label="`${t('nav.switchHousehold')}: ${session.current.name}`"
        data-testid="household-switcher"
      >
        <template #trigger>
          <span class="context-label">{{ session.current.name }}</span>
          <span
            class="chevron"
            aria-hidden="true"
          />
        </template>
        <template #default="{ close }">
          <p class="menu-heading">
            {{ t('nav.households') }}
          </p>
          <button
            v-for="h in session.households"
            :key="h.id"
            type="button"
            role="menuitemradio"
            class="menu-item"
            :aria-checked="h.id === session.current.id"
            @click="selectHousehold(h.id, close)"
          >
            <span>{{ h.name }}</span>
            <small>{{ t(`roles.${h.role}`) }}</small>
          </button>
          <hr>
          <button
            type="button"
            role="menuitem"
            class="menu-item"
            data-testid="new-household"
            @click="newHousehold(close)"
          >
            <span>+ {{ t('nav.newHousehold') }}</span>
          </button>
        </template>
      </AppMenu>
      <RouterLink
        v-if="signedIn && session.current"
        to="/household"
        class="gear"
        :class="{ 'is-active': managing }"
        :aria-label="t('nav.manage')"
        :title="t('nav.manage')"
        data-testid="manage-household"
      >
        <svg
          viewBox="0 0 24 24"
          width="20"
          height="20"
          aria-hidden="true"
          focusable="false"
        ><path
          fill="currentColor"
          d="M19.14 12.94a7.1 7.1 0 0 0 0-1.88l2.03-1.58a.5.5 0 0 0 .12-.64l-1.92-3.32a.5.5 0 0 0-.6-.22l-2.39.96a7 7 0 0 0-1.63-.94l-.36-2.54A.5.5 0 0 0 13.9 2.5h-3.8a.5.5 0 0 0-.49.42l-.36 2.54a7 7 0 0 0-1.63.94l-2.39-.96a.5.5 0 0 0-.6.22L2.71 8.98a.5.5 0 0 0 .12.64l2.03 1.58a7.1 7.1 0 0 0 0 1.88l-2.03 1.58a.5.5 0 0 0-.12.64l1.92 3.32c.13.22.39.3.6.22l2.39-.96c.5.39 1.05.7 1.63.94l.36 2.54c.04.24.25.42.49.42h3.8c.24 0 .45-.18.49-.42l.36-2.54a7 7 0 0 0 1.63-.94l2.39.96c.22.08.47 0 .6-.22l1.92-3.32a.5.5 0 0 0-.12-.64l-2.03-1.58ZM12 15.5A3.5 3.5 0 1 1 12 8.5a3.5 3.5 0 0 1 0 7Z"
        /></svg>
      </RouterLink>

      <div class="topbar-end">
        <AppMenu
          v-if="signedIn"
          :label="t('nav.userMenu')"
          align="end"
          data-testid="user-menu"
        >
          <template #trigger>
            <span
              class="avatar"
              aria-hidden="true"
            >{{ initial }}</span>
          </template>
          <template #default="{ close }">
            <div class="menu-identity">
              <strong>{{ session.user?.displayName }}</strong>
              <small>{{ session.user?.email }}</small>
            </div>
            <RouterLink
              to="/account"
              role="menuitem"
              class="menu-item"
              @click="close()"
            >
              {{ t('nav.account') }}
            </RouterLink>
            <RouterLink
              to="/allergies"
              role="menuitem"
              class="menu-item"
              data-testid="menu-allergies"
              @click="close()"
            >
              {{ t('nav.allergies') }}
            </RouterLink>
            <div
              class="menu-row"
              role="group"
              :aria-label="t('language.label')"
            >
              <span>{{ t('language.label') }}</span>
              <span class="segmented">
                <button
                  v-for="l in SUPPORTED_LOCALES"
                  :key="l"
                  type="button"
                  role="menuitemradio"
                  :aria-checked="locale === l"
                  @click="setLocale(l)"
                >{{ l.toUpperCase() }}</button>
              </span>
            </div>
            <hr>
            <button
              type="button"
              role="menuitem"
              class="menu-item danger"
              @click="logout(close)"
            >
              {{ t('nav.logout') }}
            </button>
          </template>
        </AppMenu>
        <span
          v-else
          class="segmented"
          role="group"
          :aria-label="t('language.label')"
          data-testid="locale-switcher"
        >
          <button
            v-for="l in SUPPORTED_LOCALES"
            :key="l"
            type="button"
            :aria-pressed="locale === l"
            @click="setLocale(l)"
          >{{ l.toUpperCase() }}</button>
        </span>
      </div>
    </div>
    <nav
      v-if="signedIn"
      class="tabs"
      :aria-label="t('nav.main')"
    >
      <div class="wrap tabs-inner">
        <RouterLink
          v-for="tab in tabs"
          :key="tab"
          :to="NAV_TABS[tab].path"
          :data-section="NAV_TABS[tab].section ? '' : undefined"
        >
          {{ t(NAV_TABS[tab].label) }}
        </RouterLink>
      </div>
    </nav>
  </header>
  <OfflineBanner />
  <main
    id="main"
    class="wrap"
    tabindex="-1"
  >
    <RouterView />
  </main>
  <ReauthDialog v-if="signedIn" />
  <AppDialog />
</template>
