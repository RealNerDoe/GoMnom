// SPDX-License-Identifier: MPL-2.0
import pluginVue from 'eslint-plugin-vue'
import { defineConfigWithVueTs, vueTsConfigs } from '@vue/eslint-config-typescript'

export default defineConfigWithVueTs(
  { ignores: ['dist/**', 'node_modules/**', 'src/api/schema.d.ts', 'test-results/**', 'playwright-report/**'] },
  pluginVue.configs['flat/recommended'],
  vueTsConfigs.recommended,
  {
    rules: {
      // Rendering untrusted HTML is forbidden (recipes may come from AI or imports).
      'vue/no-v-html': 'error',
      'vue/multi-word-component-names': 'off',
    },
  },
)
