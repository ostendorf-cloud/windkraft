<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import { ArrowLeft } from '@lucide/vue'

const { t } = useI18n()
const localePath = useLocalePath()
useHead({ title: () => t('workflow.create.title') })
</script>

<template>
  <div class="flex flex-col gap-6">
    <div>
      <UiButton as-child variant="ghost" size="sm">
        <NuxtLink :to="localePath('/workflows')">
          <ArrowLeft />
          {{ t('nav.workflows') }}
        </NuxtLink>
      </UiButton>
    </div>
    <h1 tabindex="-1" class="text-xl font-semibold outline-none">{{ t('workflow.create.title') }}</h1>
    <WorkflowEditor :workflow="null" />
  </div>
</template>
