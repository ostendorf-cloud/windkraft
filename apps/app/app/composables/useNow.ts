// SPDX-License-Identifier: Elastic-2.0

/** The time now, counted again every minute: reset times and the pace of a limit pass without an event. */
export function useNow() {
  const now = ref(Date.now())
  let timer: ReturnType<typeof setInterval> | undefined
  onMounted(() => {
    timer = setInterval(() => (now.value = Date.now()), 60_000)
  })
  onBeforeUnmount(() => clearInterval(timer))
  return now
}
