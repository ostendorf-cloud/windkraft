// SPDX-License-Identifier: Elastic-2.0

export type PrepareSetting = () =>
  ((current: () => boolean, latest: () => boolean) => Promise<void>) | undefined

/**
 * Validate and capture the request at commit time, before another edit changes the draft. `running` holds
 * whether a request is on its way, for a caller that shows it.
 */
export function settingWrite(prepare: PrepareSetting, running = { value: false }) {
  let revision = 0
  let committed = 0
  let pending: (() => Promise<void>) | undefined
  let last: typeof pending
  function edit() {
    revision++
  }
  async function commit() {
    committed = revision
    const write = prepare()
    if (!write) return
    const submitted = revision
    // An edit protects the draft. Only a newer submission supersedes a failed request.
    last = () =>
      write(
        () => submitted === revision,
        () => !pending,
      )
    await submit()
  }
  // Clearing an unreadable number fires no change event, because the browser reports both as empty.
  async function leave() {
    if (committed !== revision) await commit()
  }
  async function submit() {
    pending = last
    if (running.value) return
    running.value = true
    try {
      while (pending) {
        const send = pending
        pending = undefined
        await send()
      }
    } finally {
      running.value = false
    }
  }
  // A write that runs sends the newest submission anyway.
  async function retry() {
    if (!running.value) await submit()
  }
  return { edit, leave, commit, retry }
}
