// SPDX-License-Identifier: MPL-2.0
import { createApp } from 'vue'
import { createPinia } from 'pinia'
import App from './App.vue'
import { i18n } from './i18n'
import { router } from './router'
import { watchForUpdates } from './composables/updates'
import './styles/main.css'

document.documentElement.lang = i18n.global.locale.value

watchForUpdates()
createApp(App).use(createPinia()).use(i18n).use(router).mount('#app')
