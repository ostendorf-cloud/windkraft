// SPDX-License-Identifier: Elastic-2.0

/** Only the latest committed edit waits behind a running write. An uncommitted edit stays local. */
export function settingWrite(write: (current: () => boolean) => Promise<void>) {
  let revision = 0
  let pending = false
  let running = false
  function edit() {
    revision++
    pending = false
  }
  async function commit() {
    pending = true
    if (running) return
    running = true
    try {
      while (pending) {
        pending = false
        const submitted = revision
        await write(() => submitted === revision)
      }
    } finally {
      running = false
    }
  }
  return { edit, commit }
}
