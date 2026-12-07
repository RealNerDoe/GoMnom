<!-- SPDX-License-Identifier: MPL-2.0 -->
<script setup lang="ts">
import { useI18n } from 'vue-i18n'

const { t } = useI18n()
</script>

<template>
  <section class="card narrow">
    <div class="card-head">
      <h1>{{ t('notFound.title') }}</h1>
    </div>
    <RouterLink
      class="button secondary"
      to="/"
    >
      {{ t('notFound.back') }}
    </RouterLink>
  </section>
</template>
