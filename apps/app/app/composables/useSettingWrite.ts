// SPDX-License-Identifier: Elastic-2.0
import type { PrepareSetting } from '../utils/setting-write'

/**
 * A query refresh must not replace a draft while its write is in flight or failed.
 *
 * `retryable` shows the button that sends a failed write again. It stays while the next write runs, which
 * clears `failure`, so that the button keeps the focus.
 */
export function useSettingWrite(
  touched: Ref<boolean>,
  failure: Ref<string | null | undefined>,
  prepare: PrepareSetting,
) {
  const running = ref(false)
  const queue = settingWrite(prepare, running)
  const retryable = ref(false)
  watch([failure, running], () => {
    if (!running.value) retryable.value = !!failure.value
  })
  function edit(immediate = false) {
    touched.value = true
    queue.edit()
    if (immediate) void nextTick(queue.commit)
  }
  function commitField(event: Event) {
    if (!(event.target instanceof HTMLInputElement)) return
    if (event.type === 'keydown') event.preventDefault()
    void queue.commit()
  }
  return { edit, commitField, leave: queue.leave, commit: queue.commit, retry: queue.retry, retryable }
}
