<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import type { Schemas } from '@windkraft/api-client'
import { Download, Eye, Trash2 } from '@lucide/vue'

// The files of a message. A name is untrusted text.
defineProps<{ files: Schemas['OrchestratorFile'][] }>()

const { t } = useI18n()
const { $settings } = useNuxtApp()
const format = useFormat()
const notify = useNotify()
const chat = useChatMutations()
const loadPicture = useChatPicture()

function goneText(file: Schemas['OrchestratorFile']): string {
  return file.removed_reason === 'expired' ? t('chat.files.expired') : t('chat.files.deletedState')
}

const picture = ref<{ name: string; src: string } | null>(null)
const loading = ref<string | null>(null)
async function show(file: Schemas['OrchestratorFile']) {
  loading.value = file.id
  try {
    picture.value = { name: file.name, src: await loadPicture(file) }
  } catch (error) {
    notify.failure(error)
  } finally {
    loading.value = null
  }
}
const showing = computed({
  get: () => picture.value !== null,
  set: (open) => {
    if (!open) picture.value = null
  },
})

const doomed = ref<Schemas['OrchestratorFile'] | null>(null)
const asking = ref(false)
function ask(file: Schemas['OrchestratorFile']) {
  doomed.value = file
  asking.value = true
}
async function remove() {
  if (!doomed.value) return
  try {
    await chat.deleteFile.mutateAsync(doomed.value.id)
    notify.success(t('chat.files.deleted'))
  } catch (error) {
    notify.failure(error)
  }
}
</script>

<template>
  <ul :aria-label="t('chat.files.label')" class="flex min-w-0 flex-col gap-2">
    <li
      v-for="file in files"
      :key="file.id"
      class="flex min-w-0 flex-wrap items-center gap-x-3 gap-y-1 rounded-md border bg-background p-2"
    >
      <div class="min-w-0 flex-1 basis-40">
        <p class="wrap-anywhere">{{ file.name }}</p>
        <p class="text-xs text-muted-foreground">
          {{ format.bytes(file.size) }}
          <template v-if="file.removed_at">· {{ goneText(file) }}</template>
        </p>
      </div>
      <div v-if="!file.removed_at" class="flex flex-wrap items-center gap-1">
        <UiButton
          v-if="isPicture(file.media_type)"
          variant="outline"
          size="sm"
          class="max-md:min-h-11"
          :disabled="loading === file.id"
          :aria-label="t('chat.files.showName', { name: file.name })"
          @click="show(file)"
        >
          <Eye aria-hidden="true" />
          {{ t('chat.files.show') }}
        </UiButton>
        <UiButton as-child variant="outline" size="sm" class="max-md:min-h-11">
          <a
            :href="fileUrl($settings.api_url, file.id)"
            :download="file.name"
            :aria-label="t('chat.files.downloadName', { name: file.name })"
          >
            <Download aria-hidden="true" />
            {{ t('chat.files.download') }}
          </a>
        </UiButton>
        <UiButton
          variant="ghost"
          size="sm"
          class="max-md:min-h-11"
          :aria-label="t('chat.files.deleteName', { name: file.name })"
          @click="ask(file)"
        >
          <Trash2 aria-hidden="true" />
          {{ t('chat.files.delete') }}
        </UiButton>
      </div>
    </li>
  </ul>

  <UiDialog v-model:open="showing">
    <UiDialogContent class="max-h-dvh overflow-y-auto sm:max-w-3xl">
      <UiDialogHeader>
        <UiDialogTitle class="wrap-anywhere">{{ picture?.name }}</UiDialogTitle>
        <UiDialogDescription>{{ t('chat.files.pictureText') }}</UiDialogDescription>
      </UiDialogHeader>
      <img v-if="picture" :src="picture.src" :alt="picture.name" class="h-auto max-w-full" />
    </UiDialogContent>
  </UiDialog>

  <ConfirmDialog
    v-model:open="asking"
    :title="t('chat.files.confirmTitle', { name: doomed?.name ?? '' })"
    :description="t('chat.files.confirmText')"
    :confirm-label="t('chat.files.delete')"
    :cancel-label="t('chat.files.cancel')"
    @confirm="remove"
  />
</template>
