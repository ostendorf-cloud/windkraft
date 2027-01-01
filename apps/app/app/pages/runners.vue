<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import HostList from '~/components/HostList.vue'
import RunnerList from '~/components/RunnerList.vue'

// The runners and the hosts they run on are two views of one page. The view is in the URL.
const { t } = useI18n()
const tab = useQueryParam('tab')
useHead({ title: () => t(tab.value === 'hosts' ? 'nav.hosts' : 'nav.runners') })
const views = computed(() => [
  { value: 'runners', label: t('nav.runners') },
  { value: 'hosts', label: t('nav.hosts') },
])
</script>

<template>
  <component :is="tab === 'hosts' ? HostList : RunnerList">
    <template #tabs>
      <ViewTabs :label="t('runners.viewLabel')" param="tab" :views="views" />
    </template>
  </component>
</template>
