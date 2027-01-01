// SPDX-License-Identifier: Elastic-2.0

export type PrepareSetting = () =>
  ((current: () => boolean, latest: () => boolean) => Promise<void>) | undefined

/** Validate and capture the request at commit time, before another edit changes the draft. */
export function settingWrite(prepare: PrepareSetting) {
  let revision = 0
  let committed = 0
  let pending: (() => Promise<void>) | undefined
  let last: typeof pending
  let running = false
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
  return { edit, leave, commit, retry: submit }
}
