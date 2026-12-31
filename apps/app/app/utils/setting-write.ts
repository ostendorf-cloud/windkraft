// SPDX-License-Identifier: Elastic-2.0

export type PrepareSetting = () => ((current: () => boolean) => Promise<void>) | undefined

/** Validate and capture the request at commit time, before another edit changes the draft. */
export function settingWrite(prepare: PrepareSetting) {
  let revision = 0
  let pending: (() => Promise<void>) | undefined
  let running = false
  function edit() {
    revision++
  }
  async function commit() {
    const write = prepare()
    if (!write) return
    const submitted = revision
    pending = () => write(() => submitted === revision)
    if (running) return
    running = true
    try {
      while (pending) {
        const send = pending
        pending = undefined
        await send()
      }
    } finally {
      running = false
    }
  }
  return { edit, commit }
}
