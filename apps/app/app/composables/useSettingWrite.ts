// SPDX-License-Identifier: Elastic-2.0

/** A query refresh must not replace a draft while its write is in flight or failed. */
export function useSettingWrite(touched: Ref<boolean>, write: (current: () => boolean) => Promise<void>) {
  const queue = settingWrite(write)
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
  return { edit, commitField, commit: queue.commit }
}
