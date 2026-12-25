// SPDX-License-Identifier: Elastic-2.0

import type { Schemas } from '@windkraft/api-client'

/** A file in the field: it uploads at once, and the message then names its ID. */
export interface FieldFile {
  key: number
  name: string
  size: number
  state: 'uploading' | 'ready' | 'failed'
  id: string | null
  /** Why the upload failed, as a message key. */
  problem: string | null
  /** False when the server refused the content: the same upload fails again. */
  retryable: boolean
}

/** The files a person adds to the message they write. */
export function useChatFiles() {
  const { $api } = useNuxtApp()
  const files = ref<FieldFile[]>([])
  /** The files that were not taken, by name, with the message key of the reason. */
  const refused = ref<{ name: string; problem: string }[]>([])
  const contents = new Map<number, File>()
  let next = 0

  function drop(id: string) {
    // What stays unsent is removed by the server after a day, so a failure here loses nothing.
    void $api.DELETE('/orchestrator/files/{file_id}', { params: { path: { file_id: id } } }).catch(() => {})
  }

  async function upload(key: number) {
    const entry = () => files.value.find((item) => item.key === key)
    const content = contents.get(key)
    const started = entry()
    if (!content || !started) return
    Object.assign(started, { state: 'uploading', problem: null })
    try {
      const result = await $api.POST('/orchestrator/files', {
        params: { query: { name: started.name } },
        // The content goes as it is, not as JSON.
        body: content as unknown as string,
        bodySerializer: (body) => body,
        headers: { 'Content-Type': 'application/octet-stream' },
      })
      const stored = result.data as Schemas['OrchestratorFile']
      const current = entry()
      if (current) Object.assign(current, { state: 'ready', id: stored.id })
      // The person removed it while it was on its way.
      else drop(stored.id)
    } catch (error) {
      const current = entry()
      if (!current) return
      const failure = describeFailure(error)
      Object.assign(current, {
        state: 'failed',
        problem: failure.fields.body ?? failure.fields.name ?? failure.messageKey,
        retryable: failure.code !== 'validation_failed' && failure.code !== 'payload_too_large',
      })
    }
  }

  function add(added: Iterable<File>) {
    refused.value = []
    for (const content of added) {
      const name = content.name || 'file'
      const problem = fileRefusal(content, files.value.length)
      if (problem) {
        refused.value.push({ name, problem })
        continue
      }
      const key = next++
      contents.set(key, content)
      files.value.push({
        key,
        name,
        size: content.size,
        state: 'uploading',
        id: null,
        problem: null,
        retryable: true,
      })
      void upload(key)
    }
  }

  function remove(key: number) {
    const found = files.value.find((item) => item.key === key)
    files.value = files.value.filter((item) => item.key !== key)
    contents.delete(key)
    refused.value = []
    if (found?.id) drop(found.id)
  }

  /** After a sent message: it took the files of these IDs. */
  function clear(sent: string[]) {
    for (const file of files.value) {
      if (file.id && sent.includes(file.id)) contents.delete(file.key)
    }
    files.value = files.value.filter((file) => !file.id || !sent.includes(file.id))
    refused.value = []
  }

  /** A send waits for every upload, and never leaves a failed one out without a word. */
  const settled = computed(() => files.value.every((item) => item.state === 'ready'))
  const ids = computed(() => files.value.flatMap((item) => (item.id ? [item.id] : [])))

  return { files, refused, settled, ids, add, remove, retry: upload, clear }
}

/** The content of a picture as a `data:` address, which the content security policy of the app allows. */
export function useChatPicture() {
  const { $api } = useNuxtApp()

  return async function load(file: Schemas['OrchestratorFile']): Promise<string> {
    const result = await $api.GET('/orchestrator/files/{file_id}', {
      params: { path: { file_id: file.id } },
      parseAs: 'blob',
    })
    // The server answers every file as a download without its type.
    const content = new Blob([result.data as unknown as Blob], { type: file.media_type })
    return new Promise((resolve, reject) => {
      const reader = new FileReader()
      reader.onload = () => resolve(String(reader.result))
      reader.onerror = () => reject(reader.error ?? new Error('The file could not be read'))
      reader.readAsDataURL(content)
    })
  }
}
